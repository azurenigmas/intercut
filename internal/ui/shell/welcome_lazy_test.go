package shell

import (
	"testing"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestInitialGuideContentBeforeAdvance(t *testing.T) {
	roster, err := LoadRoster("")
	if err != nil {
		t.Fatal(err)
	}
	st := NewState(theme.DefaultSettings(), config.Default())
	st.SilentMode = true
	st.SetRoster(roster)
	st.StartGuideIfNeeded()
	if st.guide.Peek() != 0 {
		t.Fatalf("expected initial guide step 0, got %d", st.guide.Peek())
	}

	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: false})
	defer tt.Close()

	// Without calling Advance, the very first mounted frame must show the guide.
	for _, want := range []string{"01 / 08", guideSteps[0].title, guideSteps[0].prompt, "跳过", "下一步"} {
		if !tt.HasText(want) {
			t.Fatalf("missing initial guide text %q before Advance; got %v", want, tt.Texts())
		}
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}
