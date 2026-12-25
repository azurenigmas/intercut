package shell

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func dockWidth(st *State) float32 {
	return min(theme.DefaultLayout.DockMaxWidth, max(theme.DefaultLayout.DockMinWidth, float32(st.ViewportWidth.Get())*0.27))
}

// The controls share the remaining video width, including at minimum size.
func compactStage(st *State) bool {
	return float32(st.ViewportWidth.Get()) < dockWidth(st)+theme.DefaultLayout.CompactStageMargin+theme.Space32
}

func directorDock(ctx context.Context, st *State) {
	c := ui.Current()
	ui.Show(func() bool { return !st.InspectorOpen.Get() }, func() {
		pulse := ui.NewAnimated(1, motion.Settle(motion.Normal))
		cancelPulse := func() {}
		ui.OnCleanup(func() { cancelPulse() })
		ui.Watch(st.importFlight.Get, func(key, _ string) {
			cancelPulse()
			if key == "" {
				pulse.Set(1)
				return
			}
			cancelPulse = c.After(motion.Panel, func() { pulse.Set(1.10) })
		})
		components.DockHandle(st.StageTheme, motion.Control, pulse, func() {
			st.setDock(true, true)
		}).Children(func() {
			ui.Icon(icons.PanelRight.SVG()).Style(s.Dynamic(func() s.Attr { sz := st.StageTheme.Controls.Get().InlineIcon; return s.Of(s.Width(sz), s.Height(sz)) }))
			ui.For(func() []string {
				if id := st.exclusiveRoom.Get(); id != "" {
					return []string{id}
				}
				var ids []string
				for _, c := range st.Workspace.Get().Casters {
					if c.Enabled && !c.Muted && (c.URL != "" || c.SamplePath != "") {
						ids = append(ids, c.ID)
					}
				}
				return ids
			}, func(id string) string { return id }, func(id string) { tally(st, id) })
			ui.For(func() []string {
				if k := st.importFlight.Get(); k != "" {
					return []string{k}
				}
				return nil
			}, func(k string) string { return k }, func(k string) {
				ui.Icon(icons.Link.SVG()).PassThrough(true).
					Style(
						s.Position(s.Absolute), s.Top(theme.Space04), s.Left(theme.Space08),
						s.Dynamic(func() s.Attr { sz := st.Theme.Controls.Get().InlineIcon; return s.Of(s.Width(sz), s.Height(sz)) }),
						ui.Animate(motion.Flight(sourceFlight(k), motion.Panel)),
						s.Exit(s.Opacity(0)),
					)
			})
		})
	})

	ui.Show(st.InspectorOpen.Get, func() {
		panel := components.GlassPanel(ui.Column(), st.StageTheme, 0.18).
			Style(
				s.Position(s.Absolute), s.Top(belowCaption(c)), s.Right(theme.Space16),
				s.Bottom(theme.Space16),
				s.Width(func() s.Length { return s.Px(dockWidth(st)) }),
				s.Overflow(s.Clip), s.ZIndex(10),
				s.Dynamic(func() s.Attr {
					return s.Radius(st.StageTheme.Controls.Get().PanelRadius)
				}),
				ui.Animate(motion.DockSurface),
				s.Enter(s.X(theme.Space32), s.Opacity(0)),
				s.Exit(s.X(theme.Space32), s.Opacity(0)),
			)

		panel.Children(func() {
			// Three flat peer views: 0 = 我的主播, 1 = 在线主播, 2 = 主播组.
			view := ui.NewSignal(0)
			linkOpen := ui.NewSignal(false)
			ui.Watch(view.Get, func(next, prev int) {
				if next != prev {
					linkOpen.Set(false)
				}
			})
			ui.Watch(st.nonMatchOnly, func(locked, _ bool) {
				if locked {
					linkOpen.Set(false)
				}
			})
			system := st.systemRooms()
			pages := [2]roomPage{newRoomPage(), newRoomPage()}
			presence := newRoomPresence()
			presence.watch(ctx, st, func() []config.Caster {
				ws := st.Workspace.Get()
				switch view.Get() {
				case 0:
					return favorites(ws)
				case 1:
					return dockRooms(ws, system)
				default:
					members := map[string]bool{}
					for _, g := range ws.Groups {
						for _, key := range g.Members {
							members[key] = true
						}
					}
					var rooms []config.Caster
					for _, c := range ws.Library {
						if members[casterKey(c)] {
							rooms = append(rooms, c)
						}
					}
					return rooms
				}
			})

			// Minimal studio header: Title + live count + Add (+) + Collapse (>)
			ui.Row().Style(
				s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
				s.Padding(theme.Space10, theme.Space12, theme.Space06, theme.Space16), s.Gap(theme.Space08),
			).Children(func() {
				ui.Text("导播舱").Style(
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr {
						sz := st.StageTheme.Settings.Get().UIFontSize
						return s.Of(
							s.FontSize(theme.TextSubhead.Size(sz)),
							s.FixedLineHeight(theme.TextSubhead.LineHeight(sz)),
							s.TextColor(st.StageTheme.Palette.Get().Stage.Text),
						)
					}),
				)
				ui.Show(func() bool { return st.sourceCount() > 0 }, func() {
					rollingSourceCount(st)
				})
				spacer()
				components.IconButton(st.StageTheme, components.IconButtonOptions{
					Label:    "添加链接",
					Tooltip:  "添加直播间链接",
					Icon:     icons.Plus,
					Size:     components.CompactButton,
					Round:    true,
					Selected: linkOpen.Get,
					Disabled: st.nonMatchOnly,
					OnClick:  func() { linkOpen.Set(!linkOpen.Peek()) },
				})
				components.IconButton(st.StageTheme, components.IconButtonOptions{
					Label:   "收起导播舱",
					Tooltip: "收起导播舱 · Ctrl+B",
					Icon:    icons.ChevronRight,
					Size:    components.CompactButton,
					Round:   true,
					OnClick: func() { st.setDock(false, true) },
				})
			})

			// Single unified floating glass pill switcher: 我的 / 在线 / 分组
			myLiveCount := func() string {
				ws := st.Workspace.Get()
				n := 0
				for _, r := range favorites(ws) {
					if _, joined := findSource(ws.Casters, casterKey(r)); !joined && presence.status(r) == platform.Online {
						n++
					}
				}
				if n == 0 {
					return ""
				}
				return strconv.Itoa(n)
			}
			allLiveCount := func() string {
				ws := st.Workspace.Get()
				n := 0
				for _, r := range dockRooms(ws, system) {
					if _, joined := findSource(ws.Casters, casterKey(r)); !joined && presence.status(r) == platform.Online {
						n++
					}
				}
				if n == 0 {
					return ""
				}
				return strconv.Itoa(n)
			}
			ui.Box().Style(
				s.Width(s.Fill), s.NoShrink(true),
				s.Padding(theme.Space02, theme.Space12, theme.Space10, theme.Space12),
			).Children(func() {
				components.GlassSegmented(st.StageTheme, view, "导播舱分类", []components.SegmentItem{
					{Label: "我的主播"},
					{Label: "在线主播"},
					{Label: "主播组"},
				}, []func() string{myLiveCount, allLiveCount, nil}, st.sfxTick)
			})

			// Collapsible inline link-input tray toggled by header '+'
			ui.Show(linkOpen.Get, func() {
				ui.Column().Style(
					s.Width(s.Fill), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						m := st.StageTheme.Controls.Get()
						return s.Of(s.Padding(0, m.Space(theme.Space12), m.Space(theme.Space10), m.Space(theme.Space12)))
					}),
					ui.Animate(motion.Fade),
					s.Enter(s.Opacity(0), s.Y(-theme.Space04)),
					s.Exit(s.Opacity(0)),
				).Children(func() {
					directLinkBarWithDone(ctx, st, nil, true, func(key string) {
						if key != "" {
							linkOpen.Set(false)
							if view.Peek() == 2 {
								view.Set(0)
							}
						}
					})
				})
			})

			components.HairlineH(st.StageTheme)

			ui.Watch(func() int { return len(st.Workspace.Get().Casters) }, func(n, prev int) {
				if n > prev && st.linkInput.Peek() == "" && view.Peek() == 2 {
					view.Set(0)
				}
			})

			ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
				ui.DynamicOn(view.Get, func(i int) {
					ui.Box().Style(
						s.Width(s.Fill), s.Height(s.Fill),
						ui.Animate(motion.PageContent),
						s.Enter(s.Opacity(0), s.Y(theme.Space06)),
						s.Exit(s.Opacity(0)),
					).Children(func() {
						switch i {
						case 2:
							ui.Show(func() bool { return len(st.Workspace.Get().Groups) > 0 }, func() {
								dockScrollPage(st.StageTheme, func() { quickGroups(st, presence, func() { view.Set(0) }) })
							}, func() {
								ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									components.EmptyState(st.StageTheme, components.EmptyStateOptions{
										Icon:        icons.Folder,
										Title:       func() string { return "暂无主播组" },
										ActionLabel: func() string { return "去选主播建组" },
										OnAction: func() {
											target := 0
											if len(st.systemRooms()) > 0 && len(favorites(st.Workspace.Peek())) == 0 {
												target = 1
											}
											st.openPreferences(target)
										},
									})
								})
							})
						default:
							page := pages[i]
							dockRosterView(st, presence, page, i == 1, system, func() { view.Set(1) })
						}
					})
				})
			})
		})
	})
}

func dockScrollPage(store *theme.Store, body func()) {
	dockScrollPageAt(store, ui.NewScrollState(), body)
}

func dockScrollPageAt(store *theme.Store, pos *ui.ScrollState, body func()) {
	pageScrollView().TrackScroll(pos).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space08), s.Padding(theme.Space10, theme.Space12, theme.Space24, theme.Space12)).Children(body)
	})
}

func refreshPresence(st *State, presence *roomPresence) {
	components.IconButton(st.StageTheme, components.IconButtonOptions{
		Label:   "刷新开播状态",
		Tooltip: "刷新开播状态",
		Icon:    icons.Refresh,
		Size:    components.CompactButton,
		Round:   true,
		OnClick: func() { presence.refresh.Update(func(n int) int { return n + 1 }) },
	})
}

type roomPage struct {
	scroll      *ui.ScrollState
	filter      *ui.Signal[int]
	offlineOpen *ui.Signal[bool]
}

func newRoomPage() roomPage {
	return roomPage{
		scroll:      ui.NewScrollState(),
		filter:      ui.NewSignal(0),
		offlineOpen: ui.NewSignal(false),
	}
}

func dockRooms(ws config.Workspace, system []config.Caster) []config.Caster {
	rooms := slices.Clone(favorites(ws))
	seen := roomIndex(rooms)
	for _, c := range system {
		key := casterKey(c)
		if _, ok := seen[key]; !ok {
			seen[key] = c
			rooms = append(rooms, c)
		}
	}
	return rooms
}

func distinctPlatforms(rooms []config.Caster) int {
	seen := map[platform.Kind]bool{}
	for _, r := range rooms {
		if r.Platform != "" {
			seen[r.Platform] = true
		}
	}
	return len(seen)
}

func dockRosterView(st *State, presence *roomPresence, page roomPage, online bool, system []config.Caster, openOnline func()) {
	rooms := ui.NewMemoFunc(func() []config.Caster {
		ws := st.Workspace.Get()
		if online {
			return dockRooms(ws, system)
		}
		return favorites(ws)
	}, slices.Equal[[]config.Caster])
	byKey := ui.NewMemoFunc(func() map[string]config.Caster { return roomIndex(rooms.Get()) }, nil)

	platforms := []platform.Kind{"", platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili}
	items := []components.SegmentItem{{Label: "全部"}}
	for _, k := range platforms[1:] {
		items = append(items, components.SegmentItem{Label: platformName(k), Tooltip: platformName(k), Icon: platformIcon(k), IconOnly: true})
	}

	showFilter := func() bool {
		return online || distinctPlatforms(rooms.Get()) > 1
	}
	showUtilityRow := func() bool {
		return online || len(rooms.Get()) > 0
	}

	liveKeys := ui.NewMemoFunc(func() []string {
		ws := st.Workspace.Get()
		var out []string
		for _, room := range rooms.Get() {
			key := casterKey(room)
			if _, joined := findSource(ws.Casters, key); joined {
				continue
			}
			if f := page.filter.Get(); f != 0 && platforms[f] != room.Platform {
				continue
			}
			if presence.status(room) == platform.Online {
				out = append(out, key)
			}
		}
		return out
	}, slices.Equal[[]string]).Get

	offlineKeys := ui.NewMemoFunc(func() []string {
		if online {
			return nil
		}
		ws := st.Workspace.Get()
		var out []string
		for _, room := range rooms.Get() {
			key := casterKey(room)
			if _, joined := findSource(ws.Casters, key); joined {
				continue
			}
			if f := page.filter.Get(); f != 0 && platforms[f] != room.Platform {
				continue
			}
			if presence.status(room) != platform.Online {
				out = append(out, key)
			}
		}
		return out
	}, slices.Equal[[]string]).Get

	anyChecking := func() bool {
		for _, c := range rooms.Get() {
			if presence.status(c) == platform.Checking {
				return true
			}
		}
		return false
	}

	renderUtilityRow := func() {
		ui.Show(showUtilityRow, func() {
			ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(0, theme.Space04)).Children(func() {
				ui.Show(showFilter, func() {
					components.SoftPills(st.StageTheme, page.filter, "平台", items, nil)
				}, func() {
					// Keep the left side visually anchored with a quiet live-status
					// summary when favorites belong to a single platform.
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
						components.LiveDot(st.StageTheme, func() bool { return len(liveKeys()) > 0 }, func() s.Color {
							p := st.StageTheme.Palette.Get()
							if len(liveKeys()) > 0 {
								return p.Status.Success.Foreground
							}
							return p.Stage.Muted
						})
						components.Label(st.StageTheme, func() string {
							list := rooms.Get()
							total := len(list)
							if anyChecking() {
								return fmt.Sprintf("检测开播 · %d 位收藏", total)
							}
							live := len(liveKeys())
							joined := 0
							ws := st.Workspace.Get()
							for _, r := range list {
								if _, ok := findSource(ws.Casters, casterKey(r)); ok {
									joined++
								}
							}
							if live > 0 {
								return fmt.Sprintf("可加入 %d · 共 %d 位收藏", live, total)
							}
							if joined > 0 {
								return fmt.Sprintf("已在播 %d · 共 %d 位收藏", joined, total)
							}
							return fmt.Sprintf("共 %d 位收藏", total)
						}, theme.TextCaption, true).Style(s.FontFeatures("tnum")).ContentTransition(motion.TextMorph)
					})
				})
				spacer()
				refreshPresence(st, presence)
			})
		})
	}

	renderEmpty := func() {
		icon := icons.Radio
		if !online {
			icon = icons.Heart
		}
		components.EmptyState(st.StageTheme, components.EmptyStateOptions{
			Icon:    icon,
			Loading: func() bool { return (online || len(rooms.Get()) > 0) && anyChecking() },
			Title: func() string {
				if !online && len(rooms.Get()) == 0 {
					return "暂无收藏"
				}
				if anyChecking() {
					return "检测中"
				}
				if page.filter.Get() != 0 {
					return "该平台暂无开播"
				}
				if !online && len(st.Workspace.Get().Casters) > 0 {
					return "收藏均已加入本场"
				}
				return "暂无开播主播"
			},
			ActionLabel: func() string {
				if anyChecking() {
					return ""
				}
				if page.filter.Get() != 0 {
					return "全部平台"
				}
				if !online {
					return "浏览在线"
				}
				return "刷新状态"
			},
			OnAction: func() {
				if page.filter.Peek() != 0 {
					page.filter.Set(0)
					return
				}
				if !online && openOnline != nil {
					openOnline()
					return
				}
				presence.refresh.Update(func(n int) int { return n + 1 })
			},
		})
	}

	// When there are no active casters and no roster rows, vertically center the
	// empty state in the full pane — identical to the Groups tab.
	onlyEmpty := func() bool {
		return len(st.Workspace.Get().Casters) == 0 && len(liveKeys()) == 0 && len(offlineKeys()) == 0
	}

	ui.Show(onlyEmpty, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(showUtilityRow, func() {
				ui.Box().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space10, theme.Space12, 0, theme.Space12)).Children(renderUtilityRow)
			})
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(renderEmpty)
		})
	}, func() {
		dockScrollPageAt(st.StageTheme, page.scroll, func() {
			ui.Show(func() bool { return len(st.Workspace.Get().Casters) > 0 }, func() {
				activeSources(st)
				ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space04, theme.Space04)).Children(func() {
					components.HairlineH(st.StageTheme)
				})
			})
			renderUtilityRow()

			// Online available rooms: click entire row to join instantly.
			ui.Show(func() bool { return len(liveKeys()) > 0 }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space02)).Children(func() {
					ui.For(liveKeys, func(k string) string { return k }, func(key string) {
						room := byKey.Peek()[key]
						hovered := ui.NewSignal(false)
						canHover := func() bool { return hovered.Get() && !st.nonMatchOnly() }
						components.ActionRow(st.StageTheme, components.ActionRowOptions{
							Label:    "本场 " + room.Name,
							Disabled: st.nonMatchOnly,
							OnHover:  hovered.Set,
							OnClick: func() {
								action(st.saveRooms([]string{key}, true))
							},
						}, func() {
							ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Dynamic(func() s.Attr {
								p := st.StageTheme.Palette.Get()
								op := float32(1)
								if p.Dark && st.nonMatchOnly() {
									op = 0.42
								}
								return s.Of(s.Gap(st.StageTheme.Controls.Get().Space(theme.Space10)), s.Opacity(op))
							})).Children(func() {
								ui.Box().PassThrough(true).Style(s.NoShrink(true), s.Opacity(func() float32 {
									if !st.StageTheme.Palette.Get().Dark && st.nonMatchOnly() {
										return 0.62
									}
									return 1
								})).Children(func() {
									sourceAvatar(st, st.preset(room), nil)
								})
								ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
									components.Label(st.StageTheme, func() string { return byKey.Get()[key].Name }, theme.TextLabel, false).Style(s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
										p := st.StageTheme.Palette.Get()
										if !p.Dark && st.nonMatchOnly() {
											return s.TextColor(p.Stage.Muted)
										}
										return s.TextColor(p.Text.Default)
									}))
									ui.Show(func() bool { return byKey.Get()[key].IsOfficial }, func() {
										components.Badge(st.StageTheme, "官方", components.BadgeAccent)
									})
								})
								ui.Box().PassThrough(true).Style(
									s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										m := st.StageTheme.Controls.Get()
										p := st.StageTheme.Palette.Get()
										sz := m.InlineHeight - theme.Space04
										if canHover() {
											return s.Of(s.Width(sz), s.Height(sz), s.Radius(sz/2), s.Background(p.Accent.Hint))
										}
										return s.Of(s.Width(sz), s.Height(sz), s.Radius(sz/2))
									}),
								).Children(func() {
									ui.Show(canHover, func() {
										ui.Icon(icons.Plus.SVG()).Style(s.Dynamic(func() s.Attr {
											sz := st.StageTheme.Controls.Get().InlineIcon
											return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.StageTheme.Palette.Get().Accent.Foreground))
										}))
									}, func() {
										components.StaticDot(st.StageTheme, nil)
									})
								})
							})
						})
					})
				})
			})

			// Offline / checking personal rooms: neatly tucked below when live rooms exist.
			ui.Show(func() bool { return len(offlineKeys()) > 0 }, func() {
				expanded := func() bool {
					return len(liveKeys()) == 0 || page.offlineOpen.Get()
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space02), s.Padding(theme.Space04, 0, 0, 0)).Children(func() {
					offlineHeader := func() {
						ui.Show(func() bool { return len(liveKeys()) > 0 }, func() {
							ui.Icon(func() *ui.SVG {
								if expanded() {
									return icons.ChevronDown.SVG()
								}
								return icons.ChevronRight.SVG()
							}).Style(s.Dynamic(func() s.Attr {
								sz := st.StageTheme.Controls.Get().InlineIcon
								return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.StageTheme.Palette.Get().Stage.Muted))
							}))
						})
						components.Label(st.StageTheme, func() string {
							return fmt.Sprintf("未开播 · %d", len(offlineKeys()))
						}, theme.TextCaption, true).Style(s.FontFeatures("tnum"))
						spacer()
					}
					// When nothing is live the list is always expanded: render a
					// static header instead of a row that looks clickable but does nothing.
					ui.Show(func() bool { return len(liveKeys()) > 0 }, func() {
						components.ActionRow(st.StageTheme, components.ActionRowOptions{
							Label:   "未开播主播",
							OnClick: func() { page.offlineOpen.Set(!page.offlineOpen.Peek()) },
						}, offlineHeader).Style(s.Padding(theme.Space04, theme.Space06))
					}, func() {
						ui.Row().Label("未开播主播").Style(s.Width(s.Fill), s.Align(s.Center), s.Dynamic(func() s.Attr {
							m := st.StageTheme.Controls.Get()
							return s.Of(s.Gap(m.Space(theme.Space10)), s.Padding(m.Space(theme.Space04), m.Space(theme.Space10)))
						})).Children(offlineHeader)
					})

					ui.Show(expanded, func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space02)).Children(func() {
							ui.For(offlineKeys, func(k string) string { return k }, func(key string) {
								room := byKey.Peek()[key]
								components.ActionRow(st.StageTheme, components.ActionRowOptions{
									Label:    "本场 " + room.Name,
									Disabled: func() bool { return true },
								}, func() {
									ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space10), s.Opacity(func() float32 {
										if st.StageTheme.Palette.Get().Dark {
											return 0.42
										}
										return 1
									})).Children(func() {
										ui.Box().PassThrough(true).Style(s.NoShrink(true), s.Opacity(func() float32 {
											if !st.StageTheme.Palette.Get().Dark {
												return 0.58
											}
											return 1
										})).Children(func() {
											sourceAvatar(st, st.preset(room), nil)
										})
										components.Label(st.StageTheme, func() string { return byKey.Get()[key].Name }, theme.TextLabel, false).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium), s.Dynamic(func() s.Attr {
											p := st.StageTheme.Palette.Get()
											if !p.Dark {
												return s.TextColor(p.Stage.Muted)
											}
											return s.TextColor(p.Text.Default)
										}))
									})
									components.Label(st.StageTheme, func() string {
										return [...]string{"状态未知", "检测中", "", "未开播"}[presence.status(room)]
									}, theme.TextCaption, true)
								})
							})
						})
					})
				})
			})

			ui.Show(func() bool { return len(liveKeys()) == 0 && len(offlineKeys()) == 0 }, renderEmpty)
		})
	})
}

func rollingSourceCount(st *State) {
	ui.Row().Style(
		s.Align(s.Center), s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			return s.Height(st.StageTheme.Controls.Get().BadgeHeight)
		}),
	).Children(func() {
		ui.Text(func() string { return strconv.Itoa(st.sourceCount()) }).
			Style(
				s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"), s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					sz := st.StageTheme.Settings.Get().UIFontSize
					return s.Of(
						s.FontSize(theme.TextCaption.Size(sz)),
						s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
						s.TextColor(st.StageTheme.Palette.Get().Accent.Foreground),
					)
				}),
			).
			ContentTransition(motion.RollingNumber)
	})
}

func (st *State) participates(c config.Caster) bool {
	if !c.Enabled || c.Muted || c.IsOfficial || st.nonMatchOnly() {
		return false
	}
	v := statusFor(st, c.ID)
	return !v.Lost && v.Content != content.NonMatch
}

func activeSources(st *State) {
	editing := ui.NewSignal(false)
	multiple := ui.NewMemo(func() bool {
		n := 0
		for _, c := range st.Workspace.Get().Casters {
			if st.participates(c) {
				n++
				if n == 2 {
					return true
				}
			}
		}
		return false
	})
	ui.Watch(multiple.Get, func(ok, _ bool) {
		if !ok {
			editing.Set(false)
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space06)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, theme.Space04)).Children(func() {
			components.Label(st.StageTheme, "本场主播", theme.TextCaption, true).Style(s.FontWeight(s.Medium), s.LetterSpacing(0.6))
			spacer()
			ui.Show(multiple.Get, func() {
				components.IconButton(st.StageTheme, components.IconButtonOptions{Label: "出场偏好", Tooltip: "出场偏好", Icon: icons.SlidersHorizontal, Size: components.CompactButton, Kind: components.SubtleButton, Round: true, Selected: editing.Get, OnClick: func() { editing.Set(!editing.Peek()) }})
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space06)).
			Children(func() {
				ui.For(func() []string {
					if ids := st.sortOrder.Get(); len(ids) > 0 {
						return ids
					}
					return st.sourceOrder()
				}, func(id string) string { return id }, func(id string) {
					caster := func() config.Caster {
						for _, c := range st.Workspace.Get().Casters {
							if c.ID == id {
								return c
							}
						}
						return config.Caster{ID: id}
					}
					sourceCard(st, caster, editing.Get)
				})
			})
	})
}

func sourceCard(st *State, caster func() config.Caster, editing func() bool) {
	c := ui.Current()
	initial := ui.Untrack(caster)
	hovered := ui.NewSignal(false)
	update := func(fn func(*config.Caster)) {
		if err := st.changeCaster(initial.ID, fn); err != nil {
			saveError(c, err)
		}
	}
	isPlaying := func() bool { return st.PlayingSource.Get() == initial.ID }
	ink := func() s.Color { return sourceInk(st, initial.ID) }
	actionOpacity := func(sticky bool) float32 {
		if sticky || hovered.Get() {
			return 1
		}
		return 0.58
	}

	components.StudioCard(st.StageTheme, isPlaying, ink, func() {
		line(func() {
			components.OnAirBar(st.StageTheme, func() bool { return isPlaying() || st.TempFocus.Get() == initial.ID }, ink)
			sourceAvatar(st, st.preset(initial), sourceFlight(casterKey(initial)))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space02)).Children(func() {
				components.Label(st.StageTheme, func() string { return caster().Name }, theme.TextLabel, false).Style(s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium))
				badge := func() string {
					c := caster()
					v := statusFor(st, c.ID)
					if !c.Enabled || c.Muted || v.Lost {
						return ""
					}
					if v.Content == content.NonMatch {
						return "非比赛"
					}
					if v.Content == content.Match && !c.IsOfficial {
						return "比赛二路"
					}
					return ""
				}
				ui.Show(func() bool { return badge() != "" }, func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						components.DynamicBadge(st.StageTheme, badge, func() components.BadgeTone {
							if statusFor(st, initial.ID).Content == content.Match {
								return components.BadgeSuccess
							}
							return components.BadgeNeutral
						})
					})
				}, func() {
					ui.Show(func() bool {
						return casterStatusNotice(st, caster()) != ""
					}, func() {
						statusHint := func() string {
							switch casterStatus(st, caster()) {
							case "待机中":
								return "当前在播源为非比赛画面，待机成员暂缓核验"
							case "同步降级":
								return "直播流正常，但时间轴对齐暂时不稳定"
							case "已断开":
								return "直播流连接已中断，等待自动重连"
							default:
								return ""
							}
						}
						ui.Text(func() string { return casterStatusNotice(st, caster()) }).Tooltip(statusHint).Style(
							s.SingleLine(true),
							s.Dynamic(func() s.Attr {
								p := st.StageTheme.Palette.Get()
								sz := st.StageTheme.Settings.Get().UIFontSize
								col := p.Stage.Muted
								switch casterStatus(st, caster()) {
								case "已断开":
									col = p.Status.Danger.Foreground
								case "同步降级", "同步中":
									col = p.Status.Warning.Foreground
								}
								return s.Of(
									s.FontSize(theme.TextCaption.Size(sz)),
									s.FixedLineHeight(theme.TextCaption.LineHeight(sz)-2),
									s.TextColor(col),
								)
							}),
						).ContentTransition(motion.TextMorph)
					})
				})
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space02), s.NoShrink(true)).Children(func() {
				components.IconButton(st.StageTheme, components.IconButtonOptions{
					Label:    "置顶 " + initial.Name,
					Disabled: st.nonMatchOnly,
					Tooltip:  "置顶",
					Icon:     icons.Pin,
					Size:     components.CompactButton,
					Round:    true,
					Selected: func() bool { return caster().Pinned },
					OnClick:  func() { update(func(c *config.Caster) { c.Pinned = !c.Pinned }) },
				}).Style(s.Opacity(func() float32 { return actionOpacity(caster().Pinned) }))
				components.IconButton(st.StageTheme, components.IconButtonOptions{
					Label:    "静音 " + initial.Name,
					Disabled: func() bool { return st.nonMatchOnly() && (caster().Muted || !caster().Enabled) },
					Size:     components.CompactButton,
					Round:    true,
					Selected: func() bool {
						cur := caster()
						return cur.Muted || !cur.Enabled
					},
					IconFunc: func() *ui.SVG {
						if caster().Muted || !caster().Enabled {
							return icons.VolumeX.SVG()
						}
						return icons.Volume2.SVG()
					},
					OnClick: func() { update(func(c *config.Caster) { c.Muted = c.Enabled && !c.Muted; c.Enabled = true }) },
				}).Tooltip(func() string {
					cur := caster()
					if cur.Muted || !cur.Enabled {
						if st.nonMatchOnly() {
							return "当前单源已静音，正在停止该房间"
						}
						return "取消此主播静音（当前单源已静音）"
					}
					if st.nonMatchOnly() {
						return "静音此主播（单路非比赛直看中，静音后将停止当前房间）"
					}
					return "静音此主播（仅关闭该主播声音）"
				}).Style(s.Opacity(func() float32 {
					cur := caster()
					return actionOpacity(cur.Muted || !cur.Enabled)
				}))
				components.IconButton(st.StageTheme, components.IconButtonOptions{
					Label:   "移除 " + initial.Name,
					Tooltip: "移除",
					Icon:    icons.X,
					Size:    components.CompactButton,
					Round:   true,
					OnClick: func() {
						if err := st.removeCaster(initial.ID); err != nil {
							saveError(c, err)
						}
					},
				}).Style(s.Opacity(func() float32 { return actionOpacity(false) }))
			})
		}).Drag(draggedSource(initial.ID)).OnDragging(func(on bool) {
			if !on {
				st.sortOrder.Set(nil)
			}
		})
		ui.Show(func() bool { return editing() && st.participates(caster()) }, func() {
			preferenceSelector(st.StageTheme, initial.Name, func() config.Preference { return caster().Preference }, func(p config.Preference) error {
				return st.changeCaster(initial.ID, func(c *config.Caster) { c.Preference = p })
			}, st.sfxTick).Style(s.Width(s.Fill), ui.Animate(motion.Control), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)))
		})
		ui.Show(st.diagnostics.Get, func() {
			line(func() {
				waveform(st, initial.ID, false)
				components.Label(st.StageTheme, func() string { return offsetLabel(statusFor(st, initial.ID)) }, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
				spacer()
				components.Label(st.StageTheme, func() string {
					status := statusFor(st, initial.ID)
					f := status.Format
					if f.Height == 0 {
						return ""
					}
					return fmt.Sprintf("%dp %.0ffps · %dk", min(f.Width, f.Height), f.FPS, status.Kbps)
				}, theme.TextCaption, true).Style(s.MinWidth(0), s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
			}).Style(s.Padding(0, theme.Space04, 0, theme.Space12))
		})
	}).OnHover(hovered.Set).OnDragOver(func(src draggedSource, in bool) {
		if in && string(src) != initial.ID {
			_ = st.reorder(string(src), initial.ID, false)
		}
	}).OnDrop(func(src draggedSource, _ ui.Point) {
		defer st.sortOrder.Set(nil)
		action(st.commitOrder(string(src), initial.ID))
	})
}

func casterStatusNotice(st *State, caster config.Caster) string {
	status := casterStatus(st, caster)
	if status == "已同步" {
		return ""
	}
	return status
}

func casterStatus(st *State, caster config.Caster) string {
	switch {
	case !caster.Enabled:
		return "停用"
	case caster.Muted:
		return "已静音"
	}
	for _, status := range st.Status.Get() {
		if status.ID != caster.ID {
			continue
		}
		switch {
		case status.Lost:
			return "已断开"
		case status.Tracking == align.StateDegraded:
			return "同步降级"
		case status.Tracking == align.StateLocked:
			return "已同步"
		default:
			return "同步中"
		}
	}
	if st.nonMatchOnly() {
		return "待机中"
	}
	return "连接中"
}

// knownMembers counts the group members still saved in the library.
func knownMembers(ws config.Workspace, g config.Group) int {
	n := 0
	for _, key := range g.Members {
		if _, ok := findSource(ws.Library, key); ok {
			n++
		}
	}
	return n
}

func quickGroups(st *State, presence *roomPresence, used func()) {
	ui.Show(func() bool { return len(st.Workspace.Get().Groups) > 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space06)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				spacer()
				refreshPresence(st, presence)
			})
			ui.For(func() []string { return groupIDs(st) }, func(id string) string { return id }, func(id string) {
				group := func() config.Group { return groupByID(st.Workspace.Get(), id) }
				members := func() []string { keys, _ := presence.groupMembers(st.Workspace.Get(), id); return keys }
				disabled := func() bool { return len(members()) == 0 }
				components.ActionRow(st.StageTheme, components.ActionRowOptions{
					Label:    ui.Untrack(group).Name,
					Disabled: disabled,
					OnClick: func() {
						if keys := ui.Untrack(members); len(keys) > 0 && action(st.replaceRoster(ui.Untrack(group), keys)) {
							used()
						}
					},
				}, func() {
					ui.Row().Style(s.Gap(theme.Space04), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						ui.For(func() []string { m := group().Members; return m[:min(3, len(m))] }, func(k string) string { return k }, func(k string) {
							room, known := findSource(st.Workspace.Peek().Library, k)
							ui.Box().Style(ui.Animate(motion.Control), s.Opacity(func() float32 {
								if !known || presence.status(room) != platform.Online {
									if !st.StageTheme.Palette.Get().Dark {
										return .52
									}
									return .38
								}
								return 1
							})).Children(func() { sourceAvatar(st, st.preset(room), nil) })
						})
					})
					components.Label(st.StageTheme, func() string { return group().Name }, theme.TextLabel, false).Style(
						s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr {
							p := st.StageTheme.Palette.Get()
							if disabled() {
								if !p.Dark {
									return s.Of(s.Opacity(1), s.TextColor(p.Stage.Muted))
								}
								return s.Of(s.Opacity(0.44), s.TextColor(p.Text.Default))
							}
							return s.Of(s.Opacity(1), s.TextColor(p.Text.Default))
						}),
					)
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space06), s.NoShrink(true)).Children(func() {
						ui.Show(func() bool {
							online, checking := presence.groupMembers(st.Workspace.Get(), id)
							return !checking && len(online) > 0
						}, func() {
							components.StaticDot(st.StageTheme, nil)
						})
						components.Label(st.StageTheme, func() string {
							online, checking := presence.groupMembers(st.Workspace.Get(), id)
							if checking {
								return "检测中"
							}
							return strconv.Itoa(len(online)) + "/" + strconv.Itoa(knownMembers(st.Workspace.Get(), group())) + " 在线"
						}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
					})
				}).Label(func() string { return group().Name }).Tooltip(func() string {
					online, checking := presence.groupMembers(st.Workspace.Get(), id)
					if checking {
						return "正在检测成员开播状态"
					}
					if len(online) == 0 {
						return "当前无成员开播，暂不可加载"
					}
					return "公开开播状态（点击仅加载在线成员进入本场）"
				}).Style(s.Padding(theme.Space08, theme.Space10))
			})
		})
	})
}

type draggedSource string

func (st *State) commitOrder(id, target string) error {
	order := st.sortOrder.Peek()
	if len(order) == 0 {
		return st.reorder(id, target, true)
	}
	ws := st.Workspace.Peek()
	if len(ws.Casters) != len(order) {
		return st.reorder(id, target, true)
	}
	rows := make([]config.Caster, 0, len(order))
	for _, key := range order {
		for _, c := range ws.Casters {
			if c.ID == key {
				rows = append(rows, c)
				break
			}
		}
	}
	if len(rows) != len(ws.Casters) {
		return nil
	}
	ws.Casters = rows
	return st.storeWorkspace(ws)
}

func tally(st *State, id string) {
	el := ui.Box().Style(s.Dynamic(func() s.Attr {
		sz := st.StageTheme.Controls.Get().TallySize
		return s.Of(s.Width(sz), s.Height(sz))
	})).Draw(func(p *ui.Painter, r ui.Rect) {
		v := ui.Untrack(func() live.Status { return statusFor(st, id) })
		pal := st.StageTheme.Palette.Peek()
		col := pal.FamilyOf(ui.Untrack(func() int { return st.hue(id) })).Foreground
		switch {
		case v.Lost:
			alpha := float32(.15)
			if !pal.Dark {
				alpha = .38
			}
			col = col.Alpha(alpha)
		case id == st.PlayingSource.Peek():
			p.Fill(r, col, r.W/2)
			return
		case st.PlayingSource.Peek() != "" && ui.Untrack(st.phase) == phaseLive, v.Tracking == align.StateLocked:
			alpha := float32(.22)
			if !pal.Dark {
				alpha = .48
			}
			col = col.Alpha(alpha)
		case v.Bytes > 0:
			alpha := float32(.52)
			if !pal.Dark {
				alpha = .72
			}
			col = col.Alpha(alpha)
		default:
			pulseDot(p, r.X+r.W/2, r.Y+r.H/2, col, 520)
			return
		}
		p.Fill(r, col, r.W/2)
	})
	ui.Effect(func() { st.Status.Get(); st.PlayingSource.Get(); st.StageTheme.Palette.Get(); el.Repaint() })
}

func platformIcon(k platform.Kind) icons.Name {
	switch k {
	case platform.Bilibili, platform.Huya, platform.Douyu, platform.Douyin:
		return icons.Name(k)
	}
	return ""
}

// sourceAvatar renders a crafted circular broadcaster identity (photo or
// luminous Cosmofi gradient monogram) with a subtle corner platform mark.
func sourceAvatar(st *State, e Preset, id any) {
	store := st.Theme
	if st.Page.Peek() == Stage {
		store = st.StageTheme
	}
	mark := platformIcon(e.Platform)
	el := ui.Box().Style(s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
		m := store.Controls.Get()
		return s.Of(s.Width(m.AvatarSize), s.Height(m.AvatarSize), s.Radius(m.AvatarSize/2), s.TextColor(store.Palette.Get().Text.Heading))
	}))
	if mark != "" {
		el.Tooltip(platformName(e.Platform))
	}
	el.Children(func() {
		monogram := avatarGlyph(e.Name, e.Official)
		ui.Avatar(monogram, e.bitmap).PassThrough(true).Style(s.Width(s.Fill), s.Height(s.Fill), s.FontWeight(s.Semibold), s.Dynamic(func() s.Attr {
			fam := store.Palette.Get().FamilyOf(st.hue(e.key))
			return s.Of(
				s.Radius(store.Controls.Get().AvatarSize/2),
				ui.GradientFill(ui.LinearGradient{
					From:  fam.Surface.Mix(fam.Foreground, 0.16),
					To:    fam.Surface,
					Angle: 145,
				}),
				s.TextColor(fam.Foreground),
				s.BorderWidth(theme.Rim),
				s.BorderColor(fam.Foreground.Alpha(0.28)),
			)
		}))
		if mark != "" {
			ui.Box().PassThrough(true).Style(
				s.Position(s.Absolute), s.Right(-theme.Space02), s.Bottom(-theme.Space02),
				s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					p := store.Palette.Get()
					m := store.Controls.Get()
					d := m.InlineIcon
					bg := p.Surface.Background
					if p.StageControls {
						bg = p.Stage.Canvas
					}
					return s.Of(
						s.Width(d), s.Height(d), s.Radius(d/2),
						s.Background(bg),
					)
				}),
			).Children(func() {
				ui.Image(mark.SVG()).PassThrough(true).Style(s.Dynamic(func() s.Attr {
					sz := store.Controls.Get().InlineIcon - theme.Space04
					return s.Of(s.Width(sz), s.Height(sz))
				}))
			})
		}
	})
	if id != nil {
		el.Style(ui.Animate(motion.RosterFlight(id)), s.Enter(s.Opacity(0), s.Scale(.85)), s.Exit(s.Opacity(0)))
	}
}

func directLinkBar(ctx context.Context, st *State, bindFocus func(func())) {
	directLinkBarWithDone(ctx, st, bindFocus, false, nil)
}

// The display initial never changes the room's director role.
func avatarGlyph(name string, official bool) string {
	if official {
		return "官"
	}
	name = strings.TrimSpace(name)
	if !strings.Contains(name, "非官方") && (strings.HasSuffix(name, "官方比赛") || strings.HasSuffix(name, "官方赛事")) {
		return "官"
	}
	if nick, ok := strings.CutPrefix(name, "解说"); ok && strings.TrimSpace(nick) != "" {
		name = nick
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return "?"
}

func directLinkBarWithDone(ctx context.Context, st *State, bindFocus func(func()), autoFocus bool, onAdded func(string)) {
	c := ui.Current()
	ui.Box().Style(
		s.Width(s.Fill), s.NoShrink(true),
	).Children(func() {
		store := st.StageTheme
		if st.Page.Peek() == Preferences {
			store = st.Theme
		}
		kind := ui.NewMemo(func() platform.Kind {
			rooms := platform.RoomInputs(st.linkInput.Get())
			if len(rooms) > 0 {
				return rooms[0].Room.Platform
			}
			return ""
		})
		components.LinkCapsule(store, components.LinkCapsuleOptions{
			BindFocus: bindFocus, Value: st.linkInput,
			AutoFocus: autoFocus,
			Busy:      st.inputBusy.Get,
			Badge:     func() icons.Name { return platformIcon(kind.Get()) },
			BadgeLabel: func() string {
				if kind.Get() == "" {
					return "直播间链接"
				}
				return platformName(kind.Get())
			},
			Placeholder: "粘贴或拖入直播间链接",
			Label:       "直播间链接",
			OnSubmit: func() {
				if st.linkPending {
					return
				}
				raw := st.linkInput.Peek()
				st.linkPending = true
				st.inputBusy.Set(true)
				submitLinks(c, ctx, st, raw, func(key string) {
					st.linkPending = false
					st.inputBusy.Set(false)
					if key != "" && st.linkInput.Peek() == raw {
						st.linkInput.Set("")
					}
					if onAdded != nil {
						onAdded(key)
					}
				})
			},
		})
	})
}
