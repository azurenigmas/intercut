// Package components provides Intercut's reusable UI primitives built on
// MyGo v1 headless bases, semantic theme tokens, and calibrated spring motion.
package components

import (
	"math"

	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ElevatedCard renders a crisp flat raised panel with a 1px hairline border
// and smooth Oklab theme transitions.
func ElevatedCard(st *theme.Store, fn func()) ui.Element {
	return ui.Column().
		Style(
			s.BorderWidth(theme.Rim),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			attr := s.Of(
				s.Padding(m.Space(theme.Space16)),
				s.Gap(m.Space(theme.Space12)),
				s.Radius(m.PanelRadius),
				s.Background(p.Surface.Elevated),
				s.BorderColor(p.Border.Default),
			)
			if !p.Dark {
				attr = s.Of(attr, s.Shadow(s.BoxShadow{Y: 1, Blur: 5, Color: s.RGBA(24, 24, 22, 0.045)}))
			}
			return attr
		})).
		Children(fn)
}

// InsetWell renders a softly recessed container for grouped controls or
// nested metrics.
func InsetWell(st *theme.Store, fn func()) ui.Element {
	return ui.Column().
		Style(
			s.BorderWidth(theme.Rim),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			return s.Of(
				s.Padding(m.Space(theme.Space12), m.Space(theme.Space16)),
				s.Gap(m.Space(theme.Space08)),
				s.Radius(m.Concentric(m.PanelRadius, m.Space(theme.Space06))),
				s.Background(p.Surface.Inset),
				s.BorderColor(p.Border.Subtle),
			)
		})).
		Children(fn)
}

// HairlineH draws a full-width 1px horizontal divider.
func HairlineH(st *theme.Store) ui.Element {
	return ui.Box().
		BaseStyle(
			s.Width(s.Fill),
			s.Height(theme.Rim),
			s.NoShrink(true),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			return s.Background(st.Palette.Get().Border.Subtle)
		}))
}

// HairlineV draws a 1px vertical divider of the given height.
func HairlineV(st *theme.Store, height float32) ui.Element {
	return ui.Box().
		BaseStyle(
			s.Width(theme.Rim),
			s.Height(height),
			s.NoShrink(true),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			return s.Background(st.Palette.Get().Border.Default)
		}))
}

// SectionHeader renders a restrained secondary group label that stays visually
// subordinate to page and panel titles.
func SectionHeader(st *theme.Store, title, meta string) ui.Element {
	return ui.Row().
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Dynamic(func() s.Attr {
				m := st.Controls.Get()
				return s.Of(s.Gap(m.Space(theme.Space08)), s.Padding(m.Space(theme.Space06), 0, m.Space(theme.Space02), 0))
			}),
		).
		Children(func() {
			Label(st, title, theme.TextSmall, true).Style(s.FontWeight(s.Medium), s.LetterSpacing(0.4))
			if meta != "" {
				ui.Text(meta).Style(
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					ui.Animate(motion.ThemeSurface),
					s.Dynamic(func() s.Attr {
						sz := st.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextCaption.Size(sz)),
							s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
							s.TextColor(st.Palette.Get().Text.Muted),
						)
					}),
				)
			}
		})
}

func Label[T ui.StringValue](st *theme.Store, text T, size theme.TextSize, muted bool) ui.Element {
	return ui.Text(text).Style(s.SingleLine(true), ui.Animate(motion.ThemeSurface), s.Dynamic(func() s.Attr {
		p := st.Palette.Get()
		col := p.Text.Default
		if muted {
			col = p.Text.Muted
		}
		sz := st.Settings.Get().UIFontSize
		return s.Of(s.FontSize(size.Size(sz)), s.FixedLineHeight(size.LineHeight(sz)), s.TextColor(col))
	}))
}

func Field(st *theme.Store, value *ui.Signal[string], label string, submit func()) ui.Element {
	field := ui.TextInputBase(value).Placeholder(label)
	if submit != nil {
		field.OnSubmit(submit)
	}
	el := field.Label(label).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.BorderWidth(theme.Rim), ui.Animate(motion.Control), s.Dynamic(func() s.Attr {
		p, m := st.Palette.Get(), st.Controls.Get()
		return s.Of(s.Background(p.Surface.Inset), s.TextColor(p.Text.Default), s.Padding(0, m.Space(theme.Space10)), s.FontSize(theme.TextSmall.Size(st.Settings.Get().UIFontSize)), s.FixedLineHeight(theme.TextSmall.LineHeight(st.Settings.Get().UIFontSize)), s.Height(m.Height), s.BorderColor(p.Border.Default), s.Radius(m.ButtonRadius(m.Height)), s.FocusVisible(s.BorderColor(p.Border.Focused)))
	}))

	return el
}

// SearchField renders a compact search input with a leading magnifying-glass icon.
func SearchField(st *theme.Store, value *ui.Signal[string], label string) ui.Element {
	var input ui.Element
	box := ui.Row().
		Style(
			s.Grow(1), s.Basis(0), s.MinWidth(0),
			s.Align(s.Center),
			s.BorderWidth(theme.Rim), ui.Animate(motion.Control),
			s.Dynamic(func() s.Attr {
				p, m := st.Palette.Get(), st.Controls.Get()
				return s.Of(
					s.Height(m.Height),
					s.Gap(m.Space(theme.Space08)),
					s.Padding(0, m.Space(theme.Space10)),
					s.Radius(m.ButtonRadius(m.Height)),
					s.Background(p.Surface.Inset),
					s.BorderColor(p.Border.Subtle),
					s.FocusWithin(s.BorderColor(p.Border.Focused)),
				)
			}),
		).
		Children(func() {
			ui.Icon(icons.Search.SVG()).PassThrough(true).Style(s.NoShrink(true), s.Dynamic(func() s.Attr {
				sz := st.Controls.Get().InlineIcon
				return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.Palette.Get().Icon.Muted))
			}))
			input = ui.TextInputBase(value).Placeholder(label).Label(label).Style(
				s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill),
				s.Overflow(s.Clip), s.Padding(0), s.BorderWidth(0), s.Background(s.Transparent),
				s.Dynamic(func() s.Attr {
					p := st.Palette.Get()
					return s.Of(s.TextColor(p.Text.Default), s.FontSize(theme.TextSmall.Size(st.Settings.Get().UIFontSize)))
				}),
			)
		})
	box.OnClick(func() { input.Focus() })
	return box
}

func GroupTarget(st *theme.Store, over func() bool, body func()) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.BorderWidth(theme.Rim), ui.Animate(motion.GroupTarget), s.Enter(s.Opacity(0), s.X(-16)), s.Exit(s.Opacity(0), s.X(16)), s.Dynamic(func() s.Attr {
		p := st.Palette.Get()
		m := st.Controls.Get()
		bg, edge := p.Surface.Inset, p.Border.Subtle
		if over() {
			bg, edge = p.Accent.Muted, p.Accent.Foreground
		}
		return s.Of(s.Background(bg), s.BorderColor(edge), s.Gap(m.Space(theme.Space08)), s.Padding(m.Space(theme.Space12), m.Space(theme.Space16)), s.Radius(m.PanelRadius))
	})).Children(body)
}

// ListRow uses the same selection treatment as GroupTarget, without a
// permanent card around every room.
func ListRow(st *theme.Store, selected func() bool, body func()) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.BorderWidth(theme.Rim), ui.Animate(motion.Control), s.Dynamic(func() s.Attr {
		p := st.Palette.Get()
		m := st.Controls.Get()
		bg := s.Transparent
		border := s.Transparent
		sel := selected != nil && selected()
		if sel {
			bg = p.Accent.Muted
			border = p.Accent.Foreground.Alpha(0.28)
			if p.StageControls {
				bg = p.Stage.Selected
				border = p.Stage.Focus
			}
		}
		hover := p.Ghost.Hover
		if sel {
			hover = bg.Mix(p.Accent.Foreground, .10)
		}
		return s.Of(s.Gap(m.Space(theme.Space06)), s.Padding(m.Space(theme.Space06), m.Space(theme.Space10)), s.Radius(m.Radius), s.Background(bg), s.BorderColor(border), s.Hover(s.Background(hover)))
	})).Children(body)
}

// BadgeButton renders a quiet interactive pill badge (used for subtle metadata triggers).
func BadgeButton[T ui.StringValue](st *theme.Store, label string, text T, tone BadgeTone, onClick func()) ui.Element {
	el := ui.ButtonBase().
		Label(label).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.BorderWidth(theme.Rim),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.96)),
			s.NoShrink(true),
			ui.Animate(motion.Control),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			sz := st.Settings.Get().UIFontSize
			bg, border, fg := badgeColors(p, tone)
			return s.Of(
				s.Height(m.BadgeHeight+2),
				s.Padding(0, m.Space(theme.Space10)),
				s.Radius(theme.Pill(m.BadgeHeight+2)),
				s.Background(bg),
				s.BorderColor(border),
				s.TextColor(fg),
				s.FontSize(theme.TextCaption.Size(sz)),
				s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
				s.FontWeight(s.Medium),
				s.Hover(s.BorderColor(fg.Alpha(0.65))),
			)
		}))
	if onClick != nil {
		el.OnClick(onClick)
	}
	return el.Children(func() {
		ui.Text(text).Style(s.SingleLine(true), s.FontFeatures("tnum"))
	})
}

// VersionCapsule renders the About page's interactive version entry pill with
// reactive update status indication and a subtle trailing chevron.
func VersionCapsule(st *theme.Store, label, tooltip string, text func() string, tone func() BadgeTone, showDot func() bool, onClick func()) ui.Element {
	el := ui.ButtonBase().
		Label(label).
		Tooltip(tooltip).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.BorderWidth(theme.Rim),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.96)),
			s.NoShrink(true),
			ui.Animate(motion.Control),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			sz := st.Settings.Get().UIFontSize
			t := BadgeAccent
			if tone != nil {
				t = tone()
			}
			bg, border, fg := badgeColors(p, t)
			return s.Of(
				s.Height(m.BadgeHeight+4),
				s.Gap(m.Space(theme.Space06)),
				s.Padding(0, m.Space(theme.Space08), 0, m.Space(theme.Space10)),
				s.Radius(theme.Pill(m.BadgeHeight+4)),
				s.Background(bg),
				s.BorderColor(border),
				s.TextColor(fg),
				s.FontSize(theme.TextCaption.Size(sz)),
				s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
				s.FontWeight(s.Medium),
				s.Hover(s.BorderColor(fg.Alpha(0.72)), s.Scale(1.02)),
				s.FocusVisible(s.BorderColor(p.Border.Focused)),
			)
		}))
	if onClick != nil {
		el.OnClick(onClick)
	}
	return el.Children(func() {
		if showDot != nil {
			ui.Show(showDot, func() {
				PulseDot(st, showDot, func() s.Color {
					t := BadgeAccent
					if tone != nil {
						t = tone()
					}
					_, _, fg := badgeColors(st.Palette.Get(), t)
					return fg
				}, 0.45, false)
			})
		}
		ui.Text(text).Style(s.SingleLine(true), s.FontFeatures("tnum")).ContentTransition(motion.TextMorph)
		ui.Icon(icons.ChevronRight.SVG()).PassThrough(true).Style(
			s.Opacity(0.72), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				sz := max(11, st.Controls.Get().InlineIcon-1)
				return s.Of(s.Width(sz), s.Height(sz))
			}),
		)
	})
}

// FeatureTile renders a studio capability card used in the About page bento grid.
func FeatureTile(st *theme.Store, icon icons.Name, title, note string) ui.Element {
	return ui.Column().Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0),
		s.BorderWidth(theme.Rim),
		ui.Animate(motion.Control),
		s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			return s.Of(
				s.Padding(m.Space(theme.Space16)), s.Gap(m.Space(theme.Space10)),
				s.Radius(m.PanelRadius),
				s.Background(p.Surface.Inset),
				s.BorderColor(p.Border.Subtle),
				s.Hover(s.BorderColor(p.Border.Default)),
			)
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
			ui.Box().Style(
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				ui.Animate(motion.ThemeSurface),
				s.Dynamic(func() s.Attr {
					p := st.Palette.Get()
					m := st.Controls.Get()
					d := m.InlineHeight + theme.Space04
					return s.Of(
						s.Width(d), s.Height(d), s.Radius(m.Radius),
						s.Background(p.Accent.Hint),
						s.BorderWidth(theme.Rim), s.BorderColor(p.Accent.Foreground.Alpha(0.24)),
					)
				}),
			).Children(func() {
				ui.Icon(icon.SVG()).Style(s.Dynamic(func() s.Attr {
					sz := st.Controls.Get().RowIcon
					return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.Palette.Get().Accent.Foreground))
				}))
			})
			Label(st, title, theme.TextLabel, false).Style(s.FontWeight(s.Semibold), s.MinWidth(0))
		})
		ui.Text(note).Style(
			s.Width(s.Fill),
			ui.Animate(motion.ThemeSurface),
			s.Dynamic(func() s.Attr {
				sz := st.Settings.Get().UIFontSize
				return s.Of(
					s.FontSize(theme.TextSmall.Size(sz)),
					s.FixedLineHeight(theme.TextSmall.LineHeight(sz)+3),
					s.TextColor(st.Palette.Get().Text.Muted),
				)
			}),
		)
	})
}

// EmptyStateOptions configures EmptyState.
type EmptyStateOptions struct {
	Icon        icons.Name
	Title       func() string
	Loading     func() bool
	ActionLabel func() string
	OnAction    func()
}

// EmptyState renders a whisper-light, centered studio empty state without heavy
// bordered circles or SaaS template phrasing.
func EmptyState(st *theme.Store, opts EmptyStateOptions) ui.Element {
	return ui.Column().
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				m := st.Controls.Get()
				return s.Of(s.Gap(m.Space(theme.Space12)), s.Padding(m.Space(theme.Space32), m.Space(theme.Space16)))
			}),
			ui.Animate(motion.Fade),
			s.Enter(s.Opacity(0)),
		).
		Children(func() {
			isLoading := func() bool { return opts.Loading != nil && opts.Loading() }
			ui.Show(isLoading, func() {
				loading.Ring(loading.Options{Size: 18, Color: st.Palette.Peek().Accent.Foreground}).Label("检测中")
			}, func() {
				if opts.Icon != "" {
					ui.Icon(opts.Icon.SVG()).Style(s.Opacity(0.38), s.Dynamic(func() s.Attr {
						sz := st.Controls.Get().AvatarSize - theme.Space04
						return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.Palette.Get().Text.Muted))
					}))
				}
			})
			if opts.Title != nil {
				ui.Text(opts.Title).Style(
					s.SingleLine(true),
					s.FontWeight(s.Medium),
					s.Dynamic(func() s.Attr {
						sz := st.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextSmall.Size(sz)),
							s.FixedLineHeight(theme.TextSmall.LineHeight(sz)),
							s.TextColor(st.Palette.Get().Text.Muted),
						)
					}),
				).ContentTransition(motion.TextMorph)
			}
			if opts.ActionLabel != nil && opts.OnAction != nil {
				ui.Show(func() bool { return opts.ActionLabel() != "" }, func() {
					Button(st, ButtonOptions{
						Label:   ui.Untrack(opts.ActionLabel),
						Text:    opts.ActionLabel,
						Kind:    FilledButton,
						Size:    CompactButton,
						Round:   true,
						OnClick: opts.OnAction,
					}).Label(opts.ActionLabel)
				})
			}
		})
}

// StudioCard renders a broadcast-fader card for an active broadcaster in the
// director dock, with a soft directional color wash when that caster is On-Air.
func StudioCard(st *theme.Store, active func() bool, accent func() s.Color, body func()) ui.Element {
	return ui.Column().Style(
		s.Width(s.Fill),
		s.BorderWidth(theme.Rim),
		s.Overflow(s.Clip),
		ui.Animate(motion.Control),
		s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			rad := m.Radius + 2*m.Scale/2
			on := active != nil && active()
			if on && accent != nil {
				col := accent()
				return s.Of(
					s.Gap(m.Space(theme.Space06)),
					s.Padding(m.Space(theme.Space08), m.Space(theme.Space10)),
					s.Radius(rad),
					ui.GradientFill(ui.LinearGradient{
						From:  col.Alpha(0.16),
						To:    p.Stage.Card,
						Angle: 90,
					}),
					s.BorderColor(col.Alpha(0.34)),
					s.Hover(s.BorderColor(col.Alpha(0.50))),
				)
			}
			return s.Of(
				s.Gap(m.Space(theme.Space06)),
				s.Padding(m.Space(theme.Space08), m.Space(theme.Space10)),
				s.Radius(rad),
				s.Background(p.Stage.Card),
				s.BorderColor(p.Stage.Divider),
				s.Hover(s.Background(p.Stage.Hover), s.BorderColor(p.Stage.Outline)),
			)
		}),
	).Children(body)
}

// ActionRowOptions configures ActionRow.
type ActionRowOptions struct {
	Label    string
	Disabled func() bool
	OnClick  func()
	OnHover  func(bool)
}

// ActionRow renders a refined, spacious interactive row where clicking the
// entire row performs the primary action directly without admin checkboxes.
func ActionRow(st *theme.Store, opts ActionRowOptions, body func()) ui.Element {
	el := ui.ButtonBase().
		Label(opts.Label).
		Style(
			s.Width(s.Fill),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.BorderWidth(theme.Rim),
			s.BorderColor(s.Transparent),
			s.Background(s.Transparent),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.985)),
			s.Disabled(s.Cursor(s.CursorDefault)),
			ui.Animate(motion.Control),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			dis := opts.Disabled != nil && opts.Disabled()
			attr := s.Of(s.Gap(m.Space(theme.Space10)), s.Padding(m.Space(theme.Space08), m.Space(theme.Space10)), s.Radius(m.ButtonRadius(m.RowHeight)))
			if dis {
				op := float32(1)
				if p.Dark {
					op = 0.5
				}
				return s.Of(attr, s.Opacity(op), s.Hover(s.Background(s.Transparent)), s.Pressed(s.Scale(1)))
			}
			return s.Of(
				attr,
				s.Opacity(1),
				s.Hover(s.Background(p.Stage.Hover)),
				s.Pressed(s.Background(p.Stage.Selected), s.Scale(0.985)),
				s.FocusVisible(s.BorderColor(p.Border.Focused)),
			)
		}))
	if opts.Disabled != nil {
		el.Disabled(opts.Disabled).DimDisabled(false)
	}
	if opts.OnHover != nil {
		el.OnHover(opts.OnHover)
	}
	if opts.OnClick != nil {
		el.OnClick(opts.OnClick)
	}
	return el.Children(body)
}

// DockAmbientGlow paints an ultra-subtle top-edge studio illumination sheen
// inside the Liquid Glass director dock so the panel has quiet optical depth.
func DockAmbientGlow(st *theme.Store) ui.Element {
	return ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute),
		s.Top(0), s.Left(0), s.Right(0),
		s.Height(96),
		s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			return ui.GradientFill(ui.LinearGradient{
				From:  p.Accent.Foreground.Alpha(0.045),
				To:    s.Transparent,
				Angle: 180,
			})
		}),
	)
}

// PulseDot renders a zero-leak breathing indicator dot. When active is true,
// it smoothly pulses opacity at AnimationFrameRate(30); when inactive, it
// renders a quiet static dot with zero frame wakeups.
func PulseDot(st *theme.Store, active func() bool, color func() s.Color, inactiveAlpha float32, glow bool) ui.Element {
	dot := ui.Box().PassThrough(true).Style(
		s.Width(6), s.Height(6), s.Radius(3), s.NoShrink(true),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.Empty() {
			return
		}
		col := st.Palette.Peek().Status.Success.Foreground
		if color != nil {
			col = ui.Untrack(color)
		}
		on := active != nil && ui.Untrack(active)
		if !on || p.Preferences().ReduceMotion {
			alpha := inactiveAlpha
			if on {
				alpha = 1
			}
			p.Fill(r, col.Alpha(alpha), r.W/2)
			return
		}
		const periodMS = 1800
		phase := float64(p.Now().UnixMilli()%periodMS) / float64(periodMS)
		breath := float32(0.5 + 0.5*math.Cos(2*math.Pi*phase))
		alpha := float32(0.55) + 0.45*breath
		if glow {
			halo := ui.Rect{X: r.X - 2, Y: r.Y - 2, W: r.W + 4, H: r.H + 4}
			p.Fill(halo, col.Alpha(0.22*alpha), halo.W/2)
		}
		p.Fill(r, col.Alpha(alpha), r.W/2)
		p.AnimationFrameRate(30)
	})
	ui.Effect(func() {
		st.Palette.Get()
		if active != nil {
			active()
		}
		if color != nil {
			color()
		}
		dot.Repaint()
	})
	return dot
}

// LiveDot renders a crisp breathing indicator dot in a semantic or caster color.
func LiveDot(st *theme.Store, active func() bool, color func() s.Color) ui.Element {
	return PulseDot(st, active, color, 0.45, true)
}

// StaticDot renders the same indicator dot without animation. Ordinary list
// rows use it instead of a breathing dot so long lists do not wake frames.
func StaticDot(st *theme.Store, color func() s.Color) ui.Element {
	return PulseDot(st, nil, color, 1, false)
}

// OnAirBar renders a subtle glowing vertical indicator pill on the leading edge
// of the currently speaking broadcaster card.
func OnAirBar(st *theme.Store, active func() bool, color func() s.Color) ui.Element {
	return ui.Box().PassThrough(true).Style(
		s.Width(3), s.Height(18), s.Radius(1.5), s.NoShrink(true),
		ui.Animate(motion.Control),
		s.Dynamic(func() s.Attr {
			col := color()
			if active != nil && active() {
				return s.Of(s.Background(col), s.Opacity(1), s.Shadow(s.BoxShadow{Blur: 8, Color: col.Alpha(0.55)}))
			}
			return s.Of(s.Background(col), s.Opacity(0.16))
		}),
	)
}
