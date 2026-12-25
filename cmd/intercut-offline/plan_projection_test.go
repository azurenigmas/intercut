package main

import (
	"testing"

	"github.com/azurenigmas/intercut/internal/director"
)

func TestBuildPlannedPhrasesUsesSoloAudibleRange(t *testing.T) {
	plan := director.Plan{WindowStartMs: 0, WindowEndMs: 20000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 10000, SourceIn: 0, SourceOut: 10000, Reason: "mpc-dp"},
		{CasterID: "b", TimelineIn: 10000, TimelineOut: 20000, SourceIn: 0, SourceOut: 10000, Reason: "mpc-climax"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 5000, CleanStart: true, CleanEnd: true, Text: "a完整句"},
		// Ends inside the 30 ms fade-out (solo ends at 9985 ms).
		{CasterID: "a", StartMs: 9000, EndMs: 9990, CleanStart: true, CleanEnd: true, Text: "a被淡化"},
		{CasterID: "b", StartMs: 12000, EndMs: 15000, CleanStart: true, CleanEnd: true, Text: "b完整句"},
		{CasterID: "b", StartMs: 10000, EndMs: 11000, CleanStart: true, CleanEnd: true, Text: "b进入淡化区"},
		{CasterID: "a", StartMs: 21000, EndMs: 22000, CleanStart: true, CleanEnd: true, Text: "窗口外"},
		{CasterID: "a", StartMs: 1000, EndMs: 5000, CleanStart: true, CleanEnd: true, Text: "广告", IsAdOrFiller: true},
		{CasterID: "official", StartMs: 1000, EndMs: 5000, CleanStart: true, CleanEnd: true, Text: "官方"},
	}
	labels := map[string]string{"a": "c1", "b": "c2", "official": "c0"}
	got := buildPlannedPhrases(plan, projection, segs, map[string]bool{"official": true}, labels)
	if len(got) != 2 {
		t.Fatalf("got %d phrases: %+v", len(got), got)
	}
	if got[0].Segment.Text != "a完整句" || got[0].StartSample != 48000 || got[0].EndSample != 240000 ||
		got[0].MatchStartMs != 1000 || got[0].MatchEndMs != 5000 || got[0].CasterLabel != "c1" {
		t.Fatalf("unexpected first phrase: %+v", got[0])
	}
	if got[1].Segment.Text != "b完整句" || got[1].StartSample != 576000 || got[1].EndSample != 720000 ||
		got[1].MatchStartMs != 12000 || got[1].MatchEndMs != 15000 || got[1].CasterLabel != "c2" {
		t.Fatalf("unexpected second phrase: %+v", got[1])
	}
}

func TestBuildPlannedPhrasesExcludesBridgeAndNonzeroWindow(t *testing.T) {
	plan := director.Plan{WindowStartMs: 30000, WindowEndMs: 42000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 30000, TimelineOut: 35000, SourceIn: 0, SourceOut: 5000, Reason: "clean-bridge"},
		{CasterID: "b", TimelineIn: 35000, TimelineOut: 42000, SourceIn: 0, SourceOut: 7000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 31000, EndMs: 34000, CleanStart: true, CleanEnd: true, Text: "桥接句"},
		{CasterID: "b", StartMs: 37000, EndMs: 40000, CleanStart: true, CleanEnd: true, Text: "选中句"},
	}
	got := buildPlannedPhrases(plan, projection, segs, map[string]bool{"official": true}, map[string]string{"a": "c1", "b": "c2"})
	if len(got) != 1 || got[0].Segment.Text != "选中句" {
		t.Fatalf("unexpected phrases: %+v", got)
	}
	if got[0].StartSample != 336000 || got[0].MatchStartMs != 37000 || got[0].MatchEndMs != 40000 {
		t.Fatalf("nonzero window mapping wrong: %+v", got[0])
	}
}

func TestBuildPlannedPhrasesHandlesJCutAndSingleCut(t *testing.T) {
	single := director.Plan{WindowStartMs: 1000, WindowEndMs: 11000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 1000, TimelineOut: 11000, SourceIn: 5000, SourceOut: 15000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(single, 60, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(projection.Segments) != 1 || projection.Segments[0].SoloStartSample != 0 ||
		projection.Segments[0].SoloEndSample != projection.Segments[0].EndSample {
		t.Fatalf("single cut projection lacks full solo range: %+v", projection)
	}
	got := buildPlannedPhrases(single, projection, []director.Segment{{CasterID: "a", StartMs: 2000, EndMs: 4000, CleanStart: true, CleanEnd: true, Text: "单刀"}},
		nil, map[string]string{"a": "c1"})
	if len(got) != 1 || got[0].StartSample != 48000 || got[0].EndSample != 144000 {
		t.Fatalf("single cut phrase: %+v", got)
	}

	// J-Cut on the second cut shifts its audio seam earlier than the video
	// boundary; a phrase within the rendered single-source range still maps.
	jc := director.Plan{WindowStartMs: 0, WindowEndMs: 20000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 10000, SourceIn: 3000, SourceOut: 4000, Reason: "mpc-dp"},
		{CasterID: "b", TimelineIn: 10000, TimelineOut: 20000, SourceIn: 6000, SourceOut: 16000, Reason: "mpc-dp", AudioLeadInMs: 200},
	}}
	projection, err = projectForAudit(jc, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	got = buildPlannedPhrases(jc, projection, []director.Segment{{CasterID: "b", StartMs: 12500, EndMs: 14500, CleanStart: true, CleanEnd: true, Text: "J切回应"}},
		nil, map[string]string{"b": "c2"})
	if len(got) != 1 || got[0].StartSample != 600000 || got[0].EndSample != 696000 {
		t.Fatalf("J-cut phrase: %+v", got)
	}
	if projection.Segments[1].StartMs > float64(got[0].StartSample)*1000/48000 {
		t.Fatalf("projection should keep mapped time before phrase: %+v", projection.Segments[1])
	}
}

func TestStableCasterLabelsDeterministic(t *testing.T) {
	labels := stableCasterLabels([]string{"shuye", "kewen", "naigai", "kewen"})
	if labels["kewen"] != "c1" || labels["naigai"] != "c2" || labels["shuye"] != "c3" {
		t.Fatalf("unexpected labels: %+v", labels)
	}
}

func TestBuildPlannedPhrasesRejectsIncompleteCleanEnd(t *testing.T) {
	plan := director.Plan{WindowStartMs: 0, WindowEndMs: 10000, Cuts: []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 10000, SourceIn: 0, SourceOut: 10000, Reason: "mpc-dp"},
	}}
	projection, err := projectForAudit(plan, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	segs := []director.Segment{
		{CasterID: "a", StartMs: 1000, EndMs: 4000, Text: "这一波团灭五个人", CleanStart: true, CleanEnd: false},
		{CasterID: "a", StartMs: 5000, EndMs: 8000, Text: "这一波团灭五个人", CleanStart: false, CleanEnd: true},
	}
	if got := buildPlannedPhrases(plan, projection, segs, nil, map[string]string{"a": "c1"}); len(got) != 0 {
		t.Fatalf("incomplete sentences entered planned index: %+v", got)
	}
}
