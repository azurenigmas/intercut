package shell

import (
	"crypto/sha256"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// Measures repeated UI mount and first paint in MyGo Tester, excluding OS presentation.
func BenchmarkFirstFrame(b *testing.B) {
	for _, guide := range []bool{false, true} {
		name := "Home"
		if guide {
			name = "Guide"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				roster, err := LoadRoster("")
				if err != nil {
					b.Fatal(err)
				}
				st := NewState(theme.DefaultSettings(), config.Default())
				st.SetRoster(roster)
				if guide {
					st.StartGuideIfNeeded()
				}
				tt := ui.NewTester(func() { View(st) }, 1280, 800)
				tt.Close()
			}
		})
	}
}

// Compare hashes only on the same host, fonts, and MyGo build.
func TestFrameProfile(t *testing.T) {
	if os.Getenv("INTERCUT_FRAME_PROFILE") != "1" {
		t.Skip("set INTERCUT_FRAME_PROFILE=1 to capture paint counters and RGBA hashes")
	}
	for _, width := range []float32{1280, 640} {
		st := NewState(theme.DefaultSettings(), config.Default())
		roster, err := LoadRoster("")
		if err != nil {
			t.Fatal(err)
		}
		st.SetRoster(roster)
		h := float32(800)
		if width == 640 {
			h = 500
		}
		st.ViewportWidth.Set(int(width))
		st.ViewportHeight.Set(int(h))
		tt := ui.NewTester(func() { View(st) }, width, h)
		prev := ui.Stats{}
		record := func(label string) {
			s := tt.Stats()
			// Bindings are process-wide, so only report differences inside this tester.
			if label == "mount" {
				prev.Bindings = s.Bindings
			}
			t.Logf("%g %s %x painted=%d measured=%d bindingsDelta=%d", width, label, sha256.Sum256(tt.Image().Pix), s.Painted-prev.Painted, s.Measured-prev.Measured, s.Bindings-prev.Bindings)
			prev = s
		}
		record("mount")
		tt.Advance(390 * time.Millisecond)
		record("ink")
		tt.Advance(time.Second)
		record("home")
		for _, page := range []Page{Settings, Preferences, About, Stage} {
			pageName := [...]string{Settings: "settings", Preferences: "preferences", About: "about", Stage: "stage"}[page]
			st.setPage(page)
			tt.Advance(160 * time.Millisecond)
			record(pageName + "-opening")
			tt.Advance(time.Second)
			record(pageName + "-open")
			if page != Stage {
				st.setPage(Home)
				tt.Advance(time.Second)
				record(pageName + "-return")
			}
		}
		_, err = st.add(platform.RoomInputs("https://www.huya.com/660000"), nil)
		if err != nil {
			t.Fatal(err)
		}
		status := []live.Status{{ID: st.Workspace.Peek().Casters[0].ID, Bytes: 123}}
		st.UpdateMonitor(status, live.ProgramMonitor{})
		tt.Advance(time.Second)
		record("waiting")
		for i := 0; i < 20; i++ {
			st.UpdateMonitor(status, live.ProgramMonitor{})
			tt.Frame()
		}
		record("repeat")
		st.startTrial(0)
		tt.Advance(time.Second)
		record("guide")
		tt.Close()
	}
}

func TestMonitorInvalidation(t *testing.T) {
	st := NewState(theme.DefaultSettings(), config.Default())
	if _, err := st.add(platform.RoomInputs("https://www.huya.com/660000"), nil); err != nil {
		t.Fatal(err)
	}
	id := st.Workspace.Peek().Casters[0].ID
	statuses := []live.Status{{ID: id, Bytes: 123}}
	m := live.ProgramMonitor{NowMS: 100, History: []live.ProgramSpan{{Source: id, Text: "a"}}, Plan: []live.ProgramSpan{{Source: id, Start: 150}}}
	st.UpdateMonitor(statuses, m)
	var statusRuns, monitorRuns, phaseRuns int
	tt := ui.NewTester(func() {
		ui.Effect(func() { st.Status.Get(); statusRuns++ })
		ui.Effect(func() { st.Monitor.Get(); monitorRuns++ })
		ui.Effect(func() { st.phase(); phaseRuns++ })
	}, 640, 500)
	defer tt.Close()
	check := func(a, b, c int) {
		t.Helper()
		st.UpdateMonitor(statuses, m)
		tt.Frame()
		if statusRuns != a || monitorRuns != b || phaseRuns != c {
			t.Fatalf("status/monitor/phase runs %d/%d/%d, want %d/%d/%d", statusRuns, monitorRuns, phaseRuns, a, b, c)
		}
	}
	m.History = slices.Clone(m.History)
	m.Plan = slices.Clone(m.Plan)
	check(1, 1, 1)
	statuses[0].Bytes++
	m.History[0].Text = "b"
	check(2, 2, 1)
	m.Plan = slices.Clone(m.Plan)
	m.Plan[0].Start++
	statuses[0].Lost = true
	check(3, 3, 2)
	m.Levels[0] = -12
	check(3, 4, 2)
	m.NowMS++
	check(3, 5, 2)
}

func TestRosterCacheIsolation(t *testing.T) {
	a, err := LoadRoster("")
	if err != nil || len(a) < 2 {
		t.Fatal(err, len(a))
	}
	name := a[0].Name
	a[0].Name = "changed"
	b, err := LoadRoster("")
	if err != nil || len(b) == 0 || b[0].Name != name {
		t.Fatal("shared mutable roster", err)
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SetRoster(a[:1])
	if st.systemRooms()[0].Name != a[0].Name {
		t.Fatal("first roster missing")
	}
	st.SetRoster(b)
	if st.systemRooms()[0].Name != name {
		t.Fatal("stale roster")
	}
}
