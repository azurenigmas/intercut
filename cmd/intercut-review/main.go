package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/azurenigmas/intercut/internal/media"
)

type interval struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

type highlightSentence struct {
	Caster      string `json:"caster"`
	StartSample int64  `json:"start_sample"`
	EndSample   int64  `json:"end_sample"`
}

type highlightSummary struct {
	CandidateCount int `json:"candidate_count"`
	MergedCount    int `json:"merged_count"`
	ReversalCount  int `json:"reversal_count"`
	RevokedCount   int `json:"revoked_count"`
	ExportedCount  int `json:"exported_count"`
	DroppedCount   int `json:"dropped_count"`
}

type event struct {
	Event   string `json:"event"`
	Wall    int64  `json:"wall_ms"`
	Source  string `json:"source"`
	From    string `json:"from"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Steps   int    `json:"step_jumps"`
	Delay   int    `json:"delay"`
	Seconds int    `json:"seconds"`
	Segment struct {
		SourceStart int64 `json:"source_start"`
	} `json:"segment"`
	Old           int64    `json:"old_timeline"`
	Next          int64    `json:"timeline_sample"`
	Audio         int64    `json:"audio_sample"`
	Scene         int64    `json:"scene_sample"`
	Version       uint64   `json:"version"`
	FromVersion   uint64   `json:"from_version"`
	FromNative    int64    `json:"from_native"`
	ToNative      int64    `json:"to_native"`
	ToVersion     uint64   `json:"to_version"`
	Span          interval `json:"span"`
	Late          float64  `json:"late_ms"`
	Device        *float64 `json:"device_error_ms"`
	OffsetMS      float64  `json:"offset_ms"`
	InitialOffset float64  `json:"offset_seconds"`
	ContentStep   float64  `json:"content_step_seconds"`
	Queued        int64    `json:"queued_samples"`
	Heard         int64    `json:"heard_samples"`
	Missing       int64    `json:"missing_samples"`
	Alloc         uint64   `json:"go_alloc_bytes"`
	Guard         bool     `json:"speech_guard_pass"`
	Sources       []struct {
		Bytes    int
		Retained int64
	} `json:"sources"`

	// Committed cut and versioned highlight protocol fields. Older traces
	// omit these and remain readable with their original audit semantics.
	CutID          uint64             `json:"cut_id"`
	OutputEpoch    uint64             `json:"output_epoch"`
	DirectorReason string             `json:"director_reason"`
	EvidenceTags   []string           `json:"evidence_tags"`
	Bonus          float64            `json:"bonus"`
	FadeSamples    int64              `json:"fade_samples"`
	RunID          uint64             `json:"run_id"`
	ID             uint64             `json:"id"`
	Op             string             `json:"op"`
	Revision       uint64             `json:"revision"`
	Kind           string             `json:"kind"`
	Score          float64            `json:"score"`
	PeakSample     int64              `json:"peak_sample"`
	CoreStart      int64              `json:"core_start_sample"`
	CoreEnd        int64              `json:"core_end_sample"`
	StartSample    int64              `json:"start_sample"`
	EndSample      int64              `json:"end_sample"`
	ContinuityID   uint64             `json:"continuity_id"`
	Exportable     bool               `json:"exportable"`
	Exported       bool               `json:"exported"`
	Unavailable    string             `json:"unavailable_reason"`
	Casters        []string           `json:"casters"`
	Setup          *highlightSentence `json:"setup"`
	Payoff         *highlightSentence `json:"payoff"`
	SupersededBy   uint64             `json:"superseded_by"`
	MergedInto     uint64             `json:"merged_into"`
	TargetID       uint64             `json:"target_id"`
	Candidates     int                `json:"candidates"`
	CandidateCount int                `json:"candidate_count"`
	Merged         int                `json:"merged"`
	MergedCount    int                `json:"merged_count"`
	MergedItems    int                `json:"merged_candidates"`
	ReversalCount  int                `json:"reversal_count"`
	RevokedCount   int                `json:"revoked_count"`
	ExportedCount  int                `json:"exported_count"`
	DroppedCount   int                `json:"dropped_count"`
}

type highlightState struct {
	revision    uint64
	lastOp      string
	lastSig     string
	revoked     bool
	expired     bool
	superseded  bool
	exported    bool
	reversalKey string
	kind        string
}

// highlightEventSignature compares every meaningful field of one logical
// revision. A repeated revision must be an identical duplicate; different
// content at the same revision is a protocol conflict and is rejected.
func highlightEventSignature(e event) string {
	phrase := func(p *highlightSentence) string {
		if p == nil {
			return "-"
		}
		return fmt.Sprintf("%s:%d:%d", p.Caster, p.StartSample, p.EndSample)
	}
	return fmt.Sprintf("%s|%s|%.9f|%d|%d|%d|%d|%d|%d|%d|%s|%s|%t|%t|%s|%s|%s|%d|%d|%d|%d",
		e.Op, e.Kind, e.Score, e.OutputEpoch, e.ContinuityID, e.PeakSample, e.CoreStart, e.CoreEnd,
		e.StartSample, e.EndSample, strings.Join(e.EvidenceTags, ","), strings.Join(e.Casters, ","),
		e.Exportable, e.Exported, e.Unavailable, phrase(e.Setup), phrase(e.Payoff),
		e.SupersededBy, e.MergedInto, e.TargetID, e.Heard)
}

func validHighlightPhrase(p *highlightSentence) bool {
	return p != nil && p.Caster != "" && p.StartSample >= 0 && p.EndSample > p.StartSample
}

// validateReversalEvent checks phrase identity, ordering, ranges and the
// heard upper bound for a create/update whose resulting kind is boomerang.
func validateReversalEvent(e event) string {
	if !validHighlightPhrase(e.Setup) || !validHighlightPhrase(e.Payoff) {
		return "缺少断言或回应"
	}
	if e.Setup.EndSample > e.Payoff.StartSample {
		return "断言与回应次序无效"
	}
	if e.Payoff.EndSample > e.Heard {
		return "回应超出已听边界"
	}
	if e.CoreEnd > e.CoreStart && (e.Setup.StartSample < e.CoreStart || e.Payoff.EndSample > e.CoreEnd) {
		return "语句超出核心范围"
	}
	if (e.StartSample != 0 || e.EndSample != 0) &&
		(e.StartSample < 0 || e.EndSample <= e.StartSample ||
			e.Setup.StartSample < e.StartSample || e.Payoff.EndSample > e.EndSample) {
		return "语句超出片段范围"
	}
	return ""
}

type report struct {
	InitialOffset   float64        `json:"initial_fixture_offset_seconds"`
	InitialLocked   bool           `json:"initial_offset_locked"`
	ContentStep     float64        `json:"injected_content_step_seconds"`
	MaxStatsGap     int64          `json:"max_director_stats_gap_ms"`
	ASRDrops        int            `json:"asr_dropped"`
	ASRLongSpans    int            `json:"asr_long_vad_spans"`
	ASRContinued    map[string]int `json:"utterances_after_long_span"`
	DelayWait       map[int]int64  `json:"delay_request_to_commit_ms"`
	RunMS           int64          `json:"run_ms"`
	Delays          []int          `json:"applied_delays_s"`
	Tiers           []int          `json:"director_tiers_s"`
	MPC             int            `json:"mpc_cuts"`
	JCuts           int            `json:"j_cuts"`
	Frames          int            `json:"presented_frames"`
	WASAPIMatches   int            `json:"wasapi_frame_matches"`
	TimelineP95     float64        `json:"timeline_p95_ms"`
	DeviceP95       float64        `json:"application_to_wasapi_p95_ms"`
	SilentClock     bool           `json:"silent_clock,omitempty"`
	BacklogMin      int64          `json:"audio_backlog_min_samples"`
	BacklogMax      int64          `json:"audio_backlog_max_samples"`
	Spoken          int            `json:"recognized_utterances"`
	VADSpans        int            `json:"vad_spans"`
	MidCutIns       int            `json:"midCutIns"`
	MidCutOuts      int            `json:"midCutOuts"`
	FadeOverlaps    int            `json:"fadeOverlaps"`
	Unaudited       int            `json:"unaudited_regular_seams"`
	OutageRecovered bool           `json:"outage_recovered"`
	JumpRecovered   bool           `json:"content_jump_recovered"`
	GapSamples      int64          `json:"missing_samples"`
	HeardSeconds    float64        `json:"heard_seconds"`
	PeakHeap        uint64         `json:"peak_go_heap_bytes"`
	PeakRingBytes   int            `json:"peak_ring_bytes"`
	ProgrammeLUFS   float64        `json:"programme_lufs"`
	TruePeak        float64        `json:"true_peak_dbtp"`
	Failures        []string       `json:"failures"`

	CutReasons               map[string]int    `json:"cut_reasons"`
	HeardCutReasons          map[string]int    `json:"heard_cut_reasons"`
	HeardCutReasonsAvailable bool              `json:"heard_cut_reasons_available"`
	HighlightProtocol        int               `json:"highlight_protocol_version"`
	HighlightsDetected       int               `json:"highlights_detected"`
	HighlightsDeduplicated   int               `json:"highlights_deduplicated"`
	HighlightsMerged         int               `json:"highlights_merged"`
	HighlightsRevoked        int               `json:"highlights_revoked"`
	HighlightsExported       int               `json:"highlights_exported"`
	HighlightsExpired        int               `json:"highlights_expired"`
	HighlightsFinal          int               `json:"highlights_final"`
	BoomerangCandidates      int               `json:"boomerang_candidates"`
	HighlightSummary         *highlightSummary `json:"highlight_summary,omitempty"`
}

// Record direct startup and transport restarts for diagnosis. Only a
// leading direct view and a same-tier decoder restart are transparent to
// the tier sequence. An unexpected return to direct remains a failure.
func (r *report) recordTier(e event) {
	if e.Reason != "start" && e.Reason != "delay" && e.Reason != "mode" {
		return
	}
	r.Delays = append(r.Delays, e.Delay)
	n := len(r.Tiers)
	if n == 0 && e.Delay == 0 && e.Reason == "start" {
		return
	}
	if n > 0 && e.Reason == "start" && e.Delay == r.Tiers[n-1] {
		return
	}
	r.Tiers = append(r.Tiers, e.Delay)
}

func main() {
	path := flag.String("trace", "data/output/replay/replay.jsonl", "回环事件")
	strict := flag.Bool("strict", false, "失败时返回非零状态")
	noOfficial := flag.Bool("no-official", false, "仅验证无官方参考降级")
	silent := flag.Bool("silent", false, "审计静音时钟回环")
	flag.Parse()
	r, err := inspect(*path, *noOfficial, *silent)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	output := strings.TrimSuffix(*path, filepath.Ext(*path)) + ".review.json"
	if err := os.WriteFile(output, append(b, '\n'), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(output)
	if *strict && len(r.Failures) > 0 {
		os.Exit(1)
	}
}

func inspect(path string, noOfficial, silent bool) (report, error) {
	file, err := os.Open(path)
	if err != nil {
		return report{}, err
	}
	defer file.Close()
	r := report{SilentClock: silent, Failures: []string{}, ASRContinued: make(map[string]int), DelayWait: make(map[int]int64),
		CutReasons: make(map[string]int), HeardCutReasons: make(map[string]int)}
	failSet := make(map[string]bool)
	fail := func(message string) {
		if !failSet[message] {
			failSet[message] = true
			r.Failures = append(r.Failures, message)
		}
	}
	var cuts []event
	type lane struct {
		id      string
		version uint64
	}
	type cutKey struct {
		run uint64
		id  uint64
	}
	spans := make(map[lane][]interval)
	var late, device []float64
	var outage, jump, officialAnchor, otherAnchor bool
	var lastStats int64
	var initialSource string
	requests := make(map[int]int64)
	longEnds := make(map[string]int64)
	protocolSeen, heardSeen, summarySeen, highlightSeen, newCutFields := false, false, false, false, false
	var protocolVersion uint64
	var runID uint64
	var reportedSummary *highlightSummary
	highlights := make(map[string]*highlightState)
	reversalKeys := make(map[string]bool)
	cutReasonByID := make(map[cutKey]string)
	cutAudioByID := make(map[cutKey]int64)
	heardCuts := make(map[cutKey]bool)
	explicitMerged, explicitCandidates := 0, 0
	mergedExplicit, candidatesExplicit := false, false
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 8192), 1<<20)
	for scanner.Scan() {
		var e event
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return r, err
		}
		r.RunMS = max(r.RunMS, e.Wall)
		eventRun := e.RunID
		if eventRun == 0 {
			eventRun = runID
		}
		switch e.Event {
		case "initial_fixture":
			initialSource = e.Source
			r.InitialOffset = e.InitialOffset
		case "jump_fixture":
			r.ContentStep = e.ContentStep
		case "asr_dropped":
			r.ASRDrops++
		case "stats":
			if lastStats > 0 {
				r.MaxStatsGap = max(r.MaxStatsGap, e.Wall-lastStats)
			}
			lastStats = e.Wall
			r.PeakHeap = max(r.PeakHeap, e.Alloc)
			r.HeardSeconds = max(r.HeardSeconds, float64(e.Heard)/media.LiveRate)
			r.GapSamples = max(r.GapSamples, e.Missing)
			bytes := 0
			for _, src := range e.Sources {
				bytes += src.Bytes
			}
			r.PeakRingBytes = max(r.PeakRingBytes, bytes)
		case "anchor":
			if e.Source == "official" {
				officialAnchor = true
			} else {
				otherAnchor = true
			}
		case "tracking":
			if e.Source == initialSource && e.State == "LOCKED" && e.Wall < 90000 && math.Abs(math.Abs(e.OffsetMS)/1000-r.InitialOffset) <= 3 {
				r.InitialLocked = true
			}
			if e.Source == "shuye" && e.Wall >= 99000 {
				if e.State == "DEGRADED" {
					outage = true
				}
				if e.State == "LOCKED" && outage {
					r.OutageRecovered = true
				}
			}
			if e.Source == "kewen" && e.Wall >= 145000 {
				if e.State == "REACQUIRING" && e.Steps > 0 {
					jump = true
				}
				if e.State == "LOCKED" && jump {
					r.JumpRecovered = true
				}
			}
		case "delay_requested":
			requests[e.Seconds] = e.Wall
		case "cut":
			if requested, ok := requests[e.Delay]; ok && e.Reason == "delay" {
				r.DelayWait[e.Delay] = e.Wall - requested
			}
			r.recordTier(e)
			if e.Reason == "mpc" {
				r.MPC++
			}
			if e.Scene > e.Audio && e.Reason == "mpc" {
				r.JCuts++
			}
			reason := e.DirectorReason
			if reason == "" {
				reason = e.Reason
			}
			if reason == "" {
				reason = "unknown"
			}
			r.CutReasons[reason]++
			if e.CutID != 0 || e.DirectorReason != "" || e.OutputEpoch != 0 || len(e.EvidenceTags) > 0 || e.Bonus != 0 {
				newCutFields = true
			}
			if e.CutID != 0 {
				key := cutKey{eventRun, e.CutID}
				cutReasonByID[key] = reason
				cutAudioByID[key] = max(cutAudioByID[key], e.Audio)
			}
			if e.Reason != "start" && e.Reason != "media-gap" {
				cuts = append(cuts, e)
			}
		case "cut_heard":
			heardSeen = true
			if e.CutID == 0 {
				fail("cut_heard 缺少 cut_id")
				continue
			}
			key := cutKey{eventRun, e.CutID}
			reason, ok := cutReasonByID[key]
			if !ok {
				fail(fmt.Sprintf("cut_heard 引用未知 cut_id %d", e.CutID))
				continue
			}
			if !heardCuts[key] {
				heardCuts[key] = true
				r.HeardCutReasons[reason]++
				if audio := cutAudioByID[key]; audio > 0 && e.Heard > 0 && e.Heard < audio {
					fail(fmt.Sprintf("cut_heard %d 早于音频中心", e.CutID))
				}
			}
		case "present":
			if r.Frames == 0 {
				r.BacklogMin = e.Queued
			}
			r.BacklogMin = min(r.BacklogMin, e.Queued)
			r.BacklogMax = max(r.BacklogMax, e.Queued)
			r.Frames++
			late = append(late, math.Abs(e.Late))
			if e.Device != nil {
				r.WASAPIMatches++
				device = append(device, math.Abs(*e.Device))
			}
		case "utterance":
			r.Spoken++
			if end, ok := longEnds[e.Source]; ok && e.Segment.SourceStart*16 >= end-15 {
				r.ASRContinued[e.Source]++
			}
		case "vad_span":
			r.VADSpans++
			if e.Span.End-e.Span.Start > 25*16000 {
				r.ASRLongSpans++
				if _, seen := longEnds[e.Source]; !seen {
					longEnds[e.Source] = e.Span.End
				}
			}
			key := lane{e.Source, e.Version}
			spans[key] = append(spans[key], e.Span)
		case "highlight_protocol":
			protocolSeen = true
			protocolVersion = e.Version
			if e.RunID != 0 {
				runID = e.RunID
			}
		case "highlight":
			highlightSeen = true
			if e.ID == 0 {
				fail("高能事件缺少 id")
				continue
			}
			switch e.Op {
			case "create", "update", "superseded", "revoke", "exported", "expire":
			default:
				fail(fmt.Sprintf("未知高能操作 %q", e.Op))
				continue
			}
			key := fmt.Sprintf("%d/%d", eventRun, e.ID)
			sig := highlightEventSignature(e)
			st := highlights[key]
			if st == nil {
				if e.Op != "create" {
					fail(fmt.Sprintf("高能事件引用未知 id %d", e.ID))
					continue
				}
				st = &highlightState{revision: e.Revision, lastOp: e.Op, lastSig: sig, kind: e.Kind}
				highlights[key] = st
			} else {
				if e.Revision < st.revision {
					continue
				}
				if e.Revision == st.revision {
					if e.Op == st.lastOp && sig == st.lastSig {
						continue
					}
					fail(fmt.Sprintf("高能 %d 修订 %d 冲突", e.ID, e.Revision))
					continue
				}
				st.revision = e.Revision
				st.lastOp = e.Op
				st.lastSig = sig
			}
			switch e.Op {
			case "create", "update":
				kind := e.Kind
				if kind == "" {
					kind = st.kind
				}
				if e.Kind != "" && e.Kind != "climax" && e.Kind != "boomerang" {
					fail(fmt.Sprintf("未知高能类型 %q", e.Kind))
					break
				}
				if e.CoreEnd <= e.CoreStart || e.CoreStart < 0 {
					fail(fmt.Sprintf("高能 %d 核心范围无效", e.ID))
				}
				if e.CoreEnd > e.Heard {
					fail(fmt.Sprintf("高能 %d 核心超出已听边界", e.ID))
				}
				if (e.StartSample != 0 || e.EndSample != 0) && (e.StartSample > e.CoreStart || e.EndSample < e.CoreEnd || e.StartSample < 0) {
					fail(fmt.Sprintf("高能 %d 片段范围未包含核心", e.ID))
				}
				if kind != "" {
					st.kind = kind
				}
				if kind == "boomerang" {
					if reason := validateReversalEvent(e); reason != "" {
						fail(fmt.Sprintf("反转 %d %s", e.ID, reason))
					} else {
						revKey := fmt.Sprintf("%d/%s:%d-%d/%s:%d-%d", eventRun, e.Setup.Caster, e.Setup.StartSample, e.Setup.EndSample,
							e.Payoff.Caster, e.Payoff.StartSample, e.Payoff.EndSample)
						st.reversalKey = revKey
						reversalKeys[revKey] = true
					}
				}
				if e.Op == "create" {
					if cand := max(e.Candidates, e.CandidateCount); cand > 0 {
						candidatesExplicit = true
						explicitCandidates += cand
					}
				}
				if merged := max(e.Merged, max(e.MergedCount, e.MergedItems)); merged > 0 {
					mergedExplicit = true
					explicitMerged += merged
				}
			case "superseded":
				target := e.SupersededBy
				if target == 0 {
					target = e.MergedInto
				}
				if target == 0 {
					target = e.TargetID
				}
				if target == 0 {
					fail(fmt.Sprintf("高能合并 %d 缺少 superseded 目标", e.ID))
				} else if target == e.ID {
					fail(fmt.Sprintf("高能合并 %d 指向自身", e.ID))
				} else if ts := highlights[fmt.Sprintf("%d/%d", eventRun, target)]; ts == nil {
					fail(fmt.Sprintf("高能合并引用未知目标 %d", target))
				} else if ts.revoked || ts.expired || ts.superseded {
					fail(fmt.Sprintf("高能合并目标 %d 已失效", target))
				}
				st.superseded = true
			case "revoke":
				st.revoked = true
			case "exported":
				st.exported = true
			case "expire":
				st.expired = true
			}
		case "highlight_summary":
			summarySeen = true
			reportedSummary = &highlightSummary{CandidateCount: e.CandidateCount, MergedCount: e.MergedCount,
				ReversalCount: e.ReversalCount, RevokedCount: e.RevokedCount, ExportedCount: e.ExportedCount,
				DroppedCount: e.DroppedCount}
		}
	}
	if err := scanner.Err(); err != nil {
		return r, err
	}
	if protocolSeen && protocolVersion != 1 {
		fail(fmt.Sprintf("不支持的高能协议版本 %d", protocolVersion))
	}
	if (highlightSeen || summarySeen || heardSeen || newCutFields) && !protocolSeen {
		fail("缺少 highlight_protocol")
	}
	if protocolSeen && !summarySeen {
		fail("缺少 highlight_summary")
	}
	detected, revoked, exported, expired, merged := len(highlights), 0, 0, 0, 0
	final := 0
	for _, st := range highlights {
		if st.revoked {
			revoked++
		}
		if st.exported {
			exported++
		}
		if st.expired {
			expired++
		}
		if st.superseded {
			merged++
		}
		if !st.revoked && !st.expired && !st.superseded {
			final++
		}
	}
	r.HighlightProtocol = int(protocolVersion)
	r.HeardCutReasonsAvailable = protocolSeen || heardSeen
	r.HighlightsDetected = detected
	r.HighlightsMerged = merged
	r.HighlightsRevoked = revoked
	r.HighlightsExported = exported
	r.HighlightsExpired = expired
	r.HighlightsFinal = final
	r.BoomerangCandidates = len(reversalKeys)
	if reportedSummary != nil {
		r.HighlightSummary = reportedSummary
		if reportedSummary.DroppedCount > 0 {
			fail(fmt.Sprintf("高能日志丢失 %d 条", reportedSummary.DroppedCount))
		}
		if reportedSummary.RevokedCount != revoked {
			fail(fmt.Sprintf("高能撤销计数不一致：摘要 %d，事件 %d", reportedSummary.RevokedCount, revoked))
		}
		if reportedSummary.ExportedCount != exported {
			fail(fmt.Sprintf("高能导出计数不一致：摘要 %d，事件 %d", reportedSummary.ExportedCount, exported))
		}
		if mergedExplicit && reportedSummary.MergedCount != explicitMerged {
			fail(fmt.Sprintf("高能去重计数不一致：摘要 %d，事件 %d", reportedSummary.MergedCount, explicitMerged))
		}
		if candidatesExplicit && reportedSummary.CandidateCount != explicitCandidates {
			fail(fmt.Sprintf("高能候选计数不一致：摘要 %d，事件 %d", reportedSummary.CandidateCount, explicitCandidates))
		}
		if reportedSummary.CandidateCount < detected {
			fail(fmt.Sprintf("高能候选与簇计数不一致：候选 %d，已确认簇 %d", reportedSummary.CandidateCount, detected))
		} else if reportedSummary.MergedCount != reportedSummary.CandidateCount-detected {
			fail(fmt.Sprintf("高能候选与簇计数不一致：候选 %d，已确认簇 %d，合并 %d",
				reportedSummary.CandidateCount, detected, reportedSummary.MergedCount))
		}
		r.HighlightsDeduplicated = reportedSummary.MergedCount
		if mergedExplicit {
			r.HighlightsDeduplicated = explicitMerged
		}
		// Reversal identity is content-based and cannot be rebuilt from the
		// redacted output positions when one pair is replayed at two epochs.
		r.BoomerangCandidates = reportedSummary.ReversalCount
	}
	for _, cut := range cuts {
		left, right := spans[lane{cut.From, cut.FromVersion}], spans[lane{cut.Source, cut.ToVersion}]
		if !cut.Guard || len(left) == 0 || len(right) == 0 {
			r.Unaudited++
		}
		before, after := cut.Old/3, cut.Next/3
		if cut.FromNative != 0 || cut.ToNative != 0 {
			before, after = cut.FromNative, cut.ToNative
		}
		halfFade := fadeHalfWidth(cut.FadeSamples)
		midIn, tailIn := overlap(right, after, halfFade)
		midOut, tailOut := overlap(left, before, halfFade)
		if midIn {
			r.MidCutIns++
		}
		if midOut {
			r.MidCutOuts++
		}
		if tailIn || tailOut {
			r.FadeOverlaps++
		}
	}
	r.TimelineP95 = p95(late)
	r.DeviceP95 = p95(device)
	pcmPath := strings.TrimSuffix(path, filepath.Ext(path)) + ".f32le"
	data, err := os.ReadFile(pcmPath)
	if err == nil && len(data) >= 8 && len(data)%8 == 0 {
		pcm := make([]float32, len(data)/4)
		for i := range pcm {
			pcm[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
		}
		r.ProgrammeLUFS = media.MeasureIntegratedLUFS(pcm, media.LiveRate)
		r.TruePeak = media.MeasureTruePeakDBTP(pcm)
	} else {
		fail("缺少有效节目 PCM")
	}
	check := func(ok bool, message string) {
		if !ok {
			fail(message)
		}
	}
	if noOfficial {
		check(!officialAnchor && otherAnchor, "未验证二路锚点选举")
		check(r.HeardSeconds >= 15 && r.GapSamples == 0 && r.Frames > 100, "无官方流连续播放未验证")
		check(r.Spoken > 0, "无官方流在线 ASR 未验证")
		return r, nil
	}
	check(r.RunMS >= 239000, "回环耗时不足 240 秒")
	check(slices.Equal(r.Tiers, []int{60, 30, 12, 60}), "未完成 60 → 30 → 12 → 60 切档")
	check(r.MaxStatsGap > 0 && r.MaxStatsGap < 1800, "导播心跳超出 1.8 秒")
	check(r.InitialOffset >= 8 && r.InitialLocked, "未验证至少 8 秒的真实初始偏移")
	check(r.ContentStep >= 8, "内容突变不足 8 秒")
	check(r.OutageRecovered, "未观察到 8 秒断流后的重新锁定")
	check(r.JumpRecovered, "未观察到连续 PTS 内容跳变后的重新锁定")
	check(r.HeardSeconds >= 160 && r.GapSamples == 0, "连续播放或缺料指标未达标")
	check(r.ASRLongSpans > 0 && len(r.ASRContinued) > 0, "未观测到超过 25 秒的语段后继续转写")
	check(r.MPC > 0 && r.Spoken > 0, "未验证在线 ASR 驱动的跨主播排片")
	check(r.VADSpans > 0 && r.Unaudited+r.MidCutIns+r.MidCutOuts+r.FadeOverlaps == 0, "样本级接缝审计未通过")
	check(r.Frames > 100 && r.TimelineP95 <= 1000.0/30, "呈现时间轴 P95 超出一帧")
	if silent {
		check(r.WASAPIMatches == 0, "静音回环包含 WASAPI 设备测量")
	} else {
		check(r.WASAPIMatches > 100 && r.DeviceP95 <= 80, "应用呈现到 WASAPI 回环 P95 超出 80 ms 或测量不足")
	}
	check(r.ProgrammeLUFS >= -15 && r.ProgrammeLUFS <= -13 && r.TruePeak <= -1, "节目响度或真峰值未达标")
	return r, nil
}

// fadeHalfWidth converts the 48 kHz programme fade length to native 16 kHz
// samples: ceil(fade_samples/6). Older traces omit the field and keep 240
// native samples (15 ms at 16 kHz, equal to 720 programme samples).
func fadeHalfWidth(fadeSamples int64) int64 {
	if fadeSamples > 0 {
		return (fadeSamples + 5) / 6
	}
	return 240
}

func overlap(spans []interval, at, halfFade int64) (bool, bool) {
	var mid, fade bool
	for _, s := range spans {
		mid = mid || s.Start < at && s.End > at
		fade = fade || s.Start < at+halfFade && s.End > at-halfFade
	}
	return mid, fade
}

func p95(a []float64) float64 {
	if len(a) == 0 {
		return 0
	}
	slices.Sort(a)
	return a[int(math.Ceil(float64(len(a))*.95))-1]
}
