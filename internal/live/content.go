package live

import (
	"context"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/kpl"
	"github.com/azurenigmas/intercut/internal/media"
)

// Identity, not just a boolean: an old track or queued cut must never become
// valid again after a non-match interval, even within the same TS epoch.
type admission struct {
	lane  *lane
	first int64 // first verified native sample at analysisRate
	qual  *qualification
}

func (src *source) accepts(t *tracking) bool {
	return t != nil && t.permit != nil && t.permit == src.admission.Load() && t.permit.lane == t.lane && !src.retired.Load()
}

// Caller holds Session.mu.
func (src *source) kind() content.Kind {
	if src.admission.Load() != nil {
		return content.Match
	}
	if src.detector.Kind == content.NonMatch {
		return content.NonMatch
	}
	return content.Unknown
}

func (s *Session) matchCountLocked() int {
	n := 0
	for _, src := range s.sources {
		if src.admission.Load() != nil {
			n++
		}
	}
	return n
}

func (s *Session) beginLane(ctx context.Context, src *source, l *lane) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || src.retired.Load() {
		return false
	}
	src.input.Store(l)
	s.clearContentLocked(src)
	return true
}

func (s *Session) endLane(src *source) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src.input.Store(nil)
	s.clearContentLocked(src)
}

func (s *Session) clearContentLocked(src *source) {
	src.detector = content.Detector{}
	src.evidence = content.Evidence{}
	src.lastProbe = time.Time{}
	src.lastProbePTS = 0
	src.previousPicture = content.Signature{}
	src.gameClock = gameClock{}
	if src.admission.Load() != nil {
		s.revokeLocked(src)
	}
}

func (s *Session) revokeLocked(src *source) {
	if a := src.admission.Load(); a != nil {
		a.qual.invalidate()
	}
	// Losing a source also ends the pairing context.
	s.addContextBoundaryAt(s.elapsed(analysisRate)/16, "revoke")
	src.admission.Store(nil)
	clear(src.references[:])
	src.track.Store(nil)
	src.speech.Store(nil)
	if s.sources[src.profile.ID] != src {
		return
	}
	s.telemetryMu.Lock()
	s.preview = nil
	active := s.activeSource
	s.telemetryMu.Unlock()
	// Preserve a direct viewer's chosen room. A delayed automatic cut
	// must never collapse a healthy match pool into that room's desktop.
	if (active == src.profile.ID || active == "" && src.profile.ID == s.focus) && src.kind() == content.NonMatch && (s.AppliedDelay() == 0 || s.matchCountLocked() == 0) {
		s.focus = src.profile.ID
	} else if s.focus == src.profile.ID {
		for _, c := range s.roster {
			if other := s.sources[c.ID]; other != nil && other.admission.Load() != nil {
				s.focus = c.ID
				if c.ID == active {
					break
				}
			}
		}
	}
	s.reconcileLocked()
}

func (s *Session) observeContent(src *source, l *lane, pts int64, e content.Evidence) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.canProbe(src, l, pts) {
		return
	}
	s.observeLocked(src, l, pts, e, time.Now())
}

// Both the keyframe reader and the direct player's decoder can supply
// evidence. A late or duplicate frame must not extend the permit's life.
func (s *Session) canProbe(src *source, l *lane, pts int64) bool {
	return l != nil && src.input.Load() == l && !src.retired.Load() && s.ctx.Err() == nil &&
		(src.lastProbe.IsZero() || pts-src.lastProbePTS >= ingest.Clock)
}

// boundaryTimelineMS maps an observed source PTS to the aligned session
// timeline. Without a locked tracking snapshot the current programme time is
// used as a conservative approximation.
func (s *Session) boundaryTimelineMS(src *source, l *lane, pts int64) int64 {
	native := pts * analysisRate / ingest.Clock
	if t := src.track.Load(); t != nil && src.accepts(t) && t.lane == l && t.status.EligibleForDirector() {
		return t.timeline(native) / 16
	}
	return s.elapsed(analysisRate) / 16
}

func (s *Session) observeLocked(src *source, l *lane, pts int64, e content.Evidence, now time.Time) {
	// Associate the boundary with the observed source PTS so a delayed
	// programme and late transcripts split at the real timeline position.
	s.noteContentBoundary(e, s.boundaryTimelineMS(src, l, pts))
	before := src.kind()
	src.lastProbe, src.lastProbePTS = now, pts
	src.evidence = e
	at := media.SampleTime(pts, ingest.Clock)
	kind := src.detector.Observe(at, e)
	if kind == before {
		return
	}
	if kind == content.Match {
		l.safety.Store(nil)
		src.admission.Store(&admission{l, media.SamplesAt(src.detector.Since, analysisRate), s.newQualificationLocked(src)})
		if s.sources[src.profile.ID] == src {
			s.reconcileLocked()
		}
	} else if before == content.Match {
		s.revokeLocked(src)
	}
	s.event("content", "source", src.profile.ID, "state", kind, "feature", e.Feature, "confidence", e.Score, "epoch", l.epoch, "pts", pts)
}

// Independent, cancellable reader. A failed worker restarts at the live
// edge, never reclassifies a backlog as fresh evidence.
func (s *Session) inspectContent(ctx context.Context, src *source, l *lane, first int64) {
	w, h := content.Width, content.Height
	var small []byte
	if l.room {
		// Preserve the clock digits for the existing alignment OCR.
		w, h = 2*w, 2*h
		small = make([]byte, content.Width*content.Height)
	}
	inspect := func(pts int64, plane []byte) {
		s.inspectFrame(src, l, pts, small, luma{plane, w, h, w, true})
	}
	probe, stop := context.WithCancel(ctx)
	reader, err := src.ring.Open(probe, l.epoch, first)
	if err == nil {
		timeout := time.AfterFunc(2*time.Second, stop)
		_ = ingest.DecodeThumbnails(probe, s.opts.FFmpeg, reader, w, h, func(pts int64, gray []byte) bool {
			timeout.Stop()
			b, ok := src.ring.Bounds()
			if !ok || b.Epoch != l.epoch || time.Since(b.Arrival) > 2*time.Second || b.End-pts > 2*ingest.Clock || probe.Err() != nil {
				return false
			}
			if pts >= first {
				inspect(pts, gray)
				first = pts + ingest.Clock
			}
			timeout.Reset(7 * time.Second)
			return true
		})
		timeout.Stop()
	}
	stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		pts, key := src.ring.LatestKeyframe(l.epoch, first)
		if key != nil {
			first = pts + ingest.Clock
			select {
			case s.snapshots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			one, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			gray, err := ingest.DecodeKeyframe(one, s.opts.FFmpeg, key, w, h)
			cancel()
			<-s.snapshots
			if err == nil && ctx.Err() == nil {
				if b, ok := src.ring.Bounds(); ok && b.Epoch == l.epoch && b.End-pts <= 6*ingest.Clock && time.Since(b.Arrival) < 2*time.Second {
					inspect(pts, gray)
				}
			} else if ctx.Err() == nil {
				s.event("content_probe_error", "source", src.profile.ID, "detail", err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Session) expireContent(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, src := range s.sources {
		if !src.lastProbe.IsZero() && now.Sub(src.lastProbe) >= content.Expiry {
			s.clearContentLocked(src)
		}
	}
	if w := s.warming.Load(); w != nil && !w.lastProbe.IsZero() && now.Sub(w.lastProbe) >= content.Expiry {
		s.clearContentLocked(w)
	}
}

func sameRoom(src *source, c config.Caster) bool {
	return src != nil && sourceAddress(src.profile) == sourceAddress(c) && src.profile.IsOfficial == c.IsOfficial
}

// Reconcile before Resolve, not after FFmpeg has opened the inputs.
// Prefer the room already watched. On a cold start use the first enabled
// co-stream in roster order, even if an official reference occurs first.
func (s *Session) reconcileLocked() {
	if s.ctx.Err() != nil {
		return
	}
	var focus *config.Caster
	for i := range s.roster {
		c := &s.roster[i]
		if c.ID == s.focus && sameRoom(s.sources[c.ID], *c) {
			focus = c
			break
		}
		if focus == nil || focus.IsOfficial && !c.IsOfficial {
			focus = c
		}
	}
	s.focus = ""
	expanded := false
	if focus != nil {
		s.focus = focus.ID
		old := s.sources[s.focus]
		expanded = sameRoom(old, *focus) && old.admission.Load() != nil
	}
	wanted := make(map[string]config.Caster)
	for _, c := range s.roster {
		if expanded || c.ID == s.focus {
			wanted[c.ID] = c
		}
	}
	if w := s.warming.Load(); w != nil && (!expanded || !sameRoom(w, wanted[w.profile.ID])) {
		s.stopSourceLocked(w)
		s.warming.Store(nil)
	}
	for id, src := range s.sources {
		if c, ok := wanted[id]; ok && sameRoom(src, c) {
			src.pref.Store(&c)
			if !expanded {
				src.stopPrevious()
			}
			continue
		}
		s.stopSourceLocked(src)
		delete(s.sources, id)
	}
	for id, c := range wanted {
		if s.sources[id] != nil {
			continue
		}
		level := s.target(c)
		if s.automatic.Load() && c.Quality == "" && len(s.roster) >= 4 && !c.IsOfficial && !c.Pinned && c.RoomID != "" {
			level = 1
		}
		s.sources[id] = s.startSourceLocked(c, level)
	}
	if s.matchCountLocked() > 1 && s.opts.Sidecar != nil && !s.recognizerStarted {
		s.recognizerStarted = true
		s.workers.Go(func() { s.opts.Sidecar.Run(s.ctx, func(msg string) { s.event("asr_service", "detail", msg) }) })
	}
}

// Cancellation is asynchronous on Windows. Wait for retired network
// processes off the UI thread before resolving a replacement room.
func (s *Session) stopSourceLocked(src *source) {
	if prev := src.previous.Load(); prev != nil && prev.closed != nil {
		s.stopping = append(s.stopping, prev.closed)
	}
	src.retire()
	src.cancel()
	if src.closed != nil {
		s.stopping = append(s.stopping, src.closed)
	}
}

func (s *Session) startSourceLocked(c config.Caster, level int) *source {
	ctx, cancel := context.WithCancel(s.ctx)
	src := &source{profile: c, level: level, cancel: cancel, closed: make(chan struct{}), ring: ingest.NewRing(120*time.Second, ingest.DefaultBytes)}
	var wait []<-chan struct{}
	for _, done := range s.stopping {
		select {
		case <-done:
		default:
			wait = append(wait, done)
		}
	}
	s.stopping = wait
	s.workers.Go(func() {
		defer close(src.closed)
		for _, done := range wait {
			select {
			case <-done:
			case <-ctx.Done():
				return
			}
		}
		s.capture(ctx, src)
	})
	s.workers.Go(func() { s.analyze(ctx, src) })
	return src
}

// Only the chosen reader may open a direct slot. Unknown and non-match
// background candidates never serve as fallbacks or scene transitions.
func (s *Session) directSource() *source {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sources[s.focus]
}

// No transition (including media-gap or a manual delay change) may blend
// unclassified audio. Direct playback itself does not need a permit.
func (src *source) acceptsTransition(t *tracking, delay int) bool {
	if t == nil || src.retired.Load() {
		return false
	}
	if delay == 0 && t.permit == nil {
		a := src.admission.Load()
		return a != nil && a.lane == t.lane
	}
	return src.accepts(t)
}

func (s *Session) permittedSlot(v *slot) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.permittedSlotLocked(v)
}

func (s *Session) permittedSlotLocked(v *slot) bool {
	if v.track.permit != nil {
		return v.source.accepts(v.track)
	}
	return !v.source.retired.Load() && v.source.input.Load() == v.track.lane && (s.sources[s.focus] == v.source || v.source.superseded.Load() && v.source.admission.Load() != nil)
}

// Run on the sole output writer before draining pending PCM. Invalidate
// the desktop reader as well as buffered slots. Never fade out a banned feed.
func (p *programme) invalidateContent() bool {
	s := p.session
	if p.next != nil && !p.next.source.acceptsTransition(p.next.track, p.next.delay) {
		p.cancelNext()
	}
	invalid := p.active != nil && !s.permittedSlot(p.active)
	for _, r := range p.retiring {
		invalid = invalid || !s.permittedSlot(r.slot)
	}
	if invalid {
		s.RequestRefresh()
		p.resetOutput()
	}
	return invalid
}

// Only independently recognized official pictures populate this bounded
// cache. Never acquire an official stream for the purpose of classification.
type referenceFrame struct {
	permit    *admission
	at        time.Time
	signature content.Signature
}

type luma struct {
	plane                 []byte
	width, height, stride int
	fullRange             bool
}

func (s *Session) inspectFrame(src *source, l *lane, pts int64, small []byte, frame luma) {
	s.mu.RLock()
	ok := s.canProbe(src, l, pts)
	s.mu.RUnlock()
	if !ok {
		return
	}
	state := kpl.Unknown
	if l.room {
		state = s.schedule.Current(s.ctx, time.Now(), s.workers.Go)
	}
	s.inspectWindow(src, l, pts, small, frame, state)
}

func (s *Session) inspectWindow(src *source, l *lane, pts int64, small []byte, frame luma, state kpl.Window) {
	if state == kpl.Outside {
		s.observeContent(src, l, pts, content.Evidence{Feature: "outside-schedule"})
		return
	}
	gray := frame.plane
	if small != nil {
		if !content.Thumbnail(small, gray, frame.width, frame.height, frame.stride, frame.fullRange) {
			return
		}
		gray = small
	}
	e := content.Inspect(gray)
	sig := content.Fingerprint(gray)
	if state == kpl.Live && (e.Feature == "unrecognized" || e.Feature == "scoreboard") && e.Score < content.Enter && content.ObserverLayout(gray) {
		e = content.Evidence{Feature: "observer-layout", Score: content.Enter}
	}
	clock := -1
	if l.room && (e.Feature == "scoreboard" || e.Feature == "observer-layout") && (src.profile.IsOfficial || s.hasOfficialRoom()) {
		if sec, _, ok := align.ReadLiveKPLClock(frame.plane, frame.width, frame.height, frame.stride, frame.fullRange); ok {
			clock = sec
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.canProbe(src, l, pts) {
		return
	}
	now := time.Now()
	// Keep the first observation while the initial lookup runs. Do not
	// start other network readers for a replay before the answer arrives.
	if state == kpl.Checking && !src.lastProbe.IsZero() && e.Score >= content.Enter {
		return
	}
	if l.room {
		// A clip or end card is part of live coverage only with continuity
		// or independent corroboration from a verified official picture.
		if src.kind() != content.Match {
			switch e.Feature {
			case "replay", "review", "statistics":
				e.Score = 0
			}
		}
		if !src.lastProbe.IsZero() && media.SampleTime(pts-src.lastProbePTS, ingest.Clock) < content.Expiry && !sig.Moving(&src.previousPicture) {
			e = content.Evidence{Feature: "still"}
		}
		if clock >= 0 {
			src.gameClock.observe(now, pts, clock)
		}
	}
	if !src.profile.IsOfficial && e.Score < content.Enter && e.Feature != "flat" && e.Feature != "still" {
		for _, ref := range s.sources {
			if !ref.profile.IsOfficial {
				continue
			}
			permit := ref.admission.Load()
			if permit == nil || permit.lane.room != l.room {
				continue
			}
			for i := range ref.references {
				f := &ref.references[i]
				if f.permit == permit && now.Sub(f.at) <= 18*time.Second {
					if score := sig.Similarity(&f.signature); score >= .91 && score > e.Score {
						e = content.Evidence{Feature: "official-picture", Score: score}
					}
				}
			}
		}
	}
	if l.room && !src.profile.IsOfficial && (e.Feature == "scoreboard" || e.Feature == "observer-layout") && s.clockConflict(src, now) {
		e = content.Evidence{Feature: "different-game-clock"}
	}
	src.previousPicture = sig
	s.observeLocked(src, l, pts, e, now)
	if src.profile.IsOfficial && e.Score >= content.Enter {
		if permit := src.admission.Load(); permit != nil && permit.lane == l {
			src.references[src.nextReference] = referenceFrame{permit, now, sig}
			src.nextReference = (src.nextReference + 1) % len(src.references)
		}
	}
}

func (s *Session) hasOfficialRoom() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, ref := range s.sources {
		if l := ref.input.Load(); ref.profile.IsOfficial && l != nil && l.room {
			return true
		}
	}
	return false
}

// A single OCR error must never veto a room. Only two clocks that have
// independently advanced at media speed can disagree. This check does not
// participate in the alignment fit or change its timeline.
type gameClock struct {
	lastPTS        int64
	second         int
	seen           bool
	zero, verified time.Time
}

func (c *gameClock) observe(now time.Time, pts int64, sec int) {
	delta := media.SampleTime(pts-c.lastPTS, ingest.Clock)
	advance := time.Duration(sec-c.second) * time.Second
	if c.seen && delta >= time.Second && delta < content.Expiry && advance > 0 && (advance-delta).Abs() <= 1100*time.Millisecond {
		c.verified = now
		c.zero = now.Add(-time.Duration(sec) * time.Second)
	}
	c.lastPTS, c.second, c.seen = pts, sec, true
}

func (s *Session) clockConflict(src *source, now time.Time) bool {
	if now.Sub(src.gameClock.verified) >= content.Expiry {
		return false
	}
	conflict := false
	for _, ref := range s.sources {
		if !ref.profile.IsOfficial || now.Sub(ref.gameClock.verified) >= content.Expiry {
			continue
		}
		a := ref.admission.Load()
		if a == nil || !a.lane.room {
			continue
		}
		if src.gameClock.zero.Sub(ref.gameClock.zero).Abs() <= 35*time.Second {
			return false
		}
		conflict = true
	}
	return conflict
}
