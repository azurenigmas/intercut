package shell

import (
	"context"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func pageScrollView() ui.Element {
	return ui.ScrollView().Scrollbars(false).Style(s.Width(s.Fill), s.Height(s.Fill))
}

func View(st *State) {
	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	st.Theme.Bind(c)
	if st.OnAppearance != nil {
		type appearanceKey struct {
			appearance theme.Appearance
			live       bool
		}
		ui.Watch(func() appearanceKey {
			return appearanceKey{
				appearance: st.Theme.Settings.Get().Appearance,
				live:       st.Page.Get() == Stage && st.hasPicture.Get(),
			}
		}, func(_, _ appearanceKey) {
			st.OnAppearance(st.Theme.Settings.Peek())
		})
	}
	st.toast = c.AddToast
	bindSettings(c, st)
	ui.Effect(func() { st.diagOn.Store(st.diagnostics.Get()) })

	nav := sceneMotion(st)
	// A temporary resync keeps the last frame. A terminal loss returns to
	// the normal stage, where standby explains the failure.
	ui.Watch(func() bool {
		return st.FullScreen.Get() && (st.Page.Get() != Stage || !st.hasPicture.Get() || st.phase() == phaseStandby)
	}, func(exit, _ bool) {
		if exit {
			st.fullscreen(false)
		}
	})
	var cancelIdle func()
	var cancelFullExit func()
	stopFullExitTimer := func() {
		if cancelFullExit != nil {
			cancelFullExit()
			cancelFullExit = nil
		}
	}
	scheduleFullExitHide := func(after time.Duration) {
		stopFullExitTimer()
		cancelFullExit = c.After(after, func() {
			cancelFullExit = nil
			if !st.fullExitHover.Peek() {
				st.fullExitShown.Set(false)
			}
		})
	}
	wake := func() {
		if cancelIdle != nil {
			cancelIdle()
			cancelIdle = nil
		}
		st.idle.Set(false)
		if st.Page.Peek() == Stage && !st.FullScreen.Peek() && st.PreviewLive.Peek() && st.hasPicture.Peek() && !st.InspectorOpen.Peek() && st.popover() == PopoverNone {
			cancelIdle = c.After(3*time.Second, func() { st.idle.Set(true) })
		}
	}
	type chromeState struct {
		page                                           Page
		full                                           bool
		picture, open, delay, quality, replay, running bool
	}
	ui.Watch(func() chromeState {
		return chromeState{st.Page.Get(), st.FullScreen.Get(), st.hasPicture.Get(), st.InspectorOpen.Get(),
			st.DelayOpen.Get(), st.QualityOpen.Get(), st.ReplayOpen.Get(), st.PreviewLive.Get()}
	}, func(_, _ chromeState) { wake() })
	ui.Watch(st.FullScreen.Get, func(_, _ bool) {
		stopFullExitTimer()
		st.fullExitShown.Set(false)
		st.fullExitHover.Set(false)
	})
	ui.Watch(st.fullExitHover.Get, func(hover, _ bool) {
		if !st.FullScreen.Peek() {
			return
		}
		if hover {
			stopFullExitTimer()
			st.fullExitShown.Set(true)
			return
		}
		vh := float32(st.ViewportHeight.Peek())
		if vh > 0 && st.pointer.Y >= vh-96 {
			scheduleFullExitHide(2200 * time.Millisecond)
		} else {
			scheduleFullExitHide(380 * time.Millisecond)
		}
	})
	ui.OnCleanup(func() {
		if cancelIdle != nil {
			cancelIdle()
		}
		stopFullExitTimer()
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		// Text fields and inline editors exit first; a second Escape then
		// dismisses the popover, dock, dialog or page in order.
		if c.FocusTakesText() {
			c.Blur()
			return
		}
		switch {
		case st.versionOpen.Peek():
			st.versionOpen.Set(false)
		case st.accountsOpen.Peek():
			st.accountsOpen.Set(false)
		case st.pasteHint.Peek() != "":
			st.closePaste()
		case st.guide.Peek() >= 0:
			st.finishGuide()
		case st.FullScreen.Peek():
			st.fullscreen(false)
		case st.popover() != PopoverNone:
			st.setPopover(PopoverNone)
		case st.offer.Peek().key != "":
			st.dismissOffer()
		case st.Page.Peek() == Specimen:
			st.setPage(About)
		case st.Page.Peek() == Stage && st.InspectorOpen.Peek():
			st.setDock(false, true)
		case st.Page.Peek() != Home:
			st.setPage(Home)
		}
	})
	ui.Shortcut(0, ui.KeyF11, func() {
		if st.stageShortcutAllowed(c) && (nav.stage.Peek() >= 1 || st.FullScreen.Peek()) {
			st.fullscreen(!st.FullScreen.Peek())
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyB, func() {
		if st.stageShortcutAllowed(c) && !st.FullScreen.Peek() {
			st.setDock(!st.InspectorOpen.Peek(), true)
		}
	})

	// The root fills the content area. Its measured size would arrive one layout late.
	viewport := c.Size().Get
	// Links drop onto Home, Stage and Preferences only, never under a dialog.
	canDrop := func() bool {
		p := st.Page.Peek()
		return (p == Home || p == Stage || p == Preferences) && !st.FullScreen.Peek() && st.guide.Peek() < 0 &&
			!st.accountsOpen.Peek() && !st.versionOpen.Peek() && !st.blockStageImport()
	}
	drop := transfer.DropOptions{Formats: []transfer.Format{transfer.URIList, transfer.Text, transfer.FileList}, Operations: transfer.Copy | transfer.Move}
	root := ui.Box().OnPointerMove(func(x, y float32) {
		st.pointer = ui.Point{X: x, Y: y}
		if st.Page.Peek() != Stage {
			return
		}
		if st.FullScreen.Peek() {
			vh := float32(st.ViewportHeight.Peek())
			if sz := ui.Untrack(viewport); sz.Height > 0 {
				vh = sz.Height
			}
			const hotZone float32 = 96
			if vh > 0 && y >= vh-hotZone {
				st.fullExitShown.Set(true)
				if !st.fullExitHover.Peek() {
					scheduleFullExitHide(2200 * time.Millisecond)
				}
			} else if st.fullExitShown.Peek() && !st.fullExitHover.Peek() {
				scheduleFullExitHide(380 * time.Millisecond)
			}
			return
		}
		wake()
	}).OnDataDragOver(func(_ transfer.Offer, in bool) { st.dragOver.Set(in && canDrop()) }).OnFileDragMove(st.dropAt.Set).OnDataDrop(drop, func(d transfer.Drop) {
		if !canDrop() {
			return
		}
		if raw := dropText(d); raw != "" {
			at := st.pointer
			if st.DragPoint != nil {
				at = st.DragPoint()
			}
			st.dropAt.Set(at)
			// A drop can supersede a pending text submission. Its callback
			// will no longer run to release the field's busy indicator.
			st.cancelImports()
			submitLinks(c, ctx, st, raw, func(key string) {
				if key == "" {
					return
				}
				st.dropColor.Set(key)
				c.After(motion.Aperture, func() {
					if st.dropColor.Peek() == key {
						st.dropColor.Set("")
					}
				})
				if st.Page.Peek() == Home {
					st.setPage(Stage)
				}
			})
		}
	}).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip),
		ui.Animate(motion.ThemeSurface),
		s.Dynamic(func() s.Attr {
			p := st.Theme.Palette.Get()
			return s.Of(s.Background(p.Surface.VignetteEdge), s.TextColor(p.Text.Default))
		}),
	)

	importToasts(st, viewport)
	accountDialog(st)
	versionDialog(ctx, st)
	root.Children(func() {
		// Single shared full-window radial backdrop for Home, Stage standby,
		// and Onboarding so transitions never stack or repaint duplicate backdrops.
		sceneBackdrop(st, true)
		ui.Box().PassThrough(true).Style(fullArea).Hidden(func() bool { return nav.stage.Get() == 1 || st.guide.Get() >= 0 }).Children(func() {
			welcomeView(st, viewport, nav)
		})
		stageLayout(ctx, st, viewport, nav)
		sections(ctx, st, nav)
		ui.Show(func() bool { return st.Page.Get() == Specimen }, func() {
			specimenView(st)
		})
		ui.Show(func() bool { return !st.FullScreen.Get() }, func() {
			dragOverlay(st)
			pasteNotice(st)
			guideView(st)
			titleBar(st)
		})
	})
}

func bindSettings(c *ui.Context, st *State) {
	current := func() config.InterfaceSettings {
		a := st.Theme.Settings.Get()
		return config.InterfaceSettings{Appearance: int(a.Appearance), Accent: int(a.Accent), FontSize: a.UIFontSize, ClipboardOff: !st.ClipboardWatch.Get(), HideDock: !st.AutoDock.Get(), Diagnostics: st.diagnostics.Get(), SoundOff: !st.SoundFX.Get()}
	}
	var reverting bool
	ui.Watch(current, func(next, prev config.InterfaceSettings) {
		if prev.FontSize == 0 {
			return
		}
		if reverting {
			reverting = false
			return
		}
		ws := st.Workspace.Peek()
		if ws.Interface != nil && *ws.Interface == next {
			return
		}
		ws.Interface = &next
		if err := st.storeWorkspace(ws); err != nil {
			reverting = true
			st.Theme.Settings.Set(theme.Settings{Appearance: theme.Appearance(prev.Appearance), Accent: theme.Accent(prev.Accent), UIFontSize: prev.FontSize}.Normalized())
			st.ClipboardWatch.Set(!prev.ClipboardOff)
			st.AutoDock.Set(!prev.HideDock)
			st.diagnostics.Set(prev.Diagnostics)
			st.SoundFX.Set(!prev.SoundOff)
			saveError(c, err)
		}
	})
	ui.Watch(st.CutFlash.Get, func(v, prev bool) {
		ws := st.Workspace.Peek()
		if ws.Settings.HideCutFlash == !v {
			return
		}
		ws.Settings.HideCutFlash = !v
		if err := st.storeWorkspace(ws); err != nil {
			st.CutFlash.Set(prev)
			saveError(c, err)
		}
	})
	type playback struct{ on, muted bool }
	ui.Watch(func() playback {
		return playback{st.Page.Get() == Stage && st.PreviewLive.Get() && st.sourceCount() > 0, st.Muted.Get()}
	}, func(v, _ playback) {
		if st.Playback != nil {
			st.Playback(v.on, v.muted)
		}
	})
	ui.Watch(st.DelayIndex.Get, func(v, prev int) {
		ws := st.Workspace.Peek()
		seconds := st.DelaySeconds()
		if v == prev || ws.Settings.BufferSeconds == seconds {
			return
		}
		ws.Settings.BufferSeconds = seconds
		if err := st.storeWorkspace(ws); err != nil {
			st.DelayIndex.Set(prev)
			saveError(c, err)
		}
	})
	ui.Watch(st.VisualMode.Get, func(v, prev int) {
		ws := st.Workspace.Peek()
		mode := config.ModeSwitch
		if v == 1 {
			mode = config.ModePiP
		}
		if v == prev || ws.Settings.VisualMode == mode {
			return
		}
		ws.Settings.VisualMode = mode
		if err := st.storeWorkspace(ws); err != nil {
			st.VisualMode.Set(prev)
			saveError(c, err)
		}
	})
}

func belowCaption(c *ui.Context) func() s.Length {
	bar := c.TitleBar()
	return func() s.Length { return s.Px(max(bar.Get().Height, theme.DefaultLayout.Titlebar) + theme.Space12) }
}
