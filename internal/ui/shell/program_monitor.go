package shell

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

type monitorPhase int

const (
	phaseStandby monitorPhase = iota
	phaseResolving
	phaseAligning
	phaseLive
)

func (st *State) computePhase() monitorPhase {
	if st.Problem.Get() != "" {
		return phaseStandby
	}
	sources := st.sourceCount()
	if sources == 0 {
		if st.inputBusy.Get() {
			return phaseResolving
		}
		return phaseStandby
	}
	playing := st.PlayingSource.Get()
	phase := phaseResolving
	failed := 0
	statuses := st.Status.Get()
	for i := range statuses {
		src := &statuses[i]
		if src.Lost {
			failed++
			continue
		}
		if src.Bytes > 0 || src.Tracking != "" {
			phase = phaseAligning
			if src.ID == playing && (src.Tracking == align.StateLocked || st.Monitor.Get().Direct) && st.hasPicture.Get() {
				return phaseLive
			}
		}
	}
	if phase == phaseResolving {
		if failed >= sources {
			return phaseStandby
		}
		if st.hasPicture.Get() {
			return phaseAligning
		}
	}
	return phase
}

func sourceName(st *State, id string) string {
	for _, c := range st.Workspace.Get().Casters {
		if c.ID == id {
			return c.Name
		}
	}
	return id
}

// reasonLabel maps a committed cut's director reason to the short Chinese
// label shown in the diagnostics track's hover tip.
func reasonLabel(reason string) string {
	switch reason {
	case live.ReasonPinned:
		return "固定主播"
	case live.ReasonBoomerang:
		return "反转高能"
	case live.ReasonContrast:
		return "观点对照"
	case live.ReasonComplementary:
		return "战术互补"
	case live.ReasonClimax:
		return "高能节点"
	case live.ReasonFairness:
		return "均衡轮换"
	case live.ReasonRelay:
		return "普通接力"
	case live.ReasonUserSkip:
		return "人工跳过"
	case live.ReasonUserFocus:
		return "临时聚焦"
	case "start":
		return "开始"
	case "delay":
		return "切档"
	case "bridge":
		return "故障桥接"
	case "media-gap":
		return "缺料补接"
	case "mode":
		return "模式切换"
	case "retime":
		return "时钟修正"
	case "rendition":
		return "换画质"
	default:
		return reason
	}
}

func markTagsLabel(tags string) string {
	var parts []string
	for _, tag := range strings.Split(tags, ",") {
		if tag != "" {
			parts = append(parts, tag)
		}
	}
	return highlightEvidenceLabel(parts)
}

func sourceInk(st *State, id string) s.Color {
	return st.StageTheme.Palette.Get().FamilyOf(st.hue(id)).Foreground
}

func statusFor(st *State, id string) live.Status {
	for _, v := range st.Status.Get() {
		if v.ID == id {
			return v
		}
	}
	return live.Status{ID: id}
}

func offsetLabel(v live.Status) string {
	if v.Tracking == "" {
		return "—"
	}
	return fmt.Sprintf("%+.2fs", v.OffsetMS/1000)
}

func (st *State) stageEmpty() bool {
	return len(st.Workspace.Get().Casters) == 0 && st.Problem.Get() == "" && !st.inputBusy.Get() && !st.FullScreen.Get()
}

func (st *State) stageIdle() bool {
	// An empty stage only. A configured roster whose sources are all muted or
	// disabled is the distinct "已静音" state with its 管理来源 recovery entry.
	return len(st.Workspace.Get().Casters) == 0 && st.Problem.Get() == "" && !st.inputBusy.Get() && !st.FullScreen.Get()
}

func (st *State) centerImport() bool {
	return st.Page.Get() == Stage && st.stageEmpty() && !st.InspectorOpen.Get()
}

func standbyFrame(r ui.Rect) ui.Rect {
	w := min(r.W*.68, r.H*.66*16/9)
	h := w * 9 / 16
	return ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
}

func standbyMonitor(ctx context.Context, st *State, dockOpen func() bool) {
	c := ui.Current()
	paste := func() {
		if st.linkPending || !st.stageShortcutAllowed(c) || !ui.Untrack(st.centerImport) {
			return
		}
		raw := c.Clipboard().Text()
		if strings.TrimSpace(raw) == "" {
			pasteMessage(st, unsupportedInput)
			return
		}
		st.linkPending = true
		submitLinks(c, ctx, st, raw, func(key string) {
			if key != "" && st.pasteHint.Peek() == unsupportedInput {
				st.closePaste()
			}
			st.linkPending = false
		})
	}
	ui.Shortcut(ui.Cmd, ui.KeyV, paste)

	ui.Show(st.stageIdle, func() {
		standbyCarousel(ctx, st, dockOpen, paste, func() { standbyViewfinder(st) }, func() {
			ui.Show(func() bool { return st.stageEmpty() && !dockOpen() }, func() { standbyActions(st, paste) }, func() { monitorStatus(st) })
		})
	}, func() {
		monitorStatus(st)
	})
}

// standbyViewfinder frames the drop target. It belongs to the standby slide
// only, so schedule slates never sit inside its square corners.
func standbyViewfinder(st *State) {
	frame := ui.Box().PassThrough(true).Style(fullArea, ui.Animate(motion.Fade), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0))).Draw(func(p *ui.Painter, r ui.Rect) {
		pal := st.StageTheme.Palette.Peek()
		rect := standbyFrame(r)
		col := pal.Stage.Text.Alpha(.14)
		tickCol := pal.Stage.Text.Alpha(.07)
		if st.dragOver.Peek() {
			col = pal.Accent.Foreground.Alpha(.65)
			tickCol = pal.Accent.Foreground.Alpha(.38)
		}
		cornerMarks(p, rect, min(28, rect.H*.15), col)
		if rect.W >= 180 {
			tick := min(8, rect.H*.045)
			cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
			p.Line(cx-tick, rect.Y+.5, cx+tick, rect.Y+.5, 1, tickCol)
			p.Line(cx-tick, rect.Y+rect.H-.5, cx+tick, rect.Y+rect.H-.5, 1, tickCol)
			p.Line(rect.X+.5, cy-tick, rect.X+.5, cy+tick, 1, tickCol)
			p.Line(rect.X+rect.W-.5, cy-tick, rect.X+rect.W-.5, cy+tick, 1, tickCol)
		}
	})
	ui.Effect(func() { st.dragOver.Get(); st.StageTheme.Palette.Get(); frame.Repaint() })
}

func (st *State) closePaste() {
	if st.cancelPasteHint != nil {
		st.cancelPasteHint()
		st.cancelPasteHint = nil
	}
	st.pasteHint.Set("")
}

// Mount once per visible interval. Renewing the deadline must not replay
// the entrance or replace the focused close button.
func pasteMessage(st *State, msg string) {
	if st.cancelPasteHint != nil {
		st.cancelPasteHint()
	}
	st.pasteHint.Set(msg)
	c := ui.Current()
	c.Announce(msg)
	st.cancelPasteHint = c.After(1800*time.Millisecond, st.closePaste)
}

func pasteNotice(st *State) {
	c := ui.Current()
	ui.OnCleanup(st.closePaste)
	ui.Show(func() bool { return st.pasteHint.Get() != "" }, func() {
		ui.Row().PassThrough(true).Style(s.Position(s.Absolute), s.Top(belowCaption(c)), s.Left(theme.Space16), s.Right(theme.Space16), s.Justify(s.Center), s.ZIndex(20)).Children(func() {
			components.NoticePanel(ui.Row(), st.StageTheme).Children(func() {
				components.NoticeTitle(st.StageTheme, st.pasteHint.Get)
				components.IconButton(st.StageTheme, components.IconButtonOptions{Label: "关闭粘贴提示", Icon: icons.X, Size: components.CompactButton, OnClick: st.closePaste})
			})
		})
	})
}

func standbyActions(st *State, paste func()) {
	store := st.StageTheme
	ui.Column().PassThrough(true).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space16)).Children(func() {
		ui.Row().PassThrough(true).Style(s.Align(s.Center), s.Gap(theme.Space16), s.Opacity(0.42)).Children(func() {
			for _, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
				ui.Image(platformIcon(k).SVG()).PassThrough(true).Style(s.Dynamic(func() s.Attr {
					d := store.Controls.Get().Icon + theme.Space02
					return s.Of(s.Width(d), s.Height(d))
				}))
			}
		})
		ui.Text("拖入直播间链接").Style(s.FontWeight(s.Semibold), s.LetterSpacing(0.6), s.Dynamic(func() s.Attr {
			sz := store.Settings.Get().UIFontSize
			return s.Of(s.FontSize(theme.TextDisplay.Size(sz)), s.FixedLineHeight(theme.TextDisplay.LineHeight(sz)), s.TextColor(store.Palette.Get().Stage.Text))
		}))
		// Reserve the same row for the paste button and the live clipboard offer.
		ui.Box().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
			return s.Height(store.Controls.Get().InlineHeight + theme.Space24)
		})).Children(func() {
			ui.Show(func() bool { return st.offer.Get().key == "" }, func() {
				components.Button(store, components.ButtonOptions{Label: "粘贴剪贴板链接", Kind: components.SubtleButton, Round: true, Keycaps: []string{"Ctrl", "V"}, OnClick: paste})
			})
		})
	})
}

func connectingLabel(st *State) string {
	var stage live.ConnectStage
	for _, v := range st.Status.Get() {
		if v.Lost {
			continue
		}
		if v.Stage > stage {
			stage = v.Stage
		}
	}
	switch stage {
	case live.StageResolving:
		return "正在解析直播间地址"
	case live.StageCapturing:
		return "正在连接视频流"
	case live.StageBuffering:
		return "正在缓冲首帧"
	case live.StageProbing:
		return "正在核验画面内容"
	case live.StageAligning, live.StageReady:
		return "正在等待画面输出"
	default:
		return "正在连接直播间"
	}
}

func monitorStatus(st *State) {
	c := ui.Current()
	phase := st.currentPhase
	detailOpen := ui.NewSignal(false)
	elapsedSec := ui.NewSignal(0)
	var cancelTick func()
	var waitStart time.Time
	stopTick := func() {
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
	}
	var scheduleTick func()
	scheduleTick = func() {
		stopTick()
		cancelTick = c.After(time.Second, func() {
			cancelTick = nil
			p := ui.Untrack(phase.Get)
			if st.Page.Peek() != Stage || (p != phaseResolving && p != phaseAligning) {
				return
			}
			elapsedSec.Set(max(1, int(time.Since(waitStart).Seconds())))
			scheduleTick()
		})
	}
	syncWaitTimer := func(p monitorPhase, page Page) {
		if page == Stage && (p == phaseResolving || p == phaseAligning) {
			if waitStart.IsZero() {
				waitStart = time.Now()
				elapsedSec.Set(0)
				for _, v := range st.Status.Peek() {
					if v.StageSinceMS > 0 {
						t := time.UnixMilli(v.StageSinceMS)
						if t.Before(waitStart) {
							waitStart = t
						}
					}
				}
				if d := int(time.Since(waitStart).Seconds()); d > 0 {
					elapsedSec.Set(d)
				}
			}
			scheduleTick()
			return
		}
		stopTick()
		waitStart = time.Time{}
		elapsedSec.Set(0)
		if p != phaseStandby {
			detailOpen.Set(false)
		}
	}
	type waitKey struct {
		p    monitorPhase
		page Page
	}
	// MyGo's Watch runs compute and apply synchronously on creation, so the
	// first apply already primes waitStart and the elapsed timer.
	ui.Watch(func() waitKey { return waitKey{phase.Get(), st.Page.Get()} }, func(next, _ waitKey) {
		syncWaitTimer(next.p, next.page)
	})
	ui.OnCleanup(stopTick)

	rawError := ui.NewMemo(func() string {
		if phase.Get() != phaseStandby {
			return ""
		}
		if problem := st.Problem.Get(); problem != "" {
			return problem
		}
		for _, v := range st.Status.Get() {
			if v.Lost && v.Detail != "" {
				return v.Detail
			}
		}
		return ""
	})
	standbyHint := ui.NewMemo(func() string {
		if phase.Get() != phaseStandby {
			return ""
		}
		if problem := st.Problem.Get(); problem != "" {
			return problem
		}
		if st.allMuted() {
			return "本场主播均已静音或停用"
		}
		for _, v := range st.Status.Get() {
			if v.Lost && v.Detail != "" {
				if !st.diagnostics.Get() && !detailOpen.Get() {
					return "暂时连不上直播间，请确认主播是否开播"
				}
				return v.Detail
			}
		}
		return ""
	})

	ui.Column().PassThrough(true).Style(
		s.Width(s.Percent(62)), s.MaxWidth(480), s.MinWidth(240),
		s.Justify(s.Center), s.Align(s.Center), s.Gap(theme.Space12),
		ui.Animate(motion.Fade), s.Exit(s.Opacity(0)),
	).Children(func() {
		ui.Show(func() bool { return st.stageIdle() && standbyHint.Get() == "" }, func() {
			standbyCenterpiece(st)
		}, func() {
			// Frosted Liquid Glass status capsule for connecting / aligning / error states.
			components.GlassPanel(ui.Column(), st.StageTheme, 0.25).Style(
				s.Align(s.Center), s.Justify(s.Center),
				s.Padding(theme.Space12, theme.Space20), s.Gap(theme.Space10),
				s.Dynamic(func() s.Attr {
					return s.Of(s.Radius(st.StageTheme.Controls.Get().PanelRadius))
				}),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
					ui.Show(func() bool { return phase.Get() == phaseResolving }, func() {
						loading.Ring(loading.Options{Size: 16, Color: st.StageTheme.Palette.Peek().Accent.Foreground}).Label("连接中")
					}, func() {
						components.LiveDot(st.StageTheme, func() bool { return phase.Get() == phaseAligning }, func() s.Color {
							p := st.StageTheme.Palette.Get()
							if phase.Get() == phaseAligning {
								return p.Accent.Foreground
							}
							if st.allMuted() {
								return p.Stage.Muted
							}
							return p.Status.Danger.Foreground
						})
					})
					ui.Text(func() string {
						switch phase.Get() {
						case phaseResolving:
							return connectingLabel(st)
						case phaseAligning:
							return "正在同步解说与画面"
						default:
							if st.allMuted() {
								return "已静音"
							}
							return "信号中断"
						}
					}).Style(
						s.FontWeight(s.Medium),
						s.Dynamic(func() s.Attr {
							sz := st.StageTheme.Settings.Get().UIFontSize
							return s.Of(
								s.FontSize(theme.TextBody.Size(sz)),
								s.FixedLineHeight(theme.TextBody.LineHeight(sz)),
								s.TextColor(st.StageTheme.Palette.Get().Stage.Text),
							)
						}),
					).ContentTransition(motion.TextMorph)
					ui.Show(func() bool {
						p := phase.Get()
						return (p == phaseResolving || p == phaseAligning) && elapsedSec.Get() > 0
					}, func() {
						ui.Text(func() string { return fmt.Sprintf("%ds", elapsedSec.Get()) }).Style(
							s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr {
								sz := st.StageTheme.Settings.Get().UIFontSize
								return s.Of(
									s.FontSize(theme.TextCaption.Size(sz)),
									s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
									s.TextColor(st.StageTheme.Palette.Get().Stage.Muted),
								)
							}),
						).ContentTransition(motion.RollingNumber)
					})
				})

				ui.Show(func() bool { return standbyHint.Get() != "" }, func() {
					ui.Text(standbyHint.Get).Style(
						s.TextAlign(s.Center), s.MaxWidth(360),
						s.Dynamic(func() s.Attr {
							sz := st.StageTheme.Settings.Get().UIFontSize
							return s.Of(
								s.FontSize(theme.TextSmall.Size(sz)),
								s.FixedLineHeight(theme.TextSmall.LineHeight(sz)+2),
								s.TextColor(st.StageTheme.Palette.Get().Stage.Muted),
							)
						}),
					)
				})

				// Live broadcaster sync avatars during multi-source alignment.
				ui.Show(func() bool { return !st.diagnostics.Get() && phase.Get() == phaseAligning }, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
						ui.For(func() []config.Caster {
							var active []config.Caster
							for _, c := range st.Workspace.Get().Casters {
								if c.Enabled && !c.Muted {
									active = append(active, c)
								}
							}
							return active
						}, func(c config.Caster) string { return c.ID }, func(c config.Caster) {
							locked := func() bool {
								v := statusFor(st, c.ID)
								return !v.Lost && v.Tracking == align.StateLocked
							}
							ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space06), ui.Animate(motion.Control), s.Opacity(func() float32 {
								if locked() {
									return 1
								}
								return 0.52
							})).Children(func() {
								sourceAvatar(st, st.preset(c), nil)
								components.LiveDot(st.StageTheme, func() bool { return !locked() }, func() s.Color {
									if locked() {
										return st.StageTheme.Palette.Get().Status.Success.Foreground
									}
									return sourceInk(st, c.ID)
								})
							})
						})
					})
				})

				// Inline cancel / retry / details actions inside the status capsule.
				ui.Show(func() bool {
					return (st.sourceCount() > 0 || st.allMuted()) && !st.stageIdle()
				}, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
						ui.Show(func() bool { return st.allMuted() }, func() {
							// Every source is muted or disabled: never unmute on the
							// user's behalf; reopen the dock where sources are managed.
							components.Button(st.StageTheme, components.ButtonOptions{
								Label:   "管理来源",
								Kind:    components.PrimaryButton,
								Size:    components.CompactButton,
								Round:   true,
								OnClick: func() { st.setDock(true, true) },
							})
						}, func() {
							ui.Show(func() bool { return phase.Get() == phaseStandby }, func() {
								if st.Refresh != nil {
									components.Button(st.StageTheme, components.ButtonOptions{
										Label:   "重试",
										Tooltip: "重新连接当前直播间",
										Kind:    components.FilledButton,
										Size:    components.CompactButton,
										Round:   true,
										OnClick: func() { st.Refresh() },
									})
								}
								ui.Show(func() bool {
									return !st.diagnostics.Get() && rawError.Get() != "" && rawError.Get() != st.Problem.Get()
								}, func() {
									components.Button(st.StageTheme, components.ButtonOptions{
										Label: "连接详情",
										Text: func() string {
											if detailOpen.Get() {
												return "收起详情"
											}
											return "查看详情"
										},
										Kind:    components.SubtleButton,
										Size:    components.CompactButton,
										Round:   true,
										OnClick: func() { detailOpen.Set(!detailOpen.Peek()) },
									})
								})
							}, func() {
								components.Button(st.StageTheme, components.ButtonOptions{
									Label: "取消连接",
									Text: func() string {
										if len(st.Workspace.Get().Casters) <= 1 {
											return "取消"
										}
										return "管理来源"
									},
									Kind:  components.SubtleButton,
									Size:  components.CompactButton,
									Round: true,
									OnClick: func() {
										ws := st.Workspace.Peek()
										if len(ws.Casters) == 1 {
											if err := st.removeCaster(ws.Casters[0].ID); err != nil {
												saveError(c, err)
											}
											return
										}
										st.setDock(true, true)
									},
								})
							})
						})
					})
				})
			})
		})
	})
	ui.Show(func() bool { return st.diagnostics.Get() && phase.Get() == phaseAligning }, func() { alignmentView(st) })
}

func standbyCenterpiece(st *State) {
	store := st.StageTheme
	hovered := ui.NewSignal(false)
	reveal := motion.Highlight(hovered.Get)
	stageW := func() float32 {
		w := float32(st.ViewportWidth.Get())
		if st.InspectorOpen.Get() && !st.FullScreen.Get() {
			w -= dockWidth(st) + 2*theme.Space16
		}
		return max(240, w)
	}
	wordW := func() s.Length {
		if compactStage(st) {
			return s.Px(min(132, max(112, stageW()*0.42)))
		}
		return s.Px(min(284, max(196, stageW()*0.27)))
	}
	waveW := func() s.Length {
		if compactStage(st) {
			return s.Px(min(156, max(132, stageW()*0.50)))
		}
		return s.Px(min(316, max(224, stageW()*0.30)))
	}

	// Clean resting state shows only the Intercut wordmark and dual-channel
	// wave; hovering gently reveals "待机中" underneath without shifting layout.
	ui.Column().
		OnHover(hovered.Set).
		Style(
			s.Align(s.Center), s.Justify(s.Center),
			s.Padding(theme.Space24, theme.Space24),
			s.Dynamic(func() s.Attr {
				if compactStage(st) {
					return s.Gap(theme.Space10)
				}
				return s.Gap(theme.Space16)
			}),
		).Children(func() {
		components.Wordmark(store, nil).Style(
			s.Width(wordW), s.AspectRatio(signatureAspect), s.Opacity(0.86),
		)

		standbyWave(store, waveW)

		c := ui.Current()
		ui.Row().PassThrough(true).Style(
			s.Position(s.Absolute), s.Bottom(theme.Space02),
			s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space06),
			ui.LiveOpacity(reveal.Get),
			ui.LivePose(func() s.Transform {
				if c.Preferences().ReduceMotion {
					return s.Transform{}
				}
				p := reveal.Get()
				return s.Transform{
					Y:     6 * (1 - p),
					Scale: 0.94 + 0.06*p,
				}
			}),
		).Children(func() {
			components.LiveDot(store, hovered.Get, func() s.Color {
				return store.Palette.Get().Accent.Foreground
			})
			ui.Text("待机中").Style(
				s.SingleLine(true), s.FontWeight(s.Medium), s.LetterSpacing(2.0),
				s.Dynamic(func() s.Attr {
					sz := store.Settings.Get().UIFontSize
					return s.Of(
						s.FontSize(theme.TextCaption.Size(sz)),
						s.FixedLineHeight(theme.TextCaption.LineHeight(sz)),
						s.TextColor(store.Palette.Get().Stage.Muted),
					)
				}),
			)
		})
	})
}

func standbyWave(store *theme.Store, width func() s.Length) {
	standbyWaveWhen(store, width, nil)
}

func standbyWaveWhen(store *theme.Store, width func() s.Length, active func() bool) {
	const samples = 84
	var ptsA, ptsB [samples][2]float32
	var origin time.Time
	el := ui.Box().PassThrough(true).Style(s.Width(width), s.Height(28)).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.Empty() {
			return
		}
		pal := store.Palette.Peek()
		midY := r.Y + r.H*0.5
		amp := r.H * 0.36

		// Whisper baseline and end ticks framing the dual-channel horizon.
		p.Line(r.X, midY, r.X+r.W, midY, 1, pal.Stage.Outline)
		p.Line(r.X+0.5, midY-4, r.X+0.5, midY+4, 1, pal.Stage.Outline)
		p.Line(r.X+r.W-0.5, midY-4, r.X+r.W-0.5, midY+4, 1, pal.Stage.Outline)

		running := active == nil || ui.Untrack(active)
		var phaseA, phaseB float64
		if running && !p.Preferences().ReduceMotion {
			now := p.Now()
			if origin.IsZero() {
				origin = now
			}
			sec := now.Sub(origin).Seconds()
			phaseA = math.Mod(sec*1.45, 2*math.Pi)
			phaseB = math.Mod(sec*1.12, 2*math.Pi)
			p.AnimationFrameRate(30)
		}

		for i := range samples {
			u := float64(i) / float64(samples-1)
			x := r.X + float32(u)*r.W
			d := (u - 0.5) * 2
			env := math.Exp(-3.4 * d * d)
			yA := midY + amp*float32(env*math.Sin(u*4*math.Pi+phaseA)*0.72)
			yB := midY + amp*float32(env*math.Sin(u*3.5*math.Pi-phaseB+1.15))
			ptsA[i] = [2]float32{x, yA}
			ptsB[i] = [2]float32{x, yB}
		}

		p.StrokePolyline(ptsA[:], 1.3, pal.Stage.Text.Alpha(0.28))
		p.StrokePolyline(ptsB[:], 1.65, pal.Accent.Foreground.Alpha(0.78))

		cx := r.X + r.W*0.5
		p.Fill(ui.Rect{X: cx - 2.5, Y: midY - 2.5, W: 5, H: 5}, pal.Accent.Foreground.Alpha(0.88), 2.5)
	})
	ui.Effect(func() {
		store.Palette.Get()
		if active != nil {
			active()
		}
		el.Repaint()
	})
}

func alignmentView(st *State) {
	ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Left(s.Percent(26)), s.Top(s.Percent(67)),
		s.Width(s.Percent(48)), s.Height(70),
		ui.Animate(motion.Fade), s.Exit(s.Opacity(0)),
	).Children(func() {
		list := ui.NewMemoFunc(func() []string {
			var ids []string
			for _, v := range st.Status.Get() {
				if !v.Lost && (v.Bytes > 0 || v.Tracking != "") {
					ids = append(ids, v.ID)
				}
			}
			return ids
		}, slices.Equal[[]string])
		ui.For(list.Get, func(id string) string { return id }, func(id string) {
			position := func() float32 {
				ids := list.Get()
				for i, key := range ids {
					if key == id {
						return float32(i+1) * 64 / float32(len(ids)+1)
					}
				}
				return 0
			}
			status := func() live.Status { return statusFor(st, id) }
			ui.Text(func() string {
				v := status()
				if v.Tracking == align.StateLocked {
					return "已同步"
				}
				return offsetLabel(v)
			}).Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Y(position), s.Width(68),
				s.Font(theme.MonoFontFamily), s.LetterSpacing(.88),
				s.Dynamic(func() s.Attr {
					sz := st.Theme.Settings.Get().UIFontSize
					return s.Of(
						s.FontSize(theme.TextCaption.Size(sz)),
						s.TextColor(st.Theme.Palette.Get().FamilyOf(st.hue(id)).Foreground),
					)
				}),
			).ContentTransition(motion.RollingNumber)
			waveform(st, id, true).Style(
				s.Position(s.Absolute), s.Left(68), s.Right(0), s.Width(s.Auto), s.Top(0),
				s.Y(func() float32 {
					if status().Tracking == align.StateLocked {
						return 32
					}
					return position()
				}),
				ui.Animate(motion.AlignLane),
			)
		})
	})
}

func waveform(st *State, id string, aligned bool) ui.Element {
	var xs [100]float32
	for i := range xs {
		xs[i] = float32(i) / 99
	}
	var dx, dy []float32
	points := make([][2]float32, 0, len(xs))
	shift := motion.Follow(func() float32 {
		if !aligned {
			return 0
		}
		return float32(statusFor(st, id).OffsetMS)
	})
	el := ui.Box().PassThrough(true).Style(s.Width(60), s.Height(16), s.Overflow(s.Clip))
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		v := ui.Untrack(func() live.Status { return statusFor(st, id) })
		var bins [100]float32
		end := len(v.Envelope)
		if aligned {
			common := v.EnvelopeEndMS - int64(v.OffsetMS)
			for _, src := range st.Status.Peek() {
				if src.EnvelopeEndMS > 0 && !src.Lost {
					common = min(common, src.EnvelopeEndMS-int64(src.OffsetMS))
				}
			}
			end -= int(math.Round(float64(v.EnvelopeEndMS-common-int64(shift.Peek())) / 100))
		}
		for i := range bins {
			index := end - len(bins) + i
			if index >= 0 && index < len(v.Envelope) {
				bins[i] = v.Envelope[index]
			}
		}
		dx, dy = chart.MinMax(dx[:0], dy[:0], xs[:], bins[:], max(1, int(r.W)))
		points = points[:0]
		for i, x := range dx {
			y := min(1, math.Sqrt(float64(max(0, dy[i])))*2)
			points = append(points, [2]float32{r.X + x*r.W, r.Y + r.H*(.87-.75*float32(y))})
		}
		col := st.Theme.Palette.Peek().FamilyOf(ui.Untrack(func() int { return st.hue(id) })).Foreground
		if len(points) > 1 {
			p.StrokePolyline(points, 1.4, col)
		}
	})
	ui.Effect(func() { st.Status.Get(); shift.Get(); st.Theme.Palette.Get(); el.Repaint() })
	return el
}

func stageOverlays(st *State) {
	sweep, progress := motion.CutSweep()
	cutHue := ui.AnimateColorTo(func() s.Color {
		if id := st.PlayingSource.Get(); id != "" {
			return st.Theme.Palette.Get().FamilyOf(st.hue(id)).Foreground
		}
		return st.Theme.Palette.Get().Text.Heading
	}, motion.GlideColor(motion.Quick))

	ui.Watch(st.PlayingSource.Get, func(n, o string) {
		if o != "" && n != "" && st.CutFlash.Peek() && !ui.Current().Preferences().ReduceMotion {
			sweep.Restart()
		}
	})

	const bandW float32 = 48
	shutter := ui.Box().PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(bandW),
		ui.LivePose(func() s.Transform {
			v := progress.Get()
			w := float32(st.ViewportWidth.Get())
			return s.Transform{X: (w+bandW)*v - bandW}
		}),
		ui.LiveOpacity(func() float32 {
			v := progress.Get()
			if v <= 0 || v >= 1 || !st.CutFlash.Get() {
				return 0
			}
			// Smooth bell envelope so the optical cut never pops at viewport edges.
			return float32(math.Sin(float64(v)*math.Pi)) * 0.52
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		col := cutHue.Peek()
		edge := st.Theme.Palette.Peek().Text.Heading
		p.FillGradient(r, ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: s.Transparent, At: 0},
				{Color: col.Alpha(0.28), At: 0.72},
				{Color: edge.Alpha(0.75), At: 0.96},
				{Color: s.Transparent, At: 1},
			},
		}, 0)
	})
	ui.Effect(func() { cutHue.Get(); shutter.Repaint() })
}

func dragOverlay(st *State) {
	ui.Show(func() bool { return st.dragOver.Get() || st.dropColor.Get() != "" }, func() {
		ui.Box().PassThrough(true).Style(fullArea, s.ZIndex(20), ui.Animate(motion.Fade), s.Exit(s.Opacity(0))).Children(func() {
			colorRim(st, 8, st.dropColor.Get)
			ui.Box().PassThrough(true).Style(fullArea).Draw(func(p *ui.Painter, r ui.Rect) {
				at := st.dropAt.Peek()
				if st.dragOver.Peek() && st.DragPoint != nil {
					at = st.DragPoint()
				}
				r = ui.Rect{X: at.X - 24, Y: at.Y - 16, W: 48, H: 32}
				col := st.Theme.Palette.Peek().Accent.Foreground
				if key := st.dropColor.Peek(); key != "" {
					col = st.Theme.Palette.Peek().FamilyOf(ui.Untrack(func() int { return st.hue(key) })).Foreground
				}
				cornerMarks(p, r, 7, col)
				p.Line(at.X, at.Y-8, at.X, at.Y+8, 1, col)
				if st.dragOver.Peek() {
					p.AnimationFrame()
				}
			})
		})
	})
}

func programTrack(st *State) {
	hover := ui.NewSignal(false)
	hoverX := ui.NewSignal(float32(-1))
	tip := ui.NewSignal("即将播放")
	horizon := motion.Follow(func() float32 { return float32(media.Budget(appliedSeconds(st)).Director.Milliseconds()) })
	height := func() s.Length {
		if hover.Get() {
			return s.Px(28)
		}
		return s.Px(8)
	}
	track := ui.Box().Label("导播时间轨").Tooltip(tip.Get).Style(
		s.Width(300), s.Height(height), s.Margin(0, 0, theme.Space06, 0), s.Overflow(s.Clip),
		ui.Animate(motion.TrackExpand),
		s.Dynamic(func() s.Attr {
			p := st.StageTheme.Palette.Get()
			rad := float32(4)
			if hover.Get() {
				rad = st.StageTheme.Controls.Get().InnerRadius
			}
			return s.Of(s.Radius(rad), s.Background(p.Stage.Panel))
		}),
	).OnHover(func(in bool) {
		hover.Set(in)
		if !in {
			hoverX.Set(-1)
		}
	})
	const pastMS = 20000
	markAt := func(x, w float32) (live.ProgramMark, bool) {
		m := st.Monitor.Peek()
		h := max(1, horizon.Peek())
		start := m.NowMS - pastMS
		scale := w / (pastMS + h)
		for _, mark := range m.Marks {
			if mark.PeakMS < start || mark.PeakMS > m.NowMS {
				continue
			}
			cx := float32(mark.PeakMS-start) * scale
			if x >= cx-6 && x <= cx+6 {
				return mark, true
			}
		}
		return live.ProgramMark{}, false
	}
	visit := func(w float32, draw func(l, r float32, span live.ProgramSpan, future bool)) {
		m := st.Monitor.Peek()
		h := max(1, horizon.Peek())
		start := m.NowMS - pastMS
		scale := w / (pastMS + h)
		emit := func(span live.ProgramSpan, future bool) {
			a, b := span.Start, span.End
			if !future && b == 0 {
				b = m.NowMS
			}
			if future {
				a = max(a, m.NowMS)
			} else {
				b = min(b, m.NowMS)
			}
			l, r := max(0, float32(a-start)*scale), min(w, float32(b-start)*scale)
			if r > l {
				draw(l, r, span, future)
			}
		}
		for _, v := range m.Plan {
			emit(v, true)
		}
		for _, v := range m.History {
			emit(v, false)
			if v.End > m.NowMS {
				emit(v, true)
			}
		}
	}
	track.OnPointerMove(func(x, _ float32) {
		hoverX.Set(x)
		w := track.LayoutBounds().W
		if hover.Peek() || track.LayoutBounds().H >= 24 {
			if mark, ok := markAt(x, w); ok {
				tip.Set("高能刻度 · " + highlightKindLabel(mark.Kind) + " · " + markTagsLabel(mark.Tags))
				return
			}
		}
		label := "即将播放"
		visit(w, func(l, r float32, v live.ProgramSpan, _ bool) {
			if x >= l && x < r {
				label = ui.Untrack(func() string { return sourceName(st, v.Source) })
				if v.DirectorReason != "" {
					label += " · " + reasonLabel(v.DirectorReason)
				}
				words := []rune(strings.TrimSpace(v.Text))
				if len(words) > 0 {
					label += " · " + string(words[:min(len(words), 18)])
				}
			}
		})
		tip.Set(label)
	}).OnPointer(func(e ui.PointerEvent) {
		if e.Kind != ui.PointerPress || e.Button != 0 {
			return
		}
		if !hover.Peek() && track.LayoutBounds().H < 24 {
			return
		}
		mark, ok := markAt(e.X, track.LayoutBounds().W)
		if !ok || mark.Exported || !mark.Exportable {
			return
		}
		st.startHighlightEventExport(mark.ID)
	}).Draw(func(p *ui.Painter, r ui.Rect) {
		pal := st.Theme.Palette.Peek()
		now := r.W * pastMS / (pastMS + max(1, horizon.Peek()))
		futureBg := pal.Border.Strong
		seamCol := pal.Stage.Canvas
		if !pal.Dark {
			futureBg = pal.Stage.Track.Over(pal.Stage.Panel)
			seamCol = pal.Surface.Elevated
		}
		p.Fill(ui.Rect{X: r.X + now, Y: r.Y, W: r.W - now, H: r.H}, futureBg, 0)
		segRadius := float32(0)
		if r.H >= 24 {
			m := st.StageTheme.Controls.Peek()
			segRadius = m.Concentric(m.InnerRadius, m.Space(theme.Space04))
		}
		visit(r.W, func(l, end float32, v live.ProgramSpan, future bool) {
			fam := pal.FamilyOf(ui.Untrack(func() int { return st.hue(v.Source) }))
			col := fam.Foreground.Alpha(.82)
			if !pal.Dark {
				col = fam.Muted.Alpha(.94)
			}
			seg := ui.Rect{X: r.X + l, Y: r.Y, W: end - l, H: r.H}
			p.Fill(seg, col, segRadius)
			p.Line(seg.X, seg.Y, seg.X, seg.Y+seg.H, 1, seamCol.Alpha(.65))
			if future {
				for x := l + 2; x < end; x += 5 {
					d := min(r.H, end-x)
					p.Line(r.X+x, r.Y+r.H, r.X+x+d, r.Y+r.H-d, 1, seamCol.Alpha(.40))
				}
			}
			if v.JCut {
				p.Line(seg.X, seg.Y+seg.H, seg.X+min(4, seg.W), seg.Y, 1, seamCol)
			}
		})
		p.Line(r.X+now, r.Y, r.X+now, r.Y+r.H, 1, pal.Text.Heading)
		if hx := hoverX.Peek(); hx >= 0 && hx <= r.W {
			p.Line(r.X+hx, r.Y, r.X+hx, r.Y+r.H, 1, pal.Accent.Foreground.Alpha(.85))
		}
		if r.H >= 24 {
			attr := s.Of(s.Font(theme.MonoFontFamily), s.FontSize(theme.TextCaption.Size(st.Theme.Settings.Peek().UIFontSize)))
			label := p.ShapeText("过去", attr, 48)
			p.Text(label, r.X+6, r.Y+4, pal.Text.Heading)
			if r.W-now > 70 {
				ahead := p.ShapeText("即将播放", attr, 75)
				p.Text(ahead, r.X+now+7, r.Y+4, pal.Text.Heading)
			}
			m := st.Monitor.Peek()
			h := max(1, horizon.Peek())
			start := m.NowMS - pastMS
			scale := r.W / (pastMS + h)
			for _, mark := range m.Marks {
				if mark.PeakMS < start || mark.PeakMS > m.NowMS {
					continue
				}
				cx := r.X + float32(mark.PeakMS-start)*scale
				col := pal.Status.Warning.Foreground
				if mark.Kind == live.HighlightBoomerang {
					col = pal.Accent.Foreground
				}
				if mark.Exported {
					col = col.Alpha(0.45)
				}
				cy := r.Y + 4
				var path ui.Path
				path.MoveTo(cx, cy-2).LineTo(cx+2, cy).LineTo(cx, cy+2).LineTo(cx-2, cy).Close()
				if !pal.Dark {
					var rim ui.Path
					rim.MoveTo(cx, cy-3).LineTo(cx+3, cy).LineTo(cx, cy+3).LineTo(cx-3, cy).Close()
					rimAlpha := float32(0.88)
					if mark.Exported {
						rimAlpha = 0.45
					}
					p.FillPath(&rim, pal.Surface.Elevated.Alpha(rimAlpha))
				}
				p.FillPath(&path, col)
			}
		}
	})
	ui.Effect(func() {
		st.Monitor.Get()
		horizon.Get()
		hoverX.Get()
		hover.Get()
		st.Theme.Palette.Get()
		track.Repaint()
	})
}

func loudnessMeter(st *State) {
	target := func() float64 { return st.Workspace.Get().Settings.TargetLUFS }
	pos := func(lu float64) float32 { return float32(min(1, max(0, (lu+54)/54))) }

	// Broadcast PPM ballistics: crisp attack, smooth release, and peak hold.
	ch := [2]*ui.Animated{
		ui.NewAnimated(0, motion.MeterRelease),
		ui.NewAnimated(0, motion.MeterRelease),
	}
	peak := [2]*ui.Animated{
		ui.NewAnimated(0, motion.PeakFall),
		ui.NewAnimated(0, motion.PeakFall),
	}
	ui.Watch(func() [2]float32 {
		m := st.Monitor.Get()
		if !st.hasPicture.Get() || !m.MeterReady {
			return [2]float32{}
		}
		return [2]float32{pos(m.Levels[0]), pos(m.Levels[1])}
	}, func(next, _ [2]float32) {
		for i := range 2 {
			if next[i] >= ch[i].Peek() {
				ch[i].Animate(next[i], motion.MeterAttack)
			} else {
				ch[i].Animate(next[i], motion.MeterRelease)
			}
			if next[i] >= peak[i].Peek() {
				peak[i].Jump(next[i])
			} else {
				peak[i].Animate(next[i], motion.PeakFall)
			}
		}
	})

	el := ui.Box().Label("节目响度").Tooltip(func() string {
		m := st.Monitor.Get()
		if !m.MeterReady {
			return fmt.Sprintf("%.0f LUFS", target())
		}
		total := math.Pow(10, m.Levels[0]/10) + math.Pow(10, m.Levels[1]/10)
		return fmt.Sprintf("%.1f LUFS / %.0f LUFS", 10*math.Log10(total), target())
	}).Style(s.Width(17), s.Height(21)).Draw(func(p *ui.Painter, r ui.Rect) {
		pal := st.StageTheme.Palette.Peek()
		for i := range 2 {
			b := ui.Rect{X: r.X + float32(7*i) + 2, Y: r.Y, W: 4, H: r.H}
			p.Fill(b, pal.Stage.Track, 2)
			lv := ch[i].Peek()
			if lv > 0.01 {
				h := r.H * lv
				bar := ui.Rect{X: b.X, Y: b.Y + b.H - h, W: b.W, H: h}
				col := pal.Accent.Foreground
				if lv >= 0.90 {
					col = pal.Status.Danger.Foreground
				}
				p.Fill(bar, col, 2)
			}
			if pk := peak[i].Peek(); pk > 0.04 {
				py := r.Y + r.H*(1-pk)
				p.Fill(ui.Rect{X: b.X, Y: py, W: b.W, H: 1.5}, pal.Stage.Text.Alpha(0.75), 0.75)
			}
		}
		y := r.Y + r.H*(1-pos(ui.Untrack(target)-10*math.Log10(2)))
		p.Line(r.X, y, r.X+r.W, y, 1, pal.Stage.Icon.Alpha(0.8))
	})
	ui.Effect(func() {
		ch[0].Get()
		ch[1].Get()
		peak[0].Get()
		peak[1].Get()
		st.StageTheme.Palette.Get()
		target()
		el.Repaint()
	})
}
