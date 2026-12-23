package shell

import (
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	welcomeAction   = "进入舞台"
	signatureAspect = 318.0 / 104
)

func wordWidth(w float32) float32 { return min(354, w*.39) }

func welcomeView(st *State, viewport func() ui.Size, nav navigation) {
	c := ui.Current()
	var gpuReady func() bool
	if st.hasWindow {
		gpuReady = func() bool { return st.gpuReady }
	}
	ink, fields := motion.IntroWhen(func() bool { return st.guide.Get() < 0 }, gpuReady)
	home := func() bool { return st.Page.Get() == Home }
	scene := components.NewSectorScene(st.Theme, home, nav.expand.Get, fields.Get, nav.homeOpacity)
	for _, entry := range []struct {
		side  components.Sector
		page  Page
		label string
		icon  icons.Name
	}{
		{components.Left, Settings, "设置", icons.Settings},
		{components.Right, Preferences, "偏好", icons.Heart},
		{components.Bottom, About, "关于", icons.Info},
	} {
		scene.Button(st.Theme, entry.side, entry.label, entry.icon,
			func() bool { return nav.section.Get() == entry.page },
			func() { st.setPage(entry.page) })
	}
	ui.Row().PassThrough(true).Style(fullArea, s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		components.Signature(st.Theme, ink, welcomeAction, home, func() { st.setPage(Stage) }).Tooltip(welcomeAction).Style(
			s.Width(func() s.Length { return s.Px(wordWidth(viewport().Width)) }), s.AspectRatio(signatureAspect),
			ui.LiveOpacity(nav.homeOpacity), ui.LivePose(func() s.Transform {
				if c.Preferences().ReduceMotion {
					return s.Transform{}
				}
				d := min(1, nav.stage.Get()*1.25)
				return s.Transform{
					Scale: 1 + 0.06*d,
					Y:     -4 * d,
				}
			}))
	})
}
