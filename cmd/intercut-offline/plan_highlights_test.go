package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/azurenigmas/intercut/internal/director"
)

func quietHistory(caster string) []director.Segment {
	var out []director.Segment
	for k := 0; k < 6; k++ {
		out = append(out, director.Segment{CasterID: caster, StartMs: int64(10000 + k*1500), EndMs: int64(11000 + k*1500),
			Text: "铺垫语句内容", RMSdB: -42, EnergyScore: 1.0, CrossCorr: 0.1, CleanStart: true, CleanEnd: true})
	}
	return out
}

func TestOfflineIndexClimaxPeersCueWithoutForcedOfficial(t *testing.T) {
	plan := director.Plan{WindowStartMs: 28000, WindowEndMs: 34000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 28000, TimelineOut: 34000, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	const sentinel = "SENTINEL_HIGHLIGHT_SECRET"
	segs := append(quietHistory("b"), quietHistory("c")...)
	segs = append(segs,
		director.Segment{CasterID: "a", StartMs: 30000, EndMs: 32000, Text: sentinel + "这一波直接团灭对面五个人", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "b", StartMs: 30500, EndMs: 32000, Text: "这波团灭了", RMSdB: -28, EnergyScore: 1.2, CrossCorr: 0.1, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "c", StartMs: 30600, EndMs: 32100, Text: "这波团灭了", RMSdB: -28, EnergyScore: 1.2, CrossCorr: 0.1, CleanStart: true, CleanEnd: true},
	)
	segArt := segmentsArtifact{GameEnergy: director.GameEnergyCurve{OriginMs: 28000, StepMs: 1000, Values: []float64{0.9, 0.9, 0.9, 0.9}},
		Segments: segs}
	// Old schema 6 cache: no provenance fields, even with an official caster configured.
	idx := buildOfflineIndex(plan, segArt, projection, "ref", map[string]bool{"ref": true},
		map[string]string{"a": "c1", "b": "c2", "c": "c3", "ref": "c0"}, false)
	if idx.OfficialEvidence != "missing" {
		t.Fatalf("official provenance not marked missing: %+v", idx)
	}
	if len(idx.Highlights) != 1 {
		t.Fatalf("expected one climax, got %+v", idx.Highlights)
	}
	h := idx.Highlights[0]
	if h.Basis != "planned_edl" || h.Kind != "climax" || h.StartSample != 96000 || h.EndSample != 192000 ||
		h.MatchStartMs != 30000 || h.MatchEndMs != 32000 || h.Anchor == nil || h.Anchor.Caster != "c1" {
		t.Fatalf("unexpected highlight: %+v", h)
	}
	tags := strings.Join(h.Tags, ",")
	if tags != "cue,peers" || strings.Contains(tags, "off") || strings.Contains(tags, "chat") {
		t.Fatalf("old cache forced an official/chat tag: %v", h.Tags)
	}
	if h.Score < 0.5999 || h.Score > 0.6001 {
		t.Fatalf("score = %v, want 0.60 from peers+cue", h.Score)
	}
	raw, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), sentinel) {
		t.Fatalf("new offline metadata leaked sentence text: %s", raw)
	}
}

func TestOfflineIndexRejectsMissingCorrelationAndIncompleteCleanEnd(t *testing.T) {
	plan := director.Plan{WindowStartMs: 28000, WindowEndMs: 34000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 28000, TimelineOut: 34000, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	// Old cache segments have CrossCorr=0 (missing). They may not supply Peers.
	segs := append(quietHistory("b"), quietHistory("c")...)
	for i := range segs {
		segs[i].CrossCorr = 0
	}
	segs = append(segs,
		director.Segment{CasterID: "a", StartMs: 30000, EndMs: 32000, Text: "这一波直接团灭对面五个人", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "b", StartMs: 30500, EndMs: 32000, Text: "这波团灭了", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "c", StartMs: 30600, EndMs: 32100, Text: "这波团灭了", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	)
	art := segmentsArtifact{Segments: segs}
	idx := buildOfflineIndex(plan, art, projection, "", nil, map[string]string{"a": "c1", "b": "c2", "c": "c3"}, false)
	if len(idx.Highlights) != 0 {
		t.Fatalf("missing correlation was treated as usable peers: %+v", idx.Highlights)
	}

	// CleanEnd=false truncated transcript with cue and strong Off must not index.
	official := officialTestArtifact([]director.Segment{
		{CasterID: "a", StartMs: 30000, EndMs: 32000, Text: "这一波直接团灭对面五个人", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: false},
	}, true)
	idx = buildOfflineIndex(plan, official, projection, "ref", map[string]bool{"ref": true},
		map[string]string{"a": "c1", "ref": "c0"}, true)
	if len(idx.Highlights) != 0 {
		t.Fatalf("CleanEnd=false transcript entered index: %+v", idx.Highlights)
	}
}

func TestOfflineIndexReversalWithOfficialProvenanceAndBridgeNegative(t *testing.T) {
	cuts := []director.Cut{
		{CasterID: "a", TimelineIn: 10000, TimelineOut: 16000, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
		{CasterID: "b", TimelineIn: 16000, TimelineOut: 26000, SourceIn: 1000, SourceOut: 11000, Reason: "mpc-dp"},
	}
	plan := director.Plan{WindowStartMs: 10000, WindowEndMs: 26000, Cuts: cuts}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 11000, EndMs: 15000, Text: "这条风暴龙王我们必拿", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 20000, EndMs: 22000, Text: "这条风暴龙王竟然被对面抢了", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}
	values := make([]float64, 30)
	mask := make([]bool, 30)
	for i := range values {
		values[i] = 0.8
		mask[i] = true
	}
	segArt := segmentsArtifact{GameEnergy: director.GameEnergyCurve{OriginMs: 0, StepMs: 1000, Values: values},
		GameEnergySource: "official", GameEnergyOfficialMask: mask, Segments: segs}
	labels := map[string]string{"a": "c1", "b": "c2", "ref": "c0"}
	idx := buildOfflineIndex(plan, segArt, projection, "ref", map[string]bool{"ref": true}, labels, true)
	if idx.OfficialEvidence != "present" {
		t.Fatalf("provenance not present: %+v", idx)
	}
	if len(idx.Highlights) != 1 {
		t.Fatalf("expected one reversal, got %+v", idx.Highlights)
	}
	h := idx.Highlights[0]
	if h.Kind != "boomerang" || h.Setup == nil || h.Payoff == nil || h.Setup.Caster != "c1" || h.Payoff.Caster != "c2" ||
		h.Setup.StartSample != 48000 || h.Setup.EndSample != 240000 || h.Payoff.StartSample != 480000 || h.Payoff.EndSample != 576000 ||
		h.StartSample != 48000 || h.EndSample != 576000 {
		t.Fatalf("unexpected reversal: %+v", h)
	}
	if !strings.Contains(strings.Join(h.Tags, ","), "off") || !strings.Contains(strings.Join(h.Tags, ","), "reversal") {
		t.Fatalf("reversal tags = %v", h.Tags)
	}
	if idx.Relays.BoomerangPayoffs != 1 {
		t.Fatalf("retained reversal count = %+v", idx.Relays)
	}

	// A bridge cut between setup and payoff breaks continuity for the index.
	withBridge := plan
	withBridge.Cuts = []director.Cut{
		cuts[0],
		{CasterID: "c", TimelineIn: 16000, TimelineOut: 20000, SourceIn: 1000, SourceOut: 5000, Reason: "clean-bridge"},
		{CasterID: "b", TimelineIn: 20000, TimelineOut: 26000, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
	}
	projection, err = projectForAudit(withBridge, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	idx = buildOfflineIndex(withBridge, segArt, projection, "ref", map[string]bool{"ref": true}, labels, true)
	for _, h := range idx.Highlights {
		if h.Kind == "boomerang" {
			t.Fatalf("reversal paired across a bridge: %+v", h)
		}
	}
	if idx.Relays.BoomerangPayoffs != 0 {
		t.Fatalf("bridge reversal was counted: %+v", idx.Relays)
	}

	// A reversal whose payoff is not covered by the EDL is never indexed.
	unselected := plan
	unselected.Cuts = []director.Cut{cuts[0]}
	projection, err = projectForAudit(unselected, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	idx = buildOfflineIndex(unselected, segArt, projection, "ref", map[string]bool{"ref": true}, labels, true)
	for _, h := range idx.Highlights {
		if h.Kind == "boomerang" || h.Payoff != nil {
			t.Fatalf("unselected payoff was indexed: %+v", h)
		}
	}
	if idx.Relays.BoomerangPayoffs != 0 {
		t.Fatalf("unselected reversal was counted: %+v", idx.Relays)
	}
}

func TestOfflineIndexLoudnormEstimate(t *testing.T) {
	plan := director.Plan{WindowStartMs: 0, WindowEndMs: 20000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 10000, SourceIn: 3000, SourceOut: 4000, Reason: "mpc-dp"},
		{CasterID: "b", TimelineIn: 10000, TimelineOut: 20000, SourceIn: 6000, SourceOut: 16000, Reason: "mpc-dp", AudioLeadInMs: 200},
	}}
	projection, err := projectForAudit(plan, 30, true)
	if err != nil {
		t.Fatal(err)
	}
	if !projection.LoudnormEstimate {
		t.Fatal("loudnorm projection not marked as estimate")
	}
	if projection.Segments[1].AudioStartSample != projection.Segments[1].StartSample {
		t.Fatalf("loudnorm projection applied a J-cut offset: %+v", projection.Segments[1])
	}
}

func TestOfflineAuditProjectionNumericalSamples(t *testing.T) {
	plan := director.Plan{WindowStartMs: 0, WindowEndMs: 20000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 10000, SourceIn: 0, SourceOut: 10000, Reason: "mpc-dp"},
		{CasterID: "b", TimelineIn: 10000, TimelineOut: 20000, SourceIn: 0, SourceOut: 10000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, true)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 3000, Text: "a"},
		{CasterID: "b", StartMs: 12000, EndMs: 14000, Text: "b"},
		{CasterID: "a", StartMs: 0, EndMs: 10000, Text: "a long"},
	}
	// Segment endpoints exactly at the seam are not a mid-cut overlap.
	in, out, fade := auditPlanAgainstProjection(plan, segs, projection)
	if in != 0 || out != 0 {
		t.Fatalf("seam touching a segment endpoint counted as mid-cut: in=%d out=%d fade=%d", in, out, fade)
	}
	// One native sample inward (and one ms here) is an interior cut-in/cut-out.
	segs[0] = director.Segment{CasterID: "a", StartMs: 0, EndMs: 10001, Text: "a long"}
	segs[1] = director.Segment{CasterID: "b", StartMs: 9999, EndMs: 14000, Text: "b long"}
	in, out, fade = auditPlanAgainstProjection(plan, segs, projection)
	if in != 1 || out != 1 || fade < 2 {
		t.Fatalf("audit projection missed interior seams: in=%d out=%d fade=%d", in, out, fade)
	}
}

func TestOfflineOfficialProvenanceAndSchema6Cache(t *testing.T) {
	curve := director.GameEnergyCurve{OriginMs: 0, StepMs: 1000, Values: []float64{0.2, 0.8, 0.3}}
	rms := make([]float64, 200) // 20 ms steps -> [0, 4000)
	for i := range rms {
		rms[i] = 0.01
	}
	source, mask := officialCurveProvenance("ref", 0, 20, rms, curve)
	if source != "official" || len(mask) != 3 || !mask[0] || !mask[1] || !mask[2] {
		t.Fatalf("provenance = %q %v", source, mask)
	}
	if source, mask := officialCurveProvenance("", 0, 20, rms, curve); source != "consensus" || mask != nil {
		t.Fatalf("no official branch = %q %v", source, mask)
	}
	// Only explicitly covered buckets may contribute official evidence.
	partial := []bool{false, true, false}
	if base, ok := officialBaseForWindow(curve, partial, 1500, 4000); !ok || base != 0.8 {
		t.Fatalf("covered base = %v %v", base, ok)
	}
	if _, ok := officialBaseForWindow(curve, []bool{false, false, false}, 0, 3000); ok {
		t.Fatal("uncovered window returned official evidence")
	}
	if _, ok := officialBaseForWindow(curve, nil, 0, 3000); ok {
		t.Fatal("missing mask returned official evidence")
	}

	// Old schema 6 cache without provenance stays readable and marks no official evidence.
	old := segmentsArtifact{SchemaVersion: 6, AECMode: "pbfdaf", WindowStart: 0, WindowEnd: 3000,
		Segments: []director.Segment{{CasterID: "a", StartMs: 0, EndMs: 1000, Text: "旧缓存"}}}
	path := filepath.Join(t.TempDir(), "segments.json")
	if err := writeJSON(path, old); err != nil {
		t.Fatal(err)
	}
	loaded, err := runOrLoadSegments(t.Context(), nil, nil, 0, 3000, "pbfdaf", path, false)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.SchemaVersion != 6 || loaded.GameEnergySource != "" || loaded.GameEnergyOfficialMask != nil || len(loaded.Segments) != 1 {
		t.Fatalf("old schema 6 cache not readable: %+v", loaded)
	}
	// New optional provenance survives a cache round trip.
	withProv := old
	withProv.GameEnergy = curve
	withProv.GameEnergySource = source
	withProv.GameEnergyOfficialMask = mask
	if err := writeJSON(path, withProv); err != nil {
		t.Fatal(err)
	}
	loaded, err = runOrLoadSegments(t.Context(), nil, nil, 0, 3000, "pbfdaf", path, false)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.GameEnergySource != "official" || len(loaded.GameEnergyOfficialMask) != 3 || !loaded.GameEnergyOfficialMask[1] {
		t.Fatalf("provenance lost in cache: %+v", loaded)
	}
}

func TestOfflineIndexRetainedRelationStats(t *testing.T) {
	labels := map[string]string{"a": "c1", "b": "c2"}
	run := func(prevText, nextText string, wantContrast, wantComplementary int) {
		t.Helper()
		plan := director.Plan{WindowStartMs: 0, WindowEndMs: 9000, Cuts: []director.Cut{
			{CasterID: "a", TimelineIn: 0, TimelineOut: 4500, SourceIn: 1000, SourceOut: 5500, Reason: "mpc-dp"},
			{CasterID: "b", TimelineIn: 4500, TimelineOut: 9000, SourceIn: 1000, SourceOut: 5500, Reason: "mpc-dp"},
		}}
		projection, err := projectForAudit(plan, 30, false)
		if err != nil {
			t.Fatal(err)
		}
		segs := []director.Segment{
			{CasterID: "a", StartMs: 1000, EndMs: 4000, Text: prevText, RMSdB: -30, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
			{CasterID: "b", StartMs: 5000, EndMs: 8000, Text: nextText, RMSdB: -30, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		}
		idx := buildOfflineIndex(plan, segmentsArtifact{Segments: segs}, projection, "", nil, labels, false)
		if idx.Relays.ContrastRelays != wantContrast || idx.Relays.ComplementaryRelays != wantComplementary {
			t.Fatalf("relation stats %+v, want contrast=%d complementary=%d", idx.Relays, wantContrast, wantComplementary)
		}
		for _, h := range idx.Highlights {
			for _, tag := range h.Tags {
				if tag == "off" || tag == "chat" {
					t.Fatalf("invented evidence tag %q in %+v", tag, h)
				}
			}
		}
	}
	run("京东这波开团打得太赚了", "这波开团亏惨了太蠢了", 1, 0)
	run("下路团灭对方", "下路趁机带兵线推高地", 0, 1)
}

func officialTestArtifact(segs []director.Segment, high bool) segmentsArtifact {
	values := make([]float64, 60)
	mask := make([]bool, 60)
	for i := range values {
		if high {
			values[i] = 0.8
			mask[i] = true
		} else {
			values[i] = 0.2
			mask[i] = true
		}
	}
	return segmentsArtifact{GameEnergy: director.GameEnergyCurve{OriginMs: 0, StepMs: 1000, Values: values},
		GameEnergySource: "official", GameEnergyOfficialMask: mask, Segments: segs}
}

func TestOfflineEvidenceSharedByPlannerAndIndex(t *testing.T) {
	plan := director.Plan{WindowStartMs: 10000, WindowEndMs: 26000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 10000, TimelineOut: 16000, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
		{CasterID: "b", TimelineIn: 16000, TimelineOut: 26000, SourceIn: 1000, SourceOut: 11000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 11000, EndMs: 15000, Text: "这条风暴龙王我们必拿", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 20000, EndMs: 22000, Text: "这条风暴龙王竟然被对面抢了", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}
	segArt := officialTestArtifact(segs, true)
	officials := map[string]bool{"ref": true}
	labels := map[string]string{"a": "c1", "b": "c2", "ref": "c0"}
	// The builder used by the planner is the same object passed to the final index.
	builder := newOfflineEvidenceBuilder(segArt, "ref", offlineProvenanceAvailable(segArt, "ref"))
	ev := builder.Evidence(segs[1])
	if !ev.OfficialValid || ev.OfficialBase < 0.55 {
		t.Fatalf("new cache lost official evidence: %+v", ev)
	}
	idx := buildOfflineIndexWithEvidence(plan, segArt, projection, "ref", officials, labels, builder)
	if idx.OfficialEvidence != "present" || len(idx.Highlights) != 1 || idx.Highlights[0].Kind != "boomerang" ||
		idx.Relays.BoomerangPayoffs != 1 {
		t.Fatalf("shared official evidence did not reach final index: %+v", idx)
	}

	// Old schema 6 cache has no provenance: neither planner evidence nor index may claim Off.
	old := officialTestArtifact(segs, true)
	old.GameEnergySource = ""
	old.GameEnergyOfficialMask = nil
	oldBuilder := newOfflineEvidenceBuilder(old, "ref", offlineProvenanceAvailable(old, "ref"))
	if ev := oldBuilder.Evidence(segs[1]); ev.OfficialValid || ev.OfficialBase != 0 {
		t.Fatalf("old cache fabricated official evidence: %+v", ev)
	}
	idx = buildOfflineIndexWithEvidence(plan, old, projection, "ref", officials, labels, oldBuilder)
	if idx.OfficialEvidence != "missing" || len(idx.Highlights) != 0 || idx.Relays.BoomerangPayoffs != 0 {
		t.Fatalf("old cache produced official-only reversal: %+v", idx)
	}
}

func TestOfflineReversalSelectsBestSetupPerPayoff(t *testing.T) {
	plan := director.Plan{WindowStartMs: 0, WindowEndMs: 17500, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 7000, SourceIn: 1000, SourceOut: 8000, Reason: "mpc-dp"},
		{CasterID: "b", TimelineIn: 7000, TimelineOut: 11500, SourceIn: 1000, SourceOut: 5500, Reason: "mpc-dp"},
		{CasterID: "c", TimelineIn: 11500, TimelineOut: 17500, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 3000, Text: "这条风暴龙王我们必拿", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 7100, EndMs: 8800, Text: "这条风暴龙王我们必拿", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "c", StartMs: 12000, EndMs: 14000, Text: "这条风暴龙王竟然被对面抢了", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}
	segArt := officialTestArtifact(segs, true)
	labels := map[string]string{"a": "c1", "b": "c2", "c": "c3", "ref": "c0"}
	idx := buildOfflineIndex(plan, segArt, projection, "ref", map[string]bool{"ref": true}, labels, true)
	if idx.Relays.BoomerangPayoffs != 1 {
		t.Fatalf("multiple setups for one payoff double counted: %+v", idx.Relays)
	}
	var booms []edlHighlight
	for _, h := range idx.Highlights {
		if h.Kind == "boomerang" {
			booms = append(booms, h)
		}
	}
	if len(booms) != 1 || booms[0].Setup == nil || booms[0].Setup.Caster != "c2" {
		t.Fatalf("did not choose the shortest-gap setup exactly once: %+v", idx.Highlights)
	}
}

func TestOfflineContinuityBlocksPairingAndClustering(t *testing.T) {
	labels := map[string]string{"a": "c1", "b": "c2", "c": "c3", "ref": "c0"}
	officials := map[string]bool{"ref": true}
	// Official cut between setup and payoff breaks reversal continuity.
	plan := director.Plan{WindowStartMs: 0, WindowEndMs: 30000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 8000, SourceIn: 1000, SourceOut: 9000, Reason: "mpc-dp"},
		{CasterID: "ref", TimelineIn: 8000, TimelineOut: 14000, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
		{CasterID: "c", TimelineIn: 14000, TimelineOut: 24000, SourceIn: 1000, SourceOut: 11000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 4000, Text: "这条风暴龙王我们必拿", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "c", StartMs: 18000, EndMs: 20000, Text: "这条风暴龙王竟然被对面抢了", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}
	segArt := officialTestArtifact(segs, true)
	idx := buildOfflineIndex(plan, segArt, projection, "ref", officials, labels, true)
	if idx.Relays.BoomerangPayoffs != 0 {
		t.Fatalf("reversal paired across official cut: %+v", idx)
	}
	for _, h := range idx.Highlights {
		if h.Kind == "boomerang" {
			t.Fatalf("reversal across official cut indexed: %+v", h)
		}
	}

	// Two ordinary highlights within 8 s in different continuity segments
	// (separated by a bridge cut) must not be clustered together.
	clusterPlan := director.Plan{WindowStartMs: 0, WindowEndMs: 10500, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 5000, SourceIn: 1000, SourceOut: 6000, Reason: "mpc-dp"},
		{CasterID: "c", TimelineIn: 5000, TimelineOut: 5500, SourceIn: 1000, SourceOut: 1500, Reason: "clean-bridge"},
		{CasterID: "b", TimelineIn: 5500, TimelineOut: 10500, SourceIn: 1000, SourceOut: 6000, Reason: "mpc-dp"},
	}}
	projection, err = projectForAudit(clusterPlan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	clusterSegs := []director.Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 4000, Text: "这一波直接团灭对面五个人", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 6000, EndMs: 9000, Text: "这一波直接团灭对面五个人", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}
	clusterArt := officialTestArtifact(clusterSegs, true)
	idx = buildOfflineIndex(clusterPlan, clusterArt, projection, "ref", officials, labels, true)
	if len(idx.Highlights) != 2 {
		t.Fatalf("highlights across bridge were clustered together: %+v", idx.Highlights)
	}
}

func TestOfflineOffEvidenceDoesNotDoubleCountSharedOfficialAudio(t *testing.T) {
	plan := director.Plan{WindowStartMs: 28000, WindowEndMs: 34000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 28000, TimelineOut: 34000, SourceIn: 1000, SourceOut: 7000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	// Two casters re-broadcasting the same official audio have high envelope
	// correlation; they must not add an independent Peers vote on top of Off.
	segs := append(quietHistory("b"), quietHistory("c")...)
	for i := range segs {
		segs[i].CrossCorr = 0.85
	}
	segs = append(segs,
		director.Segment{CasterID: "a", StartMs: 30000, EndMs: 32000, Text: "这一波直接团灭对面五个人", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "b", StartMs: 30500, EndMs: 32000, Text: "这波团灭了", RMSdB: -28, EnergyScore: 1.2, CrossCorr: 0.85, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "c", StartMs: 30600, EndMs: 32100, Text: "这波团灭了", RMSdB: -28, EnergyScore: 1.2, CrossCorr: 0.85, CleanStart: true, CleanEnd: true},
	)
	segArt := officialTestArtifact(segs, true)
	idx := buildOfflineIndex(plan, segArt, projection, "ref", map[string]bool{"ref": true},
		map[string]string{"a": "c1", "b": "c2", "c": "c3", "ref": "c0"}, true)
	if len(idx.Highlights) != 1 {
		t.Fatalf("expected one official climax, got %+v", idx.Highlights)
	}
	h := idx.Highlights[0]
	tags := strings.Join(h.Tags, ",")
	if strings.Contains(tags, "peers") {
		t.Fatalf("shared official audio was double-counted as peers: %v", h.Tags)
	}
	if h.Score < 0.6499 || h.Score > 0.6501 {
		t.Fatalf("Off+Cue score = %v, want 0.65 without peers", h.Score)
	}

	// Official transcript missing (no cue) plus two casters re-broadcasting the
	// same official audio must not form Off+Peers 0.75.
	noCue := append(quietHistory("b"), quietHistory("c")...)
	for i := range noCue {
		noCue[i].CrossCorr = 0.85
	}
	noCue = append(noCue,
		director.Segment{CasterID: "a", StartMs: 30000, EndMs: 32000, Text: "这波打得很热闹", RMSdB: -28, EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "b", StartMs: 30500, EndMs: 32000, Text: "这波确实热闹", RMSdB: -28, EnergyScore: 1.2, CrossCorr: 0.85, CleanStart: true, CleanEnd: true},
		director.Segment{CasterID: "c", StartMs: 30600, EndMs: 32100, Text: "这波确实热闹", RMSdB: -28, EnergyScore: 1.2, CrossCorr: 0.85, CleanStart: true, CleanEnd: true},
	)
	idx = buildOfflineIndex(plan, officialTestArtifact(noCue, true), projection, "ref", map[string]bool{"ref": true},
		map[string]string{"a": "c1", "b": "c2", "c": "c3", "ref": "c0"}, true)
	if len(idx.Highlights) != 0 {
		t.Fatalf("same official audio produced Off+Peers highlight: %+v", idx.Highlights)
	}
}
