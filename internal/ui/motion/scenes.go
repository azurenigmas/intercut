package motion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The signature writes once per window. Returning keeps the completed strokes.
func Intro() (ink, fields *ui.Memo[float32]) {
	return IntroWhen(nil)
}

// IntroWhen starts the signature ink reveal only once ready reports true (e.g.
// after onboarding closes), so first-time users still see the full stroke reveal.
func IntroWhen(ready func() bool) (ink, fields *ui.Memo[float32]) {
	t := ui.NewTimeline(ui.TimelineOptions{Paused: true})
	tween := func(at, d time.Duration, ease ui.Easing) *ui.Memo[float32] {
		return t.Tween(ui.Tween{From: 0, To: 1, Duration: d * time.Millisecond, Ease: ease}, ui.AtTime(at*time.Millisecond))
	}
	ink, fields = tween(0, 860, ui.Linear), tween(580, 280, ui.EaseOut)
	c := ui.Current()
	var elapsed time.Duration
	warmFrames := 0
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
			// Let the initial window layout and surface settle before pen-down.
			if warmFrames < 3 && !c.Preferences().ReduceMotion {
				warmFrames++
				return true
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

// Reveal keeps a single reversible playhead for the whole scene. A second
// click during a return continues from the current frame.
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
