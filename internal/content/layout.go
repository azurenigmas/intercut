package content

import "math"

// ObserverLayout checks the bilateral five-player HUD without comparing
// season artwork, logos, fonts, scores or team names. It requires independent
// live confirmation. A timer, minimap or single column isn't sufficient.
func ObserverLayout(y []byte) bool {
	if len(y) != Width*Height {
		return false
	}
	// A pair of high-contrast stat strips and a smaller central clock.
	if !statStrip(y, 126, 3, 50, 13) || !statStrip(y, 250, 3, 50, 13) || !statStrip(y, 205, 10, 16, 9) {
		return false
	}
	left, right := profile(y, 3), profile(y, Width-34)
	// Both sides must repeat at the same pitch, not just have similar texture.
	for pitch := 20; pitch <= 28; pitch++ {
		a := periodicity(&left, pitch)
		if a < .42 {
			continue
		}
		if b := periodicity(&right, pitch); b >= .42 && a+b >= 1.08 {
			return true
		}
	}
	return false
}

func statStrip(y []byte, x, top, w, h int) bool {
	var dark, light int
	for row := top; row < top+h; row++ {
		i := row*Width + x
		for _, v := range y[i : i+w] {
			if v < 70 {
				dark++
			}
			if v > 125 {
				light++
			}
		}
	}
	n := w * h
	return dark*2 >= n && light*25 >= n && light*3 <= n
}

type side [120]float64

// Average across a player card, then suppress broad luminance gradients.
// Repeated borders and text baselines survive changes of hero portraits.
func profile(y []byte, x int) (p side) {
	var rows [len(p) + 8]float64
	for j := range rows {
		i := (76+j)*Width + x
		var sum int
		for _, v := range y[i : i+31] {
			sum += int(v)
		}
		rows[j] = float64(sum) / 31
	}
	for j := range p {
		p[j] = rows[j+4] - (rows[j]+rows[j+8])*.5
	}
	return
}

func periodicity(p *side, pitch int) float64 {
	var xx, yy, xy float64
	n := len(p) - pitch
	for i, a := range p[:n] {
		b := p[i+pitch]
		xx += a * a
		yy += b * b
		xy += a * b
	}
	if min(xx, yy) < float64(n)*100 {
		return 0
	}
	return xy / math.Sqrt(xx*yy)
}

// Moving ignores the outer HUD and usual camera positions. A continually
// re-encoded still may have noise or a changing chat overlay.
func (s *Signature) Moving(prev *Signature) bool {
	var changed int
	for row := 1; row < 11; row++ {
		for col := 2; col < 18; col++ {
			i := row*20 + col
			if d := int(s[i]) - int(prev[i]); d > 5 || d < -5 {
				changed++
				if changed >= 8 {
					return true
				}
			}
		}
	}
	return false
}
