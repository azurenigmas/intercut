package shell

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

type fakeAccounts map[platform.Kind]AccountAction

func (f fakeAccounts) Run(k platform.Kind, a AccountAction, done func(bool, error)) {
	if a != CheckAccount {
		f[k] = a
	}
	done(f[k] == LoginAccount || f[k] == SwitchAccount, nil)
}
func TestAccountIntroAndSettings(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	f := fakeAccounts{}
	st.Accounts = f
	st.StartGuideIfNeeded()
	tt := ui.NewTester(func() { View(st) }, 640, 500)
	wait := func() { tt.Advance(time.Second) }
	press := func(label string) { t.Helper(); click(t, tt, label); wait() }
	wait()
	press("跳过")
	if !tt.HasText("可跳过，稍后在设置中管理") || !st.Workspace.Peek().AccountIntroSeen || !tt.HasText("平台账号") {
		t.Fatal(tt.Texts())
	}
	press("登录 虎牙")
	standbyPreview(t, tt, "accounts")
	press("重新登录 虎牙")
	if !tt.HasText("已保存登录信息") || len(f) != 1 {
		t.Fatal(tt.Texts())
	}
	press("登录 虎牙")
	press("取消")
	if f[platform.Huya] != LoginAccount {
		t.Fatal(f)
	}
	press("登录 虎牙")
	press("确认")
	if f[platform.Huya] != SwitchAccount {
		t.Fatal(f)
	}
	press("退出 虎牙")
	press("确认")
	if f[platform.Huya] != LogoutAccount {
		t.Fatal(f)
	}
	press("完成")
	st.setPage(Settings)
	wait()
	press("管理账号")
	if tt.HasText("可跳过，稍后在设置中管理") {
		t.Fatal("intro in settings")
	}
	if !st.accountsOpen.Peek() {
		t.Fatal("settings dialog")
	}
	press("完成")
	tt.Scroll(ui.Point{X: 320, Y: 300}, 0, 180)
	wait()
	press("重新开始")
	press("跳过")
	if st.accountsOpen.Peek() {
		t.Fatal("replayed tutorial showed login")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}
func TestAccountIntroMigration(t *testing.T) {
	for _, ws := range []config.Workspace{{GuideVersion: 1}, {AccountIntroSeen: true}} {
		st := NewState(theme.DefaultSettings(), ws)
		st.Accounts = fakeAccounts{}
		st.StartGuideIfNeeded()
		st.finishGuide()
		if st.accountsOpen.Peek() {
			t.Fatal("update showed login")
		}
	}
}
