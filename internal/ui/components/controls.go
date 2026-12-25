package components

import (
	"strings"
	"sync/atomic"

	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BadgeTone selects the semantic surface of a Badge.
type BadgeTone uint8

const (
	BadgeNeutral BadgeTone = iota
	BadgeAccent
	BadgeSuccess
	BadgeWarning
	BadgeDanger
)

// Badge draws a typographic status tag whose tone may be static.
func Badge[T ui.StringValue](st *theme.Store, text T, tone BadgeTone) ui.Element {
	return DynamicBadge(st, text, func() BadgeTone { return tone })
}

// DynamicBadge draws a typographic status tag: tone-colored caption text with
// no capsule, so tags such as 官方 or 比赛二路 sit inline with the names they
// qualify.
func DynamicBadge[T ui.StringValue](st *theme.Store, text T, tone func() BadgeTone) ui.Element {
	return ui.Row().
		Style(
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			sz := st.Settings.Get().UIFontSize
			_, _, fg := badgeColors(p, tone())
			return s.Of(
				s.Height(m.BadgeHeight),
				s.TextColor(fg),
				s.FontSize(theme.TextCaption.Size(sz)),
				s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
				s.FontWeight(s.Medium),
			)
		})).
		Children(func() {
			ui.Text(text).Style(s.SingleLine(true), s.FontFeatures("tnum")).
				ContentTransition(motion.TextMorph)
		})
}

func badgeColors(p theme.Palette, tone BadgeTone) (bg, border, fg s.Color) {
	switch tone {
	case BadgeAccent:
		alpha := float32(0.38)
		if !p.Dark {
			alpha = 0.45
		}
		return p.Accent.Muted, p.Accent.Foreground.Alpha(alpha), p.Accent.Foreground
	case BadgeSuccess:
		return p.Status.Success.Background, p.Status.Success.Border, p.Status.Success.Foreground
	case BadgeWarning:
		return p.Status.Warning.Background, p.Status.Warning.Border, p.Status.Warning.Foreground
	case BadgeDanger:
		return p.Status.Danger.Background, p.Status.Danger.Border, p.Status.Danger.Foreground
	default:
		border := p.Border.Subtle
		if !p.Dark {
			border = p.Border.Default
		}
		return p.Surface.Inset, border, p.Text.Muted
	}
}

// LivePill renders a status capsule with a NonMotion breathing indicator dot.
func LivePill[T ui.StringValue](st *theme.Store, label T, live func() bool) ui.Element {
	return ui.Row().
		Style(
			s.Align(s.Center),
			s.Gap(theme.Space06),
			s.Padding(0, theme.Space10),
			s.BorderWidth(theme.Rim),
			s.NoShrink(true),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			sz := st.Settings.Get().UIFontSize
			isLive := live != nil && live()
			bg := p.Surface.Inset
			border := p.Border.Subtle
			fg := p.Text.Muted
			if isLive {
				bg = p.Status.Success.Background
				border = p.Status.Success.Border
				fg = p.Status.Success.Foreground
			}
			return s.Of(
				s.Height(m.BadgeHeight+2),
				s.Radius((m.BadgeHeight+2)/2),
				s.Background(bg),
				s.BorderColor(border),
				s.TextColor(fg),
				s.FontSize(theme.TextCaption.Size(sz)),
				s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
				s.FontWeight(s.Medium),
			)
		})).
		Children(func() {
			PulseDot(st, live, func() s.Color {
				p := st.Palette.Get()
				if live != nil && live() {
					return p.Status.Success.Foreground
				}
				return p.Text.Muted
			}, 0.65, false)
			ui.Text(label).Style(s.SingleLine(true), s.FontFeatures("tnum")).ContentTransition(motion.TextMorph)
		})
}

// MetricChip renders a compact tabular readout with optional rolling digits.
func MetricChip[T ui.StringValue](st *theme.Store, icon icons.Name, caption string, value T, numeric bool) ui.Element {
	return ui.Row().
		Style(
			s.Align(s.Center),
			s.Gap(theme.Space08),
			s.Padding(theme.Space06, theme.Space10),
			s.BorderWidth(theme.Rim),
			s.NoShrink(true),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			return s.Of(
				s.Radius(m.Radius),
				s.Background(p.Surface.Inset),
				s.BorderColor(p.Border.Subtle),
			)
		})).
		Children(func() {
			if icon != "" {
				ui.Icon(icon.SVG()).Style(s.Dynamic(func() s.Attr {
					p := st.Palette.Get()
					sz := st.Controls.Get().InlineIcon
					return s.Of(s.Width(sz), s.Height(sz), s.TextColor(p.Icon.Muted))
				}))
			}
			ui.Column().Style(s.Gap(1)).Children(func() {
				ui.Text(caption).Style(
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						sz := st.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextCaption.Size(sz)),
							s.FixedLineHeight(theme.TextCaption.LineHeight(sz)-2),
							s.TextColor(st.Palette.Get().Text.Muted),
						)
					}),
				)
				val := ui.Text(value).Style(
					s.FontWeight(s.Semibold),
					s.FontFeatures("tnum"),
					s.SingleLine(true),
					s.Dynamic(func() s.Attr {
						sz := st.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextLabel.Size(sz)),
							s.FixedLineHeight(theme.TextLabel.LineHeight(sz)),
							s.TextColor(st.Palette.Get().Text.Heading),
						)
					}),
				)
				if numeric {
					val.ContentTransition(motion.RollingNumber)
				} else {
					val.ContentTransition(motion.TextMorph)
				}
			})
		})
}

// StepperOptions configures Stepper.
type StepperOptions struct {
	Value    func() string
	DecLabel string
	IncLabel string
	OnDec    func()
	OnInc    func()
}

// Stepper builds a symmetric minus / rolling-value / plus control using
// hairline vector icons and tabular rolling digits.
func Stepper(st *theme.Store, opts StepperOptions) ui.Element {
	return ui.Row().
		Style(s.Align(s.Center), s.Gap(theme.Space04), s.NoShrink(true)).
		Children(func() {
			IconButton(st, IconButtonOptions{
				Label:   opts.DecLabel,
				Tooltip: opts.DecLabel,
				Icon:    icons.Minus,
				Size:    CompactButton,
				OnClick: opts.OnDec,
			})
			ui.Text(opts.Value).Style(
				s.Font(theme.FigureFontFamily),
				s.FontFeatures("tnum"),
				s.MinWidth(32),
				s.TextAlign(s.Center),
				s.Dynamic(func() s.Attr {
					sz := st.Settings.Get().UIFontSize
					return s.Of(
						s.FontSize(theme.TextSmall.Size(sz)),
						s.FixedLineHeight(theme.TextSmall.LineHeight(sz)),
						s.TextColor(st.Palette.Get().Text.Heading),
					)
				}),
			).ContentTransition(motion.RollingNumber)
			IconButton(st, IconButtonOptions{
				Label:   opts.IncLabel,
				Tooltip: opts.IncLabel,
				Icon:    icons.Plus,
				Size:    CompactButton,
				OnClick: opts.OnInc,
			})
		})
}

// LinkCapsuleOptions configures LinkCapsule.
type LinkCapsuleOptions struct {
	BindFocus   func(func())
	Value       *ui.Signal[string]
	Busy        func() bool
	Badge       func() icons.Name
	BadgeLabel  func() string
	Placeholder string
	Label       string
	AutoFocus   bool
	OnSubmit    func()
}

// LinkCapsule builds the pill-shaped live-room URL input with automatic
// platform badge preview, accent focus glow, and loading ring.
func LinkCapsule(st *theme.Store, opts LinkCapsuleOptions) ui.Element {
	capsule := ui.Row().
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.BorderWidth(theme.Rim),
			ui.Animate(motion.Control),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			bg := p.Surface.Inset
			border := p.Border.Default
			if p.StageControls {
				bg = p.Stage.Track
				border = p.Stage.Outline
			}
			return s.Of(
				s.Height(m.Height+2*m.Space(1)),
				s.Padding(0, m.Space(theme.Space10)),
				s.Gap(m.Space(theme.Space08)),
				s.Radius(theme.Pill(m.Height+2*m.Space(1))),
				s.Background(bg),
				s.BorderColor(border),
				s.FocusWithin(
					s.BorderColor(p.Accent.Foreground),
					s.Shadow(s.BoxShadow{Blur: 10, Color: p.Accent.Tint}),
				),
			)
		}))

	return capsule.Children(func() {
		badge := func() ui.ImageSource {
			if opts.Badge != nil {
				if name := opts.Badge(); name != "" {
					return name.SVG()
				}
			}
			return icons.Link.SVG()
		}
		logo := ui.Image(badge).Style(s.NoShrink(true), s.Dynamic(func() s.Attr {
			sz := st.Controls.Get().Icon
			return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.Palette.Get().Text.Heading))
		}))
		if opts.BadgeLabel != nil {
			logo.Tooltip(opts.BadgeLabel)
		}
		ready := func() bool {
			return opts.OnSubmit != nil && (opts.Busy == nil || !opts.Busy()) && strings.TrimSpace(opts.Value.Get()) != ""
		}
		submit := func() {
			if ui.Untrack(ready) {
				opts.OnSubmit()
			}
		}
		field := ui.TextInputBase(opts.Value).
			Placeholder(opts.Placeholder).
			OnSubmit(submit).
			Label(opts.Label).
			Style(
				s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill),
				s.Overflow(s.Clip), s.Padding(0), s.BorderWidth(0), s.Background(s.Transparent),
				s.Dynamic(func() s.Attr {
					p := st.Palette.Get()
					sz := st.Settings.Get().UIFontSize
					return s.Of(
						s.FontSize(theme.TextSmall.Size(sz)),
						s.TextColor(p.Text.Default),
					)
				}),
			)
		if opts.AutoFocus {
			field.AutoFocus()
		}
		if opts.Busy != nil {
			ui.Show(opts.Busy, func() {
				loading.Ring(loading.Options{Size: 14}).Label("解析中")
			})
		}
		ui.Show(ready, func() {
			ui.Box().Style(s.NoShrink(true), ui.Animate(motion.Fade), s.Enter(s.Opacity(0))).Children(func() {
				IconButton(st, IconButtonOptions{Label: "提交直播间链接", Tooltip: "提交直播间链接 · Enter", Icon: icons.ArrowUp, Size: CompactButton, Round: true, Kind: PrimaryButton, OnClick: submit})
			})
		})
		focus := func() { field.Focus() }
		capsule.OnClick(focus)
		if opts.BindFocus != nil {
			opts.BindFocus(focus)
		}
	})
}

func NoticePanel(root ui.Element, st *theme.Store) ui.Element {
	root = GlassPanel(root, st, .25)
	return root.Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.MaxWidth(450),
		ui.Animate(motion.DepthOverlay),
		s.Enter(s.Opacity(0), s.Y(-8), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Y(-8), s.Scale(0.96)),
		s.Dynamic(func() s.Attr {
			m := st.Controls.Get()
			return s.Of(
				s.Radius(m.PanelRadius),
				s.Gap(m.Space(theme.Space08)),
				s.Padding(m.Space(theme.Space12)),
			)
		}),
	)
}

// NoticeActionButton renders the shared inline action used by notices and
// toasts, so every notification surface speaks the same button language.
func NoticeActionButton(st *theme.Store, label string, onClick func()) ui.Element {
	return Button(st, ButtonOptions{
		Label:   label,
		Text:    func() string { return label },
		Kind:    SubtleButton,
		Size:    CompactButton,
		Round:   true,
		OnClick: onClick,
	})
}

// NoticeCloseButton renders the shared dismiss control for notices and toasts.
func NoticeCloseButton(st *theme.Store, label string, onClick func(), onFocus ...func(bool)) ui.Element {
	if label == "" {
		label = "关闭"
	}
	el := IconButton(st, IconButtonOptions{
		Label:   label,
		Tooltip: label,
		Icon:    icons.X,
		Kind:    SubtleButton,
		Size:    CompactButton,
		Round:   true,
		OnClick: onClick,
	})
	if len(onFocus) > 0 && onFocus[0] != nil {
		el.OnFocus(onFocus[0])
	}
	return el
}
func NoticeTitle[T ui.StringValue](st *theme.Store, title T) ui.Element {
	return Label(st, title, theme.TextLabel, false).Style(s.FontWeight(s.Medium), s.Dynamic(func() s.Attr { return s.TextColor(st.Palette.Get().Text.Heading) }))
}
func DialogTitle(st *theme.Store, title string) ui.Element {
	return Label(st, title, theme.TextHeadline, false).Style(s.FontWeight(s.Semibold))
}
func ToastCard(st *theme.Store, t ui.ToastParts) ui.Element {
	return NoticePanel(t.Root, st).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			NoticeTitle(st, t.Title)
			if t.Description != "" {
				ui.Text(t.Description).Style(
					s.Dynamic(func() s.Attr {
						sz := st.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextSmall.Size(sz)),
							s.FixedLineHeight(theme.TextSmall.LineHeight(sz)),
							s.TextColor(st.Palette.Get().Text.Muted),
						)
					}),
				)
			}
		})
		if t.Action != "" {
			NoticeActionButton(st, t.Action, func() {
				t.Dismiss()
				if t.OnAction != nil {
					t.OnAction()
				}
			})
		}
		NoticeCloseButton(st, "关闭", t.Dismiss)
	})
}

// SettingRow lays out a single inspector/settings row with title + optional
// description on the left and a control on the right.
func SettingRow(st *theme.Store, title, note string, trailing func()) ui.Element {
	return ui.Row().
		Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Dynamic(func() s.Attr {
				m := st.Controls.Get()
				return s.Of(s.Gap(m.Space(theme.Space12)), s.Padding(m.Space(theme.Space06), 0))
			}),
		).
		Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space02)).Children(func() {
				ui.Text(title).Style(
					s.FontWeight(s.Medium),
					s.SingleLine(true),
					ui.Animate(motion.ThemeSurface),
					s.Dynamic(func() s.Attr {
						sz := st.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextLabel.Size(sz)),
							s.FixedLineHeight(theme.TextLabel.LineHeight(sz)),
							s.TextColor(st.Palette.Get().Text.Heading),
						)
					}),
				)
				if note != "" {
					ui.Text(note).Style(
						s.MaxLines(2),
						ui.Animate(motion.ThemeSurface),
						s.Dynamic(func() s.Attr {
							sz := st.Settings.Get().UIFontSize
							return s.Of(
								s.FontSize(theme.TextSmall.Size(sz)),
								s.FixedLineHeight(theme.TextSmall.LineHeight(sz)),
								s.TextColor(st.Palette.Get().Text.Muted),
							)
						}),
					)
				}
			})
			if trailing != nil {
				ui.Row().Style(s.Align(s.End), s.Justify(s.End), s.Shrink(1), s.MaxWidth(s.Percent(64))).Children(trailing)
			}
		})
}

var swatchSeq atomic.Uint64

type swatchRingID struct{ group uint64 }

// AccentSwatches renders Intercut's six Cosmofi accent swatches with a
// spring-gliding Oklab selection ring.
func AccentSwatches(st *theme.Store, onPick ...func()) ui.Element {
	ringID := swatchRingID{group: swatchSeq.Add(1)}
	ringTrans := motion.MatchPill(ringID)

	return ui.Row().
		Role(ui.RoleRadioGroup).
		Label("强调色系").
		Style(s.Align(s.Center), s.Gap(theme.Space08)).
		Children(func() {
			for _, acc := range theme.AllAccents {
				a := acc
				isChosen := func() bool { return st.Settings.Get().Accent == a }

				ui.ButtonBase().
					Label(a.Label()).
					Tooltip(a.Label()).
					OnClick(func() {
						st.SetAccent(a)
						if len(onPick) > 0 && onPick[0] != nil {
							onPick[0]()
						}
					}).
					Style(
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Scale(1.08)),
						s.Pressed(s.Scale(0.92)),
						ui.Animate(motion.Control),
						s.Dynamic(func() s.Attr {
							m := st.Controls.Get()
							d := 24 * m.Scale
							return s.Of(s.Width(d), s.Height(d), s.Radius(d/2), s.HitSlop(4*m.Scale))
						}),
					).
					Children(func() {
						ui.Show(isChosen, func() {
							ui.Box().Style(
								s.Position(s.Absolute),
								s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
								s.BorderWidth(1.6),
								ui.Animate(ringTrans),
								s.Dynamic(func() s.Attr {
									p := st.Palette.Get()
									m := st.Controls.Get()
									d := 24 * m.Scale
									return s.Of(s.Width(d), s.Height(d), s.Radius(d/2), s.BorderColor(p.Families[a].Foreground))
								}),
							)
						})
						ui.Box().Style(
							ui.Animate(motion.ThemeSurface),
							s.Dynamic(func() s.Attr {
								p := st.Palette.Get()
								m := st.Controls.Get()
								d := 16 * m.Scale
								return s.Of(s.Width(d), s.Height(d), s.Radius(d/2), s.Background(p.Families[a].Foreground))
							}),
						)
					})
			}
		})
}

// ActionDock renders floating grouped controls with Liquid Glass on stage
// stores and elevated obsidian panels elsewhere.
func ActionDock(st *theme.Store, label string, groups ...func()) ui.Element {
	el := ui.Row().
		Role(ui.RoleToolbar).
		Label(label).
		Style(
			s.Align(s.Center),
			s.BorderWidth(theme.Rim),
			ui.Animate(motion.Dock),
			s.Enter(s.Opacity(0), s.Y(theme.Space16), s.Scale(0.94)),
			s.Exit(s.Opacity(0), s.Y(theme.Space10), s.Scale(0.96)),
		).
		Style(s.Dynamic(func() s.Attr {
			m := st.Controls.Get()
			return s.Of(
				s.Gap(m.Space(theme.Space06)),
				s.Padding(m.Space(theme.Space04), m.Space(theme.Space06)),
				s.Radius(m.DockRadius),
			)
		}))

	if ui.Untrack(st.Palette.Get).StageControls {
		GlassPanel(el, st, 0.25)
	} else {
		el.Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			shadow := s.Shadow(
				s.BoxShadow{Y: 6, Blur: 22, Color: s.RGBA(0, 0, 0, 0.28)},
				s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.14)},
			)
			if !p.Dark {
				shadow = s.Shadow(
					s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(24, 24, 22, 0.08)},
					s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(24, 24, 22, 0.04)},
				)
			}
			return s.Of(
				s.Radius(m.DockRadius),
				s.Background(p.Surface.Elevated),
				s.BorderColor(p.Border.Default),
				shadow,
			)
		}))
	}

	return el.Children(func() {
		for idx, group := range groups {
			if idx > 0 {
				HairlineV(st, 20*st.Controls.Peek().Scale).Style(s.Background(func() s.Color { return st.Palette.Get().Stage.Icon.Alpha(.32) }))
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(func() float32 { return st.Controls.Get().Space(theme.Space04) })).Children(group)
		}
	})
}
