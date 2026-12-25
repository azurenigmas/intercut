package director

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// loadRecordedSegments is optional local verification only. Default go test must
// not fail when the user replaces the local recording/cache with a different one.
func loadRecordedSegments(t *testing.T) []Segment {
	t.Helper()
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("optional local 419-sentence cache verification; set INTERCUT_RUN_SAMPLES=1")
	}
	data, err := os.ReadFile("../../data/output/offline/segments.json")
	if os.IsNotExist(err) {
		t.Skip("no local offline segment cache")
	}
	if err != nil {
		t.Fatal(err)
	}
	var artifact struct {
		Segments    []Segment `json:"segments"`
		WindowEndMs int64     `json:"window_end_ms"`
	}
	if err := json.Unmarshal(data, &artifact); err != nil {
		t.Fatal(err)
	}
	if len(artifact.Segments) != 419 || artifact.WindowEndMs != 773000 {
		t.Skipf("local cache has %d segments ending at %dms, not the 419-sentence fixture", len(artifact.Segments), artifact.WindowEndMs)
	}
	return artifact.Segments
}

func recordedByStart(t *testing.T, segs []Segment, caster string, start int64) Segment {
	t.Helper()
	for _, s := range segs {
		if s.CasterID == caster && s.StartMs == start {
			return s
		}
	}
	t.Skipf("cached segment %s@%d not found in optional local fixture", caster, start)
	return Segment{}
}

func TestReversalIndependentEdgeCounterexamples(t *testing.T) {
	strong := Evidence{OfficialBase: 0.8, OfficialValid: true}
	pairs := [][2]string{
		{"微博暖阳这波必死", "微博花卷没死"},
		{"京东这波能守住上路高地", "京东下路高地被破了"},
		{"微博这条龙必须拿", "微博这条龙被对面抢了"},
		{"微博拿下了风暴龙王", "微博风暴龙王被抢了"},
		{"微博这把不能赢", "微博这把输了"},
		{"暖阳这波不可能死", "暖阳没有死了吧"},
		{"京东必拿风暴龙王", "京东风暴龙王差点被抢了"},
		{"这波微博必赢", "微博差点输了"},
	}
	for _, pair := range pairs {
		setup, payoff := ts("a", 1000, 4000, pair[0]), ts("b", 9000, 12000, pair[1])
		if rev, ok := MatchReversal(setup, payoff, strong); ok {
			t.Errorf("false positive %s -> %s (%s)", pair[0], pair[1], rev.Anchor)
		}
		if edge := ScoreSemanticEdge(setup, payoff, strong); edge.Bonus != 0 {
			t.Errorf("false semantic bonus %s -> %s: %+v", pair[0], pair[1], edge)
		}
	}
}

func TestReversalLogicControlsAndCategoryDisambiguation(t *testing.T) {
	strong := Evidence{OfficialBase: 0.8, OfficialValid: true}
	// Controls: same team same player, same lane same building, and explicit
	// negated outcome remain valid reversals.
	positives := []struct {
		name          string
		setup, payoff string
		kind, anchor  string
	}{
		{"same_team_same_player", "微博暖阳这波必死", "微博暖阳没死", "survival", "暖阳"},
		{"same_lane_same_building", "京东这波能守住上路高地", "京东上路高地被破了", "structure", "高地"},
		{"negated_death_outcome", "暖阳这波必死", "暖阳没有死", "survival", "暖阳"},
		{"negated_win_prediction", "微博这把不会赢", "微博这把赢了", "win", "微博"},
		// 十拿九稳 exists in both resource and win tables; concrete object decides.
		{"disambiguate_resource_shared_phrase", "微博这条龙十拿九稳", "微博这条龙被对面抢了", "resource", "龙"},
		{"disambiguate_win_shared_phrase", "这把微博十拿九稳", "微博输了", "win", "微博"},
	}
	for _, c := range positives {
		rev, ok := MatchReversal(ts("a", 1000, 4000, c.setup), ts("b", 9000, 12000, c.payoff), strong)
		if !ok {
			t.Errorf("%s: expected valid reversal %s -> %s", c.name, c.setup, c.payoff)
			continue
		}
		if rev.Kind != c.kind || rev.Anchor != c.anchor {
			t.Errorf("%s: got %s/%s want %s/%s", c.name, rev.Kind, rev.Anchor, c.kind, c.anchor)
		}
	}

	// Fixed small local negatives without reading any user recording.
	fixedNegatives := []struct {
		name          string
		setup, payoff string
		payMod        func(*Segment)
	}{
		{"conditional_death_plus_done", "哥哥这波只要被二闪到了就必死", "完了", nil},
		{"stable_hedge_qiuwen", "微博这把稳赢了", "微博这把求稳了", nil},
		{"missing_clean_end", "微博这把稳赢了", "微博这把输了", func(s *Segment) { s.CleanEnd = false }},
	}
	for _, c := range fixedNegatives {
		setup, payoff := ts("a", 1000, 4000, c.setup), ts("b", 9000, 12000, c.payoff)
		if c.payMod != nil {
			c.payMod(&payoff)
		}
		if rev, ok := MatchReversal(setup, payoff, strong); ok {
			t.Errorf("%s: fixed local negative matched: %+v", c.name, rev)
		}
	}
}

func TestMatchReversalPositiveRules(t *testing.T) {
	off := Evidence{OfficialBase: 0.8, OfficialValid: true}
	all := Evidence{OfficialBase: 0.8, OfficialValid: true, ConsensusCount: 3, ChatRooms: 3, ChatMessages: 20}
	cases := []struct {
		name      string
		setup     Segment
		payoff    Segment
		evidence  Evidence
		kind      string
		anchor    string
		wantScore float64
		wantGap   int64
		sources   uint32
	}{
		{
			name:     "resource_off_same_source",
			setup:    ts("a", 1000, 4000, "这条风暴龙王我们必拿"),
			payoff:   ts("a", 10000, 13000, "这条风暴龙王竟然被对面抢了"),
			evidence: off,
			kind:     "resource", anchor: "风暴龙王",
			wantScore: 0.80, wantGap: 6000, sources: EvidenceOff,
		},
		{
			name:     "resource_all_sources_cross_source_explicit_team",
			setup:    ts("a", 1000, 4000, "微博这条风暴龙王我们必拿"),
			payoff:   ts("b", 7000, 10000, "微博这条风暴龙王竟然被对面抢了"),
			evidence: all,
			kind:     "resource", anchor: "风暴龙王",
			wantScore: 1.0, wantGap: 3000, sources: EvidenceOff | EvidencePeers | EvidenceChat,
		},
		{
			name:     "survival_death_prediction",
			setup:    ts("a", 1000, 4000, "暖阳这波必死"),
			payoff:   ts("b", 10000, 12500, "暖阳没死"),
			evidence: off,
			kind:     "survival", anchor: "暖阳",
			wantScore: 0.80, wantGap: 6000, sources: EvidenceOff,
		},
		{
			name:     "survival_strong_impossible_death_phrase",
			setup:    ts("a", 1000, 4000, "暖阳不可能死"),
			payoff:   ts("a", 10000, 12500, "暖阳被秒了"),
			evidence: off,
			kind:     "survival", anchor: "暖阳",
			wantScore: 0.80, wantGap: 6000, sources: EvidenceOff,
		},
		{
			name:     "structure_hold_broken",
			setup:    ts("a", 1000, 4000, "京东这波能守住高地"),
			payoff:   ts("b", 12000, 15000, "京东高地被破了"),
			evidence: off,
			kind:     "structure", anchor: "高地",
			wantScore: 0.80, wantGap: 8000, sources: EvidenceOff,
		},
		{
			name:     "win_stable_refused_stolen",
			setup:    ts("a", 1000, 4000, "这把微博稳了"),
			payoff:   ts("b", 10000, 12500, "微博输了"),
			evidence: off,
			kind:     "win", anchor: "微博",
			wantScore: 0.80, wantGap: 6000, sources: EvidenceOff,
		},
		{
			name:     "short_gap_gets_bonus",
			setup:    ts("a", 1000, 4000, "这条风暴龙王我们必拿"),
			payoff:   ts("b", 7000, 10000, "这条风暴龙王被对面抢了"),
			evidence: off,
			kind:     "resource", anchor: "风暴龙王",
			wantScore: 0.80, wantGap: 3000, sources: EvidenceOff,
		},
		{
			name:     "long_gap_no_twelve_second_bonus",
			setup:    ts("a", 1000, 4000, "这条风暴龙王我们必拿"),
			payoff:   ts("b", 29000, 32000, "这条风暴龙王被对面抢了"),
			evidence: off,
			kind:     "resource", anchor: "风暴龙王",
			wantScore: 0.75, wantGap: 25000, sources: EvidenceOff,
		},
	}
	for _, c := range cases {
		rev, ok := MatchReversal(c.setup, c.payoff, c.evidence)
		if !ok {
			t.Errorf("%s: expected match", c.name)
			continue
		}
		if rev.Kind != c.kind || rev.Anchor != c.anchor {
			t.Errorf("%s: kind/anchor=%s/%s want %s/%s", c.name, rev.Kind, rev.Anchor, c.kind, c.anchor)
		}
		if math.Abs(rev.Score-c.wantScore) > 1e-9 {
			t.Errorf("%s: score=%.4f want %.4f", c.name, rev.Score, c.wantScore)
		}
		if rev.GapMs != c.wantGap {
			t.Errorf("%s: gap=%d want %d", c.name, rev.GapMs, c.wantGap)
		}
		if rev.Sources != c.sources {
			t.Errorf("%s: sources=%d want %d", c.name, rev.Sources, c.sources)
		}
		if rev.SetupKey == "" || rev.PayoffKey == "" || rev.SetupKey == rev.PayoffKey {
			t.Errorf("%s: bad keys %q %q", c.name, rev.SetupKey, rev.PayoffKey)
		}
	}
}

func TestMatchReversalGapAndEvidenceBoundaries(t *testing.T) {
	off := Evidence{OfficialBase: 0.8, OfficialValid: true}
	setup := ts("a", 1000, 4000, "这条风暴龙王我们必拿")
	for _, gap := range []int64{2999, 3000, 25000, 25001} {
		payoff := ts("b", 4000+gap, 4000+gap+2500, "这条风暴龙王被对面抢了")
		_, ok := MatchReversal(setup, payoff, off)
		want := gap == 3000 || gap == 25000
		if ok != want {
			t.Errorf("gap=%d matched=%v want %v", gap, ok, want)
		}
	}

	// Off requires the explicit validity flag and threshold >= 0.55.
	payoff := ts("b", 10000, 12500, "这条风暴龙王被对面抢了")
	for _, ev := range []Evidence{
		{},
		{OfficialBase: 0.8, OfficialValid: false},
		{OfficialBase: 0.54, OfficialValid: true},
		{ChatRooms: 1, ChatMessages: 50},
		{ChatRooms: 2, ChatMessages: 5},
		{ConsensusCount: 1},
	} {
		if _, ok := MatchReversal(setup, payoff, ev); ok {
			t.Errorf("weak/invalid evidence should not corroborate: %+v", ev)
		}
	}
	if _, ok := MatchReversal(setup, payoff, Evidence{OfficialBase: 0.55, OfficialValid: true}); !ok {
		t.Error("official base at 0.55 should corroborate")
	}
	if _, ok := MatchReversal(setup, payoff, Evidence{ConsensusCount: 2}); !ok {
		t.Error("two independent peers should corroborate")
	}
	if _, ok := MatchReversal(setup, payoff, Evidence{ChatRooms: 2, ChatMessages: 6}); !ok {
		t.Error("minimum valid chat peak should corroborate")
	}
	if _, ok := MatchReversal(setup, payoff, Evidence{OfficialBase: 0.9, OfficialValid: true, Boundary: true}); ok {
		t.Error("known game boundary must break pairing")
	}
	if _, ok := MatchReversal(setup, payoff, Evidence{OfficialBase: 0.9, OfficialValid: true, ContextMismatch: true}); ok {
		t.Error("context mismatch must break pairing")
	}
}

func TestMatchReversalNegativeTable(t *testing.T) {
	strong := Evidence{OfficialBase: 0.9, OfficialValid: true, ConsensusCount: 4, ChatRooms: 4, ChatMessages: 30}
	cases := []struct {
		name  string
		setup Segment
		pay   Segment
	}{
		{"conditional", ts("a", 1000, 4000, "暖阳只要被开到就必死"), ts("b", 10000, 12500, "暖阳没死")},
		{"speculative", ts("a", 1000, 4000, "暖阳可能会死"), ts("b", 10000, 12500, "暖阳没死")},
		{"reported", ts("a", 1000, 4000, "他说暖阳必死"), ts("b", 10000, 12500, "暖阳没死")},
		{"rhetorical", ts("a", 1000, 4000, "暖阳怎么可能死"), ts("b", 10000, 12500, "暖阳没死")},
		{"hedge_stable_win", ts("a", 1000, 4000, "这把微博求稳了"), ts("b", 10000, 12500, "微博输了")},
		{"too_stable_win", ts("a", 1000, 4000, "这把微博太稳了"), ts("b", 10000, 12500, "微博输了")},
		{"standalone_done", ts("a", 1000, 4000, "暖阳必死"), ts("b", 10000, 12500, "完了")},
		{"standalone_gone", ts("a", 1000, 4000, "暖阳必死"), ts("b", 10000, 12500, "没了")},
		{"standalone_counter", ts("a", 1000, 4000, "暖阳必死"), ts("b", 10000, 12500, "反打")},
		{"same_direction", ts("a", 1000, 4000, "这条风暴龙王我们必拿"), ts("b", 10000, 12500, "这条风暴龙王我们拿到了")},
		{"object_conflict", ts("a", 1000, 4000, "这条风暴龙王我们必拿"), ts("b", 10000, 12500, "这条主宰被对面抢了")},
		{"subject_conflict", ts("a", 1000, 4000, "京东这波能守住高地"), ts("b", 10000, 12500, "微博高地被破了")},
		{"cross_source_ambiguous_we", ts("a", 1000, 4000, "我们这条风暴龙王必拿"), ts("b", 10000, 12500, "我们这条风暴龙王被抢了")},
		{"missing_clean_end", ts("a", 1000, 4000, "暖阳必死"), func() Segment { s := ts("b", 10000, 12500, "暖阳没死"); s.CleanEnd = false; return s }()},
		{"missing_clean_start", func() Segment { s := ts("a", 1000, 4000, "暖阳必死"); s.CleanStart = false; return s }(), ts("b", 10000, 12500, "暖阳没死")},
		{"ad_setup", func() Segment { s := ts("a", 1000, 4000, "暖阳必死"); s.IsAdOrFiller = true; return s }(), ts("b", 10000, 12500, "暖阳没死")},
		{"official_only_payoff", ts("a", 1000, 4000, "暖阳必死"), func() Segment { s := ts("b", 10000, 12500, "暖阳没死"); s.IsOfficialOnly = true; return s }()},
		{"double_negation", ts("a", 1000, 4000, "暖阳不可能不死"), ts("b", 10000, 12500, "暖阳被秒了")},
	}
	for _, c := range cases {
		if _, ok := MatchReversal(c.setup, c.pay, strong); ok {
			t.Errorf("%s: unexpectedly matched", c.name)
		}
	}
}

func TestScoreSemanticEdgeTakesMaximum(t *testing.T) {
	// Contrast + reversal on the same pair takes the larger reward, never the sum.
	setup := ts("a", 1000, 4000, "这条风暴龙王我们必拿")
	payoff := ts("b", 10000, 13000, "风暴龙王居然被对面抢走了")
	all := Evidence{OfficialBase: .8, OfficialValid: true, ConsensusCount: 3, ChatRooms: 3, ChatMessages: 20}
	edge := ScoreSemanticEdge(setup, payoff, all)
	if edge.Kind != "boomerang" {
		t.Fatalf("expected boomerang edge, got %+v", edge)
	}
	if edge.Bonus > BonusCumulativeMax || edge.Bonus > BonusReversalMax || edge.Bonus <= BonusContrast {
		t.Fatalf("reversal score must win and stay capped: %+v", edge)
	}
	// Contrast only edge uses the 0.28 direct cap.
	contrast := ScoreSemanticEdge(
		ts("a", 0, 3000, "京东这波开团打得太赚了"),
		ts("b", 3500, 6500, "这波开团亏惨了太蠢了"),
		Evidence{},
	)
	if contrast.Kind != RelationContrast || contrast.Bonus != BonusContrast {
		t.Fatalf("contrast edge wrong: %+v", contrast)
	}
	// Complementary edge uses 0.18.
	comp := ScoreSemanticEdge(
		ts("a", 0, 3000, "下路团灭对方"),
		ts("b", 3500, 6500, "下路趁机带兵线推高地"),
		Evidence{},
	)
	if comp.Kind != RelationComplementary || comp.Bonus != BonusComplementary {
		t.Fatalf("complementary edge wrong: %+v", comp)
	}
	// No evidence and no relation returns zero.
	if zero := ScoreSemanticEdge(setup, payoff, Evidence{}); zero.Bonus != 0 {
		t.Fatalf("uncorroborated pair must be zero: %+v", zero)
	}
}

func TestSelectBestReversalOrdering(t *testing.T) {
	cands := []Reversal{
		{Score: .75, GapMs: 9000, SetupKey: "s1", PayoffKey: "p2"},
		{Score: .80, GapMs: 12000, SetupKey: "s2", PayoffKey: "p1"},
		{Score: .80, GapMs: 3000, SetupKey: "s3", PayoffKey: "p9"},
		{Score: .80, GapMs: 3000, SetupKey: "s3", PayoffKey: "p1"},
		{Score: .80, GapMs: 3000, SetupKey: "s2", PayoffKey: "p9"},
	}
	got, ok := SelectBestReversal(cands)
	if !ok || got.SetupKey != "s2" || got.PayoffKey != "p9" {
		t.Fatalf("best reversal order wrong: %+v ok=%v", got, ok)
	}
	if _, ok := SelectBestReversal(nil); ok {
		t.Fatal("empty reversal selection must fail")
	}
}

func TestRecordedCacheRelationNegatives(t *testing.T) {
	segs := loadRecordedSegments(t)
	conditional := recordedByStart(t, segs, "shuye", 239794)
	done := recordedByStart(t, segs, "kewen", 250482)
	if rel := AnalyzeTacticalRelation(conditional, done); rel.Bonus != 0 {
		t.Fatalf("conditional cached pair got bonus: %+v", rel)
	}
	kewen := recordedByStart(t, segs, "kewen", 250482)
	stable := recordedByStart(t, segs, "naigai", 259890)
	if rel := AnalyzeTacticalRelation(kewen, stable); rel.Bonus != 0 {
		t.Fatalf("求稳 cached pair got bonus: %+v", rel)
	}
	short := recordedByStart(t, segs, "kewen", 602898)
	missingTail := recordedByStart(t, segs, "shijian", 605714)
	if rel := AnalyzeTacticalRelation(short, missingTail); rel.Bonus != 0 {
		t.Fatalf("missing-tail cached pair got bonus: %+v", rel)
	}
}

func TestRecordedCacheReversalNegatives(t *testing.T) {
	segs := loadRecordedSegments(t)
	strong := Evidence{OfficialBase: 0.9, OfficialValid: true, ConsensusCount: 4, ChatRooms: 4, ChatMessages: 30}

	conditional := recordedByStart(t, segs, "shuye", 239794)
	done := recordedByStart(t, segs, "kewen", 250482)
	if conditional.EndMs >= done.StartMs {
		t.Fatalf("unexpected cache times: %d %d", conditional.EndMs, done.StartMs)
	}
	if _, ok := MatchReversal(conditional, done, strong); ok {
		t.Fatal("conditional 只要...必死 + 完了 must not pair")
	}
	if !hasUncertainFrame(conditional.Text) {
		t.Fatal("conditional cached sentence should be lexically rejected")
	}

	stable := recordedByStart(t, segs, "naigai", 259890)
	if !hasUncertainFrame(stable.Text) {
		t.Fatal("求稳了 must not be treated as a stable-win assertion")
	}
	setup := ts("other", stable.StartMs-7000, stable.StartMs-4000, "微博这把稳赢了")
	if _, ok := MatchReversal(setup, stable, strong); ok {
		t.Fatal("求稳了 must not hit 稳了 / stable win reversal")
	}

	missingTail := recordedByStart(t, segs, "shijian", 605714)
	if missingTail.CleanEnd {
		t.Fatal("fixture 605714 should have no CleanEnd")
	}
	winSetup := ts("other", missingTail.StartMs-7000, missingTail.StartMs-4000, "微博这把稳赢了")
	if _, ok := MatchReversal(winSetup, missingTail, strong); ok {
		t.Fatal("missing-tail cached segment must not pair")
	}
	// Same cached timing/flags with an otherwise explicit payoff proves the
	// missing CleanEnd is the controlling gate on this regression row.
	cloned := Segment{
		CasterID: missingTail.CasterID, StartMs: missingTail.StartMs, EndMs: missingTail.EndMs,
		Text: "微博这把输了", CleanStart: true, CleanEnd: false,
	}
	if _, ok := MatchReversal(winSetup, cloned, strong); ok {
		t.Fatal("CleanEnd=false must reject even with matching reversal text")
	}
	cloned.CleanEnd = true
	if _, ok := MatchReversal(winSetup, cloned, strong); !ok {
		t.Fatal("control case with CleanEnd=true should match")
	}
}
