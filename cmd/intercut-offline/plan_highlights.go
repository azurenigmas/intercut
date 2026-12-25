package main

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

// edlPhrase is an anonymized planned sentence location in the rendered sequence.
type edlPhrase struct {
	Caster      string `json:"caster"`
	StartSample int64  `json:"start_sample"`
	EndSample   int64  `json:"end_sample"`
	StartMs     int64  `json:"start_ms"`
	EndMs       int64  `json:"end_ms"`
}

// edlHighlight is one planned index entry over the final offline EDL. It is
// explicitly a plan estimate, never a claim that a live session heard it.
type edlHighlight struct {
	Basis        string     `json:"basis"`
	Kind         string     `json:"kind"`
	Score        float64    `json:"score"`
	StartSample  int64      `json:"start_sample"`
	EndSample    int64      `json:"end_sample"`
	PeakSample   int64      `json:"peak_sample,omitempty"`
	MatchStartMs int64      `json:"match_start_ms"`
	MatchEndMs   int64      `json:"match_end_ms"`
	PeakMs       int64      `json:"peak_ms,omitempty"`
	Tags         []string   `json:"tags"`
	Anchor       *edlPhrase `json:"anchor,omitempty"`
	Setup        *edlPhrase `json:"setup,omitempty"`
	Payoff       *edlPhrase `json:"payoff,omitempty"`
	Estimate     bool       `json:"estimate,omitempty"`
}

type offlineIndexResult struct {
	Highlights       []edlHighlight
	Relays           director.RelayStats
	OfficialEvidence string
}

type offlineCandidateMeta struct {
	anchor      plannedPhrase
	peakSample  int64
	startSample int64
	endSample   int64
	startMs     int64
	endMs       int64
	peakMs      int64
	setup       *plannedPhrase
	payoff      *plannedPhrase
}

func plannedSampleAtMs(p plannedPhrase, ms int64) int64 {
	span := p.Segment.EndMs - p.Segment.StartMs
	if span <= 0 {
		return p.StartSample
	}
	frac := float64(ms-p.Segment.StartMs) / float64(span)
	return p.StartSample + int64(math.Round(frac*float64(p.EndSample-p.StartSample)))
}

func edlPhraseOf(p plannedPhrase) *edlPhrase {
	return &edlPhrase{Caster: p.CasterLabel, StartSample: p.StartSample, EndSample: p.EndSample,
		StartMs: p.MatchStartMs, EndMs: p.MatchEndMs}
}

// officialBaseForWindow returns the highest un-chat official curve value in
// the explicitly intersected, officially covered buckets.
func officialBaseForWindow(curve director.GameEnergyCurve, mask []bool, startMs, endMs int64) (float64, bool) {
	if len(mask) == 0 || len(mask) != len(curve.Values) || curve.StepMs <= 0 || endMs <= startMs {
		return 0, false
	}
	best := 0.0
	found := false
	for b, v := range curve.Values {
		if !mask[b] || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		bs := curve.OriginMs + int64(b)*curve.StepMs
		be := bs + curve.StepMs
		if be <= startMs || bs >= endMs {
			continue
		}
		if !found || v > best {
			best, found = v, true
		}
	}
	return best, found
}

// offlineEvidenceBuilder is the single source of offline evidence for both
// the MPC planner and the final planned_edl index/statistics. Old caches
// without official provenance never produce Off evidence.
type offlineEvidenceBuilder struct {
	officialID string
	provenance bool
	curve      director.GameEnergyCurve
	mask       []bool
	opts       director.OfflineEvidenceOptions
	cache      map[string]director.Evidence
}

func offlineProvenanceAvailable(segArt segmentsArtifact, officialID string) bool {
	if officialID == "" || segArt.GameEnergySource != "official" ||
		len(segArt.GameEnergyOfficialMask) == 0 || len(segArt.GameEnergyOfficialMask) != len(segArt.GameEnergy.Values) {
		return false
	}
	for _, ok := range segArt.GameEnergyOfficialMask {
		if ok {
			return true
		}
	}
	return false
}

func newOfflineEvidenceBuilder(segArt segmentsArtifact, officialID string, provenance bool) *offlineEvidenceBuilder {
	b := &offlineEvidenceBuilder{officialID: officialID, provenance: provenance,
		curve: segArt.GameEnergy, cache: make(map[string]director.Evidence),
		opts: director.OfflineEvidenceOptions{OfficialID: officialID, OfficialValid: false,
			Curve: segArt.GameEnergy, Segments: segArt.Segments}}
	if provenance {
		b.mask = segArt.GameEnergyOfficialMask
	}
	return b
}

// Evidence returns the same pure evidence snapshot for one anchor sentence
// wherever it is requested: MPC planning, final relation statistics and the
// planned_edl index.
func (b *offlineEvidenceBuilder) Evidence(anchor director.Segment) director.Evidence {
	key := director.SentenceKey(anchor)
	if ev, ok := b.cache[key]; ok {
		return ev
	}
	ev := director.BuildOfflineEvidence(anchor, b.opts)
	if b.provenance && b.officialID != "" {
		mid := (anchor.StartMs + anchor.EndMs) / 2
		if base, ok := officialBaseForWindow(b.curve, b.mask, mid-1500, mid+1500); ok {
			ev.OfficialBase = base
			ev.OfficialValid = true
		}
	}
	b.cache[key] = ev
	return ev
}

// buildOfflineIndex builds the planned_edl highlight index and retained
// relation counts from the final EDL and its frame/sample projection.
func buildOfflineIndex(plan director.Plan, segArt segmentsArtifact, projection media.RenderedProjection,
	officialID string, officials map[string]bool, labels map[string]string,
	officialProvenance bool) offlineIndexResult {
	return buildOfflineIndexWithEvidence(plan, segArt, projection, officialID, officials, labels,
		newOfflineEvidenceBuilder(segArt, officialID, officialProvenance))
}

func buildOfflineIndexWithEvidence(plan director.Plan, segArt segmentsArtifact, projection media.RenderedProjection,
	officialID string, officials map[string]bool, labels map[string]string,
	evidence *offlineEvidenceBuilder) offlineIndexResult {
	result := offlineIndexResult{Highlights: []edlHighlight{}}
	if len(plan.Cuts) == 0 || len(projection.Segments) == 0 {
		return result
	}
	if officialID == "" {
		result.OfficialEvidence = "not_configured"
	} else if evidence.provenance {
		result.OfficialEvidence = "present"
	} else {
		result.OfficialEvidence = "missing"
	}
	phrases := buildPlannedPhrases(plan, projection, segArt.Segments, officials, labels)
	if len(phrases) == 0 {
		return result
	}
	evidenceFor := evidence.Evidence

	continuities := planCutContinuities(plan, officials)
	originMs := plan.WindowStartMs
	if originMs == 0 && len(plan.Cuts) > 0 {
		originMs = plan.Cuts[0].TimelineIn
	}
	var candidates []director.Candidate
	meta := make(map[string]offlineCandidateMeta)
	addCandidate := func(c director.Candidate, m offlineCandidateMeta, continuity int) {
		c.ContinuityID = fmt.Sprintf("planned_edl:%d", continuity)
		if c.Tags == nil {
			c.Tags = []string{}
		}
		candidates = append(candidates, c)
		meta[c.PlayKey] = m
	}

	for _, phrase := range phrases {
		ev := evidenceFor(phrase.Segment)
		if c, ok := director.ClassifyHighlight(phrase.Segment, ev, nil); ok {
			c.PlayKey = fmt.Sprintf("climax:%s:%d:%d", phrase.CasterLabel, phrase.StartSample, phrase.EndSample)
			peak := plannedSampleAtMs(phrase, c.PeakMs)
			addCandidate(c, offlineCandidateMeta{anchor: phrase, peakSample: peak, startSample: phrase.StartSample,
				endSample: phrase.EndSample, startMs: phrase.MatchStartMs, endMs: phrase.MatchEndMs,
				peakMs: sampleToMatchMs(originMs, peak)}, phrase.Continuity)
		}
	}

	// Retained M2 relations: only the boundary sentences of adjacent final cuts
	// inside the same continuity segment.
	type cutEdge struct{ first, last plannedPhrase }
	byCut := make(map[int]cutEdge)
	for _, phrase := range phrases {
		if phrase.Continuity == 0 {
			continue
		}
		edge, ok := byCut[phrase.CutIndex]
		if !ok {
			edge = cutEdge{first: phrase, last: phrase}
		}
		if phrase.StartSample < edge.first.StartSample {
			edge.first = phrase
		}
		if phrase.EndSample > edge.last.EndSample {
			edge.last = phrase
		}
		byCut[phrase.CutIndex] = edge
	}
	for i := 0; i+1 < len(plan.Cuts); i++ {
		if continuities[i] == 0 || continuities[i+1] == 0 || continuities[i] != continuities[i+1] {
			continue
		}
		prev, okPrev := byCut[i]
		next, okNext := byCut[i+1]
		if !okPrev || !okNext {
			continue
		}
		rel := director.AnalyzeTacticalRelation(prev.last.Segment, next.first.Segment)
		switch rel.Kind {
		case director.RelationContrast:
			result.Relays.ContrastRelays++
		case director.RelationComplementary:
			result.Relays.ComplementaryRelays++
		}
	}

	// Retained reversal pairs over complete planned sentences in output order.
	// For one response (payoff), multiple matching setups are reduced with the
	// documented SelectBestReversal order. Pairs may not cross a bridge,
	// official segment or continuity break.
	for j := 0; j < len(phrases); j++ {
		payoff := phrases[j]
		if payoff.Continuity == 0 {
			continue
		}
		ev := evidenceFor(payoff.Segment)
		type reversalPair struct {
			rev   director.Reversal
			setup plannedPhrase
		}
		var pairs []reversalPair
		for i := 0; i < j; i++ {
			setup := phrases[i]
			if setup.Continuity == 0 || setup.Continuity != payoff.Continuity {
				continue
			}
			if payoff.StartSample < setup.EndSample {
				continue
			}
			gapAligned := payoff.Segment.StartMs - setup.Segment.EndMs
			if gapAligned < director.ReversalMinGapMs || gapAligned > director.ReversalMaxGapMs {
				continue
			}
			gapOutMs := float64(payoff.StartSample-setup.EndSample) * 1000 / 48000
			if gapOutMs < float64(director.ReversalMinGapMs)-1e-9 || gapOutMs > float64(director.ReversalMaxGapMs)+1e-9 {
				continue
			}
			rev, ok := director.MatchReversal(setup.Segment, payoff.Segment, ev)
			if !ok {
				continue
			}
			pairs = append(pairs, reversalPair{rev: rev, setup: setup})
		}
		if len(pairs) == 0 {
			continue
		}
		revs := make([]director.Reversal, len(pairs))
		for i := range pairs {
			revs[i] = pairs[i].rev
		}
		best, ok := director.SelectBestReversal(revs)
		if !ok {
			continue
		}
		bestSetup := -1
		for i := range pairs {
			if pairs[i].rev.SetupKey == best.SetupKey && pairs[i].rev.PayoffKey == best.PayoffKey {
				bestSetup = i
				break
			}
		}
		if bestSetup < 0 {
			continue
		}
		setup := pairs[bestSetup].setup
		c, ok := director.ClassifyHighlight(payoff.Segment, ev, &best)
		if !ok {
			continue
		}
		result.Relays.BoomerangPayoffs++
		sp, pp := setup, payoff
		peak := plannedSampleAtMs(payoff, c.PeakMs)
		c.PlayKey = fmt.Sprintf("boomerang:%s:%d:%d:%s:%d:%d", setup.CasterLabel, setup.StartSample,
			setup.EndSample, payoff.CasterLabel, payoff.StartSample, payoff.EndSample)
		addCandidate(c, offlineCandidateMeta{
			anchor: payoff, peakSample: peak, startSample: setup.StartSample, endSample: payoff.EndSample,
			startMs: setup.MatchStartMs, endMs: payoff.MatchEndMs, peakMs: sampleToMatchMs(originMs, peak),
			setup: &sp, payoff: &pp,
		}, payoff.Continuity)
	}

	clusters := director.ClusterCandidates(candidates, 8000)
	for _, cluster := range clusters {
		rep := cluster.Representative
		m, ok := meta[rep.PlayKey]
		if !ok {
			continue
		}
		item := edlHighlight{
			Basis: "planned_edl", Kind: rep.Kind, Score: rep.Score,
			StartSample: m.startSample, EndSample: m.endSample, PeakSample: m.peakSample,
			MatchStartMs: m.startMs, MatchEndMs: m.endMs, PeakMs: m.peakMs,
			Tags: append([]string{}, rep.Tags...), Estimate: projection.LoudnormEstimate,
		}
		if rep.Kind == "boomerang" && m.setup != nil && m.payoff != nil {
			item.Setup = edlPhraseOf(*m.setup)
			item.Payoff = edlPhraseOf(*m.payoff)
		} else {
			item.Anchor = edlPhraseOf(m.anchor)
		}
		result.Highlights = append(result.Highlights, item)
	}
	sort.SliceStable(result.Highlights, func(i, j int) bool {
		a, b := result.Highlights[i], result.Highlights[j]
		if a.StartSample != b.StartSample {
			return a.StartSample < b.StartSample
		}
		if a.EndSample != b.EndSample {
			return a.EndSample < b.EndSample
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return strings.Join(a.Tags, ",") < strings.Join(b.Tags, ",")
	})
	return result
}

// topHighlights returns up to n entries ordered for a text-free console summary.
func topHighlights(list []edlHighlight, n int) []edlHighlight {
	if n <= 0 || len(list) == 0 {
		return nil
	}
	cp := append([]edlHighlight(nil), list...)
	sort.SliceStable(cp, func(i, j int) bool {
		a, b := cp[i], cp[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.PeakSample != b.PeakSample {
			return a.PeakSample > b.PeakSample
		}
		if a.StartSample != b.StartSample {
			return a.StartSample < b.StartSample
		}
		return a.Kind < b.Kind
	})
	if len(cp) > n {
		cp = cp[:n]
	}
	return cp
}

func formatEdlHighlight(h edlHighlight) string {
	tags := strings.Join(h.Tags, ",")
	if tags == "" {
		tags = "-"
	}
	phrase := ""
	if h.Setup != nil && h.Payoff != nil {
		phrase = fmt.Sprintf(" setup=%s[%d..%d] payoff=%s[%d..%d]", h.Setup.Caster, h.Setup.StartSample, h.Setup.EndSample,
			h.Payoff.Caster, h.Payoff.StartSample, h.Payoff.EndSample)
	} else if h.Anchor != nil {
		phrase = fmt.Sprintf(" anchor=%s[%d..%d]", h.Anchor.Caster, h.Anchor.StartSample, h.Anchor.EndSample)
	}
	estimate := ""
	if h.Estimate {
		estimate = " estimate=planned"
	}
	return fmt.Sprintf("%s score=%.2f samples=%d..%d match_ms=%d..%d tags=%s%s%s", h.Kind, h.Score,
		h.StartSample, h.EndSample, h.MatchStartMs, h.MatchEndMs, tags, phrase, estimate)
}

// officialCurveProvenance records whether the generated curve used the
// official branch and which 1 s buckets had actual official RMS coverage.
// Old schema 6 caches have neither field, so callers must not treat official
// evidence as present merely because an official caster is configured.
func officialCurveProvenance(officialID string, envOriginMs, envStepMs int64, officialRMS []float64,
	curve director.GameEnergyCurve) (string, []bool) {
	if len(curve.Values) == 0 {
		return "", nil
	}
	if officialID == "" || len(officialRMS) <= 20 || envStepMs <= 0 {
		return "consensus", nil
	}
	mask := make([]bool, len(curve.Values))
	for b := range curve.Values {
		t0 := curve.OriginMs + int64(b)*curve.StepMs
		t1 := t0 + curve.StepMs
		i0 := int((t0 - envOriginMs) / envStepMs)
		i1 := int((t1 - envOriginMs) / envStepMs)
		if i0 < 0 {
			i0 = 0
		}
		if i1 > len(officialRMS) {
			i1 = len(officialRMS)
		}
		if i1 <= i0 {
			continue
		}
		for i := i0; i < i1; i++ {
			if !math.IsNaN(officialRMS[i]) && !math.IsInf(officialRMS[i], 0) {
				mask[b] = true
				break
			}
		}
	}
	return "official", mask
}

// auditPlanAgainstProjection checks a loudnorm-mode EDL with the same
// full-source audible segments using the read-only plan projection. FFmpeg
// input seeking is not sample-verifiable here, so callers mark the result as a
// plan estimate.
func auditPlanAgainstProjection(plan director.Plan, segs []director.Segment, projection media.RenderedProjection) (midCutIns, midCutOuts, fadeOverlaps int) {
	if len(plan.Cuts) == 0 || len(projection.Segments) == 0 {
		return 0, 0, 0
	}
	byCaster := make(map[string][]director.Segment)
	for _, s := range segs {
		byCaster[s.CasterID] = append(byCaster[s.CasterID], s)
	}
	hits := func(caster string, startMs, endMs float64) bool {
		if endMs <= startMs {
			return false
		}
		for _, s := range byCaster[caster] {
			if float64(s.StartMs) < endMs && float64(s.EndMs) > startMs {
				return true
			}
		}
		return false
	}
	sampleMs := func(proj media.RenderedSegmentProjection, sample int64) float64 {
		return proj.StartMs + float64(sample-proj.StartSample)*1000.0/48000.0
	}
	for i, proj := range projection.Segments {
		if i >= len(plan.Cuts) {
			break
		}
		// Strict interior check: a segment endpoint exactly at the seam is not a mid-cut.
		if i > 0 {
			for _, s := range byCaster[proj.CasterID] {
				if float64(s.StartMs) < proj.AudioStartMs && float64(s.EndMs) > proj.AudioStartMs {
					midCutIns++
					break
				}
			}
		}
		if i+1 < len(projection.Segments) {
			for _, s := range byCaster[proj.CasterID] {
				if float64(s.StartMs) < proj.AudioEndMs && float64(s.EndMs) > proj.AudioEndMs {
					midCutOuts++
					break
				}
			}
		}
		if i > 0 && hits(proj.CasterID, sampleMs(proj, proj.FadeInStart), sampleMs(proj, proj.FadeInEnd)) {
			fadeOverlaps++
		}
		if i+1 < len(projection.Segments) && hits(proj.CasterID, sampleMs(proj, proj.FadeOutStart), sampleMs(proj, proj.FadeOutEnd)) {
			fadeOverlaps++
		}
	}
	return midCutIns, midCutOuts, fadeOverlaps
}
