//go:build windows

package window

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func resetWarmupForTest(t *testing.T) {
	t.Helper()
	prev := stageWarmupStarted.Swap(false)
	t.Cleanup(func() { stageWarmupStarted.Store(prev) })
}

func TestStageWarmupRecorderFrame(t *testing.T) {
	r := ui.NewRecorder(stageWarmupView, ui.RecorderOptions{
		Width:  stageWarmupSize,
		Height: stageWarmupSize,
	})
	defer r.Close()

	if w, h := r.Size(); w != stageWarmupSize || h != stageWarmupSize {
		t.Fatalf("recorder size = %dx%d, want %dx%d", w, h, stageWarmupSize, stageWarmupSize)
	}
	if sc := r.Frame(0, nil); sc == nil {
		t.Fatal("r.Frame(0, nil) returned nil scene")
	}
	st := r.Stats()
	if st.Frames != 1 || st.Made < 2 || st.Painted == 0 {
		t.Fatalf("unexpected recorder stats: %+v", st)
	}
}

func TestStageWarmupLateGPUAndSingleTrigger(t *testing.T) {
	resetWarmupForTest(t)
	t.Setenv("MYGO_GPU", "")

	w := newStageWarmup()
	if w == nil {
		t.Fatal("newStageWarmup() returned nil")
	}
	defer w.close()

	var calls atomic.Int32
	started := make(chan struct{}, 2)
	w.run = func(context.Context, ui.Preferences) {
		calls.Add(1)
		started <- struct{}{}
	}

	// Simulate many non-accelerated frames (beyond the old 4-frame cutoff):
	// trigger is never invoked while p.Accelerated() is false.
	var gpuReady atomic.Bool
	onDraw := func(accelerated bool, prefs ui.Preferences) {
		if accelerated && gpuReady.CompareAndSwap(false, true) {
			w.trigger(prefs)
		}
	}
	for range 12 {
		onDraw(false, ui.Preferences{})
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("warmup started before GPU was ready: calls = %d", got)
	}

	// First accelerated draw triggers warmup once.
	onDraw(true, ui.Preferences{})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for late GPU warmup")
	}

	// Subsequent accelerated draws, direct triggers, and concurrent calls
	// from another window must not start a second warmup.
	var wg sync.WaitGroup
	other := &stageWarmup{ctx: w.ctx, cancel: w.cancel, run: w.run}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			onDraw(true, ui.Preferences{})
			w.trigger(ui.Preferences{})
			other.trigger(ui.Preferences{})
		}()
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("warmup calls = %d, want 1", got)
	}
	if got := newStageWarmup(); got != nil {
		t.Fatal("newStageWarmup() should return nil after warmup already started")
	}
}

func TestStageWarmupSkipsGPUDisabledAndReduceTransparency(t *testing.T) {
	resetWarmupForTest(t)
	t.Setenv("MYGO_GPU", "0")
	if got := newStageWarmup(); got != nil {
		t.Fatal("newStageWarmup() should return nil when MYGO_GPU=0")
	}

	t.Setenv("MYGO_GPU", "")
	w := newStageWarmup()
	if w == nil {
		t.Fatal("newStageWarmup() returned nil")
	}
	defer w.close()

	var calls atomic.Int32
	w.run = func(context.Context, ui.Preferences) { calls.Add(1) }

	w.trigger(ui.Preferences{ReduceTransparency: true})
	if stageWarmupStarted.Load() || calls.Load() != 0 {
		t.Fatal("ReduceTransparency should skip warmup without consuming the one-shot guard")
	}

	t.Setenv("MYGO_GPU", "0")
	w.trigger(ui.Preferences{})
	if stageWarmupStarted.Load() || calls.Load() != 0 {
		t.Fatal("MYGO_GPU=0 should skip warmup without consuming the one-shot guard")
	}
}

func TestStageWarmupCancelOnClose(t *testing.T) {
	resetWarmupForTest(t)
	t.Setenv("MYGO_GPU", "")

	// Closing before trigger prevents launch.
	w1 := newStageWarmup()
	var calls atomic.Int32
	w1.run = func(context.Context, ui.Preferences) { calls.Add(1) }
	w1.close()
	w1.trigger(ui.Preferences{})
	if stageWarmupStarted.Load() || calls.Load() != 0 {
		t.Fatal("closed warmup should not launch")
	}

	// Closing after launch cancels ctx without blocking.
	w2 := newStageWarmup()
	canceled := make(chan struct{})
	w2.run = func(ctx context.Context, _ ui.Preferences) {
		<-ctx.Done()
		close(canceled)
	}
	w2.trigger(ui.Preferences{})
	w2.close()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for warmup cancellation after close")
	}

	// Already-canceled context returns immediately inside warmStageShaders.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	warmStageShaders(ctx, ui.Preferences{})
}
