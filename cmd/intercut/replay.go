//go:build !(js && wasm)

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo"
)

var kplMatchZero = map[string]float64{
	"official": 656.100, "kewen": 553.633, "naigai": 562.033, "shijian": 560.500, "shuye": 559.967,
}

const (
	outageCaster        = "shuye"
	jumpCaster          = "kewen"
	initialOffsetCaster = "naigai"
	outageAt            = 100 * time.Second
	outageEnd           = outageAt + 8*time.Second
	jumpAt              = 154 * time.Second
)

func startReplay(ctx context.Context, ws *config.Workspace, ffmpeg, ffprobe string, withoutOfficial bool, duration time.Duration, trace io.Writer) error {
	server := http.NewServeMux()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	var ready bool
	defer func() {
		if !ready {
			listener.Close()
		}
	}()
	workRoot := os.Getenv("INTERCUT_REPLAY_WORK")
	if workRoot == "" {
		workRoot = "data/work"
	}
	dir, err := os.MkdirTemp(workRoot, "replay-")
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); _ = os.RemoveAll(dir) }()
	starts := make(map[string]string)
	initialContent := make(map[string]float64)
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	errs := make(chan error, len(ws.Casters))
	anchorID := "official"
	if withoutOfficial {
		anchorID = "shuye"
	}
	anchorContent := 25.0
	for _, c := range ws.Casters {
		if c.ID == anchorID {
			key, err := keyAt(work, ffprobe, c.SamplePath, kplMatchZero[c.ID]+25)
			if err != nil {
				return err
			}
			anchorContent = key - kplMatchZero[c.ID]
			break
		}
	}
	for i, c := range ws.Casters {
		if c.IsOfficial && withoutOfficial {
			ws.Casters[i].Enabled = false
			continue
		}
		zero, ok := kplMatchZero[c.ID]
		if !ok || c.SamplePath == "" {
			return fmt.Errorf("回环素材缺少已知局内定位 %s", c.ID)
		}
		wg.Go(func() {
			begin := zero + 25
			if c.ID == initialOffsetCaster {
				begin = zero + anchorContent - 8.4
			}
			first, err := keyAt(work, ffprobe, c.SamplePath, begin)
			var fixture string
			if err == nil {
				fixture, err = replayFixture(work, ffmpeg, ffprobe, dir, c, first, duration)
			}
			if err != nil {
				errs <- fmt.Errorf("%s: %w", c.ID, err)
				cancel()
				return
			}
			mu.Lock()
			starts[c.ID] = fixture
			initialContent[c.ID] = first - zero
			mu.Unlock()
		})
	}
	wg.Wait()
	select {
	case err := <-errs:
		return err
	default:
	}
	initialOffset := initialContent["official"] - initialContent[initialOffsetCaster]
	if withoutOfficial {
		initialOffset = initialContent["shuye"] - initialContent[initialOffsetCaster]
	}
	if initialOffset < 8 || initialOffset > 15 {
		return fmt.Errorf("初始素材偏移 %.3f s，超出 8–15 s 范围", initialOffset)
	}
	if trace != nil {
		_ = json.NewEncoder(trace).Encode(map[string]any{"event": "initial_fixture", "source": initialOffsetCaster, "offset_seconds": initialOffset})
	}
	var clock time.Time
	for i, c := range ws.Casters {
		fixture := starts[c.ID]
		if fixture == "" {
			continue
		}
		endpoint := "/" + c.ID + ".ts"
		server.HandleFunc(endpoint, func(w http.ResponseWriter, r *http.Request) {
			// Start new requests near the shared live edge, including
			// reconnections during the injected outage.
			seek := max(0, time.Since(clock).Seconds()-0.7)
			w.Header().Set("Content-Type", "video/mp2t")
			w.WriteHeader(http.StatusOK)
			if flush, ok := w.(http.Flusher); ok {
				flush.Flush()
			}
			cmd := exec.CommandContext(r.Context(), ffmpeg, "-hide_banner", "-nostdin", "-v", "error", "-copyts",
				"-readrate", "1", "-ss", fmt.Sprintf("%.3f", seek), "-i", fixture, "-map", "0:V:0", "-map", "0:a:0",
				"-c", "copy", "-mpegts_copyts", "1", "-muxdelay", "0", "-flush_packets", "1", "-f", "mpegts", "pipe:1")
			platform.HideWindow(cmd)
			cmd.Stdout = replayWriter{w: w, clock: clock, drop: c.ID == outageCaster}
			cmd.WaitDelay = time.Second
			_ = cmd.Run()
		})
		ws.Casters[i].URL = "http://" + listener.Addr().String() + endpoint
		ws.Casters[i].SamplePath = ""
	}
	httpd := &http.Server{Handler: server, ReadHeaderTimeout: 3 * time.Second}
	clock = time.Now()
	ready = true
	go func() { _ = httpd.Serve(listener) }()
	go func() { <-ctx.Done(); _ = httpd.Close() }()
	if trace != nil {
		if raw, err := os.ReadFile(filepath.Join(dir, "jump.json")); err == nil {
			var step map[string]any
			if json.Unmarshal(raw, &step) == nil {
				step["event"] = "jump_fixture"
				_ = json.NewEncoder(trace).Encode(step)
			}
		}
	}
	go traceReplay(ctx, trace)
	return nil
}

type replayWriter struct {
	w     http.ResponseWriter
	clock time.Time
	drop  bool
}

func (w replayWriter) Write(p []byte) (int, error) {
	at := time.Since(w.clock)
	if w.drop && at >= outageAt && at < outageEnd {
		return len(p), nil
	}
	n, err := w.w.Write(p)
	if f, ok := w.w.(http.Flusher); ok {
		f.Flush()
	}
	return n, err
}

func replayFixture(ctx context.Context, ffmpeg, ffprobe, dir string, c config.Caster, first float64, play time.Duration) (string, error) {
	// The offsets select known footage only. They never enter the live
	// resolver, tracker, VAD or scheduler. Use full GOPs for the replay.
	out := filepath.Join(dir, c.ID+".ts")
	span := play.Seconds() + 20
	if c.ID != jumpCaster {
		return out, copyReplay(ctx, ffmpeg, c.SamplePath, first, span, out)
	}
	from, err := keyAt(ctx, ffprobe, c.SamplePath, first+jumpAt.Seconds())
	if err != nil {
		return "", err
	}
	to, err := nextKeyAt(ctx, ffprobe, c.SamplePath, from+8)
	if err != nil {
		return "", err
	}
	if to-from < 8 || to-from > 13.2 {
		return "", fmt.Errorf("无法从真实关键帧构造至少 8 秒内容突变，得到 %.3f 秒", to-from)
	}
	before, after := filepath.Join(dir, "before.ts"), filepath.Join(dir, "after.ts")
	if err := copyReplay(ctx, ffmpeg, c.SamplePath, first, from-first, before); err != nil {
		return "", err
	}
	if err := copyReplay(ctx, ffmpeg, c.SamplePath, to, span-(from-first), after); err != nil {
		return "", err
	}
	manifest := filepath.Join(dir, "jump.ffconcat")
	list := fmt.Sprintf("ffconcat version 1.0\nfile before.ts\nduration %.6f\nfile after.ts\n", from-first)
	if err := os.WriteFile(manifest, []byte(list), 0600); err != nil {
		return "", err
	}
	if err := runReplayFFmpeg(ctx, ffmpeg, "-f", "concat", "-safe", "1", "-i", manifest, "-map", "0:V:0", "-map", "0:a:0",
		"-c", "copy", "-muxdelay", "0", "-f", "mpegts", out); err != nil {
		return "", err
	}
	metadata := fmt.Sprintf("{\"at_seconds\":%.6f,\"content_step_seconds\":%.6f}\n", from-first, to-from)
	_ = os.WriteFile(filepath.Join(dir, "jump.json"), []byte(metadata), 0600)
	return out, nil
}

func keyAt(ctx context.Context, ffprobe, path string, target float64) (float64, error) {
	return findReplayKey(ctx, ffprobe, path, target, false)
}

func nextKeyAt(ctx context.Context, ffprobe, path string, target float64) (float64, error) {
	return findReplayKey(ctx, ffprobe, path, target, true)
}

func findReplayKey(ctx context.Context, ffprobe, path string, target float64, after bool) (float64, error) {
	interval := fmt.Sprintf("%.6f%%+14", max(0, target-6))
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", "V:0", "-skip_frame", "nokey",
		"-read_intervals", interval, "-show_entries", "frame=best_effort_timestamp_time", "-of", "csv=p=0", path)
	platform.HideWindow(cmd)
	data, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	best := -1.0
	for _, line := range strings.Fields(string(data)) {
		value, err := strconv.ParseFloat(strings.TrimSuffix(line, ","), 64)
		if err == nil && (after && value >= target && (best < 0 || value < best) || !after && value <= target && value > best) {
			best = value
		}
	}
	if best < 0 {
		return 0, errors.New("指定位置附近没有可用关键帧")
	}
	return best, nil
}

func copyReplay(ctx context.Context, ffmpeg, path string, start, duration float64, out string) error {
	return runReplayFFmpeg(ctx, ffmpeg, "-seek_timestamp", "1", "-ss", fmt.Sprintf("%.6f", start), "-i", path,
		"-map", "0:V:0", "-map", "0:a:0", "-t", fmt.Sprintf("%.6f", duration), "-c", "copy",
		"-avoid_negative_ts", "make_zero", "-muxdelay", "0", "-f", "mpegts", out)
}

func runReplayFFmpeg(ctx context.Context, path string, args ...string) error {
	cmd := exec.CommandContext(ctx, path, append([]string{"-hide_banner", "-nostdin", "-v", "error"}, args...)...)
	platform.HideWindow(cmd)
	b, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w %s", err, b)
	}
	return nil
}

func traceReplay(ctx context.Context, writer io.Writer) {
	if writer == nil {
		return
	}
	e := json.NewEncoder(writer)
	_ = e.Encode(map[string]any{"event": "scenario", "outage_source": outageCaster, "outage_at_ms": outageAt.Milliseconds(),
		"outage_end_ms": outageEnd.Milliseconds(), "jump_source": jumpCaster, "jump_nominal_ms": jumpAt.Milliseconds()})
	<-ctx.Done()
}

func driveReplay(ctx context.Context, session *live.Session, duration time.Duration) {
	tick := func(after time.Duration, f func()) {
		timer := time.NewTimer(after)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
			f()
		}
	}
	for _, step := range []struct {
		at      time.Duration
		seconds int
	}{{73 * time.Second, 30}, {91 * time.Second, 12}, {194 * time.Second, 60}} {
		s := step
		go tick(s.at, func() {
			session.SetDelay(s.seconds)
		})
	}
	tick(duration, func() { mygo.App.Quit() })
}
