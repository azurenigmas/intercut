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

const (
	replayRetention    = 60 * time.Second
	replayMaxHighlight = 45 * time.Second
)

// replaySource is the frozen source mapping for one visual layer. qual is the
// lightweight qualification token captured from the slot's actual tracking
// permit at presentation time; it never references the source and can never
// inherit a later re-admission.
type replaySource struct {
	ring   *ingest.Ring
	id     string
	epoch  uint64
	at     int64
	offset float64
	drift  float64
	qual   *qualification
}

type replayScene struct {
	// start and end delimit the half-open programme sample range covered by
	// this scene. An end of zero means the scene is open until h.at.
	start       int64
	end         int64
	mediaOffset int64
	main        replaySource
	camera      replaySource
	crop        config.CameraCrop
}

// replayCut records a committed audio cut centre for highlight markers.
type replayCut struct {
	sample int64
	id     uint64
	reason string
}

// replayTrunc remembers one visual/PCM truncation at an output reset. Frozen
// highlight exports use it to detect a reset that cuts their already-copied
// interval without treating normal retention roll-out as a revocation.
type replayTrunc struct {
	seq uint64
	at  int64
}

type replayHistory struct {
	mu       sync.Mutex
	scenes   []replayScene
	at       int64
	pcm      *replayPCM
	cuts     []replayCut
	truncSeq uint64
	truncs   []replayTrunc
}

// replayPCM wraps the programme PCM buffer so that truncating the audio at a
// new output generation also closes the matching picture coverage. Program
// code keeps using Add/Read/End/First/Truncate unchanged.
type replayPCM struct {
	*ingest.PCMBuffer
	h *replayHistory
}

func (p *replayPCM) Truncate(at int64) {
	p.PCMBuffer.Truncate(at)
	if p.h != nil {
		p.h.truncateVisual(at)
	}
}

func newReplayHistory() *replayHistory {
	// The audio device can already be holding material ahead of the
	// audible cursor when a user requests the full replay window.
	const audioRetention = replayRetention + 5*time.Second
	h := &replayHistory{}
	h.pcm = &replayPCM{PCMBuffer: ingest.NewPCMBuffer(2, int64(audioRetention/time.Second)*media.LiveRate), h: h}
	return h
}

func newReplaySource(v *slot) replaySource {
	if v == nil {
		return replaySource{}
	}
	return replaySource{ring: v.source.ring, id: v.source.profile.ID, epoch: v.track.lane.epoch,
		at: v.track.at, offset: v.track.offset, drift: v.track.drift,
		qual: v.track.qualification()}
}

// qualified reports whether the tracking qualification token captured with
// this layer is still valid. Revocation and re-admission both invalidate it
// immediately; a current admission can never stand in for the frozen token.
func (r replaySource) qualified() bool {
	if r.ring == nil {
		return true
	}
	return r.qual != nil && r.qual.valid()
}

func sameReplayLayers(a, b replayScene) bool {
	return a.mediaOffset == b.mediaOffset && a.main == b.main && a.camera == b.camera && a.crop == b.crop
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
		last := &h.scenes[n-1]
		if sameReplayLayers(*last, entry) && (last.end == 0 || last.end == at) {
			// Same layer stack and contiguous coverage: keep extending.
			last.end = 0
			return
		}
		if at == last.start {
			h.scenes = h.scenes[:n-1]
		} else if last.end == 0 {
			last.end = at
		}
	}
	entry.start = at
	h.scenes = append(h.scenes, entry)
}

// truncateVisual freezes the replay history at a new output generation's heard
// point. Scenes starting at or after at are discarded, the coverage upper
// bound is truncated and the retained tail is closed at at so old picture can
// never be stretched into a later gap. Repeated calls at the same point are
// idempotent.
func (h *replayHistory) truncateVisual(at int64) {
	if at < 0 {
		at = 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.truncSeq++
	h.truncs = append(h.truncs, replayTrunc{seq: h.truncSeq, at: at})
	if len(h.truncs) > 256 {
		copy(h.truncs, h.truncs[len(h.truncs)-256:])
		h.truncs = h.truncs[:256]
	}
	n := 0
	for n < len(h.scenes) && h.scenes[n].start < at {
		n++
	}
	if n < len(h.scenes) {
		for i := n; i < len(h.scenes); i++ {
			h.scenes[i] = replayScene{}
		}
		h.scenes = h.scenes[:n]
	}
	if h.at > at {
		h.at = at
	}
	if len(h.scenes) > 0 {
		last := &h.scenes[len(h.scenes)-1]
		upper := min(h.at, at)
		if last.end == 0 || last.end > upper {
			last.end = upper
		}
	}
	cn := 0
	for cn < len(h.cuts) && h.cuts[cn].sample < at {
		cn++
	}
	if cn < len(h.cuts) {
		for i := cn; i < len(h.cuts); i++ {
			h.cuts[i] = replayCut{}
		}
		h.cuts = h.cuts[:cn]
	}
}

// coversReplay reports whether both picture and programme PCM are continuously
// retained for the half-open range [start, end).
// truncatedSince reports whether an output reset after snapshotSeq truncated
// the frozen half-open interval ending at end. Resets at or after end leave
// the interval intact; normal retention roll-out is not recorded here.
func (h *replayHistory) truncatedSince(seq uint64, end int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.truncSeq <= seq {
		return false
	}
	if len(h.truncs) == 0 {
		return true
	}
	earliest := h.truncSeq - uint64(len(h.truncs)) + 1
	if earliest > seq+1 {
		// Journal entries after the snapshot were already dropped.
		return true
	}
	for _, ev := range h.truncs {
		if ev.seq > seq && ev.at < end {
			return true
		}
	}
	return false
}

func (h *replayHistory) coversReplay(start, end int64) bool {
	if start < 0 || end <= start {
		return false
	}
	h.mu.Lock()
	at := h.at
	scenes := append([]replayScene(nil), h.scenes...)
	h.mu.Unlock()
	if ok, _ := replayScenesCover(scenes, at, start, end); !ok {
		return false
	}
	return replayPCMCovers(h.pcm, start, end)
}

func replayPCMCovers(pcm *replayPCM, start, end int64) bool {
	if pcm == nil {
		return false
	}
	if pcm.First() > start || pcm.End() < end {
		return false
	}
	const chunk = 4096
	scratch := make([]float32, chunk*2)
	for at := start; at < end; {
		n := min(int64(chunk), end-at)
		if !pcm.Read(at, scratch[:n*2]) {
			return false
		}
		at += n
	}
	return true
}

// replayScenesCover verifies contiguous picture coverage for [start, end).
func replayScenesCover(scenes []replayScene, at, start, end int64) (bool, string) {
	if len(scenes) == 0 {
		return false, "the requested replay has no retained picture"
	}
	if end > at {
		return false, "the requested replay has not been pictured up to its end"
	}
	cursor := start
	covered := false
	for _, sc := range scenes {
		scEnd := sc.end
		if scEnd == 0 {
			scEnd = at
		}
		if scEnd <= cursor {
			continue
		}
		if sc.start > cursor {
			if !covered {
				return false, "the requested replay has no retained picture at its start"
			}
			return false, "the requested replay has a picture gap inside the range"
		}
		covered = true
		cursor = min(scEnd, end)
		if cursor >= end {
			return true, ""
		}
	}
	if !covered {
		return false, "the requested replay has no retained picture at its start"
	}
	return false, "the requested replay has a picture gap inside the range"
}

// addCut records a committed audio cut centre for highlight markers. Callers
// pass the audio centre sample C (absolute programme samples), cut id and
// director reason code. Out-of-order or earlier calls are ignored.
func (h *replayHistory) addCut(sample int64, id uint64, reason string) {
	if sample < 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.cuts); n > 0 {
		last := &h.cuts[n-1]
		if last.sample == sample {
			if last.id == 0 && id != 0 {
				last.id = id
			}
			if last.reason == "" && reason != "" {
				last.reason = reason
			}
			return
		}
		if last.sample > sample {
			return
		}
	}
	h.cuts = append(h.cuts, replayCut{sample: sample, id: id, reason: reason})
	cutoff := sample - int64(replayRetention/time.Second+10)*media.LiveRate
	for len(h.cuts) > 0 && h.cuts[0].sample < cutoff {
		h.cuts[0] = replayCut{}
		h.cuts = h.cuts[1:]
	}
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

var (
	errReplayBusy             = errors.New("a replay export is already running")
	errReplayMaterial         = errors.New("replay material is unavailable")
	errHighlightAuthorization = errors.New("highlight publication is not authorized")
)

// ErrReplayBusy reports that another replay or highlight export is already
// running. It is exported so the UI can classify the failure.
var ErrReplayBusy = errReplayBusy

// replayFormat returns the configured output frame rate and height with the
// same defaults and validation as the original replay export.
func (s *Session) replayFormat() (int, int, error) {
	fps := s.opts.Settings.OutputFPS
	if fps == 0 {
		fps = config.Default().Settings.OutputFPS
	}
	if fps < 1 || fps > 120 {
		return 0, 0, fmt.Errorf("invalid replay frame rate %d", fps)
	}
	height := s.opts.Settings.OutputHeight
	if height == 0 {
		height = config.Default().Settings.OutputHeight
	}
	return fps, height, nil
}

// replayRenderSpec is the shared snapshot/render request for every export
// path. start/end are programme samples, frames is the exact output frame
// count and span = floor(frames*48000/fps) = end-start.
type replayRenderSpec struct {
	start, end   int64
	frames, span int64
	fps, height  int
	meta         *media.ReplayExportMeta
	markers      []media.ReplayMarker
	qualify      bool
	authorize    func() error
}

// ExportReplay exports the most recently heard interval. The output directory
// must be new. Export runs independently of live mixing and never waits for
// more live input. Success publishes both the editable directory and its ZIP.
func (s *Session) ExportReplay(ctx context.Context, duration time.Duration, directory string) error {
	if duration < time.Second || duration > replayRetention {
		return fmt.Errorf("replay duration must be between 1 and %d seconds", replayRetention/time.Second)
	}
	if !s.replayMu.TryLock() {
		return errReplayBusy
	}
	defer s.replayMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	fps, height, err := s.replayFormat()
	if err != nil {
		return err
	}
	frames := int64(duration) * int64(fps) / int64(time.Second)
	span := frames * media.LiveRate / int64(fps)
	h := s.replay
	if h == nil {
		return errors.New("replay history is not available")
	}
	h.mu.Lock()
	end := h.at
	h.mu.Unlock()
	end = min(end, h.pcm.End())
	start := end - span
	if start < 0 {
		return errors.New("the requested replay has not played yet")
	}
	spec := replayRenderSpec{start: start, end: end, frames: frames, span: span, fps: fps, height: height}
	return s.exportReplayLocked(ctx, spec, directory)
}

// ExportReplayRange exports an explicit heard sample range. It never moves the
// requested range to the latest edge: the range must be non-empty, at least
// one second and at most sixty seconds of programme samples. The actual export
// ends exactly at endHeard and starts at endHeard-span for a whole frame count.
func (s *Session) ExportReplayRange(ctx context.Context, startHeard, endHeard int64, directory string) error {
	if startHeard < 0 || endHeard <= startHeard {
		return errors.New("replay range must satisfy 0 <= start < end")
	}
	width := endHeard - startHeard
	if width < media.LiveRate || width > int64(replayRetention/time.Second)*media.LiveRate {
		return fmt.Errorf("replay range must span 1 to %d seconds", replayRetention/time.Second)
	}
	if !s.replayMu.TryLock() {
		return errReplayBusy
	}
	defer s.replayMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	fps, height, err := s.replayFormat()
	if err != nil {
		return err
	}
	frames := width * int64(fps) / media.LiveRate
	if frames < 1 {
		return errors.New("replay range is shorter than one frame")
	}
	span := frames * media.LiveRate / int64(fps)
	start := endHeard - span
	spec := replayRenderSpec{start: start, end: endHeard, frames: frames, span: span, fps: fps, height: height}
	return s.exportReplayLocked(ctx, spec, directory)
}

// exportReplayLocked is the shared range snapshot and render implementation.
// Callers hold s.replayMu once at their outermost entry point.
func (s *Session) exportReplayLocked(ctx context.Context, spec replayRenderSpec, directory string) error {
	h := s.replay
	if h == nil {
		return errors.New("replay history is not available")
	}
	if spec.start < 0 || spec.end <= spec.start || spec.end-spec.start != spec.span {
		return errors.New("invalid replay range")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	h.mu.Lock()
	at := h.at
	scenes := append([]replayScene(nil), h.scenes...)
	truncSeq := h.truncSeq
	h.mu.Unlock()
	if ok, reason := replayScenesCover(scenes, at, spec.start, spec.end); !ok {
		if spec.qualify {
			return fmt.Errorf("%w: %s", errReplayMaterial, reason)
		}
		return errors.New(reason)
	}
	pcm := make([]float32, spec.span*2)
	if !h.pcm.Read(spec.start, pcm) {
		if spec.qualify {
			return fmt.Errorf("%w: the requested replay audio is no longer retained", errReplayMaterial)
		}
		return errors.New("the requested replay audio is no longer retained")
	}
	output := media.ReplayBundle{FPS: spec.fps, Height: spec.height, TruePeakDB: s.opts.Settings.TruePeakDB,
		PCM: pcm, Meta: spec.meta, Markers: spec.markers, Authorize: spec.authorize}
	var frozenQuals []*qualification
	var firstFrame int64
	fps64 := int64(spec.fps)
	for i, sc := range scenes {
		if sc.start >= spec.end {
			break
		}
		next := spec.end
		if i+1 < len(scenes) {
			next = min(next, scenes[i+1].start)
		}
		if next <= spec.start {
			continue
		}
		lastFrame := min(spec.frames, ((next-spec.start)*fps64+media.LiveRate/2)/media.LiveRate)
		count := lastFrame - firstFrame
		if count <= 0 {
			continue
		}
		if spec.qualify {
			if !sc.main.qualified() {
				return fmt.Errorf("%w: main picture source %s is no longer eligible", errReplayMaterial, sc.main.id)
			}
			if sc.camera.ring != nil && !sc.camera.qualified() {
				return fmt.Errorf("%w: camera source %s is no longer eligible", errReplayMaterial, sc.camera.id)
			}
			frozenQuals = append(frozenQuals, sc.main.qual)
			if sc.camera.ring != nil {
				frozenQuals = append(frozenQuals, sc.camera.qual)
			}
		}
		from := max(spec.start+firstFrame*media.LiveRate/fps64, sc.start) + sc.mediaOffset
		to := from + count*media.LiveRate/fps64
		main, err := sc.main.snapshot(from, to)
		if err != nil {
			if spec.qualify {
				return fmt.Errorf("%w: main picture %v", errReplayMaterial, err)
			}
			return err
		}
		shot := media.ReplayShot{Source: sc.main.id, Start: firstFrame, Frames: count, Main: main}
		if sc.camera.ring != nil {
			camera, err := sc.camera.snapshot(from, to)
			if err != nil {
				if spec.qualify {
					return fmt.Errorf("%w: camera %v", errReplayMaterial, err)
				}
				return err
			}
			shot.Camera, shot.CameraSource, shot.Crop = &camera, sc.camera.id, sc.crop
		}
		output.Shots = append(output.Shots, shot)
		firstFrame = lastFrame
	}
	if firstFrame != spec.frames {
		if spec.qualify {
			return fmt.Errorf("%w: the requested replay has no retained picture for every frame", errReplayMaterial)
		}
		return errors.New("the requested replay has no retained picture for every frame")
	}
	if spec.qualify {
		authorize := spec.authorize
		start, end := spec.start, spec.end
		quals := append([]*qualification(nil), frozenQuals...)
		output.Authorize = func() error {
			if authorize != nil {
				if err := authorize(); err != nil {
					return err
				}
			}
			for _, q := range quals {
				if q == nil || !q.valid() {
					return fmt.Errorf("%w: a frozen picture qualification is no longer valid", errHighlightAuthorization)
				}
			}
			if !s.audioRangeAllowed(start, end) {
				return fmt.Errorf("%w: audio range or crossfade is no longer certified", errHighlightAuthorization)
			}
			if h.truncatedSince(truncSeq, end) {
				return fmt.Errorf("%w: replay range was truncated by an output reset", errHighlightAuthorization)
			}
			return nil
		}
	}
	return media.WriteReplay(ctx, s.opts.FFmpeg, directory, output)
}
