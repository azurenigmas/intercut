package kpl

import (
	"testing"
	"time"
)

func TestFetchBoardTodayAndNext3Days(t *testing.T) {
	now, _ := timestamp("2026-07-10 18:30:00")
	data := map[string]string{
		"leagues/open": `{"code":200,"results":[
			{"league_id":"20260003","league_name":"2026年KPL夏季赛","start_time":"2026-06-17 00:00:00","end_time":"2026-09-13 23:59:59"},
			{"league_id":"test1","league_name":"测试赛","start_time":"2026-07-01 00:00:00","end_time":"2026-07-20 00:00:00"}
		]}`,
		"matches/open?league_id=20260003": `{"code":200,"results":[
			{"match_id":"m2","league_id":"20260003","status":0,"bo":5,"start_time":"2026-07-10 20:00:00","match_stage_desc":"常规赛","camp1":{"team_name":"重庆狼队","team_abbreviation":"狼队"},"camp2":{"team_name":"武汉eStarPro","team_abbreviation":"eStar"}},
			{"match_id":"m1","league_id":"20260003","status":1,"bo":5,"start_time":"2026-07-10 17:00:00","match_stage_desc":"常规赛","camp1":{"team_name":"成都AG超玩会","team_abbreviation":"AG","team_icon":"https://smhtv-pic.tga.qq.com/ag.png","score":2},"camp2":{"team_name":"广州TTG","team_abbreviation":"TTG","team_icon":"http://example.com/ttg.png","score":1}},
			{"match_id":"m3","league_id":"20260003","status":0,"bo":5,"start_time":"2026-07-11 17:00:00","match_stage_desc":"常规赛","camp1":{"team_name":"北京WB","team_abbreviation":"WB"},"camp2":{"team_name":"北京JDG","team_abbreviation":"JDG"}},
			{"match_id":"m4","league_id":"20260003","status":0,"bo":7,"start_time":"2026-07-13 19:00:00","match_stage_desc":"季后赛","camp1":{"team_name":"苏州KSG","team_abbreviation":"KSG"},"camp2":{"team_name":"佛山DRG","team_abbreviation":"DRG"}},
			{"match_id":"m5","league_id":"20260003","status":0,"bo":5,"start_time":"2026-07-14 19:00:00","match_stage_desc":"常规赛","camp1":{"team_name":"上海EDG.M","team_abbreviation":"EDGM"},"camp2":{"team_name":"南京Hero久竞","team_abbreviation":"Hero"}}
		]}`,
	}

	board, err := FetchBoard(t.Context(), api(t, data), now)
	if err != nil {
		t.Fatalf("FetchBoard failed: %v", err)
	}
	if board.LeagueName != "2026年KPL夏季赛" {
		t.Fatalf("unexpected league name: %q", board.LeagueName)
	}
	if len(board.Today) != 2 {
		t.Fatalf("expected 2 today matches, got %d", len(board.Today))
	}
	if board.Today[0].ID != "m1" || board.Today[0].Status != MatchLive || board.Today[0].TeamA.Score != 2 {
		t.Fatalf("today matches not sorted or parsed: %+v", board.Today[0])
	}
	if board.Today[0].TeamA.Icon != "https://smhtv-pic.tga.qq.com/ag.png" || board.Today[0].TeamB.Icon != "" {
		t.Fatalf("team icons not parsed or insecure icon kept: %+v", board.Today[0])
	}
	if board.Today[1].ID != "m2" {
		t.Fatalf("second today match mismatch: %+v", board.Today[1])
	}
	if len(board.Next3Days[0].Matches) != 1 || board.Next3Days[0].Matches[0].ID != "m3" {
		t.Fatalf("day+1 mismatch: %+v", board.Next3Days[0])
	}
	if len(board.Next3Days[1].Matches) != 0 {
		t.Fatalf("day+2 should be empty: %+v", board.Next3Days[1])
	}
	if len(board.Next3Days[2].Matches) != 1 || board.Next3Days[2].Matches[0].ID != "m4" {
		t.Fatalf("day+3 mismatch: %+v", board.Next3Days[2])
	}
	// UpcomingDays skips empty day+2 and pulls in day+4 (m5) as the 3rd real matchday.
	if len(board.UpcomingDays) != 3 {
		t.Fatalf("expected 3 upcoming matchdays, got %d: %+v", len(board.UpcomingDays), board.UpcomingDays)
	}
	if board.UpcomingDays[0].Offset != 1 || board.UpcomingDays[1].Offset != 3 || board.UpcomingDays[2].Offset != 4 {
		t.Fatalf("unexpected upcoming day offsets: %+v", board.UpcomingDays)
	}
	if board.UpcomingDays[2].Matches[0].ID != "m5" {
		t.Fatalf("expected day+4 match m5 in 3rd matchday: %+v", board.UpcomingDays[2])
	}
	if board.UpcomingCount() != 3 {
		t.Fatalf("expected 3 upcoming matches across 3 real matchdays, got %d", board.UpcomingCount())
	}
	if !board.HasSkippedRestDays() {
		t.Fatal("expected HasSkippedRestDays to report true when day+2 was skipped")
	}
	next, ok := board.NextUpcoming()
	if !ok || next.ID != "m3" {
		t.Fatalf("expected next upcoming m3, got %+v (%v)", next, ok)
	}
}

func TestFetchBoardMidSeasonBreakPullsNextSeasonFixtures(t *testing.T) {
	now, _ := timestamp("2026-12-17 10:00:00")
	data := map[string]string{
		"leagues/open": `{"code":200,"results":[
			{"league_id":"20260004","league_name":"2026年KPL年度总决赛","start_time":"2026-10-02 00:00:00","end_time":"2026-11-15 00:00:05"},
			{"league_id":"20270001","league_name":"2027年KPL春季赛","start_time":"2027-01-15 00:00:00","end_time":"2027-04-20 00:00:00"}
		]}`,
		"matches/open?league_id=20270001": `{"code":200,"results":[
			{"match_id":"s1","league_id":"20270001","status":0,"bo":5,"start_time":"2027-01-15 17:00:00","match_stage_desc":"揭幕战","camp1":{"team_name":"成都AG超玩会","team_abbreviation":"AG"},"camp2":{"team_name":"重庆狼队","team_abbreviation":"狼队"}},
			{"match_id":"s2","league_id":"20270001","status":0,"bo":5,"start_time":"2027-01-15 20:00:00","match_stage_desc":"常规赛","camp1":{"team_name":"北京WB","team_abbreviation":"WB"},"camp2":{"team_name":"广州TTG","team_abbreviation":"TTG"}}
		]}`,
	}

	board, err := FetchBoard(t.Context(), api(t, data), now)
	if err != nil {
		t.Fatalf("FetchBoard failed: %v", err)
	}
	if len(board.UpcomingDays) != 1 || board.UpcomingDays[0].Offset != 29 || len(board.UpcomingDays[0].Matches) != 2 {
		t.Fatalf("expected next season opening matchday at +29d with 2 matches, got %+v", board.UpcomingDays)
	}
	if board.LeagueName != "2027年KPL春季赛" {
		t.Fatalf("expected league name promoted to upcoming season, got %q", board.LeagueName)
	}
}

func TestFetchBoardOffSeasonFallback(t *testing.T) {
	now, _ := timestamp("2026-12-17 10:00:00")
	data := map[string]string{
		"leagues/open": `{"code":200,"results":[
			{"league_id":"20260004","league_name":"2026年KPL年度总决赛","start_time":"2026-10-02 00:00:00","end_time":"2026-11-15 00:00:05"},
			{"league_id":"20270001","league_name":"2027年KPL春季赛","start_time":"2027-01-15 00:00:00","end_time":"2027-04-20 00:00:00"}
		]}`,
		"matches/open?league_id=20260004": `{"code":200,"results":[
			{"match_id":"f1","league_id":"20260004","status":2,"bo":7,"start_time":"2026-11-07 18:00:00","end_time":"2026-11-07 20:10:00","match_stage_desc":"淘汰赛","camp1":{"team_name":"广州TTG","team_abbreviation":"TTG","score":4,"is_win":true},"camp2":{"team_name":"杭州LGD.NBW","team_abbreviation":"LGD","score":0}},
			{"match_id":"f2","league_id":"20260004","status":2,"bo":7,"start_time":"2026-11-14 17:30:00","end_time":"2026-11-14 22:10:11","match_stage_desc":"总决赛","camp1":{"team_name":"北京JDG","team_abbreviation":"JDG","score":3},"camp2":{"team_name":"北京WB","team_abbreviation":"WB","score":4,"is_win":true}}
		]}`,
		"matches/open?league_id=20270001": `{"code":200,"results":[]}`,
	}

	board, err := FetchBoard(t.Context(), api(t, data), now)
	if err != nil {
		t.Fatalf("FetchBoard failed: %v", err)
	}
	if len(board.Today) != 0 || board.UpcomingCount() != 0 {
		t.Fatalf("expected off-season empty schedule, got today=%d upcoming=%d", len(board.Today), board.UpcomingCount())
	}
	if board.LastMatch == nil || board.LastMatch.ID != "f2" || board.LastMatch.TeamB.Score != 4 {
		t.Fatalf("expected latest championship match f2, got %+v", board.LastMatch)
	}
	if board.NextSeason != "2027年KPL春季赛" || board.NextStart.Month() != time.January {
		t.Fatalf("expected next season info, got %q %v", board.NextSeason, board.NextStart)
	}
}
