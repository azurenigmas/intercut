package director

import (
	"sort"
	"strings"
)

// Greedy lookahead chooses turns from sentence boundaries, but its bridges and
// coalesced relay cuts can still leave a seam inside another stream's utterance
// or inside the rendered crossfade. The correction below only adjusts those
// dangerous seams on the greedy result. It keeps the selected caster order,
// scores and reasons, and never re-solves with MPC.
const (
	// Same clearance as the MPC DAG builder: 30fps frame quantization (+/-17ms)
	// plus the 30ms master crossfade (+/-15ms) with margin.
	greedySeamGuardMs = int64(55)
	// The renderer enforces a two-frame minimum per shot. Keeping corrected
	// shots at least this long avoids cumulative frame clamping that would move
	// later rendered seams away from the planned timeline.
	greedyMinShotMs = int64(200)
	// A seam may move only a bounded distance inside its two adjacent shots.
	// If no mutual pause is nearby, the bridge/cut is merged instead.
	greedySeamMaxShiftMs = int64(5000)
)

type greedySeamIndex struct {
	byCaster   map[string][]Segment
	windowFrom int64
	windowTo   int64
}

func newGreedySeamIndex(segments []Segment, windowFrom, windowTo int64) greedySeamIndex {
	byCaster := make(map[string][]Segment)
	for _, seg := range segments {
		// Every audible interval counts, including ads, official-only bleed and
		// the official stream itself. Bridges are represented by the cut and
		// are checked through the chosen caster's audible list.
		byCaster[seg.CasterID] = append(byCaster[seg.CasterID], seg)
	}
	for id := range byCaster {
		sort.SliceStable(byCaster[id], func(i, j int) bool {
			a, b := byCaster[id][i], byCaster[id][j]
			if a.StartMs != b.StartMs {
				return a.StartMs < b.StartMs
			}
			return a.EndMs < b.EndMs
		})
	}
	return greedySeamIndex{byCaster: byCaster, windowFrom: windowFrom, windowTo: windowTo}
}

// seamSafeAt reuses the MPC side-clearance rule on both sides of a seam. A
// seam is safe only when neither the outgoing nor incoming caster has any
// audible segment within the frame-quantization and crossfade guard.
func (idx greedySeamIndex) seamSafeAt(t int64, prevCaster, curCaster string) bool {
	if !isCleanCutBoundaries(idx.byCaster[prevCaster], t, t, idx.windowFrom, idx.windowTo) {
		return false
	}
	return isCleanCutBoundaries(idx.byCaster[curCaster], t, t, idx.windowFrom, idx.windowTo)
}

// nearestSafeSeam finds the closest guarded pause for both streams to target
// within [lo, hi], limiting movement to greedySeamMaxShiftMs. Candidate times
// come from the clearance interval boundaries of the two streams, which also
// handles overlapping forbidden intervals without scanning every millisecond.
func (idx greedySeamIndex) nearestSafeSeam(prevCaster, curCaster string, target, lo, hi int64) (int64, bool) {
	if lo > hi {
		return 0, false
	}
	if target-greedySeamMaxShiftMs > lo {
		lo = target - greedySeamMaxShiftMs
	}
	if target+greedySeamMaxShiftMs < hi {
		hi = target + greedySeamMaxShiftMs
	}
	if lo > hi {
		return 0, false
	}

	candidates := make([]int64, 0, 8)
	add := func(t int64) {
		if t >= lo && t <= hi {
			candidates = append(candidates, t)
		}
	}
	add(target)
	add(lo)
	add(hi)
	for _, caster := range [2]string{prevCaster, curCaster} {
		for _, seg := range idx.byCaster[caster] {
			edgeStart := seg.StartMs - greedySeamGuardMs
			edgeEnd := seg.EndMs + greedySeamGuardMs
			if edgeEnd < lo {
				continue
			}
			if edgeStart > hi {
				break
			}
			for _, t := range []int64{edgeStart - 1, edgeStart, edgeStart + 1, edgeEnd - 1, edgeEnd, edgeEnd + 1} {
				add(t)
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i] < candidates[j] })

	var (
		best     int64
		bestDist int64
		found    bool
	)
	for _, t := range candidates {
		if !idx.seamSafeAt(t, prevCaster, curCaster) {
			continue
		}
		d := t - target
		if d < 0 {
			d = -d
		}
		if !found || d < bestDist || (d == bestDist && t < best) {
			best, bestDist, found = t, d, true
		}
	}
	return best, found
}

func greedyBridgeCut(c Cut) bool {
	r := strings.ToLower(c.Reason)
	return strings.Contains(r, "bridge") || strings.Contains(r, "fallback")
}

func removeGreedyCut(cuts []Cut, idx int, windowFrom, windowTo int64) []Cut {
	if len(cuts) <= 1 || idx < 0 || idx >= len(cuts) {
		return cuts
	}
	if idx == 0 {
		cuts[1].TimelineIn = windowFrom
		return append(cuts[:0], cuts[1:]...)
	}
	if idx == len(cuts)-1 {
		cuts[idx-1].TimelineOut = windowTo
		return cuts[:idx]
	}
	cuts[idx-1].TimelineOut = cuts[idx].TimelineOut
	return append(cuts[:idx], cuts[idx+1:]...)
}

func coalesceGreedySeams(cuts []Cut) []Cut {
	if len(cuts) <= 1 {
		return cuts
	}
	out := make([]Cut, 0, len(cuts))
	for _, c := range cuts {
		if n := len(out); n > 0 && out[n-1].CasterID == c.CasterID && out[n-1].TimelineOut == c.TimelineIn {
			out[n-1].TimelineOut = c.TimelineOut
			if c.Score > out[n-1].Score {
				out[n-1].Score = c.Score
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

// correctGreedySeams applies bounded, conservative seam repair to a greedy
// plan. Order and caster selection are preserved; only boundaries around a
// dangerous seam move to a nearby guarded pause on both sides. If no such
// pause exists, an unsafe bridge is merged and adjacent seams are rechecked,
// otherwise the incoming switch is dropped to keep the current route.
func correctGreedySeams(
	cuts []Cut,
	segments []Segment,
	windowStartMs, windowEndMs int64,
	matchZeroByCaster map[string]int64,
) []Cut {
	if len(cuts) <= 1 {
		return cuts
	}
	work := make([]Cut, len(cuts))
	copy(work, cuts)
	idx := newGreedySeamIndex(segments, windowStartMs, windowEndMs)
	maxPasses := len(work)*4 + 32

	for pass := 0; pass < maxPasses; pass++ {
		work = coalesceGreedySeams(work)
		if len(work) <= 1 {
			break
		}

		// A shot shorter than the renderer's minimum would be clamped to two
		// frames and shift every following rendered seam. Merge it conservatively.
		shortIdx := -1
		for i := range work {
			if work[i].TimelineOut-work[i].TimelineIn < greedyMinShotMs {
				shortIdx = i
				break
			}
		}
		if shortIdx >= 0 {
			work = removeGreedyCut(work, shortIdx, windowStartMs, windowEndMs)
			continue
		}

		unsafe := -1
		for i := 1; i < len(work); i++ {
			if work[i].CasterID == work[i-1].CasterID {
				continue
			}
			if !idx.seamSafeAt(work[i].TimelineIn, work[i-1].CasterID, work[i].CasterID) {
				unsafe = i
				break
			}
		}
		if unsafe < 0 {
			break
		}

		prev := &work[unsafe-1]
		cur := &work[unsafe]
		lo := prev.TimelineIn + greedyMinShotMs
		hi := cur.TimelineOut - greedyMinShotMs
		if seam, ok := idx.nearestSafeSeam(prev.CasterID, cur.CasterID, cur.TimelineIn, lo, hi); ok {
			prev.TimelineOut = seam
			cur.TimelineIn = seam
			continue
		}

		removeIdx := unsafe
		if greedyBridgeCut(work[unsafe]) {
			removeIdx = unsafe
		} else if greedyBridgeCut(work[unsafe-1]) {
			removeIdx = unsafe - 1
		}
		work = removeGreedyCut(work, removeIdx, windowStartMs, windowEndMs)
	}

	// Timeline edits must keep each cut's native source coordinates consistent
	// with that caster's match-zero anchor.
	for i := range work {
		mz := matchZeroByCaster[work[i].CasterID]
		work[i].SourceIn = mz + work[i].TimelineIn
		work[i].SourceOut = mz + work[i].TimelineOut
	}
	return work
}
