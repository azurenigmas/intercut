package live

import (
	"time"

	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

func playbackBudget(delay int) media.LiveBudget {
	if delay == 0 {
		return media.LiveBudget{}
	}
	return media.Budget(delay)
}

// Use the newest common A/V timestamp, not the time the room URL was added.
// A solo feed does not need a reference election or an alignment observation.
func liveEdge(src *source) (*tracking, int64) {
	l := src.input.Load()
	if l == nil || src.retired.Load() {
		return nil, 0
	}
	b, ok := src.ring.Bounds()
	if !ok || b.Epoch != l.epoch {
		return nil, 0
	}
	end := min(l.pcm.End(), b.End*analysisRate/ingest.Clock)
	start := max(l.pcm.First(), b.Start*analysisRate/ingest.Clock)
	if end-start < analysisRate/10 {
		return nil, 0
	}
	t := &tracking{lane: l, offset: float64(l.origin), reference: true}
	// Keep the current audio block available while the video decoder warms.
	return t, (end - analysisRate/10 - l.origin) * 3
}

// Find the newest certified pause near the live edge when returning from
// delayed playback, so leaving the director does not cut mid-word.
func directEntry(src *source) (*tracking, int64) {
	l := src.input.Load()
	if l == nil || l.pcm == nil || src.retired.Load() {
		return nil, 0
	}
	v := l.safety.Load()
	b, ok := src.ring.Bounds()
	if v == nil || !ok || b.Epoch != l.epoch {
		return nil, 0
	}
	const guard = analysisRate * 55 / 1000
	end := min(l.pcm.End(), b.End*analysisRate/ingest.Clock)
	start := max(l.pcm.First(), b.Start*analysisRate/ingest.Clock)
	hi := min(end-analysisRate/10, v.covered-guard)
	lo := max(start+analysisRate/10, v.start+guard, hi-20*analysisRate)
	if hi < lo {
		return nil, 0
	}
	t := &tracking{lane: l, offset: float64(l.origin), reference: true}
	for n := hi; n >= lo; n -= analysisRate / 40 {
		at := (n - l.origin) * 3
		if quietRange(t, at, at) {
			return t, at
		}
	}
	return nil, 0
}

// Keep ingest, the device clock and the visible feed alive across mode changes.
// Protect automatic entry into the delayed programme on both native clocks.
func (p *programme) prepareDirect(request int) {
	if n := p.next; n != nil {
		if n.mode == "mode" && n.delay == request && !n.source.retired.Load() && n.source.input.Load() == n.track.lane {
			return
		}
		p.cancelNext()
	}
	active := p.active.source
	current := !active.superseded.Load() && !active.retired.Load() && active.input.Load() == p.active.track.lane
	if p.delay == 0 && request == 0 && current {
		return
	}
	if time.Since(p.lastPlan) < 100*time.Millisecond {
		return
	}
	p.lastPlan = time.Now()
	s := p.session
	sources := s.preferred()
	if request == 0 {
		src := s.directSource()
		if src == nil {
			return
		}
		sources = []*source{src}
	}
	if len(sources) == 0 {
		return
	}
	target := s.elapsed(media.LiveRate) - int64(request)*media.LiveRate
	old := p.cursor + media.LiveFade/2
	// Protect automatic mode transitions in both directions when the active
	// lane is healthy and has VAD coverage, so entering or leaving delayed
	// playback never chops an active speaker mid-sentence.
	hasVAD := current && !active.transportFailed.Load() && !p.active.failed.Load() && s.opts.VADDLL != ""
	if hasVAD && request > 0 {
		if !quietRange(p.active.track, old, old) {
			return
		}
		src, t, at := p.delayedEntry(sources, target, request)
		if src == nil {
			return
		}
		p.openMode(src, t, old, at, request, true)
		return
	}
	if hasVAD && request == 0 && p.delay > 0 && p.active.track.lane.safety.Load() != nil &&
		active.acceptsTransition(p.active.track, p.delay) && usable(active, p.active.track, old+media.LiveRate/2) {
		src := sources[0]
		if l := src.input.Load(); l != nil && l.safety.Load() != nil {
			if !quietRange(p.active.track, old, old) {
				return
			}
			if t, at := directEntry(src); t != nil && !time.Now().Before(src.retryAfter) {
				p.openMode(src, t, old, at, 0, true)
			}
			return
		}
	}
	for _, src := range sources {
		delay := request
		var t *tracking
		at := target
		if delay == 0 {
			t, at = liveEdge(src)
			if t == nil || time.Now().Before(src.retryAfter) {
				continue
			}
		} else {
			t = src.track.Load()
			if !p.candidateAt(src, t, at, delay) {
				continue
			}
		}
		if p.openMode(src, t, old, at, delay, false) {
			return
		}
	}
}

func (p *programme) openMode(src *source, t *tracking, old, at int64, delay int, guarded bool) bool {
	v := p.session.openSlot(src, t, at-media.LiveFade/2)
	if v == nil {
		return false
	}
	p.next = &transition{source: src, track: t, slot: v, oldAt: old, newAt: at, videoAt: old, delay: delay, mode: "mode", guarded: guarded, opened: time.Now()}
	p.prewarm(p.next)
	return true
}

// Search nearest the requested delay first. Only an explicit seek may
// move the incoming timeline independently of the outgoing clock.
func (p *programme) delayedEntry(sources []*source, target int64, delay int) (*source, *tracking, int64) {
	for d := int64(0); d <= 2*media.LiveRate; d += media.LiveRate / 40 {
		for _, at := range [2]int64{target + d, target - d} {
			for _, src := range sources {
				t := src.track.Load()
				if p.candidateAt(src, t, at, delay) && quietRange(t, at, at) {
					return src, t, at
				}
			}
		}
	}
	return nil, nil, 0
}

// On return to live, the old master's future audio has not reached the
// player. Discard only that unpublished tail. Audio already handed to the
// device and the corresponding video scenes keep their original timestamps.
func (p *programme) dropLookahead() {
	s := p.session
	p.pendingPCM = nil
	p.rendered = p.emitted
	p.lastCut = p.emitted
	p.history = nil
	p.fairnessPool = nil
	p.fairnessStart = 0
	p.evView = nil
	p.skip = nil
	// Drop only the unpublished tail of the audio table and start a new
	// continuity; already emitted audio keeps its original record.
	if a := s.audioInit(); len(a.spans) > 0 || a.epoch > 0 {
		a.truncate(p.emitted)
		a.continuity++
	}
	cfg := media.DefaultLookaheadMasterConfig()
	cfg.TargetLUFS = s.opts.Settings.TargetLUFS
	cfg.TruePeakDB = s.opts.Settings.TruePeakDB
	p.master = media.NewLiveMaster(cfg, playbackBudget(0))
	s.telemetryMu.Lock()
	for len(s.committed) > 0 && s.committed[len(s.committed)-1].Start >= p.emitted/48 {
		s.committed = s.committed[:len(s.committed)-1]
	}
	s.telemetryMu.Unlock()
	for i := range p.retiring {
		p.retiring[i].retireAt = min(p.retiring[i].retireAt, p.emitted+media.LiveFade/2)
	}
}
