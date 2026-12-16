package shell

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

type scanStub struct {
	fakeAccounts
	callbacks []func(ScanState)
	closed    int
}

func (f *scanStub) Scan(_ platform.Kind, cb func(ScanState)) (ui.NativeWebView, func(), error) {
	f.callbacks = append(f.callbacks, cb)
	return nil, func() { f.closed++ }, nil
}
func TestInlineScan(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	f := &scanStub{fakeAccounts: fakeAccounts{}}
	st.Accounts = f
	st.accountsOpen.Set(true)
	tt := ui.NewTester(func() { View(st) }, 640, 500)
	wait := func() { tt.Advance(time.Second) }
	press := func(s string) { t.Helper(); click(t, tt, s); wait() }
	wait()
	press("登录 虎牙")
	if len(f.callbacks) != 1 || len(f.fakeAccounts) != 0 || !tt.HasText("正在加载二维码") {
		t.Fatal(tt.Texts())
	}
	f.callbacks[0](ScanState{Size: 160})
	wait()
	press("刷新二维码")
	if f.closed != 1 || len(f.callbacks) != 2 {
		t.Fatal(f.closed, len(f.callbacks))
	}
	f.callbacks[0](ScanState{SignedIn: true})
	wait()
	if !tt.HasText("正在加载二维码") {
		t.Fatal("old attempt closed current panel")
	}
	press("返回")
	if !st.accountsOpen.Peek() || f.closed != 2 {
		t.Fatal("cancel")
	}
	press("登录 斗鱼")
	f.fakeAccounts[platform.Douyu] = LoginAccount
	f.callbacks[2](ScanState{SignedIn: true})
	wait()
	if !tt.HasText("已保存登录信息") || f.closed != 3 {
		t.Fatal(tt.Texts())
	}
	press("登录 斗鱼")
	press("确认")
	if f.fakeAccounts[platform.Douyu] != LogoutAccount || len(f.callbacks) != 4 {
		t.Fatal("switch did not start scan")
	}
	press("网页登录")
	if f.fakeAccounts[platform.Douyu] != LoginAccount || f.closed != 4 {
		t.Fatal("fallback")
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatal(u)
	}
}
