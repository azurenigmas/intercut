package content

import "math"

// Signature describes the central broadcast image, away from typical
// facecams, chat and watermarks. It carries neither audio nor timing offsets.
type Signature [20 * 12]byte

func Fingerprint(gray []byte) (s Signature) {
	if len(gray) != Width*Height {
		return
	}
	for i := range s {
		start := (24+i/20*16)*Width + 53 + i%20*16
		var sum int
		for row := 1; row < 16; row += 3 {
			for col := 1; col < 16; col += 3 {
				sum += int(gray[start+row*Width+col])
			}
		}
		s[i] = byte(sum / 25)
	}
	return
}

// Reject blank transitions and require agreement on both halves so a
// shared scoreboard, chat box or small embedded video cannot dominate.
func (s *Signature) Similarity(other *Signature) float64 {
	result := 1.0
	for half := range 2 {
		var xx, yy, xy, x, y float64
		const n = len(Signature{}) / 2
		for i := half * n; i < (half+1)*n; i++ {
			a, b := float64(s[i]), float64(other[i])
			x += a
			y += b
			xx += a * a
			yy += b * b
			xy += a * b
		}
		vx, vy := xx-x*x/float64(n), yy-y*y/float64(n)
		if min(vx, vy) < float64(n)*16*16 {
			return 0
		}
		result = min(result, (xy-x*y/float64(n))/math.Sqrt(vx*vy))
	}
	return max(0, result)
}
