package shell

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/kpl"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

const (
	standbyCardCount    = 3
	standbySlideDwell   = 6500 * time.Millisecond
	standbyWheelGuard   = 240 * time.Millisecond
	scheduleRefreshSpan = 5 * time.Minute
)

var standbyCardLabels = []string{"待机", "今日赛程", "近期赛程"}

var beijingZone = time.FixedZone("UTC+8", 8*3600)

// ScheduleSnapshot holds the latest KPL schedule state for Stage standby cards.
type ScheduleSnapshot struct {
	Loading bool
	Board   kpl.Board
	Error   string
}

// ScheduleService fetches KPL fixtures off the UI thread.
type ScheduleService interface {
	Fetch(ctx context.Context, onChange func(ScheduleSnapshot))
}

var weekdayLabels = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func weekdayZH(t time.Time) string {
	return weekdayLabels[t.Weekday()]
}

func formatDayOffsetLabel(day kpl.DaySchedule) string {
	switch {
	case day.Offset == 1:
		return "明天"
	case day.Offset == 2:
		return "后天"
	case !day.Date.IsZero():
		return weekdayZH(day.Date)
	default:
		return "近期"
	}
}

func standbyHasLiveToday(snap ScheduleSnapshot) bool {
	_, ok := snap.Board.LiveMatch()
	return ok
}

func standbyBoardDate(snap ScheduleSnapshot) time.Time {
	if !snap.Board.TodayDate.IsZero() {
		return snap.Board.TodayDate
	}
	return time.Now().In(beijingZone)
}

func standbyEffectiveNow(snap ScheduleSnapshot, tick time.Time) time.Time {
	if !snap.Board.FetchedAt.IsZero() {
		diff := tick.Sub(snap.Board.FetchedAt)
		if diff < -12*time.Hour || diff > 12*time.Hour {
			return snap.Board.FetchedAt
		}
	}
	return tick
}

func teamHueIndex(t kpl.Team) int {
	key := t.ShortName()
	if key == "" {
		key = t.DisplayName()
	}
	return familyIndex("team:" + key)
}

func compactStageTag(stage string) string {
	stage = strings.TrimSpace(stage)
	if stage == "" {
		return ""
	}
	if parts := strings.Split(stage, "·"); len(parts) > 1 {
		if tail := strings.TrimSpace(parts[len(parts)-1]); tail != "" {
			return tail
		}
	}
	return stage
}

func formatCountdownClock(now, target time.Time) string {
	d := target.Sub(now)
	if d <= 0 {
		return "即将开赛"
	}
	totalSec := int(d.Seconds())
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	if days > 0 {
		return fmt.Sprintf("%d天 %02d:%02d:%02d", days, hours, mins, secs)
	}
	return fmt.Sprintf("%02d:%02d:%02d", hours, mins, secs)
}

func formatShortCountdown(now, target time.Time) string {
	d := target.Sub(now)
	if d <= 0 {
		return "即将开赛"
	}
	mins := int(d.Minutes())
	if mins < 1 {
		return "即将开赛"
	}
	if mins < 60 {
		return fmt.Sprintf("%d分钟后", mins)
	}
	hours := mins / 60
	remMin := mins % 60
	if hours < 24 {
		if remMin == 0 {
			return fmt.Sprintf("%d小时后", hours)
		}
		return fmt.Sprintf("%d时%02d分后", hours, remMin)
	}
	return fmt.Sprintf("%d天后", hours/24)
}

// standbyCarousel renders the 3-card Stage standby deck using pure 2D GPU-affine
// kinetic throws (zero 3D projection, zero idle frame polling) and a minimal
// hover-reveal dot indicator beneath the card.
func preloadBoardCrests(b kpl.Board) {
	seen := make(map[string]bool)
	var urls []string
	add := func(m kpl.Match) {
		for _, u := range []string{m.TeamA.Icon, m.TeamB.Icon} {
			if u != "" && !seen[u] {
				seen[u] = true
				urls = append(urls, u)
			}
		}
	}
	for _, m := range b.Today {
		add(m)
	}
	for _, d := range b.EffectiveUpcomingDays() {
		for _, m := range d.Matches {
			add(m)
		}
	}
	for _, m := range b.RecentMatches {
		add(m)
	}
	if b.LastMatch != nil {
		add(*b.LastMatch)
	}
	if len(urls) > 0 {
		netimage.Preload(urls...)
	}
}

func standbyCarousel(ctx context.Context, st *State, dockOpen func() bool, paste, backdrop, primary func()) {
	if st.Schedule == nil {
		backdrop()
		primary()
		return
	}

	c := ui.Current()
	slide := ui.NewSignal(0)
	// travelDir controls the 2D arc throw direction (+1 forward, -1 backward).
	travelDir := 1
	hoverCard := ui.NewSignal(false)
	hoverDots := ui.NewSignal(false)
	// Mouse swipe: each card keeps its own drag state so exiting and entering cards never collide.
	dragging := ui.NewSignal(false)
	nowTick := ui.NewSignal(time.Now().In(beijingZone))
	// Group chips load only members confirmed live, like the dock's group view.
	groupPresence := newRoomPresence()
	groupPresence.watch(ctx, st, func() []config.Caster {
		ws := st.Workspace.Get()
		members := map[string]bool{}
		for _, g := range ws.Groups {
			for _, key := range g.Members {
				members[key] = true
			}
		}
		var rooms []config.Caster
		for _, room := range ws.Library {
			if members[casterKey(room)] {
				rooms = append(rooms, room)
			}
		}
		return rooms
	})

	var cancelRotate func()
	var cancelPoll func()
	var cancelClock func()
	var lastWheel time.Time

	stopRotate := func() {
		if cancelRotate != nil {
			cancelRotate()
			cancelRotate = nil
		}
	}
	stopPoll := func() {
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
	}
	stopClock := func() {
		if cancelClock != nil {
			cancelClock()
			cancelClock = nil
		}
	}

	goToSlide := func(target int) {
		target = ((target % standbyCardCount) + standbyCardCount) % standbyCardCount
		cur := slide.Peek()
		if target == cur {
			return
		}
		// Pick shortest circular direction for natural arc throw.
		diff := (target - cur + standbyCardCount) % standbyCardCount
		if diff == 1 {
			travelDir = 1
		} else {
			travelDir = -1
		}
		slide.Set(target)
	}

	stepSlide := func(dir int) {
		if dir == 0 {
			return
		}
		if dir > 0 {
			travelDir = 1
		} else {
			travelDir = -1
		}
		next := ((slide.Peek()+dir)%standbyCardCount + standbyCardCount) % standbyCardCount
		slide.Set(next)
	}

	refreshSchedule := func() {
		if st.Schedule == nil {
			return
		}
		st.Schedule.Fetch(ctx, func(next ScheduleSnapshot) {
			if (next.Loading || next.Error != "") && next.Board.FetchedAt.IsZero() {
				prev := st.scheduleState.Peek()
				if !prev.Board.FetchedAt.IsZero() {
					next.Board = prev.Board
				}
			}
			st.scheduleState.Set(next)
			preloadBoardCrests(next.Board)
		})
	}

	if prev := st.scheduleState.Peek(); !prev.Loading && (prev.Board.FetchedAt.IsZero() || time.Since(prev.Board.FetchedAt) >= scheduleRefreshSpan) {
		refreshSchedule()
	}

	var schedulePoll func()
	schedulePoll = func() {
		stopPoll()
		cancelPoll = c.After(scheduleRefreshSpan, func() {
			cancelPoll = nil
			if st.Page.Peek() == Stage && ui.Untrack(st.stageIdle) {
				refreshSchedule()
			}
			schedulePoll()
		})
	}
	schedulePoll()

	// Lightweight minute/countdown tick (every 15s keeps countdowns fresh with near-zero wakeups).
	var clockLoop func()
	clockLoop = func() {
		stopClock()
		cancelClock = c.After(15*time.Second, func() {
			cancelClock = nil
			if st.Page.Peek() == Stage && ui.Untrack(st.stageIdle) {
				nowTick.Set(time.Now().In(beijingZone))
			}
			clockLoop()
		})
	}
	clockLoop()

	ui.OnCleanup(func() {
		stopRotate()
		stopPoll()
		stopClock()
	})

	stageAvailW := func() float32 {
		w := float32(st.ViewportWidth.Get())
		if dockOpen() && !st.FullScreen.Get() {
			w -= dockWidth(st) + 2*theme.Space16
		}
		return max(260, w)
	}

	narrow := func() bool {
		return stageAvailW() < 700
	}

	compactH := func() bool {
		return st.ViewportHeight.Get() < 560
	}

	cardWidth := func() float32 {
		aw := stageAvailW()
		if aw >= 980 {
			return min(680, max(560, aw*0.54))
		}
		if aw >= 700 {
			return min(620, aw-56)
		}
		return max(296, aw-32)
	}

	deckVisible := func() bool {
		return !(dockOpen() && compactStage(st))
	}

	// Hovering either the card or the bottom dot strip pauses rotation immediately.
	// Watching, opening the dock, dragging, or clipboard offers also halt rotation.
	canRotate := func() bool {
		return st.Page.Get() == Stage &&
			st.stageIdle() &&
			!dockOpen() &&
			!st.dragOver.Get() &&
			st.offer.Get().key == "" &&
			!dragging.Get() &&
			!hoverCard.Get() &&
			!hoverDots.Get()
	}

	// Snap back to Slide 0 (drop/paste entry) when dragging a link or receiving a clipboard offer.
	ui.Watch(func() bool {
		return st.dragOver.Get() || st.offer.Get().key != ""
	}, func(snap, _ bool) {
		if snap && slide.Peek() != 0 {
			goToSlide(0)
		}
	})

	armRotate := func(active bool) {
		stopRotate()
		if !active {
			return
		}
		cancelRotate = c.After(standbySlideDwell, func() {
			cancelRotate = nil
			if ui.Untrack(canRotate) {
				stepSlide(1)
			}
		})
	}

	type rotateKey struct {
		active bool
		index  int
	}
	ui.Watch(func() rotateKey {
		return rotateKey{active: canRotate(), index: slide.Get()}
	}, func(next, _ rotateKey) {
		armRotate(next.active)
	})
	// ui.Watch only fires on subsequent changes; arm immediately when Stage mounts idle.
	armRotate(ui.Untrack(canRotate))

	ui.Shortcut(0, ui.KeyLeft, func() {
		if st.stageShortcutAllowed(c) && ui.Untrack(st.stageIdle) && !st.InspectorOpen.Peek() {
			stepSlide(-1)
		}
	})
	ui.Shortcut(0, ui.KeyRight, func() {
		if st.stageShortcutAllowed(c) && ui.Untrack(st.stageIdle) && !st.InspectorOpen.Peek() {
			stepSlide(1)
		}
	})

	ui.Show(deckVisible, func() {
		ui.Column().
			PassThrough(true).
			Style(
				fullArea,
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					if compactH() {
						return s.Of(s.Gap(theme.Space06), s.Padding(theme.Space32+theme.Space12, 0, theme.Space32+theme.Space10, 0))
					}
					return s.Of(s.Gap(theme.Space10), s.Padding(theme.Space32, 0, theme.Space32, 0))
				}),
			).
			Children(func() {
				// Active card container with stacked-card lip and mouse-wheel flipping.
				ui.Column().
					OnHover(hoverCard.Set).
					OnScroll(func(ev ui.ScrollEvent) bool {
						if !ui.Untrack(st.stageIdle) || st.dragOver.Peek() || ev.Momentum {
							return false
						}
						delta := ev.DY
						if math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY)) {
							delta = ev.DX
						}
						if math.Abs(float64(delta)) < 4 {
							return false
						}
						now := c.Now()
						if !lastWheel.IsZero() && now.Sub(lastWheel) < standbyWheelGuard {
							return true
						}
						lastWheel = now
						if delta > 0 {
							stepSlide(1)
						} else {
							stepSlide(-1)
						}
						return true
					}).
					Style(
						s.Align(s.Center),
						s.Dynamic(func() s.Attr { return s.Width(cardWidth()) }),
					).
					Children(func() {
						ui.Box().Style(s.Width(s.Fill), s.Direction(s.Stacked), s.Align(s.Center), s.Justify(s.Center), ui.Animate(motion.DeckHeight)).Children(func() {
							ui.DynamicOn(slide.Get, func(idx int) {
								dir := float32(travelDir)
								reduceNow := func() bool { return c.Preferences().ReduceMotion }
								enterAttr := s.Of(s.Opacity(0), s.X(dir*118), s.Y(16), s.Rotate(dir*3.6), s.Scale(0.94))
								exitAttr := s.Of(s.Opacity(0), s.X(-dir*108), s.Y(14), s.Rotate(-dir*3.4), s.Scale(0.94))
								if ui.Untrack(reduceNow) {
									enterAttr = s.Opacity(0)
									exitAttr = s.Opacity(0)
								}
								dragOffset := ui.NewSignal(ui.Point{})
								dragShown := ui.NewSignal(ui.Point{})
								flip := 0
								effNow := func() time.Time { return standbyEffectiveNow(st.scheduleState.Get(), nowTick.Get()) }
								ui.Box().Style(
									s.Width(s.Fill),
									ui.Animate(motion.StandbyCardThrow),
									s.Enter(enterAttr),
									s.Exit(exitAttr),
								).Children(func() {
									ui.Box().
										Draggable(dragOffset, ui.DraggableOptions{
											Axis:     s.Horizontal,
											Dragging: dragging,
											Shown:    dragShown,
											// Snap sees where the throw would carry the card. Past 15% of card width
											// it commits the flip and holds the exiting offset; otherwise it springs back.
											Snap: func(p ui.Point) ui.Point {
												flip = 0
												if st.Page.Peek() == Stage && ui.Untrack(st.stageIdle) && !st.dragOver.Peek() &&
													math.Abs(float64(p.X)) > float64(ui.Untrack(cardWidth))*0.15 {
													if p.X < 0 {
														flip = 1
													} else {
														flip = -1
													}
													return ui.Point{X: p.X}
												}
												return ui.Point{}
											},
											OnDragEnd: func(ui.Point) {
												if d := flip; d != 0 {
													flip = 0
													stepSlide(d)
												}
											},
										}).
										Style(
											s.Width(s.Fill),
											ui.LivePose(func() s.Transform {
												if reduceNow() {
													return s.Transform{}
												}
												dx := dragShown.Get().X
												if dx == 0 {
													return s.Transform{}
												}
												w := float32(cardWidth())
												if w <= 0 {
													w = 420
												}
												rot := max(-3.2, min(3.2, dx/w*3.0))
												return s.Transform{Rotate: rot}
											}),
										).
										Children(func() {
											switch idx {
											case 0:
												standbyHubCard(st, groupPresence, narrow, effNow, paste, goToSlide)
											case 1:
												standbyTodayCard(st, narrow, effNow)
											default:
												standbyUpcomingCard(st, narrow, effNow)
											}
										})
								})
							})
						})
					})

				// Minimal floating dot indicator; prev/next arrows reveal only on hover.
				ui.Show(func() bool { return st.pasteHint.Get() == "" && !st.dragOver.Get() }, func() {
					components.DeckDots(
						st.StageTheme,
						standbyCardLabels,
						slide.Get,
						hoverDots.Set,
						goToSlide,
						stepSlide,
					)
				})
			})
	}, func() {
		monitorStatus(st)
	})
}

// --- Shared Standby Typography & Helpers ---

func inkStage(p theme.Palette) s.Color { return p.Stage.Text }

func inkQuiet(p theme.Palette) s.Color { return p.Stage.Muted }

func inkLive(p theme.Palette) s.Color { return p.Accent.Foreground }

func slateText[T ui.StringValue](store *theme.Store, text T, size theme.TextSize, ink func(theme.Palette) s.Color) ui.Element {
	return ui.Text(text).Style(s.SingleLine(true), ui.Animate(motion.ThemeSurface), s.Dynamic(func() s.Attr {
		sz := store.Settings.Get().UIFontSize
		return s.Of(
			s.FontSize(size.Size(sz)),
			s.FixedLineHeight(size.LineHeight(sz)),
			s.TextColor(ink(store.Palette.Get())),
		)
	}))
}

func slateFigure[T ui.StringValue](store *theme.Store, text T, size theme.TextSize, ink func(theme.Palette) s.Color) ui.Element {
	return slateText(store, text, size, ink).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"), s.FontWeight(s.Semibold))
}

func dotJoin(parts ...string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func fixtureKey(m kpl.Match) string {
	return fmt.Sprintf("%s:%s:%d:%d:%d", m.ID, m.Start.Format("0102-1504"), m.Status, m.TeamA.Score, m.TeamB.Score)
}

func fixtureLabel(m kpl.Match) string {
	return m.TeamA.ShortName() + " vs " + m.TeamB.ShortName()
}

func fixtureScore(m kpl.Match) string {
	return fmt.Sprintf("%d : %d", m.TeamA.Score, m.TeamB.Score)
}

func fixtureBO(m kpl.Match) string {
	if m.BO > 0 {
		return fmt.Sprintf("BO%d", m.BO)
	}
	return ""
}

func fixtureDecided(m kpl.Match) bool {
	return m.Status == kpl.MatchFinished && (m.TeamA.Win || m.TeamB.Win)
}

func dimmedOpacity(dimmed bool) float32 {
	if dimmed {
		return 0.45
	}
	return 1
}

func deckCardHeader(
	st *State,
	title string,
	meta func() string,
	sub func() string,
	badgeText func() string,
	badgeTone func() components.BadgeTone,
	liveDot func() bool,
) {
	store := st.StageTheme
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.Space12),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08), s.MinWidth(0)).Children(func() {
			slateText(store, title, theme.TextHeadline, inkStage).Style(s.FontWeight(s.Semibold))
			if meta != nil {
				slateText(store, meta, theme.TextCaption, inkQuiet).
					Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
			}
			if sub != nil {
				ui.Show(func() bool { return sub() != "" }, func() {
					slateText(store, sub, theme.TextCaption, inkQuiet)
				})
			}
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space06), s.NoShrink(true)).Children(func() {
			if badgeText != nil {
				ui.Show(func() bool { return st.scheduleState.Get().Loading }, func() {
					loading.Ring(loading.Options{Size: 13, Color: store.Palette.Peek().Accent.Foreground}).Label("同步赛程中")
				}, func() {
					if liveDot != nil {
						ui.Show(liveDot, func() {
							components.LiveDot(store, liveDot, func() s.Color {
								return store.Palette.Get().Accent.Foreground
							})
						})
					}
					components.DynamicBadge(store, badgeText, badgeTone)
				})
			}
		})
	})
}

// --- Card 0: 待机入口 ---

func standbyHubCard(
	st *State,
	presence *roomPresence,
	narrow func() bool,
	now func() time.Time,
	paste func(),
	jumpTo func(int),
) {
	store := st.StageTheme
	snap := st.scheduleState

	components.StandbyCard(store, func() bool {
		return st.dragOver.Get() || standbyHasLiveToday(snap.Get())
	}, func() {
		// Center drop & paste target framed by crisp viewfinder corners.
		ui.Box().Style(s.Width(s.Fill), s.Direction(s.Stacked), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			hubMarks := ui.Box().PassThrough(true).Style(fullArea).Draw(func(p *ui.Painter, r ui.Rect) {
				if r.Empty() {
					return
				}
				pal := store.Palette.Peek()
				col := pal.Stage.Text.Alpha(0.08)
				if st.dragOver.Peek() {
					col = pal.Accent.Foreground.Alpha(0.75)
				}
				inset := ui.Rect{X: r.X + 4, Y: r.Y + 4, W: max(0, r.W-8), H: max(0, r.H-8)}
				cornerMarks(p, inset, 16, col)
			})
			ui.Effect(func() { st.dragOver.Get(); store.Palette.Get(); hubMarks.Repaint() })

			ui.Column().Style(
				s.Width(s.Fill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Gap(theme.Space16),
				s.Padding(theme.Space24, theme.Space12, theme.Space20, theme.Space12),
			).Children(func() {
				ui.Row().PassThrough(true).Style(s.Align(s.Center), s.Gap(theme.Space16), s.Opacity(0.58)).Children(func() {
					for _, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
						ui.Image(platformIcon(k).SVG()).PassThrough(true).Style(s.Dynamic(func() s.Attr {
							d := store.Controls.Get().Icon + theme.Space02
							return s.Of(s.Width(d), s.Height(d))
						}))
					}
				})

				slateText(store, func() string {
					if st.dragOver.Get() {
						return "松开即可导入直播间"
					}
					return "拖入直播间链接"
				}, theme.TextDisplay, inkStage).Style(s.FontWeight(s.Semibold), s.LetterSpacing(0.6))

				ui.Box().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
					return s.Height(store.Controls.Get().InlineHeight + theme.Space16)
				})).Children(func() {
					ui.Show(func() bool { return st.offer.Get().key == "" }, func() {
						components.Button(store, components.ButtonOptions{
							Label:   "粘贴剪贴板链接",
							Kind:    components.SubtleButton,
							Round:   true,
							Keycaps: []string{"Ctrl", "V"},
							OnClick: paste,
						})
					})
				})
			})
		})

		// Saved groups load straight from the card as quiet text actions. The
		// director dock opens only from the stage's right-edge handle.
		ui.Show(func() bool { return len(st.Workspace.Get().Groups) > 0 }, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Gap(theme.Space12),
			).Children(func() {
				groups := func() []config.Group {
					gs := st.Workspace.Get().Groups
					limit := 3
					if narrow() {
						limit = 1
					}
					if len(gs) > limit {
						return gs[:limit]
					}
					return gs
				}
				ui.For(groups, func(g config.Group) string {
					return g.ID + "\x00" + g.Name + "\x00" + strconv.Itoa(len(g.Members))
				}, func(g config.Group) {
					grp := g
					available := func() bool {
						keys, checking := presence.groupMembers(st.Workspace.Get(), grp.ID)
						return !checking && len(keys) > 0
					}
					ui.Box().Style(ui.Animate(motion.Control), s.Opacity(func() float32 {
						if !available() && store.Palette.Get().Dark {
							return 0.44
						}
						return 1
					})).Children(func() {
						tip := func() string {
							keys, checking := presence.groupMembers(st.Workspace.Get(), grp.ID)
							if checking {
								return fmt.Sprintf("%s · 正在检测成员开播状态", grp.Name)
							}
							if len(keys) == 0 {
								return fmt.Sprintf("%s · 当前无成员开播，暂不可加载", grp.Name)
							}
							return fmt.Sprintf("加载 %s（%d/%d 位开播）", grp.Name, len(keys), len(grp.Members))
						}
						components.StandbyChip(store, "加载主播组 "+grp.Name, "", nil, func() {
							// Like the dock, only members confirmed live join. A group with
							// nobody available keeps the current roster.
							ws := st.Workspace.Peek()
							if keys, checking := presence.groupMembers(ws, grp.ID); !checking && len(keys) > 0 {
								action(st.replaceRoster(groupByID(ws, grp.ID), keys))
							}
						}, func() {
							ui.Icon(icons.Folder.SVG()).PassThrough(true).Style(s.Dynamic(func() s.Attr {
								p := store.Palette.Get()
								sz := store.Controls.Get().InlineIcon - 1
								col := p.Accent.Foreground
								if !p.Dark && !available() {
									col = p.Stage.Muted
								}
								return s.Of(s.Width(sz), s.Height(sz), s.TextColor(col))
							}))
							slateText(store, grp.Name, theme.TextCaption, func(p theme.Palette) s.Color {
								if !p.Dark && !available() {
									return p.Stage.Muted
								}
								return p.Stage.Text
							}).Style(s.FontWeight(s.Medium))
							slateFigure(store, strconv.Itoa(len(grp.Members)), theme.TextCaption, inkQuiet)
						}).Disabled(func() bool { return !available() }).DimDisabled(false).Tooltip(tip)
					})
				})
			})
		})
	})
}

// --- Card 1: 今日赛程 ---

func standbyTodayCard(st *State, narrow func() bool, now func() time.Time) {
	store := st.StageTheme
	snap := st.scheduleState

	components.StandbyCard(store, func() bool {
		return standbyHasLiveToday(snap.Get())
	}, func() {
		deckCardHeader(
			st,
			"今日赛程",
			func() string {
				d := standbyBoardDate(snap.Get())
				return fmt.Sprintf("%02d.%02d %s · UTC+8", d.Month(), d.Day(), weekdayZH(d))
			},
			func() string {
				if narrow() {
					return ""
				}
				return snap.Get().Board.LeagueName
			},
			func() string {
				s := snap.Get()
				if n := len(s.Board.Today); n > 0 {
					for i, m := range s.Board.Today {
						if m.Status == kpl.MatchLive {
							return fmt.Sprintf("进行中 · %d/%d", i+1, n)
						}
					}
					return fmt.Sprintf("共 %d 场", n)
				}
				if s.Board.UpcomingCount() > 0 {
					return "今日休赛"
				}
				return "休赛期"
			},
			func() components.BadgeTone {
				if len(snap.Get().Board.Today) > 0 {
					return components.BadgeAccent
				}
				return components.BadgeNeutral
			},
			func() bool { return standbyHasLiveToday(snap.Get()) },
		)

		components.HairlineH(store)

		ui.Show(func() bool { return len(snap.Get().Board.Today) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space08)).Children(func() {
				visible := func() []kpl.Match {
					all := snap.Get().Board.Today
					if len(all) > 4 {
						return all[:4]
					}
					return all
				}
				dense := func() bool { return len(snap.Get().Board.Today) >= 4 }
				ui.For(visible, fixtureKey, func(m kpl.Match) {
					todayBroadcastRow(store, m, narrow, dense, now)
				})
				ui.Show(func() bool { return len(snap.Get().Board.Today) > 4 }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
						slateText(store, func() string {
							return fmt.Sprintf("另有 %d 场对局", len(snap.Get().Board.Today)-4)
						}, theme.TextCaption, inkQuiet)
					})
				})
			})
		}, func() {
			todayEmptySpotlight(st, narrow, now)
		})
	})
}

func todayBroadcastRow(store *theme.Store, m kpl.Match, narrow, dense func() bool, now func() time.Time) {
	todayBroadcastRowWithDate(store, m, narrow, dense, now, false)
}

func todayBroadcastRowWithDate(store *theme.Store, m kpl.Match, narrow, dense func() bool, now func() time.Time, showDate bool) {
	isLive := m.Status == kpl.MatchLive
	decided := fixtureDecided(m)
	lostA, lostB := decided && !m.TeamA.Win, decided && !m.TeamB.Win

	components.StandbyTile(store, isLive, nil, func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if dense() || narrow() {
					return s.Of(s.Padding(theme.Space08, theme.Space10), s.Gap(theme.Space08))
				}
				return s.Of(s.Padding(theme.Space12, theme.Space12), s.Gap(theme.Space10))
			}),
		).Children(func() {
			ui.Column().Style(
				s.NoShrink(true),
				s.Gap(theme.Space02),
				s.Dynamic(func() s.Attr {
					if narrow() {
						if showDate {
							return s.Width(68)
						}
						return s.Width(54)
					}
					if showDate {
						return s.Width(104)
					}
					return s.Width(76)
				}),
			).Children(func() {
				timeInk := inkStage
				if isLive {
					timeInk = inkLive
				} else if m.Status == kpl.MatchFinished {
					timeInk = inkQuiet
				}
				if showDate {
					ui.Show(narrow, func() {
						slateFigure(store, m.Start.Format("01.02"), theme.TextCaption, timeInk)
						slateFigure(store, m.Start.Format("15:04"), theme.TextLabel, timeInk)
					}, func() {
						slateFigure(store, m.Start.Format("01.02 15:04"), theme.TextLabel, timeInk)
					})
				} else {
					slateFigure(store, m.Start.Format("15:04"), theme.TextLabel, timeInk)
				}
				slateText(store, dotJoin(fixtureBO(m), compactStageTag(m.Stage)), theme.TextCaption, inkQuiet)
			})

			ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
				broadcastTeamSide(store, m.TeamA, false, lostA, narrow)
				broadcastScoreAxis(store, m)
				broadcastTeamSide(store, m.TeamB, true, lostB, narrow)
			})

			ui.Show(func() bool { return !narrow() }, func() {
				ui.Row().Style(s.Width(76), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center), s.Gap(theme.Space04)).Children(func() {
					switch m.Status {
					case kpl.MatchLive:
						components.LiveDot(store, func() bool { return true }, func() s.Color {
							return store.Palette.Get().Accent.Foreground
						})
						slateText(store, "进行中", theme.TextCaption, inkLive).Style(s.FontWeight(s.Semibold))
					case kpl.MatchFinished:
						winner := "已完赛"
						if m.TeamA.Win {
							winner = m.TeamA.ShortName() + " 胜"
						} else if m.TeamB.Win {
							winner = m.TeamB.ShortName() + " 胜"
						}
						slateText(store, winner, theme.TextCaption, inkQuiet)
					default:
						slateText(store, func() string {
							return formatShortCountdown(now(), m.Start)
						}, theme.TextCaption, inkQuiet).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
					}
				})
			})
		})
	})
}

func broadcastTeamSide(store *theme.Store, t kpl.Team, trailing, dimmed bool, narrow func() bool) {
	ui.Row().Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0),
		s.Align(s.Center),
		s.Gap(theme.Space08),
		s.Opacity(func() float32 {
			if store.Palette.Get().Dark {
				return dimmedOpacity(dimmed)
			}
			return 1
		}),
	).Children(func() {
		nameEl := func() ui.Element {
			return slateText(store, func() string {
				if narrow() {
					return t.ShortName()
				}
				return t.DisplayName()
			}, theme.TextLabel, func(p theme.Palette) s.Color {
				if !p.Dark && dimmed {
					return p.Stage.Muted
				}
				return p.Stage.Text
			}).Style(s.Grow(1), s.MinWidth(0), s.FontWeight(s.Medium))
		}
		crest := func() {
			ui.Box().PassThrough(true).Style(s.NoShrink(true), s.Opacity(func() float32 {
				if dimmed && !store.Palette.Get().Dark {
					return 0.6
				}
				return 1
			})).Children(func() {
				components.TeamCrestBadge(store, t.ShortName(), t.DisplayName(), t.Icon, teamHueIndex(t), 30)
			})
		}
		if trailing {
			crest()
			nameEl().Style(s.TextAlign(s.Start))
			return
		}
		nameEl().Style(s.TextAlign(s.End))
		crest()
	})
}

func broadcastScoreAxis(store *theme.Store, m kpl.Match) {
	ui.Row().Style(s.MinWidth(56), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space04)).Children(func() {
		switch m.Status {
		case kpl.MatchLive:
			slateFigure(store, fixtureScore(m), theme.TextSubhead, inkLive)
		case kpl.MatchFinished:
			decided := fixtureDecided(m)
			inkA, inkB := inkStage, inkStage
			if decided && !m.TeamA.Win {
				inkA = inkQuiet
			}
			if decided && !m.TeamB.Win {
				inkB = inkQuiet
			}
			slateFigure(store, strconv.Itoa(m.TeamA.Score), theme.TextSubhead, inkA)
			slateFigure(store, ":", theme.TextSubhead, inkQuiet)
			slateFigure(store, strconv.Itoa(m.TeamB.Score), theme.TextSubhead, inkB)
		default:
			slateFigure(store, "VS", theme.TextSubhead, inkQuiet).Style(s.LetterSpacing(1.2))
		}
	})
}

const (
	featureNone = iota
	featureNext
	featureLast
)

type slateFeature struct {
	kind  int
	match kpl.Match
}

func todayFeature(snap ScheduleSnapshot) slateFeature {
	if snap.Board.FetchedAt.IsZero() {
		return slateFeature{}
	}
	if next, ok := snap.Board.NextUpcoming(); ok {
		return slateFeature{kind: featureNext, match: next}
	}
	if last := snap.Board.LastMatch; last != nil {
		return slateFeature{kind: featureLast, match: *last}
	}
	if len(snap.Board.RecentMatches) > 0 {
		return slateFeature{kind: featureLast, match: snap.Board.RecentMatches[0]}
	}
	return slateFeature{}
}

func todayEmptySpotlight(st *State, narrow func() bool, now func() time.Time) {
	store := st.StageTheme
	snap := st.scheduleState
	feature := ui.NewMemo(func() slateFeature { return todayFeature(snap.Get()) })

	ui.Column().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(theme.Space12),
		s.Padding(theme.Space12, theme.Space08, theme.Space06, theme.Space08),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
			ui.Icon(icons.Calendar.SVG()).Style(s.Dynamic(func() s.Attr {
				sz := store.Controls.Get().InlineIcon
				return s.Of(s.Width(sz), s.Height(sz), s.TextColor(store.Palette.Get().Stage.Muted))
			}))
			slateText(store, func() string {
				s := snap.Get()
				if s.Loading && s.Board.FetchedAt.IsZero() {
					return "正在获取赛程"
				}
				if s.Error != "" && s.Board.FetchedAt.IsZero() {
					return "暂未获取到赛程"
				}
				if s.Board.UpcomingCount() > 0 {
					return "今日休赛"
				}
				return "当前处于休赛期"
			}, theme.TextSmall, inkQuiet)
		})

		ui.DynamicOn(feature.Get, func(f slateFeature) {
			if f.kind == featureNone {
				slateText(store, "拖入或粘贴直播间链接即可开始观赛", theme.TextSmall, inkQuiet)
				return
			}
			fixtureHero(store, f.match, narrow, now)
			day := fmt.Sprintf("%02d.%02d %s", f.match.Start.Month(), f.match.Start.Day(), weekdayZH(f.match.Start))
			caption := dotJoin("下一场", day, f.match.League, f.match.Stage)
			if f.kind == featureLast {
				caption = dotJoin("最近完赛", f.match.League, f.match.Stage, day)
			}
			slateText(store, caption, theme.TextCaption, inkQuiet).Style(s.FontFeatures("tnum"))
		})

		ui.Show(func() bool {
			b := snap.Get().Board
			return feature.Get().kind == featureLast && b.NextSeason != "" && !b.NextStart.IsZero()
		}, func() {
			slateText(store, func() string {
				b := snap.Get().Board
				daysLeft := max(0, int(math.Ceil(b.NextStart.Sub(now()).Hours()/24)))
				return fmt.Sprintf("下个赛季 · %s · %02d.%02d 开赛（%d 天后）", b.NextSeason, b.NextStart.Month(), b.NextStart.Day(), daysLeft)
			}, theme.TextCaption, inkLive).Style(s.FontFeatures("tnum"))
		})
	})
}

func fixtureHero(store *theme.Store, m kpl.Match, narrow func() bool, now func() time.Time) {
	decided := fixtureDecided(m)
	lostA, lostB := decided && !m.TeamA.Win, decided && !m.TeamB.Win
	scoreInk := func(lost bool) func(theme.Palette) s.Color {
		if lost {
			return inkQuiet
		}
		return inkStage
	}

	ui.Row().Style(s.Width(s.Fill), s.MaxWidth(440), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
		heroTeam(store, m.TeamA, lostA, narrow)
		ui.Column().Style(s.MinWidth(104), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space04)).Children(func() {
			switch m.Status {
			case kpl.MatchFinished:
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
					slateFigure(store, strconv.Itoa(m.TeamA.Score), theme.TextDisplay, scoreInk(lostA))
					slateFigure(store, ":", theme.TextHeadline, inkQuiet)
					slateFigure(store, strconv.Itoa(m.TeamB.Score), theme.TextDisplay, scoreInk(lostB))
				})
				slateText(store, fixtureBO(m), theme.TextCaption, inkQuiet).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
			default:
				slateFigure(store, m.Start.Format("15:04"), theme.TextDisplay, inkStage)
				slateText(store, func() string {
					return formatCountdownClock(now(), m.Start)
				}, theme.TextCaption, inkLive).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
			}
		})
		heroTeam(store, m.TeamB, lostB, narrow)
	})
}

func heroTeam(store *theme.Store, t kpl.Team, dimmed bool, narrow func() bool) {
	ui.Column().Style(
		s.Grow(1), s.Basis(0), s.MinWidth(0),
		s.Align(s.Center),
		s.Gap(theme.Space08),
		s.Opacity(func() float32 {
			if store.Palette.Get().Dark {
				return dimmedOpacity(dimmed)
			}
			return 1
		}),
	).Children(func() {
		ui.Box().PassThrough(true).Style(s.NoShrink(true), s.Opacity(func() float32 {
			if dimmed && !store.Palette.Get().Dark {
				return 0.6
			}
			return 1
		})).Children(func() {
			components.TeamCrestBadge(store, t.ShortName(), t.DisplayName(), t.Icon, teamHueIndex(t), 46)
		})
		slateText(store, func() string {
			if narrow() {
				return t.ShortName()
			}
			return t.DisplayName()
		}, theme.TextLabel, func(p theme.Palette) s.Color {
			if !p.Dark && dimmed {
				return p.Stage.Muted
			}
			return p.Stage.Text
		}).Style(s.Width(s.Fill), s.TextAlign(s.Center), s.FontWeight(s.Medium))
	})
}

// --- Card 2: 近期赛程 ---

func standbyUpcomingCard(st *State, narrow func() bool, now func() time.Time) {
	store := st.StageTheme
	snap := st.scheduleState

	upcomingDays := func() []kpl.DaySchedule {
		return snap.Get().Board.EffectiveUpcomingDays()
	}

	components.StandbyCard(store, nil, func() {
		deckCardHeader(
			st,
			"近期赛程",
			func() string {
				ds := upcomingDays()
				if len(ds) == 0 {
					if len(snap.Get().Board.RecentMatches) > 0 {
						return "北京时间 (UTC+8)"
					}
					return ""
				}
				first := ds[0].Date
				last := ds[len(ds)-1].Date
				if len(ds) == 1 {
					return fmt.Sprintf("%02d.%02d %s · UTC+8", first.Month(), first.Day(), weekdayZH(first))
				}
				return fmt.Sprintf("%02d.%02d — %02d.%02d · UTC+8", first.Month(), first.Day(), last.Month(), last.Day())
			},
			func() string {
				if narrow() {
					return ""
				}
				return snap.Get().Board.LeagueName
			},
			func() string {
				if n := snap.Get().Board.UpcomingCount(); n > 0 {
					return fmt.Sprintf("共 %d 场", n)
				}
				if len(snap.Get().Board.RecentMatches) > 0 {
					return "近期战果"
				}
				return "暂无赛程"
			},
			func() components.BadgeTone {
				if snap.Get().Board.UpcomingCount() > 0 {
					return components.BadgeAccent
				}
				return components.BadgeNeutral
			},
			nil,
		)

		components.HairlineH(store)

		ui.Show(func() bool { return len(upcomingDays()) > 0 }, func() {
			ui.Show(narrow, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space06)).Children(func() {
					ui.For(upcomingDays, func(d kpl.DaySchedule) string {
						return fmt.Sprintf("day-narrow-%d-%d", d.Offset, len(d.Matches))
					}, func(d kpl.DaySchedule) {
						upcomingDayCompactTile(store, d)
					})
				})
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Stretch)).Children(func() {
					ui.For(upcomingDays, func(d kpl.DaySchedule) string {
						return fmt.Sprintf("day-col-%d-%d", d.Offset, len(d.Matches))
					}, func(d kpl.DaySchedule) {
						upcomingDayColumnTile(store, d)
					})
				})
			})
		}, func() {
			upcomingOffSeasonArchive(st, narrow, now)
		})
	})
}

func upcomingDayColumnTile(store *theme.Store, day kpl.DaySchedule) {
	components.StandbyTile(store, false, nil, func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Padding(theme.Space12),
			s.Gap(theme.Space08),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space04)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
					slateText(store, formatDayOffsetLabel(day), theme.TextLabel, inkStage).Style(s.FontWeight(s.Semibold))
					dateStr := fmt.Sprintf("%02d.%02d", day.Date.Month(), day.Date.Day())
					if day.Offset == 1 || day.Offset == 2 {
						dateStr = fmt.Sprintf("%s %02d.%02d", weekdayZH(day.Date), day.Date.Month(), day.Date.Day())
					}
					slateText(store, dateStr, theme.TextCaption, inkQuiet).
						Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
				})
				slateFigure(store, fmt.Sprintf("%d场", len(day.Matches)), theme.TextCaption, inkLive)
			})

			components.HairlineH(store)

			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
				for _, match := range day.Matches {
					m := match
					upcomingFixtureSlot(store, m)
				}
			})
		})
	}).Style(s.Width(s.Auto), s.Grow(1), s.Basis(0), s.MinWidth(0))
}

func upcomingFixtureSlot(store *theme.Store, m kpl.Match) {
	ui.Column().Label(fixtureLabel(m)).Style(s.Width(s.Fill), s.Gap(theme.Space04)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space04)).Children(func() {
			slateFigure(store, m.Start.Format("15:04"), theme.TextCaption, inkQuiet)
			if tag := dotJoin(fixtureBO(m), compactStageTag(m.Stage)); tag != "" {
				slateText(store, tag, theme.TextCaption, inkQuiet)
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space04)).Children(func() {
			ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
				components.TeamCrestBadge(store, m.TeamA.ShortName(), m.TeamA.DisplayName(), m.TeamA.Icon, teamHueIndex(m.TeamA), 20)
				slateText(store, m.TeamA.ShortName(), theme.TextSmall, inkStage).Style(s.Grow(1), s.MinWidth(0), s.FontWeight(s.Medium))
			})
			slateText(store, "vs", theme.TextCaption, inkQuiet).Style(s.NoShrink(true))
			ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
				slateText(store, m.TeamB.ShortName(), theme.TextSmall, inkStage).Style(s.Grow(1), s.MinWidth(0), s.TextAlign(s.End), s.FontWeight(s.Medium))
				components.TeamCrestBadge(store, m.TeamB.ShortName(), m.TeamB.DisplayName(), m.TeamB.Icon, teamHueIndex(m.TeamB), 20)
			})
		})
	})
}

func upcomingDayCompactTile(store *theme.Store, day kpl.DaySchedule) {
	components.StandbyTile(store, false, nil, func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Start),
			s.Padding(theme.Space06, theme.Space10),
			s.Gap(theme.Space08),
		).Children(func() {
			ui.Column().Style(s.Width(54), s.NoShrink(true), s.Gap(theme.Space02)).Children(func() {
				slateText(store, formatDayOffsetLabel(day), theme.TextSmall, inkStage).Style(s.FontWeight(s.Semibold))
				slateText(store, fmt.Sprintf("%02d.%02d", day.Date.Month(), day.Date.Day()), theme.TextCaption, inkQuiet).
					Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space02)).Children(func() {
				for _, match := range day.Matches {
					m := match
					ui.Row().Label(fixtureLabel(m)).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
						slateFigure(store, m.Start.Format("15:04"), theme.TextCaption, inkQuiet).Style(s.NoShrink(true))
						slateText(store, m.TeamA.ShortName()+" vs "+m.TeamB.ShortName(), theme.TextSmall, inkStage).
							Style(s.Grow(1), s.MinWidth(0), s.FontWeight(s.Medium))
						if bo := fixtureBO(m); bo != "" {
							slateText(store, bo, theme.TextCaption, inkQuiet).Style(s.NoShrink(true))
						}
					})
				}
			})
		})
	})
}

func upcomingOffSeasonArchive(st *State, narrow func() bool, now func() time.Time) {
	store := st.StageTheme
	snap := st.scheduleState

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space08)).Children(func() {
		ui.Show(func() bool { return len(snap.Get().Board.RecentMatches) > 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space06)).Children(func() {
				ui.For(func() []kpl.Match { return snap.Get().Board.RecentMatches }, fixtureKey, func(m kpl.Match) {
					todayBroadcastRowWithDate(store, m, narrow, func() bool { return true }, now, true)
				})
			})
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(theme.Space16, 0)).Children(func() {
				slateText(store, "暂无新赛程，拖入直播间链接即可开始观赛", theme.TextSmall, inkQuiet)
			})
		})

		ui.Show(func() bool {
			b := snap.Get().Board
			return b.NextSeason != "" && !b.NextStart.IsZero()
		}, func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(theme.Space04, 0, 0, 0)).Children(func() {
				slateText(store, func() string {
					b := snap.Get().Board
					daysLeft := max(0, int(math.Ceil(b.NextStart.Sub(now()).Hours()/24)))
					return fmt.Sprintf("下个赛季 · %s · %02d.%02d 开赛（%d 天后）", b.NextSeason, b.NextStart.Month(), b.NextStart.Day(), daysLeft)
				}, theme.TextCaption, inkLive).Style(s.FontFeatures("tnum"))
			})
		})
	})
}
