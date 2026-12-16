package shell

import (
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Retain the last selected sector during the closing half of a navigation.
type navigation struct {
	section       *ui.Signal[Page]
	expand, stage *ui.Memo[float32]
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
		expand: motion.Reveal(func() bool {
			p := st.Page.Get()
			return p == Settings || p == Preferences || p == About || p == Specimen
		}, motion.Scene),
		stage: motion.Reveal(func() bool { return st.Page.Get() == Stage }, motion.Aperture),
	}
}

func (n navigation) homeOpacity() float32 {
	return max(0, 1-max(n.expand.Get()/motion.SectionEntry, 2*n.stage.Get()))
}

// Animate only the four clip edges. Glass and video keep their actual
// coordinates so the renderer never needs a scaled full-window backing layer.
func stageAperture(st *State, viewport func() ui.Size, progress *ui.Memo[float32], content func()) {
	ui.Themed(st.StageTheme.NativeTheme).PassThrough(true).Style(fullArea, s.Overflow(s.Clip),
		ui.Animate(motion.StageAperture),
		ui.LiveOpacity(func() float32 { return min(1, progress.Get()*2) }),
		s.Dynamic(func() s.Attr {
			if st.Page.Get() == Stage {
				return s.ClipInset(s.Inset{})
			}
			v := viewport()
			w := wordWidth(v.Width)
			x, y := (v.Width-w)/2, (v.Height-w/signatureAspect)/2
			return s.ClipInset(s.Inset{Left: x, Right: x, Top: y, Bottom: y})
		})).Children(content)
	// Only the thin border follows the opening. Drop it as soon as the
	// aperture fills the window, including in reduced motion.
	ui.Box().PassThrough(true).Style(fullArea, s.BorderWidth(theme.Rim),
		s.BorderColor(func() s.Color { return st.Theme.Palette.Get().Border.Strong }),
		ui.LiveOpacity(func() float32 {
			t := progress.Get()
			return min(1, t*2) * (1 - t)
		}),
		ui.LivePose(func() s.Transform {
			t := progress.Get()
			if t <= 0 || t >= 1 {
				return s.Transform{}
			}
			v := viewport()
			if v.Width <= 0 || v.Height <= 0 {
				return s.Transform{}
			}
			w := wordWidth(v.Width)
			return s.Transform{ScaleX: t + (1-t)*w/v.Width, ScaleY: t + (1-t)*w/(signatureAspect*v.Height)}
		}))
}
