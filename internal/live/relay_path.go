package live

import (
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

func relayLead(t *tracking) int64 {
	if t.pauseMap() != nil {
		return 1800
	}
	return 2200
}

// Each state has heard a whole turn. Keep the preceding caster because
// returning to them has a different cooldown. Only the first handoff may
// open a decoder; later edges are re-evaluated on every solve.
type relayState struct {
	prev   string
	at     int64
	score  float64
	first  *transition
	choice int
	// bonus budget already spent along this path. M2/M3 rewards are added
	// once per edge, never scaled by duration, and capped in total.
	used      float64
	firstKind string
}

// planContext carries the planning-time material needed for the M2/M3
// rewards without extending the planning horizon itself.
type planContext struct {
	delay    int
	startMS  int64
	endMS    int64
	segments []director.Segment
	byID     map[string]*source
	tracks   map[string]*tracking
}

// Penalize excess exposure quadratically. Splitting a long hold is more
// valuable than squeezing another cut into an already lively exchange.
func (c cutPolicy) holdCost(ms int64) float64 {
	excess := float64(max(0, ms-c.MinTurnMs)) / float64(c.MaxTurnMs)
	return excess * excess
}

func (p *programme) relayPath(c cutPolicy, turns []director.LiveTurn, segments []director.Segment, sources map[string]*source, tracks map[string]*tracking, end int64, pc planContext) (*transition, director.LiveTurn) {
	active := p.active.source.profile.ID
	start := p.cursor - (p.rendered - p.lastCut)
	states := make([][]relayState, len(turns))
	var best relayState

	for j, to := range turns {
		id := to.CasterID
		src, in := sources[id], tracks[id]
		if !relayClock(in) {
			continue
		}
		if id != active {
			if n := p.firstRelay(c, to, src, in, segments, start, end); n != nil {
				// M2/M3 rewards can never create an edge: they only reorder
				// edges that already passed firstRelay and its guards.
				bonus, kind := p.firstHopBonus(pc, active, to, n)
				if bonus > 0 {
					n.bonus = bonus
					n.bonusKind = kind
					n.reason, n.mask = mpcReason(kind, "")
				}
				states[j] = append(states[j], relayState{prev: active, at: n.oldAt,
					score: -c.holdCost((n.oldAt-start)/48) + bonus, first: n, choice: j, used: bonus, firstKind: kind})
			}
		}
		through := (to.StartMs - onsetGuardMS) * 48
		target := (to.StartMs - c.LeadGraceMs) * 48
		latest := relayLatest(in, through)
		for i, from := range turns[:j] {
			if len(states[i]) == 0 || from.CasterID == id || from.EndMs+110 > to.StartMs || to.StartMs-from.EndMs <= 8000 && director.RedundancyScore(from.Text, to.Text) >= .42 {
				continue
			}
			for _, st := range states[i] {
				dwell := c.MinTurnMs
				if st.prev == id {
					dwell += c.CommitHorizonMs
				}
				earliest := max(st.at+dwell*48, (from.EndMs+55)*48, (to.StartMs-relayLead(in))*48)
				at, ok := relaySeam(tracks[from.CasterID], in, target, earliest, latest, through)
				if !ok || !p.candidate(src, in, at) || !usable(src, in, at+c.reserveMS*48) {
					continue
				}
				next := relayState{prev: from.CasterID, at: at, score: st.score - c.holdCost((at-st.at)/48),
					first: st.first, choice: st.choice, used: st.used, firstKind: st.firstKind}
				// Successor edges only estimate the path; the first hop keeps
				// its own committed explanation.
				if extra := cappedBonus(st.used, successorBonus(from.Segment, to.Segment)); extra > 0 {
					next.score += extra
					next.used = st.used + extra
				}
				// Reward only a proven second edge. A terminal candidate
				// cannot earn a bonus just for being short. The same rule
				// applies to all budgets with measured acoustic evidence.
				if in.pauseMap() != nil {
					count := 0
					for _, s := range segments {
						if s.CasterID == from.CasterID && s.StartMs*48 >= st.at && s.EndMs*48 <= at {
							count++
						}
					}
					if count == 1 {
						next.score += 4
					}
					if at-st.at <= 20*media.LiveRate {
						next.score += 8
					}
				}
				states[j] = keepRelay(states[j], next)
			}
		}
		if len(states[j]) == 0 {
			continue
		}
		extra := c.terminalSpeechCost(in, to, end)
		v := in.lane.safety.Load()
		if v == nil {
			continue
		}
		unfinished := in.timeline(v.covered)/16 < end
		for k := range states[j] {
			st := &states[j][k]
			lead := float64(max(0, to.StartMs-st.at/48-c.LeadGraceMs)) / 1000
			st.score += .75 + .55*to.Score - .45*lead
			if v.pauses != nil {
				st.score -= .65*lead + .45*float64(in.pauseRisk(st.at))
			}
			// All paths end at the same horizon. Count the final unbroken
			// hold too, including any further speech on that same source.
			score := st.score - c.holdCost(end-st.at/48) - extra
			// If the first speaker has no verified exit and is still talking,
			// avoid using a long lead to enter an unbounded hold. This state
			// remains available to later edges which can prove an exit.
			if st.choice == j && unfinished && extra > 1 && lead > .44 && st.at-start < c.MaxTurnMs*48 {
				continue
			}
			if best.first == nil || score > best.score || score == best.score && st.first.oldAt < best.first.oldAt {
				best = *st
				best.score = score
			}
		}
	}
	if best.first == nil {
		return nil, director.LiveTurn{}
	}
	return best.first, turns[best.choice]
}

// The first edge uses the decoder actually on air. A speculative path
// must never relax admission, cooldown or protection of its previous words.
func (p *programme) firstRelay(c cutPolicy, to director.LiveTurn, src *source, in *tracking, segments []director.Segment, start, end int64) *transition {
	active := p.active.source.profile.ID
	var last director.Segment
	for _, s := range segments {
		if s.CasterID == active && s.IsUsable() && s.EndMs <= to.StartMs && s.EndMs > last.EndMs {
			last = s
		}
	}

	if to.StartMs-last.EndMs <= 8000 && director.RedundancyScore(last.Text, to.Text) >= .42 {
		return nil
	}
	// A long reply reaching into the extra buffer needs both a complete
	// outgoing turn and time to inspect its exit, unless already overdue.
	complete := last.CleanEnd && last.StartMs*48 >= start
	if to.EndMs-to.StartMs > media.Budget(p.delay).Director.Milliseconds() && (!complete || to.EndMs+c.MinTurnMs/2 > end) && p.rendered-p.lastCut < c.MaxTurnMs*48 {
		return nil
	}
	n := p.handoff(c, src, in, to, 0)
	// Allow an earlier seam only after a known ending on this shot.
	if n != nil && to.StartMs-n.videoAt/48 > 1400 && (!last.CleanEnd || last.EndMs*48 > n.videoAt || last.EndMs*48 <= start) {
		return nil
	}
	return n
}

// A terminal turn has no verified way out yet. Account for the speech
// occupying later pauses, even if its transcript is unavailable. Raw VAD
// can raise risk but can never nominate a new speaker.
func (c cutPolicy) terminalSpeechCost(in *tracking, to director.LiveTurn, end int64) float64 {
	cost := float64(max(0, to.EndMs-to.StartMs-c.MaxTurnMs)) / float64(c.MinTurnMs)
	after := min(to.EndMs, to.StartMs+c.MinTurnMs)
	if v := in.lane.safety.Load(); v != nil {
		cost += float64(max(0, end-max(after, in.timeline(v.covered)/16))) / 6000
		for _, r := range v.raw {
			a := max(after, in.timeline(r.Start)/16)
			b := min(end, in.timeline(r.End)/16)
			cost += float64(max(0, b-a)) / 6000
		}
	}
	return cost
}

func keepRelay(states []relayState, next relayState) []relayState {
	for i, s := range states {
		if s.prev == next.prev {
			if next.score > s.score {
				states[i] = next
			}
			return states
		}
	}
	return append(states, next)
}

// successorBonus estimates the M2 reward of a later edge. It never changes
// the first hop's committed reason or the cumulative budget.
func successorBonus(prev, next director.Segment) float64 {
	if !prev.IsUsable() || !next.IsUsable() || prev.CasterID == next.CasterID {
		return 0
	}
	rel := director.AnalyzeTacticalRelation(prev, next)
	if rel.Bonus <= 0 {
		return 0
	}
	switch rel.Kind {
	case "contrast", "complementary":
		return rel.Bonus
	}
	return 0
}

// firstHopBonus computes the M2 and M3 rewards actually earned by the first
// hop of a path. Only the 30/60 s tiers consider heard assertions, and only
// a fully covered sentence from the real entry point can be the previous
// turn of a contrast or complementary edge.
func (p *programme) firstHopBonus(pc planContext, active string, to director.LiveTurn, n *transition) (float64, string) {
	bonus, kind := 0.0, ""
	// M3: an already heard, fully certified assertion inside the current
	// continuity. The response only has to be a legal candidate in the
	// lookahead; it does not have to be heard yet.
	if pc.delay >= 30 {
		s := p.session
		a := s.audioInit()
		// Cheap eligibility first; expensive evidence and text matching run
		// only when a candidate assertion actually exists.
		var setups []*heardUtterance
		for i := range s.heardList {
			setup := &s.heardList[i]
			if setup.official || setup.text == "" || !setup.qual.valid() {
				continue
			}
			if setup.epoch != a.epoch || setup.continuity != a.continuity {
				continue
			}
			// Compare aligned timeline to aligned timeline: O and A differ
			// after delayed jumps or rewinds.
			if setup.endMS >= to.StartMs {
				continue
			}
			// A content phase boundary on the aligned timeline ends the
			// pairing context; positions come from the observed source PTS,
			// so delayed listening cannot hide a boundary between them.
			if s.contextBoundaryBetween(setup.startMS, to.Segment.EndMs) {
				continue
			}
			setups = append(setups, setup)
		}
		if len(setups) > 0 {
			view := p.evidenceFor(s.speechRev.Load())
			midMS := (to.StartMs + to.EndMs) / 2
			ev := p.windowEvidence(view, midMS, to.CasterID, "", false)
			for _, setup := range setups {
				// The assertion comes from the marked, complete snapshot, so
				// late crosstalk evidence also invalidates planning.
				setupMarked := view.segmentFor(setup)
				if !completeSegment(setupMarked) || setupMarked.Text == "" {
					continue
				}
				rev, ok := director.MatchReversal(setupMarked, to.Segment, ev.ev)
				if !ok {
					continue
				}
				b := director.BonusReversalMax * rev.Score
				if b > bonus {
					bonus, kind = b, "boomerang"
				}
			}
		}
	}
	// M2 first edge: the last sentence on the on-air source that is fully
	// covered from the actual take-over point up to the proposed audio
	// centre. It comes from the full marked analysis view, never from the
	// nearest source sentence regardless of coverage.
	var last director.Segment
	view := p.evidenceFor(p.session.speechRev.Load())
	for ci := range view.casters {
		ec := &view.casters[ci]
		if ec.caster != active {
			continue
		}
		for i := range ec.ms {
			seg := ec.ms[i]
			if !seg.IsUsable() {
				continue
			}
			if seg.StartMs < pc.startMS || seg.EndMs*48 > n.oldAt {
				continue
			}
			if seg.EndMs > last.EndMs {
				last = seg
			}
		}
	}
	if last.EndMs > last.StartMs && last.EndMs >= pc.startMS {
		rel := director.AnalyzeTacticalRelation(last, to.Segment)
		var b float64
		switch rel.Kind {
		case "contrast":
			b = rel.Bonus
			if b <= 0 || b > director.BonusContrast {
				b = director.BonusContrast
			}
			if b > bonus {
				bonus, kind = b, "contrast"
			}
		case "complementary":
			b = rel.Bonus
			if b <= 0 || b > director.BonusComplementary {
				b = director.BonusComplementary
			}
			if b > bonus {
				bonus, kind = b, "complementary"
			}
		}
	}
	if bonus > director.BonusCumulativeMax {
		bonus = director.BonusCumulativeMax
	}
	return bonus, kind
}

// cappedBonus limits the accumulated M2/M3 reward along one path.
func cappedBonus(used, bonus float64) float64 {
	if bonus <= 0 {
		return 0
	}
	if remaining := director.BonusCumulativeMax - used; bonus > remaining {
		bonus = remaining
	}
	if bonus < 0 {
		return 0
	}
	return bonus
}
