package media

import "math"

// ProgramMeter measures post-limiter 400 ms momentary K-weighted channel
// contributions. Their powers sum to the programme momentary loudness.
type ProgramMeter struct {
	filters      [2][2]kWeightBiquad
	sums         [2]float64
	history      [4][2]float64
	frames, hops int
	initialized  bool
}

func (m *ProgramMeter) Push(pcm []float32) (levels [2]float64, changed bool) {
	if !m.initialized {
		for ch := range 2 {
			m.filters[ch] = [2]kWeightBiquad{newKWeightStage1(), newKWeightStage2()}
		}
		m.initialized = true
	}
	for i := 0; i+1 < len(pcm); i += 2 {
		for ch := range 2 {
			f := &m.filters[ch]
			y := f[1].step(f[0].step(float64(pcm[i+ch])))
			m.sums[ch] += y * y
		}
		m.frames++
		if m.frames != LiveRate/10 {
			continue
		}
		m.history[m.hops%4] = m.sums
		m.sums = [2]float64{}
		m.hops++
		m.frames = 0
		if m.hops < 4 {
			continue
		}
		for ch := range 2 {
			var sum float64
			for _, hop := range m.history {
				sum += hop[ch]
			}
			levels[ch] = -.691 + 10*math.Log10(max(1e-12, sum/(.4*LiveRate)))
		}
		changed = true
	}
	return
}
