// Package window manages Intercut's native MyGo window lifecycle.
package window

import (
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/shell"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

type Options struct {
	Theme     theme.Settings
	Workspace config.Workspace
	Roster    []shell.Preset
	Clipboard bool
	Configure func(*shell.State)
}

func Open(opts Options) (*mygo.Window, *shell.State) {
	cfg := opts.Theme.Normalized()
	st := shell.NewState(cfg, opts.Workspace)
	st.MarkNativeWindow()
	st.SetRoster(opts.Roster)
	st.StartGuideIfNeeded()
	st.CheckRoom = platform.CheckRoom
	cfg = st.Theme.Settings.Peek()
	if opts.Configure != nil {
		opts.Configure(st)
	}
	warmup := newStageWarmup()
	if warmup != nil {
		st.OnGPUReady = warmup.trigger
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: "Intercut",
		Width: 1280, Height: 800,
		MinWidth: 640, MinHeight: 500,
		TitleBarStyle:   mygo.TitleBarHidden,
		TitleBarHeight:  int(theme.DefaultLayout.Titlebar),
		StateKey:        "intercut.main",
		BackgroundColor: cfg.HexBackground(),
		Content: ui.View(func() {
			shell.View(st)
		}),
	})
	warmup.bindClose(win)

	st.SetFullScreen = win.SetFullScreen
	var lastBg string
	var lastButtons mygo.ThemeSource
	applyAppearance := func(s theme.Settings) {
		if bg := s.HexBackground(); bg != lastBg {
			lastBg = bg
			win.SetBackgroundColor(bg)
		}
		buttons := windowButtonsTheme(s, st.LiveBackdrop())
		if buttons != lastButtons {
			lastButtons = buttons
			win.SetWindowButtonsTheme(buttons)
		}
	}
	st.OnAppearance = applyAppearance
	syncScreen := func() { win.Update(func() { st.FullScreen.Set(win.IsFullScreen()) }) }
	win.OnEnterFullScreen(syncScreen)
	win.OnLeaveFullScreen(syncScreen)
	st.DragPoint = func() ui.Point {
		pt := mygo.Screen.CursorScreenPoint()
		b := win.ContentBounds()
		return ui.Point{X: float32(pt.X - b.X), Y: float32(pt.Y - b.Y)}
	}
	syncSize := func() {
		w, h := win.ContentSize()
		if w > 0 && h > 0 {
			win.Update(func() {
				st.ViewportWidth.Set(w)
				st.ViewportHeight.Set(h)
			})
		}
	}
	win.OnReadyToShow(func() {
		applyAppearance(st.Theme.Settings.Peek())
		fitSavedBounds(win)
		syncScreen()
		syncSize()
	})
	win.OnResize(syncSize)
	if opts.Clipboard {
		watchClipboard(win, st)
	}
	return win, st
}

func windowButtonsTheme(s theme.Settings, liveVideo bool) mygo.ThemeSource {
	if s.Palette().Dark || liveVideo {
		return mygo.ThemeDark
	}
	return mygo.ThemeLight
}

// A remembered window may straddle the edge of a display after a DPI or
// monitor change. Keep the native caption in reach when we first show it.
func fitSavedBounds(win *mygo.Window) {
	if win.IsMaximized() || win.IsFullScreen() {
		return
	}
	b := win.Bounds()
	screen := mygo.Screen.DisplayNearestPoint(mygo.Point{X: b.X + b.Width/2, Y: b.Y + b.Height/2}).WorkArea
	if screen.Width <= 0 || screen.Height <= 0 {
		return
	}
	if b.Y >= screen.Y && b.X+b.Width <= screen.X+screen.Width && b.X+b.Width-145 >= screen.X {
		return
	}

	b.Width = min(b.Width, screen.Width)
	b.Height = min(b.Height, screen.Height)
	b.X = max(screen.X, min(b.X, screen.X+screen.Width-b.Width))
	b.Y = max(screen.Y, min(b.Y, screen.Y+screen.Height-b.Height))
	win.SetBounds(b)
}

func watchClipboard(win *mygo.Window, st *shell.State) {
	var pending *time.Timer
	var closed bool
	var scanVersion uint64
	scan := func() {
		win.Update(func() {
			if closed || (st.Page.Peek() != shell.Stage && st.Page.Peek() != shell.Preferences) || !st.ClipboardWatch.Peek() {
				return
			}
			if pending != nil {
				pending.Stop()
			}
			scanVersion++
			version := scanVersion
			pending = time.AfterFunc(140*time.Millisecond, func() {
				win.Update(func() {
					if closed || version != scanVersion || (st.Page.Peek() != shell.Stage && st.Page.Peek() != shell.Preferences) || !st.ClipboardWatch.Peek() {
						return
					}
					b, err := mygo.Clipboard.ReadFormat(transfer.Text)
					if err != nil {
						b = nil
					}
					st.ClipboardText(string(b))
				})
			})
		})
	}
	st.ScanClipboard = scan
	stopChange := mygo.Clipboard.OnChanged(scan)
	stopFocus := win.OnFocus(scan)
	win.OnClosed(func() {
		closed = true
		stopChange()
		stopFocus()
		if pending != nil {
			pending.Stop()
		}
	})
}
