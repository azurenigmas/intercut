package director

import (
	"math"
	"sort"
	"strings"
)

type evidenceVerdict struct {
	off, peers, chat, cue bool
	tags                  []string
	sources               uint32
}

func (v evidenceVerdict) sourceMask() uint32 {
	var mask uint32
	if v.off {
		mask |= EvidenceOff
	}
	if v.peers {
		mask |= EvidencePeers
	}
	if v.chat {
		mask |= EvidenceChat
	}
	if v.cue {
		mask |= EvidenceCue
	}
	return mask
}

func isCanonicalEvidenceTag(tag string) bool {
	switch strings.ToLower(tag) {
	case "off", "peers", "chat", "cue", "reversal":
		return true
	}
	return false
}

func uniqueRooms(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, room := range in {
		if room == "" {
			continue
		}
		if _, ok := seen[room]; ok {
			continue
		}
		seen[room] = struct{}{}
		out = append(out, room)
	}
	sort.Strings(out)
	return out
}

func evaluateEvidence(ev Evidence, anchorCaster, anchorText string, includeCue bool) evidenceVerdict {
	v := evidenceVerdict{}
	v.off = ev.OfficialValid && ev.OfficialBase >= 0.55-1e-9
	rooms := uniqueRooms(ev.PeerRooms)
	peerCount := ev.ConsensusCount
	if len(rooms) > 0 {
		peerCount = len(rooms)
	}
	if peerCount < 0 {
		peerCount = 0
	}
	v.peers = peerCount >= 2
	v.chat = ev.ChatRooms >= chatPeakMinRooms && ev.ChatMessages >= chatPeakMinMessages
	if includeCue && ev.HeardCue && hasHighlightCue(anchorText) {
		v.cue = true
	}
	if v.cue && v.peers && len(rooms) > 0 {
		independent := 0
		for _, room := range rooms {
			if room != anchorCaster {
				independent++
			}
		}
		if independent < 2 {
			v.cue = false
		}
	}
	tagSet := map[string]struct{}{}
	if v.off {
		tagSet["off"] = struct{}{}
	}
	if v.peers {
		tagSet["peers"] = struct{}{}
	}
	if v.chat {
		tagSet["chat"] = struct{}{}
	}
	if v.cue {
		tagSet["cue"] = struct{}{}
	}
	for _, tag := range ev.Tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || isCanonicalEvidenceTag(tag) {
			continue
		}
		tagSet[tag] = struct{}{}
	}
	if len(tagSet) > 0 {
		v.tags = make([]string, 0, len(tagSet))
		for tag := range tagSet {
			v.tags = append(v.tags, tag)
		}
		sort.Strings(v.tags)
	}
	v.sources = v.sourceMask()
	return v
}

func hasUnnegatedTerm(rs []rune, term string) bool {
	tr := []rune(strings.ToLower(term))
	if len(tr) == 0 {
		return false
	}
	for i := 0; i+len(tr) <= len(rs); i++ {
		match := true
		for k := range tr {
			if rs[i+k] != tr[k] {
				match = false
				break
			}
		}
		if match && !localNegation(rs, i) {
			return true
		}
	}
	return false
}

func hasHighlightCue(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if hasUncertainFrame(text) || hasDoubleNegation(text) {
		return false
	}
	rs := []rune(strings.ToLower(text))
	weight := 0.0
	for _, item := range objectiveClimaxTerms {
		if hasUnnegatedTerm(rs, item.term) {
			weight += item.weight
		}
	}
	if weight > 0.55 {
		weight = 0.55
	}
	return weight >= 0.35-1e-9
}

func maxCurveBucketValue(curve GameEnergyCurve, startMs, endMs int64) (float64, bool) {
	if len(curve.Values) == 0 || curve.StepMs <= 0 || endMs <= startMs {
		return 0, false
	}
	best := 0.0
	found := false
	for b, v := range curve.Values {
		bs := curve.OriginMs + int64(b)*curve.StepMs
		be := bs + curve.StepMs
		if be <= startMs {
			continue
		}
		if bs >= endMs {
			break
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		if !found || v > best {
			best = v
			found = true
		}
	}
	return best, found
}

func medianValue(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	if len(cp)%2 == 1 {
		return cp[len(cp)/2]
	}
	return (cp[len(cp)/2-1] + cp[len(cp)/2]) / 2
}

func validRiseSegment(seg Segment, officialID string) bool {
	if seg.CasterID == "" || seg.CasterID == officialID || !seg.IsUsable() {
		return false
	}
	// A missing legacy correlation defaults to 0. It is not proof that the
	// peer is independent (two streams echoing the same official bed often
	// have zero in old caches), so require an explicit positive correlation
	// measurement below the shared-audio threshold.
	if seg.CrossCorr <= 0 || seg.CrossCorr >= 0.65 {
		return false
	}
	if math.IsNaN(seg.RMSdB) || math.IsInf(seg.RMSdB, 0) {
		return false
	}
	return true
}

func buildOfflineEvidence(anchor Segment, opts OfflineEvidenceOptions) Evidence {
	mid := (anchor.StartMs + anchor.EndMs) / 2
	wStart, wEnd := mid-1500, mid+1500
	ev := Evidence{WindowStartMs: wStart, WindowEndMs: wEnd}
	if opts.OfficialID != "" && opts.OfficialValid && len(opts.Curve.Values) > 0 && opts.Curve.StepMs > 0 {
		if v, ok := maxCurveBucketValue(opts.Curve, wStart, wEnd); ok {
			ev.OfficialBase = v
			ev.OfficialValid = true
		}
	}
	ev.HeardCue = anchor.IsUsable() && anchor.CleanStart && anchor.CleanEnd && hasHighlightCue(anchor.Text)

	byCaster := make(map[string][]Segment)
	for _, seg := range opts.Segments {
		byCaster[seg.CasterID] = append(byCaster[seg.CasterID], seg)
	}
	var rooms []string
	for caster, list := range byCaster {
		if caster == "" || caster == opts.OfficialID {
			continue
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].EndMs != list[j].EndMs {
				return list[i].EndMs < list[j].EndMs
			}
			return list[i].StartMs < list[j].StartMs
		})
		var history []float64
		for i := len(list) - 1; i >= 0 && len(history) < 20; i-- {
			seg := list[i]
			if seg.EndMs > wStart {
				continue
			}
			if seg.EndMs < wStart-60000 {
				break
			}
			if validRiseSegment(seg, opts.OfficialID) {
				history = append(history, seg.RMSdB)
			}
		}
		if len(history) < 5 {
			continue
		}
		baseline := medianValue(history)
		current := 0.0
		found := false
		for _, seg := range list {
			if !validRiseSegment(seg, opts.OfficialID) {
				continue
			}
			if seg.StartMs >= wEnd || seg.EndMs <= wStart {
				continue
			}
			if !found || seg.RMSdB > current {
				current = seg.RMSdB
				found = true
			}
		}
		if found && current-baseline >= 4.0-1e-9 {
			rooms = append(rooms, caster)
		}
	}
	rooms = uniqueRooms(rooms)
	ev.PeerRooms = rooms
	ev.ConsensusCount = len(rooms)
	return ev
}

type cutRetained struct {
	segs []Segment
}

func analyzeFinalEDL(plan Plan, segments []Segment, officialID string, evidenceFor func(anchor Segment) Evidence) ([]RetainedRelay, RelayStats) {
	var stats RelayStats
	if len(plan.Cuts) == 0 {
		return nil, stats
	}
	retainedByCut := make([]cutRetained, len(plan.Cuts))
	var chronological []Segment
	for i, cut := range plan.Cuts {
		var list []Segment
		for _, seg := range segments {
			if seg.CasterID == "" || seg.CasterID == officialID || seg.CasterID != cut.CasterID {
				continue
			}
			if !seg.IsUsable() || !seg.CleanStart || !seg.CleanEnd || seg.EndMs <= seg.StartMs {
				continue
			}
			if seg.StartMs >= cut.TimelineIn && seg.EndMs <= cut.TimelineOut {
				list = append(list, seg)
			}
		}
		sort.Slice(list, func(a, b int) bool {
			if list[a].StartMs != list[b].StartMs {
				return list[a].StartMs < list[b].StartMs
			}
			if list[a].EndMs != list[b].EndMs {
				return list[a].EndMs < list[b].EndMs
			}
			return list[a].CasterID < list[b].CasterID
		})
		retainedByCut[i] = cutRetained{segs: list}
		chronological = append(chronological, list...)
	}

	var out []RetainedRelay
	byPair := map[string]int{}
	addRetained := func(prev, next Segment, rel TacticalRelation, rev *Reversal) {
		key := SentenceKey(prev) + "->" + SentenceKey(next)
		if idx, ok := byPair[key]; ok {
			if rel.Kind == RelationContrast || rel.Kind == RelationComplementary {
				out[idx].Relation = rel
			}
			if rev != nil {
				out[idx].Reversal = rev
			}
			return
		}
		entry := RetainedRelay{Prev: prev, Next: next, Relation: rel, Reversal: rev}
		byPair[key] = len(out)
		out = append(out, entry)
	}

	for i := 0; i+1 < len(retainedByCut); i++ {
		prevList, nextList := retainedByCut[i].segs, retainedByCut[i+1].segs
		if len(prevList) == 0 || len(nextList) == 0 {
			continue
		}
		prev := prevList[len(prevList)-1]
		next := nextList[0]
		rel := AnalyzeTacticalRelation(prev, next)
		switch rel.Kind {
		case RelationContrast:
			stats.ContrastRelays++
			addRetained(prev, next, rel, nil)
		case RelationComplementary:
			stats.ComplementaryRelays++
			addRetained(prev, next, rel, nil)
		}
	}

	if evidenceFor != nil {
		seenReversal := map[string]struct{}{}
		for i := 0; i < len(chronological); i++ {
			setup := chronological[i]
			for j := i + 1; j < len(chronological); j++ {
				payoff := chronological[j]
				gap := payoff.StartMs - setup.EndMs
				if gap < ReversalMinGapMs {
					continue
				}
				if gap > ReversalMaxGapMs {
					if payoff.StartMs > setup.EndMs {
						break
					}
					continue
				}
				if _, _, lexical := parseReversalPair(setup, payoff); !lexical {
					continue
				}
				rev, ok := MatchReversal(setup, payoff, evidenceFor(payoff))
				if !ok {
					continue
				}
				key := rev.SetupKey + "->" + rev.PayoffKey
				if _, exists := seenReversal[key]; exists {
					continue
				}
				seenReversal[key] = struct{}{}
				stats.BoomerangPayoffs++
				rel := AnalyzeTacticalRelation(setup, payoff)
				addRetained(setup, payoff, rel, &rev)
			}
		}
	}
	return out, stats
}
