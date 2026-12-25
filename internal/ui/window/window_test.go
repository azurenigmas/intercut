package window

import (
	"testing"

	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo"
)

func TestWindowButtonsThemeFollowsLiveVideo(t *testing.T) {
	cases := []struct {
		name string
		app  theme.Appearance
		live bool
		want mygo.ThemeSource
	}{
		{"daybreak-nonlive", theme.Daybreak, false, mygo.ThemeLight},
		{"daybreak-live", theme.Daybreak, true, mygo.ThemeDark},
		{"starfield-nonlive", theme.Starfield, false, mygo.ThemeDark},
		{"starfield-live", theme.Starfield, true, mygo.ThemeDark},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := theme.Settings{Appearance: tc.app, Accent: theme.Halo, UIFontSize: theme.DefaultUIFontSize}
			if got := windowButtonsTheme(cfg, tc.live); got != tc.want {
				t.Fatalf("windowButtonsTheme(%v, live=%v) = %q, want %q", tc.app, tc.live, got, tc.want)
			}
		})
	}
}
