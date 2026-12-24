package components

import (
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ButtonKind names the visual hierarchy of a button.
type ButtonKind uint8

const (
	FilledButton ButtonKind = iota + 1
	PrimaryButton
	AccentButton
	SubtleButton
	OutlinedButton
	DestructiveButton
)

// ButtonSize selects control height.
type ButtonSize uint8

const (
	MediumButton ButtonSize = iota + 1
	CompactButton
)

// ButtonOptions configures Button.
type ButtonOptions struct {
	Keycaps          []string
	Text             func() string
	Label            string
	Icon             icons.Name
	TrailingIcon     icons.Name
	TrailingIconFunc func() icons.Name
	Kind             ButtonKind
	Size             ButtonSize
	Round            bool
	Glass            bool
	Selected         func() bool
	Disabled         func() bool
	Tooltip          string
	OnClick          func()
}

// Button builds a refined, spring-responsive push button on ui.ButtonBase.
func Button(st *theme.Store, opts ButtonOptions) ui.Element {
	kind := opts.Kind
	if kind == 0 {
		kind = FilledButton
	}
	size := opts.Size
	if size == 0 {
		size = MediumButton
	}

	el := ui.ButtonBase().
		Label(opts.Label).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.BorderWidth(theme.Rim),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			s.Pressed(s.Scale(0.975)),
			s.Disabled(s.Opacity(0.42), s.Cursor(s.CursorDefault)),
			ui.Animate(motion.Control),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			sz := st.Settings.Get().UIFontSize
			sel := opts.Selected != nil && opts.Selected()

			h := m.Height
			px := m.Space(theme.Space12)
			textSize := theme.TextSmall
			if size == CompactButton {
				h = m.InlineHeight
				px = m.Space(theme.Space10)
				textSize = theme.TextSmall
			}
			rad := m.ButtonRadius(h)
			if opts.Round || kind == PrimaryButton {
				rad = theme.Pill(h)
			}

			rest, hover, pressed, border, ink := buttonPalette(p, kind, sel)
			if opts.Glass {
				rest = s.Transparent
			}
			hoverBorder := border
			if border.A > 0 {
				hoverBorder = p.Border.Strong
			}
			return s.Of(
				s.Height(h),
				s.Padding(0, px),
				s.Gap(m.Space(theme.Space06)),
				s.Radius(rad),
				s.Background(rest),
				s.BorderColor(border),
				s.TextColor(ink),
				s.FontSize(textSize.Size(sz)),
				s.FixedLineHeight(textSize.LineHeight(sz)),
				s.FontWeight(s.Medium),
				s.Hover(s.Background(hover), s.BorderColor(hoverBorder)),
				s.Pressed(s.Background(pressed), s.Scale(0.975)),
				s.FocusVisible(s.BorderColor(p.Border.Focused)),
			)
		}))

	if opts.Glass {
		GlassControl(el, st, nil)
	}
	if opts.Disabled != nil {
		el.Disabled(opts.Disabled)
	}
	if opts.Tooltip != "" {
		el.Tooltip(opts.Tooltip)
	}
	if opts.OnClick != nil {
		el.OnClick(opts.OnClick)
	}

	return el.Children(func() {
		if opts.Icon != "" {
			ui.Icon(opts.Icon.SVG()).Style(s.Dynamic(func() s.Attr {
				iconSz := st.Controls.Get().InlineIcon
				return s.Of(s.Width(iconSz), s.Height(iconSz))
			}))
		}
		if opts.Text != nil {
			ui.Text(opts.Text).Style(s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…")).ContentTransition(motion.TextMorph)
		} else if opts.Label != "" {
			ui.Text(opts.Label).Style(s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…"))
		}
		if opts.TrailingIconFunc != nil {
			ui.Icon(func() *ui.SVG { return opts.TrailingIconFunc().SVG() }).Style(s.Dynamic(func() s.Attr {
				iconSz := st.Controls.Get().InlineIcon
				return s.Of(s.Width(iconSz), s.Height(iconSz))
			})).ContentTransition(motion.IconSwap)
		} else if opts.TrailingIcon != "" {
			ui.Icon(opts.TrailingIcon.SVG()).Style(s.Dynamic(func() s.Attr {
				iconSz := st.Controls.Get().InlineIcon
				return s.Of(s.Width(iconSz), s.Height(iconSz))
			}))
		}
		// MyGo Gallery text.go: compact inline key caps.
		for _, key := range opts.Keycaps {
			ui.Text(key).Style(s.Font(theme.MonoFontFamily), s.Padding(1, 5), s.Radius(4), s.Dynamic(func() s.Attr {
				p := st.Palette.Get()
				return s.Of(s.FontSize(theme.TextCaption.Size(st.Settings.Get().UIFontSize)), s.TextColor(p.Text.Muted), s.Background(p.Stage.Hover))
			}))
		}
	})
}

// IconButtonOptions configures IconButton.
type IconButtonOptions struct {
	Label    string
	Tooltip  string
	Icon     icons.Name
	IconFunc func() *ui.SVG
	IconSize float32
	Kind     ButtonKind
	Size     ButtonSize
	Round    bool
	Glass    bool
	Selected func() bool
	Disabled func() bool
	OnClick  func()
}

// IconButton builds a square or circular icon-only control with optional
// smooth icon swap and interactive Liquid Glass support.
func IconButton(st *theme.Store, opts IconButtonOptions) ui.Element {
	kind := opts.Kind
	if kind == 0 {
		kind = SubtleButton
	}
	size := opts.Size
	if size == 0 {
		size = MediumButton
	}

	el := ui.ButtonBase().
		Label(opts.Label).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.BorderWidth(theme.Rim),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			s.Pressed(s.Scale(0.94)),
			s.Disabled(s.Opacity(0.42), s.Cursor(s.CursorDefault)),
			ui.Animate(motion.Control),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			sel := opts.Selected != nil && opts.Selected()

			h := m.Height
			if size == CompactButton {
				h = m.InlineHeight
			}
			// Standalone icon buttons are perfect circles; checkbox-like
			// outlined toggles keep the ordinary button radius.
			rad := theme.Pill(h)
			if opts.Kind == OutlinedButton && !opts.Round {
				rad = m.ButtonRadius(h)
			}
			rest, hover, pressed, border, ink := buttonPalette(p, kind, sel)
			hoverBorder := border
			if border.A > 0 && kind != SubtleButton {
				hoverBorder = p.Border.Strong
			}
			if opts.Glass {
				rest = s.Transparent
				border = p.Stage.Outline
				hoverBorder = p.Stage.Focus
				ink = p.Stage.Icon
			}
			attr := s.Of(
				s.Width(h),
				s.Height(h),
				s.Radius(rad),
				s.Background(rest),
				s.BorderColor(border),
				s.TextColor(ink),
				s.Hover(s.Background(hover), s.BorderColor(hoverBorder), s.TextColor(p.Text.Heading)),
				s.Pressed(s.Background(pressed), s.Scale(0.94)),
				s.FocusVisible(s.BorderColor(p.Border.Focused), s.TextColor(p.Text.Heading)),
			)
			// Never shrink the pointer target below the regular control height.
			if slop := (m.Height - h) / 2; slop > 0 {
				attr = s.Of(attr, s.HitSlop(slop))
			}
			return attr
		}))

	if opts.Glass {
		GlassControl(el, st, nil)
	}

	tip := opts.Tooltip
	if tip == "" {
		tip = opts.Label
	}
	if tip != "" {
		el.Tooltip(tip)
	}
	if opts.Disabled != nil {
		el.Disabled(opts.Disabled)
	}
	if opts.OnClick != nil {
		el.OnClick(opts.OnClick)
	}

	return el.Children(func() {
		iconStyle := s.Dynamic(func() s.Attr {
			if opts.IconSize > 0 {
				return s.Of(s.Width(opts.IconSize), s.Height(opts.IconSize))
			}
			m := st.Controls.Get()
			sz := m.Icon
			if size == CompactButton {
				sz = m.InlineIcon
			}
			return s.Of(s.Width(sz), s.Height(sz))
		})
		if opts.IconFunc != nil {
			ui.Icon(opts.IconFunc).Style(iconStyle).ContentTransition(motion.IconSwap)
		} else if opts.Icon != "" {
			ui.Icon(opts.Icon.SVG()).Style(iconStyle)
		}
	})
}

func buttonPalette(p theme.Palette, kind ButtonKind, selected bool) (rest, hover, pressed, border, ink s.Color) {
	if kind == PrimaryButton || (selected && kind != DestructiveButton && kind != AccentButton) {
		if p.StageControls {
			return p.Stage.Selected, p.Stage.Selected.Over(p.Stage.Hover), p.Stage.Focus, s.Transparent, p.Stage.Text
		}
		rest = p.Surface.Inverse
		hover = p.Text.Default
		pressed = p.Surface.Inverse.Mix(p.Text.Muted, 0.30)
		return rest, hover, pressed, s.Transparent, p.Text.OnInverse
	}
	switch kind {
	case AccentButton:
		return p.Accent.Foreground, p.Accent.Hover, p.Accent.Pressed, s.Transparent, p.Accent.OnAccent
	case DestructiveButton:
		c := p.Status.Danger.Foreground
		return c, c.Mix(p.Text.Heading, 0.14), c.Mix(p.Surface.Background, 0.16), s.Transparent, p.Accent.OnAccent
	case SubtleButton:
		return p.Ghost.Background, p.Ghost.Hover, p.Ghost.Pressed, s.Transparent, p.Text.Default
	case OutlinedButton:
		return p.Ghost.Background, p.Ghost.Hover, p.Ghost.Pressed, p.Border.Default, p.Text.Default
	default:
		if p.StageControls {
			return p.Stage.Card, p.Stage.Hover, p.Stage.Selected, p.Stage.Outline, p.Stage.Text
		}
		return p.Element.Background, p.Element.Hover, p.Element.Pressed, p.Border.Default, p.Text.Default
	}
}

// FavoriteButtonOptions configures FavoriteButton.
type FavoriteButtonOptions struct {
	Label   string
	Active  func() bool
	Size    ButtonSize
	Round   bool
	OnClick func()
}

// FavoriteButton renders a high-clarity heart toggle with solid rose fill when
// saved, subtle spring heartbeat on activation, and instant click-to-unfavorite.
func FavoriteButton(st *theme.Store, opts FavoriteButtonOptions) ui.Element {
	size := opts.Size
	if size == 0 {
		size = MediumButton
	}
	c := ui.Current()
	pulse := ui.NewAnimated(1, motion.HeartPop)
	if opts.Active != nil {
		ui.Watch(opts.Active, func(on, prev bool) {
			if !on {
				pulse.Jump(1)
			}
			if on && !prev && !c.Preferences().ReduceMotion {
				pulse.Jump(1.22)
				pulse.Set(1)
			}
		})
	}

	el := ui.ButtonBase().
		Label(opts.Label).
		Tooltip(func() string {
			if opts.Active != nil && opts.Active() {
				return "取消收藏"
			}
			return "收藏到我的主播"
		}).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.BorderWidth(theme.Rim),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			s.Pressed(s.Scale(0.92)),
			ui.Animate(motion.Control),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			active := opts.Active != nil && opts.Active()

			h := m.Height
			if size == CompactButton {
				h = m.InlineHeight
			}
			rad := m.ButtonRadius(h)
			if opts.Round {
				rad = theme.Pill(h)
			}
			rose := p.Status.Danger
			rest := p.Ghost.Background
			hover := p.Icon.Muted.Alpha(0.10)
			pressed := p.Icon.Muted.Alpha(0.18)
			border := s.Transparent
			hoverBorder := p.Border.Default
			ink := p.Icon.Muted
			hoverInk := p.Text.Heading
			if active {
				rest = rose.Background
				hover = rose.Background.Mix(rose.Foreground, 0.14)
				pressed = rose.Background.Mix(rose.Foreground, 0.24)
				border = rose.Border
				hoverBorder = rose.Foreground.Alpha(0.75)
				ink = rose.Foreground
				hoverInk = rose.Foreground.Mix(p.Text.Heading, 0.12)
			}
			attr := s.Of(
				s.Width(h),
				s.Height(h),
				s.Radius(rad),
				s.Background(rest),
				s.BorderColor(border),
				s.TextColor(ink),
				s.Hover(s.Background(hover), s.BorderColor(hoverBorder), s.TextColor(hoverInk)),
				s.Pressed(s.Background(pressed), s.Scale(0.92)),
				s.FocusVisible(s.BorderColor(p.Border.Focused)),
			)
			if slop := (m.Height - h) / 2; slop > 0 {
				attr = s.Of(attr, s.HitSlop(slop))
			}
			return attr
		}))

	if opts.OnClick != nil {
		el.OnClick(opts.OnClick)
	}

	return el.Children(func() {
		ui.Icon(func() *ui.SVG {
			if opts.Active != nil && opts.Active() {
				return icons.HeartFilled.SVG()
			}
			return icons.Heart.SVG()
		}).Style(
			ui.LivePose(ui.AnimatedPose{Scale: pulse}),
			s.Dynamic(func() s.Attr {
				m := st.Controls.Get()
				sz := m.Icon
				if size == CompactButton {
					sz = m.InlineIcon + 1
				}
				return s.Of(s.Width(sz), s.Height(sz))
			}),
		)
	})
}
