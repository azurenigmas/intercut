package shell

import (
	"bytes"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPageScrollWithoutBars(t *testing.T) {
	pos := ui.NewScrollState()
	tt := ui.NewTester(func() {
		pageScrollView().TrackScroll(pos).Children(func() {
			for range 20 {
				ui.Box().Style(s.Height(50))
			}
		})
	}, 200, 100)
	tt.Frame()
	before := bytes.Clone(tt.Image().Pix)
	at := ui.Point{X: 197, Y: 50}
	tt.MoveTo(at)
	tt.Advance(time.Second)
	if !bytes.Equal(before, tt.Image().Pix) {
		t.Fatal("scrollbar appeared on hover")
	}
	tt.Scroll(at, 0, 2000)
	tt.Advance(time.Second)
	if end := ui.Untrack(pos.MaxY); end <= 0 || ui.Untrack(pos.Y) != end {
		t.Fatal("wheel did not reach bottom")
	}
	tt.Scroll(at, 0, -2000)
	tt.Advance(time.Second)
	if ui.Untrack(pos.Y) != 0 {
		t.Fatal("wheel did not return to top")
	}
}

func TestDirectDelayDisplay(t *testing.T) {
	ws := config.Default()
	ws.Casters = []config.Caster{{ID: "a", Enabled: true, URL: "https://www.douyu.com/36252"}}
	st := NewState(theme.DefaultSettings(), ws)
	if appliedSeconds(st) != 0 || st.DelaySeconds() != 60 {
		t.Fatal("direct playback must preserve configured delay")
	}
	ws.Casters = append(ws.Casters, config.Caster{ID: "b", Enabled: true, URL: "https://www.huya.com/660000"})
	st.Workspace.Set(ws)
	st.Monitor.Set(live.ProgramMonitor{Direct: true})
	if appliedSeconds(st) != 0 {
		t.Fatal("delay shown before switch")
	}
	st.Monitor.Set(live.ProgramMonitor{AppliedDelay: 60})
	if appliedSeconds(st) != 60 {
		t.Fatal("missing applied delay")
	}
}

func TestSignatureTargetAndReversal(t *testing.T) {
	for _, size := range [][2]float32{{640, 500}, {1280, 800}, {1920, 1080}} {
		st := NewState(theme.DefaultSettings(), config.Default())
		w, h := size[0], size[1]
		tt := ui.NewTester(func() { View(st) }, w, h)
		tt.Advance(2 * time.Second)
		center := ui.Point{X: w / 2, Y: h / 2}
		if r, ok := tt.Find(welcomeAction); !ok || r.Center() != center || r.W < wordWidth(w)-1 {
			t.Fatal("signature hit box", r)
		}
		tt.ClickAt(center)
		tt.Advance(100 * time.Millisecond)
		if st.Page.Peek() != Stage || tt.HasText("导播控制坞") {
			t.Fatal("entry")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(35 * time.Millisecond)
		tt.ClickAt(center)
		tt.Advance(time.Second)
		if !tt.HasText("导播控制坞") {
			t.Fatal("interrupted entry", tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		tt.ClickAt(ui.Point{X: center.X, Y: h - 50})
		tt.Advance(110 * time.Millisecond)
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if st.Page.Peek() != Home || tt.HasText("打开实验室") {
			t.Fatal("interrupted about")
		}
	}
}

func TestStageControlReadiness(t *testing.T) {
	ws := config.Default()
	ws.Settings.VisualMode = config.ModePiP
	st := NewState(theme.DefaultSettings(), ws)
	tt := ui.NewTesterWith(func() { View(st) }, 640, 500, ui.TesterOptions{ReduceMotion: true})
	st.ViewportWidth.Set(640)
	st.setPage(Stage)
	tt.Advance(time.Second)
	for _, name := range []string{"播放或暂停预览", "静音切换", "画中画"} {
		r, ok := tt.Find(name)
		if !ok || r.W != r.H {
			t.Fatal(name, r)
		}
		tt.ClickAt(r.Center())
	}
	tt.Key(0, ui.KeySpace)
	if !st.PreviewLive.Peek() || !st.Muted.Peek() || st.VisualMode.Peek() != 1 || tt.HasText("节目响度") {
		t.Fatal("standby controls active")
	}
	r, ok := tt.Find("展开导播舱")
	if !ok || r.Center().Y != 250 {
		t.Fatal("dock handle", r)
	}
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	if tt.HasText("拖入直播间链接") || !tt.HasText("待机中") || tt.HasText("提交直播间链接") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "添加链接")
	tt.Advance(time.Second)
	click(t, tt, "直播间链接")
	tt.Type("https://www.douyu.com/9999")
	tt.Advance(time.Second)
	click(t, tt, "提交直播间链接")
	for until := time.Now().Add(time.Second); st.linkPending && time.Now().Before(until); {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if len(st.Workspace.Peek().Casters) != 1 || st.linkInput.Peek() != "" {
		t.Fatal("arrow submit")
	}
	id := st.Workspace.Peek().Casters[0].ID
	st.PlayingSource.Set(id)
	st.UpdateMonitor([]live.Status{{ID: id, Tracking: align.StateLocked}}, live.ProgramMonitor{MeterReady: true})
	tt.Frame()
	if tt.HasText("节目响度") {
		t.Fatal("meter before first frame")
	}
	st.hasPicture.Set(true)
	for _, size := range fontSizeTiers {
		st.Theme.SetUIFontSize(size)
		tt.Advance(time.Second)
		bar, ok := tt.Find("导播控制坞")
		stageLimit := 640 - dockWidth(st) - 2*theme.Space16
		if !ok || bar.X < 0 || bar.X+bar.W > stageLimit {
			t.Fatalf("size %v, dock %+v, limit %.1f", size, bar, stageLimit)
		}
	}
	click(t, tt, "收起导播舱")
	tt.Advance(time.Second)
	if tt.HasText("节目响度") || tt.HasText("导播时间轨") {
		t.Fatal("technical charts should be opt-in")
	}
	st.diagnostics.Set(true)
	tt.Advance(time.Second)
	if !tt.HasText("节目响度") {
		t.Fatal("missing live meter")
	}
	click(t, tt, "播放或暂停预览")
	tt.Advance(time.Second)
	if st.PreviewLive.Peek() || tt.HasText("节目响度") {
		t.Fatal("paused meter")
	}
	if err := st.removeCaster(id); err != nil || !st.PreviewLive.Peek() {
		t.Fatal("next source cannot start", err)
	}
}

func TestProgramOnlyFullscreen(t *testing.T) {
	ws := config.Default()
	const id = "bilibili:6"
	ws.Casters = []config.Caster{{ID: id, Name: "主解说", Platform: platform.Bilibili, RoomID: "6", URL: "https://live.bilibili.com/6", Enabled: true}}
	ws.Settings.VisualMode = config.ModePiP
	st := NewState(theme.DefaultSettings(), ws)
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	tt.Advance(2 * time.Second)
	click(t, tt, welcomeAction)
	tt.Advance(time.Second)
	st.Status.Set([]live.Status{{ID: id, Bytes: 1024, Tracking: align.StateLocked}})
	f := ingest.Frame{Image: &ui.YUVImage{Width: 16, Height: 10, Planes: [3][]byte{make([]byte, 160), make([]byte, 80)}, Strides: [3]int{16, 16}}}
	st.Present(live.Presentation{Source: id, Frame: f, Camera: &live.CameraPresentation{Frame: f, Crop: config.CameraCrop{Width: 1, Height: 1}}})
	tt.Advance(time.Second)
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	before, _ := tt.Find("节目画面")
	click(t, tt, "节目画面全屏")
	tt.Advance(time.Second)
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Key(0, ui.KeySpace)
	tt.Advance(time.Second)
	screen, _ := tt.Find("节目画面")
	if !st.FullScreen.Peek() || screen.W != 1280 || screen.H != 800 || tt.Cursor() != s.CursorNone || !st.PreviewLive.Peek() {
		t.Fatal("not fullscreen", screen, tt.Cursor())
	}
	if !tt.HasText("主播镜头层") {
		t.Fatal("lost camera")
	}
	for _, name := range []string{"导播舱", "导播控制坞", "节目画面全屏", "导播时间轨", "返回首页", "展开导播舱", "退出全屏"} {
		if tt.HasText(name) {
			t.Fatal("unexpected control", name)
		}
	}
	// Moving pointer to bottom hot zone reveals the bottom-right exit control.
	tt.MoveTo(ui.Point{X: 640, Y: 780})
	tt.Advance(400 * time.Millisecond)
	exitBtn, ok := tt.Find("退出全屏")
	if !ok || exitBtn.X < 1000 || exitBtn.Y < 700 || tt.Cursor() == s.CursorNone {
		t.Fatalf("fullscreen exit button missing or misplaced: ok=%v rect=%+v cursor=%v", ok, exitBtn, tt.Cursor())
	}
	standbyPreview(t, tt, "fullscreen-exit")
	// Leaving the bottom zone hides the button and restores hidden cursor.
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	tt.Advance(700 * time.Millisecond)
	if tt.HasText("退出全屏") || tt.Cursor() != s.CursorNone {
		t.Fatalf("fullscreen exit button did not auto-hide: texts=%q cursor=%v", tt.Texts(), tt.Cursor())
	}
	// Re-enter bottom zone and click the button to exit fullscreen cleanly.
	tt.MoveTo(ui.Point{X: 640, Y: 780})
	tt.Advance(300 * time.Millisecond)
	click(t, tt, "退出全屏")
	tt.Advance(time.Second)
	after, _ := tt.Find("节目画面")
	if st.FullScreen.Peek() || st.Page.Peek() != Stage || !st.InspectorOpen.Peek() || !tt.HasText("本场主播") || before.H != after.H || max(before.W-after.W, after.W-before.W) > theme.Rim {
		t.Fatal("restore", before, after)
	}
	// Verify Escape exit still works as well.
	click(t, tt, "节目画面全屏")
	tt.Advance(time.Second)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if st.FullScreen.Peek() || st.Page.Peek() != Stage {
		t.Fatal("escape exit failed")
	}
	pt := ui.Point{X: 300, Y: 300}
	tt.ClickCount(pt, 1)
	tt.ClickCount(pt, 2)
	if !st.FullScreen.Peek() {
		t.Fatal("double-click entry")
	}
	tt.ClickCount(pt, 1)
	tt.ClickCount(pt, 2)
	if st.FullScreen.Peek() {
		t.Fatal("double-click exit")
	}
	tt.Key(0, ui.KeyF11)
	tt.Key(0, ui.KeyF11)
	if st.FullScreen.Peek() {
		t.Fatal("F11 exit")
	}
	tt.Key(0, ui.KeyF11)
	if !st.FullScreen.Peek() {
		t.Fatal("F11 entry")
	}
	st.Status.Set([]live.Status{{ID: id, Bytes: 1024}})
	tt.Advance(time.Second)
	if !st.FullScreen.Peek() {
		t.Fatal("temporary sync loss")
	}
	st.Status.Set([]live.Status{{ID: id, Lost: true}})
	tt.Advance(time.Second)
	if st.FullScreen.Peek() || !tt.HasText("信号中断") {
		t.Fatal("lost program", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestSignatureKeyboard(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	tt := ui.NewTester(func() { View(st) }, 960, 600)
	tt.Advance(2 * time.Second)
	if err := tt.Focus(welcomeAction); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if st.Page.Peek() != Stage || !tt.HasText("导播控制坞") {
		t.Fatal("keyboard entry")
	}
}

func TestDelayPopoverExitNoDrop(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.ViewportWidth.Set(1280)
	st.ViewportHeight.Set(800)
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	tt.Advance(2 * time.Second)
	click(t, tt, welcomeAction)
	tt.Advance(time.Second)

	if _, err := st.add(platform.RoomInputs("https://www.huya.com/660000 https://live.bilibili.com/6"), nil); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	dockBefore, ok := tt.Find("导播控制坞")
	if !ok {
		t.Fatal("dock missing")
	}
	click(t, tt, "播放延迟")
	tt.Advance(400 * time.Millisecond)
	standbyPreview(t, tt, "delay-popover")
	dockOpen, ok := tt.Find("导播控制坞")
	if !ok || dockOpen.Y != dockBefore.Y || dockOpen.H != dockBefore.H {
		t.Fatalf("dock shifted when delay popover opened: before=%+v open=%+v", dockBefore, dockOpen)
	}
	opt, ok := tt.Find("低延迟 12 秒")
	if !ok || opt.Y+opt.H > dockOpen.Y {
		t.Fatalf("delay popover should appear cleanly above dock: opt=%+v dock=%+v", opt, dockOpen)
	}
	// Click outside in blank area to dismiss popover; dock must stay rock-steady across exit frames.
	tt.ClickAt(ui.Point{X: 80, Y: 120})
	for range 12 {
		tt.Advance(16 * time.Millisecond)
		dockMid, ok := tt.Find("导播控制坞")
		if !ok || dockMid.Y != dockBefore.Y || dockMid.H != dockBefore.H {
			t.Fatalf("dock shifted during delay popover exit: before=%+v mid=%+v", dockBefore, dockMid)
		}
	}
	tt.Advance(300 * time.Millisecond)
	if st.DelayOpen.Peek() || tt.HasText("低延迟 12 秒") {
		t.Fatalf("delay popover did not close cleanly: open=%v texts=%q", st.DelayOpen.Peek(), tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestSourceCardContentBadge(t *testing.T) {
	ws := config.Default()
	c := config.Caster{ID: "test", Name: "主播", Enabled: true}
	ws.Casters = []config.Caster{c}
	st := NewState(theme.DefaultSettings(), ws)
	tt := ui.NewTesterWith(func() { sourceCard(st, func() config.Caster { return c }, func() bool { return false }) }, 320, 120, ui.TesterOptions{ReduceMotion: true})
	for _, tc := range []struct {
		kind content.Kind
		lost bool
		want string
	}{
		{content.Unknown, false, ""},
		{content.Match, false, "比赛二路"},
		{content.NonMatch, false, "非比赛"},
		{content.Match, true, ""},
		{content.Match, false, "比赛二路"},
	} {
		st.UpdateMonitor([]live.Status{{ID: c.ID, Content: tc.kind, Lost: tc.lost}}, live.ProgramMonitor{})
		tt.Advance(time.Second)
		for _, label := range []string{"比赛二路", "非比赛"} {
			if tt.HasText(label) != (tc.want == label) {
				t.Fatalf("want %q, got %v", tc.want, tt.Texts())
			}
		}
		if !tt.HasText("主播") || !tt.HasText("移除 主播") {
			t.Fatal(tt.Texts())
		}
	}
}
