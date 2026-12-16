package live

import (
	"context"
	"slices"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/ingest"
)

type acquisition struct {
	permit          *admission
	lane            *lane
	tracker         *align.StreamTracker
	version         uint64
	lastState       align.TrackState
	lastProbe       time.Time
	lastWide        time.Time
	visualAt        time.Time
	coarseAt        time.Time
	visualOffset    float64
	visualCandidate *clockHint
	visualSteps     int
}

type clockHint struct {
	permit   *admission
	source   *source
	lane     *lane
	sourceMS int64
	sec      int
	conf     float64
	ok       bool
	edge     bool
}

func (s *Session) align() {
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	tracks := make(map[*source]*acquisition)
	hints := make(chan clockHint, 1)
	var pending, hasRefHint, preciseReference bool
	var matchZero int64
	var lastReferenceTick time.Time
	var anchor *source
	var lastReference *admission
	var baseAdjust float64
	var version uint64
	for {
		select {
		case <-s.ctx.Done():
			return
		case hint := <-hints:
			pending = false
			a := tracks[hint.source]
			if a == nil || hint.lane != a.lane || hint.permit != a.permit || hint.source.admission.Load() != a.permit {
				continue
			}
			if hint.source == anchor && hint.ok && (hint.edge || !preciseReference || time.Since(lastReferenceTick) > 20*time.Second) {
				if current := anchor.track.Load(); current != nil {
					matchZero = current.timeline(hint.sourceMS*16)/16 - int64(hint.sec)*1000
					if !hint.edge {
						matchZero -= 500
					}
					preciseReference = hint.edge
					if hint.edge {
						lastReferenceTick = time.Now()
					}
					hasRefHint = true
				}
			}
			if hasRefHint && hint.source != anchor {
				wall := time.Since(s.start).Seconds()
				local := hint.sourceMS - a.lane.origin/16
				if hint.edge && preciseReference && time.Since(lastReferenceTick) <= 20*time.Second {
					s.event("visual_tick", "source", hint.source.profile.ID, "source_ms", hint.sourceMS, "match_sec", hint.sec, "confidence", hint.conf)
					if a.visualTick(wall, hint, local, matchZero) {
						version++
						a.version = version
						hint.source.track.Store(nil)
						s.event("tracking", "source", hint.source.profile.ID, "state", align.StateReacquiring, "reason", "visual-step", "step_jumps", a.visualSteps, "epoch", hint.lane.epoch)
					}
				} else {
					a.tracker.ObserveVisualClock(wall, local, hint.sec, hint.conf, matchZero, hint.ok)
					if hint.ok && hint.conf >= .72 {
						a.coarseAt = time.Now()
					}
				}
			}
		case <-ticker.C:
			now := time.Now()
			wall := time.Since(s.start).Seconds()
			at := s.elapsed(analysisRate)
			sources := s.snapshot()
			warm := s.warming.Load()
			if warm != nil && !slices.Contains(sources, warm) {
				sources = append(sources, warm)
			}
			available := make(map[*source]*lane)
			ids := make([]align.AnchorCandidate, 0, len(sources))
			for _, src := range sources {
				permit := src.admission.Load()
				if permit == nil || src.retired.Load() {
					delete(tracks, src)
					continue
				}
				b, ok := src.ring.Bounds()
				l := src.input.Load()
				if !ok || l == nil || l != permit.lane || b.Epoch != l.epoch || !b.Sealed && now.Sub(b.Arrival) > 2*time.Second || l.pcm.End() == 0 {
					if previous := src.track.Swap(nil); previous != nil {
						s.event("tracking", "source", src.profile.ID, "state", "DEGRADED", "reason", "transport")
						delete(tracks, src)
					}
					continue
				}
				available[src] = l
				a := tracks[src]
				if a == nil || a.lane != l || a.permit != permit {
					version++
					a = &acquisition{permit: permit, lane: l, tracker: newLiveTracker(src.profile.ID), version: version}
					tracks[src] = a
				}
				st := a.tracker.Status()
				if src == warm {
					continue
				}
				ids = append(ids, align.AnchorCandidate{CasterID: src.profile.ID, IsOfficial: src.profile.IsOfficial, Healthy: true, JitterMs: abs(st.LastResidualMs)})
			}
			current := ""
			if anchor != nil {
				current = anchor.profile.ID
			}
			nextID := align.SelectReferenceAnchor(ids, current)
			var next *source
			for _, src := range sources {
				if src != warm && available[src] != nil && src.profile.ID == nextID {
					next = src
					break
				}
			}
			ar := available[next]
			var refPermit *admission
			if ar != nil {
				refPermit = tracks[next].permit
			}
			if next != anchor || refPermit != lastReference {
				if next != nil {
					baseAdjust = 0
					if old := next.track.Load(); next.accepts(old) && old.lane == ar {
						baseAdjust = old.sourceSample(float64(at)) - float64(at) - float64(ar.origin)
					}
					for src, a := range tracks {
						if src == next {
							continue
						}
						version++
						a.version = version
						a.tracker = newLiveTracker(src.profile.ID)
						a.lastState = ""
						a.visualCandidate = nil
						a.visualAt = time.Time{}
						a.coarseAt = time.Time{}
						a.lastWide = time.Time{}
					}
					s.event("anchor", "source", next.profile.ID)
				}
				anchor, lastReference = next, refPermit
				hasRefHint, preciseReference = false, false
			}
			for src := range tracks {
				if available[src] == nil {
					delete(tracks, src)
				}
			}
			if anchor == nil {
				continue
			}
			reference := ar
			refOffset := float64(reference.origin) + baseAdjust
			end := min(at-analysisRate/5, reference.pcm.End()-int64(refOffset))
			for _, src := range sources {
				l := available[src]
				if l == nil || src.admission.Load() != tracks[src].permit || anchor.admission.Load() != tracks[anchor].permit {
					continue
				}
				a := tracks[src]
				st := a.tracker.Tick(wall)
				if src == anchor {
					st = align.TrackStatus{State: align.StateLocked, CasterID: src.profile.ID}
				} else {
					if observation := a.findAudio(tracks[anchor].permit, int64(refOffset), end, now, wall); observation.Valid {
						st = a.tracker.ObserveAudio(wall, observation)
					}
				}
				if a.lastState != st.State {
					if a.lastState == align.StateLocked {
						version++
						a.version = version
					}
					s.event("tracking", "source", src.profile.ID, "state", st.State, "offset_ms", st.OffsetMs, "step_jumps", st.StepJumps+a.visualSteps, "epoch", l.epoch)
					a.lastState = st.State
				}
				offset := float64(l.origin) + a.tracker.PredictOffsetMs(wall)*16
				drift := st.DriftPPM / 1e6
				if src == anchor {
					offset = refOffset
					drift = 0
				}
				s.mu.RLock()
				if src.admission.Load() == a.permit && anchor.admission.Load() == tracks[anchor].permit {
					src.track.Store(&tracking{a.permit, l, a.version, offset, drift, at, st, src == anchor})
				}
				s.mu.RUnlock()

			}
			if !pending && len(available) > 1 {
				var oldest *source
				for _, src := range sources {
					a := tracks[src]
					if available[src] == nil || now.Sub(a.lastProbe) < 3*time.Second {
						continue
					}
					if oldest == nil || a.lastProbe.Before(tracks[oldest].lastProbe) {
						oldest = src
					}
				}
				if oldest != nil {
					pending = true
					tracks[oldest].lastProbe = now
					permit := tracks[oldest].permit
					s.workers.Go(func() { s.probeClock(oldest, permit, hints) })
				}
			}
		}
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func to64(pcm []float32) []float64 {
	out := make([]float64, len(pcm))
	for i, v := range pcm {
		out[i] = float64(v)
	}
	return out
}

func (s *Session) probeClock(src *source, permit *admission, out chan<- clockHint) {
	l := permit.lane
	ctx, cancel := context.WithTimeout(s.ctx, 1500*time.Millisecond)
	defer cancel()
	hint := clockHint{permit: permit, source: src, lane: l}
	defer func() {
		select {
		case out <- hint:
		case <-s.ctx.Done():
		}
	}()
	b, ok := src.ring.Bounds()
	if !ok || b.Epoch != l.epoch {
		return
	}
	start := max(b.Start, b.End-2*ingest.Clock, permit.first*ingest.Clock/analysisRate)
	reader, err := src.ring.Open(ctx, l.epoch, start)
	if err != nil {
		return
	}
	previous := -1
	var previousPTS int64
	_ = ingest.DecodeVideo(ctx, s.opts.FFmpeg, reader, false, false, func(frame ingest.Frame) bool {
		if src.admission.Load() != permit {
			return false
		}
		if frame.PTS < start {
			return true
		}
		if previousPTS != 0 && frame.PTS-previousPTS < ingest.Clock/15 {
			return true
		}
		image := frame.Image
		sec, confidence, ok := align.ReadLiveKPLClock(image.Planes[0], image.Width, image.Height, image.Strides[0], image.FullRange)
		if ok {
			hint.sec, hint.conf, hint.ok = sec, confidence, true
			hint.sourceMS = frame.PTS / 90
			hint.edge = previous >= 0 && sec == previous+1 && frame.PTS-previousPTS <= ingest.Clock/8
			previous, previousPTS = sec, frame.PTS
		}
		return !hint.edge && frame.PTS < b.End
	})
}

func newLiveTracker(id string) *align.StreamTracker {
	cfg := align.DefaultTrackerConfig()
	cfg.AcquireMaxGapSec = 18
	cfg.DegradeTimeoutSec = 20
	cfg.LockToleranceMs = 80
	return align.NewStreamTracker(id, cfg)
}

func (a *acquisition) visualTick(wall float64, h clockHint, local, referenceZero int64) bool {
	if h.conf < .72 {
		return false
	}
	reacquire := false
	offset := float64(local - int64(h.sec)*1000 - referenceZero)
	state := a.tracker.Status()
	if state.State == align.StateLocked && abs(offset-a.tracker.PredictOffsetMs(wall)) > 250 {
		old := a.visualCandidate
		if old == nil || old.sec == h.sec || abs(a.visualOffset-offset) > 100 {
			a.visualCandidate = &h
			a.visualOffset = offset
			a.visualAt = time.Now()
			return false
		}
		// The frozen tracker deliberately rejects a visual outlier while
		// audio-locked. Two distinct agreeing edges justify a live reacquire.
		a.tracker = newLiveTracker(state.CasterID)
		a.visualSteps += state.StepJumps + 1
		a.tracker.ObserveVisualTick(wall-.001, old.sourceMS-a.lane.origin/16, old.sec, old.conf,
			old.sourceMS-a.lane.origin/16-int64(old.sec)*1000-int64(a.visualOffset))
		a.lastState = align.StateReacquiring
		reacquire = true
	}
	a.visualCandidate = nil
	a.visualAt = time.Now()
	a.visualOffset = offset
	a.tracker.ObserveVisualTick(wall, local, h.sec, h.conf, referenceZero)
	return reacquire
}

func (a *acquisition) findAudio(ref *admission, refOffset, end int64, now time.Time, wall float64) align.AudioLagObservation {
	st := a.tracker.Status()
	center := a.tracker.PredictOffsetMs(wall)
	hasCoarse := st.HasCoarseVisual && now.Sub(a.coarseAt) < 10*time.Second
	hasVisual := now.Sub(a.visualAt) < 8*time.Second
	hasHint := hasCoarse || hasVisual
	hint := st.CoarseVisualOffsetMs
	if hasVisual {
		hint = a.visualOffset
	}
	if st.State != align.StateLocked && hasHint {
		center = hint
	}
	if st.State == align.StateLocked || hasHint {
		radius := .18
		if st.State != align.StateLocked {
			radius = .8
		}
		obs, _ := searchAdmittedAudio(ref, a.permit, refOffset, end, center, radius)
		if obs.Valid {
			return obs
		}
	}
	if now.Sub(a.lastWide) < 1500*time.Millisecond {
		return align.AudioLagObservation{}
	}
	a.lastWide = now
	obs, coherence := searchAdmittedAudio(ref, a.permit, refOffset, end, center, 15)
	if !obs.Valid {
		return obs
	}
	if st.State != align.StateLocked && hasHint && abs(obs.OffsetMs-hint) > 850 {
		obs.Valid = false
	}
	if st.VisualAnchored && now.Sub(a.visualAt) < 8*time.Second && abs(obs.OffsetMs-a.visualOffset) > 250 && coherence < .35 {
		obs.Valid = false
	}
	return obs
}

func searchAdmittedAudio(reference, signal *admission, refOffset, end int64, centerMS, radiusSec float64) (align.AudioLagObservation, float64) {
	ref, sig := reference.lane, signal.lane
	refFirst, sigFirst := max(ref.pcm.First(), reference.first), max(sig.pcm.First(), signal.first)
	sigOffset := sig.origin + int64(centerMS*16)
	end = min(end, sig.pcm.End()-sigOffset)
	const recent = 3 * analysisRate
	start := end - recent
	if start+refOffset < refFirst || start+sigOffset < sigFirst {
		return align.AudioLagObservation{}, 0
	}
	extra := int64(radiusSec * analysisRate)
	best := align.AudioLagObservation{}
	var bestScore float64
	for _, pair := range [][2]int64{{-extra, 0}, {0, -extra}} {
		r0 := max(start+refOffset+pair[0], refFirst)
		s0 := max(start+sigOffset+pair[1], sigFirst)
		r := make([]float32, end+refOffset-r0)
		v := make([]float32, end+sigOffset-s0)
		if !ref.pcm.Read(r0, r) || !sig.pcm.Read(s0, v) {
			continue
		}
		obs, score := align.MatchLiveAudio(to64(r), to64(v), analysisRate)
		if obs.Valid && score > bestScore {
			obs.OffsetMs += float64(s0-r0+refOffset-sig.origin) / 16
			if abs(obs.OffsetMs-centerMS) <= radiusSec*1000+20 {
				best, bestScore = obs, score
			}
		}
	}
	return best, bestScore
}
