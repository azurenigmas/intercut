package asr

import (
	"math"
	"math/cmplx"
)

// CancelStats summarizes official-stream acoustic cancellation quality for one caster.
type CancelStats struct {
	Algorithm      string  `json:"algorithm,omitempty"`  // "pbfdaf" or "wiener"
	FineLagSamples int     `json:"fine_lag_samples"`     // Sub-frame sample delay of caster relative to official (+ means caster lags official)
	FineLagMs      float64 `json:"fine_lag_ms"`          // FineLagSamples in milliseconds
	DriftPPM       float64 `json:"drift_ppm,omitempty"`  // Estimated clock drift in parts-per-million
	GCCSNR         float64 `json:"gcc_snr"`              // Peak-to-std ratio of GCC-PHAT correlation
	FilterNorm     float64 `json:"filter_norm"`          // L2 norm of fitted filter weights (near 0 if caster muted official audio)
	ERLEdB         float64 `json:"erle_db,omitempty"`    // Measured silence-period Echo Return Loss Enhancement in dB
	Partitions     int     `json:"partitions,omitempty"` // Number of PBFDAF frequency-domain partitions (0 for Wiener)
	Applied        bool    `json:"applied"`              // True when a reliable official audio match was found and subtracted
}

// CancelOfficialAudio subtracts the aligned official broadcast audio (ref) from a co-streamer's
// audio (sig) using GCC-PHAT sub-millisecond delay estimation + a block-wise 65-tap Wiener FIR filter.
// Both ref and sig must be 16kHz mono PCM aligned to the same match-time origin (e.g. via KPLAligner).
// The returned cleaned PCM contains almost exclusively the co-streamer's own microphone voice,
// allowing Silero VAD to detect real caster pauses even when official commentary plays underneath.
func CancelOfficialAudio(ref, sig *PCM16Mono) (*PCM16Mono, CancelStats) {
	if ref == nil || sig == nil || len(ref.Samples) < 16000 || len(sig.Samples) < 16000 || ref.SampleRate != sig.SampleRate {
		return sig, CancelStats{}
	}
	sr := sig.SampleRate
	n := len(sig.Samples)
	if len(ref.Samples) < n {
		n = len(ref.Samples)
	}

	// Step 1: Sub-millisecond delay search via GCC-PHAT over up to 16s of audio (+/- 0.5s search range).
	// 16s @ 16kHz -> 512K FFT (4x faster than 60s while still achieving >80-sigma GCC SNR).
	probeLen := n
	if probeLen > 16*sr {
		probeLen = 16 * sr
	}
	lag, snr := findFineDelayGCC(ref.Samples[:probeLen], sig.Samples[:probeLen], sr/2)
	stats := CancelStats{
		Algorithm:      "wiener",
		FineLagSamples: lag,
		FineLagMs:      round2(float64(lag) * 1000.0 / float64(sr)),
		GCCSNR:         round2(snr),
	}
	// If GCC-PHAT SNR is low (< 8.0), the caster either muted the official audio completely
	// or is not broadcasting the same feed -> leave audio untouched.
	if snr < 8.0 {
		return sig, stats
	}

	// Step 2: Shift official reference by exact integer sample lag.
	rAligned := make([]float64, len(sig.Samples))
	for i := 0; i < len(sig.Samples); i++ {
		srcIdx := i - lag
		if srcIdx >= 0 && srcIdx < len(ref.Samples) {
			rAligned[i] = ref.Samples[srcIdx]
		}
	}

	// Step 3: Solve and apply 65-tap Wiener FIR filter in overlapping 120s blocks (handles slow clock drift
	// or caster adjusting OBS official volume mid-game, and works identically on 60s live windows).
	const halfTaps = 32
	blockLen := 120 * sr
	if blockLen > len(sig.Samples) {
		blockLen = len(sig.Samples)
	}
	clean := make([]float64, len(sig.Samples))
	copy(clean, sig.Samples)

	var normSum float64
	var normCnt int
	for start := 0; start < len(sig.Samples); start += blockLen {
		end := start + blockLen
		if end > len(sig.Samples) {
			end = len(sig.Samples)
		}
		// Ensure last tail block has enough samples for unbiased Wiener estimation.
		fitStart := start
		if end-fitStart < 20*sr && fitStart > 0 {
			fitStart = end - 20*sr
			if fitStart < 0 {
				fitStart = 0
			}
		}

		// Re-check local lag drift (+/- 20ms) on later blocks to stay locked across long recordings.
		localLag := 0
		if start > 0 && end-fitStart >= 15*sr {
			l, lSnr := findFineDelayGCC(rAligned[fitStart:fitStart+15*sr], sig.Samples[fitStart:fitStart+15*sr], sr/50)
			if lSnr >= 8.0 {
				localLag = l
			}
		}

		rBlock := rAligned[fitStart:end]
		if localLag != 0 {
			shifted := make([]float64, end-fitStart)
			for i := range shifted {
				srcIdx := fitStart + i - localLag
				if srcIdx >= 0 && srcIdx < len(rAligned) {
					shifted[i] = rAligned[srcIdx]
				}
			}
			rBlock = shifted
		}

		h := solveWienerFIR(rBlock, sig.Samples[fitStart:end], halfTaps)
		hNorm := vectorNorm(h)
		normSum += hNorm
		normCnt++

		// Safety guard: never allow unstable amplification (OBS capture gain is <= ~1.8).
		if hNorm < 0.03 || hNorm > 2.5 {
			continue
		}

		// Apply FIR subtraction to [start, end).
		offset := start - fitStart
		for i := start; i < end; i++ {
			bi := i - fitStart
			var est float64
			for k := -halfTaps; k <= halfTaps; k++ {
				ri := bi - k
				if ri >= 0 && ri < len(rBlock) {
					est += h[k+halfTaps] * rBlock[ri]
				}
			}
			clean[i] = sig.Samples[i] - est
			_ = offset
		}
	}

	if normCnt > 0 {
		stats.FilterNorm = round2(normSum / float64(normCnt))
	}
	stats.Applied = stats.FilterNorm >= 0.03 && stats.FilterNorm <= 2.5
	if !stats.Applied {
		return sig, stats
	}
	stats.ERLEdB = round2(estimateSilenceERLE(sig.Samples, clean, sr))
	return &PCM16Mono{
		SampleRate: sr,
		Samples:    clean,
	}, stats
}

// findFineDelayGCC computes GCC-PHAT cross-correlation via radix-2 FFT to locate the exact sample lag.
func findFineDelayGCC(ref, sig []float64, maxLag int) (bestLag int, snr float64) {
	n := len(ref)
	if len(sig) < n {
		n = len(sig)
	}
	if n < 1024 {
		return 0, 0
	}
	if maxLag >= n/2 {
		maxLag = n/2 - 1
	}

	nfft := nextPow2(2 * n)
	R := make([]complex128, nfft)
	S := make([]complex128, nfft)
	for i := 0; i < n; i++ {
		R[i] = complex(ref[i], 0)
		S[i] = complex(sig[i], 0)
	}
	fftInPlace(R, false)
	fftInPlace(S, false)

	// G = S * conj(R) / (|S * conj(R)| + eps)
	G := make([]complex128, nfft)
	for i := 0; i < nfft; i++ {
		v := S[i] * cmplx.Conj(R[i])
		mag := cmplx.Abs(v)
		if mag > 1e-9 {
			G[i] = v / complex(mag+1e-8, 0)
		}
	}
	fftInPlace(G, true)

	bestVal := -1e9
	var sum, sumSq float64
	count := 0
	for lag := -maxLag; lag <= maxLag; lag++ {
		idx := lag
		if idx < 0 {
			idx += nfft
		}
		v := real(G[idx])
		sum += v
		sumSq += v * v
		count++
		if v > bestVal {
			bestVal = v
			bestLag = lag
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
	return bestLag, (bestVal - mean) / math.Sqrt(variance)
}

// solveWienerFIR solves the regularized symmetric Toeplitz Wiener-Hopf system R_rr * h = r_ry
// for tap offsets [-halfTaps .. +halfTaps].
func solveWienerFIR(r, y []float64, halfTaps int) []float64 {
	L := 2*halfTaps + 1
	n := len(r)
	if len(y) < n {
		n = len(y)
	}
	if n < L*4 {
		return make([]float64, L)
	}

	// Direct autocorrelation R_rr[0..L-1] and cross-correlation r_ry[-half..+half]
	// (only 65 lags -> ~4M mul-adds on 120s audio, ~10ms in Go with zero giant FFT allocation).
	auto := make([]float64, L)
	for lag := 0; lag < L; lag++ {
		var s float64
		limit := n - lag
		for i := 0; i < limit; i++ {
			s += r[i] * r[i+lag]
		}
		auto[lag] = s
	}
	if auto[0] < 1e-6 {
		return make([]float64, L)
	}

	rhs := make([]float64, L)
	for k := 0; k < L; k++ {
		d := k - halfTaps // r[i - d] * y[i]
		var s float64
		if d >= 0 {
			for i := d; i < n; i++ {
				s += y[i] * r[i-d]
			}
		} else {
			limit := n + d
			for i := 0; i < limit; i++ {
				s += y[i] * r[i-d]
			}
		}
		rhs[k] = s
	}

	// Build regularized LxL matrix and solve via Gaussian elimination with partial pivoting.
	reg := auto[0]*1e-3 + 1e-6
	A := make([][]float64, L)
	for i := 0; i < L; i++ {
		row := make([]float64, L+1)
		for j := 0; j < L; j++ {
			d := i - j
			if d < 0 {
				d = -d
			}
			row[j] = auto[d]
		}
		row[i] += reg
		row[L] = rhs[i]
		A[i] = row
	}
	return gaussianSolve(A, L)
}

func gaussianSolve(A [][]float64, n int) []float64 {
	for col := 0; col < n; col++ {
		pivot := col
		maxAbs := math.Abs(A[col][col])
		for row := col + 1; row < n; row++ {
			if v := math.Abs(A[row][col]); v > maxAbs {
				maxAbs = v
				pivot = row
			}
		}
		if maxAbs < 1e-12 {
			continue
		}
		if pivot != col {
			A[col], A[pivot] = A[pivot], A[col]
		}
		diag := A[col][col]
		for row := col + 1; row < n; row++ {
			factor := A[row][col] / diag
			if factor == 0 {
				continue
			}
			for j := col; j <= n; j++ {
				A[row][j] -= factor * A[col][j]
			}
		}
	}
	x := make([]float64, n)
	for i := n - 1; i >= 0; i-- {
		sum := A[i][n]
		for j := i + 1; j < n; j++ {
			sum -= A[i][j] * x[j]
		}
		if math.Abs(A[i][i]) > 1e-12 {
			x[i] = sum / A[i][i]
		}
	}
	return x
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

// fftInPlace computes an iterative radix-2 Cooley-Tukey FFT (or IFFT when invert=true).
func fftInPlace(a []complex128, invert bool) {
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

func vectorNorm(v []float64) float64 {
	var s float64
	for _, x := range v {
		s += x * x
	}
	return math.Sqrt(s)
}
