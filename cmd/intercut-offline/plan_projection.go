package main

import (
	"math"
	"sort"
	"strings"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

// plannedPhrase is one complete sentence that is actually covered by the
// final planned EDL. Its samples are relative to the start of the rendered
// sequence (half-open, 48 kHz mono count) and its match times are on the plan
// timeline. It never implies that a live session heard the sentence.
type plannedPhrase struct {
	Segment      director.Segment
	CutIndex     int
	CutReason    string
	CasterLabel  string
	Continuity   int
	StartSample  int64
	EndSample    int64
	MatchStartMs int64
	MatchEndMs   int64
}

func (p plannedPhrase) sampleRange() (int64, int64) { return p.StartSample, p.EndSample }

func isBridgeReason(reason string) bool {
	r := strings.ToLower(reason)
	return strings.Contains(r, "bridge") || strings.Contains(r, "fallback")
}

// planCutContinuities assigns a positive continuity number to normal planned
// cuts and zero to bridge/fallback/official barriers. A barrier starts a new
// continuity for the following cuts and is itself never an index segment.
func planCutContinuities(plan director.Plan, officials map[string]bool) []int {
	ids := make([]int, len(plan.Cuts))
	cur := 1
	for i, cut := range plan.Cuts {
		if isBridgeReason(cut.Reason) || officials[cut.CasterID] || strings.Contains(strings.ToLower(cut.Reason), "official") {
			ids[i] = 0
			cur++
			continue
		}
		ids[i] = cur
	}
	return ids
}

// windowSegments keeps every audible segment overlapping the actual plan
// window. Cached alignment/VAD artifacts can cover a wider range than the
// current request. Ads, official-only and bridge candidates are retained here
// for the full-source seam audit; only index anchors are filtered later.
func windowSegments(segs []director.Segment, startMs, endMs int64) []director.Segment {
	if endMs <= startMs {
		return append([]director.Segment(nil), segs...)
	}
	out := make([]director.Segment, 0, len(segs))
	for _, s := range segs {
		if s.EndMs <= startMs || s.StartMs >= endMs {
			continue
		}
		out = append(out, s)
	}
	return out
}

func alignedMsToSample(seg media.RenderedSegmentProjection, ms float64) int64 {
	return seg.StartSample + int64(math.Round((ms-seg.StartMs)*48000.0/1000.0))
}

func sampleToMatchMs(originMs, sample int64) int64 {
	return originMs + int64(math.Round(float64(sample)*1000.0/48000.0))
}

// buildPlannedPhrases finds complete non-official, non-ad utterances whose
// full audible interval sits inside one final EDL cut's fully single-source
// range (SoloStart..SoloEnd), excluding bridge/fallback filler cuts. Every
// returned phrase is ordered by output sample position, then caster label and
// end sample, so output is deterministic.
func buildPlannedPhrases(plan director.Plan, projection media.RenderedProjection,
	segments []director.Segment, official map[string]bool, labels map[string]string) []plannedPhrase {
	if len(plan.Cuts) == 0 || len(projection.Segments) == 0 {
		return nil
	}
	originMs := plan.WindowStartMs
	if originMs == 0 && len(plan.Cuts) > 0 {
		originMs = plan.Cuts[0].TimelineIn
	}
	segs := windowSegments(segments, plan.WindowStartMs, plan.WindowEndMs)
	continuities := planCutContinuities(plan, official)
	out := make([]plannedPhrase, 0, len(segs))
	for _, s := range segs {
		// Only complete, cleanly closed sentences can be planned index anchors.
		// CleanEnd=false truncated transcripts must never enter the index.
		if !s.IsUsable() || !s.CleanStart || !s.CleanEnd || official[s.CasterID] ||
			len([]rune(strings.TrimSpace(s.Text))) == 0 {
			continue
		}
		for _, proj := range projection.Segments {
			if proj.CasterID != s.CasterID || proj.Index < 0 || proj.Index >= len(plan.Cuts) {
				continue
			}
			if official[proj.CasterID] || continuities[proj.Index] == 0 {
				continue
			}
			cut := plan.Cuts[proj.Index]
			start := alignedMsToSample(proj, float64(s.StartMs))
			end := alignedMsToSample(proj, float64(s.EndMs))
			if end <= start || start < proj.SoloStartSample || end > proj.SoloEndSample {
				continue
			}
			// The phrase must also be inside the source-audible interval.
			if start < proj.AudioStartSample || end > proj.AudioEndSample {
				continue
			}
			label := labels[s.CasterID]
			if label == "" {
				label = "c"
			}
			out = append(out, plannedPhrase{
				Segment: s, CutIndex: proj.Index, CutReason: cut.Reason, CasterLabel: label,
				Continuity:  continuities[proj.Index],
				StartSample: start, EndSample: end,
				MatchStartMs: sampleToMatchMs(originMs, start), MatchEndMs: sampleToMatchMs(originMs, end),
			})
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.StartSample != b.StartSample {
			return a.StartSample < b.StartSample
		}
		if a.EndSample != b.EndSample {
			return a.EndSample < b.EndSample
		}
		if a.CasterLabel != b.CasterLabel {
			return a.CasterLabel < b.CasterLabel
		}
		return strings.Compare(a.Segment.Text, b.Segment.Text) < 0
	})
	return out
}

// stableCasterLabels maps every configured caster ID to a deterministic
// session-style anonymous label. New persistent highlight metadata never
// stores the real ID.
func stableCasterLabels(ids []string) map[string]string {
	unique := append([]string(nil), ids...)
	sort.Strings(unique)
	labels := make(map[string]string, len(unique))
	n := 1
	for _, id := range unique {
		if id == "" {
			continue
		}
		if _, ok := labels[id]; ok {
			continue
		}
		labels[id] = "c" + itoaInt(n)
		n++
	}
	return labels
}

func itoaInt(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// projectForAudit returns the read-only projection and marks loudnorm-based
// plans as estimates so callers never claim lookahead-master seam precision.
func projectForAudit(plan director.Plan, fps int, loudnorm bool) (media.RenderedProjection, error) {
	return media.ProjectRenderedSegments(plan.Cuts, fps, 0, loudnorm)
}
