package pip

import (
	"image"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
)

// Tracker belongs to one decoder slot. PTS, not wall time, controls expiry.
type Tracker struct {
	last              time.Duration
	size              image.Point
	candidate, locked image.Rectangle
	reference         frame
	misses            int
}

const Interval = 200 * time.Millisecond
const expiry = 3 * Interval

func similar(a, b image.Rectangle) bool {
	if a.Empty() || b.Empty() {
		return false
	}
	i := a.Intersect(b)
	return i.Dx()*i.Dy()*100 >= 88*max(a.Dx()*a.Dy(), b.Dx()*b.Dy())
}

// Compare sparse luminance samples before reusing the most recent inference.
// A scene cut or an opaque cover must not display stale HUD at a learned box.
func sameScene(a, b frame, r image.Rectangle) bool {
	if !valid(a) || !valid(b) || a.Width != b.Width || a.Height != b.Height || r.Empty() || !r.In(image.Rect(0, 0, a.Width, a.Height)) {
		return false
	}
	sum, lo, hi := 0, 255, 0
	for j := range 12 {
		y := r.Min.Y + (2*j+1)*r.Dy()/24
		for i := range 16 {
			x := r.Min.X + (2*i+1)*r.Dx()/32
			v := int(b.Planes[0][y*b.Strides[0]+x])
			lo = min(lo, v)
			hi = max(hi, v)
			d := int(a.Planes[0][y*a.Strides[0]+x]) - v
			sum += max(d, -d)
		}
	}
	return hi-lo >= 24 && sum < 12*16*42
}

// Observe accepts only distinct observations. Two geometrically consistent
// detections acquire a lock. One missed face may bridge a blink, never a cut.
func (t *Tracker) Observe(f frame, at time.Duration, r image.Rectangle) {
	if !valid(f) {
		*t = Tracker{}
		return
	}
	size := image.Pt(f.Width, f.Height)
	if size != t.size || at < t.last || at-t.last > expiry {
		*t = Tracker{size: size}
	} else if at == t.last {
		return
	}
	t.last = at
	if r.Empty() || !r.In(image.Rectangle{Max: size}) {
		t.misses++
		if t.misses > 1 || !sameScene(t.reference, f, t.locked) {
			t.locked = image.Rectangle{}
			t.reference = nil
		}
		t.candidate = image.Rectangle{}
		return
	}
	t.misses = 0
	// A moving face can create a stronger internal seam. Keep the original
	// window only if its two outside edges and the scene still agree.
	if !t.locked.Empty() && r.In(t.locked) && !similar(t.locked, r) && sameScene(t.reference, f, t.locked) {
		old := t.locked
		c := corner{f, old.Min.X > f.Width/2, old.Min.Y > f.Height/2}
		x, y := old.Max.X, old.Max.Y
		if c.right {
			x = f.Width - old.Min.X
		}
		if c.bottom {
			y = f.Height - old.Min.Y
		}
		_, v := c.edge(true, x-2, x+2, y-old.Dy()+6, y-6)
		_, h := c.edge(false, y-2, y+2, x-old.Dx()+6, x-6)
		if v > 12 && h > 15 {
			r = t.locked
		}
	}
	if !similar(t.locked, r) {
		t.locked = image.Rectangle{}
		if similar(t.candidate, r) {
			t.locked = t.candidate.Intersect(r)
		}
	}
	t.candidate = r
	t.reference = f
}

func (t *Tracker) Panel(f frame, at time.Duration) image.Rectangle {
	if at < t.last || at-t.last > expiry || !sameScene(t.reference, f, t.locked) {
		return image.Rectangle{}
	}
	return t.locked
}

// A configured crop is a spatial constraint, never proof of a visible camera.
func Locate(f frame, hint config.CameraCrop) image.Rectangle {
	if !valid(f) {
		return image.Rectangle{}
	}
	r := Detect(f)
	if hint.Valid() {
		r = r.Intersect(Pixels(hint, f.Width, f.Height))
	}
	return r
}

// VerifiedCrop compares normalized coordinates with the synchronized
// official feed. A floating cutout, transparent holes or a removed camera
// can expose large areas of the same game pixels inside a plausible box.
func VerifiedCrop(main, cam frame, panel image.Rectangle) config.CameraCrop {
	if !valid(main) || !valid(cam) || panel.Empty() || !panel.In(image.Rect(0, 0, cam.Width, cam.Height)) {
		return config.CameraCrop{}
	}
	const nx, ny = 32, 20
	matches := 0
	for j := range ny {
		y := panel.Min.Y + (2*j+1)*panel.Dy()/(2*ny)
		for i := range nx {
			x := panel.Min.X + (2*i+1)*panel.Dx()/(2*nx)
			a := int(cam.Planes[0][y*cam.Strides[0]+x])
			b := int(main.Planes[0][y*main.Height/cam.Height*main.Strides[0]+x*main.Width/cam.Width])
			if max(a-b, b-a) < 8 {
				matches++
			}
		}
	}
	if matches*3 >= nx*ny {
		return config.CameraCrop{}
	}
	return Crop(panel, cam.Width, cam.Height)
}
