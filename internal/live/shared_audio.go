package live

import (
	"slices"
	"weak"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

// Weak lane identities prevent prior captures from being pinned by the
// cache. Native sample coordinates also change on clock corrections.
type openingKey struct {
	left, right weak.Pointer[lane]
	a, b, later int64
}
type matchPair struct{ first, last float64 }
type openingCache map[openingKey]matchPair

// Compare the start of a closed turn with synchronous, unprocessed audio.
// Unlike RMS peaks, several matching waveform blocks are unlikely to come
// from two people independently calling the same play. Use only buffered
// samples. Never send a waveform or identity off the machine.
func (p *programme) sharedOpening(in *tracking, tracks map[string]*tracking, start, end int64) (float64, float64) {
	const rate = 2000
	const lag = rate * 250 / 1000
	const block = rate / 5
	const count = 5
	const size = block * count
	var raw [(size + 2*lag) * (analysisRate / rate)]float32
	read := func(t *tracking, offset int64, dst []float32) bool {
		if t == nil || t.lane.pcm == nil {
			return false
		}
		at := t.aligned(start*16, analysisRate) + offset
		data := raw[:len(dst)*8]
		if !t.lane.pcm.Read(at, data) {
			return false
		}
		for j := range dst {
			a := data[j*8 : j*8+8]
			dst[j] = a[0] + a[1] + a[2] + a[3] + a[4] + a[5] + a[6] + a[7]
		}
		return true
	}
	var own [size]float32
	if !read(in, 0, own[:]) {
		return -1, -1
	}
	var tail [size]float32
	later := min(1200, end-start-1000) * 16
	if later < 0 || !read(in, later, tail[:]) {
		return -1, -1
	}
	best, otherBest := -1.0, -1.0
	complete := true
	for _, other := range tracks {
		if other == in || !relayClock(other) {
			continue
		}
		key := openingKey{weak.Make(in.lane), weak.Make(other.lane), in.aligned(start*16, analysisRate), other.aligned(start*16, analysisRate), later}
		if pair, ok := p.openings[key]; ok {
			best = max(best, pair.first)
			otherBest = max(otherBest, pair.last)
			continue
		}
		var ref [size + 2*lag]float32
		if !read(other, -lag*8, ref[:]) {
			complete = false
			continue
		}
		var scores [count]float64
		for i := range scores {
			scores[i] = peakMatch(own[i*block:(i+1)*block], ref[i*block:(i+1)*block+2*lag])
		}
		slices.Sort(scores[:])
		first := scores[count/2]
		best = max(best, first)
		if !read(other, later-lag*8, ref[:]) {
			complete = false
			continue
		}
		for i := range scores {
			scores[i] = peakMatch(tail[i*block:(i+1)*block], ref[i*block:(i+1)*block+2*lag])
		}
		slices.Sort(scores[:])
		otherBest = max(otherBest, scores[count/2])
		if p.openings == nil || len(p.openings) >= 256 {
			p.openings = make(openingCache)
		}
		p.openings[key] = matchPair{first, scores[count/2]}
	}
	if !complete && best >= 0 {
		otherBest = 1
	} // incomplete peers cannot justify a rescue
	return best, otherBest
}

// Squared normalised correlation, independent of both gain and polarity.
func peakMatch(a, b []float32) float64 {
	var x, y, best float64
	for i, v := range a {
		x += float64(v) * float64(v)
		y += float64(b[i]) * float64(b[i])
	}
	if x < 1e-8 {
		return 0
	}
	for i := 0; i <= len(b)-len(a); i++ {
		if i > 0 {
			l, r := float64(b[i-1]), float64(b[i+len(a)-1])
			y += r*r - l*l
		}
		if y < 1e-8 {
			continue
		}
		window := b[i : i+len(a)]
		var sum float64
		for j, v := range a {
			sum += float64(v) * float64(window[j])
		}
		best = max(best, sum*sum/(x*y))
	}
	return best
}

// Inspect reachable starts throughout the horizon, including those that
// will only be considered after the next solve. Strong waveform matches
// corroborate bleed. A weak match alone cannot override an identical
// transcript or the high-confidence envelope veto.
func (p *programme) checkSharedOpenings(segments []director.Segment, tracks map[string]*tracking, rules cutPolicy, start int64) {
	for i, s := range segments {
		if s.CasterID == p.active.source.profile.ID || !s.CleanStart || !s.CleanEnd || s.IsAdOrFiller || s.StartMs < start || s.EndMs-s.StartMs < 1000 || s.CrossCorr >= .66 {
			continue
		}
		in := tracks[s.CasterID]
		if !relayClock(in) {
			continue
		}
		through := (s.StartMs - onsetGuardMS) * 48
		if _, ok := relaySeam(p.active.track, in, (s.StartMs-rules.LeadGraceMs)*48, max(p.cursor+media.LiveRate/4, (s.StartMs-relayLead(in))*48), relayLatest(in, through), through); !ok {
			continue
		}
		first, last := p.sharedOpening(in, tracks, s.StartMs, s.EndMs)
		if first < 0 || last < 0 {
			continue
		}
		if first >= .62*.62 && last >= .46*.46 || first >= .96*.96 || first >= .60*.60 && (s.CrossCorr >= .44 || s.RMSdB < -28) {
			segments[i].IsOfficialOnly = true
		} else if max(first, last) < .44*.44 && s.RMSdB > -30 && !repeatsPeer(s, segments) {
			segments[i].IsOfficialOnly = false
		}
	}
}

func repeatsPeer(s director.Segment, segments []director.Segment) bool {
	for _, peer := range segments {
		if peer.CasterID != s.CasterID && min(s.EndMs, peer.EndMs)-max(s.StartMs, peer.StartMs) >= 800 &&
			(peer.Text == s.Text || director.RedundancyScore(s.Text, peer.Text) >= .65) {
			return true
		}
	}
	return false
}
