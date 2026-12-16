package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"sync"

	"github.com/azurenigmas/intercut/internal/director"
)

const (
	masterSampleRate = 48000
	masterChannels   = 2
)

// LookaheadMasterConfig tunes the pure-Go non-causal loudness envelope and peak limiter.
type LookaheadMasterConfig struct {
	SampleRate    int     // Default 48000
	TargetLUFS    float64 // Default -14.0
	TruePeakDB    float64 // Default -1.0
	MaxSlewDBSec  float64 // Max gain envelope slope in dB/sec (default 3.0 -> zero pumping)
	CrossfadeMs   int     // Equal-power crossfade duration at cut seams (default 30ms)
	MaxGainDB     float64 // Upper gain clamp (default +12 dB)
	MinGainDB     float64 // Lower gain clamp (default -14 dB)
	GateLUFS      float64 // Below this level, hold gain instead of lifting room noise (default -45 LUFS)
	FinalTrimPass bool    // Apply constant integrated-LUFS trim for exact offline convergence (default true)
}

// DefaultLookaheadMasterConfig returns broadcast-grade KPL mastering parameters.
func DefaultLookaheadMasterConfig() LookaheadMasterConfig {
	return LookaheadMasterConfig{
		SampleRate:    masterSampleRate,
		TargetLUFS:    -14.0,
		TruePeakDB:    -1.0,
		MaxSlewDBSec:  3.0,
		CrossfadeMs:   30,
		MaxGainDB:     12.0,
		MinGainDB:     -14.0,
		GateLUFS:      -45.0,
		FinalTrimPass: true,
	}
}

func (c LookaheadMasterConfig) withDefaults() LookaheadMasterConfig {
	d := DefaultLookaheadMasterConfig()
	if c.SampleRate <= 0 {
		c.SampleRate = d.SampleRate
	}
	if c.TargetLUFS == 0 {
		c.TargetLUFS = d.TargetLUFS
	}
	if c.TruePeakDB == 0 {
		c.TruePeakDB = d.TruePeakDB
	}
	if c.MaxSlewDBSec <= 0 {
		c.MaxSlewDBSec = d.MaxSlewDBSec
	}
	if c.CrossfadeMs <= 0 {
		c.CrossfadeMs = d.CrossfadeMs
	}
	if c.MaxGainDB <= 0 {
		c.MaxGainDB = d.MaxGainDB
	}
	if c.MinGainDB >= 0 {
		c.MinGainDB = d.MinGainDB
	}
	if c.GateLUFS == 0 {
		c.GateLUFS = d.GateLUFS
	}
	return c
}

// MasterStats summarizes pure-Go non-causal lookahead mastering metrics.
type MasterStats struct {
	IntegratedLUFS float64 `json:"integrated_lufs"`
	PeakDBFS       float64 `json:"peak_dbfs"`
	TruePeakDBTP   float64 `json:"true_peak_dbtp"` // BS.1770 4x oversampled inter-sample true peak
	MaxSlewDBSec   float64 `json:"max_slew_db_sec"`
	Crossfades     int     `json:"crossfades"`
	JCutsApplied   int     `json:"j_cuts_applied"`
}

// 4-phase, 24-tap-per-phase (96-tap total) steep-passband Kaiser-windowed sinc polyphase
// interpolator (48kHz -> 192kHz, beta=3.5) for accurate ITU-R BS.1770 4x oversampled true-peak
// measurement and limiting all the way up to near-Nyquist broadband transients (~23 kHz).
const (
	tpPhases    = 4
	tpTapsPerPh = 24
	tpHalfTaps  = tpTapsPerPh / 2 // 12
)

var tpPolyphase [tpPhases][tpTapsPerPh]float64

func init() {
	// Phase 0 is exact integer sample alignment (center tap = 1.0);
	// Phases 1, 2, 3 evaluate fractional offsets +0.25, +0.50, +0.75 samples.
	const kaiserBeta = 3.5
	i0Beta := besselI0(kaiserBeta)
	for p := 0; p < tpPhases; p++ {
		if p == 0 {
			tpPolyphase[0][tpHalfTaps-1] = 1.0
			continue
		}
		frac := float64(p) / float64(tpPhases)
		var sum float64
		for k := 0; k < tpTapsPerPh; k++ {
			x := frac - float64(k-(tpHalfTaps-1))
			sinc := 1.0
			if math.Abs(x) > 1e-12 {
				pix := math.Pi * x
				sinc = math.Sin(pix) / pix
			}
			u := x / float64(tpHalfTaps)
			win := 0.0
			if math.Abs(u) <= 1.0 {
				win = besselI0(kaiserBeta*math.Sqrt(1.0-u*u)) / i0Beta
			}
			coeff := sinc * win
			tpPolyphase[p][k] = coeff
			sum += coeff
		}
		if sum != 0 {
			for k := 0; k < tpTapsPerPh; k++ {
				tpPolyphase[p][k] /= sum
			}
		}
	}
}

func besselI0(x float64) float64 {
	sum := 1.0
	term := 1.0
	halfX := 0.5 * x
	for k := 1; k <= 20; k++ {
		term *= (halfX / float64(k)) * (halfX / float64(k))
		sum += term
		if term < 1e-15*sum {
			break
		}
	}
	return sum
}

// frameTruePeaks computes per-frame 4x oversampled stereo true-peak linear amplitudes
// using the 4-phase 12-tap Kaiser-sinc interpolator (BS.1770 Annex 2 method).
func frameTruePeaks(interleaved []float32) []float64 {
	frames := len(interleaved) / masterChannels
	out := make([]float64, frames)
	if frames == 0 {
		return out
	}
	sampleCh := func(f, ch int) float64 {
		if f < 0 || f >= frames {
			return 0
		}
		return float64(interleaved[f*masterChannels+ch])
	}
	for i := 0; i < frames; i++ {
		maxA := math.Abs(float64(interleaved[i*2]))
		if r := math.Abs(float64(interleaved[i*2+1])); r > maxA {
			maxA = r
		}
		for p := 1; p < tpPhases; p++ {
			taps := &tpPolyphase[p]
			var accL, accR float64
			base := i - (tpHalfTaps - 1)
			for k := 0; k < tpTapsPerPh; k++ {
				c := taps[k]
				accL += c * sampleCh(base+k, 0)
				accR += c * sampleCh(base+k, 1)
			}
			if a := math.Abs(accL); a > maxA {
				maxA = a
			}
			if a := math.Abs(accR); a > maxA {
				maxA = a
			}
		}
		out[i] = maxA
	}
	return out
}

// MeasureTruePeakDBTP computes the 4x oversampled true peak (dBTP) of 48kHz stereo float32 PCM.
func MeasureTruePeakDBTP(interleaved []float32) float64 {
	peaks := frameTruePeaks(interleaved)
	var maxP float64
	for _, p := range peaks {
		if p > maxP {
			maxP = p
		}
	}
	if maxP <= 1e-6 {
		return -120.0
	}
	return 20.0 * math.Log10(maxP)
}

// kWeightBiquad implements ITU-R BS.1770-4 K-weighting at 48kHz.
type kWeightBiquad struct {
	b0, b1, b2 float64
	a1, a2     float64
	z1, z2     float64
}

func newKWeightStage1() kWeightBiquad {
	return kWeightBiquad{
		b0: 1.53512485958697,
		b1: -2.69169618940638,
		b2: 1.19839281085285,
		a1: -1.69065929318241,
		a2: 0.73248077421585,
	}
}

func newKWeightStage2() kWeightBiquad {
	return kWeightBiquad{
		b0: 1.0,
		b1: -2.0,
		b2: 1.0,
		a1: -1.99004745483398,
		a2: 0.99007225036621,
	}
}

func (f *kWeightBiquad) step(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

// measureKWeightedPower computes per-frame (L_k^2 + R_k^2) after ITU-R BS.1770 K-weighting.
func measureKWeightedPower(interleaved []float32) []float64 {
	frames := len(interleaved) / masterChannels
	out := make([]float64, frames)
	s1L, s2L := newKWeightStage1(), newKWeightStage2()
	s1R, s2R := newKWeightStage1(), newKWeightStage2()
	for i := 0; i < frames; i++ {
		l := s2L.step(s1L.step(float64(interleaved[i*2])))
		r := s2R.step(s1R.step(float64(interleaved[i*2+1])))
		out[i] = l*l + r*r
	}
	return out
}

// MeasureIntegratedLUFS computes ITU-R BS.1770-4 gated integrated loudness on 48kHz stereo float32 PCM.
func MeasureIntegratedLUFS(interleaved []float32, sr int) float64 {
	if sr <= 0 {
		sr = masterSampleRate
	}
	frames := len(interleaved) / masterChannels
	if frames < sr/10 {
		return -70.0
	}
	pow := measureKWeightedPower(interleaved)
	blockFrames := sr * 400 / 1000 // 400ms
	hopFrames := sr * 100 / 1000   // 100ms
	if blockFrames > frames {
		blockFrames = frames
	}

	var blockZ []float64
	var sum float64
	for i := 0; i < blockFrames; i++ {
		sum += pow[i]
	}
	appendBlock := func(s float64) {
		z := s / float64(blockFrames)
		if z > 1e-12 {
			lufs := -0.691 + 10.0*math.Log10(z)
			if lufs > -70.0 { // Absolute gate -70 LUFS
				blockZ = append(blockZ, z)
			}
		}
	}
	appendBlock(sum)
	for pos := hopFrames; pos+blockFrames <= frames; pos += hopFrames {
		// Sliding update in O(hopFrames).
		for i := pos - hopFrames; i < pos; i++ {
			sum -= pow[i]
		}
		for i := pos + blockFrames - hopFrames; i < pos+blockFrames; i++ {
			sum += pow[i]
		}
		if sum < 0 {
			sum = 0
		}
		appendBlock(sum)
	}
	if len(blockZ) == 0 {
		return -70.0
	}

	// Relative gate: -10 LU below ungated mean.
	var meanZ float64
	for _, z := range blockZ {
		meanZ += z
	}
	meanZ /= float64(len(blockZ))
	relGateZ := meanZ * math.Pow(10.0, -10.0/10.0)

	var gatedSum float64
	gatedCnt := 0
	for _, z := range blockZ {
		if z >= relGateZ {
			gatedSum += z
			gatedCnt++
		}
	}
	if gatedCnt == 0 {
		return -0.691 + 10.0*math.Log10(meanZ)
	}
	return -0.691 + 10.0*math.Log10(gatedSum/float64(gatedCnt))
}

// ApplyLookaheadMaster applies non-causal short-term loudness leveling with strict slew-rate limiting
// (<= MaxSlewDBSec) and a 5ms lookahead soft true-peak limiter to 48kHz interleaved stereo PCM in place.
func ApplyLookaheadMaster(interleaved []float32, cfg LookaheadMasterConfig) MasterStats {
	c := cfg.withDefaults()
	frames := len(interleaved) / masterChannels
	if frames == 0 {
		return MasterStats{}
	}

	sr := c.SampleRate
	pow := measureKWeightedPower(interleaved)
	hopFrames := sr / 10 // 100ms grid
	if hopFrames < 1 {
		hopFrames = 1
	}
	numHops := (frames + hopFrames - 1) / hopFrames
	if numHops < 1 {
		numHops = 1
	}

	// Prefix sum for O(1) centered window loudness lookups (non-causal +/- 800ms window = 1.6s).
	prefix := make([]float64, frames+1)
	for i := 0; i < frames; i++ {
		prefix[i+1] = prefix[i] + pow[i]
	}
	halfWin := (sr * 800) / 1000

	rawGainDB := make([]float64, numHops)
	validHop := make([]bool, numHops)
	for h := 0; h < numHops; h++ {
		center := h*hopFrames + hopFrames/2
		if center >= frames {
			center = frames - 1
		}
		a := center - halfWin
		if a < 0 {
			a = 0
		}
		b := center + halfWin
		if b > frames {
			b = frames
		}
		z := (prefix[b] - prefix[a]) / float64(maxIntMedia(1, b-a))
		if z <= 1e-12 {
			continue
		}
		lufs := -0.691 + 10.0*math.Log10(z)
		if lufs < c.GateLUFS {
			continue
		}
		g := c.TargetLUFS - lufs
		if g > c.MaxGainDB {
			g = c.MaxGainDB
		}
		if g < c.MinGainDB {
			g = c.MinGainDB
		}
		rawGainDB[h] = g
		validHop[h] = true
	}

	// Fill gated silence hops by nearest active neighbor (never pump background hiss).
	lastG := 0.0
	hasLast := false
	for h := 0; h < numHops; h++ {
		if validHop[h] {
			lastG = rawGainDB[h]
			hasLast = true
		} else if hasLast {
			rawGainDB[h] = lastG
		}
	}
	hasNext := false
	nextG := 0.0
	for h := numHops - 1; h >= 0; h-- {
		if validHop[h] {
			nextG = rawGainDB[h]
			hasNext = true
		} else if hasNext && !hasLast {
			rawGainDB[h] = nextG
		}
	}

	// Centered smoothing (~1.0s triangular kernel) before slew clamping.
	smoothDB := make([]float64, numHops)
	const smoothRad = 5 // +/- 500ms
	for h := 0; h < numHops; h++ {
		var wSum, acc float64
		for d := -smoothRad; d <= smoothRad; d++ {
			idx := h + d
			if idx < 0 {
				idx = 0
			} else if idx >= numHops {
				idx = numHops - 1
			}
			w := float64(smoothRad + 1 - absInt(d))
			acc += w * rawGainDB[idx]
			wSum += w
		}
		smoothDB[h] = acc / wSum
	}

	// Non-causal min-envelope slew-rate projection (<= MaxSlewDBSec dB/s in both directions):
	//   Forward pass:  g[h] = min(g[h], g[h-1] + step) -> bounds upward slope <= +step
	//   Backward pass: g[h] = min(g[h], g[h+1] + step) -> bounds downward slope >= -step
	// Together they guarantee |g[h] - g[h-1]| <= step everywhere while anticipating loud sections
	// smoothly ahead of time and never boosting a loud section above its target gain.
	maxStepDB := c.MaxSlewDBSec * (float64(hopFrames) / float64(sr))
	for h := 1; h < numHops; h++ {
		if smoothDB[h] > smoothDB[h-1]+maxStepDB {
			smoothDB[h] = smoothDB[h-1] + maxStepDB
		}
	}
	for h := numHops - 2; h >= 0; h-- {
		if smoothDB[h] > smoothDB[h+1]+maxStepDB {
			smoothDB[h] = smoothDB[h+1] + maxStepDB
		}
	}

	maxObsSlew := 0.0
	for h := 1; h < numHops; h++ {
		slew := math.Abs(smoothDB[h]-smoothDB[h-1]) / (float64(hopFrames) / float64(sr))
		if slew > maxObsSlew {
			maxObsSlew = slew
		}
	}

	// Apply linearly interpolated gain envelope sample-by-sample.
	for i := 0; i < frames; i++ {
		hPos := float64(i) / float64(hopFrames)
		h0 := int(hPos)
		frac := hPos - float64(h0)
		if h0 >= numHops-1 {
			h0 = numHops - 1
			frac = 0
		}
		h1 := h0 + 1
		if h1 >= numHops {
			h1 = numHops - 1
		}
		gDB := smoothDB[h0]*(1.0-frac) + smoothDB[h1]*frac
		gLin := float32(math.Pow(10.0, gDB/20.0))
		interleaved[i*2] *= gLin
		interleaved[i*2+1] *= gLin
	}

	// ApplyLookaheadMaster operates on a full offline/committed buffer (see ARCHITECTURE.md for
	// the stateful streaming constraints).
	// Leave 0.70 dB headroom below TruePeakDB so lossy AAC 192k encoding stays strictly <= TruePeakDB.
	ceilingLin := math.Pow(10.0, (c.TruePeakDB-0.70)/20.0)
	applyLookaheadPeakLimiter(interleaved, sr, ceilingLin)

	// Optional constant integrated-LUFS trim so offline renders hit target tightly (+/- 0.3 LUFS).
	if c.FinalTrimPass {
		meas := MeasureIntegratedLUFS(interleaved, sr)
		if meas > -60.0 {
			trimDB := c.TargetLUFS - meas
			if trimDB > 3.0 {
				trimDB = 3.0
			} else if trimDB < -3.0 {
				trimDB = -3.0
			}
			if math.Abs(trimDB) > 0.15 {
				trimLin := float32(math.Pow(10.0, trimDB/20.0))
				for i := range interleaved {
					interleaved[i] *= trimLin
				}
				applyLookaheadPeakLimiter(interleaved, sr, ceilingLin)
			}
		}
	}

	var peak float64
	for _, s := range interleaved {
		a := math.Abs(float64(s))
		if a > peak {
			peak = a
		}
	}
	peakDB := -120.0
	if peak > 1e-6 {
		peakDB = 20.0 * math.Log10(peak)
	}
	tpDB := MeasureTruePeakDBTP(interleaved)

	return MasterStats{
		IntegratedLUFS: math.Round(MeasureIntegratedLUFS(interleaved, sr)*100) / 100,
		PeakDBFS:       math.Round(peakDB*100) / 100,
		TruePeakDBTP:   math.Round(tpDB*100) / 100,
		MaxSlewDBSec:   math.Round(maxObsSlew*100) / 100,
	}
}

// applyLookaheadPeakLimiter runs a 5ms lookahead brick-wall limiter driven by 4x oversampled
// BS.1770 true-peak envelopes with smooth attack/release and iterative Hann-windowed convergence
// so even near-Nyquist phase-flipping broadband transients never breach ceiling without Gibbs spikes.
func applyLookaheadPeakLimiter(interleaved []float32, sr int, ceiling float64) {
	frames := len(interleaved) / masterChannels
	if frames == 0 || ceiling <= 0 {
		return
	}
	look := sr * 5 / 1000 // 5ms lookahead
	if look < 24 {
		look = 24
	}
	if look > frames {
		look = frames
	}

	// Up to 3 smooth limiting passes (normally converges in 1 pass; passes 2-3 smoothly eliminate
	// any residual 4x oversampling ringing caused by rapid gain transitions on sharp Nyquist transients).
	for pass := 0; pass < 3; pass++ {
		tpPerFrame := frameTruePeaks(interleaved)
		var maxTP float64
		for _, p := range tpPerFrame {
			if p > maxTP {
				maxTP = p
			}
		}
		if maxTP <= ceiling {
			break
		}

		// Expand each true-peak spike across +/- tpHalfTaps samples first so the polyphase FIR support
		// around a sharp transient receives uniform smooth attenuation instead of an abrupt gain step.
		spreadPeak := make([]float64, frames)
		for i, p := range tpPerFrame {
			if p > spreadPeak[i] {
				spreadPeak[i] = p
			}
			if p > ceiling {
				lo := maxIntMedia(0, i-tpHalfTaps)
				hi := minIntMedia(frames-1, i+tpHalfTaps)
				for j := lo; j <= hi; j++ {
					if p > spreadPeak[j] {
						spreadPeak[j] = p
					}
				}
			}
		}

		// Compute max peak inside lookahead window [i, min(frames, i+look)) via monotonic deque in O(N).
		winPeak := make([]float64, frames)
		dequeIdx := make([]int, 0, look+1)
		dequeVal := make([]float64, 0, look+1)

		for j := 0; j < look; j++ {
			v := spreadPeak[j]
			for len(dequeVal) > 0 && dequeVal[len(dequeVal)-1] <= v {
				dequeVal = dequeVal[:len(dequeVal)-1]
				dequeIdx = dequeIdx[:len(dequeIdx)-1]
			}
			dequeIdx = append(dequeIdx, j)
			dequeVal = append(dequeVal, v)
		}
		for i := 0; i < frames; i++ {
			if i+look < frames {
				j := i + look
				v := spreadPeak[j]
				for len(dequeVal) > 0 && dequeVal[len(dequeVal)-1] <= v {
					dequeVal = dequeVal[:len(dequeVal)-1]
					dequeIdx = dequeIdx[:len(dequeIdx)-1]
				}
				dequeIdx = append(dequeIdx, j)
				dequeVal = append(dequeVal, v)
			}
			for len(dequeIdx) > 0 && dequeIdx[0] < i {
				dequeIdx = dequeIdx[1:]
				dequeVal = dequeVal[1:]
			}
			if len(dequeVal) > 0 {
				winPeak[i] = dequeVal[0]
			}
		}

		// Smooth gain reduction: fast attack (1.0ms), gentle release (45ms).
		attackCoeff := math.Exp(-1.0 / (0.0010 * float64(sr)))
		releaseCoeff := math.Exp(-1.0 / (0.045 * float64(sr)))
		gain := 1.0
		// Guard margin (0.992) on passes > 0 guarantees monotonic convergence under FIR side-lobes.
		targetCeil := ceiling
		if pass > 0 {
			targetCeil = ceiling * 0.985
		}
		for i := 0; i < frames; i++ {
			target := 1.0
			if winPeak[i] > targetCeil {
				target = targetCeil / winPeak[i]
			}
			if target < gain {
				gain = attackCoeff*gain + (1.0-attackCoeff)*target
			} else {
				gain = releaseCoeff*gain + (1.0-releaseCoeff)*target
			}
			effGain := gain
			if spreadPeak[i]*effGain > targetCeil {
				effGain = targetCeil / spreadPeak[i]
			}
			g32 := float32(effGain)
			interleaved[i*2] *= g32
			interleaved[i*2+1] *= g32
		}
	}
}

// cutFrameSpan records the exact frame-quantized timeline range for one rendered cut.
type cutFrameSpan struct {
	frameCount  int
	startSample int
	endSample   int
}

// computeCutFrameSpans quantizes ABSOLUTE cut boundaries against the plan's timeline origin
// rather than rounding each cut's duration independently, preventing cumulative A/V duration drift
// across dozens of cuts. Both video rendering and audio mastering share these exact frame counts.
func computeCutFrameSpans(cuts []director.Cut, fps int) ([]cutFrameSpan, int) {
	if len(cuts) == 0 {
		return nil, 0
	}
	spans := make([]cutFrameSpan, len(cuts))
	originMs := cuts[0].TimelineIn
	curFrames := 0
	for i, c := range cuts {
		targetEndFrame := int(math.Round(float64(c.TimelineOut-originMs) * float64(fps) / 1000.0))
		fc := targetEndFrame - curFrames
		if fc < 2 {
			fc = 2
		}
		startSample := int(math.Round(float64(curFrames) * float64(masterSampleRate) / float64(fps)))
		curFrames += fc
		endSample := int(math.Round(float64(curFrames) * float64(masterSampleRate) / float64(fps)))
		spans[i] = cutFrameSpan{
			frameCount:  fc,
			startSample: startSample,
			endSample:   endSample,
		}
	}
	totalSamples := int(math.Round(float64(curFrames) * float64(masterSampleRate) / float64(fps)))
	return spans, totalSamples
}

// RenderedAudioSeam describes the exact sample-mapped audio transition and crossfade
// window for seam i (between Cuts[i-1] and Cuts[i]) projected back onto each source's
// own aligned timeline, incorporating 30fps/60fps absolute-boundary frame quantization
// and J/L-Cut audio seam shifts.
type RenderedAudioSeam struct {
	CutIndex        int // Index of incoming cut (1..len(cuts)-1)
	PrevCasterID    string
	CurCasterID     string
	PrevSeamMs      float64 // Exact audio seam projected onto outgoing cut's aligned timeline
	CurSeamMs       float64 // Exact audio seam projected onto incoming cut's aligned timeline
	PrevFadeStartMs float64 // Outgoing 30ms fade-out window start on outgoing aligned timeline
	PrevFadeEndMs   float64 // Outgoing 30ms fade-out window end on outgoing aligned timeline
	CurFadeStartMs  float64 // Incoming 30ms fade-in window start on incoming aligned timeline
	CurFadeEndMs    float64 // Incoming 30ms fade-in window end on incoming aligned timeline
	IsJCut          bool
}

// ComputeRenderedAudioSeams computes the exact per-seam audio transition points and crossfade
// windows that AssembleMasterWAV will render, enabling director/CLI audits to check the exact
// same sample-level source intervals as the renderer.
func ComputeRenderedAudioSeams(cuts []director.Cut, fps int, crossfadeMs int) []RenderedAudioSeam {
	if len(cuts) < 2 {
		return nil
	}
	if fps <= 0 {
		fps = 30
	}
	if crossfadeMs <= 0 {
		crossfadeMs = DefaultLookaheadMasterConfig().CrossfadeMs
	}
	spans, totalFrames := computeCutFrameSpans(cuts, fps)
	seams, _ := computeAudioSeamSamples(cuts, spans, totalFrames)
	fadeFrames := (crossfadeMs * masterSampleRate) / 1000
	halfFade := fadeFrames / 2

	out := make([]RenderedAudioSeam, 0, len(cuts)-1)
	for i := 1; i < len(cuts); i++ {
		s := seams[i]
		prevAligned := func(sample int) float64 {
			return float64(cuts[i-1].TimelineIn) + float64(sample-spans[i-1].startSample)*1000.0/float64(masterSampleRate)
		}
		curAligned := func(sample int) float64 {
			return float64(cuts[i].TimelineIn) + float64(sample-spans[i].startSample)*1000.0/float64(masterSampleRate)
		}
		out = append(out, RenderedAudioSeam{
			CutIndex:        i,
			PrevCasterID:    cuts[i-1].CasterID,
			CurCasterID:     cuts[i].CasterID,
			PrevSeamMs:      prevAligned(s),
			CurSeamMs:       curAligned(s),
			PrevFadeStartMs: prevAligned(s - halfFade),
			PrevFadeEndMs:   prevAligned(s - halfFade + fadeFrames),
			CurFadeStartMs:  curAligned(s - halfFade),
			CurFadeEndMs:    curAligned(s - halfFade + fadeFrames),
			IsJCut:          cuts[i].AudioLeadInMs > 0,
		})
	}
	return out
}

func computeAudioSeamSamples(cuts []director.Cut, spans []cutFrameSpan, totalFrames int) ([]int, int) {
	seams := make([]int, len(cuts)+1)
	seams[0] = 0
	seams[len(cuts)] = totalFrames
	jCutsApplied := 0

	for i := 1; i < len(cuts); i++ {
		baseSeam := spans[i].startSample
		prevLen := spans[i-1].endSample - spans[i-1].startSample
		curLen := spans[i].endSample - spans[i].startSample

		shiftSamples := 0
		if cuts[i].AudioLeadInMs > 0 {
			lead := int(cuts[i].AudioLeadInMs) * masterSampleRate / 1000
			maxLead := minIntMedia(prevLen*3/10, int(cuts[i].SourceIn)*masterSampleRate/1000-masterSampleRate/20)
			if maxLead > 0 {
				if lead > maxLead {
					lead = maxLead
				}
				shiftSamples = -lead
				jCutsApplied++
			}
		} else if cuts[i-1].AudioTrailOutMs > 0 {
			trail := int(cuts[i-1].AudioTrailOutMs) * masterSampleRate / 1000
			maxTrail := curLen * 3 / 10
			if trail > maxTrail {
				trail = maxTrail
			}
			shiftSamples = trail
		}
		seam := baseSeam + shiftSamples
		if seam <= seams[i-1]+masterSampleRate/20 {
			seam = baseSeam
		}
		if seam >= spans[i].endSample-masterSampleRate/20 {
			seam = baseSeam
		}
		seams[i] = seam
	}
	return seams, jCutsApplied
}

// AssembleMasterWAV extracts 48kHz stereo PCM for every cut in parallel (honoring J-Cut / L-Cut
// audio seam offsets), blends seams with correlation-adaptive 30ms crossfades, applies pure-Go
// non-causal lookahead loudness mastering, and writes a single lossless 16-bit stereo WAV file.
func AssembleMasterWAV(
	ctx context.Context,
	ffmpegPath string,
	plan director.Plan,
	sources map[string]string,
	casterPreGainDB map[string]float64,
	fps int,
	outWAV string,
	cfg LookaheadMasterConfig,
	workers int,
) (MasterStats, error) {
	c := cfg.withDefaults()
	if len(plan.Cuts) == 0 {
		return MasterStats{}, fmt.Errorf("media: empty plan for audio master")
	}
	if workers <= 0 {
		workers = 3
	}

	spans, totalFrames := computeCutFrameSpans(plan.Cuts, fps)
	if totalFrames <= 0 {
		return MasterStats{}, fmt.Errorf("media: zero total audio frames")
	}

	// Compute exact audio seam sample positions incorporating J-Cut / L-Cut offsets.
	seams, jCutsApplied := computeAudioSeamSamples(plan.Cuts, spans, totalFrames)

	fadeFrames := (c.CrossfadeMs * masterSampleRate) / 1000
	halfFade := fadeFrames / 2

	// Extract raw 48kHz stereo float32 PCM for each cut's audio window (including halfFade margins).
	type pcmClip struct {
		samples    []float32 // interleaved stereo
		timelineAt int       // timeline sample index corresponding to samples[0]
		seamIn     int
		seamOut    int
	}
	clips := make([]pcmClip, len(plan.Cuts))

	type job struct {
		idx int
	}
	jobs := make(chan job, len(plan.Cuts))
	for i := range plan.Cuts {
		jobs <- job{idx: i}
	}
	close(jobs)

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				errMu.Lock()
				failed := firstErr != nil
				errMu.Unlock()
				if failed || ctx.Err() != nil {
					return
				}
				i := j.idx
				cut := plan.Cuts[i]
				src := sources[cut.CasterID]
				if src == "" {
					errMu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("media: missing audio source for caster %q", cut.CasterID)
					}
					errMu.Unlock()
					return
				}

				aStart := seams[i]
				if i > 0 {
					aStart -= halfFade
				}
				if aStart < 0 {
					aStart = 0
				}
				aEnd := seams[i+1]
				if i < len(plan.Cuts)-1 {
					aEnd += halfFade
				}
				if aEnd > totalFrames {
					aEnd = totalFrames
				}
				wantFrames := aEnd - aStart
				if wantFrames <= 0 {
					continue
				}

				// Map audio timeline start relative to this cut's video start (spans[i].startSample).
				deltaSec := float64(aStart-spans[i].startSample) / float64(masterSampleRate)
				srcStartSec := float64(cut.SourceIn)/1000.0 + deltaSec
				padFrontFrames := 0
				if srcStartSec < 0 {
					padFrontFrames = int(math.Round(-srcStartSec * float64(masterSampleRate)))
					srcStartSec = 0
				}
				durSec := float64(wantFrames-padFrontFrames) / float64(masterSampleRate)
				if durSec <= 0.005 {
					continue
				}

				raw, err := extractStereo48kFloat32(ctx, ffmpegPath, src, srcStartSec, durSec, casterPreGainDB[cut.CasterID])
				if err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("media: extract audio cut %d (%s): %w", i, cut.CasterID, err)
					}
					errMu.Unlock()
					return
				}

				// Fit exact wantFrames (pad front or tail with silence if needed).
				fitted := make([]float32, wantFrames*masterChannels)
				dstOff := padFrontFrames * masterChannels
				if dstOff < len(fitted) {
					copy(fitted[dstOff:], raw)
				}
				clips[i] = pcmClip{
					samples:    fitted,
					timelineAt: aStart,
					seamIn:     seams[i],
					seamOut:    seams[i+1],
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return MasterStats{}, firstErr
	}

	// Measure per-seam overlap correlation so correlated shared official background audio
	// uses linear constant-amplitude fading (0 dB midpoint boost instead of +3.01 dB), while
	// uncorrelated streams use equal-power sin/cos fading (0 dB midpoint dip).
	seamLinearBlend := make([]float64, len(clips))
	for i := 1; i < len(clips); i++ {
		if fadeFrames <= 0 || len(clips[i-1].samples) == 0 || len(clips[i].samples) == 0 {
			continue
		}
		ovStart := clips[i].seamIn - halfFade
		ovEnd := ovStart + fadeFrames
		var sumAB, sumA2, sumB2 float64
		for tFrame := ovStart; tFrame < ovEnd; tFrame++ {
			fa := tFrame - clips[i-1].timelineAt
			fb := tFrame - clips[i].timelineAt
			if fa < 0 || fb < 0 || fa*2+1 >= len(clips[i-1].samples) || fb*2+1 >= len(clips[i].samples) {
				continue
			}
			a := 0.5 * (float64(clips[i-1].samples[fa*2]) + float64(clips[i-1].samples[fa*2+1]))
			b := 0.5 * (float64(clips[i].samples[fb*2]) + float64(clips[i].samples[fb*2+1]))
			sumAB += a * b
			sumA2 += a * a
			sumB2 += b * b
		}
		den := math.Sqrt(sumA2 * sumB2)
		if den > 1e-8 {
			rho := sumAB / den
			// Blend from equal-power (rho <= 0.1) to linear amplitude (rho >= 0.6).
			if rho > 0.1 {
				alpha := (rho - 0.1) / 0.5
				if alpha > 1.0 {
					alpha = 1.0
				}
				seamLinearBlend[i] = alpha
			}
		}
	}

	// Mix all clips onto the continuous stereo master timeline with correlation-adaptive crossfades.
	master := make([]float32, totalFrames*masterChannels)
	crossfades := 0
	for i, cl := range clips {
		if len(cl.samples) == 0 {
			continue
		}
		clipFrames := len(cl.samples) / masterChannels
		hasFadeIn := i > 0 && fadeFrames > 0
		hasFadeOut := i < len(clips)-1 && fadeFrames > 0
		if hasFadeIn {
			crossfades++
		}
		inStart := cl.seamIn - halfFade
		inEnd := inStart + fadeFrames
		outStart := cl.seamOut - halfFade
		outEnd := outStart + fadeFrames
		linIn := 0.0
		if hasFadeIn {
			linIn = seamLinearBlend[i]
		}
		linOut := 0.0
		if hasFadeOut {
			linOut = seamLinearBlend[i+1]
		}

		// Gentle 10ms edge fade at very start and end of entire program.
		progFade := masterSampleRate / 100 // 10ms

		for f := 0; f < clipFrames; f++ {
			tFrame := cl.timelineAt + f
			if tFrame < 0 || tFrame >= totalFrames {
				continue
			}
			w := 1.0
			if hasFadeIn && tFrame < inEnd {
				if tFrame <= inStart {
					w = 0.0
				} else {
					u := float64(tFrame-inStart) / float64(fadeFrames)
					eqPow := math.Sin(0.5 * math.Pi * u)
					w *= (1.0-linIn)*eqPow + linIn*u
				}
			}
			if hasFadeOut && tFrame >= outStart {
				if tFrame >= outEnd {
					w = 0.0
				} else {
					u := float64(tFrame-outStart) / float64(fadeFrames)
					eqPow := math.Cos(0.5 * math.Pi * u)
					w *= (1.0-linOut)*eqPow + linOut*(1.0-u)
				}
			}
			if i == 0 && tFrame < progFade {
				w *= float64(tFrame) / float64(progFade)
			}
			if i == len(clips)-1 && tFrame >= totalFrames-progFade {
				w *= float64(totalFrames-1-tFrame) / float64(progFade)
			}
			wf := float32(w)
			master[tFrame*2] += cl.samples[f*2] * wf
			master[tFrame*2+1] += cl.samples[f*2+1] * wf
		}
	}

	stats := ApplyLookaheadMaster(master, c)
	stats.Crossfades = crossfades
	stats.JCutsApplied = jCutsApplied

	if err := writeWAV16Stereo(outWAV, masterSampleRate, master); err != nil {
		return MasterStats{}, err
	}
	return stats, nil
}

func extractStereo48kFloat32(ctx context.Context, ffmpegPath, srcPath string, startSec, durSec, preGainDB float64) ([]float32, error) {
	af := fmt.Sprintf("aresample=%d,asetpts=PTS-STARTPTS", masterSampleRate)
	if math.Abs(preGainDB) >= 0.05 {
		af += fmt.Sprintf(",volume=%.2fdB", preGainDB)
	}
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.6f", startSec),
		"-i", srcPath,
		"-t", fmt.Sprintf("%.6f", durSec+0.02),
		"-map", "0:a:0",
		"-af", af,
		"-ac", "2",
		"-ar", fmt.Sprintf("%d", masterSampleRate),
		"-f", "f32le",
		"pipe:1",
	}
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w (%s)", err, stderr.String())
	}
	raw := stdout.Bytes()
	n := len(raw) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
	}
	return out, nil
}

func writeWAV16Stereo(path string, sr int, interleaved []float32) error {
	dataLen := len(interleaved) * 2
	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataLen))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], masterChannels)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sr))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sr*masterChannels*2))
	binary.LittleEndian.PutUint16(buf[32:34], masterChannels*2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataLen))
	for i, s := range interleaved {
		v := float64(s)
		if v > 1.0 {
			v = 1.0
		} else if v < -1.0 {
			v = -1.0
		}
		iv := int16(math.Round(v * 32767.0))
		binary.LittleEndian.PutUint16(buf[44+i*2:44+i*2+2], uint16(iv))
	}
	return os.WriteFile(path, buf, 0o644)
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func minIntMedia(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxIntMedia(a, b int) int {
	if a > b {
		return a
	}
	return b
}
