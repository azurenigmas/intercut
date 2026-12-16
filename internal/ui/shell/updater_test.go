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
	enabled    bool
	version    string
	checkFn    func(func(UpdateSnapshot))
	installFn  func(func(UpdateSnapshot))
	relaunched bool
}

func (f *fakeUpdater) Enabled() bool          { return f.enabled }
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

func TestSettingsUpdaterLifecycle(t *testing.T) {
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

	openSection(tt, Settings)
	if !tt.HasText("软件更新") || !tt.HasText("v0.1.0") || !tt.HasText("检查更新") {
		t.Fatalf("updater card missing in Settings: %q", tt.Texts())
	}

	click(t, tt, "检查更新")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("正在连接 GitHub Releases 检查更新…") {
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
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}
