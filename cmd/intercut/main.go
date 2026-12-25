//go:build !(js && wasm)

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
)

const workspaceConfigPath = "configs/workspace.local.json"

// ensureProjectRoot switches the working directory to the Intercut root folder
// when launched inside a subdirectory, so relative configs/ and data/ paths resolve.
func ensureProjectRoot() {
	if _, err := os.Stat("data/sidecar/runtime/bin/sherpa-onnx-offline-websocket-server.exe"); err == nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(dir, "data", "sidecar", "runtime", "bin", "sherpa-onnx-offline-websocket-server.exe")); err == nil {
			_ = os.Chdir(dir)
			return
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
}

func main() {
	ensureProjectRoot()
	path := flag.String("config", workspaceConfigPath, "工作区配置")
	roster := flag.String("roster", "configs/roster.local.json", "本地主播库配置")
	tracePath := flag.String("trace", "", "实时事件 JSONL")
	compare := flag.Bool("compare-login", false, "同房间静音对比游客与本机登录画质")
	checkRoom := flag.String("check-room", "", "验证公开直播间解析")
	replay := flag.Bool("replay", false, "将本地 KPL 素材以实时速度经本机 HTTP 回环")
	noOfficial := flag.Bool("no-official", false, "回环时禁用官方流")
	replayDuration := flag.Duration("replay-duration", 260*time.Second, "回环时长")
	silent := flag.Bool("silent", false, "使用静音样本时钟，不打开音频设备")
	exportReplay := flag.String("export-replay", "", "导出回看片段的新目录")
	clipLength := flag.Duration("clip-length", 15*time.Second, "回看片段长度")
	clipAt := flag.Duration("clip-at", 0, "自动导出时的节目播放位置")
	highlightLog := flag.String("highlight-log", "", "高能事件独立 JSONL 日志（新文件）")
	exportHighlight := flag.String("export-highlight", "", "导出最新高能片段的新目录")
	highlightIncludeText := flag.Bool("highlight-include-text", false, "在独立日志或高能时间线写入已认证语句摘要")
	chatStdin := flag.Bool("chat-stdin", false, "从标准输入读取本地弹幕事件 JSONL")
	headlessFlag := flag.Bool("headless", false, "无界面运行后端引擎")
	flag.Parse()
	visited := make(map[string]bool)
	flag.Visit(func(fl *flag.Flag) { visited[fl.Name] = true })
	flags := runFlags{
		configPath: *path, tracePath: *tracePath, compare: *compare, checkRoom: *checkRoom,
		replay: *replay, noOfficial: *noOfficial, replayDuration: *replayDuration, silent: *silent,
		exportReplay: *exportReplay, clipLength: *clipLength, clipAt: *clipAt, chatStdin: *chatStdin,
		headless: *headlessFlag, highlightLog: *highlightLog, exportHighlight: *exportHighlight,
		includeText: *highlightIncludeText, clipLengthSet: visited["clip-length"], clipAtSet: visited["clip-at"],
	}
	if err := validateRunFlags(flags); err != nil {
		log.Fatal(err)
	}
	if err := validateOutputPaths(flags); err != nil {
		log.Fatal(err)
	}

	// Hidden resolver windows are transient. Closing the last one must not
	// quit the headless process before the next resolver or capture starts.
	headless := flags.headlessMode()
	if *checkRoom != "" || headless {
		mygo.App.OnWindowAllClosed(func() {})
	}
	if *checkRoom != "" {
		if err := runRoomCheck(*checkRoom, *compare); err != nil {
			log.Fatal(err)
		}
		return
	}

	ws, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	if *replay && len(ws.Casters) == 0 {
		log.Fatal("回环需要五路样片配置")
	}

	if !headless {
		if err := runDesktop(*path, *roster, ws, *silent); err != nil {
			log.Fatal(err)
		}
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var trace, audioTrace io.Writer
	if *tracePath != "" {
		if err := os.MkdirAll(filepath.Dir(*tracePath), 0755); err != nil {
			log.Fatal(err)
		}
		out, err := os.Create(*tracePath)
		if err != nil {
			log.Fatal(err)
		}
		defer out.Close()
		trace = out
		if *replay {
			pcm, err := os.Create(strings.TrimSuffix(*tracePath, filepath.Ext(*tracePath)) + ".f32le")
			if err != nil {
				log.Fatal(err)
			}
			defer pcm.Close()
			audioTrace = pcm
		}
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Fatal(err)
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		log.Fatal(err)
	}

	var highlightFile *os.File
	if *highlightLog != "" {
		if err := os.MkdirAll(filepath.Dir(*highlightLog), 0755); err != nil {
			log.Fatal(err)
		}
		out, err := os.OpenFile(*highlightLog, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			log.Fatal(err)
		}
		highlightFile = out
	}

	sc, recognizer := desktopRecognizer()

	if *replay {
		if err := startReplay(ctx, &ws, ffmpeg, ffprobe, *noOfficial, *replayDuration, trace); err != nil {
			log.Fatal(err)
		}
		ws.Settings.BufferSeconds = 60
	}

	var session *live.Session
	var presentDone chan struct{}
	var exportDone chan error
	if *exportReplay != "" || *exportHighlight != "" {
		exportDone = make(chan error, 1)
	}

	mygo.App.WhenReady(func() {
		chain := roomResolver(ffprobe)
		session = live.New(ctx, live.Options{
			FFmpeg:               ffmpeg,
			Resolver:             chain,
			Sidecar:              recognizer,
			SherpaConfig:         sc,
			VADDLL:               vadDLLPath(),
			Settings:             ws.Settings,
			Trace:                trace,
			AudioTrace:           audioTrace,
			MeasureDevice:        *replay && trace != nil && !*silent,
			HighlightLog:         highlightLogWriter(highlightFile),
			HighlightIncludeText: *highlightIncludeText,
		})
		session.SetSources(ws.Casters)
		presentDone = make(chan struct{})
		if *silent {
			go func() {
				defer close(presentDone)
				runSilent(ctx, session)
			}()
		} else {
			go func() {
				defer close(presentDone)
				runHeadless(ctx, session)
			}()
		}
		if *chatStdin {
			go func() {
				if err := session.ReadChat(os.Stdin); err != nil {
					log.Printf("弹幕事件输入：%v", err)
				}
			}()
		}
		if exportDone != nil {
			go func() {
				var err error
				if *exportHighlight != "" {
					trigger := *clipAt
					if trigger == 0 {
						trigger = 60 * time.Second
					}
					err = exportHighlightAt(ctx, session, trigger, *exportHighlight)
				} else {
					err = exportAt(ctx, session, *clipLength, *clipAt, *exportReplay)
				}
				exportDone <- err
				mygo.App.Quit()
			}()
		}
		if *replay {
			go driveReplay(ctx, session, *replayDuration)
		}
		log.Printf("Intercut headless backend started (%d sources, delay=%ds)", len(ws.Casters), ws.Settings.BufferSeconds)
	})

	var sessionStopped bool
	mygo.App.OnQuit(func() {
		cancel()
		if presentDone != nil {
			select {
			case <-presentDone:
			case <-time.After(3 * time.Second):
			}
		}
		if session != nil {
			select {
			case <-session.Done():
				sessionStopped = true
			case <-time.After(3 * time.Second):
			}
		}
	})

	runErr := mygo.App.Run()
	var resultErr error
	if exportDone != nil {
		select {
		case resultErr = <-exportDone:
		case <-time.After(5 * time.Second):
			resultErr = errors.New("播放器在导出完成前退出")
		}
	}
	var logErr error
	if session != nil {
		if !sessionStopped {
			logErr = errors.New("会话未在退出前正常结束")
		}
		if *highlightLog != "" {
			logErr = errors.Join(logErr, session.HighlightLogError())
		}
	}
	if highlightFile != nil {
		if err := highlightFile.Close(); err != nil {
			logErr = errors.Join(logErr, fmt.Errorf("关闭高能日志：%w", err))
		}
	}
	if err := errors.Join(runErr, resultErr, logErr); err != nil {
		log.Fatal(err)
	}
	if *exportHighlight != "" {
		log.Printf("高能片段已导出：%s", *exportHighlight)
	} else if *exportReplay != "" {
		log.Printf("回看片段已导出：%s", *exportReplay)
	}
}

// highlightLogWriter avoids putting a typed nil *os.File into the io.Writer
// interface. A non-nil interface would start the log writer even when the
// user did not request an explicit highlight log.
func highlightLogWriter(file *os.File) io.Writer {
	if file == nil {
		return nil
	}
	return file
}

func exportAt(ctx context.Context, session *live.Session, length, at time.Duration, path string) error {
	if at == 0 {
		at = length + 2*time.Second
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	wait := time.NewTimer(at + time.Duration(session.Delay())*time.Second + 45*time.Second)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait.C:
			return fmt.Errorf("等待节目播放至 %s 超时", at)
		case <-ticker.C:
			if session.Telemetry().Heard >= at {
				return session.ExportReplay(ctx, length, path)
			}
		}
	}
}

type highlightExporter interface {
	Telemetry() live.Telemetry
	Delay() int
	SyncHighlights(context.Context) error
	ExportLatestHighlight(context.Context, string) (live.HighlightExportResult, error)
}

func exportHighlightAt(ctx context.Context, session highlightExporter, at time.Duration, path string) error {
	if at <= 0 {
		at = 60 * time.Second
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	wait := time.NewTimer(at + time.Duration(session.Delay())*time.Second + 45*time.Second)
	defer wait.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait.C:
			return fmt.Errorf("等待节目播放至 %s 超时", at)
		case <-ticker.C:
			if session.Telemetry().Heard >= at {
				if err := session.SyncHighlights(ctx); err != nil {
					return err
				}
				_, err := session.ExportLatestHighlight(ctx, path)
				return err
			}
		}
	}
}

func runHeadless(ctx context.Context, session *live.Session) {
	tick := time.NewTicker(16 * time.Millisecond)
	defer tick.Stop()
	generation := session.Generation()
	var base int64
	var decoder *media.LiveDecoder
	var player *audio.Player
	closeOutput := func() {
		if player != nil {
			player.SetVolume(0)
			player.Pause()
			if decoder != nil {
				decoder.Close()
			}
			player.Close()
			player, decoder = nil, nil
		}
	}
	defer closeOutput()
	openOutput := func() {
		decoder = media.NewLiveDecoder(ctx, session.PCM())
		player = audio.NewPlayer(decoder)
	}
	openOutput()
	started := false
	lastLog := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if next := session.Generation(); next != generation {
				closeOutput()
				var ok bool
				base, ok = session.RestartOutput()
				if !ok {
					return
				}
				generation = next
				started = false
				openOutput()
				continue
			}
			if !started && session.Ready() {
				player.Play()
				started = true
			}
			at := media.SampleTime(base, media.LiveRate) + player.Position()
			delivered := base + decoder.Delivered()
			frame, changed := session.PictureForGeneration(generation, at)
			if changed && frame.Frame.Image != nil {
				session.RecordPresentation(frame, delivered)
			}
			if time.Since(lastLog) >= 2*time.Second {
				lastLog = time.Now()
				if err := audio.Err(); err != nil {
					log.Printf("audio: %v", err)
				}
				tel := session.Telemetry()
				if tel.ActiveSource != "" {
					_ = fmt.Sprintf("%s %v", tel.ActiveSource, tel.Heard)
				}
			}
		}
	}
}

func runSilent(ctx context.Context, session *live.Session) {
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()
	pcm := session.PCM()
	generation := session.Generation()
	var available, anchor int64
	var epoch time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case block, ok := <-pcm:
			if !ok {
				return
			}
			available += int64(len(block) / media.LiveChannels)
		case now := <-ticker.C:
			if next := session.Generation(); next != generation {
				base, ok := session.RestartOutput()
				if !ok {
					return
				}
				generation = next
				available, anchor, epoch = base, base, time.Time{}
				pcm = session.PCM()
				continue
			}
			var position int64
			if epoch.IsZero() && available >= media.LiveRate/5 {
				epoch = now
			}
			if !epoch.IsZero() {
				position = min(available, anchor+media.SamplesAt(now.Sub(epoch), media.LiveRate))
				if position == available {
					epoch, anchor = now, position
				}
			}
			at := media.SampleTime(position, media.LiveRate)
			frame, changed := session.PictureForGeneration(generation, at)
			if changed && frame.Frame.Image != nil {
				session.RecordPresentation(frame, available)
			}
		}
	}
}
