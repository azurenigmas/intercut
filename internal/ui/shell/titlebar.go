package shell

import (
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func titleBar(st *State) {
	bar := ui.Current().TitleBar()
	ui.Box().DragWindow().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0),
		s.Height(func() s.Length { return s.Px(max(bar.Get().Height, theme.DefaultLayout.Titlebar)) }))
	ui.Show(func() bool { return st.Page.Get() == Stage && st.hasPicture.Get() && bar.Get().Right > 0 }, func() {
		ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Right(0), s.Left(0), s.Top(0),
			s.Height(func() s.Length { return s.Px(2 * bar.Get().Height) }),
			s.Dynamic(func() s.Attr {
				pal := st.Theme.Palette.Get()
				scrim := pal.Surface.VideoWell.Alpha(.78)
				if !pal.Dark {
					scrim = pal.Surface.VideoWell.Alpha(.64)
				}
				return ui.GradientFill(ui.LinearGradient{From: scrim, To: s.Transparent, Angle: 180})
			}))
	})
}
