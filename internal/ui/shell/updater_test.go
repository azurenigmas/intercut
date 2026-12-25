package shell

import (
	"context"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

type fakeUpdater struct {
	enabled      bool
	enabledCalls int
	version      string
	checkFn      func(func(UpdateSnapshot))
	installFn    func(func(UpdateSnapshot))
	relaunched   bool
}

func (f *fakeUpdater) Enabled() bool {
	f.enabledCalls++
	return f.enabled
}
func (f *fakeUpdater) CurrentVersion() string { return f.version }
func (f *fakeUpdater) Check(_ context.Context, onChange func(UpdateSnapshot)) {
	if f.checkFn != nil {
		f.checkFn(onChange)
	}
}
func (f *fakeUpdater) Install(_ context.Context, onChange func(UpdateSnapshot)) {
	if f.installFn != nil {
		f.installFn(onChange)
	}
}
func (f *fakeUpdater) Relaunch() { f.relaunched = true }

func TestUpdaterErrorClassificationAndExpand(t *testing.T) {
	checks := 0
	var emit func(UpdateSnapshot)
	svc := &fakeUpdater{
		enabled: true,
		version: "0.1.0",
		checkFn: func(cb func(UpdateSnapshot)) {
			checks++
			emit = cb
		},
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.Updater = svc
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	defer tt.Close()

	openSection(tt, About)
	click(t, tt, "版本信息")
	tt.Advance(400 * time.Millisecond)
	click(t, tt, "检查更新")
	tt.Advance(100 * time.Millisecond)

	raw := `mygo: checking for updates: GET https://api.github.com/repos/azurenigmas/intercut/releases/latest: 404 Not Found`
	emit(UpdateSnapshot{Status: UpdateError, Detail: raw})
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("暂未找到已发布的更新") || !tt.HasText("重试") || !tt.HasText("查看详情") {
		t.Fatalf("error summary/actions missing: %q", tt.Texts())
	}
	if tt.HasText(raw) {
		t.Fatal("raw error should stay collapsed until requested")
	}

	click(t, tt, "错误详情")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(raw) || !tt.HasText("复制详情") || !tt.HasText("收起详情") {
		t.Fatalf("expanded raw error details missing: %q", tt.Texts())
	}

	click(t, tt, "重试")
	tt.Advance(100 * time.Millisecond)
	if checks != 2 {
		t.Fatalf("retry did not invoke Check again: checks=%d", checks)
	}

	if summary, _ := classifyUpdateError("GET https://example.com: no response within 10s"); summary != "连接更新服务器超时" {
		t.Fatalf("unexpected timeout classification: %q", summary)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestAboutVersionCapsuleUpdaterLifecycle(t *testing.T) {
	var emitCheck, emitInstall func(UpdateSnapshot)
	svc := &fakeUpdater{
		enabled: true,
		version: "0.1.0",
		checkFn: func(cb func(UpdateSnapshot)) {
			emitCheck = cb
			cb(UpdateSnapshot{Status: UpdateChecking})
		},
		installFn: func(cb func(UpdateSnapshot)) {
			emitInstall = cb
			cb(UpdateSnapshot{Status: UpdateDownloading, Version: "0.2.0", Downloaded: 5 << 20, Total: 10 << 20})
		},
	}

	st := NewState(theme.DefaultSettings(), config.Default())
	st.Updater = svc
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	defer tt.Close()

	// Settings must no longer host Software Update or the legacy "入门体验" header.
	openSection(tt, Settings)
	if tt.HasText("软件更新") || tt.HasText("入门体验") {
		t.Fatalf("Settings still contains legacy update/onboarding sections: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)

	// Open About and enter Version & Updates via the version capsule.
	openSection(tt, About)
	if !tt.HasText("v0.1.0") {
		t.Fatalf("version capsule missing in About: %q", tt.Texts())
	}
	click(t, tt, "版本信息")
	tt.Advance(400 * time.Millisecond)
	standbyPreview(t, tt, "version-dialog")
	if !tt.HasText("版本与更新") || !tt.HasText("软件更新") || !tt.HasText("检查更新") {
		t.Fatalf("updater dialog missing from About capsule: %q", tt.Texts())
	}

	click(t, tt, "检查更新")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("正在检查更新…") {
		t.Fatalf("missing checking state: %q", tt.Texts())
	}

	emitCheck(UpdateSnapshot{
		Status:  UpdateAvailable,
		Version: "0.2.0",
		Notes:   "优化导播切换流畅度",
		Date:    time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
	})
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("立即更新") || !tt.HasText("优化导播切换流畅度") || !tt.HasText("新版本 v0.2.0") {
		t.Fatalf("available update UI missing: %q", tt.Texts())
	}

	click(t, tt, "立即更新")
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("50%") || !tt.HasText("更新下载进度") {
		t.Fatalf("download progress UI missing: %q", tt.Texts())
	}

	emitInstall(UpdateSnapshot{Status: UpdateReady, Version: "0.2.0"})
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("立即重启") || !tt.HasText("待重启") {
		t.Fatalf("ready state UI missing: %q", tt.Texts())
	}

	click(t, tt, "立即重启")
	if !svc.relaunched {
		t.Fatal("relaunch callback was not triggered")
	}

	// Escape closes the dialog while staying on About.
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if st.versionOpen.Peek() || st.Page.Peek() != About {
		t.Fatalf("Escape did not dismiss version dialog cleanly: open=%v page=%v", st.versionOpen.Peek(), st.Page.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestUpdaterDisabledDerivedStateAndReopen(t *testing.T) {
	checks := 0
	svc := &fakeUpdater{
		enabled: false,
		version: "0.1.0",
		checkFn: func(func(UpdateSnapshot)) { checks++ },
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.Updater = svc
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	defer tt.Close()

	openSection(tt, About)
	assertDisabled := func() {
		t.Helper()
		click(t, tt, "版本信息")
		tt.Advance(400 * time.Millisecond)
		if !tt.HasText("当前版本未启用自动更新") || !tt.HasText("检查更新") {
			t.Fatalf("disabled update copy/button missing: %q", tt.Texts())
		}
		if got := st.updateState.Peek().Status; got != UpdateIdle {
			t.Fatalf("raw updateState mutated during build: got %v, want UpdateIdle", got)
		}
		_ = tt.Click("检查更新")
		tt.Advance(100 * time.Millisecond)
		if checks != 0 {
			t.Fatalf("disabled check button triggered Check: checks=%d", checks)
		}
	}

	assertDisabled()
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if st.versionOpen.Peek() {
		t.Fatal("version dialog did not close")
	}

	assertDisabled()

	// Real snapshots take precedence over the derived disabled state.
	st.updateState.Set(UpdateSnapshot{Status: UpdateDisabled, Detail: "构建未包含更新配置"})
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("构建未包含更新配置") {
		t.Fatalf("disabled detail snapshot missing: %q", tt.Texts())
	}

	st.updateState.Set(UpdateSnapshot{Status: UpdateError, Detail: "404 Not Found"})
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("暂未找到已发布的更新") || !tt.HasText("重试") {
		t.Fatalf("real error snapshot did not override derived disabled state: %q", tt.Texts())
	}
	click(t, tt, "重试")
	tt.Advance(100 * time.Millisecond)
	if checks != 1 {
		t.Fatalf("retry from real error snapshot did not trigger Check: checks=%d", checks)
	}

	st.updateState.Set(UpdateSnapshot{Status: UpdateIdle})
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("当前版本未启用自动更新") {
		t.Fatalf("idle snapshot did not derive disabled state: %q", tt.Texts())
	}
	if svc.enabledCalls != 2 {
		t.Fatalf("Enabled() probed %d times across 2 mounts, want 2", svc.enabledCalls)
	}

	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
	if m := tt.DisposedMemos(); len(m) > 0 {
		t.Fatalf("disposed memos: %v", m)
	}
	if ef := tt.StaticEffects(); len(ef) > 0 {
		t.Fatalf("static effects: %v", ef)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}
