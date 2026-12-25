package director

import (
	"testing"
)

func chosenAt(t *testing.T, plan Plan, fromMs int64) string {
	t.Helper()
	for _, cut := range plan.Cuts {
		if cut.TimelineIn >= fromMs && cut.TimelineOut > fromMs {
			return cut.CasterID
		}
	}
	for _, cut := range plan.Cuts {
		if cut.TimelineIn <= fromMs && cut.TimelineOut > fromMs {
			return cut.CasterID
		}
	}
	t.Fatalf("no cut covering %d in %+v", fromMs, plan.Cuts)
	return ""
}

func TestMPCOfflineTacticalContrastChangesWinnerWithAblation(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "b", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "c", PreferenceWeight: 1, QualityFactor: 1.02},
	}
	segs := []Segment{
		ts("a", 300, 3300, "京东这波开团打得太赚了"),
		ts("b", 3800, 6800, "这波开团亏惨了太蠢了"),
		ts("c", 3800, 6800, "现在双方都在拉扯节奏"),
	}
	run := func(disable bool) Plan {
		opts := DefaultMPCOptions()
		opts.CommitHorizonMs = 12_000
		opts.DisableTacticalBonus = disable
		sched := NewMPCScheduler(opts, map[string]int64{"a": 0, "b": 0, "c": 0}, GameEnergyCurve{})
		plan, err := sched.Schedule(profiles, segs, 0, 12_000)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("disable=%v cuts=%+v stats=%+v", disable, plan.Cuts, sched.LastStats)
		if !disable && sched.LastStats.ContrastRelays != 1 {
			t.Errorf("retained contrast stats expected 1, got %+v", sched.LastStats)
		}
		return plan
	}
	withBonus := run(false)
	without := run(true)
	if got := chosenAt(t, withBonus, 4000); got != "b" {
		t.Fatalf("contrast bonus should pick b, got %s cuts=%+v", got, withBonus.Cuts)
	}
	if got := chosenAt(t, without, 4000); got != "c" {
		t.Fatalf("ablation should restore original c, got %s cuts=%+v", got, without.Cuts)
	}
}

func TestMPCOfflineTacticalComplementaryChangesWinnerWithAblation(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "b", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "c", PreferenceWeight: 1, QualityFactor: 1.015},
	}
	segs := []Segment{
		ts("a", 300, 3300, "下路团灭对方"),
		ts("b", 3800, 6800, "下路趁机带兵线推高地"),
		ts("c", 3800, 6800, "现在双方都在拉扯节奏"),
	}
	run := func(disable bool) Plan {
		opts := DefaultMPCOptions()
		opts.CommitHorizonMs = 12_000
		opts.DisableTacticalBonus = disable
		sched := NewMPCScheduler(opts, map[string]int64{"a": 0, "b": 0, "c": 0}, GameEnergyCurve{})
		plan, err := sched.Schedule(profiles, segs, 0, 12_000)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("disable=%v cuts=%+v stats=%+v", disable, plan.Cuts, sched.LastStats)
		if !disable && sched.LastStats.ComplementaryRelays != 1 {
			t.Errorf("retained complementary stats expected 1, got %+v", sched.LastStats)
		}
		return plan
	}
	withBonus := run(false)
	without := run(true)
	if got := chosenAt(t, withBonus, 4000); got != "b" {
		t.Fatalf("complementary bonus should pick b, got %s cuts=%+v", got, withBonus.Cuts)
	}
	if got := chosenAt(t, without, 4000); got != "c" {
		t.Fatalf("ablation should restore original c, got %s cuts=%+v", got, without.Cuts)
	}
}

func TestMPCOfflineReversalRootEdgeChangesWinnerWithAblation(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "b", PreferenceWeight: 1, QualityFactor: 0.85},
		{CasterID: "c", PreferenceWeight: 1, QualityFactor: 1.0},
	}
	segs := []Segment{
		ts("a", 500, 3000, "这条风暴龙王我们必拿"),
		ts("b", 6000, 8500, "风暴龙王居然被对面抢走了"),
		ts("c", 6000, 8500, "现在双方都在拉扯节奏"),
	}
	evidence := func(anchor Segment) Evidence {
		return Evidence{OfficialBase: 0.8, OfficialValid: true}
	}
	if rev, ok := MatchReversal(segs[0], segs[1], evidence(segs[1])); !ok {
		t.Fatalf("fixture reversal should match: %+v", rev)
	}
	run := func(tacticalOff, reversalOff bool) (Plan, MPCStats) {
		opts := DefaultMPCOptions()
		opts.CommitHorizonMs = 3_000
		opts.DisableTacticalBonus = tacticalOff
		opts.DisableReversalBonus = reversalOff
		sched := NewMPCScheduler(opts, map[string]int64{"a": 0, "b": 0, "c": 0}, GameEnergyCurve{})
		sched.EvidenceProvider = evidence
		plan, err := sched.Schedule(profiles, segs, 0, 12_000)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("tacticalOff=%v reversalOff=%v cuts=%+v stats=%+v", tacticalOff, reversalOff, plan.Cuts, sched.LastStats)
		return plan, sched.LastStats
	}
	withBonus, stats := run(false, false)
	noReversal, _ := run(false, true)
	if got := chosenAt(t, withBonus, 6500); got != "b" {
		t.Fatalf("reversal bonus should pick b, got %s cuts=%+v", got, withBonus.Cuts)
	}
	if got := chosenAt(t, noReversal, 6500); got != "c" {
		t.Fatalf("reversal ablation should restore c, got %s cuts=%+v", got, noReversal.Cuts)
	}
	if stats.BoomerangPayoffs != 1 {
		t.Fatalf("retained reversal stats expected 1, got %+v", stats)
	}
	// Disabling only tactical bonuses must keep reversal scoring active.
	onlyReversal, _ := run(true, false)
	if got := chosenAt(t, onlyReversal, 6500); got != "b" {
		t.Fatalf("reversal should still work when tactical relation bonus is off, got %s", got)
	}
}

func TestMPCOfflineCumulativeSemanticBonusCap(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "b", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "c", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "d", PreferenceWeight: 1, QualityFactor: 1.05},
	}
	segs := []Segment{
		ts("a", 500, 3000, "京东这波开团打得太赚了"),
		ts("b", 3500, 6000, "这波开团亏惨了太蠢了"),
		// c continues with a second contrast (+.28 raw) but cumulative cap leaves only .07.
		ts("c", 6500, 9000, "这波开团打得漂亮极了"),
		// d has no relation bonus but a slightly higher base quality (+~.12 score).
		ts("d", 6500, 9000, "现在双方都在拉扯节奏"),
	}
	opts := DefaultMPCOptions()
	opts.CommitHorizonMs = 12_000
	sched := NewMPCScheduler(opts, map[string]int64{"a": 0, "b": 0, "c": 0, "d": 0}, GameEnergyCurve{})
	plan, err := sched.Schedule(profiles, segs, 0, 12_000)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("cap plan cuts=%+v stats=%+v", plan.Cuts, sched.LastStats)
	if got := chosenAt(t, plan, 7000); got != "d" {
		t.Fatalf("cumulative cap should let higher-base d beat capped second contrast, got %s cuts=%+v", got, plan.Cuts)
	}
}

func TestMPCOfflineReversalUsesCommittedPrefixHistory(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "b", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "c", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "d", PreferenceWeight: 1, QualityFactor: 1.05},
	}
	segs := []Segment{
		ts("a", 500, 3000, "这条风暴龙王我们必拿"),
		// A normal sentence is committed between the setup and the response.
		ts("b", 3500, 6000, "现在双方都在拉扯节奏"),
		ts("c", 6500, 9000, "风暴龙王被对面抢走了"),
		ts("d", 6500, 9000, "场上局势暂时比较平稳"),
	}
	run := func(reversalOff bool) Plan {
		opts := DefaultMPCOptions()
		opts.CommitHorizonMs = 3_000
		opts.DisableReversalBonus = reversalOff
		sched := NewMPCScheduler(opts, map[string]int64{"a": 0, "b": 0, "c": 0, "d": 0}, GameEnergyCurve{})
		sched.EvidenceProvider = func(anchor Segment) Evidence {
			return Evidence{OfficialBase: 0.8, OfficialValid: true}
		}
		plan, err := sched.Schedule(profiles, segs, 0, 12_000)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("reversalOff=%v cuts=%+v stats=%+v", reversalOff, plan.Cuts, sched.LastStats)
		return plan
	}
	withHistory := run(false)
	without := run(true)
	if got := chosenAt(t, withHistory, 7000); got != "c" {
		t.Fatalf("reversal from committed prefix history should pick c, got %s cuts=%+v", got, withHistory.Cuts)
	}
	if got := chosenAt(t, without, 7000); got != "d" {
		t.Fatalf("ablation should restore higher-base d, got %s cuts=%+v", got, without.Cuts)
	}
}

func TestMPCOfflinePinnedAndLivePriorDoNotAddSemanticBonuses(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "b", PreferenceWeight: 1, QualityFactor: 1},
		{CasterID: "c", PreferenceWeight: 1, QualityFactor: 1.02},
	}
	segs := []Segment{
		ts("a", 300, 3300, "京东这波开团打得太赚了"),
		ts("b", 3800, 6800, "这波开团亏惨了太蠢了"),
		ts("c", 3800, 6800, "现在双方都在拉扯节奏"),
	}

	pinned := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1, QualityFactor: 1, Pinned: true},
		{CasterID: "b", PreferenceWeight: 1, QualityFactor: 1},
	}
	opts := DefaultMPCOptions()
	opts.CommitHorizonMs = 12_000
	sched := NewMPCScheduler(opts, map[string]int64{"a": 0, "b": 0}, GameEnergyCurve{})
	plan, err := sched.Schedule(pinned, segs, 0, 12_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Cuts) != 1 || plan.Cuts[0].CasterID != "a" || plan.Cuts[0].Reason != "pinned" {
		t.Fatalf("pinned bypass wrong: %+v", plan.Cuts)
	}
	if sched.LastStats.ContrastRelays != 0 || sched.LastStats.ComplementaryRelays != 0 || sched.LastStats.BoomerangPayoffs != 0 {
		t.Fatalf("pinned plan should not count relations: %+v", sched.LastStats)
	}

	// ScheduleLive keeps the raw EDL prior: same semantic segments must not add M2/M3 bonus.
	liveSched := NewMPCScheduler(opts, map[string]int64{"a": 0, "b": 0, "c": 0}, GameEnergyCurve{})
	liveSched.EvidenceProvider = func(anchor Segment) Evidence {
		return Evidence{OfficialBase: 0.8, OfficialValid: true}
	}
	livePlan, err := liveSched.ScheduleLive(profiles, segs, 0, 12_000, LiveHistory{})
	if err != nil {
		t.Fatal(err)
	}
	if got := chosenAt(t, livePlan, 4000); got != "c" {
		t.Fatalf("ScheduleLive must not apply semantic bonuses to EDL prior, got %s cuts=%+v", got, livePlan.Cuts)
	}
	if liveSched.LastStats.ContrastRelays != 0 || liveSched.LastStats.BoomerangPayoffs != 0 {
		t.Fatalf("ScheduleLive stats should stay zero: %+v", liveSched.LastStats)
	}
}
