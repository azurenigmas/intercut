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
		s.Gap(theme.Space08),
		ui.Animate(motion.StagedContent(motion.Normal, delay)),
		s.Enter(s.Opacity(0), s.Y(10)),
		s.Exit(s.Opacity(0), s.Y(6)),
	).Children(fn)
}

func appearanceIndex(a theme.Appearance) int {
	if a == theme.Daybreak {
		return 1
	}
	return 0
}

func appearanceSettings(st *State) {
	components.SectionHeader(st.Theme, "外观", "")
	components.InsetWell(st.Theme, func() {
		appIdx := ui.NewSignal(appearanceIndex(st.Theme.Settings.Peek().Appearance))
		ui.Watch(appIdx.Get, func(i, prev int) {
			if i == prev {
				return
			}
			next := theme.Starfield
			if i == 1 {
				next = theme.Daybreak
			}
			st.Theme.SetAppearance(next)
		})
		// Sync back even when a failed save rolls Settings back inside the
		// same reactive flush cycle (where Watch would see next == prev).
		// A nil equal mirrors Effect's run-on-change semantics while still
		// writing from a watch apply, not an owned effect scope.
		ui.WatchFunc(func() int {
			return appearanceIndex(st.Theme.Settings.Get().Appearance)
		}, func(idx, _ int) {
			if idx != appIdx.Peek() {
				appIdx.Set(idx)
			}
		}, nil)
		components.SettingRow(st.Theme, "外观主题", "在深色暗房与暖白晨曦之间切换", func() {
			components.Segmented(st.Theme, appIdx, "外观主题", []components.SegmentItem{
				{Label: "深色", Icon: icons.Moon},
				{Label: "浅色", Icon: icons.Sun},
			}, false, st.sfxTick)
		})

		components.HairlineH(st.Theme)

		components.SettingRow(st.Theme, "强调色", "应用于首页、控件与选中状态", func() {
			components.AccentSwatches(st.Theme, st.sfxTick)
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
			}, false, st.sfxTick)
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
	qualitySelectorNamed(store, "全局清晰度", "自动", func() string { return st.Workspace.Get().Settings.Quality }, func(q string) error {
		ws := st.Workspace.Peek()
		if ws.Settings.Quality == q {
			return nil
		}
		ws.Settings.Quality = q
		return st.storeWorkspace(ws)
	}, st.sfxTick)
}

// qualitySelectorNamed follows changes back from the workspace and rolls the
// chosen segment back when persisting fails, so the control never shows a
// value that was not saved.
func qualitySelectorNamed(store *theme.Store, label, first string, q func() string, apply func(string) error, onApplied ...func()) {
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
		if i == prev || i < 0 || i >= len(values) {
			return
		}
		// Programmatic sync from q already matches the current value.
		if i == indexOf(ui.Untrack(q)) {
			return
		}
		if err := apply(values[i]); err != nil {
			selected.Set(indexOf(ui.Untrack(q)))
			action(err)
			return
		}
		if len(onApplied) > 0 && onApplied[0] != nil {
			onApplied[0]()
		}
	})
	control := components.CompactSegmented(store, selected, label, []components.SegmentItem{{Label: first}, {Label: "低"}, {Label: "中"}, {Label: "高"}})
	if store.Palette.Peek().StageControls {
		control.Style(s.Width(s.Fill))
	}
}

func playbackAndStageSettings(st *State) {
	components.SectionHeader(st.Theme, "播放与舞台", "")
	components.InsetWell(st.Theme, func() {
		components.SettingRow(st.Theme, "默认清晰度", "新连接直播流使用的画质", func() {
			globalQuality(st, st.Theme)
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "剪贴板链接监听", "复制虎牙 / 斗鱼 / 抖音 / B站链接自动识别", func() {
			components.Switch(st.Theme, st.ClipboardWatch, "剪贴板链接监听", st.sfxTick)
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "切换提示", "切换解说时显示短暂的高光", func() {
			components.Switch(st.Theme, st.CutFlash, "切换提示", st.sfxTick)
		})
		components.HairlineH(st.Theme)
		muteNote := "关闭舞台声音"
		if st.SilentMode {
			muteNote = "当前由启动参数强制静音预览"
		}
		components.SettingRow(st.Theme, "静音预览模式", muteNote, func() {
			components.Switch(st.Theme, st.Muted, "静音预览模式", st.sfxTick).Disabled(st.SilentMode)
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "交互音效", "拨档、收藏、建组与开合导播舱时的轻提示音", func() {
			components.Switch(st.Theme, st.SoundFX, "交互音效", st.sfxTick)
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "显示底部操作坞", "显示播放、音量和延迟控件", func() {
			components.Switch(st.Theme, st.AutoDock, "显示底部操作坞", st.sfxTick)
		})
		components.HairlineH(st.Theme)
		components.SettingRow(st.Theme, "显示技术图表", "同步波形、时间差、导播时间轨和响度表", func() {
			components.Switch(st.Theme, st.diagnostics, "显示技术图表", st.sfxTick)
		})
	})
}

func accountSettingsSection(st *State) {
	if st.Accounts == nil {
		return
	}
	components.SectionHeader(st.Theme, "平台账号", "")
	components.InsetWell(st.Theme, func() {
		components.SettingRow(st.Theme, "直播平台登录", "管理虎牙、斗鱼、抖音与 B 站的本机登录状态", func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
				ui.Row().PassThrough(true).Style(s.Align(s.Center), s.Gap(theme.Space06), s.Opacity(0.68)).Children(func() {
					for _, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
						ui.Image(platformIcon(k).SVG()).Style(s.Dynamic(func() s.Attr {
							d := st.Theme.Controls.Get().InlineIcon + theme.Space02
							return s.Of(s.Width(d), s.Height(d))
						}))
					}
				})
				components.Button(st.Theme, components.ButtonOptions{
					Label:   "管理账号",
					OnClick: func() { st.accountsOpen.Set(true) },
				})
			})
		})
	})
}

func guideSettingsSection(st *State) {
	components.SectionHeader(st.Theme, "帮助与指南", "")
	components.InsetWell(st.Theme, func() {
		components.SettingRow(st.Theme, "观赛指南", "重新体验选主播、建组与自动导播流程", func() {
			components.Button(st.Theme, components.ButtonOptions{
				Label:   "重新开始",
				OnClick: func() { st.startTrial(0) },
			})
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
						if st.Accounts != nil {
							settingsGroup(0, func() { accountSettingsSection(st) })
						}
						settingsGroup(40*time.Millisecond, func() { appearanceSettings(st) })
						settingsGroup(80*time.Millisecond, func() { guideSettingsSection(st) })
						settingsGroup(120*time.Millisecond, func() { playbackAndStageSettings(st) })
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
	ink, _ := motion.Intro()

	scrollPage(st.Theme, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space20),
			s.Padding(theme.Space12, 0, theme.Space16, 0),
		).Children(func() {
			// Hero wordmark + tagline + interactive version/update capsule
			ui.Column().Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10),
				ui.Animate(motion.StagedContent(motion.Normal, 0)),
				s.Enter(s.Opacity(0), s.Y(theme.Space08)),
			).Children(func() {
				components.Wordmark(st.Theme, ink).Style(s.Width(240), s.AspectRatio(signatureAspect))
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
					components.Label(st.Theme, "多源智能交叉剪辑观赛播放器", theme.TextBody, false).Style(s.FontWeight(s.Medium))
					components.VersionCapsule(
						st.Theme,
						"版本信息",
						"查看版本信息与软件更新",
						func() string { return versionCapsuleText(st) },
						func() components.BadgeTone { return versionCapsuleTone(st) },
						func() bool { return versionCapsuleDot(st) },
						func() { st.versionOpen.Set(true) },
					)
				})
				ui.Text("将虎牙、斗鱼、抖音与 B 站的多路二路解说在本地完成时轴同步、语音切句与响度平衡，合成为一路连贯自然的“你一句、我一句”沉浸观赛体验。").Style(
					s.MaxWidth(484),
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

			// 2x2 studio capabilities bento grid
			ui.Column().Style(
				s.Width(s.Fill), s.Gap(theme.Space10),
				ui.Animate(motion.StagedContent(motion.Normal, 60*time.Millisecond)),
				s.Enter(s.Opacity(0), s.Y(theme.Space10)),
			).Children(func() {
				for row := 0; row < len(aboutFeatures); row += 2 {
					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Stretch)).Children(func() {
						for col := 0; col < 2 && row+col < len(aboutFeatures); col++ {
							f := aboutFeatures[row+col]
							components.FeatureTile(st.Theme, f.icon, f.title, f.note)
						}
					})
				}
			})

			// Footer platform & local-first strip
			ui.Column().Style(
				s.Width(s.Fill),
				ui.Animate(motion.StagedContent(motion.Normal, 110*time.Millisecond)),
				s.Enter(s.Opacity(0), s.Y(theme.Space08)),
			).Children(func() {
				components.InsetWell(st.Theme, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12)).Children(func() {
						ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
							for _, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
								ui.Image(platformIcon(k).SVG()).Tooltip(platformName(k)).Style(
									s.Opacity(0.85),
									s.Dynamic(func() s.Attr {
										d := st.Theme.Controls.Get().Icon + theme.Space02
										return s.Of(s.Width(d), s.Height(d))
									}),
								)
							}
						})
						components.Label(st.Theme, "纯本地个人观赛工具 · 虎牙 / 斗鱼 / 抖音 / B站直播", theme.TextCaption, true).Style(s.Shrink(1), s.MinWidth(0))
					})
				}).Style(s.Width(s.Fill))
			})
		})
	})
}
