// Package pip detects and composites a caster camera in decoded NV12 frames.
package pip

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"
)

type frame = *ui.YUVImage

type face struct {
	x, y, w, h int
	score      float64
}

func decodeFace(cx, cy, scale float64, b []float32, score float32) face {
	return face{int(cx), int(cy), int(math.Exp(float64(b[2])) * scale), int(math.Exp(float64(b[3])) * scale), math.Sqrt(float64(score))}
}

func valid(f frame) bool {
	if f == nil || f.Format != ui.NV12 || f.Width < 2 || f.Height < 2 || f.Width%2 != 0 || f.Height%2 != 0 {
		return false
	}
	for p := range 2 {
		if f.Strides[p] < f.Width || len(f.Planes[p]) < f.Strides[p]*(f.Height>>p) {
			return false
		}
	}
	return true
}

// An edge has to extend along the panel, not just across the head. Work
// inward from the nearest frame corner so all four orientations share gates.
type corner struct {
	img           frame
	right, bottom bool
}

func (c corner) edge(vertical bool, lo, hi, start, end int) (int, float64) {
	w, h := c.img.Width, c.img.Height
	stride := c.img.Strides[0]
	xstep, ystep, base := 1, stride, 0
	if c.right {
		xstep = -1
		base += w - 1
	}
	if c.bottom {
		ystep = -stride
		base += (h - 1) * stride
	}
	if !vertical {
		xstep, ystep = ystep, xstep
		w, h = h, w
	}
	start = max(0, start)
	end = min(end, h)
	if end-start < 8 {
		return 0, 0
	}
	pixels := c.img.Planes[0]
	var at, best int
	for i := max(lo, 2); i <= min(hi, w-2); i++ {
		k := base + i*xstep + start*ystep
		sum := 0
		for j := start; j < end; j++ {
			d := int(pixels[k]) - int(pixels[k-xstep])
			d2 := int(pixels[k+xstep]) - int(pixels[k-2*xstep])
			if d < 0 {
				d = -d
			}
			if d2 < 0 {
				d2 = -d2
			}
			sum += min(32, d) + min(32, d2)/2
			k += ystep
		}
		if sum > best {
			best, at = sum, i
		}
	}
	return at, float64(best) / float64(end-start)
}

func (c corner) panel(f face) (image.Rectangle, float64) {
	w, h := c.img.Width, c.img.Height
	if c.right {
		f.x = w - 1 - f.x
	}
	if c.bottom {
		f.y = h - 1 - f.y
	}
	unit := min(w, h)
	if f.x > w*33/100 || f.y > h*34/100 || f.h < unit/40 || f.h > unit/4 || f.w < unit/50 || f.w > unit/4 {
		return image.Rectangle{}, 0
	}
	// The KPL player shots flank the inventory table, starting well
	// away from the corners. A true panel must extend to the outer gutter.
	if c.bottom && (f.x > w*18/100 || f.h < unit/20) || !c.right && f.h < unit/20 {
		return image.Rectangle{}, 0
	}
	start := unit / 50
	span := min(unit/3, max(unit/4, f.x+f.w/2))
	ymin := max(unit/9, f.y+f.h/2)
	ey, sy := c.edge(false, ymin, h*43/100, start, span)
	if k, v := c.edge(false, ymin, min(ey, unit/3), start, span); v > max(15, .6*sy) {
		ey, sy = k, v
	}
	if ey == 0 {
		return image.Rectangle{}, 0
	}
	by, t := c.edge(false, 2, min(unit/8, f.y-f.h/2), start, span)
	if t < 40 || by > ey-unit/9 {
		by = 0
	}
	xmin := max(unit/7, f.x+f.w/2)
	ex, sx := c.edge(true, xmin, w*36/100, by+start, ey-start)
	if ex == 0 {
		return image.Rectangle{}, 0
	}
	if by != 0 && math.Abs(float64(ex)-float64(ey-by)*16/9) > float64(unit)/30 && by > unit/30 {
		by = 0
	}
	ph := ey - by
	if (sx < 36 || ex*10 < ph*14) && f.h >= unit/24 {
		k, strength := c.narrowEdge(xmin, w*36/100, by+start, min(ey-start, by+unit/6))
		if strength >= 25 && k*10 < ph*14 {
			ex, sx = k, strength
			if k, v := c.edge(false, ymin, min(ey, by+ex*9/10), start, ex-start); v > max(22, .62*sy) {
				ey, sy = k, v
				ph = ey - by
			}
		}
	}

	ideal := ph * 16 / 9
	if f.h < unit/24 && f.score > .75 && sy > 30 {
		if k, v := c.edge(true, max(xmin, ideal-unit/60), ideal+unit/60, by+start, ey-start); v > 10 {
			ex, sx = k, v
		}
	}
	if ex*10 >= ph*14 && ex*10 < ph*16 {
		sx *= .75
	}
	if k, v := c.edge(true, max(xmin, ideal-unit/80), min(w*36/100, ideal+unit/80), by+start, ey-start); v > max(11, .65*sx) && (sx < 36 || v > .8*sx) {
		ex, sx = k, v
	}
	// Verify the bottom seam across the full width. This distinguishes
	// an inset from the short rows of a chat panel or scoreboard.
	if k, v := c.edge(false, max(ymin, by+ex*9/16-unit/80), min(h*43/100, by+ex*9/16+unit/80), start, ex-start); v > max(10, .5*sy) && (sy < 27 || v > .9*sy) {
		ey, sy = k, v
	}
	ph = ey - by
	// A narrow panel may have a column of messages immediately below it.
	// Check for a complete separator before accepting the taller box.
	if ph*4 > ex*3 {
		if k, v := c.edge(false, ymin, min(ey, by+ex*9/10), start, ex-start); v > max(24, .75*sy) {
			ey, sy, ph = k, v, k-by
		}
	}
	bx := 0
	pw := ex - bx
	// Check the seam reaches the outside of the panel. Free-standing
	// silhouettes and virtual avatars have no rectangular background.
	_, rim := c.edge(false, ey-1, ey+1, start, min(unit/10, ex/2))
	if rim < 12 || (rim < 22 && sx < 30) {
		return image.Rectangle{}, 0
	}
	if c.bottom {
		// A horizontal rule extending across the central inventory panel
		// belongs to the broadcast, including the two embedded player shots.
		if _, mid := c.edge(false, ey-2, ey+2, w*38/100, w*62/100); mid > 14 && ph*100 < h*28 {
			return image.Rectangle{}, 0
		}
		_, outer := c.edge(false, ey-1, ey+1, start, min(unit/8, ex/2))
		if outer < 16 || ph > h/3 {
			return image.Rectangle{}, 0
		}
	}
	if pw < ph && (sx < 22 || f.score < .8) {
		return image.Rectangle{}, 0
	}
	if sx < 10 || sy < 13 || pw < unit/8 || ph < unit/9 || pw*10 < ph*4 || pw*10 > ph*24 ||
		f.x-bx < pw/9 || ex-f.x < pw/9 || f.y-by < ph/7 || ey-f.y < ph/6 || f.h*8 < ph || f.h*10 > ph*9 {
		return image.Rectangle{}, 0
	}
	// Strong rectangular edges allow small faces or a partially masked host.
	threshold := .65
	if f.h < unit/24 {
		threshold = .71
	}
	if !c.bottom && sx >= 18 && sy >= 28 && pw*10 >= ph*14 && pw*10 <= ph*21 {
		threshold = .56
	}
	if f.score < threshold || f.h < unit/24 && (pw*10 < ph*14 || pw*10 > ph*21) {
		return image.Rectangle{}, 0
	}
	if c.right {
		bx, ex = w-ex, w-bx
	}
	if c.bottom {
		by, ey = h-ey, h-by
	}
	return image.Rect(bx, by, ex, ey), f.score * math.Min(1, math.Min(sx, sy)/24)
}

// Detect returns the panel, before border removal. A face alone is never
// sufficient: e.g. the minimap, leaderboard portraits and player close-ups.
func Detect(img frame) image.Rectangle {
	if !valid(img) || min(img.Width, img.Height) < 160 {
		return image.Rectangle{}
	}
	var best image.Rectangle
	var score float64
	for _, f := range faces(img, false) {
		c := corner{img, f.x >= img.Width/2, f.y >= img.Height/2}
		r, s := c.panel(f)
		if !c.bottom {
			s *= 1.1
		}
		if s > score {
			score, best = s, r
		}
	}
	if best.Empty() {
		return group(img)
	}
	return best
}
