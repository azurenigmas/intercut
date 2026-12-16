package asr

import (
	"math"
	"math/rand"
	"testing"
)

func TestCancelOfficialAudioPBFDAF_LongReverbAndDoubleTalk(t *testing.T) {
	sr := 16000
	n := 8 * sr
	rng := rand.New(rand.NewSource(7))

	// Generate colored speech-like official reference noise.
	ref := make([]float64, n)
	var lp float64
	for i := range ref {
		lp = 0.72*lp + 0.28*(rng.Float64()*2-1)
		ref[i] = 0.35 * lp
	}

	// Simulate an 85ms room acoustic echo path (far beyond 65-tap Wiener's 4ms window):
	// direct path at +14 samples + strong early reflections at +220 (+13.7ms), +640 (+40ms), +1280 (+80ms).
	echoTaps := []struct {
		delay int
		gain  float64
	}{
		{14, 0.55},
		{220, 0.28},
		{640, 0.18},
		{1280, 0.10},
	}

	sig := make([]float64, n)
	for i := range sig {
		for _, tap := range echoTaps {
			if i-tap.delay >= 0 {
				sig[i] += tap.gain * ref[i-tap.delay]
			}
		}
		// Add near-end caster voice (double-talk) during [4.5s .. 6.2s].
		if i >= int(4.5*float64(sr)) && i < int(6.2*float64(sr)) {
			tSec := float64(i) / float64(sr)
			sig[i] += 0.28 * (math.Sin(2*math.Pi*310*tSec) + 0.5*math.Sin(2*math.Pi*620*tSec))
		}
	}

	refPCM := &PCM16Mono{SampleRate: sr, Samples: ref}
	sigPCM := &PCM16Mono{SampleRate: sr, Samples: sig}

	cleanWiener, stW := CancelOfficialAudio(refPCM, sigPCM)
	cleanPBF, stP := CancelOfficialAudioPBFDAF(refPCM, sigPCM, DefaultPBFDAFOptions())

	if !stP.Applied {
		t.Fatalf("expected PBFDAF cancellation to apply, stats=%+v", stP)
	}

	// Measure silence-period echo cancellation on [2.5s .. 4.0s] (pure echo, post-convergence)
	// and [6.6s .. 7.8s] (post-double-talk recovery).
	rawSil1, _ := sigPCM.SegmentLevels(2.5, 4.0)
	wienerSil1, _ := cleanWiener.SegmentLevels(2.5, 4.0)
	pbfSil1, _ := cleanPBF.SegmentLevels(2.5, 4.0)

	rawSil2, _ := sigPCM.SegmentLevels(6.6, 7.8)
	pbfSil2, _ := cleanPBF.SegmentLevels(6.6, 7.8)

	// Measure near-end caster voice preservation during double-talk [4.7s .. 6.0s].
	voiceOnly := make([]float64, n)
	for i := int(4.5 * float64(sr)); i < int(6.2*float64(sr)); i++ {
		tSec := float64(i) / float64(sr)
		voiceOnly[i] = 0.28 * (math.Sin(2*math.Pi*310*tSec) + 0.5*math.Sin(2*math.Pi*620*tSec))
	}
	trueVoiceDB, _ := (&PCM16Mono{SampleRate: sr, Samples: voiceOnly}).SegmentLevels(4.7, 6.0)
	pbfVoiceDB, _ := cleanPBF.SegmentLevels(4.7, 6.0)

	wienerERLE := rawSil1 - wienerSil1
	pbfERLE1 := rawSil1 - pbfSil1
	pbfERLE2 := rawSil2 - pbfSil2

	t.Logf("85ms reverb ERLE: Wiener=%.1f dB (norm=%.2f) | PBFDAF=%.1f dB (post-DT=%.1f dB, stats=%+v)",
		wienerERLE, stW.FilterNorm, pbfERLE1, pbfERLE2, stP)
	t.Logf("Double-talk voice: true=%.1f dB, PBFDAF=%.1f dB (diff=%+.1f dB)",
		trueVoiceDB, pbfVoiceDB, pbfVoiceDB-trueVoiceDB)

	if pbfERLE1 < 18.0 {
		t.Fatalf("expected PBFDAF ERLE >= 18 dB on 85ms reverb, got %.1f dB", pbfERLE1)
	}
	if pbfERLE1 < wienerERLE+8.0 {
		t.Fatalf("expected PBFDAF (%.1f dB) to beat 65-tap Wiener (%.1f dB) by >= 8 dB on long reverb", pbfERLE1, wienerERLE)
	}
	if pbfERLE2 < 15.0 {
		t.Fatalf("expected PBFDAF to stay converged after double-talk (>= 15 dB), got %.1f dB", pbfERLE2)
	}
	if math.Abs(pbfVoiceDB-trueVoiceDB) > 2.5 {
		t.Fatalf("double-talk near-end voice distorted: true=%.1f dB, got=%.1f dB", trueVoiceDB, pbfVoiceDB)
	}
}

func TestEstimateDelayAndDrift_ClockDrift60PPM(t *testing.T) {
	sr := 16000
	durSec := 65
	n := durSec * sr
	rng := rand.New(rand.NewSource(99))

	ref := make([]float64, n)
	for i := range ref {
		ref[i] = 0.3 * (rng.Float64()*2 - 1)
	}

	// Simulate +60 ppm clock drift (after 65s, lag drifts by ~62 samples = ~3.9ms) + initial lag +25 samples.
	const trueLag0 = 25.0
	const truePPM = 60.0
	driftRate := truePPM * 1e-6

	sig := make([]float64, n)
	for i := 0; i < n; i++ {
		pos := float64(i) - trueLag0 - driftRate*float64(i)
		idx := int(math.Floor(pos))
		f := pos - float64(idx)
		if idx >= 1 && idx+2 < n {
			c0 := -f * (f - 1) * (f - 2) / 6.0
			c1 := (f + 1) * (f - 1) * (f - 2) / 2.0
			c2 := -(f + 1) * f * (f - 2) / 2.0
			c3 := (f + 1) * f * (f - 1) / 6.0
			sig[i] = 0.65 * (c0*ref[idx-1] + c1*ref[idx] + c2*ref[idx+1] + c3*ref[idx+2])
		}
	}

	lag0, ppm, snr := EstimateDelayAndDrift(ref, sig, sr)
	t.Logf("estimated lag0=%.2f (true %.1f), drift=%.2f ppm (true %.1f), snr=%.1f", lag0, trueLag0, ppm, truePPM, snr)
	if snr < 15.0 {
		t.Fatalf("expected high GCC SNR, got %.1f", snr)
	}
	if math.Abs(lag0-trueLag0) > 1.5 {
		t.Fatalf("lag0 error too large: got %.2f, want %.1f", lag0, trueLag0)
	}
	if math.Abs(ppm-truePPM) > 8.0 {
		t.Fatalf("drift ppm error too large: got %.2f, want %.1f", ppm, truePPM)
	}

	// Also verify Farrow-compensated PBFDAF maintains >22 dB ERLE at the tail (55s..63s) despite drift.
	clean, st := CancelOfficialAudioPBFDAF(&PCM16Mono{SampleRate: sr, Samples: ref}, &PCM16Mono{SampleRate: sr, Samples: sig}, DefaultPBFDAFOptions())
	if !st.Applied {
		t.Fatalf("expected PBFDAF to apply on drifted track: %+v", st)
	}
	rawTail, _ := (&PCM16Mono{SampleRate: sr, Samples: sig}).SegmentLevels(55.0, 63.0)
	cleanTail, _ := clean.SegmentLevels(55.0, 63.0)
	t.Logf("tail ERLE under 60ppm drift: %.1f dB (stats=%+v)", rawTail-cleanTail, st)
	if rawTail-cleanTail < 20.0 {
		t.Fatalf("expected tail ERLE >= 20 dB under 60ppm drift, got %.1f dB", rawTail-cleanTail)
	}
}

func TestCancelOfficialAudioPBFDAF_UncorrelatedBypass(t *testing.T) {
	sr := 16000
	n := 3 * sr
	rng := rand.New(rand.NewSource(123))
	ref := make([]float64, n)
	sig := make([]float64, n)
	for i := range ref {
		ref[i] = 0.25 * (rng.Float64()*2 - 1)
		sig[i] = 0.25 * (rng.Float64()*2 - 1)
	}
	clean, st := CancelOfficialAudioPBFDAF(&PCM16Mono{SampleRate: sr, Samples: ref}, &PCM16Mono{SampleRate: sr, Samples: sig}, DefaultPBFDAFOptions())
	if st.Applied {
		t.Fatalf("expected uncorrelated signals to bypass PBFDAF, got stats=%+v", st)
	}
	if len(clean.Samples) != len(sig) {
		t.Fatalf("expected original signal length")
	}
}

func TestPBFDAF_EchoPathChangeRecovery(t *testing.T) {
	sr := 16000
	n := 8 * sr
	rng := rand.New(rand.NewSource(314))
	ref := make([]float64, n)
	var lp float64
	for i := range ref {
		lp = 0.7*lp + 0.3*(rng.Float64()*2-1)
		ref[i] = 0.35 * lp
	}
	// First 4s: echo at delay +16 samples; at t=4.0s echo path jumps to +180 samples (+10.25ms).
	sig := make([]float64, n)
	for i := range sig {
		d := 16
		if i >= 4*sr {
			d = 180
		}
		if i-d >= 0 {
			sig[i] = 0.65 * ref[i-d]
		}
	}

	c := NewPBFDAFCanceller(DefaultPBFDAFOptions())
	B := c.B
	clean := make([]float64, n)
	for pos := 0; pos+B <= n; pos += B {
		c.ProcessBlock(ref[pos:pos+B], sig[pos:pos+B], clean[pos:pos+B])
	}

	raw1, _ := (&PCM16Mono{SampleRate: sr, Samples: sig}).SegmentLevels(2.0, 3.8)
	cln1, _ := (&PCM16Mono{SampleRate: sr, Samples: clean}).SegmentLevels(2.0, 3.8)
	raw2, _ := (&PCM16Mono{SampleRate: sr, Samples: sig}).SegmentLevels(5.8, 7.8)
	cln2, _ := (&PCM16Mono{SampleRate: sr, Samples: clean}).SegmentLevels(5.8, 7.8)

	t.Logf("echo path change ERLE: before=%.1f dB, after(H1->H2)=%.1f dB", raw1-cln1, raw2-cln2)
	if raw1-cln1 < 20.0 {
		t.Fatalf("initial path convergence failed: %.1f dB", raw1-cln1)
	}
	if raw2-cln2 < 18.0 {
		t.Fatalf("DTD froze after echo path change H1->H2: recovered only %.1f dB", raw2-cln2)
	}
}

func TestEstimateDelayAndDrift_TwoStepJumpsRejected(t *testing.T) {
	sr := 16000
	n := 65 * sr
	rng := rand.New(rand.NewSource(271))
	ref := make([]float64, n)
	for i := range ref {
		ref[i] = 0.3 * (rng.Float64()*2 - 1)
	}
	// Test multiple discrete double-jump sizes (45, 14, 8 samples at t=26s and t=55s):
	// NONE of these staircases may be misclassified as continuous linear crystal clock drift.
	for _, jump := range []int{45, 14, 8} {
		sig := make([]float64, n)
		for i := range sig {
			lag := 20
			if i >= 26*sr {
				lag += jump
			}
			if i >= 55*sr {
				lag += jump
			}
			if i-lag >= 0 {
				sig[i] = 0.6 * ref[i-lag]
			}
		}
		_, ppm, snr := EstimateDelayAndDrift(ref, sig, sr)
		t.Logf("two-step jump=%d samples: driftPPM=%.2f (want 0), snr=%.1f", jump, ppm, snr)
		if ppm != 0 {
			t.Fatalf("two discrete %d-sample step jumps misclassified as continuous linear drift: %.2f ppm", jump, ppm)
		}
	}
}
