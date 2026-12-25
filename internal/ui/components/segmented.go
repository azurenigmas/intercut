package components

import (
	"sync/atomic"

	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var segSeq atomic.Uint64

type segmentPillID struct{ group uint64 }

func segmentTransition() *ui.Transition { return motion.MatchPill(segmentPillID{group: segSeq.Add(1)}) }

var segmentContent = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.BorderWidth(0), s.Background(s.Transparent))

// SegmentItem describes one option in a Segmented control.
type SegmentItem struct {
	Label    string
	Icon     icons.Name
	Tooltip  string
	IconOnly bool
}

// Segmented builds a segmented radio control on ui.SegmentedBase whose active
// pill glides smoothly between choices via MyGo shared-element Match physics.
func Segmented(st *theme.Store, selected *ui.Signal[int], label string, items []SegmentItem, fillEqually bool, onUserChange ...func()) ui.Element {
	return segmented(st, selected, label, items, fillEqually, false, onUserChange...)
}

// CompactSegmented keeps several short labels fully visible in an equal-width row.
func CompactSegmented(st *theme.Store, selected *ui.Signal[int], label string, items []SegmentItem, onUserChange ...func()) ui.Element {
	return segmented(st, selected, label, items, true, true, onUserChange...)
}

func segmented(st *theme.Store, selected *ui.Signal[int], label string, items []SegmentItem, fillEqually, compact bool, onUserChange ...func()) ui.Element {
	pillTransition := segmentTransition()

	parts := ui.SegmentedBase(selected)
	group := parts.Group.
		Label(label).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.BorderWidth(theme.Rim),
			s.MinWidth(0),
			s.MaxWidth(s.Fill),
			s.Overflow(s.Clip),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			pad := m.Space(theme.Space02)
			trackBg := p.Surface.Inset
			if !p.Dark && !p.StageControls {
				trackBg = p.Text.Heading.Alpha(0.06).Over(p.Surface.Inset)
			}
			attr := s.Of(
				s.Height(m.Height),
				s.Padding(pad),
				s.Gap(pad),
				s.Radius(m.ButtonRadius(m.Height)),
				s.Background(trackBg),
				s.BorderColor(p.Border.Subtle),
			)
			if compact {
				// Budget two glyphs (or an icon) and symmetric padding for
				// each short option. An inline group must leave room for its
				// sibling, even when the parent measures with unbounded width.
				cell := max(m.Height, 2*theme.TextCaption.Size(st.Settings.Get().UIFontSize)+2*m.Space(theme.Space08))
				attr = s.Of(attr, s.Width(float32(len(items))*(cell+pad)+pad+2*theme.Rim), s.NoShrink(true))
			} else if fillEqually {
				attr = s.Of(attr, s.Width(s.Fill))
			}
			return attr
		}))

	return group.Children(func() {
		for idx, item := range items {
			i := idx
			it := item
			isActive := func() bool { return selected.Get() == i }

			seg := parts.Segment().
				Label(it.Label).
				Style(
					segmentContent,
					s.Pressed(s.Scale(0.97)),
					ui.Animate(motion.Control),
				).
				Style(s.Dynamic(func() s.Attr {
					p := st.Palette.Get()
					m := st.Controls.Get()
					sz := st.Settings.Get().UIFontSize
					active := isActive()
					ink := p.Text.Muted
					if active {
						if p.Dark || p.StageControls {
							ink = p.Text.OnInverse
						} else {
							ink = p.Text.Heading
						}
					}
					textRole := theme.TextSmall
					px := theme.Space10
					if compact {
						textRole = theme.TextCaption
						px = theme.Space04
					}
					outerR := m.ButtonRadius(m.Height)
					innerPad := m.Space(theme.Space02) + theme.Rim
					innerH := m.Height - 2*innerPad
					innerR := m.Concentric(outerR, innerPad)
					attr := s.Of(
						s.MinWidth(0),
						s.Height(innerH),
						s.Padding(0, m.Space(px)),
						s.Radius(innerR),
						s.TextColor(ink),
						s.FontSize(textRole.Size(sz)),
						s.FixedLineHeight(textRole.LineHeight(sz)),
						s.FontWeight(s.Medium),
					)
					if !active {
						attr = s.Of(attr, s.Hover(s.TextColor(p.Text.Default)))
					}
					if fillEqually {
						attr = s.Of(attr, s.Grow(1), s.Basis(0), s.Overflow(s.Clip))
					}
					return attr
				}))
			if len(onUserChange) > 0 && onUserChange[0] != nil {
				seg.OnChange(onUserChange[0])
			}

			if it.Tooltip != "" {
				seg.Tooltip(it.Tooltip)
			}

			seg.Children(func() {
				// Shared-element sliding inverse pill behind the foreground label.
				ui.Show(isActive, func() {
					ui.Box().Style(
						s.Position(s.Absolute),
						s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
						ui.Animate(pillTransition),
						s.Dynamic(func() s.Attr {
							p := st.Palette.Get()
							m := st.Controls.Get()
							innerPad := m.Space(theme.Space02) + theme.Rim
							innerR := m.Concentric(m.ButtonRadius(m.Height), innerPad)
							if p.StageControls {
								if !p.Dark {
									return s.Of(
										s.Radius(innerR),
										s.Background(p.Stage.Highlight),
										s.BorderWidth(theme.Rim),
										s.BorderColor(p.Accent.Foreground.Alpha(0.45)),
										s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(24, 24, 22, 0.09)}),
									)
								}
								return s.Of(
									s.Radius(innerR),
									s.Background(p.Stage.Hover.Mix(p.Accent.Foreground, 0.22)),
									s.BorderWidth(theme.Rim),
									s.BorderColor(p.Stage.Outline.Mix(p.Accent.Foreground, 0.28)),
								)
							}
							if !p.Dark {
								return s.Of(
									s.Radius(innerR),
									s.Background(p.Surface.Elevated),
									s.BorderWidth(theme.Rim),
									s.BorderColor(p.Accent.Foreground.Alpha(0.45)),
									s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(24, 24, 22, 0.08)}),
								)
							}
							return s.Of(
								s.Radius(innerR),
								s.Background(p.Surface.Inverse),
							)
						}),
					)
				})

				ui.Row().Style(
					s.Align(s.Center),
					s.Justify(s.Center),
					s.MinWidth(0),
					s.Gap(func() float32 { return st.Controls.Get().Space(theme.Space06) }),
				).Children(func() {
					if it.IconOnly {
						ui.Image(it.Icon.SVG()).PassThrough(true).Style(s.Dynamic(func() s.Attr {
							sz := st.Controls.Get().Icon
							return s.Of(s.Width(sz), s.Height(sz))
						}))
					} else if it.Icon != "" {
						ui.Icon(it.Icon.SVG()).Style(s.Dynamic(func() s.Attr {
							sz := st.Controls.Get().InlineIcon
							return s.Of(s.Width(sz), s.Height(sz))
						}))
					}
					if !it.IconOnly && it.Label != "" {
						ui.Text(it.Label).Style(s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…"))
					}
				})
			})
		}
	})
}

// GlassSegmented renders a sleek, full-pill recessed glass switcher with a
// luminous floating thumb that glides between peer views (e.g. 我的 / 在线 / 分组).
func GlassSegmented(st *theme.Store, selected *ui.Signal[int], label string, items []SegmentItem, counts []func() string, onUserChange ...func()) ui.Element {
	pillTransition := segmentTransition()

	parts := ui.SegmentedBase(selected)
	return parts.Group.
		Label(label).
		Style(
			s.Width(s.Fill),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.NoShrink(true),
			ui.Animate(motion.ThemeSurface),
		).
		Style(s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			bg := p.Surface.Inset
			if p.StageControls {
				bg = p.Stage.Track
			} else if !p.Dark {
				bg = p.Text.Heading.Alpha(0.06).Over(p.Surface.Inset)
			}
			h := m.Height + 2*m.Space(1)
			return s.Of(
				s.Height(h),
				s.Padding(m.Space(2)),
				s.Gap(m.Space(theme.Space02)),
				s.Radius(theme.Pill(h)),
				s.Background(bg),
				s.BorderWidth(theme.Rim),
				s.BorderColor(p.Border.Subtle),
			)
		})).
		Children(func() {
			for idx, item := range items {
				i := idx
				it := item
				var countFn func() string
				if i < len(counts) {
					countFn = counts[i]
				}
				isActive := func() bool { return selected.Get() == i }

				seg := parts.Segment().
					Label(it.Label).
					Style(
						s.Grow(1), s.Basis(0),
						segmentContent,
						s.Pressed(s.Scale(0.97)),
						ui.Animate(motion.Control),
					).
					Style(s.Dynamic(func() s.Attr {
						p := st.Palette.Get()
						m := st.Controls.Get()
						sz := st.Settings.Get().UIFontSize
						active := isActive()
						ink := p.Text.Muted
						weight := s.Medium
						if active {
							ink = p.Text.Heading
							weight = s.Semibold
						}
						innerH := m.Height - 2*m.Space(1)
						attr := s.Of(
							s.MinWidth(0),
							s.Height(innerH),
							s.Padding(0, m.Space(theme.Space04)),
							s.Radius(theme.Pill(innerH)),
							s.TextColor(ink),
							s.FontSize(theme.TextSmall.Size(sz)),
							s.FixedLineHeight(theme.TextSmall.LineHeight(sz)),
							s.FontWeight(weight),
						)
						if !active {
							attr = s.Of(attr, s.Hover(s.TextColor(p.Text.Default)))
						}
						return attr
					}))
				if it.Tooltip != "" {
					seg.Tooltip(it.Tooltip)
				}
				if len(onUserChange) > 0 && onUserChange[0] != nil {
					seg.OnChange(onUserChange[0])
				}
				seg.Children(func() {
					ui.Show(isActive, func() {
						ui.Box().PassThrough(true).Style(
							s.Position(s.Absolute),
							s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
							ui.Animate(pillTransition),
							s.Dynamic(func() s.Attr {
								p := st.Palette.Get()
								innerH := st.Controls.Get().Height - 2*st.Controls.Get().Space(1)
								if p.StageControls {
									if !p.Dark {
										return s.Of(
											s.Radius(innerH/2),
											s.Background(p.Stage.Highlight),
											s.BorderWidth(theme.Rim),
											s.BorderColor(p.Accent.Foreground.Alpha(0.45)),
											s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(24, 24, 22, 0.09)}),
										)
									}
									return s.Of(
										s.Radius(innerH/2),
										s.Background(p.Stage.Text.Alpha(0.11).Mix(p.Accent.Foreground, 0.10)),
										s.BorderWidth(theme.Rim),
										s.BorderColor(p.Stage.Text.Alpha(0.13)),
									)
								}
								if !p.Dark {
									return s.Of(
										s.Radius(innerH/2),
										s.Background(p.Surface.Elevated),
										s.BorderWidth(theme.Rim),
										s.BorderColor(p.Accent.Foreground.Alpha(0.45)),
										s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(24, 24, 22, 0.08)}),
									)
								}
								return s.Of(
									s.Radius(innerH/2),
									s.Background(p.Surface.Elevated),
								)
							}),
						)
					})
					ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.MinWidth(0), s.Gap(func() float32 { return st.Controls.Get().Space(theme.Space04) })).Children(func() {
						ui.Text(it.Label).Style(s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…"))
						segmentCount(st, countFn, isActive, true)
					})
				})
			}
		})
}

// SoftPills renders an unboxed, whisper-quiet row of borderless filter chips
// with restrained icon opacity so brand colors never clash with the studio UI.
func SoftPills(st *theme.Store, selected *ui.Signal[int], label string, items []SegmentItem, counts []func() string, onUserChange ...func()) ui.Element {
	pillTransition := segmentTransition()

	parts := ui.SegmentedBase(selected)
	return parts.Group.
		Label(label).
		Style(
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(func() float32 { return st.Controls.Get().Space(theme.Space04) }),
			s.NoShrink(true),
		).
		Children(func() {
			for idx, item := range items {
				i := idx
				it := item
				var countFn func() string
				if i < len(counts) {
					countFn = counts[i]
				}
				isActive := func() bool { return selected.Get() == i }

				seg := parts.Segment().
					Label(it.Label).
					Style(
						segmentContent,
						s.Pressed(s.Scale(0.94)),
						ui.Animate(motion.Control),
					).
					Style(s.Dynamic(func() s.Attr {
						p := st.Palette.Get()
						m := st.Controls.Get()
						sz := st.Settings.Get().UIFontSize
						active := isActive()
						ink := p.Text.Muted
						if active {
							ink = p.Text.Heading
						}
						h := m.InlineHeight
						px := m.Space(theme.Space08)
						if it.IconOnly {
							px = m.Space(theme.Space06)
						}
						attr := s.Of(
							s.Height(h),
							s.Padding(0, px),
							s.Radius(theme.Pill(h)),
							s.TextColor(ink),
							s.FontSize(theme.TextCaption.Size(sz)),
							s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
							s.FontWeight(s.Medium),
						)
						if !active {
							attr = s.Of(attr, s.Hover(s.Background(p.Ghost.Hover), s.TextColor(p.Text.Default)))
						}
						return attr
					}))
				if it.Tooltip != "" {
					seg.Tooltip(it.Tooltip)
				}
				if len(onUserChange) > 0 && onUserChange[0] != nil {
					seg.OnChange(onUserChange[0])
				}
				seg.Children(func() {
					ui.Show(isActive, func() {
						ui.Box().PassThrough(true).Style(
							s.Position(s.Absolute),
							s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
							ui.Animate(pillTransition),
							s.Dynamic(func() s.Attr {
								p := st.Palette.Get()
								h := st.Controls.Get().InlineHeight
								if p.StageControls {
									if !p.Dark {
										return s.Of(
											s.Radius(h/2),
											s.Background(p.Stage.Highlight),
											s.BorderWidth(theme.Rim),
											s.BorderColor(p.Accent.Foreground.Alpha(0.42)),
										)
									}
									return s.Of(
										s.Radius(h/2),
										s.Background(p.Stage.Text.Alpha(0.09)),
									)
								}
								if !p.Dark {
									return s.Of(
										s.Radius(h/2),
										s.Background(p.Surface.Elevated),
										s.BorderWidth(theme.Rim),
										s.BorderColor(p.Accent.Foreground.Alpha(0.42)),
										s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(24, 24, 22, 0.06)}),
									)
								}
								return s.Of(
									s.Radius(h/2),
									s.Background(p.Surface.Chosen),
								)
							}),
						)
					})
					ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space04)).Children(func() {
						if it.IconOnly {
							ui.Image(it.Icon.SVG()).PassThrough(true).Style(s.Dynamic(func() s.Attr {
								sz := st.Controls.Get().InlineIcon + 1
								op := float32(0.42)
								if isActive() {
									op = 1
								}
								return s.Of(s.Width(sz), s.Height(sz), s.Opacity(op))
							}))
						} else if it.Icon != "" {
							ui.Icon(it.Icon.SVG()).Style(s.Dynamic(func() s.Attr {
								sz := st.Controls.Get().InlineIcon
								return s.Of(s.Width(sz), s.Height(sz))
							}))
						}
						if !it.IconOnly && it.Label != "" {
							ui.Text(it.Label).Style(s.SingleLine(true))
						}
						segmentCount(st, countFn, isActive, false)
					})
				})
			}
		})
}

func segmentCount(st *theme.Store, countFn func() string, isActive func() bool, subdued bool) {
	if countFn != nil {
		ui.Show(func() bool { return countFn() != "" }, func() {
			ui.Text(countFn).Style(
				s.SingleLine(true),
				s.Font(theme.FigureFontFamily),
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					p := st.Palette.Get()
					sz := st.Settings.Get().UIFontSize
					col := p.Text.Muted
					if subdued && p.Dark {
						col = col.Alpha(.75)
					}
					if isActive() {
						col = p.Accent.Foreground
					}
					return s.Of(
						s.FontSize(theme.TextCaption.Size(sz)),
						s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
						s.TextColor(col),
					)
				}),
			).ContentTransition(motion.RollingNumber)
		})
	}
}
