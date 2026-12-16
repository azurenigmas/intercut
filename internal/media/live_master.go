package media

import (
	"math"
	"time"
)

const (
	LiveRate     = 48000
	LiveChannels = 2
	LiveFade     = 1440 // 30 ms
	liveHop      = LiveRate / 10
)

type LiveBudget struct {
	Delay, Director, Master time.Duration
}

func (b LiveBudget) lookahead() int {
	// A direct feed uses only the current loudness block and peak limiter.
	if b == (LiveBudget{}) {
		return 0
	}
	return max(25, int(b.Master/(100*time.Millisecond)))
}

func Budget(seconds int) LiveBudget {
	switch seconds {
	case 12:
		return LiveBudget{12 * time.Second, 6 * time.Second, 2500 * time.Millisecond}
	case 30:
		return LiveBudget{30 * time.Second, 16 * time.Second, 4 * time.Second}
	default:
		return LiveBudget{60 * time.Second, 40 * time.Second, 6 * time.Second}
	}
}

type liveHopData struct {
	pcm   []float32
	power float64
}

// LiveMaster owns an unbroken sample stream. Its input can be any number of
// stereo frames; the loudness grid and peak limiter never reset at block edges.
type LiveMaster struct {
	cfg                          LookaheadMasterConfig
	look                         int
	filters                      [2][2]kWeightBiquad
	hops                         []liveHopData
	base, next                   int64
	lastGain, lastBase, gateGain float64
	started                      bool
	build                        liveHopData
	peak                         liveLimiter
	level                        liveLevelMeter
}

func NewLiveMaster(cfg LookaheadMasterConfig, budget LiveBudget) *LiveMaster {
	cfg = cfg.withDefaults()
	m := &LiveMaster{cfg: cfg, look: budget.lookahead()}
	for ch := range 2 {
		m.filters[ch] = [2]kWeightBiquad{newKWeightStage1(), newKWeightStage2()}
	}
	for ch := range 2 {
		m.level.filters[ch] = [2]kWeightBiquad{newKWeightStage1(), newKWeightStage2()}
	}
	m.level.bias = 1.6
	m.peak = newLiveLimiter(cfg.TruePeakDB)
	return m
}

func (m *LiveMaster) SetBudget(b LiveBudget, emit func([]float32)) {
	m.look = b.lookahead()
	m.release(emit)
}

func (m *LiveMaster) Push(pcm []float32, emit func([]float32)) {
	for i := 0; i+1 < len(pcm); i += 2 {
		m.build.pcm = append(m.build.pcm, pcm[i], pcm[i+1])
		for ch := range 2 {
			f := &m.filters[ch]
			y := f[1].step(f[0].step(float64(pcm[i+ch])))
			m.build.power += y * y
		}
		if len(m.build.pcm) != liveHop*2 {
			continue
		}
		m.hops = append(m.hops, m.build)
		m.build = liveHopData{}
		m.release(emit)
	}
}

func (m *LiveMaster) release(emit func([]float32)) {
	for m.base+int64(len(m.hops))-m.next > int64(m.look) {
		m.emitHop(emit)
	}
}

func (m *LiveMaster) raw(h int64) float64 {
	var p float64
	n := 0
	start := max(m.base, h-8)
	end := min(m.base+int64(len(m.hops))-1, h+8)
	for i := start; i <= end; i++ {
		p += m.hops[i-m.base].power
		n++
	}
	if n == 0 || p <= 1e-12 {
		return m.gateGain
	}
	lufs := -0.691 + 10*math.Log10(p/float64(n*liveHop))
	if lufs < m.cfg.GateLUFS {
		return m.gateGain
	}
	return min(m.cfg.MaxGainDB, max(m.cfg.MinGainDB, m.cfg.TargetLUFS-lufs))
}

func (m *LiveMaster) smooth(h int64) float64 {
	var sum float64
	for d := int64(-5); d <= 5; d++ {
		i := max(0, h+d)
		sum += float64(6-absInt(int(d))) * m.raw(i)
	}
	return sum / 36
}

func (m *LiveMaster) emitHop(emit func([]float32)) {
	gain := m.smooth(m.next)
	step := m.cfg.MaxSlewDBSec / 10
	available := m.base + int64(len(m.hops)) - 1
	for j := m.next + 1; j <= available-13; j++ {
		gain = min(gain, m.smooth(j)+step*float64(j-m.next))
	}
	if !m.started {
		m.lastBase = gain
		m.lastGain = min(m.cfg.MaxGainDB, max(m.cfg.MinGainDB, gain+m.level.bias))
		m.started = true
	}
	base := min(m.lastBase+step, max(m.lastBase-step, gain))
	target := min(m.cfg.MaxGainDB, max(m.cfg.MinGainDB, base+m.level.bias))
	gain = min(m.lastGain+step, max(m.lastGain-step, target))
	compensation := (m.lastGain - m.lastBase + gain - base) / 2
	m.lastBase = base
	chunk := m.hops[m.next-m.base].pcm
	for i := range liveHop {
		g := m.lastGain + (gain-m.lastGain)*float64(i+1)/liveHop
		scale := float32(math.Pow(10, g/20))
		chunk[i*2] *= scale
		chunk[i*2+1] *= scale
	}
	m.lastGain = gain
	m.gateGain = m.raw(m.next)
	m.next++
	if m.next-m.base > 14 {
		m.hops[0] = liveHopData{}
		m.hops = m.hops[1:]
		m.base++
	}
	if out := m.peak.push(chunk); len(out) > 0 {
		m.level.update(out, m.cfg.TargetLUFS, compensation)
		emit(out)
	}
}

type peakBound struct {
	at   int64
	gain float64
}

type liveLimiter struct {
	pending           []float32
	history           [tpTapsPerPh * 2]float32
	first, calculated int64
	minima            []peakBound
	caps              []float64
	look              int64
	past, ceiling     float64
	relative          [tpTapsPerPh]float64
}

const limiterAttack = math.Ln10 / (20 * (LiveRate / 1000)) // 1 dB/ms
const limiterRelease = limiterAttack / 3
const limiterInputLimit = 16

func newLiveLimiter(ceilingDB float64) liveLimiter {
	l := liveLimiter{ceiling: math.Pow(10, (ceilingDB-.05)/20)}
	for k := range l.relative {
		l.relative[k] = math.Expm1(limiterAttack * float64(absInt(k-(tpHalfTaps-1))))
	}
	worst := float64(limiterInputLimit)
	for phase := 1; phase < tpPhases; phase++ {
		var magnitude float64
		for k, tap := range tpPolyphase[phase] {
			magnitude += math.Abs(tap) * (1 + l.relative[k])
		}
		worst = max(worst, limiterInputLimit*magnitude)
	}
	// Peaks farther away cannot require a lower gain than the local
	// attack cone once the maximum possible attenuation fits in the lookahead.
	l.look = max(1, int64(math.Ceil(math.Log(worst/l.ceiling)/limiterAttack))+1)
	l.caps = make([]float64, l.look+1)
	return l
}

func (l *liveLimiter) input(i int64, ch int) float64 {
	k := (i-l.first)*2 + int64(ch)
	if k < 0 {
		i := int64(len(l.history)) + k
		if i >= 0 {
			return float64(l.history[i])
		}
		return 0
	}
	return float64(l.pending[k])
}

// A signed reconstruction is the peak for locally constant gain. The
// small remainder bounds gain variation across the interpolation support.
// The exponential attack/release cones below make that bound hold even at
// a transient and across separate calls to push.
func (l *liveLimiter) bound(center int64) float64 {
	peak := max(math.Abs(l.input(center, 0)), math.Abs(l.input(center, 1)))
	for phase := 1; phase < tpPhases; phase++ {
		for ch := range 2 {
			var signed, margin float64
			for k, tap := range tpPolyphase[phase] {
				i := center + int64(k-(tpHalfTaps-1))
				weighted := l.input(i, ch) * tap
				signed += weighted
				margin += math.Abs(weighted) * l.relative[k]
			}
			peak = max(peak, math.Abs(signed)+margin)
		}
	}
	if peak <= l.ceiling {
		return 0
	}
	return math.Log(l.ceiling / peak)
}

func (l *liveLimiter) push(pcm []float32) []float32 {
	for _, x := range pcm {
		l.pending = append(l.pending, min(limiterInputLimit, max(-limiterInputLimit, x)))
	}
	n := len(l.pending)/2 - int(l.look) - tpTapsPerPh
	if n <= 0 {
		return nil
	}
	out := make([]float32, n*2)
	for i := 0; i < n; i++ {
		at := l.first + int64(i)
		for l.calculated <= at+l.look {
			cap := l.bound(l.calculated)
			l.caps[l.calculated%int64(len(l.caps))] = cap
			b := peakBound{l.calculated, cap + limiterAttack*float64(l.calculated)}
			for len(l.minima) > 0 && l.minima[len(l.minima)-1].gain >= b.gain {
				l.minima = l.minima[:len(l.minima)-1]
			}
			l.minima = append(l.minima, b)
			l.calculated++
		}
		for l.minima[0].at < at {
			l.minima = l.minima[1:]
		}
		l.past = min(l.past+limiterRelease, l.caps[at%int64(len(l.caps))])
		future := l.minima[0].gain - limiterAttack*float64(at)
		gain := float32(math.Exp(min(l.past, future)))
		out[i*2] = l.pending[i*2] * gain
		out[i*2+1] = l.pending[i*2+1] * gain
	}
	if n*2 >= len(l.history) {
		copy(l.history[:], l.pending[n*2-len(l.history):n*2])
	} else {
		copy(l.history[:], l.history[n*2:])
		copy(l.history[len(l.history)-n*2:], l.pending[:n*2])
	}
	l.first += int64(n)
	copy(l.pending, l.pending[n*2:])
	l.pending = l.pending[:len(l.pending)-n*2]
	return out
}

// BlendLive applies the gain ramp at an absolute position within the fade.
// The precomputed correlation and position remain constant across PCM blocks.
func BlendLive(dst, old, next []float32, first int, correlation float64) {
	for i := 0; i < len(dst)/2; i++ {
		t := min(1, max(0, float64(first+i)/float64(LiveFade-1)))
		a, b := math.Cos(t*math.Pi/2), math.Sin(t*math.Pi/2)
		norm := math.Sqrt(1 + 2*a*b*max(0, correlation))
		for ch := range 2 {
			k := i*2 + ch
			dst[k] = float32((a*float64(old[k]) + b*float64(next[k])) / norm)
		}
	}
}

func LiveCorrelation(a, b []float32) float64 {
	var aa, bb, ab float64
	for i, v := range a {
		x, y := float64(v), float64(b[i])
		aa += x * x
		bb += y * y
		ab += x * y
	}
	if aa*bb < 1e-20 {
		return 0
	}
	return min(1, max(-1, ab/math.Sqrt(aa*bb)))
}

// liveLevelMeter applies causal feedback from the already emitted audio.
// The meter uses the same 400 ms windows and two gates as the offline
// loudness measurement, with a bounded rolling history for live operation.
type liveLevelMeter struct {
	filters              [2][2]kWeightBiquad
	moment               [4]float64
	powers               [100]float64
	count, hops, next, n int
	energy, bias         float64
}

func (m *liveLevelMeter) update(pcm []float32, target, compensation float64) {
	basePower := math.Pow(10, -compensation/10)
	for i := 0; i < len(pcm); i += 2 {
		for ch := range 2 {
			f := &m.filters[ch]
			y := f[1].step(f[0].step(float64(pcm[i+ch])))
			m.energy += y * y * basePower
		}
		m.count++
		if m.count == liveHop {
			m.completeHop(target)
		}
	}
}

func (m *liveLevelMeter) completeHop(target float64) {
	m.moment[m.hops%len(m.moment)] = m.energy / liveHop
	m.hops++
	m.count, m.energy = 0, 0
	if m.hops < len(m.moment) {
		return
	}
	var power float64
	for _, e := range m.moment {
		power += e
	}
	power /= float64(len(m.moment))
	if power <= math.Pow(10, (-70+.691)/10) {
		return
	}
	m.powers[m.next] = power
	m.next = (m.next + 1) % len(m.powers)
	m.n = min(m.n+1, len(m.powers))
	if m.n < 12 {
		return
	}
	var sum float64
	for _, e := range m.powers[:m.n] {
		sum += e
	}
	gate := sum / (10 * float64(m.n))
	if power < gate {
		return
	}
	sum = 0
	var count int
	for _, e := range m.powers[:m.n] {
		if e >= gate {
			sum += e
			count++
		}
	}
	actual := -0.691 + 10*math.Log10(sum/float64(count))
	desired := min(8, max(-8, target-actual))
	m.bias += .05 * (desired - m.bias)
}
