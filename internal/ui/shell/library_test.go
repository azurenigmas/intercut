package shell

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestLibraryLifecycle(t *testing.T) {
	ws := config.Default()
	ws.Casters = []config.Caster{{ID: "old", URL: "https://live.bilibili.com/6", Name: "解说", Enabled: true, Preference: config.More}}
	st := NewState(theme.DefaultSettings(), ws)
	path := filepath.Join(t.TempDir(), "workspace.json")
	st.Save = func(w config.Workspace) error { return config.Save(path, w) }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const a, b = "bilibili:6", "huya:660000"
	must(st.removeCaster("old"))
	_, err := st.add(platform.RoomInputs("https://www.huya.com/660000"), nil)
	must(err)
	calls := 0
	st.Apply = func(config.Workspace) { calls++ }
	must(st.putGroup(config.Group{Name: "一组", ID: "g", Members: []string{b, a, b}}))
	must(st.putGroup(config.Group{Name: "二组", ID: "h", Members: []string{a}}))
	if calls != 0 {
		t.Fatal("editing a group restarted the programme")
	}
	must(st.useGroup("g"))
	if !slices.Equal(st.sourceOrder(), []string{b, "old"}) || calls != 1 {
		t.Fatal(st.sourceOrder(), calls)
	}
	must(st.useGroup("h"))
	restored, err := config.Load(path)
	must(err)
	if len(restored.Casters) != 1 || restored.Casters[0].Preference != config.Normal || len(restored.Library) != 2 || len(restored.Groups) != 2 {
		t.Fatalf("persistence: %+v", restored)
	}
	st.Save = func(config.Workspace) error { return errors.New("disk full") }
	if st.forgetRoom(a) == nil || len(groupByID(st.Workspace.Peek(), "g").Members) != 2 {
		t.Fatal("failed save changed members")
	}
	st.Save = nil
	must(st.forgetRoom(a))
	if len(st.Workspace.Peek().Library) != 1 || len(groupByID(st.Workspace.Peek(), "h").Members) != 0 || len(st.sourceOrder()) != 0 {
		t.Fatal("dangling members")
	}
	if st.useGroup("h") == nil {
		t.Fatal("empty group should not replace a show")
	}
	must(st.deleteGroup("h"))
	if len(st.Workspace.Peek().Groups) != 1 {
		t.Fatal("delete")
	}
}

func TestPresenceScope(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.add(platform.RoomInputs("https://live.bilibili.com/6"), nil)
	started := make(chan context.Context, 4)
	st.CheckRoom = func(ctx context.Context, r platform.Source) platform.Presence { started <- ctx; return platform.Online }
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	openSection(tt, Preferences)
	wait := func() context.Context {
		t.Helper()
		select {
		case c := <-started:
			return c
		case <-time.After(2 * time.Second):
			t.Fatal("no lookup")
			return nil
		}
	}
	first := wait()
	for i := 0; i < 25 && !tt.HasText("直播中"); i++ {
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	if !tt.HasText("直播中") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "刷新开播状态")
	second := wait()
	if first.Err() == nil {
		t.Fatal("previous query still running")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if second.Err() == nil {
		t.Fatal("lookup continued outside preferences")
	}
}

func TestGroupSelectionAndReplacement(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	_, err := st.add(platform.RoomInputs("https://live.bilibili.com/6 https://www.huya.com/660000"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	openSection(tt, Preferences)
	click(t, tt, "选择 B站 6")

	tt.Advance(time.Second)
	click(t, tt, "新建组")
	tt.Advance(150 * time.Millisecond)
	tt.Image()
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Groups) != 1 || len(st.Workspace.Peek().Groups[0].Members) != 1 {
		t.Fatal(st.Workspace.Peek().Groups)
	}
	if st.sourceCount() != 2 {
		t.Fatal("group changed programme")
	}
	st.setPage(Stage)
	st.InspectorOpen.Set(true)
	tt.Advance(time.Second)
	click(t, tt, "主播组")
	tt.Advance(time.Second)
	click(t, tt, "主播组 1")
	st.setPage(Preferences)
	tt.Advance(time.Second)
	if !slices.Equal(st.sourceOrder(), []string{"bilibili:6"}) {
		t.Fatal(st.sourceOrder())
	}
	click(t, tt, "我的主播")
	tt.Advance(time.Second)
	click(t, tt, "选择 虎牙 660000")
	click(t, tt, "主播组")
	tt.Advance(time.Second)
	click(t, tt, "加入所选")
	tt.Advance(time.Second)
	click(t, tt, "展开 主播组 1")
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Groups[0].Members) != 2 {
		t.Fatal("join")
	}
	click(t, tt, "移出组 huya:660000")
	if len(st.Workspace.Peek().Groups[0].Members) != 1 {
		t.Fatal("remove")
	}
}

func TestScaleAndAccentMatrix(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.ViewportWidth.Set(640)
	tt := ui.NewTesterWith(func() { View(st) }, 640, 500, ui.TesterOptions{ReduceMotion: true})
	st.setPage(Stage)
	for _, size := range fontSizeTiers {
		st.Theme.SetUIFontSize(size)
		for _, acc := range theme.AllAccents {
			st.Theme.SetAccent(acc)
			st.InspectorOpen.Set(true)
			tt.Frame()
			panel, ok := tt.Find("在线主播")
			bar, visible := tt.Find("导播控制坞")
			if !ok || !visible || bar.X < 0 || bar.X+bar.W > panel.X || panel.X+panel.W > 640 {
				t.Fatalf("scale %v accent %v bar %+v panel %+v", size, acc, bar, panel)
			}
			if st.StageTheme.Palette.Peek().Accent.Foreground != st.Theme.Palette.Peek().Accent.Foreground {
				t.Fatal("accent")
			}
			st.InspectorOpen.Set(false)
			tt.Frame()
		}
	}
}

func TestSystemLibraryFavoriteToggle(t *testing.T) {
	roster, err := LoadRoster("")
	if err != nil || len(roster) == 0 {
		t.Fatal(err)
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SetRoster(roster)
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	openSection(tt, Preferences)
	// First favorite from system library.
	target := "收藏 " + roster[0].Name
	click(t, tt, target)
	tt.Advance(350 * time.Millisecond)
	standbyPreview(t, tt, "system-fav")
	if len(st.Workspace.Peek().Library) != 1 {
		t.Fatalf("expected 1 saved caster, got %d", len(st.Workspace.Peek().Library))
	}
	// Check the brand area throughout the heart transition.
	box, ok := tt.Find("选择 " + roster[0].Name)
	if !ok {
		t.Fatal("missing row")
	}
	redPixels := func() int {
		img := tt.Image()
		count := 0
		for y := int(box.Y); y < int(box.Y+box.H); y++ {
			for x := int(box.X + box.W); x < int(box.X+box.W)+46; x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if r > 40000 && r > 2*g && r > 2*b {
					count++
				}
			}
		}
		return count
	}
	before := redPixels()
	click(t, tt, target)
	for range 10 {
		tt.Advance(16 * time.Millisecond)
		if n := redPixels(); n > before+4 {
			t.Fatalf("platform mark gained red pixels %d -> %d", before, n)
		}
	}
	tt.Advance(350 * time.Millisecond)
	if len(favorites(st.Workspace.Peek())) != 0 {
		t.Fatalf("expected unfavorite to remove caster, got %d", len(st.Workspace.Peek().Library))
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestFavoritesRosterAndGroupsIndependent(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	path := filepath.Join(t.TempDir(), "workspace.json")
	st.Save = func(w config.Workspace) error { return config.Save(path, w) }
	inputs := platform.RoomInputs("https://www.huya.com/660000 https://live.bilibili.com/6")
	if n, err := st.importRooms(inputs, true); err != nil || n != 2 || st.sourceCount() != 0 {
		t.Fatal(n, err)
	}
	if err := st.putGroup(config.Group{ID: "team", Name: "KPL", Members: []string{"huya:660000", "bilibili:6"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.useGroup("team"); err != nil {
		t.Fatal(err)
	}
	st.Apply = func(config.Workspace) { t.Fatal("favorites touched playback") }
	if err := st.unfavoriteRoom("huya:660000"); err != nil {
		t.Fatal(err)
	}
	ws, err := config.Load(path)
	if err != nil || len(favorites(ws)) != 1 || len(ws.Casters) != 2 || len(ws.Groups[0].Members) != 2 {
		t.Fatal(ws, err)
	}
	if n, err := st.importRooms(inputs, true); err != nil || n != 1 || len(favorites(st.Workspace.Peek())) != 2 {
		t.Fatal(n, err)
	}
}

func TestRenameDeleteUndo(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	_, _ = st.add(platform.RoomInputs("https://www.huya.com/660000"), nil)
	tt := ui.NewTester(func() { View(st) }, 640, 500)
	st.setPage(Preferences)
	tt.Advance(time.Second)
	press := func(label string) { t.Helper(); click(t, tt, label); tt.Advance(time.Second) }
	press("选择 虎牙 660000")
	press("新建组")
	id := st.Workspace.Peek().Groups[0].ID
	press("重命名 主播组 1")
	tt.Type("A")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if st.Page.Peek() != Preferences || st.Workspace.Peek().Groups[0].Name != "主播组 1" {
		t.Fatal("rename cancel", tt.Texts())
	}
	press("重命名 主播组 1")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("KPL")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if st.Workspace.Peek().Groups[0].Name != "KPL" {
		t.Fatal(tt.Texts())
	}
	press("删除组 KPL")
	if len(st.Workspace.Peek().Groups) != 0 || st.sourceCount() != 1 {
		t.Fatal("delete")
	}
	standbyPreview(t, tt, "undo")
	press("撤销")
	if g := groupByID(st.Workspace.Peek(), id); g.Name != "KPL" || len(g.Members) != 1 {
		t.Fatal(g)
	}
}

func TestDockBatchAndRealtime(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	st.setPage(Preferences)
	tt.Advance(time.Second)
	st.ClipboardText("https://www.huya.com/660000")
	tt.Advance(time.Second)
	click(t, tt, "一键导入")
	tt.Advance(time.Second)
	if st.sourceCount() != 0 || len(favorites(st.Workspace.Peek())) != 1 {
		t.Fatal("clipboard joined show")
	}
	_, _ = st.importRooms(platform.RoomInputs("https://live.bilibili.com/6"), true)
	st.setPage(Stage)
	st.InspectorOpen.Set(true)
	tt.Advance(time.Second)
	click(t, tt, "本场 虎牙 660000")
	click(t, tt, "本场 B站 6")
	tt.Advance(time.Second)
	if st.sourceCount() != 2 {
		t.Fatal(st.sourceOrder())
	}
	click(t, tt, "播放延迟")
	tt.Advance(time.Second)
	if !st.DelayOpen.Peek() {
		t.Fatal("multisource delay missing")
	}
	if err := st.removeCaster("huya:660000"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("实时") || st.DelayOpen.Peek() {
		t.Fatal(tt.Texts())
	}
	refresh := 0
	st.Refresh = func() { refresh++ }
	click(t, tt, "刷新直播")
	if refresh != 1 {
		t.Fatal("missing refresh")
	}
	standbyPreview(t, tt, "direct")
}

// Benchmark input dispatch, reactive updates and layout without a GPU or
// network requests. Keep timing out of correctness assertions on shared hosts.
func BenchmarkLibraryScroll(b *testing.B) {
	roster, err := LoadRoster("")
	if err != nil {
		b.Fatal(err)
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SetRoster(roster)
	tt := ui.NewTester(func() { View(st) }, 1280, 800)
	st.setPage(Preferences)
	tt.Advance(time.Second)
	at := ui.Point{X: 640, Y: 500}
	before := tt.Stats()
	b.ResetTimer()
	for i := range b.N {
		delta := float32(-32)
		if i/36%2 == 1 {
			delta = -delta
		}
		tt.Scroll(at, 0, delta)
	}
	b.StopTimer()
	b.ReportMetric(float64(tt.Stats().Made-before.Made)/float64(b.N), "nodes/op")
}

func TestPreferenceControls(t *testing.T) {
	ws := config.Default()
	keys := []string{"huya:1", "huya:2", "huya:3"}
	for i, name := range []string{"可温破大防", "时间只玩辅", "超长主播昵称与直播间名称测试"} {
		ws.Casters = append(ws.Casters, config.Caster{ID: keys[i], Name: name, URL: "https://www.huya.com/" + keys[i][5:], Enabled: true})
	}
	ws.Groups = []config.Group{{ID: "a", Name: "常看组合", Members: keys}, {ID: "b", Name: "另一组", Members: keys}}
	st := NewState(theme.DefaultSettings(), ws)
	st.ViewportWidth.Set(960)
	st.ViewportHeight.Set(660)
	tt := ui.NewTesterWith(func() { View(st) }, 960, 660, ui.TesterOptions{ReduceMotion: true})
	st.setPage(Preferences)
	tt.Advance(time.Second)
	press := func(label string) { t.Helper(); click(t, tt, label); tt.Advance(time.Second) }
	press("主播组")
	press("展开 常看组合")
	press("高")
	standbyPreview(t, tt, "preference-group")
	if st.Workspace.Peek().Groups[0].Preferences[keys[0]] != config.More || st.Workspace.Peek().Casters[0].Preference != config.Normal {
		t.Fatal("group edit leaked or was not saved")
	}
	if err := st.useGroup("a"); err != nil {
		t.Fatal(err)
	}
	st.setPage(Stage)
	st.InspectorOpen.Set(true)
	tt.Advance(time.Second)
	press("出场偏好")
	press("低")
	standbyPreview(t, tt, "preference-dock")
	if st.Workspace.Peek().Casters[0].Preference != config.Less || st.Workspace.Peek().Groups[0].Preferences[keys[0]] != config.More || st.Workspace.Peek().Library[0].Preference != config.Normal {
		t.Fatal("temporary edit leaked or was not saved")
	}
	for _, id := range []string{"b", "a"} {
		if err := st.useGroup(id); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		if st.Workspace.Peek().Casters[0].Preference != groupByID(st.Workspace.Peek(), id).Preferences[keys[0]] {
			t.Fatal("group not restored")
		}
	}
	tt.Hover("导播控制坞")
	st.Theme.SetUIFontSize(theme.MaxUIFontSize)
	st.StageTheme.SetUIFontSize(theme.MaxUIFontSize)
	tt.Advance(time.Second)
	standbyPreview(t, tt, "preference-large")
	st.UpdateMonitor([]live.Status{{ID: keys[1], Lost: true}, {ID: keys[2], Content: content.NonMatch}}, live.ProgramMonitor{})
	tt.Advance(time.Second)
	if _, ok := tt.Find("出场偏好"); ok {
		t.Fatal("lost and non-match rooms counted")
	}
	st.UpdateMonitor(nil, live.ProgramMonitor{})
	tt.Advance(time.Second)
	press("出场偏好")
	if err := st.changeCaster(keys[1], func(c *config.Caster) { c.IsOfficial = true }); err != nil {
		t.Fatal(err)
	}
	if err := st.changeCaster(keys[2], func(c *config.Caster) { c.Muted = true }); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if _, ok := tt.Find("出场偏好"); ok || tt.HasExactText("高") {
		t.Fatal("single eligible caster still shows adjustments")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestNonMatchDock(t *testing.T) {
	st, tt := standbyTester(1080, 720, true)
	roster, err := LoadRoster("")
	if err != nil {
		t.Fatal(err)
	}
	st.SetRoster(roster)
	const a, b, c = "huya:660002", "douyu:1863767", "douyu:36252"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.saveRooms([]string{a, b}, true))
	must(st.saveRooms([]string{c}, false))
	must(st.putGroup(config.Group{ID: "other", Name: "另一组", Members: []string{c}}))
	st.InspectorOpen.Set(true)
	wait := func() { tt.Advance(time.Second) }
	wait()
	click(t, tt, "添加链接")
	wait()
	st.PlayingSource.Set(a)
	st.hasPicture.Set(true)
	st.DelayOpen.Set(true)
	st.ClipboardText("https://www.huya.com/100001")
	wait()
	locked := []live.Status{{ID: a, Content: content.NonMatch, Bytes: 100}}
	st.UpdateMonitor(locked, live.ProgramMonitor{Direct: true})
	wait()
	if !tt.HasText("非比赛") || !tt.HasText("实时") || !tt.HasText("待机中") || tt.HasText("连接中") || tt.HasText("· 2 路") || tt.HasText("直播间链接") || st.DelayOpen.Peek() || st.offer.Peek().key != "" || ui.Untrack(st.sourceCount) != 1 {
		t.Fatal(tt.Texts())
	}
	standbyPreview(t, tt, "non-match")
	for _, label := range []string{"添加链接", "本场 Gemini 葛大爷", "播放延迟"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatal(label, tt.Texts())
		}
		tt.ClickAt(r.Center())
		wait()
	}
	if tt.HasText("直播间链接") || st.DelayOpen.Peek() {
		t.Fatal("disabled controls still open")
	}
	must(st.saveRooms([]string{c}, true))
	inputs := platform.RoomInputs("https://www.huya.com/100001")
	if n, err := st.importRooms(inputs, false); err != nil || n != 0 || len(st.sourceOrder()) != 2 {
		t.Fatal("imported during non-match", n, err)
	}
	st.ClipboardText("https://www.huya.com/100002")
	wait()
	if st.offer.Peek().key != "" {
		t.Fatal("unexpected clipboard offer")
	}
	if n, err := st.importRooms(inputs, true); err != nil || n != 1 {
		t.Fatal("favorite blocked", n, err)
	}
	st.UpdateMonitor([]live.Status{{ID: a, Content: content.Match, Bytes: 100}, {ID: b, Content: content.NonMatch, Bytes: 100}}, live.ProgramMonitor{AppliedDelay: 30})
	wait()
	if ui.Untrack(st.sourceCount) != 2 || tt.HasText("待机中") {
		t.Fatal("background non-match locked roster")
	}
	click(t, tt, "本场 Gemini 葛大爷")
	wait()
	if len(st.sourceOrder()) != 3 {
		t.Fatal("join did not recover")
	}
	must(st.removeCaster(c))
	st.UpdateMonitor(locked, live.ProgramMonitor{Direct: true})
	wait()
	click(t, tt, "主播组")
	wait()
	click(t, tt, "另一组")
	wait()
	if !slices.Equal(st.sourceOrder(), []string{c}) || ui.Untrack(st.nonMatchOnly) {
		t.Fatal("group replacement blocked", st.sourceOrder())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestAvatarGlyph(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	for _, tc := range []struct {
		name     string
		official bool
		want     string
	}{
		{"王者荣耀官方比赛", false, "官"},
		{"王者荣耀官方赛事", true, "官"},
		{"王者荣耀赛事", true, "官"},
		{"哔哩哔哩王者荣耀赛事", true, "官"},
		{"王者荣耀非官方比赛", false, "王"},
		{"王者荣耀赛事", false, "王"},
		{"解说瓶子", false, "瓶"},
		{"解说", false, "解"},
		{"  ·fly", false, "F"},
		{"DYG精彩赛事回顾", false, "D"},
		{"  ", false, "?"},
	} {
		e := st.preset(config.Caster{Name: tc.name, IsOfficial: tc.official})
		if got := avatarGlyph(e.Name, e.Official); got != tc.want || e.Official != tc.official {
			t.Errorf("%s: got %s (official=%t), want %s", tc.name, got, e.Official, tc.want)
		}
	}
}
