package director

import "testing"

func checkGreedyFixedPlan(t *testing.T, plan Plan, segments []Segment, matchZero map[string]int64, wantCasters []string) {
	t.Helper()
	if len(plan.Cuts) != len(wantCasters) {
		t.Fatalf("cuts=%d, want %d: %+v", len(plan.Cuts), len(wantCasters), plan.Cuts)
	}
	idx := newGreedySeamIndex(segments, plan.WindowStartMs, plan.WindowEndMs)
	for i, c := range plan.Cuts {
		if c.CasterID != wantCasters[i] {
			t.Fatalf("cut %d caster=%q, want %q", i, c.CasterID, wantCasters[i])
		}
		if c.TimelineIn != plan.WindowStartMs && c.TimelineIn != plan.Cuts[i-1].TimelineOut {
			t.Fatalf("cut %d not contiguous: %+v", i, plan.Cuts)
		}
		if c.TimelineOut-c.TimelineIn < greedyMinShotMs {
			t.Fatalf("cut %d too short (%dms): %+v", i, c.TimelineOut-c.TimelineIn, c)
		}
		if c.SourceIn != matchZero[c.CasterID]+c.TimelineIn || c.SourceOut != matchZero[c.CasterID]+c.TimelineOut {
			t.Fatalf("cut %d native source coords not updated: %+v matchZero=%d", i, c, matchZero[c.CasterID])
		}
		if i > 0 && !idx.seamSafeAt(c.TimelineIn, plan.Cuts[i-1].CasterID, c.CasterID) {
			t.Fatalf("seam %d (%s -> %s at %dms) still unsafe: %+v", i, plan.Cuts[i-1].CasterID, c.CasterID, c.TimelineIn, plan.Cuts)
		}
	}
	if plan.Cuts[0].TimelineIn != plan.WindowStartMs || plan.Cuts[len(plan.Cuts)-1].TimelineOut != plan.WindowEndMs {
		t.Fatalf("plan does not cover window: %+v", plan.Cuts)
	}
}

func TestGreedySeamCorrectionFixesQuantizedFadeCutAndShortShot(t *testing.T) {
	segments := []Segment{
		{CasterID: "a", StartMs: 0, EndMs: 2000, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 3500, EndMs: 5500, CleanStart: true, CleanEnd: true},
		{CasterID: "a", StartMs: 12000, EndMs: 18000, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 19000, EndMs: 21000, CleanStart: true, CleanEnd: true},
	}
	raw := Plan{
		WindowStartMs: 0,
		WindowEndMs:   30000,
		Cuts: []Cut{
			{CasterID: "a", TimelineIn: 0, TimelineOut: 3500, SourceIn: 1000, SourceOut: 4500, Score: 1.0, Reason: "relay"},
			{CasterID: "b", TimelineIn: 3500, TimelineOut: 10000, SourceIn: 5500, SourceOut: 12000, Score: 1.2, Reason: "relay"},
			{CasterID: "a", TimelineIn: 10000, TimelineOut: 16500, SourceIn: 11000, SourceOut: 17500, Score: 1.3, Reason: "relay"},
			{CasterID: "b", TimelineIn: 16500, TimelineOut: 22000, SourceIn: 18500, SourceOut: 24000, Score: 1.4, Reason: "relay"},
			{CasterID: "a", TimelineIn: 22000, TimelineOut: 22080, SourceIn: 23000, SourceOut: 23080, Score: 1.5, Reason: "relay"},
			{CasterID: "b", TimelineIn: 22080, TimelineOut: 30000, SourceIn: 24080, SourceOut: 32000, Score: 1.6, Reason: "relay"},
		},
	}
	// Seam 3500ms is 55ms inside b's fade guard; seam 16500ms cuts out of a's
	// utterance; the 80ms a shot is below the renderer's minimum shot length.
	fixed := correctGreedySeams(raw.Cuts, segments, raw.WindowStartMs, raw.WindowEndMs, map[string]int64{"a": 1000, "b": 2000})
	plan := Plan{WindowStartMs: raw.WindowStartMs, WindowEndMs: raw.WindowEndMs, Cuts: fixed}
	checkGreedyFixedPlan(t, plan, segments, map[string]int64{"a": 1000, "b": 2000}, []string{"a", "b", "a", "b"})
	if plan.Cuts[1].TimelineIn != 3445 {
		t.Fatalf("first seam should back off 55ms to 3445, got %d", plan.Cuts[1].TimelineIn)
	}
	if plan.Cuts[3].TimelineIn != 18055 {
		t.Fatalf("cut-out seam should move to a's guarded pause at 18055, got %d", plan.Cuts[3].TimelineIn)
	}
}

func TestGreedySeamCorrectionMergesOfficialBridgeAndRechecksNeighbor(t *testing.T) {
	segments := []Segment{
		{CasterID: "a", StartMs: 0, EndMs: 4000, CleanStart: true, CleanEnd: true},
		// Continuous official speech leaves no safe seam inside the bridge.
		{CasterID: "official", StartMs: 10000, EndMs: 40000, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 29500, EndMs: 33000, CleanStart: true, CleanEnd: true},
	}
	raw := Plan{
		WindowStartMs: 0,
		WindowEndMs:   50000,
		Cuts: []Cut{
			{CasterID: "a", TimelineIn: 0, TimelineOut: 15000, SourceIn: 500, SourceOut: 15500, Score: 1.0, Reason: "relay"},
			{CasterID: "official", TimelineIn: 15000, TimelineOut: 30000, SourceIn: 15500, SourceOut: 30500, Score: 0.5, Reason: "official-fallback"},
			{CasterID: "b", TimelineIn: 30000, TimelineOut: 50000, SourceIn: 30200, SourceOut: 50200, Score: 1.1, Reason: "relay"},
		},
	}
	mz := map[string]int64{"a": 500, "b": 200, "official": 100}
	fixed := correctGreedySeams(raw.Cuts, segments, raw.WindowStartMs, raw.WindowEndMs, mz)
	plan := Plan{WindowStartMs: raw.WindowStartMs, WindowEndMs: raw.WindowEndMs, Cuts: fixed}
	checkGreedyFixedPlan(t, plan, segments, mz, []string{"a", "b"})
	// The unsafe official bridge is merged into the current route; the new
	// adjacent a->b seam is then repaired away from b's incoming utterance.
	if plan.Cuts[1].TimelineIn != 29445 {
		t.Fatalf("neighbor seam should move to b's guarded pause at 29445, got %d", plan.Cuts[1].TimelineIn)
	}
}

func TestLookaheadSchedulerGreedySeamsRemainCleanAndMultiCaster(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "b", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "official", QualityFactor: 1.0, IsOfficial: true},
	}
	segments := []Segment{
		{CasterID: "a", StartMs: 0, EndMs: 4000, Text: "甲路开始分析这一波兵线推进", EnergyScore: 1.1, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 3800, EndMs: 9000, Text: "乙路紧跟补充对面打野的位置", EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "official", StartMs: 10000, EndMs: 40000, Text: "官方持续解说这段团战过程", EnergyScore: 1.0, CleanStart: true, CleanEnd: true},
		{CasterID: "a", StartMs: 12000, EndMs: 18000, Text: "甲路继续讲团战后的资源推进", EnergyScore: 1.3, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 20000, EndMs: 26000, Text: "乙路分析转线和视野的布置", EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
		{CasterID: "a", StartMs: 28000, EndMs: 34000, Text: "甲路总结这波交换的得失", EnergyScore: 1.1, CleanStart: true, CleanEnd: true},
		{CasterID: "b", StartMs: 36000, EndMs: 43000, Text: "乙路接上后续高地推进的判断", EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}
	mz := map[string]int64{"a": 1000, "b": 2000, "official": 500}
	sched := NewLookaheadScheduler(DefaultOptions(), mz)
	plan, err := sched.Schedule(profiles, segments, 0, 45000)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Cuts) < 2 {
		t.Fatalf("expected multi-caster greedy plan, got %+v", plan.Cuts)
	}
	idx := newGreedySeamIndex(segments, plan.WindowStartMs, plan.WindowEndMs)
	seen := map[string]bool{}
	for i, c := range plan.Cuts {
		seen[c.CasterID] = true
		if c.SourceIn != mz[c.CasterID]+c.TimelineIn || c.SourceOut != mz[c.CasterID]+c.TimelineOut {
			t.Fatalf("cut %d source coords mismatch: %+v", i, c)
		}
		if c.TimelineOut-c.TimelineIn < greedyMinShotMs {
			t.Fatalf("cut %d too short: %+v", i, c)
		}
		if i > 0 && !idx.seamSafeAt(c.TimelineIn, plan.Cuts[i-1].CasterID, c.CasterID) {
			t.Fatalf("prompt seam %d unsafe: %+v", i, plan.Cuts)
		}
	}
	if len(seen) < 2 {
		t.Fatalf("greedy seam repair collapsed plan to a single caster: %+v", plan.Cuts)
	}
}
