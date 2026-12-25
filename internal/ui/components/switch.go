package components

import (
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Switch builds Intercut's disciplined 34x20/14 pill toggle on ui.SwitchBase
// with spring thumb travel, tactile press stretch, and Oklab color interpolation.
func Switch(st *theme.Store, on *ui.Signal[bool], label string, onUserChange ...func()) ui.Element {
	const (
		trackW float32 = 34
		trackH float32 = 20
		thumbD float32 = 14
		pad    float32 = 3
		travel float32 = trackW - thumbD - 2*pad
	)

	sw := ui.SwitchBase(on).
		Label(label).
		Style(
			s.Direction(s.Horizontal),
			s.Width(trackW),
			s.Height(trackH),
			s.Radius(trackH/2),
			s.Padding(pad),
			s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			s.Disabled(s.Opacity(0.42), s.Cursor(s.CursorDefault)),
			ui.Animate(motion.ColorGlide),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			bg := p.Element.Pressed
			if !p.Dark {
				bg = p.Border.Strong.Mix(p.Text.Muted, 0.45)
			}
			if on.Get() {
				bg = p.Accent.Foreground
			}
			slop := max(float32(4), (m.Height-trackH)/2)
			return s.Of(
				s.Background(bg),
				s.HitSlop(slop),
				s.FocusVisible(s.BorderWidth(theme.Rim), s.BorderColor(p.Border.Focused)),
			)
		}))
	if len(onUserChange) > 0 && onUserChange[0] != nil {
		sw.OnChange(onUserChange[0])
	}

	return sw.Children(func() {
		ui.Box().Style(
			s.Width(thumbD),
			s.Height(thumbD),
			s.Radius(thumbD/2),
			s.Pressed(s.ScaleX(1.14), s.ScaleY(0.92)),
			ui.Animate(motion.SwitchThumb),
			s.Dynamic(func() s.Attr {
				p := st.Palette.Get()
				if on.Get() {
					attr := s.Of(
						s.X(travel),
						s.Background(p.Accent.OnAccent),
					)
					if !p.Dark {
						attr = s.Of(attr, s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(24, 24, 22, 0.18)}))
					}
					return attr
				}
				if !p.Dark {
					return s.Of(
						s.X(0),
						s.Background(p.Surface.Elevated),
						s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(24, 24, 22, 0.16)}),
					)
				}
				return s.Of(
					s.X(0),
					s.Background(p.Text.Muted),
				)
			}),
		)
	})
}
