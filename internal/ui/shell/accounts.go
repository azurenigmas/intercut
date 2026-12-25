package shell

import (
	"errors"

	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ErrLoginWindowOpen tells the account row that the platform login window is
// already open and was brought to the front; it is not a failure.
var ErrLoginWindowOpen = errors.New("登录窗口已打开")

type AccountAction int

const (
	CheckAccount AccountAction = iota
	LoginAccount
	SwitchAccount
	LogoutAccount
)

// Run starts on the UI thread and returns the local session state there.
// The account panel never receives credentials or arbitrary web content.
type AccountService interface {
	Run(platform.Kind, AccountAction, func(saved bool, err error))
}

func accountDialog(st *State) {
	if st.Accounts == nil {
		return
	}
	ui.Dialog(st.accountsOpen, func(panel ui.Element) {
		panel.Label("平台账号").Style(
			s.Width(504), s.Gap(theme.Space12), s.Padding(theme.Space20),
			ui.Animate(motion.Dialog),
			s.Enter(s.Opacity(0), s.Y(theme.Space10), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Y(theme.Space06), s.Scale(0.97)),
			s.Dynamic(func() s.Attr {
				return s.Of(s.Background(st.Theme.Palette.Get().Surface.Elevated), s.Radius(st.Theme.Controls.Get().PanelRadius))
			}),
		)
		components.DialogTitle(st.Theme, "平台账号")
		components.Label(st.Theme, "选择平台扫码登录，登录信息仅保存在本机。", theme.TextCaption, true)
		components.InsetWell(st.Theme, func() {
			for i, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
				if i > 0 {
					components.HairlineH(st.Theme)
				}
				accountRow(st, k)
			}
		}).Style(s.Width(s.Fill))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			if st.Page.Peek() != Settings {
				components.Label(st.Theme, "可跳过，稍后在设置中管理", theme.TextCaption, true)
			}
			spacer()
			components.Button(st.Theme, components.ButtonOptions{Label: "完成", Kind: components.PrimaryButton, OnClick: func() { st.accountsOpen.Set(false) }})
		})
	})
}

func accountRow(st *State, k platform.Kind) {
	name := platformName(k)
	status := ui.NewSignal("正在检查")
	busy := ui.NewSignal(false)
	saved := ui.NewSignal(false)
	confirm := ui.NewSignal(false)
	action := LogoutAccount
	attempt := ui.NewSignal(0)
	alive := true
	var seq uint64
	ui.OnCleanup(func() {
		alive = false
		seq++
	})
	service, inline := st.Accounts.(ScanService)
	runDirect := func(a AccountAction) {
		if !alive || !st.accountsOpen.Peek() {
			return
		}
		seq++
		id := seq
		busy.Set(true)
		if a == LoginAccount || a == SwitchAccount {
			status.Set("等待网页登录")
		} else if a == LogoutAccount {
			status.Set("正在退出")
		}
		st.Accounts.Run(k, a, func(ok bool, err error) {
			if !alive || !st.accountsOpen.Peek() || id != seq {
				return
			}
			busy.Set(false)
			if err != nil {
				if errors.Is(err, ErrLoginWindowOpen) {
					status.Set("等待网页登录")
					return
				}
				status.Set("操作失败，请重试")
				return
			}
			saved.Set(ok)
			if ok {
				status.Set("已保存登录信息")
			} else {
				status.Set("未检测到登录")
			}
		})
	}
	if inline {
		scanDialog(st, k, service, attempt, func() { runDirect(LoginAccount) }, func() { runDirect(CheckAccount) })
	}
	run := func(a AccountAction) {
		if !alive || !st.accountsOpen.Peek() {
			return
		}
		if !inline || (a != LoginAccount && a != SwitchAccount) {
			runDirect(a)
			return
		}
		if a == LoginAccount {
			seq++
			attempt.Set(1)
			return
		}
		seq++
		id := seq
		busy.Set(true)
		st.Accounts.Run(k, LogoutAccount, func(_ bool, err error) {
			if !alive || !st.accountsOpen.Peek() || id != seq {
				return
			}
			busy.Set(false)
			if err != nil {
				status.Set("操作失败，请重试")
				return
			}
			saved.Set(false)
			status.Set("未检测到登录")
			attempt.Set(1)
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
		ui.Image(platformIcon(k).SVG()).Style(s.Width(24), s.Height(24))
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			components.Label(st.Theme, name, theme.TextLabel, false)
			components.Label(st.Theme, status.Get, theme.TextCaption, true).ContentTransition(motion.TextMorph)
		})
		ui.Show(saved.Get, func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space08), ui.Animate(motion.Fade), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0))).Children(func() {
				components.Button(st.Theme, components.ButtonOptions{Label: "退出 " + name, Text: func() string { return "退出" }, Kind: components.SubtleButton, Size: components.CompactButton, Disabled: busy.Get, OnClick: func() { action = LogoutAccount; confirm.Set(true) }})
				components.Button(st.Theme, components.ButtonOptions{Label: "重新登录 " + name, Text: func() string { return "重新登录" }, Kind: components.SubtleButton, Size: components.CompactButton, Disabled: busy.Get, OnClick: func() { run(LoginAccount) }})
			})
		})
		components.Button(st.Theme, components.ButtonOptions{Label: "登录 " + name, Text: func() string {
			if saved.Get() {
				return "切换账号"
			}
			return "扫码登录"
		}, Size: components.CompactButton, Disabled: busy.Get, OnClick: func() {
			if saved.Peek() {
				action = SwitchAccount
				confirm.Set(true)
				return
			}
			run(LoginAccount)
		}})
	})
	ui.AlertDialog(confirm, func() string {
		if action == SwitchAccount {
			return "切换" + name + "账号？"
		}
		return "退出" + name + "？"
	}, "将清除此平台在 Intercut 中的本地登录信息。", ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认", Destructive: true, OnClick: func() { run(action) }})
	ui.Watch(st.accountsOpen.Get, func(open, _ bool) {
		if !open {
			seq++
			busy.Set(false)
			return
		}
		run(CheckAccount)
	})
}
