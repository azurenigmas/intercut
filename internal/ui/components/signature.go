package components

import (
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Signature uses centreline strokes in a 318×104 design space. Each lift
// of the pen starts a separate path, including both crossbars.
func Signature(st *theme.Store, progress *ui.Memo[float32], label string, enabled func() bool, enter func()) ui.Element {
	hover, focus := ui.NewSignal(false), ui.NewSignal(false)
	ink := ui.AnimateColorTo(func() s.Color {
		pal := st.Palette.Get()
		if enabled() && (hover.Get() || focus.Get()) {
			return pal.Accent.Foreground
		}
		return pal.Text.Heading
	}, motion.GlideColor(motion.Normal))
	var path ui.Path
	var el ui.Element
	if enter == nil {
		el = ui.Box().PassThrough(true)
	} else {
		el = ui.ButtonBase().Label(label).Disabled(func() bool { return !enabled() }).DimDisabled(false).
			OnHover(hover.Set).OnFocus(focus.Set).OnClick(enter).
			Style(s.Cursor(s.CursorPointer), ui.Animate(motion.Control), s.Pressed(s.Scale(.96)))
	}
	el = el.Draw(func(p *ui.Painter, r ui.Rect) {
		k := min(r.W/318, r.H/104)
		if k <= 0 {
			return
		}
		x, y := r.X+(r.W-318*k)/2, r.Y+(r.H-104*k)/2
		position := float32(1)
		if progress != nil {
			position = progress.Peek()
		}
		if position <= 0 {
			return
		}
		color := ink.Peek()
		begin := func(a, b float32) { path.Reset().MoveTo(x+k*a, y+k*b) }
		curve := func(a, b, c, d, e, f float32) { path.CubeTo(x+k*a, y+k*b, x+k*c, y+k*d, x+k*e, y+k*f) }
		last := float32(0)
		finish := func(end, width float32) bool {
			f := min(1, (position-last)/(end-last))
			last = end
			if f >= 1 {
				p.StrokePath(&path, width*k, color)
			} else if f > 0 {
				p.StrokePath(path.Trim(0, f), width*k, color)
			}
			return f >= 1
		}
		// I
		begin(14, 40)
		curve(-4, 41, 18, 18, 66, 15)
		curve(92, 13, 80, 24, 57, 29)
		curve(48, 31, 43, 31, 37, 30)
		if !finish(.105, 3.4) {
			return
		}
		begin(66, 17)
		curve(55, 30, 45, 61, 30, 78)
		curve(19, 92, 1, 83, 12, 77)
		curve(27, 69, 39, 87, 58, 66)
		if !finish(.226, 4.3) {
			return
		}
		// n, t
		begin(58, 66)
		curve(63, 60, 68, 50, 72, 49)
		curve(76, 48, 66, 68, 62, 78)
		curve(72, 62, 89, 44, 94, 49)
		curve(98, 54, 78, 81, 92, 79)
		curve(104, 77, 130, 31, 130, 25)
		curve(124, 27, 95, 90, 115, 81)
		curve(126, 76, 130, 68, 137, 61)
		if !finish(.43, 4.1) {
			return
		}
		begin(99, 46)
		curve(113, 42, 134, 41, 148, 41)
		if !finish(.471, 3.1) {
			return
		}
		// e, r, c, u
		begin(137, 61)
		curve(153, 68, 170, 42, 153, 48)
		curve(138, 53, 125, 88, 149, 79)
		curve(164, 74, 185, 40, 176, 43)
		curve(168, 47, 178, 56, 192, 51)
		curve(185, 60, 174, 83, 186, 78)
		curve(193, 75, 209, 51, 217, 50)
		curve(223, 48, 223, 53, 218, 58)
		if !finish(.676, 4) {
			return
		}
		begin(217, 50)
		curve(205, 51, 183, 91, 211, 79)
		curve(226, 72, 231, 57, 239, 49)
		curve(228, 68, 222, 92, 245, 71)
		curve(256, 61, 259, 50, 263, 48)
		curve(241, 93, 267, 86, 289, 47)
		if !finish(.858, 4.2) {
			return
		}
		// t with a tapered exit
		begin(289, 47)
		curve(294, 38, 302, 24, 300, 24)
		curve(294, 26, 269, 81, 283, 81)
		curve(291, 81, 303, 69, 312, 64)
		if !finish(.961, 4) {
			return
		}
		begin(271, 46)
		curve(282, 43, 296, 42, 314, 41)
		finish(1, 3)
	})
	ui.Effect(func() {
		if progress != nil {
			progress.Get()
		}
		ink.Get()
		el.Repaint()
	})
	return el
}

func Wordmark(st *theme.Store, progress *ui.Memo[float32]) ui.Element {
	return Signature(st, progress, "Intercut", func() bool { return false }, nil)
}
