package director

import "testing"

func TestLookaheadSchedulerContinuityAndFairness(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "b", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "c", PreferenceWeight: 1.2, QualityFactor: 1.0},
	}

	// Build 60s of overlapping commentary with one ad block on caster a.
	var segs []Segment
	for sec := int64(0); sec < 60; sec += 5 {
		start := sec * 1000
		end := (sec + 4) * 1000
		segs = append(segs,
			Segment{CasterID: "a", StartMs: start, EndMs: end, Text: "这一波中路兵线处理得非常细节，准备压塔了", EnergyScore: 1.1, IsAdOrFiller: sec == 10},
			Segment{CasterID: "b", StartMs: start + 200, EndMs: end + 200, Text: "打野已经在红区蹲伏了，看辅助能不能先手开团", EnergyScore: 1.15},
			Segment{CasterID: "c", StartMs: start + 400, EndMs: end + 400, Text: "漂亮！闪现大招直接秒了对面射手，这一波要团灭了", EnergyScore: 1.4},
		)
	}

	sched := NewLookaheadScheduler(DefaultOptions(), map[string]int64{"a": 10000, "b": 15000, "c": 12000})
	plan, err := sched.Schedule(profiles, segs, 0, 60_000)
	if err != nil {
		t.Fatalf("Schedule failed: %v", err)
	}
	if len(plan.Cuts) < 4 {
		t.Fatalf("expected multi-caster turn-taking (>=4 cuts), got %d", len(plan.Cuts))
	}

	// Verify strict timeline continuity and zero overlaps.
	if plan.Cuts[0].TimelineIn != 0 {
		t.Fatalf("first cut starts at %d, want 0", plan.Cuts[0].TimelineIn)
	}
	for i := 1; i < len(plan.Cuts); i++ {
		if plan.Cuts[i].TimelineIn != plan.Cuts[i-1].TimelineOut {
			t.Fatalf("discontinuity at cut %d: prevOut=%d nextIn=%d", i, plan.Cuts[i-1].TimelineOut, plan.Cuts[i].TimelineIn)
		}
		if plan.Cuts[i].CasterID == plan.Cuts[i-1].CasterID {
			t.Fatalf("uncoalesced duplicate caster at cut %d (%s)", i, plan.Cuts[i].CasterID)
		}
	}
	if plan.Cuts[len(plan.Cuts)-1].TimelineOut != 60_000 {
		t.Fatalf("last cut ends at %d, want 60000", plan.Cuts[len(plan.Cuts)-1].TimelineOut)
	}

	// Verify all 3 casters got meaningful airtime (fairness working).
	summary := SummarizePlan(plan)
	if len(summary) != 3 {
		t.Fatalf("expected all 3 casters represented, got %+v", summary)
	}
}

func TestLookaheadSchedulerPinned(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "a", PreferenceWeight: 1.0, Pinned: true},
		{CasterID: "b", PreferenceWeight: 2.0},
	}
	sched := NewLookaheadScheduler(DefaultOptions(), map[string]int64{"a": 5000, "b": 8000})
	plan, err := sched.Schedule(profiles, nil, 0, 30_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Cuts) != 1 || plan.Cuts[0].CasterID != "a" || plan.Cuts[0].SourceIn != 5000 || plan.Cuts[0].SourceOut != 35000 {
		t.Fatalf("unexpected pinned plan: %+v", plan.Cuts)
	}
}

func TestLookaheadSchedulerNoMidWordAndNoOfficialBleed(t *testing.T) {
	profiles := []CasterProfile{
		{CasterID: "shuye", PreferenceWeight: 1.2, QualityFactor: 1.0},
		{CasterID: "naigai", PreferenceWeight: 1.0, QualityFactor: 1.0},
		{CasterID: "shijian", PreferenceWeight: 1.0, QualityFactor: 1.0},
	}

	segs := []Segment{
		// shuye has official broadcast bleed at [0..8s]: must not be picked.
		{CasterID: "shuye", StartMs: 0, EndMs: 8000, Text: "官方解说捧杯欢迎来到王者荣耀", EnergyScore: 1.4, IsOfficialOnly: true, CleanStart: true, CleanEnd: true},
		// shijian starts mid-word at [-2s..6s] (CleanStart=false): must not be cut into mid-word.
		{CasterID: "shijian", StartMs: -2000, EndMs: 6000, Text: "不完整的开头半句话", EnergyScore: 1.3, CleanStart: false, CleanEnd: true},
		// naigai starts cleanly at 500ms with a forced VAD chop at 9000ms (!CleanEnd) continuing to 15000ms (CleanEnd=true):
		// director must not interrupt naigai at 9000ms.
		{CasterID: "naigai", StartMs: 500, EndMs: 9000, Text: "奶盖长对话前半段", EnergyScore: 1.1, CleanStart: true, CleanEnd: false},
		{CasterID: "naigai", StartMs: 9070, EndMs: 15000, Text: "奶盖长对话后半段说完", EnergyScore: 1.1, CleanStart: false, CleanEnd: true},
		// shijian starts cleanly right after naigai finishes at 15200ms.
		{CasterID: "shijian", StartMs: 15200, EndMs: 22000, Text: "时间接话分析团战", EnergyScore: 1.2, CleanStart: true, CleanEnd: true},
	}

	sched := NewLookaheadScheduler(DefaultOptions(), map[string]int64{"shuye": 0, "naigai": 0, "shijian": 0})
	plan, err := sched.Schedule(profiles, segs, 0, 22_000)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range plan.Cuts {
		if c.CasterID == "shuye" && c.Reason != "clean-bridge" {
			t.Fatalf("unexpected cut to official-only shuye: %+v", c)
		}
		// naigai must stay uninterrupted past the 9000ms forced split all the way to ~15000ms.
		if c.CasterID == "naigai" && c.TimelineOut < 14900 {
			t.Fatalf("naigai long utterance was interrupted early at %dms: %+v", c.TimelineOut, plan.Cuts)
		}
	}
}
