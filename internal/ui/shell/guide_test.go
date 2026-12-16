package shell

import (
	"reflect"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestGuideAndSystemLibrary(t *testing.T) {
	t.Chdir("../../..")

	st := NewState(theme.DefaultSettings(), config.Default())
	roster, err := LoadRoster("")
	if err != nil || len(roster) < 50 {
		t.Fatal(err, len(roster))
	}
	platforms := map[platform.Kind]int{}
	for _, p := range roster {
		platforms[p.Platform]++
	}
	if len(platforms) != 4 {
		t.Fatal(platforms)
	}
	st.SetRoster(roster)
	st.StartGuideIfNeeded()
	st.ViewportWidth.Set(640)
	st.ViewportHeight.Set(500)
	tt := ui.NewTester(func() { View(st) }, 640, 500)
	wait := func() { tt.Advance(time.Second) }
	press := func(s string) { click(t, tt, s); wait() }
	wait()
	standbyPreview(t, tt, "guide")
	if st.guide.Peek() != 0 || tt.HasText("试试自动导播") {
		t.Fatal("first run should enter guide directly:", st.guide.Peek(), tt.Texts())
	}
	press("跳过")
	standbyPreview(t, tt, "home-clean")
	st.StartGuideIfNeeded()
	if st.guide.Peek() != -1 {
		t.Fatal("repeated guide")
	}
	st.setPage(Settings)
	wait()
	press("重新开始")
	ws := st.Workspace.Peek()
	st.Apply = func(config.Workspace) { t.Fatal("trial reached playback") }
	st.Save = func(config.Workspace) error { t.Fatal("trial touched workspace"); return nil }
	// Favorite, unfavorite, then favorite both to verify toggle behavior.
	press("收藏 可温破大防")
	press("收藏 可温破大防")
	press("收藏 可温破大防")
	press("收藏 时间只玩辅")
	standbyPreview(t, tt, "trial-fav")
	press("下一步")
	press("选择 可温破大防")
	press("选择 时间只玩辅")
	press("新建组")
	standbyPreview(t, tt, "trial-group")
	press("下一步")
	standbyPreview(t, tt, "trial-sign")
	press("试播主播组")
	standbyPreview(t, tt, "trial-stage")
	if !tt.HasText("可温破大防") {
		t.Fatal(tt.Texts())
	}
	tt.Advance(1700 * time.Millisecond)
	standbyPreview(t, tt, "trial-switch")
	if !tt.HasText("时间只玩辅") {
		t.Fatal(tt.Texts())
	}
	press("下一步")
	press("主播组 2")
	press("静音 时间只玩辅")
	press("低延迟 12 秒")
	standbyPreview(t, tt, "trial-controls")
	press("下一步")
	press("高")
	press("下一步")
	if !tt.HasText("待机中") {
		t.Fatal(tt.Texts())
	}
	press("开始使用")
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
	if !reflect.DeepEqual(ws, st.Workspace.Peek()) || st.DelaySeconds() != 60 || st.Page.Peek() != Home {
		t.Fatal("trial leaked")
	}
	st.Save = nil
	st.Apply = nil
	st.setPage(Preferences)
	wait()
	if tt.HasText("进入观赛舞台") || tt.HasText("KPL 系统库") {
		t.Fatal(tt.Texts())
	}
	standbyPreview(t, tt, "system")
	if len(st.Workspace.Peek().Library) != 0 {
		t.Fatal("system presets leaked into library")
	}
	press("选择 Gemini 葛大爷")
	press("选择 拖米")
	standbyPreview(t, tt, "selection")

	if tt.HasText("组名") {
		t.Fatal("name is required")
	}
	press("新建组")
	standbyPreview(t, tt, "groups")
	press("播放偏好")
	standbyPreview(t, tt, "playback")
	press("主播组")
	if len(st.Workspace.Peek().Library) != 2 || len(st.Workspace.Peek().Casters) != 0 {
		t.Fatal("group changed active show or lost members")
	}

	press("返回首页")
	press(welcomeAction)
	press("展开导播舱")
	press("主播组")
	press("主播组 1")
	if st.Page.Peek() != Stage || st.sourceCount() != 2 {
		t.Fatal("stage not started")
	}
	standbyPreview(t, tt, "systemdock")
	press("主播组")
	standbyPreview(t, tt, "groupdock")
	st.setPage(Home)
	wait()
	st.setPage(Stage)
	wait()
	if err := st.forgetRoom("douyu:36252"); err != nil || len(st.systemRooms()) != len(roster) {
		t.Fatal("preset deleted")
	}
	if err := st.removeCaster(st.sourceOrder()[0]); err != nil {
		t.Fatal(err)
	}
	wait()
	standbyPreview(t, tt, "entry")
	if tt.HasText("从系统库选择") || tt.HasText("从 KPL 系统库选择") {
		t.Fatal(tt.Texts())
	}
	press("展开导播舱")
	press("添加链接")
	press("直播间链接")
	tt.Type("https://www.huya.com/660002")
	press("主播组")
	press("添加链接")
	if st.linkInput.Peek() != "https://www.huya.com/660002" || tt.HasText("系统库") {
		t.Fatal(tt.Texts())
	}
	st.setPage(Home)
	wait()
	st.setPage(About)
	wait()
	standbyPreview(t, tt, "about")
}

func TestPasteHintDoesNotBlock(t *testing.T) {
	st, tt := standbyTester(640, 500, false)
	tt.SetClipboard("")
	click(t, tt, "粘贴剪贴板链接")
	tt.Advance(100 * time.Millisecond)
	standbyPreview(t, tt, "pastehint")
	if b, ok := tt.Find("关闭粘贴提示"); !ok || b.Y > 110 {
		t.Fatal(b, tt.Texts())
	}
	tt.Advance(time.Second)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Advance(time.Second)
	if !tt.HasText(unsupportedInput) {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "展开导播舱")
	tt.Advance(2 * time.Second)
	if !st.InspectorOpen.Peek() || st.pasteHint.Peek() != "" {
		t.Fatal("blocked action or lingering message")
	}
}

func TestGeneratedGroupNames(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	_, _ = st.add(platform.RoomInputs("https://www.huya.com/660002"), nil)
	g := config.Group{Members: []string{"huya:660002"}}
	for i := range 2 {
		if err := st.putGroup(g); err != nil {
			t.Fatal(i, err)
		}
	}
	groups := st.Workspace.Peek().Groups
	if groups[0].Name != "主播组 1" || groups[1].Name != "主播组 2" {
		t.Fatal(groups)
	}
	first := groups[0]
	first.Name = "周末"
	if err := st.putGroup(first); err != nil {
		t.Fatal(err)
	}
	if err := st.putGroup(g); err != nil {
		t.Fatal(err)
	}
	if got := st.Workspace.Peek().Groups; got[0].Name != "周末" || got[2].Name != "主播组 1" {
		t.Fatal(got)
	}
}

func TestPasteNoticeStable(t *testing.T) {
	st, tt := standbyTester(640, 500, false)
	tt.SetClipboard("invalid")
	paste := func() {
		tt.Key(ui.Cmd, ui.KeyV)
		for until := time.Now().Add(time.Second); st.linkPending && time.Now().Before(until); {
			tt.Frame()
			time.Sleep(time.Millisecond)
		}
		tt.Advance(300 * time.Millisecond)
	}
	paste()
	r, ok := tt.Find("关闭粘贴提示")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyV)
	for range 18 {
		tt.Advance(16 * time.Millisecond)
		b, ok := tt.Find("关闭粘贴提示")
		if !ok || b != r || !tt.HasText(unsupportedInput) {
			t.Fatal("paste notice blinked", b, r, tt.Texts())
		}
		time.Sleep(time.Millisecond)
	}
	click(t, tt, "关闭粘贴提示")
	tt.Advance(time.Second)
	if tt.HasText(unsupportedInput) {
		t.Fatal("notice did not close")
	}
	paste()
	tt.Key(0, ui.KeyEscape)
	if st.Page.Peek() != Stage || st.pasteHint.Peek() != "" {
		t.Fatal("escape navigated away")
	}
}

func TestGuidedLayoutAndScale(t *testing.T) {
	roster, err := LoadRoster("")
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range [][2]int{{640, 500}, {1280, 720}, {1920, 1080}} {
		w, h := size[0], size[1]
		for _, font := range fontSizeTiers {
			st := NewState(theme.DefaultSettings(), config.Default())
			st.SetRoster(roster)
			st.Theme.SetUIFontSize(font)
			st.ViewportWidth.Set(w)
			st.ViewportHeight.Set(h)
			st.StartGuideIfNeeded()
			tt := ui.NewTesterWith(func() { View(st) }, float32(w), float32(h), ui.TesterOptions{ReduceMotion: true})
			tt.Advance(time.Second)
			inside := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok || r.Empty() || r.X < 0 || r.Y < 0 || r.X+r.W > float32(w)+1 || r.Y+r.H > float32(h)+1 {
					t.Fatalf("%dx%d font %.0f %s = %+v", w, h, font, label, r)
				}
				return r
			}
			press := func(label string) { t.Helper(); inside(label); click(t, tt, label); tt.Advance(time.Second) }
			press("收藏 时间只玩辅")
			press("收藏 可温破大防")
			press("下一步")
			press("选择 时间只玩辅")
			press("选择 可温破大防")
			press("新建组")
			press("下一步")
			press("试播主播组")
			press("下一步")
			r := inside("优先整句 60 秒")
			if b := inside("下一步"); b.Y < r.Y+r.H {
				t.Fatal("overlapping guide controls", r, b)
			}
			press("下一步")
			inside("低")
			press("下一步")
			inside("待机中")
			press("开始使用")
			st.setPage(Preferences)
			tt.Advance(time.Second)
			inside("选择 Gemini 葛大爷")
			press("播放偏好")
			inside("跟随解说")
			press("主播组")
			if _, ok := tt.Find("选中本场"); ok {
				t.Fatal("stage action in preferences")
			}
			press("我的主播")
			inside("直播间链接")
			st.setPage(About)
			tt.Advance(time.Second)
			inside("版本信息")
			st.setPage(Stage)
			tt.Advance(time.Second)
			press("展开导播舱")
			inside("在线主播")
			press("在线主播")
			inside("我的主播")
			press("主播组")
			press("我的主播")
			press("添加链接")
			inside("直播间链接")
			if u := tt.Untracked(); len(u) > 0 {
				t.Fatal(u)
			}
		}
	}
}
