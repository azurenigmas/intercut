//go:build !(js && wasm)

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateRunFlagsRejectsConflicts(t *testing.T) {
	base := runFlags{configPath: "configs/x.json", replay: true, silent: true}
	cases := []struct {
		name string
		edit func(*runFlags)
		want string
	}{
		{"both exports", func(f *runFlags) { f.exportReplay, f.exportHighlight = "a", "b" }, "同时使用"},
		{"check room with log", func(f *runFlags) { f.checkRoom, f.highlightLog = "https://example", "e.jsonl" }, "查房"},
		{"compare with export", func(f *runFlags) { f.compare, f.exportHighlight = true, "h" }, "查房"},
		{"text without destination", func(f *runFlags) { f.includeText = true }, "include-text"},
		{"highlight negative clip at", func(f *runFlags) { f.exportHighlight, f.clipAt = "h", -time.Second }, "负数"},
		{"highlight explicit clip length", func(f *runFlags) { f.exportHighlight, f.clipLengthSet = "h", true }, "clip-length"},
		{"replay clip length out of range", func(f *runFlags) { f.exportReplay, f.clipLength = "r", 2*time.Minute }, "1–60"},
		{"replay clip at before length", func(f *runFlags) { f.exportReplay, f.clipLength, f.clipAt = "r", 20*time.Second, -time.Second }, "不能早于"},
		{"replay clip at too short", func(f *runFlags) { f.exportReplay, f.clipLength, f.clipAt = "r", 20*time.Second, 10*time.Second }, "不能早于"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := base
			tc.edit(&f)
			err := validateRunFlags(f)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want containing %q", err, tc.want)
			}
		})
	}
	ok := []runFlags{
		{replay: true, clipAt: 0},
		{replay: true, exportHighlight: "h", highlightLog: "e.jsonl", includeText: true},
		{replay: true, highlightLog: "e.jsonl"},
		{checkRoom: "https://example", compare: true},
		{replay: true, exportReplay: "r", clipLength: 20 * time.Second, clipAt: 30 * time.Second, clipLengthSet: true, clipAtSet: true},
	}
	for i, f := range ok {
		if err := validateRunFlags(f); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
	}
}

func TestValidateOutputPathsRejectsNewDestinationCollisions(t *testing.T) {
	dir := t.TempDir()
	c := func(name string) string { return filepath.Join(dir, name) }
	cases := []struct {
		name string
		f    runFlags
		want string
	}{
		{"log equals trace", runFlags{replay: true, tracePath: c("a.jsonl"), highlightLog: c("a.jsonl")}, "冲突"},
		{"log equals audio trace", runFlags{replay: true, tracePath: c("a.jsonl"), highlightLog: c("a.f32le")}, "冲突"},
		{"log inside export dir", runFlags{exportHighlight: c("clip"), highlightLog: c("clip/events.jsonl")}, "冲突"},
		{"export zip clash", runFlags{exportReplay: c("clip"), exportHighlight: c("clip")}, "冲突"},
		{"log parent of export", runFlags{highlightLog: c("dir"), exportHighlight: c("dir/clip")}, "冲突"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOutputPaths(tc.f)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want containing %q", err, tc.want)
			}
		})
	}
	// Sibling files in the same output directory do not collide.
	f := runFlags{replay: true, tracePath: c("replay.jsonl"), highlightLog: c("events.jsonl"), exportHighlight: c("highlight")}
	if err := validateOutputPaths(f); err != nil {
		t.Fatal(err)
	}
	// Existing destinations and log files are rejected.
	for _, out := range []runFlags{
		{exportHighlight: c("exists")},
		{exportReplay: c("exists")},
		{highlightLog: c("events.jsonl")},
	} {
		if out.exportHighlight != "" {
			if err := writeTestFile(out.exportHighlight); err != nil {
				t.Fatal(err)
			}
		}
		if out.exportReplay != "" {
			if err := writeTestFile(out.exportReplay); err != nil {
				t.Fatal(err)
			}
		}
		if out.highlightLog != "" {
			if err := writeTestFile(out.highlightLog); err != nil {
				t.Fatal(err)
			}
		}
		if err := validateOutputPaths(out); err == nil {
			t.Fatalf("existing destination accepted: %+v", out)
		}
	}
}

func writeTestFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("x"), 0o600)
}
