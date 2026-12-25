package theme

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestResolveAppearancesAndAccents(t *testing.T) {
	for _, app := range []Appearance{Starfield, Daybreak} {
		wantDark := app == Starfield
		accents := make(map[s.Color]bool, len(AllAccents))
		for _, acc := range AllAccents {
			p := Resolve(app, acc)
			if p.Dark != wantDark || p.Appearance != app {
				t.Fatalf("appearance %v resolved to dark=%v app=%v", app, p.Dark, p.Appearance)
			}
			if p.Surface.Background == p.Text.Default {
				t.Fatalf("background and text must differ for %v/%v", app, acc)
			}
			// Verify WCAG AA readability on primary surfaces, muted text, and accent buttons.
			for name, bg := range map[string]s.Color{
				"bg":       p.Surface.Background,
				"elevated": p.Surface.Elevated,
				"inset":    p.Surface.Inset,
			} {
				if c := contrastRatio(p.Text.Default, bg); c < 7.0 {
					t.Errorf("%v/%s primary text contrast on %s = %.2f (<7.0)", app, acc.Label(), name, c)
				}
				if c := contrastRatio(p.Text.Heading, bg); c < 7.0 {
					t.Errorf("%v/%s heading text contrast on %s = %.2f (<7.0)", app, acc.Label(), name, c)
				}
				if c := contrastRatio(p.Text.Muted, bg); c < 4.5 {
					t.Errorf("%v/%s muted text contrast on %s = %.2f (<4.5)", app, acc.Label(), name, c)
				}
			}
			if c := contrastRatio(p.Accent.OnAccent, p.Accent.Foreground); c < 4.5 {
				t.Errorf("%v/%s OnAccent contrast = %.2f (<4.5)", app, acc.Label(), c)
			}
			if c := contrastRatio(p.Text.OnInverse, p.Surface.Inverse); c < 7.0 {
				t.Errorf("%v/%s OnInverse contrast = %.2f (<7.0)", app, acc.Label(), c)
			}
			if c := contrastRatio(p.Accent.Foreground, p.Surface.Background); c < 4.5 {
				t.Errorf("%v/%s Accent.Foreground on Background contrast = %.2f (<4.5)", app, acc.Label(), c)
			}
			accents[p.Accent.Foreground] = true
			cfg := Settings{Appearance: app, Accent: acc, UIFontSize: DefaultUIFontSize}
			if cfg.Normalized().Appearance != app {
				t.Fatalf("appearance %v was altered by Normalized", app)
			}
			mt := cfg.MyGoTheme()
			if mt.Dark != wantDark {
				t.Fatalf("MyGoTheme.Dark = %v, want %v", mt.Dark, wantDark)
			}
			if mt.FontSize != DefaultUIFontSize {
				t.Fatalf("unexpected FontSize: %v", mt.FontSize)
			}
			if len(cfg.HexBackground()) != 7 || cfg.HexBackground()[0] != '#' {
				t.Fatalf("invalid HexBackground: %q", cfg.HexBackground())
			}
		}
		if len(accents) != len(AllAccents) {
			t.Fatalf("%v: semantic foreground must vary across all %d accent families, got %d unique colors", app, len(AllAccents), len(accents))
		}
	}
	if got := (Settings{Appearance: 0}).Normalized().Appearance; got != Starfield {
		t.Fatalf("zero appearance normalized to %v, want Starfield", got)
	}
}

func TestStageTextOverVideo(t *testing.T) {
	for _, app := range []Appearance{Starfield, Daybreak} {
		for _, acc := range AllAccents {
			p := Resolve(app, acc)
			v := p.Stage
			for _, video := range []s.Color{s.Hex("#000000"), s.Hex("#808080"), s.Hex("#ffffff")} {
				for _, tint := range []float32{StageGlassTint, StageControlTint} {
					panel := v.Panel.Alpha(tint).Over(video)
					for _, field := range []s.Color{panel, v.Track.Over(panel), v.Card.Over(panel), v.Selected.Over(panel)} {
						if c := contrastRatio(v.Text.Over(field), field); c < 4.5 {
							t.Errorf("%v/%s primary text contrast %.2f at tint %.2f over %v", app, acc.Label(), c, tint, video)
						}
					}
					if tint == StageGlassTint {
						field := v.Track.Over(panel)
						if c := contrastRatio(v.Muted, field); c < 4.5 {
							t.Errorf("%v/%s muted text contrast %.2f at tint %.2f over %v", app, acc.Label(), c, tint, video)
						}
					}
				}
			}
			if v.Canvas != p.Surface.VideoWell || relLuminance(v.Canvas) > .03 {
				t.Fatalf("%v/%s video well is not dark", app, acc.Label())
			}
			field := v.Card.Over(v.Panel)
			if contrastRatio(v.Text.Over(field), field) < 4.5 {
				t.Fatalf("roster contrast in %v/%s", app, acc.Label())
			}
			if c := contrastRatio(v.Muted, field); c < 4.5 {
				t.Errorf("%v/%s muted text contrast on stage card = %.2f (<4.5)", app, acc.Label(), c)
			}
		}
	}
}

func TestDaybreakReadabilityMatrix(t *testing.T) {
	for _, acc := range AllAccents {
		p := Resolve(Daybreak, acc)

		// Extra primary surfaces beyond bg/elevated/inset.
		for name, bg := range map[string]s.Color{
			"stage": p.Surface.Stage,
			"edge":  p.Surface.VignetteEdge,
		} {
			if c := contrastRatio(p.Text.Default, bg); c < 7.0 {
				t.Errorf("%s primary text contrast on %s = %.2f (<7.0)", acc.Label(), name, c)
			}
			if c := contrastRatio(p.Text.Heading, bg); c < 7.0 {
				t.Errorf("%s heading text contrast on %s = %.2f (<7.0)", acc.Label(), name, c)
			}
			if c := contrastRatio(p.Text.Muted, bg); c < 4.5 {
				t.Errorf("%s muted text contrast on %s = %.2f (<4.5)", acc.Label(), name, c)
			}
		}

		// All 4 semantic status badges + accent badge + neutral badge.
		type badgeCheck struct {
			name string
			bg   s.Color
			edge s.Color
			fg   s.Color
		}
		badges := []badgeCheck{
			{"info", p.Status.Info.Background, p.Status.Info.Border, p.Status.Info.Foreground},
			{"warning", p.Status.Warning.Background, p.Status.Warning.Border, p.Status.Warning.Foreground},
			{"success", p.Status.Success.Background, p.Status.Success.Border, p.Status.Success.Foreground},
			{"danger", p.Status.Danger.Background, p.Status.Danger.Border, p.Status.Danger.Foreground},
			{"accent", p.Accent.Muted, p.Accent.Foreground.Alpha(0.45), p.Accent.Foreground},
			{"neutral", p.Surface.Inset, p.Border.Default, p.Text.Muted},
		}
		for _, b := range badges {
			if c := contrastRatio(b.fg, b.bg); c < 4.5 {
				t.Errorf("%s badge %s fg/bg contrast = %.2f (<4.5)", acc.Label(), b.name, c)
			}
			if c := contrastRatio(b.fg, p.Surface.Elevated); c < 4.5 {
				t.Errorf("%s badge %s fg/elevated contrast = %.2f (<4.5)", acc.Label(), b.name, c)
			}
			edgeOver := b.edge.Over(b.bg)
			if c := contrastRatio(edgeOver, b.bg); c < 1.15 {
				t.Errorf("%s badge %s border barely separates from bg (%.2f)", acc.Label(), b.name, c)
			}
		}
		if p.Status.Info.Border.A != uint8(math.Round(0.85*255)) {
			t.Errorf("%s Daybreak status border alpha = %d, want ~217 (0.85)", acc.Label(), p.Status.Info.Border.A)
		}

		// Segmented / GlassSegmented track and selected pills.
		track := p.Text.Heading.Alpha(0.06).Over(p.Surface.Inset)
		if c := contrastRatio(p.Text.Muted, track); c < 4.5 {
			t.Errorf("%s segmented muted text on track = %.2f (<4.5)", acc.Label(), c)
		}
		if c := contrastRatio(p.Text.Heading, p.Surface.Elevated); c < 7.0 {
			t.Errorf("%s segmented active text on elevated = %.2f (<7.0)", acc.Label(), c)
		}
		if c := contrastRatio(p.Accent.Foreground, p.Surface.Elevated); c < 4.5 {
			t.Errorf("%s segmented active count on elevated = %.2f (<4.5)", acc.Label(), c)
		}
		if c := contrastRatio(p.Accent.Foreground.Alpha(0.45).Over(p.Surface.Elevated), p.Surface.Elevated); c < 1.3 {
			t.Errorf("%s segmented active accent border contrast = %.2f (<1.3)", acc.Label(), c)
		}
		if c := contrastRatio(p.Text.Heading, p.Stage.Highlight); c < 7.0 {
			t.Errorf("%s stage segmented active text on highlight = %.2f (<7.0)", acc.Label(), c)
		}
		if c := contrastRatio(p.Accent.Foreground, p.Stage.Highlight); c < 4.5 {
			t.Errorf("%s stage segmented active count on highlight = %.2f (<4.5)", acc.Label(), c)
		}

		// Switch off track vs background, elevated card, and off thumb.
		swOff := p.Border.Strong.Mix(p.Text.Muted, 0.45)
		if c := contrastRatio(p.Surface.Elevated, swOff); c < 2.2 {
			t.Errorf("%s switch off thumb/track contrast = %.2f (<2.2)", acc.Label(), c)
		}
		if c := contrastRatio(p.Surface.Background, swOff); c < 1.9 {
			t.Errorf("%s switch off track/background contrast = %.2f (<1.9)", acc.Label(), c)
		}

		// Timeline future background and all 6 broadcaster segment fills.
		futureBg := p.Stage.Track.Over(p.Stage.Panel)
		if c := contrastRatio(p.Text.Heading, futureBg); c < 4.5 {
			t.Errorf("%s timeline heading on future bg = %.2f (<4.5)", acc.Label(), c)
		}
		for i, fam := range p.Families {
			seg := fam.Muted.Alpha(0.94).Over(p.Stage.Panel)
			if c := contrastRatio(p.Text.Heading, seg); c < 4.5 {
				t.Errorf("%s timeline heading on family[%d] muted(.94)/panel = %.2f (<4.5)", acc.Label(), i, c)
			}
			segFuture := fam.Muted.Alpha(0.94).Over(futureBg)
			if c := contrastRatio(p.Text.Heading, segFuture); c < 4.5 {
				t.Errorf("%s timeline heading on family[%d] muted(.94)/future = %.2f (<4.5)", acc.Label(), i, c)
			}
		}

		// Stage panel muted text (disabled labels / defeated team names in Daybreak).
		if c := contrastRatio(p.Stage.Muted, p.Stage.Panel); c < 4.5 {
			t.Errorf("%s stage muted text on stage panel = %.2f (<4.5)", acc.Label(), c)
		}
	}

	// Starfield status border alpha must stay unchanged (0.55).
	dark := Resolve(Starfield, Halo)
	if dark.Status.Info.Border.A != uint8(math.Round(0.55*255)) {
		t.Fatalf("Starfield status border alpha changed: %d", dark.Status.Info.Border.A)
	}
}

func TestStageNativeThemeSolidTooltipInDaybreak(t *testing.T) {
	for _, acc := range AllAccents {
		cfg := Settings{Appearance: Daybreak, Accent: acc, UIFontSize: DefaultUIFontSize}
		store := NewStore(cfg)
		stage := store.ForStage()
		basePal := Resolve(Daybreak, acc)
		stagePal := stage.Palette.Get()

		// Stage palette tokens remain untouched for stage controls.
		if stagePal.Surface.Inverse != stagePal.Stage.Selected || stagePal.Text.OnInverse != stagePal.Stage.Text {
			t.Fatalf("%s ForStage palette inverse tokens altered", acc.Label())
		}
		// MyGo NativeTheme (tooltips / toasts) must use solid base inverse colors.
		nt := stage.NativeTheme()
		if nt.Inverse != basePal.Surface.Inverse || nt.Inverse.A != 255 {
			t.Fatalf("%s stage NativeTheme.Inverse = %+v, want solid %+v", acc.Label(), nt.Inverse, basePal.Surface.Inverse)
		}
		if nt.InverseText != basePal.Text.OnInverse || nt.InverseText.A != 255 {
			t.Fatalf("%s stage NativeTheme.InverseText = %+v, want solid %+v", acc.Label(), nt.InverseText, basePal.Text.OnInverse)
		}
		if c := contrastRatio(nt.InverseText, nt.Inverse); c < 7.0 {
			t.Errorf("%s stage NativeTheme tooltip contrast = %.2f (<7.0)", acc.Label(), c)
		}
	}

	// Dark stage NativeTheme keeps existing mapping unchanged.
	darkStore := NewStore(Settings{Appearance: Starfield, Accent: Halo, UIFontSize: DefaultUIFontSize})
	darkStage := darkStore.ForStage()
	dp := darkStage.Palette.Get()
	dnt := darkStage.NativeTheme()
	if dnt.Inverse != dp.Surface.Inverse || dnt.InverseText != dp.Text.OnInverse {
		t.Fatalf("dark stage NativeTheme inverse changed: got (%+v, %+v), want (%+v, %+v)", dnt.Inverse, dnt.InverseText, dp.Surface.Inverse, dp.Text.OnInverse)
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

// TestConcentricRadiusMatrix pins the nested radius rule across the whole UI
// scale: the result is max(4k, outer-padding) and always stays between the
// 4 DIP floor and the outer radius, so a nested shape can never exceed its
// container or collapse into a hard corner.
func TestConcentricRadiusMatrix(t *testing.T) {
	for size := 12; size <= 20; size++ {
		fontSize := float32(size)
		k := fontSize / DefaultUIFontSize
		m := DefaultControls.Scaled(fontSize)
		if m.Scale != k {
			t.Fatalf("Scale(%.0f) = %.4f, want %.4f", fontSize, m.Scale, k)
		}
		for _, outerBase := range []float32{12, 18, 21} {
			outer := outerBase * k
			for _, padBase := range []float32{0, 4, 6, 8, 12, 16, 24} {
				padding := padBase * k
				got := m.Concentric(outer, padding)
				want := max(4*k, outer-padding)
				if math.Abs(float64(got-want)) > 1e-4 {
					t.Fatalf("font %.0f k %.3f Concentric(%.2f, %.2f) = %.4f, want %.4f", fontSize, k, outer, padding, got, want)
				}
				if got < 4*k-1e-4 || got > outer+1e-4 {
					t.Fatalf("font %.0f Concentric(%.2f, %.2f) = %.4f outside [%.2f, %.2f]", fontSize, outer, padding, got, 4*k, outer)
				}
			}
		}
	}
	base := DefaultControls.Scaled(DefaultUIFontSize)
	want := base.Concentric(base.Radius, (Space02+Rim)*1)
	if base.InnerRadius != want {
		t.Fatalf("InnerRadius = %.2f, want Concentric(Radius, Space02+Rim) = %.2f", base.InnerRadius, want)
	}
}
