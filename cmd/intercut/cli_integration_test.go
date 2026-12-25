//go:build !(js && wasm)

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildCLI(t *testing.T, repoRoot, work string) string {
	t.Helper()
	exe := filepath.Join(work, "intercut-test.exe")
	cmd := exec.Command("go", "build", "-o", exe, "./cmd/intercut")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build intercut: %v: %s", err, out)
	}
	return exe
}

func tinySampleAndConfig(t *testing.T, work string) (string, string) {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	sample := filepath.Join(work, "sample.mp4")
	gen := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-y",
		"-f", "lavfi", "-i", "color=c=black:s=160x90:r=30:d=8",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=8",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "30", "-c:a", "aac", "-shortest", sample)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate sample: %v: %s", err, out)
	}
	cfg := map[string]any{
		"version": 1,
		"settings": map[string]any{
			"game_track": "kpl", "visual_mode": "switch", "buffer_seconds": 30,
			"target_lufs": -14.0, "true_peak_db": -3.0, "output_height": 90, "output_fps": 30,
		},
		"casters": []map[string]any{{
			"id": "solo", "name": "solo", "platform": "huya", "sample_path": sample,
			"preference_weight": 1.0, "enabled": true,
		}},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(work, "config.json")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return sample, cfgPath
}

func runCLI(t *testing.T, exe, dir string, timeout time.Duration, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("CLI timed out: %v: %s", args, out)
	}
	code := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			t.Fatalf("run CLI %v: %v: %s", args, err, out)
		}
	}
	return code, string(out)
}

func TestCLIRecentExportAndHighlightNoEvent(t *testing.T) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	_, cfg := tinySampleAndConfig(t, work)
	exe := buildCLI(t, repo, work)

	// The ordinary recent replay path keeps working unchanged.
	recent := filepath.Join(work, "recent")
	tracePath := filepath.Join(work, "recent-trace.jsonl")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe,
		"-config", cfg, "-silent", "-trace", tracePath, "-export-replay", recent, "-clip-length", "1s", "-clip-at", "2s")
	cmd.Dir = work
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		traceRaw, _ := os.ReadFile(tracePath)
		t.Fatalf("recent export timed out: output=%s\ntrace=%s", out, traceRaw)
	}
	code := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			t.Fatalf("run recent export: %v: %s", err, out)
		}
	}
	output := string(out)
	if code != 0 {
		traceRaw, _ := os.ReadFile(tracePath)
		t.Fatalf("recent export failed: %s\ntrace=%s", output, traceRaw)
	}
	raw, err := os.ReadFile(filepath.Join(recent, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var timeline struct {
		FPS    int `json:"fps"`
		Frames int `json:"frames"`
	}
	if err := json.Unmarshal(raw, &timeline); err != nil || timeline.FPS != 30 || timeline.Frames != 30 {
		t.Fatalf("recent timeline = %+v: %v", timeline, err)
	}
	for _, name := range []string{"programme.mp4", "programme.wav", "premiere.xml"} {
		if _, err := os.Stat(filepath.Join(recent, name)); err != nil {
			t.Fatalf("recent export missing %s: %v", name, err)
		}
	}
	if _, err := os.Stat(recent + ".zip"); err != nil {
		t.Fatalf("recent export missing ZIP: %v", err)
	}

	// No high-energy candidate must return a non-zero status and create neither target.
	outDir := filepath.Join(work, "highlight")
	logPath := filepath.Join(work, "events.jsonl")
	code, output = runCLI(t, exe, work, 25*time.Second,
		"-config", cfg, "-silent", "-highlight-log", logPath, "-export-highlight", outDir, "-clip-at", "1s")
	if code == 0 {
		t.Fatalf("no-event highlight export succeeded: %s", output)
	}
	for _, path := range []string{outDir, outDir + ".zip"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("no-event export created %s", path)
		}
	}
	logRaw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("explicit highlight log missing: %v", err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(logRaw)), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("bad log line %q: %v", line, err)
		}
		events = append(events, rec)
	}
	if len(events) < 2 || events[0]["event"] != "highlight_protocol" || events[0]["version"].(float64) != 1 {
		t.Fatalf("missing protocol record: %s", logRaw)
	}
	last := events[len(events)-1]
	if last["event"] != "highlight_summary" || last["candidate_count"].(float64) != 0 || last["dropped_count"].(float64) != 0 {
		t.Fatalf("missing zero-candidate summary: %s", logRaw)
	}
}

func TestCLIParameterAndLogDestinationErrors(t *testing.T) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	_, cfg := tinySampleAndConfig(t, work)
	exe := buildCLI(t, repo, work)

	// Both export modes are rejected before any window or session starts.
	code, output := runCLI(t, exe, work, 10*time.Second,
		"-config", cfg, "-silent", "-export-replay", filepath.Join(work, "a"),
		"-export-highlight", filepath.Join(work, "b"))
	if code == 0 || !strings.Contains(output, "同时使用") {
		t.Fatalf("mutually exclusive exports accepted: code=%d output=%s", code, output)
	}
	for _, path := range []string{filepath.Join(work, "a"), filepath.Join(work, "b")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("rejected mode created %s", path)
		}
	}

	// Include-text requires an explicit destination.
	code, output = runCLI(t, exe, work, 10*time.Second, "-config", cfg, "-silent", "-highlight-include-text")
	if code == 0 || !strings.Contains(output, "highlight-include-text") {
		t.Fatalf("include-text without destination accepted: code=%d output=%s", code, output)
	}

	// A highlight log must be a new file and must not collide with the trace.
	existing := filepath.Join(work, "existing.jsonl")
	if err := os.WriteFile(existing, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, output = runCLI(t, exe, work, 10*time.Second, "-config", cfg, "-silent", "-highlight-log", existing, "-export-highlight", filepath.Join(work, "c"))
	if code == 0 || !strings.Contains(output, "新文件") {
		t.Fatalf("existing highlight log accepted: code=%d output=%s", code, output)
	}
	if raw, err := os.ReadFile(existing); err != nil || string(raw) != "keep\n" {
		t.Fatalf("existing log modified: %v %q", err, raw)
	}
	code, output = runCLI(t, exe, work, 10*time.Second,
		"-config", cfg, "-silent", "-trace", filepath.Join(work, "trace.jsonl"),
		"-highlight-log", filepath.Join(work, "trace.jsonl"))
	if code == 0 || !strings.Contains(output, "冲突") {
		t.Fatalf("trace/log collision accepted: code=%d output=%s", code, output)
	}
}
