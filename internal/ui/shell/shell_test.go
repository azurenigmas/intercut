package shell

import (
	"errors"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestIconsValidAndNoPencil(t *testing.T) {
	for _, name := range icons.All() {
		lower := strings.ToLower(string(name))
		if strings.Contains(lower, "pencil") || strings.Contains(lower, "pen") || name.SVG() == nil {
			t.Fatalf("invalid or disallowed icon: %s", name)
		}
	}
}

func openSection(tt *ui.Tester, page Page) {
	tt.Advance(2 * time.Second)
	x, y := map[Page]int{Settings: 72, Preferences: 1208, About: 640}[page], 280
	if page == About {
		y = 735
	}
	tt.ClickAt(ui.Point{X: float32(x), Y: float32(y)})
	tt.Advance(time.Second)
}
func TestHomeSectors(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	for _, page := range []Page{Settings, Preferences, About} {
		openSection(tt, page)
		if st.Page.Peek() != page {
			t.Fatalf("wanted %d got %d: %q", page, st.Page.Peek(), tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(time.Second)
		if st.Page.Peek() != Home {
			t.Fatal("did not return")
		}
	}
}
func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
}

func TestShellMountAndInteractions(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	tt.Advance(2 * time.Second)
	for _, label := range []string{"READY", "ENTER STAGE", "STANDBY"} {
		if tt.HasText(label) {
			t.Fatal("home label", label)
		}
	}
	tt.ClickAt(ui.Point{X: 80, Y: 225})
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if st.Page.Peek() != Home {
		t.Fatal("reversal")
	}
	tt.Resize(640, 500)
	st.ViewportWidth.Set(640)
	st.ViewportHeight.Set(500)
	click(t, tt, welcomeAction)
	tt.Advance(200 * time.Millisecond)
	if st.Page.Peek() != Stage || tt.HasText("导播控制坞") {
		t.Fatal("premature stage controls")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	click(t, tt, welcomeAction)
	tt.Advance(time.Second)
	if !tt.HasText("拖入直播间链接") {
		t.Fatal(tt.Texts())
	}
	if _, err := st.add(platform.RoomInputs("https://www.huya.com/660000 https://live.bilibili.com/6"), nil); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	click(t, tt, "播放延迟")
	tt.Advance(time.Second)
	click(t, tt, "低延迟 12 秒")
	if st.Workspace.Peek().Settings.BufferSeconds != 12 {
		t.Fatal("delay not updated")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyF11)
	tt.ClickCount(ui.Point{X: 320, Y: 250}, 1)
	tt.ClickCount(ui.Point{X: 320, Y: 250}, 2)
	if st.FullScreen.Peek() || tt.HasText("节目画面全屏") || tt.HasText("切换全屏") {
		t.Fatal("standby must not enter fullscreen")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if st.Page.Peek() != Home {
		t.Fatal("return home")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestClipboardOfferAndRoster(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	preset := platform.RoomInputs("https://www.huya.com/660000")[0]
	st.SetRoster([]Preset{{Name: "二路主播 A", Platform: platform.Huya, URL: preset.Room.CanonicalURL, input: preset, key: inputKey(preset)}})
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	tt.Advance(2 * time.Second)
	click(t, tt, welcomeAction)
	tt.Advance(time.Second)
	st.ClipboardText("普通视频 https://www.bilibili.com/video/BV123 及短链 https://b23.tv/xyz")
	tt.Advance(time.Second)
	if st.offer.Peek().key != "" {
		t.Fatal("non-room URLs should be ignored")
	}
	st.ClipboardText("主播分享（https://live.bilibili.com/6?from=share）快来")
	tt.Advance(time.Second)
	if st.offer.Peek().key != "bilibili:6" {
		t.Fatalf("missing clipboard offer: %+v", st.offer.Peek())
	}
	if err := tt.Hover("一键导入"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(9 * time.Second)
	if st.offer.Peek().key == "" {
		t.Fatal("hover should pause the countdown")
	}
	click(t, tt, "一键导入")
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Casters) != 1 || st.offer.Peek().key != "" || st.InspectorOpen.Peek() {
		t.Fatal("closed dock import did not commit")
	}
	st.ClipboardText("https://live.bilibili.com/6")
	tt.Advance(time.Second)
	if st.offer.Peek().key != "" {
		t.Fatal("duplicate room offered again")
	}
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	if err := st.toggleRoom(inputKey(preset)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Casters) != 2 {
		t.Fatal("roster did not add the selected room")
	}
	if err := st.toggleRoom(inputKey(preset)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Casters) != 1 {
		t.Fatal("roster did not remove the selected room")
	}
	st.ClipboardText("https://www.douyu.com/99999")
	tt.Advance(time.Second)
	click(t, tt, "一键导入")
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Casters) != 2 || !st.InspectorOpen.Peek() {
		t.Fatal("open dock import did not commit")
	}

	st.ClipboardText("https://live.douyin.com/80017709309")
	tt.Advance(time.Second)
	tt.Key(0, ui.KeyEscape)
	if st.offer.Peek().key != "" || !st.InspectorOpen.Peek() {
		t.Fatal("Escape should dismiss the offer before the dock")
	}
	tt.MoveTo(ui.Point{X: 25, Y: 300})
	st.ClipboardText("https://live.bilibili.com/10")
	tt.Advance(16 * time.Millisecond)
	if st.offer.Peek().key == "" {
		t.Fatalf("new room was not offered after dismissing the previous room: %v", st.dismissed)
	}
	tt.Advance(importLifetime - 100*time.Millisecond)
	if st.offer.Peek().key == "" {
		t.Fatal("offer disappeared before its deadline")
	}
	tt.Advance(200 * time.Millisecond)
	if st.offer.Peek().key != "" || !st.dismissed["bilibili:10"] {
		t.Fatal("offer did not time out and deduplicate")
	}
}

func TestReducedMotionNavigation(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	tt := ui.NewTesterWith(func() { View(st) }, 640, 500, ui.TesterOptions{ReduceMotion: true})
	tt.ClickAt(ui.Point{X: 60, Y: 180})
	if st.Page.Peek() != Settings {
		t.Fatal("settings unavailable with reduced motion")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(2 * time.Second)
	click(t, tt, welcomeAction)
	click(t, tt, "展开导播舱")
	if !st.InspectorOpen.Peek() {
		t.Fatal("dock unavailable with reduced motion")
	}
}

func TestDirectorDockLayoutAndEmptyTrack(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.ViewportWidth.Set(640)
	input := platform.RoomInputs("https://live.bilibili.com/6")[0]
	st.SetRoster([]Preset{{Name: "KPL 官方直播", Platform: platform.Bilibili, URL: input.Room.CanonicalURL, Official: true, input: input, key: inputKey(input)}})
	tt := ui.NewTester(func() { View(st) }, 640, 500)
	tt.Advance(2 * time.Second)
	click(t, tt, welcomeAction)
	tt.Advance(time.Second)
	click(t, tt, "展开导播舱")
	for range 8 {
		tt.Advance(16 * time.Millisecond)
		if bounds, found := tt.Find("官方"); found && !bounds.Empty() && bounds.W < 36 {
			t.Fatalf("platform filter appears before the dock has room: %+v", bounds)
		}
	}
	tt.Advance(time.Second)

	for _, label := range []string{"返回首页", "收起导播舱"} {
		count := 0
		for _, node := range tt.AccessAll() {
			if node.Role == ui.RoleButton && node.Name == label {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%s appears %d times, want one", label, count)
		}
	}
	const empty = "在下方粘贴直播间链接"
	if tt.HasText(empty) || tt.HasText("粘贴链接或选择主播组") || tt.HasText("本场主播") {
		t.Fatal(tt.Texts())
	}
	dock, ok := tt.Find("导播控制坞")
	field, inputOK := tt.Find("在线主播")
	if !ok || !inputOK || dock.X+dock.W > field.X {
		t.Fatalf("overlap dock=%+v input=%+v", dock, field)
	}
	if err := st.toggleRoom(inputKey(input)); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	click(t, tt, "移除 KPL 官方直播")
	tt.Advance(time.Second)
	if tt.HasText(empty) || tt.HasText("本场主播") || len(st.Workspace.Peek().Casters) != 0 {
		t.Fatal("empty roster should collapse after removing the last source")
	}
	click(t, tt, "收起导播舱")
	if st.Page.Peek() != Stage || st.InspectorOpen.Peek() {
		t.Fatal("closing the dock should keep the stage open")
	}
}

func TestDirectorLinkFieldSubmitsLongInput(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	tt := ui.NewTester(func() { View(st) }, 640, 500)
	tt.Advance(2 * time.Second)
	click(t, tt, welcomeAction)
	tt.Advance(time.Second)
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	click(t, tt, "添加链接")
	tt.Advance(time.Second)
	click(t, tt, "直播间链接")
	tt.Type("https://live.bilibili.com/6?from=" + strings.Repeat("share", 20))
	tt.Key(0, ui.KeyEnter)

	deadline := time.Now().Add(time.Second)
	for st.linkPending && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	casters := st.Workspace.Peek().Casters
	if len(casters) != 1 || casters[0].RoomID != "6" || st.linkInput.Peek() != "" {
		t.Fatalf("link field did not import and clear on Enter: %v, input %q", casters, st.linkInput.Peek())
	}
}

func TestImportSaveFailureAndLegacyIdentity(t *testing.T) {
	ws := config.Default()
	ws.Casters = []config.Caster{{ID: "caster-1", URL: "https://www.douyu.com/99999?from=example", Enabled: true}}
	st := NewState(theme.DefaultSettings(), ws)
	st.Save = func(config.Workspace) error { return errors.New("read only") }
	st.Apply = func(config.Workspace) { t.Fatal("failed or duplicate change reached session") }
	existing := platform.RoomInputs("https://www.douyu.com/topic/KPL?rid=99999")
	if n, err := st.add(existing, nil); n != 0 || err != nil {
		t.Fatalf("legacy duplicate: %d %v", n, err)
	}
	if n, err := st.add(platform.RoomInputs("https://live.bilibili.com/6"), nil); n != 0 || err == nil {
		t.Fatalf("save failure: %d %v", n, err)
	}
	if got := st.Workspace.Peek(); len(got.Casters) != 1 || got.Casters[0].ID != "caster-1" {
		t.Fatalf("failed write changed sources: %+v", got.Casters)
	}
}

func TestAccentScalePropagationAndLabNavigation(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	tt.Advance(time.Second)

	initialAccent := st.Theme.Palette.Peek().Accent.Foreground
	tt.ClickAt(ui.Point{X: 60, Y: 180})
	tt.Advance(time.Second)

	click(t, tt, "青色")
	tt.Advance(400 * time.Millisecond)
	if st.Theme.Settings.Peek().Accent != theme.Life {
		t.Fatalf("accent did not switch to Life: %v", st.Theme.Settings.Peek().Accent)
	}
	if st.Theme.Palette.Peek().Accent.Foreground == initialAccent {
		t.Fatal("accent foreground did not update when switching accent")
	}
	if st.StageTheme.Palette.Peek().Accent.Foreground != st.Theme.Palette.Peek().Accent.Foreground {
		t.Fatal("stage theme accent fell out of sync with primary theme")
	}

	click(t, tt, "舒适")
	tt.Advance(300 * time.Millisecond)
	if st.Theme.Settings.Peek().UIFontSize != 16 {
		t.Fatalf("font scale did not update to 16: %.1f", st.Theme.Settings.Peek().UIFontSize)
	}
	if st.Theme.Controls.Peek().Height <= theme.DefaultControls.Height {
		t.Fatalf("control height did not scale up: %.2f", st.Theme.Controls.Peek().Height)
	}

	tt.Key(0, ui.KeyEscape)
	openSection(tt, About)
	if !tt.HasText("测试版") || !tt.HasText("毫秒级多源同步") || tt.HasText("设计与动效") || tt.HasText("打开实验室") {
		t.Fatalf("about page mismatch: texts=%q", tt.Texts())
	}
	click(t, tt, "版本信息")
	tt.Advance(400 * time.Millisecond)
	if !st.versionOpen.Peek() || !tt.HasText("版本与更新") {
		t.Fatalf("version dialog did not open from About capsule: texts=%q", tt.Texts())
	}
	for range 5 {
		click(t, tt, "当前版本号")
	}
	tt.Advance(time.Second)
	if st.Page.Peek() != Specimen || !tt.HasText("Intercut 设计系统与动效实验室") || !tt.HasText("3D 光学透视卡") {
		t.Fatalf("specimen lab did not open cleanly: page=%v texts=%q", st.Page.Peek(), tt.Texts())
	}
	click(t, tt, "景深失焦浮层")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("s.Blur 景深对焦转场已激活") {
		t.Fatal("blur depth demo did not mount in specimen lab")
	}
	click(t, tt, "增加实验室计数")
	tt.Advance(300 * time.Millisecond)
	if st.SpecimenCount.Peek() != 65 {
		t.Fatalf("stepper did not increment specimen count: %d", st.SpecimenCount.Peek())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if st.Page.Peek() != About {
		t.Fatalf("Escape from Specimen should return to About, got %v", st.Page.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if st.Page.Peek() != Home {
		t.Fatalf("Escape from Settings should return to Home, got %v", st.Page.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
}

func TestPiPSafeCornerAvoidsDock(t *testing.T) {
	ws := config.Default()
	ws.Settings.VisualMode = config.ModePiP
	ws.Casters = []config.Caster{{ID: "bilibili:6", Name: "主解说", Platform: platform.Bilibili, RoomID: "6", URL: "https://live.bilibili.com/6", Enabled: true}}
	st := NewState(theme.DefaultSettings(), ws)
	tt := ui.NewTester(func() { View(st) }, 1280, 800)

	tt.Advance(2 * time.Second)
	click(t, tt, welcomeAction)
	tt.Advance(time.Second)
	st.Status.Set([]live.Status{{ID: "bilibili:6", Bytes: 1024, Tracking: align.StateLocked}})
	st.PlayingSource.Set("bilibili:6")
	st.hasPicture.Set(true)
	st.camera.Set(cameraView{source: "bilibili:6", missing: true})
	tt.Advance(time.Second)

	closedBounds, ok := tt.Find("主播镜头层")
	if !ok || closedBounds.Empty() {
		t.Fatalf("PiP camera layer missing: %+v", closedBounds)
	}
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	openBounds, ok := tt.Find("主播镜头层")
	if !ok || openBounds.Empty() {
		t.Fatalf("PiP camera layer missing after dock open: %+v", openBounds)
	}
	dockLeft := 1280 - dockWidth(st) - theme.Space16
	if openBounds.X+openBounds.W > dockLeft+1 {
		t.Fatalf("PiP overlapped open director dock: pip=%+v dockLeft=%.1f", openBounds, dockLeft)
	}
	if !(openBounds.X < closedBounds.X) {
		t.Fatalf("PiP did not shift left when director dock opened: closed=%.1f open=%.1f", closedBounds.X, openBounds.X)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
}

func TestScenePreviews(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	a := platform.RoomInputs("https://live.bilibili.com/6 https://www.huya.com/660000 https://www.douyu.com/99999")
	if _, err := st.add(a, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.putGroup(config.Group{Name: "KPL", Members: []string{"huya:660000", "bilibili:6"}}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	capture := func(name string) {
		tt.Advance(2 * time.Second)
		img := tt.Image()
		if os.Getenv("INTERCUT_PREVIEW") == "1" {
			f, err := os.Create("../../../build/" + name + ".png")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
	}
	tt.MoveTo(ui.Point{X: 640, Y: 400})
	capture("home")
	tt.MoveTo(ui.Point{X: 95, Y: 320})
	capture("hover")
	openSection(tt, Preferences)
	capture("prefs")
	click(t, tt, "主播组")
	tt.Advance(time.Second)
	click(t, tt, "展开 KPL")
	capture("group")
	tt.Key(0, ui.KeyEscape)
	openSection(tt, About)
	capture("about")
	tt.Key(0, ui.KeyEscape)
	openSection(tt, Settings)
	capture("settings")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	click(t, tt, welcomeAction)
	capture("stage")
	click(t, tt, "展开导播舱")
	capture("dock")
	tt.Resize(640, 500)
	st.ViewportWidth.Set(640)
	st.ViewportHeight.Set(500)
	capture("small")
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestAppearanceDaybreakToggleAndPersist(t *testing.T) {
	var saved config.Workspace
	var failSave bool
	var windowDark []bool
	ws := config.Default()
	st := NewState(theme.DefaultSettings(), ws)
	st.Save = func(next config.Workspace) error {
		if failSave {
			return errors.New("disk full")
		}
		saved = next
		return nil
	}
	st.OnAppearance = func(cfg theme.Settings) {
		windowDark = append(windowDark, cfg.Palette().Dark)
	}
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()

	// Default starts in Starfield (dark).
	if !st.Theme.Palette.Peek().Dark {
		t.Fatal("default appearance should be dark")
	}
	openSection(tt, Settings)
	click(t, tt, "浅色")
	tt.Advance(400 * time.Millisecond)
	if st.Theme.Palette.Peek().Dark || st.Theme.Settings.Peek().Appearance != theme.Daybreak {
		t.Fatalf("did not switch to Daybreak: %+v", st.Theme.Settings.Peek())
	}
	if saved.Interface == nil || saved.Interface.Appearance != int(theme.Daybreak) {
		t.Fatalf("Daybreak appearance not persisted: %+v", saved.Interface)
	}
	if len(windowDark) == 0 || windowDark[len(windowDark)-1] {
		t.Fatalf("window theme callback did not switch to light: %v", windowDark)
	}

	if dir := os.Getenv("INTERCUT_PREVIEW_LIGHT"); dir != "" {
		capture := func(name string) {
			tt.Advance(600 * time.Millisecond)
			img := tt.Image()
			f, err := os.Create(dir + "/" + name + ".png")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
		capture("settings-light")
		tt.Key(0, ui.KeyEscape)
		tt.Advance(400 * time.Millisecond)
		capture("home-light")
		click(t, tt, welcomeAction)
		tt.Advance(600 * time.Millisecond)
		capture("stage-standby-light")
		click(t, tt, "展开导播舱")
		tt.Advance(600 * time.Millisecond)
		capture("stage-dock-light")
		st.setPage(Specimen)
		tt.Advance(600 * time.Millisecond)
		capture("specimen-light")
		st.setPage(Settings)
		tt.Advance(400 * time.Millisecond)
	}

	// Failed persistence rolls back cleanly.
	failSave = true
	click(t, tt, "深色")
	tt.Advance(400 * time.Millisecond)
	if st.Theme.Settings.Peek().Appearance != theme.Daybreak {
		t.Fatalf("failed save did not roll back to Daybreak: %+v", st.Theme.Settings.Peek())
	}
	failSave = false

	// Restoring from persisted workspace starts directly in Daybreak.
	restored := NewState(theme.DefaultSettings(), saved)
	if restored.Theme.Palette.Peek().Dark || restored.Theme.Settings.Peek().Appearance != theme.Daybreak {
		t.Fatalf("restored state did not preserve Daybreak: %+v", restored.Theme.Settings.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}
