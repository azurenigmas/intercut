package kpl

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// MatchStatus mirrors the Tencent KPL league schedule status codes.
type MatchStatus int

const (
	MatchUpcoming MatchStatus = 0
	MatchLive     MatchStatus = 1
	MatchFinished MatchStatus = 2
)

// Team holds one side of a KPL matchup.
type Team struct {
	Name string
	Abbr string
	// Icon is the official crest URL. Only HTTPS addresses are kept.
	Icon  string
	Score int
	Win   bool
}

// ShortName returns a compact label suitable for narrow schedule columns.
func (t Team) ShortName() string {
	if s := strings.TrimSpace(t.Abbr); s != "" {
		return s
	}
	if s := strings.TrimSpace(t.Name); s != "" {
		return s
	}
	return "待定"
}

// DisplayName returns the full team name, falling back to abbreviation or TBD.
func (t Team) DisplayName() string {
	if s := strings.TrimSpace(t.Name); s != "" {
		return s
	}
	return t.ShortName()
}

// teamIcon keeps an official crest URL only when it is served over HTTPS.
func teamIcon(raw string) string {
	u := strings.TrimSpace(raw)
	if !strings.HasPrefix(u, "https://") {
		return ""
	}
	return u
}

// Match represents one scheduled, live, or completed KPL fixture.
type Match struct {
	ID     string
	League string
	Stage  string
	Start  time.Time
	End    time.Time
	Status MatchStatus
	BO     int
	TeamA  Team
	TeamB  Team
}

// DaySchedule groups matches for one Beijing calendar day after today.
type DaySchedule struct {
	Date    time.Time
	Offset  int
	Matches []Match
}

// Board is the stage standby schedule snapshot covering today and the next
// upcoming matchdays (skipping empty rest days when needed).
type Board struct {
	FetchedAt     time.Time
	TodayDate     time.Time
	LeagueName    string
	LeagueStage   string
	Today         []Match
	Next3Days     [3]DaySchedule
	UpcomingDays  []DaySchedule
	RecentMatches []Match
	LastMatch     *Match
	NextSeason    string
	NextStart     time.Time
}

// EffectiveUpcomingDays returns UpcomingDays when present, otherwise any
// populated days from Next3Days.
func (b Board) EffectiveUpcomingDays() []DaySchedule {
	if len(b.UpcomingDays) > 0 {
		return b.UpcomingDays
	}
	var out []DaySchedule
	for _, day := range b.Next3Days {
		if len(day.Matches) > 0 {
			out = append(out, day)
		}
	}
	return out
}

// LiveMatch returns the first match currently in progress today, if any.
func (b Board) LiveMatch() (Match, bool) {
	for _, m := range b.Today {
		if m.Status == MatchLive {
			return m, true
		}
	}
	return Match{}, false
}

// NextTodayUpcoming returns the earliest non-finished upcoming match today.
func (b Board) NextTodayUpcoming() (Match, bool) {
	for _, m := range b.Today {
		if m.Status == MatchUpcoming {
			return m, true
		}
	}
	return Match{}, false
}

// NextUpcoming returns the earliest upcoming or live match after today.
func (b Board) NextUpcoming() (Match, bool) {
	for _, day := range b.EffectiveUpcomingDays() {
		for _, m := range day.Matches {
			if m.Status != MatchFinished {
				return m, true
			}
		}
	}
	return Match{}, false
}

// NextMatch returns the earliest upcoming fixture starting from today,
// falling back to upcoming matchdays.
func (b Board) NextMatch() (Match, bool) {
	if m, ok := b.NextTodayUpcoming(); ok {
		return m, true
	}
	return b.NextUpcoming()
}

// UpcomingCount returns the total number of matches across the upcoming matchdays.
func (b Board) UpcomingCount() int {
	total := 0
	for _, day := range b.EffectiveUpcomingDays() {
		total += len(day.Matches)
	}
	return total
}

// HasSkippedRestDays reports whether the upcoming matchdays span beyond 3 calendar days
// or contain gaps between consecutive matchdays.
func (b Board) HasSkippedRestDays() bool {
	days := b.EffectiveUpcomingDays()
	if len(days) == 0 {
		return false
	}
	prev := 0
	for _, d := range days {
		if d.Offset-prev > 1 {
			return true
		}
		prev = d.Offset
	}
	return days[len(days)-1].Offset > 3
}

type apiTeam struct {
	Name  string `json:"team_name"`
	Abbr  string `json:"team_abbreviation"`
	Icon  string `json:"team_icon"`
	Score int    `json:"score"`
	Win   bool   `json:"is_win"`
}

type apiMatch struct {
	ID        string  `json:"match_id"`
	League    string  `json:"league_id"`
	Status    *int    `json:"status"`
	Start     string  `json:"start_time"`
	End       string  `json:"end_time"`
	BO        int     `json:"bo"`
	StageDesc string  `json:"match_stage_desc"`
	Camp1     apiTeam `json:"camp1"`
	Camp2     apiTeam `json:"camp2"`
}

// FetchBoard reads the official public KPL schedule for today and the next 3
// Beijing calendar days. During off-season windows it also looks up the latest
// completed championship match or upcoming announced season.
func FetchBoard(ctx context.Context, client *http.Client, now time.Time) (Board, error) {
	if client == nil {
		client = &http.Client{
			Timeout: 6 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	nowBJ := now.In(beijing)
	today := time.Date(nowBJ.Year(), nowBJ.Month(), nowBJ.Day(), 0, 0, 0, 0, beijing)
	windowEnd := today.AddDate(0, 0, 4)

	board := Board{
		FetchedAt: nowBJ,
		TodayDate: today,
	}
	for i := range board.Next3Days {
		board.Next3Days[i] = DaySchedule{
			Date:   today.AddDate(0, 0, i+1),
			Offset: i + 1,
		}
	}

	leagues, err := get[league](ctx, client, "leagues/open")
	if err != nil {
		return board, err
	}

	type leagueSpan struct {
		raw        league
		start, end time.Time
	}
	var active []leagueSpan
	var latestEnded *leagueSpan
	var nextSeason *leagueSpan

	for _, l := range leagues {
		if l.ID == "" || l.Name == "" || strings.Contains(l.Name, "测试") {
			continue
		}
		start, e1 := timestamp(l.Start)
		end, e2 := timestamp(l.End)
		if e1 != nil || e2 != nil || end.Before(start) {
			continue
		}
		span := leagueSpan{raw: l, start: start, end: end}
		if !end.Before(today.Add(-12*time.Hour)) && start.Before(windowEnd) {
			active = append(active, span)
		} else if end.Before(today) {
			if latestEnded == nil || end.After(latestEnded.end) {
				s := span
				latestEnded = &s
			}
		} else if !start.Before(windowEnd) {
			if nextSeason == nil || start.Before(nextSeason.start) {
				s := span
				nextSeason = &s
			}
		}
	}

	if nextSeason != nil {
		board.NextSeason = strings.TrimSpace(nextSeason.raw.Name)
		board.NextStart = nextSeason.start
	}

	slices.SortFunc(active, func(a, b leagueSpan) int {
		return a.start.Compare(b.start)
	})

	parseMatch := func(r apiMatch, leagueName string) (Match, bool) {
		if r.Status == nil || *r.Status < 0 || *r.Status > 2 {
			return Match{}, false
		}
		start, err := timestamp(r.Start)
		if err != nil {
			return Match{}, false
		}
		var end time.Time
		if r.End != "" {
			end, _ = timestamp(r.End)
		}
		return Match{
			ID:     r.ID,
			League: strings.TrimSpace(leagueName),
			Stage:  strings.TrimSpace(r.StageDesc),
			Start:  start,
			End:    end,
			Status: MatchStatus(*r.Status),
			BO:     r.BO,
			TeamA: Team{
				Name:  strings.TrimSpace(r.Camp1.Name),
				Abbr:  strings.TrimSpace(r.Camp1.Abbr),
				Icon:  teamIcon(r.Camp1.Icon),
				Score: r.Camp1.Score,
				Win:   r.Camp1.Win,
			},
			TeamB: Team{
				Name:  strings.TrimSpace(r.Camp2.Name),
				Abbr:  strings.TrimSpace(r.Camp2.Abbr),
				Icon:  teamIcon(r.Camp2.Icon),
				Score: r.Camp2.Score,
				Win:   r.Camp2.Win,
			},
		}, true
	}

	var completed []Match
	upcomingByOffset := make(map[int][]Match)
	seenMatch := make(map[string]bool)

	ingestLeague := func(span leagueSpan) error {
		rows, err := get[apiMatch](ctx, client, "matches/open?league_id="+url.QueryEscape(span.raw.ID))
		if err != nil {
			return err
		}
		for _, r := range rows {
			m, ok := parseMatch(r, span.raw.Name)
			if !ok {
				continue
			}
			if m.ID != "" {
				if seenMatch[m.ID] {
					continue
				}
				seenMatch[m.ID] = true
			}
			if m.Status == MatchFinished {
				completed = append(completed, m)
			}
			day := time.Date(m.Start.Year(), m.Start.Month(), m.Start.Day(), 0, 0, 0, 0, beijing)
			offset := int(day.Sub(today) / (24 * time.Hour))
			switch {
			case offset == 0, offset < 0 && m.Status == MatchLive:
				// A match that began before midnight and is still live stays on today's board.
				board.Today = append(board.Today, m)
			case offset >= 1:
				upcomingByOffset[offset] = append(upcomingByOffset[offset], m)
				if offset <= 3 {
					board.Next3Days[offset-1].Matches = append(board.Next3Days[offset-1].Matches, m)
				}
			}
		}
		return nil
	}

	// A failed league leaves the board incomplete, so it cannot prove a rest day.
	var fetchErr error
	for _, span := range active {
		if board.LeagueName == "" {
			board.LeagueName = strings.TrimSpace(span.raw.Name)
		}
		if err := ingestLeague(span); err != nil && fetchErr == nil {
			fetchErr = err
		}
	}

	// If active leagues have fewer than 3 upcoming matchdays (e.g. end of split
	// or mid-season break before a new announced tournament), look ahead into
	// the next announced season so upcoming matches are never hidden behind a
	// rigid 3-day wall.
	if len(upcomingByOffset) < 3 && nextSeason != nil {
		// The next season only extends the lookahead; its failure keeps the active board valid.
		_ = ingestLeague(*nextSeason)
		if board.LeagueName == "" && len(upcomingByOffset) > 0 {
			board.LeagueName = strings.TrimSpace(nextSeason.raw.Name)
		}
	}

	sortMatches := func(list []Match) {
		slices.SortFunc(list, func(a, b Match) int {
			if c := a.Start.Compare(b.Start); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	sortMatches(board.Today)
	for i := range board.Next3Days {
		sortMatches(board.Next3Days[i].Matches)
	}

	if len(upcomingByOffset) > 0 {
		offsets := make([]int, 0, len(upcomingByOffset))
		for off := range upcomingByOffset {
			offsets = append(offsets, off)
		}
		slices.Sort(offsets)
		if len(offsets) > 3 {
			offsets = offsets[:3]
		}
		board.UpcomingDays = make([]DaySchedule, 0, len(offsets))
		for _, off := range offsets {
			ms := upcomingByOffset[off]
			sortMatches(ms)
			board.UpcomingDays = append(board.UpcomingDays, DaySchedule{
				Date:    today.AddDate(0, 0, off),
				Offset:  off,
				Matches: ms,
			})
		}
	}

	// Infer active stage label from today's or the next upcoming match.
	for _, m := range board.Today {
		if m.Stage != "" {
			board.LeagueStage = m.Stage
			break
		}
	}
	if board.LeagueStage == "" {
		if next, ok := board.NextUpcoming(); ok && next.Stage != "" {
			board.LeagueStage = next.Stage
		}
	}

	// Off-season fallback: surface the latest completed matches from the active
	// or most recently concluded league so the standby deck stays informative.
	if len(completed) == 0 && len(board.Today) == 0 && board.UpcomingCount() == 0 && latestEnded != nil {
		rows, err := get[apiMatch](ctx, client, "matches/open?league_id="+url.QueryEscape(latestEnded.raw.ID))
		if err == nil {
			for _, r := range rows {
				m, ok := parseMatch(r, latestEnded.raw.Name)
				if ok && m.Status == MatchFinished {
					completed = append(completed, m)
				}
			}
		}
	}
	if len(completed) > 0 {
		slices.SortFunc(completed, func(a, b Match) int {
			if c := b.Start.Compare(a.Start); c != 0 {
				return c
			}
			return cmp.Compare(b.ID, a.ID)
		})
		if len(completed) > 3 {
			completed = completed[:3]
		}
		board.RecentMatches = completed
		if len(board.Today) == 0 && board.UpcomingCount() == 0 {
			cp := completed[0]
			board.LastMatch = &cp
		}
	}

	return board, fetchErr
}
