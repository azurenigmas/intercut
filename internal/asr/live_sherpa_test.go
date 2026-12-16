//go:build windows

package asr

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveSherpaRecognizesAfterRestart(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SIDECAR") != "1" {
		t.Skip("set INTERCUT_RUN_SIDECAR=1 to exercise the Windows binaries")
	}
	t.Chdir("../..")
	cfg, err := DefaultSidecarConfig()
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewLiveSherpa(cfg, "data/sidecar/runtime/bin/sherpa-onnx-offline-websocket-server.exe")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	ready := make(chan int, 4)
	go func() {
		defer close(done)
		server.Run(ctx, func(detail string) {
			var port, pid int
			if _, err := fmt.Sscanf(detail, "ASR 127.0.0.1:%d PID %d", &port, &pid); err == nil {
				ready <- pid
			}
		})
	}()
	waitReady := func() int {
		select {
		case pid := <-ready:
			return pid
		case <-time.After(12 * time.Second):
			t.Fatal("ASR endpoint did not become ready")
			return 0
		}
	}
	paths, err := filepath.Glob("data/samples/*2026KPL*.mp4")
	if err != nil || len(paths) != 1 {
		t.Fatalf("official fixture %q %v", paths, err)
	}
	data, err := exec.CommandContext(t.Context(), cfg.FFmpegPath, "-v", "error", "-ss", "680", "-i", paths[0], "-t", "5", "-vn", "-ac", "1", "-ar", "16000", "-f", "f32le", "pipe:1").Output()
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]float32, len(data)/4)
	for i := range pcm {
		pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
	}
	old := waitReady()
	if _, err := server.Recognize(ctx, make([]float32, 31*16000)); !errors.Is(err, ErrLiveASRInput) {
		t.Fatalf("oversized utterance sent to server: %v", err)
	}
	for i := 0; i < 2; i++ {
		if text, err := server.Recognize(ctx, pcm); err != nil || text == "" {
			t.Fatalf("recognition %q %v", text, err)
		}
	}
	proc, err := os.FindProcess(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Kill(); err != nil {
		t.Fatal(err)
	}
	proc.Release()
	if next := waitReady(); next == old {
		t.Fatal("server did not restart")
	}
	if text, err := server.Recognize(ctx, pcm); err != nil || text == "" {
		t.Fatalf("recognition after restart %q %v", text, err)
	}
}
