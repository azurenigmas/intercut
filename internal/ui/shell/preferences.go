package shell

import (
	"context"
	"errors"
	"fmt"

	"slices"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type libraryDrag string
type libraryAvatar string
type memberDrag struct{ Group, Key string }
type memberMatch struct{ Group, Key string }
type libraryView struct {
	st       *State
	tab      *ui.Signal[int]
	system   []config.Caster
	personal *ui.Memo[[]config.Caster]
	starred  *ui.Memo[map[string]config.Caster]
	presets  map[string]config.Caster
	selected *ui.Signal[[]string]
	*roomPresence
	scroll [4]*ui.ScrollState
	query  [2]*ui.Signal[string]
	filter [2]*ui.Signal[int]
	online [2]*ui.Signal[bool]
	roster map[string]Preset

	flights      *ui.Signal[map[string]string]
	cancelFlight func()
}

func preferences(ctx context.Context, st *State) {
	v := &libraryView{st: st, selected: ui.NewSignalFunc([]string(nil), nil), roomPresence: newRoomPresence()}
	v.flights = ui.NewSignalFunc(map[string]string{}, nil)
	ui.OnCleanup(func() {
		if v.cancelFlight != nil {
			v.cancelFlight()
		}
	})
	for i := range v.scroll {
		v.scroll[i] = ui.NewScrollState()
	}
	for i := range v.query {
		v.query[i] = ui.NewSignal("")
		v.filter[i] = ui.NewSignal(0)
		v.online[i] = ui.NewSignal(false)
	}
	v.system = st.systemRooms()
	v.presets = roomIndex(v.system)
	v.roster = rosterLookup(st.Roster)
	v.personal = ui.NewMemoFunc(func() []config.Caster { return favorites(st.Workspace.Get()) }, slices.Equal[[]config.Caster])
	v.starred = ui.NewMemoFunc(func() map[string]config.Caster { return roomIndex(v.personal.Get()) }, nil)
	initial := 0
	if st.prefsTab > 0 && st.prefsTab <= 3 {
		initial = st.prefsTab
		st.prefsTab = 0
	} else if len(v.system) > 0 && len(favorites(st.Workspace.Peek())) == 0 {
		initial = 1
	}
	v.tab = ui.NewSignal(initial)
	v.watch(ctx, st, v.rooms)
	sources := func() { v.library(ctx) }
	playbackPrefs := func() {
		components.SectionHeader(st.Theme, "播放偏好", "")
		components.InsetWell(st.Theme, func() {
			ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
				return s.Gap(st.Theme.Controls.Get().Space(theme.Space08))
			})).Children(func() {
				components.SettingRow(st.Theme, "播放延迟", "", func() {
					components.Segmented(st.Theme, st.DelayIndex, "播放延迟档位", []components.SegmentItem{
						{Label: "低延迟 12 秒", Tooltip: delayNotes[0]},
						{Label: "均衡 30 秒", Tooltip: delayNotes[1]},
						{Label: "优先整句 60 秒", Tooltip: delayNotes[2]},
					}, false, st.sfxTick)
				})
				components.Label(st.Theme, func() string { return delayNotes[st.DelayIndex.Get()] }, theme.TextSmall, true)
			})
			components.HairlineH(st.Theme)
			ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
				return s.Gap(st.Theme.Controls.Get().Space(theme.Space08))
			})).Children(func() {
				components.SettingRow(st.Theme, "画面模式", "", func() {
					components.Segmented(st.Theme, st.VisualMode, "画面模式", []components.SegmentItem{{Label: "跟随解说", Icon: icons.Layers}, {Label: "画中画", Icon: icons.PictureInPicture}}, false, st.sfxTick)
				})
				components.Label(st.Theme, func() string {
					if st.VisualMode.Get() == 1 {
						return "官方画面叠加主播镜头"
					}
					return "画面随当前解说切换"
				}, theme.TextSmall, true)
			})
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(theme.Space08)).Children(func() {
		components.Segmented(st.Theme, v.tab, "偏好分类", []components.SegmentItem{{Label: "我的主播"}, {Label: "系统库"}, {Label: "主播组"}, {Label: "播放偏好"}}, true, st.sfxTick)
		ui.Show(func() bool { return len(v.selected.Get()) > 0 && v.tab.Get() != 3 }, func() {
			line(func() {
				components.IconButton(st.Theme, components.IconButtonOptions{Label: "清空选择", Tooltip: "清空选择", Icon: icons.X, OnClick: func() { v.selected.Set(nil) }})
				components.Label(st.Theme, func() string { return fmt.Sprintf("已选 %d 位", len(v.selected.Get())) }, theme.TextSmall, true).ContentTransition(ui.ContentTransition{Numeric: true})
				spacer()
				components.Button(st.Theme, components.ButtonOptions{Label: "新建组", Icon: icons.NewGroup, Kind: components.PrimaryButton, Size: components.CompactButton, Round: true, OnClick: v.createGroup})
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
			ui.DynamicOn(v.tab.Get, func(i int) {
				scrollPageAt(st.Theme, v.scroll[i], func() {
					switch i {
					case 0, 1:
						sources()
					case 2:
						v.groups()
					case 3:
						playbackPrefs()
					}
				})
			})
		})
	})
}

var libraryPlatforms = [...]platform.Kind{"", platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili}

var libraryPlatformItems = func() []components.SegmentItem {
	items := make([]components.SegmentItem, 0, len(libraryPlatforms))
	items = append(items, components.SegmentItem{Label: "全部"})
	for _, k := range libraryPlatforms[1:] {
		name := platformName(k)
		items = append(items, components.SegmentItem{Label: name, Tooltip: name, Icon: platformIcon(k), IconOnly: true})
	}
	return items
}()

func rosterLookup(roster []Preset) map[string]Preset {
	if len(roster) == 0 {
		return nil
	}
	index := make(map[string]Preset, len(roster))
	for _, e := range roster {
		if _, ok := index[e.key]; !ok {
			index[e.key] = e
		}
	}
	return index
}

func roomIndex(rooms []config.Caster) map[string]config.Caster {
	byKey := make(map[string]config.Caster, len(rooms))
	for _, room := range rooms {
		byKey[casterKey(room)] = room
	}
	return byKey
}
func (v *libraryView) rooms() []config.Caster {
	switch v.tab.Get() {
	case 0:
		return v.personal.Get()
	case 1:
		return v.system
	default:
		return nil
	}
}

func action(err error) bool {
	if err != nil {
		ui.Current().Toast(err.Error())
		return false
	}
	return true
}
func line(fn func()) ui.Element {
	return ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space08)).Children(fn)
}
func lineScaled(st *State, fn func()) ui.Element {
	return ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(func() float32 {
		return st.Theme.Controls.Get().Space(theme.Space08)
	})).Children(fn)
}
func spacer() { ui.Box().Style(s.Grow(1)) }
func (v *libraryView) library(ctx context.Context) {
	st := v.st
	i := v.tab.Peek()
	query, filter, online := v.query[i], v.filter[i], v.online[i]
	line(func() {
		components.Label(st.Theme, func() string {
			return fmt.Sprintf("共 %d 位主播", len(v.rooms()))
		}, theme.TextSmall, true).Style(s.FontFeatures("tnum"))
		spacer()
		components.IconButton(st.Theme, components.IconButtonOptions{Label: "仅看直播中", Tooltip: "仅看直播中", Icon: icons.Radio, Selected: online.Get, Kind: components.SubtleButton, Size: components.CompactButton, Round: true, OnClick: func() { online.Set(!online.Peek()) }})
		components.IconButton(st.Theme, components.IconButtonOptions{Label: "刷新开播状态", Tooltip: "刷新开播状态", Icon: icons.Refresh, Size: components.CompactButton, Round: true, OnClick: func() { v.refresh.Set(v.refresh.Peek() + 1) }})
	})
	if v.tab.Peek() == 0 {
		directLinkBar(ctx, st, nil)
	}
	lineScaled(st, func() {
		components.SearchField(st.Theme, query, "搜索主播或房间号")
		components.CompactSegmented(st.Theme, filter, "平台", libraryPlatformItems, st.sfxTick)
	})
	ui.Show(func() bool {
		return len(v.selected.Get()) == 0 && len(st.Workspace.Get().Groups) == 0 && len(v.rooms()) > 0
	}, func() {
		components.Label(st.Theme, "勾选左侧方框选择主播，即可新建主播组", theme.TextCaption, true)
	})
	keys := ui.NewMemoFunc(func() []string {
		rooms := v.rooms()
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		var keys []string
		var f int
		var on bool
		if len(rooms) > 0 {
			keys = make([]string, 0, len(rooms))
			f, on = filter.Get(), online.Get()
		}
		for _, e := range rooms {
			if f != 0 && e.Platform != libraryPlatforms[f] || on && v.status(e) != platform.Online {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(e.Name+" "+e.RoomID), q) {
				continue
			}
			keys = append(keys, casterKey(e))
		}
		return keys
	}, slices.Equal[[]string]).Get
	ui.Show(func() bool { return len(keys()) == 0 }, func() {
		components.Label(st.Theme, func() string {
			if len(v.rooms()) == 0 {
				return "拖入或粘贴直播间链接，导入的主播会保存在这里。"
			}
			if online.Get() {
				for _, e := range v.rooms() {
					if v.presence(casterKey(e)).Get() == platform.Checking {
						return "正在查看哪些主播开播了"
					}
				}
				return "暂未找到直播中的主播，可关闭筛选或刷新状态"
			}
			return "没有匹配的主播"
		}, theme.TextSmall, true)
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space02)).Children(func() {
		ui.For(keys, func(k string) string { return k }, v.room)
	})
}

func (v *libraryView) room(key string) {
	st := v.st
	system := v.tab.Peek() == 1
	// Keep the original profile while an unfavorited row animates out.
	initial := v.presets[key]
	if !system {
		initial = v.starred.Peek()[key]
	}
	var get func() config.Caster
	var expanded *ui.Signal[bool]
	if !system {
		get = func() config.Caster {
			if c, ok := v.starred.Get()[key]; ok {
				return c
			}
			return initial
		}
		expanded = ui.NewSignal(false)
	}
	selected := func() bool { return slices.Contains(v.selected.Get(), key) }
	components.ListRow(st.Theme, selected, func() {
		line(func() {
			components.IconButton(st.Theme, components.IconButtonOptions{Label: "选择 " + initial.Name, IconFunc: func() *ui.SVG {
				if selected() {
					return icons.Check.SVG()
				}
				return nil
			}, Selected: selected, Kind: components.OutlinedButton, Size: components.CompactButton, OnClick: func() {
				keys := slices.Clone(v.selected.Peek())
				if i := slices.Index(keys, key); i >= 0 {
					keys = slices.Delete(keys, i, i+1)
				} else {
					keys = append(keys, key)
				}
				v.selected.Set(keys)
			}}).Tooltip(func() string {
				if selected() {
					return "取消勾选"
				}
				return "勾选以新建主播组"
			})
			ui.Box().PassThrough(true).Style(s.Dynamic(func() s.Attr {
				m := st.Theme.Controls.Get()
				return s.Of(s.Width(m.AvatarSize), s.Height(m.AvatarSize))
			})).Children(func() {
				ui.Show(func() bool { return v.flights.Get()[key] == "" }, func() {
					if system {
						sourceAvatar(st, v.preset(initial), libraryAvatar(key))
						return
					}
					ui.DynamicOn(func() string { room := get(); return avatarGlyph(room.Name, room.IsOfficial) }, func(_ string) { sourceAvatar(st, v.preset(ui.Untrack(get)), libraryAvatar(key)) })
				})
			})
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
				if system {
					components.Label(st.Theme, initial.Name, theme.TextLabel, false).Style(s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium))
					if initial.IsOfficial {
						components.Badge(st.Theme, "官方", components.BadgeAccent)
					}
					return
				}
				components.Label(st.Theme, func() string { return get().Name }, theme.TextLabel, false).Style(s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium))
				ui.Show(func() bool { return get().IsOfficial }, func() { components.Badge(st.Theme, "官方", components.BadgeAccent) })
			})
			if initial.RoomID != "" {
				ui.Show(func() bool { return v.presence(key).Get() == platform.Online }, func() {
					ui.Box().Style(
						s.Overflow(s.Clip),
						s.NoShrink(true),
						ui.Animate(motion.PillReveal),
						s.Enter(s.Width(0), s.Opacity(0), s.Scale(0.76)),
						s.Exit(s.Width(0), s.Opacity(0), s.Scale(0.76)),
					).Children(func() {
						components.Badge(st.Theme, "直播中", components.BadgeSuccess)
					})
				})
			}
			saved := func() bool {
				_, ok := v.starred.Get()[key]
				return ok
			}
			components.FavoriteButton(st.Theme, components.FavoriteButtonOptions{Label: "收藏 " + initial.Name, Active: saved, Size: components.CompactButton, Round: true, OnClick: func() {
				if ui.Untrack(saved) {
					if action(st.unfavoriteRoom(key)) {
						v.selected.Set(slices.DeleteFunc(slices.Clone(v.selected.Peek()), func(k string) bool { return k == key }))
					}
				} else if action(st.saveRooms([]string{key}, false)) {
					st.sfxConfirm()
				}
			}})
			if system {
				return
			}
			components.IconButton(st.Theme, components.IconButtonOptions{Label: "调整 " + initial.Name, Tooltip: "调整 " + initial.Name, Icon: icons.SlidersHorizontal, Size: components.CompactButton, Round: true, Selected: expanded.Get, OnClick: func() { expanded.Set(!expanded.Peek()) }})
		}).Drag(libraryDrag(key))
		if system {
			return
		}
		ui.Show(expanded.Get, func() {
			settingsGroup(0, func() {
				components.InsetWell(st.Theme, func() {
					name := ui.NewSignal(ui.Untrack(get).Name)
					saveName := func() {
						n := strings.TrimSpace(name.Peek())
						if n == "" {
							action(errors.New("请输入主播名称"))
							return
						}
						if n == get().Name {
							return
						}
						if action(st.editRoom(key, func(e *config.Caster) { e.Name = n })) {
							name.Set(n)
							ui.Current().Toast("已保存名称")
						}
					}
					line(func() {
						components.Field(st.Theme, name, "主播名称", saveName)
						components.IconButton(st.Theme, components.IconButtonOptions{Label: "保存名称", Tooltip: "保存名称", Icon: icons.Check, OnClick: saveName})
						components.Button(st.Theme, components.ButtonOptions{Label: "官方源", Selected: func() bool { return get().IsOfficial }, OnClick: func() { action(st.editRoom(key, func(e *config.Caster) { e.IsOfficial = !e.IsOfficial })) }})
					})

				})
			})
		})
	})
}

func presetOf(c config.Caster) Preset {
	p := Preset{Name: c.Name, Platform: c.Platform, Official: c.IsOfficial, key: casterKey(c)}
	if p.Platform == "" {
		if room, err := platform.ParseRoom(c.URL); err == nil {
			p.Platform = room.Platform
		}
	}
	return p
}

func (st *State) preset(c config.Caster) Preset {
	p := presetOf(c)
	for _, e := range st.Roster {
		if e.key == p.key {
			p.bitmap, p.avatarPath = e.bitmap, e.avatarPath
			break
		}
	}
	return p.resolveAvatar()
}

// preset resolves a caster through the snapshot of the roster taken when the
// preferences view mounted, avoiding a roster scan for every row and avatar.
func (v *libraryView) preset(c config.Caster) Preset {
	p := presetOf(c)
	if e, ok := v.roster[p.key]; ok {
		p.bitmap, p.avatarPath = e.bitmap, e.avatarPath
	}
	return p.resolveAvatar()
}

func (v *libraryView) createGroup() {
	keys := v.selected.Peek()
	if len(keys) == 0 || !action(v.st.putGroup(config.Group{Members: keys})) {
		return
	}
	groups := v.st.Workspace.Peek().Groups
	v.scroll[2].ScrollTo(0, 0)
	v.tab.Set(2)
	v.fly(groups[len(groups)-1].ID, keys)
	v.selected.Set(nil)
	v.st.sfxConfirm()
}

func (v *libraryView) groups() {
	st := v.st
	ui.Show(func() bool { return len(st.Workspace.Get().Groups) == 0 }, func() {
		components.Label(st.Theme, "在偏好中勾选主播即可建组", theme.TextSmall, true)
	})
	ui.For(func() []string {
		ids := groupIDs(st)
		slices.Reverse(ids)
		return ids
	}, func(k string) string { return k }, v.group)
}
func groupIDs(st *State) []string {
	var ids []string
	for _, g := range st.Workspace.Get().Groups {
		ids = append(ids, g.ID)
	}
	return ids
}

// Keep a mounted selector in sync when switching between groups with shared members.
func preferenceSelector(store *theme.Store, name string, read func() config.Preference, save func(config.Preference) error, onPick ...func()) ui.Element {
	tiers := []config.Preference{config.Less, config.Normal, config.More}
	current := func() int {
		if i := slices.Index(tiers, read()); i >= 0 {
			return i
		}
		return 1
	}
	selected := ui.NewSignal(ui.Untrack(current))
	ui.Watch(current, func(i, _ int) { selected.Set(i) })
	ui.Watch(selected.Get, func(i, _ int) {
		if old := ui.Untrack(current); old != i && !action(save(tiers[i])) {
			selected.Set(old)
		}
	})
	return components.CompactSegmented(store, selected, "出场偏好 "+name, []components.SegmentItem{{Label: "低"}, {Label: "中"}, {Label: "高"}}, onPick...)
}

func (v *libraryView) group(id string) {
	st := v.st
	expanded, over, editing := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	group := func() config.Group { return groupByID(st.Workspace.Get(), id) }
	add := func(keys []string) {
		g := ui.Untrack(group)
		var added []string
		for _, key := range keys {
			if !slices.Contains(g.Members, key) {
				added = append(added, key)
			}
		}
		g.Members = append(slices.Clone(g.Members), added...)
		if action(st.putGroup(g)) {
			v.fly(id, added)
			v.selected.Set(nil)
		}
	}
	members := func() []string { return group().Members }
	avatar := func(key string) {
		ui.DynamicOn(func() string {
			e, _ := findSource(st.Workspace.Get().Library, key)
			return avatarGlyph(e.Name, e.IsOfficial)
		}, func(_ string) {
			e, _ := findSource(st.Workspace.Peek().Library, key)
			ui.Show(func() bool { return v.flights.Get()[key] == id }, func() {
				sourceAvatar(st, v.preset(e), libraryAvatar(key))
			}, func() { sourceAvatar(st, v.preset(e), memberMatch{id, key}) })
		})
	}
	components.GroupTarget(st.Theme, over.Get, func() {
		line(func() {
			components.IconButton(st.Theme, components.IconButtonOptions{Label: "展开 " + ui.Untrack(group).Name, IconFunc: func() *ui.SVG {
				if expanded.Get() {
					return icons.ChevronDown.SVG()
				}
				return icons.ChevronRight.SVG()
			}, OnClick: func() { expanded.Set(!expanded.Peek()) }}).Label(func() string { return "展开 " + group().Name })

			ui.Show(editing.Get, func() {
				name := ui.NewSignal(ui.Untrack(group).Name)
				submit := func() {
					if !editing.Peek() {
						return
					}
					g := ui.Untrack(group)
					if g.ID == "" {
						return
					}
					next := strings.TrimSpace(name.Peek())
					if next == g.Name {
						editing.Set(false)
						return
					}
					if next == "" {
						action(errors.New("请输入组名"))
						return
					}
					g.Name = next
					if action(st.putGroup(g)) {
						editing.Set(false)
						name.Set(next)
						ui.Current().Toast("已重命名为 " + next)
					}
				}
				components.Field(st.Theme, name, "修改组名", submit).AutoFocus().OnKey(func(e ui.KeyEvent) bool {
					if e.Key == ui.KeyEscape {
						editing.Set(false)
						return true
					}
					return false
				}).OnFocus(func(in bool) {
					if !in && editing.Peek() {
						submit()
					}
				})
			}, func() {
				components.Button(st.Theme, components.ButtonOptions{Label: "重命名 " + ui.Untrack(group).Name, Text: func() string { return group().Name }, Tooltip: "重命名", Kind: components.SubtleButton, OnClick: func() { editing.Set(true) }}).Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip), s.Justify(s.Start))
			})
			components.Label(st.Theme, func() string { return fmt.Sprintf("%d 人", len(members())) }, theme.TextSmall, true).ContentTransition(ui.ContentTransition{Numeric: true})
			ui.Show(func() bool { return len(v.selected.Get()) > 0 }, func() {
				components.IconButton(st.Theme, components.IconButtonOptions{Label: "加入所选", Tooltip: "加入所选", Icon: icons.Plus, OnClick: func() { add(v.selected.Peek()) }})
			})
			components.IconButton(st.Theme, components.IconButtonOptions{Label: "删除组 " + ui.Untrack(group).Name, Tooltip: "删除组", Icon: icons.Trash, OnClick: func() {
				ws := st.Workspace.Peek()
				index := slices.IndexFunc(ws.Groups, func(g config.Group) bool { return g.ID == id })
				if index < 0 {
					return
				}
				g := ws.Groups[index]
				if action(st.deleteGroup(id)) {
					ui.Current().AddToast(ui.Toast{ID: "delete-" + id, Title: "已删除 " + g.Name, Action: "撤销", Timeout: 6 * time.Second, OnAction: func() { action(st.restoreGroup(g, index)) }})
				}
			}}).Label(func() string { return "删除组 " + group().Name })
		})
		ui.Show(expanded.Get, func() {
			multiple := ui.NewMemo(func() bool {
				ws := st.Workspace.Get()
				count := 0
				for _, k := range members() {
					if room, ok := findSource(ws.Library, k); ok && !room.IsOfficial {
						count++
						if count >= 2 {
							return true
						}
					}
				}
				return false
			})
			ui.For(members, func(k string) string { return k }, func(key string) {
				room := func() config.Caster { e, _ := findSource(st.Workspace.Get().Library, key); return e }
				line(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space08), s.Align(s.Center)).Children(func() {
						avatar(key)
						components.Label(st.Theme, func() string { return room().Name }, theme.TextSmall, false).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					}).Style(ui.Animate(motion.Card), s.Cursor(s.CursorGrab)).Drag(memberDrag{id, key}).OnDrop(func(src memberDrag, _ ui.Point) {
						if id != src.Group || key == src.Key {
							return
						}
						g := ui.Untrack(group)
						g.Members = slices.Clone(g.Members)
						from, to := slices.Index(g.Members, src.Key), slices.Index(g.Members, key)
						if from >= 0 && to >= 0 {
							g.Members = slices.Insert(slices.Delete(g.Members, from, from+1), to, src.Key)
							action(st.putGroup(g))
						}
					})
					ui.Show(func() bool { return multiple.Get() && !room().IsOfficial }, func() {
						preferenceSelector(st.Theme, ui.Untrack(room).Name, func() config.Preference { return group().Preferences[key] }, func(p config.Preference) error { return st.setGroupPreference(id, key, p) }, st.sfxTick).Style(s.Dynamic(func() s.Attr { return s.Of(s.Width(12 * st.Theme.Settings.Get().UIFontSize)) }))
					})
					components.IconButton(st.Theme, components.IconButtonOptions{Label: "移出组 " + key, Tooltip: "移出该组", Icon: icons.X, OnClick: func() {
						g := ui.Untrack(group)
						g.Members = slices.DeleteFunc(slices.Clone(g.Members), func(v string) bool { return v == key })
						action(st.putGroup(g))
					}})
				})
			})
		}, func() {
			ui.Show(func() bool { return len(members()) > 0 }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space06), s.Padding(0, theme.Space12)).Children(func() {
					ui.For(func() []string {
						m := members()
						limit := max(2, min(8, (int(st.ViewportWidth.Get())-240)/56))
						return m[:min(limit, len(m))]
					}, func(k string) string { return k }, avatar)
				})
			})
		})
	}).OnDragOver(func(_ libraryDrag, in bool) { over.Set(in) }).OnDrop(func(k libraryDrag, _ ui.Point) { over.Set(false); add([]string{string(k)}) })
}

// A room can belong to several groups. Only its new destination borrows
// the library avatar identity for the span of the shared-element animation.
func (v *libraryView) fly(id string, keys []string) {
	if len(keys) == 0 || ui.Current().Preferences().ReduceMotion {
		return
	}
	if v.cancelFlight != nil {
		v.cancelFlight()
	}
	flights := make(map[string]string, len(keys))
	for _, k := range keys {
		flights[k] = id
	}
	v.flights.Set(flights)
	v.cancelFlight = ui.Current().After(motion.Panel+motion.Normal, func() { v.flights.Set(nil) })
}
