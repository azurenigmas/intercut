package shell

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/sfx"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

type fakeSfx struct {
	mu    sync.Mutex
	kinds []sfx.Kind
}

func (f *fakeSfx) Play(k sfx.Kind) bool {
	f.mu.Lock()
	f.kinds = append(f.kinds, k)
	f.mu.Unlock()
	return true
}

func (f *fakeSfx) take() []sfx.Kind {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(f.kinds)
	f.kinds = nil
	return out
}

func soundTester(t *testing.T, ws config.Workspace) (*State, *ui.Tester, *fakeSfx) {
	t.Helper()
	st := NewState(theme.DefaultSettings(), ws)
	fake := &fakeSfx{}
	st.Sfx.SetPlayer(fake)
	st.Muted.Set(false)
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 1000, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	return st, tt, fake
}

// sfxGap lets the real wall-clock throttle window pass between cues in tests.
func sfxGap() { time.Sleep(65 * time.Millisecond) }

func TestSfxGatesAndExplicitSettings(t *testing.T) {
	st, tt, fake := soundTester(t, config.Default())
	tt.Advance(500 * time.Millisecond)
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("startup emitted cues: %v", got)
	}
	st.setPage(Settings)
	tt.Advance(500 * time.Millisecond)
	sfxGap()

	click(t, tt, "剪贴板链接监听")
	tt.Advance(200 * time.Millisecond)
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Tick}) {
		t.Fatalf("switch cue: %v", got)
	}
	if st.ClipboardWatch.Peek() {
		t.Fatal("switch did not turn off")
	}
	// Programmatic updates (preference restore / rollback) never sound.
	st.diagnostics.Set(true)
	tt.Advance(200 * time.Millisecond)
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("programmatic change sounded: %v", got)
	}

	// Global mute silences every cue, including the switch cue itself.
	st.Muted.Set(true)
	sfxGap()
	click(t, tt, "显示底部操作坞")
	tt.Advance(200 * time.Millisecond)
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("muted state emitted: %v", got)
	}
	// -silent also silences everything.
	st.Muted.Set(false)
	st.SilentMode = true
	sfxGap()
	click(t, tt, "显示底部操作坞")
	tt.Advance(200 * time.Millisecond)
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("-silent emitted: %v", got)
	}
	st.SilentMode = false
	sfxGap()

	// The independent sound preference persists and gates cues. Turning it
	// off is silent; turning it back on ticks once.
	click(t, tt, "交互音效")
	tt.Advance(200 * time.Millisecond)
	if st.SoundFX.Peek() {
		t.Fatal("sound preference did not turn off")
	}
	if ws := st.Workspace.Peek(); ws.Interface == nil || !ws.Interface.SoundOff {
		t.Fatal("sound preference was not persisted")
	}
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("disabling sound still ticked: %v", got)
	}
	sfxGap()
	click(t, tt, "显示技术图表")
	tt.Advance(200 * time.Millisecond)
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("disabled sound played: %v", got)
	}
	sfxGap()
	click(t, tt, "交互音效")
	tt.Advance(200 * time.Millisecond)
	if !st.SoundFX.Peek() {
		t.Fatal("sound preference did not re-enable")
	}
	if ws := st.Workspace.Peek(); ws.Interface == nil || ws.Interface.SoundOff {
		t.Fatal("sound preference was not rolled into workspace")
	}
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Tick}) {
		t.Fatalf("re-enabling sound cue: %v", got)
	}
}

func TestSfxSilentDuringAudibleLiveProgramme(t *testing.T) {
	ws := config.Default()
	const id = "huya:660000"
	ws.Casters = []config.Caster{{ID: id, Name: "主解说", Platform: platform.Huya, RoomID: "660000", URL: "https://www.huya.com/660000", Enabled: true}}
	st, tt, fake := soundTester(t, ws)
	st.setPage(Stage)
	st.Status.Set([]live.Status{{ID: id, Bytes: 1024, Tracking: align.StateLocked}})
	st.PlayingSource.Set(id)
	st.hasPicture.Set(true)
	tt.Advance(300 * time.Millisecond)
	if st.phase() != phaseLive || !st.soundBlocked() {
		t.Fatalf("setup not live audible: phase=%v blocked=%v", st.phase(), st.soundBlocked())
	}
	st.sfxTick()
	st.sfxConfirm()
	tt.Advance(100 * time.Millisecond)
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("audible live programme emitted UI cues: %v", got)
	}
	// Pausing the preview makes the programme silent, so UI cues return
	// (subject to the other gates and throttling).
	st.PreviewLive.Set(false)
	time.Sleep(65 * time.Millisecond)
	if !st.Sfx.Play(sfx.Tick) {
		t.Fatal("paused preview suppressed UI cue")
	}
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Tick}) {
		t.Fatalf("paused preview cue: %v", got)
	}
}

func TestSfxDockFoldAndImportConfirm(t *testing.T) {
	st, tt, fake := soundTester(t, config.Default())
	click(t, tt, welcomeAction)
	tt.Advance(300 * time.Millisecond)
	sfxGap()
	click(t, tt, "展开导播舱")
	tt.Advance(300 * time.Millisecond)
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Fold}) {
		t.Fatalf("dock open cue: %v", got)
	}
	click(t, tt, "添加链接")
	tt.Advance(300 * time.Millisecond)
	sfxGap()
	if !tt.Focused("直播间链接") {
		t.Fatal("dock link input did not take focus")
	}
	tt.Type("https://www.huya.com/660000")
	tt.Key(0, ui.KeyEnter)
	for end := time.Now().Add(time.Second); st.linkPending && time.Now().Before(end); {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	tt.Advance(200 * time.Millisecond)
	if len(st.Workspace.Peek().Casters) != 1 {
		t.Fatalf("import failed: %v", st.Workspace.Peek().Casters)
	}
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Confirm}) {
		t.Fatalf("import cue: %v", got)
	}
	sfxGap()
	click(t, tt, "收起导播舱")
	tt.Advance(200 * time.Millisecond)
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Fold}) {
		t.Fatalf("dock close cue: %v", got)
	}
	// Ctrl+B toggles the dock with the same fold cue.
	sfxGap()
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(200 * time.Millisecond)
	if !st.InspectorOpen.Peek() {
		t.Fatal("Ctrl+B did not open dock")
	}
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Fold}) {
		t.Fatalf("Ctrl+B open cue: %v", got)
	}
	// Escape closes the dock before navigating away.
	sfxGap()
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	if st.InspectorOpen.Peek() || st.Page.Peek() != Stage {
		t.Fatal("Escape did not close dock first")
	}
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Fold}) {
		t.Fatalf("Escape dock fold cue: %v", got)
	}
	// Page navigation closes the dock silently.
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(200 * time.Millisecond)
	fake.take()
	st.setPage(Home)
	tt.Advance(200 * time.Millisecond)
	if st.InspectorOpen.Peek() {
		t.Fatal("navigation did not close dock")
	}
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("navigation fold sounded: %v", got)
	}
}

func TestSfxFavoriteAndGroupCreate(t *testing.T) {
	roster, err := LoadRoster("")
	if err != nil || len(roster) < 2 {
		t.Fatal(err)
	}
	st, tt, fake := soundTester(t, config.Default())
	st.SetRoster(roster[:2])
	st.prefsTab = 1 // system library
	st.setPage(Preferences)
	tt.Advance(400 * time.Millisecond)
	name := roster[0].Name
	sfxGap()
	click(t, tt, "收藏 "+name)
	tt.Advance(300 * time.Millisecond)
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Confirm}) {
		t.Fatalf("favorite cue: %v", got)
	}
	// Unfavoriting is not a confirmed favorite.
	click(t, tt, "收藏 "+name)
	tt.Advance(300 * time.Millisecond)
	if got := fake.take(); len(got) != 0 {
		t.Fatalf("unfavorite sounded: %v", got)
	}
	// Create a group from two selected system rooms.
	click(t, tt, "选择 "+roster[0].Name)
	click(t, tt, "选择 "+roster[1].Name)
	tt.Advance(200 * time.Millisecond)
	sfxGap()
	click(t, tt, "新建组")
	tt.Advance(300 * time.Millisecond)
	if len(st.Workspace.Peek().Groups) != 1 {
		t.Fatal("group not created")
	}
	if got := fake.take(); !slices.Equal(got, []sfx.Kind{sfx.Confirm}) {
		t.Fatalf("group create cue: %v", got)
	}
}

func TestAllMutedEmptyAndFailedAreDistinct(t *testing.T) {
	ws := config.Default()
	ws.Casters = []config.Caster{{ID: "huya:660000", Name: "虎牙主播", Platform: platform.Huya, RoomID: "660000", URL: "https://www.huya.com/660000", Enabled: true, Muted: true}}
	st := NewState(theme.DefaultSettings(), ws)
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	st.setPage(Stage)
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("已静音") || !tt.HasText("管理来源") || tt.HasText("拖入直播间链接") || tt.HasText("信号中断") {
		t.Fatalf("all-muted state wrong: %q", tt.Texts())
	}
	if !st.Workspace.Peek().Casters[0].Muted {
		t.Fatal("all-muted recovery unmuted the source on its own")
	}
	click(t, tt, "管理来源")
	tt.Advance(300 * time.Millisecond)
	if !st.InspectorOpen.Peek() || !st.Workspace.Peek().Casters[0].Muted {
		t.Fatal("management entry wrong")
	}

	// Empty stage offers drag/paste, never the muted state.
	empty := NewState(theme.DefaultSettings(), config.Default())
	et := ui.NewTesterWith(func() { View(empty) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer et.Close()
	empty.setPage(Stage)
	et.Advance(500 * time.Millisecond)
	if !et.HasText("拖入直播间链接") || et.HasText("已静音") || et.HasText("信号中断") {
		t.Fatalf("empty state wrong: %q", et.Texts())
	}

	// Failed connections stay distinct from muted.
	ws2 := config.Default()
	ws2.Casters = []config.Caster{{ID: "huya:660001", Name: "断开主播", Platform: platform.Huya, RoomID: "660001", URL: "https://www.huya.com/660001", Enabled: true}}
	failed := NewState(theme.DefaultSettings(), ws2)
	failed.Refresh = func() {}
	ft := ui.NewTesterWith(func() { View(failed) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer ft.Close()
	failed.setPage(Stage)
	failed.UpdateMonitor([]live.Status{{ID: "huya:660001", Lost: true, Detail: "capture: HTTP 403"}}, live.ProgramMonitor{})
	ft.Advance(500 * time.Millisecond)
	if !ft.HasText("信号中断") || !ft.HasText("重试") || ft.HasText("已静音") || ft.HasText("拖入直播间链接") {
		t.Fatalf("failed state wrong: %q", ft.Texts())
	}
}

func TestImportCancellationAndStaleResult(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	release := make(chan struct{})
	started := make(chan struct{})
	var calls atomic.Int32
	st.ImportInputs = func(ctx context.Context, raw string) []platform.Input {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return platform.RoomInputs("https://www.huya.com/660000")
		}
		return platform.RoomInputs("https://live.bilibili.com/6")
	}
	var doneKeys []string
	var tt *ui.Tester
	tt = ui.NewTester(func() {
		ui.Button("提交").OnClick(func() {
			st.linkPending = true
			st.inputBusy.Set(true)
			submitLinks(ui.Current(), context.Background(), st, "https://www.huya.com/660000", func(k string) {
				st.linkPending = false
				st.inputBusy.Set(false)
				doneKeys = append(doneKeys, k)
			})
		})
	}, 200, 100)
	defer tt.Close()
	click(t, tt, "提交")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("import did not start")
	}
	// Navigating away cancels the pending import and resets busy flags.
	st.setPage(Preferences)
	if st.linkPending || st.inputBusy.Peek() {
		t.Fatal("page switch left import busy")
	}
	close(release)
	for range 5 {
		tt.Advance(20 * time.Millisecond)
	}
	if len(st.Workspace.Peek().Casters) != 0 || len(doneKeys) != 0 {
		t.Fatalf("stale import landed after page switch: casters=%v done=%v", st.Workspace.Peek().Casters, doneKeys)
	}

	// A quick second submission after cancel is not polluted by the stale one.
	st2 := NewState(theme.DefaultSettings(), config.Default())
	release2 := make(chan struct{})
	started2 := make(chan struct{})
	var calls2 atomic.Int32
	st2.ImportInputs = func(ctx context.Context, raw string) []platform.Input {
		if calls2.Add(1) == 1 {
			close(started2)
			<-release2
			return platform.RoomInputs("https://www.huya.com/660000")
		}
		return platform.RoomInputs("https://live.bilibili.com/6")
	}
	var done2 []string
	var tt2 *ui.Tester
	tt2 = ui.NewTester(func() {
		ui.Button("提交").OnClick(func() {
			submitLinks(ui.Current(), context.Background(), st2, "x", func(k string) { done2 = append(done2, k) })
		})
	}, 200, 100)
	defer tt2.Close()
	click(t, tt2, "提交")
	<-started2
	click(t, tt2, "提交")
	for end := time.Now().Add(time.Second); len(st2.Workspace.Peek().Casters) == 0 && time.Now().Before(end); {
		tt2.Frame()
		time.Sleep(time.Millisecond)
	}
	close(release2)
	for range 5 {
		tt2.Advance(20 * time.Millisecond)
	}
	casters := st2.Workspace.Peek().Casters
	if len(casters) != 1 || casters[0].RoomID != "6" || !slices.Equal(done2, []string{"bilibili:6"}) {
		t.Fatalf("quick resubmit polluted: casters=%v done=%v", casters, done2)
	}
}

func TestEscapeExitsTextAndInlineEditBeforePage(t *testing.T) {
	ws := config.Default()
	ws.Library = []config.Caster{{ID: "huya:660000", Name: "虎牙主播", Platform: platform.Huya, RoomID: "660000", URL: "https://www.huya.com/660000", Enabled: true}}
	ws.Casters = slices.Clone(ws.Library)
	ws.Groups = []config.Group{{ID: "g1", Name: "KPL", Members: []string{"huya:660000"}}}
	st := NewState(theme.DefaultSettings(), ws)
	st.prefsTab = 2
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	st.setPage(Preferences)
	tt.Advance(400 * time.Millisecond)
	click(t, tt, "展开 KPL")
	tt.Advance(200 * time.Millisecond)
	click(t, tt, "重命名 KPL")
	tt.Advance(200 * time.Millisecond)
	if !tt.Focused("修改组名") {
		t.Fatal("rename field not focused")
	}
	tt.Type("新名字")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	if st.Page.Peek() != Preferences || tt.HasText("修改组名") || st.Workspace.Peek().Groups[0].Name != "KPL" {
		t.Fatalf("inline edit Escape leaked: page=%v groups=%v", st.Page.Peek(), st.Workspace.Peek().Groups)
	}
	// Search field Escape clears focus first, then a second Escape leaves the page.
	click(t, tt, "我的主播")
	tt.Advance(200 * time.Millisecond)
	if err := tt.Focus("搜索主播或房间号"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if !tt.Focused("搜索主播或房间号") {
		t.Fatal("search field not focused")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if st.Page.Peek() != Preferences || tt.Focused("搜索主播或房间号") {
		t.Fatal("first Escape should only blur text field")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	if st.Page.Peek() != Home {
		t.Fatal("second Escape did not leave page")
	}

	// Dock link field: Escape blurs first, then closes the dock, then leaves stage.
	click(t, tt, welcomeAction)
	tt.Advance(200 * time.Millisecond)
	click(t, tt, "展开导播舱")
	tt.Advance(200 * time.Millisecond)
	click(t, tt, "添加链接")
	tt.Advance(200 * time.Millisecond)
	if !tt.Focused("直播间链接") {
		t.Fatal("dock link input not focused")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(150 * time.Millisecond)
	if !st.InspectorOpen.Peek() || st.Page.Peek() != Stage || tt.Focused("直播间链接") {
		t.Fatal("first Escape should blur the dock input only")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(200 * time.Millisecond)
	if st.InspectorOpen.Peek() || st.Page.Peek() != Stage {
		t.Fatal("second Escape should close the dock only")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	if st.Page.Peek() != Home {
		t.Fatal("third Escape should return home")
	}
}

type reuseAccounts struct{}

func (reuseAccounts) Run(k platform.Kind, a AccountAction, done func(bool, error)) {
	switch a {
	case CheckAccount:
		done(false, nil)
	case LoginAccount:
		done(false, ErrLoginWindowOpen)
	default:
		done(false, nil)
	}
}

func TestLoginWindowReuseDoesNotReportFailure(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.accountsOpen.Set(true)
	st.Accounts = reuseAccounts{}
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Advance(300 * time.Millisecond)
	click(t, tt, "登录 虎牙")
	tt.Advance(300 * time.Millisecond)
	if tt.HasText("操作失败，请重试") || !tt.HasText("等待网页登录") {
		t.Fatalf("reused login window reported as failure: %q", tt.Texts())
	}
}

func TestRenameFeedback(t *testing.T) {
	ws := config.Default()
	ws.Library = []config.Caster{{ID: "huya:660000", Name: "虎牙主播", Platform: platform.Huya, RoomID: "660000", URL: "https://www.huya.com/660000", Enabled: true}}
	ws.Groups = []config.Group{{ID: "g1", Name: "KPL", Members: []string{"huya:660000"}}}
	st := NewState(theme.DefaultSettings(), ws)
	st.prefsTab = 2
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	st.setPage(Preferences)
	tt.Advance(300 * time.Millisecond)
	click(t, tt, "展开 KPL")
	tt.Advance(150 * time.Millisecond)
	click(t, tt, "重命名 KPL")
	tt.Advance(150 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("新阵容")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(300 * time.Millisecond)
	if st.Workspace.Peek().Groups[0].Name != "新阵容" || !tt.HasText("已重命名为 新阵容") {
		t.Fatalf("rename feedback missing: %q", tt.Texts())
	}
}

func TestQualitySelectorRollsBackOnSaveFailure(t *testing.T) {
	ws := config.Default()
	const id = "huya:660002"
	ws.Casters = []config.Caster{{ID: id, Name: "虎牙赛事", Platform: platform.Huya, RoomID: "660002", URL: "https://www.huya.com/660002", Enabled: true}}
	st := NewState(theme.DefaultSettings(), ws)
	saveErr := true
	st.Save = func(config.Workspace) error {
		if saveErr {
			return errors.New("磁盘只读")
		}
		return nil
	}
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	st.setPage(Stage)
	tt.Advance(400 * time.Millisecond)
	click(t, tt, "清晰度")
	tt.Advance(300 * time.Millisecond)
	global, ok := tt.Find("全局清晰度")
	if !ok {
		t.Fatal("global quality selector missing", tt.Texts())
	}
	// Attempt a failing change to 中 (3rd of 4 equal segments).
	tt.ClickAt(ui.Point{X: global.X + global.W*0.625, Y: global.Center().Y})
	tt.Advance(300 * time.Millisecond)
	if got := st.Workspace.Peek().Settings.Quality; got != "" {
		t.Fatalf("failed save changed quality to %q", got)
	}
	casterRect, ok := tt.Find("清晰度 虎牙赛事")
	if !ok {
		t.Fatal("per-caster selector missing", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: casterRect.X + casterRect.W*0.375, Y: casterRect.Center().Y})
	tt.Advance(300 * time.Millisecond)
	if got := st.Workspace.Peek().Casters[0].Quality; got != "" {
		t.Fatalf("failed save changed per-caster quality to %q", got)
	}
	// After the save succeeds, the same selections apply.
	saveErr = false
	tt.ClickAt(ui.Point{X: global.X + global.W*0.625, Y: global.Center().Y})
	tt.Advance(300 * time.Millisecond)
	if got := st.Workspace.Peek().Settings.Quality; got != "medium" {
		t.Fatalf("successful global quality save failed: %q", got)
	}
	tt.ClickAt(ui.Point{X: casterRect.X + casterRect.W*0.375, Y: casterRect.Center().Y})
	tt.Advance(300 * time.Millisecond)
	if got := st.Workspace.Peek().Casters[0].Quality; got != "low" {
		t.Fatalf("successful per-caster quality save failed: %q", got)
	}
}

func TestPresenceReopenWhileCancelledResolverExits(t *testing.T) {
	hub := newPresenceHub()
	room := platform.RoomInputs("https://live.bilibili.com/11159501")[0].Room
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		defer close(closed)
		hub.fetch(ctx, func(ctx context.Context, _ platform.Source) platform.Presence {
			close(started)
			<-ctx.Done()
			<-release
			return platform.Unknown
		}, room, false)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first resolver did not start")
	}
	cancel()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("closing the panel waited for the resolver")
	}
	reopen, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	got := hub.fetch(reopen, func(context.Context, platform.Source) platform.Presence {
		return platform.Online
	}, room, false)
	if got != platform.Online {
		t.Fatal("reopened panel joined the cancelled request")
	}
}

func TestPresenceSharedCacheRefreshAndCancel(t *testing.T) {
	room := casterForInput(platform.RoomInputs("https://live.bilibili.com/11159501")[0])
	var calls atomic.Int32
	st := NewState(theme.DefaultSettings(), config.Default())
	st.CheckRoom = func(ctx context.Context, _ platform.Source) platform.Presence {
		calls.Add(1)
		return platform.Online
	}
	var p1, p2 *roomPresence
	tt := ui.NewTester(func() {
		p1 = newRoomPresence()
		p2 = newRoomPresence()
		p1.watch(context.Background(), st, func() []config.Caster { return []config.Caster{room} })
		p2.watch(context.Background(), st, func() []config.Caster { return []config.Caster{room} })
	}, 100, 100)
	defer tt.Close()
	for end := time.Now().Add(time.Second); (p1.status(room) != platform.Online || p2.status(room) != platform.Online) && time.Now().Before(end); {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	if calls.Load() != 1 {
		t.Fatalf("two panels queried the same room %d times within the cache window", calls.Load())
	}
	// Refreshing one panel forces a fresh check shared through the cache.
	p1.refresh.Set(1)
	for end := time.Now().Add(time.Second); calls.Load() < 2 && time.Now().Before(end); {
		tt.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("refresh did not recheck: calls=%d", calls.Load())
	}
	tt.Advance(100 * time.Millisecond)
	if calls.Load() != 2 {
		t.Fatalf("other panel re-requested after refresh: calls=%d", calls.Load())
	}

	// Unmounting cancels an in-flight check through its context.
	st2 := NewState(theme.DefaultSettings(), config.Default())
	blocked := make(chan struct{})
	canceled := make(chan struct{})
	st2.CheckRoom = func(ctx context.Context, _ platform.Source) platform.Presence {
		close(blocked)
		<-ctx.Done()
		close(canceled)
		return platform.Unknown
	}
	show := ui.NewSignal(true)
	tt2 := ui.NewTester(func() {
		ui.Show(show.Get, func() {
			p := newRoomPresence()
			p.watch(context.Background(), st2, func() []config.Caster { return []config.Caster{room} })
		})
	}, 100, 100)
	defer tt2.Close()
	select {
	case <-blocked:
	case <-time.After(time.Second):
		t.Fatal("presence check did not start")
	}
	show.Set(false)
	tt2.Advance(10 * time.Millisecond)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("unmounting did not cancel the presence check")
	}
}

func TestOfflineHeaderStaticAndDockTabClosesLinkTray(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	defer tt.Close()
	room := casterForInput(platform.RoomInputs("https://live.bilibili.com/11159501")[0])
	room.Name = "MzQing"
	st.CheckRoom = func(context.Context, platform.Source) platform.Presence { return platform.Offline }
	ws := st.Workspace.Peek()
	ws.Library = []config.Caster{room}
	if err := st.storeWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "展开导播舱")
	tt.Advance(400 * time.Millisecond)
	for end := time.Now().Add(time.Second); !tt.HasText("未开播 · 1") && time.Now().Before(end); {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if !tt.HasText("未开播 · 1") {
		t.Fatalf("offline count missing: %q", tt.Texts())
	}
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Name == "未开播主播" {
			t.Fatal("non-collapsible offline header is still exposed as a clickable button")
		}
	}
	click(t, tt, "添加链接")
	tt.Advance(200 * time.Millisecond)
	if !tt.Focused("直播间链接") {
		t.Fatal("dock input did not focus")
	}
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(100 * time.Millisecond)
	if !st.InspectorOpen.Peek() || !tt.Focused("直播间链接") {
		t.Fatal("stage shortcut stole focus from the link field")
	}
	click(t, tt, "在线主播")
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("直播间链接"); ok {
		t.Fatal("link tray stayed open after switching dock tab")
	}
	if tt.Focused("直播间链接") {
		t.Fatal("stale focus after switching tab")
	}
}

func TestHomeSectorsVisibleAndClickableFirstFrame(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	defer tt.Close()
	// No virtual time advance: the sector must accept the click on the first frame.
	tt.ClickAt(ui.Point{X: 60, Y: 180})
	tt.Advance(100 * time.Millisecond)
	if st.Page.Peek() != Settings {
		t.Fatalf("home sector not clickable on first frame, page=%v", st.Page.Peek())
	}
}

func TestCustomAvatarDecodedLazily(t *testing.T) {
	dir := t.TempDir()
	avatar := filepath.Join(dir, "avatar.png")
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.Set(x, y, color.RGBA{R: 200, G: 120, B: 80, A: 255})
		}
	}
	f, err := os.Create(avatar)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	rosterPath := filepath.Join(dir, "roster.json")
	data := `[{"name":"头像主播","url":"https://www.huya.com/660000","avatar":"avatar.png"}]`
	if err := os.WriteFile(rosterPath, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	roster, err := LoadRoster(rosterPath)
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(roster, func(p Preset) bool { return p.Name == "头像主播" })
	if idx < 0 {
		t.Fatal("custom roster entry missing")
	}
	custom := roster[idx]
	if custom.bitmap != nil {
		t.Fatal("custom avatar decoded during roster load")
	}
	if custom.avatarPath == "" {
		t.Fatal("avatar path was not remembered")
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SetRoster(roster)
	resolved := st.preset(casterForInput(custom.input))
	if resolved.bitmap == nil {
		t.Fatal("avatar was not decoded when a row needed it")
	}
}

func TestLayoutsStayWithinViewport(t *testing.T) {
	for _, wh := range [][2]int{{640, 500}, {1280, 800}} {
		for _, font := range fontSizeTiers {
			w, h := wh[0], wh[1]
			ws := config.Default()
			longName := "一位名字特别特别长需要省略显示的测试主播"
			room := config.Caster{ID: "huya:660000", Name: longName, Platform: platform.Huya, RoomID: "660000", URL: "https://www.huya.com/660000", Enabled: true}
			ws.Library = []config.Caster{room}
			ws.Casters = slices.Clone(ws.Library)
			ws.Groups = []config.Group{{ID: "g1", Name: "一个非常非常长的主播组名字用于验证省略", Members: []string{"huya:660000"}}}
			ws.Settings.BufferSeconds = 30
			initial := theme.DefaultSettings()
			initial.UIFontSize = font
			st := NewState(initial, ws)
			st.ViewportWidth.Set(w)
			st.ViewportHeight.Set(h)
			tt := ui.NewTesterWith(func() { View(st) }, float32(w), float32(h), ui.TesterOptions{ReduceMotion: true})
			inViewH := func(label string, r ui.Rect, ok bool) {
				t.Helper()
				if !ok {
					t.Fatalf("%dx%d font %.0f: %q missing: %q", w, h, font, label, tt.Texts())
				}
				if r.X < -1 || r.X+r.W > float32(w)+1 {
					t.Fatalf("%dx%d font %.0f: %q overflows horizontally: %+v", w, h, font, label, r)
				}
			}
			inView := func(label string, r ui.Rect, ok bool) {
				t.Helper()
				if !ok {
					t.Fatalf("%dx%d font %.0f: %q missing: %q", w, h, font, label, tt.Texts())
				}
				if r.X < -1 || r.Y < -1 || r.X+r.W > float32(w)+1 || r.Y+r.H > float32(h)+1 {
					t.Fatalf("%dx%d font %.0f: %q overflows viewport: %+v", w, h, font, label, r)
				}
			}
			st.setPage(Settings)
			tt.Advance(200 * time.Millisecond)
			for _, label := range []string{"强调色", "界面缩放", "交互音效"} {
				r, ok := tt.Find(label)
				inViewH("settings "+label, r, ok)
			}
			checkWidth := func(label string) {
				t.Helper()
				r, ok := tt.Find(label)
				inViewH(label, r, ok)
				if r.W < 4*st.Theme.Controls.Peek().Height {
					t.Fatalf("%dx%d font %.0f: %q collapsed: %+v", w, h, font, label, r)
				}
			}
			checkWidth("全局清晰度")
			st.setPage(Preferences)
			tt.Advance(200 * time.Millisecond)
			for _, tab := range []string{"我的主播", "系统库", "主播组", "播放偏好"} {
				click(t, tt, tab)
				tt.Advance(200 * time.Millisecond)
				r, ok := tt.Find("偏好分类")
				inView("prefs tab "+tab, r, ok)
				if tab == "系统库" {
					checkWidth("搜索主播或房间号")
				}
			}
			r, ok := tt.Find("播放延迟档位")
			inView("playback delay", r, ok)
			r, ok = tt.Find("画面模式")
			inView("visual mode", r, ok)
			st.setPage(About)
			tt.Advance(250 * time.Millisecond)
			r, ok = tt.Find("版本信息")
			inView("about version", r, ok)
			st.setPage(Stage)
			tt.Advance(250 * time.Millisecond)
			click(t, tt, "展开导播舱")
			tt.Advance(250 * time.Millisecond)
			r, ok = tt.Find("导播控制坞")
			inView("dock", r, ok)
			r, ok = tt.Find("导播舱分类")
			inView("dock tabs", r, ok)
			if u := tt.Untracked(); len(u) > 0 {
				t.Fatalf("%dx%d font %.0f: untracked reads: %v", w, h, font, u)
			}
			tt.Close()
		}
	}
}
