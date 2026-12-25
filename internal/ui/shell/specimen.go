package shell

import (
	"fmt"
	"time"

	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// specimenView renders Intercut's live Design System & Motion Lab, accessible
// from Settings to verify unified Starfield semantics, Oklab color shifts,
// Liquid Glass controls, 3D perspective tilt, blur overlays, PPM ballistics,
// and scaled metrics.
func specimenView(st *State) {
	c := ui.Current()
	top := belowCaption(c)
	blurDemo := ui.NewSignal(false)
	demoInput := ui.NewSignal("https://live.bilibili.com/6")
	tiltHover := ui.NewSignal(false)
	tiltCursor := ui.NewSignal(ui.Point{X: 0.5, Y: 0.5})

	meterL := ui.NewAnimated(0.32, motion.MeterRelease)
	meterR := ui.NewAnimated(0.28, motion.MeterRelease)

	pulseMeter := func(left, right float32) {
		meterL.Animate(left, motion.MeterAttack)
		meterR.Animate(right, motion.MeterAttack)
		c.After(motion.Quick, func() {
			meterL.Animate(0.26, motion.MeterRelease)
			meterR.Animate(0.22, motion.MeterRelease)
		})
	}

	ui.Box().Style(
		fullArea,
		s.ZIndex(12),
		ui.Animate(motion.StageView),
		s.Enter(s.Opacity(0), s.Y(12), s.Scale(0.985)),
		s.Exit(s.Opacity(0), s.Y(8), s.Scale(0.99)),
		s.Dynamic(func() s.Attr {
			return s.Background(st.Theme.Palette.Get().Surface.Background)
		}),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Dynamic(func() s.Attr {
			return s.Padding(float32(top()), 0, 0, 0)
		})).Children(func() {
			// Sticky Lab Header
			ui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true),
				s.Align(s.Center), s.Justify(s.SpaceBetween),
				s.Padding(0, theme.Space24, theme.Space12, theme.Space24),
				s.Gap(theme.Space12),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
					components.IconButton(st.Theme, components.IconButtonOptions{
						Label:   "返回关于",
						Icon:    icons.ChevronLeft,
						Kind:    components.OutlinedButton,
						Round:   true,
						OnClick: func() { st.setPage(About) },
					})
					ui.Column().Style(s.Gap(2)).Children(func() {
						ui.Text("Intercut 设计系统与动效实验室").Style(
							s.FontWeight(s.Semibold),
							ui.Animate(motion.ThemeSurface),
							s.Dynamic(func() s.Attr {
								sz := st.Theme.Settings.Get().UIFontSize
								return s.Of(
									s.FontSize(theme.TextHeadline.Size(sz)),
									s.FixedLineHeight(theme.TextHeadline.LineHeight(sz)),
									s.TextColor(st.Theme.Palette.Get().Text.Heading),
								)
							}),
						)
						ui.Text(func() string {
							if st.Theme.Palette.Get().Dark {
								return "Starfield 暖曜石语义色板 · Oklab 色彩插值 · Liquid Glass 液态玻璃 · LivePose GPU 动效"
							}
							return "Daybreak 晨曦暖白语义色板 · Oklab 色彩插值 · Liquid Glass 液态玻璃 · LivePose GPU 动效"
						}).Style(
							ui.Animate(motion.ThemeSurface),
							s.Dynamic(func() s.Attr {
								sz := st.Theme.Settings.Get().UIFontSize
								return s.Of(
									s.FontSize(theme.TextCaption.Size(sz)),
									s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
									s.TextColor(st.Theme.Palette.Get().Text.Muted),
								)
							}),
						)
					})
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
					specApp := ui.NewSignal(appearanceIndex(st.Theme.Settings.Peek().Appearance))
					ui.Watch(specApp.Get, func(i, prev int) {
						if i == prev {
							return
						}
						if i == 1 {
							st.Theme.SetAppearance(theme.Daybreak)
						} else {
							st.Theme.SetAppearance(theme.Starfield)
						}
					})
					ui.Effect(func() {
						if idx := appearanceIndex(st.Theme.Settings.Get().Appearance); idx != specApp.Peek() {
							specApp.Set(idx)
						}
					})
					components.Segmented(st.Theme, specApp, "实验室外观主题", []components.SegmentItem{
						{Label: "深色", Icon: icons.Moon},
						{Label: "浅色", Icon: icons.Sun},
					}, false, st.sfxTick)
					components.Button(st.Theme, components.ButtonOptions{
						Label:   "进入导播舞台",
						Icon:    icons.Monitor,
						Kind:    components.PrimaryButton,
						OnClick: func() { st.setPage(Stage) },
					})
				})
			})
			components.HairlineH(st.Theme)

			// Scrollable workbench with soft macOS-grade scroll edges
			ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
				pageScrollView().Children(func() {
					ui.Column().Style(
						s.Width(s.Fill), s.MaxWidth(980),
						s.Padding(theme.Space24), s.Gap(theme.Space20),
					).Children(func() {
						// Card 1: Unified Starfield Palette + Derived Optical/Stage Tokens + Scale
						components.ElevatedCard(st.Theme, func() {
							components.SectionHeader(st.Theme, "统一语义色板与光学衍生层", "Starfield / Daybreak · Oklab")
							ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Wrap(true)).Children(func() {
								surfaceSwatch(st, "Background", "主背景", func(p theme.Palette) s.Color { return p.Surface.Background })
								surfaceSwatch(st, "Elevated", "浮层面板", func(p theme.Palette) s.Color { return p.Surface.Elevated })
								surfaceSwatch(st, "Inset", "凹槽轨道", func(p theme.Palette) s.Color { return p.Surface.Inset })
								surfaceSwatch(st, "Accent.Foreground", "强调色", func(p theme.Palette) s.Color { return p.Accent.Foreground })
								surfaceSwatch(st, "Stage.Panel", "舞台玻璃底", func(p theme.Palette) s.Color { return p.Stage.Panel })
							})

							components.HairlineH(st.Theme)

							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(theme.Space12)).Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08), s.Wrap(true)).Children(func() {
									components.Label(st.Theme, func() string { return st.Theme.Settings.Get().Accent.Label() }, theme.TextSmall, true)
								})
								components.AccentSwatches(st.Theme)
							})
						})

						// Card 2: Interactive Controls, Liquid Glass Group & Input Primitives
						components.ElevatedCard(st.Theme, func() {
							components.SectionHeader(st.Theme, "组件原语与液态玻璃材质", "Button / GlassGroup / Stepper / LinkCapsule")

							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space08), s.Wrap(true)).Children(func() {
								components.Button(st.Theme, components.ButtonOptions{Label: "主要动作", Icon: icons.Play, Kind: components.PrimaryButton, OnClick: func() {}})
								components.Button(st.Theme, components.ButtonOptions{Label: "强调按钮", Icon: icons.Radio, Kind: components.AccentButton, OnClick: func() {}})
								components.Button(st.Theme, components.ButtonOptions{Label: "填充按钮", Icon: icons.SlidersHorizontal, Kind: components.FilledButton, OnClick: func() {}})
								components.Button(st.Theme, components.ButtonOptions{Label: "线框按钮", Icon: icons.Link, Kind: components.OutlinedButton, OnClick: func() {}})
								components.Button(st.Theme, components.ButtonOptions{Label: "轻按钮", Icon: icons.Pin, Kind: components.SubtleButton, OnClick: func() {}})
								components.Button(st.Theme, components.ButtonOptions{Label: "危险操作", Icon: icons.X, Kind: components.DestructiveButton, OnClick: func() {}})
							})

							components.HairlineH(st.Theme)

							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(theme.Space12)).Children(func() {
								group := components.GlassGroup(st.StageTheme, 16, 20)
								group.Style(s.Gap(theme.Space06), s.Align(s.Center)).Children(func() {
									group.Pane(components.IconButton(st.StageTheme, components.IconButtonOptions{
										Label: "液态播放", Icon: icons.Play, Round: true, Glass: true, OnClick: func() { pulseMeter(0.88, 0.82) },
									}))
									group.Pane(components.Button(st.StageTheme, components.ButtonOptions{
										Label: "液态玻璃融合组", Icon: icons.Layers, Round: true, Glass: true, OnClick: func() { pulseMeter(0.76, 0.91) },
									}))
								})

								components.LivePill(st.Theme, func() string {
									if st.PreviewLive.Get() {
										return "LIVE · 60 FPS"
									}
									return "STANDBY"
								}, st.PreviewLive.Get)

								components.Stepper(st.Theme, components.StepperOptions{
									Value:    func() string { return fmt.Sprintf("%03d s", st.SpecimenCount.Get()) },
									DecLabel: "减少实验室计数",
									IncLabel: "增加实验室计数",
									OnDec:    func() { st.SpecimenCount.Update(func(v int) int { return max(0, v-5) }) },
									OnInc:    func() { st.SpecimenCount.Update(func(v int) int { return v + 5 }) },
								})

								components.Switch(st.Theme, st.PreviewLive, "模拟直播运行")
							})

							components.LinkCapsule(st.Theme, components.LinkCapsuleOptions{
								Value:       demoInput,
								Badge:       func() icons.Name { return icons.Bilibili },
								Placeholder: "测试直播间链接胶囊输入",
								Label:       "实验室链接输入",
								OnSubmit:    func() { pulseMeter(0.95, 0.88) },
							})
						})

						// Card 3: High-Order GPU Motion Sandbox (3D Perspective + PPM Ballistics + Blur Depth)
						components.ElevatedCard(st.Theme, func() {
							components.SectionHeader(st.Theme, "高阶 GPU 动效沙盒", "3D Tilt · PPM Ballistics · Blur Depth")

							ui.Row().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Gap(theme.Space12), s.Wrap(true)).Children(func() {
								// 3D Perspective Optical Card
								tiltCard := ui.Box().
									OnHover(tiltHover.Set).
									OnPointerMove(func(x, y float32) {
										tiltCursor.Set(ui.Point{X: min(1, max(0, x/240)), Y: min(1, max(0, y/135))})
									}).
									Style(
										s.Width(240), s.Height(135), s.Padding(theme.Space16),
										s.Align(s.Center), s.Justify(s.Center),
										s.BorderWidth(theme.Rim), s.Cursor(s.CursorPointer),
										ui.LivePose(func() s.Transform {
											if !tiltHover.Get() || c.Preferences().ReduceMotion {
												return s.Transform{Perspective: 840}
											}
											pt := tiltCursor.Get()
											nx, ny := 2*pt.X-1, 2*pt.Y-1
											return s.Transform{
												Perspective: 840,
												RotateY:     8 * nx,
												RotateX:     -6 * ny,
												Scale:       1.02,
											}
										}),
										ui.Animate(motion.Control),
										s.Dynamic(func() s.Attr {
											p := st.Theme.Palette.Get()
											return s.Of(
												s.Radius(st.Theme.Controls.Get().PanelRadius),
												s.Background(p.Surface.Background),
												s.BorderColor(p.Accent.Foreground.Alpha(0.45)),
											)
										}),
									).Children(func() {
									ui.Column().Style(s.Align(s.Center), s.Gap(theme.Space04)).Children(func() {
										ui.Text("3D 光学透视卡").Style(s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
											return s.TextColor(st.Theme.Palette.Get().Text.Heading)
										}))
										ui.Text("悬停移动体验 GPU 透视倾角").Style(s.Dynamic(func() s.Attr {
											sz := st.Theme.Settings.Get().UIFontSize
											return s.Of(s.FontSize(theme.TextCaption.Size(sz)), s.TextColor(st.Theme.Palette.Get().Text.Muted))
										}))
									})
								})
								_ = tiltCard

								// PPM Ballistics & Blur Overlay Sandbox
								components.InsetWell(st.Theme, func() {
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space16)).Children(func() {
										meterBox := ui.Box().Style(s.Width(26), s.Height(64)).Draw(func(p *ui.Painter, r ui.Rect) {
											pal := st.Theme.Palette.Peek()
											levels := [2]float32{meterL.Peek(), meterR.Peek()}
											for i, lv := range levels {
												bar := ui.Rect{X: r.X + float32(i)*12 + 2, Y: r.Y, W: 8, H: r.H}
												p.Fill(bar, pal.Border.Default, 4)
												h := r.H * min(1, max(0, lv))
												bar.Y += bar.H - h
												bar.H = h
												p.Fill(bar, pal.Accent.Foreground, 4)
											}
										})
										ui.Effect(func() { meterL.Get(); meterR.Get(); st.Theme.Palette.Get(); meterBox.Repaint() })

										ui.Column().Style(s.Gap(theme.Space08)).Children(func() {
											ui.Text("广电 PPM 弹簧响度弹道").Style(s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
												sz := st.Theme.Settings.Get().UIFontSize
												return s.Of(s.FontSize(theme.TextLabel.Size(sz)), s.TextColor(st.Theme.Palette.Get().Text.Heading))
											}))
											ui.Row().Style(s.Gap(theme.Space06)).Children(func() {
												components.Button(st.Theme, components.ButtonOptions{
													Label:   "触发峰值脉冲",
													Kind:    components.AccentButton,
													Size:    components.CompactButton,
													OnClick: func() { pulseMeter(0.92, 0.85) },
												})
												components.Button(st.Theme, components.ButtonOptions{
													Label:   "景深失焦浮层",
													Kind:    components.OutlinedButton,
													Size:    components.CompactButton,
													OnClick: func() { blurDemo.Update(func(v bool) bool { return !v }) },
												})
											})
											ui.Show(blurDemo.Get, func() {
												ui.Row().Style(
													s.Padding(theme.Space06, theme.Space10),
													s.BorderWidth(theme.Rim),
													s.Align(s.Center), s.Gap(theme.Space06),
													ui.Animate(motion.DepthOverlay),
													s.Enter(s.Opacity(0), s.Y(6), s.Blur(8)),
													s.Exit(s.Opacity(0), s.Y(-4), s.Blur(6)),
													s.Dynamic(func() s.Attr {
														p := st.Theme.Palette.Get()
														return s.Of(
															s.Radius(st.Theme.Controls.Get().Radius),
															s.Background(p.Accent.Muted),
															s.BorderColor(p.Accent.Foreground.Alpha(0.5)),
															s.TextColor(p.Accent.Foreground),
															s.FontSize(theme.TextCaption.Size(st.Theme.Settings.Get().UIFontSize)),
														)
													}),
												).Children(func() {
													ui.Icon(icons.Activity.SVG()).Style(s.Width(13), s.Height(13))
													ui.Text("s.Blur 景深对焦转场已激活").Style(s.SingleLine(true))
												})
											})
										})
									})
								})
							})
						})

						// Card 4: Hairline Vector Icon Library
						components.ElevatedCard(st.Theme, func() {
							all := icons.All()
							components.SectionHeader(st.Theme, "内置矢量线条图标", fmt.Sprintf("%d 枚 · 零 Emoji", len(all)))
							ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space08), s.Wrap(true)).Children(func() {
								for _, name := range all {
									ic := name
									ui.Column().Style(
										s.Width(92), s.Padding(theme.Space10, theme.Space06),
										s.Gap(theme.Space06), s.Align(s.Center), s.BorderWidth(theme.Rim),
										ui.Animate(motion.Control),
										s.Dynamic(func() s.Attr {
											p := st.Theme.Palette.Get()
											m := st.Theme.Controls.Get()
											return s.Of(
												s.Radius(m.Radius),
												s.Background(p.Surface.Inset),
												s.BorderColor(p.Border.Subtle),
												s.Hover(s.Background(p.Element.Hover), s.BorderColor(p.Border.Default), s.Y(-2)),
											)
										}),
									).Children(func() {
										ui.Icon(ic.SVG()).Style(
											s.Width(18), s.Height(18),
											s.Dynamic(func() s.Attr {
												return s.TextColor(st.Theme.Palette.Get().Icon.Default)
											}),
										)
										ui.Text(string(ic)).Style(
											s.FontSize(func() float32 { return theme.TextCaption.Size(st.Theme.Settings.Get().UIFontSize) }), s.SingleLine(true),
											s.Dynamic(func() s.Attr {
												return s.TextColor(st.Theme.Palette.Get().Text.Muted)
											}),
										)
									})
								}
							})
						})

						// Card 5: Design System Calibration (Concentric / HighlightRow / StagePopoverPanel / Toast Action)
						components.ElevatedCard(st.Theme, func() {
							components.SectionHeader(st.Theme, "设计系统校准", "Concentric / HighlightRow / StagePopoverPanel / Toast Action")
							radiusSample := func(label string, radius func(theme.ControlMetrics) float32) {
								ui.Column().Style(
									s.Align(s.Center),
									s.Dynamic(func() s.Attr {
										return s.Of(s.Gap(st.Theme.Controls.Get().Space(theme.Space06)))
									}),
								).Children(func() {
									ui.Box().Style(
										s.Width(56), s.Height(56), s.BorderWidth(theme.Rim),
										ui.Animate(motion.ThemeSurface),
										s.Dynamic(func() s.Attr {
											p := st.Theme.Palette.Get()
											m := st.Theme.Controls.Get()
											return s.Of(
												s.Radius(radius(m)),
												s.Background(p.Surface.Inset),
												s.BorderColor(p.Border.Default),
											)
										}),
									)
									components.Label(st.Theme, func() string {
										m := st.Theme.Controls.Get()
										return fmt.Sprintf("%s · %.1f", label, radius(m))
									}, theme.TextCaption, true)
								})
							}
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space16), s.Wrap(true)).Children(func() {
								radiusSample("PanelRadius", func(m theme.ControlMetrics) float32 { return m.PanelRadius })
								radiusSample("Concentric(PanelRadius, Space12)", func(m theme.ControlMetrics) float32 {
									return m.Concentric(m.PanelRadius, m.Space(theme.Space12))
								})
								radiusSample("ButtonRadius(InlineHeight)", func(m theme.ControlMetrics) float32 {
									return m.ButtonRadius(m.InlineHeight)
								})
							})

							components.HairlineH(st.Theme)

							ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space08)).Children(func() {
								specimenExport := func() {
									st.notify(ui.Toast{Title: "示例：导出该条高能", Timeout: 2 * time.Second})
								}
								components.HighlightRow(st.Theme, components.HighlightRowOptions{
									Label:    "高能爆发",
									Evidence: "官方高能 · 弹幕共振",
									Age:      "12 秒前",
									OnExport: specimenExport,
								})
								components.HighlightRow(st.Theme, components.HighlightRowOptions{
									Label:    "毒奶反转",
									Evidence: "多路共振 · 反转",
									Age:      "34 秒前",
									OnExport: specimenExport,
								})
							})

							components.HairlineH(st.Theme)

							ui.Column().Style(s.Width(s.Fill), s.Align(s.Start)).Children(func() {
								components.StagePopoverPanel(ui.Box(), st.Theme, func() float32 {
									return theme.DefaultLayout.StagePopoverWide
								}).Children(func() {
									components.Label(st.Theme, "StagePopoverPanel 静态示例", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
									components.HairlineH(st.Theme)
									components.Label(st.Theme, "与舞台弹层相同的玻璃、内边距与同心圆角", theme.TextCaption, true)
								})
							})

							components.Button(st.Theme, components.ButtonOptions{
								Label: "演示带动作通知",
								Kind:  components.OutlinedButton,
								Size:  components.CompactButton,
								OnClick: func() {
									c.AddToast(ui.Toast{
										ID: "specimen-action", Title: "示例通知",
										Description: "Action 按钮由 MyGo Toast 提供",
										Action:      "知道了",
										Timeout:     6 * time.Second,
									})
								},
							})
						})
					})
				})
				components.ScrollFadeEdge(st.Theme, false, false, 18)
				components.ScrollFadeEdge(st.Theme, true, false, 18)
			})
		})
	})
}

func surfaceSwatch(st *State, token, label string, pick func(theme.Palette) s.Color) {
	ui.Column().Style(
		s.Width(148),
		s.Padding(theme.Space10),
		s.Gap(theme.Space08),
		s.BorderWidth(theme.Rim),
		ui.Animate(motion.ThemeSurface),
		s.Dynamic(func() s.Attr {
			p := st.Theme.Palette.Get()
			m := st.Theme.Controls.Get()
			return s.Of(
				s.Radius(m.Radius),
				s.Background(p.Surface.Inset),
				s.BorderColor(p.Border.Subtle),
			)
		}),
	).Children(func() {
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(36),
			s.Radius(func() float32 { return st.Theme.Controls.Get().InnerRadius }),
			s.BorderWidth(theme.Rim),
			ui.Animate(motion.ThemeSurface),
			s.Dynamic(func() s.Attr {
				p := st.Theme.Palette.Get()
				return s.Of(
					s.Background(pick(p)),
					s.BorderColor(p.Border.Default),
				)
			}),
		)
		ui.Column().Style(s.Gap(1)).Children(func() {
			ui.Text(token).Style(
				s.FontSize(func() float32 { return theme.TextSmall.Size(st.Theme.Settings.Get().UIFontSize) }), s.FontWeight(s.Medium), s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(st.Theme.Palette.Get().Text.Default) }),
			)
			ui.Text(label).Style(
				s.FontSize(func() float32 { return theme.TextCaption.Size(st.Theme.Settings.Get().UIFontSize) }), s.SingleLine(true),
				s.Dynamic(func() s.Attr { return s.TextColor(st.Theme.Palette.Get().Text.Muted) }),
			)
		})
	})
}
