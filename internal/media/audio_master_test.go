package media

import (
	"context"
	"math"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/azurenigmas/intercut/internal/director"
)

func TestApplyLookaheadMaster_LoudnessSlewAndCeiling(t *testing.T) {
	sr := 48000
	totalSec := 10
	frames := totalSec * sr
	pcm := make([]float32, frames*2)

	// First 5s quiet (-26 dBFS sine), last 5s loud (-4 dBFS sine -> 22 dB step).
	for i := 0; i < frames; i++ {
		tSec := float64(i) / float64(sr)
		amp := 0.05
		freq := 440.0
		if i >= 5*sr {
			amp = 0.63
			freq = 660.0
		}
		v := float32(amp * math.Sin(2*math.Pi*freq*tSec))
		pcm[i*2] = v
		pcm[i*2+1] = v
	}

	cfg := DefaultLookaheadMasterConfig()
	stats := ApplyLookaheadMaster(pcm, cfg)
	t.Logf("Lookahead master stats: %+v", stats)

	if math.Abs(stats.IntegratedLUFS-(-14.0)) > 0.8 {
		t.Fatalf("expected IntegratedLUFS near -14.0, got %.2f", stats.IntegratedLUFS)
	}
	if stats.PeakDBFS > -1.0 {
		t.Fatalf("peak exceeded -1.0 dBFS ceiling: %.2f dBFS", stats.PeakDBFS)
	}
	if stats.TruePeakDBTP > -1.0 {
		t.Fatalf("4x oversampled true peak exceeded -1.0 dBTP ceiling: %.2f dBTP", stats.TruePeakDBTP)
	}
	if stats.MaxSlewDBSec > 3.15 {
		t.Fatalf("gain slew exceeded 3.0 dB/s limit: %.2f dB/s", stats.MaxSlewDBSec)
	}
}

func TestApplyLookaheadMaster_InterSampleTruePeakNyquistQuarter(t *testing.T) {
	// Classic ITU-R BS.1770 Annex 2 worst-case inter-sample overshoot signal:
	// fs/4 (+1, +1, -1, -1) at amplitude 0.85 has sample peak = -1.41 dBFS (below -1 dB)
	// yet its true continuous / 4x oversampled peak is 0.85 * sqrt(2) = 1.202 (+1.60 dBTP).
	sr := 48000
	frames := 2 * sr
	pcm := make([]float32, frames*2)
	pattern := [4]float32{0.85, 0.85, -0.85, -0.85}
	for i := 0; i < frames; i++ {
		v := pattern[i&3]
		pcm[i*2] = v
		pcm[i*2+1] = v
	}

	rawTP := MeasureTruePeakDBTP(pcm)
	t.Logf("raw fs/4 pattern: samplePeak=-1.41 dBFS, measured 4x TruePeak=%+.2f dBTP (exact +1.60 dBTP)", rawTP)
	if math.Abs(rawTP-1.60) > 0.15 {
		t.Fatalf("4x true-peak detector inaccurate on fs/4 pattern: got %+.2f dBTP, want +1.60 dBTP", rawTP)
	}

	cfg := DefaultLookaheadMasterConfig()
	cfg.TargetLUFS = -1.0 // Push limiter hard so ceiling is actively tested
	cfg.TruePeakDB = -1.0
	cfg.FinalTrimPass = false
	stats := ApplyLookaheadMaster(pcm, cfg)
	t.Logf("limited fs/4 pattern: PeakDBFS=%.2f dBFS, TruePeakDBTP=%.2f dBTP", stats.PeakDBFS, stats.TruePeakDBTP)
	if stats.TruePeakDBTP > -1.0 {
		t.Fatalf("4x oversampled true peak breached -1.0 dBTP ceiling: %.2f dBTP", stats.TruePeakDBTP)
	}
}

func TestApplyLookaheadMaster_NearNyquistBroadbandTransient_FFmpegVerified(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}

	// Reviewer counterexample: 48 kHz near-Nyquist 128-sample phase-flipping broadband transient
	// + composite transient, verified independently by FFmpeg's own ebur128 (loudnorm) meter
	// on both lossless WAV and 192 kbps AAC output.
	sr := 48000
	frames := 3 * sr
	pcm := make([]float32, frames*2)
	// Base speech-like carrier so loudness envelope is active.
	for i := 0; i < frames; i++ {
		v := float32(0.15 * math.Sin(2*math.Pi*500*float64(i)/float64(sr)))
		pcm[i*2] = v
		pcm[i*2+1] = v
	}
	// Inject 128-sample near-Nyquist phase-flipping transient at t=1.0s:
	// [+0.95, -0.95, ...] flipping phase halfway to [-0.95, +0.95, ...].
	start1 := 1 * sr
	for k := 0; k < 128; k++ {
		sign := 1.0
		if k%2 == 1 {
			sign = -1.0
		}
		if k >= 64 {
			sign = -sign
		}
		v := float32(0.95 * sign)
		pcm[(start1+k)*2] = v
		pcm[(start1+k)*2+1] = v
	}
	// Inject composite fs/4 + near-Nyquist transient at t=2.0s.
	start2 := 2 * sr
	pat := [4]float64{0.92, 0.92, -0.92, -0.92}
	for k := 0; k < 256; k++ {
		nyq := 0.25
		if k%2 == 1 {
			nyq = -0.25
		}
		if k >= 128 {
			nyq = -nyq
		}
		v := float32(math.Max(-1.0, math.Min(1.0, pat[k&3]+nyq)))
		pcm[(start2+k)*2] = v
		pcm[(start2+k)*2+1] = v
	}

	cfg := DefaultLookaheadMasterConfig()
	stats := ApplyLookaheadMaster(pcm, cfg)

	tmp := t.TempDir()
	wavPath := filepath.Join(tmp, "transient_master.wav")
	if err := writeWAV16Stereo(wavPath, sr, pcm); err != nil {
		t.Fatal(err)
	}
	wavRep, err := MeasureLoudness(context.Background(), ffmpegPath, wavPath, 0, 0)
	if err != nil {
		t.Fatalf("ffmpeg MeasureLoudness WAV failed: %v", err)
	}
	t.Logf("broadband transient WAV: Go TruePeak=%.2f dBTP | FFmpeg InputTP=%.2f dBTP (I=%.2f LUFS)",
		stats.TruePeakDBTP, wavRep.InputTP, wavRep.InputI)
	if wavRep.InputTP > -1.0 {
		t.Fatalf("independent FFmpeg meter measured WAV true peak %.2f dBTP > -1.0 dBTP (Go reported %.2f dBTP)",
			wavRep.InputTP, stats.TruePeakDBTP)
	}

	// Also encode to 192k AAC and verify RenderPlan's AAC ceiling guarantee.
	mp4Path := filepath.Join(tmp, "transient_aac.mp4")
	if err := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=320x180:r=30:d=3",
		"-i", wavPath, "-map", "0:v:0", "-map", "1:a:0",
		"-c:v", "libx264", "-preset", "ultrafast",
		"-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2",
		mp4Path,
	).Run(); err != nil {
		t.Fatalf("encode AAC test mp4: %v", err)
	}
	aacRep, err := MeasureLoudness(context.Background(), ffmpegPath, mp4Path, 0, 0)
	if err != nil {
		t.Fatalf("ffmpeg MeasureLoudness AAC failed: %v", err)
	}
	t.Logf("broadband transient 192k AAC: FFmpeg InputTP=%.2f dBTP (I=%.2f LUFS)", aacRep.InputTP, aacRep.InputI)
	if aacRep.InputTP > -1.0 {
		t.Fatalf("independent FFmpeg meter measured 192k AAC true peak %.2f dBTP > -1.0 dBTP", aacRep.InputTP)
	}
}

func TestComputeCutFrameSpans_ZeroCumulativeRoundingDrift(t *testing.T) {
	// 63 cuts each 12317ms (fractional frames at 30fps) totaling 775,971ms.
	var cuts []director.Cut
	tMs := int64(0)
	for i := 0; i < 63; i++ {
		next := tMs + 12317
		cuts = append(cuts, director.Cut{TimelineIn: tMs, TimelineOut: next, SourceIn: tMs, SourceOut: next})
		tMs = next
	}
	spans, totalSamples := computeCutFrameSpans(cuts, 30)
	totalFrames := 0
	for _, s := range spans {
		totalFrames += s.frameCount
	}
	wantFrames := int(math.Round(float64(tMs) * 30.0 / 1000.0))
	if totalFrames != wantFrames {
		t.Fatalf("cumulative frame drift detected: got %d frames, want %d frames", totalFrames, wantFrames)
	}
	if totalSamples != totalFrames*1600 {
		t.Fatalf("sample/frame mismatch: samples=%d frames=%d", totalSamples, totalFrames)
	}
}

func TestRenderPlan_WithJCutLookaheadMaster(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}

	tmp := t.TempDir()
	srcA := filepath.Join(tmp, "a.mp4")
	srcB := filepath.Join(tmp, "b.mp4")

	if err := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=blue:s=640x360:r=30:d=10",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=10",
		"-af", "volume=-22dB",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k", srcA,
	).Run(); err != nil {
		t.Fatalf("create synthetic srcA: %v", err)
	}
	if err := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=red:s=640x360:r=30:d=10",
		"-f", "lavfi", "-i", "sine=frequency=660:sample_rate=48000:duration=10",
		"-af", "volume=-4dB",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k", srcB,
	).Run(); err != nil {
		t.Fatalf("create synthetic srcB: %v", err)
	}

	plan := director.Plan{
		WindowStartMs: 0,
		WindowEndMs:   8000,
		Cuts: []director.Cut{
			{CasterID: "a", TimelineIn: 0, TimelineOut: 4000, SourceIn: 3000, SourceOut: 7000},
			{CasterID: "b", TimelineIn: 4000, TimelineOut: 8000, SourceIn: 3000, SourceOut: 7000, AudioLeadInMs: 200},
		},
	}

	outMP4 := filepath.Join(tmp, "out_jcut.mp4")
	rep, err := RenderPlan(context.Background(), plan, RenderOptions{
		FFmpegPath:   ffmpegPath,
		Encoder:      "libx264",
		Sources:      map[string]string{"a": srcA, "b": srcB},
		OutputPath:   outMP4,
		WorkDir:      filepath.Join(tmp, "work"),
		OutputWidth:  640,
		OutputHeight: 360,
		OutputFPS:    30,
		TargetLUFS:   -14.0,
		TruePeakDB:   -1.0,
	})
	if err != nil {
		t.Fatalf("RenderPlan with J-Cut failed: %v", err)
	}
	t.Logf("J-Cut Lookahead rendered loudness: I=%.2f LUFS, TP=%.2f dBTP, LRA=%.2f", rep.InputI, rep.InputTP, rep.InputLRA)
	if rep.InputI < -15.2 || rep.InputI > -12.8 {
		t.Fatalf("expected tight LUFS convergence around -14.0, got %.2f", rep.InputI)
	}
	if rep.InputTP > -0.9 {
		t.Fatalf("true peak exceeded -1.0 dBTP ceiling: %.2f", rep.InputTP)
	}
}

func TestRenderPlan_StrictTruePeakGateZeroSlack(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "a.mp4")
	if err := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=blue:s=320x180:r=30:d=4",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=4",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k", src,
	).Run(); err != nil {
		t.Fatalf("create synthetic src: %v", err)
	}

	plan := director.Plan{
		WindowStartMs: 0,
		WindowEndMs:   2000,
		Cuts: []director.Cut{
			{CasterID: "a", TimelineIn: 0, TimelineOut: 2000, SourceIn: 500, SourceOut: 2500},
		},
	}

	orig := measureLoudnessFn
	defer func() { measureLoudnessFn = orig }()

	// Case 1: Initial -0.97 dBTP (> -1.00 ceiling) must trigger protection pass;
	// if post-fix still reads -0.97 dBTP, RenderPlan must fail hard (no +0.05 slack).
	calls := 0
	measureLoudnessFn = func(_ context.Context, _, _ string, _, _ float64) (LoudnessReport, error) {
		calls++
		return LoudnessReport{InputI: -14.0, InputTP: -0.97, InputLRA: 2.0}, nil
	}
	_, err = RenderPlan(context.Background(), plan, RenderOptions{
		FFmpegPath:   ffmpegPath,
		Encoder:      "libx264",
		Sources:      map[string]string{"a": src},
		OutputPath:   filepath.Join(tmp, "fail_97.mp4"),
		WorkDir:      filepath.Join(tmp, "work1"),
		OutputWidth:  320,
		OutputHeight: 180,
		OutputFPS:    30,
		TargetLUFS:   -14.0,
		TruePeakDB:   -1.0,
	})
	if err == nil {
		t.Fatalf("expected RenderPlan to reject -0.97 dBTP (> -1.00 hard ceiling), got nil error (calls=%d)", calls)
	}
	if calls != 2 {
		t.Fatalf("expected 2 loudness checks (initial + post-fix), got %d", calls)
	}

	// Case 2: Initial -0.97 dBTP -> protection pass brings it to -1.01 dBTP -> must succeed.
	calls = 0
	measureLoudnessFn = func(_ context.Context, _, _ string, _, _ float64) (LoudnessReport, error) {
		calls++
		if calls == 1 {
			return LoudnessReport{InputI: -14.0, InputTP: -0.97, InputLRA: 2.0}, nil
		}
		return LoudnessReport{InputI: -14.1, InputTP: -1.01, InputLRA: 2.0}, nil
	}
	rep, err := RenderPlan(context.Background(), plan, RenderOptions{
		FFmpegPath:   ffmpegPath,
		Encoder:      "libx264",
		Sources:      map[string]string{"a": src},
		OutputPath:   filepath.Join(tmp, "pass_101.mp4"),
		WorkDir:      filepath.Join(tmp, "work2"),
		OutputWidth:  320,
		OutputHeight: 180,
		OutputFPS:    30,
		TargetLUFS:   -14.0,
		TruePeakDB:   -1.0,
	})
	if err != nil {
		t.Fatalf("expected RenderPlan to succeed after protection pass reached -1.01 dBTP, got err=%v", err)
	}
	if calls != 2 || rep.InputTP != -1.01 {
		t.Fatalf("unexpected calls=%d rep=%+v", calls, rep)
	}
}

func TestComputeRenderedAudioSeams_MatchesFrameQuantizationAndJCut(t *testing.T) {
	// Cut 0: 0..5012ms (150 frames @ 30fps -> 5000ms rendered boundary), Cut 1: 5012..10000ms with 200ms J-Cut.
	cuts := []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 5012, SourceIn: 1000, SourceOut: 6012},
		{CasterID: "b", TimelineIn: 5012, TimelineOut: 10000, SourceIn: 6012, SourceOut: 11000, AudioLeadInMs: 200},
	}
	seams := ComputeRenderedAudioSeams(cuts, 30, 30)
	if len(seams) != 1 {
		t.Fatalf("expected 1 seam, got %d", len(seams))
	}
	s := seams[0]
	if !s.IsJCut || s.PrevCasterID != "a" || s.CurCasterID != "b" {
		t.Fatalf("unexpected seam metadata: %+v", s)
	}
	// Rendered boundary is round(5.012*30) = 150 frames = 5000.0ms.
	// With 200ms J-Cut, PrevSeamMs = 0 + (5000 - 200) = 4800.0ms, CurSeamMs = 5012 - 200 = 4812.0ms.
	if math.Abs(s.PrevSeamMs-4800.0) > 0.01 {
		t.Fatalf("expected PrevSeamMs=4800.0, got %.4f", s.PrevSeamMs)
	}
	if math.Abs(s.CurSeamMs-4812.0) > 0.01 {
		t.Fatalf("expected CurSeamMs=4812.0, got %.4f", s.CurSeamMs)
	}
	if math.Abs((s.PrevFadeEndMs-s.PrevFadeStartMs)-30.0) > 0.01 || math.Abs((s.CurFadeEndMs-s.CurFadeStartMs)-30.0) > 0.01 {
		t.Fatalf("expected exact 30.0ms fade windows, got prev=[%.3f,%.3f] cur=[%.3f,%.3f]",
			s.PrevFadeStartMs, s.PrevFadeEndMs, s.CurFadeStartMs, s.CurFadeEndMs)
	}
}
