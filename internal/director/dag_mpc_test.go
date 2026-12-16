package director

import (
	"testing"
)

func TestMPCScheduler_ContinuityFairnessAndDynamicHorizons(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "official", PreferenceWeight: 0.5, QualityFactor: 1.0, IsOfficial: true},
		{CasterID: "a", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "b", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "c", PreferenceWeight: 1.15, QualityFactor: 1.0},
	}

	var segs []Segment
	for sec := int64(0); sec < 90; sec += 6 {
		st := sec * 1000
		ed := (sec + 5) * 1000
		segs = append(segs,
			Segment{CasterID: "a", StartMs: st, EndMs: ed, Text: "这一波中路兵线处理得非常细节准备压塔", EnergyScore: 1.1, CleanStart: true, CleanEnd: true, IsAdOrFiller: sec == 12},
			Segment{CasterID: "b", StartMs: st + 300, EndMs: ed + 200, Text: "打野已经在红区蹲伏了看辅助能不能开团", EnergyScore: 1.15, CleanStart: true, CleanEnd: true},
			Segment{CasterID: "c", StartMs: st + 500, EndMs: ed + 400, Text: "漂亮闪现大招直接秒了对面射手这一波要团灭", EnergyScore: 1.45, CleanStart: true, CleanEnd: true},
		)
	}

	// Verify 12s (anti-spoiler), 30s (balanced), and 60s (full lookahead) slider modes.
	for _, lookaheadSec := range []int64{12, 30, 60} {
		opts := DefaultMPCOptions()
		opts.LookaheadMs = lookaheadSec * 1000
		sched := NewMPCScheduler(opts, map[string]int64{"official": 10000, "a": 10000, "b": 15000, "c": 12000}, GameEnergyCurve{})

		plan, err := sched.Schedule(profiles, segs, 0, 90_000)
		if err != nil {
			t.Fatalf("horizon=%ds Schedule failed: %v", lookaheadSec, err)
		}
		if len(plan.Cuts) < 4 {
			t.Fatalf("horizon=%ds expected >=4 cuts, got %d", lookaheadSec, len(plan.Cuts))
		}
		if plan.Cuts[0].TimelineIn != 0 || plan.Cuts[len(plan.Cuts)-1].TimelineOut != 90_000 {
			t.Fatalf("horizon=%ds bad bounds [%d..%d]", lookaheadSec, plan.Cuts[0].TimelineIn, plan.Cuts[len(plan.Cuts)-1].TimelineOut)
		}
		for i := 1; i < len(plan.Cuts); i++ {
			if plan.Cuts[i].TimelineIn != plan.Cuts[i-1].TimelineOut {
				t.Fatalf("horizon=%ds discontinuity at cut %d", lookaheadSec, i)
			}
			if plan.Cuts[i].CasterID == plan.Cuts[i-1].CasterID {
				t.Fatalf("horizon=%ds uncoalesced cut %d", lookaheadSec, i)
			}
		}
		if sched.LastStats.AvgSolveMs > 10.0 {
			t.Fatalf("horizon=%ds DP too slow: avg=%.2fms", lookaheadSec, sched.LastStats.AvgSolveMs)
		}
		t.Logf("horizon=%2ds -> %d cuts, avgSolve=%.3fms, jCuts=%d, summary=%+v",
			lookaheadSec, len(plan.Cuts), sched.LastStats.AvgSolveMs, sched.LastStats.JCutCount, SummarizePlan(plan))
	}
}

func TestMPCScheduler_RedundancySuppressionAndZeroMidSentence(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "b", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "c", PreferenceWeight: 1.0, QualityFactor: 1.0},
	}

	segs := []Segment{
		// Caster A opens cleanly [0..6s] talking about a Flash+Ult engage on the marksman.
		{CasterID: "a", StartMs: 300, EndMs: 6000, Text: "白起闪现大招直接秒了对面射手这一波团灭了", EnergyScore: 1.4, CleanStart: true, CleanEnd: true},
		// Caster B [6.3..12.3s] repeats the same observation (slightly higher raw energy, should be penalized).
		{CasterID: "b", StartMs: 6300, EndMs: 12300, Text: "白起闪现大招直接秒了对面射手这波团灭了", EnergyScore: 1.45, CleanStart: true, CleanEnd: true},
		// Caster C [6.4..12.5s] gives a fresh tactical angle (wave & dragon follow-up) — should beat B.
		{CasterID: "c", StartMs: 6400, EndMs: 12500, Text: "现在中路兵线已经进高地了直接转风暴龙王稳赢", EnergyScore: 1.35, CleanStart: true, CleanEnd: true},
		// Forced VAD split (!CleanEnd) on A [13..22s]: must stay atomic and not be chopped at 17s.
		{CasterID: "a", StartMs: 13000, EndMs: 17000, Text: "而且对面打野还没复活这波完全可以一波", EnergyScore: 1.2, CleanStart: true, CleanEnd: false},
		{CasterID: "a", StartMs: 17080, EndMs: 22000, Text: "直接点水晶结束了恭喜北京队", EnergyScore: 1.3, CleanStart: false, CleanEnd: true},
	}

	sched := NewMPCScheduler(DefaultMPCOptions(), map[string]int64{"a": 1000, "b": 1000, "c": 1000}, GameEnergyCurve{})
	plan, err := sched.Schedule(profiles, segs, 0, 22_500)
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	t.Logf("plan cuts: %+v (stats=%+v)", plan.Cuts, sched.LastStats)

	// Verify C was chosen over parrot B during [6..12.5s].
	choseC := false
	choseB := false
	for _, c := range plan.Cuts {
		if c.TimelineIn >= 5500 && c.TimelineIn <= 7500 {
			if c.CasterID == "c" {
				choseC = true
			}
			if c.CasterID == "b" {
				choseB = true
			}
		}
		// Verify A's forced-split utterance [13..22s] was not cut at 17s.
		if c.CasterID == "a" && c.TimelineIn >= 12000 && c.TimelineOut < 21900 {
			t.Fatalf("forced-split utterance on caster a was interrupted at %dms", c.TimelineOut)
		}
	}
	if !choseC || choseB {
		t.Fatalf("expected novel caster c over redundant parrot b (choseC=%v choseB=%v)", choseC, choseB)
	}
}

func TestMPCScheduler_GameEnergyModulationAndJCut(t *testing.T) {
	// Build an official game energy curve with a massive climax at [10s..18s].
	officialRMS := make([]float64, 1500) // 30s @ 20ms
	for i := range officialRMS {
		if i >= 500 && i < 900 {
			officialRMS[i] = 0.38 // Teamfight roar
		} else {
			officialRMS[i] = 0.05 // Calm laning
		}
	}
	offSegs := []Segment{
		{CasterID: "official", StartMs: 10500, EndMs: 16500, Text: "抢龙了！风暴龙王被惩击拿下，直接团灭五杀！"},
	}
	curve := BuildGameEnergyCurve("official", offSegs, 0, 20, officialRMS, 0, 30_000)
	lullE := curve.ValueAt(2000, 7000)
	climaxE := curve.ValueAt(11000, 16000)
	t.Logf("E_game: lull=%.3f climax=%.3f", lullE, climaxE)
	if climaxE < 0.70 || lullE > 0.35 {
		t.Fatalf("expected clear separation between lull (%.2f) and climax (%.2f)", lullE, climaxE)
	}

	profiles := []CasterProfile{
		{CasterID: "official", IsOfficial: true},
		{CasterID: "calm", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "hype", PreferenceWeight: 1.0, QualityFactor: 1.0},
	}
	segs := []Segment{
		// Lull [1..8s]: calm analyst gives detailed commentary, hype yells briefly -> calm should win.
		{CasterID: "calm", StartMs: 1000, EndMs: 8000, Text: "目前双方经济持平，红方把视野布在暴君坑上方准备控线", EnergyScore: 1.05, CleanStart: true, CleanEnd: true},
		{CasterID: "hype", StartMs: 1000, EndMs: 8000, Text: "哇塞真的假的", EnergyScore: 1.65, CleanStart: true, CleanEnd: true},
		// Climax [10..17s]: clean quiet gap [8.2..9.8s] -> hype explodes right with teamfight & gets J-Cut.
		{CasterID: "calm", StartMs: 10000, EndMs: 17000, Text: "这波打得还可以继续看后面的站位", EnergyScore: 1.0, CleanStart: true, CleanEnd: true},
		{CasterID: "hype", StartMs: 10000, EndMs: 17000, Text: "卧槽抢龙了！风暴龙王直接反打团灭太秀了！", EnergyScore: 1.85, CleanStart: true, CleanEnd: true},
	}
	sched := NewMPCScheduler(DefaultMPCOptions(), map[string]int64{"official": 5000, "calm": 5000, "hype": 5000}, curve)
	plan, err := sched.Schedule(profiles, segs, 0, 18_000)
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	t.Logf("climax plan: %+v (jCuts=%d)", plan.Cuts, sched.LastStats.JCutCount)
	if sched.LastStats.JCutCount < 1 {
		t.Fatalf("expected at least 1 safe J-Cut on clean quiet seam, got 0")
	}
}

func TestMPCScheduler_RegressionReviewCounterexamples(t *testing.T) {
	// 1. Opposite-polarity statements about the same skill must not be penalized as repetition.
	if sim := RedundancyScore("打野有闪现可以开团", "打野没闪现不能开团"); sim != 0 {
		t.Fatalf("opposite-polarity tactical calls should return 0 redundancy, got %.3f", sim)
	}

	// 2. Out-of-window segments must not leak into bin 0 or tail bin of GameEnergyCurve.
	outSegs := []Segment{
		{CasterID: "official", StartMs: -1900, EndMs: -200, Text: "五杀团灭风暴龙王抢龙"},
		{CasterID: "official", StartMs: 10500, EndMs: 12000, Text: "五杀团灭风暴龙王抢龙"},
	}
	curve := BuildGameEnergyCurve("official", outSegs, 0, 20, nil, 0, 10_000)
	if curve.ValueAt(0, 1000) > 0 || curve.ValueAt(9000, 10_000) > 0 {
		t.Fatalf("out-of-window segments polluted edge bins: start=%.3f end=%.3f",
			curve.ValueAt(0, 1000), curve.ValueAt(9000, 10_000))
	}

	// 3. Zero mid-sentence cut-in when next caster begins inside previous cut's 220ms TailGraceMs margin.
	profiles := []CasterProfile{
		{CasterID: "official", IsOfficial: true},
		{CasterID: "a", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "b", PreferenceWeight: 1.0, QualityFactor: 1.0},
	}
	segs := []Segment{
		// Caster A ends at 6000ms (TailGraceMs would push cutOut to 6220ms).
		{CasterID: "a", StartMs: 500, EndMs: 6000, Text: "第一段完整解说结束在六秒整", EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		// Caster B begins cleanly at 6100ms (inside A's 220ms TailGraceMs). Must never eat 120ms of B's start.
		{CasterID: "b", StartMs: 6100, EndMs: 12000, Text: "第二段完整解说在六点一秒开头不能被吃字", EnergyScore: 1.3, CleanStart: true, CleanEnd: true},
		// Official commentary talks RIGHT across the 12000..18000 seam (active at 15800..16200):
		// switching official -> a at 16000 must not attach a J-Cut.
		{CasterID: "official", StartMs: 12000, EndMs: 16500, Text: "官方解说正在连续播报团战不能叠声", EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "a", StartMs: 16600, EndMs: 22000, Text: "等官方说完之后再接第三段", EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}
	sched := NewMPCScheduler(DefaultMPCOptions(), map[string]int64{"official": 1000, "a": 1000, "b": 1000}, GameEnergyCurve{})
	plan, err := sched.Schedule(profiles, segs, 0, 22_500)
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	for _, c := range plan.Cuts {
		if c.CasterID == "b" && c.TimelineIn > 6100 {
			t.Fatalf("cut into caster b ate opening speech: TimelineIn=%d > speechStart=6100 (cuts=%+v)", c.TimelineIn, plan.Cuts)
		}
	}

	// 4. Official stream active right before seam must block J-Cut.
	offActiveCuts := []Cut{
		{CasterID: "official", TimelineIn: 0, TimelineOut: 5000, SourceIn: 1000, SourceOut: 6000},
		{CasterID: "a", TimelineIn: 5000, TimelineOut: 10000, SourceIn: 6000, SourceOut: 11000},
	}
	allSegs := map[string][]Segment{
		"official": {{CasterID: "official", StartMs: 3000, EndMs: 5200, Text: "官方还在说话"}},
		"a":        {{CasterID: "a", StartMs: 5100, EndMs: 9500, Text: "主播准备接话"}},
	}
	if nJ := assignSafeJLCuts(offActiveCuts, allSegs, "official", 200); nJ != 0 {
		t.Fatalf("J-Cut was wrongly applied over active official speech: jCuts=%d", nJ)
	}

	// 5. J-Cut must also block over audible ad/filler or official-only segments (not filtered by IsUsable).
	taggedSegs := map[string][]Segment{
		"official": {{CasterID: "official", StartMs: 4600, EndMs: 5200, Text: "感谢老板点点关注", IsAdOrFiller: true}},
		"a":        {{CasterID: "a", StartMs: 4700, EndMs: 5100, Text: "官方底声透传", IsOfficialOnly: true}},
	}
	if nJ := assignSafeJLCuts(offActiveCuts, taggedSegs, "official", 200); nJ != 0 {
		t.Fatalf("J-Cut was wrongly applied over audible ad/official-only speech: jCuts=%d", nJ)
	}

	// 6. Short lead-bridge (< 2200ms) must not extend prevCaster into prevCaster's next utterance and chop it.
	// Force the bridge via candidate quality, independently of airtime feedback.
	sbProfiles := []CasterProfile{
		{CasterID: "official", IsOfficial: true},
		{CasterID: "a", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "b", PreferenceWeight: 2.0, QualityFactor: 3.0},
	}
	shortBridgeSegs := []Segment{
		{CasterID: "a", StartMs: 500, EndMs: 5500, Text: "第一段正常解说完结", EnergyScore: 1.3, CleanStart: true, CleanEnd: true},
		// A starts a brand new long sentence at 6000ms (only 280ms after A's cutOut=5720ms).
		{CasterID: "a", StartMs: 6000, EndMs: 28000, Text: "奶盖开始讲一段超长团战复盘不能只放半秒被切走", EnergyScore: 1.0, CleanStart: true, CleanEnd: true},
		// B starts cleanly at 6800ms (cutIn=6640ms -> 920ms gap < 2200ms after A's first cutOut).
		{CasterID: "b", StartMs: 6800, EndMs: 14000, Text: "高能团战反打五杀抢龙直接拿下", EnergyScore: 1.9, CleanStart: true, CleanEnd: true},
	}
	schedSB := NewMPCScheduler(DefaultMPCOptions(), map[string]int64{"official": 1000, "a": 1000, "b": 1000}, GameEnergyCurve{})
	planSB, err := schedSB.Schedule(sbProfiles, shortBridgeSegs, 0, 30_000)
	if err != nil {
		t.Fatalf("shortBridge Schedule failed: %v", err)
	}
	sawB := false
	for _, c := range planSB.Cuts {
		if c.CasterID == "b" {
			sawB = true
		}
		if c.CasterID == "a" && c.TimelineOut > 6050 && c.TimelineOut < 27500 {
			t.Fatalf("short lead-bridge extended caster a into its next utterance and chopped it at %dms: %+v", c.TimelineOut, planSB.Cuts)
		}
	}
	if !sawB {
		t.Fatalf("expected switch to high-priority caster b, cuts=%+v", planSB.Cuts)
	}

	// 7. 12s rolling MPC must not commit a 50s unclosed utterance (CleanEnd=false) in one shot.
	opts12 := DefaultMPCOptions()
	opts12.LookaheadMs = 12_000
	opts12.CommitHorizonMs = 6_000
	longUnclosed := []Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 50_000, Text: "超长未闭合单段不能被12秒窗口一次提交完毕", EnergyScore: 1.3, CleanStart: true, CleanEnd: false},
	}
	sched12 := NewMPCScheduler(opts12, map[string]int64{"official": 1000, "a": 1000, "b": 1000}, GameEnergyCurve{})
	plan12, err := sched12.Schedule(profiles, longUnclosed, 0, 60_000)
	if err != nil {
		t.Fatalf("12s unclosed Schedule failed: %v", err)
	}
	if sched12.LastStats.SolveCalls < 6 {
		t.Fatalf("12s MPC solved only %d times across 60s (over-committed past horizon): cuts=%+v", sched12.LastStats.SolveCalls, plan12.Cuts)
	}
	for _, c := range plan12.Cuts {
		if c.CasterID == "a" && c.TimelineOut-c.TimelineIn > opts12.HardMaxTurnMs {
			t.Fatalf("12s MPC committed unclosed caster turn longer than HardMaxTurnMs: %+v", c)
		}
	}

	// 8. In-horizon unclosed utterance (1-9s, CleanEnd=false under 12s horizon / 6s commitLimit)
	// must not be admitted to DP and chopped mid-sentence at 6s.
	shortUnclosed := []Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 9000, Text: "窗口内未闭合短句不能播到六秒被硬切丢三秒", EnergyScore: 1.4, CleanStart: true, CleanEnd: false},
	}
	schedSU := NewMPCScheduler(opts12, map[string]int64{"official": 1000, "a": 1000, "b": 1000}, GameEnergyCurve{})
	planSU, err := schedSU.Schedule(profiles, shortUnclosed, 0, 12_000)
	if err != nil {
		t.Fatalf("in-horizon unclosed Schedule failed: %v", err)
	}
	for _, c := range planSU.Cuts {
		if c.CasterID == "a" && c.TimelineOut < 9000 {
			t.Fatalf("in-horizon unclosed utterance was played and chopped at %dms: %+v", c.TimelineOut, planSU.Cuts)
		}
	}

	// 9. Short J-Cut leadMs (40ms): audioSeam=4960ms, 30ms fade=[4945..4975ms].
	// Incoming speech at 4955..4968ms must be blocked for all segment types (usable, ad, official-only).
	shortJCuts := []Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 5000, SourceIn: 1000, SourceOut: 6000},
		{CasterID: "b", TimelineIn: 5000, TimelineOut: 10000, SourceIn: 6000, SourceOut: 11000},
	}
	for _, tc := range []struct {
		name string
		seg  Segment
	}{
		{"usable", Segment{CasterID: "b", StartMs: 4955, EndMs: 4968, Text: "入路人声"}},
		{"ad", Segment{CasterID: "b", StartMs: 4955, EndMs: 4968, Text: "点点关注", IsAdOrFiller: true}},
		{"official-only", Segment{CasterID: "b", StartMs: 4955, EndMs: 4968, Text: "官方透传", IsOfficialOnly: true}},
	} {
		m := map[string][]Segment{
			"a": {{CasterID: "a", StartMs: 500, EndMs: 4500, Text: "出路已结束"}},
			"b": {tc.seg},
		}
		if nJ := assignSafeJLCuts(shortJCuts, m, "official", 40); nJ != 0 {
			t.Fatalf("40ms J-Cut missed incoming %s speech at 4955..4968ms (nJ=%d)", tc.name, nJ)
		}
	}

	// 10. Official bridge must not cut into/out of an active official sentence when a silent co-streamer exists.
	bridgeSegs := []Segment{
		{CasterID: "official", StartMs: 0, EndMs: 25_000, Text: "官方连续解说二十五秒期间严禁切入九百毫秒片段", CleanStart: true, CleanEnd: true},
		{CasterID: "a", StartMs: 1000, EndMs: 6000, Text: "主播A说完第一句", EnergyScore: 1.3, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 11_000, EndMs: 18_000, Text: "主播B十一秒才开口中间完全静音", EnergyScore: 1.3, CleanStart: true, CleanEnd: true},
	}
	schedOB := NewMPCScheduler(DefaultMPCOptions(), map[string]int64{"official": 1000, "a": 1000, "b": 1000}, GameEnergyCurve{})
	planOB, err := schedOB.Schedule(profiles, bridgeSegs, 0, 19_000)
	if err != nil {
		t.Fatalf("official bridge Schedule failed: %v", err)
	}
	for _, c := range planOB.Cuts {
		if c.CasterID == "official" {
			t.Fatalf("scheduler cut into active 25s official sentence despite silent co-streamer available: %+v", planOB.Cuts)
		}
	}
}

func TestLiveCannotInferCleanBoundariesFromMissingMetadata(t *testing.T) {
	s := NewMPCScheduler(DefaultMPCOptions(), nil, GameEnergyCurve{})
	profiles := []CasterProfile{{CasterID: "ref", IsOfficial: true}, {CasterID: "a"}}
	segs := []Segment{{CasterID: "a", StartMs: 1200, EndMs: 5500, EnergyScore: 2}}
	h := LiveHistory{CurrentCaster: "ref", ConsecutiveMs: 8000}
	for _, closed := range []bool{false, true} {
		segs[0].CleanStart = closed
		segs[0].CleanEnd = closed
		plan, err := s.ScheduleLive(profiles, segs, 0, 6000, h)
		if err != nil {
			t.Fatal(err)
		}
		var chosen bool
		for _, cut := range plan.Cuts {
			if cut.CasterID == "a" && cut.Score > 0.6 {
				chosen = true
			}
		}
		if chosen != closed {
			t.Fatalf("closed=%v plan=%+v", closed, plan)
		}
	}
}
