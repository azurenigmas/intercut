package director

import (
	"math"
	"sort"
	"strings"
)

var objectiveClimaxTerms = []struct {
	term   string
	weight float64
}{
	{"五杀", 0.55}, {"四杀", 0.45}, {"三杀", 0.35}, {"双杀", 0.25}, {"单杀", 0.30},
	{"团灭", 0.45}, {"一波", 0.35}, {"水晶", 0.35}, {"风暴龙王", 0.40}, {"抢龙", 0.45},
	{"暗影主宰", 0.25}, {"暗影暴君", 0.25}, {"高地", 0.22}, {"开团", 0.25},
	{"反打", 0.25}, {"瞬秒", 0.30}, {"秒了", 0.25}, {"丝血", 0.25}, {"闪现", 0.15},
}

// BuildGameEnergyCurve constructs an objective [0, 1] match excitement curve E_game(t) at 1s steps.
// When officialID and officialRMS (20ms RMS envelope) are available, it fuses official broadcast
// acoustic intensity bursts with official ASR climax keyword density.
// When no official stream exists, it falls back to multi-caster synchronized excitement consensus.
func BuildGameEnergyCurve(
	officialID string,
	segments []Segment,
	envOriginMs, envStepMs int64,
	officialRMS []float64,
	winStartMs, winEndMs int64,
) GameEnergyCurve {
	return buildGameEnergyCurveWithChat(officialID, segments, envOriginMs, envStepMs, officialRMS, winStartMs, winEndMs, nil)
}

func buildGameEnergyCurveWithChat(
	officialID string,
	segments []Segment,
	envOriginMs, envStepMs int64,
	officialRMS []float64,
	winStartMs, winEndMs int64,
	peaks []ChatPeak,
) GameEnergyCurve {
	const stepMs = int64(1000)
	if winEndMs <= winStartMs {
		return GameEnergyCurve{OriginMs: winStartMs, StepMs: stepMs}
	}
	bins := int((winEndMs-winStartMs+stepMs-1)/stepMs) + 1
	vals := make([]float64, bins)

	// 1. Official broadcast acoustic intensity (20ms RMS -> 1s peak-weighted z-score).
	if officialID != "" && len(officialRMS) > 20 && envStepMs > 0 {
		binDB := make([]float64, bins)
		validDB := make([]float64, 0, bins)
		for b := 0; b < bins; b++ {
			t0 := winStartMs + int64(b)*stepMs
			t1 := t0 + stepMs
			i0 := int((t0 - envOriginMs) / envStepMs)
			i1 := int((t1 - envOriginMs) / envStepMs)
			if i0 < 0 {
				i0 = 0
			}
			if i1 > len(officialRMS) {
				i1 = len(officialRMS)
			}
			if i1 <= i0 {
				binDB[b] = -60.0
				continue
			}
			var sumSq float64
			for i := i0; i < i1; i++ {
				v := officialRMS[i]
				sumSq += v * v
			}
			rms := math.Sqrt(sumSq / float64(i1-i0))
			db := -60.0
			if rms > 1e-6 {
				db = 20.0 * math.Log10(rms)
			}
			binDB[b] = db
			if db > -48.0 {
				validDB = append(validDB, db)
			}
		}
		if len(validDB) >= 5 {
			med, madScale := medianAndMAD(validDB)
			for b := 0; b < bins; b++ {
				z := (binDB[b] - med) / madScale
				// Map z in [-1.0, +2.5] -> [0.0, 0.72] via smooth ramp.
				score := (z + 0.4) / 2.8
				if score < 0 {
					score = 0
				}
				if score > 0.75 {
					score = 0.75
				}
				vals[b] += score
			}
		}

		// 2. Official commentary climax lexical boost (strictly intersected with [winStartMs, winEndMs)).
		for _, seg := range segments {
			if seg.CasterID != officialID {
				continue
			}
			s0 := maxInt64(seg.StartMs, winStartMs)
			s1 := minInt64(seg.EndMs, winEndMs)
			if s1 <= s0 {
				continue
			}
			boost := lexicalClimaxWeight(seg.Text)
			if boost <= 0 {
				continue
			}
			b0 := clampBin(int((s0-winStartMs)/stepMs), bins)
			b1 := int((s1 - winStartMs + stepMs - 1) / stepMs)
			if b1 > bins {
				b1 = bins
			}
			for b := b0; b < b1; b++ {
				vals[b] += boost
			}
		}
	} else {
		// Fallback without official stream: multi-caster synchronized excitement consensus.
		casterActiveHigh := make([]map[string]struct{}, bins)
		for b := range casterActiveHigh {
			casterActiveHigh[b] = map[string]struct{}{}
		}
		for _, seg := range segments {
			if !seg.IsUsable() {
				continue
			}
			s0 := maxInt64(seg.StartMs, winStartMs)
			s1 := minInt64(seg.EndMs, winEndMs)
			if s1 <= s0 {
				continue
			}
			ex := seg.EnergyScore + lexicalClimaxWeight(seg.Text)
			if ex < 1.35 {
				continue
			}
			b0 := clampBin(int((s0-winStartMs)/stepMs), bins)
			b1 := int((s1 - winStartMs + stepMs - 1) / stepMs)
			if b1 > bins {
				b1 = bins
			}
			for b := b0; b < b1; b++ {
				casterActiveHigh[b][seg.CasterID] = struct{}{}
			}
		}
		for b := 0; b < bins; b++ {
			k := len(casterActiveHigh[b])
			switch {
			case k >= 3:
				vals[b] = 0.90
			case k == 2:
				vals[b] = 0.55
			case k == 1:
				vals[b] = 0.20
			}
		}
	}

	// 2b. Optional authorized cross-room chat peaks. Contributions are clipped to the
	// requested window, weighted by covered seconds and merged by maximum per bucket
	// (never summed), then pass through the unchanged smoothing and rounding below.
	if len(peaks) > 0 {
		chatAdd := make([]float64, bins)
		for _, peak := range peaks {
			base, ok := chatPeakWeight(peak)
			if !ok {
				continue
			}
			t0 := maxInt64(peak.TimelineMS-ChatPeakHalfWindowMs, winStartMs)
			t1 := minInt64(peak.TimelineMS+ChatPeakHalfWindowMs, winEndMs)
			if t1 <= t0 {
				continue
			}
			b0 := int((t0 - winStartMs) / stepMs)
			b1 := int((t1 - 1 - winStartMs) / stepMs)
			if b0 < 0 {
				b0 = 0
			}
			if b1 >= bins {
				b1 = bins - 1
			}
			for b := b0; b <= b1; b++ {
				bs := winStartMs + int64(b)*stepMs
				be := bs + stepMs
				start := maxInt64(t0, bs)
				end := minInt64(t1, be)
				if end <= start {
					continue
				}
				contrib := base * float64(end-start) / 1000.0
				if contrib > chatAdd[b] {
					chatAdd[b] = contrib
				}
			}
		}
		for b := range vals {
			if chatAdd[b] > 0 {
				vals[b] += chatAdd[b]
			}
		}
	}

	// 3. Mild 3-second triangular smoothing + clamp to [0, 1].
	smoothed := make([]float64, bins)
	for b := 0; b < bins; b++ {
		wSum := 0.5 * vals[b]
		norm := 0.5
		if b > 0 {
			wSum += 0.25 * vals[b-1]
			norm += 0.25
		}
		if b+1 < bins {
			wSum += 0.25 * vals[b+1]
			norm += 0.25
		}
		v := wSum / norm
		if v < 0 {
			v = 0
		}
		if v > 1.0 {
			v = 1.0
		}
		smoothed[b] = math.Round(v*1000) / 1000
	}

	return GameEnergyCurve{
		OriginMs: winStartMs,
		StepMs:   stepMs,
		Values:   smoothed,
	}
}

// ValueAt returns the mean objective match excitement in [startMs, endMs] within [0, 1].
func (c GameEnergyCurve) ValueAt(startMs, endMs int64) float64 {
	if len(c.Values) == 0 || c.StepMs <= 0 {
		return 0.35 // Neutral prior when no curve was supplied
	}
	if endMs <= startMs {
		endMs = startMs + c.StepMs
	}
	b0 := clampBin(int((startMs-c.OriginMs)/c.StepMs), len(c.Values))
	b1 := clampBin(int((endMs-c.OriginMs)/c.StepMs), len(c.Values))
	if b1 < b0 {
		b1 = b0
	}
	var sum float64
	for b := b0; b <= b1; b++ {
		sum += c.Values[b]
	}
	return sum / float64(b1-b0+1)
}

func lexicalClimaxWeight(text string) float64 {
	w := 0.0
	for _, item := range objectiveClimaxTerms {
		if strings.Contains(text, item.term) {
			w += item.weight
		}
	}
	if w > 0.55 {
		w = 0.55
	}
	return w
}

func clampBin(idx, n int) int {
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func medianAndMAD(vals []float64) (float64, float64) {
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	med := cp[len(cp)/2]
	devs := make([]float64, len(cp))
	for i, v := range cp {
		devs[i] = math.Abs(v - med)
	}
	sort.Float64s(devs)
	scale := devs[len(devs)/2] * 1.4826
	if scale < 2.0 {
		scale = 2.0
	}
	return med, scale
}
