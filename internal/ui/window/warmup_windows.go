//go:build windows

package window

import (
	"context"
	"os"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const stageWarmupSize = 32

var stageWarmupStarted atomic.Bool

type stageWarmup struct {
	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool
	run    func(context.Context, ui.Preferences)
}

func newStageWarmup() *stageWarmup {
	if os.Getenv("MYGO_GPU") == "0" || stageWarmupStarted.Load() {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &stageWarmup{
		ctx:    ctx,
		cancel: cancel,
		run:    warmStageShaders,
	}
}

func (w *stageWarmup) bindClose(win *mygo.Window) {
	if w == nil {
		return
	}
	win.OnClosed(w.close)
}

func (w *stageWarmup) close() {
	if w == nil {
		return
	}
	w.closed.Store(true)
	w.cancel()
}

// trigger runs once from the real window's first accelerated draw. It launches
// warmup asynchronously and never waits on the main thread, because ui.Recorder
// dispatches graph work back to the main thread via onGraph once a window exists.
func (w *stageWarmup) trigger(prefs ui.Preferences) {
	if w == nil || w.closed.Load() || os.Getenv("MYGO_GPU") == "0" || prefs.ReduceTransparency {
		return
	}
	if !stageWarmupStarted.CompareAndSwap(false, true) {
		return
	}
	go w.run(w.ctx, prefs)
}

func stageWarmupView() {
	g := glass.NewGroup(glass.Group{
		Style:  glass.Regular,
		Radius: 8,
		Merge:  20,
	})
	g.Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		g.Pane(ui.Box().Style(s.Width(16), s.Height(16), s.Radius(8)))
	})
}

func warmStageShaders(ctx context.Context, prefs ui.Preferences) {
	if ctx.Err() != nil || os.Getenv("MYGO_GPU") == "0" || prefs.ReduceTransparency {
		return
	}
	r := ui.NewRecorder(stageWarmupView, ui.RecorderOptions{
		Width:       stageWarmupSize,
		Height:      stageWarmupSize,
		Preferences: prefs,
	})
	defer r.Close()
	if ctx.Err() != nil {
		return
	}
	r.Frame(0, nil)
}
