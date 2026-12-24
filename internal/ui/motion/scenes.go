package motion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The signature writes once per window. Returning keeps the completed strokes.
func Intro() (ink, fields *ui.Memo[float32]) {
	return IntroWhen(nil, nil)
}

// IntroWhen starts the signature ink reveal only once ready reports true (e.g.
// after onboarding closes) and, when gpuReady is provided by a native desktop
// window, waits for D3D11 acceleration (or a brief software fallback window) so
// the opening pen-down stroke runs at locked display refresh rate.
func IntroWhen(ready, gpuReady func() bool) (ink, fields *ui.Memo[float32]) {
	t := ui.NewTimeline(ui.TimelineOptions{Paused: true})
	tween := func(at, d time.Duration, ease ui.Easing) *ui.Memo[float32] {
		return t.Tween(ui.Tween{From: 0, To: 1, Duration: d * time.Millisecond, Ease: ease}, ui.AtTime(at*time.Millisecond))
	}
	ink, fields = tween(0, 860, ui.Linear), tween(580, 280, ui.EaseOut)
	c := ui.Current()
	var elapsed time.Duration
	warmFrames := 0
	gpuWaitFrames := 0
	gpuSettled := false
	// Home waits briefly for GPU acceleration to settle; the guide preview
	// has no such gate and starts immediately.
	gpuFallbackFrames := 4
	if ready == nil {
		gpuFallbackFrames = 0
	}
	// One settle frame keeps the pen-down stroke smooth without delaying it.
	warmUntil := 1
	running := false
	start := func() {
		if running || elapsed >= t.Duration() {
			return
		}
		running = true
		ui.OnFrame(func(f ui.Frame) bool {
			if ready != nil && !ui.Untrack(ready) {
				running = false
				return false
			}
			if !c.Preferences().ReduceMotion {
				if gpuReady != nil && !gpuSettled {
					if ui.Untrack(gpuReady) {
						gpuSettled = true
						warmFrames = 0
					} else if gpuWaitFrames < gpuFallbackFrames {
						gpuWaitFrames++
						return true
					}
				}
				// Let the initial window layout settle before pen-down.
				if warmFrames < warmUntil {
					warmFrames++
					return true
				}
			}
			elapsed += min(f.Delta, 20*time.Millisecond)
			if c.Preferences().ReduceMotion {
				elapsed = t.Duration()
			}
			t.Seek(min(elapsed, t.Duration()))
			if elapsed >= t.Duration() {
				running = false
				return false
			}
			return true
		})
	}
	if ready == nil {
		start()
	} else {
		ui.Watch(ready, func(ok, _ bool) {
			if ok {
				start()
			}
		})
		if ui.Untrack(ready) {
			start()
		}
	}
	return ink, fields
}

// Reveal keeps a single reversible playhead for symmetric transitions (such as
// the three-sector curtain). A second click during a return continues smoothly.
func Reveal(on func() bool, duration time.Duration) *ui.Memo[float32] {
	t := ui.NewTimeline(ui.TimelineOptions{Paused: true})
	v := t.Tween(ui.Tween{From: 0, To: 1, Duration: duration, Ease: ui.EaseInOut})
	ui.Watch(on, func(next, _ bool) {
		if next {
			t.Play()
		} else {
			t.Reverse()
		}
	})
	return v
}

// DirectionalReveal animates 0 <-> 1 using independent Ease-Out curves on both
// enter and exit so returning starts moving on frame 1 with zero ease-in lag.
func DirectionalReveal(on func() bool, enter, exit ui.Animation) *ui.Animated {
	v := ui.NewAnimated(0, enter)
	ui.Watch(on, func(next, _ bool) {
		if next {
			v.Animate(1, enter)
		} else {
			v.Animate(0, exit)
		}
	})
	return v
}

func Follow(target func() float32) *ui.Animated { return ui.Spring(target, HorizonSpring) }
func Highlight(on func() bool) *ui.Animated {
	return ui.Spring(func() float32 {
		if on() {
			return 1
		}
		return 0
	}, Glide(Normal).Spring)
}

func CutSweep() (*ui.Timeline, *ui.Memo[float32]) {
	t := ui.NewTimeline(ui.TimelineOptions{Paused: true})
	return t, t.Tween(ui.Tween{From: 0, To: 1, Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
}

var PeakFall = GlideColor(900 * time.Millisecond)

// SectionEntry is the point at which the arriving page replaces the signature.
const SectionEntry = .64

var PageContent = StagedContent(Normal, 0)
