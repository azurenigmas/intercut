package shell

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// New revisions are appended. Revision 3 launches straight into the studio
// onboarding theatre for new users (or users who haven't completed v3 yet).
type guideStep struct {
	revision      int
	title, prompt string
}

var guideSteps = []guideStep{
	{3, "发现与收藏", "点亮两颗爱心，把常看的二路解说收进「我的主播」"},
	{3, "编排主播组", "勾选两位解说，点「新建组」直接保存阵容"},
	{3, "推开导播舞台", "点击手写的 Intercut，带着这组解说进入演播室"},
	{3, "智能整句导播", "一句说完，画面与声音自然接力给下一位解说"},
	{3, "随时掌控全场", "在导播舱切换主播组，试试单路静音和多路延迟"},
	{4, "出场偏好", "试试低、中、高三档。每组独立保存，本场调整只影响本场"},
	{5, "非比赛", "仅拉取当前房间。确认恢复比赛后再启动其他房间的核验。"},
	{6, "高能与回看", "导出高能片段或快速回看，延迟导播时可轻按干预"},
}

func (st *State) StartGuideIfNeeded() {
	seen := st.Workspace.Peek().GuideVersion
	if first := slices.IndexFunc(guideSteps, func(step guideStep) bool { return step.revision > seen }); first >= 0 {
		st.startTrial(first)
		st.firstGuide = seen == 0 && !st.Workspace.Peek().AccountIntroSeen
	}
}

func (st *State) startTrial(first int) {
	if first < 0 || first >= len(guideSteps) {
		return
	}
	st.setPage(Home)
	st.firstGuide = false
	st.guide.Set(first)
}

func (st *State) finishGuide() {
	st.guide.Set(-1)
	ws := st.Workspace.Peek()
	showAccounts := st.firstGuide && !ws.AccountIntroSeen && st.Accounts != nil
	st.firstGuide = false
	if latest := guideSteps[len(guideSteps)-1].revision; ws.GuideVersion < latest {
		ws.GuideVersion = latest
		ws.AccountIntroSeen = true
		if err := st.storeWorkspace(ws); err != nil {
			saveError(ui.Current(), err)
		}
	}
	if showAccounts {
		st.accountsOpen.Set(true)
	}
}

// Like Incipit's shell.Trial, real interactions run against an isolated State.
// Nothing here binds a window, resolver, session, or persistence callback.
type guideTrial struct {
	sample   func() [][]byte
	demo     *State
	rooms    []config.Caster
	selected *ui.Signal[[]string]
	first    int
}

func newTrial(st *State) *guideTrial {
	d := NewState(st.Theme.Settings.Peek(), config.Default())
	d.Theme, d.StageTheme = st.Theme, st.StageTheme
	d.muteSfx = true
	roster, _ := bundledRoster()
	trialKeys := []string{"bilibili:23908644", "bilibili:11058609", "douyu:36252"}
	trialRoster := make([]Preset, 0, len(trialKeys))
	for _, key := range trialKeys {
		for _, p := range roster {
			if p.key == key {
				trialRoster = append(trialRoster, p)
				break
			}
		}
	}
	// Seed only the trial rooms so State's own sourceHues allocator assigns
	// distinct, consistent families without exhausting the 6-color pool.
	d.SetRoster(trialRoster)
	t := &guideTrial{demo: d, first: st.guide.Peek(), selected: ui.NewSignalFunc([]string(nil), nil)}
	for _, key := range trialKeys {
		if r, ok := findSource(d.systemRooms(), key); ok {
			t.rooms = append(t.rooms, r)
		}
	}
	return t
}

func guideView(st *State) {
	ui.Show(func() bool { return st.guide.Get() >= 0 }, func() {
		t := newTrial(st)
		if len(t.rooms) != 3 {
			components.Button(st.Theme, components.ButtonOptions{Label: "关闭指南", OnClick: st.finishGuide})
			return
		}
		index := func() int { return max(t.first, st.guide.Get()) }
		last := len(guideSteps) - 1
		total := last - t.first + 1
		advance := func() {
			i := index()
			if i >= last {
				return
			}
			t.demo.Page.Set(Home)
			if i == 3 && len(t.demo.Workspace.Peek().Groups) == 1 {
				if !action(t.demo.putGroup(config.Group{Members: []string{casterKey(t.rooms[1]), casterKey(t.rooms[2])}})) {
					return
				}
			}
			st.guide.Set(i + 1)
		}
		canNext := func() bool {
			ws := t.demo.Workspace.Get()
			switch index() {
			case 0:
				return len(ws.Library) >= 2
			case 1:
				return len(ws.Groups) > 0
			default:
				return true
			}
		}
		statusHint := func() string {
			ws := t.demo.Workspace.Get()
			switch index() {
			case 0:
				if rem := 2 - len(ws.Library); rem > 0 {
					return fmt.Sprintf("再点亮 %d 颗爱心继续", rem)
				}
				return "已收藏 2 位解说"
			case 1:
				if len(ws.Groups) == 0 {
					if rem := 2 - len(t.selected.Get()); rem > 0 {
						return fmt.Sprintf("请勾选 %d 位解说", rem)
					}
					return "点击「新建组」保存阵容"
				}
				return "主播组已就绪"
			case 2:
				return "点击手写签名进入试播"
			case 3:
				return "自动识别语流并无缝切镜"
			case 5:
				return "目标占比按 0.5 : 1 : 2 估算"
			case 6:
				return "比赛恢复后自动开放追加"
			case 7:
				return "延迟导播时快捷键生效"
			default:
				return "可随时在设置中重看指南"
			}
		}

		// Studio onboarding layer shares the single root radial backdrop so
		// opening/closing never causes brightness shifts or duplicate gradients.
		root := ui.Box().Style(
			fullArea,
			ui.Animate(motion.StageView),
			s.Enter(s.Opacity(0), s.Scale(0.985)),
			s.Exit(s.Opacity(0), s.Scale(0.985)),
		)
		root.Children(func() {
			compactH := func() bool {
				h := st.ViewportHeight.Get()
				return h < 560 || (h < 680 && st.Theme.Settings.Get().UIFontSize >= 18)
			}
			narrow := func() bool { return st.ViewportWidth.Get() < 760 }
			ui.Column().Style(
				fullArea, s.Align(s.Center), s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					m := st.Theme.Controls.Get()
					if compactH() {
						return s.Padding(theme.DefaultLayout.Titlebar+theme.Space04, theme.Space16, theme.Space08, theme.Space16)
					}
					topPad := theme.DefaultLayout.Titlebar + m.Space(theme.Space08)
					return s.Padding(topPad+m.Space(theme.Space08), m.Space(theme.Space32), m.Space(theme.Space24), m.Space(theme.Space32))
				}),
			).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill), s.MaxWidth(600), s.Grow(1), s.MinHeight(0),
					s.Align(s.Center),
					s.Dynamic(func() s.Attr {
						m := st.Theme.Controls.Get()
						if compactH() {
							return s.Gap(theme.Space04)
						}
						return s.Gap(m.Space(theme.Space12))
					}),
				).Children(func() {
					// Top brand & step counter bar
					line(func() {
						components.Wordmark(st.Theme, nil).Style(s.Width(76), s.AspectRatio(signatureAspect))
						spacer()
						ui.Text(func() string { return fmt.Sprintf("%02d / %02d", index()-t.first+1, total) }).Style(
							s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr {
								sz := st.Theme.Settings.Get().UIFontSize
								return s.Of(
									s.FontSize(theme.TextCaption.Size(sz)),
									s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
									s.TextColor(st.Theme.Palette.Get().Text.Muted),
								)
							}),
						).ContentTransition(motion.RollingNumber)
						components.Button(st.Theme, components.ButtonOptions{
							Label:   "跳过",
							Kind:    components.SubtleButton,
							Size:    components.CompactButton,
							Round:   true,
							OnClick: st.finishGuide,
						})
					})

					// Segmented capsule progress rail
					ui.Row().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space04)).Children(func() {
						for i := t.first; i <= last; i++ {
							stepIdx := i
							ui.Box().PassThrough(true).Style(
								ui.Animate(motion.StepPill),
								s.Dynamic(func() s.Attr {
									p := st.Theme.Palette.Get()
									cur := index()
									w := theme.Space16
									col := p.Border.Default
									if !p.Dark {
										col = p.Border.Strong.Alpha(0.55)
									}
									if stepIdx == cur {
										w = theme.Space32
										col = p.Accent.Foreground
									} else if stepIdx < cur {
										col = p.Accent.Foreground.Alpha(0.45)
									}
									return s.Of(s.Width(w), s.Height(theme.Space04), s.Radius(theme.Space02), s.Background(col))
								}),
							)
						}
					})

					// Animated step headline & subtitle
					ui.DynamicOn(index, func(i int) {
						ui.Column().Style(
							s.Width(s.Fill), s.Gap(theme.Space04), s.Align(s.Center),
							ui.Animate(motion.PageContent),
							s.Enter(s.Opacity(0), s.Y(theme.Space06)),
							s.Exit(s.Opacity(0), s.Y(-theme.Space04)),
						).Children(func() {
							ui.Text(guideSteps[i].title).Style(
								s.SingleLine(true), s.MaxWidth(s.Fill), s.Ellipsis("…"), s.TextAlign(s.Center), s.FontWeight(s.Semibold),
								ui.Animate(motion.ThemeSurface),
								s.Dynamic(func() s.Attr {
									sz := st.Theme.Settings.Get().UIFontSize
									role := theme.TextDisplay
									if compactH() {
										role = theme.TextHeadline
									}
									return s.Of(
										s.FontSize(role.Size(sz)),
										s.FixedLineHeight(role.LineHeight(sz)),
										s.TextColor(st.Theme.Palette.Get().Text.Heading),
									)
								}),
							)
							ui.Text(guideSteps[i].prompt).Style(
								s.Width(s.Fill), s.MaxWidth(520), s.TextAlign(s.Center),
								ui.Animate(motion.ThemeSurface),
								s.Dynamic(func() s.Attr {
									sz := st.Theme.Settings.Get().UIFontSize
									lines := 2
									if compactH() && sz >= 18 {
										lines = 1
									}
									return s.Of(
										s.MaxLines(lines),
										s.FontSize(theme.TextSmall.Size(sz)),
										s.FixedLineHeight(theme.TextSmall.LineHeight(sz)),
										s.TextColor(st.Theme.Palette.Get().Text.Muted),
									)
								}),
							)
						})
					})

					// Central elevated studio theatre surface
					ui.Box().Style(
						s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						components.ElevatedCard(st.Theme, func() {
							ui.Box().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.DynamicOn(index, func(i int) {
									ui.Box().Style(
										s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
										ui.Animate(motion.PageContent),
										s.Enter(s.Opacity(0), s.Y(theme.Space08)),
										s.Exit(s.Opacity(0), s.Y(-theme.Space06)),
									).Children(func() {
										switch i {
										case 0, 1:
											t.pick(i)
										case 2:
											// Read and validate the silent clip during the preceding step.
											t.sample = sync.OnceValue(trialFrames)
											go t.sample()
											t.signatureStage(advance, compactH, narrow)
										case 3:
											t.preview(compactH, narrow)
										case 4:
											t.controls(compactH)
										case 5:
											t.preferencePreview(compactH)
										case 6:
											t.nonMatchPreview()
										case 7:
											t.replayAndSteer(compactH)
										}
									})
								})
							})
						}).Style(
							s.Width(s.Fill), s.MaxWidth(520), s.Align(s.Center), s.Justify(s.Center),
							s.Dynamic(func() s.Attr {
								m := st.Theme.Controls.Get()
								if compactH() {
									return s.Padding(theme.Space08, theme.Space12)
								}
								return s.Padding(m.Space(theme.Space20), m.Space(theme.Space24))
							}),
						)
					})

					// Bottom navigation & contextual guidance bar
					line(func() {
						components.IconButton(st.Theme, components.IconButtonOptions{
							Label:    "上一步",
							Icon:     icons.ChevronLeft,
							Kind:     components.OutlinedButton,
							Round:    true,
							Disabled: func() bool { return index() == t.first },
							OnClick:  func() { t.demo.Page.Set(Home); st.guide.Set(index() - 1) },
						})
						spacer()
						components.Label(st.Theme, statusHint, theme.TextCaption, true).
							Style(s.Shrink(1), s.MinWidth(0), s.Ellipsis("…"), s.TextAlign(s.Center)).
							ContentTransition(motion.TextMorph)
						spacer()
						ui.Show(func() bool { return index() == last }, func() {
							components.Button(st.Theme, components.ButtonOptions{
								Label:   "开始使用",
								Icon:    icons.Check,
								Round:   true,
								Kind:    components.PrimaryButton,
								OnClick: st.finishGuide,
							})
						}, func() {
							components.Button(st.Theme, components.ButtonOptions{
								Label:        "下一步",
								TrailingIcon: icons.ChevronRight,
								Kind:         components.PrimaryButton,
								Round:        true,
								Disabled:     func() bool { return !canNext() },
								OnClick:      advance,
							})
						})
					})
				})
			})
		})
	})
}

type trialAvatar string

func (t *guideTrial) pick(step int) {
	d := t.demo
	saved := func() bool { return len(d.Workspace.Get().Groups) > 0 }
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space08)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space04)).Children(func() {
			for _, r := range t.rooms[:2] {
				room := r
				k := casterKey(room)
				checked := func() bool {
					if step == 0 {
						_, ok := findSource(d.Workspace.Get().Library, k)
						return ok
					}
					return slices.Contains(t.selected.Get(), k)
				}
				components.ListRow(d.Theme, func() bool {
					return step == 1 && checked()
				}, func() {
					line(func() {
						if step == 1 {
							components.IconButton(d.Theme, components.IconButtonOptions{
								Label: "选择 " + room.Name,
								Kind:  components.OutlinedButton,
								Size:  components.CompactButton,
								IconFunc: func() *ui.SVG {
									if checked() {
										return icons.Check.SVG()
									}
									return nil
								},
								Selected: checked,
								Disabled: saved,
								OnClick: func() {
									a := slices.Clone(t.selected.Peek())
									if n := slices.Index(a, k); n >= 0 {
										a = slices.Delete(a, n, n+1)
									} else {
										a = append(a, k)
									}
									t.selected.Set(a)
								},
							})
						}
						ui.Box().Style(s.Dynamic(func() s.Attr {
							sz := d.Theme.Controls.Get().AvatarSize
							return s.Of(s.Width(sz), s.Height(sz), s.Align(s.Center), s.Justify(s.Center))
						})).Children(func() {
							ui.Show(func() bool { return step == 0 && !checked() || step == 1 && !saved() }, func() {
								sourceAvatar(d, d.preset(room), trialAvatar(k))
							}, func() {
								if step == 0 {
									ui.Icon(icons.Check.SVG()).Style(s.Dynamic(func() s.Attr {
										sz := d.Theme.Controls.Get().Icon
										return s.Of(s.Width(sz), s.Height(sz), s.TextColor(d.Theme.Palette.Get().Accent.Foreground))
									}))
								}
							})
						})
						components.Label(d.Theme, room.Name, theme.TextLabel, false).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(s.Medium))
						components.Badge(d.Theme, "直播中", components.BadgeSuccess)
						if step == 0 {
							components.FavoriteButton(d.Theme, components.FavoriteButtonOptions{
								Label:  "收藏 " + room.Name,
								Active: checked,
								Size:   components.CompactButton,
								Round:  true,
								OnClick: func() {
									if ui.Untrack(checked) {
										_ = d.forgetRoom(k)
									} else {
										_ = d.saveRooms([]string{k}, false)
									}
								},
							})
						}
					})
				})
			}
		})

		// Recessed destination tray receiving Magic Move avatars
		components.InsetWell(d.Theme, func() {
			line(func() {
				components.Label(d.Theme, func() string {
					if step == 0 {
						return "我的主播"
					}
					if saved() {
						return d.Workspace.Get().Groups[0].Name
					}
					return "待建主播组"
				}, theme.TextSmall, false).Style(s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(s.Medium))
				if step == 0 {
					ui.Text(func() string { return fmt.Sprintf("%d / 2", len(d.Workspace.Get().Library)) }).Style(
						s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"), s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							sz := d.Theme.Settings.Get().UIFontSize
							return s.Of(s.FontSize(theme.TextCaption.Size(sz)), s.TextColor(d.Theme.Palette.Get().Text.Muted))
						}),
					).ContentTransition(motion.RollingNumber)
				} else {
					ui.Show(saved, func() {
						components.Badge(d.Theme, "已就绪", components.BadgeAccent)
					})
				}
				spacer()
				ui.Row().Style(s.Align(s.Center), s.NoShrink(true), s.Gap(theme.Space04)).Children(func() {
					for _, r := range t.rooms[:2] {
						room := r
						k := casterKey(room)
						ui.Show(func() bool {
							_, ok := findSource(d.Workspace.Get().Library, k)
							return step == 0 && ok || step == 1 && saved()
						}, func() { sourceAvatar(d, d.preset(room), trialAvatar(k)) })
					}
				})
				if step == 1 {
					ui.Show(func() bool { return !saved() }, func() {
						components.Button(d.Theme, components.ButtonOptions{
							Label:    "新建组",
							Icon:     icons.NewGroup,
							Kind:     components.PrimaryButton,
							Size:     components.CompactButton,
							Round:    true,
							Disabled: func() bool { return len(t.selected.Get()) != 2 },
							OnClick: func() {
								if action(d.putGroup(config.Group{Members: t.selected.Peek()})) {
									action(d.useGroup(d.Workspace.Peek().Groups[0].ID))
								}
							},
						})
					})
				}
			})
		}).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			m := d.Theme.Controls.Get()
			return s.Padding(m.Space(theme.Space08), m.Space(theme.Space12))
		}))
	})
}

func (t *guideTrial) signatureStage(advance func(), compactH, narrow func() bool) {
	d := t.demo
	ink, _ := motion.Intro()
	hover := ui.NewSignal(false)
	box := ui.Box().
		OnHover(hover.Set).
		Style(
			s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if compactH() {
					return s.Height(120)
				}
				return s.Height(156)
			}),
		).
		Draw(func(p *ui.Painter, r ui.Rect) {
			pal := d.Theme.Palette.Peek()
			col := pal.Border.Strong.Alpha(0.55)
			if !pal.Dark {
				col = pal.Border.Strong.Alpha(0.75)
			}
			if hover.Peek() {
				col = pal.Accent.Foreground.Alpha(0.85)
			}
			inset := ui.Rect{X: r.X + theme.Space16, Y: r.Y + theme.Space08, W: r.W - 2*theme.Space16, H: r.H - 2*theme.Space08}
			cornerMarks(p, inset, theme.Space16, col)
		})
	ui.Effect(func() { hover.Get(); d.Theme.Palette.Get(); box.Repaint() })
	box.Children(func() {
		sigW := func() s.Length {
			if narrow() || compactH() {
				return s.Px(min(220, max(168, float32(d.ViewportWidth.Get())*0.38)))
			}
			return s.Px(252)
		}
		components.Signature(d.Theme, ink, "试播主播组", func() bool { return true }, advance).Style(s.Width(sigW), s.AspectRatio(signatureAspect))
	})
}

func (t *guideTrial) preview(compactH, narrow func() bool) {
	c := ui.Current()
	d := t.demo
	// The two halves of the local programme always air in EDL order,
	// independently of the order in which the user checked the rows.
	speakers := t.rooms[:2]
	speaker := ui.NewSignal(speakers[0].ID)
	progressRatio := ui.NewSignal(float32(0))
	sweep, sweepProg := motion.CutSweep()
	if t.sample == nil {
		t.sample = sync.OnceValue(trialFrames)
	}
	frames := t.sample()
	previewW := func() float32 {
		if compactH() {
			return 256
		}
		if narrow() {
			return 304
		}
		return 368
	}
	// Decode one frame ahead. Never publish from the worker or queue stale frames.
	var ahead func() image.Image
	predicted := -1
	decode := func(n int) image.Image { img, _ := jpeg.Decode(bytes.NewReader(frames[n])); return img }
	start := c.Now()
	last := -1
	update := func(now time.Time) {
		n := int(max(0, now.Sub(start))*15/time.Second) % 72
		if ui.Untrack(c.Preferences).ReduceMotion {
			n = n / 36 * 36
		}
		if n == last {
			return
		}
		prevHalf := last / 36
		last = n
		curHalf := n / 36
		speaker.Set(speakers[curHalf].ID)
		progressRatio.Set(float32(n) / 72.0)
		if prevHalf >= 0 && curHalf != prevHalf && !ui.Untrack(c.Preferences).ReduceMotion {
			sweep.Restart()
		}
		if len(frames) > 0 {
			var img image.Image
			if predicted == n {
				img = ahead()
			} else {
				img = decode(n)
			}
			if img != nil {
				d.bitmap.Update(img)
			}
			step := 1
			if ui.Untrack(c.Preferences).ReduceMotion {
				step = 36
			}
			next := (n + step) % len(frames)
			predicted = next
			ahead = sync.OnceValue(func() image.Image { return decode(next) })
			go ahead()
		}
	}
	var cancel func()
	var next func()
	next = func() {
		now := c.Now()
		update(now)
		interval := time.Second/15 + time.Nanosecond
		if ui.Untrack(c.Preferences).ReduceMotion || len(frames) == 0 {
			interval = 2400 * time.Millisecond
		}
		cancel = c.After(interval-now.Sub(start)%interval, next)
	}
	ui.Watch(func() bool { return c.Preferences().ReduceMotion }, func(_, _ bool) { next(); ui.OnCleanup(func() { cancel() }) })
	progress := motion.DirectionalReveal(func() bool { return d.Page.Get() == Stage }, motion.StageEnter, motion.StageExit)
	ui.OnFrame(func(ui.Frame) bool { d.Page.Set(Stage); return false })

	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
		frame := ui.Box().Style(
			s.Width(func() s.Length { return s.Px(previewW()) }), s.AspectRatio(16.0/9), s.Overflow(s.Clip),
			s.BorderWidth(theme.Rim),
			s.Dynamic(func() s.Attr {
				p := d.StageTheme.Palette.Get()
				return s.Of(s.Radius(d.Theme.Controls.Get().PanelRadius), s.BorderColor(p.Stage.Outline))
			}),
		)
		frame.Children(func() {
			stageAperture(d, frame.Size().Get, progress, func() {
				ui.Box().Style(fullArea, s.Align(s.Center), s.Justify(s.Center), s.Background(func() s.Color { return d.StageTheme.Palette.Get().Stage.Canvas })).Children(func() {
					if len(frames) > 0 {
						ui.Image(d.bitmap).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
					} else {
						ui.DynamicOn(speaker.Get, func(id string) {
							ui.Avatar(ui.Untrack(func() string { return sourceName(d, id) }), nil).Style(s.Width(64), s.Height(64), s.Dynamic(func() s.Attr {
								p := d.Theme.Palette.Get().FamilyOf(d.hue(id))
								return s.Of(s.Radius(theme.Space32), s.Background(p.Surface), s.TextColor(p.Foreground))
							}))
						})
					}
					// Optical cut sweep band inside preview monitor
					const bandW float32 = 36
					shutter := ui.Box().PassThrough(true).Style(
						s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(bandW),
						ui.LivePose(func() s.Transform {
							v := sweepProg.Get()
							return s.Transform{X: (ui.Untrack(previewW)+bandW)*v - bandW}
						}),
						ui.LiveOpacity(func() float32 {
							v := sweepProg.Get()
							if v <= 0 || v >= 1 {
								return 0
							}
							return float32(math.Sin(float64(v)*math.Pi)) * 0.55
						}),
					).Draw(func(p *ui.Painter, r ui.Rect) {
						pal := d.StageTheme.Palette.Peek()
						col := sourceInk(d, speaker.Peek())
						edge := pal.Stage.Text
						if !pal.Dark {
							// Video canvas stays dark obsidian in both themes.
							edge = pal.Stage.Highlight
						}
						p.FillGradient(r, ui.LinearGradient{
							Angle: 90,
							Stops: []ui.GradientStop{
								{Color: s.Transparent, At: 0},
								{Color: col.Alpha(0.32), At: 0.72},
								{Color: edge.Alpha(0.75), At: 0.96},
								{Color: s.Transparent, At: 1},
							},
						}, 0)
					})
					ui.Effect(func() { speaker.Get(); d.StageTheme.Palette.Get(); shutter.Repaint() })

					// On-air glass pill matching real stage chrome
					components.GlassPanel(ui.Row(), d.StageTheme, 0.25).Style(
						s.Position(s.Absolute), s.Top(theme.Space08), s.Left(theme.Space08),
						s.Align(s.Center), s.Gap(theme.Space08), s.Padding(theme.Space04, theme.Space12),
						s.Dynamic(func() s.Attr {
							return s.Radius(d.StageTheme.Controls.Get().PillRadius)
						}),
					).Children(func() {
						ui.Box().Style(
							s.Width(theme.Space04), s.Height(theme.Space12), s.Radius(theme.Space02),
							s.Background(func() s.Color { return sourceInk(d, speaker.Get()) }),
							ui.Animate(motion.ColorGlide),
						)
						components.Label(d.StageTheme, func() string {
							for _, r := range speakers {
								if r.ID == speaker.Get() {
									return r.Name
								}
							}
							return ""
						}, theme.TextSmall, false).Style(s.FontWeight(s.Medium)).ContentTransition(motion.TextMorph)
					})
				})
			})
		})

		// Mini dual-speaker cut timeline indicator matching responsive monitor width
		bar := ui.Box().PassThrough(true).Style(
			s.Width(func() s.Length { return s.Px(previewW()) }),
			s.Height(theme.Space08), s.Radius(theme.Space04), s.Overflow(s.Clip),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			pal := d.Theme.Palette.Peek()
			c0 := pal.FamilyOf(ui.Untrack(func() int { return d.hue(speakers[0].ID) })).Foreground
			c1 := pal.FamilyOf(ui.Untrack(func() int { return d.hue(speakers[1].ID) })).Foreground
			half := r.W / 2
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: half - 1, H: r.H}, c0.Alpha(0.32), 0)
			p.Fill(ui.Rect{X: r.X + half + 1, Y: r.Y, W: half - 1, H: r.H}, c1.Alpha(0.32), 0)
			px := r.W * progressRatio.Peek()
			if px <= half {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: px, H: r.H}, c0.Alpha(0.92), 0)
			} else {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: half - 1, H: r.H}, c0.Alpha(0.92), 0)
				p.Fill(ui.Rect{X: r.X + half + 1, Y: r.Y, W: px - half - 1, H: r.H}, c1.Alpha(0.92), 0)
			}
			p.Line(r.X+half, r.Y, r.X+half, r.Y+r.H, 1, pal.Surface.Elevated)
		})
		ui.Effect(func() { progressRatio.Get(); d.Theme.Palette.Get(); bar.Repaint() })

		ui.Row().Style(
			s.Width(s.Fill), s.MaxWidth(440),
			s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space08),
		).Children(func() {
			for idx, sp := range speakers {
				i := idx
				room := sp
				isAir := func() bool { return speaker.Get() == room.ID }
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space04), s.MinWidth(0), s.Shrink(1)).Children(func() {
					components.StaticDot(d.Theme, func() s.Color {
						col := d.Theme.Palette.Get().FamilyOf(d.hue(room.ID)).Foreground
						if isAir() {
							return col
						}
						return col.Alpha(0.45)
					})
					ui.Text(func() string {
						if isAir() {
							return room.Name + " · 在播"
						}
						if i == 0 {
							return room.Name
						}
						return room.Name + " · 接力"
					}).Style(
						s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…"),
						ui.Animate(motion.ThemeSurface),
						s.Dynamic(func() s.Attr {
							p := d.Theme.Palette.Get()
							sz := d.Theme.Settings.Get().UIFontSize
							col := p.Text.Muted
							if isAir() {
								col = p.Text.Default
							}
							return s.Of(
								s.FontSize(theme.TextCaption.Size(sz)),
								s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
								s.TextColor(col),
							)
						}),
					)
				})
			}
		})
	})
}

func (t *guideTrial) preferencePreview(compactH func() bool) {
	d := t.demo
	rooms := t.rooms[:2]
	prefs := [2]*ui.Signal[config.Preference]{
		ui.NewSignal(config.Normal),
		ui.NewSignal(config.Normal),
	}
	share := func(idx int) int {
		w0 := prefs[0].Get().Weight()
		w1 := prefs[1].Get().Weight()
		total := w0 + w1
		if total <= 0 {
			return 50
		}
		if idx == 0 {
			return int(math.Round(w0 * 100 / total))
		}
		return 100 - int(math.Round(w0*100/total))
	}

	ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		m := d.Theme.Controls.Get()
		if compactH() {
			return s.Gap(theme.Space04)
		}
		return s.Gap(m.Space(theme.Space08))
	})).Children(func() {
		for idx, r := range rooms {
			i := idx
			room := r
			components.ListRow(d.Theme, nil, func() {
				line(func() {
					sourceAvatar(d, d.preset(room), trialAvatar(room.ID))
					components.Label(d.Theme, room.Name, theme.TextLabel, false).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(s.Medium))
					components.Label(d.Theme, func() string {
						return fmt.Sprintf("约 %d%%", share(i))
					}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"), s.NoShrink(true)).ContentTransition(motion.RollingNumber)
					preferenceSelector(d.Theme, room.Name, prefs[i].Get, func(p config.Preference) error { prefs[i].Set(p); return nil })
				})
			}).Style(s.Dynamic(func() s.Attr {
				if compactH() {
					return s.Padding(theme.Space04, theme.Space08)
				}
				return s.Of()
			}))
		}

		components.InsetWell(d.Theme, func() {
			bar := ui.Box().PassThrough(true).Style(s.Width(s.Fill), s.Height(theme.Space08), s.Radius(theme.Space04), s.Overflow(s.Clip)).Draw(func(p *ui.Painter, r ui.Rect) {
				pal := d.Theme.Palette.Peek()
				c0 := pal.FamilyOf(ui.Untrack(func() int { return d.hue(rooms[0].ID) })).Foreground
				c1 := pal.FamilyOf(ui.Untrack(func() int { return d.hue(rooms[1].ID) })).Foreground
				w0 := float32(prefs[0].Peek().Weight())
				w1 := float32(prefs[1].Peek().Weight())
				split := r.W * w0 / max(0.01, w0+w1)
				gap := float32(2)
				if split > gap {
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: split - gap/2, H: r.H}, c0.Alpha(0.85), 0)
				}
				if r.W-split > gap {
					p.Fill(ui.Rect{X: r.X + split + gap/2, Y: r.Y, W: r.W - split - gap/2, H: r.H}, c1.Alpha(0.85), 0)
				}
			})
			ui.Effect(func() { prefs[0].Get(); prefs[1].Get(); d.Theme.Palette.Get(); bar.Repaint() })
			ui.Text("选「低」仍有机会出场，实际按发言与安全切点决定。").Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					sz := d.Theme.Settings.Get().UIFontSize
					lines := 2
					if compactH() && sz >= 18 {
						lines = 1
					}
					return s.Of(s.MaxLines(lines), s.FontSize(theme.TextCaption.Size(sz)), s.FixedLineHeight(theme.TextCaption.LineHeight(sz)), s.TextColor(d.Theme.Palette.Get().Text.Muted))
				}),
			)
		}).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			if compactH() {
				return s.Padding(theme.Space08, theme.Space12)
			}
			m := d.Theme.Controls.Get()
			return s.Padding(m.Space(theme.Space08), m.Space(theme.Space12))
		}))
	})
}

func (t *guideTrial) nonMatchPreview() {
	d := t.demo
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space08)).Children(func() {
		for i, room := range t.rooms[:2] {
			isCurrent := i == 0
			components.ListRow(d.Theme, nil, func() {
				line(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space08), s.Opacity(func() float32 {
						if isCurrent {
							return 1
						}
						return 0.62
					})).Children(func() {
						sourceAvatar(d, d.preset(room), trialAvatar(room.ID))
						components.Label(d.Theme, room.Name, theme.TextLabel, false).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(s.Medium))
					})
					if isCurrent {
						components.Badge(d.Theme, "非比赛", components.BadgeNeutral)
						components.Badge(d.Theme, "实时", components.BadgeAccent)
					} else {
						components.Badge(d.Theme, "待机中", components.BadgeNeutral)
					}
				})
			})
		}
		components.InsetWell(d.Theme, func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
				ui.Icon(icons.Info.SVG()).Style(s.NoShrink(true), s.Dynamic(func() s.Attr {
					sz := d.Theme.Controls.Get().InlineIcon
					return s.Of(s.Width(sz), s.Height(sz), s.TextColor(d.Theme.Palette.Get().Icon.Muted))
				}))
				ui.Text("已暂缓追加与剪贴板导入，仍可移除、切组或收藏。").Style(
					s.Grow(1), s.MinWidth(0), s.MaxLines(2),
					s.Dynamic(func() s.Attr {
						sz := d.Theme.Settings.Get().UIFontSize
						return s.Of(s.FontSize(theme.TextCaption.Size(sz)), s.FixedLineHeight(theme.TextCaption.LineHeight(sz)), s.TextColor(d.Theme.Palette.Get().Text.Muted))
					}),
				)
			})
		}).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			m := d.Theme.Controls.Get()
			return s.Padding(m.Space(theme.Space08), m.Space(theme.Space12))
		}))
	})
}

func (t *guideTrial) replayAndSteer(compactH func() bool) {
	d := t.demo
	note := ui.NewSignal("本步仅作演示，不写入文件")
	ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		m := d.Theme.Controls.Get()
		if compactH() {
			return s.Gap(m.Space(theme.Space04))
		}
		return s.Gap(m.Space(theme.Space08))
	})).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
				ui.Icon(icons.Scissors.SVG()).Style(s.NoShrink(true), s.Dynamic(func() s.Attr {
					sz := d.Theme.Controls.Get().InlineIcon
					return s.Of(s.Width(sz), s.Height(sz), s.TextColor(d.Theme.Palette.Get().Icon.Muted))
				}))
				components.Label(d.Theme, "高能与回看", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
			})
			components.Label(d.Theme, "最近 60 秒", theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
		})

		components.HighlightRow(d.Theme, components.HighlightRowOptions{
			Label:    "高能爆发",
			Evidence: "官方高能 · 弹幕共振",
			Age:      "12 秒前",
			Busy:     func() bool { return false },
			OnExport: func() { note.Set("演示预览，未写入文件；正式导出会保存成片目录与同名 ZIP") },
		})

		components.HairlineH(d.Theme)

		shortcuts := []struct {
			key, label, hint string
		}{
			{"F9", "导出高能", "直接导出当前可用高能片段，没有时只提示不改存"},
			{"N", "句末换人", "在当前解说句末切到下一位主播，无安全切点时不硬切"},
			{"1–4", "按住聚焦", "按住临时聚焦对应二路主播，松开后释放，最长 30 秒"},
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Wrap(true), s.Dynamic(func() s.Attr {
			return s.Gap(d.Theme.Controls.Get().Space(theme.Space08))
		})).Children(func() {
			for _, sc := range shortcuts {
				item := sc
				components.Button(d.Theme, components.ButtonOptions{
					Label:   item.label,
					Tooltip: item.hint,
					Keycaps: []string{item.key},
					Kind:    components.SubtleButton,
					Size:    components.CompactButton,
					Round:   true,
					OnClick: func() { note.Set(item.hint) },
				})
			}
		})

		ui.Text(note.Get).Style(
			s.Width(s.Fill), s.MaxLines(2), s.TextAlign(s.Center),
			s.Dynamic(func() s.Attr {
				sz := d.Theme.Settings.Get().UIFontSize
				return s.Of(s.FontSize(theme.TextCaption.Size(sz)), s.FixedLineHeight(theme.TextCaption.LineHeight(sz)), s.TextColor(d.Theme.Palette.Get().Text.Muted))
			}),
		).ContentTransition(motion.TextMorph)
	})
}

func (t *guideTrial) controls(compactH func() bool) {
	d := t.demo
	groups := d.Workspace.Peek().Groups
	if len(groups) < 2 {
		components.Label(d.Theme, "请在导播舱切换主播组并管理静音与延迟", theme.TextSmall, true)
		return
	}
	group := ui.NewSignal(0)
	ui.Watch(group.Get, func(i, _ int) { _ = d.useGroup(groups[i].ID) })
	ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		m := d.Theme.Controls.Get()
		if compactH() {
			return s.Gap(theme.Space04)
		}
		return s.Gap(m.Space(theme.Space08))
	})).Children(func() {
		components.Segmented(d.Theme, group, "试用主播组", []components.SegmentItem{{Label: groups[0].Name}, {Label: groups[1].Name}}, true)
		ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			if compactH() {
				return s.Gap(theme.Space02)
			}
			return s.Gap(theme.Space04)
		})).Children(func() {
			ui.For(func() []config.Caster { return d.Workspace.Get().Casters }, func(r config.Caster) string { return r.ID }, func(r config.Caster) {
				room := r
				muted := func() bool { cur, _ := findSource(d.Workspace.Get().Casters, room.ID); return cur.Muted }
				isFirstActive := func() bool {
					for _, cur := range d.Workspace.Get().Casters {
						if !cur.Muted {
							return cur.ID == room.ID
						}
					}
					return false
				}
				components.ListRow(d.Theme, nil, func() {
					line(func() {
						components.OnAirBar(d.Theme, isFirstActive, func() s.Color { return d.Theme.Palette.Get().FamilyOf(d.hue(room.ID)).Foreground })
						sourceAvatar(d, d.preset(room), trialAvatar(room.ID))
						components.Label(d.Theme, room.Name, theme.TextLabel, false).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(s.Medium))
						components.DynamicBadge(d.Theme, func() string {
							if muted() {
								return "已静音"
							}
							return "听声中"
						}, func() components.BadgeTone {
							if muted() {
								return components.BadgeNeutral
							}
							return components.BadgeSuccess
						})
						components.IconButton(d.Theme, components.IconButtonOptions{
							Label: "静音 " + room.Name,
							Size:  components.CompactButton,
							Round: true,
							IconFunc: func() *ui.SVG {
								if muted() {
									return icons.VolumeX.SVG()
								}
								return icons.Volume2.SVG()
							},
							Selected: muted,
							OnClick:  func() { _ = d.changeCaster(room.ID, func(v *config.Caster) { v.Muted = !v.Muted }) },
						})
					})
				}).Style(s.Dynamic(func() s.Attr {
					if compactH() {
						return s.Padding(theme.Space02, theme.Space08)
					}
					m := d.Theme.Controls.Get()
					return s.Padding(m.Space(theme.Space04), m.Space(theme.Space08))
				}))
			})
		})
		components.HairlineH(d.Theme)
		ui.Column().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
			m := d.Theme.Controls.Get()
			if compactH() {
				return s.Gap(theme.Space04)
			}
			return s.Gap(m.Space(theme.Space08))
		})).Children(func() {
			items := make([]components.SegmentItem, 0, len(DelayOptions))
			for i, n := range DelayOptions {
				items = append(items, components.SegmentItem{Label: fmt.Sprintf("%s %d 秒", delayNames[i], n), Tooltip: delayNotes[i]})
			}
			ui.Show(func() bool { return compactH() && d.Theme.Settings.Get().UIFontSize >= 18 }, func() {
				line(func() {
					components.Label(d.Theme, "播放延迟", theme.TextLabel, false).Style(s.FontWeight(s.Medium), s.NoShrink(true))
					spacer()
					components.Label(d.Theme, func() string { return delayNotes[d.DelayIndex.Get()] }, theme.TextCaption, true).Style(s.Shrink(1), s.MinWidth(0), s.Ellipsis("…"))
				})
				components.Segmented(d.Theme, d.DelayIndex, "播放延迟档位", items, true, d.sfxTick)
			}, func() {
				delaySelector(d, d.Theme)
			})
		})
		ui.Show(func() bool { return !compactH() }, func() {
			components.Label(d.Theme, "舞台中按 Ctrl+B 展开导播舱，顶部加号可添加直播间链接", theme.TextCaption, true).
				Style(s.Width(s.Fill), s.TextAlign(s.Center), s.Ellipsis("…"))
		})
	})
}

// This optional local preview is 4.8 s of the offline cut at 544.082 s.
// It has no sound track and needs neither an audio device nor a subprocess.
func trialFrames() [][]byte {
	data, err := os.ReadFile("data/samples/guide.mjpeg")
	if err != nil {
		return nil
	}
	frames := make([][]byte, 0, 72)
	for len(data) > 0 && len(frames) < 72 {
		n := bytes.Index(data, []byte{0xff, 0xd9})
		if n < 0 {
			return nil
		}
		part := data[:n+2]
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(part))
		if err != nil || cfg.Width != 512 || cfg.Height != 288 {
			return nil
		}
		frames = append(frames, part)
		data = data[n+2:]
	}
	if len(frames) != 72 || len(data) != 0 {
		return nil
	}
	return frames
}
