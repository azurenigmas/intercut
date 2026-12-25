package director

import (
	"fmt"
	"math"
	"sort"
	"unicode/utf8"
)

// Options tunes turn-taking rhythm, fairness, and lookahead behavior.
type Options struct {
	LookaheadMs     int64   // Default 60000 (60s)
	MinTurnMs       int64   // Minimum preferred turn duration before yielding (default 4500ms)
	MaxTurnMs       int64   // Soft cap per caster turn before yielding at the next clean pause (default 15000ms)
	HardMaxTurnMs   int64   // Upper bound when chaining forced VAD splits so continuous monologues finish naturally (default 40000ms)
	TailGraceMs     int64   // Post-utterance breath padding so final syllables are never clipped (default 220ms)
	LeadGraceMs     int64   // Pre-utterance breath padding before a fresh sentence starts (default 160ms)
	MaxLateInMs     int64   // Max ms allowed after a segment's StartMs for cut-in (default 100ms -> never mid-word)
	FairnessWinMs   int64   // Sliding window for airtime fairness tracking (default 120000ms)
	ClimaxThreshold float64 // EnergyScore threshold that can trigger an earlier handoff at a clean pause (default 1.65)
	ColdSpotMs      int64   // Silence duration before falling back to official broadcast feed (default 2600ms)
}

// DefaultOptions returns KPL-tuned turn-taking parameters prioritizing zero speech interruption.
func DefaultOptions() Options {
	return Options{
		LookaheadMs:     60_000,
		MinTurnMs:       4_200,
		MaxTurnMs:       14_000,
		HardMaxTurnMs:   36_000,
		TailGraceMs:     220,
		LeadGraceMs:     160,
		MaxLateInMs:     100,
		FairnessWinMs:   120_000,
		ClimaxThreshold: 1.65,
		ColdSpotMs:      4_200,
	}
}

func (o Options) withDefaults() Options {
	def := DefaultOptions()
	if o.LookaheadMs <= 0 {
		o.LookaheadMs = def.LookaheadMs
	}
	if o.MinTurnMs <= 0 {
		o.MinTurnMs = def.MinTurnMs
	}
	if o.MaxTurnMs <= 0 {
		o.MaxTurnMs = def.MaxTurnMs
	}
	if o.HardMaxTurnMs <= 0 {
		o.HardMaxTurnMs = maxInt64(o.MaxTurnMs+15_000, def.HardMaxTurnMs)
	}
	if o.TailGraceMs <= 0 {
		o.TailGraceMs = def.TailGraceMs
	}
	if o.LeadGraceMs <= 0 {
		o.LeadGraceMs = def.LeadGraceMs
	}
	if o.MaxLateInMs <= 0 {
		o.MaxLateInMs = def.MaxLateInMs
	}
	if o.FairnessWinMs <= 0 {
		o.FairnessWinMs = def.FairnessWinMs
	}
	if o.ClimaxThreshold <= 0 {
		o.ClimaxThreshold = def.ClimaxThreshold
	}
	if o.ColdSpotMs <= 0 {
		o.ColdSpotMs = def.ColdSpotMs
	}
	return o
}

// LookaheadScheduler implements Scheduler with strict zero-interruption sentence preservation,
// zero mid-word cut-ins, official-stream cold-spot fallback, and balanced co-streamer turn-taking.
type LookaheadScheduler struct {
	Opts              Options
	MatchZeroByCaster map[string]int64
}

// NewLookaheadScheduler constructs a director scheduler with optional match-zero anchors.
func NewLookaheadScheduler(opts Options, matchZero map[string]int64) *LookaheadScheduler {
	cp := make(map[string]int64, len(matchZero))
	for k, v := range matchZero {
		cp[k] = v
	}
	return &LookaheadScheduler{
		Opts:              opts.withDefaults(),
		MatchZeroByCaster: cp,
	}
}

type casterPool struct {
	active               []CasterProfile
	byID                 map[string]CasterProfile
	pinned               *CasterProfile
	officialID, fallback string
	targetShare          map[string]float64
}

// Preference enters the objective only via target airtime.
func newCasterPool(profiles []CasterProfile) casterPool {
	var (
		active     []CasterProfile
		byID       = make(map[string]CasterProfile, len(profiles))
		pinned     *CasterProfile
		officialID string
		weightSum  float64
	)

	for _, p := range profiles {
		if p.Muted {
			continue
		}
		if p.PreferenceWeight <= 0 {
			p.PreferenceWeight = 1.0
		}

		if p.QualityFactor <= 0 {
			p.QualityFactor = 1.0
		}
		if p.Pinned && pinned == nil {
			pc := p
			pinned = &pc
		}
		if p.IsOfficial {
			if officialID == "" {
				officialID = p.CasterID
			}
			continue
		}
		active = append(active, p)
		byID[p.CasterID] = p
		weightSum += p.PreferenceWeight
	}
	targetShare := make(map[string]float64, len(active))
	for _, p := range active {
		targetShare[p.CasterID] = p.PreferenceWeight / weightSum
	}

	defaultFallback := officialID
	if defaultFallback == "" {
		bestBase := -1.0
		for _, p := range active {
			b := p.QualityFactor
			if b > bestBase {
				bestBase = b
				defaultFallback = p.CasterID
			}
		}
	}
	return casterPool{active: active, byID: byID, pinned: pinned, officialID: officialID, fallback: defaultFallback, targetShare: targetShare}
}

func (pool casterPool) fixedPlan(offsets map[string]int64, start, end int64) (Plan, error) {
	id, score, reason := pool.officialID, 1.0, "official-only"
	if pool.pinned != nil {
		id, score, reason = pool.pinned.CasterID, 10, "pinned"
	}
	if id == "" {
		return Plan{}, fmt.Errorf("director: no active unmuted casters")
	}
	return Plan{WindowStartMs: start, WindowEndMs: end, Cuts: appendCut(nil, id, start, end, offsets[id], score, reason)}, nil
}

// Schedule generates a continuous, non-overlapping EDL Plan across [windowStartMs, windowEndMs].
func (s *LookaheadScheduler) Schedule(profiles []CasterProfile, segments []Segment, windowStartMs, windowEndMs int64) (Plan, error) {
	if windowEndMs <= windowStartMs {
		return Plan{}, fmt.Errorf("director: invalid window [%d, %d]", windowStartMs, windowEndMs)
	}
	opts := s.Opts.withDefaults()

	pool := newCasterPool(profiles)
	if pool.pinned != nil || len(pool.active) == 0 {
		return pool.fixedPlan(s.MatchZeroByCaster, windowStartMs, windowEndMs)
	}
	active, byID, officialID := pool.active, pool.byID, pool.officialID
	targetShare := pool.targetShare

	hasBoundaryMeta := false
	for _, seg := range segments {
		if seg.CleanStart || seg.CleanEnd {
			hasBoundaryMeta = true
			break
		}
	}

	segsByCaster := make(map[string][]Segment, len(active))
	for _, seg := range segments {
		if _, ok := byID[seg.CasterID]; !ok {
			continue
		}
		if seg.EndMs <= windowStartMs || seg.StartMs >= windowEndMs {
			continue
		}
		if !hasBoundaryMeta {
			seg.CleanStart = true
			seg.CleanEnd = true
		}
		segsByCaster[seg.CasterID] = append(segsByCaster[seg.CasterID], seg)
	}
	for id := range segsByCaster {
		sort.Slice(segsByCaster[id], func(i, j int) bool {
			return segsByCaster[id][i].StartMs < segsByCaster[id][j].StartMs
		})
	}

	defaultFallback := pool.fallback

	var cuts []Cut
	t := windowStartMs
	prevCaster := ""
	consecutivePrevMs := int64(0)

	for t < windowEndMs {
		lookEnd := minInt64(windowEndMs, t+opts.LookaheadMs)
		fairness := computeFairnessFactors(cuts, active, targetShare, t, opts.FairnessWinMs)

		type candidate struct {
			casterID string
			segIdx   int
			seg      Segment
			score    float64
			reason   string
		}

		// When prevCaster has already spoken >= MaxTurnMs continuously, widen the lookahead window
		// slightly (to 4.5s) for other casters so we proactively hand the mic over instead of
		// letting one non-stop speaker monopolize the stream.
		rivalWindowMs := int64(2800)
		if prevCaster != "" && prevCaster != officialID && consecutivePrevMs >= opts.MaxTurnMs {
			rivalWindowMs = 4500
		}

		// Step 1: Strictly search only for fresh, clean-start usable utterances with substantive duration
		// (at least 2.6s single utterance or >= 3.2s chained utterance) so we never flicker to 1.5s fragments.
		var best *candidate
		for _, p := range active {
			list := segsByCaster[p.CasterID]
			searchSpan := int64(2600)
			if p.CasterID != prevCaster {
				searchSpan = rivalWindowMs
			}
			idx, ok := findFreshCandidate(list, t, minInt64(lookEnd, t+searchSpan), opts.MaxLateInMs)
			if !ok {
				continue
			}
			seg := list[idx]
			// If switching to another caster whose previous segment hasn't ended yet by t,
			// we can only wait until list[idx-1].EndMs if prevCaster stays silent during that wait.
			if prevCaster != "" && p.CasterID != prevCaster && idx > 0 && list[idx-1].IsUsable() && list[idx-1].EndMs > t+120 {
				if casterActiveIn(segsByCaster[prevCaster], t+120, list[idx-1].EndMs) {
					continue
				}
			}
			sc, reason := scoreCandidate(p, seg, t, prevCaster, consecutivePrevMs, opts.MaxTurnMs, fairness[p.CasterID])
			if best == nil || sc > best.score {
				c := candidate{
					casterID: p.CasterID,
					segIdx:   idx,
					seg:      seg,
					score:    sc,
					reason:   reason,
				}
				best = &c
			}
		}

		// Step 2: No co-streamer has a fresh clean substantive sentence starting nearby.
		// Bridge cleanly until the earliest next clean onset of ANY co-streamer.
		// Fall back to official broadcast feed on genuine cold spots (>= ColdSpotMs).
		if best == nil {
			nextOnset := findNextCleanOnset(segsByCaster, t, windowEndMs)
			cutEnd := windowEndMs
			if nextOnset > t {
				proposed := nextOnset - opts.LeadGraceMs
				if proposed > t {
					cutEnd = minInt64(windowEndMs, proposed)
				} else {
					cutEnd = minInt64(windowEndMs, nextOnset)
				}
			}
			if cutEnd <= t {
				cutEnd = minInt64(windowEndMs, t+500)
			}

			holdCaster := prevCaster
			reason := "clean-bridge"
			if holdCaster == "" || (officialID != "" && cutEnd-t >= opts.ColdSpotMs) {
				if officialID != "" {
					holdCaster = officialID
					reason = "official-fallback"
				} else if holdCaster == "" {
					holdCaster = defaultFallback
				}
			}
			if holdCaster != officialID {
				if idx, ok := findSpanningUsable(segsByCaster[holdCaster], t, cutEnd); ok {
					fin := minInt64(windowEndMs, segsByCaster[holdCaster][idx].EndMs+opts.TailGraceMs)
					if fin > cutEnd && fin-t <= opts.HardMaxTurnMs {
						cutEnd = fin
					}
				}
			}
			cuts = appendCut(cuts, holdCaster, t, cutEnd, s.MatchZeroByCaster[holdCaster], 0.5, reason)
			if holdCaster == prevCaster {
				consecutivePrevMs += cutEnd - t
			} else {
				prevCaster = holdCaster
				consecutivePrevMs = cutEnd - t
			}
			t = cutEnd
			continue
		}

		// Step 3: Exact clean cut-in alignment:
		// 1) Never cut to best.caster before their prior segment finishes (prevSegEnd);
		// 2) If prevCaster stays silent up to best.seg.StartMs - LeadGraceMs, bridge all the way there.
		if prevCaster != "" && best.casterID != prevCaster {
			chosenList := segsByCaster[best.casterID]
			prevSegEnd := int64(0)
			if best.segIdx > 0 && chosenList[best.segIdx-1].IsUsable() {
				prevSegEnd = chosenList[best.segIdx-1].EndMs + 40
			}
			minCut := best.seg.StartMs - opts.LeadGraceMs
			if prevSegEnd > minCut {
				minCut = prevSegEnd
			}
			if minCut > t+120 {
				if officialID != "" && minCut-t >= opts.ColdSpotMs {
					cuts = appendCut(cuts, officialID, t, minCut, s.MatchZeroByCaster[officialID], 0.6, "official-fallback")
					t = minCut
				} else if !casterActiveIn(segsByCaster[prevCaster], t+120, minCut) {
					cuts = appendCut(cuts, prevCaster, t, minCut, s.MatchZeroByCaster[prevCaster], 0.6, "lead-bridge")
					t = minCut
				} else if prevSegEnd > t+120 {
					cuts = appendCut(cuts, prevCaster, t, prevSegEnd, s.MatchZeroByCaster[prevCaster], 0.6, "lead-bridge")
					t = prevSegEnd
				}
			}
		}

		// Step 4: Resolve a strictly clean sentence-end exit point (never interrupt mid-utterance).
		chosenList := segsByCaster[best.casterID]
		cutEnd := resolveCleanTurnEnd(chosenList, best.segIdx, t, windowEndMs, opts, segsByCaster, active, best.casterID)
		if cutEnd <= t {
			cutEnd = minInt64(windowEndMs, t+1000)
		}

		cuts = appendCut(cuts, best.casterID, t, cutEnd, s.MatchZeroByCaster[best.casterID], round2(best.score), best.reason)
		if best.casterID == prevCaster {
			consecutivePrevMs += cutEnd - t
		} else {
			prevCaster = best.casterID
			consecutivePrevMs = cutEnd - t
		}
		t = cutEnd
	}

	cuts = coalesceCuts(cuts)
	cuts = correctGreedySeams(cuts, segments, windowStartMs, windowEndMs, s.MatchZeroByCaster)
	return Plan{
		WindowStartMs: windowStartMs,
		WindowEndMs:   windowEndMs,
		Cuts:          cuts,
	}, nil
}

// resolveCleanTurnEnd walks forward from segIdx and exits only on a true CleanEnd silence pause.
func resolveCleanTurnEnd(
	list []Segment,
	segIdx int,
	turnStartMs, windowEndMs int64,
	opts Options,
	segsByCaster map[string][]Segment,
	active []CasterProfile,
	casterID string,
) int64 {
	curIdx := segIdx
	for {
		seg := list[curIdx]
		rawEnd := minInt64(windowEndMs, seg.EndMs+opts.TailGraceMs)

		// If this segment ended on a forced VAD max-speech chop (!CleanEnd), never interrupt mid-word:
		// chain into the continuation segment until a real silence pause (CleanEnd=true).
		if !seg.CleanEnd && curIdx+1 < len(list) {
			nextSeg := list[curIdx+1]
			if nextSeg.StartMs-seg.EndMs < 300 && rawEnd-turnStartMs < opts.HardMaxTurnMs {
				curIdx++
				continue
			}
		}

		// Real silence pause reached. Ensure TailGraceMs never spills into this caster's next sentence.
		cutEnd := rawEnd
		if curIdx+1 < len(list) && list[curIdx+1].StartMs > seg.EndMs {
			maxSafe := list[curIdx+1].StartMs - 80
			if maxSafe > seg.EndMs && cutEnd > maxSafe {
				cutEnd = maxSafe
			}
		}

		turnDur := cutEnd - turnStartMs
		if cutEnd >= windowEndMs || turnDur >= opts.MaxTurnMs {
			return cutEnd
		}

		// Optionally chain an immediate follow-up sentence from the same caster when:
		// 1) turn is still shorter than MinTurnMs, OR
		// 2) no rival has a clean fresh start waiting nearby and total stays under MaxTurnMs + 3s.
		if curIdx+1 < len(list) {
			nextSeg := list[curIdx+1]
			gap := nextSeg.StartMs - seg.EndMs
			if nextSeg.IsUsable() && gap <= 1300 {
				proposedEnd := minInt64(windowEndMs, nextSeg.EndMs+opts.TailGraceMs)
				if proposedEnd-turnStartMs <= opts.HardMaxTurnMs {
					rivalReady, rivalClimax := hasCleanRivalReady(segsByCaster, active, casterID, cutEnd, opts.ClimaxThreshold)
					if turnDur < opts.MinTurnMs {
						if !(rivalClimax && turnDur >= 3000) {
							curIdx++
							continue
						}
					} else if !rivalReady && proposedEnd-turnStartMs <= opts.MaxTurnMs+3000 {
						curIdx++
						continue
					}
				}
			}
		}

		return cutEnd
	}
}

func isSubstantiveCandidate(list []Segment, i int) bool {
	seg := list[i]
	dur := seg.EndMs - seg.StartMs
	if dur >= 2600 {
		return true
	}
	// Allow a shorter utterance (>=1.3s) only if the caster has an immediate follow-up sentence
	// within 1.4s so the turn is a complete thought rather than an isolated 1.5s blip.
	if dur >= 1300 && i+1 < len(list) {
		nxt := list[i+1]
		if nxt.IsUsable() && nxt.StartMs-seg.EndMs <= 1400 && nxt.EndMs-seg.StartMs >= 3200 {
			return true
		}
	}
	return false
}

func findFreshCandidate(list []Segment, t, lookEnd, maxLateMs int64) (int, bool) {
	bestIdx := -1
	bestRank := -1e9

	for i, seg := range list {
		if seg.StartMs > lookEnd {
			break
		}
		if !seg.IsUsable() || !seg.CleanStart {
			continue
		}
		if seg.StartMs < t-maxLateMs {
			continue
		}
		if !isSubstantiveCandidate(list, i) {
			continue
		}
		if i > 0 && list[i-1].IsUsable() && list[i-1].EndMs > t+1200 {
			continue
		}
		delay := math.Max(0, float64(seg.StartMs-t))
		durPenalty := 0.0
		if seg.EndMs-seg.StartMs > 24_000 {
			durPenalty = 0.25
		}
		rank := 2.0 - delay/2500.0 + seg.EnergyScore*0.5 - durPenalty
		if rank > bestRank {
			bestRank = rank
			bestIdx = i
		}
	}
	return bestIdx, bestIdx >= 0
}

func scoreCandidate(p CasterProfile, seg Segment, t int64, prevCaster string, consecutivePrevMs, maxTurnMs int64, fairness float64) (float64, string) {
	energy := seg.EnergyScore
	if energy <= 0 {
		energy = 1.0
	}

	nChars := utf8.RuneCountInString(seg.Text)
	infoFactor := 1.0
	switch {
	case nChars >= 10 && nChars <= 100:
		infoFactor = 1.12
	case nChars < 5:
		infoFactor = 0.72
	}

	delay := seg.StartMs - t
	timingFactor := 1.0
	switch {
	case delay >= -100 && delay <= 800:
		timingFactor = 1.25
	case delay > 800 && delay <= 2000:
		timingFactor = 1.05
	default:
		timingFactor = 0.85
	}

	// Turn-taking alternation incentive: once prevCaster has reached MaxTurnMs,
	// strongly prefer handing the mic to another caster instead of letting one speaker monopolize.
	turnFactor := 1.0
	if p.CasterID == prevCaster {
		if consecutivePrevMs >= maxTurnMs {
			turnFactor = 0.14
		} else {
			turnFactor = 0.45
		}
	}

	score := p.QualityFactor * energy * infoFactor * fairness * timingFactor * turnFactor

	reason := "relay"
	if energy >= 1.55 {
		reason = "highlight"
	} else if fairness >= 1.25 {
		reason = "fairness-boost"
	} else if p.CasterID == prevCaster {
		reason = "continue"
	}
	return score, reason
}

func hasCleanRivalReady(segsByCaster map[string][]Segment, active []CasterProfile, curCaster string, atMs int64, climaxThr float64) (ready bool, climax bool) {
	for _, p := range active {
		if p.CasterID == curCaster {
			continue
		}
		for _, seg := range segsByCaster[p.CasterID] {
			if seg.StartMs > atMs+1800 {
				break
			}
			if !seg.IsUsable() || !seg.CleanStart {
				continue
			}
			if seg.StartMs >= atMs-100 && seg.EndMs >= atMs+1200 {
				ready = true
				if seg.EnergyScore >= climaxThr {
					climax = true
				}
			}
		}
	}
	return ready, climax
}

func findNextCleanOnset(segsByCaster map[string][]Segment, afterMs, limitMs int64) int64 {
	best := int64(-1)
	for _, list := range segsByCaster {
		for i, seg := range list {
			if !seg.IsUsable() || !seg.CleanStart || !isSubstantiveCandidate(list, i) {
				continue
			}
			if seg.StartMs > afterMs+180 && seg.StartMs < limitMs {
				if best < 0 || seg.StartMs < best {
					best = seg.StartMs
				}
				break
			}
		}
	}
	return best
}

func casterActiveIn(list []Segment, fromMs, toMs int64) bool {
	for _, seg := range list {
		if seg.StartMs >= toMs {
			break
		}
		if seg.EndMs > fromMs && seg.IsUsable() {
			return true
		}
	}
	return false
}

func findSpanningUsable(list []Segment, fromMs, cutAtMs int64) (int, bool) {
	for i, seg := range list {
		if seg.StartMs >= cutAtMs {
			break
		}
		if seg.IsUsable() && seg.StartMs >= fromMs-200 && seg.EndMs > cutAtMs+180 {
			return i, true
		}
	}
	return -1, false
}

func computeFairnessFactors(cuts []Cut, active []CasterProfile, targetShare map[string]float64, nowMs, winMs int64) map[string]float64 {
	winStart := nowMs - winMs
	air := make(map[string]int64, len(active))
	var total int64
	for _, c := range cuts {
		if _, eligible := targetShare[c.CasterID]; !eligible || c.TimelineOut <= winStart {
			continue
		}
		s := maxInt64(c.TimelineIn, winStart)
		e := minInt64(c.TimelineOut, nowMs)
		if e > s {
			d := e - s
			air[c.CasterID] += d
			total += d
		}
	}

	factors := make(map[string]float64, len(active))
	denom := math.Max(float64(total), 20_000.0)
	for _, p := range active {
		actual := float64(air[p.CasterID]) / denom
		debt := targetShare[p.CasterID] - actual
		f := 1.0 + 2.2*debt
		if f < 0.45 {
			f = 0.45
		}
		if f > 1.85 {
			f = 1.85
		}
		factors[p.CasterID] = f
	}
	return factors
}

func appendCut(cuts []Cut, casterID string, inMs, outMs, matchZeroMs int64, score float64, reason string) []Cut {
	if outMs <= inMs {
		return cuts
	}
	return append(cuts, Cut{
		CasterID:    casterID,
		TimelineIn:  inMs,
		TimelineOut: outMs,
		SourceIn:    matchZeroMs + inMs,
		SourceOut:   matchZeroMs + outMs,
		Score:       score,
		Reason:      reason,
	})
}

func coalesceCuts(cuts []Cut) []Cut {
	if len(cuts) <= 1 {
		return cuts
	}
	out := make([]Cut, 0, len(cuts))
	out = append(out, cuts[0])
	for _, c := range cuts[1:] {
		last := &out[len(out)-1]
		if last.CasterID == c.CasterID && last.TimelineOut == c.TimelineIn {
			last.TimelineOut = c.TimelineOut
			last.SourceOut = c.SourceOut
			if c.Score > last.Score {
				last.Score = c.Score
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

// AirtimeSummary reports per-caster total milliseconds and share percentage for a Plan.
type AirtimeSummary struct {
	CasterID string  `json:"caster_id"`
	CutCount int     `json:"cut_count"`
	TotalMs  int64   `json:"total_ms"`
	SharePct float64 `json:"share_pct"`
}

// SummarizePlan calculates per-caster airtime statistics for auditing fairness.
func SummarizePlan(plan Plan) []AirtimeSummary {
	byID := map[string]*AirtimeSummary{}
	var total int64
	for _, c := range plan.Cuts {
		d := c.TimelineOut - c.TimelineIn
		if d <= 0 {
			continue
		}
		total += d
		st, ok := byID[c.CasterID]
		if !ok {
			st = &AirtimeSummary{CasterID: c.CasterID}
			byID[c.CasterID] = st
		}
		st.CutCount++
		st.TotalMs += d
	}
	out := make([]AirtimeSummary, 0, len(byID))
	for _, st := range byID {
		if total > 0 {
			st.SharePct = round2(100.0 * float64(st.TotalMs) / float64(total))
		}
		out = append(out, *st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TotalMs > out[j].TotalMs })
	return out
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
