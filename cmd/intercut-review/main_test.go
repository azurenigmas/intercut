package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTierSequence(t *testing.T) {
	events := []event{{Reason: "start"}, {Reason: "mode", Delay: 60}, {Reason: "delay", Delay: 30}, {Reason: "delay", Delay: 12}, {Reason: "start", Delay: 12}, {Reason: "delay", Delay: 60}}
	want := []int{60, 30, 12, 60}
	var got report
	for _, e := range events {
		got.recordTier(e)
	}
	if !slices.Equal(got.Tiers, want) || !slices.Equal(got.Delays, []int{0, 60, 30, 12, 12, 60}) {
		t.Fatal(got)
	}
	for _, replace := range []event{{Reason: "start", Delay: 30}, {Reason: "mode"}, {Reason: "delay", Delay: 12}} {
		var r report
		for i, e := range events {
			if i == 4 {
				e = replace
			}
			r.recordTier(e)
		}
		if slices.Equal(r.Tiers, want) {
			t.Fatal("masked an unexpected mode change", replace)
		}
	}
}

func TestFadeHalfWidthAndOverlapEdges(t *testing.T) {
	if fadeHalfWidth(0) != 240 || fadeHalfWidth(1440) != 240 || fadeHalfWidth(1446) != 241 || fadeHalfWidth(1500) != 250 {
		t.Fatal(fadeHalfWidth(0), fadeHalfWidth(1440), fadeHalfWidth(1446), fadeHalfWidth(1500))
	}
	const at, half = int64(1000), int64(240)
	cases := []struct {
		span     interval
		midFade  bool
		fadeOnly bool
	}{
		{interval{700, 760}, false, false}, // ends exactly at at-half
		{interval{700, 761}, false, true},  // one native sample inward
		{interval{1240, 1300}, false, false},
		{interval{1239, 1300}, false, true},
		{interval{999, 1001}, true, true},
	}
	for _, tc := range cases {
		mid, fade := overlap([]interval{tc.span}, at, half)
		if mid != tc.midFade || fade != tc.fadeOnly {
			t.Fatalf("span %+v: mid=%v fade=%v", tc.span, mid, fade)
		}
	}
}

func writeReviewTrace(t *testing.T, lines ...string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "trace.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func hasFailure(r report, substr string) bool {
	for _, f := range r.Failures {
		if strings.Contains(f, substr) {
			return true
		}
	}
	return false
}

func TestOldTraceRemainsReadable(t *testing.T) {
	path := writeReviewTrace(t,
		`{"event":"cut","wall_ms":1000,"reason":"mpc","from":"a","source":"b","audio_sample":100,"scene_sample":200,"fade_samples":1440,"from_version":1,"to_version":1,"speech_guard_pass":true}`,
		`{"event":"cut","wall_ms":2000,"reason":"delay","audio_sample":300,"scene_sample":300,"fade_samples":1440}`,
	)
	r, err := inspect(path, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.MPC != 1 || r.JCuts != 1 || r.CutReasons["mpc"] != 1 || r.CutReasons["delay"] != 1 {
		t.Fatalf("old cut stats changed: %+v", r)
	}
	if r.HeardCutReasonsAvailable || len(r.HeardCutReasons) != 0 || r.HighlightsDetected != 0 {
		t.Fatalf("old trace got new protocol state: %+v", r)
	}
	if hasFailure(r, "高能") || hasFailure(r, "highlight") || hasFailure(r, "cut_heard") || hasFailure(r, "反转") {
		t.Fatalf("old trace produced new protocol failures: %v", r.Failures)
	}
}

func newProtocolTrace() []string {
	return []string{
		`{"event":"highlight_protocol","version":1,"run_id":42,"wall_ms":0}`,
		`{"event":"cut","wall_ms":1000,"reason":"mpc","director_reason":"mpc-boomerang","cut_id":1,"output_epoch":2,"audio_sample":450000,"scene_sample":460000,"fade_samples":1440,"from":"a","source":"b","from_version":1,"to_version":1,"speech_guard_pass":true,"evidence_tags":["boomerang"],"bonus":0.35}`,
		`{"event":"cut_heard","wall_ms":2200,"cut_id":1,"output_epoch":2,"director_reason":"mpc-boomerang","heard_samples":500000}`,
		`{"event":"highlight","op":"create","run_id":42,"id":1,"revision":1,"heard_samples":300000,"kind":"boomerang","score":0.8,"output_epoch":2,"continuity_id":3,"peak_sample":150000,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000,"evidence_tags":["peers","reversal"],"casters":["c1","c2"],"exportable":true,"setup":{"caster":"c1","start_sample":100000,"end_sample":120000},"payoff":{"caster":"c2","start_sample":160000,"end_sample":200000}}`,
		`{"event":"highlight","op":"update","run_id":42,"id":1,"revision":2,"heard_samples":320000,"kind":"boomerang","score":0.85,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000,"evidence_tags":["off","reversal"],"casters":["c1","c2"],"exportable":true,"setup":{"caster":"c1","start_sample":100000,"end_sample":120000},"payoff":{"caster":"c2","start_sample":160000,"end_sample":200000}}`,
		`{"event":"highlight","op":"exported","run_id":42,"id":1,"revision":3,"heard_samples":340000,"kind":"boomerang","score":0.85,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000,"exported":true,"evidence_tags":["off","reversal"],"casters":["c1","c2"]}`,
		`{"event":"highlight_summary","run_id":42,"heard_samples":340000,"candidate_count":1,"merged_count":0,"reversal_count":1,"revoked_count":0,"exported_count":1,"dropped_count":0,"wall_ms":5000}`,
	}
}

func TestHighlightProtocolMergeAndAudit(t *testing.T) {
	lines := newProtocolTrace()
	// Duplicate creates/updates and an old revision must not be counted again.
	lines = append(lines,
		lines[3], lines[3], lines[4], lines[4],
		`{"event":"highlight","op":"create","run_id":42,"id":1,"revision":1,"heard_samples":300000,"kind":"boomerang","score":0.8,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000,"setup":{"caster":"c1","start_sample":100000,"end_sample":120000},"payoff":{"caster":"c2","start_sample":160000,"end_sample":200000}}`,
	)
	path := writeReviewTrace(t, lines...)
	r, err := inspect(path, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.HighlightProtocol != 1 || r.HighlightsDetected != 1 || r.HighlightsDeduplicated != 0 ||
		r.BoomerangCandidates != 1 || r.HighlightsExported != 1 || r.HighlightsFinal != 1 ||
		r.HighlightsRevoked != 0 || r.HighlightsExpired != 0 || r.HighlightsMerged != 0 {
		t.Fatalf("unexpected highlight counts: %+v", r)
	}
	if r.CutReasons["mpc-boomerang"] != 1 || r.HeardCutReasons["mpc-boomerang"] != 1 || !r.HeardCutReasonsAvailable {
		t.Fatalf("unexpected cut reason counts: %+v", r)
	}
	for _, bad := range []string{"高能", "highlight", "cut_heard", "反转", "协议"} {
		if hasFailure(r, bad) {
			t.Fatalf("valid protocol reported %q: %v", bad, r.Failures)
		}
	}
}

func TestHighlightProtocolRejectsInconsistentEvents(t *testing.T) {
	base := newProtocolTrace()
	replace := func(old, new string) []string {
		out := append([]string(nil), base...)
		for i := range out {
			if out[i] == old {
				out[i] = new
				return out
			}
		}
		panic("missing line")
	}
	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{"unknown cut ref", append(base, `{"event":"cut_heard","cut_id":99,"heard_samples":500000}`), "未知 cut_id"},
		{"unknown highlight ref", append(base, `{"event":"highlight","op":"update","run_id":42,"id":7,"revision":2,"heard_samples":300000}`), "未知 id"},
		{"unknown merge target", append(base, `{"event":"highlight","op":"superseded","run_id":42,"id":1,"revision":4,"heard_samples":340000,"superseded_by":9}`), "未知目标"},
		{"core beyond heard", replace(base[3], `{"event":"highlight","op":"create","run_id":42,"id":1,"revision":1,"heard_samples":300000,"kind":"climax","score":0.8,"core_start_sample":100000,"core_end_sample":400000,"start_sample":0,"end_sample":400000}`), "核心超出已听边界"},
		{"missing summary", base[:len(base)-1], "缺少 highlight_summary"},
		{"missing protocol", base[1:], "缺少 highlight_protocol"},
		{"missing payoff", replace(base[3], `{"event":"highlight","op":"create","run_id":42,"id":1,"revision":1,"heard_samples":300000,"kind":"boomerang","score":0.8,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000,"setup":{"caster":"c1","start_sample":100000,"end_sample":120000}}`), "缺少断言或回应"},
		{"revoked mismatch", replace(base[6], `{"event":"highlight_summary","run_id":42,"heard_samples":340000,"candidate_count":1,"merged_count":0,"reversal_count":1,"revoked_count":2,"exported_count":1,"dropped_count":0,"wall_ms":5000}`), "撤销计数不一致"},
		{"dropped log loss", replace(base[6], `{"event":"highlight_summary","run_id":42,"heard_samples":340000,"candidate_count":1,"merged_count":0,"reversal_count":1,"revoked_count":0,"exported_count":1,"dropped_count":2,"wall_ms":5000}`), "日志丢失"},
		{"candidate mismatch", replace(base[6], `{"event":"highlight_summary","run_id":42,"heard_samples":340000,"candidate_count":0,"merged_count":0,"reversal_count":1,"revoked_count":0,"exported_count":1,"dropped_count":0,"wall_ms":5000}`), "候选与簇计数不一致"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := inspect(writeReviewTrace(t, tc.lines...), true, false)
			if err != nil {
				t.Fatal(err)
			}
			if !hasFailure(r, tc.want) {
				t.Fatalf("missing failure %q in %v", tc.want, r.Failures)
			}
		})
	}
}

func TestHighlightUpdateToBoomerangValidatesFields(t *testing.T) {
	protocol := `{"event":"highlight_protocol","version":1,"run_id":9,"wall_ms":0}`
	create := `{"event":"highlight","op":"create","run_id":9,"id":2,"revision":1,"heard_samples":300000,"kind":"climax","score":0.65,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000,"evidence_tags":["off"]}`
	update := `{"event":"highlight","op":"update","run_id":9,"id":2,"revision":2,"heard_samples":350000,"kind":"boomerang","score":0.9,"core_start_sample":100000,"core_end_sample":240000,"start_sample":0,"end_sample":300000,"evidence_tags":["off","reversal"],"setup":{"caster":"c1","start_sample":100000,"end_sample":140000},"payoff":{"caster":"c2","start_sample":160000,"end_sample":240000}}`
	summary := `{"event":"highlight_summary","run_id":9,"heard_samples":350000,"candidate_count":1,"merged_count":0,"reversal_count":1,"revoked_count":0,"exported_count":0,"dropped_count":0,"wall_ms":5000}`
	r, err := inspect(writeReviewTrace(t, protocol, create, update, summary), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.HighlightsDetected != 1 || r.BoomerangCandidates != 1 || r.HighlightsFinal != 1 {
		t.Fatalf("update to boomerang not reflected: %+v", r)
	}
	for _, bad := range []string{"高能", "反转", "冲突"} {
		if hasFailure(r, bad) {
			t.Fatalf("valid update reported %q: %v", bad, r.Failures)
		}
	}

	badUpdates := []struct {
		name string
		body string
		want string
	}{
		{"order", `"setup":{"caster":"c1","start_sample":160000,"end_sample":200000},"payoff":{"caster":"c2","start_sample":100000,"end_sample":140000}`, "次序无效"},
		{"outside core", `"setup":{"caster":"c1","start_sample":100000,"end_sample":140000},"payoff":{"caster":"c2","start_sample":160000,"end_sample":260000}`, "超出核心范围"},
		{"outside snippet", `"setup":{"caster":"c1","start_sample":100000,"end_sample":140000},"payoff":{"caster":"c2","start_sample":160000,"end_sample":310000}`, "超出核心范围"},
		{"heard bound", `"setup":{"caster":"c1","start_sample":100000,"end_sample":140000},"payoff":{"caster":"c2","start_sample":160000,"end_sample":240000}`, "已听边界"},
		{"missing payoff", `"setup":{"caster":"c1","start_sample":100000,"end_sample":140000}`, "缺少断言或回应"},
	}
	for _, tc := range badUpdates {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"event":"highlight","op":"update","run_id":9,"id":2,"revision":2,"heard_samples":350000,"kind":"boomerang","score":0.9,"core_start_sample":100000,"core_end_sample":240000,"start_sample":0,"end_sample":300000,` + tc.body + `}`
			if tc.name == "heard bound" {
				body = `{"event":"highlight","op":"update","run_id":9,"id":2,"revision":2,"heard_samples":220000,"kind":"boomerang","score":0.9,"core_start_sample":100000,"core_end_sample":240000,"start_sample":0,"end_sample":300000,` + tc.body + `}`
			}
			r, err := inspect(writeReviewTrace(t, protocol, create, body, summary), true, false)
			if err != nil {
				t.Fatal(err)
			}
			if !hasFailure(r, tc.want) {
				t.Fatalf("missing failure %q in %v", tc.want, r.Failures)
			}
		})
	}
}

func TestHighlightRevisionConflictsAndSupersededTargets(t *testing.T) {
	protocol := `{"event":"highlight_protocol","version":1,"run_id":3,"wall_ms":0}`
	create1 := `{"event":"highlight","op":"create","run_id":3,"id":1,"revision":1,"heard_samples":300000,"kind":"climax","score":0.7,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000}`
	create2 := `{"event":"highlight","op":"create","run_id":3,"id":2,"revision":1,"heard_samples":300000,"kind":"climax","score":0.7,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000}`
	// Exact duplicate of the current revision is ignored; a conflicting field is rejected.
	dup := create1
	conflict := `{"event":"highlight","op":"create","run_id":3,"id":1,"revision":1,"heard_samples":300000,"kind":"climax","score":0.71,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000}`
	summary := `{"event":"highlight_summary","run_id":3,"heard_samples":300000,"candidate_count":2,"merged_count":0,"reversal_count":0,"revoked_count":0,"exported_count":0,"dropped_count":0,"wall_ms":9000}`
	r, err := inspect(writeReviewTrace(t, protocol, create1, dup, conflict, create2, summary), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.HighlightsDetected != 2 {
		t.Fatalf("duplicate revision double counted: %d", r.HighlightsDetected)
	}
	if !hasFailure(r, "修订 1 冲突") {
		t.Fatalf("conflicting same revision accepted: %v", r.Failures)
	}

	// Valid superseded merge keeps one final cluster and names the target.
	supersede := `{"event":"highlight","op":"superseded","run_id":3,"id":1,"revision":2,"heard_samples":300000,"kind":"climax","score":0.7,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000,"superseded_by":2}`
	r, err = inspect(writeReviewTrace(t, protocol, create1, create2, supersede, summary), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.HighlightsDetected != 2 || r.HighlightsMerged != 1 || r.HighlightsFinal != 1 {
		t.Fatalf("superseded counts wrong: %+v", r)
	}
	for _, bad := range []string{"高能", "合并"} {
		if hasFailure(r, bad) {
			t.Fatalf("valid superseded reported %q: %v", bad, r.Failures)
		}
	}

	missing := `{"event":"highlight","op":"superseded","run_id":3,"id":1,"revision":2,"heard_samples":300000,"kind":"climax"}`
	r, err = inspect(writeReviewTrace(t, protocol, create1, create2, missing, summary), true, false)
	if err != nil || !hasFailure(r, "缺少 superseded 目标") {
		t.Fatalf("missing superseded target accepted: %+v %v", r.Failures, err)
	}
	dangling := `{"event":"highlight","op":"superseded","run_id":3,"id":1,"revision":2,"heard_samples":300000,"kind":"climax","superseded_by":99}`
	r, err = inspect(writeReviewTrace(t, protocol, create1, create2, dangling, summary), true, false)
	if err != nil || !hasFailure(r, "未知目标") {
		t.Fatalf("dangling superseded target accepted: %+v %v", r.Failures, err)
	}
}

func TestHighlightNaturalExpirySeparateFromLogLoss(t *testing.T) {
	protocol := `{"event":"highlight_protocol","version":1,"run_id":5,"wall_ms":0}`
	create := `{"event":"highlight","op":"create","run_id":5,"id":1,"revision":1,"heard_samples":300000,"kind":"climax","score":0.7,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000}`
	expire := `{"event":"highlight","op":"expire","run_id":5,"id":1,"revision":2,"heard_samples":90000000,"kind":"climax","score":0.7,"core_start_sample":100000,"core_end_sample":200000,"start_sample":0,"end_sample":300000}`
	summary := `{"event":"highlight_summary","run_id":5,"heard_samples":90000000,"candidate_count":1,"merged_count":0,"reversal_count":0,"revoked_count":0,"exported_count":0,"dropped_count":0,"wall_ms":9000}`
	r, err := inspect(writeReviewTrace(t, protocol, create, expire, summary), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.HighlightsExpired != 1 || r.HighlightsFinal != 0 || r.HighlightsDetected != 1 {
		t.Fatalf("expiry counts wrong: %+v", r)
	}
	if hasFailure(r, "日志丢失") || hasFailure(r, "过期计数") {
		t.Fatalf("natural expiry reported as loss: %v", r.Failures)
	}
	lossy := `{"event":"highlight_summary","run_id":5,"heard_samples":90000000,"candidate_count":1,"merged_count":0,"reversal_count":0,"revoked_count":0,"exported_count":0,"dropped_count":1,"wall_ms":9000}`
	r, err = inspect(writeReviewTrace(t, protocol, create, expire, lossy), true, false)
	if err != nil || !hasFailure(r, "日志丢失 1 条") {
		t.Fatalf("dropped_count did not fail: %v %v", r.Failures, err)
	}
}
