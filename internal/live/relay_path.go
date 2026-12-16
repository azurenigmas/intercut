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
}

// Penalize excess exposure quadratically. Splitting a long hold is more
// valuable than squeezing another cut into an already lively exchange.
func (c cutPolicy) holdCost(ms int64) float64 {
	excess := float64(max(0, ms-c.MinTurnMs)) / float64(c.MaxTurnMs)
	return excess * excess
}

func (p *programme) relayPath(c cutPolicy, turns []director.LiveTurn, segments []director.Segment, sources map[string]*source, tracks map[string]*tracking, end int64) (*transition, director.LiveTurn) {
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
				states[j] = append(states[j], relayState{active, n.oldAt, -c.holdCost((n.oldAt - start) / 48), n, j})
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
				next := relayState{from.CasterID, at, st.score - c.holdCost((at-st.at)/48), st.first, st.choice}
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
