package align

import (
	"math"
	"math/rand"
	"testing"
)

func TestAudioGCCCoarseToFine(t *testing.T) {
	sr := 16000
	n := 6 * sr
	rng := rand.New(rand.NewSource(11))

	ref := make([]float64, n)
	for i := range ref {
		ref[i] = 0.25 * (rng.Float64()*2 - 1)
	}
	// True delay = +1420.5 ms (22728 samples) + uncorrelated caster noise.
	const trueOffsetMs = 1420.5
	lagSamples := int(math.Round(trueOffsetMs * float64(sr) / 1000.0))
	sig := make([]float64, n)
	for i := range sig {
		if i-lagSamples >= 0 {
			sig[i] += 0.55 * ref[i-lagSamples]
		}
		sig[i] += 0.12 * (rng.Float64()*2 - 1)
	}

	obs := EstimateAudioLagCoarseToFine(ref, sig, sr, 5.0, 8.0)
	t.Logf("coarse-to-fine audio obs: offset=%.2f ms (true %.2f ms), PSR=%.1f, valid=%v",
		obs.OffsetMs, trueOffsetMs, obs.PSR, obs.Valid)
	if !obs.Valid {
		t.Fatalf("expected valid audio lag observation")
	}
	if math.Abs(obs.OffsetMs-trueOffsetMs) > 1.0 {
		t.Fatalf("offset error too large: got %.2f ms, want %.2f ms", obs.OffsetMs, trueOffsetMs)
	}
}

func TestStreamTracker_DriftStepJumpAndOcclusion(t *testing.T) {
	tr := NewStreamTracker("naigai", DefaultTrackerConfig())

	// Phase 1: BP period (no visual clock at all) — acquire purely from audio observations.
	// True offset starts at +1200ms with +80 ppm crystal drift (+0.08 ms/s).
	const baseOffset = 1200.0
	const driftMsPerSec = 0.08 // 80 ppm

	for sec := 0.0; sec < 60.0; sec += 2.0 {
		trueOff := baseOffset + driftMsPerSec*sec
		st := tr.ObserveAudio(sec, AudioLagObservation{
			OffsetMs: trueOff,
			PSR:      28.0,
			Valid:    true,
		})
		if sec >= 2.0 && !st.EligibleForDirector() {
			t.Fatalf("t=%.0fs expected LOCKED after 2 consistent audio reads, got %s", sec, st.State)
		}
	}

	st60 := tr.Status()
	t.Logf("t=60s (pure audio BP): state=%s offset=%.2fms (true %.2fms) drift=%.1fppm (true 80ppm)",
		st60.State, st60.OffsetMs, baseOffset+driftMsPerSec*60.0, st60.DriftPPM)
	if math.Abs(st60.OffsetMs-(baseOffset+driftMsPerSec*60.0)) > 2.0 {
		t.Fatalf("drift tracking error too large at t=60s: got %.2fms", st60.OffsetMs)
	}
	if math.Abs(st60.DriftPPM-80.0) > 15.0 {
		t.Fatalf("expected drift estimate near 80ppm, got %.1fppm", st60.DriftPPM)
	}

	// Phase 2: Visual HUD completely occluded (low conf) — must stay LOCKED via audio without corrupting offset.
	for sec := 62.0; sec <= 72.0; sec += 2.0 {
		trueOff := baseOffset + driftMsPerSec*sec
		tr.ObserveVisualClock(sec, int64(sec*1000), -1, 0.20, 0, false)
		st := tr.ObserveAudio(sec, AudioLagObservation{OffsetMs: trueOff, PSR: 24.0, Valid: true})
		if !st.EligibleForDirector() {
			t.Fatalf("t=%.0fs HUD occlusion must not drop audio LOCKED state", sec)
		}
	}
	if !tr.Status().VisualOccluded {
		t.Fatalf("expected VisualOccluded=true after consecutive missed visual reads")
	}

	// Phase 3: Caster pauses official stream for 8 seconds (+8000ms permanent step jump) at t=74s.
	const stepJumpMs = 8000.0
	excludedAt := -1.0
	relockedAt := -1.0
	for sec := 74.0; sec <= 90.0; sec += 2.0 {
		trueOff := baseOffset + driftMsPerSec*sec + stepJumpMs
		st := tr.ObserveAudio(sec, AudioLagObservation{OffsetMs: trueOff, PSR: 25.0, Valid: true})
		if !st.EligibleForDirector() && excludedAt < 0 {
			excludedAt = sec
		}
		if excludedAt >= 0 && st.EligibleForDirector() && relockedAt < 0 {
			relockedAt = sec
		}
	}

	stEnd := tr.Status()
	t.Logf("step jump recovery: excludedAt=%.0fs relockedAt=%.0fs finalOffset=%.2fms (true %.2fms) jumps=%d",
		excludedAt, relockedAt, stEnd.OffsetMs, baseOffset+driftMsPerSec*90.0+stepJumpMs, stEnd.StepJumps)

	if excludedAt < 0 || excludedAt > 78.0 {
		t.Fatalf("CUSUM failed to detect 8s step jump quickly: excludedAt=%.0fs", excludedAt)
	}
	if relockedAt < 0 || relockedAt > 84.0 {
		t.Fatalf("failed to reacquire cleanly after step jump: relockedAt=%.0fs", relockedAt)
	}
	if math.Abs(stEnd.OffsetMs-(baseOffset+driftMsPerSec*90.0+stepJumpMs)) > 5.0 {
		t.Fatalf("post-recovery offset inaccurate: got %.2fms", stEnd.OffsetMs)
	}
	if stEnd.StepJumps != 1 {
		t.Fatalf("expected exactly 1 step jump counted, got %d", stEnd.StepJumps)
	}
}

func TestSelectReferenceAnchor(t *testing.T) {
	cands := []AnchorCandidate{
		{CasterID: "official", IsOfficial: true, Healthy: false, Priority: 1.0},
		{CasterID: "shuye", Healthy: true, JitterMs: 12.0, Priority: 1.1},
		{CasterID: "kewen", Healthy: true, JitterMs: 3.0, Priority: 1.1},
	}
	got := SelectReferenceAnchor(cands, "")
	if got != "kewen" {
		t.Fatalf("expected lowest-jitter healthy caster kewen, got %q", got)
	}
	// Official recovers -> switches back to official.
	cands[0].Healthy = true
	if got := SelectReferenceAnchor(cands, "kewen"); got != "official" {
		t.Fatalf("expected healthy official to take anchor priority, got %q", got)
	}
}

func TestStreamTracker_RegressionReviewCounterexamples(t *testing.T) {
	// 1. Alternating rejected outliers must not refresh lastValidSec and keep tracker LOCKED forever.
	tr := NewStreamTracker("caster", DefaultTrackerConfig())
	tr.ObserveAudio(0, AudioLagObservation{OffsetMs: 1000, PSR: 25, Valid: true})
	tr.ObserveAudio(2, AudioLagObservation{OffsetMs: 1000, PSR: 25, Valid: true})
	if !tr.EligibleForDirector() {
		t.Fatalf("expected initial LOCKED")
	}
	// Feed alternating +/-120ms outliers (>2.5*slack=100ms, never reaching CUSUM threshold due to alternation).
	for sec := 4.0; sec <= 20.0; sec += 2.0 {
		sign := 1.0
		if int(sec/2)%2 == 1 {
			sign = -1.0
		}
		tr.ObserveAudio(sec, AudioLagObservation{OffsetMs: 1000 + sign*120, PSR: 25, Valid: true})
	}
	if tr.EligibleForDirector() {
		t.Fatalf("tracker stayed LOCKED despite 16s of rejected outliers (state=%s)", tr.Status().State)
	}

	// 2. Single isolated 400ms jitter spike must not kick a LOCKED stream on 1 frame.
	tr2 := NewStreamTracker("caster2", DefaultTrackerConfig())
	tr2.ObserveAudio(0, AudioLagObservation{OffsetMs: 500, PSR: 25, Valid: true})
	tr2.ObserveAudio(2, AudioLagObservation{OffsetMs: 500, PSR: 25, Valid: true})
	st := tr2.ObserveAudio(4, AudioLagObservation{OffsetMs: 900, PSR: 25, Valid: true})
	if !st.EligibleForDirector() {
		t.Fatalf("single jitter spike kicked LOCKED stream prematurely: %+v", st)
	}
	// Return to normal -> stays locked.
	st = tr2.ObserveAudio(6, AudioLagObservation{OffsetMs: 500, PSR: 25, Valid: true})
	if !st.EligibleForDirector() {
		t.Fatalf("expected recovery after single spike: %+v", st)
	}

	// 3. Stale acquisition candidate (> AcquireMaxGapSec apart) must not confirm lock.
	tr3 := NewStreamTracker("caster3", DefaultTrackerConfig())
	tr3.ObserveAudio(10, AudioLagObservation{OffsetMs: 700, PSR: 25, Valid: true})
	st3 := tr3.ObserveAudio(120, AudioLagObservation{OffsetMs: 700, PSR: 25, Valid: true})
	if st3.EligibleForDirector() {
		t.Fatalf("stale candidate 110s later should not confirm LOCKED: %+v", st3)
	}

	// 4. Whole-second OCR reading while audio-locked must not inject +/-500ms quantization bias.
	tr4 := NewStreamTracker("caster4", DefaultTrackerConfig())
	tr4.ObserveAudio(0, AudioLagObservation{OffsetMs: 1000, PSR: 30, Valid: true})
	tr4.ObserveAudio(2, AudioLagObservation{OffsetMs: 1000, PSR: 30, Valid: true})
	// Frame at 990ms inside match second 10 (raw whole-second offset would look like +1990ms -> +990ms error).
	st4 := tr4.ObserveVisualClock(4, 11_990, 10, 0.95, 0, true)
	if math.Abs(st4.OffsetMs-1000.0) > 1.0 {
		t.Fatalf("whole-second OCR corrupted audio-locked offset: got %.2fms", st4.OffsetMs)
	}
	// Exact second-tick transition DOES fuse cleanly.
	st4 = tr4.ObserveVisualTick(6, 12_010, 11, 0.95, 0)
	if math.Abs(st4.OffsetMs-1000.0) > 10.0 {
		t.Fatalf("visual tick fusion out of bounds: got %.2fms", st4.OffsetMs)
	}

	// 5. Cold-start coarse whole-second OCR (even two identical +490ms biased reads) must not grant LOCKED.
	tr5 := NewStreamTracker("caster5", DefaultTrackerConfig())
	tr5.ObserveVisualClock(0, 10_990, 10, 0.95, 0, true)
	st5 := tr5.ObserveVisualClock(2, 12_990, 12, 0.95, 0, true)
	if st5.EligibleForDirector() {
		t.Fatalf("coarse whole-second OCR must never grant LOCKED eligibility: %+v", st5)
	}
	if !st5.HasCoarseVisual || math.Abs(st5.CoarseVisualOffsetMs-490.0) > 1.0 {
		t.Fatalf("expected coarse visual hint ~490ms, got %+v", st5)
	}

	// 6. Out-of-order old packet (t=1s arriving after t=100s) must be ignored and never lock or rewind time.
	tr6 := NewStreamTracker("caster6", DefaultTrackerConfig())
	tr6.ObserveAudio(100, AudioLagObservation{OffsetMs: 700, PSR: 25, Valid: true})
	st6 := tr6.ObserveAudio(1, AudioLagObservation{OffsetMs: 700, PSR: 25, Valid: true})
	if st6.EligibleForDirector() {
		t.Fatalf("out-of-order old packet t=1s after t=100s wrongly confirmed LOCKED: %+v", st6)
	}

	// 7. Separated non-consecutive glitches (+400, 0, +400) must not kick a LOCKED stream.
	tr7 := NewStreamTracker("caster7", DefaultTrackerConfig())
	tr7.ObserveAudio(0, AudioLagObservation{OffsetMs: 500, PSR: 25, Valid: true})
	tr7.ObserveAudio(2, AudioLagObservation{OffsetMs: 500, PSR: 25, Valid: true})
	tr7.ObserveAudio(4, AudioLagObservation{OffsetMs: 900, PSR: 25, Valid: true})
	tr7.ObserveAudio(6, AudioLagObservation{OffsetMs: 500, PSR: 25, Valid: true})
	st7 := tr7.ObserveAudio(8, AudioLagObservation{OffsetMs: 900, PSR: 25, Valid: true})
	if !st7.EligibleForDirector() {
		t.Fatalf("separated non-consecutive spikes (+400, 0, +400) wrongly kicked LOCKED stream: %+v", st7)
	}
}

func TestAudioGCCCoarseToFine_WideLagBeyondHalfWindow(t *testing.T) {
	// 10s buffers with true lag = +6.2s (beyond half of the 10s window).
	sr := 16000
	n := 10 * sr
	rng := rand.New(rand.NewSource(77))
	ref := make([]float64, n)
	for i := range ref {
		ref[i] = 0.25 * (rng.Float64()*2 - 1)
	}
	const trueOffsetMs = 6200.0
	lagSamples := int(math.Round(trueOffsetMs * float64(sr) / 1000.0))
	sig := make([]float64, n)
	for i := range sig {
		if i-lagSamples >= 0 {
			sig[i] += 0.6 * ref[i-lagSamples]
		}
		sig[i] += 0.08 * (rng.Float64()*2 - 1)
	}
	obs := EstimateAudioLagCoarseToFine(ref, sig, sr, 8.0, 8.0)
	t.Logf("wide-lag (>n/2) obs: offset=%.2fms (true %.2fms), PSR=%.1f, valid=%v", obs.OffsetMs, trueOffsetMs, obs.PSR, obs.Valid)
	if !obs.Valid || math.Abs(obs.OffsetMs-trueOffsetMs) > 2.0 {
		t.Fatalf("failed wide-lag search beyond n/2: %+v", obs)
	}
}

func TestNonFiniteObservationCannotPoisonClock(t *testing.T) {
	tr := NewStreamTracker("a", DefaultTrackerConfig())
	good := AudioLagObservation{Valid: true, PSR: 20, OffsetMs: 20}
	tr.ObserveAudio(1, good)
	tr.ObserveAudio(2, good)
	for _, x := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		tr.ObserveAudio(x, good)
		tr.ObserveAudio(3, AudioLagObservation{Valid: true, PSR: 20, OffsetMs: x})
		tr.ObserveAudio(4, AudioLagObservation{Valid: true, PSR: x, OffsetMs: 100})
		tr.ObserveVisualTick(5, 250, 0, x, 0)
	}
	if tr.Status().OffsetMs != 20 || tr.Tick(15).State != StateDegraded {
		t.Fatal(tr.Status())
	}
}
