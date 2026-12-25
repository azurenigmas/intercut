//go:build !(js && wasm)

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestNewExportDirAt(t *testing.T) {
	now := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	root := filepath.Join(t.TempDir(), "Videos", "Intercut")

	got, err := newExportDirAt(root, "highlight", now)
	if err != nil {
		t.Fatalf("newExportDirAt: %v", err)
	}
	base := filepath.Join(root, "intercut-highlight-20250102-030405")
	if got != base {
		t.Fatalf("directory = %q, want %q", got, base)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		t.Fatalf("root not created: %v", err)
	}
	if _, err := os.Stat(got); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target directory must not be pre-created: %v", err)
	}

	if err := os.Mkdir(got, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = newExportDirAt(root, "highlight", now)
	if err != nil {
		t.Fatalf("newExportDirAt with existing directory: %v", err)
	}
	if want := base + "-2"; got != want {
		t.Fatalf("directory = %q, want %q", got, want)
	}

	if err := os.WriteFile(base+"-2.zip", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = newExportDirAt(root, "highlight", now)
	if err != nil {
		t.Fatalf("newExportDirAt with existing zip: %v", err)
	}
	if want := base + "-3"; got != want {
		t.Fatalf("directory = %q, want %q", got, want)
	}

	replay, err := newExportDirAt(root, "replay", now)
	if err != nil {
		t.Fatalf("newExportDirAt replay: %v", err)
	}
	if want := filepath.Join(root, "intercut-replay-20250102-030405"); replay != want {
		t.Fatalf("replay directory = %q, want %q", replay, want)
	}

	if _, err := newExportDirAt(root, "clip", now); err == nil {
		t.Fatal("invalid kind must fail")
	}

	full := filepath.Join(t.TempDir(), "Intercut")
	for attempt := 1; attempt <= 99; attempt++ {
		name := "intercut-replay-20250102-030405"
		if attempt > 1 {
			name += "-" + strconv.Itoa(attempt)
		}
		if err := os.MkdirAll(filepath.Join(full, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := newExportDirAt(full, "replay", now); err == nil {
		t.Fatal("exhausted suffix range must fail")
	}
}
