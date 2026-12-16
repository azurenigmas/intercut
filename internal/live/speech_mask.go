package live

import (
	"math"

	"github.com/azurenigmas/intercut/internal/media"
)

// Two 16 ms decisions per 32 ms VAD block on the original source clock.
// Compare to nearby programme power, so a quiet microphone is not
// penalized for another broadcaster's gain.
type pauseMap struct {
	origin int64
	levels []float32
	speech []float32
}

func pauseLevels(rms []float64, probs, silero []float32) []float32 {
	prefix := make([]float64, len(rms)+1)
	for i, x := range rms {
		prefix[i+1] = prefix[i] + x*x
	}
	levels := make([]float32, 2*len(rms))
	for i := range rms {
		levels[2*i], levels[2*i+1] = 2, 2
		if i < 2 || i+3 > len(rms) {
			continue
		}
		// Use about five seconds of history and at most one already
		// buffered second beyond the seam. Neither pass waits for input.
		a, b := max(0, i-156), min(len(rms), i+32)
		power := (prefix[b] - prefix[a]) / float64(b-a)
		local := (prefix[i+2] - prefix[i-1]) / 3
		if !(power > 1e-8 && local >= 0) {
			continue
		}
		risk := float32(math.Sqrt(local/power)) / .48
		if probs == nil {
			risk *= 1.6
		} // no TEN runtime: require local RMS <= 30% of context
		// Independently check the unprocessed room mix. Do not use
		// segment hangover as evidence about an individual fade.
		if silero != nil {
			if i+2 > len(silero) {
				continue
			}
			mean := (silero[i-1] + silero[i] + silero[i+1]) / 3
			if !(mean >= 0 && mean <= 1) {
				continue
			}
			risk = max(risk, mean/.46)
			// The fade window can reach into the next Silero block. Keep a
			// seam off the leading edge of a rising onset.
			if i+3 <= len(silero) {
				wide := (silero[i-1] + silero[i] + silero[i+1] + silero[i+2]) / 4
				if !(wide >= 0 && wide <= 1) || wide > .46 {
					continue
				}
			}
		}
		for k := i * 2; k < i*2+2; k++ {
			cost := risk
			if probs != nil {
				if k+4 > len(probs) {
					continue
				}
				var sum float32
				for _, v := range probs[k-2 : k+4] {
					sum += v
				}
				cost = max(cost, sum/(6*.44))
			}
			levels[k] = cost
		}
	}
	return levels
}

func (t *tracking) pauseMap() *pauseMap {
	if v := t.lane.safety.Load(); v != nil {
		return v.pauses
	}
	return nil
}

// The incoming lead must not contain a strong unsegmented interjection.
// End before the last guard block to avoid scoring the intended onset.
func (t *tracking) clearLead(from, through int64) bool {
	m := t.pauseMap()
	if m == nil || len(m.speech) == 0 {
		return true
	}
	first := (t.aligned(from, media.LiveRate)/3 - m.origin) / 256
	last := (t.aligned(through, media.LiveRate)/3-m.origin)/256 - 3
	if first < 0 || last > int64(len(m.speech)) {
		return false
	}
	run := 0
	for i := first; i < last; i++ {
		if !(m.speech[i] >= 0 && m.speech[i] <= 1) {
			return false
		}
		if m.speech[i] >= .80 {
			run++
			if run >= 5 {
				return false
			}
		} else {
			run = 0
		}
	}
	return true
}

func (t *tracking) pauseRisk(at int64) float32 {
	m := t.pauseMap()
	if m == nil {
		return 0
	}
	i := t.aligned(at, media.LiveRate)/3 - m.origin
	if i < 0 || i/(vadBlock/2) >= int64(len(m.levels)) {
		return 2
	}
	return m.levels[i/(vadBlock/2)]
}
