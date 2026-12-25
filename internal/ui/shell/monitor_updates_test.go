package shell

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// Repeated identical monitor snapshots must not allocate or copy the large
// Status values into a fresh slice on every tick.
func TestUpdateMonitorRepeatedSnapshotAllocs(t *testing.T) {
	ws := config.Default()
	ws.Casters = stageCastors()
	st := NewState(theme.DefaultSettings(), ws)
	statuses := make([]live.Status, len(ws.Casters))
	for i, c := range ws.Casters {
		statuses[i] = live.Status{ID: c.ID, Bytes: 8192, Tracking: align.StateLocked, Content: content.Match}
		statuses[i].Envelope[399] = float32(i + 1)
	}
	m := live.ProgramMonitor{AppliedDelay: 30, NowMS: 1000, Levels: [2]float64{-10, -11}}
	st.UpdateMonitor(statuses, m)

	allocs := testing.AllocsPerRun(200, func() {
		st.UpdateMonitor(statuses, m)
	})
	if allocs != 0 {
		t.Fatalf("repeated UpdateMonitor allocated %v objects, want 0", allocs)
	}
	if got := st.Status.Peek(); len(got) != len(statuses) || got[2].Envelope[399] != 3 {
		t.Fatalf("repeated snapshot changed stored status: %+v", got)
	}

	// The stored snapshot owns its values: mutating the caller's slice must
	// not leak into what the UI reads, and its own slice must not alias it.
	statuses[0].Bytes++
	statuses[0].Envelope[399] = 99
	got := st.Status.Peek()
	if got[0].Bytes != 8192 || got[0].Envelope[399] != 1 {
		t.Fatalf("snapshot aliased caller slice: %+v", got[0])
	}
	if &got[0] == &statuses[0] {
		t.Fatal("snapshot shares backing array with caller")
	}

	// A changed Envelope alone is still detected and replaced with owned
	// storage.
	statuses[0].Bytes = 8192
	statuses[0].Envelope[399] = 42
	st.UpdateMonitor(statuses, m)
	got = st.Status.Peek()
	if got[0].Envelope[399] != 42 {
		t.Fatalf("changed Envelope not stored: %v", got[0].Envelope[399])
	}
	statuses[0].Envelope[399] = 7
	if st.Status.Peek()[0].Envelope[399] != 42 {
		t.Fatal("changed snapshot aliased caller slice")
	}
}

// The cached active-room set must follow roster additions, removals, mutes
// and disables without changing the three-room fast path.
func TestUpdateMonitorTracksRosterChanges(t *testing.T) {
	ws := config.Default()
	ws.Casters = stageCastors()
	st := NewState(theme.DefaultSettings(), ws)
	makeStatuses := func(casters []config.Caster) []live.Status {
		statuses := make([]live.Status, len(casters))
		for i, c := range casters {
			statuses[i] = live.Status{ID: c.ID, Bytes: 1024 * (i + 1), Tracking: align.StateLocked}
		}
		return statuses
	}
	statuses := makeStatuses(ws.Casters)
	m := live.ProgramMonitor{AppliedDelay: 30, NowMS: 500}
	st.UpdateMonitor(statuses, m)

	allocs := testing.AllocsPerRun(100, func() { st.UpdateMonitor(statuses, m) })
	if allocs != 0 {
		t.Fatalf("three-room repeated tick allocated %v objects", allocs)
	}
	if got := st.Status.Peek(); len(got) != 3 || got[0].ID != "id-a" || got[2].ID != "id-c" {
		t.Fatalf("three-room snapshot = %+v", got)
	}

	// Adding a fourth active caster admits its status.
	ws.Casters = append(slices.Clone(ws.Casters), testCaster("id-d", "丁"))
	st.Workspace.Set(ws)
	four := makeStatuses(ws.Casters)
	st.UpdateMonitor(four, m)
	if got := st.Status.Peek(); len(got) != 4 || got[3].ID != "id-d" {
		t.Fatalf("added caster not admitted: %+v", got)
	}

	// Muting drops that caster's status and stays quiet on retries.
	ws.Casters = slices.Clone(ws.Casters)
	ws.Casters[1].Muted = true
	st.Workspace.Set(ws)
	st.UpdateMonitor(four, m)
	if got := st.Status.Peek(); len(got) != 3 || got[0].ID != "id-a" || got[1].ID != "id-c" || got[2].ID != "id-d" {
		t.Fatalf("muted caster retained: %+v", got)
	}
	allocs = testing.AllocsPerRun(100, func() { st.UpdateMonitor(four, m) })
	if allocs != 0 {
		t.Fatalf("tick after mute allocated %v objects", allocs)
	}

	// Removing (disabling) a caster filters a stale queued snapshot.
	ws.Casters[0].Enabled = false
	st.Workspace.Set(ws)
	st.UpdateMonitor(four, m)
	if got := st.Status.Peek(); len(got) != 2 || got[0].ID != "id-c" || got[1].ID != "id-d" {
		t.Fatalf("removed caster retained: %+v", got)
	}
	// An empty active roster clears statuses and zeroes the monitor.
	ws.Casters[2].Enabled = false
	ws.Casters[3].Enabled = false
	st.Workspace.Set(ws)
	st.UpdateMonitor(four, live.ProgramMonitor{AppliedDelay: 30, NowMS: 500})
	if got := st.Status.Peek(); len(got) != 0 {
		t.Fatalf("inactive roster kept statuses: %+v", got)
	}
	if mon := st.Monitor.Peek(); mon.NowMS != 0 || mon.AppliedDelay != 0 {
		t.Fatalf("inactive roster kept monitor: %+v", mon)
	}
}

func TestUpdateMonitorNonMatchState(t *testing.T) {
	ws := config.Default()
	ws.Casters = stageCastors()
	st := NewState(theme.DefaultSettings(), ws)
	statuses := []live.Status{{ID: "id-a", Content: content.NonMatch, Bytes: 100}}
	m := live.ProgramMonitor{Direct: true, AppliedDelay: 0}
	st.UpdateMonitor(statuses, m)
	if !ui.Untrack(st.nonMatchOnly) || st.exclusiveRoom.Get() != "id-a" {
		t.Fatalf("single non-match room not exclusive: %q", st.exclusiveRoom.Get())
	}
	if !st.Monitor.Peek().Direct {
		t.Fatalf("non-match monitor lost: %+v", st.Monitor.Peek())
	}
	allocs := testing.AllocsPerRun(100, func() { st.UpdateMonitor(statuses, m) })
	if allocs != 0 {
		t.Fatalf("repeated non-match tick allocated %v objects", allocs)
	}
	// A second live source ends exclusivity even if both are non-match.
	both := []live.Status{
		{ID: "id-a", Content: content.NonMatch, Bytes: 100},
		{ID: "id-b", Content: content.NonMatch, Bytes: 100},
	}
	st.UpdateMonitor(both, m)
	if ui.Untrack(st.nonMatchOnly) {
		t.Fatal("two non-match rooms stayed exclusive")
	}
	// Lost sources do not count as alive.
	st.UpdateMonitor([]live.Status{
		{ID: "id-a", Lost: true},
		{ID: "id-b", Content: content.NonMatch, Bytes: 100},
	}, m)
	if st.exclusiveRoom.Get() != "id-b" {
		t.Fatalf("lost source counted as alive: %q", st.exclusiveRoom.Get())
	}
	if p := ui.Untrack(st.computePhase); p != phaseAligning {
		t.Fatalf("phase = %v, want aligning while one source is lost and one has bytes", p)
	}
}

// The focus watch still wakes when a gate closes while a focus key stays held,
// even though idle ticks only subscribe to KeysDown.
func TestFocusWaitWakesWhenGateClosesWhileHeld(t *testing.T) {
	st, tt, _ := mountLiveStage(t, 1280, 800, false, stageCastors()...)
	defer tt.Close()
	fake := &fakeReplay{}
	hookReplay(t, st, fake, nil)

	st.setPopover(PopoverDelay)
	tt.Advance(50 * time.Millisecond)
	tt.KeyPress(0, ui.Key1)
	tt.Advance(50 * time.Millisecond)
	if st.TempFocus.Peek() != "" || len(fake.focusCalls) != 0 {
		t.Fatalf("focus engaged through an open popover: %q %v", st.TempFocus.Peek(), fake.focusCalls)
	}
	st.setPopover(PopoverNone)
	tt.Advance(50 * time.Millisecond)
	if st.TempFocus.Peek() != "id-a" {
		t.Fatalf("held key did not focus after gate closed: %q", st.TempFocus.Peek())
	}
	tt.KeyRelease(0, ui.Key1)
	tt.Advance(30 * time.Millisecond)
	if st.TempFocus.Peek() != "" {
		t.Fatalf("release left focus %q", st.TempFocus.Peek())
	}
	assertNoUntracked(t, tt)
}

// The appearance selector mirrors settings after a failed save rolls back in
// the same flush, without writing a signal from an owned effect scope.
func TestAppearanceRollbackWithoutOwnedWrites(t *testing.T) {
	ws := config.Default()
	st := NewState(theme.DefaultSettings(), ws)
	var failSave bool
	st.Save = func(next config.Workspace) error {
		if failSave {
			return errors.New("disk full")
		}
		return nil
	}
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	openSection(tt, Settings)
	click(t, tt, "浅色")
	tt.Advance(400 * time.Millisecond)
	if st.Theme.Settings.Peek().Appearance != theme.Daybreak {
		t.Fatalf("did not switch to Daybreak: %+v", st.Theme.Settings.Peek())
	}
	before := len(tt.OwnedWrites())
	failSave = true
	click(t, tt, "深色")
	tt.Advance(400 * time.Millisecond)
	if st.Theme.Settings.Peek().Appearance != theme.Daybreak {
		t.Fatalf("failed save did not roll back: %+v", st.Theme.Settings.Peek())
	}
	if got := tt.OwnedWrites(); len(got) != before {
		t.Fatalf("appearance rollback wrote in an owned scope: %v", got[before:])
	}
	// The segmented control rolled back with Settings: choosing dark now works.
	failSave = false
	click(t, tt, "深色")
	tt.Advance(400 * time.Millisecond)
	if st.Theme.Settings.Peek().Appearance != theme.Starfield {
		t.Fatalf("selector did not recover after rollback: %+v", st.Theme.Settings.Peek())
	}
	if got := tt.OwnedWrites(); len(got) != before {
		t.Fatalf("appearance toggle wrote in an owned scope: %v", got[before:])
	}
}
