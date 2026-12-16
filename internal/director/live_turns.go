package director

import (
	"sort"
	"unicode/utf8"
)

// LiveTurn is one closed sentence, before merging adjacent shots or bridges.
// The playback thread still has to certify the seam on both native clocks.
type LiveTurn struct {
	Segment
	Score         float64
	AudioLeadInMs int64
}

// LiveTurns retains alternatives to the optimal EDL prefix. The EDL cannot
// see native VAD coverage, the current decoder clock or return cooldowns.
func (s *MPCScheduler) LiveTurns(profiles []CasterProfile, segments []Segment, plan Plan, h LiveHistory) []LiveTurn {
	pool := newCasterPool(profiles)
	if pool.pinned != nil {
		return nil
	}
	o := s.Opts
	start := plan.WindowStartMs
	factors := computeFairnessFactors(h.Committed, pool.active, pool.targetShare, start, o.FairnessWinMs)
	var turns []LiveTurn
	for _, seg := range segments {
		p, ok := pool.byID[seg.CasterID]
		dur := seg.EndMs - seg.StartMs
		if !ok || !seg.LiveCandidate() ||
			seg.StartMs < start || seg.EndMs > plan.WindowEndMs || dur > o.HardMaxTurnMs {
			continue
		}
		// Compare information and excitement over equal durations. Rewarding
		// total duration here would systematically pick the longest monologue.
		node := turnNode{casterID: seg.CasterID, speechStartMs: seg.StartMs, speechEndMs: seg.EndMs, text: seg.Text, energy: seg.EnergyScore}
		score := s.turnQuality(node, p, factors[p.CasterID], o)
		turn := LiveTurn{Segment: seg, Score: score}
		for _, cut := range plan.Cuts {
			if cut.CasterID == seg.CasterID && cut.TimelineIn <= seg.StartMs && cut.TimelineOut >= seg.EndMs {
				turn.Score += .10
				if cut.TimelineIn == seg.StartMs-o.LeadGraceMs {
					turn.AudioLeadInMs = cut.AudioLeadInMs
				}
				break
			}
		}
		turns = append(turns, turn)
	}
	// Keep the on-air caster too: after the first handoff they can
	// contribute a later sentence. Repetition is checked per edge.
	sort.SliceStable(turns, func(i, j int) bool { return turns[i].StartMs < turns[j].StartMs })
	return turns
}

// LiveCandidate requires a verified full sentence. Short replies must
// carry information or excitement in addition to passing filler filters.
func (seg Segment) LiveCandidate() bool {
	dur := seg.EndMs - seg.StartMs
	return seg.IsUsable() && seg.CleanStart && seg.CleanEnd &&
		(dur >= 2400 || dur >= 1400 && (seg.EnergyScore >= 1.45 || utf8.RuneCountInString(seg.Text) >= 6))
}
