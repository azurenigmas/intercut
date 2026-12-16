package pip

import (
	"bytes"
	"image"
	"testing"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/egoist/mygo/ui"
)

func fixture(w, h, pad int, y, u, v byte) frame {
	stride := w + pad
	uv := make([]byte, stride*h/2)
	for i := 0; i < len(uv); i += 2 {
		uv[i], uv[i+1] = u, v
	}
	return &ui.YUVImage{Width: w, Height: h, Strides: [3]int{stride, stride}, Planes: [3][]byte{bytes.Repeat([]byte{y}, stride*h), uv}}
}

func TestGeometryAcrossCuts(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		want image.Rectangle
	}{
		{852, 480, image.Rect(650, 10, 842, 118)},
		{1280, 720, image.Rect(946, 14, 1266, 194)},
		{1920, 1080, image.Rect(1418, 22, 1898, 292)},
		{3840, 2160, image.Rect(2836, 44, 3796, 584)},
	} {
		if g := Target(tc.w, tc.h); g != tc.want || g.Dx()*9 != g.Dy()*16 || tc.w-g.Max.X != g.Min.Y {
			t.Fatal(g)
		}
	}
	main := fixture(852, 480, 6, 50, 90, 120)
	cam := fixture(1280, 720, 8, 185, 155, 20)
	dst := Target(852, 480)
	for _, panel := range []image.Rectangle{image.Rect(0, 0, 320, 180), image.Rect(1190, 0, 1280, 170), image.Rect(0, 500, 320, 720), image.Rect(960, 540, 1280, 720)} {
		crop := Crop(panel, 1280, 720)
		src := Pixels(crop, 1280, 720)
		if src.Empty() || !src.In(panel.Inset(2)) || (src.Min.X|src.Min.Y|src.Max.X|src.Max.Y)&1 != 0 {
			t.Fatal(src)
		}
		out := Composite(main, cam, crop)
		inner := fit(src, dst)
		if delta := inner.Dx()*src.Dy() - inner.Dy()*src.Dx(); max(delta, -delta) > 2*max(src.Dx(), src.Dy()) {
			t.Fatal("stretched", inner)
		}
		for p := range 2 {
			for i, b := range out.Planes[p] {
				x, y := i%out.Strides[p], (i/out.Strides[p])<<p
				original, want := byte(50), byte(185)
				if p == 1 {
					original = []byte{90, 120}[x%2]
					want = []byte{155, 20}[x%2]
				}
				if !image.Pt(x, y).In(dst) {
					want = original
				} else if !image.Pt(x, y).In(inner) {
					want = []byte{16, 128}[p]
				}
				if main.Planes[p][i] != original || b != want {
					t.Fatalf("plane %d pixel %d,%d = %d want %d", p, x, y, b, want)
				}
			}
		}
	}
}
func TestInvalidOrMissing(t *testing.T) {
	a := fixture(852, 480, 0, 50, 128, 128)
	bad := *a
	bad.Planes[1] = nil
	if Composite(a, nil, config.CameraCrop{}) != a || Composite(a, &bad, config.CameraCrop{Width: 1, Height: 1}) != a || !Detect(&bad).Empty() {
		t.Fatal("malformed input")
	}
	if Crop(image.Rect(1, 1, 9, 10), 852, 480).Valid() || Crop(image.Rect(-1, 1, 90, 80), 852, 480).Valid() {
		t.Fatal("invalid crop")
	}
}
func TestTrackerRejectsStaleOrCoveredFrames(t *testing.T) {
	var tr Tracker
	a := fixture(852, 480, 0, 20, 128, 128)
	for i := range a.Planes[0] {
		a.Planes[0][i] = byte(i % 199)
	}
	r := image.Rect(0, 0, 144, 90)
	tr.Observe(a, 0, r)
	tr.Observe(a, 0, r)
	if !tr.Panel(a, 0).Empty() {
		t.Fatal("repeated PTS acquired")
	}
	tr.Observe(a, Interval, r)
	tr.Observe(a, 2*Interval, r.Inset(1))
	if tr.Panel(a, 2*Interval) != r {
		t.Fatal("unstable")
	}
	if !tr.Panel(a, 6*Interval).Empty() || !tr.Panel(fixture(852, 480, 0, 18, 128, 128), 2*Interval).Empty() {
		t.Fatal("stale overlay")
	}
	tr.Observe(a, 3*Interval, image.Rectangle{})
	tr.Observe(a, 4*Interval, image.Rectangle{})
	if !tr.Panel(a, 4*Interval).Empty() {
		t.Fatal("persisted past loss")
	}
	tr.Observe(a, 5*Interval, r)
	tr.Observe(a, 6*Interval, r.Add(image.Pt(708, 0)))
	if !tr.Panel(a, 6*Interval).Empty() {
		t.Fatal("moved without confirmation")
	}
	tr.Observe(a, Interval, r)
	if !tr.Panel(a, Interval).Empty() {
		t.Fatal("inherited old timebase")
	}
}
