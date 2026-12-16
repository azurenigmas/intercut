package content

// Thumbnail samples the four quadrants of each output cell. This is an
// exact box average at 852x480 and bounds the work even on a 4K stream.
func Thumbnail(dst, plane []byte, w, h, stride int, fullRange bool) bool {
	if len(dst) != Width*Height || w < 2 || h < 2 || stride < w || h > len(plane)/stride {
		return false
	}
	var xs [Width][2]int
	for x := range xs {
		xs[x] = [2]int{(4*x + 1) * w / (4 * Width), (4*x + 3) * w / (4 * Width)}
	}
	for y := range Height {
		a := (4*y + 1) * h / (4 * Height) * stride
		b := (4*y + 3) * h / (4 * Height) * stride
		for x, p := range xs {
			v := int(plane[a+p[0]]) + int(plane[a+p[1]]) + int(plane[b+p[0]]) + int(plane[b+p[1]])
			if fullRange {
				v = (v + 2) / 4
			} else {
				v = min(255, max(0, ((v-64)*255+438)/876))
			}
			dst[y*Width+x] = byte(v)
		}
	}
	return true
}
