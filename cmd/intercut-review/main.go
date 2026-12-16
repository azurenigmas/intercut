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
	r := report{SilentClock: silent, Failures: []string{}, ASRContinued: make(map[string]int), DelayWait: make(map[int]int64)}
	var cuts []event
	type lane struct {
		id      string
		version uint64
	}
	spans := make(map[lane][]interval)
	var late, device []float64
	var outage, jump, officialAnchor, otherAnchor bool
	var lastStats int64
	var initialSource string
	requests := make(map[int]int64)
	longEnds := make(map[string]int64)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 8192), 1<<20)
	for scanner.Scan() {
		var e event
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return r, err
		}
		r.RunMS = max(r.RunMS, e.Wall)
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
			if e.Reason != "start" && e.Reason != "media-gap" {
				cuts = append(cuts, e)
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
		}
	}
	if err := scanner.Err(); err != nil {
		return r, err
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
		midIn, tailIn := overlap(right, after)
		midOut, tailOut := overlap(left, before)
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
		r.Failures = append(r.Failures, "缺少有效节目 PCM")
	}
	check := func(ok bool, message string) {
		if !ok {
			r.Failures = append(r.Failures, message)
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

func overlap(spans []interval, at int64) (bool, bool) {
	const halfFade = 240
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
