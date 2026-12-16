package asr

import (
	"math"
	"math/cmplx"
	"sort"
)

// PBFDAFOptions tunes the Partitioned Block Frequency-Domain Adaptive Filter.
type PBFDAFOptions struct {
	BlockSize       int     // Hop size B in samples (default 128 -> 8ms @ 16kHz; FFT size N=2B)
	Partitions      int     // Number of frequency-domain partitions M (default 20 -> 160ms tail @ 16kHz)
	PreDelaySamples int     // Acausal margin shifted into reference (default 64 -> 4ms pre-ringing margin)
	ShadowMu        float64 // Aggressive adaptation step for shadow filter (default 0.45)
	MainMu          float64 // Conservative DTD-gated step for main filter (default 0.18)
	RegFloor        float64 // Per-bin power regularization floor (default 1e-4)
	WarmupSec       float64 // Offline pre-convergence warmup seconds (default 3.0)
}

// DefaultPBFDAFOptions returns KPL-tuned defaults covering up to 160ms room reverb + OBS buffer paths.
func DefaultPBFDAFOptions() PBFDAFOptions {
	return PBFDAFOptions{
		BlockSize:       128,
		Partitions:      20,
		PreDelaySamples: 64,
		ShadowMu:        0.45,
		MainMu:          0.18,
		RegFloor:        1e-4,
		WarmupSec:       3.0,
	}
}

func (o PBFDAFOptions) withDefaults() PBFDAFOptions {
	def := DefaultPBFDAFOptions()
	if o.BlockSize <= 0 {
		o.BlockSize = def.BlockSize
	}
	// Ensure power of two.
	o.BlockSize = nextPow2(o.BlockSize)
	if o.Partitions <= 0 {
		o.Partitions = def.Partitions
	}
	if o.PreDelaySamples < 0 {
		o.PreDelaySamples = def.PreDelaySamples
	}
	if o.ShadowMu <= 0 {
		o.ShadowMu = def.ShadowMu
	}
	if o.MainMu <= 0 {
		o.MainMu = def.MainMu
	}
	if o.RegFloor <= 0 {
		o.RegFloor = def.RegFloor
	}
	if o.WarmupSec < 0 {
		o.WarmupSec = def.WarmupSec
	}
	return o
}

// biquad is a Direct Form II Transposed second-order IIR filter.
type biquad struct {
	b0, b1, b2 float64
	a1, a2     float64
	z1, z2     float64
}

func newHighpassBiquad(sr int, fc float64) biquad {
	w0 := 2.0 * math.Pi * fc / float64(sr)
	c := math.Cos(w0)
	s := math.Sin(w0)
	alpha := s / math.Sqrt2
	a0 := 1.0 + alpha
	return biquad{
		b0: ((1.0 + c) / 2.0) / a0,
		b1: (-(1.0 + c)) / a0,
		b2: ((1.0 + c) / 2.0) / a0,
		a1: (-2.0 * c) / a0,
		a2: (1.0 - alpha) / a0,
	}
}

func newLowpassBiquad(sr int, fc float64) biquad {
	w0 := 2.0 * math.Pi * fc / float64(sr)
	c := math.Cos(w0)
	s := math.Sin(w0)
	alpha := s / math.Sqrt2
	a0 := 1.0 + alpha
	return biquad{
		b0: ((1.0 - c) / 2.0) / a0,
		b1: (1.0 - c) / a0,
		b2: ((1.0 - c) / 2.0) / a0,
		a1: (-2.0 * c) / a0,
		a2: (1.0 - alpha) / a0,
	}
}

func (f *biquad) process(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

// Bandpass300To3400 applies a 2nd-order Butterworth 300-3400Hz voice-band filter
// to suppress low-frequency rumble and high-frequency codec artifacts before GCC-PHAT.
func Bandpass300To3400(samples []float64, sr int) []float64 {
	if len(samples) == 0 || sr <= 8000 {
		out := make([]float64, len(samples))
		copy(out, samples)
		return out
	}
	hp := newHighpassBiquad(sr, 300.0)
	lp := newLowpassBiquad(sr, 3400.0)
	out := make([]float64, len(samples))
	for i, x := range samples {
		out[i] = lp.process(hp.process(x))
	}
	return out
}

// findSubSampleDelayGCC computes GCC-PHAT with parabolic sub-sample peak interpolation.
func findSubSampleDelayGCC(ref, sig []float64, maxLag int) (bestLag float64, snr float64) {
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
	bestIntLag := 0
	var sum, sumSq float64
	count := 0
	atLag := func(lag int) float64 {
		idx := lag
		if idx < 0 {
			idx += nfft
		}
		return real(G[idx])
	}
	for lag := -maxLag; lag <= maxLag; lag++ {
		v := atLag(lag)
		sum += v
		sumSq += v * v
		count++
		if v > bestVal {
			bestVal = v
			bestIntLag = lag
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
	snr = (bestVal - mean) / math.Sqrt(variance)

	// Parabolic interpolation around bestIntLag.
	frac := 0.0
	if bestIntLag > -maxLag && bestIntLag < maxLag {
		ym1 := atLag(bestIntLag - 1)
		y0 := bestVal
		yp1 := atLag(bestIntLag + 1)
		denom := ym1 - 2.0*y0 + yp1
		if math.Abs(denom) > 1e-12 {
			delta := 0.5 * (ym1 - yp1) / denom
			if delta > -0.5 && delta < 0.5 {
				frac = delta
			}
		}
	}
	return float64(bestIntLag) + frac, snr
}

// EstimateDelayAndDrift estimates initial sub-sample lag (at t=0) and crystal clock drift (ppm)
// between ref and sig by running periodic bandpass GCC-PHAT probes and a robust Theil-Sen median slope.
// Positive lag means sig lags behind ref (sig[i] ~= ref[i - lag(i)]).
// Positive driftPPM means lag grows over time (sig clock runs slightly faster than ref).
func EstimateDelayAndDrift(ref, sig []float64, sr int) (lag0 float64, driftPPM float64, peakSNR float64) {
	n := len(ref)
	if len(sig) < n {
		n = len(sig)
	}
	if n < sr || sr <= 0 {
		return 0, 0, 0
	}

	// Step 1: Initial coarse probe on first up to 8s with +/-0.5s range (short enough to avoid drift smear).
	probeLen := n
	if probeLen > 8*sr {
		probeLen = 8 * sr
	}
	bpRef0 := Bandpass300To3400(ref[:probeLen], sr)
	bpSig0 := Bandpass300To3400(sig[:probeLen], sr)
	initLag, initSNR := findSubSampleDelayGCC(bpRef0, bpSig0, sr/2)
	peakSNR = initSNR
	if initSNR < 8.0 {
		return initLag, 0, initSNR
	}

	// For short tracks (< 35s), skip multi-point drift slope estimation.
	if n < 35*sr {
		return initLag, 0, initSNR
	}

	// Step 2: Measure local lag across evenly spaced 4s probes (8..16 probes across the track
	// so even 2 discrete step jumps leave >=70% flat intervals detectable by staircase verification).
	winLen := 4 * sr
	numProbes := n / (10 * sr)
	if numProbes < 8 {
		numProbes = 8
	}
	if numProbes > 16 {
		numProbes = 16
	}
	step := (n - winLen) / (numProbes - 1)
	if step < winLen/2 {
		step = winLen / 2
	}
	intInitLag := int(math.Round(initLag))
	fineMaxLag := sr / 10 // +/-100ms around initial lag (covers up to ~200ppm over 8+ minutes)

	type obs struct {
		centerSample float64
		lag          float64
	}
	var points []obs
	for pIdx := 0; pIdx < numProbes; pIdx++ {
		start := pIdx * step
		if start+winLen > n {
			start = n - winLen
		}
		// Align ref slice by intInitLag before fine search so drift stays centered.
		rSlice := make([]float64, winLen)
		for i := 0; i < winLen; i++ {
			idx := start + i - intInitLag
			if idx >= 0 && idx < len(ref) {
				rSlice[i] = ref[idx]
			}
		}
		bpR := Bandpass300To3400(rSlice, sr)
		bpS := Bandpass300To3400(sig[start:start+winLen], sr)
		deltaLag, snr := findSubSampleDelayGCC(bpR, bpS, fineMaxLag)
		if snr > peakSNR {
			peakSNR = snr
		}
		if snr >= 8.0 {
			points = append(points, obs{
				centerSample: float64(start) + 0.5*float64(winLen),
				lag:          float64(intInitLag) + deltaLag,
			})
		}
	}

	if len(points) < 3 {
		return initLag, 0, peakSNR
	}

	// Step 3: Robust Theil-Sen median slope across well-separated point pairs (dx >= max(10s, n/3))
	// so sub-sample rounding noise on closely spaced probes never dilutes ppm precision.
	minPairDx := float64(10 * sr)
	if third := float64(n) / 3.0; third > minPairDx {
		minPairDx = third
	}
	var slopes []float64
	for i := 0; i < len(points); i++ {
		for j := i + 1; j < len(points); j++ {
			dx := points[j].centerSample - points[i].centerSample
			if dx < minPairDx {
				continue
			}
			slopes = append(slopes, (points[j].lag-points[i].lag)/dx)
		}
	}
	if len(slopes) == 0 {
		return initLag, 0, peakSNR
	}
	sort.Float64s(slopes)
	medSlope := slopes[len(slopes)/2] // samples per sample
	ppm := medSlope * 1e6
	// Clamp to realistic crystal drift bounds (+/- 250 ppm).
	if math.Abs(ppm) > 250.0 {
		ppm = 0
		medSlope = 0
	}
	// Suppress noise-floor slopes below 2 ppm unless long track confirms them.
	if math.Abs(ppm) < 2.0 {
		ppm = 0
		medSlope = 0
	}

	// Re-anchor intercept at sample 0 via median residual.
	intercepts := make([]float64, len(points))
	lags := make([]float64, len(points))
	for i, p := range points {
		intercepts[i] = p.lag - medSlope*p.centerSample
		lags[i] = p.lag
	}
	sort.Float64s(intercepts)
	sort.Float64s(lags)
	intercept := intercepts[len(intercepts)/2]
	medLag := lags[len(lags)/2]

	// Linearity & staircase verification: only apply continuous Farrow clock-drift resampling when
	// probes hug a straight line across at least 85% of the track AND do not form flat plateaus
	// separated by 1-2 discrete recording splices / CDN frame drops.
	if medSlope != 0 {
		linErrs := make([]float64, len(points))
		constErrs := make([]float64, len(points))
		for i, p := range points {
			linErrs[i] = math.Abs(p.lag - (intercept + medSlope*p.centerSample))
			constErrs[i] = math.Abs(p.lag - medLag)
		}
		sort.Float64s(linErrs)
		sort.Float64s(constErrs)
		p85Idx := int(math.Floor(0.85 * float64(len(points)-1)))
		linMedErr := linErrs[len(points)/2]
		linP85Err := linErrs[p85Idx]
		constP85Err := constErrs[p85Idx]
		if linMedErr > 2.0 || linP85Err > 3.5 || linP85Err >= 0.45*constP85Err {
			return medLag, 0, peakSNR
		}

		// Staircase check: if >=48% of adjacent probe intervals are essentially flat while the
		// top 2 largest jumps account for >68% of total lag excursion, treat as discrete step jumps.
		if len(points) >= 4 {
			flatCount := 0
			deltas := make([]float64, 0, len(points)-1)
			totalAbsDelta := 0.0
			for i := 1; i < len(points); i++ {
				dx := points[i].centerSample - points[i-1].centerSample
				expStep := math.Abs(medSlope * dx)
				dl := math.Abs(points[i].lag - points[i-1].lag)
				deltas = append(deltas, dl)
				totalAbsDelta += dl
				if expStep > 0.35 && dl < 0.40*expStep {
					flatCount++
				}
			}
			sort.Float64s(deltas)
			top2 := deltas[len(deltas)-1]
			if len(deltas) >= 2 {
				top2 += deltas[len(deltas)-2]
			}
			flatRatio := float64(flatCount) / float64(len(deltas))
			if flatRatio >= 0.48 && totalAbsDelta > 1e-6 && top2/totalAbsDelta > 0.68 {
				return medLag, 0, peakSNR
			}
		}
	}
	// Refine verified linear ramp with OLS over inliers for minimum-variance sub-0.1ppm precision.
	if medSlope != 0 {
		var sx, sy, sxx, sxy float64
		cnt := 0.0
		for _, p := range points {
			if math.Abs(p.lag-(intercept+medSlope*p.centerSample)) <= 2.0 {
				sx += p.centerSample
				sy += p.lag
				sxx += p.centerSample * p.centerSample
				sxy += p.centerSample * p.lag
				cnt++
			}
		}
		if cnt >= 4 {
			denom := cnt*sxx - sx*sx
			if denom > 1e-6 {
				olsSlope := (cnt*sxy - sx*sy) / denom
				olsIntercept := (sy - olsSlope*sx) / cnt
				if math.Abs(olsSlope*1e6) <= 250.0 {
					return olsIntercept, olsSlope * 1e6, peakSNR
				}
			}
		}
	}
	return intercept, ppm, peakSNR
}

// ResampleReferenceFarrow shifts and clock-drift-compensates ref using 4-point cubic Lagrange
// (Farrow fractional delay) interpolation so out[i] aligns with sig[i] + preDelay samples.
func ResampleReferenceFarrow(ref []float64, outLen int, lag0 float64, driftPPM float64, preDelay int) []float64 {
	out := make([]float64, outLen)
	if len(ref) < 4 || outLen <= 0 {
		return out
	}
	driftRate := driftPPM * 1e-6
	baseShift := float64(preDelay) - lag0
	maxIdx := len(ref) - 1

	sampleAt := func(i int) float64 {
		if i < 0 || i > maxIdx {
			return 0
		}
		return ref[i]
	}

	for i := 0; i < outLen; i++ {
		pos := float64(i) + baseShift - driftRate*float64(i)
		if pos < -1 || pos > float64(maxIdx+1) {
			continue
		}
		idx := int(math.Floor(pos))
		f := pos - float64(idx)
		// 4-point cubic Lagrange interpolation around idx: x[idx-1], x[idx], x[idx+1], x[idx+2].
		c0 := -f * (f - 1.0) * (f - 2.0) / 6.0
		c1 := (f + 1.0) * (f - 1.0) * (f - 2.0) / 2.0
		c2 := -(f + 1.0) * f * (f - 2.0) / 2.0
		c3 := (f + 1.0) * f * (f - 1.0) / 6.0
		out[i] = c0*sampleAt(idx-1) + c1*sampleAt(idx) + c2*sampleAt(idx+1) + c3*sampleAt(idx+2)
	}
	return out
}

// PBFDAFCanceller implements a streaming Dual-Filter (Shadow + Main) Partitioned Block
// Frequency-Domain Adaptive Filter with overlap-save convolution and double-talk protection.
// It runs without CGO in both offline analysis and live streams.
type PBFDAFCanceller struct {
	B        int // Block hop size (128)
	N        int // FFT size (256 = 2*B)
	M        int // Number of partitions (e.g. 20 -> 160ms @ 16kHz)
	shadowMu float64
	mainMu   float64
	regFloor float64
	head     int            // Ring index of most recent reference spectrum
	xPrev    []float64      // Previous B reference samples for overlap-save
	xHist    [][]complex128 // M x N circular buffer of reference spectra
	wShadow  [][]complex128 // M x N shadow adaptive filter weights
	wMain    [][]complex128 // M x N main (output) filter weights
	power    []float64      // Smoothed per-bin total reference power across all M partitions

	// Reusable scratch buffers (zero per-block heap allocation in steady state).
	fftBuf   []complex128
	yShadowF []complex128
	yMainF   []complex128
	eShadowF []complex128
	eMainF   []complex128
	gradBuf  []complex128

	// Smoothed energy trackers for shadow->main copy gating and DTD.
	eMicSmooth    float64
	eMainSmooth   float64
	eShadowSmooth float64
	eYMainSmooth  float64
	blocksSeen    int
}

// NewPBFDAFCanceller initializes a streaming PBFDAF instance.
func NewPBFDAFCanceller(opts PBFDAFOptions) *PBFDAFCanceller {
	o := opts.withDefaults()
	B := o.BlockSize
	N := 2 * B
	M := o.Partitions

	xHist := make([][]complex128, M)
	wShadow := make([][]complex128, M)
	wMain := make([][]complex128, M)
	for m := 0; m < M; m++ {
		xHist[m] = make([]complex128, N)
		wShadow[m] = make([]complex128, N)
		wMain[m] = make([]complex128, N)
	}

	return &PBFDAFCanceller{
		B:        B,
		N:        N,
		M:        M,
		shadowMu: o.ShadowMu,
		mainMu:   o.MainMu,
		regFloor: o.RegFloor,
		xPrev:    make([]float64, B),
		xHist:    xHist,
		wShadow:  wShadow,
		wMain:    wMain,
		power:    make([]float64, N),
		fftBuf:   make([]complex128, N),
		yShadowF: make([]complex128, N),
		yMainF:   make([]complex128, N),
		eShadowF: make([]complex128, N),
		eMainF:   make([]complex128, N),
		gradBuf:  make([]complex128, N),
	}
}

// ResetHistory clears reference delay line and energy trackers while preserving learned weights
// (used after an offline warmup pass so t=0 starts already converged).
func (p *PBFDAFCanceller) ResetHistory() {
	for i := range p.xPrev {
		p.xPrev[i] = 0
	}
	for m := 0; m < p.M; m++ {
		for k := 0; k < p.N; k++ {
			p.xHist[m][k] = 0
		}
	}
	p.head = 0
	p.eMicSmooth = 0
	p.eMainSmooth = 0
	p.eShadowSmooth = 0
	p.eYMainSmooth = 0
}

// FilterNorm returns the L2 norm of the main filter weights in the time-domain equivalent scale.
func (p *PBFDAFCanceller) FilterNorm() float64 {
	var sumSq float64
	invN := 1.0 / float64(p.N)
	for m := 0; m < p.M; m++ {
		for k := 0; k < p.N; k++ {
			c := p.wMain[m][k]
			sumSq += real(c)*real(c) + imag(c)*imag(c)
		}
	}
	// Parseval's theorem: sum(|W[k]|^2) / N == sum(w[n]^2).
	return math.Sqrt(sumSq * invN)
}

// ProcessBlock filters one block of B aligned reference and mic samples into dst (length B).
func (p *PBFDAFCanceller) ProcessBlock(refBlock, micBlock, dst []float64) {
	B := p.B
	N := p.N
	M := p.M
	p.blocksSeen++

	// 1. Build 2B overlap-save reference frame [xPrev, refBlock] and compute FFT.
	p.head--
	if p.head < 0 {
		p.head = M - 1
	}
	curX := p.xHist[p.head]
	for i := 0; i < B; i++ {
		curX[i] = complex(p.xPrev[i], 0)
		curX[B+i] = complex(refBlock[i], 0)
		p.xPrev[i] = refBlock[i]
	}
	fftInPlace(curX, false)

	// 2. Partitioned frequency-domain convolution for both Shadow and Main filters + power update.
	for k := 0; k < N; k++ {
		p.yShadowF[k] = 0
		p.yMainF[k] = 0
	}
	var refTotalEnergy float64
	for k := 0; k < N; k++ {
		var binPow float64
		var ys, ym complex128
		for m := 0; m < M; m++ {
			idx := p.head + m
			if idx >= M {
				idx -= M
			}
			xm := p.xHist[idx][k]
			binPow += real(xm)*real(xm) + imag(xm)*imag(xm)
			ys += p.wShadow[m][k] * xm
			ym += p.wMain[m][k] * xm
		}
		p.yShadowF[k] = ys
		p.yMainF[k] = ym
		p.power[k] = 0.88*p.power[k] + 0.12*binPow
		refTotalEnergy += binPow
	}

	// 3. IFFT echo estimates; valid linear-convolution samples occupy indices [B..2B-1].
	fftInPlace(p.yShadowF, true)
	fftInPlace(p.yMainF, true)

	var eMic, eMain, eShadow, eYMain, eYShadow, crossMicY, crossMicShadow float64
	for i := 0; i < B; i++ {
		mVal := micBlock[i]
		ym := real(p.yMainF[B+i])
		ys := real(p.yShadowF[B+i])
		em := mVal - ym
		es := mVal - ys
		dst[i] = em

		eMic += mVal * mVal
		eMain += em * em
		eShadow += es * es
		eYMain += ym * ym
		eYShadow += ys * ys
		crossMicY += mVal * ym
		crossMicShadow += mVal * ys

		p.eShadowF[i] = 0
		p.eShadowF[B+i] = complex(es, 0)
		p.eMainF[i] = 0
		p.eMainF[B+i] = complex(em, 0)
	}

	// Scale-invariant double-talk detector for the Main filter using normalized correlation
	// between mic and predicted main echo:
	// - Pure echo (even after OBS volume gain change): corrMicY ~= +1.0
	// - Double-talk (mic = near-end voice + echo): corrMicY^2 ~= eEcho / (eVoice + eEcho) << 0.5
	mainConverged := p.eYMainSmooth > 1e-6 && p.blocksSeen > 16
	corrMicY := 0.0
	if eMic > 1e-9 && eYMain > 1e-9 {
		corrMicY = crossMicY / math.Sqrt(eMic*eYMain)
	}
	corrMicShadow := 0.0
	if eMic > 1e-9 && eYShadow > 1e-9 {
		corrMicShadow = crossMicShadow / math.Sqrt(eMic*eYShadow)
	}
	isMainDoubleTalk := mainConverged && corrMicY < 0.65 && eMic > 1.35*eYMain

	// Smooth energies (~160ms time constant at 8ms/block).
	const alphaE = 0.12
	if p.blocksSeen == 1 {
		p.eMicSmooth = eMic
		p.eMainSmooth = eMain
		p.eShadowSmooth = eShadow
		p.eYMainSmooth = eYMain
	} else {
		p.eMicSmooth = (1-alphaE)*p.eMicSmooth + alphaE*eMic
		p.eMainSmooth = (1-alphaE)*p.eMainSmooth + alphaE*eMain
		p.eShadowSmooth = (1-alphaE)*p.eShadowSmooth + alphaE*eShadow
		p.eYMainSmooth = (1-alphaE)*p.eYMainSmooth + alphaE*eYMain
	}

	// Skip adaptation when reference is silent.
	if refTotalEnergy < 1e-7 {
		return
	}

	// 4. Shadow filter always adapts with error-regularized NLMS (never frozen by stale Main DTD)
	// so if the acoustic echo path shifts mid-stream (H1 -> H2), Shadow reconverges rapidly.
	// During genuine near-end double-talk, per-bin |E[k]|^2 regularization naturally brakes updates.
	fftInPlace(p.eShadowF, false)
	p.updateWeightsRegularized(p.wShadow, p.eShadowF, p.shadowMu, 1.5)

	// 5. Shadow -> Main weight promotion: gated by Shadow's own correlation & BOTH instantaneous and
	// smoothed energy reduction (not by stale Main's isMainDoubleTalk). Requiring eShadow < 0.90*eMain
	// prevents stale double-talk averages from overwriting a pristine Main filter right when speech ends,
	// while still promoting immediately after an echo path change (H1 -> H2).
	shadowReliable := corrMicShadow > 0.60 || !mainConverged
	shadowBetter := shadowReliable && eShadow < 0.90*eMain && p.eShadowSmooth < 0.85*p.eMainSmooth && p.eShadowSmooth < 0.70*p.eMicSmooth
	shadowDiverged := p.eShadowSmooth > 1.35*p.eMicSmooth+1e-5 && p.eMainSmooth < p.eShadowSmooth
	if shadowBetter {
		for m := 0; m < M; m++ {
			copy(p.wMain[m], p.wShadow[m])
		}
		p.eMainSmooth = p.eShadowSmooth
		if eShadow < eMain {
			for i := 0; i < B; i++ {
				dst[i] = micBlock[i] - real(p.yShadowF[B+i])
			}
		}
	} else if shadowDiverged {
		// Reset runaway shadow back to trusted main weights only when main is actively reducing mic energy;
		// if main itself has lost lock (echo path change), zero-leak shadow gently instead of locking onto stale main.
		if p.eMainSmooth < 0.75*p.eMicSmooth {
			for m := 0; m < M; m++ {
				copy(p.wShadow[m], p.wMain[m])
			}
			p.eShadowSmooth = p.eMainSmooth
		} else {
			for m := 0; m < M; m++ {
				for k := 0; k < N; k++ {
					p.wShadow[m][k] *= complex(0.85, 0)
				}
			}
		}
	} else if !isMainDoubleTalk && eMain < 0.50*eMic {
		// 6. DTD-gated fine adaptation on Main filter during verified single-talk.
		fftInPlace(p.eMainF, false)
		p.updateWeightsRegularized(p.wMain, p.eMainF, p.mainMu, 1.0)
	}

	// Safety guard: check SMOOTHED energy (~160ms) so momentary destructive interference during
	// double-talk (mic = voice + echo ~= 0 on a single 8ms frame) never shrinks converged weights.
	if p.eMainSmooth > 2.0*p.eMicSmooth+1e-4 {
		copy(dst, micBlock)
		for m := 0; m < M; m++ {
			for k := 0; k < N; k++ {
				p.wMain[m][k] *= complex(0.92, 0)
			}
		}
	}
}

func (p *PBFDAFCanceller) updateWeightsRegularized(W [][]complex128, errSpec []complex128, step float64, errReg float64) {
	B := p.B
	N := p.N
	M := p.M
	// In unscaled-FFT / (1/N)-IFFT overlap-save PBFDAF, conj(X)*E / P is dimensionless.
	// Adding errReg * |E[k]|^2 to the denominator implements optimal step-size double-talk damping.
	for m := 0; m < M; m++ {
		idx := p.head + m
		if idx >= M {
			idx -= M
		}
		xm := p.xHist[idx]
		for k := 0; k < N; k++ {
			ek := errSpec[k]
			errPow := real(ek)*real(ek) + imag(ek)*imag(ek)
			denom := p.power[k] + errReg*errPow + p.regFloor
			p.gradBuf[k] = cmplx.Conj(xm[k]) * ek * complex(step/denom, 0)
		}
		// Constrained PBFDAF: enforce causal time-domain length B by zeroing second half of gradient.
		fftInPlace(p.gradBuf, true)
		for i := B; i < N; i++ {
			p.gradBuf[i] = 0
		}
		for i := 0; i < B; i++ {
			p.gradBuf[i] = complex(real(p.gradBuf[i]), 0)
		}
		fftInPlace(p.gradBuf, false)
		wm := W[m]
		for k := 0; k < N; k++ {
			wm[k] += p.gradBuf[k]
		}
	}
}

// CancelOfficialAudioPBFDAF subtracts aligned official broadcast audio from a co-streamer's
// audio using bandpass GCC-PHAT delay+drift estimation, 4-point Farrow fractional resampling,
// and a streaming Dual-Filter PBFDAF with Double-Talk Detection.
func CancelOfficialAudioPBFDAF(ref, sig *PCM16Mono, opts PBFDAFOptions) (*PCM16Mono, CancelStats) {
	o := opts.withDefaults()
	if ref == nil || sig == nil || len(ref.Samples) < 16000 || len(sig.Samples) < 16000 || ref.SampleRate != sig.SampleRate {
		return sig, CancelStats{Algorithm: "pbfdaf", Partitions: o.Partitions}
	}
	sr := sig.SampleRate

	lag0, driftPPM, snr := EstimateDelayAndDrift(ref.Samples, sig.Samples, sr)
	stats := CancelStats{
		Algorithm:      "pbfdaf",
		FineLagSamples: int(math.Round(lag0)),
		FineLagMs:      round2(lag0 * 1000.0 / float64(sr)),
		DriftPPM:       round2(driftPPM),
		GCCSNR:         round2(snr),
		Partitions:     o.Partitions,
	}
	if snr < 8.0 {
		return sig, stats
	}

	// Clock-drift-locked & pre-delay-shifted reference track via 4-point Farrow interpolation.
	rAligned := ResampleReferenceFarrow(ref.Samples, len(sig.Samples), lag0, driftPPM, o.PreDelaySamples)

	canceller := NewPBFDAFCanceller(o)
	B := canceller.B
	tmpOut := make([]float64, B)

	// Offline warmup pass on first WarmupSec (up to 3s) so weights are already converged at t=0.
	warmupSamples := int(math.Round(o.WarmupSec * float64(sr)))
	if warmupSamples > len(sig.Samples) {
		warmupSamples = len(sig.Samples)
	}
	if warmupSamples >= 4*B {
		for pos := 0; pos+B <= warmupSamples; pos += B {
			canceller.ProcessBlock(rAligned[pos:pos+B], sig.Samples[pos:pos+B], tmpOut)
		}
		canceller.ResetHistory()
	}

	// Main streaming pass over full track.
	clean := make([]float64, len(sig.Samples))
	copy(clean, sig.Samples)
	for pos := 0; pos+B <= len(sig.Samples); pos += B {
		canceller.ProcessBlock(rAligned[pos:pos+B], sig.Samples[pos:pos+B], clean[pos:pos+B])
	}

	norm := canceller.FilterNorm()
	erle := estimateSilenceERLE(sig.Samples, clean, sr)
	stats.FilterNorm = round2(norm)
	stats.ERLEdB = round2(erle)
	stats.Applied = norm >= 0.02 && norm <= 3.0 && erle >= 1.5
	if !stats.Applied {
		return sig, stats
	}
	return &PCM16Mono{
		SampleRate: sr,
		Samples:    clean,
	}, stats
}

// estimateSilenceERLE computes the 85th-percentile 500ms-window attenuation (rawDB - cleanDB)
// across active windows (rawRMS > -40 dBFS), reflecting official-audio cancellation depth during caster silence.
func estimateSilenceERLE(raw, clean []float64, sr int) float64 {
	n := len(raw)
	if len(clean) < n {
		n = len(clean)
	}
	win := sr / 2 // 500ms windows
	if win <= 0 || n < win {
		return 0
	}
	var erles []float64
	for pos := 0; pos+win <= n; pos += win {
		var rSq, cSq float64
		for i := 0; i < win; i++ {
			rv := raw[pos+i]
			cv := clean[pos+i]
			rSq += rv * rv
			cSq += cv * cv
		}
		rDB := linearToDBFS(math.Sqrt(rSq / float64(win)))
		if rDB < -40.0 {
			continue
		}
		cDB := linearToDBFS(math.Sqrt(cSq / float64(win)))
		erles = append(erles, rDB-cDB)
	}
	if len(erles) == 0 {
		return 0
	}
	sort.Float64s(erles)
	idx := int(math.Floor(0.85 * float64(len(erles)-1)))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(erles) {
		idx = len(erles) - 1
	}
	return erles[idx]
}
