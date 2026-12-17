// Package motion defines Intercut's calibrated physics and timing grammar on
// MyGo's native GPU transition engine.
package motion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Calibrated durations chosen by the visual mass that moves:
//   - Quick: hover tints, press feedback, brisk exits
//   - Normal: controls, switches, popovers, icon swaps
//   - Aperture: home-to-stage optical aperture reveal
//   - Theme: accent and surface Oklab crossfades
//   - Panel / Scene: side drawer morphs, segmented indicator glides, floating docks
const (
	Quick    = 90 * time.Millisecond
	Normal   = 220 * time.Millisecond
	StageOut = 240 * time.Millisecond
	Aperture = 340 * time.Millisecond
	Theme    = 340 * time.Millisecond
	Panel    = 420 * time.Millisecond
	Scene    = Panel
)

// StageEase gives home <-> stage transitions an immediate, responsive launch
// followed by a silky deceleration in BOTH directions (never reversed into Ease-In).
var StageEase = ui.CubicBezier(0.22, 1.0, 0.36, 1.0)

// Directional animations for entering and leaving the Stage with zero dead zone.
var (
	StageEnter = ui.Animation{Duration: Aperture, Ease: StageEase}
	StageExit  = ui.Animation{Duration: StageOut, Ease: StageEase}
)

const (
	settleBounce = 0.20
	drawerTime   = 280 * time.Millisecond
)

// Settle returns a spring that leaves immediately and lands with a subtle,
// magnetic overshoot — used for spatial travel (segments, docks, cards, throws).
func Settle(period time.Duration) ui.Animation {
	return ui.Animation{
		Spring: ui.SpringOptions{Duration: period, Bounce: settleBounce},
		Oklab:  true,
	}
}

// Glide returns a critically damped spring with zero overshoot — used for
// spatial settles without bounce (aperture wipes, drawers, shifts).
func Glide(period time.Duration) ui.Animation {
	return ui.Animation{
		Spring: ui.SpringOptions{Duration: period, Bounce: 0},
		Oklab:  true,
	}
}

// GlideColor returns a critically damped Oklab animation marked NonMotion so
// pure color and opacity transitions continue smoothly under Reduce Motion.
func GlideColor(period time.Duration) ui.Animation {
	return ui.Animation{
		Spring:    ui.SpringOptions{Duration: period, Bounce: 0},
		Oklab:     true,
		NonMotion: true,
	}
}

// Calibrated spring specs for continuous GPU-driven animated values.
var (
	// MeterAttack is the brisk broadcast PPM rise ballistics for loudness meters.
	MeterAttack = ui.Animation{
		Spring:    ui.SpringOptions{Duration: 70 * time.Millisecond, Bounce: 0},
		NonMotion: true,
	}

	// MeterRelease is the smooth broadcast PPM fall ballistics for loudness meters.
	MeterRelease = ui.Animation{
		Spring:    ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0},
		NonMotion: true,
	}

	// PiPThrow snaps dragged picture-in-picture windows into safe stage corners.
	PiPThrow = ui.Animation{
		Spring: ui.SpringOptions{Duration: Panel, Bounce: 0.14},
	}

	// HorizonSpring rescales the program timeline smoothly when changing delay tier.
	HorizonSpring = Glide(Panel).Spring

	// HeartPop gives favoriting a crisp, restrained tactile bounce.
	HeartPop = ui.Animation{
		Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.34},
	}
)

// Shared immutable Transition specs so elements sharing a motion spec intern
// identically with zero per-mount allocations.
var (
	GroupTarget = &ui.Transition{Animation: ui.Snappy, Position: true, Opacity: true, Pose: true, Colors: true, Height: true}
	SwitchThumb = &ui.Transition{Animation: Settle(Normal), Pose: true, Colors: true}

	// ColorGlide smoothly blends hover, press, and identity colors in Oklab.
	ColorGlide = &ui.Transition{
		Animation: GlideColor(Normal),
		Colors:    true,
	}

	// ThemeSurface glides full-window backgrounds, panels, and borders when
	// switching accent family in perceptual Oklab space.
	ThemeSurface = &ui.Transition{
		Animation: GlideColor(Theme),
		Colors:    true,
	}

	// Control animates buttons and interactive chips on hover/press/focus.
	Control = &ui.Transition{
		Animation: Glide(Normal),
		Colors:    true,
		Opacity:   true,
		Radius:    true,
		Shadow:    true,
		Pose:      true,
	}

	// Drawer animates collapsible side panels cleanly without overshoot.
	Drawer = &ui.Transition{
		Animation: Glide(drawerTime),
		Width:     true,
		Colors:    true,
		Opacity:   true,
	}

	// Card animates interactive tiles and cards on mount, exit, hover, and reorder.
	Card = &ui.Transition{
		Animation:    Settle(Normal),
		Colors:       true,
		Opacity:      true,
		Radius:       true,
		Shadow:       true,
		Pose:         true,
		Position:     true,
		ExitDuration: Quick,
	}

	// Dock animates the floating action dock over the stage without layout reflow.
	Dock = &ui.Transition{
		Animation:    Settle(Scene),
		Colors:       true,
		Opacity:      true,
		Radius:       true,
		Shadow:       true,
		Pose:         true,
		ExitDuration: 150 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}

	// Popover animates anchored glass popovers using pure GPU transform & opacity
	// so dismissal never drops or triggers double-blur frame hitching.
	Popover = &ui.Transition{
		Animation:    Glide(200 * time.Millisecond),
		Colors:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 135 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}

	// FullScreenExit reveals and tucks the bottom-right fullscreen exit control.
	FullScreenExit = &ui.Transition{
		Animation:    Glide(Normal),
		Colors:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 150 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}

	// StepPill smoothly resizes onboarding progress segments.
	StepPill = &ui.Transition{
		Animation: Glide(260 * time.Millisecond),
		Width:     true,
		Colors:    true,
		Opacity:   true,
	}

	// DepthOverlay animates floating pills, toasts, and overlays entering and
	// leaving through a subtle optical focus pull (s.Blur).
	DepthOverlay = &ui.Transition{
		Animation:    Settle(Normal),
		Colors:       true,
		Opacity:      true,
		Radius:       true,
		Pose:         true,
		ExitDuration: 140 * time.Millisecond,
	}

	// Fade eases quiet indicators and subtle chrome overlays in and out.
	Fade = &ui.Transition{
		Animation:    GlideColor(Normal),
		Opacity:      true,
		ExitDuration: Quick,
	}

	// StageView crossfades major workspace surfaces smoothly.
	StageView = &ui.Transition{
		Animation:    Glide(Panel),
		Opacity:      true,
		Pose:         true,
		ExitDuration: 140 * time.Millisecond,
	}

	// Dialog animates modal sheets (platform accounts, QR scan) with crisp
	// GPU scale/lift and synchronized backdrop fade.
	Dialog = &ui.Transition{
		Animation:    Glide(Normal),
		Colors:       true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 150 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}

	// TrackExpand animates only the vertical height of the hovered program timeline.
	TrackExpand = &ui.Transition{
		Animation: Glide(Normal),
		Height:    true,
		Radius:    true,
		Colors:    true,
	}

	// AlignLane glides alignment waveform lanes toward lock convergence.
	AlignLane = &ui.Transition{
		Animation: Glide(950 * time.Millisecond),
		Pose:      true,
	}

	// PillReveal smoothly expands and fades status pills in from zero width.
	PillReveal = &ui.Transition{
		Animation:    Glide(Aperture),
		Width:        true,
		Opacity:      true,
		Pose:         true,
		ExitDuration: 180 * time.Millisecond,
	}

	// StandbySlide crossfades rotating stage standby slates with an optical
	// focus pull and gentle vertical settle.
	StandbySlide = &ui.Transition{
		Animation:    Glide(Panel),
		Opacity:      true,
		Pose:         true,
		ExitDuration: 220 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
)

// Content transition presets for rolling numbers, symbol replacements, and
// smooth Oklab-aware character morphing.
var (
	RollingNumber = ui.ContentTransition{
		Numeric:   true,
		Animation: Glide(300 * time.Millisecond),
	}

	IconSwap = ui.ContentTransition{
		Animation: Settle(Normal),
	}

	TextMorph = ui.ContentTransition{
		Morph:     true,
		Animation: Settle(Panel),
	}
)

// MatchPill builds a shared-element transition for a sliding selection pill
// inside segmented controls or swatch rings.
func MatchPill(id any) *ui.Transition {
	return &ui.Transition{
		Animation: Settle(Panel),
		Match:     id,
		Colors:    true,
	}
}

// DockSurface translates a fixed-size panel. A matched resize would
// resample its text and backdrop at every intermediate size.
var DockSurface = &ui.Transition{
	Animation: Glide(drawerTime), Pose: true, Opacity: true, ExitDuration: Normal,
}

// Flight builds a Keynote-style Magic Move shared-element transition across
// different parents (avatars, import links, camera layers, viewfinder corners).
func Flight(id any, period time.Duration) *ui.Transition {
	return &ui.Transition{
		Animation: Settle(period),
		Match:     id,
		Fly:       true,
		Radius:    true,
		Colors:    true,
		Opacity:   true,
		Pose:      true,
	}
}

// RosterFlight combines source card hover/reorder/collapse physics with shared
// Magic Move flight between the quick-pick roster and active source list so
// elements need only a single ui.Animate declaration.
func RosterFlight(id any) *ui.Transition {
	return &ui.Transition{
		Animation:    Settle(Normal),
		Match:        id,
		Fly:          true,
		Position:     true,
		Radius:       true,
		Opacity:      true,
		Colors:       false,
		Shadow:       true,
		Pose:         true,
		ExitDuration: Quick,
	}
}

// StagedContent staggers sequential group reveals on mount while exiting
// immediately together on dismissal.
func StagedContent(duration, delay time.Duration) *ui.Transition {
	a := Glide(duration)
	a.Delay = delay
	return &ui.Transition{
		Animation:    a,
		Opacity:      true,
		Pose:         true,
		ExitDelay:    -1,
		ExitDuration: 120 * time.Millisecond,
	}
}

// DwellRamp builds a linear non-motion fill animation for a carousel dwell bar.
func DwellRamp(duration time.Duration) ui.Animation {
	return ui.Animation{
		Duration:  duration,
		Ease:      ui.Linear,
		NonMotion: true,
	}
}

// NewPulse creates a continuous NonMotion breathing opacity animation for live
// status indicators.
func NewPulse() *ui.Animated {
	return ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 1.0},
		{At: 900 * time.Millisecond, Value: 0.35, Ease: ui.EaseInOut},
		{At: 1800 * time.Millisecond, Value: 1.0, Ease: ui.EaseInOut},
	}, ui.KeyframeOptions{Repeat: ui.RepeatForever, NonMotion: true})
}

// Pure 2D GPU-affine standby card throw and minimal indicator transitions.
// Avoids 3D projective passes and blur so transitions stay locked at 120fps.
var (
	// StandbyCardThrow swings standby cards along a playful 2D kinetic arc
	// (X, Y, Rotate, Scale, Opacity) with crisp magnetic settle.
	StandbyCardThrow = &ui.Transition{
		Animation: ui.Animation{
			Spring: ui.SpringOptions{Duration: 360 * time.Millisecond, Bounce: 0.14},
			Oklab:  true,
		},
		Opacity:      true,
		Pose:         true,
		ExitDuration: 190 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}

	// DeckIndicator glides the active dot capsule expansion cleanly.
	DeckIndicator = &ui.Transition{
		Animation: Settle(260 * time.Millisecond),
		Width:     true,
		Colors:    true,
		Opacity:   true,
	}

	// DeckArrowReveal fades and slides the prev/next arrows when hovering the dot strip.
	DeckArrowReveal = &ui.Transition{
		Animation:    Glide(180 * time.Millisecond),
		Opacity:      true,
		Pose:         true,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
)
