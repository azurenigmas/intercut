package media

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/azurenigmas/intercut/internal/director"
)

func TestRenderPlanSyntheticAndLoudness(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}

	tmp := t.TempDir()
	srcA := filepath.Join(tmp, "a.mp4")
	srcB := filepath.Join(tmp, "b.mp4")

	// Use SourceIn >= 3500ms on 10s inputs so any seek-vs-afade offset bug would immediately
	// mute the tail of every cut and be caught by the dropout check below.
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
			{CasterID: "a", TimelineIn: 0, TimelineOut: 4033, SourceIn: 4500, SourceOut: 8533},
			{CasterID: "b", TimelineIn: 4033, TimelineOut: 8000, SourceIn: 4500, SourceOut: 8467},
		},
	}

	outMP4 := filepath.Join(tmp, "out.mp4")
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
		t.Fatalf("RenderPlan failed: %v", err)
	}
	// 121 + 119 frames exercise both fractional MKV boundaries, including B-frames.
	if probe, err := exec.LookPath("ffprobe"); err == nil {
		data, err := exec.Command(probe, "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=pts", "-of", "csv=p=0", outMP4).Output()
		if err != nil {
			t.Fatal(err)
		}
		frames := strings.Fields(string(data))
		seen := make(map[string]bool)
		for _, p := range frames {
			seen[p] = true
		}
		if len(frames) != 240 {
			t.Fatalf("got %d frames", len(frames))
		}
		for i := range 240 {
			if !seen[strconv.Itoa(i)] {
				t.Fatalf("missing frame tick %d", i)
			}
		}
	}
	t.Logf("Rendered loudness: I=%.2f LUFS, TP=%.2f dBTP, LRA=%.2f", rep.InputI, rep.InputTP, rep.InputLRA)
	if rep.InputTP > -0.9 {
		t.Fatalf("true peak exceeded ceiling (-1.0 dBTP): %.2f dBTP", rep.InputTP)
	}
	// Single-pass dynamic loudnorm converges slightly hot on short 6s pure sine waves;
	// verify both tracks were leveled smoothly near target without clipping.
	if rep.InputI < -18.0 || rep.InputI > -10.0 {
		t.Fatalf("integrated loudness out of expected range: %.2f", rep.InputI)
	}

	// Regression test: decode full rendered audio to 16kHz PCM and verify ZERO dead-silence dropouts.
	rawPath := filepath.Join(tmp, "out.pcm")
	if err := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-i", outMP4, "-map", "0:a:0", "-ac", "1", "-ar", "16000", "-f", "s16le", rawPath,
	).Run(); err != nil {
		t.Fatalf("decode output audio: %v", err)
	}
	pcm, err := os.ReadFile(rawPath)
	if err != nil {
		t.Fatal(err)
	}
	winSamples := 1600 // 100ms
	totalWins := (len(pcm) / 2) / winSamples
	if totalWins < 75 {
		t.Fatalf("rendered audio too short: %d x 100ms windows (want ~80)", totalWins)
	}
	deadWins := 0
	for w := 0; w < totalWins; w++ {
		var sumSq float64
		base := w * winSamples * 2
		for s := 0; s < winSamples; s++ {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[base+s*2:base+s*2+2]))) / 32768.0
			sumSq += v * v
		}
		rms := math.Sqrt(sumSq / float64(winSamples))
		db := 20.0 * math.Log10(math.Max(rms, 1e-6))
		if db < -50.0 {
			deadWins++
		}
	}
	if deadWins > 0 {
		t.Fatalf("detected %d/%d dead-silence 100ms windows in continuous audio output", deadWins, totalWins)
	}
}
