package pip

import (
	"image"
	"math"

	"github.com/azurenigmas/intercut/internal/config"
)

// Target is in output pixels. Both coordinates and extents are chroma aligned.
// The scale is a property of the official canvas only, never of the speaker.
func Target(w, h int) image.Rectangle {
	margin := max(2, (min(w, h)+50)/100*2)
	units := max(1, min(w/128, h/72))
	x := (w - margin) &^ 1
	if x < 32*units || h-margin < 18*units {
		return image.Rectangle{}
	}
	return image.Rect(x-32*units, margin, x, margin+18*units)
}

func Pixels(c config.CameraCrop, w, h int) image.Rectangle {
	if !c.Valid() {
		return image.Rectangle{}
	}
	x := int(math.Round(c.X * float64(w)))
	y := int(math.Round(c.Y * float64(h)))
	return image.Rect(x, y, x+int(math.Round(c.Width*float64(w))), y+int(math.Round(c.Height*float64(h)))).Intersect(image.Rect(0, 0, w, h))
}

// Crop discards the panel rim. Cut to 16:9 only when this preserves the
// subject. Portrait and nearly square panels retain their height and use
// centered side mattes inside the same fixed-size output rectangle.
func Crop(r image.Rectangle, w, h int) config.CameraCrop {
	if r.Empty() || !r.In(image.Rect(0, 0, w, h)) {
		return config.CameraCrop{}
	}
	r = r.Inset(max(2, min(r.Dx(), r.Dy())/27))
	r.Min.X = (r.Min.X + 1) &^ 1
	r.Min.Y = (r.Min.Y + 1) &^ 1
	r.Max.X &= ^1
	r.Max.Y &= ^1
	if r.Dx() < 16 || r.Dy() < 10 {
		return config.CameraCrop{}
	}
	k := min(r.Dx()/32, r.Dy()/18)
	if k > 0 && 32*k*4 >= r.Dx()*3 && 18*k*4 >= r.Dy()*3 {
		x := (r.Min.X + (r.Dx()-32*k)/2) &^ 1
		y := (r.Min.Y + (r.Dy()-18*k)/2) &^ 1
		r = image.Rect(x, y, x+32*k, y+18*k)
	}
	return config.CameraCrop{X: float64(r.Min.X) / float64(w), Y: float64(r.Min.Y) / float64(h), Width: float64(r.Dx()) / float64(w), Height: float64(r.Dy()) / float64(h)}
}

func fit(src, dst image.Rectangle) image.Rectangle {
	w, h := dst.Dx(), dst.Dy()
	if src.Dx()*h < w*src.Dy() {
		w = max(2, (src.Dx()*h/src.Dy())&^1)
	} else {
		h = max(2, (src.Dy()*w/src.Dx())&^1)
	}
	x := dst.Min.X + ((dst.Dx()-w)/2)&^1
	y := dst.Min.Y + ((dst.Dy()-h)/2)&^1
	return image.Rect(x, y, x+w, y+h)
}

// Composite never writes into decoder-owned storage. UpdateYUV can still be
// reading the previous composite when the next presentation is prepared.
func Composite(main, cam frame, crop config.CameraCrop) frame {
	if !valid(main) || !valid(cam) {
		return main
	}
	src := Pixels(crop, cam.Width, cam.Height)
	dst := Target(main.Width, main.Height)
	if src.Dx() < 2 || src.Dy() < 2 || dst.Empty() {
		return main
	}
	inner := fit(src, dst)
	out := *main
	for p := range 2 {
		data := append([]byte(nil), main.Planes[p]...)
		out.Planes[p] = data
		stride := out.Strides[p]
		if inner != dst {
			black := byte(16)
			if main.FullRange {
				black = 0
			}
			if p == 1 {
				black = 128
			}
			for y := dst.Min.Y >> p; y < dst.Max.Y>>p; y++ {
				line := data[y*stride+dst.Min.X : y*stride+dst.Max.X]
				for x := range line {
					line[x] = black
				}
			}
		}
		scalePlane(data, stride, inner, cam.Planes[p], cam.Strides[p], src, p)
	}
	return &out
}

// Bilinear sampling on the luma and interleaved UV grids independently.
// Clamp the footprint to the crop so adjacent chat/graphics never bleed in.
func scalePlane(dst []byte, ds int, d image.Rectangle, src []byte, ss int, s image.Rectangle, p int) {
	n := 1 << p
	sw, sh, dw, dh := s.Dx()/n, s.Dy()/n, d.Dx()/n, d.Dy()/n
	offset := func(i, from, to int) int { return min((from-1)*256, max(0, (2*i+1)*from*128/to-128)) }
	for y := range dh {
		v := offset(y, sh, dh)
		top := (s.Min.Y/n+v/256)*ss + s.Min.X&^(n-1)
		bottom := top
		if v/256+1 < sh {
			bottom += ss
		}
		fy := v % 256
		line := (d.Min.Y/n+y)*ds + d.Min.X
		for x := range dw {
			u := offset(x, sw, dw)
			l, r := u/256*n, min(u/256+1, sw-1)*n
			fx := u % 256
			for k := range n {
				a := (256-fx)*int(src[top+l+k]) + fx*int(src[top+r+k])
				b := (256-fx)*int(src[bottom+l+k]) + fx*int(src[bottom+r+k])
				dst[line+x*n+k] = byte(((256-fy)*a + fy*b + 32768) >> 16)
			}
		}
	}
}
