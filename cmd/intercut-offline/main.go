package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

type alignmentArtifact struct {
	GeneratedAt   time.Time      `json:"generated_at"`
	ReferenceID   string         `json:"reference_id"`
	CommonStartMs int64          `json:"common_start_ms"`
	CommonEndMs   int64          `json:"common_end_ms"`
	Offsets       []align.Offset `json:"offsets"`
}

type segmentsArtifact struct {
	SchemaVersion int                        `json:"schema_version"`
	AECMode       string                     `json:"aec_mode,omitempty"`
	GeneratedAt   time.Time                  `json:"generated_at"`
	WindowStart   int64                      `json:"window_start_ms"`
	WindowEnd     int64                      `json:"window_end_ms"`
	TotalCount    int                        `json:"total_count"`
	AdCount       int                        `json:"ad_or_filler_count"`
	OfficialCount int                        `json:"official_only_count"`
	CancelStats   map[string]asr.CancelStats `json:"cancel_stats,omitempty"`
	GameEnergy    director.GameEnergyCurve   `json:"game_energy,omitempty"`
	// Optional provenance for the cached curve. Schema 6 caches written before
	// this upgrade omit these fields; readers then treat official evidence as
	// missing instead of inferring it from an official caster being configured.
	GameEnergySource       string             `json:"game_energy_source,omitempty"`
	GameEnergyOfficialMask []bool             `json:"game_energy_official_mask,omitempty"`
	Segments               []director.Segment `json:"segments"`
}

type edlCutPreview struct {
	director.Cut
	CasterName string  `json:"caster_name"`
	MatchIn    string  `json:"match_in"`
	MatchOut   string  `json:"match_out"`
	DurationS  float64 `json:"duration_sec"`
	Transcript string  `json:"transcript,omitempty"`
}

// edlMPCStats keeps the existing solver diagnostics and always emits the
// three retained-relation counters, including zero values.
type edlMPCStats struct {
	*director.MPCStats
	ContrastRelays      int `json:"contrast_relays"`
	ComplementaryRelays int `json:"complementary_relays"`
	BoomerangPayoffs    int `json:"boomerang_payoffs"`
}

type edlArtifact struct {
	GeneratedAt      time.Time                 `json:"generated_at"`
	Scheduler        string                    `json:"scheduler,omitempty"`
	LookaheadS       int64                     `json:"lookahead_sec,omitempty"`
	MPCStats         *edlMPCStats              `json:"mpc_stats,omitempty"`
	Plan             director.Plan             `json:"plan"`
	Summary          []director.AirtimeSummary `json:"summary"`
	Preview          []edlCutPreview           `json:"preview"`
	Highlights       []edlHighlight            `json:"highlights"`
	HighlightsBasis  string                    `json:"highlights_basis"`
	OfficialEvidence string                    `json:"official_evidence,omitempty"`
	LoudnormEstimate bool                      `json:"loudnorm_estimate,omitempty"`
	MidCutIns        int                       `json:"midCutIns"`
	MidCutOuts       int                       `json:"midCutOuts"`
	FadeOverlaps     int                       `json:"fadeOverlaps"`
}

func main() {
	cfgPath := flag.String("config", "configs/kpl.example.json", "path to workspace config json")
	outDir := flag.String("out-dir", "data/output/offline", "directory for alignment, segments, EDL, and rendered MP4")
	startSec := flag.Float64("start-sec", 0, "match timeline start in seconds (0 = match clock 00:00)")
	endSec := flag.Float64("end-sec", 0, "match timeline end in seconds (0 = auto full detected match)")
	minTurnSec := flag.Float64("min-turn", 4.2, "minimum preferred turn duration before yielding (seconds)")
	maxTurnSec := flag.Float64("max-turn", 0, "override max turn duration in seconds (0 = use config)")
	lookaheadSec := flag.Int("lookahead-sec", 0, "override director lookahead horizon in seconds (e.g. 12, 30, 60; 0 = use config)")
	aecMode := flag.String("aec", "pbfdaf", "official reference AEC mode: pbfdaf or wiener")
	schedulerMode := flag.String("scheduler", "mpc", "director scheduler mode: mpc or greedy")
	masterMode := flag.String("master", "lookahead", "audio mastering mode: lookahead (pure Go) or ffmpeg (loudnorm)")
	renderFlag := flag.Bool("render", true, "render final compiled MP4 using FFmpeg")
	encoderFlag := flag.String("encoder", "", "override FFmpeg H.264 encoder (default auto-detect)")
	forceFlag := flag.Bool("force", false, "recompute alignment and VAD+ASR ignoring cached JSON")
	flag.Parse()

	ctx := context.Background()
	tStart := time.Now()

	ws, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}

	caps, err := media.DetectCapabilities(ctx)
	if err != nil {
		log.Fatalf("ffmpeg probe failed: %v", err)
	}
	encoder := caps.PreferredEnc
	if *encoderFlag != "" {
		encoder = *encoderFlag
	}

	effBufferSec := ws.Settings.BufferSeconds
	if *lookaheadSec > 0 {
		effBufferSec = *lookaheadSec
	}
	fmt.Printf("Intercut offline pipeline\n")
	fmt.Printf("  Config        : %s (track=%s, mode=%s, lookahead=%ds)\n",
		*cfgPath, ws.Settings.GameTrack, ws.Settings.VisualMode, effBufferSec)
	fmt.Printf("  Engines       : aec=%s | scheduler=%s | master=%s\n", *aecMode, *schedulerMode, *masterMode)
	fmt.Printf("  FFmpeg        : %s\n", caps.FFmpegPath)
	fmt.Printf("  Encoder       : %s (available=%v)\n", encoder, caps.AvailableEnc)
	fmt.Printf("  Audio Filter  : %s\n", media.AudioNormalizeFilter(ws.Settings.TargetLUFS, ws.Settings.TruePeakDB))
	fmt.Printf("  KPL Clock ROI : x=%.3f y=%.3f w=%.3f h=%.3f\n",
		align.KPLDefaultClockROI.X, align.KPLDefaultClockROI.Y, align.KPLDefaultClockROI.W, align.KPLDefaultClockROI.H)

	var readyCasters []config.Caster
	fmt.Printf("\nCasters (%d):\n", len(ws.Casters))
	for _, c := range ws.Casters {
		state := "MISSING"
		if c.Enabled && c.SamplePath != "" {
			if st, err := os.Stat(c.SamplePath); err == nil && !st.IsDir() {
				state = fmt.Sprintf("READY (%.1f MB)", float64(st.Size())/(1024*1024))
				readyCasters = append(readyCasters, c)
			}
		} else if !c.Enabled {
			state = "DISABLED"
		}
		fmt.Printf("  - %-12s [%s] weight=%.2f sample=%s -> %s\n",
			c.Name, c.Platform, c.Preference.Weight(), c.SamplePath, state)
	}

	if len(readyCasters) < 2 {
		log.Fatalf("素材不足：至少需要两路可用的同步录播（当前 %d 路）", len(readyCasters))
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatalf("create output dir %s: %v", *outDir, err)
	}

	// 1. Align all ready casters via KPL top-bar match clock.
	alignPath := filepath.Join(*outDir, "alignment.json")
	alignArt, err := runOrLoadAlignment(ctx, readyCasters, alignPath, *forceFlag)
	if err != nil {
		log.Fatalf("alignment failed: %v", err)
	}

	matchZero := make(map[string]int64, len(alignArt.Offsets))
	offsetByID := make(map[string]align.Offset, len(alignArt.Offsets))
	fmt.Printf("\n[1/4] KPL Clock Alignment (common match %s .. %s):\n",
		align.FormatMatchClock(int(alignArt.CommonStartMs/1000)),
		align.FormatMatchClock(int(alignArt.CommonEndMs/1000)))
	for _, o := range alignArt.Offsets {
		matchZero[o.CasterID] = o.MatchZeroMs
		offsetByID[o.CasterID] = o
		fmt.Printf("  - %-10s offset=%+7dms  matchZero=%.3fs  inliers=%d  conf=%.3f\n",
			o.CasterID, o.OffsetMs, float64(o.MatchZeroMs)/1000.0, o.Inliers, o.Confidence)
	}

	winStartMs := int64(*startSec * 1000.0)
	if winStartMs < 0 {
		winStartMs = 0
	}
	winEndMs := int64(*endSec * 1000.0)
	if winEndMs <= winStartMs {
		winEndMs = alignArt.CommonEndMs
	}
	// Clamp winEndMs to shortest available source duration after matchZero.
	for _, c := range readyCasters {
		o := offsetByID[c.ID]
		maxAvail := o.DurationMs - o.MatchZeroMs - 1000
		if maxAvail > 0 && winEndMs > maxAvail {
			winEndMs = maxAvail
		}
	}

	// 2. Extract VAD + SenseVoice ASR segments with PBFDAF/Wiener AEC, energy & ad classification.
	segPath := filepath.Join(*outDir, "segments.json")
	segArt, err := runOrLoadSegments(ctx, readyCasters, offsetByID, winStartMs, winEndMs, *aecMode, segPath, *forceFlag)
	if err != nil {
		log.Fatalf("vad+asr failed: %v", err)
	}
	fmt.Printf("\n[2/4] VAD + SenseVoice ASR Segments (%s .. %s, aec=%s):\n",
		align.FormatMatchClock(int(winStartMs/1000)),
		align.FormatMatchClock(int(winEndMs/1000)),
		segArt.AECMode)
	perCasterCount := map[string]int{}
	perCasterAd := map[string]int{}
	perCasterOfficial := map[string]int{}
	for _, s := range segArt.Segments {
		perCasterCount[s.CasterID]++
		if s.IsAdOrFiller {
			perCasterAd[s.CasterID]++
		}
		if s.IsOfficialOnly {
			perCasterOfficial[s.CasterID]++
		}
	}
	for _, c := range readyCasters {
		usable := perCasterCount[c.ID] - perCasterAd[c.ID] - perCasterOfficial[c.ID]
		if usable < 0 {
			usable = 0
		}
		extra := ""
		if st, ok := segArt.CancelStats[c.ID]; ok && st.Applied {
			extra = fmt.Sprintf(" | AEC(%s) ERLE=%.1fdB drift=%+.1fppm lag=%+.1fms",
				st.Algorithm, st.ERLEdB, st.DriftPPM, st.FineLagMs)
		}
		fmt.Printf("  - %-10s (%s): %3d total | %3d active | %2d official-only | %2d ad/filler%s\n",
			c.ID, c.Name, perCasterCount[c.ID], usable, perCasterOfficial[c.ID], perCasterAd[c.ID], extra)
	}

	// If starting at default 00:00 and NO official fallback stream exists, snap to the first
	// complete co-streamer sentence; if official stream exists, open cleanly on 00:00 (official intro -> first caster).
	schedStartMs := winStartMs
	hasOfficial := false
	for _, c := range readyCasters {
		if c.IsOfficial {
			hasOfficial = true
			break
		}
	}
	if *startSec == 0 && !hasOfficial {
		firstClean := int64(-1)
		lastEndByCaster := map[string]int64{}
		for _, s := range segArt.Segments {
			prevEnd, hasPrev := lastEndByCaster[s.CasterID]
			if s.EndMs > prevEnd {
				lastEndByCaster[s.CasterID] = s.EndMs
			}
			if !s.IsUsable() || !s.CleanStart {
				continue
			}
			if hasPrev && s.StartMs-prevEnd < 1000 {
				continue
			}
			if s.StartMs >= 0 && s.StartMs <= 18_000 {
				if firstClean < 0 || s.StartMs < firstClean {
					firstClean = s.StartMs
				}
			}
		}
		if firstClean > 600 {
			schedStartMs = firstClean - 180
			if schedStartMs < 0 {
				schedStartMs = 0
			}
			fmt.Printf("  Clean opening snap: shifted start from 00:00 to %.2fs (first complete caster sentence)\n", float64(schedStartMs)/1000.0)
		}
	}

	// 3. Schedule continuous EDL using MPC DAG Viterbi DP (default) or greedy lookahead.
	opts := director.DefaultOptions()
	opts.LookaheadMs = int64(effBufferSec) * 1000
	if *minTurnSec > 0 {
		opts.MinTurnMs = int64(*minTurnSec * 1000.0)
	}
	if *maxTurnSec > 0 {
		opts.MaxTurnMs = int64(*maxTurnSec * 1000.0)
	} else if ws.Settings.MaxTurnSec > 0 {
		opts.MaxTurnMs = int64(ws.Settings.MaxTurnSec * 1000.0)
	}

	profiles := make([]director.CasterProfile, 0, len(readyCasters))
	nameByID := make(map[string]string, len(readyCasters))
	srcByID := make(map[string]string, len(readyCasters))
	for _, c := range readyCasters {
		nameByID[c.ID] = c.Name
		srcByID[c.ID] = c.SamplePath
		profiles = append(profiles, director.CasterProfile{
			CasterID:         c.ID,
			PreferenceWeight: c.Preference.Weight(),
			QualityFactor:    1.0,
			IsOfficial:       c.IsOfficial,
			Pinned:           c.Pinned,
			Muted:            c.Muted,
		})
	}

	officialID := ""
	officials := map[string]bool{}
	casterIDs := make([]string, 0, len(readyCasters))
	for _, c := range readyCasters {
		casterIDs = append(casterIDs, c.ID)
		if c.IsOfficial {
			officialID = c.ID
			officials[c.ID] = true
		}
	}
	evidence := newOfflineEvidenceBuilder(segArt, officialID, offlineProvenanceAvailable(segArt, officialID))

	var (
		plan     director.Plan
		mpcStats *edlMPCStats
	)
	if strings.EqualFold(*schedulerMode, "greedy") {
		sched := director.NewLookaheadScheduler(opts, matchZero)
		plan, err = sched.Schedule(profiles, segArt.Segments, schedStartMs, winEndMs)
	} else {
		mOpts := director.DefaultMPCOptions()
		mOpts.Options = opts
		sched := director.NewMPCScheduler(mOpts, matchZero, segArt.GameEnergy)
		sched.EvidenceProvider = evidence.Evidence
		plan, err = sched.Schedule(profiles, segArt.Segments, schedStartMs, winEndMs)
		stCopy := sched.LastStats
		mpcStats = &edlMPCStats{MPCStats: &stCopy}
	}
	if err != nil {
		log.Fatalf("director schedule failed: %v", err)
	}
	if len(plan.Cuts) == 0 {
		log.Fatalf("导演排片未生成 EDL")
	}
	summary := director.SummarizePlan(plan)
	previews := buildCutPreviews(plan, segArt.Segments, nameByID)
	fps := ws.Settings.OutputFPS
	if fps <= 0 {
		fps = 30
	}
	loudnorm := strings.EqualFold(*masterMode, "ffmpeg")
	projection, err := projectForAudit(plan, fps, loudnorm)
	if err != nil {
		log.Fatalf("rendered projection failed: %v", err)
	}
	index := buildOfflineIndexWithEvidence(plan, segArt, projection, officialID, officials,
		stableCasterLabels(casterIDs), evidence)
	if mpcStats != nil {
		mpcStats.ContrastRelays = index.Relays.ContrastRelays
		mpcStats.ComplementaryRelays = index.Relays.ComplementaryRelays
		mpcStats.BoomerangPayoffs = index.Relays.BoomerangPayoffs
	}
	auditSegs := windowSegments(segArt.Segments, plan.WindowStartMs, plan.WindowEndMs)
	var midCutIns, midCutOuts, fadeOverlaps int
	if loudnorm {
		midCutIns, midCutOuts, fadeOverlaps = auditPlanAgainstProjection(plan, auditSegs, projection)
	} else {
		midCutIns, midCutOuts, fadeOverlaps = auditPlanAgainstSegments(plan, auditSegs, fps, 30)
	}

	edlPath := filepath.Join(*outDir, "edl.json")
	if err := writeJSON(edlPath, edlArtifact{
		GeneratedAt:      time.Now(),
		Scheduler:        *schedulerMode,
		LookaheadS:       int64(effBufferSec),
		MPCStats:         mpcStats,
		Plan:             plan,
		Summary:          summary,
		Preview:          previews,
		Highlights:       index.Highlights,
		HighlightsBasis:  "planned_edl",
		OfficialEvidence: index.OfficialEvidence,
		LoudnormEstimate: projection.LoudnormEstimate,
		MidCutIns:        midCutIns,
		MidCutOuts:       midCutOuts,
		FadeOverlaps:     fadeOverlaps,
	}); err != nil {
		log.Fatalf("write edl json: %v", err)
	}

	fmt.Printf("\n[3/4] Director EDL Scheduled (%s, lookahead=%ds, %d cuts, avg %.1fs/cut):\n",
		*schedulerMode, effBufferSec, len(plan.Cuts), float64(winEndMs-schedStartMs)/1000.0/float64(maxInt(1, len(plan.Cuts))))
	if mpcStats != nil {
		fmt.Printf("  MPC Solver: %d solves | avg=%.2fms (total=%.1fms) | redundancyPenalties=%d | jCuts=%d | retained(contrast=%d, complementary=%d, boomerang=%d)\n",
			mpcStats.SolveCalls, mpcStats.AvgSolveMs, mpcStats.TotalSolveMs, mpcStats.RedundancyPenalties, mpcStats.JCutCount,
			mpcStats.ContrastRelays, mpcStats.ComplementaryRelays, mpcStats.BoomerangPayoffs)
	}
	fmt.Printf("  Audit: midCutIns=%d midCutOuts=%d fadeOverlaps=%d | official_evidence=%s | highlights=%d (planned_edl)\n",
		midCutIns, midCutOuts, fadeOverlaps, index.OfficialEvidence, len(index.Highlights))
	if loudnorm {
		fmt.Printf("  Projection: FFmpeg loudnorm boundaries are a plan estimate; no lookahead J/L seam offset applied\n")
	}
	for i, h := range topHighlights(index.Highlights, 5) {
		fmt.Printf("  Highlight %d: %s\n", i+1, formatEdlHighlight(h))
	}
	for _, st := range summary {
		fmt.Printf("  - %-10s (%s): %2d cuts  %6.1fs  (%5.1f%%)\n",
			st.CasterID, nameByID[st.CasterID], st.CutCount, float64(st.TotalMs)/1000.0, st.SharePct)
	}
	fmt.Printf("  Sample first 8 cuts:\n")
	for i, p := range previews {
		if i >= 8 {
			break
		}
		txt := p.Transcript
		if len([]rune(txt)) > 44 {
			txt = string([]rune(txt)[:44]) + "..."
		}
		jTag := ""
		if p.AudioLeadInMs > 0 {
			jTag = fmt.Sprintf(" [J-%dms]", p.AudioLeadInMs)
		}
		fmt.Printf("    %02d. [%s -> %s] (%4.1fs) %-6s (%-14s)%s %s\n",
			i+1, p.MatchIn, p.MatchOut, p.DurationS, p.CasterName, p.Reason, jTag, txt)
	}

	// 4. Render final video with FFmpeg hardware encoding & pure-Go lookahead or FFmpeg loudnorm mastering.
	if *renderFlag {
		outMP4 := filepath.Join(*outDir, "intercut.mp4")
		loudnormAudio := strings.EqualFold(*masterMode, "ffmpeg")
		fmt.Printf("\n[4/4] Rendering %s (encoder=%s, master=%s, height=%dp, fps=%d, target=%.1f LUFS / %.1f dBTP)...\n",
			outMP4, encoder, *masterMode, ws.Settings.OutputHeight, ws.Settings.OutputFPS, ws.Settings.TargetLUFS, ws.Settings.TruePeakDB)
		tRender := time.Now()
		rep, err := media.RenderPlan(ctx, plan, media.RenderOptions{
			FFmpegPath:     caps.FFmpegPath,
			Encoder:        encoder,
			Sources:        srcByID,
			CasterNames:    nameByID,
			OutputPath:     outMP4,
			WorkDir:        filepath.Join("data/work/render"),
			OutputHeight:   ws.Settings.OutputHeight,
			OutputFPS:      ws.Settings.OutputFPS,
			TargetLUFS:     ws.Settings.TargetLUFS,
			TruePeakDB:     ws.Settings.TruePeakDB,
			FFmpegLoudnorm: loudnormAudio,
		})
		if err != nil {
			log.Fatalf("render failed: %v", err)
		}
		st, _ := os.Stat(outMP4)
		sizeMB := 0.0
		if st != nil {
			sizeMB = float64(st.Size()) / (1024 * 1024)
		}
		fmt.Printf("  Done in %.1fs -> %s (%.1f MB)\n", time.Since(tRender).Seconds(), outMP4, sizeMB)
		fmt.Printf("  Measured Audio: Integrated=%.2f LUFS  TruePeak=%.2f dBTP  LRA=%.2f LU\n",
			rep.InputI, rep.InputTP, rep.InputLRA)
	}

	fmt.Printf("\nStage-0 pipeline complete in %.1fs. Artifacts in %s\n", time.Since(tStart).Seconds(), *outDir)
}

func runOrLoadAlignment(ctx context.Context, casters []config.Caster, cachePath string, force bool) (alignmentArtifact, error) {
	if !force {
		var cached alignmentArtifact
		if err := readJSON(cachePath, &cached); err == nil && matchesCasterIDs(cached.Offsets, casters) {
			return cached, nil
		}
	}

	al, err := align.NewKPLAligner()
	if err != nil {
		return alignmentArtifact{}, err
	}

	offsets := make([]align.Offset, len(casters))
	for i, c := range casters {
		off, err := al.EstimateOffset(ctx, c.ID, c.SamplePath)
		if err != nil {
			return alignmentArtifact{}, fmt.Errorf("%s (%s): %w", c.ID, c.Name, err)
		}
		offsets[i] = off
	}
	offsets = align.ComputeRelativeOffsets(offsets, 0)

	commonStart := int64(0)
	commonEnd := offsets[0].MatchEndMs
	for _, o := range offsets[1:] {
		if o.MatchEndMs < commonEnd {
			commonEnd = o.MatchEndMs
		}
	}
	if commonEnd <= commonStart {
		commonEnd = 600_000
	}

	art := alignmentArtifact{
		GeneratedAt:   time.Now(),
		ReferenceID:   casters[0].ID,
		CommonStartMs: commonStart,
		CommonEndMs:   commonEnd,
		Offsets:       offsets,
	}
	if err := writeJSON(cachePath, art); err != nil {
		return alignmentArtifact{}, err
	}
	return art, nil
}

func runOrLoadSegments(
	ctx context.Context,
	casters []config.Caster,
	offsetByID map[string]align.Offset,
	winStartMs, winEndMs int64,
	aecMode string,
	cachePath string,
	force bool,
) (segmentsArtifact, error) {
	if !force {
		var cached segmentsArtifact
		if err := readJSON(cachePath, &cached); err == nil &&
			cached.SchemaVersion >= 6 &&
			strings.EqualFold(cached.AECMode, aecMode) &&
			cached.WindowStart <= winStartMs && cached.WindowEnd >= winEndMs && len(cached.Segments) > 0 {
			return cached, nil
		}
	}

	cfg, err := asr.DefaultSidecarConfig()
	if err != nil {
		return segmentsArtifact{}, err
	}
	if err := cfg.Validate(); err != nil {
		return segmentsArtifact{}, err
	}

	// If an official reference stream is present, extract its aligned 16kHz PCM first
	// so every co-streamer runs official-audio echo cancellation before Silero VAD.
	var (
		officialID  string
		officialPCM *asr.PCM16Mono
	)
	for _, c := range casters {
		if c.IsOfficial {
			o := offsetByID[c.ID]
			sIn := o.MatchZeroMs + winStartMs - 2000
			if sIn < 0 {
				sIn = 0
			}
			sOut := o.MatchZeroMs + winEndMs + 2000
			if o.DurationMs > 0 && sOut > o.DurationMs {
				sOut = o.DurationMs
			}
			pcm, err := asr.ExtractAlignedPCM(ctx, cfg.FFmpegPath, c.SamplePath, "data/work/asr", c.ID, sIn, sOut)
			if err != nil {
				return segmentsArtifact{}, fmt.Errorf("extract official reference audio: %w", err)
			}
			officialID = c.ID
			officialPCM = pcm
			break
		}
	}

	// Run 2 casters concurrently (each uses 4 CPU threads -> 8 threads total, smooth & fast).
	sem := make(chan struct{}, 2)
	var (
		mu          sync.Mutex
		wg          sync.WaitGroup
		allSegs     []director.Segment
		envelopes   = make(map[string]*asr.AlignedEnvelope, len(casters))
		cancelStats = make(map[string]asr.CancelStats, len(casters))
		firstErr    error
	)
	for _, c := range casters {
		o := offsetByID[c.ID]
		srcIn := o.MatchZeroMs + winStartMs - 2000
		if srcIn < 0 {
			srcIn = 0
		}
		srcOut := o.MatchZeroMs + winEndMs + 2000
		if o.DurationMs > 0 && srcOut > o.DurationMs {
			srcOut = o.DurationMs
		}

		wg.Add(1)
		go func(caster config.Caster, matchZero, sIn, sOut int64) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			var refPCM *asr.PCM16Mono
			if !caster.IsOfficial {
				refPCM = officialPCM
			}
			res, err := asr.ExtractSegmentsWithEnvelope(ctx, cfg, asr.ExtractWindowOptions{
				CasterID:    caster.ID,
				MediaPath:   caster.SamplePath,
				MatchZeroMs: matchZero,
				SourceInMs:  sIn,
				SourceOutMs: sOut,
				OfficialPCM: refPCM,
				AECMode:     aecMode,
				WorkDir:     filepath.FromSlash("data/work/asr"),
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = fmt.Errorf("asr %s: %w", caster.ID, err)
				return
			}
			if res.CancelStats.Applied {
				fmt.Printf("  [AEC:%s] %-10s (%s): fineLag=%+.1fms drift=%+.1fppm GCC_SNR=%.1f ||h||=%.2f ERLE=%.1fdB\n",
					res.CancelStats.Algorithm, caster.ID, caster.Name,
					res.CancelStats.FineLagMs, res.CancelStats.DriftPPM, res.CancelStats.GCCSNR,
					res.CancelStats.FilterNorm, res.CancelStats.ERLEdB)
			}
			cancelStats[caster.ID] = res.CancelStats
			allSegs = append(allSegs, res.Segments...)
			envelopes[caster.ID] = res.Envelope
		}(c, o.MatchZeroMs, srcIn, srcOut)
	}
	wg.Wait()
	if firstErr != nil {
		return segmentsArtifact{}, firstErr
	}

	// Cross-stream verification: if official stream exists, catch any residual official text overlap;
	// otherwise fall back to multi-caster blind cross-stream bleed detection.
	if officialID != "" {
		asr.MarkOfficialTextOverlap(officialID, allSegs)
	} else {
		asr.MarkOfficialCommentaryBleed(envelopes, allSegs)
	}

	sort.Slice(allSegs, func(i, j int) bool {
		if allSegs[i].StartMs != allSegs[j].StartMs {
			return allSegs[i].StartMs < allSegs[j].StartMs
		}
		return allSegs[i].CasterID < allSegs[j].CasterID
	})

	// Build objective game excitement curve E_game(t) for MPC director modulation.
	var (
		offOrigin int64
		offStep   int64
		offRMS    []float64
	)
	if env := envelopes[officialID]; env != nil {
		offOrigin = env.OriginMs
		offStep = env.StepMs
		offRMS = env.Values
	}
	gameEnergy := director.BuildGameEnergyCurve(officialID, allSegs, offOrigin, offStep, offRMS, winStartMs, winEndMs)
	energySource, officialMask := officialCurveProvenance(officialID, offOrigin, offStep, offRMS, gameEnergy)

	adCount := 0
	officialCount := 0
	for _, s := range allSegs {
		if s.IsAdOrFiller {
			adCount++
		}
		if s.IsOfficialOnly {
			officialCount++
		}
	}
	art := segmentsArtifact{
		SchemaVersion:          6,
		AECMode:                aecMode,
		GeneratedAt:            time.Now(),
		WindowStart:            winStartMs,
		WindowEnd:              winEndMs,
		TotalCount:             len(allSegs),
		AdCount:                adCount,
		OfficialCount:          officialCount,
		CancelStats:            cancelStats,
		GameEnergy:             gameEnergy,
		GameEnergySource:       energySource,
		GameEnergyOfficialMask: officialMask,
		Segments:               allSegs,
	}
	if err := writeJSON(cachePath, art); err != nil {
		return segmentsArtifact{}, err
	}
	return art, nil
}

func buildCutPreviews(plan director.Plan, segs []director.Segment, nameByID map[string]string) []edlCutPreview {
	out := make([]edlCutPreview, 0, len(plan.Cuts))
	for _, c := range plan.Cuts {
		var parts []string
		for _, s := range segs {
			if s.CasterID != c.CasterID {
				continue
			}
			if s.EndMs > c.TimelineIn+200 && s.StartMs < c.TimelineOut-200 {
				parts = append(parts, s.Text)
			}
		}
		out = append(out, edlCutPreview{
			Cut:        c,
			CasterName: nameByID[c.CasterID],
			MatchIn:    align.FormatMatchClock(int(c.TimelineIn / 1000)),
			MatchOut:   align.FormatMatchClock(int(c.TimelineOut / 1000)),
			DurationS:  float64(c.TimelineOut-c.TimelineIn) / 1000.0,
			Transcript: strings.Join(parts, " / "),
		})
	}
	return out
}

// auditPlanAgainstSegments verifies every rendered cut seam using the exact sample-mapped
// seam & 30ms crossfade windows from media.ComputeRenderedAudioSeams against all ASR segments
// (including official commentary, ads, official-only, and all bridges) with ZERO tolerance slack.
func auditPlanAgainstSegments(plan director.Plan, segs []director.Segment, fps int, crossfadeMs int) (midCutIns int, midCutOuts int, fadeOverlaps int) {
	byCaster := map[string][]director.Segment{}
	for _, s := range segs {
		byCaster[s.CasterID] = append(byCaster[s.CasterID], s)
	}
	renderedSeams := media.ComputeRenderedAudioSeams(plan.Cuts, fps, crossfadeMs)
	for _, rs := range renderedSeams {
		// 1. Exact sample-level audio cut-in inside ANY audible segment on incoming stream (0ms slack).
		for _, s := range byCaster[rs.CurCasterID] {
			if float64(s.StartMs) < rs.CurSeamMs && float64(s.EndMs) > rs.CurSeamMs {
				midCutIns++
				break
			}
		}
		// 2. Exact sample-level audio cut-out inside ANY audible segment on outgoing stream (0ms slack).
		for _, s := range byCaster[rs.PrevCasterID] {
			if float64(s.StartMs) < rs.PrevSeamMs && float64(s.EndMs) > rs.PrevSeamMs {
				midCutOuts++
				break
			}
		}
		// 3. Exact 30ms rendered crossfade overlap with ANY audible segment on EITHER side (0ms slack).
		hit := false
		for _, s := range byCaster[rs.PrevCasterID] {
			if float64(s.StartMs) < rs.PrevFadeEndMs && float64(s.EndMs) > rs.PrevFadeStartMs {
				hit = true
				break
			}
		}
		if !hit {
			for _, s := range byCaster[rs.CurCasterID] {
				if float64(s.StartMs) < rs.CurFadeEndMs && float64(s.EndMs) > rs.CurFadeStartMs {
					hit = true
					break
				}
			}
		}
		if hit {
			fadeOverlaps++
		}
	}
	return midCutIns, midCutOuts, fadeOverlaps
}

func matchesCasterIDs(offsets []align.Offset, casters []config.Caster) bool {
	if len(offsets) != len(casters) {
		return false
	}
	for i := range casters {
		if offsets[i].CasterID != casters[i].ID {
			return false
		}
	}
	return true
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readJSON(path string, dst any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
