package pip

import "image"

// narrowEdge distinguishes desaturated curtains and faces from the colour
// discontinuity where the camera meets the game. Sample across a 3 px gap.
func (c corner) narrowEdge(lo, hi, top, bottom int) (int, float64) {
	im := c.img
	var best, at int
	if bottom <= top {
		return 0, 0
	}
	for x := max(lo, 2); x <= min(hi, im.Width-2); x++ {
		i := x
		if c.right {
			i = im.Width - x
		}
		sum := 0
		for y := top; y < bottom; y++ {
			j := y
			if c.bottom {
				j = im.Height - 1 - y
			}
			a, b := j*im.Strides[0]+i-2, j/2*im.Strides[1]+(i-2)&^1
			d := func(p, q byte) int { return max(int(p)-int(q), int(q)-int(p)) }
			l := d(im.Planes[0][a], im.Planes[0][a+3])
			k := j/2*im.Strides[1] + (i+1)&^1
			chroma := max(d(im.Planes[1][b], im.Planes[1][k]), d(im.Planes[1][b+1], im.Planes[1][k+1]))
			sum += min(55, l+chroma*2) - (min(55, d(im.Planes[0][a], im.Planes[0][a+1]))+min(55, d(im.Planes[0][a+2], im.Planes[0][a+3])))*2/5
		}
		if sum > best {
			best = sum
			at = x
		}
	}
	return at, float64(best) / float64(bottom-top)
}

// Small studio groups may have faces only a few pixels across. Require
// distinct detections along a common row AND two long rectangular seams.
func group(img frame) image.Rectangle {
	w, h := img.Width, img.Height
	u := min(w, h)
	c := corner{img, true, false}
	ex, sx := c.edge(true, u/4, u/3, u/24, u/6)
	if sx < 28 {
		return image.Rectangle{}
	}
	ey, sy := c.edge(false, ex/2, ex*2/3, u/50, ex-u/50)
	if sy < 22 {
		return image.Rectangle{}
	}
	by, s := c.edge(false, 2, ey/4, u/50, ex-u/50)
	if s < 38 {
		by = 0
	}
	fs := faces(img, true)
	for _, a := range fs {
		if a.score < .66 || a.x <= w-ex || a.y < by || a.y >= ey {
			continue
		}
		for _, b := range fs {
			if b.x <= w-ex || b.y < by || b.y >= ey || b.score < .60 {
				continue
			}
			if max(a.x-b.x, b.x-a.x) > ex/6 && max(a.y-b.y, b.y-a.y) < ey/5 {
				return image.Rect(w-ex, by, w, ey)
			}
		}
	}
	return image.Rectangle{}
}
