package align

import (
	"math"
	"math/cmplx"
)

// AudioLagObservation holds one GCC-PHAT delay measurement between a reference stream and a caster stream.
// Positive OffsetMs means the caster stream is delayed behind the reference (sig[t + offset] ~= ref[t]).
type AudioLagObservation struct {
	OffsetMs float64 `json:"offset_ms"`
	PSR      float64 `json:"psr"` // Peak-to-Sidelobe Ratio (sigma above noise floor)
	Valid    bool    `json:"valid"`
}

// EstimateAudioLagCoarseToFine estimates delay across a wide search window (+/- maxLagSec, e.g. 15s)
// by running a 4kHz decimated bandpass GCC-PHAT coarse search followed by a 16kHz fine refinement
// with parabolic sub-sample interpolation.
func EstimateAudioLagCoarseToFine(ref, sig []float64, sr int, maxLagSec float64, minPSR float64) AudioLagObservation {
	if sr < 8000 || len(ref) < sr || len(sig) < sr {
		return AudioLagObservation{}
	}
	if minPSR <= 0 {
		minPSR = 8.0
	}
	if maxLagSec <= 0 {
		maxLagSec = 15.0
	}

	bpRef := bandpass300To3400(ref, sr)
	bpSig := bandpass300To3400(sig, sr)

	// Decimate to ~4kHz for fast wide-range search.
	decim := sr / 4000
	if decim < 1 {
		decim = 1
	}
	coarseSR := sr / decim
	refC := decimateMean(bpRef, decim)
	sigC := decimateMean(bpSig, decim)

	maxLagC := int(math.Round(maxLagSec * float64(coarseSR)))
	minOverlapC := coarseSR
	if minLen := minIntAlign(len(refC), len(sigC)); minOverlapC > minLen/2 {
		minOverlapC = minLen / 2
	}
	coarseLagSamples, coarsePSR := gccPHATSubSample(refC, sigC, maxLagC, minOverlapC)
	if coarsePSR < minPSR {
		return AudioLagObservation{
			OffsetMs: coarseLagSamples * 1000.0 / float64(coarseSR),
			PSR:      coarsePSR,
			Valid:    false,
		}
	}
	coarseMs := coarseLagSamples * 1000.0 / float64(coarseSR)

	// Refine at full sample rate within +/- 30ms around coarseMs.
	fine := EstimateAudioLagFine(bpRef, bpSig, sr, coarseMs, 30.0, minPSR, true)
	if fine.Valid {
		return fine
	}
	return AudioLagObservation{
		OffsetMs: coarseMs,
		PSR:      coarsePSR,
		Valid:    true,
	}
}

// EstimateAudioLagFine searches within expectedOffsetMs +/- searchHalfMs at full sample rate
// with parabolic sub-sample interpolation. Set alreadyBandpassed=true to skip redundant filtering.
func EstimateAudioLagFine(ref, sig []float64, sr int, expectedOffsetMs, searchHalfMs, minPSR float64, alreadyBandpassed bool) AudioLagObservation {
	if sr <= 0 || len(ref) < 1024 || len(sig) < 1024 {
		return AudioLagObservation{}
	}
	if minPSR <= 0 {
		minPSR = 8.0
	}
	if searchHalfMs <= 0 {
		searchHalfMs = 60.0
	}

	rIn := ref
	sIn := sig
	if !alreadyBandpassed {
		rIn = bandpass300To3400(ref, sr)
		sIn = bandpass300To3400(sig, sr)
	}

	shiftSamples := int(math.Round(expectedOffsetMs * float64(sr) / 1000.0))
	n := len(sIn)
	if len(rIn) < n {
		n = len(rIn)
	}
	rShifted := make([]float64, n)
	validOverlap := 0
	for i := 0; i < n; i++ {
		srcIdx := i - shiftSamples
		if srcIdx >= 0 && srcIdx < len(rIn) {
			rShifted[i] = rIn[srcIdx]
			validOverlap++
		}
	}
	if validOverlap < sr/2 {
		return AudioLagObservation{}
	}

	maxLag := int(math.Round(searchHalfMs * float64(sr) / 1000.0))
	minOverlap := sr / 2
	if minOverlap > n/2 {
		minOverlap = n / 2
	}
	deltaLag, psr := gccPHATSubSample(rShifted, sIn[:n], maxLag, minOverlap)
	totalLag := float64(shiftSamples) + deltaLag
	return AudioLagObservation{
		OffsetMs: totalLag * 1000.0 / float64(sr),
		PSR:      psr,
		Valid:    psr >= minPSR,
	}
}

type biquadFilter struct {
	b0, b1, b2 float64
	a1, a2     float64
	z1, z2     float64
}

func makeHPF(sr int, fc float64) biquadFilter {
	w0 := 2.0 * math.Pi * fc / float64(sr)
	c := math.Cos(w0)
	s := math.Sin(w0)
	alpha := s / math.Sqrt2
	a0 := 1.0 + alpha
	return biquadFilter{
		b0: ((1.0 + c) / 2.0) / a0,
		b1: (-(1.0 + c)) / a0,
		b2: ((1.0 + c) / 2.0) / a0,
		a1: (-2.0 * c) / a0,
		a2: (1.0 - alpha) / a0,
	}
}

func makeLPF(sr int, fc float64) biquadFilter {
	w0 := 2.0 * math.Pi * fc / float64(sr)
	c := math.Cos(w0)
	s := math.Sin(w0)
	alpha := s / math.Sqrt2
	a0 := 1.0 + alpha
	return biquadFilter{
		b0: ((1.0 - c) / 2.0) / a0,
		b1: (1.0 - c) / a0,
		b2: ((1.0 - c) / 2.0) / a0,
		a1: (-2.0 * c) / a0,
		a2: (1.0 - alpha) / a0,
	}
}

func (f *biquadFilter) step(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

func bandpass300To3400(samples []float64, sr int) []float64 {
	out := make([]float64, len(samples))
	if sr <= 8000 {
		copy(out, samples)
		return out
	}
	hp := makeHPF(sr, 300.0)
	lp := makeLPF(sr, 3400.0)
	for i, x := range samples {
		out[i] = lp.step(hp.step(x))
	}
	return out
}

func decimateMean(samples []float64, factor int) []float64 {
	if factor <= 1 {
		return samples
	}
	n := len(samples) / factor
	out := make([]float64, n)
	inv := 1.0 / float64(factor)
	for i := 0; i < n; i++ {
		var sum float64
		base := i * factor
		for j := 0; j < factor; j++ {
			sum += samples[base+j]
		}
		out[i] = sum * inv
	}
	return out
}

func gccPHATSubSample(ref, sig []float64, maxLag int, minOverlap int) (float64, float64) {
	nr := len(ref)
	ns := len(sig)
	minN := nr
	if ns < minN {
		minN = ns
	}
	if minN < 256 {
		return 0, 0
	}
	if minOverlap < 128 {
		minOverlap = 128
	}
	if minOverlap > minN {
		minOverlap = minN
	}

	// Positive lag (+L): sig[i] ~= ref[i - L], overlap = min(ns - L, nr) >= minOverlap => L <= ns - minOverlap.
	// Negative lag (-K): sig[i] ~= ref[i + K], overlap = min(ns, nr - K) >= minOverlap => K <= nr - minOverlap.
	maxPos := ns - minOverlap
	if maxPos > maxLag {
		maxPos = maxLag
	}
	maxNeg := nr - minOverlap
	if maxNeg > maxLag {
		maxNeg = maxLag
	}
	if maxPos < 0 || maxNeg < 0 || (maxPos == 0 && maxNeg == 0) {
		return 0, 0
	}

	// Zero-pad to >= nr + ns for exact linear cross-correlation without circular wrap-around.
	nfft := nextPow2Align(nr + ns)
	R := make([]complex128, nfft)
	S := make([]complex128, nfft)
	for i := 0; i < nr; i++ {
		R[i] = complex(ref[i], 0)
	}
	for i := 0; i < ns; i++ {
		S[i] = complex(sig[i], 0)
	}
	fftAlign(R, false)
	fftAlign(S, false)

	G := make([]complex128, nfft)
	for i := 0; i < nfft; i++ {
		v := S[i] * cmplx.Conj(R[i])
		mag := cmplx.Abs(v)
		if mag > 1e-9 {
			G[i] = v / complex(mag+1e-8, 0)
		}
	}
	fftAlign(G, true)

	atLag := func(lag int) float64 {
		idx := lag
		if idx < 0 {
			idx += nfft
		}
		return real(G[idx])
	}

	bestVal := -1e9
	bestInt := 0
	var sum, sumSq float64
	count := 0
	for lag := -maxNeg; lag <= maxPos; lag++ {
		v := atLag(lag)
		sum += v
		sumSq += v * v
		count++
		if v > bestVal {
			bestVal = v
			bestInt = lag
		}
	}
	if count == 0 {
		return 0, 0
	}
	mean := sum / float64(count)
	variance := sumSq/float64(count) - mean*mean
	if variance < 1e-12 {
		variance = 1e-12
	}
	psr := (bestVal - mean) / math.Sqrt(variance)

	frac := 0.0
	if bestInt > -maxNeg && bestInt < maxPos {
		ym1 := atLag(bestInt - 1)
		y0 := bestVal
		yp1 := atLag(bestInt + 1)
		denom := ym1 - 2.0*y0 + yp1
		if math.Abs(denom) > 1e-12 {
			delta := 0.5 * (ym1 - yp1) / denom
			if delta > -0.5 && delta < 0.5 {
				frac = delta
			}
		}
	}
	return float64(bestInt) + frac, psr
}

func minIntAlign(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func nextPow2Align(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

func fftAlign(a []complex128, invert bool) {
	n := len(a)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	for length := 2; length <= n; length <<= 1 {
		ang := -2.0 * math.Pi / float64(length)
		if invert {
			ang = -ang
		}
		wlen := complex(math.Cos(ang), math.Sin(ang))
		half := length >> 1
		for i := 0; i < n; i += length {
			w := complex(1, 0)
			for j := 0; j < half; j++ {
				u := a[i+j]
				v := a[i+j+half] * w
				a[i+j] = u + v
				a[i+j+half] = u - v
				w *= wlen
			}
		}
	}
	if invert {
		invN := complex(1.0/float64(n), 0)
		for i := range a {
			a[i] *= invN
		}
	}
}
