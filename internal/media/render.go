package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/azurenigmas/intercut/internal/director"
)

// LoudnessReport summarizes EBU R128 integrated loudness and true peak measurements.
type LoudnessReport struct {
	InputI   float64 `json:"input_i"`
	InputTP  float64 `json:"input_tp"`
	InputLRA float64 `json:"input_lra"`
}

// RenderOptions configures Stage-0 offline EDL video rendering.
type RenderOptions struct {
	FFmpegPath         string
	Encoder            string            // e.g. "h264_amf" or "libx264"
	Sources            map[string]string // CasterID -> media file path
	CasterNames        map[string]string // CasterID -> display name (optional)
	OutputPath         string
	WorkDir            string
	OutputWidth        int     // Default 854 (16:9 for 480p) or derived from OutputHeight
	OutputHeight       int     // Default 480 or 1080
	OutputFPS          int     // Default 30 or 60
	TargetLUFS         float64 // Default -14.0
	TruePeakDB         float64 // Default -1.0
	CrossfadeMs        int     // Equal-power crossfade at cut seams (default 30ms for lookahead, 15ms for loudnorm)
	Workers            int     // Parallel segment renderers (default 3)
	KeepTemp           bool
	UseLookaheadMaster bool // Pure-Go non-causal lookahead master with J/L-cuts
	FFmpegLoudnorm     bool // Force FFmpeg single-pass loudnorm
}

var loudnormJSONRe = regexp.MustCompile(`(?s)\{[^{}]*"input_i"[^{}]*\}`)

// MeasureLoudness measures integrated loudness (LUFS) and true peak (dBTP) over [startSec, startSec+durSec].
// If durSec <= 0, measures the entire file.
func MeasureLoudness(ctx context.Context, ffmpegPath, mediaPath string, startSec, durSec float64) (LoudnessReport, error) {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "info"}
	if startSec > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startSec))
	}
	args = append(args, "-i", mediaPath)
	if durSec > 0 {
		args = append(args, "-t", fmt.Sprintf("%.3f", durSec))
	}
	args = append(args,
		"-map", "0:a:0",
		"-af", "loudnorm=I=-14:TP=-1:LRA=7:print_format=json",
		"-f", "null", "-",
	)

	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return LoudnessReport{}, fmt.Errorf("media: loudness probe failed for %s: %w", mediaPath, err)
	}

	m := loudnormJSONRe.FindString(stderr.String())
	if m == "" {
		return LoudnessReport{}, fmt.Errorf("media: loudnorm json not found in ffmpeg output for %s", mediaPath)
	}
	var raw struct {
		InputI   string `json:"input_i"`
		InputTP  string `json:"input_tp"`
		InputLRA string `json:"input_lra"`
	}
	if err := json.Unmarshal([]byte(m), &raw); err != nil {
		return LoudnessReport{}, fmt.Errorf("media: parse loudnorm json: %w", err)
	}
	inI, err1 := strconv.ParseFloat(raw.InputI, 64)
	inTP, err2 := strconv.ParseFloat(raw.InputTP, 64)
	inLRA, _ := strconv.ParseFloat(raw.InputLRA, 64)
	if err1 != nil || err2 != nil {
		return LoudnessReport{}, fmt.Errorf("media: invalid loudnorm values (%q, %q)", raw.InputI, raw.InputTP)
	}
	return LoudnessReport{
		InputI:   inI,
		InputTP:  inTP,
		InputLRA: inLRA,
	}, nil
}

// measureLoudnessFn allows unit tests to inject deterministic loudness readings
// to verify RenderPlan's strict TruePeakDB enforcement gate without weakening production checks.
var measureLoudnessFn = MeasureLoudness

// RenderPlan executes a two-stage broadcast render of an EDL Plan:
//  1. Pre-measures each caster's baseline LUFS so cut seams arrive at matched levels.
//  2. Renders each cut in parallel into uniform MPEG-TS clips (hardware H.264 + 48kHz stereo PCM/AAC + micro edge fades).
//  3. Stream-copies video via concat demuxer and runs one continuous broadcast audio master pass (-14 LUFS / -1 dBTP).
func RenderPlan(ctx context.Context, plan director.Plan, opt RenderOptions) (LoudnessReport, error) {
	if len(plan.Cuts) == 0 {
		return LoudnessReport{}, fmt.Errorf("media: empty EDL plan")
	}
	if opt.FFmpegPath == "" {
		caps, err := DetectCapabilities(ctx)
		if err != nil {
			return LoudnessReport{}, err
		}
		opt.FFmpegPath = caps.FFmpegPath
		if opt.Encoder == "" {
			opt.Encoder = caps.PreferredEnc
		}
	}
	if opt.Encoder == "" {
		opt.Encoder = "libx264"
	}
	if opt.OutputHeight <= 0 {
		opt.OutputHeight = 480
	}
	if opt.OutputWidth <= 0 {
		w := int(math.Round(float64(opt.OutputHeight) * 16.0 / 9.0))
		if w%2 == 1 {
			w++
		}
		opt.OutputWidth = w
	}
	if opt.OutputFPS <= 0 {
		opt.OutputFPS = 30
	}
	if opt.TargetLUFS == 0 {
		opt.TargetLUFS = -14.0
	}
	if opt.TruePeakDB == 0 {
		opt.TruePeakDB = -1.0
	}
	if opt.CrossfadeMs <= 0 {
		if opt.FFmpegLoudnorm {
			opt.CrossfadeMs = 15
		} else {
			opt.CrossfadeMs = 30
		}
	}
	useLookahead := !opt.FFmpegLoudnorm
	if opt.Workers <= 0 {
		opt.Workers = 3
	}
	if opt.WorkDir == "" {
		opt.WorkDir = filepath.FromSlash("data/work/render")
	}
	if err := os.MkdirAll(opt.WorkDir, 0o755); err != nil {
		return LoudnessReport{}, err
	}
	if err := os.MkdirAll(filepath.Dir(opt.OutputPath), 0o755); err != nil {
		return LoudnessReport{}, err
	}

	// Step 1: Measure per-caster baseline loudness over a 90s match window to pre-level cut seams.
	casterGainDB := measureCasterPreGains(ctx, plan, opt)

	// Step 2: Render individual cuts in parallel using shared absolute-boundary frame spans
	// so video and audio have zero cumulative rounding drift across long multi-cut EDLs.
	spans, _ := computeCutFrameSpans(plan.Cuts, opt.OutputFPS)
	clipPaths := make([]string, len(plan.Cuts))
	type cutJob struct {
		idx        int
		cut        director.Cut
		frameCount int
	}
	jobs := make(chan cutJob, len(plan.Cuts))
	for i, c := range plan.Cuts {
		jobs <- cutJob{idx: i, cut: c, frameCount: spans[i].frameCount}
	}
	close(jobs)

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	for w := 0; w < opt.Workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				errMu.Lock()
				failed := firstErr != nil
				errMu.Unlock()
				if failed || ctx.Err() != nil {
					return
				}
				src, ok := opt.Sources[j.cut.CasterID]
				if !ok || src == "" {
					errMu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("media: missing source path for caster %q", j.cut.CasterID)
					}
					errMu.Unlock()
					return
				}
				clipPath := filepath.Join(opt.WorkDir, fmt.Sprintf("cut_%04d_%s.mkv", j.idx, j.cut.CasterID))
				if err := renderSingleCut(ctx, opt, src, clipPath, j.cut, casterGainDB[j.cut.CasterID], j.frameCount, useLookahead); err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("media: render cut %d (%s): %w", j.idx, j.cut.CasterID, err)
					}
					errMu.Unlock()
					return
				}
				clipPaths[j.idx] = clipPath
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return LoudnessReport{}, firstErr
	}

	// Step 3: Write FFmpeg concat list and mux final MP4.
	concatPath := filepath.Join(opt.WorkDir, "concat.txt")
	var cb strings.Builder
	for i, p := range clipPaths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return LoudnessReport{}, err
		}
		escaped := strings.ReplaceAll(filepath.ToSlash(abs), "'", "'\\''")
		// Avoid accumulating the MKV time base's millisecond rounding at each seam.
		fmt.Fprintf(&cb, "file '%s'\nduration %.9f\n", escaped, float64(spans[i].frameCount)/float64(opt.OutputFPS))
	}
	if err := os.WriteFile(concatPath, []byte(cb.String()), 0o644); err != nil {
		return LoudnessReport{}, err
	}

	var (
		masterWAVPath string
		cmd           *exec.Cmd
	)
	if useLookahead {
		masterWAVPath = filepath.Join(opt.WorkDir, "master_audio.wav")
		mCfg := DefaultLookaheadMasterConfig()
		mCfg.TargetLUFS = opt.TargetLUFS
		mCfg.TruePeakDB = opt.TruePeakDB
		mCfg.CrossfadeMs = opt.CrossfadeMs
		if _, err := AssembleMasterWAV(
			ctx,
			opt.FFmpegPath,
			plan,
			opt.Sources,
			casterGainDB,
			opt.OutputFPS,
			masterWAVPath,
			mCfg,
			opt.Workers,
		); err != nil {
			return LoudnessReport{}, fmt.Errorf("media: assemble lookahead audio master: %w", err)
		}
		cmd = exec.CommandContext(
			ctx,
			opt.FFmpegPath,
			"-hide_banner", "-loglevel", "error", "-y",
			"-f", "concat", "-safe", "0", "-i", concatPath,
			"-i", masterWAVPath,
			"-map", "0:v:0", "-map", "1:a:0",
			"-c:v", "copy", "-video_track_timescale", strconv.Itoa(opt.OutputFPS),
			"-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2",
			"-movflags", "+faststart",
			opt.OutputPath,
		)
	} else {
		audioMaster := AudioNormalizeFilter(opt.TargetLUFS, opt.TruePeakDB)
		cmd = exec.CommandContext(
			ctx,
			opt.FFmpegPath,
			"-hide_banner", "-loglevel", "error", "-y",
			"-f", "concat", "-safe", "0", "-i", concatPath,
			"-c:v", "copy", "-video_track_timescale", strconv.Itoa(opt.OutputFPS),
			"-af", audioMaster,
			"-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2",
			"-movflags", "+faststart",
			opt.OutputPath,
		)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return LoudnessReport{}, fmt.Errorf("media: final concat/master failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	if !opt.KeepTemp {
		for _, p := range clipPaths {
			_ = os.Remove(p)
		}
		_ = os.Remove(concatPath)
		if masterWAVPath != "" {
			_ = os.Remove(masterWAVPath)
		}
	}

	// Step 4: Verify final rendered file loudness & true peak with independent FFmpeg ebur128.
	// Enforce the exact TruePeakDB hard ceiling (zero +0.05 dB slack): if lossy AAC overshoot
	// causes InputTP > TruePeakDB, re-mux with protective attenuation and fail hard if still > TruePeakDB.
	rep, err := measureLoudnessFn(ctx, opt.FFmpegPath, opt.OutputPath, 0, 0)
	if err != nil {
		return LoudnessReport{}, err
	}
	if rep.InputTP > opt.TruePeakDB {
		excessDB := (rep.InputTP - opt.TruePeakDB) + 0.50
		limitLin := math.Pow(10.0, (opt.TruePeakDB-0.50)/20.0)
		if limitLin < 0.0625 {
			limitLin = 0.0625
		}
		if limitLin > 1.0 {
			limitLin = 1.0
		}
		tmpSafe := opt.OutputPath + ".tpfix.mp4"
		fixAF := fmt.Sprintf("volume=-%.2fdB,alimiter=limit=%.4f:attack=2:release=40:level=disabled", excessDB, limitLin)
		fixCmd := exec.CommandContext(
			ctx,
			opt.FFmpegPath,
			"-hide_banner", "-loglevel", "error", "-y",
			"-i", opt.OutputPath,
			"-c:v", "copy", "-video_track_timescale", strconv.Itoa(opt.OutputFPS),
			"-af", fixAF,
			"-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2",
			"-movflags", "+faststart",
			tmpSafe,
		)
		var fixErr bytes.Buffer
		fixCmd.Stderr = &fixErr
		if err := fixCmd.Run(); err != nil {
			_ = os.Remove(tmpSafe)
			return rep, fmt.Errorf("media: true-peak protection pass failed (was %.2f dBTP > %.2f dBTP): %w (%s)",
				rep.InputTP, opt.TruePeakDB, err, strings.TrimSpace(fixErr.String()))
		}
		if err := os.Rename(tmpSafe, opt.OutputPath); err != nil {
			_ = os.Remove(tmpSafe)
			return rep, err
		}
		rep, err = measureLoudnessFn(ctx, opt.FFmpegPath, opt.OutputPath, 0, 0)
		if err != nil {
			return LoudnessReport{}, err
		}
		if rep.InputTP > opt.TruePeakDB {
			return rep, fmt.Errorf("media: output true peak %.2f dBTP still exceeded strict ceiling %.2f dBTP",
				rep.InputTP, opt.TruePeakDB)
		}
	}
	return rep, nil
}

func measureCasterPreGains(ctx context.Context, plan director.Plan, opt RenderOptions) map[string]float64 {
	// Find a representative source timestamp per caster from the plan.
	sampleStart := map[string]float64{}
	for _, c := range plan.Cuts {
		if _, ok := sampleStart[c.CasterID]; !ok {
			sampleStart[c.CasterID] = float64(c.SourceIn) / 1000.0
		}
	}
	gains := make(map[string]float64, len(sampleStart))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for id, stSec := range sampleStart {
		src := opt.Sources[id]
		if src == "" {
			continue
		}
		wg.Add(1)
		go func(casterID, path string, start float64) {
			defer wg.Done()
			rep, err := MeasureLoudness(ctx, opt.FFmpegPath, path, start, 90.0)
			gain := 0.0
			if err == nil && rep.InputI > -50 && rep.InputI < -3 {
				gain = opt.TargetLUFS - rep.InputI
				if gain > 12.0 {
					gain = 12.0
				}
				if gain < -12.0 {
					gain = -12.0
				}
			}
			mu.Lock()
			gains[casterID] = gain
			mu.Unlock()
		}(id, src, stSec)
	}
	wg.Wait()
	return gains
}

func renderSingleCut(ctx context.Context, opt RenderOptions, srcPath, outMKV string, cut director.Cut, preGainDB float64, frameCount int, videoOnly bool) error {
	srcInSec := float64(cut.SourceIn) / 1000.0
	rawDurSec := float64(cut.SourceOut-cut.SourceIn) / 1000.0
	if rawDurSec <= 0.05 {
		return fmt.Errorf("cut duration too short: %.3fs", rawDurSec)
	}

	if frameCount < 2 {
		frameCount = 2
	}
	exactDurSec := float64(frameCount) / float64(opt.OutputFPS)

	vf := fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,setsar=1,fps=%d,format=yuv420p,setpts=PTS-STARTPTS",
		opt.OutputWidth, opt.OutputHeight, opt.OutputWidth, opt.OutputHeight, opt.OutputFPS)

	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-ss", fmt.Sprintf("%.6f", srcInSec),
		"-i", srcPath,
		"-map", "0:v:0",
	}
	if videoOnly {
		args = append(args, "-an")
	} else {
		fadeSec := float64(opt.CrossfadeMs) / 1000.0
		if fadeSec*2.5 > exactDurSec {
			fadeSec = exactDurSec * 0.15
		}
		fadeOutStart := math.Max(0, exactDurSec-fadeSec)
		// Use input -ss (no output -ss) + asetpts=PTS-STARTPTS + exact atrim/apad before afade
		// so fade-in/fade-out always land on [0, exactDurSec] and never mute the tail of a cut.
		af := fmt.Sprintf("aresample=48000,asetpts=PTS-STARTPTS,atrim=0:%.6f,apad=whole_dur=%.6f,asetpts=PTS-STARTPTS,volume=%.2fdB,afade=t=in:st=0:d=%.4f,afade=t=out:st=%.6f:d=%.4f",
			exactDurSec, exactDurSec, preGainDB, fadeSec, fadeOutStart, fadeSec)
		args = append(args, "-map", "0:a:0", "-af", af)
	}
	args = append(args,
		"-frames:v", strconv.Itoa(frameCount),
		"-vf", vf,
		"-c:v", opt.Encoder,
	)
	args = append(args, encoderQualityArgs(opt.Encoder, opt.OutputFPS)...)
	if !videoOnly {
		args = append(args, "-c:a", "pcm_s16le", "-ar", "48000", "-ac", "2")
	}
	args = append(args,
		"-f", "matroska",
		outMKV,
	)

	cmd := exec.CommandContext(ctx, opt.FFmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func encoderQualityArgs(enc string, fps int) []string {
	gop := strconv.Itoa(fps * 2)
	switch enc {
	case "h264_amf":
		return []string{"-usage", "transcoding", "-quality", "balanced", "-rc", "vbr_latency", "-b:v", "2800k", "-maxrate", "4000k", "-g", gop}
	case "h264_nvenc":
		return []string{"-preset", "p4", "-rc", "vbr", "-cq", "21", "-b:v", "2800k", "-maxrate", "4000k", "-g", gop}
	case "h264_qsv":
		return []string{"-preset", "medium", "-global_quality", "22", "-g", gop}
	case "h264_mf":
		return []string{"-b:v", "2800k", "-g", gop}
	default:
		return []string{"-preset", "veryfast", "-crf", "20", "-g", gop}
	}
}
