package shell

import (
	"context"
	"fmt"
	"image"
	"math"
	"strconv"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (st *State) fullscreen(on bool) {
	if on {
		if st.Page.Peek() != Stage || ui.Untrack(st.phase) != phaseLive {
			return
		}
		st.setPopover(PopoverNone)
		st.releaseTempFocus()
	}
	if st.SetFullScreen != nil {
		st.SetFullScreen(on)
	} else {
		st.FullScreen.Set(on)
	}
}

func visibleControls(st *State) bool {
	return !st.FullScreen.Get() && (!st.idle.Get() || st.phase() != phaseLive || !st.PreviewLive.Get())
}

func stageLayout(ctx context.Context, st *State, viewport func() ui.Size, nav navigation) {
	c := ui.Current()
	ready := func() bool { return st.Page.Get() == Stage && nav.stage.Get() >= 1 }
	// Freeze the stage's dock state while exiting so closing to Home never
	// swaps standby content mid-transition.
	dockOnStage := ui.NewSignal(false)
	ui.Watch(func() bool {
		if st.Page.Get() == Stage {
			return st.InspectorOpen.Get()
		}
		return dockOnStage.Peek()
	}, func(open, _ bool) { dockOnStage.Set(open) })

	// Build the stage subtree only once the stage is entering or shown, so the
	// Home first frame does not pay for hidden stage, dock and camera layout.
	ui.Show(func() bool { return nav.stage.Get() > 0 || st.Page.Get() == Stage }, func() {
		stageAperture(st, viewport, nav.stage, func() {
			liveStage := func() bool { return st.FullScreen.Get() || st.phase() == phaseLive }
			ui.Row().PassThrough(true).Style(fullArea, s.Background(func() s.Color {
				if liveStage() {
					return st.StageTheme.Palette.Get().Stage.Canvas
				}
				return s.Transparent
			})).Children(func() {
				ui.Box().Label("节目画面").PassThrough(func() bool { return !ready() }).Style(s.Dynamic(func() s.Attr {
					if st.FullScreen.Get() && !st.fullExitShown.Get() {
						return s.Cursor(s.CursorNone)
					}
					return s.Cursor(s.CursorDefault)
				})).OnPointer(func(e ui.PointerEvent) {
					if e.Button == 0 && e.Kind == ui.PointerPress && e.Clicks == 2 && st.Page.Peek() == Stage {
						st.fullscreen(!st.FullScreen.Peek())
					}
				}).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill), s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Show(liveStage, func() {
						ui.Image(st.bitmap).Fit(ui.Contain).PassThrough(true).Style(
							s.Width(s.Fill), s.Height(s.Fill),
							ui.Animate(motion.Fade), s.Enter(s.Opacity(0)),
						)
						cameraLayer(st)
					}, func() {
						ui.Show(func() bool { return nav.stage.Get() > 0 }, func() {
							ui.Box().PassThrough(true).Style(
								fullArea, s.Align(s.Center), s.Justify(s.Center),
								ui.LivePose(func() s.Transform {
									if c.Preferences().ReduceMotion {
										return s.Transform{}
									}
									t := nav.stage.Get()
									return s.Transform{
										Scale: 0.96 + 0.04*t,
										Y:     8 * (1 - t),
									}
								}),
							).Children(func() { standbyMonitor(ctx, st, dockOnStage.Get) })
						})
					})
					ui.Show(func() bool { return st.Page.Get() == Stage && nav.stage.Get() >= .9 && !st.FullScreen.Get() }, func() { stageView(st, ready) })
					ui.Show(func() bool { return st.FullScreen.Get() && st.fullExitShown.Get() }, func() { fullscreenExitControl(st) })
				})
				// MyGo Gallery panel pattern: freeze spacer width while exiting Stage
				// so leaving with an open dock never triggers per-frame flexbox relayout.
				ui.Box().PassThrough(true).Hidden(st.FullScreen.Get).Style(s.NoShrink(true), ui.Animate(motion.Drawer), s.Width(func() s.Length {
					if dockOnStage.Get() {
						return s.Px(dockWidth(st) + 2*theme.Space16)
					}
					return s.Px(0)
				}))
			})
			ui.Show(func() bool { return ready() && visibleControls(st) }, func() { directorDock(ctx, st) })
		})
	})
}

// backdropBitmapSide is the longest side in pixels of the Oklab backdrop
// painted by MyGo's CPU renderer and stretched over the window when no GPU is
// drawing. The smooth radial gradient keeps the same proportions and colors
// while avoiding per-pixel Oklab conversion across the whole window.
const backdropBitmapSide = 160

func backdropBitmapSize(r ui.Rect) (int, int) {
	if r.W <= 0 || r.H <= 0 {
		return backdropBitmapSide, backdropBitmapSide
	}
	if r.W >= r.H {
		return backdropBitmapSide, max(1, int(math.Round(float64(backdropBitmapSide)*float64(r.H)/float64(r.W))))
	}
	return max(1, int(math.Round(float64(backdropBitmapSide)*float64(r.W)/float64(r.H)))), backdropBitmapSide
}

// backdropLUTSize is the number of evenly spaced radial stops sampled through
// MyGo's style.Color.MixOklab before filling the small CPU backdrop bitmap.
const backdropLUTSize = 65

func premulRGBA(c s.Color) [4]uint8 {
	if c.A == 255 {
		return [4]uint8{c.R, c.G, c.B, 255}
	}
	if c.A == 0 {
		return [4]uint8{}
	}
	a := uint32(c.A)
	return [4]uint8{
		uint8((uint32(c.R)*a + 127) / 255),
		uint8((uint32(c.G)*a + 127) / 255),
		uint8((uint32(c.B)*a + 127) / 255),
		c.A,
	}
}

func fillRadialOklab(dst *image.RGBA, center, edge s.Color) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	var lut [backdropLUTSize][4]uint8
	lut[0] = premulRGBA(center)
	lut[backdropLUTSize-1] = premulRGBA(edge)
	const invSteps = 1.0 / float32(backdropLUTSize-1)
	for i := 1; i < backdropLUTSize-1; i++ {
		lut[i] = premulRGBA(center.MixOklab(edge, float32(i)*invSteps))
	}

	// Match MyGo's ui/gradient.go farthest-corner radius (0.5px floor) and
	// internal/raster/raster.go pixel-center sampling (x+0.5, y+0.5).
	cx, cy := float32(w)*0.5, float32(h)*0.5
	radius := max(float32(math.Sqrt(float64(cx*cx+cy*cy))), 0.5)
	maxIdx := float32(backdropLUTSize - 1)
	scale := maxIdx / radius
	pix := dst.Pix
	stride := dst.Stride
	halfW := (w + 1) / 2
	halfH := (h + 1) / 2

	for y := 0; y < halfH; y++ {
		dy := (float32(y) + 0.5) - cy
		dy2 := dy * dy
		topRow := pix[y*stride:]
		botRow := pix[(h-1-y)*stride:]
		for x := 0; x < halfW; x++ {
			dx := (float32(x) + 0.5) - cx
			ft := float32(math.Sqrt(float64(dx*dx+dy2))) * scale
			var px [4]uint8
			if ft <= 0 {
				px = lut[0]
			} else if ft >= maxIdx {
				px = lut[backdropLUTSize-1]
			} else {
				i := int(ft)
				f := uint32((ft-float32(i))*256 + 0.5)
				inv := 256 - f
				a, c := lut[i], lut[i+1]
				px = [4]uint8{
					uint8((uint32(a[0])*inv + uint32(c[0])*f + 128) >> 8),
					uint8((uint32(a[1])*inv + uint32(c[1])*f + 128) >> 8),
					uint8((uint32(a[2])*inv + uint32(c[2])*f + 128) >> 8),
					uint8((uint32(a[3])*inv + uint32(c[3])*f + 128) >> 8),
				}
			}
			lx := x * 4
			rx := (w - 1 - x) * 4
			topRow[lx], topRow[lx+1], topRow[lx+2], topRow[lx+3] = px[0], px[1], px[2], px[3]
			topRow[rx], topRow[rx+1], topRow[rx+2], topRow[rx+3] = px[0], px[1], px[2], px[3]
			botRow[lx], botRow[lx+1], botRow[lx+2], botRow[lx+3] = px[0], px[1], px[2], px[3]
			botRow[rx], botRow[rx+1], botRow[rx+2], botRow[rx+3] = px[0], px[1], px[2], px[3]
		}
	}
}

// Home, standby and onboarding share the exact same full-window radial backdrop
// so switching pages or opening the dock never produces brightness shifts or seams.
func sceneBackdrop(st *State, dragTint bool) {
	type backdropColors struct {
		center, edge s.Color
	}
	type backdropTarget struct {
		center, edge, accent s.Color
	}
	type backdropKey struct {
		w, h         int
		center, edge s.Color
	}

	anim := motion.GlideColor(motion.Theme)
	pal0 := ui.Untrack(st.Theme.Palette.Get)
	centerCol := ui.NewAnimatedColor(pal0.Surface.Stage, anim)
	edgeCol := ui.NewAnimatedColor(pal0.Surface.VignetteEdge, anim)
	var accentCol *ui.AnimatedColor
	if dragTint {
		accentCol = ui.NewAnimatedColor(pal0.Accent.Foreground, anim)
	}

	var (
		targetReady  bool
		repaintReady bool
		cached       backdropKey
		bitmap       *ui.Bitmap
		bufs         [2]*image.RGBA
		nextBuf      int
	)
	ui.Watch(func() backdropTarget {
		pal := st.Theme.Palette.Get()
		t := backdropTarget{center: pal.Surface.Stage, edge: pal.Surface.VignetteEdge}
		if dragTint {
			t.accent = pal.Accent.Foreground
		}
		return t
	}, func(next, prev backdropTarget) {
		if !targetReady {
			targetReady = true
			return
		}
		if next.center != prev.center {
			centerCol.Animate(next.center, anim)
		}
		if next.edge != prev.edge {
			edgeCol.Animate(next.edge, anim)
		}
		if dragTint && next.accent != prev.accent {
			if st.dragOver.Peek() {
				accentCol.Animate(next.accent, anim)
			} else {
				accentCol.Jump(next.accent)
			}
		}
	})

	bg := ui.Box().PassThrough(true).Style(fullArea).Draw(func(p *ui.Painter, r ui.Rect) {
		accelerated := p.Accelerated()
		if st.hasWindow && !st.gpuReady && accelerated {
			st.gpuReady = true
			if st.OnGPUReady != nil {
				st.OnGPUReady(p.Preferences())
			}
		}
		center := centerCol.Peek()
		if dragTint && st.dragOver.Peek() {
			center = center.Mix(accentCol.Peek(), 0.14)
		}
		edge := edgeCol.Peek()
		if accelerated {
			p.FillRadialGradient(r, ui.RadialGradient{
				Oklab: true,
				Stops: []ui.GradientStop{
					{Color: center, At: 0},
					{Color: edge, At: 1},
				},
			}, 0)
			return
		}
		if center == edge {
			p.Fill(r, center, 0)
			return
		}
		// The CPU rasterizer mixes Oklab per pixel across the whole window.
		// Sample a small 1D Oklab LUT via MyGo's style.Color.MixOklab into a
		// compact reusable bitmap and stretch it smoothly.
		w, h := backdropBitmapSize(r)
		key := backdropKey{w: w, h: h, center: center, edge: edge}
		if bitmap == nil || key != cached {
			buf := bufs[nextBuf]
			if buf == nil || buf.Bounds().Dx() != w || buf.Bounds().Dy() != h {
				buf = image.NewRGBA(image.Rect(0, 0, w, h))
				bufs[nextBuf] = buf
			}
			fillRadialOklab(buf, center, edge)
			if bitmap == nil {
				bitmap = ui.NewBitmap(buf)
			} else {
				bitmap.Update(buf)
			}
			nextBuf = 1 - nextBuf
			cached = key
		}
		p.Image(bitmap, r, ui.FillBox)
	})
	ui.Watch(func() backdropColors {
		center := centerCol.Get()
		if dragTint && st.dragOver.Get() {
			center = center.Mix(accentCol.Get(), 0.14)
		}
		return backdropColors{center: center, edge: edgeCol.Get()}
	}, func(_, _ backdropColors) {
		if !repaintReady {
			repaintReady = true
			return
		}
		bg.Repaint()
	})
	ui.OnCleanup(func() {
		bitmap = nil
		bufs = [2]*image.RGBA{}
	})
}

func stageView(st *State, ready func() bool) {
	c := ui.Current()
	stageSteering(st)
	ui.Shortcut(0, ui.KeySpace, func() {
		if st.stageShortcutAllowed(c) && !st.FullScreen.Peek() && !st.InspectorOpen.Peek() && ui.Untrack(st.phase) == phaseLive {
			st.PreviewLive.Update(func(on bool) bool { return !on })
		}
	})

	stageOverlays(st)
	ui.Show(func() bool { return visibleControls(st) }, func() {
		// Soft bottom gradient scrim over live video so the floating Liquid Glass
		// dock keeps crisp contrast over bright game effects.
		ui.Show(func() bool { return st.phase() == phaseLive && st.AutoDock.Get() }, func() {
			ui.Box().PassThrough(true).Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(104),
				ui.Animate(motion.Fade), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
				s.Dynamic(func() s.Attr {
					pal := st.Theme.Palette.Get()
					scrim := pal.Surface.VideoWell.Alpha(0.58)
					if !pal.Dark {
						scrim = pal.Surface.VideoWell.Alpha(0.36)
					}
					return ui.GradientFill(ui.LinearGradient{
						From:  s.Transparent,
						To:    scrim,
						Angle: 180,
					})
				}),
			)
		})

		// Liquid Glass merged top-left stage bar: Return Home + interactive On-Air nameplate.
		topBar := components.GlassGroup(st.StageTheme, st.StageTheme.Controls.Peek().PillRadius, theme.Space20)
		topBar.Style(
			s.Position(s.Absolute),
			s.Top(belowCaption(ui.Current())),
			s.Left(theme.Space16),
			s.Align(s.Center),
			s.Gap(theme.Space08),
			ui.Animate(motion.DepthOverlay),
			s.Enter(s.Opacity(0), s.Y(-theme.Space12), s.Scale(0.95)),
			s.Exit(s.Opacity(0)),
		).Children(func() {
			topBar.Pane(components.IconButton(st.StageTheme, components.IconButtonOptions{
				Label:   "返回首页",
				Tooltip: "返回首页 · Esc",
				Icon:    icons.ChevronLeft,
				Round:   true,
				Glass:   false,
				OnClick: func() { st.setPage(Home) },
			}))
			ui.Show(func() bool { return st.sourceCount() > 0 && !(st.InspectorOpen.Get() && compactStage(st)) }, func() {
				pillLabel := func() string {
					if id := st.PlayingSource.Get(); id != "" {
						return sourceName(st, id)
					}
					for _, c := range st.Workspace.Get().Casters {
						if c.Enabled && !c.Muted {
							return c.Name
						}
					}
					return ""
				}
				pill := components.StagePill(st.StageTheme, "当前在播", "", nil, func() {
					components.LiveDot(st.StageTheme, func() bool { return st.phase() == phaseLive && st.PreviewLive.Get() }, func() s.Color {
						if id := st.PlayingSource.Get(); id != "" {
							return sourceInk(st, id)
						}
						return st.StageTheme.Palette.Get().Accent.Foreground
					})
					ui.Text(pillLabel).
						Style(s.SingleLine(true), s.FontWeight(s.Medium)).
						ContentTransition(motion.TextMorph)
					ui.Show(func() bool { return st.phase() != phaseLive }, func() {
						components.Label(st.StageTheme, func() string {
							switch st.phase() {
							case phaseResolving:
								return "· 连接中"
							case phaseAligning:
								return "· 同步中"
							default:
								return "· 中断"
							}
						}, theme.TextCaption, true)
					}, func() {
						ui.Show(func() bool { return st.sourceCount() > 1 }, func() {
							components.Label(st.StageTheme, func() string {
								return fmt.Sprintf("· %d 路", st.sourceCount())
							}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
						})
					})
				})
				topBar.Pane(pill)
			})
			ui.Show(func() bool { return st.SteerHint.Get() != "" }, func() {
				topBar.Pane(components.StagePill(st.StageTheme, "切换提示", "", nil, func() {
					components.Label(st.StageTheme, st.SteerHint.Get, theme.TextSmall, false).Style(s.SingleLine(true))
				}))
			})
			ui.Show(func() bool { return st.TempFocus.Get() != "" }, func() {
				topBar.Pane(components.StagePill(st.StageTheme, "临时聚焦", "", nil, func() {
					ui.Text(func() string { return "聚焦 · " + sourceName(st, st.TempFocus.Get()) }).
						Style(s.SingleLine(true), s.FontWeight(s.Medium))
				}))
			})
		})

		ui.Show(func() bool { return ready() && st.AutoDock.Get() }, func() { playbackDock(st) })
	})
}

func pipCorners(st *State) [4]ui.Point {
	vw := float32(st.ViewportWidth.Peek())
	vh := float32(st.ViewportHeight.Peek())
	if st.InspectorOpen.Peek() && !st.FullScreen.Peek() {
		vw -= ui.Untrack(func() float32 { return dockWidth(st) }) + 2*theme.Space16
	}
	w := min(theme.DefaultLayout.PiPMaxWidth, vw*0.25)
	h := w * 9 / 16
	leftX := theme.Space16
	rightEdge := vw - theme.Space16
	rightX := max(leftX, rightEdge-w)
	topY, bottomInset := theme.Space16, theme.Space16
	if !st.FullScreen.Peek() {
		topY = theme.DefaultLayout.Titlebar + theme.Space24 + st.Theme.Controls.Peek().Height
		bottomInset = theme.DefaultLayout.DockOffset + theme.Space24 + st.Theme.Controls.Peek().Height
	}
	bottomY := max(topY, vh-bottomInset-h)
	return [4]ui.Point{
		{X: leftX, Y: topY},
		{X: rightX, Y: topY},
		{X: leftX, Y: bottomY},
		{X: rightX, Y: bottomY},
	}
}

func nearestCorner(pt ui.Point, corners [4]ui.Point) (int, ui.Point) {
	best, dist := 3, float32(math.Inf(1))
	for i, c := range corners {
		dx, dy := c.X-pt.X, c.Y-pt.Y
		if d := dx*dx + dy*dy; d < dist {
			best, dist = i, d
		}
	}
	return best, corners[best]
}

func cameraLayer(st *State) {
	ui.For(func() []string {
		v := st.camera.Get()
		if st.VisualMode.Get() == 1 && (!v.region.Empty() || (v.missing && !st.FullScreen.Get())) {
			return []string{v.source}
		}
		return nil
	}, func(id string) string { return id }, func(id string) {
		bitmap := st.cameraBitmap
		region := st.camera.Peek().region
		corners := pipCorners(st)
		offset := ui.NewSignal(corners[st.pipCorner.Peek()])
		dragging := ui.NewSignal(false)

		type layoutKey struct {
			w, h       int
			open, full bool
			scale      float32
		}
		ui.Watch(func() layoutKey {
			return layoutKey{st.ViewportWidth.Get(), st.ViewportHeight.Get(), st.InspectorOpen.Get(), st.FullScreen.Get(), st.Theme.Controls.Get().Height}
		}, func(_, _ layoutKey) {
			if !dragging.Peek() {
				c := pipCorners(st)
				offset.Set(c[st.pipCorner.Peek()])
			}
		})

		pip := components.GlassPanel(ui.Box(), st.StageTheme, 0.20).
			Label("主播镜头层").
			PassThrough(st.FullScreen.Get).
			Draggable(offset, ui.DraggableOptions{
				Animation: motion.PiPThrow,
				Dragging:  dragging,
				Snap: func(pt ui.Point) ui.Point {
					idx, target := nearestCorner(pt, pipCorners(st))
					st.pipCorner.Set(idx)
					return target
				},
			}).
			Style(
				s.Position(s.Absolute),
				s.Left(0), s.Top(0),
				s.Width(s.Percent(25)), s.MaxWidth(theme.DefaultLayout.PiPMaxWidth), s.AspectRatio(16.0/9),
				s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorGrab),
				ui.Animate(motion.Flight("camera-layer", motion.Panel)),
				s.Enter(s.Opacity(0), s.Y(10), s.Scale(0.96)),
				s.Exit(s.Opacity(0), s.Scale(0.97)),
				s.Dynamic(func() s.Attr {
					p := st.StageTheme.Palette.Get()
					m := st.StageTheme.Controls.Get()
					attr := s.Of(s.Radius(m.Radius))
					if dragging.Get() {
						attr = s.Of(attr,
							s.Scale(1.03),
							s.Cursor(s.CursorGrabbing),
							s.BorderColor(p.Accent.Foreground),
						)
					}
					return attr
				}),
			)
		pip.Children(func() {
			ui.Show(func() bool { return !st.camera.Get().region.Empty() }, func() {
				view := ui.Box().PassThrough(true).Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(p *ui.Painter, dst ui.Rect) {
					if current := st.camera.Peek(); current.source == id {
						region = current.region
					}
					src := region
					if src.Empty() {
						return
					}
					scale := min(dst.W/src.W, dst.H/src.H)
					w, h := src.W*scale, src.H*scale
					dst = ui.Rect{X: dst.X + (dst.W-w)/2, Y: dst.Y + (dst.H-h)/2, W: w, H: h}
					p.ImageRegion(bitmap, src, dst)
				})
				st.cameraView = view
				ui.OnCleanup(func() {
					if st.cameraView == view {
						st.cameraView = ui.Element{}
					}
				})
			}, func() {
				ui.Column().PassThrough(true).Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space04)).Children(func() {
					ui.Icon(icons.Monitor.SVG()).Style(s.Dynamic(func() s.Attr {
						sz := st.StageTheme.Controls.Get().Icon
						return s.Of(s.Width(sz), s.Height(sz), s.TextColor(st.StageTheme.Palette.Get().Stage.Muted))
					}))
					components.Label(st.StageTheme, func() string {
						if name := sourceName(st, id); name != "" {
							return name
						}
						return "暂无镜头"
					}, theme.TextCaption, true)
				})
			})
		})
	})
}

var delayNames = [...]string{"低延迟", "均衡", "优先整句"}
var delayNotes = [...]string{"更接近直播进度，留给同步的时间较短", "兼顾直播进度与解说衔接", "多等一会儿，给同步和整句切换留出更多时间"}

func delaySelector(st *State, store *theme.Store) {
	items := make([]components.SegmentItem, 0, 3)
	for i, n := range DelayOptions {
		items = append(items, components.SegmentItem{Label: fmt.Sprintf("%s %d 秒", delayNames[i], n), Tooltip: delayNotes[i]})
	}
	components.Label(store, "播放延迟", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
	components.Segmented(store, st.DelayIndex, "播放延迟档位", items, true, st.sfxTick)
	components.Label(store, func() string { return delayNotes[st.DelayIndex.Get()] }, theme.TextSmall, true)
}

func stageDelaySelector(st *State, store *theme.Store) {
	items := make([]components.SegmentItem, 0, 3)
	for i, n := range DelayOptions {
		items = append(items, components.SegmentItem{Label: fmt.Sprintf("%s %d 秒", delayNames[i], n), Tooltip: delayNotes[i]})
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		components.Label(store, "播放延迟", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
		ui.Show(func() bool {
			return appliedSeconds(st) != st.DelaySeconds()
		}, func() {
			components.Label(store, func() string {
				if appliedSeconds(st) == 0 {
					return fmt.Sprintf("当前实时 · 目标 %d 秒", st.DelaySeconds())
				}
				return fmt.Sprintf("%d → %d 秒", appliedSeconds(st), st.DelaySeconds())
			}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
		})
	})
	components.Segmented(store, st.DelayIndex, "播放延迟档位", items, true, st.sfxTick)
}

func appliedSeconds(st *State) int {
	if st.sourceCount() == 1 || st.Monitor.Get().Direct {
		return 0
	}
	if n := st.Monitor.Get().AppliedDelay; n > 0 {
		return n
	}
	return st.DelaySeconds()
}

func qualityIconFor(q string) *ui.SVG {
	switch q {
	case "low":
		return icons.QualityLD.SVG()
	case "medium":
		return icons.QualitySD.SVG()
	default:
		return icons.QualityHD.SVG()
	}
}

func qualityTierName(q string) string {
	switch q {
	case "low":
		return "低"
	case "medium":
		return "中"
	case "high":
		return "高"
	default:
		return "自动"
	}
}

func fullscreenExitControl(st *State) {
	ui.Box().
		OnHover(st.fullExitHover.Set).
		Style(
			s.Position(s.Absolute),
			s.Right(theme.Space20),
			s.Bottom(theme.Space20),
			s.ZIndex(15),
			ui.Animate(motion.FullScreenExit),
			s.Enter(s.Opacity(0), s.Y(theme.Space12), s.Scale(0.94)),
			s.Exit(s.Opacity(0), s.Y(theme.Space10), s.Scale(0.95)),
		).
		Children(func() {
			components.Button(st.StageTheme, components.ButtonOptions{
				Label:   "退出全屏",
				Tooltip: "退出全屏 · Esc",
				Icon:    icons.Minimize,
				Round:   true,
				Glass:   true,
				OnClick: func() { st.fullscreen(false) },
			})
		})
}

func playbackDock(st *State) {
	disabled := func() bool { return st.phase() != phaseLive }
	locked := func() bool { return st.sourceCount() < 2 }
	store := st.StageTheme
	compact := func() bool { return st.InspectorOpen.Get() && compactStage(st) }
	seconds := func() string {
		if st.sourceCount() == 1 {
			return "实时"
		}
		if locked() {
			return ""
		}
		if st.Monitor.Get().Direct {
			return "实时"
		}
		if compact() {
			return fmt.Sprintf("%ds", appliedSeconds(st))
		}
		return fmt.Sprintf("%d 秒", appliedSeconds(st))
	}
	qualityManual := func() bool {
		ws := st.Workspace.Get()
		if ws.Settings.Quality != "" {
			return true
		}
		for _, c := range ws.Casters {
			if c.Quality != "" {
				return true
			}
		}
		return false
	}

	ui.Column().PassThrough(true).Style(s.Position(s.Absolute), s.Bottom(theme.DefaultLayout.DockOffset), s.Left(theme.Space08), s.Right(theme.Space08), s.Align(s.Center), s.Gap(theme.Space06)).Children(func() {
		ui.Show(func() bool { return st.diagnostics.Get() && st.phase() == phaseLive && !compact() }, func() { programTrack(st) })
		var delayBtn, qualityBtn, replayBtn ui.Element
		button := func(opts components.IconButtonOptions) ui.Element {
			return components.IconButton(store, opts).Style(s.Dynamic(func() s.Attr {
				h := store.Controls.Get().Height
				if compact() {
					h = min(24, store.Controls.Get().InlineHeight)
				}
				return s.Of(s.Width(h), s.Height(h))
			}))
		}
		components.ActionDock(store, "导播控制坞", func() {
			button(components.IconButtonOptions{Label: "播放或暂停预览", Tooltip: "播放 / 暂停 · Space", Disabled: disabled, IconFunc: func() *ui.SVG {
				if !disabled() && st.PreviewLive.Get() {
					return icons.Pause.SVG()
				}
				return icons.Play.SVG()
			}, OnClick: func() { st.PreviewLive.Set(!st.PreviewLive.Peek()) }})
			button(components.IconButtonOptions{Label: "刷新直播", Tooltip: "刷新直播", Icon: icons.Refresh, Disabled: func() bool { return st.sourceCount() == 0 }, OnClick: func() {
				if !st.PreviewLive.Peek() {
					st.PreviewLive.Set(true)
				} else if st.Refresh != nil {
					st.Refresh()
				}
			}})
			button(components.IconButtonOptions{
				Label:    "静音切换",
				Disabled: func() bool { return disabled() || st.SilentMode },
				Selected: func() bool { return !disabled() && (st.SilentMode || st.Muted.Get()) },
				IconFunc: func() *ui.SVG {
					if st.SilentMode || st.Muted.Get() {
						return icons.VolumeX.SVG()
					}
					return icons.Volume2.SVG()
				},
				OnClick: func() { st.Muted.Set(!st.Muted.Peek()); st.sfxTick() },
			}).Tooltip(func() string {
				if st.SilentMode {
					return "静音预览已由启动参数强制开启"
				}
				if disabled() {
					if st.Muted.Get() {
						return "未就绪（当前全局静音，出画后生效）"
					}
					return "未就绪（当前未静音，出画后生效）"
				}
				if st.Muted.Get() {
					return "取消全局静音（当前已静音）"
				}
				return "全局静音（当前已开启声音）"
			})
		}, func() {
			toggleDelay := func() {
				if ui.Untrack(locked) {
					return
				}
				st.togglePopover(PopoverDelay)
			}
			delayBtn = components.Button(store, components.ButtonOptions{Label: "播放延迟", Disabled: locked, Icon: icons.Clock, Kind: components.SubtleButton, Selected: st.DelayOpen.Get, Text: seconds, OnClick: toggleDelay}).Tooltip(func() string {
				if st.nonMatchOnly() {
					return fmt.Sprintf("当前为非比赛单路实时直看，暂未启用 %d 秒导播延迟", st.DelaySeconds())
				}
				if st.sourceCount() == 1 {
					return fmt.Sprintf("单路实时直看（加入两路以上比赛源后启用 %d 秒延迟）", st.DelaySeconds())
				}
				if locked() {
					return "加入两路以上直播间后可调整导播延迟"
				}
				if st.Monitor.Get().Direct {
					return fmt.Sprintf("正在从实时切入目标 %d 秒延迟", st.DelaySeconds())
				}
				if app := appliedSeconds(st); app != st.DelaySeconds() {
					return fmt.Sprintf("实际延迟 %d 秒 · 目标 %d 秒", app, st.DelaySeconds())
				}
				return fmt.Sprintf("播放延迟 · 当前 %d 秒", st.DelaySeconds())
			}).Style(
				s.FontFeatures("tnum"),
				s.Dynamic(func() s.Attr {
					if compact() {
						h := min(24, store.Controls.Get().InlineHeight)
						return s.Of(s.Height(h), s.Padding(0, theme.Space04))
					}
					return s.Padding(0, theme.Space10)
				}),
			)
			qualityBtn = button(components.IconButtonOptions{
				Label:    "清晰度",
				Selected: func() bool { return st.QualityOpen.Get() || qualityManual() },
				IconFunc: func() *ui.SVG { return qualityIconFor(st.Workspace.Get().Settings.Quality) },
				OnClick:  func() { st.togglePopover(PopoverQuality) },
			}).Tooltip(func() string {
				return "清晰度 · " + qualityTierName(st.Workspace.Get().Settings.Quality)
			})
		}, func() {
			replayBtn = button(components.IconButtonOptions{
				Label:    "高能与回看",
				Tooltip:  "高能与回看 · F9",
				Icon:     icons.Scissors,
				Disabled: func() bool { return disabled() || st.exportBusy.Get() != "" },
				Selected: func() bool { return st.ReplayOpen.Get() },
				OnClick:  func() { st.togglePopover(PopoverReplay) },
			})
			button(components.IconButtonOptions{Label: "画中画", Tooltip: "画中画", Icon: icons.PictureInPicture, Disabled: disabled, Selected: func() bool { return !disabled() && st.VisualMode.Get() == 1 }, OnClick: func() { st.VisualMode.Set(1 - st.VisualMode.Peek()); st.sfxTick() }})
			ui.Show(func() bool {
				return st.diagnostics.Get() && !compact() && !disabled() && st.PreviewLive.Get() && st.Monitor.Get().MeterReady
			}, func() { loudnessMeter(st) })
			ui.Show(func() bool { return st.phase() == phaseLive }, func() {
				button(components.IconButtonOptions{
					Label: "节目画面全屏", Tooltip: "全屏 · F11", Icon: icons.Maximize,
					OnClick: func() { st.fullscreen(true) },
				})
			})
		})

		// Playback Delay Popover
		delayWidth := func() float32 {
			if compact() {
				return theme.DefaultLayout.StagePopoverCompact
			}
			return theme.DefaultLayout.StagePopoverWide
		}
		ui.PopoverBase(delayBtn, st.DelayOpen, func(panel ui.Element) {
			components.StagePopoverPanel(panel, store, delayWidth)
			ui.Show(compact, func() {
				components.Label(store, "播放延迟", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
				for i, n := range DelayOptions {
					components.Button(store, components.ButtonOptions{Label: fmt.Sprintf("%s %d 秒", delayNames[i], n), Tooltip: delayNotes[i], Selected: func() bool { return st.DelayIndex.Get() == i }, OnClick: func() { st.DelayIndex.Set(i); st.setPopover(PopoverNone); st.sfxTick() }}).Style(s.Width(s.Fill))
				}
			}, func() { stageDelaySelector(st, store) })
		}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10, EdgeMargin: 12})

		// Stream Quality Popover (Global + optional per-caster overrides)
		qualityWidth := func() float32 {
			if compact() {
				return theme.DefaultLayout.StagePopoverCompact
			}
			return theme.DefaultLayout.StagePopoverNarrow
		}
		ui.PopoverBase(qualityBtn, st.QualityOpen, func(panel ui.Element) {
			components.StagePopoverPanel(panel, store, qualityWidth)
			qualityPopoverContent(st, store)
		}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10, EdgeMargin: 12})

		replayPopover(st, store, replayBtn, compact)
	})
}

func qualityPopoverContent(st *State, store *theme.Store) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		components.Label(store, "清晰度", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
		components.Label(store, func() string {
			id := st.PlayingSource.Get()
			if id == "" {
				return ""
			}
			f := statusFor(st, id).Format
			if f.Height == 0 {
				return ""
			}
			if f.FPS > 0 {
				return fmt.Sprintf("%dp · %.0ffps", min(f.Width, f.Height), f.FPS)
			}
			return strconv.Itoa(min(f.Width, f.Height)) + "p"
		}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
	})
	globalQuality(st, store)

	ui.Show(func() bool { return len(st.Workspace.Get().Casters) > 0 }, func() {
		components.HairlineH(store)
		components.Label(store, "单路覆盖", theme.TextCaption, true)
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space08)).Children(func() {
			ui.For(func() []string { return st.sourceOrder() }, func(id string) string { return id }, func(id string) {
				caster := func() config.Caster {
					for _, c := range st.Workspace.Get().Casters {
						if c.ID == id {
							return c
						}
					}
					return config.Caster{ID: id}
				}
				initial := ui.Untrack(caster)
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space04)).Children(func() {
					line(func() {
						sourceAvatar(st, st.preset(initial), nil)
						components.Label(store, func() string { return caster().Name }, theme.TextSmall, false).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(s.Medium))
						components.Label(store, func() string {
							f := statusFor(st, initial.ID).Format
							if f.Height == 0 {
								return ""
							}
							return strconv.Itoa(min(f.Width, f.Height)) + "p"
						}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
					})
					qualitySelectorNamed(store, "清晰度 "+initial.Name, "跟随", func() string { return caster().Quality }, func(q string) error {
						return st.changeCaster(initial.ID, func(c *config.Caster) { c.Quality = q })
					}, st.sfxTick)
				})
			})
		})
	})
}
