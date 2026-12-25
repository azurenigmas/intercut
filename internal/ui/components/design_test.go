package components

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestGlassClarityClamped(t *testing.T) {
	for _, tc := range []struct{ in, want float32 }{{-0.2, 0}, {0, 0}, {0.18, 0.18}, {0.25, 0.25}, {1, 1}, {1.5, 1}} {
		if got := clampClarity(tc.in); got != tc.want {
			t.Fatalf("clampClarity(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestStagePopoverAndHighlightRow renders the stage popover panel with
// highlight rows in its own Tester at every supported UI font size: no
// untracked reactive reads, the row shows its label, evidence and age, one
// click on “导出” fires OnExport once, and Busy disables it.
func TestStagePopoverAndHighlightRow(t *testing.T) {
	for _, size := range []float32{12, 14, 20} {
		cfg := theme.DefaultSettings()
		cfg.UIFontSize = size
		st := theme.NewStore(cfg)
		busy := ui.NewSignal(false)
		exports := 0
		tt := ui.NewTesterWith(func() {
			st.Bind(ui.Current())
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space24)).Children(func() {
				StagePopoverPanel(ui.Column(), st, func() float32 { return theme.DefaultLayout.StagePopoverWide }).Children(func() {
					HighlightRow(st, HighlightRowOptions{
						Label:    "高能爆发",
						Evidence: "团战爆发",
						Age:      "12 秒前",
						Busy:     func() bool { return busy.Get() },
						OnExport: func() { exports++ },
					})
				})
				StagePopoverPanel(ui.Column(), st, func() float32 { return theme.DefaultLayout.StagePopoverCompact }).Children(func() {
					HighlightRow(st, HighlightRowOptions{
						Label:    "毒奶反转",
						Evidence: "预测落空",
						Age:      "48 秒前",
					})
				})
			})
		}, 480, 420, ui.TesterOptions{ReduceMotion: true})
		tt.Advance(time.Second)
		for _, want := range []string{"高能爆发", "团战爆发 · 12 秒前", "导出", "毒奶反转", "预测落空 · 48 秒前"} {
			if !tt.HasText(want) {
				t.Fatalf("font %.0f missing %q in %q", size, want, tt.Texts())
			}
		}
		if err := tt.Click("导出"); err != nil {
			t.Fatalf("font %.0f export click: %v", size, err)
		}
		if exports != 1 {
			t.Fatalf("font %.0f exports = %d after one click, want 1", size, exports)
		}
		busy.Set(true)
		tt.Advance(time.Second)
		if err := tt.Click("导出"); err != nil {
			t.Logf("font %.0f busy export click refused: %v", size, err)
		}
		if exports != 1 {
			t.Fatalf("font %.0f busy export fired: %d", size, exports)
		}
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("font %.0f untracked reads: %v", size, u)
		}
	}
}
