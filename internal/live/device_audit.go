package live

import (
	"math"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/media"
)

// deviceAudit correlates short WASAPI loopback windows against programme
// samples. Only timing measurements leave memory.
type deviceAudit struct {
	mu          sync.Mutex
	programme   []float32
	first       int64
	matchTime   time.Time
	matchSample int64
	score       float64
}

func (a *deviceAudit) add(output []float32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := 0; i < len(output); i += 2 {
		a.programme = append(a.programme, (output[i]+output[i+1])*.5)
	}
	limit := media.LiveRate * 4
	if len(a.programme) > limit {
		n := len(a.programme) - limit
		copy(a.programme, a.programme[n:])
		a.programme = a.programme[:limit]
		a.first += int64(n)
	}
}

func (a *deviceAudit) match(stamp time.Time, samples []float32, rough int64) bool {
	a.mu.Lock()
	first := a.first
	programme := append([]float32(nil), a.programme...)
	a.mu.Unlock()
	if len(samples) < 1024 || len(programme) < len(samples) {
		return false
	}
	low := int(max(0, rough-first-media.LiveRate/4))
	high := int(min(int64(len(programme)-len(samples)), rough-first+media.LiveRate/4))
	if high < low {
		return false
	}
	score := func(pos, step int) float64 {
		var aa, bb, ab float64
		for i := 0; i < len(samples); i += step {
			x, y := float64(samples[i]), float64(programme[pos+i])
			aa += x * x
			bb += y * y
			ab += x * y
		}
		if aa*bb < 1e-10 {
			return 0
		}
		return ab / math.Sqrt(aa*bb)
	}
	best := 0.0
	pos := low
	for i := low; i <= high; i += 4 {
		if v := score(i, 12); v > best {
			best, pos = v, i
		}
	}
	centre := pos
	for i := max(low, centre-5); i <= min(high, centre+5); i++ {
		if v := score(i, 3); v >= best-.001 {
			best, pos = v, i
		}
	}
	if best < .83 {
		return false
	}
	a.mu.Lock()
	a.matchTime, a.matchSample, a.score = stamp, first+int64(pos), best
	a.mu.Unlock()
	return true
}

func (a *deviceAudit) position(now time.Time) (float64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delta := now.Sub(a.matchTime)
	if a.score == 0 || delta < 0 || delta > 1500*time.Millisecond {
		return 0, false
	}
	return float64(a.matchSample) + delta.Seconds()*media.LiveRate, true
}
