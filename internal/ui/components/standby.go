package components

import (
	"unicode/utf8"

	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

// StandbyCard renders a sculpted obsidian broadcast card with a crisp 1px top
// specular highlight and lightweight shadow so 2D kinetic card throws stay
// locked at 120fps.
func StandbyCard(st *theme.Store, accentGlow func() bool, body func()) ui.Element {
	card := ui.Column().Style(
		s.Width(s.Fill),
		s.Overflow(s.Clip),
		s.BorderWidth(theme.Rim),
		s.Padding(theme.Space20),
		s.Gap(theme.Space12),
		ui.Animate(motion.ThemeSurface),
		s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			// Share the director dock's radius, panel tone and hairline so the
			// standby card and the dock read as one material family.
			rad := m.PanelRadius
			glow := accentGlow != nil && accentGlow()

			topCol := p.Stage.Panel.Mix(p.Stage.Text, 0.03)
			botCol := p.Stage.Panel
			if !p.Dark {
				topCol = p.Stage.Highlight
				botCol = p.Stage.Panel
			}
			if glow {
				topCol = topCol.Mix(p.Accent.Muted, 0.16)
			}
			rim := p.Stage.Outline
			if glow {
				rim = p.Accent.Foreground.Alpha(0.26)
			}

			shadow := s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.22)})
			if !p.Dark {
				shadow = s.Shadow(
					s.BoxShadow{Y: 10, Blur: 28, Color: s.RGBA(24, 24, 22, 0.08)},
					s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(24, 24, 22, 0.04)},
				)
			}
			return s.Of(
				s.Radius(rad),
				ui.GradientFill(ui.LinearGradient{
					From:  topCol,
					To:    botCol,
					Angle: 168,
				}),
				s.BorderColor(rim),
				shadow,
				s.TextColor(p.Stage.Text),
			)
		}),
	)

	return card.Children(func() {
		// Subtle top specular bevel + soft ambient studio key-light.
		sheen := ui.Box().PassThrough(true).Style(
			s.Position(s.Absolute),
			s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.Empty() {
				return
			}
			pal := st.Palette.Peek()
			glow := accentGlow != nil && ui.Untrack(accentGlow)
			tint := pal.Stage.Text.Alpha(0.03)
			if glow {
				tint = pal.Accent.Foreground.Alpha(0.11)
			}
			washH := min(r.H, 220)
			p.FillRadialGradient(ui.Rect{X: r.X - r.W*0.06, Y: r.Y - washH*0.54, W: r.W * 1.12, H: washH * 1.35}, ui.RadialGradient{
				Oklab: true,
				Stops: []ui.GradientStop{
					{Color: tint, At: 0},
					{Color: s.Transparent, At: 0.72},
					{Color: s.Transparent, At: 1},
				},
			}, 0)

			specCol := pal.Stage.Text.Alpha(0.10)
			if !pal.Dark {
				specCol = pal.Stage.Highlight.Alpha(0.92)
			}
			if glow {
				specCol = pal.Accent.Foreground.Alpha(0.42)
			}
			p.FillGradient(ui.Rect{X: r.X + 24, Y: r.Y, W: max(0, r.W-48), H: 1}, ui.LinearGradient{
				Angle: 90,
				Stops: []ui.GradientStop{
					{Color: s.Transparent, At: 0},
					{Color: specCol, At: 0.5},
					{Color: s.Transparent, At: 1},
				},
			}, 0)
		})
		ui.Effect(func() {
			st.Palette.Get()
			if accentGlow != nil {
				accentGlow()
			}
			sheen.Repaint()
		})

		body()
	})
}

// StandbyTile renders a recessed well inside a StandbyCard for a match row or
// matchday column. Live rows receive a luminous directional accent wash and bar.
func StandbyTile(st *theme.Store, live bool, onClick func(), body func()) ui.Element {
	var el ui.Element
	if onClick != nil {
		el = ui.ButtonBase().OnClick(onClick).Style(
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.988)),
		)
	} else {
		el = ui.Box()
	}
	return el.Style(
		s.Width(s.Fill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Overflow(s.Clip),
		s.BorderWidth(theme.Rim),
		ui.Animate(motion.Control),
		s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			rad := max(theme.Space08, st.Controls.Get().PanelRadius-theme.Space06)
			if live {
				attr := s.Of(
					s.Radius(rad),
					ui.GradientFill(ui.LinearGradient{
						Angle: 95,
						Stops: []ui.GradientStop{
							{Color: p.Accent.Foreground.Alpha(0.15), At: 0},
							{Color: p.Accent.Muted.Alpha(0.38), At: 0.45},
							{Color: p.Stage.Card, At: 1},
						},
					}),
					s.BorderColor(p.Accent.Foreground.Alpha(0.34)),
				)
				if onClick != nil {
					attr = s.Of(attr, s.Hover(s.BorderColor(p.Accent.Foreground.Alpha(0.54))))
				}
				return attr
			}
			attr := s.Of(
				s.Radius(rad),
				s.Background(p.Stage.Card),
				s.BorderColor(p.Stage.Divider),
			)
			if onClick != nil {
				attr = s.Of(attr, s.Hover(s.Background(p.Stage.Hover), s.BorderColor(p.Stage.Outline)))
			}
			return attr
		}),
	).Children(func() {
		if live {
			ui.Box().PassThrough(true).Style(
				s.Position(s.Absolute),
				s.Left(0), s.Top(theme.Space08), s.Bottom(theme.Space08),
				s.Width(3), s.Radius(1.5),
				s.Dynamic(func() s.Attr {
					col := st.Palette.Get().Accent.Foreground
					return s.Of(s.Background(col), s.Shadow(s.BoxShadow{Blur: 6, Color: col.Alpha(0.55)}))
				}),
			)
		}
		body()
	})
}

// TeamCrestBadge renders the official KPL team logo via netimage (with disk
// cache and smooth fade-in), falling back cleanly to a color-keyed monogram
// only when the crest URL is empty or unreachable.
func TeamCrestBadge(st *theme.Store, abbr, displayName, iconURL string, hueIdx int, base float32) {
	side := func() float32 {
		return base * st.Controls.Get().AvatarSize / theme.DefaultControls.AvatarSize
	}
	monogramText := compactCrestText(abbr)

	ui.Box().PassThrough(true).Style(
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			d := side()
			return s.Of(s.Width(d), s.Height(d))
		}),
	).Children(func() {
		fallback := func() {
			if base <= 22 {
				// Compact fallback: quiet colored emblem dot so text isn't duplicated.
				ui.Box().PassThrough(true).Style(
					s.Width(8), s.Height(8), s.Radius(4),
					s.Dynamic(func() s.Attr {
						return s.Background(st.Palette.Get().FamilyOf(hueIdx).Foreground.Alpha(0.75))
					}),
				)
				return
			}
			ui.Box().PassThrough(true).Style(
				s.Width(s.Fill), s.Height(s.Fill),
				s.Align(s.Center), s.Justify(s.Center),
				s.BorderWidth(theme.Rim),
				s.Dynamic(func() s.Attr {
					p := st.Palette.Get()
					fam := p.FamilyOf(hueIdx)
					d := side()
					return s.Of(
						s.Radius(d*0.32),
						s.Background(fam.Surface.Mix(p.Stage.Panel, 0.35)),
						s.BorderColor(fam.Foreground.Alpha(0.36)),
					)
				}),
			).Children(func() {
				ui.Text(monogramText).PassThrough(true).Style(
					s.SingleLine(true),
					s.FontWeight(s.Bold),
					s.Dynamic(func() s.Attr {
						d := side()
						n := utf8.RuneCountInString(monogramText)
						scale := float32(0.36)
						if n >= 3 {
							scale = 0.28
						}
						return s.Of(
							s.FontSize(max(8.5, d*scale)),
							s.TextColor(st.Palette.Get().FamilyOf(hueIdx).Foreground),
						)
					}),
				)
			})
		}

		if iconURL == "" {
			fallback()
			return
		}
		crest := netimage.Load(iconURL, netimage.Options{MaxSide: int(base * 4)})
		ui.Show(func() bool { return crest.Get() != nil }, func() {
			ui.Image(crest.Get).Fit(ui.Contain).PassThrough(true).Label(displayName).Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				ui.Animate(motion.Fade),
				s.Enter(s.Opacity(0)),
			)
		}, fallback)
	})
}

func compactCrestText(abbr string) string {
	runes := []rune(abbr)
	if len(runes) == 0 {
		return "?"
	}
	if len(runes) <= 3 {
		return abbr
	}
	return string(runes[:2])
}

// StandbyChip renders a borderless text action inside a standby card. It has
// no capsule at rest: the label brightens on hover, and the accent variant
// stays at full strength.
func StandbyChip(st *theme.Store, label, tooltip string, accent func() bool, onClick func(), body func()) ui.Element {
	el := ui.ButtonBase().
		Label(label).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(theme.Space06),
			s.Padding(0, theme.Space04),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Scale(0.98)),
			s.Disabled(s.Cursor(s.CursorDefault)),
			s.NoShrink(true),
			ui.Animate(motion.Control),
			s.Dynamic(func() s.Attr {
				p := st.Palette.Get()
				m := st.Controls.Get()
				sz := st.Settings.Get().UIFontSize
				rest := float32(0.7)
				if !p.Dark || (accent != nil && accent()) {
					rest = 1
				}
				return s.Of(
					s.Height(m.InlineHeight),
					s.Radius(m.InnerRadius),
					s.TextColor(p.Stage.Text),
					s.FontSize(theme.TextCaption.Size(sz)),
					s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
					s.Opacity(rest),
					s.Hover(s.Opacity(1)),
				)
			}),
		)
	if tooltip != "" {
		el.Tooltip(tooltip)
	}
	if onClick != nil {
		el.OnClick(onClick)
	}
	return el.Children(body)
}

// DeckDots renders an ultra-minimal borderless dot indicator beneath the standby
// card. At rest only the quiet dots appear; moving the pointer into the bottom
// indicator zone smoothly reveals prev/next arrow buttons on either side.
func DeckDots(
	st *theme.Store,
	labels []string,
	active func() int,
	onHover func(bool),
	onSelect func(int),
	onStep func(int),
) ui.Element {
	hovered := ui.NewSignal(false)
	n := len(labels)

	return ui.Row().
		Role(ui.RoleToolbar).
		Label("待机切换").
		OnHover(func(in bool) {
			hovered.Set(in)
			if onHover != nil {
				onHover(in)
			}
		}).
		Style(
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(theme.Space06),
			s.Padding(theme.Space06, theme.Space16),
			s.Height(34),
			s.NoShrink(true),
		).
		Children(func() {
			// Left arrow slot: appears smoothly only when pointer enters the bottom dot zone.
			ui.Box().Style(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Show(hovered.Get, func() {
					ui.Box().Style(
						ui.Animate(motion.DeckArrowReveal),
						s.Enter(s.Opacity(0), s.X(6), s.Scale(0.85)),
						s.Exit(s.Opacity(0), s.X(6), s.Scale(0.85)),
					).Children(func() {
						IconButton(st, IconButtonOptions{
							Label:   "上一张卡片",
							Tooltip: "上一张 · ←",
							Icon:    icons.ChevronLeft,
							Size:    CompactButton,
							Round:   true,
							OnClick: func() { onStep(-1) },
						})
					})
				})
			})

			// Minimal floating pagination dots — no box, no text, no lock icon.
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space06), s.Padding(0, theme.Space04)).Children(func() {
				for idx := range n {
					i := idx
					name := labels[i]
					isAct := func() bool { return active() == i }

					ui.ButtonBase().
						Label("切换至 "+name).
						Tooltip(name).
						OnClick(func() { onSelect(i) }).
						Style(
							s.Height(28),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Padding(0, theme.Space06),
							s.Background(s.Transparent),
							s.BorderWidth(0),
							s.Cursor(s.CursorPointer),
							s.Pressed(s.Scale(0.90)),
						).
						Children(func() {
							ui.Box().PassThrough(true).Style(
								s.Height(5),
								s.Radius(2.5),
								ui.Animate(motion.DeckIndicator),
								s.Dynamic(func() s.Attr {
									p := st.Palette.Get()
									if isAct() {
										return s.Of(s.Width(22), s.Background(p.Stage.Text.Alpha(0.90)))
									}
									return s.Of(
										s.Width(6),
										s.Background(p.Stage.Text.Alpha(0.42)),
										s.Hover(s.Background(p.Stage.Text.Alpha(0.72))),
									)
								}),
							)
						})
				}
			})

			// Right arrow slot: appears smoothly only when pointer enters the bottom dot zone.
			ui.Box().Style(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Show(hovered.Get, func() {
					ui.Box().Style(
						ui.Animate(motion.DeckArrowReveal),
						s.Enter(s.Opacity(0), s.X(-6), s.Scale(0.85)),
						s.Exit(s.Opacity(0), s.X(-6), s.Scale(0.85)),
					).Children(func() {
						IconButton(st, IconButtonOptions{
							Label:   "下一张卡片",
							Tooltip: "下一张 · →",
							Icon:    icons.ChevronRight,
							Size:    CompactButton,
							Round:   true,
							OnClick: func() { onStep(1) },
						})
					})
				})
			})
		})
}
