package shell

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo/ui"
)

func TestDockPresenceBlocksOfflineAndRefreshesSelection(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	replies := make(chan platform.Presence)
	st.CheckRoom = func(ctx context.Context, _ platform.Source) platform.Presence {
		select {
		case result := <-replies:
			return result
		case <-ctx.Done():
			return platform.Unknown
		}
	}
	room := casterForInput(platform.RoomInputs("https://live.bilibili.com/11159501")[0])
	room.Name = "MzQing"
	ws := st.Workspace.Peek()
	ws.Library = []config.Caster{room}
	if err := st.storeWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	hasExact := func(text string) bool {
		return slices.Contains(tt.Texts(), text)
	}
	wait := func(text string) {
		t.Helper()
		for end := time.Now().Add(time.Second); !hasExact(text) && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
			tt.Frame()
		}
		if !hasExact(text) {
			t.Fatal(text, tt.Texts())
		}
	}
	send := func(status platform.Presence) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
			select {
			case replies <- status:
				return
			default:
				time.Sleep(time.Millisecond)
				tt.Frame()
			}
		}
		t.Fatalf("check did not receive %v", status)
	}
	blocked := func() {
		t.Helper()
		r, ok := tt.Find("本场 MzQing")
		if !ok {
			t.Fatal("本场 MzQing")
		}
		tt.ClickAt(r.Center())
		tt.Advance(time.Second)
		if st.sourceCount() != 0 {
			t.Fatal("blocked source joined", tt.Texts())
		}
	}
	wait("检测中")
	blocked()
	send(platform.Offline)
	wait("未开播")
	blocked()
	standbyPreview(t, tt, "offline")
	click(t, tt, "刷新开播状态")
	send(platform.Unknown)
	wait("状态未知")
	blocked()
	click(t, tt, "刷新开播状态")
	send(platform.Online)
	for end := time.Now().Add(time.Second); (hasExact("检测中") || hasExact("未开播") || hasExact("状态未知")) && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	if hasExact("检测中") || hasExact("未开播") || hasExact("状态未知") {
		t.Fatal("online status not applied", tt.Texts())
	}
	click(t, tt, "本场 MzQing")
	tt.Advance(time.Second)
	if st.sourceCount() != 1 {
		t.Fatal("online not joinable")
	}
	if err := st.removeCaster(st.Workspace.Peek().Casters[0].ID); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	click(t, tt, "刷新开播状态")
	send(platform.Offline)
	wait("未开播")
	blocked()
}

func TestDockGroupOnlyUsesOnlineMembers(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	st.CheckRoom = func(_ context.Context, room platform.Source) platform.Presence {
		if room.Platform == platform.Huya {
			return platform.Online
		}
		return platform.Offline
	}
	_, err := st.importRooms(platform.RoomInputs("https://www.huya.com/660000 https://live.bilibili.com/11159501"), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []config.Group{{ID: "mixed", Name: "KPL", Members: []string{"bilibili:11159501", "huya:660000"}}, {ID: "offline", Name: "B站", Members: []string{"bilibili:11159501"}}} {
		if err := st.putGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	click(t, tt, "主播组")
	for end := time.Now().Add(time.Second); !tt.HasText("1/2 在线") && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	r, ok := tt.Find("B站")
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.ClickAt(r.Center())
	if st.sourceCount() != 0 {
		t.Fatal("offline group replaced roster")
	}
	click(t, tt, "KPL")
	if !slices.Equal(st.sourceOrder(), []string{"huya:660000"}) || len(st.Workspace.Peek().Groups[0].Members) != 2 {
		t.Fatal(st.sourceOrder())
	}
}

func TestOnlineRosterAndQuality(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	roster, err := LoadRoster("")
	if err != nil {
		t.Fatal(err)
	}
	st.SetRoster(roster[:3])
	rooms := st.systemRooms()
	if err := st.saveRooms([]string{casterKey(rooms[0])}, false); err != nil {
		t.Fatal(err)
	}
	if len(dockRooms(st.Workspace.Peek(), rooms)) != 3 {
		t.Fatal("duplicate")
	}
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	click(t, tt, "在线主播")
	tt.Advance(time.Second)
	standbyPreview(t, tt, "online")
	click(t, tt, "本场 "+rooms[1].Name)
	tt.Advance(time.Second)
	if len(favorites(st.Workspace.Peek())) != 1 || st.sourceCount() != 1 {
		t.Fatal("implicit favorite")
	}
	click(t, tt, "清晰度")
	tt.Advance(time.Second)
	globalRect, ok := tt.Find("全局清晰度")
	if !ok {
		t.Fatal("missing global quality selector", tt.Texts())
	}
	// Click "中" (3rd of 4 equal segments in global quality bar)
	tt.ClickAt(ui.Point{X: globalRect.X + globalRect.W*0.625, Y: globalRect.Center().Y})
	tt.Advance(time.Second)
	if st.Workspace.Peek().Settings.Quality != "medium" {
		t.Fatal(st.Workspace.Peek().Settings)
	}
	casterRect, ok := tt.Find("清晰度 " + rooms[1].Name)
	if !ok {
		t.Fatal("missing per-caster quality selector", tt.Texts())
	}
	// Click "低" (2nd of 4 equal segments in per-caster quality bar)
	tt.ClickAt(ui.Point{X: casterRect.X + casterRect.W*0.375, Y: casterRect.Center().Y})
	tt.Advance(time.Second)
	ws := st.Workspace.Peek()
	if ws.Casters[0].Quality != "low" || ws.Library[1].Quality != "" {
		t.Fatal("override scope")
	}
	standbyPreview(t, tt, "quality")
}
