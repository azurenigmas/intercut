//go:build !(js && wasm)

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/live"
)

type fakeHighlightSession struct {
	mu         sync.Mutex
	heard      time.Duration
	delay      int
	ops        []string
	syncErr    error
	exportErr  error
	exportPath string
	result     live.HighlightExportResult
}

func (f *fakeHighlightSession) Telemetry() live.Telemetry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return live.Telemetry{Heard: f.heard}
}
func (f *fakeHighlightSession) Delay() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.delay
}
func (f *fakeHighlightSession) SyncHighlights(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "sync")
	return f.syncErr
}
func (f *fakeHighlightSession) ExportLatestHighlight(ctx context.Context, directory string) (live.HighlightExportResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "export")
	f.exportPath = directory
	return f.result, f.exportErr
}

func TestExportHighlightAtSettlesOnceAndPropagatesErrors(t *testing.T) {
	dir := t.TempDir()
	f := &fakeHighlightSession{heard: 2 * time.Second, result: live.HighlightExportResult{ID: 4, Directory: dir}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := exportHighlightAt(ctx, f, 200*time.Millisecond, dir); err != nil {
		t.Fatal(err)
	}
	if len(f.ops) != 2 || f.ops[0] != "sync" || f.ops[1] != "export" || f.exportPath != dir {
		t.Fatalf("expected one sync then one export, got %v path=%q", f.ops, f.exportPath)
	}

	// No candidate is a returned error and is never retried or replaced by recent.
	f = &fakeHighlightSession{heard: 2 * time.Second, exportErr: live.ErrNoHighlight}
	if err := exportHighlightAt(ctx, f, 200*time.Millisecond, dir); !errors.Is(err, live.ErrNoHighlight) {
		t.Fatalf("ErrNoHighlight lost: %v", err)
	}
	if len(f.ops) != 2 || f.ops[0] != "sync" || f.ops[1] != "export" {
		t.Fatalf("one-shot contract broken: %v", f.ops)
	}

	// Synchronisation failure aborts before any export attempt.
	f = &fakeHighlightSession{heard: 2 * time.Second, syncErr: errors.New("settle failed")}
	if err := exportHighlightAt(ctx, f, 200*time.Millisecond, dir); err == nil || err.Error() != "settle failed" {
		t.Fatalf("sync error lost: %v", err)
	}
	if len(f.ops) != 1 || f.ops[0] != "sync" {
		t.Fatalf("export ran after sync failure: %v", f.ops)
	}

	// Unavailable with reasons is also returned unchanged.
	f = &fakeHighlightSession{heard: 2 * time.Second, exportErr: live.ErrHighlightUnavailable}
	if err := exportHighlightAt(ctx, f, 200*time.Millisecond, dir); !errors.Is(err, live.ErrHighlightUnavailable) {
		t.Fatalf("unavailable lost: %v", err)
	}

	// A cancelled context returns promptly without waiting for the trigger.
	dead, stop := context.WithCancel(context.Background())
	stop()
	f = &fakeHighlightSession{}
	if err := exportHighlightAt(dead, f, 200*time.Millisecond, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel not propagated: %v", err)
	}
	if len(f.ops) != 0 {
		t.Fatalf("cancelled wait ran export: %v", f.ops)
	}

	// The trigger is based on heard position, not a delay-shifted wall clock.
	f = &fakeHighlightSession{heard: 0, delay: 60}
	short, stopShort := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer stopShort()
	if err := exportHighlightAt(short, f, 50*time.Millisecond, filepath.Join(dir, "x")); err == nil {
		t.Fatal("unheard trigger exported without waiting")
	}
	if len(f.ops) != 0 {
		t.Fatalf("trigger ran before heard reached target: %v", f.ops)
	}
}

func TestHighlightLogWriterNilStaysNilInterface(t *testing.T) {
	var nilFile *os.File
	if got := highlightLogWriter(nil); got != nil {
		t.Fatalf("nil file produced non-nil interface: %T %v", got, got)
	}
	if got := highlightLogWriter(nilFile); got != nil {
		t.Fatalf("typed nil file produced non-nil interface: %T %v", got, got)
	}
	file, err := os.CreateTemp(t.TempDir(), "events-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if got := highlightLogWriter(file); got != io.Writer(file) {
		t.Fatalf("explicit file was not forwarded: %T %v", got, got)
	}
}
