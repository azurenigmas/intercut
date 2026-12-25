package motion

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestIntroWhenFrameSchedule(t *testing.T) {
	for _, tc := range []struct {
		name       string
		guide      bool
		readyMount bool
		gpu        bool
		wantMount  bool
		wantStart  int
	}{
		// Intro has no GPU gate: the pen moves on the mount frame.
		{name: "guide", guide: true, gpu: false, wantMount: true},
		{name: "gpu-ready", readyMount: true, gpu: true, wantMount: true},
		{name: "ready-later", readyMount: false, gpu: true, wantMount: false, wantStart: 1},
		// Home keeps the no-GPU fallback window of four frames.
		{name: "gpu-fallback", readyMount: true, gpu: false, wantMount: false, wantStart: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ready := ui.NewSignal(tc.readyMount)
			gpu := ui.NewSignal(tc.gpu)
			var ink *ui.Memo[float32]
			tt := ui.NewTester(func() {
				if tc.guide {
					ink, _ = Intro()
					return
				}
				ink, _ = IntroWhen(ready.Get, gpu.Get)
			}, 320, 200)
			defer tt.Close()
			if !tc.readyMount && !tc.guide {
				ready.Set(true)
			}
			moved := ink.Peek() > 0
			if moved != tc.wantMount {
				t.Fatalf("mount ink=%v, want moving=%v", ink.Peek(), tc.wantMount)
			}
			start := 0
			if !moved {
				for i := 1; i <= 8; i++ {
					tt.Frame()
					if ink.Peek() > 0 {
						start = i
						break
					}
				}
				if start != tc.wantStart {
					t.Fatalf("ink started on frame %d, want %d", start, tc.wantStart)
				}
			} else if tc.wantStart != 0 {
				t.Fatal("unexpected start frame")
			}
			// The 860 ms reveal is unchanged: 54 frames of 16 ms.
			frames := 1
			for ink.Peek() < 1 && frames < 80 {
				tt.Frame()
				frames++
			}
			if ink.Peek() != 1 || frames != 54 {
				t.Fatalf("ink=%v after %d frames, want 1 after 54", ink.Peek(), frames)
			}
		})
	}
}

func TestIntroWhenLateGPUKeepsEveryFrame(t *testing.T) {
	ready := ui.NewSignal(true)
	gpu := ui.NewSignal(false)
	var ink *ui.Memo[float32]
	tt := ui.NewTester(func() { ink, _ = IntroWhen(ready.Get, gpu.Get) }, 320, 200)
	defer tt.Close()
	// Let the no-GPU fallback start the reveal, then report acceleration late.
	trace := make([]float32, 0, 56)
	for range 8 {
		tt.Frame()
		trace = append(trace, ink.Peek())
	}
	gpu.Set(true)
	for range 49 {
		tt.Frame()
		trace = append(trace, ink.Peek())
	}
	step := float32(16*time.Millisecond) / float32(860*time.Millisecond)
	for i := 1; i < len(trace); i++ {
		if trace[i] < trace[i-1] {
			t.Fatalf("ink went backwards at frame %d: %v -> %v", i, trace[i-1], trace[i])
		}
		if trace[i-1] == 0 || trace[i] == 1 && trace[i-1]+step >= 1 {
			continue
		}
		if math.Abs(float64(trace[i]-trace[i-1]-step)) > 1e-5 {
			t.Fatalf("frame %d skipped or paused: %v -> %v (want step %v)", i, trace[i-1], trace[i], step)
		}
	}
	if trace[len(trace)-1] != 1 {
		t.Fatalf("reveal incomplete after %d frames: %v", len(trace), trace[len(trace)-1])
	}
}

func TestIntroWhenInterruptedAndResumed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		readyMount bool
	}{
		{name: "start-false", readyMount: false},
		{name: "start-true", readyMount: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ready := ui.NewSignal(tc.readyMount)
			gpu := ui.NewSignal(true)
			var ink, fields *ui.Memo[float32]
			tt := ui.NewTester(func() {
				ink, fields = IntroWhen(ready.Get, gpu.Get)
			}, 320, 200)
			defer tt.Close()

			prevInk, prevFields := ink.Peek(), fields.Peek()
			checkMono := func(stage string) {
				t.Helper()
				curInk, curFields := ink.Peek(), fields.Peek()
				if curInk < prevInk {
					t.Fatalf("%s: ink went backwards: %v -> %v", stage, prevInk, curInk)
				}
				if curFields < prevFields {
					t.Fatalf("%s: fields went backwards: %v -> %v", stage, prevFields, curFields)
				}
				prevInk, prevFields = curInk, curFields
			}
			checkIdle := func(stage string) {
				t.Helper()
				if tt.Animating() || tt.FrameRequested() {
					t.Fatalf("%s: loop still active (animating=%v frameRequested=%v)", stage, tt.Animating(), tt.FrameRequested())
				}
			}

			playedFrames := 0
			if !tc.readyMount {
				if prevInk != 0 || prevFields != 0 {
					t.Fatalf("initial hidden state moved: ink=%v fields=%v", prevInk, prevFields)
				}
				checkIdle("initial-false")
				ready.Set(true)
			} else {
				if prevInk <= 0 || prevInk >= 1 || prevFields != 0 {
					t.Fatalf("initial ready frame unexpected: ink=%v fields=%v", prevInk, prevFields)
				}
				playedFrames = 1
			}

			for playedFrames < 5 {
				tt.Frame()
				playedFrames++
				checkMono("before-interrupt")
			}
			if prevInk <= 0 || prevInk >= 1 {
				t.Fatalf("after 5 frames ink=%v, want in (0, 1)", prevInk)
			}
			if prevFields != 0 {
				t.Fatalf("after 5 frames fields=%v, want 0", prevFields)
			}

			pausedInk, pausedFields := prevInk, prevFields
			ready.Set(false)
			for range 3 {
				tt.Frame()
				checkMono("paused")
				if prevInk != pausedInk || prevFields != pausedFields {
					t.Fatalf("moved while paused: ink=%v (want %v) fields=%v (want %v)", prevInk, pausedInk, prevFields, pausedFields)
				}
				checkIdle("paused")
			}

			ready.Set(true)
			sawFieldsMid := false
			for prevInk < 1 && playedFrames < 80 {
				tt.Frame()
				playedFrames++
				checkMono("resumed")
				if prevFields > 0 && prevFields < 1 {
					sawFieldsMid = true
				}
			}
			if prevInk != 1 || prevFields != 1 || playedFrames != 54 {
				t.Fatalf("resumed end: ink=%v fields=%v after %d playing frames, want 1, 1 after 54", prevInk, prevFields, playedFrames)
			}
			if !sawFieldsMid {
				t.Fatal("fields did not progress through (0, 1) before completion")
			}
			checkIdle("completed")

			// Toggling ready after completion must not replay or restart the loop.
			for _, next := range []bool{false, true} {
				ready.Set(next)
				for range 2 {
					tt.Frame()
					checkMono("after-complete")
					if prevInk != 1 || prevFields != 1 {
						t.Fatalf("after complete toggle(%v): ink=%v fields=%v, want 1, 1", next, prevInk, prevFields)
					}
					checkIdle("after-complete")
				}
			}
		})
	}
}
