package align

import (
	"image"

	"golang.org/x/image/draw"
)

// ReadLiveKPLClock takes a decoded luma plane. Match the frozen offline
// reader's ROI, full-range grayscale and 120×44 bicubic normalization.
func ReadLiveKPLClock(plane []byte, width, height, stride int, fullRange bool) (int, float64, bool) {
	roi := KPLDefaultClockROI
	x, y := int(float64(width)*roi.X)&^1, int(float64(height)*roi.Y)&^1
	w, h := int(float64(width)*roi.W)&^1, int(float64(height)*roi.H)&^1
	if w < 2 || h < 2 || x+w > width || y+h > height || stride < width || len(plane) < (y+h-1)*stride+x+w {
		return 0, 0, false
	}
	src := image.NewGray(image.Rect(0, 0, w, h))
	for row := 0; row < h; row++ {
		from := (y+row)*stride + x
		to := row * src.Stride
		for col := 0; col < w; col++ {
			v := plane[from+col]
			if !fullRange {
				v = byte(min(255, max(0, (int(v)-16)*255/219)))
			}
			src.Pix[to+col] = v
		}
	}
	dst := image.NewGray(image.Rect(0, 0, normClockWidth, normClockHeight))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return ReadKPLClock(dst.Pix, normClockWidth, normClockHeight)
}
