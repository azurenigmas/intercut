package shell

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func assertCleanDiagnostics(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.DisposedMemos(); len(u) > 0 {
		t.Errorf("disposed memos: %v", u)
	}
	if u := tt.OwnedWrites(); len(u) > 0 {
		t.Errorf("owned writes: %v", u)
	}
	if u := tt.StaticEffects(); len(u) > 0 {
		t.Errorf("static effects: %v", u)
	}
}

func TestStrictWarningsRegression(t *testing.T) {
	for _, mode := range []string{"guide", "about", "account", "quick"} {
		t.Run(mode, func(t *testing.T) {
			st := NewState(theme.DefaultSettings(), config.Default())
			st.SilentMode = true
			st.Accounts = fakeAccounts{}
			if mode == "guide" || mode == "quick" {
				st.startTrial(2)
			}
			tt := ui.NewTester(func() { View(st) }, 1040, 680)
			defer tt.Close()
			frames := func(n int) {
				for range n {
					tt.Frame()
				}
			}
			frames(16)
			switch mode {
			case "guide":
				frames(55)
				click(t, tt, "试播主播组")
			case "quick":
				st.finishGuide()
			case "about":
				st.setPage(About)
				frames(40)
				st.setPage(Home)
			case "account":
				st.accountsOpen.Set(true)
				frames(40)
				st.accountsOpen.Set(false)
			}
			frames(60)
			tt.Advance(time.Second)
			assertCleanDiagnostics(t, tt)
		})
	}
}

type accountCall struct {
	kind   platform.Kind
	action AccountAction
	done   func(bool, error)
}

type delayedAccounts struct {
	calls []accountCall
}

func (d *delayedAccounts) Run(k platform.Kind, a AccountAction, done func(bool, error)) {
	d.calls = append(d.calls, accountCall{kind: k, action: a, done: done})
}

func (d *delayedAccounts) find(k platform.Kind, a AccountAction) []accountCall {
	var out []accountCall
	for _, c := range d.calls {
		if c.kind == k && c.action == a {
			out = append(out, c)
		}
	}
	return out
}

type delayedScanAccounts struct {
	delayedAccounts
	scans int
}

func (d *delayedScanAccounts) Scan(_ platform.Kind, _ func(ScanState)) (ui.NativeWebView, func(), error) {
	d.scans++
	return nil, func() {}, nil
}

func TestAccountsSyncDelayedAndCloseReopen(t *testing.T) {
	t.Run("sync_multiple_platforms_and_actions", func(t *testing.T) {
		st := NewState(theme.DefaultSettings(), config.Default())
		f := fakeAccounts{}
		st.Accounts = f
		st.accountsOpen.Set(true)
		tt := ui.NewTester(func() { View(st) }, 720, 560)
		defer tt.Close()
		wait := func() { tt.Advance(time.Second) }
		wait()

		if !tt.HasText("未检测到登录") {
			t.Fatalf("expected initial check to resolve synchronously: %q", tt.Texts())
		}
		click(t, tt, "登录 虎牙")
		wait()
		click(t, tt, "登录 斗鱼")
		wait()
		if f[platform.Huya] != LoginAccount || f[platform.Douyu] != LoginAccount {
			t.Fatalf("unexpected login state: %v", f)
		}
		click(t, tt, "登录 虎牙")
		wait()
		click(t, tt, "确认")
		wait()
		if f[platform.Huya] != SwitchAccount {
			t.Fatalf("expected huya switch, got %v", f)
		}
		click(t, tt, "退出 斗鱼")
		wait()
		click(t, tt, "确认")
		wait()
		if f[platform.Douyu] != LogoutAccount {
			t.Fatalf("expected douyu logout, got %v", f)
		}
		st.accountsOpen.Set(false)
		wait()
		st.accountsOpen.Set(true)
		wait()
		assertCleanDiagnostics(t, tt)
	})

	t.Run("delayed_callbacks_and_close_during_exit_then_reopen", func(t *testing.T) {
		st := NewState(theme.DefaultSettings(), config.Default())
		svc := &delayedAccounts{}
		st.Accounts = svc
		st.accountsOpen.Set(true)
		tt := ui.NewTester(func() { View(st) }, 720, 560)
		defer tt.Close()
		tt.Frame()

		if len(svc.calls) != 4 {
			t.Fatalf("expected 4 initial CheckAccount calls, got %d", len(svc.calls))
		}
		// Resolve only Douyu while Huya remains pending.
		douyuChecks := svc.find(platform.Douyu, CheckAccount)
		huyaChecks := svc.find(platform.Huya, CheckAccount)
		if len(douyuChecks) != 1 || len(huyaChecks) != 1 {
			t.Fatalf("unexpected initial checks: %+v", svc.calls)
		}
		douyuChecks[0].done(true, nil)
		tt.Advance(300 * time.Millisecond)
		if !tt.HasText("已保存登录信息") {
			t.Fatalf("expected douyu saved status: %q", tt.Texts())
		}

		// Close and reopen immediately while exit animation is still active.
		st.accountsOpen.Set(false)
		tt.Frame()
		st.accountsOpen.Set(true)
		tt.Frame()

		huyaChecks = svc.find(platform.Huya, CheckAccount)
		if len(huyaChecks) != 2 {
			t.Fatalf("expected reopen during exit to trigger new check, got %d", len(huyaChecks))
		}
		// Resolve all current checks as false first and confirm the new UI state.
		for _, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
			cs := svc.find(k, CheckAccount)
			cs[len(cs)-1].done(false, nil)
		}
		tt.Advance(300 * time.Millisecond)
		if tt.HasText("已保存登录信息") || tt.HasText("正在检查") || !tt.HasText("未检测到登录") {
			t.Fatalf("expected reopened checks to show logged-out state: %q", tt.Texts())
		}
		// Old Huya check arrives last with the opposite result; must not overwrite.
		huyaChecks[0].done(true, nil)
		tt.Advance(300 * time.Millisecond)
		if tt.HasText("已保存登录信息") || tt.HasText("正在检查") {
			t.Fatalf("stale pre-close callback overwrote reopened row: %q", tt.Texts())
		}
		if _, found := tt.Find("退出 虎牙"); found {
			t.Fatalf("stale pre-close callback exposed logout control: %q", tt.Texts())
		}

		// Close completely and let exit animation finish (unmount).
		click(t, tt, "登录 虎牙")
		tt.Frame()
		huyaLogins := svc.find(platform.Huya, LoginAccount)
		if len(huyaLogins) != 1 {
			t.Fatalf("expected 1 huya login call, got %d", len(huyaLogins))
		}
		st.accountsOpen.Set(false)
		tt.Advance(time.Second)

		// Delayed login callback arrives after unmount; must be a safe no-op.
		huyaLogins[0].done(true, nil)
		tt.Advance(300 * time.Millisecond)

		// Reopen after unmount; should issue 4 fresh checks.
		before := len(svc.calls)
		st.accountsOpen.Set(true)
		tt.Advance(300 * time.Millisecond)
		if len(svc.calls)-before != 4 {
			t.Fatalf("expected 4 fresh checks after reopen, got %d", len(svc.calls)-before)
		}
		assertCleanDiagnostics(t, tt)
	})

	t.Run("inline_switch_logout_closed_before_callback", func(t *testing.T) {
		st := NewState(theme.DefaultSettings(), config.Default())
		svc := &delayedScanAccounts{}
		st.Accounts = svc
		st.accountsOpen.Set(true)
		tt := ui.NewTester(func() { View(st) }, 720, 560)
		defer tt.Close()
		tt.Advance(300 * time.Millisecond)

		// Mark Huya saved.
		svc.find(platform.Huya, CheckAccount)[0].done(true, nil)
		tt.Advance(300 * time.Millisecond)

		// Trigger SwitchAccount -> confirmation -> LogoutAccount pending.
		click(t, tt, "登录 虎牙")
		tt.Advance(300 * time.Millisecond)
		click(t, tt, "确认")
		tt.Advance(100 * time.Millisecond)

		logouts := svc.find(platform.Huya, LogoutAccount)
		if len(logouts) != 1 {
			t.Fatalf("expected 1 logout call, got %d", len(logouts))
		}
		// Close before LogoutAccount finishes; delayed callback must not open scan dialog.
		st.accountsOpen.Set(false)
		tt.Frame()
		logouts[0].done(false, nil)
		tt.Advance(time.Second)
		if svc.scans != 0 {
			t.Fatalf("stale switch logout opened scan dialog %d times", svc.scans)
		}
		assertCleanDiagnostics(t, tt)
	})
}

func TestHomeIntroGuideAndRoundTripTransitions(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SilentMode = true
	st.Accounts = fakeAccounts{}
	tt := ui.NewTesterWith(func() { View(st) }, 1040, 680, ui.TesterOptions{ReduceMotion: false})
	defer tt.Close()

	// Start on Home and advance partway through the 860ms intro animation.
	for range 12 {
		tt.Frame()
	}
	if st.Page.Peek() != Home || st.guide.Peek() != -1 {
		t.Fatalf("expected Home intro active, page=%v guide=%d", st.Page.Peek(), st.guide.Peek())
	}
	if _, ok := tt.Find(welcomeAction); !ok {
		t.Fatalf("expected Home signature %q before interruption", welcomeAction)
	}

	// Interrupt Home intro by entering Guide, exit back to Home, and re-enter Guide mid-intro.
	st.startTrial(0)
	for range 8 {
		tt.Frame()
	}
	if st.guide.Peek() != 0 || !tt.HasText("发现与收藏") {
		t.Fatalf("expected guide step 0 active, guide=%d texts=%q", st.guide.Peek(), tt.Texts())
	}
	click(t, tt, "跳过")
	for range 8 {
		tt.Frame()
	}
	if st.guide.Peek() != -1 || tt.HasText("发现与收藏") {
		t.Fatalf("expected guide closed back to Home, guide=%d texts=%q", st.guide.Peek(), tt.Texts())
	}
	st.startTrial(2)
	for range 8 {
		tt.Frame()
	}
	if st.guide.Peek() != 2 || !tt.HasText("推开导播舞台") {
		t.Fatalf("expected guide step 2 active on re-entry, guide=%d texts=%q", st.guide.Peek(), tt.Texts())
	}
	click(t, tt, "跳过")
	for range 60 {
		tt.Frame()
	}
	if st.guide.Peek() != -1 || st.Page.Peek() != Home || tt.HasText("推开导播舞台") {
		t.Fatalf("expected Home restored after second guide exit, page=%v guide=%d texts=%q", st.Page.Peek(), st.guide.Peek(), tt.Texts())
	}

	// Settings round-trip, interrupting exit mid-transition.
	st.setPage(Settings)
	tt.Advance(400 * time.Millisecond)
	if _, ok := tt.Find("返回首页"); !ok {
		t.Fatalf("expected Settings page visible: %q", tt.Texts())
	}
	st.setPage(Home)
	tt.Advance(80 * time.Millisecond)
	st.setPage(Settings)
	tt.Advance(400 * time.Millisecond)
	click(t, tt, "返回首页")
	tt.Advance(400 * time.Millisecond)
	if st.Page.Peek() != Home {
		t.Fatalf("expected Home after Settings round-trip, got %v", st.Page.Peek())
	}

	// Stage round-trip, interrupting enter/exit mid-transition.
	st.setPage(Stage)
	tt.Advance(100 * time.Millisecond)
	st.setPage(Home)
	tt.Advance(80 * time.Millisecond)
	st.setPage(Stage)
	tt.Advance(500 * time.Millisecond)
	if st.Page.Peek() != Stage {
		t.Fatalf("expected Stage active, got %v", st.Page.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond)
	if st.Page.Peek() != Home || st.guide.Peek() != -1 || tt.HasText("跳过") {
		t.Fatalf("expected Home restored after Stage round-trip, page=%v guide=%d texts=%q", st.Page.Peek(), st.guide.Peek(), tt.Texts())
	}
	for _, label := range []string{welcomeAction, "设置", "偏好", "关于"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("expected Home control %q restored after round-trips", label)
		}
	}
	// Verify recovered Home trigger still opens Stage and Escape returns cleanly.
	click(t, tt, welcomeAction)
	tt.Advance(400 * time.Millisecond)
	if st.Page.Peek() != Stage {
		t.Fatalf("expected clicking %q to open Stage, got %v", welcomeAction, st.Page.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(400 * time.Millisecond)
	if st.Page.Peek() != Home {
		t.Fatalf("expected Escape to return Home, got %v", st.Page.Peek())
	}

	assertCleanDiagnostics(t, tt)
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked reads: %v", u)
	}
}
