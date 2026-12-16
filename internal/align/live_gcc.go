package align

import "math"

// MatchLiveAudio searches two recent PCM blocks that can have different
// lengths. Keeping the short block near the live edge avoids corroborating
// a new observation entirely with audio from before a pause or seek.
func MatchLiveAudio(ref, sig []float64, sr int) (AudioLagObservation, float64) {
	if sr < 8000 || min(len(ref), len(sig)) < sr*2 {
		return AudioLagObservation{}, 0
	}
	bpRef, bpSig := bandpass300To3400(ref, sr), bandpass300To3400(sig, sr)
	decim := max(1, sr/4000)
	refCoarse, sigCoarse := decimateMean(bpRef, decim), decimateMean(bpSig, decim)
	short := min(len(refCoarse), len(sigCoarse))
	lag, psr := gccPHATSubSample(refCoarse, sigCoarse, max(len(refCoarse), len(sigCoarse)), short-sr/(5*decim))
	if psr < 8 {
		return AudioLagObservation{}, 0
	}
	shift := int(math.Round(lag * float64(decim)))
	i, j := max(0, -shift), max(0, shift)
	count := min(len(bpRef)-i, len(bpSig)-j)
	if count < sr*2 {
		return AudioLagObservation{}, 0
	}
	fine := EstimateAudioLagFine(bpRef[i:i+count], bpSig[j:j+count], sr, 0, 12, 8, true)
	if fine.Valid {
		shift += int(math.Round(fine.OffsetMs * float64(sr) / 1000))
	}
	i, j = max(0, -shift), max(0, shift)
	count = min(len(bpRef)-i, len(bpSig)-j)
	if count < sr*2 {
		return AudioLagObservation{}, 0
	}
	x, y := bpRef[i:i+count], bpSig[j:j+count]
	left := liveCoherence(x[:count/2], y[:count/2])
	right := liveCoherence(x[count/2:], y[count/2:])
	score := (left + right) / 2
	// Independent halves reject unrelated speech and music that happen to
	// produce a high GCC peak in one short portion of the search window.
	if min(left, right) < .065 || score < .12 {
		return AudioLagObservation{}, score
	}
	exact := float64(shift)
	if fine.Valid {
		delta := fine.OffsetMs * float64(sr) / 1000
		exact += delta - math.Round(delta)
	}
	return AudioLagObservation{OffsetMs: exact * 1000 / float64(sr), PSR: psr, Valid: true}, score
}

func liveCoherence(a, b []float64) float64 {
	var aa, bb, ab float64
	for i := 0; i < len(a); i += 2 {
		x, y := a[i], b[i]
		aa += x * x
		bb += y * y
		ab += x * y
	}
	if aa < 1e-7 || bb < 1e-7 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}
