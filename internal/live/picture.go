package live

import (
	"context"
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/pip"
)

type slot struct {
	source             *source
	track              *tracking
	stop               context.CancelFunc
	audio              *ingest.PCMBuffer
	video              chan ingest.Frame
	videoAt            int64
	videoThrough       atomic.Int64
	videoReady, failed atomic.Bool
	stopVideo          context.CancelFunc
	frame              ingest.Frame // protected by Session.presentMu
	next               *ingest.Frame
	pip                cameraTracker // protected by Session.presentMu
}

type scene struct {
	start int64 // output samples
	media int64 // media sample at the start of this scene
	slot  *slot
}

type pictureStudio struct {
	main     *slot
	next     *slot
	nextAt   int64
	timeline int64
	shown    visual
}

type visual struct {
	main, camera *slot
	crop         config.CameraCrop
	mediaOffset  int64
}

func (s *Session) openSlot(src *source, t *tracking, at int64) *slot {
	ctx, cancel := context.WithCancel(s.ctx)
	v := &slot{source: src, track: t, stop: cancel, audio: ingest.NewPCMBuffer(2, 120*media.LiveRate), video: make(chan ingest.Frame, 18)}
	from := v.ticks(at)
	v.videoAt = from
	pcm, err := src.ring.Open(ctx, t.lane.epoch, v.ticks(at-media.LiveFade))
	if err != nil {
		cancel()
		return nil
	}
	_, err = src.ring.Open(ctx, t.lane.epoch, from)
	if err != nil {
		cancel()
		return nil
	}
	s.workers.Go(func() {
		err := ingest.DecodeAudio(ctx, s.opts.FFmpeg, pcm, media.LiveRate, 2, func(p ingest.PCM) bool { v.audio.Add(p); return true })
		if err != nil && ctx.Err() == nil {
			v.failed.Store(true)
			s.sourceError(src, "stereo", err)
		}
	})
	return v
}

// A pending slot is private to the programme until addScene publishes it.
// Decode around the actual video seam (also for J-cuts), not the audio lead.
func (p *programme) prewarm(n *transition) {
	if n.delay == 0 {
		return
	}
	n.slot.videoAt = n.slot.ticks(n.newAt + n.videoAt - n.oldAt)
	p.session.warmPicture(n.slot)
}

// After publication warmPicture is serialized by presentMu.
func (s *Session) warmPicture(v *slot) {
	if v.stopVideo != nil || s.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	v.stopVideo = cancel
	visual, err := v.source.ring.Open(ctx, v.track.lane.epoch, v.videoAt)
	if err != nil {
		cancel()
		v.failed.Store(true)
		s.sourceError(v.source, "D3D11VA", err)
		return
	}
	s.workers.Go(func() {
		defer close(v.video)
		nextProbe := v.videoAt
		var gray []byte
		var emitted bool
		yield := func(f ingest.Frame) bool {
			if f.PTS < v.videoAt-ingest.Clock/15 {
				return true
			}
			// Solo playback already decodes the live edge. Long GOPs must
			// not delay admission until the next keyframe. Never sample a
			// delayed director slot or a buffered seek as live evidence.
			if v.track.permit == nil && f.PTS >= nextProbe && f.Image != nil && ctx.Err() == nil {
				nextProbe = f.PTS + ingest.Clock
				b, ok := v.source.ring.Bounds()
				if ok && b.Epoch == v.track.lane.epoch && b.End-f.PTS <= 2*ingest.Clock && time.Since(b.Arrival) < 2*time.Second {
					if gray == nil {
						gray = make([]byte, content.Width*content.Height)
					}
					im := f.Image
					s.inspectFrame(v.source, v.track.lane, f.PTS, gray, luma{im.Planes[0], im.Width, im.Height, im.Strides[0], im.FullRange})
				}
			}
			select {
			case <-ctx.Done():
				return false
			case v.video <- f:
				emitted = true
				v.videoThrough.Store(f.PTS)
				if f.Image != nil && f.PTS <= v.videoAt {
					v.videoReady.Store(true)
				}
				return true
			}
		}
		hardware := !s.noHWDecode.Load()
		err := ingest.DecodeVideo(ctx, s.opts.FFmpeg, visual, hardware, false, yield)
		if err != nil && hardware && !emitted && ctx.Err() == nil {
			// Fall back to software decoding when D3D11VA is unavailable
			// (headless VMs, remote desktop, unsupported drivers or codecs).
			s.noHWDecode.Store(true)
			hardware = false
			s.event("video_fallback", "source", v.source.profile.ID, "from", "D3D11VA", "to", "software", "message", err.Error())
			if swCursor, openErr := v.source.ring.Open(ctx, v.track.lane.epoch, v.videoAt); openErr == nil {
				err = ingest.DecodeVideo(ctx, s.opts.FFmpeg, swCursor, false, false, yield)
			} else {
				err = openErr
			}
		}
		if err != nil && ctx.Err() == nil {
			v.failed.Store(true)
			stage := "D3D11VA"
			if !hardware {
				stage = "software"
			}
			s.sourceError(v.source, stage, err)
		}
	})
}

func (v *slot) ticks(at int64) int64 {
	return v.track.aligned(at, media.LiveRate) * ingest.Clock / media.LiveRate
}
func (v *slot) read(at int64, dst []float32) bool {
	t := v.track
	if t.drift == 0 {
		return v.audio.Read(t.aligned(at, media.LiveRate), dst)
	}
	// Phase follows absolute output samples, including non-block-aligned fades.
	// Rounding each block independently duplicates or drops whole stereo frames.
	start := t.sourceSample(float64(at)/3) * 3
	first := int64(math.Floor(start))
	step := 1 + t.drift
	frames := len(dst) / 2
	count := int(math.Floor(start-float64(first)+float64(frames-1)*step)) + 2
	data := make([]float32, count*2)
	if !v.audio.Read(first, data) {
		return false
	}
	for i := range frames {
		pos := start - float64(first) + float64(i)*step
		j := int(pos)
		f := float32(pos - float64(j))
		for c := range 2 {
			k := 2*j + c
			dst[2*i+c] = data[k] + f*(data[k+2]-data[k])
		}
	}
	return true
}

func (s *Session) addScene(sc scene, direct bool) {
	s.presentMu.Lock()
	defer s.presentMu.Unlock()
	for len(s.scenes) > 0 && s.scenes[len(s.scenes)-1].start >= sc.start {
		index := len(s.scenes) - 1
		if old := s.scenes[index].slot; old != nil && old != sc.slot && old.stopVideo != nil {
			old.stopVideo()
		}
		s.scenes[index] = scene{}
		s.scenes = s.scenes[:index]
	}
	s.scenes = append(s.scenes, sc)
	// Source removal can race the openSlot started on the previous snapshot.
	if sc.slot != nil && sc.slot.source.retired.Load() {
		s.requestRefreshLocked()
	}
	if direct {
		s.warmPicture(sc.slot)
	}
}

// SetVisualMode changes the presentation mode without restarting audio or ingest.
func (s *Session) SetVisualMode(mode config.VisualMode) {
	if mode != config.ModePiP {
		mode = config.ModeSwitch
	}
	s.presentMu.Lock()
	defer s.presentMu.Unlock()
	if s.opts.Settings.VisualMode == mode {
		return
	}
	s.opts.Settings.VisualMode = mode
	if mode == config.ModeSwitch {
		for _, v := range []*slot{s.studio.main, s.studio.next} {
			if v != nil && v.stopVideo != nil {
				v.stopVideo()
			}
		}
		s.studio.main, s.studio.next = nil, nil
	}
}

// Picture selects the last frame at or before the position MyGo reports as
// heard. No source ring or device queue latency is subtracted a second time.
func (s *Session) Picture(position time.Duration) (Presentation, bool) {
	return s.picture(0, media.SamplesAt(position, media.LiveRate), false)
}

// PictureForGeneration renders only while the caller still owns the current
// output generation. A stale callback neither writes the heard cursor nor
// returns a frame, and the generation check is serialised with the progress
// update under presentMu so a reset can never interleave with it.
func (s *Session) PictureForGeneration(generation uint64, position time.Duration) (Presentation, bool) {
	return s.picture(generation, media.SamplesAt(position, media.LiveRate), true)
}

func (s *Session) picture(generation uint64, at int64, guarded bool) (Presentation, bool) {
	s.presentMu.Lock()
	defer s.presentMu.Unlock()
	if guarded {
		if generation != s.generation.Load() {
			return Presentation{}, false
		}
		// Never bank progress against future PCM. If the reader raced
		// publication, the next report will pick up the newly sent block.
		at = max(s.heard.Load(), min(at, s.emittedTo.Load()))
	}
	s.heard.Store(at)
	for len(s.scenes) > 1 && s.scenes[1].start <= at {
		if old := s.scenes[0].slot; old != nil && old.stopVideo != nil {
			old.stopVideo()
		}
		s.scenes[0] = scene{}
		s.scenes = s.scenes[1:]
	}
	if len(s.scenes) == 0 || s.scenes[0].start > at {
		return Presentation{}, false
	}
	sc := s.scenes[0]
	if sc.slot == nil {
		return Presentation{}, false
	}
	v := sc.slot
	if !s.permittedSlot(v) {
		return Presentation{}, false
	}
	s.setActiveSource(v.source.profile.ID)
	timeline := sc.media + at - sc.start
	layers := visual{main: v, mediaOffset: sc.media - sc.start}
	var camera ingest.Frame
	var panel image.Rectangle
	changed := false
	if s.opts.Settings.VisualMode == config.ModePiP && v.source.accepts(v.track) {
		if official, updated := s.studioPicture(v, timeline); official != nil {
			layers.main = official
			changed = updated
			s.warmPicture(v)
			var cameraChanged bool
			camera, cameraChanged = v.pictureAt(v.ticks(timeline))
			if camera.Image != nil && v.ticks(timeline)-camera.PTS <= ingest.Clock/4 {
				panel = v.pip.update(s, camera, v.source.meta().Camera)
				if !panel.Empty() {
					changed = changed || cameraChanged
				}
			}
		}
	}
	if len(s.scenes) > 1 && s.scenes[1].start <= at+media.LiveRate {
		upcoming := s.scenes[1]
		next := upcoming.slot
		if next != nil && s.permittedSlot(next) && (layers.main == v || next.source.profile.IsOfficial || next.source.meta().Camera != nil) {
			s.warmPicture(next)
		}
		if s.opts.Settings.VisualMode == config.ModePiP && next != nil && next.source.accepts(next.track) && !next.source.profile.IsOfficial &&
			(s.studio.main == nil || s.studio.timeline+upcoming.start-at != upcoming.media) {
			s.prepareStudio(upcoming)
		}
	} else if s.studio.next != nil {
		if s.studio.next.stopVideo != nil {
			s.studio.next.stopVideo()
		}
		s.studio.next = nil
	}
	main := layers.main
	s.warmPicture(main)
	target := main.ticks(timeline)
	frame, mainChanged := main.pictureAt(target)
	if frame.Image == nil {
		return Presentation{}, false
	}
	// Bake a single fixed overlay into the official frame. Passing a second
	// camera bitmap as well would draw it again at the UI's draggable anchor.
	if crop := pip.VerifiedCrop(frame.Image, camera.Image, panel); crop.Valid() {
		layers.camera, layers.crop = v, crop
		composite := pip.Composite(frame.Image, camera.Image, layers.crop)
		if composite == frame.Image {
			layers.camera, layers.crop = nil, config.CameraCrop{}
		}
		frame.Image = composite
	}
	if s.replay != nil {
		s.replay.addVisual(at, layers)
	}
	changed = changed || mainChanged || layers != s.studio.shown
	s.studio.shown = layers
	p := Presentation{Frame: frame, Source: v.source.profile.ID, PictureSource: main.source.profile.ID,
		Sample: at, TimelineMS: timeline * 1000 / media.LiveRate, LateMS: float64(target-frame.PTS) / 90}
	p.Composited = layers.camera != nil
	p.CameraMissing = s.opts.Settings.VisualMode == config.ModePiP && main.source.profile.IsOfficial && !v.source.profile.IsOfficial && !p.Composited
	return p, changed
}

func (s *Session) officialPictureSource(timeline int64) (*source, *tracking) {
	for _, src := range s.preferred() {
		if src.profile.IsOfficial && !src.retired.Load() {
			if t := src.track.Load(); usable(src, t, timeline) {
				return src, t
			}
		}
	}
	return nil, nil
}

func (s *Session) openPictureSlot(src *source, track *tracking, timeline int64) *slot {
	v := &slot{source: src, track: track, video: make(chan ingest.Frame, 18)}
	v.videoAt = v.ticks(timeline)
	s.warmPicture(v)
	return v
}

func (s *Session) prepareStudio(sc scene) {
	src, track := s.officialPictureSource(sc.media)
	if v := s.studio.next; v != nil {
		if s.studio.nextAt == sc.start && v.source == src && v.track.version == track.version {
			return
		}
		if v.stopVideo != nil {
			v.stopVideo()
		}
		s.studio.next = nil
	}
	if src != nil {
		s.studio.next = s.openPictureSlot(src, track, sc.media)
		s.studio.nextAt = sc.start
	}
}

// Keep the official decoder warmed through caster changes. A delay jump
// gets a second official decoder ready on the incoming scene's timebase.
func (s *Session) studioPicture(active *slot, timeline int64) (*slot, bool) {
	var src *source
	var track *tracking
	if !active.source.profile.IsOfficial {
		src, track = s.officialPictureSource(timeline)
	}
	old := s.studio.main
	if old != nil && (old.source != src || old.track.version != track.version ||
		timeline < s.studio.timeline || timeline-s.studio.timeline > media.LiveRate/2 ||
		abs(float64(old.ticks(timeline)-track.aligned(timeline, media.LiveRate)*ingest.Clock/media.LiveRate)) > ingest.Clock/10) {
		if old.stopVideo != nil {
			old.stopVideo()
		}
		s.studio.main = nil
	}
	if src == nil {
		return nil, false
	}
	if s.studio.main == nil {
		if v := s.studio.next; v != nil && s.studio.nextAt <= s.heard.Load() &&
			v.source == src && v.track.version == track.version && v.videoAt <= v.ticks(timeline) &&
			v.ticks(timeline)-v.videoAt < ingest.Clock/2 {
			s.studio.main = v
			s.studio.next = nil
		} else {
			s.studio.main = s.openPictureSlot(src, track, timeline)
		}
	}
	s.studio.timeline = timeline
	v := s.studio.main
	frame, changed := v.pictureAt(v.ticks(timeline))
	if frame.Image != nil && v.ticks(timeline)-frame.PTS <= ingest.Clock/4 {
		return v, changed
	}
	return nil, false
}

func (v *slot) pictureAt(target int64) (ingest.Frame, bool) {
	changed := false
	for {
		if v.next == nil {
			select {
			case f, ok := <-v.video:
				if !ok {
					return v.frame, changed
				}
				v.next = &f
			default:
				return v.frame, changed
			}
		}
		if v.next.PTS > target {
			return v.frame, changed
		}
		v.frame = *v.next
		v.next = nil
		changed = true
	}
}

type Presentation struct {
	Frame         ingest.Frame
	Source        string
	PictureSource string
	Sample        int64
	TimelineMS    int64 // aligned source time, including delay changes
	LateMS        float64
	Camera        *CameraPresentation
	CameraMissing bool
	Composited    bool
}

type CameraPresentation struct {
	Frame ingest.Frame
	Crop  config.CameraCrop
}

func (s *Session) RecordPresentation(p Presentation, delivered int64) {
	now := s.elapsed(1000)
	previous := s.lastPresent.Swap(now)
	gap := now - previous
	if previous > 0 && gap >= 250 {
		s.stalls.Add(1)
		if gap >= 1000 {
			s.freezes.Add(1)
		}
		s.event("presentation_gap", "source", p.Source, "gap_ms", gap)
	}
	if p.LateMS >= 250 || previous > 0 && gap >= 1000 {
		s.pressureUntil.Store(now + 2500)
	}
	fields := []any{"source", p.Source, "sample", p.Sample, "timeline_ms", p.TimelineMS,
		"pts", p.Frame.PTS, "late_ms", p.LateMS, "queued_samples", max(int64(0), delivered-p.Sample)}
	if p.PictureSource != p.Source || p.CameraMissing || p.Camera != nil {
		fields = append(fields, "picture_source", p.PictureSource, "camera_present", p.Camera != nil || p.Composited, "camera_missing", p.CameraMissing)
	}
	if s.meter != nil {
		if actual, ok := s.meter.position(time.Now()); ok {
			fields = append(fields, "device_error_ms", (actual-float64(p.Sample))/48+p.LateMS)
		}
	}
	s.event("present", fields...)
}
