package shell

import (
	"context"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/kpl"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestOnAppearanceFollowsLiveVideoTransitions(t *testing.T) {
	ws := config.Default()
	cfg := theme.Settings{Appearance: theme.Daybreak, Accent: theme.Halo, UIFontSize: theme.DefaultUIFontSize}
	st := NewState(cfg, ws)

	type event struct {
		app  theme.Appearance
		live bool
	}
	var events []event
	st.OnAppearance = func(s theme.Settings) {
		events = append(events, event{app: s.Appearance, live: st.LiveBackdrop()})
	}

	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Advance(200 * time.Millisecond)
	events = nil

	// Entering Stage without video does not trigger live backdrop change.
	st.setPage(Stage)
	tt.Advance(100 * time.Millisecond)
	if len(events) != 0 || st.LiveBackdrop() {
		t.Fatalf("stage without video fired OnAppearance: %+v live=%v", events, st.LiveBackdrop())
	}

	// Video appears on Stage -> single transition to live=true.
	st.hasPicture.Set(true)
	tt.Advance(100 * time.Millisecond)
	if len(events) != 1 || events[0] != (event{theme.Daybreak, true}) {
		t.Fatalf("video start events = %+v, want [{Daybreak true}]", events)
	}

	// Repeated non-changing state updates must not fire OnAppearance again.
	st.PlayingSource.Set("huya:660000")
	tt.Advance(100 * time.Millisecond)
	if len(events) != 1 {
		t.Fatalf("unrelated update fired OnAppearance: %+v", events)
	}

	// Leaving Stage restores non-live buttons once.
	st.setPage(Home)
	tt.Advance(100 * time.Millisecond)
	if len(events) != 2 || events[1] != (event{theme.Daybreak, false}) {
		t.Fatalf("leave stage events = %+v, want trailing {Daybreak false}", events)
	}

	// Re-entering Stage while picture is still cached triggers live=true once.
	st.setPage(Stage)
	tt.Advance(100 * time.Millisecond)
	if len(events) != 3 || events[2] != (event{theme.Daybreak, true}) {
		t.Fatalf("re-enter stage events = %+v, want trailing {Daybreak true}", events)
	}

	// Losing picture restores non-live buttons once.
	st.hasPicture.Set(false)
	tt.Advance(100 * time.Millisecond)
	if len(events) != 4 || events[3] != (event{theme.Daybreak, false}) {
		t.Fatalf("picture lost events = %+v, want trailing {Daybreak false}", events)
	}
}

func TestDaybreakStandbyAndDisabledActionReadability(t *testing.T) {
	ws := config.Default()
	room := config.Caster{
		ID:       "bilibili:11159501",
		Name:     "离线解说",
		Platform: platform.Bilibili,
		RoomID:   "11159501",
		URL:      "https://live.bilibili.com/11159501",
		Enabled:  true,
	}
	ws.Library = []config.Caster{room}
	ws.Groups = []config.Group{{ID: "g1", Name: "离线组", Members: []string{casterKey(room)}}}

	cfg := theme.Settings{Appearance: theme.Daybreak, Accent: theme.Halo, UIFontSize: theme.DefaultUIFontSize}
	st := NewState(cfg, ws)
	st.CheckRoom = func(context.Context, platform.Source) platform.Presence { return platform.Offline }
	st.Schedule = &fakeSchedule{board: sampleScheduleBoard()}
	st.ViewportWidth.Set(1280)
	st.ViewportHeight.Set(720)

	tt := ui.NewTesterWith(func() { View(st) }, 1280, 720, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()

	st.setPage(Stage)
	tt.Advance(500 * time.Millisecond)

	// StandbyChip for unavailable group must be disabled and not swallow clicks.
	if err := tt.Click("加载主播组 离线组"); err == nil {
		// Even if Click returns nil, disabled StandbyChip must not load the group.
		tt.Advance(200 * time.Millisecond)
	}
	if len(st.Workspace.Peek().Casters) != 0 {
		t.Fatalf("unavailable StandbyChip loaded group: %+v", st.Workspace.Peek().Casters)
	}

	// Verify today card renders decided match with readable defeated team.
	click(t, tt, "切换至 今日赛程")
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("武汉eStarPro") || !tt.HasText("重庆狼队") {
		t.Fatalf("decided match teams missing: %q", tt.Texts())
	}

	// Open dock and verify offline ActionRow stays visible and disabled.
	click(t, tt, "展开导播舱")
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("离线解说") || !tt.HasText("未开播") {
		t.Fatalf("offline ActionRow missing: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestDaybreakBackdropAndSectorSyncUnderReduceMotion(t *testing.T) {
	ws := config.Default()
	cfg := theme.Settings{Appearance: theme.Starfield, Accent: theme.Halo, UIFontSize: theme.DefaultUIFontSize}
	st := NewState(cfg, ws)
	tt := ui.NewTesterWith(func() { View(st) }, 800, 600, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()

	tt.Advance(100 * time.Millisecond)
	// Sample open backdrop away from the centered signature and sector rays.
	sample := func() (r, g, b uint8) {
		px := tt.Image().RGBAAt(250, 80)
		return px.R, px.G, px.B
	}
	sr, sg, sb := sample()
	// Switch appearance under ReduceMotion: NonMotion color glides start and settle cleanly.
	st.Theme.SetAppearance(theme.Daybreak)
	tt.Advance(60 * time.Millisecond)
	mr, mg, mb := sample()
	tt.Advance(800 * time.Millisecond)
	er, eg, eb := sample()
	if er <= 220 || eg <= 215 || eb <= 205 {
		t.Fatalf("backdrop did not settle to Daybreak warm tone: (%d,%d,%d) start=(%d,%d,%d) mid=(%d,%d,%d)", er, eg, eb, sr, sg, sb, mr, mg, mb)
	}
	if !(mr > sr && mr < er) {
		t.Fatalf("backdrop did not glide smoothly under ReduceMotion: start=(%d,%d,%d) mid=(%d,%d,%d) end=(%d,%d,%d)", sr, sg, sb, mr, mg, mb, er, eg, eb)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestDaybreakQRCodeStaysWhite(t *testing.T) {
	ws := config.Default()
	cfg := theme.Settings{Appearance: theme.Daybreak, Accent: theme.Halo, UIFontSize: theme.DefaultUIFontSize}
	st := NewState(cfg, ws)
	attempt := ui.NewSignal(1)
	svc := qrStubService{state: ScanState{X: 10, Y: 10, Size: 180}}

	tt := ui.NewTesterWith(func() {
		st.Theme.Bind(ui.Current())
		scanDialog(st, platform.Bilibili, svc, attempt, func() {}, func() {})
	}, 600, 500, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Advance(200 * time.Millisecond)

	// Center of dialog contains the 232x232 white QR box.
	px := tt.Image().RGBAAt(300, 250)
	if px.R != 255 || px.G != 255 || px.B != 255 {
		t.Fatalf("QR box background is %v, want pure white (255,255,255)", px)
	}
}

type qrStubService struct{ state ScanState }

func (q qrStubService) Scan(_ platform.Kind, update func(ScanState)) (ui.NativeWebView, func(), error) {
	update(q.state)
	return nil, nil, nil
}

var _ = kpl.MatchFinished
