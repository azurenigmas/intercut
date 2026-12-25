package shell

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBackdropBitmapSizeBounds(t *testing.T) {
	for _, r := range []ui.Rect{
		{W: 1280, H: 800},
		{W: 640, H: 500},
		{W: 1000, H: 1000},
		{W: 1, H: 100000},
		{W: 100000, H: 1},
		{},
	} {
		w, h := backdropBitmapSize(r)
		if w < 1 || h < 1 || w > backdropBitmapSide || h > backdropBitmapSide || w*h > backdropBitmapSide*backdropBitmapSide {
			t.Errorf("backdropBitmapSize(%v) = %dx%d, want bounded by %d", r, w, h, backdropBitmapSide)
		}
	}
}

func TestSceneBackdropCPUOklabFidelity(t *testing.T) {
	for _, appearance := range []theme.Appearance{theme.Starfield, theme.Daybreak} {
		name := "Starfield"
		if appearance == theme.Daybreak {
			name = "Daybreak"
		}
		t.Run(name, func(t *testing.T) {
			settings := theme.DefaultSettings()
			settings.Appearance = appearance
			st := NewState(settings, config.Default())
			tt := ui.NewTester(func() { sceneBackdrop(st, false) }, 1280, 800)
			defer tt.Close()
			tt.SetScale(2.5)
			got := tt.Image()
			pal := st.Theme.Palette.Get()
			ref := ui.RenderDraw(1280, 800, 2.5, func(p *ui.Painter, r ui.Rect) {
				p.FillRadialGradient(r, ui.RadialGradient{
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: pal.Surface.Stage, At: 0},
						{Color: pal.Surface.VignetteEdge, At: 1},
					},
				}, 0)
			})
			if got.Bounds().Size() != ref.Bounds().Size() {
				t.Fatalf("size %v, want %v", got.Bounds().Size(), ref.Bounds().Size())
			}
			var sum, mx float64
			n := 0
			for i := 0; i < len(ref.Pix); i += 4 {
				for c := 0; c < 3; c++ {
					d := math.Abs(float64(got.Pix[i+c]) - float64(ref.Pix[i+c]))
					sum += d
					if d > mx {
						mx = d
					}
					n++
				}
			}
			mean := sum / float64(n)
			if mx > 2 || mean > 0.1 {
				t.Fatalf("CPU backdrop differs from full Oklab paint: mean=%.3f max=%.0f", mean, mx)
			}
		})
	}
}

func compareRGBA(got, ref *image.RGBA) (mean, mx float64) {
	var sum float64
	n := 0
	for i := 0; i < len(ref.Pix); i += 4 {
		for c := 0; c < 4; c++ {
			d := math.Abs(float64(got.Pix[i+c]) - float64(ref.Pix[i+c]))
			sum += d
			if d > mx {
				mx = d
			}
			n++
		}
	}
	return sum / float64(n), mx
}

func TestFillRadialOklabFidelityAndSymmetry(t *testing.T) {
	cases := []struct {
		name         string
		w, h         int
		center, edge s.Color
		maxMean      float64
		maxDiff      float64
	}{
		{"Starfield160x100", 160, 100, s.Hex("#1b1b19"), s.Hex("#0b0b0a"), 0.2, 2},
		{"Daybreak160x100", 160, 100, s.Hex("#efece5"), s.Hex("#e0ddd4"), 0.2, 2},
		{"StarfieldOdd", 159, 99, s.Hex("#1b1b19"), s.Hex("#0b0b0a"), 0.2, 2},
		{"HighContrastBW", 160, 100, s.Hex("#ffffff"), s.Hex("#000000"), 0.4, 2},
		{"SaturatedBlueGold", 160, 100, s.Hex("#2040a0"), s.Hex("#d8b030"), 0.5, 2},
		{"TranslucentToClear", 160, 100, s.RGBA(180, 90, 210, 0.8), s.Transparent, 0.5, 2},
		{"AlphaBlend", 160, 100, s.RGBA(230, 140, 80, 0.9), s.RGBA(20, 40, 60, 0.25), 0.5, 2},
		{"SinglePixel", 1, 1, s.Hex("#1b1b19"), s.Hex("#0b0b0a"), 0, 0},
		{"TallStrip", 1, 100, s.Hex("#efece5"), s.Hex("#e0ddd4"), 0.3, 2},
		{"WideStrip", 100, 1, s.Hex("#efece5"), s.Hex("#e0ddd4"), 0.3, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := image.NewRGBA(image.Rect(0, 0, tc.w, tc.h))
			fillRadialOklab(got, tc.center, tc.edge)
			ref := ui.RenderDraw(tc.w, tc.h, 1, func(p *ui.Painter, r ui.Rect) {
				p.FillRadialGradient(r, ui.RadialGradient{
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: tc.center, At: 0},
						{Color: tc.edge, At: 1},
					},
				}, 0)
			})
			drawn := got
			if tc.center.A < 255 || tc.edge.A < 255 {
				bm := ui.NewBitmap(got)
				drawn = ui.RenderDraw(tc.w, tc.h, 1, func(p *ui.Painter, r ui.Rect) {
					p.Image(bm, r, ui.FillBox)
				})
			}
			mean, mx := compareRGBA(drawn, ref)
			if mean > tc.maxMean || mx > tc.maxDiff {
				t.Fatalf("fillRadialOklab(%dx%d) diff mean=%.3f max=%.0f (want <= %.3f, %.0f)", tc.w, tc.h, mean, mx, tc.maxMean, tc.maxDiff)
			}
			for y := 0; y < (tc.h+1)/2; y++ {
				for x := 0; x < (tc.w+1)/2; x++ {
					p := got.RGBAAt(x, y)
					if got.RGBAAt(tc.w-1-x, y) != p || got.RGBAAt(x, tc.h-1-y) != p || got.RGBAAt(tc.w-1-x, tc.h-1-y) != p {
						t.Fatalf("asymmetric pixel at (%d,%d)", x, y)
					}
				}
			}
		})
	}
}

func TestSceneBackdropDragTintAndResizeAndExit(t *testing.T) {
	for _, tc := range []struct {
		name       string
		appearance theme.Appearance
	}{
		{"Starfield", theme.Starfield},
		{"Daybreak", theme.Daybreak},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := theme.DefaultSettings()
			settings.Appearance = tc.appearance
			st := NewState(settings, config.Default())
			shown := ui.NewSignal(true)
			tt := ui.NewTesterWith(func() {
				ui.Show(shown.Get, func() { sceneBackdrop(st, true) })
			}, 1280, 800, ui.TesterOptions{ReduceMotion: true})
			defer tt.Close()

			// Drag tint active: center matches Mix(accent, 0.14).
			st.dragOver.Set(true)
			tt.Advance(50 * time.Millisecond)
			got := tt.Image()
			pal := st.Theme.Palette.Get()
			ref := ui.RenderDraw(1280, 800, 1, func(p *ui.Painter, r ui.Rect) {
				p.FillRadialGradient(r, ui.RadialGradient{
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: pal.Surface.Stage.Mix(pal.Accent.Foreground, 0.14), At: 0},
						{Color: pal.Surface.VignetteEdge, At: 1},
					},
				}, 0)
			})
			mean, mx := compareRGBA(got, ref)
			if mx > 2 || mean > 0.15 {
				t.Fatalf("drag-tinted backdrop diff: mean=%.3f max=%.0f", mean, mx)
			}

			// Accent change while dragOver is active glides cleanly and updates pixels.
			st.Theme.SetAccent(theme.Afterglow)
			tt.Advance(800 * time.Millisecond)
			got2 := tt.Image()
			pal2 := st.Theme.Palette.Get()
			ref2 := ui.RenderDraw(1280, 800, 1, func(p *ui.Painter, r ui.Rect) {
				p.FillRadialGradient(r, ui.RadialGradient{
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: pal2.Surface.Stage.Mix(pal2.Accent.Foreground, 0.14), At: 0},
						{Color: pal2.Surface.VignetteEdge, At: 1},
					},
				}, 0)
			})
			mean2, mx2 := compareRGBA(got2, ref2)
			if mx2 > 2 || mean2 > 0.15 {
				t.Fatalf("afterglow drag-tinted backdrop diff: mean=%.3f max=%.0f", mean2, mx2)
			}

			// Toggle drag off and back on after accent change without drag.
			st.dragOver.Set(false)
			tt.Advance(50 * time.Millisecond)
			st.Theme.SetAccent(theme.Life)
			tt.Advance(50 * time.Millisecond)
			st.dragOver.Set(true)
			tt.Advance(50 * time.Millisecond)
			got3 := tt.Image()
			pal3 := st.Theme.Palette.Get()
			ref3 := ui.RenderDraw(1280, 800, 1, func(p *ui.Painter, r ui.Rect) {
				p.FillRadialGradient(r, ui.RadialGradient{
					Oklab: true,
					Stops: []ui.GradientStop{
						{Color: pal3.Surface.Stage.Mix(pal3.Accent.Foreground, 0.14), At: 0},
						{Color: pal3.Surface.VignetteEdge, At: 1},
					},
				}, 0)
			})
			mean3, mx3 := compareRGBA(got3, ref3)
			if mx3 > 2 || mean3 > 0.15 {
				t.Fatalf("jumped accent drag-tinted backdrop diff: mean=%.3f max=%.0f", mean3, mx3)
			}

			// Unmount and mutate theme: cleanup must not panic or read destroyed memos.
			shown.Set(false)
			tt.Advance(100 * time.Millisecond)
			st.Theme.SetAppearance(theme.Daybreak)
			st.Theme.SetAccent(theme.Unripe)
			st.dragOver.Set(false)
			tt.Advance(100 * time.Millisecond)
			if u := tt.Untracked(); len(u) > 0 {
				t.Fatalf("untracked reads: %v", u)
			}
		})
	}
}

func TestSceneBackdropResizeAndMotion(t *testing.T) {
	settings := theme.DefaultSettings()
	settings.Appearance = theme.Starfield
	st := NewState(settings, config.Default())
	shown := ui.NewSignal(true)
	tt := ui.NewTesterWith(func() {
		ui.Show(shown.Get, func() { sceneBackdrop(st, true) })
	}, 1280, 800, ui.TesterOptions{ReduceMotion: false})
	defer tt.Close()

	renderRef := func(w, h int, pal theme.Palette) *image.RGBA {
		return ui.RenderDraw(w, h, 1, func(p *ui.Painter, r ui.Rect) {
			p.FillRadialGradient(r, ui.RadialGradient{
				Oklab: true,
				Stops: []ui.GradientStop{
					{Color: pal.Surface.Stage, At: 0},
					{Color: pal.Surface.VignetteEdge, At: 1},
				},
			}, 0)
		})
	}

	// Initial size and palette fidelity.
	startPal := st.Theme.Palette.Get()
	got0 := tt.Image()
	if got0.Bounds().Size() != image.Pt(1280, 800) {
		t.Fatalf("initial size %v, want 1280x800", got0.Bounds().Size())
	}
	if mean, mx := compareRGBA(got0, renderRef(1280, 800, startPal)); mx > 2 || mean > 0.15 {
		t.Fatalf("initial backdrop diff: mean=%.3f max=%.0f", mean, mx)
	}

	// Real resize updates bitmap size and keeps Oklab fidelity.
	tt.Resize(640, 480)
	tt.Frame()
	gotResized := tt.Image()
	if gotResized.Bounds().Size() != image.Pt(640, 480) {
		t.Fatalf("resized size %v, want 640x480", gotResized.Bounds().Size())
	}
	startRef := renderRef(640, 480, startPal)
	if mean, mx := compareRGBA(gotResized, startRef); mx > 2 || mean > 0.15 {
		t.Fatalf("resized backdrop diff: mean=%.3f max=%.0f", mean, mx)
	}

	// Switch appearance with ReduceMotion disabled and verify an intermediate gradient frame.
	st.Theme.SetAppearance(theme.Daybreak)
	targetPal := st.Theme.Palette.Get()
	targetRef := renderRef(640, 480, targetPal)
	tt.Advance(60 * time.Millisecond)
	midImg := tt.Image()
	meanFromStart, _ := compareRGBA(midImg, startRef)
	meanFromTarget, _ := compareRGBA(midImg, targetRef)
	if meanFromStart <= 5 || meanFromTarget <= 5 {
		t.Fatalf("expected intermediate frame between Starfield and Daybreak: fromStart=%.3f fromTarget=%.3f", meanFromStart, meanFromTarget)
	}
	startC := startRef.RGBAAt(320, 240)
	midC := midImg.RGBAAt(320, 240)
	targetC := targetRef.RGBAAt(320, 240)
	if !(startC.R < midC.R && midC.R < targetC.R) {
		t.Fatalf("center R not strictly between start and target: start=%d mid=%d target=%d", startC.R, midC.R, targetC.R)
	}

	// Resize mid-transition and verify the final settled target matches the new size.
	tt.Resize(900, 540)
	tt.Advance(1500 * time.Millisecond)
	finalImg := tt.Image()
	if finalImg.Bounds().Size() != image.Pt(900, 540) {
		t.Fatalf("final resized size %v, want 900x540", finalImg.Bounds().Size())
	}
	finalRef := renderRef(900, 540, targetPal)
	if mean, mx := compareRGBA(finalImg, finalRef); mx > 2 || mean > 0.15 {
		t.Fatalf("settled resized backdrop diff: mean=%.3f max=%.0f", mean, mx)
	}

	// Exit and mutate theme/size after unmount; diagnostics must stay clean.
	shown.Set(false)
	tt.Advance(100 * time.Millisecond)
	tt.Resize(480, 320)
	st.Theme.SetAppearance(theme.Starfield)
	st.Theme.SetAccent(theme.Life)
	tt.Advance(100 * time.Millisecond)
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
	if u := tt.DisposedMemos(); len(u) > 0 {
		t.Fatalf("disposed memos: %v", u)
	}
	if u := tt.OwnedWrites(); len(u) > 0 {
		t.Fatalf("owned writes: %v", u)
	}
	if u := tt.StaticEffects(); len(u) > 0 {
		t.Fatalf("static effects: %v", u)
	}
}

func TestSceneBackdropSolidColorPath(t *testing.T) {
	w, h := 160, 100
	buf := image.NewRGBA(image.Rect(0, 0, w, h))
	c := s.Hex("#242422")
	fillRadialOklab(buf, c, c)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			got := buf.RGBAAt(x, y)
			if got.R != c.R || got.G != c.G || got.B != c.B || got.A != c.A {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got, c)
			}
		}
	}
}
