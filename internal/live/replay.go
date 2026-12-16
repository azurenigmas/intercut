package live

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

const replayRetention = 60 * time.Second

type replaySource struct {
	ring   *ingest.Ring
	id     string
	epoch  uint64
	at     int64
	offset float64
	drift  float64
}

type replayScene struct {
	start       int64
	mediaOffset int64
	main        replaySource
	camera      replaySource
	crop        config.CameraCrop
}

type replayHistory struct {
	mu     sync.Mutex
	scenes []replayScene
	at     int64
	pcm    *ingest.PCMBuffer
}

func newReplayHistory() *replayHistory {
	// The audio device can already be holding material ahead of the
	// audible cursor when a user requests the full replay window.
	const audioRetention = replayRetention + 5*time.Second
	return &replayHistory{pcm: ingest.NewPCMBuffer(2, int64(audioRetention/time.Second)*media.LiveRate)}
}

func newReplaySource(v *slot) replaySource {
	if v == nil {
		return replaySource{}
	}
	return replaySource{ring: v.source.ring, id: v.source.profile.ID, epoch: v.track.lane.epoch,
		at: v.track.at, offset: v.track.offset, drift: v.track.drift}
}

func (h *replayHistory) addVisual(at int64, layers visual) {
	entry := replayScene{mediaOffset: layers.mediaOffset, main: newReplaySource(layers.main),
		camera: newReplaySource(layers.camera), crop: layers.crop}
	h.mu.Lock()
	defer h.mu.Unlock()
	if at < h.at {
		return
	}
	h.at = at
	const samples = int64(replayRetention/time.Second) * media.LiveRate
	for len(h.scenes) > 1 && h.scenes[1].start <= at-samples {
		h.scenes[0] = replayScene{}
		h.scenes = h.scenes[1:]
	}
	n := len(h.scenes)
	if n > 0 {
		last := h.scenes[n-1]
		entry.start = last.start
		if entry == last {
			return
		}
		if at == last.start {
			h.scenes = h.scenes[:n-1]
		}
	}
	entry.start = at
	h.scenes = append(h.scenes, entry)
}

func (r replaySource) snapshot(from, to int64) (media.ReplayInput, error) {
	t := tracking{at: r.at, offset: r.offset, drift: r.drift}
	a := t.aligned(from, media.LiveRate) * ingest.Clock / media.LiveRate
	b := t.aligned(to, media.LiveRate) * ingest.Clock / media.LiveRate
	first, data, err := r.ring.Snapshot(r.epoch, a, b)
	if err != nil {
		return media.ReplayInput{}, fmt.Errorf("source %s: %w", r.id, err)
	}
	return media.ReplayInput{TS: data, SkipTicks: a - first, SpanTicks: b - a}, nil
}

// ExportReplay exports the most recently heard interval. The output directory
// must be new. Export runs independently of live mixing and never waits for
// more live input. Success publishes both the editable directory and its ZIP.
func (s *Session) ExportReplay(ctx context.Context, duration time.Duration, directory string) error {
	if duration < time.Second || duration > replayRetention {
		return fmt.Errorf("replay duration must be between 1 and %d seconds", replayRetention/time.Second)
	}
	if !s.replayMu.TryLock() {
		return errors.New("a replay export is already running")
	}
	defer s.replayMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	fps := s.opts.Settings.OutputFPS
	if fps == 0 {
		fps = config.Default().Settings.OutputFPS
	}
	if fps < 1 || fps > 120 {
		return fmt.Errorf("invalid replay frame rate %d", fps)
	}
	height := s.opts.Settings.OutputHeight
	if height == 0 {
		height = config.Default().Settings.OutputHeight
	}
	fps64 := int64(fps)
	frames := int64(duration) * fps64 / int64(time.Second)
	span := frames * media.LiveRate / fps64
	h := s.replay
	h.mu.Lock()
	end := h.at
	scenes := append([]replayScene(nil), h.scenes...)
	h.mu.Unlock()
	end = min(end, h.pcm.End())
	start := end - span
	if start < 0 {
		return errors.New("the requested replay has not played yet")
	}
	if len(scenes) == 0 || scenes[0].start > start {
		return errors.New("the requested replay has no retained picture at its start")
	}
	pcm := make([]float32, span*2)
	if !h.pcm.Read(start, pcm) {
		return errors.New("the requested replay audio is no longer retained")
	}
	output := media.ReplayBundle{FPS: fps, Height: height, TruePeakDB: s.opts.Settings.TruePeakDB, PCM: pcm}
	var firstFrame int64
	for i, sc := range scenes {
		if sc.start >= end {
			break
		}
		next := end
		if i+1 < len(scenes) {
			next = min(next, scenes[i+1].start)
		}
		if next <= start {
			continue
		}
		lastFrame := min(frames, ((next-start)*fps64+media.LiveRate/2)/media.LiveRate)
		count := lastFrame - firstFrame
		if count <= 0 {
			continue
		}
		from := max(start+firstFrame*media.LiveRate/fps64, sc.start) + sc.mediaOffset
		to := from + count*media.LiveRate/fps64
		main, err := sc.main.snapshot(from, to)
		if err != nil {
			return err
		}
		shot := media.ReplayShot{Source: sc.main.id, Start: firstFrame, Frames: count, Main: main}
		if sc.camera.ring != nil {
			camera, err := sc.camera.snapshot(from, to)
			if err != nil {
				return err
			}
			shot.Camera, shot.CameraSource, shot.Crop = &camera, sc.camera.id, sc.crop
		}
		output.Shots = append(output.Shots, shot)
		firstFrame = lastFrame
	}
	return media.WriteReplay(ctx, s.opts.FFmpeg, directory, output)
}
