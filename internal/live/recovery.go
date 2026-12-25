package live

import (
	"time"

	"github.com/azurenigmas/intercut/internal/media"
)

// A full output queue is normal during pause. Only a starving programme
// with no progress may retire a stuck decoder. Keep the input ring alive.
func (p *programme) stalled(now time.Time) bool {
	s := p.session
	if p.lastProgress.IsZero() || p.lastCursor != p.cursor || p.emitted-s.heard.Load() > media.LiveRate/8 {
		p.lastCursor, p.lastProgress = p.cursor, now
		return false
	}
	if now.Sub(p.lastProgress) < 2*time.Second {
		return false
	}
	p.active.source.retryAfter = now.Add(2 * time.Second)
	s.RequestRefresh()
	p.resetOutput()
	return true
}

// Bridge a verified PCM hole with a short ramp, even when a block ends
// inside the ramp. The normal transition instead uses BlendLive.
type gapEnvelope struct {
	last, from [2]float32
	missing    bool
	left       int
}

func (g *gapEnvelope) apply(out []float32, missing bool) bool {
	const ramp = media.LiveRate / 200
	if g.missing != missing {
		g.left, g.from, g.missing = ramp, g.last, missing
	}
	touched := false
	for i := 0; i < len(out) && g.left > 0; i += 2 {
		a := float32(g.left) / ramp
		for c := range 2 {
			out[i+c] = a*g.from[c] + (1-a)*out[i+c]
		}
		g.left--
		touched = true
	}
	copy(g.last[:], out[len(out)-2:])
	return touched
}
