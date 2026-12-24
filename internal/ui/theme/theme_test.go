package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestResolveDarkThemeAndAccents(t *testing.T) {
	accents := make(map[s.Color]bool, len(AllAccents))
	for _, app := range []Appearance{Starfield, Daybreak} {
		for _, acc := range AllAccents {
			p := Resolve(app, acc)
			if !p.Dark || p.Appearance != Starfield {
				t.Fatalf("appearance %v did not resolve to Starfield", app)
			}
			if p.Surface.Background == p.Text.Default {
				t.Fatalf("background and text must differ for %v/%v", app, acc)
			}
			if app == Starfield {
				accents[p.Accent.Foreground] = true
			}
			cfg := Settings{Appearance: app, Accent: acc, UIFontSize: DefaultUIFontSize}
			if cfg.Normalized().Appearance != Starfield {
				t.Fatal("legacy appearance was not normalized")
			}
			mt := cfg.MyGoTheme()
			if mt.FontSize != DefaultUIFontSize {
				t.Fatalf("unexpected FontSize: %v", mt.FontSize)
			}
			if len(cfg.HexBackground()) != 7 || cfg.HexBackground()[0] != '#' {
				t.Fatalf("invalid HexBackground: %q", cfg.HexBackground())
			}
		}
	}
	if len(accents) != len(AllAccents) {
		t.Fatalf("semantic foreground must vary across all %d accent families, got %d unique colors", len(AllAccents), len(accents))
	}
}

func TestStageTextOverVideo(t *testing.T) {
	for _, acc := range AllAccents {
		p := Resolve(Starfield, acc)
		v := p.Stage
		for _, video := range []s.Color{s.Hex("#000000"), s.Hex("#ffffff")} {
			for _, tint := range []float32{StageGlassTint, StageControlTint} {
				panel := v.Panel.Alpha(tint).Over(video)
				for _, field := range []s.Color{panel, v.Track.Over(panel), v.Selected.Over(panel)} {
					if c := contrastRatio(v.Text.Over(field), field); c < 4.5 {
						t.Errorf("%s primary text contrast %.2f at tint %.2f over %v", acc.Label(), c, tint, video)
					}
				}
				if tint == StageGlassTint {
					field := v.Track.Over(panel)
					if c := contrastRatio(v.Muted, field); c < 4.5 {
						t.Errorf("%s input placeholder contrast %.2f at tint %.2f over %v", acc.Label(), c, tint, video)
					}
				}
			}
		}
		if v.Canvas != p.Surface.VideoWell || relLuminance(v.Canvas) > .03 {
			t.Fatalf("%s video well is not dark", acc.Label())
		}
		field := v.Card.Over(v.Panel)
		if contrastRatio(v.Text.Over(field), field) < 4.5 {
			t.Fatalf("roster contrast in %s", acc.Label())
		}
	}
}

func TestMetricsScalingMonotonic(t *testing.T) {
	small := DefaultControls.Scaled(MinUIFontSize)
	base := DefaultControls.Scaled(DefaultUIFontSize)
	large := DefaultControls.Scaled(16)
	if !(small.Height < base.Height && base.Height < large.Height) {
		t.Fatalf("control height did not scale monotonically: %.2f < %.2f < %.2f", small.Height, base.Height, large.Height)
	}
	if !(TextCaption.Size(MinUIFontSize) < TextCaption.Size(DefaultUIFontSize) && TextCaption.Size(DefaultUIFontSize) < TextCaption.Size(16)) {
		t.Fatal("text caption size did not scale monotonically")
	}
}

func TestLayeredRadiiSpacingAndConcentric(t *testing.T) {
	base := DefaultControls
	if got := base.ButtonRadius(base.Height); got != base.Radius {
		t.Fatalf("reference button radius = %.2f, want %.2f", got, base.Radius)
	}
	if got := base.ButtonRadius(base.InlineHeight); !(got > 0 && got < base.Radius) {
		t.Fatalf("compact button radius %.2f should be smaller than %.2f", got, base.Radius)
	}
	if base.PillRadius != base.Height/2 {
		t.Fatalf("pill radius %.2f is not half height %.2f", base.PillRadius, base.Height)
	}
	large := base.Scaled(16)
	if large.Radius <= base.Radius || large.Radius > 14 {
		t.Fatalf("large control radius %.2f outside layered 12-14 range", large.Radius)
	}
	if got := large.ButtonRadius(large.Height); got < 13 || got > 14.5 {
		t.Fatalf("large button radius %.2f not approx 12-14", got)
	}
	if large.DockRadius != large.Height/2+(Space04+Rim)*large.Scale {
		t.Fatalf("dock capsule radius is not a full capsule: %.2f", large.DockRadius)
	}
	if !(large.Space(Space12) > base.Space(Space12)) {
		t.Fatal("spacing did not scale with typography")
	}
	if got := base.Concentric(18, 6); got != 12 {
		t.Fatalf("concentric radius = %.2f, want 12", got)
	}
	if got := large.Concentric(18*large.Scale, 6*large.Scale); got <= 12+0.1 {
		t.Fatalf("concentric radius did not scale: %.2f", got)
	}
}
