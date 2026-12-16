package shell

import (
	"context"
	"runtime/debug"
	"time"

	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var fontSizeTiers = [...]float32{12, 14, 16}

func settingsGroup(delay time.Duration, fn func()) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Gap(theme.Space10),
		ui.Animate(motion.StagedContent(motion.Normal, delay)),
		s.Enter(s.Opacity(0), s.Y(10)),
		s.Exit(s.Opacity(0), s.Y(8)),
	).Children(fn)
}

func appearanceSettings(st *State) {
	components.SectionHeader(st.Theme, "外观与材质", "Starfield · Cosmofi")
	components.InsetWell(st.Theme, func() {
		components.SettingRow(st.Theme, "强调色系", "应用于首页、控件与选中状态", func() {
			components.Badge(st.Theme, func() string {
				return st.Theme.Settings.Get().Accent.Label()
			}, components.BadgeAccent)
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Padding(theme.Space02, 0)).Children(func() {
			components.AccentSwatches(st.Theme)
		})

		components.HairlineH(st.Theme)

		fontIdx := ui.NewSignal(fontSizeIndex(st.Theme.Settings.Peek().UIFontSize))
		ui.Watch(fontIdx.Get, func(i, prev int) {
			if i != prev && i >= 0 && i < len(fontSizeTiers) {
				st.Theme.SetUIFontSize(fontSizeTiers[i])
			}
		})
		ui.Watch(func() float32 { return st.Theme.Settings.Get().UIFontSize }, func(sz, _ float32) {
			if idx := fontSizeIndex(sz); idx != fontIdx.Peek() {
				fontIdx.Set(idx)
			}
		})
		components.SettingRow(st.Theme, "界面缩放", "同时调整文字和控件大小", func() {
			components.Segmented(st.Theme, fontIdx, "界面缩放", []components.SegmentItem{
				{Label: "紧凑"},
				{Label: "标准"},
				{Label: "舒适"},
			}, false)
		})
	})
}

func fontSizeIndex(sz float32) int {
	for i, tier := range fontSizeTiers {
		if sz <= tier+0.5 {
			return i
		}
	}
	return 1
}

func globalQuality(st *State, store *theme.Store) {
	qualitySelectorNamed(store, "全局清晰度", "自动", func() string { return st.Workspace.Get().Settings.Quality }, func(q string) {
		ws := st.Workspace.Peek()
		if ws.Settings.Quality == q {
			return
		}
		ws.Settings.Quality = q
		action(st.storeWorkspace(ws))
	})
}

func qualitySelectorNamed(store *theme.Store, label, first string, q func() string, apply func(string)) {
	values := [...]string{"", "low", "medium", "high"}
	indexOf := func(val string) int {
		for i, v := range values {
			if v == val {
				return i
			}
		}
		return 0
	}
	selected := ui.NewSignal(indexOf(ui.Untrack(q)))
	ui.Watch(q, func(val, _ string) {
		if idx := indexOf(val); idx != selected.Peek() {
			selected.Set(idx)
		}
	})
	ui.Watch(selected.Get, func(i, prev int) {
		if i != prev && i >= 0 && i < len(values) {
			apply(values[i])
		}
	})
	components.CompactSegmented(store, selected, label, []components.SegmentItem{{Label: first}, {Label: "低"}, {Label: "中"}, {Label: "高"}}).Style(s.Width(s.Fill))
}
func systemSettings(st *State) {
	components.InsetWell(st.Theme, func() {
		components.Label(st.Theme, "清晰度", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
		globalQuality(st, st.Theme)
	})
	components.InsetWell(st.Theme, func() {
		components.SettingRow(st.Theme, "剪贴板链接监听", "复制虎牙 / 斗鱼 / 抖音 / B站链接自动识别", func() {
			components.Switch(st.Theme, st.ClipboardWatch, "剪贴板链接监听")
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "切换提示", "切换解说时显示短暂的高光", func() {
			components.Switch(st.Theme, st.CutFlash, "切换提示")
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "静音预览模式", "关闭舞台声音", func() {
			components.Switch(st.Theme, st.Muted, "静音预览模式")
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "显示底部操作坞", "显示播放、音量和延迟控件", func() {
			components.Switch(st.Theme, st.AutoDock, "显示底部操作坞")
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "显示技术图表", "同步波形、时间差、导播时间轨和响度表", func() {
			components.Switch(st.Theme, st.diagnostics, "显示技术图表")
		})
	})
}

func sections(ctx context.Context, st *State, nav navigation) {
	c := ui.Current()
	for _, page := range []Page{Settings, Preferences, About} {
		label := [...]string{Settings: "设置", Preferences: "偏好", About: "关于"}[page]
		ui.Show(func() bool {
			return st.guide.Get() < 0 && st.Page.Get() == page && nav.expand.Get() >= motion.SectionEntry
		}, func() {
			ui.Column().Style(fullArea, s.Top(belowCaption(c)), s.Align(s.Center), s.Gap(theme.Space16), s.Padding(0, theme.Space20),
				ui.Animate(motion.PageContent), s.Enter(s.Y(theme.Space16), s.Opacity(0)), s.Exit(s.Opacity(0))).Children(func() {
				width := theme.DefaultLayout.SettingsMaxWidth
				ui.Row().Style(s.Width(s.Fill), s.MaxWidth(width), s.Align(s.Center), s.Gap(theme.Space12), s.NoShrink(true)).Children(func() {
					components.IconButton(st.Theme, components.IconButtonOptions{Label: "返回首页", Icon: icons.ChevronLeft, Round: true, Kind: components.OutlinedButton, OnClick: func() { st.setPage(Home) }})
					components.Label(st.Theme, label, theme.TextHeadline, false).Style(s.FontWeight(s.Semibold))
				})
				ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.MaxWidth(width), s.Overflow(s.Clip)).Children(func() {
					if page == Preferences {
						preferences(ctx, st)
						return
					}
					if page == About {
						aboutView(st)
						return
					}
					scrollPage(st.Theme, func() {
						components.SectionHeader(st.Theme, "入门体验", "")
						components.InsetWell(st.Theme, func() {
							components.SettingRow(st.Theme, "观赛指南", "试用选主播、建组与自动导播", func() {
								components.Button(st.Theme, components.ButtonOptions{Label: "重新开始", OnClick: func() { st.startTrial(0) }})
							})
						})
						if st.Accounts != nil {
							components.InsetWell(st.Theme, func() {
								components.SettingRow(st.Theme, "平台账号", "管理本机的直播平台登录状态", func() {
									components.Button(st.Theme, components.ButtonOptions{Label: "管理账号", OnClick: func() { st.accountsOpen.Set(true) }})
								})
							})
						}
						if st.Updater != nil {
							updateSettings(ctx, st)
						}
						appearanceSettings(st)
						components.SectionHeader(st.Theme, "播放与导入", "")
						systemSettings(st)
					})
				})
			})
		})
	}
}

func scrollPage(store *theme.Store, body func()) {
	scrollPageAt(store, ui.NewScrollState(), body)
}
func scrollPageAt(store *theme.Store, pos *ui.ScrollState, body func()) {
	pageScrollView().TrackScroll(pos).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Padding(theme.Space06, theme.Space10, theme.Space32, theme.Space04)).Children(body)
	})
	components.ScrollFadeEdge(store, true, false, theme.Space16)
}

func buildVersion(st *State) string {
	if st != nil && st.Updater != nil {
		if v := formatVersionTag(st.Updater.CurrentVersion()); v != "" {
			return v
		}
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return "测试版"
}

type aboutFeature struct {
	icon  icons.Name
	title string
	note  string
}

var aboutFeatures = [...]aboutFeature{
	{icons.Clock, "毫秒级多源同步", "自动校准跨平台直播延时差，让多位二路解说始终与赛场同帧。"},
	{icons.Scissors, "智能整句自动导播", "基于本地语音识别与上下文排片，句末自然接力，不抢话、不截断。"},
	{icons.Activity, "广电级平稳响度", "内置前瞻响度均衡与交叉淡化，跨直播间切镜听感顺滑如一。"},
	{icons.Monitor, "纯本地原生体验", "拉流、同步、识别与混音均在本机完成，零转播、硬件加速直出。"},
}

func aboutView(st *State) {
	c := ui.Current()
	ink, _ := motion.Intro()
	taps := 0
	var resetTap func()
	ui.OnCleanup(func() {
		if resetTap != nil {
			resetTap()
		}
	})
	tapVersion := func() {
		if resetTap != nil {
			resetTap()
		}
		taps++
		if taps >= 5 {
			taps = 0
			st.setPage(Specimen)
			return
		}
		resetTap = c.After(2*time.Second, func() {
			taps = 0
			resetTap = nil
		})
	}

	scrollPage(st.Theme, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space20),
			s.Padding(theme.Space16, 0, theme.Space16, 0),
		).Children(func() {
			// Hero wordmark + identity + restrained beta badge
			ui.Column().Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
				ui.Animate(motion.StagedContent(motion.Normal, 0)),
				s.Enter(s.Opacity(0), s.Y(theme.Space08)),
			).Children(func() {
				components.Wordmark(st.Theme, ink).Style(s.Width(240), s.AspectRatio(signatureAspect))
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
					components.Label(st.Theme, "多源智能交叉剪辑观赛播放器", theme.TextBody, false).Style(s.FontWeight(s.Medium))
					components.BadgeButton(st.Theme, "版本信息", buildVersion(st), components.BadgeAccent, tapVersion)
				})
				ui.Text("将虎牙、斗鱼、抖音与 B 站的多路二路解说在本地完成时轴同步、语音切句与响度平衡，合成为一路连贯自然的“你一句、我一句”沉浸观赛体验。").Style(
					s.MaxWidth(468),
					s.TextAlign(s.Center),
					ui.Animate(motion.ThemeSurface),
					s.Dynamic(func() s.Attr {
						sz := st.Theme.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextSmall.Size(sz)),
							s.FixedLineHeight(theme.TextSmall.LineHeight(sz)+4),
							s.TextColor(st.Theme.Palette.Get().Text.Muted),
						)
					}),
				)
			})

			// Core capabilities card
			ui.Column().Style(
				s.Width(s.Fill),
				ui.Animate(motion.StagedContent(motion.Normal, 60*time.Millisecond)),
				s.Enter(s.Opacity(0), s.Y(theme.Space10)),
			).Children(func() {
				components.InsetWell(st.Theme, func() {
					for i, f := range aboutFeatures {
						if i > 0 {
							components.HairlineH(st.Theme)
						}
						feat := f
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space12), s.Padding(theme.Space06, 0)).Children(func() {
							ui.Box().Style(
								s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
								s.Dynamic(func() s.Attr {
									p := st.Theme.Palette.Get()
									m := st.Theme.Controls.Get()
									d := m.InlineHeight + theme.Space04
									return s.Of(
										s.Width(d), s.Height(d), s.Radius(m.Radius),
										s.Background(p.Accent.Hint),
										s.BorderWidth(theme.Rim), s.BorderColor(p.Accent.Foreground.Alpha(0.22)),
									)
								}),
							).Children(func() {
								ui.Icon(feat.icon.SVG()).Style(s.Dynamic(func() s.Attr {
									sz := st.Theme.Controls.Get().RowIcon
									return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.Theme.Palette.Get().Accent.Foreground))
								}))
							})
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space02)).Children(func() {
								components.Label(st.Theme, feat.title, theme.TextLabel, false).Style(s.FontWeight(s.Medium))
								ui.Text(feat.note).Style(
									s.MaxLines(2),
									ui.Animate(motion.ThemeSurface),
									s.Dynamic(func() s.Attr {
										sz := st.Theme.Settings.Get().UIFontSize
										return s.Of(
											s.FontSize(theme.TextSmall.Size(sz)),
											s.FixedLineHeight(theme.TextSmall.LineHeight(sz)+2),
											s.TextColor(st.Theme.Palette.Get().Text.Muted),
										)
									}),
								)
							})
						})
					}
				})
			})

			// Footer platform strip
			ui.Column().Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space08), s.Padding(theme.Space04, 0, 0, 0),
				ui.Animate(motion.StagedContent(motion.Normal, 110*time.Millisecond)),
				s.Enter(s.Opacity(0), s.Y(theme.Space08)),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space16)).Children(func() {
					for _, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
						ui.Image(platformIcon(k).SVG()).Tooltip(platformName(k)).Style(
							s.Opacity(0.82),
							s.Dynamic(func() s.Attr {
								d := st.Theme.Controls.Get().Icon + theme.Space04
								return s.Of(s.Width(d), s.Height(d))
							}),
						)
					}
				})
				components.Label(st.Theme, "纯本地个人观赛工具 · 虎牙 / 斗鱼 / 抖音 / B站直播", theme.TextCaption, true)
			})
		})
	})
}
