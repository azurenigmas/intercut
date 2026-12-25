package director

import (
	"math"
	"reflect"
	"testing"
)

func TestHasHighlightCue(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"这波团灭对面直接拿下", true},
		{"漂亮五杀", true},
		{"闪现大招反打全交了", true},
		{"如果这波团灭对面就赢了", false},
		{"只要团灭对面就稳了", false},
		{"没有团灭对面", false},
		{"差点五杀", false},
		{"对面被团灭", true},
		{"这波没抢到风暴龙王", false},
		{"普通的一句话", false},
	}
	for _, c := range cases {
		if got := HasHighlightCue(c.text); got != c.want {
			t.Errorf("HasHighlightCue(%q)=%v want %v", c.text, got, c.want)
		}
	}
}

func TestClassifyHighlightOrdinaryEvidence(t *testing.T) {
	anchor := ts("a", 1000, 4000, "这波团灭对面直接拿龙")
	// Ordinary highlight needs a usable non-empty anchor.
	if _, ok := ClassifyHighlight(Segment{CasterID: "a", Text: " "}, Evidence{OfficialBase: .8, OfficialValid: true}, nil); ok {
		t.Fatal("empty anchor must fail")
	}
	ad := anchor
	ad.IsAdOrFiller = true
	if _, ok := ClassifyHighlight(ad, Evidence{OfficialBase: .8, OfficialValid: true, ConsensusCount: 2}, nil); ok {
		t.Fatal("ad anchor must fail")
	}

	single := []Evidence{
		{},
		{OfficialBase: .8, OfficialValid: true},
		{ConsensusCount: 2},
		{ChatRooms: 2, ChatMessages: 8},
		{HeardCue: true},
		{OfficialBase: .54, OfficialValid: true, ChatRooms: 3, ChatMessages: 9}, // base below threshold
		{ChatRooms: 1, ChatMessages: 30},
		{ChatRooms: 2, ChatMessages: 5},
		{ConsensusCount: 1, HeardCue: true},
	}
	for _, ev := range single {
		if c, ok := ClassifyHighlight(anchor, ev, nil); ok {
			t.Errorf("single/weak evidence %+v must not create highlight: %+v", ev, c)
		}
	}

	positives := []struct {
		name  string
		ev    Evidence
		score float64
		tags  []string
	}{
		{"off_chat", Evidence{OfficialBase: .8, OfficialValid: true, ChatRooms: 2, ChatMessages: 8}, .65, []string{"chat", "off"}},
		{"off_peers", Evidence{OfficialBase: .8, OfficialValid: true, ConsensusCount: 2}, .75, []string{"off", "peers"}},
		{"peers_chat", Evidence{ConsensusCount: 2, ChatRooms: 2, ChatMessages: 8}, .60, []string{"chat", "peers"}},
		{"off_cue", Evidence{OfficialBase: .56, OfficialValid: true, HeardCue: true}, .65, []string{"cue", "off"}},
		{"peers_cue_independent_rooms", Evidence{ConsensusCount: 3, HeardCue: true, PeerRooms: []string{"a", "b", "c"}}, .60, []string{"cue", "peers"}},
		{"all_sources_capped", Evidence{OfficialBase: .9, OfficialValid: true, ConsensusCount: 3, HeardCue: true, PeerRooms: []string{"b", "c"}, ChatRooms: 3, ChatMessages: 20, Tags: []string{"custom"}}, 1.0, []string{"chat", "cue", "custom", "off", "peers"}},
	}
	for _, tc := range positives {
		cand, ok := ClassifyHighlight(anchor, tc.ev, nil)
		if !ok {
			t.Errorf("%s: expected highlight", tc.name)
			continue
		}
		if cand.Kind != "climax" || math.Abs(cand.Score-tc.score) > 1e-9 {
			t.Errorf("%s: kind/score=%s/%.3f want climax/%.3f", tc.name, cand.Kind, cand.Score, tc.score)
		}
		if !reflect.DeepEqual(cand.Tags, tc.tags) {
			t.Errorf("%s: tags=%v want %v", tc.name, cand.Tags, tc.tags)
		}
	}

	// Same-room cue plus only two peers including the anchor room cannot count both Cue and Peers.
	excluded := Evidence{ConsensusCount: 2, HeardCue: true, PeerRooms: []string{"a", "b"}}
	if c, ok := ClassifyHighlight(anchor, excluded, nil); ok {
		t.Fatalf("cue/peers same-room exclusion failed: %+v", c)
	}
	// With Off also present, cue is dropped but peers still supports a highlight without cue.
	mixed := Evidence{OfficialBase: .8, OfficialValid: true, ConsensusCount: 2, HeardCue: true, PeerRooms: []string{"a", "b"}}
	cand, ok := ClassifyHighlight(anchor, mixed, nil)
	if !ok || cand.Sources&EvidenceCue != 0 || reflect.DeepEqual(cand.Tags, []string{"cue", "off", "peers"}) {
		t.Fatalf("same-room exclusion should drop cue only: %+v", cand)
	}
	// Neutral empty-curve prior (0.35) must not become independent official evidence;
	// peers alone with it is still only one independent source.
	if _, ok := ClassifyHighlight(anchor, Evidence{OfficialBase: 0.35, OfficialValid: true, ConsensusCount: 2}, nil); ok {
		t.Fatal("neutral curve prior must not count as official evidence")
	}
	if _, ok := ClassifyHighlight(anchor, Evidence{OfficialBase: 0.35, OfficialValid: true, ConsensusCount: 2, ChatRooms: 2, ChatMessages: 8}, nil); !ok {
		t.Fatal("peers+chat with weak/neutral curve should still work")
	}
}

func TestClassifyHighlightReversal(t *testing.T) {
	setup := ts("a", 1000, 4000, "这条风暴龙王我们必拿")
	payoff := ts("a", 10000, 13000, "这条风暴龙王竟然被对面抢了")
	rev, ok := MatchReversal(setup, payoff, Evidence{OfficialBase: .8, OfficialValid: true})
	if !ok {
		t.Fatal("fixture reversal missing")
	}
	cand, ok := ClassifyHighlight(payoff, Evidence{OfficialBase: .8, OfficialValid: true}, &rev)
	if !ok {
		t.Fatal("expected boomerang candidate")
	}
	if cand.Kind != "boomerang" || math.Abs(cand.Score-.80) > 1e-9 {
		t.Fatalf("bad reversal candidate: %+v", cand)
	}
	if !reflect.DeepEqual(cand.Tags, []string{"off", "reversal"}) {
		t.Fatalf("unexpected reversal tags: %v", cand.Tags)
	}
	if cand.CoreStartMs != setup.StartMs || cand.CoreEndMs != payoff.EndMs || cand.Reversal == nil {
		t.Fatalf("bad reversal range: %+v", cand)
	}
	// Recompute support from current evidence: stale pair support cannot corroborate.
	if _, ok := ClassifyHighlight(payoff, Evidence{HeardCue: true}, &rev); ok {
		t.Fatal("cue/heard must not corroborate a reversal without Off/Peers/Chat")
	}
	if _, ok := ClassifyHighlight(payoff, Evidence{OfficialBase: .9, OfficialValid: false}, &rev); ok {
		t.Fatal("invalid official evidence must not corroborate reversal")
	}
	candChat, ok := ClassifyHighlight(payoff, Evidence{ChatRooms: 2, ChatMessages: 8, HeardCue: true}, &rev)
	if !ok || math.Abs(candChat.Score-.75) > 1e-9 {
		t.Fatalf("chat corroborated reversal score wrong: %+v", candChat)
	}
	if candChat.Sources&EvidenceCue != 0 {
		t.Fatalf("reversal must not add Cue: %+v", candChat)
	}
	// Pair must carry complete keys.
	bad := rev
	bad.PayoffKey = ""
	if _, ok := ClassifyHighlight(payoff, Evidence{OfficialBase: .8, OfficialValid: true}, &bad); ok {
		t.Fatal("incomplete reversal pair must fail")
	}
}

func TestCandidateDedupeSortAndClustering(t *testing.T) {
	mk := func(peak int64, key, play string, score float64, rev *Reversal) Candidate {
		return Candidate{Kind: "climax", Score: score, Key: key, PlayKey: play, PeakMs: peak, ContinuityID: "c1", Reversal: rev, Tags: []string{"orig"}}
	}
	// Repeated playback reports collapse to one candidate, keeping the better score.
	in := []Candidate{
		mk(1000, "k1", "p1", .60, nil),
		mk(1000, "k1b", "p1", .70, nil),
		mk(8999, "k2", "p2", .65, nil),
		mk(9001, "k3", "p3", .80, nil),
	}
	uniq := DedupeCandidates(in)
	if len(uniq) != 3 {
		t.Fatalf("dedupe got %d candidates: %+v", len(uniq), uniq)
	}
	if uniq[0].Score != .70 {
		t.Fatalf("duplicate playback did not keep higher score: %+v", uniq[0])
	}
	clusters := ClusterCandidates(in, HighlightClusterWindowMs)
	if len(clusters) != 2 {
		t.Fatalf("7999/8001 expected 2 clusters, got %+v", clusters)
	}
	if clusters[0].FirstPeakMs != 1000 || clusters[0].PeakMs != 1000 || len(clusters[0].Members) != 2 || clusters[0].Merged != 1 {
		t.Fatalf("cluster0 wrong: %+v", clusters[0])
	}
	if clusters[1].Representative.PeakMs != 9001 {
		t.Fatalf("cluster1 wrong: %+v", clusters[1])
	}

	// 0/8/16 seconds cannot chain into one unbounded cluster (adjacency chaining forbidden).
	chain := []Candidate{
		mk(0, "a", "pa", .7, nil),
		mk(8000, "b", "pb", .7, nil),
		mk(16000, "c", "pc", .7, nil),
	}
	if got := ClusterCandidates(chain, HighlightClusterWindowMs); len(got) != 2 {
		t.Fatalf("0/8/16 seconds should form 2 clusters, got %d: %+v", len(got), got)
	}

	// Representative prefers complete reversal, then higher score, earlier peak, smaller key.
	pair := &Reversal{SetupKey: "s", PayoffKey: "p", SetupStartMs: 1000, SetupEndMs: 2000, PayoffStartMs: 5000, PayoffEndMs: 7000, GapMs: 3000, Score: .7}
	ordinary := Candidate{Kind: "climax", Score: .95, Key: "a", PeakMs: 5000, ContinuityID: "c1"}
	revCand := Candidate{Kind: "boomerang", Score: .70, Key: "b", PeakMs: 5500, ContinuityID: "c1", Reversal: pair}
	rep := ClusterCandidates([]Candidate{ordinary, revCand}, HighlightClusterWindowMs)
	if len(rep) != 1 || rep[0].Representative.Kind != "boomerang" {
		t.Fatalf("complete reversal should win representative: %+v", rep)
	}
	tie := []Candidate{
		{Kind: "climax", Score: .7, Key: "z", PeakMs: 6000, ContinuityID: "c1"},
		{Kind: "climax", Score: .7, Key: "b", PeakMs: 6000, ContinuityID: "c1"},
		{Kind: "climax", Score: .7, Key: "c", PeakMs: 5000, ContinuityID: "c1"},
	}
	rep2 := ClusterCandidates(tie, HighlightClusterWindowMs)
	if len(rep2) != 1 || rep2[0].Representative.Key != "c" {
		t.Fatalf("tie-break peak/key failed: %+v", rep2)
	}

	// 100 repeated reports and 100 reorderings still produce deterministic clusters.
	var repeated []Candidate
	for i := 0; i < 100; i++ {
		repeated = append(repeated, mk(1000, "k", "p", .60+float64(i%2)*.05, nil))
	}
	if uniq := DedupeCandidates(repeated); len(uniq) != 1 || uniq[0].Score != .65 {
		t.Fatalf("100 repeated reports dedupe wrong: %+v", uniq)
	}
	base := []Candidate{mk(1000, "k1", "p1", .7, nil), mk(4500, "k2", "p2", .7, nil), mk(9500, "k3", "p3", .8, nil)}
	for i := 0; i < 100; i++ {
		shift := i % len(base)
		rot := append(append([]Candidate(nil), base[shift:]...), base[:shift]...)
		if i%2 == 1 {
			for l, r := 0, len(rot)-1; l < r; l, r = l+1, r-1 {
				rot[l], rot[r] = rot[r], rot[l]
			}
		}
		cl := ClusterCandidates(rot, HighlightClusterWindowMs)
		if len(cl) != 2 || cl[0].Representative.Key != "k1" || cl[1].Representative.Key != "k3" || cl[0].Merged != 1 {
			t.Fatalf("order %d changed clusters: %+v", i, cl)
		}
	}

	// Returned copies cannot mutate inputs or each other.
	got := ClusterCandidates([]Candidate{mk(1000, "k", "p", .7, &Reversal{SetupKey: "s", PayoffKey: "p", Tags: []string{"off"}})}, HighlightClusterWindowMs)
	got[0].Representative.Tags = append(got[0].Representative.Tags, "mutated")
	got[0].Members[0].Tags[0] = "mutated-member"
	got[0].Representative.Reversal.Tags[0] = "mutated-rev"
	again := ClusterCandidates([]Candidate{mk(1000, "k", "p", .7, &Reversal{SetupKey: "s", PayoffKey: "p", Tags: []string{"off"}})}, HighlightClusterWindowMs)
	if !reflect.DeepEqual(again[0].Representative.Reversal.Tags, []string{"off"}) {
		t.Fatalf("candidate copy aliasing: %+v", again[0])
	}
}

func TestBuildOfflineEvidence(t *testing.T) {
	// Anchor caster a: no peer rise. b/c rise +6 dB over a 5-sentence baseline. d does not rise.
	var segs []Segment
	for i := int64(0); i < 5; i++ {
		for _, id := range []string{"b", "c", "d"} {
			st := 500 + i*600
			segs = append(segs, Segment{CasterID: id, StartMs: st, EndMs: st + 400, Text: "平稳解说一句", RMSdB: -20, CrossCorr: .12, CleanStart: true, CleanEnd: true, EnergyScore: 1})
		}
	}
	segs = append(segs,
		Segment{CasterID: "b", StartMs: 4500, EndMs: 6000, Text: "这波团灭对面了", RMSdB: -14, CrossCorr: .12, CleanStart: true, CleanEnd: true, EnergyScore: 1.4},
		Segment{CasterID: "c", StartMs: 4700, EndMs: 6200, Text: "漂亮五杀", RMSdB: -14, CrossCorr: .12, CleanStart: true, CleanEnd: true, EnergyScore: 1.5},
		Segment{CasterID: "d", StartMs: 4800, EndMs: 6100, Text: "平稳继续", RMSdB: -18, CrossCorr: .12, CleanStart: true, CleanEnd: true, EnergyScore: 1},
		Segment{CasterID: "b", StartMs: 3000, EndMs: 3400, Text: "广告口播", RMSdB: 0, CrossCorr: .12, IsAdOrFiller: true, CleanStart: true, CleanEnd: true},
		Segment{CasterID: "c", StartMs: 3100, EndMs: 3500, Text: "串音副本", RMSdB: 0, CrossCorr: .9, CleanStart: true, CleanEnd: true},
	)
	anchor := Segment{CasterID: "a", StartMs: 4000, EndMs: 6000, Text: "这波团灭对面", CleanStart: true, CleanEnd: true, EnergyScore: 1.3}
	ev := BuildOfflineEvidence(anchor, OfflineEvidenceOptions{
		OfficialID: "official", OfficialValid: false,
		Curve:    GameEnergyCurve{OriginMs: 0, StepMs: 1000, Values: make([]float64, 20)},
		Segments: segs,
	})
	if ev.ConsensusCount != 2 || !reflect.DeepEqual(ev.PeerRooms, []string{"b", "c"}) {
		t.Fatalf("peer rise mismatch: %+v", ev)
	}
	if ev.OfficialValid || ev.OfficialBase != 0 {
		t.Fatalf("old/invalid official provenance must not be forced true: %+v", ev)
	}
	if !ev.HeardCue {
		t.Fatalf("anchor cue not detected: %+v", ev)
	}
	if ev.ChatRooms != 0 || ev.ChatMessages != 0 {
		t.Fatalf("offline evidence must not invent chat: %+v", ev)
	}
	// Official evidence requires explicit provenance and an overlapping valid bucket.
	curve := GameEnergyCurve{OriginMs: 0, StepMs: 1000, Values: []float64{0, 0, 0, 0, .60, 0, 0, 0, 0, 0}}
	ev2 := BuildOfflineEvidence(anchor, OfflineEvidenceOptions{OfficialID: "official", OfficialValid: true, Curve: curve, Segments: segs})
	if !ev2.OfficialValid || math.Abs(ev2.OfficialBase-.60) > 1e-9 {
		t.Fatalf("official evidence wrong: %+v", ev2)
	}
	evNoOverlap := BuildOfflineEvidence(anchor, OfflineEvidenceOptions{OfficialID: "official", OfficialValid: true, Curve: GameEnergyCurve{OriginMs: 100000, StepMs: 1000, Values: []float64{1}}, Segments: segs})
	if evNoOverlap.OfficialValid {
		t.Fatalf("out-of-range curve must not validate official evidence: %+v", evNoOverlap)
	}
	// BuildOfflineEvidence result drives ordinary highlight classification as peers+cue.
	if c, ok := ClassifyHighlight(anchor, ev, nil); !ok || c.Score != .60 {
		t.Fatalf("peers+cue highlight wrong: %+v ok=%v", c, ok)
	}

	// Legacy cache without correlation measurements (CrossCorr defaults to 0) must
	// not treat peers as independent, even when Off is valid and RMS rises.
	legacy := make([]Segment, len(segs))
	copy(legacy, segs)
	for i := range legacy {
		legacy[i].CrossCorr = 0
	}
	anchorNoCue := Segment{CasterID: "a", StartMs: 4000, EndMs: 6000, Text: "现在双方都在拉扯节奏", CleanStart: true, CleanEnd: true, EnergyScore: 1.2}
	evLegacy := BuildOfflineEvidence(anchorNoCue, OfflineEvidenceOptions{OfficialID: "official", OfficialValid: true, Curve: curve, Segments: legacy})
	if !evLegacy.OfficialValid || evLegacy.ConsensusCount != 0 || len(evLegacy.PeerRooms) != 0 {
		t.Fatalf("missing correlation must not count peers: %+v", evLegacy)
	}
	if c, ok := ClassifyHighlight(anchorNoCue, evLegacy, nil); ok {
		t.Fatalf("off alone from legacy cache must not create highlight: %+v", c)
	}

	// An incomplete boundary (CleanEnd=false) anchor must never enter ordinary index
	// even with Off+Chat/Peers evidence and a strong event word.
	truncated := Segment{CasterID: "a", StartMs: 4000, EndMs: 6000, Text: "这波团灭对面直接拿龙", CleanStart: true, CleanEnd: false}
	strongEv := Evidence{OfficialBase: .8, OfficialValid: true, ChatRooms: 2, ChatMessages: 8}
	if c, ok := ClassifyHighlight(truncated, strongEv, nil); ok {
		t.Fatalf("CleanEnd=false anchor entered highlight: %+v", c)
	}
	noStart := truncated
	noStart.CleanStart = false
	noStart.CleanEnd = true
	if c, ok := ClassifyHighlight(noStart, strongEv, nil); ok {
		t.Fatalf("CleanStart=false anchor entered highlight: %+v", c)
	}
	if evIncomplete := BuildOfflineEvidence(truncated, OfflineEvidenceOptions{Segments: segs}); evIncomplete.HeardCue {
		t.Fatalf("incomplete anchor reported HeardCue: %+v", evIncomplete)
	}
}

func TestAnalyzeFinalEDLRetainedStats(t *testing.T) {
	// Contrast retained across adjacent cuts.
	planContrast := Plan{Cuts: []Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 3000},
		{CasterID: "b", TimelineIn: 3000, TimelineOut: 7000},
	}}
	segsContrast := []Segment{
		ts("a", 0, 3000, "这波风暴龙王我们打得太赚了"),
		ts("b", 3000, 7000, "对面风暴龙王这一波血亏"),
		// Not fully covered by the cut: must not count.
		ts("b", 3000, 7001, "下路趁机带兵线推高地"),
	}
	_, stats := AnalyzeFinalEDL(planContrast, segsContrast, "official", nil)
	if stats.ContrastRelays != 1 || stats.ComplementaryRelays != 0 || stats.BoomerangPayoffs != 0 {
		t.Fatalf("contrast stats wrong: %+v", stats)
	}

	// Complementary retained across adjacent cuts.
	planComp := Plan{Cuts: []Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 3000},
		{CasterID: "b", TimelineIn: 3000, TimelineOut: 7000},
	}}
	segsComp := []Segment{
		ts("a", 0, 3000, "下路团灭对方"),
		ts("b", 3000, 7000, "下路趁机带兵线推高地"),
	}
	_, stats = AnalyzeFinalEDL(planComp, segsComp, "official", nil)
	if stats.ComplementaryRelays != 1 || stats.ContrastRelays != 0 {
		t.Fatalf("complementary stats wrong: %+v", stats)
	}

	// Official bridge cut breaks direct relay.
	planBridge := Plan{Cuts: []Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 3000},
		{CasterID: "official", TimelineIn: 3000, TimelineOut: 5000},
		{CasterID: "b", TimelineIn: 5000, TimelineOut: 9000},
	}}
	segsBridge := []Segment{
		ts("a", 0, 3000, "这波风暴龙王我们打得太赚了"),
		ts("b", 5000, 9000, "对面风暴龙王这一波血亏"),
	}
	_, stats = AnalyzeFinalEDL(planBridge, segsBridge, "official", nil)
	if stats.ContrastRelays != 0 || stats.ComplementaryRelays != 0 {
		t.Fatalf("official bridge must break direct relay: %+v", stats)
	}

	// Reversal retained across ordered complete sentences; evidence callback required.
	planRev := Plan{Cuts: []Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 3000},
		{CasterID: "b", TimelineIn: 3000, TimelineOut: 7000},
		{CasterID: "c", TimelineIn: 7000, TimelineOut: 13000},
	}}
	segsRev := []Segment{
		ts("a", 0, 3000, "这条风暴龙王我们必拿"),
		ts("b", 3000, 7000, "这条风暴龙王被对面抢了"),
		ts("c", 7000, 12000, "这条风暴龙王被对面抢了"),
	}
	calls := 0
	relays, stats := AnalyzeFinalEDL(planRev, segsRev, "official", func(anchor Segment) Evidence {
		calls++
		return Evidence{OfficialBase: .8, OfficialValid: true}
	})
	if stats.BoomerangPayoffs != 1 {
		t.Fatalf("reversal stats wrong: %+v relays=%+v", stats, relays)
	}
	if calls == 0 {
		t.Fatal("evidence callback not used")
	}
	// Without an evidence provider no reversal is counted.
	_, stats = AnalyzeFinalEDL(planRev, segsRev, "official", nil)
	if stats.BoomerangPayoffs != 0 {
		t.Fatalf("nil evidence should not count reversals: %+v", stats)
	}
}
