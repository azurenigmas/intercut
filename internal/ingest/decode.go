package ingest

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo/ui"
)

type PCM struct {
	Start   int64 // absolute sample in Rate Hz
	Samples []float32
}

type Frame struct {
	PTS   int64
	Image *ui.YUVImage
}

var (
	audioInfo  = regexp.MustCompile(`\bpts:\s*(-?[0-9]+).*\bnb_samples:([0-9]+)`)
	videoInfo  = regexp.MustCompile(`\bpts:\s*(-?[0-9]+).*\bs:([0-9]+)x([0-9]+)`)
	videoColor = regexp.MustCompile(`color_range:(\w+) color_space:(\w+)`)
)

// DecodeAudio reads one timestamped float32 stream. ASR uses 16 kHz mono,
// while programme workers open 48 kHz stereo readers only on demand.
func DecodeAudio(ctx context.Context, ffmpeg string, source *Cursor, rate, channels int, yield func(PCM) bool) error {
	rateString := strconv.Itoa(rate)
	args := []string{"-vn", "-map", "0:a:0", "-af", "aformat=sample_fmts=flt:sample_rates=" + rateString + ":channel_layouts=" + map[int]string{1: "mono", 2: "stereo"}[channels] + ",asettb=1/" + rateString + ",ashowinfo",
		"-ar", rateString, "-ac", strconv.Itoa(channels), "-c:a", "pcm_f32le", "-f", "f32le", "pipe:1"}
	return decode(ctx, ffmpeg, source, nil, args, func(read io.Reader, info <-chan []string) error {
		near := source.Start
		var clock audioClock
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case m, ok := <-info:
				if !ok {
					return nil
				}
				count := integer(m[2]) * channels
				if count <= 0 || count > rate*channels*2 {
					return errors.New("invalid PCM sample count")
				}
				b := make([]byte, count*4)
				if _, err := io.ReadFull(read, b); err != nil {
					return err
				}
				pcm := make([]float32, count)
				for i := range pcm {
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
					if !math.IsNaN(float64(x)) && !math.IsInf(float64(x), 0) {
						pcm[i] = x
					}
				}
				probe := number(m[1])
				// FFmpeg can expose a signed PTS for samples near the TS wrap.
				ticks := unwrap(probe*Clock/int64(rate), near)
				near = ticks
				origin := probe + (ticks-probe*Clock/int64(rate))*int64(rate)/Clock
				origin = clock.start(origin, count/channels, rate)
				if !yield(PCM{Start: origin, Samples: pcm}) {
					return nil
				}
			}
		}
	}, audioInfo)
}

// FLV timestamps have millisecond precision. Keep decoded samples contiguous
// within one tick of the predicted PTS, never accumulate the rounding errors.
// Larger discontinuities remain visible to the scheduler.
type audioClock struct {
	next int64
	set  bool
}

func (c *audioClock) start(pts int64, frames, rate int) int64 {
	if delta, tick := pts-c.next, int64(rate/1000); c.set && delta >= -tick && delta <= tick {
		pts = c.next
	}
	c.next, c.set = pts+int64(frames), true
	return pts
}

func DecodeVideo(ctx context.Context, ffmpeg string, source *Cursor, hardware, keyframes bool, yield func(Frame) bool) error {
	near := source.Start
	var pre []string
	filter := "format=nv12"
	if hardware {
		pre = append(pre, "-hwaccel", "d3d11va", "-hwaccel_output_format", "d3d11")
		filter = "hwdownload,format=nv12"
	}
	if keyframes {
		pre = append(pre, "-skip_frame", "nokey")
	}
	args := []string{"-an", "-map", "0:V:0", "-vf", filter + ",settb=1/90000,showinfo=checksum=0",
		"-fps_mode", "passthrough", "-threads:v", "1", "-c:v", "rawvideo", "-pix_fmt", "nv12", "-f", "rawvideo", "pipe:1"}
	return decode(ctx, ffmpeg, source, pre, args, func(read io.Reader, info <-chan []string) error {
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case m, ok := <-info:
				if !ok {
					return nil
				}
				w, h := integer(m[2]), integer(m[3])
				if w < 2 || h < 2 || w > 4096 || h > 2160 {
					return errors.New("invalid NV12 frame size")
				}
				y := w * h
				uv := (w + 1) / 2 * 2
				b := make([]byte, y+uv*((h+1)/2))
				if _, err := io.ReadFull(read, b); err != nil {
					return err
				}
				matrix := ui.BT709
				rng := ""
				if len(m) > 5 {
					rng = m[4]
					switch m[5] {
					case "bt470bg", "smpte170m", "fcc":
						matrix = ui.BT601
					case "bt2020nc", "bt2020c":
						matrix = ui.BT2020
					}
				}
				near = unwrap(number(m[1]), near)
				frame := Frame{PTS: near, Image: &ui.YUVImage{
					Format: ui.NV12, Width: w, Height: h, Matrix: matrix, FullRange: rng == "pc",
					Planes: [3][]byte{b[:y:y], b[y:]}, Strides: [3]int{w, uv},
				}}
				if !yield(frame) {
					return nil
				}
			}
		}
	}, videoInfo)
}

func decode(parent context.Context, ffmpeg string, source *Cursor, pre, args []string, receive func(io.Reader, <-chan []string) error, pattern *regexp.Regexp) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	source.ctx = ctx
	base := []string{"-hide_banner", "-nostdin", "-loglevel", "info", "-nostats", "-copyts", "-probesize", "32768", "-analyzeduration", "150000"}
	base = append(base, pre...)
	base = append(base, "-f", "mpegts", "-i", "pipe:0")
	cmd := exec.CommandContext(ctx, ffmpeg, append(base, args...)...)
	platform.HideWindow(cmd)
	cmd.Stdin = source
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	info := make(chan []string, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(info)
		scan := bufio.NewScanner(stderr)
		scan.Buffer(make([]byte, 8192), 2<<20)
		emit := func(m []string) bool {
			select {
			case info <- m:
				return true
			case <-ctx.Done():
				return false
			}
		}
		var frame []string
		for scan.Scan() {
			line := scan.Text()
			if m := pattern.FindStringSubmatch(line); len(m) > 0 {
				if pattern == audioInfo {
					if !emit(m) {
						return
					}
				} else {
					if frame != nil && !emit(frame) {
						return
					}
					frame = m
				}
			}
			if frame != nil {
				if c := videoColor.FindStringSubmatch(line); len(c) > 0 {
					if !emit(append(frame, c[1:]...)) {
						return
					}
					frame = nil
				}
			}
		}
		if frame != nil {
			emit(frame)
		}
	}()
	err = receive(out, info)
	cancel()
	<-done
	waitErr := cmd.Wait()
	if err != nil {
		return err
	}
	if parent.Err() != nil {
		return parent.Err()
	}
	if waitErr != nil && cmd.ProcessState.ExitCode() > 0 {
		return errors.New("FFmpeg decode failed")
	}
	return nil
}

func integer(s string) int  { v, _ := strconv.Atoi(s); return v }
func number(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }

// DecodeThumbnails uses a separate cursor on the existing TS ring, never
// another network connection. Keep only intra pictures and cap output at
// one gray sample per second. The callback must not retain the scratch buffer.
func DecodeThumbnails(ctx context.Context, ffmpeg string, source *Cursor, width, height int, yield func(int64, []byte) bool) error {
	filter := "select='isnan(prev_selected_t)+gte(t-prev_selected_t,1)',scale=" + strconv.Itoa(width) + ":" + strconv.Itoa(height) + ":flags=area,format=gray,settb=1/90000,showinfo=checksum=0"
	pre := []string{"-threads:v", "1", "-flags", "+low_delay", "-skip_frame", "nokey", "-filter_threads", "1"}
	args := []string{"-an", "-map", "0:V:0", "-vf", filter, "-fps_mode", "passthrough", "-threads:v", "1", "-c:v", "rawvideo", "-flush_packets", "1", "-f", "rawvideo", "pipe:1"}
	return decode(ctx, ffmpeg, source, pre, args, func(r io.Reader, info <-chan []string) error {
		near := source.Start
		gray := make([]byte, width*height)
		for m := range info {
			if integer(m[2]) != width || integer(m[3]) != height {
				return errors.New("unexpected thumbnail dimensions")
			}
			if _, err := io.ReadFull(r, gray); err != nil {
				return err
			}
			near = unwrap(number(m[1]), near)
			if !yield(near, gray) {
				return nil
			}
		}
		return nil
	}, videoInfo)
}

// A finite input flushes reorder buffers even on streams whose SPS asks
// the decoder to retain several pictures after skipping non-key frames.
func DecodeKeyframe(ctx context.Context, ffmpeg string, src io.Reader, width, height int) ([]byte, error) {
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-nostdin", "-threads:v", "1", "-filter_threads", "1", "-f", "mpegts", "-i", "pipe:0", "-an", "-map", "0:V:0", "-vf", "scale="+strconv.Itoa(width)+":"+strconv.Itoa(height)+":flags=area,format=gray", "-frames:v", "1", "-threads:v", "1", "-f", "rawvideo", "pipe:1")
	platform.HideWindow(cmd)
	cmd.Stdin = src
	cmd.WaitDelay = time.Second
	y, err := cmd.Output()
	if err == nil && len(y) != width*height {
		err = errors.New("incomplete keyframe")
	}
	return y, err
}
