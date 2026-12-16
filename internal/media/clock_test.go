package media

import (
	"math"
	"testing"
	"time"
)

func TestLongClockRoundtrip(t *testing.T) {
	for _, rate := range []int64{16000, 48000, 90000} {
		for _, hours := range []int64{0, 27, 53, 54, 96, 720} {
			for _, delta := range []int64{-1, 0, 1, 7, 2047, 47999} {
				want := hours*3600*rate + delta
				d := SampleTime(want, rate)
				if d-time.Duration(hours)*time.Hour != SampleTime(delta, rate) && delta >= 0 {
					t.Fatal(d)
				}
				if SamplesAt(d, rate) != want {
					t.Fatal(rate, hours, delta, d)
				}
			}
		}
	}
}

// Same 1 kHz carrier on both sides, 30 ms crossfade into a louder
// programme. Measure the limiter's work at the seam, independently of LUFS.
func TestTierMasterStep(t *testing.T) {
	prev := math.Inf(1)
	for _, d := range []int{12, 30, 60} {
		m := NewLiveMaster(DefaultLookaheadMasterConfig(), Budget(d))
		const seam = 8 * LiveRate
		const first = seam - LiveFade/2
		pcm := make([]float32, 19*LiveRate*2)
		for i := range len(pcm) / 2 {
			amplitude := .012
			if i >= seam {
				amplitude = .79
			}
			x := float32(amplitude * math.Sin(2*math.Pi*float64(i)/48))
			pcm[i*2], pcm[i*2+1] = x, x
		}
		a, b := make([]float32, 2*LiveFade), make([]float32, 2*LiveFade)
		for i := range len(a) {
			x := math.Sin(2 * math.Pi * float64(first+i/2) / 48)
			a[i] = float32(.012 * x)
			b[i] = float32(.79 * x)
		}
		BlendLive(pcm[2*first:2*(first+LiveFade)], a, b, 0, LiveCorrelation(a, b))
		var out []float32
		m.Push(pcm, func(block []float32) { out = append(out, block...) })
		peak := MeasureTruePeakDBTP(out)
		if math.IsNaN(peak) || peak > -0.999 {
			t.Fatalf("peak %f", peak)
		}
		// Count left-channel samples within 0.2 dB of the ceiling
		// during the first four seconds of the loud segment.
		var hot int
		for i := seam; i < seam+4*LiveRate; i++ {
			if math.Abs(float64(out[i*2])) >= math.Pow(10, -1.2/20) {
				hot++
			}
		}
		t.Logf("%ds peak=%.3f dBTP near_ceiling=%d", d, peak, hot)
		if float64(hot) >= prev {
			t.Error("insufficient pre-attenuation")
		}
		prev = float64(hot)
	}
}
