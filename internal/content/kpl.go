// Package content verifies broadcast graphics on sparse luma samples. It
// deliberately has no room metadata, platform or network dependencies.
package content

import (
	_ "embed"
	"encoding/binary"
	"math"
)

const Width, Height = 426, 240

//go:generate python -X utf8 ../../scripts/content-templates.py
//go:embed kpl.ncc
var templates []byte

type patch struct {
	x, y, w, h    int
	values        []byte
	sum, variance int64
}

var bank = func() map[string]patch {
	m := map[string]patch{}
	for b := templates; len(b) > 0; {
		n := int(b[0])
		name := string(b[1 : 1+n])
		b = b[n+1:]
		p := patch{x: int(binary.LittleEndian.Uint16(b)), y: int(b[2]), w: int(b[3]), h: int(b[4])}
		count := p.w * p.h
		p.values = b[5 : 5+count]
		for _, v := range p.values {
			p.sum += int64(v)
			p.variance += int64(v) * int64(v)
		}
		p.variance = p.variance*int64(count) - p.sum*p.sum
		m[name] = p
		b = b[5+count:]
	}
	return m
}()

// Zero-mean normalized cross-correlation. A small local search absorbs
// rounding differences between scaled renditions. Reject flat patches.
func (p patch) similarity(y []byte) float64 {
	var best float64
	n := int64(len(p.values))
	for dy := max(-4, -p.y); dy <= min(2, Height-p.y-p.h); dy++ {
		for dx := -1; dx <= 1; dx++ {
			var sum, sq, dot int64
			for row := 0; row < p.h; row++ {
				start := (p.y+dy+row)*Width + p.x + dx
				for j, b := range y[start : start+p.w] {
					v := int64(b)
					sum += v
					sq += v * v
					dot += v * int64(p.values[row*p.w+j])
				}
			}
			variance := n*sq - sum*sum
			if variance > n*n*100 {
				best = max(best, float64(n*dot-p.sum*sum)/math.Sqrt(float64(variance)*float64(p.variance)))
			}
		}
	}
	return best
}

type Evidence struct {
	Feature string
	Score   float64
}

// Inspect accepts one full-range gray thumbnail. A minimap or a running
// timer alone is also found in personal gameplay and never suffices.
func Inspect(y []byte) Evidence {
	if len(y) != Width*Height {
		return Evidence{}
	}
	var dark, bright, detail int
	for row := 40; row < 200; row += 5 {
		for x := 45; x < 380; x += 5 {
			i := row*Width + x
			if y[i] < 65 {
				dark++
			}
			if y[i] > 145 {
				bright++
			}
			if d := int(y[i]) - int(y[i+4]); d > 16 || d < -16 {
				detail++
			}
		}
	}
	if detail < 24 {
		return Evidence{"flat", 0}
	}
	ncc := func(name string) float64 { return bank[name].similarity(y) }
	// Independent left/right score ornaments and the central VS glyph.
	if vs := ncc("versus"); vs > .60 {
		sides := min(ncc("leftScore"), ncc("rightScore"))
		if sides > .57 {
			return Evidence{"scoreboard", .5 * (vs + sides)}
		}
	}
	if title := ncc("povTitle"); title > .78 && ncc("povPanel") > .67 {
		return Evidence{"player-view", title}
	}
	// In BP the central tournament mark and panel stay fixed even as
	// the team names, draft portraits, countdown and side choices change.
	if panel := max(ncc("draft"), ncc("draftFull")); panel > .62 {
		if vs := max(ncc("draftVS"), ncc("pick")); vs > .62 {
			return Evidence{"draft", (panel + vs) / 2}
		}
	}
	if logo := max(ncc("replay"), min(ncc("replayHUD"), ncc("replayRight"))); logo > .70 && ncc("mvp") > .60 {
		return Evidence{"replay", logo}
	}
	if bright > 550 {
		if pair := max(min(ncc("win"), max(ncc("loss"), ncc("reviewVS"))), min(ncc("resultWin"), ncc("resultLoss"))); pair > .70 {
			return Evidence{"review", pair}
		}
		if title := ncc("result"); title > .87 {
			return Evidence{"statistics", title}
		}
	}
	// Only the event production bugs (not a platform watermark) over a
	// textured stage with both highlights and deep shadows.
	if dark > 500 && detail > 80 && (bright > 50 || detail > 250) {
		if logo := max(ncc("studio"), ncc("arena"), ncc("desk")); logo >= Hold {
			return Evidence{"stage", logo}
		}
	}
	return Evidence{"unrecognized", 0}
}
