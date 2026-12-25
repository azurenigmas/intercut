package shell

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// Include software rasterization at 250% desktop scale. This measures the
// fallback path before D3D is ready, without Win32 creation or presentation.
func BenchmarkSoftwareFirstFrame(b *testing.B) {
	for _, tc := range []struct {
		name  string
		guide bool
	}{{"Home", false}, {"Guide", true}} {
		b.Run(tc.name, func(b *testing.B) {
			roster, err := LoadRoster("")
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				st := NewState(theme.DefaultSettings(), config.Default())
				st.SilentMode = true
				st.MarkNativeWindow()
				st.SetRoster(roster)
				if tc.guide {
					st.StartGuideIfNeeded()
				}
				ui.Render(func() { View(st) }, 1104, 720, 2.5)
			}
		})
	}
}

// Exercise a live stage without a decoder, network, or audio device.
func BenchmarkStageMonitor(b *testing.B) {
	for _, tc := range []struct {
		name    string
		changes bool
	}{{"Repeated", false}, {"Changed", true}} {
		b.Run(tc.name, func(b *testing.B) {
			ws := config.Default()
			ws.Casters = stageCastors()
			st := NewState(theme.DefaultSettings(), ws)
			st.SilentMode = true
			tt := ui.NewTester(func() { View(st) }, 1280, 800)
			defer tt.Close()
			st.setPage(Stage)
			st.hasPicture.Set(true)
			st.PlayingSource.Set(ws.Casters[0].ID)
			svc := &fakeReplay{}
			st.Replay = func() ReplayService { return svc }
			statuses := make([]live.Status, len(ws.Casters))
			for i, c := range ws.Casters {
				statuses[i] = live.Status{ID: c.ID, Bytes: 8192, Tracking: align.StateLocked}
			}
			m := live.ProgramMonitor{AppliedDelay: 30, NowMS: 1000}
			st.UpdateMonitor(statuses, m)
			tt.Advance(time.Second)
			if ui.Untrack(st.phase) != phaseLive {
				b.Fatal("expected a live stage")
			}
			before := tt.Stats()
			b.ReportAllocs()
			for b.Loop() {
				if tc.changes {
					statuses[0].Bytes += 1024
					m.NowMS += 250
				}
				st.UpdateMonitor(statuses, m)
				tt.Frame()
			}
			b.ReportMetric(float64(tt.Stats().Painted-before.Painted)/float64(b.N), "paint/op")
		})
	}
}

// Each iteration includes opening the page, its transition and the return home.
func BenchmarkPageRoundTrip(b *testing.B) {
	for _, tc := range []struct {
		name string
		p    Page
	}{{"Settings", Settings}, {"Library", Preferences}, {"Stage", Stage}} {
		b.Run(tc.name, func(b *testing.B) {
			st := NewState(theme.DefaultSettings(), config.Default())
			roster, err := LoadRoster("")
			if err != nil {
				b.Fatal(err)
			}
			st.SetRoster(roster)
			st.SilentMode = true
			tt := ui.NewTester(func() { View(st) }, 1280, 800)
			defer tt.Close()
			tt.Advance(time.Second)
			b.ReportAllocs()
			for b.Loop() {
				st.setPage(tc.p)
				tt.Advance(650 * time.Millisecond)
				st.setPage(Home)
				tt.Advance(650 * time.Millisecond)
			}
		})
	}
}
