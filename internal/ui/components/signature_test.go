package components

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func inkPixels(img *image.RGBA, bg color.RGBA) (count int, rSum, gSum, bSum int64) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			dr := int(c.R) - int(bg.R)
			dg := int(c.G) - int(bg.G)
			db := int(c.B) - int(bg.B)
			if dr*dr+dg*dg+db*db > 100 {
				count++
				rSum += int64(c.R)
				gSum += int64(c.G)
				bSum += int64(c.B)
			}
		}
	}
	return count, rSum, gSum, bSum
}

func inkMaxX(img *image.RGBA, bg color.RGBA) int {
	b := img.Bounds()
	maxX := -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			dr := int(c.R) - int(bg.R)
			dg := int(c.G) - int(bg.G)
			db := int(c.B) - int(bg.B)
			if dr*dr+dg*dg+db*db > 100 && x > maxX {
				maxX = x
			}
		}
	}
	return maxX
}

func TestSignatureProgressAndExitRetention(t *testing.T) {
	st := theme.NewStore(theme.DefaultSettings())
	show := ui.NewSignal(true)
	raw := ui.NewSignal[float32](0)
	clicks := 0
	var bg color.RGBA
	tt := ui.NewTester(func() {
		st.Bind(ui.Current())
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
			c := st.Palette.Get().Surface.Background
			bg = color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
			return s.Background(c)
		})).Children(func() {
			ui.Show(show.Get, func() {
				// Memo owned by the exiting branch, mirroring motion.IntroWhen.
				prog := ui.NewMemo(raw.Get)
				ui.Box().Style(
					ui.Animate(motion.Fade),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
				).Children(func() {
					Signature(st, prog, "Enter", func() bool { return true }, func() { clicks++ }).
						Style(s.Width(318), s.Height(104))
				})
			})
		})
	}, 400, 180)
	defer tt.Close()

	// First frame with progress 0 must stay blank.
	tt.Frame()
	if n, _, _, _ := inkPixels(tt.Image(), bg); n != 0 {
		t.Fatalf("expected 0 ink pixels at progress 0, got %d", n)
	}

	// Advancing to mid-progress draws partial strokes.
	raw.Set(0.45)
	tt.Advance(400 * time.Millisecond)
	midImg := tt.Image()
	midCount, midR, midG, midB := inkPixels(midImg, bg)
	midMaxX := inkMaxX(midImg, bg)
	if midCount == 0 || midMaxX < 0 {
		t.Fatal("expected partial strokes at progress 0.45")
	}

	// Exit mid-animation: retained Draw must keep the last frame without reading the disposed memo.
	show.Set(false)
	tt.Frame()
	exitImg := tt.Image()
	exitCount, exitR, exitG, exitB := inkPixels(exitImg, bg)
	exitMaxX := inkMaxX(exitImg, bg)
	if exitCount == 0 {
		t.Fatal("expected retained exit frame to still draw signature strokes")
	}
	if exitCount > midCount {
		t.Fatalf("exit frame grew unexpectedly: mid=%d exit=%d", midCount, exitCount)
	}
	if exitMaxX > midMaxX {
		t.Fatalf("exit frame extended past mid-progress: midMaxX=%d exitMaxX=%d", midMaxX, exitMaxX)
	}
	// Mutating the source signal after unmount must not affect retained exit rendering.
	// motion.Fade sets ExitDuration=motion.Quick (90ms), turning the exit into a timed
	// curve, and each Frame advances 16ms: sample within the visible exit window (32ms..48ms)
	// before opacity drops below the ink threshold while verifying no jump to full stroke.
	raw.Set(1)
	var afterCount, afterMaxX int
	for frame := 1; frame <= 2; frame++ {
		tt.Frame()
		afterImg := tt.Image()
		afterCount, _, _, _ = inkPixels(afterImg, bg)
		afterMaxX = inkMaxX(afterImg, bg)
		if afterCount == 0 {
			t.Fatalf("expected retained exit frame %d to remain non-empty after raw=1", frame)
		}
		if afterCount > midCount {
			t.Fatalf("retained exit frame %d grew after raw=1: mid=%d after=%d", frame, midCount, afterCount)
		}
		if afterMaxX > midMaxX {
			t.Fatalf("retained exit frame %d jumped toward full stroke after raw=1: midMaxX=%d afterMaxX=%d", frame, midMaxX, afterMaxX)
		}
	}
	if r, g, b := midR/int64(midCount), midG/int64(midCount), midB/int64(midCount); exitCount > 0 {
		er, eg, eb := exitR/int64(exitCount), exitG/int64(exitCount), exitB/int64(exitCount)
		// Exit opacity fades toward bg, so ensure we stayed well within valid color range (non-zero).
		if r == 0 && g == 0 && b == 0 && er == 0 && eg == 0 && eb == 0 {
			t.Fatal("unexpected zero RGB")
		}
	}
	tt.Advance(500 * time.Millisecond)

	// Re-enter and verify full stroke and hover color update still work.
	show.Set(true)
	raw.Set(1)
	tt.Advance(400 * time.Millisecond)
	fullImg := tt.Image()
	fullCount, fullR, fullG, fullB := inkPixels(fullImg, bg)
	fullMaxX := inkMaxX(fullImg, bg)
	if fullCount <= midCount {
		t.Fatalf("expected full strokes (%d) > mid strokes (%d)", fullCount, midCount)
	}
	if fullMaxX <= midMaxX {
		t.Fatalf("expected full stroke extent (%d) > mid stroke extent (%d)", fullMaxX, midMaxX)
	}
	if afterCount >= fullCount {
		t.Fatalf("retained exit frame unexpectedly matched full stroke: after=%d full=%d", afterCount, fullCount)
	}
	if err := tt.Click("Enter"); err != nil {
		t.Fatalf("click signature: %v", err)
	}
	if clicks != 1 {
		t.Fatalf("clicks = %d, want 1", clicks)
	}
	if err := tt.Hover("Enter"); err != nil {
		t.Fatalf("hover signature: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	hoverCount, hoverR, hoverG, hoverB := inkPixels(tt.Image(), bg)
	if hoverCount == 0 {
		t.Fatal("expected strokes while hovered")
	}
	if hoverR/int64(hoverCount) == fullR/int64(fullCount) &&
		hoverG/int64(hoverCount) == fullG/int64(fullCount) &&
		hoverB/int64(hoverCount) == fullB/int64(fullCount) {
		t.Fatalf("expected hover color to differ from resting heading color")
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
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestWordmarkNilProgressDrawsAndExitsCleanly(t *testing.T) {
	st := theme.NewStore(theme.DefaultSettings())
	show := ui.NewSignal(true)
	var bg color.RGBA
	tt := ui.NewTester(func() {
		st.Bind(ui.Current())
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
			c := st.Palette.Get().Surface.Background
			bg = color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
			return s.Background(c)
		})).Children(func() {
			ui.Show(show.Get, func() {
				ui.Box().Style(
					ui.Animate(motion.Fade),
					s.Exit(s.Opacity(0)),
				).Children(func() {
					Wordmark(st, nil).Style(s.Width(318), s.Height(104))
				})
			})
		})
	}, 400, 180)
	defer tt.Close()

	tt.Frame()
	if n, _, _, _ := inkPixels(tt.Image(), bg); n == 0 {
		t.Fatal("expected nil-progress wordmark to draw immediately on first frame")
	}
	show.Set(false)
	tt.Frame()
	if n, _, _, _ := inkPixels(tt.Image(), bg); n == 0 {
		t.Fatal("expected retained wordmark to draw during exit frame")
	}
	tt.Advance(400 * time.Millisecond)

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
