package live

import (
	"encoding/binary"
	"maps"
	"runtime"
	"time"

	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

const programBlock = 480

type transition struct {
	source       *source
	track        *tracking
	slot         *slot
	oldAt, newAt int64 // fade centre in each source's session timeline
	videoAt      int64 // video transition on the outgoing timeline
	delay        int
	quietUntil   int64 // incoming pre-roll on the session clock
	guarded      bool  // automatic entry from direct playback with VAD
	requested    int   // pending delay requested when planning the shot
	mode         string
	opened       time.Time
	// Selected explanation for the first hop. It travels with the chosen
	// edge into splice so a re-solved preview can never rewrite it.
	planID    uint64
	reason    string
	mask      uint32
	bonus     float64
	bonusKind string
	cutID     uint64
}

type retiringSlot struct {
	slot     *slot
	retireAt int64
}

type programme struct {
	openings         openingCache
	session          *Session
	master           *media.LiveMaster
	active           *slot
	retiring         []retiringSlot
	pendingPCM       [][]float32
	next             *transition
	cursor, rendered int64
	emitted, missing int64
	delay            int
	lastPlan         time.Time
	lastMPC          time.Time
	plannedThrough   int64 // rendered sample at the last rolling solve
	loudness         media.ProgramMeter
	lastCut          int64
	semanticEntry    int64 // first pure session sample after entry, seek or gap
	history          []director.Cut
	fairnessPool     map[string]float64
	fairnessStart    int64
	lastProgress     time.Time
	lastCursor       int64
	gap              gapEnvelope
	evView           *evidenceView
	// Steering state. A full programme replacement (resetOutput) clears both
	// fields, which is exactly the reset semantics.
	skip        *skipIntent
	focusCaster string
}

func (s *Session) program() {
	defer close(s.done)
	defer func() {
		s.presentMu.Lock()
		s.presentMu.Unlock()
		s.mu.Lock()
		s.mu.Unlock()
		s.workers.Wait()
	}()
	defer close(s.pcm)
	ticker := time.NewTicker(12 * time.Millisecond)
	defer ticker.Stop()
	report := time.NewTicker(time.Second)
	// The protocol record makes zero-candidate sessions distinguishable
	// from old traces that never carried highlight events.
	s.emitHighlightProtocol()
	defer report.Stop()
	settings := media.DefaultLookaheadMasterConfig()
	settings.TargetLUFS = s.opts.Settings.TargetLUFS
	settings.TruePeakDB = s.opts.Settings.TruePeakDB
	delay := s.Delay()
	p := programme{session: s, delay: delay, master: media.NewLiveMaster(settings, media.Budget(delay))}
	// Final accounting runs after the last block was processed: settle the
	// certification at the last valid heard cursor, then close the log.
	defer func() {
		p.settle(true)
		s.emitHighlightSummary()
		_ = s.closeHighlightLog()
	}()
	defer func() {
		if p.active != nil {
			p.active.stop()
		}
		for _, r := range p.retiring {
			r.slot.stop()
		}
		p.cancelNext()
	}()
	for {
		select {
		case <-s.ctx.Done():
			return
		case done := <-s.restart:
			p.resetOutput()
			close(done)
		case done := <-s.syncChan():
			p.flushPCM()
			p.settle(true)
			close(done)
		case <-report.C:
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)
			s.event("stats", "sources", s.Status(), "go_alloc_bytes", mem.Alloc, "goroutines", runtime.NumGoroutine(), "heard_samples", s.heard.Load(),
				"rendered_samples", p.rendered, "emitted_samples", p.emitted, "missing_samples", p.missing,
				"chat_highlights", s.ChatHighlights())
		case <-ticker.C:
			if p.invalidateContent() {
				continue
			}
			p.flushPCM()
			if p.active == nil {
				p.start()
				continue
			}
			p.collectRetired(s.heard.Load())
			if p.stalled(time.Now()) {
				continue
			}
			p.syncSteering()
			p.prepare()
			budget := playbackBudget(p.delay)
			lead := int64(budget.Master)*media.LiveRate/int64(time.Second) + media.LiveRate*133/100
			if p.delay == 0 {
				lead = media.LiveRate / 3
			}
			for i := 0; i < 30 && p.rendered < s.heard.Load()+lead; i++ {
				if !p.mix() {
					break
				}
			}
			p.settle(false)
		}
	}
}

func (p *programme) start() {
	s := p.session
	delay := s.playbackDelay()
	at := s.elapsed(media.LiveRate) - int64(delay)*media.LiveRate
	if at < 0 {
		return
	}
	sources := s.preferred()
	if delay == 0 {
		src := s.directSource()
		if src == nil {
			return
		}
		sources = []*source{src}
	}
	for _, src := range sources {
		t := src.track.Load()
		if delay == 0 {
			t, at = liveEdge(src)
			if t == nil || time.Now().Before(src.retryAfter) {
				continue
			}
		} else if !usable(src, t, at) || src.transportFailed.Load() || time.Now().Before(src.retryAfter) {
			continue
		}
		v := s.openSlot(src, t, at)
		if v == nil {
			continue
		}
		if delay > 0 {
			s.warmPicture(v)
		}
		p.active = v
		p.cursor = at
		p.semanticEntry = at
		p.delay = delay
		p.master.SetBudget(playbackBudget(delay), p.emit)
		s.applied.Store(int32(delay))
		if a := s.audioInit(); a.continuity == 0 {
			a.continuity = 1
		}
		s.addScene(scene{p.emitted, at, v}, delay == 0)
		s.recordCut("", src.profile.ID, "start", 0, "start", EvidenceNone, 0)
		s.commitSpan(p.emitted/48, at/48, src.profile.ID, false, 0, "start", EvidenceNone)
		s.event("cut", "reason", "start", "source", src.profile.ID, "scene_sample", p.emitted, "timeline_sample", at, "delay", delay,
			"cut_id", uint64(0), "output_epoch", s.audioInit().epoch, "director_reason", "start", "evidence_tags", []string{}, "bonus", 0.0)
		return
	}
}

func (s *Session) preferred() []*source {
	list := make([]*source, 0)
	for _, src := range s.snapshot() {
		if src.admission.Load() != nil && !src.retired.Load() {
			list = append(list, src)
		}
	}
	// The official source is the preferred bridge during startup/failure.
	for i, src := range list {
		if src.profile.IsOfficial {
			list[0], list[i] = list[i], list[0]
			break
		}
	}
	return list
}

func usable(src *source, t *tracking, at int64) bool {
	if !src.accepts(t) || !t.status.EligibleForDirector() {
		return false
	}
	b, ok := src.ring.Bounds()
	n := t.aligned(at, media.LiveRate) * ingest.Clock / media.LiveRate
	return ok && t.lane.epoch == b.Epoch && n-media.LiveFade*ingest.Clock/media.LiveRate >= max(b.Start, t.permit.first*ingest.Clock/analysisRate) && n+ingest.Clock/4 <= b.End
}

func quiet(_ *source, t *tracking, at int64) bool { return quietRange(t, at, at) }

func quietRange(t *tracking, from, to int64) bool {
	if t == nil {
		return false
	}
	return quietNative(t, t.aligned(from, media.LiveRate), t.aligned(to, media.LiveRate))
}

func quietNative(t *tracking, from, to int64) bool {
	v := t.lane.safety.Load()
	if v == nil {
		return false
	}
	const guard = analysisRate * 55 / 1000
	a := from/3 - guard
	b := (to+2)/3 + guard
	if a < v.start || b > v.covered {
		return false
	}
	for _, seg := range v.raw {
		if a < seg.End && b > seg.Start {
			return false
		}
	}
	return true
}

func (p *programme) cancelNext() {
	if p.next != nil && p.next.slot != nil {
		v := p.next.slot
		v.stop()
		if v.stopVideo != nil {
			v.stopVideo()
		}
	}
	p.next = nil
}

func (p *programme) collectRetired(heard int64) {
	keep := p.retiring[:0]
	for _, r := range p.retiring {
		if heard >= r.retireAt {
			r.slot.stop()
		} else {
			keep = append(keep, r)
		}
	}
	clear(p.retiring[len(keep):])
	p.retiring = keep
}

func (p *programme) prepare() {
	s := p.session
	request := s.playbackDelay()
	if p.active.source.superseded.Load() && p.delay > 0 && request == p.delay && p.next == nil {
		for _, src := range s.snapshot() {
			if src.profile.ID != p.active.source.profile.ID {
				continue
			}
			at := p.cursor + media.LiveRate*4/5
			t := src.track.Load()
			if usable(src, t, at) {
				p.next = &transition{source: src, track: t, oldAt: at, newAt: at, videoAt: at, delay: request, mode: "rendition"}
			}
		}
	}
	if request == 0 || p.delay == 0 {
		p.prepareDirect(request)
		return
	}
	if p.next != nil {
		n := p.next
		latest := n.source.track.Load()
		stale := latest == nil || latest.version != n.track.version || latest.permit != n.track.permit
		changed := n.delay != request && n.mode != "media-gap" && n.mode != "bridge"
		if n.mode == "mpc" && n.requested == request {
			changed = false
		}
		drained := n.mode != "media-gap" && !p.currentHealthy() && p.active.audio.End() < p.active.track.aligned(n.oldAt+media.LiveFade/2, media.LiveRate)
		if n.mode == "mode" || n.source.retired.Load() || changed || stale || drained || p.cursor > n.oldAt-media.LiveFade/2 {
			p.cancelNext()
		}
	}
	// While the master fills, a single wall-clock interval can consume
	// several seconds of programme audio. Replan before the 3s window
	// can pass in its entirety, without polling faster on a stalled clock.
	advanced := p.rendered-p.plannedThrough >= media.LiveRate
	if p.next == nil && (advanced || time.Since(p.lastPlan) >= 150*time.Millisecond) {
		p.lastPlan = time.Now()
		if !p.currentHealthy() || p.active.failed.Load() {
			p.next = p.transportBridge(request)
		}
		if p.next == nil && request != p.delay {
			p.next = p.changeDelay(request)
		}
		// A delay seek can wait for two independent pauses for many
		// seconds. Continue editing on the current clock in the meantime.
		if p.next == nil && (advanced || time.Since(p.lastMPC) >= 375*time.Millisecond) {
			p.lastMPC = time.Now()
			p.plannedThrough = p.rendered
			if request == p.delay {
				p.next = p.retime()
			}
			if p.next == nil {
				p.next = p.plan()
				if p.next != nil {
					p.next.requested = request
				}
			}
		}
	}
	if p.next == nil {
		return
	}
	n := p.next
	warm := int64(media.LiveRate)
	if n.mode == "mpc" && p.rendered-p.emitted < media.Budget(p.delay).Master.Milliseconds()*48 {
		warm = 3 * media.LiveRate
	}
	if n.slot == nil && p.cursor+warm >= n.oldAt-media.LiveFade/2 {
		n.slot = s.openSlot(n.source, n.track, n.newAt-media.LiveFade/2)
		n.opened = time.Now()
		if n.slot == nil {
			p.cancelNext()
		} else {
			p.prewarm(n)
		}
	}
}

func (p *programme) currentHealthy() bool {
	t := p.active.source.track.Load()
	return !p.active.source.transportFailed.Load() && !p.active.source.superseded.Load() && p.active.source.accepts(t) && t.status.EligibleForDirector() && t.version == p.active.track.version
}

func (p *programme) transportBridge(request int) *transition {
	// Stay on the old epoch while its verified prefix is available.
	// Warm a healthy synchronized source before the last PCM can run out.
	end := p.active.track.timeline(p.active.audio.End()/3) * 3
	if end > p.cursor+2*media.LiveRate && !p.active.failed.Load() {
		return nil
	}
	end = min(end, p.cursor+2*media.LiveRate)
	start := p.cursor + media.LiveRate/3
	actualDelay := p.delay
	if request != p.delay {
		start = p.cursor + media.LiveRate/2
	}
	for _, src := range p.session.preferred() {
		t := src.track.Load()
		if src == p.active.source && (t == nil || t.version == p.active.track.version) {
			continue
		}
		for at := start; at+media.LiveFade/2 <= end; at += media.LiveRate / 50 {
			if p.candidate(src, t, at) && quiet(src, t, at) && quiet(p.active.source, p.active.track, at) {
				return &transition{source: src, track: t, oldAt: at, newAt: at, videoAt: at, delay: actualDelay, mode: "bridge"}
			}
		}
	}
	at := max(p.cursor+media.LiveFade/2, min(p.cursor+media.LiveRate*4/5, end-media.LiveFade/2))
	for _, src := range p.session.preferred() {
		t := src.track.Load()
		if src == p.active.source && (t == nil || t.version == p.active.track.version) {
			continue
		}
		if p.candidate(src, t, at) && safeEntry(t, at) {
			return &transition{source: src, track: t, oldAt: at, newAt: at, videoAt: at, delay: actualDelay, mode: "media-gap"}
		}
	}
	return nil
}

func (p *programme) changeDelay(delay int) *transition {
	// Find a real pause on the outgoing source first. The incoming
	// pause may lie slightly to either side of the nominal delay.
	const warmup = media.LiveRate * 3 / 5
	heard := p.session.heard.Load()
	now := p.session.elapsed(media.LiveRate)
	sources := append([]*source{p.active.source}, p.session.preferred()...)
	for step := int64(0); step <= 8*media.LiveRate; step += media.LiveRate / 50 {
		oldAt := p.cursor + warmup + step
		if !quiet(p.active.source, p.active.track, oldAt) {
			continue
		}
		audibleAhead := p.rendered - heard + warmup + step
		nominal := now + audibleAhead - int64(delay)*media.LiveRate
		for _, src := range sources {
			t := src.track.Load()
			for d := int64(0); d <= 2*media.LiveRate; d += media.LiveRate / 40 {
				for _, at := range []int64{nominal + d, nominal - d} {
					if p.candidateAt(src, t, at, delay) && quiet(src, t, at) {
						return &transition{source: src, track: t, oldAt: oldAt, newAt: at, videoAt: oldAt, delay: delay, mode: "delay"}
					}
				}
			}
		}
	}
	return nil
}

func (p *programme) plan() *transition {
	s := p.session
	sources := s.preferred()
	rules := policy(p.delay)
	// Search already recognized turns in the unused delay buffer. Leave
	// the master and 1.5s for the render queue (1.33s) and clock jitter.
	// Never wait for an analysis result to reach this upper bound.
	budget := media.Budget(p.delay)
	normalStart := (p.cursor + media.LiveRate*3/4) / 48
	start := normalStart
	// A closed seven-second reply can fall entirely between solves on
	// the shortest tier. Recover one more candidate near the cursor
	// after a long hold, without extending the recognition horizon.
	if p.delay == 12 && p.rendered-p.lastCut >= 12*media.LiveRate && p.active.track.pauseMap() != nil {
		// 250 ms decoder startup plus the protected pre-roll.
		start = p.cursor/48 + 250 + relayPreRollMS
	}
	end := p.cursor/48 + (budget.Delay - budget.Master).Milliseconds() - 1500
	rules.LookaheadMs = max(rules.LookaheadMs, end-start)
	end = start + rules.LookaheadMs
	var profiles []director.CasterProfile
	var segments []director.Segment
	offsets := make(map[string]int64)
	byID := make(map[string]*source)
	tracks := make(map[string]*tracking)
	envelopes := make(map[string]*asr.AlignedEnvelope)
	var officialID string
	var official []float64
	var officialOrigin int64
	// A runtime focus only applies to this solve, and only while no source
	// is pinned by configuration. It never writes config, roster or store.
	configPinned := false
	for _, src := range sources {
		if src.meta().Pinned {
			configPinned = true
			break
		}
	}
	focus := ""
	if !configPinned {
		focus = p.focusCaster
	}
	for _, src := range sources {
		t := src.track.Load()
		v := src.speech.Load()
		if !p.candidate(src, t, p.cursor) || v == nil || v.version != t.version {
			continue
		}
		id := src.profile.ID
		meta := src.meta()
		byID[id] = src
		tracks[id] = t
		offsets[id] = t.aligned(start*48, media.LiveRate)/48 - start
		profiles = append(profiles, director.CasterProfile{CasterID: id, PreferenceWeight: meta.Preference.Weight(),
			QualityFactor: 1, IsOfficial: meta.IsOfficial, Pinned: meta.Pinned || (focus != "" && id == focus)})
		for _, seg := range v.segments {
			// A locked track can drift between recognition and playback.
			// Use the same native clock snapshot as the proposed decoder.
			if seg.SourceEnd > seg.SourceStart {
				seg.StartMs = t.timeline(seg.SourceStart*16) / 16
				seg.EndMs = (t.timeline(seg.SourceEnd*16) + 15) / 16
			}
			if seg.EndMs >= start-15000 && seg.EndMs <= end && seg.EndMs > seg.StartMs {
				segments = append(segments, seg)
			}
		}
		envelopes[id] = &asr.AlignedEnvelope{CasterID: id, OriginMs: v.rmsOrigin / 16, StepMs: 32, Values: v.rms}
		if meta.IsOfficial {
			officialID, official, officialOrigin = id, v.rms, v.rmsOrigin/16
		}
	}
	p.updateFairnessPool(profiles)
	if officialID == "" {
		asr.MarkOfficialCommentaryBleed(envelopes, segments)
		p.checkSharedOpenings(segments, tracks, rules, start)
	} else {
		asr.MarkOfficialTextOverlap(officialID, segments)
	}
	var published bool
	defer func() {
		if !published {
			s.publishPlan(nil, nil, 0, nil, "")
		}
	}()
	if len(profiles) > 1 && len(segments) > 0 && p.readyToPlan(rules, segments) && byID[p.active.source.profile.ID] == p.active.source {
		opts := rules.MPCOptions
		// M1: the plan curve includes authorized chat peaks, while its
		// original sources stay untouched for evidence.
		curve := director.BuildGameEnergyCurveWithChat(officialID, segments, officialOrigin, 32, official, start, end, s.chatCurvePeaks(start, end))
		if maxTurn := s.opts.Settings.MaxTurnSec; maxTurn > 0 {
			opts.MaxTurnMs = max(opts.MinTurnMs, int64(maxTurn*1000))
		}
		scheduler := director.NewMPCScheduler(opts, offsets, curve)
		history := p.scheduleHistory(start, opts.FairnessWinMs)
		edl, err := scheduler.ScheduleLive(profiles, segments, start, end, history)
		if err == nil {
			published = true
			var best *transition
			var chosen director.LiveTurn
			if len(edl.Cuts) == 1 && edl.Cuts[0].Reason == "pinned" {
				id := edl.Cuts[0].CasterID
				best = p.handoff(rules, byID[id], tracks[id], director.LiveTurn{}, normalStart)
				if best != nil {
					if focus != "" && id == focus && !configPinned {
						best.reason, best.mask = ReasonUserFocus, EvidenceNone
					} else {
						best.reason, best.mask = ReasonPinned, EvidencePinned
					}
				}
			} else {
				rules.MPCOptions = opts
				turns := scheduler.LiveTurns(profiles, segments, edl, history)
				// M2/M3 need the real take-over point, not the shifted
				// search start of this solve.
				entryMS := (p.semanticEntry + 47) / 48
				pc := planContext{delay: p.delay, startMS: entryMS, endMS: end, segments: segments, byID: byID, tracks: tracks}
				best, chosen = p.relayPath(rules, turns, segments, byID, tracks, end, pc)
				if best != nil {
					// Explanation priority: the bonus actually earned by the
					// first hop, then conditions provable from this EDL, then
					// an ordinary relay. Later preview nodes never claim it.
					best.reason, best.mask = mpcReason(best.bonusKind, edlReasonFor(edl.Cuts, chosen.CasterID, chosen.StartMs))
				}
				// A recorded skip only reorders the first hop through the same
				// firstRelay guards. When it finds nothing, the relay result and
				// its MPC reason stand untouched.
				if skipped, turn, ok := p.skipPath(rules, turns, byID, tracks, segments, p.cursor-(p.rendered-p.lastCut), end); ok {
					best, chosen = skipped, turn
					best.reason, best.mask = ReasonUserSkip, EvidenceNone
				}
				if best != nil {
					edl.Cuts = relayPreview(edl.Cuts, p.active.source.profile.ID, start, best, chosen)
				}
			}
			var chosenCaster string
			if best != nil {
				chosenCaster = best.source.profile.ID
			}
			s.publishPlan(edl.Cuts, segments, (p.rendered-p.cursor)/48, best, chosenCaster)
			if best != nil && best.videoAt <= p.cursor+3*media.LiveRate {
				return best
			}
		}
	}
	last := p.active.source.track.Load()
	if !p.currentHealthy() || !usable(p.active.source, last, p.cursor+media.LiveRate) || last.version != p.active.track.version || deadAir(last, p.active.source, p.cursor) {
		for _, src := range s.preferred() {
			t := src.track.Load()
			if src == p.active.source && (t == nil || t.version == p.active.track.version) {
				continue
			}
			for d := int64(media.LiveRate / 4); d < 2*media.LiveRate; d += media.LiveRate / 50 {
				at := p.cursor + d
				if p.candidate(src, t, at) && quiet(src, t, at) && quiet(p.active.source, p.active.track, at) {
					return &transition{source: src, track: t, oldAt: at, newAt: at, videoAt: at, delay: p.delay, mode: "bridge"}
				}
			}
		}
	}
	return nil
}

// A change in eligibility starts a new comparison window. Preserve the
// current turn length for sentence protection even when exposure resets.
func (p *programme) updateFairnessPool(profiles []director.CasterProfile) {
	next := make(map[string]float64, len(profiles))
	for _, c := range profiles {
		if !c.IsOfficial && !c.Muted {
			next[c.CasterID] = c.PreferenceWeight
		}
	}
	if !maps.Equal(next, p.fairnessPool) {
		p.fairnessPool = next
		p.fairnessStart = p.rendered / 48
	}
}

func (p *programme) scheduleHistory(start, window int64) director.LiveHistory {
	now := p.rendered / 48
	shift := start - now
	h := director.LiveHistory{CurrentCaster: p.active.source.profile.ID, ConsecutiveMs: now - p.lastCut/48}
	for _, cut := range p.history {
		if cut.TimelineOut <= max(now-window, p.fairnessStart) {
			continue
		}
		cut.TimelineIn = max(cut.TimelineIn, p.fairnessStart) + shift
		cut.TimelineOut += shift
		h.Committed = append(h.Committed, cut)
	}
	if elapsed := min(h.ConsecutiveMs, now-p.fairnessStart); elapsed > 0 {
		h.Committed = append(h.Committed, director.Cut{CasterID: h.CurrentCaster, TimelineIn: start - elapsed, TimelineOut: start})
	}
	return h
}

func (p *programme) mix() bool {
	if p.delay > 0 && !p.session.Ready() && p.active.video != nil && !p.active.videoReady.Load() {
		return false
	}
	if p.delay > 0 && !p.active.source.accepts(p.active.track) {
		return false
	}
	size := int64(programBlock)
	if n := p.next; n != nil {
		first := n.oldAt - media.LiveFade/2
		if p.cursor == first {
			if p.splice(n) {
				return true
			}
			if n.slot != nil {
				waiting := n.mode == "media-gap" || n.mode == "mode" || p.emitted-p.session.heard.Load() > media.LiveRate/4
				if waiting && time.Since(n.opened) < time.Second && !n.slot.failed.Load() {
					return false
				}
				if n.mode == "media-gap" || n.slot.failed.Load() {
					n.source.retryAfter = time.Now().Add(2 * time.Second)
				}
			}
			p.cancelNext()
		} else if p.cursor < first {
			size = min(size, first-p.cursor)
		}
	}
	// At the live edge the audio decoder can outrun video reordering.
	// Pace the output clock to decoded frames, not merely received packets.
	if p.delay == 0 && p.active.video != nil && len(p.active.video) < cap(p.active.video) && !p.active.source.retired.Load() && !p.active.source.transportFailed.Load() &&
		p.active.videoThrough.Load() < p.active.ticks(p.cursor+size) {
		return false
	}
	out := make([]float32, size*2)
	ok := p.active.read(p.cursor, out)
	if !ok {
		heard := p.session.heard.Load()
		// Before the master has accumulated its lookahead, the output clock
		// cannot advance. Wait for pending data, but never wait for a hole
		// the append-only decoder has already passed.
		if p.emitted-heard > media.LiveRate/8 {
			return false
		}
		if (!p.session.Ready() || p.delay == 0) && p.active.audio.End() < p.active.track.aligned(p.cursor+size, media.LiveRate) &&
			!p.active.failed.Load() && !p.active.source.transportFailed.Load() && !p.active.source.retired.Load() {
			return false
		}
		const fadeFrames = media.LiveFade / 2
		at := p.cursor + fadeFrames
		// Source can genuinely disappear before any further certified
		// silence on the outgoing lane. We still require clean entry.
		if p.next == nil && p.delay != 0 {
			s := p.session
			for _, src := range s.preferred() {
				t := src.track.Load()
				if src == p.active.source && (t == nil || t.version == p.active.track.version) {
					continue
				}
				if p.candidate(src, t, at) && safeEntry(t, at) {
					slot := s.openSlot(src, t, at)
					if slot != nil {
						p.next = &transition{source: src, track: t, slot: slot, oldAt: at, newAt: at, videoAt: at, delay: p.delay, mode: "media-gap", opened: time.Now()}
						p.prewarm(p.next)
						return false
					}
				}
			}
		}
		clear(out)
		if p.missing == 0 || (p.missing/media.LiveRate) != (p.missing+size)/media.LiveRate {
			p.session.event("gap", "timeline_sample", p.cursor, "source", p.active.source.profile.ID)
		}
		p.missing += size
	}
	touched := p.gap.apply(out, !ok)
	p.recordBlock(ok, touched, p.cursor, size)
	p.push(out)
	p.cursor += size
	return true
}

func (p *programme) splice(n *transition) bool {
	if n.slot == nil || n.source.retired.Load() || !n.source.acceptsTransition(n.track, n.delay) || !p.active.source.acceptsTransition(p.active.track, p.delay) {
		return false
	}
	if n.track.permit != nil && n.track.aligned(n.newAt-media.LiveFade/2, media.LiveRate)/3 < n.track.permit.first {
		return false
	}
	if n.delay == 0 && n.source != p.session.directSource() {
		return false
	}
	t := n.source.track.Load()
	// A rendition switch preserves both speaker and timeline. It still
	// requires aligned samples from both slots, even during speech.
	rendition := n.mode == "rendition" && n.source.profile.ID == p.active.source.profile.ID && n.newAt == n.oldAt
	manual := n.mode == "mode" && !n.guarded
	if n.mode == "mode" && n.delay == 0 {
		t = n.track
	}
	if t == nil || t.version != n.track.version || t.lane != n.track.lane || n.slot.failed.Load() {
		return false
	}
	if n.delay > 0 {
		if !n.slot.videoReady.Load() || !p.candidateAt(n.source, t, n.newAt, n.delay) {
			return false
		}
		if abs(float64(t.aligned(n.newAt, media.LiveRate)-n.track.aligned(n.newAt, media.LiveRate))) > policy(n.delay).residualMS*48 {
			return false
		}
	}
	if n.mode == "retime" {
		a, b := p.active.track.aligned(n.oldAt, media.LiveRate), n.track.aligned(n.newAt, media.LiveRate)
		if !quietNative(n.track, min(a, b), max(a, b)) {
			return false
		}
	}
	if n.mode == "media-gap" && !safeEntry(n.track, n.newAt) {
		return false
	}
	through := n.newAt + n.videoAt - n.oldAt
	if n.mode == "mpc" {
		through = max(through, n.quietUntil)
		if !p.currentHealthy() || !relayClockStable(p.active.source, p.active.track, n.oldAt) || !relayClockStable(n.source, n.track, n.newAt) {
			return false
		}
		risk := max(p.active.track.pauseRisk(n.oldAt), n.track.pauseRisk(n.newAt))
		if !(risk <= 1) || !n.track.clearLead(n.newAt, through) {
			return false
		}
	}
	if !manual && !rendition && n.mode != "media-gap" && !quietRange(n.track, n.newAt, through) {
		return false
	}
	old := make([]float32, media.LiveFade*2)
	next := make([]float32, len(old))
	half := int64(media.LiveFade / 2)
	if !n.slot.read(n.newAt-half, next) {
		return false
	}
	ok := p.active.read(n.oldAt-half, old)
	if !ok {
		if n.mode != "media-gap" && !manual {
			return false
		}
		clear(old)
		first := p.active.track.aligned(n.oldAt-half, media.LiveRate)
		available := min(int64(media.LiveFade), p.active.audio.End()-first)
		if available > 0 && !p.active.audio.Read(first, old[:available*2]) {
			clear(old)
			available = 0
		}
		// Complete the last known sample smoothly if the outgoing decoder
		// ended inside the crossfade. A zero-filled tail would click.
		ramp := p.gap
		if available > 0 {
			copy(ramp.last[:], old[available*2-2:available*2])
		}
		if available < media.LiveFade {
			ramp.apply(old[max(0, available)*2:], true)
		}
	}
	if !manual && !rendition && n.mode != "media-gap" && !quietRange(p.active.track, n.oldAt, n.videoAt) {
		return false
	}
	// A small clock update can stay inside the decoder tolerance yet move
	// the protected edge into a word. The slot mapping was checked above;
	// check the current mapping too before committing any guarded cut.
	guardPass := ok && quiet(p.active.source, p.active.track, n.oldAt) && quiet(n.source, t, n.newAt)
	if !manual && !rendition && n.mode != "media-gap" && !guardPass {
		return false
	}
	out := make([]float32, len(old))
	media.BlendLive(out, old, next, 0, media.LiveCorrelation(old, next))
	if n.mode == "mode" && n.delay == 0 && p.delay != 0 {
		p.dropLookahead()
	}
	s := p.session
	from := p.active.source.profile.ID
	sc := p.rendered + half + (n.videoAt - n.oldAt)
	audioCenter := p.rendered + media.LiveFade/2
	if n.reason == "" {
		n.reason = n.mode
	}
	aState := s.audioInit()
	cutID := aState.nextCutID()
	n.cutID = cutID
	if p.delay > 0 {
		p.recordSplice(n, p.rendered)
		aState.heardCuts = append(aState.heardCuts, pendingCut{cutID: cutID, center: audioCenter, epoch: aState.epoch, reason: n.reason, mask: n.mask})
	}
	if s.replay != nil {
		s.replay.addCut(audioCenter, cutID, n.reason)
	}
	s.addScene(scene{sc, n.newAt + (n.videoAt - n.oldAt), n.slot}, n.delay == 0)
	s.commitSpan(sc/48, (n.newAt+n.videoAt-n.oldAt)/48, n.source.profile.ID, n.videoAt > n.oldAt, cutID, n.reason, n.mask)
	s.recordCut(from, n.source.profile.ID, n.mode, (n.videoAt-n.oldAt)/48, n.reason, n.mask, cutID)
	s.event("cut", "source", n.source.profile.ID, "from", from, "reason", n.mode,
		"audio_sample", p.rendered+half, "scene_sample", sc, "old_timeline", n.oldAt,
		"timeline_sample", n.newAt, "fade_samples", media.LiveFade, "delay", n.delay,
		"from_version", p.active.track.lane.epoch, "to_version", n.track.lane.epoch,
		"from_native", p.active.track.aligned(n.oldAt, media.LiveRate)/3, "to_native", n.track.aligned(n.newAt, media.LiveRate)/3,
		"speech_guard_pass", guardPass,
		"cut_id", cutID, "output_epoch", aState.epoch, "director_reason", n.reason,
		"evidence_tags", maskTags(n.mask), "bonus", n.bonus)
	if from != n.source.profile.ID {
		seam := p.rendered + half
		p.history = append(p.history, director.Cut{CasterID: from, TimelineIn: p.lastCut / 48, TimelineOut: seam / 48})
		for len(p.history) > 0 && p.history[0].TimelineOut < seam/48-120000 {
			p.history = p.history[1:]
		}
		p.lastCut = seam
	}
	p.retiring = append(p.retiring, retiringSlot{p.active, sc})
	p.active = n.slot
	p.cursor = n.newAt + half
	// A same-caster seek preserves exposure and dwell, but the skipped
	// sentences and the crossfade are not part of the new pure take.
	p.semanticEntry = p.cursor
	p.delay = n.delay
	p.session.applied.Store(int32(n.delay))
	p.master.SetBudget(playbackBudget(n.delay), p.emit)
	p.next = nil
	// Any successful handoff, delay change or bridge consumes a pending
	// skip request.
	p.skip = nil
	p.gap.apply(out, false)
	p.push(out)
	return true
}

func (p *programme) push(pcm []float32) {
	p.rendered += int64(len(pcm) / 2)
	p.master.Push(pcm, p.emit)
	p.session.renderedTo.Store(p.rendered)
}

func (p *programme) emit(out []float32) {
	p.pendingPCM = append(p.pendingPCM, out)
}

// Serialize the last handoff with content revocation. Never hold mu for
// audio mastering, file writes or the (potentially blocked) downstream reader.
func (p *programme) sendPCM(out []float32) bool {
	s := p.session
	s.mu.RLock()
	defer s.mu.RUnlock()
	if p.active != nil && !s.permittedSlotLocked(p.active) {
		return false
	}
	for _, r := range p.retiring {
		if !s.permittedSlotLocked(r.slot) {
			return false
		}
	}
	select {
	case s.pcm <- out:
		return true
	default:
		return false
	}
}

func (p *programme) flushPCM() {
	for len(p.pendingPCM) > 0 {
		out := p.pendingPCM[0]
		if !p.sendPCM(out) {
			return
		}
		p.pendingPCM[0] = nil
		p.pendingPCM = p.pendingPCM[1:]
		if p.session.replay != nil {
			p.session.replay.pcm.Add(ingest.PCM{Start: p.emitted, Samples: out})
		}
		p.emitted += int64(len(out) / 2)
		p.session.emittedTo.Store(p.emitted)
		p.session.ready.Store(true)
		p.session.updateAudioLevel(out)
		if levels, ready := p.loudness.Push(out); ready {
			p.session.telemetryMu.Lock()
			p.session.meterLU, p.session.meterReady = levels, true
			p.session.telemetryMu.Unlock()
		}
		if p.session.meter != nil {
			p.session.meter.add(out)
		}
		if p.session.opts.AudioTrace != nil {
			_ = binary.Write(p.session.opts.AudioTrace, binary.LittleEndian, out)
		}

	}
}
