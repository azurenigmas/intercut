package align

import (
	"math"
	"sort"
)

const (
	normClockWidth  = 120
	normClockHeight = 44
	tplWidth        = 8
	tplHeight       = 12
	tplLen          = tplWidth * tplHeight
)

// kplDigitTemplates holds canonical 8x12 normalized intensity templates (0..255)
// for digits 0-9 in the official KPL top-bar scoreboard clock font.
var kplDigitTemplates = [10][tplLen]uint8{
	// Digit 0
	{24, 73, 127, 165, 171, 150, 109, 58, 64, 134, 187, 212, 203, 198, 192, 128, 107, 171, 187, 170, 139, 164, 218, 172, 143, 191, 158, 95, 43, 98, 210, 193, 153, 197, 152, 78, 21, 82, 206, 195, 145, 191, 154, 86, 29, 83, 199, 188, 143, 183, 142, 70, 11, 67, 192, 189, 138, 181, 145, 76, 15, 70, 193, 189, 121, 177, 169, 119, 61, 104, 204, 183, 87, 152, 178, 165, 124, 143, 198, 153, 39, 100, 157, 188, 181, 171, 156, 93, 6, 47, 112, 166, 184, 156, 99, 38},
	// Digit 1
	{19, 64, 126, 170, 173, 130, 62, 21, 41, 101, 165, 213, 220, 168, 79, 25, 41, 87, 129, 171, 206, 170, 81, 25, 24, 54, 89, 130, 188, 168, 79, 26, 0, 17, 56, 110, 183, 172, 83, 28, 0, 0, 36, 96, 168, 157, 68, 18, 0, 0, 34, 86, 129, 110, 31, 0, 0, 1, 40, 91, 128, 104, 28, 0, 0, 0, 45, 100, 137, 112, 32, 0, 0, 0, 47, 104, 139, 112, 33, 0, 4, 4, 51, 102, 132, 105, 34, 6, 16, 18, 52, 89, 109, 88, 33, 16},
	// Digit 2
	{98, 158, 180, 180, 161, 110, 42, 0, 169, 233, 220, 209, 230, 193, 96, 19, 144, 172, 124, 122, 213, 226, 134, 45, 70, 59, 8, 31, 176, 230, 147, 56, 2, 0, 2, 67, 196, 221, 119, 30, 0, 0, 67, 149, 206, 176, 69, 0, 0, 44, 145, 199, 159, 85, 17, 0, 36, 123, 209, 215, 104, 11, 0, 0, 122, 203, 216, 173, 83, 17, 2, 0, 181, 247, 209, 147, 108, 74, 47, 22, 188, 244, 215, 179, 175, 151, 99, 47, 148, 190, 181, 174, 193, 175, 116, 54},
	// Digit 3
	{116, 176, 188, 180, 162, 112, 42, 0, 177, 233, 215, 201, 221, 183, 85, 12, 132, 149, 111, 118, 209, 214, 110, 25, 46, 33, 9, 50, 183, 215, 113, 25, 1, 24, 78, 146, 214, 193, 80, 1, 0, 37, 147, 229, 241, 177, 58, 0, 0, 3, 85, 167, 222, 191, 85, 6, 0, 2, 19, 83, 194, 214, 123, 38, 83, 93, 47, 66, 189, 226, 141, 52, 160, 181, 119, 103, 189, 207, 124, 43, 152, 206, 191, 175, 186, 153, 75, 12, 104, 173, 200, 193, 151, 87, 24, 0},
	// Digit 4
	{0, 3, 80, 143, 151, 103, 22, 0, 0, 24, 139, 212, 183, 102, 14, 0, 0, 58, 183, 234, 143, 41, 0, 0, 21, 104, 205, 217, 90, 0, 0, 1, 70, 154, 192, 173, 94, 35, 24, 16, 123, 196, 164, 125, 124, 115, 92, 53, 168, 219, 143, 95, 147, 173, 140, 82, 195, 233, 146, 102, 179, 220, 181, 113, 196, 244, 199, 173, 225, 247, 215, 147, 148, 203, 192, 192, 229, 240, 212, 148, 53, 85, 79, 102, 171, 200, 167, 105, 0, 0, 0, 13, 94, 132, 102, 52},
	// Digit 5
	{116, 162, 161, 158, 169, 149, 96, 41, 171, 229, 208, 185, 199, 177, 113, 51, 185, 239, 185, 131, 132, 113, 63, 25, 172, 216, 139, 62, 47, 30, 3, 2, 178, 235, 184, 129, 118, 87, 27, 2, 166, 232, 219, 209, 228, 196, 102, 30, 90, 126, 112, 131, 205, 220, 152, 77, 23, 23, 2, 26, 145, 209, 176, 111, 60, 74, 28, 41, 161, 218, 172, 103, 112, 161, 122, 118, 197, 212, 138, 65, 104, 182, 190, 192, 206, 168, 81, 15, 69, 149, 191, 200, 171, 105, 27, 0},
	// Digit 6
	{0, 32, 124, 170, 122, 57, 12, 0, 10, 80, 187, 222, 133, 42, 2, 0, 56, 133, 195, 185, 78, 0, 0, 0, 111, 188, 192, 138, 36, 0, 0, 0, 156, 233, 231, 184, 105, 39, 7, 0, 182, 244, 234, 208, 183, 128, 49, 2, 190, 212, 155, 134, 192, 188, 101, 26, 194, 180, 80, 57, 183, 228, 143, 54, 207, 193, 86, 59, 187, 234, 152, 60, 195, 210, 136, 110, 192, 207, 124, 42, 151, 206, 195, 181, 189, 151, 68, 7, 91, 162, 198, 195, 153, 84, 16, 0},
	// Digit 7
	{125, 157, 152, 146, 154, 135, 88, 39, 188, 224, 200, 188, 217, 203, 137, 65, 182, 203, 160, 152, 224, 229, 151, 64, 108, 107, 60, 75, 191, 218, 122, 36, 26, 30, 30, 82, 193, 199, 83, 3, 0, 1, 68, 151, 209, 169, 46, 0, 0, 3, 115, 201, 194, 121, 20, 0, 0, 32, 162, 228, 158, 65, 4, 0, 4, 86, 200, 231, 119, 18, 0, 0, 45, 134, 211, 205, 80, 0, 0, 0, 70, 151, 187, 156, 48, 0, 0, 0, 68, 127, 132, 95, 23, 0, 0, 0},
	// Digit 8
	{58, 122, 160, 182, 185, 150, 92, 36, 125, 205, 206, 204, 225, 210, 158, 87, 170, 230, 169, 127, 169, 197, 185, 126, 184, 225, 129, 63, 113, 169, 184, 139, 147, 216, 187, 160, 184, 198, 166, 102, 116, 210, 233, 235, 239, 220, 155, 78, 132, 211, 184, 155, 174, 191, 171, 114, 161, 219, 128, 60, 99, 160, 196, 161, 177, 233, 133, 59, 105, 172, 214, 177, 160, 224, 159, 111, 148, 186, 196, 148, 103, 175, 181, 180, 195, 180, 137, 77, 40, 106, 161, 193, 189, 140, 68, 12},
	// Digit 9
	{75, 120, 149, 151, 121, 72, 23, 1, 160, 213, 211, 201, 202, 159, 77, 15, 207, 225, 168, 148, 213, 214, 128, 47, 209, 176, 70, 45, 171, 226, 158, 74, 210, 198, 104, 78, 186, 226, 151, 65, 186, 233, 203, 189, 233, 213, 115, 30, 91, 159, 200, 229, 243, 186, 73, 1, 1, 55, 154, 224, 216, 140, 32, 0, 0, 44, 163, 221, 160, 70, 0, 0, 8, 86, 183, 204, 99, 8, 0, 0, 53, 129, 178, 159, 54, 0, 0, 0, 72, 133, 139, 98, 22, 0, 0, 0},
}

// Precomputed zero-mean unit-norm template vectors for fast NCC matching.
var kplNormTemplates [10][tplLen]float64

func init() {
	for d := 0; d < 10; d++ {
		var sum float64
		for i := 0; i < tplLen; i++ {
			sum += float64(kplDigitTemplates[d][i])
		}
		mean := sum / tplLen
		var sq float64
		for i := 0; i < tplLen; i++ {
			v := float64(kplDigitTemplates[d][i]) - mean
			kplNormTemplates[d][i] = v
			sq += v * v
		}
		norm := math.Sqrt(sq)
		if norm > 1e-6 {
			for i := 0; i < tplLen; i++ {
				kplNormTemplates[d][i] /= norm
			}
		}
	}
}

// Fixed-pitch horizontal offsets (inclusive start, exclusive end) relative to colon center cx
// in a normalized 120x44 clock crop.
var kplDigitSlotOffsets = [4][2]int{
	{-26, -16}, // M1
	{-14, -4},  // M2
	{5, 15},    // S1
	{17, 27},   // S2
}

// ReadKPLClock decodes MM:SS from a normalized 120x44 grayscale crop of KPLDefaultClockROI.
// Returns total match seconds, average digit NCC confidence [0,1], and ok.
func ReadKPLClock(gray []byte, w, h int) (matchSec int, confidence float64, ok bool) {
	if w != normClockWidth || h != normClockHeight || len(gray) != w*h {
		return 0, 0, false
	}

	// Estimate dark scoreboard background from top and bottom bands.
	bgSamples := make([]int, 0, 12*w)
	for y := 0; y < 6; y++ {
		off := y * w
		for x := 0; x < w; x++ {
			bgSamples = append(bgSamples, int(gray[off+x]))
		}
	}
	for y := h - 6; y < h; y++ {
		off := y * w
		for x := 0; x < w; x++ {
			bgSamples = append(bgSamples, int(gray[off+x]))
		}
	}
	sort.Ints(bgSamples)
	bg := float64(bgSamples[len(bgSamples)/2])
	if bg > 85 {
		return 0, 0, false
	}

	var maxVal float64
	for y := 8; y < 36; y++ {
		off := y * w
		for x := 20; x < 100; x++ {
			if v := float64(gray[off+x]); v > maxVal {
				maxVal = v
			}
		}
	}
	if maxVal-bg < 65 {
		return 0, 0, false
	}

	// Verify left/right border regions outside the clock digits are also dark (rejects bright overlays/replays).
	var flankSum float64
	flankCount := 0
	for y := 8; y < 36; y++ {
		off := y * w
		for x := 2; x < 18; x++ {
			flankSum += float64(gray[off+x])
			flankCount++
		}
		for x := 102; x < 118; x++ {
			flankSum += float64(gray[off+x])
			flankCount++
		}
	}
	if flankSum/float64(flankCount) > 85 {
		return 0, 0, false
	}

	// Locate vertical digit span [y0, y1] using adaptive threshold.
	thr := bg + 0.42*(maxVal-bg)
	y0, y1 := -1, -1
	for y := 6; y < 38; y++ {
		off := y * w
		cnt := 0
		for x := 20; x < 100; x++ {
			if float64(gray[off+x]) > thr {
				cnt++
			}
		}
		if cnt >= 4 {
			if y0 < 0 {
				y0 = y
			}
			y1 = y
		}
	}
	if y0 < 0 || y1-y0 < 9 || y1-y0 > 24 {
		return 0, 0, false
	}

	// Search colon center cx in [52..62] to tolerate small stream crop jitter.
	bestAvg := -1.0
	bestMin := -1.0
	var bestDigits [4]int
	for cx := 52; cx <= 62; cx++ {
		if !hasColonSignature(gray, w, cx, y0, y1, bg, maxVal) {
			continue
		}
		var digits [4]int
		sumScore := 0.0
		minScore := 2.0
		for s := 0; s < 4; s++ {
			d, sc := matchDigitSlot(gray, w, h, cx+kplDigitSlotOffsets[s][0], cx+kplDigitSlotOffsets[s][1], y0, y1+1, bg, maxVal)
			digits[s] = d
			sumScore += sc
			if sc < minScore {
				minScore = sc
			}
		}
		avgScore := sumScore / 4.0
		if avgScore > bestAvg {
			bestAvg = avgScore
			bestMin = minScore
			bestDigits = digits
		}
	}

	if bestMin < 0.72 || bestAvg < 0.80 {
		return 0, 0, false
	}
	mm := bestDigits[0]*10 + bestDigits[1]
	ss := bestDigits[2]*10 + bestDigits[3]
	if mm > 59 || ss > 59 {
		return 0, 0, false
	}
	return mm*60 + ss, bestAvg, true
}

func hasColonSignature(gray []byte, w, cx, y0, y1 int, bg, maxVal float64) bool {
	// The colon ":" sits near [cx-1..cx+1] with upper/lower bright dots and a darker gap in the middle.
	span := y1 - y0 + 1
	if span < 8 {
		return false
	}
	midY := y0 + span/2
	upperMax := 0.0
	lowerMax := 0.0
	midMin := 255.0
	for dx := -1; dx <= 1; dx++ {
		x := cx + dx
		for y := y0 + 1; y < midY; y++ {
			if v := float64(gray[y*w+x]); v > upperMax {
				upperMax = v
			}
		}
		for y := midY + 1; y <= y1; y++ {
			if v := float64(gray[y*w+x]); v > lowerMax {
				lowerMax = v
			}
		}
		if v := float64(gray[midY*w+x]); v < midMin {
			midMin = v
		}
	}
	thr := bg + 0.30*(maxVal-bg)
	return upperMax > thr && lowerMax > thr && midMin < (upperMax+lowerMax)*0.45
}

func matchDigitSlot(gray []byte, w, h, x0, x1, y0, y1 int, bg, maxVal float64) (bestDigit int, bestScore float64) {
	bestScore = -2.0
	var patch [tplLen]float64
	denomRange := math.Max(1.0, maxVal-bg)
	for dx := -1; dx <= 1; dx++ {
		sx0, sx1 := x0+dx, x1+dx
		if sx0 < 0 || sx1 > w {
			continue
		}
		resamplePatch(gray, w, sx0, sx1, y0, y1, bg, denomRange, &patch)
		var sum float64
		for i := 0; i < tplLen; i++ {
			sum += patch[i]
		}
		mean := sum / tplLen
		var sq float64
		for i := 0; i < tplLen; i++ {
			patch[i] -= mean
			sq += patch[i] * patch[i]
		}
		norm := math.Sqrt(sq)
		if norm < 1e-6 {
			continue
		}
		invNorm := 1.0 / norm
		for d := 0; d < 10; d++ {
			var dot float64
			tpl := &kplNormTemplates[d]
			for i := 0; i < tplLen; i++ {
				dot += patch[i] * tpl[i]
			}
			sc := dot * invNorm
			if sc > bestScore {
				bestScore = sc
				bestDigit = d
			}
		}
	}
	return bestDigit, bestScore
}

func resamplePatch(gray []byte, w, x0, x1, y0, y1 int, bg, denomRange float64, out *[tplLen]float64) {
	srcW := float64(x1 - x0)
	srcH := float64(y1 - y0)
	for dy := 0; dy < tplHeight; dy++ {
		sy := float64(y0) + (float64(dy)+0.5)*srcH/float64(tplHeight) - 0.5
		if sy < float64(y0) {
			sy = float64(y0)
		}
		if sy > float64(y1-1) {
			sy = float64(y1 - 1)
		}
		iy0 := int(math.Floor(sy))
		iy1 := iy0 + 1
		if iy1 >= y1 {
			iy1 = y1 - 1
		}
		fy := sy - float64(iy0)

		for dx := 0; dx < tplWidth; dx++ {
			sx := float64(x0) + (float64(dx)+0.5)*srcW/float64(tplWidth) - 0.5
			if sx < float64(x0) {
				sx = float64(x0)
			}
			if sx > float64(x1-1) {
				sx = float64(x1 - 1)
			}
			ix0 := int(math.Floor(sx))
			ix1 := ix0 + 1
			if ix1 >= x1 {
				ix1 = x1 - 1
			}
			fx := sx - float64(ix0)

			v00 := float64(gray[iy0*w+ix0])
			v10 := float64(gray[iy0*w+ix1])
			v01 := float64(gray[iy1*w+ix0])
			v11 := float64(gray[iy1*w+ix1])
			v := (v00*(1-fx)+v10*fx)*(1-fy) + (v01*(1-fx)+v11*fx)*fy
			norm := (v - bg) / denomRange
			if norm < 0 {
				norm = 0
			} else if norm > 1 {
				norm = 1
			}
			out[dy*tplWidth+dx] = norm
		}
	}
}
