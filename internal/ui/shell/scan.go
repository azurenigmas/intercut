package shell

import (
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const ScanWidth, ScanHeight = 960, 640

type ScanState struct {
	X, Y, Size float32
	Message    string
	SignedIn   bool
}

type ScanService interface {
	Scan(platform.Kind, func(ScanState)) (ui.NativeWebView, func(), error)
}

func scanDialog(st *State, k platform.Kind, service ScanService, attempt *ui.Signal[int], fallback, success func()) {
	ui.DialogFor(attempt, func(id int, panel ui.Element) {
		name := platformName(k)
		state := ui.NewSignal(ScanState{})
		alive := true
		web, closeView, err := service.Scan(k, func(update ScanState) {
			if !alive || attempt.Peek() != id {
				return
			}
			if update.SignedIn {
				attempt.Set(0)
				success()
				return
			}
			state.Set(update)
		})
		ui.OnCleanup(func() {
			alive = false
			if closeView != nil {
				closeView()
			}
		})
		if err != nil {
			state.Set(ScanState{Message: "暂时无法加载，请使用网页登录"})
		}
		panel.Label(name+"扫码登录").Style(
			s.Width(360), s.Padding(theme.Space20), s.Align(s.Center), s.Gap(theme.Space12),
			ui.Animate(motion.Dialog),
			s.Enter(s.Opacity(0), s.Y(theme.Space10), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Y(theme.Space06), s.Scale(0.97)),
			s.Dynamic(func() s.Attr {
				return s.Of(s.Background(st.Theme.Palette.Get().Surface.Elevated), s.Radius(st.Theme.Controls.Get().PanelRadius))
			}),
		)
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08)).Children(func() {
			ui.Image(platformIcon(k).SVG()).Style(s.Width(24), s.Height(24))
			components.DialogTitle(st.Theme, name+"扫码登录")
		})
		ui.Box().Style(s.Width(232), s.Height(232), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				color := st.Theme.Palette.Get().Surface.Elevated
				if state.Get().Size > 0 {
					color = s.RGB(255, 255, 255)
				}
				return s.Of(s.Background(color), s.Radius(st.Theme.Controls.Get().PanelRadius))
			})).Children(func() {
			// Leave the embedded page mounted while waiting for the official code.
			// Clip the WebView to the measured square.
			ui.Box().Style(s.Overflow(s.Clip), s.Dynamic(func() s.Attr {
				size := max(1, state.Get().Size)
				return s.Of(s.Width(size), s.Height(size))
			})).Children(func() {
				if web != nil {
					ui.WebView(web).Style(s.Position(s.Absolute), s.Width(ScanWidth), s.Height(ScanHeight),
						s.Dynamic(func() s.Attr { r := state.Get(); return s.Of(s.Left(-r.X), s.Top(-r.Y)) }))
				}
			})
			ui.Show(func() bool { return state.Get().Size == 0 }, func() {
				ui.Box().Style(fullArea, s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr { return s.Background(st.Theme.Palette.Get().Surface.Elevated) })).Children(func() {
					components.Label(st.Theme, func() string {
						if msg := state.Get().Message; msg != "" {
							return msg
						}
						return "正在加载二维码"
					}, theme.TextCaption, true)
				})
			})
		})
		components.Label(st.Theme, "请使用"+name+"客户端扫码并确认", theme.TextLabel, true)
		ui.Row().Style(s.Gap(theme.Space08), s.Align(s.Center)).Children(func() {
			components.Button(st.Theme, components.ButtonOptions{Label: "返回", Kind: components.SubtleButton, OnClick: func() { attempt.Set(0) }})
			components.Button(st.Theme, components.ButtonOptions{Label: "网页登录", Kind: components.SubtleButton, OnClick: func() { attempt.Set(0); fallback() }})
			components.Button(st.Theme, components.ButtonOptions{Label: "刷新二维码", Icon: icons.Refresh, OnClick: func() { attempt.Set(id + 1) }})
		})
	})
}
