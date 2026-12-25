package shell

import (
	"slices"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestLibraryPresetLookupMatchesState(t *testing.T) {
	roster, err := LoadRoster("")
	if err != nil || len(roster) < 2 {
		t.Fatal(err)
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SetRoster(roster)
	if _, err := st.add(platform.RoomInputs("https://www.huya.com/999999 https://live.bilibili.com/6"), nil); err != nil {
		t.Fatal(err)
	}
	rooms := append(slices.Clone(st.systemRooms()), st.Workspace.Peek().Casters...)
	duplicated := append(slices.Clone(roster), roster[0])
	v := &libraryView{st: st, roster: rosterLookup(duplicated)}
	if entry, ok := v.roster[roster[0].key]; !ok || entry.Name != roster[0].Name {
		t.Fatalf("duplicate roster key resolved to %q, want first entry", entry.Name)
	}
	for _, room := range rooms {
		want, got := st.preset(room), v.preset(room)
		if got != want {
			t.Fatalf("preset lookup for %s: got %+v, want %+v", casterKey(room), got, want)
		}
	}
}

func TestLibrarySearchMatchesNameAndRoom(t *testing.T) {
	roster, err := LoadRoster("")
	if err != nil || len(roster) < 2 {
		t.Fatal(err)
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SetRoster(roster)
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	openSection(tt, Preferences)
	if err := tt.Focus("搜索主播或房间号"); err != nil {
		t.Fatal(err)
	}
	tt.Type("赛事 660002")
	tt.Advance(time.Second)
	if _, ok := tt.Find("选择 " + roster[0].Name); !ok {
		t.Fatal("name and room query lost its match", tt.Texts())
	}
	if _, ok := tt.Find("选择 " + roster[1].Name); ok {
		t.Fatal("name and room query kept a non-match")
	}
}

func TestLibraryPersonalRowEdits(t *testing.T) {
	roster, err := LoadRoster("")
	if err != nil || len(roster) == 0 {
		t.Fatal(err)
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SetRoster(roster)
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	openSection(tt, Preferences)
	name := roster[0].Name
	click(t, tt, "收藏 "+name)
	tt.Advance(time.Second)
	if _, ok := tt.Find("调整 " + name); ok {
		t.Fatal("system row exposed the personal editor")
	}
	click(t, tt, "我的主播")
	tt.Advance(time.Second)
	click(t, tt, "调整 "+name)
	tt.Advance(time.Second)
	if err := tt.Focus("主播名称"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("新主播名称")
	click(t, tt, "保存名称")
	tt.Advance(time.Second)
	if st.Workspace.Peek().Library[0].Name != "新主播名称" || !tt.HasText("新主播名称") {
		t.Fatalf("rename not shown: %s", tt.Texts())
	}
	if err := st.editRoom(roster[0].key, func(c *config.Caster) { c.IsOfficial = true }); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasExactText("官方") {
		t.Fatalf("official badge not updated: %s", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}
