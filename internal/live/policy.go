package live

import (
	"math"
	"time"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

// Tighten cut admission independently of the wide acquisition search.
type cutPolicy struct {
	director.MPCOptions
	residualMS float64
	reserveMS  int64
}

func policy(delay int) cutPolicy {
	b := media.Budget(delay)
	o := director.DefaultMPCOptions()
	o.LookaheadMs = b.Director.Milliseconds()
	o.CommitHorizonMs = min(o.LookaheadMs/2, 2000)
	switch b.Delay {
	case 12 * time.Second:
		o.MinTurnMs = 5200
		o.SwitchPenalty = 2.1
		return cutPolicy{o, 80, 750}
	case 30 * time.Second:
		o.MinTurnMs = 4600
		o.SwitchPenalty = 1.7
		return cutPolicy{o, 55, 1500}
	default:
		return cutPolicy{o, 35, 2500}
	}
}

func (c cutPolicy) aligned(t *tracking) bool {
	return t != nil && t.status.EligibleForDirector() && math.Abs(t.status.LastResidualMs) <= c.residualMS
}

// Ordinary handoffs can wait for a fresh alignment observation. Never
// spend the wider recovery tolerance on a cut to a different speaker.
const relayFrameMS = 1000.0 / 30

func relayClock(t *tracking) bool {
	return t != nil && t.status.EligibleForDirector() && math.Abs(t.status.LastResidualMs) <= relayFrameMS
}

func relayClockStable(src *source, decoder *tracking, at int64) bool {
	latest := src.track.Load()
	return relayClock(latest) && latest.version == decoder.version && latest.lane == decoder.lane &&
		abs(float64(latest.aligned(at, media.LiveRate)-decoder.aligned(at, media.LiveRate))) <= media.LiveRate/30
}

// Start prewarming before the dwell expires only when we have a
// confirmed ending for a sentence on air. Dwell itself is enforced at
// the proposed audio sample, including any J-cut.
func (p *programme) readyToPlan(rules cutPolicy, segments []director.Segment) bool {
	remaining := rules.MinTurnMs*48 - (p.rendered - p.lastCut)
	if remaining <= 0 {
		return true
	}
	if remaining > 3*media.LiveRate {
		return false
	}
	for _, seg := range segments {
		if seg.CasterID == p.active.source.profile.ID && seg.CleanEnd &&
			seg.EndMs*48 > p.cursor-(p.rendered-p.lastCut) && seg.EndMs*48 <= p.cursor+3*media.LiveRate {
			return true
		}
	}
	return false
}

// The 55 ms native guard plus 1 ms for conservative source-time rounding.
const onsetGuardMS = 56
const relayPreRollMS = 144

func relayLatest(in *tracking, through int64) int64 {
	if in.pauseMap() != nil {
		return through - (relayPreRollMS-onsetGuardMS)*48
	}
	return through
}

// Prefer 160 ms pre-roll. Search the overlapping pause, never skipping
// over a preceding syllable on the incoming lane, even a filtered one.
func relaySeam(out, in *tracking, target, earliest, latest, through int64) (int64, bool) {
	if earliest > latest {
		return 0, false
	}
	// Intersect the two native pause intervals directly. The incoming
	// interval must extend to the onset guard, even across filtered words.
	if in == nil || out == nil || !quietRange(in, through, through) {
		return 0, false
	}
	const guard = analysisRate * 55 / 1000
	iv, ov := in.lane.safety.Load(), out.lane.safety.Load()
	if iv == nil || ov == nil {
		return 0, false
	}
	lower := func(t *tracking, sample int64) int64 {
		return int64(math.Ceil(t.sessionSample(float64(sample+guard)) * 3))
	}
	upper := func(t *tracking, sample int64) int64 {
		return int64(math.Floor(t.sessionSample(float64(sample-guard)) * 3))
	}
	earliest = max(earliest, lower(in, iv.start), lower(out, ov.start))
	latest = min(latest, upper(out, ov.covered))
	for i := len(iv.raw) - 1; i >= 0; i-- {
		if iv.raw[i].End*3 <= in.aligned(through, media.LiveRate) {
			earliest = max(earliest, lower(in, iv.raw[i].End))
			break
		}
	}
	// Find the closest outgoing pause on either side of the preferred
	// lead. Recheck with the decoder clocks to handle fractional drift.
	best, distance := int64(0), int64(math.MaxInt64)
	consider := func(hi int64) {
		if earliest > hi {
			return
		}
		check := func(at int64) {
			risk := max(out.pauseRisk(at), in.pauseRisk(at))
			if !(risk <= 1) {
				return
			}
			// Willing to move up to 300 ms within the same pause in
			// exchange for a lower-risk fade on the louder side.
			d := max(at-target, target-at) + int64(risk*48*300)
			// Add cost past 600 ms (160 preferred plus 440). Keep all
			// the original acoustic limits and permit longer gaps when necessary.
			if in.pauseMap() != nil && target-at > 440*48 {
				d += 3 * (target - at - 440*48)
			}
			if d < distance && in.clearLead(at, through) && quietRange(out, at, at) && quietRange(in, at, max(at, through)) {
				best, distance = at, d
			}
		}
		check(min(hi, max(earliest, target)))
		if out.pauseMap() != nil || in.pauseMap() != nil {
			for at := earliest; at < hi; at += 16 * 48 {
				check(at)
			}
			check(hi)
		}
	}
	for _, v := range ov.raw {
		if earliest > latest || upper(out, v.Start) >= latest {
			break
		}
		if lower(out, v.End) <= earliest {
			continue
		}
		consider(upper(out, v.Start))
		earliest = max(earliest, lower(out, v.End))
	}
	consider(latest)
	return best, distance != math.MaxInt64
}

func (p *programme) handoff(rules cutPolicy, src *source, t *tracking, turn director.LiveTurn, pinAt int64) *transition {
	if src == nil || src == p.active.source || t == nil {
		return nil
	}
	dwell := rules.MinTurnMs
	if pinAt == 0 && len(p.history) > 0 && p.history[len(p.history)-1].CasterID == turn.CasterID {
		dwell += rules.CommitHorizonMs
	}
	earliest := p.cursor + max(media.LiveRate/4, p.lastCut-p.rendered+dwell*48)
	latest := p.cursor + rules.LookaheadMs*48
	target := (turn.StartMs - rules.LeadGraceMs) * 48
	through := (turn.StartMs - onsetGuardMS) * 48
	if pinAt == 0 {
		earliest = max(earliest, (turn.StartMs-relayLead(t))*48)
		latest = min(latest, relayLatest(t, through))
	} else {
		target, through = pinAt*48, pinAt*48
		earliest, latest = max(earliest, target), target
	}
	video, ok := relaySeam(p.active.track, t, target, earliest, latest, through)
	if !ok || !relayClock(t) || !relayClockStable(p.active.source, p.active.track, video) || !p.candidate(src, t, video) || !usable(src, t, video+rules.reserveMS*48) {
		return nil
	}
	at := video
	early := video - turn.AudioLeadInMs*48
	if rules.EnableJLCut && turn.AudioLeadInMs > 0 && video == target && early >= earliest &&
		quietRange(p.active.track, early, video) && quietRange(t, early, video) && p.active.track.pauseRisk(early) <= 1 && t.pauseRisk(early) <= 1 && t.clearLead(early, through) {
		at = early
	}
	return &transition{source: src, track: t, oldAt: at, newAt: at, videoAt: video, quietUntil: through, delay: p.delay, mode: "mpc"}
}

// Replace only the speculative prefix through the selected utterance.
func relayPreview(cuts []director.Cut, current string, start int64, n *transition, turn director.LiveTurn) []director.Cut {
	seam := n.videoAt / 48
	out := make([]director.Cut, 0, len(cuts)+2)
	if seam > start {
		out = append(out, director.Cut{CasterID: current, TimelineIn: start, TimelineOut: seam})
	}
	out = append(out, director.Cut{CasterID: turn.CasterID, TimelineIn: seam, TimelineOut: turn.EndMs, AudioLeadInMs: (n.videoAt - n.oldAt) / 48})
	for _, cut := range cuts {
		if cut.TimelineOut <= turn.EndMs {
			continue
		}
		cut.TimelineIn = max(cut.TimelineIn, turn.EndMs)
		out = append(out, cut)
	}
	return out
}

// Use pre-AEC levels so a quiet commentator with game sound stays eligible.
func deadAir(t *tracking, src *source, at int64) bool {
	v := src.speech.Load()
	if t == nil || v == nil || v.version != t.version {
		return false
	}
	if at/3 < v.rmsOrigin {
		return false
	}
	first := (at/3 - v.rmsOrigin) / vadBlock
	const bins = (analysisRate*2 + vadBlock - 1) / vadBlock
	if first < 0 || first+bins > int64(len(v.rms)) {
		return false
	}
	for _, x := range v.rms[first : first+bins] {
		if x >= .0001 && !math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

func (p *programme) candidate(src *source, t *tracking, at int64) bool {
	return p.candidateAt(src, t, at, p.delay)
}

func (p *programme) candidateAt(src *source, t *tracking, at int64, delay int) bool {
	return !src.transportFailed.Load() && !src.superseded.Load() && !time.Now().Before(src.retryAfter) &&
		policy(delay).aligned(t) && usable(src, t, at) && !deadAir(t, src, at)
}

func safeEntry(t *tracking, at int64) bool {
	return quietRange(t, at, at) || t.lane.safety.Load() == nil && t.reference
}

// A slot owns an immutable clock for concurrent presentation and replay.
// Replace that snapshot only at a pause common to both time mappings.
// Never jump across unplayed words when the correction is forward.
func (p *programme) retime() *transition {
	src, old := p.active.source, p.active.track
	now := src.track.Load()
	if now == nil || now.version != old.version || !p.candidate(src, now, p.cursor) {
		return nil
	}
	const step = media.LiveRate / 50
	if abs(float64(old.aligned(p.cursor, media.LiveRate)-now.aligned(p.cursor, media.LiveRate))) <= media.LiveRate/30 {
		return nil
	}
	for at := p.cursor + media.LiveRate*3/4; at <= p.cursor+2*media.LiveRate; at += step {
		from := old.aligned(at, media.LiveRate)
		to := now.aligned(at, media.LiveRate)
		if usable(src, now, at) && quietNative(old, min(from, to), max(from, to)) {
			return &transition{source: src, track: now, oldAt: at, newAt: at, videoAt: at, delay: p.delay, mode: "retime"}
		}
	}
	return nil
}
