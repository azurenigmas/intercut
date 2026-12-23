package shell

import (
	"context"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/kpl"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

type fakeSchedule struct {
	board   kpl.Board
	fetches int
}

func (f *fakeSchedule) Fetch(_ context.Context, onChange func(ScheduleSnapshot)) {
	f.fetches++
	onChange(ScheduleSnapshot{Board: f.board})
}

func sampleScheduleBoard() kpl.Board {
	tz := time.FixedZone("UTC+8", 8*3600)
	today := time.Date(2026, 7, 10, 0, 0, 0, 0, tz)
	at := func(dayOff, hour int) time.Time {
		return today.AddDate(0, 0, dayOff).Add(time.Duration(hour) * time.Hour)
	}
	league := "2026年KPL夏季赛"
	return kpl.Board{
		FetchedAt:  today.Add(18*time.Hour + 22*time.Minute),
		TodayDate:  today,
		LeagueName: league,
		Today: []kpl.Match{
			{
				ID: "m1", League: league, Stage: "常规赛 · S组", Start: at(0, 14), Status: kpl.MatchFinished, BO: 5,
				TeamA: kpl.Team{Name: "重庆狼队", Abbr: "狼队", Score: 3, Win: true},
				TeamB: kpl.Team{Name: "武汉eStarPro", Abbr: "eStar", Score: 1},
			},
			{
				ID: "m2", League: league, Stage: "常规赛 · S组", Start: at(0, 17), Status: kpl.MatchLive, BO: 5,
				TeamA: kpl.Team{Name: "成都AG超玩会", Abbr: "AG", Score: 2},
				TeamB: kpl.Team{Name: "广州TTG", Abbr: "TTG", Score: 1},
			},
			{
				ID: "m3", League: league, Stage: "常规赛 · A组", Start: at(0, 20), Status: kpl.MatchUpcoming, BO: 5,
				TeamA: kpl.Team{Name: "北京WB", Abbr: "WB"},
				TeamB: kpl.Team{Name: "苏州KSG", Abbr: "KSG"},
			},
		},
		UpcomingDays: []kpl.DaySchedule{
			{
				Date: today.AddDate(0, 0, 1), Offset: 1,
				Matches: []kpl.Match{
					{ID: "u1", Start: at(1, 14), BO: 5, TeamA: kpl.Team{Name: "佛山DRG", Abbr: "DRG"}, TeamB: kpl.Team{Name: "杭州LGD.NBW", Abbr: "LGD"}},
					{ID: "u2", Start: at(1, 17), BO: 5, TeamA: kpl.Team{Name: "南通Hero久竞", Abbr: "Hero"}, TeamB: kpl.Team{Name: "北京JDG", Abbr: "JDG"}},
					{ID: "u3", Start: at(1, 20), BO: 5, TeamA: kpl.Team{Name: "成都AG超玩会", Abbr: "AG"}, TeamB: kpl.Team{Name: "重庆狼队", Abbr: "狼队"}},
				},
			},
			{
				Date: today.AddDate(0, 0, 2), Offset: 2,
				Matches: []kpl.Match{
					{ID: "u4", Start: at(2, 14), BO: 5, TeamA: kpl.Team{Name: "上海EDG.M", Abbr: "EDG.M"}, TeamB: kpl.Team{Name: "深圳DYG", Abbr: "DYG"}},
					{ID: "u5", Start: at(2, 17), BO: 5, TeamA: kpl.Team{Name: "广州TTG", Abbr: "TTG"}, TeamB: kpl.Team{Name: "长沙TES.A", Abbr: "TES.A"}},
					{ID: "u6", Start: at(2, 20), BO: 5, TeamA: kpl.Team{Name: "武汉eStarPro", Abbr: "eStar"}, TeamB: kpl.Team{Name: "北京WB", Abbr: "WB"}},
				},
			},
			{
				Date: today.AddDate(0, 0, 5), Offset: 5,
				Matches: []kpl.Match{
					{ID: "u7", Start: at(5, 17), BO: 7, TeamA: kpl.Team{Name: "苏州KSG", Abbr: "KSG"}, TeamB: kpl.Team{Name: "佛山DRG", Abbr: "DRG"}},
					{ID: "u8", Start: at(5, 20), BO: 7, TeamA: kpl.Team{Name: "重庆狼队", Abbr: "狼队"}, TeamB: kpl.Team{Name: "北京JDG", Abbr: "JDG"}},
				},
			},
		},
	}
}

func TestStandbyAutoRotateStartsWithoutHover(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.Schedule = &fakeSchedule{board: sampleScheduleBoard()}
	st.ViewportWidth.Set(1280)
	st.ViewportHeight.Set(720)

	tt := ui.NewTester(func() { View(st) }, 1280, 720)
	defer tt.Close()

	// Enter Stage with zero pointer interaction — auto-rotation must start immediately.
	st.setPage(Stage)
	tt.Advance(time.Second)
	if !tt.HasText("拖入直播间链接") {
		t.Fatalf("expected Card 0 initially: %q", tt.Texts())
	}

	tt.Advance(standbySlideDwell)
	if !tt.HasText("今日赛程") {
		t.Fatalf("did not auto-rotate from Card 0 to Card 1 without hover: %q", tt.Texts())
	}

	tt.Advance(standbySlideDwell + 500*time.Millisecond)
	if !tt.HasText("近期赛程") {
		t.Fatalf("did not auto-rotate from Card 1 to Card 2: %q", tt.Texts())
	}

	tt.Advance(standbySlideDwell + 500*time.Millisecond)
	if !tt.HasText("拖入直播间链接") {
		t.Fatalf("did not wrap auto-rotate from Card 2 back to Card 0: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}

func TestStandbyScheduleRotationAndInteractions(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	svc := &fakeSchedule{board: sampleScheduleBoard()}
	st.Schedule = svc
	st.ViewportWidth.Set(1280)
	st.ViewportHeight.Set(720)

	tt := ui.NewTester(func() { View(st) }, 1280, 720)
	defer tt.Close()

	st.setPage(Stage)
	tt.Advance(time.Second)
	if svc.fetches == 0 {
		t.Fatal("schedule did not fetch on Stage standby")
	}
	standbyPreview(t, tt, "deck-hub")
	if !tt.HasText("拖入直播间链接") {
		t.Fatalf("initial standby hub card missing: %q", tt.Texts())
	}
	// Prev/next arrow buttons stay hidden until hovering the bottom dot zone.
	if _, ok := tt.Find("上一张卡片"); ok {
		t.Fatal("prev arrow should stay hidden until hovering the bottom dot zone")
	}

	// Hovering the bottom dot zone reveals prev/next arrows and pauses rotation.
	if err := tt.Hover("切换至 今日赛程"); err != nil {
		t.Fatalf("hover dot strip: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	standbyPreview(t, tt, "deck-dots-hover")
	if _, ok := tt.Find("上一张卡片"); !ok {
		t.Fatal("prev arrow did not reveal on hovering the bottom dot zone")
	}
	if _, ok := tt.Find("下一张卡片"); !ok {
		t.Fatal("next arrow did not reveal on hovering the bottom dot zone")
	}
	tt.MoveTo(ui.Point{X: 20, Y: 20})
	tt.Advance(300 * time.Millisecond)

	// Auto-rotate from Card 0 -> Card 1 (Today's 3-match slate: 14:00 / 17:00 / 20:00).
	tt.Advance(standbySlideDwell + 500*time.Millisecond)
	standbyPreview(t, tt, "deck-today")
	for _, want := range []string{"今日赛程", "14:00", "17:00", "20:00", "重庆狼队", "成都AG超玩会", "广州TTG", "北京WB", "苏州KSG", "2 : 1"} {
		if !tt.HasText(want) {
			t.Fatalf("today 3-match schedule missing %q: %q", want, tt.Texts())
		}
	}

	// Hovering over the card pauses auto-rotation indefinitely until mouse leaves.
	if err := tt.Hover("今日赛程"); err != nil {
		t.Fatalf("hover card control: %v", err)
	}
	tt.Advance(standbySlideDwell * 2)
	if !tt.HasText("今日赛程") {
		t.Fatalf("hover over card did not pause rotation: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: 20, Y: 20})

	// Auto-rotate from Card 1 -> Card 2 (Upcoming 3 real matchdays, skipping rest days silently).
	tt.Advance(standbySlideDwell + 500*time.Millisecond)
	standbyPreview(t, tt, "deck-upcoming")
	for _, want := range []string{"近期赛程", "明天", "后天", "周三", "DRG", "LGD", "Hero", "JDG", "EDG.M", "DYG", "KSG"} {
		if !tt.HasText(want) {
			t.Fatalf("upcoming matchdays missing %q: %q", want, tt.Texts())
		}
	}
	if tt.HasText("智能跳过") {
		t.Fatal("unexpected filler copy in upcoming card")
	}

	// Dragging a link immediately swings back to Card 0 (drop/paste hub).
	if !tt.DragData(ui.Point{X: 640, Y: 360}, transfer.TextData("https://live.bilibili.com/6"), transfer.Copy) {
		t.Fatal("drag rejected")
	}
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("松开即可导入直播间") {
		t.Fatalf("drag-over did not snap back to Card 0: %q", tt.Texts())
	}
	tt.DragDataOut()
	tt.Advance(400 * time.Millisecond)

	// Opening the director dock pauses auto-rotation.
	click(t, tt, "展开导播舱")
	tt.Advance(standbySlideDwell + 2*time.Second)
	if !tt.HasText("拖入直播间链接") {
		t.Fatalf("dock open did not pause auto-rotation: %q", tt.Texts())
	}
	click(t, tt, "收起导播舱")
	tt.Advance(400 * time.Millisecond)

	// Compact viewport responsiveness (640x500).
	tt.Resize(640, 500)
	st.ViewportWidth.Set(640)
	st.ViewportHeight.Set(500)
	tt.Advance(400 * time.Millisecond)
	click(t, tt, "切换至 近期赛程")
	tt.Advance(500 * time.Millisecond)
	standbyPreview(t, tt, "deck-compact")
	if !tt.HasText("明天") || !tt.HasText("周三") {
		t.Fatalf("compact upcoming matchdays failed: %q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}

func TestStandbyScheduleOffSeasonFallback(t *testing.T) {
	tz := time.FixedZone("UTC+8", 8*3600)
	today := time.Date(2026, 12, 17, 0, 0, 0, 0, tz)
	last := kpl.Match{
		ID: "f2", League: "2026年KPL年度总决赛", Stage: "总决赛",
		Start:  time.Date(2026, 11, 14, 17, 30, 0, 0, tz),
		Status: kpl.MatchFinished, BO: 7,
		TeamA: kpl.Team{Name: "北京JDG", Abbr: "JDG", Score: 3},
		TeamB: kpl.Team{Name: "北京WB", Abbr: "WB", Score: 4, Win: true},
	}
	board := kpl.Board{
		FetchedAt:     today.Add(10 * time.Hour),
		TodayDate:     today,
		LeagueName:    "2026年KPL年度总决赛",
		RecentMatches: []kpl.Match{last},
		LastMatch:     &last,
		NextSeason:    "2027年KPL春季赛",
		NextStart:     time.Date(2027, 1, 15, 0, 0, 0, 0, tz),
	}

	st := NewState(theme.DefaultSettings(), config.Default())
	st.Schedule = &fakeSchedule{board: board}
	tt := ui.NewTester(func() { View(st) }, 1280, 720)
	defer tt.Close()

	st.setPage(Stage)
	tt.Advance(time.Second)
	click(t, tt, "切换至 今日赛程")
	tt.Advance(500 * time.Millisecond)
	standbyPreview(t, tt, "deck-offseason")
	if !tt.HasText("当前处于休赛期") || !tt.HasText("2026年KPL年度总决赛") {
		t.Fatalf("off-season today spotlight mismatch: %q", tt.Texts())
	}
	click(t, tt, "切换至 近期赛程")
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("近期战果") || !tt.HasText("2027年KPL春季赛") || !tt.HasText("11.14 17:30") || !tt.HasText("UTC+8") {
		t.Fatalf("off-season archive mismatch (expected date and timezone): %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestStandbyMouseSwipe(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.Schedule = &fakeSchedule{board: sampleScheduleBoard()}
	st.ViewportWidth.Set(1280)
	st.ViewportHeight.Set(720)

	tt := ui.NewTester(func() { View(st) }, 1280, 720)
	defer tt.Close()

	st.setPage(Stage)
	tt.Advance(time.Second)
	if !tt.HasText("拖入直播间链接") {
		t.Fatalf("expected the hub card first: %q", tt.Texts())
	}

	// A short pull springs back to the same card.
	tt.Drag(ui.Point{X: 500, Y: 400}, ui.Point{X: 470, Y: 400})
	tt.Advance(time.Second)
	if !tt.HasText("拖入直播间链接") || tt.HasText("重庆狼队") {
		t.Fatalf("short drag changed the card: %q", tt.Texts())
	}

	// Dragging left past the threshold flips to the next card.
	tt.Drag(ui.Point{X: 900, Y: 400}, ui.Point{X: 680, Y: 400})
	tt.Advance(time.Second)
	if tt.HasText("拖入直播间链接") || !tt.HasText("重庆狼队") {
		t.Fatalf("left swipe did not reach the next card: %q", tt.Texts())
	}

	// Dragging right goes back.
	tt.Drag(ui.Point{X: 340, Y: 400}, ui.Point{X: 560, Y: 400})
	tt.Advance(time.Second)
	if !tt.HasText("拖入直播间链接") {
		t.Fatalf("right swipe did not return to the hub card: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}
