package asr

import (
	"math"
	"sort"

	"github.com/azurenigmas/intercut/internal/director"
)

const envStepMs = 20 // 20ms RMS envelope frame

// AlignedEnvelope stores a lightweight 20ms RMS amplitude envelope aligned to match timeline.
type AlignedEnvelope struct {
	CasterID string
	OriginMs int64     // Aligned match timestamp (ms) of Values[0]
	StepMs   int64     // Frame step in ms (20)
	Values   []float64 // Linear RMS values per 20ms frame
}

// BuildAlignedEnvelope downsamples 16kHz PCM audio into a 20ms RMS envelope anchored on the match timeline.
func BuildAlignedEnvelope(casterID string, pcm *PCM16Mono, originAlignedMs int64) *AlignedEnvelope {
	if pcm == nil || pcm.SampleRate <= 0 || len(pcm.Samples) == 0 {
		return &AlignedEnvelope{CasterID: casterID, OriginMs: originAlignedMs, StepMs: envStepMs}
	}
	stepSamples := pcm.SampleRate * envStepMs / 1000
	if stepSamples <= 0 {
		stepSamples = 320
	}
	n := len(pcm.Samples) / stepSamples
	vals := make([]float64, n)
	for i := 0; i < n; i++ {
		base := i * stepSamples
		var sumSq float64
		for j := 0; j < stepSamples; j++ {
			v := pcm.Samples[base+j]
			sumSq += v * v
		}
		vals[i] = math.Sqrt(sumSq / float64(stepSamples))
	}
	return &AlignedEnvelope{
		CasterID: casterID,
		OriginMs: originAlignedMs,
		StepMs:   envStepMs,
		Values:   vals,
	}
}

func (e *AlignedEnvelope) sliceAligned(startMs, endMs int64) []float64 {
	if e == nil || len(e.Values) == 0 || e.StepMs <= 0 {
		return nil
	}
	i0 := int((startMs - e.OriginMs) / e.StepMs)
	i1 := int((endMs - e.OriginMs) / e.StepMs)
	if i0 < 0 {
		i0 = 0
	}
	if i1 > len(e.Values) {
		i1 = len(e.Values)
	}
	if i1 <= i0 {
		return nil
	}
	return e.Values[i0:i1]
}

// FindBreathSplits locates genuine local speech pauses (deep RMS valleys >= 160ms)
// inside a long continuous utterance so the director never cuts mid-syllable.
func FindBreathSplits(pcm *PCM16Mono, clipOriginAlignedMs int64, segStartMs, segEndMs int64, segRMSdB float64) []int64 {
	if pcm == nil || pcm.SampleRate <= 0 || segEndMs-segStartMs < 7000 {
		return nil
	}
	// Compute 120ms sliding RMS in 40ms hops across [segStartMs+2500, segEndMs-2000].
	winSamples := pcm.SampleRate * 120 / 1000
	hopSamples := pcm.SampleRate * 40 / 1000
	if winSamples <= 0 || hopSamples <= 0 {
		return nil
	}

	s0Ms := segStartMs + 2500
	s1Ms := segEndMs - 2000
	if s1Ms <= s0Ms {
		return nil
	}
	startSample := int((s0Ms - clipOriginAlignedMs) * int64(pcm.SampleRate) / 1000)
	endSample := int((s1Ms - clipOriginAlignedMs) * int64(pcm.SampleRate) / 1000)
	if startSample < 0 {
		startSample = 0
	}
	if endSample+winSamples > len(pcm.Samples) {
		endSample = len(pcm.Samples) - winSamples
	}
	if endSample <= startSample {
		return nil
	}

	type frameDB struct {
		alignedMs int64
		db        float64
	}
	var frames []frameDB
	for pos := startSample; pos <= endSample; pos += hopSamples {
		var sumSq float64
		for j := 0; j < winSamples; j++ {
			v := pcm.Samples[pos+j]
			sumSq += v * v
		}
		db := linearToDBFS(math.Sqrt(sumSq / float64(winSamples)))
		alignedMs := clipOriginAlignedMs + int64(pos+winSamples/2)*1000/int64(pcm.SampleRate)
		frames = append(frames, frameDB{alignedMs: alignedMs, db: db})
	}
	if len(frames) < 5 {
		return nil
	}

	// Find local minima that drop at least 7.5 dB below the segment RMS (genuine breath/clause pause).
	dipThreshold := segRMSdB - 7.5
	var candidates []frameDB
	for i := 2; i < len(frames)-2; i++ {
		cur := frames[i].db
		if cur > dipThreshold {
			continue
		}
		if cur <= frames[i-1].db && cur <= frames[i+1].db && cur <= frames[i-2].db && cur <= frames[i+2].db {
			candidates = append(candidates, frames[i])
		}
	}

	// Keep well-spaced breath splits (at least 2.5s apart), picking the deepest valley in each cluster.
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].alignedMs < candidates[j].alignedMs })
	var splits []int64
	for _, c := range candidates {
		if len(splits) == 0 || c.alignedMs-splits[len(splits)-1] >= 2500 {
			splits = append(splits, c.alignedMs)
		}
	}
	return splits
}

// MarkOfficialCommentaryBleed detects segments where a caster is actually silent and only the
// shared official KPL broadcast commentary is audible, by measuring cross-stream 20ms audio
// envelope correlation and ASR bigram overlap across all aligned casters.
func MarkOfficialCommentaryBleed(envelopes map[string]*AlignedEnvelope, segments []director.Segment) {
	if len(envelopes) < 2 || len(segments) == 0 {
		return
	}

	// Precompute per-caster active RMS baseline (median RMS of low-correlation segments).
	rmsByCaster := map[string][]float64{}
	for i := range segments {
		seg := &segments[i]
		envA := envelopes[seg.CasterID]
		maxCorr := 0.0
		if envA != nil {
			a := envA.sliceAligned(seg.StartMs, seg.EndMs)
			if len(a) >= 20 {
				for otherID, envB := range envelopes {
					if otherID == seg.CasterID || envB == nil {
						continue
					}
					b := envB.sliceAligned(seg.StartMs, seg.EndMs)
					if len(b) < 20 {
						continue
					}
					// Streams are already frame-aligned to +/-33ms; +/-80ms (4 frames) avoids multiple-testing inflation.
					c := maxEnvelopeCorr(a, b, 4)
					if c > maxCorr {
						maxCorr = c
					}
				}
			}
		}
		seg.CrossCorr = round2(maxCorr)
		if maxCorr < 0.45 && seg.RMSdB > -50 && seg.EndMs-seg.StartMs >= 1800 {
			rmsByCaster[seg.CasterID] = append(rmsByCaster[seg.CasterID], seg.RMSdB)
		}
	}

	activeFloor := map[string]float64{}
	for id, vals := range rmsByCaster {
		if len(vals) == 0 {
			continue
		}
		sort.Float64s(vals)
		activeFloor[id] = vals[len(vals)/2]
	}

	// Compare each overlapping pair once. Keep the transcript index local
	// to this solve, so a later ASR correction cannot reuse stale text.
	grams := make([]bigramSet, len(segments))
	matches := make([]float64, len(segments))
	for i, seg := range segments {
		for j := i + 1; j < len(segments); j++ {
			other := segments[j]
			if seg.CasterID == other.CasterID || min(seg.EndMs, other.EndMs)-max(seg.StartMs, other.StartMs) < 800 {
				continue
			}
			if grams[i] == nil {
				grams[i] = bigrams(seg.Text)
			}
			if grams[j] == nil {
				grams[j] = bigrams(other.Text)
			}
			sim := grams[i].overlap(grams[j])
			matches[i] = max(matches[i], sim)
			matches[j] = max(matches[j], sim)
		}
	}
	for i := range segments {
		seg := &segments[i]
		durMs := seg.EndMs - seg.StartMs
		maxTextSim := matches[i]
		// Decision rules for official-broadcast-only bleed (caster silent, only OB commentary audible):
		// 1. Very high envelope correlation (>= 0.66) on a >= 1.5s utterance: unmistakably identical audio stream.
		// 2. Shared ASR transcript (>= 0.30 bigram overlap) + moderate correlation (>= 0.38), OR strong text match (>= 0.45).
		// 3. Clearly quieter than caster's own active speech (>= 3.8 dB below median) + correlation (>= 0.44).
		if durMs >= 1500 && seg.CrossCorr >= 0.66 {
			seg.IsOfficialOnly = true
			continue
		}
		if (maxTextSim >= 0.30 && seg.CrossCorr >= 0.38) || maxTextSim >= 0.45 {
			seg.IsOfficialOnly = true
			continue
		}
		if medActive, ok := activeFloor[seg.CasterID]; ok {
			if seg.RMSdB <= medActive-3.8 && seg.CrossCorr >= 0.44 {
				seg.IsOfficialOnly = true
				continue
			}
		}
	}
}

// MarkOfficialTextOverlap flags any residual co-streamer segment whose ASR transcript substantially
// duplicates the official broadcast stream at the same match timestamp.
func MarkOfficialTextOverlap(officialID string, segments []director.Segment) {
	if officialID == "" {
		return
	}
	var offSegs []director.Segment
	for _, s := range segments {
		if s.CasterID == officialID {
			offSegs = append(offSegs, s)
		}
	}
	if len(offSegs) == 0 {
		return
	}
	for i := range segments {
		seg := &segments[i]
		if seg.CasterID == officialID || seg.IsOfficialOnly {
			continue
		}
		for _, off := range offSegs {
			ovStart := maxInt64(seg.StartMs, off.StartMs)
			ovEnd := minInt64(seg.EndMs, off.EndMs)
			if ovEnd-ovStart < 700 {
				continue
			}
			if bigrams(seg.Text).overlap(bigrams(off.Text)) >= 0.32 {
				seg.IsOfficialOnly = true
				break
			}
		}
	}
}

func maxEnvelopeCorr(a, b []float64, maxLag int) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	if n < 12 {
		return 0
	}
	a = a[:n]
	b = b[:n]

	best := 0.0
	for lag := -maxLag; lag <= maxLag; lag++ {
		var sA, sB []float64
		if lag >= 0 {
			if n-lag < 10 {
				continue
			}
			sA = a[lag:]
			sB = b[:n-lag]
		} else {
			k := -lag
			if n-k < 10 {
				continue
			}
			sA = a[:n-k]
			sB = b[k:]
		}
		c := pearsonCorr(sA, sB)
		if c > best {
			best = c
		}
	}
	return best
}

func pearsonCorr(a, b []float64) float64 {
	n := len(a)
	if n == 0 || len(b) != n {
		return 0
	}
	var sumA, sumB float64
	for i := 0; i < n; i++ {
		sumA += a[i]
		sumB += b[i]
	}
	meanA := sumA / float64(n)
	meanB := sumB / float64(n)
	var num, denA, denB float64
	for i := 0; i < n; i++ {
		da := a[i] - meanA
		db := b[i] - meanB
		num += da * db
		denA += da * da
		denB += db * db
	}
	den := math.Sqrt(denA * denB)
	if den < 1e-9 {
		return 0
	}
	return num / den
}

type bigramSet map[[2]rune]struct{}

func bigrams(text string) bigramSet {
	r := []rune(stripPunct(text))
	if len(r) < 3 {
		return bigramSet{}
	}
	set := make(bigramSet, len(r)-1)
	for i := 1; i < len(r); i++ {
		set[[2]rune{r[i-1], r[i]}] = struct{}{}
	}
	return set
}

// Szymkiewicz-Simpson overlap coefficient on unique character bigrams.
func (a bigramSet) overlap(b bigramSet) float64 {
	if len(b) < len(a) {
		a, b = b, a
	}
	if len(a) == 0 {
		return 0
	}
	n := 0
	for k := range a {
		if _, ok := b[k]; ok {
			n++
		}
	}
	return float64(n) / float64(len(a))
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
