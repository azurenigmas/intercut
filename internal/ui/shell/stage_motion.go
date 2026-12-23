package shell

import (
	"github.com/azurenigmas/intercut/internal/ui/motion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Retain the last selected sector during the closing half of a navigation.
type navigation struct {
	section *ui.Signal[Page]
	expand  *ui.Animated
	stage   *ui.Animated
}

func sceneMotion(st *State) navigation {
	section := ui.NewSignal(Home)
	ui.Watch(st.Page.Get, func(page, _ Page) {
		switch page {
		case Settings, Preferences, About:
			section.Set(page)
		}
	})
	return navigation{
		section: section,
		expand: motion.DirectionalReveal(func() bool {
			p := st.Page.Get()
			return p == Settings || p == Preferences || p == About || p == Specimen
		}, motion.StageEnter, motion.StageExit),
		stage: motion.DirectionalReveal(func() bool { return st.Page.Get() == Stage }, motion.StageEnter, motion.StageExit),
	}
}

func (n navigation) homeOpacity() float32 {
	return max(0, 1-max(n.expand.Get()/motion.SectionEntry, 1.25*n.stage.Get()))
}

// Reveal the stage with a zero-dead-zone borderless fade driven by directional
// Ease-Out physics. Glass and video keep exact 1:1 coordinates with zero
// per-frame full-window repaints.
func stageAperture(st *State, _ func() ui.Size, progress *ui.Animated, content func()) {
	ui.Themed(st.StageTheme.NativeTheme).PassThrough(true).
		Hidden(func() bool { return progress.Get() <= 0 }).
		Style(fullArea, s.Overflow(s.Clip), ui.LiveOpacity(progress.Get)).
		Children(content)
}
