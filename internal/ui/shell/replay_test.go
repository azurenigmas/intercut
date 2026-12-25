package shell

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

type fakeReplay struct {
	mu         sync.Mutex
	highlights []live.HighlightEvent
	heard      int64

	highlightsCalls int
	heardCalls      int

	latestCalls  int
	latestDir    string
	latestResult live.HighlightExportResult
	latestErr    error

	highlightCalls  []uint64
	highlightDirs   []string
	highlightResult live.HighlightExportResult
	highlightErr    error

	replayCalls []time.Duration
	replayDirs  []string
	replayErr   error

	skipCalls    int
	skipAck      live.SkipAck
	focusCalls   []string
	releaseCalls []live.FocusLease
	focusToken   uint64
	zeroFocus    bool

	started chan struct{}
	block   chan struct{}
}

func (f *fakeReplay) Highlights() []live.HighlightEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.highlightsCalls++
	return slices.Clone(f.highlights)
}

func (f *fakeReplay) HeardSample() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.heardCalls++
	return f.heard
}

func (f *fakeReplay) begin() (chan struct{}, chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	started, block := f.started, f.block
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	return started, block
}

func (f *fakeReplay) ExportLatestHighlight(_ context.Context, directory string) (live.HighlightExportResult, error) {
	f.mu.Lock()
	f.latestCalls++
	f.latestDir = directory
	f.mu.Unlock()
	_, block := f.begin()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	res := f.latestResult
	if res.Directory == "" {
		res.Directory = directory
	}
	return res, f.latestErr
}

func (f *fakeReplay) ExportHighlight(_ context.Context, id uint64, directory string) (live.HighlightExportResult, error) {
	f.mu.Lock()
	f.highlightCalls = append(f.highlightCalls, id)
	f.highlightDirs = append(f.highlightDirs, directory)
	f.mu.Unlock()
	_, block := f.begin()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.highlightErr == nil {
		for i := range f.highlights {
			if f.highlights[i].ID == id {
				f.highlights[i].Exported = true
			}
		}
	}
	res := f.highlightResult
	res.ID = id
	if res.Directory == "" {
		res.Directory = directory
	}
	return res, f.highlightErr
}

func (f *fakeReplay) ExportReplay(_ context.Context, duration time.Duration, directory string) error {
	f.mu.Lock()
	f.replayCalls = append(f.replayCalls, duration)
	f.replayDirs = append(f.replayDirs, directory)
	f.mu.Unlock()
	_, block := f.begin()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.replayErr
}

func (f *fakeReplay) RequestSkipCurrent() live.SkipAck {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.skipCalls++
	return f.skipAck
}

func (f *fakeReplay) SetTempFocus(casterID string) live.FocusLease {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.focusCalls = append(f.focusCalls, casterID)
	if f.zeroFocus {
		return live.FocusLease{}
	}
	f.focusToken++
	return live.FocusLease{Token: f.focusToken, Caster: casterID}
}

func (f *fakeReplay) ReleaseTempFocus(lease live.FocusLease) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releaseCalls = append(f.releaseCalls, lease)
}

func (f *fakeReplay) counts() (highlights, heard, latest, skips int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.highlightsCalls, f.heardCalls, f.latestCalls, f.skipCalls
}

func (f *fakeReplay) replayHistory() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.replayCalls)
}

func (f *fakeReplay) focusHistory() ([]string, []live.FocusLease) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.focusCalls), slices.Clone(f.releaseCalls)
}

func (f *fakeReplay) exportedIDs() []uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.highlightCalls)
}

func testCaster(id, name string) config.Caster {
	return config.Caster{ID: id, Name: name, URL: "https://www.huya.com/" + strings.TrimPrefix(id, "id-"), Enabled: true}
}

func makeLive(t *testing.T, st *State, ids ...string) {
	t.Helper()
	statuses := make([]live.Status, 0, len(ids))
	for _, id := range ids {
		statuses = append(statuses, live.Status{ID: id, Bytes: 1024, Tracking: align.StateLocked, Content: content.Match})
	}
	st.Status.Set(statuses)
	st.PlayingSource.Set(ids[0])
	st.hasPicture.Set(true)
	st.Monitor.Set(live.ProgramMonitor{AppliedDelay: 30, NowMS: 1000})
}

func mountLiveStage(t *testing.T, w, h int, dock bool, casters ...config.Caster) (*State, *ui.Tester, *ui.Context) {
	t.Helper()
	ws := config.Default()
	ws.Casters = casters
	st := NewState(theme.DefaultSettings(), ws)
	st.ViewportWidth.Set(w)
	st.ViewportHeight.Set(h)
	if dock {
		st.InspectorOpen.Set(true)
	}
	var ctx *ui.Context
	tt := ui.NewTesterWith(func() {
		ctx = ui.Current()
		View(st)
	}, float32(w), float32(h), ui.TesterOptions{ReduceMotion: true})
	st.setPage(Stage)
	ids := make([]string, len(casters))
	for i, c := range casters {
		ids[i] = c.ID
	}
	if len(ids) == 0 {
		ids = []string{"id-a"}
		st.Status.Set([]live.Status{{ID: "id-a", Bytes: 1024, Tracking: align.StateLocked, Content: content.Match}})
		st.PlayingSource.Set("id-a")
		st.hasPicture.Set(true)
		st.Monitor.Set(live.ProgramMonitor{AppliedDelay: 30, NowMS: 1000})
	} else {
		makeLive(t, st, ids...)
	}
	tt.Advance(time.Second)
	return st, tt, ctx
}

type replayHooks struct {
	post    chan func()
	dirs    []string
	opens   []string
	openErr error
}

func hookReplay(t *testing.T, st *State, svc ReplayService, hooks *replayHooks) *replayHooks {
	t.Helper()
	if hooks == nil {
		hooks = &replayHooks{post: make(chan func(), 16)}
	}
	hooks.post = make(chan func(), 16)
	st.Replay = func() ReplayService { return svc }
	st.Post = func(fn func()) { hooks.post <- fn }
	st.NewExportDir = func(kind string) (string, error) {
		dir := fmt.Sprintf("/exports/%s-%d", kind, len(hooks.dirs)+1)
		hooks.dirs = append(hooks.dirs, kind)
		return dir, nil
	}
	st.OpenPath = func(path string) error {
		hooks.opens = append(hooks.opens, path)
		return hooks.openErr
	}
	return hooks
}

func deliverPost(t *testing.T, hooks *replayHooks) {
	t.Helper()
	select {
	case fn := <-hooks.post:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("export completion was not posted to the UI thread")
	}
}

func waitStarted(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("export did not start")
	}
}

func assertOnlyPopover(t *testing.T, st *State, want StagePopover) {
	t.Helper()
	if got := st.popover(); got != want {
		t.Fatalf("popover = %v, want %v", got, want)
	}
	open := 0
	for _, v := range []bool{st.DelayOpen.Peek(), st.QualityOpen.Peek(), st.ReplayOpen.Peek()} {
		if v {
			open++
		}
	}
	if open > 1 || (want == PopoverNone && open != 0) || (want != PopoverNone && open != 1) {
		t.Fatalf("popover signals Delay=%v Quality=%v Replay=%v, want only %v",
			st.DelayOpen.Peek(), st.QualityOpen.Peek(), st.ReplayOpen.Peek(), want)
	}
}

func TestStagePopoverSingle(t *testing.T) {
	ws := config.Default()
	ws.Casters = []config.Caster{testCaster("id-a", "甲"), testCaster("id-b", "乙")}
	st := NewState(theme.DefaultSettings(), ws)
	assertOnlyPopover(t, st, PopoverNone)
	for _, p := range []StagePopover{PopoverDelay, PopoverQuality, PopoverReplay} {
		st.togglePopover(p)
		assertOnlyPopover(t, st, p)
		st.togglePopover(p)
		assertOnlyPopover(t, st, PopoverNone)
		assertOnlyPopover(t, st, PopoverNone)
	}
	st.setPopover(PopoverDelay)
	assertOnlyPopover(t, st, PopoverDelay)
	st.togglePopover(PopoverQuality)
	assertOnlyPopover(t, st, PopoverQuality)
	st.togglePopover(PopoverReplay)
	assertOnlyPopover(t, st, PopoverReplay)

	// Leaving the stage, opening the dock, entering fullscreen and dropping
	// below two sources each close whichever popover was open.
	st.setPage(Stage)
	st.setPopover(PopoverReplay)
	st.setPage(Home)
	assertOnlyPopover(t, st, PopoverNone)

	st.setPage(Stage)
	st.setPopover(PopoverDelay)
	st.setDock(true, false)
	assertOnlyPopover(t, st, PopoverNone)
	st.setDock(false, false)

	st.Status.Set([]live.Status{{ID: "id-a", Bytes: 100, Tracking: align.StateLocked, Content: content.Match},
		{ID: "id-b", Bytes: 100, Tracking: align.StateLocked, Content: content.Match}})
	st.PlayingSource.Set("id-a")
	st.hasPicture.Set(true)
	st.Monitor.Set(live.ProgramMonitor{AppliedDelay: 30})
	st.setPopover(PopoverQuality)
	st.fullscreen(true)
	assertOnlyPopover(t, st, PopoverNone)
	if !st.FullScreen.Peek() {
		t.Fatal("fullscreen(true) did not enter fullscreen")
	}
	st.fullscreen(false)

	st.setPopover(PopoverReplay)
	one := ws
	one.Casters = ws.Casters[:1]
	if err := st.storeWorkspace(one); err != nil {
		t.Fatal(err)
	}
	assertOnlyPopover(t, st, PopoverNone)

	// A mounted stage does not idle while a popover is open; Esc closes the
	// popover first and idling resumes afterwards.
	st2, tt, ctx := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
	defer tt.Close()
	if st2.idle.Peek() {
		t.Fatal("stage idled too early")
	}
	st2.setPopover(PopoverReplay)
	tt.Advance(4 * time.Second)
	if st2.idle.Peek() {
		t.Fatal("controls idled behind an open popover")
	}
	if st2.stageShortcutAllowed(ctx) {
		t.Fatal("stage shortcuts allowed with the replay popover open")
	}
	tt.Key(0, ui.KeyEscape)
	if st2.Page.Peek() != Stage {
		t.Fatalf("Escape closed the page instead of the popover: page=%v", st2.Page.Peek())
	}
	assertOnlyPopover(t, st2, PopoverNone)
	tt.Advance(3500 * time.Millisecond)
	if !st2.idle.Peek() {
		t.Fatal("controls did not resume idling after the popover closed")
	}
}

func TestReplayExportF9(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
		defer tt.Close()
		fake := &fakeReplay{latestResult: live.HighlightExportResult{Directory: "/exports/from-result"}}
		hooks := hookReplay(t, st, fake, nil)
		tt.Key(0, ui.KeyF9)
		deliverPost(t, hooks)
		tt.Advance(200 * time.Millisecond)
		if fake.latestCalls != 1 {
			t.Fatalf("ExportLatestHighlight calls = %d, want 1", fake.latestCalls)
		}
		if fake.latestDir == "" || len(hooks.dirs) != 1 || hooks.dirs[0] != "highlight" {
			t.Fatalf("export directory setup: dir=%q kinds=%v", fake.latestDir, hooks.dirs)
		}
		if st.exportBusy.Peek() != "" {
			t.Fatalf("exportBusy = %q after completion", st.exportBusy.Peek())
		}
		for _, want := range []string{"已导出高能片段", "成片目录与同名 ZIP 已保存", "打开目录"} {
			if !tt.HasText(want) {
				t.Fatalf("missing toast text %q in %v", want, tt.Texts())
			}
		}
		click(t, tt, "打开目录")
		if len(hooks.opens) != 1 || hooks.opens[0] != "/exports/from-result" {
			t.Fatalf("OpenPath calls = %v", hooks.opens)
		}
		assertNoUntracked(t, tt)
	})

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"no highlight", live.ErrNoHighlight},
		{"highlight unavailable", fmt.Errorf("%w: awaiting-heard", live.ErrHighlightUnavailable)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
			defer tt.Close()
			fake := &fakeReplay{latestErr: tc.err}
			hooks := hookReplay(t, st, fake, nil)
			tt.Key(0, ui.KeyF9)
			deliverPost(t, hooks)
			tt.Advance(200 * time.Millisecond)
			for _, want := range []string{"暂无可导出的高能片段", "最近 60 秒没有完整可用的已认证高能", "改存最近 30 秒"} {
				if !tt.HasText(want) {
					t.Fatalf("missing toast text %q in %v", want, tt.Texts())
				}
			}
			if got := fake.replayHistory(); len(got) != 0 {
				t.Fatalf("ordinary replay ran before the action click: %v", got)
			}
			click(t, tt, "改存最近 30 秒")
			deliverPost(t, hooks)
			tt.Advance(200 * time.Millisecond)
			if got := fake.replayHistory(); !slices.Equal(got, []time.Duration{30 * time.Second}) {
				t.Fatalf("replay calls = %v, want [30s]", got)
			}
			if len(hooks.dirs) != 2 || hooks.dirs[1] != "replay" {
				t.Fatalf("export dir kinds = %v, want highlight then replay", hooks.dirs)
			}
			if !tt.HasText("已导出最近 30 秒回看") {
				t.Fatalf("missing replay success toast in %v", tt.Texts())
			}
			assertNoUntracked(t, tt)
		})
	}

	t.Run("busy ignores repeated trigger", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
		defer tt.Close()
		block := make(chan struct{})
		fake := &fakeReplay{started: make(chan struct{}, 2), block: block}
		hooks := hookReplay(t, st, fake, nil)
		tt.Key(0, ui.KeyF9)
		waitStarted(t, fake.started)
		if st.exportBusy.Peek() != "highlight" {
			t.Fatalf("exportBusy = %q, want highlight", st.exportBusy.Peek())
		}
		tt.Key(0, ui.KeyF9)
		if fake.latestCalls != 1 {
			t.Fatalf("ExportLatestHighlight calls = %d while busy, want 1", fake.latestCalls)
		}
		close(block)
		deliverPost(t, hooks)
		tt.Advance(100 * time.Millisecond)
		if st.exportBusy.Peek() != "" {
			t.Fatalf("exportBusy = %q after finish", st.exportBusy.Peek())
		}
	})

	t.Run("error toast", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
		defer tt.Close()
		fake := &fakeReplay{latestErr: errors.New("boom")}
		hooks := hookReplay(t, st, fake, nil)
		tt.Key(0, ui.KeyF9)
		deliverPost(t, hooks)
		tt.Advance(200 * time.Millisecond)
		if !tt.HasText("导出失败") || !tt.HasText("boom") || tt.HasText("已导出高能片段") {
			t.Fatalf("unexpected error toast texts: %v", tt.Texts())
		}
		assertNoUntracked(t, tt)
	})
}

func TestReplayPopoverRows(t *testing.T) {
	const heard = int64(100 * 48000)
	mkEvent := func(id uint64, kind string, tags []string, age int64, exportable, exported bool) live.HighlightEvent {
		return live.HighlightEvent{
			ID: id, Kind: kind, EvidenceTags: tags,
			PeakSample: heard - age*48000,
			Exportable: exportable, Exported: exported,
		}
	}

	t.Run("filters and labels rows", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
		defer tt.Close()
		fake := &fakeReplay{heard: heard, highlights: []live.HighlightEvent{
			mkEvent(1, live.HighlightClimax, []string{"off", "chat"}, 12, true, false),
			mkEvent(2, live.HighlightBoomerang, []string{"peers", "reversal"}, 34, true, false),
			mkEvent(3, live.HighlightClimax, []string{"cue"}, 5, true, true),
			mkEvent(4, live.HighlightClimax, []string{"cue"}, 6, false, false),
			mkEvent(5, live.HighlightClimax, []string{"off", "peers"}, 7, true, false),
			mkEvent(6, live.HighlightClimax, []string{"off", "cue"}, 8, true, false),
			mkEvent(7, live.HighlightClimax, []string{"off", "peers"}, 9, true, false),
		}}
		hookReplay(t, st, fake, nil)
		click(t, tt, "高能与回看")
		tt.Advance(100 * time.Millisecond)
		hc, heardCalls, _, _ := fake.counts()
		if hc == 0 || heardCalls == 0 {
			t.Fatalf("popover mount did not fetch immediately: Highlights=%d HeardSample=%d", hc, heardCalls)
		}
		for _, want := range []string{
			"5 条可导出",
			"高能爆发", "官方高能 · 弹幕共振 · 12 秒前",
			"毒奶反转", "多路共振 · 反转 · 34 秒前",
			"官方高能 · 多路共振 · 7 秒前",
			"官方高能 · 解说高能 · 8 秒前",
		} {
			if !tt.HasText(want) {
				t.Fatalf("missing %q in %v", want, tt.Texts())
			}
		}
		for _, hidden := range []string{"5 秒前", "6 秒前", "9 秒前", "最近 60 秒"} {
			if tt.HasText(hidden) {
				t.Fatalf("unexpected hidden row text %q in %v", hidden, tt.Texts())
			}
		}
		hcBefore := hc
		tt.Advance(2100 * time.Millisecond)
		hc, heardCalls, _, _ = fake.counts()
		if hc <= hcBefore || heardCalls < 3 {
			t.Fatalf("popover did not poll each second: Highlights=%d HeardSample=%d", hc, heardCalls)
		}
		// Closing cleans up the poller.
		tt.Key(0, ui.KeyEscape)
		tt.Advance(50 * time.Millisecond)
		hc, heardCalls, _, _ = fake.counts()
		tt.Advance(3 * time.Second)
		hc2, heard2, _, _ := fake.counts()
		if hc2 != hc || heard2 != heardCalls {
			t.Fatalf("polling continued after close: before=%d/%d after=%d/%d", hc, heardCalls, hc2, heard2)
		}
		assertNoUntracked(t, tt)
	})

	t.Run("row export and empty state", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
		defer tt.Close()
		fake := &fakeReplay{heard: heard, highlights: []live.HighlightEvent{
			mkEvent(11, live.HighlightClimax, []string{"off"}, 12, true, false),
		}}
		hooks := hookReplay(t, st, fake, nil)
		click(t, tt, "高能与回看")
		tt.Advance(100 * time.Millisecond)
		click(t, tt, "导出")
		deliverPost(t, hooks)
		tt.Advance(1100 * time.Millisecond)
		if ids := fake.exportedIDs(); !slices.Equal(ids, []uint64{11}) {
			t.Fatalf("ExportHighlight ids = %v, want [11]", ids)
		}
		if len(fake.highlightDirs) != 1 || !strings.HasPrefix(fake.highlightDirs[0], "/exports/highlight-") {
			t.Fatalf("highlight export dir = %v", fake.highlightDirs)
		}
		if tt.HasText("官方高能") {
			t.Fatalf("exported row did not disappear: %v", tt.Texts())
		}
		if !tt.HasText("暂未捕获高能，可导出最近片段") {
			t.Fatalf("missing empty state: %v", tt.Texts())
		}
		assertNoUntracked(t, tt)
	})

	t.Run("empty popover", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
		defer tt.Close()
		fake := &fakeReplay{heard: heard}
		hookReplay(t, st, fake, nil)
		click(t, tt, "高能与回看")
		tt.Advance(100 * time.Millisecond)
		if !tt.HasText("暂未捕获高能，可导出最近片段") || !tt.HasText("最近 60 秒") {
			t.Fatalf("empty popover texts: %v", tt.Texts())
		}
	})
}

func TestReplayQuickButtons(t *testing.T) {
	st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
	defer tt.Close()
	fake := &fakeReplay{}
	hooks := hookReplay(t, st, fake, nil)
	for _, tc := range []struct {
		label string
		d     time.Duration
	}{
		{"15 秒", 15 * time.Second},
		{"30 秒", 30 * time.Second},
		{"60 秒", 60 * time.Second},
	} {
		click(t, tt, "高能与回看")
		tt.Advance(50 * time.Millisecond)
		click(t, tt, tc.label)
		if st.popover() != PopoverNone {
			t.Fatalf("%s did not close the popover", tc.label)
		}
		deliverPost(t, hooks)
		tt.Advance(100 * time.Millisecond)
		got := fake.replayHistory()
		if len(got) == 0 || got[len(got)-1] != tc.d {
			t.Fatalf("%s exported %v, want %v", tc.label, got, tc.d)
		}
	}
	if dirs := slices.DeleteFunc(slices.Clone(hooks.dirs), func(k string) bool { return k == "replay" }); len(dirs) != 0 {
		t.Fatalf("unexpected export dir kinds: %v", hooks.dirs)
	}

	// Busy disables the quick buttons and the row export action.
	block := make(chan struct{})
	fake.mu.Lock()
	fake.block = block
	fake.started = make(chan struct{}, 2)
	fake.mu.Unlock()
	click(t, tt, "高能与回看")
	tt.Advance(50 * time.Millisecond)
	st.startReplayExport(30 * time.Second)
	waitStarted(t, fake.started)
	tt.Advance(50 * time.Millisecond)
	if st.exportBusy.Peek() != "replay" {
		t.Fatalf("exportBusy = %q, want replay", st.exportBusy.Peek())
	}
	before := len(fake.replayHistory())
	disabledQuick := false
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Name == "15 秒" && node.Disabled {
			disabledQuick = true
		}
	}
	if !disabledQuick {
		t.Fatal("quick button was not disabled while exporting")
	}
	if err := tt.Click("15 秒"); err == nil {
		t.Log("busy quick button click was accepted as no-op")
	}
	if got := len(fake.replayHistory()); got != before {
		t.Fatalf("busy quick button started another export: calls=%d before=%d", got, before)
	}
	if !tt.HasText("正在导出…") {
		t.Fatalf("missing busy ring label in %v", tt.Texts())
	}
	close(block)
	deliverPost(t, hooks)
	tt.Advance(100 * time.Millisecond)
	if st.exportBusy.Peek() != "" {
		t.Fatalf("exportBusy = %q after completion", st.exportBusy.Peek())
	}
	assertNoUntracked(t, tt)
}

func TestProgramTrackReasonAndMarks(t *testing.T) {
	st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"), testCaster("id-b", "乙"))
	defer tt.Close()
	const source = "id-a"
	fake := &fakeReplay{}
	hooks := hookReplay(t, st, fake, nil)
	st.diagnostics.Set(true)
	horizon := float32(media.Budget(30).Director.Milliseconds())
	st.Monitor.Set(live.ProgramMonitor{
		AppliedDelay: 30,
		NowMS:        50000,
		History: []live.ProgramSpan{{
			Source: source, Text: "这是一段很长的解说文本用于悬停测试超出十八个字的部分",
			Start: 45000, End: 49000, DirectorReason: live.ReasonUserSkip,
		}},
		Marks: []live.ProgramMark{
			{ID: 7, Kind: live.HighlightClimax, PeakMS: 47000, Exportable: true, Tags: "off,peers"},
			{ID: 8, Kind: live.HighlightBoomerang, PeakMS: 46000, Exportable: true, Exported: true, Tags: "chat"},
		},
	})
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.Find("导播时间轨"); !ok {
		t.Fatalf("missing diagnostics track: %v", tt.Texts())
	}
	rect, ok := tt.Find("导播时间轨")
	if !ok {
		t.Fatal("missing track")
	}
	// Hover the expanded track over the past span to see the Chinese reason.
	w := rect.W
	scale := w / (20000 + horizon)
	xAt := func(ms int64) float32 { return float32(ms-(50000-20000)) * scale }
	tt.MoveTo(ui.Point{X: rect.X + xAt(47500), Y: rect.Y + rect.H/2})
	tt.Advance(20 * time.Millisecond)
	tt.MoveTo(ui.Point{X: rect.X + xAt(48200), Y: rect.Y + rect.H/2})
	tt.Advance(700 * time.Millisecond)
	if !tt.HasText("人工跳过") {
		t.Fatalf("hover tip missing Chinese reason: %v", tt.Texts())
	}
	rect, _ = tt.Find("导播时间轨")
	if rect.H < 24 {
		t.Fatalf("track did not expand: %+v", rect)
	}
	tt.MoveTo(ui.Point{X: rect.X + xAt(46900), Y: rect.Y + 4})
	tt.Advance(20 * time.Millisecond)
	tt.MoveTo(ui.Point{X: rect.X + xAt(47000), Y: rect.Y + 4})
	tt.Advance(700 * time.Millisecond)
	if !tt.HasText("高能刻度") || !tt.HasText("高能爆发") || !tt.HasText("官方高能 · 多路共振") {
		t.Fatalf("hover on mark missing mark tip: %v", tt.Texts())
	}
	// Clicking an exported mark does nothing.
	tt.ClickAt(ui.Point{X: rect.X + xAt(46000), Y: rect.Y + 4})
	if got := fake.exportedIDs(); len(got) != 0 {
		t.Fatalf("exported mark triggered export: %v", got)
	}
	// Clicking an unexported, exportable mark exports that highlight ID.
	tt.ClickAt(ui.Point{X: rect.X + xAt(47000), Y: rect.Y + 4})
	deliverPost(t, hooks)
	tt.Advance(100 * time.Millisecond)
	if got := fake.exportedIDs(); !slices.Equal(got, []uint64{7}) {
		t.Fatalf("mark click exported %v, want [7]", got)
	}
	// Turning diagnostics off unmounts the track without touching the monitor.
	marksBefore := slices.Clone(st.Monitor.Peek().Marks)
	st.diagnostics.Set(false)
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("导播时间轨") {
		t.Fatal("diagnostics track remained after diagnostics were turned off")
	}
	if !slices.Equal(st.Monitor.Peek().Marks, marksBefore) {
		t.Fatal("diagnostics toggle modified the monitor marks")
	}
	assertNoUntracked(t, tt)
}

func TestStageResponsive(t *testing.T) {
	for _, size := range []struct{ w, h int }{{640, 500}, {1280, 800}} {
		for _, font := range []float32{12, 14, 20} {
			for _, dock := range []bool{false, true} {
				name := fmt.Sprintf("%dx%d-font%.0f-dock%v", size.w, size.h, font, dock)
				t.Run(name, func(t *testing.T) {
					ws := config.Default()
					ws.Casters = []config.Caster{testCaster("id-a", "甲"), testCaster("id-b", "乙")}
					st := NewState(theme.DefaultSettings(), ws)
					st.ViewportWidth.Set(size.w)
					st.ViewportHeight.Set(size.h)
					st.Theme.SetUIFontSize(font)
					st.StageTheme.SetUIFontSize(font)
					if dock {
						st.InspectorOpen.Set(true)
					}
					tt := ui.NewTesterWith(func() { View(st) }, float32(size.w), float32(size.h), ui.TesterOptions{ReduceMotion: true})
					defer tt.Close()
					st.setPage(Stage)
					makeLive(t, st, "id-a", "id-b")
					tt.Advance(time.Second)

					btn, ok := tt.Find("高能与回看")
					if !ok || !insideWindow(btn, size.w, size.h) {
						t.Fatalf("new button missing or outside window: %+v", btn)
					}
					click(t, tt, "高能与回看")
					tt.Advance(100 * time.Millisecond)
					if !tt.HasText("暂未捕获高能，可导出最近片段") || !tt.HasText("快速回看") {
						t.Fatalf("missing popover content: %v", tt.Texts())
					}
					var rects []ui.Rect
					for _, label := range []string{"15 秒", "30 秒", "60 秒", "暂未捕获高能，可导出最近片段"} {
						r, ok := tt.Find(label)
						if !ok || !insideWindow(r, size.w, size.h) {
							t.Fatalf("font %.0f %q missing or outside window: %+v", font, label, r)
						}
						rects = append(rects, r)
					}
					for i := range rects {
						for j := i + 1; j < len(rects); j++ {
							if overlaps(rects[i], rects[j]) {
								t.Fatalf("font %.0f elements overlap: %+v with %+v", font, rects[i], rects[j])
							}
						}
					}
					// The heading appears both on the dock button and inside the popover.
					headings := 0
					for _, node := range tt.AccessAll() {
						if node.Name == "高能与回看" && insideWindow(node.Bounds, size.w, size.h) {
							headings++
						}
					}
					if headings < 2 {
						t.Fatalf("popover heading missing: headings=%d", headings)
					}
					popupWidth := float32(0)
					for _, node := range tt.AccessAll() {
						if node.Role == ui.RolePopup {
							popupWidth = node.Bounds.W
							break
						}
					}
					if popupWidth <= 0 {
						t.Fatal("popover panel not found")
					}
					if dock && float32(size.w) < dockWidth(st)+theme.DefaultLayout.CompactStageMargin+theme.Space32 {
						if math.Abs(float64(popupWidth-theme.DefaultLayout.StagePopoverCompact)) > 1 {
							t.Fatalf("compact popover width = %.1f, want %.1f", popupWidth, theme.DefaultLayout.StagePopoverCompact)
						}
					} else if !dock {
						if math.Abs(float64(popupWidth-theme.DefaultLayout.StagePopoverWide)) > 1 {
							t.Fatalf("wide popover width = %.1f, want %.1f", popupWidth, theme.DefaultLayout.StagePopoverWide)
						}
					}
					assertNoUntracked(t, tt)
				})
			}
		}
	}
}

func insideWindow(r ui.Rect, w, h int) bool {
	return r.W > 0 && r.H > 0 && r.X >= -0.5 && r.Y >= -0.5 && r.X+r.W <= float32(w)+0.5 && r.Y+r.H <= float32(h)+0.5
}

func overlaps(a, b ui.Rect) bool {
	return a.X < b.X+b.W-0.5 && b.X < a.X+a.W-0.5 && a.Y < b.Y+b.H-0.5 && b.Y < a.Y+a.H-0.5
}

func TestControlMonitorUnchanged(t *testing.T) {
	var s live.Session
	control := s.ControlMonitor()
	if control.Marks != nil || control.History != nil || control.Plan != nil {
		t.Fatalf("ControlMonitor carried diagnostics: %+v", control)
	}
	if control.Direct || control.AppliedDelay != 0 {
		t.Fatalf("ControlMonitor zero state = %+v", control)
	}
	monitor := s.Monitor()
	events := s.Highlights()
	if len(monitor.Marks) != len(events) || len(monitor.Marks) != 0 {
		t.Fatalf("Monitor marks = %v, Highlights = %v", monitor.Marks, events)
	}
	if control.Direct != monitor.Direct || control.AppliedDelay != monitor.AppliedDelay {
		t.Fatalf("ControlMonitor %+v disagrees with Monitor %+v", control, monitor)
	}
	base := live.ProgramMonitor{NowMS: 100, AppliedDelay: 30, Marks: []live.ProgramMark{{ID: 1, Kind: live.HighlightClimax, PeakMS: 80, Exportable: true}}}
	same := base
	same.Marks = slices.Clone(base.Marks)
	if !sameMonitor(base, same) {
		t.Fatal("sameMonitor rejected identical marks")
	}
	changed := base
	changed.Marks = []live.ProgramMark{{ID: 2, Kind: live.HighlightClimax, PeakMS: 80, Exportable: true}}
	if sameMonitor(base, changed) {
		t.Fatal("sameMonitor ignored a Marks difference")
	}
}

func assertNoUntracked(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reactive reads: %v", u)
	}
}
