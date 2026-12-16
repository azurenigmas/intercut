package align

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// KPLAligner reads the KPL top-center match timer using FFmpeg grayscale frame pipes
// and pure-Go template matching, then refines the exact second-tick transition at 15fps.
type KPLAligner struct {
	FFmpegPath  string
	FFprobePath string
	ROI         ROI
	CoarseStep  float64 // Seconds between coarse probes (default 15s)
	RefineFPS   float64 // Frame rate for sub-second tick refinement (default 15fps)
	Workers     int     // Concurrent FFmpeg probe workers (default 4)
}

// NewKPLAligner constructs a KPLAligner with verified KPL defaults.
func NewKPLAligner() (*KPLAligner, error) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, fmt.Errorf("align: ffmpeg not found in PATH: %w", err)
	}
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil, fmt.Errorf("align: ffprobe not found in PATH: %w", err)
	}
	return &KPLAligner{
		FFmpegPath:  ffmpegPath,
		FFprobePath: ffprobePath,
		ROI:         KPLDefaultClockROI,
		CoarseStep:  15.0,
		RefineFPS:   15.0,
		Workers:     4,
	}, nil
}

type clockReading struct {
	videoSec   float64
	matchSec   int
	confidence float64
}

// EstimateOffset measures the absolute match-zero anchor (MatchZeroMs) for one media file.
// Call ComputeRelativeOffsets to populate OffsetMs across a group of casters.
func (a *KPLAligner) EstimateOffset(ctx context.Context, casterID string, mediaPath string) (Offset, error) {
	durSec, err := a.probeDuration(ctx, mediaPath)
	if err != nil {
		return Offset{}, err
	}
	step := a.CoarseStep
	if step <= 0 {
		step = 15.0
	}
	workers := a.Workers
	if workers <= 0 {
		workers = 4
	}

	var timestamps []float64
	for t := 5.0; t < durSec-5.0; t += step {
		timestamps = append(timestamps, t)
	}
	if len(timestamps) == 0 {
		return Offset{}, fmt.Errorf("align: media %s too short (%.2fs)", mediaPath, durSec)
	}

	readings := a.probeTimestamps(ctx, mediaPath, timestamps, workers)
	if len(readings) < 3 {
		return Offset{}, fmt.Errorf("align: insufficient KPL clock readings (%d) in %s", len(readings), mediaPath)
	}

	anchorSec, inliers := ransacClockAnchor(readings, 1.5)
	if len(inliers) < 3 {
		return Offset{}, fmt.Errorf("align: no consistent KPL clock sequence found in %s (inliers=%d)", mediaPath, len(inliers))
	}

	// Refine matchZeroSec to ~33ms precision using 15fps tick transitions at 3 well-spaced inliers.
	refinedAnchorSec := a.refineAnchor(ctx, mediaPath, inliers, anchorSec)

	var confSum float64
	minMatch := inliers[0].matchSec
	maxMatch := inliers[0].matchSec
	for _, r := range inliers {
		confSum += r.confidence
		if r.matchSec < minMatch {
			minMatch = r.matchSec
		}
		if r.matchSec > maxMatch {
			maxMatch = r.matchSec
		}
	}
	mid := inliers[len(inliers)/2]

	return Offset{
		CasterID:     casterID,
		OffsetMs:     0,
		MatchZeroMs:  int64(math.Round(refinedAnchorSec * 1000.0)),
		MatchStartMs: int64(minMatch) * 1000,
		MatchEndMs:   int64(maxMatch) * 1000,
		DurationMs:   int64(math.Round(durSec * 1000.0)),
		Confidence:   confSum / float64(len(inliers)),
		Inliers:      len(inliers),
		MatchClock:   FormatMatchClock(mid.matchSec),
		MeasuredAt:   time.Now(),
	}, nil
}

// ComputeRelativeOffsets sets OffsetMs relative to the earliest-starting (or first) reference caster.
// Positive OffsetMs means a caster's video file is delayed (behind) relative to refIndex.
func ComputeRelativeOffsets(offsets []Offset, refIndex int) []Offset {
	if len(offsets) == 0 {
		return nil
	}
	if refIndex < 0 || refIndex >= len(offsets) {
		refIndex = 0
	}
	refZero := offsets[refIndex].MatchZeroMs
	out := make([]Offset, len(offsets))
	copy(out, offsets)
	for i := range out {
		out[i].OffsetMs = out[i].MatchZeroMs - refZero
	}
	return out
}

// FormatMatchClock formats seconds as MM:SS.
func FormatMatchClock(sec int) string {
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

func (a *KPLAligner) probeDuration(ctx context.Context, mediaPath string) (float64, error) {
	cmd := exec.CommandContext(
		ctx,
		a.FFprobePath,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		mediaPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("align: ffprobe duration failed for %s: %w", mediaPath, err)
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("align: invalid duration %q for %s", string(out), mediaPath)
	}
	return v, nil
}

func (a *KPLAligner) cropScaleFilter() string {
	return fmt.Sprintf(
		"crop=iw*%.4f:ih*%.4f:iw*%.4f:ih*%.4f,scale=%d:%d:flags=bicubic,format=gray",
		a.ROI.W, a.ROI.H, a.ROI.X, a.ROI.Y, normClockWidth, normClockHeight,
	)
}

func (a *KPLAligner) probeTimestamps(ctx context.Context, mediaPath string, timestamps []float64, workers int) []clockReading {
	jobs := make(chan float64, len(timestamps))
	for _, t := range timestamps {
		jobs <- t
	}
	close(jobs)

	var mu sync.Mutex
	var readings []clockReading
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range jobs {
				if ctx.Err() != nil {
					return
				}
				frame, err := a.extractSingleFrame(ctx, mediaPath, t)
				if err != nil {
					continue
				}
				sec, conf, ok := ReadKPLClock(frame, normClockWidth, normClockHeight)
				if ok {
					mu.Lock()
					readings = append(readings, clockReading{
						videoSec:   t,
						matchSec:   sec,
						confidence: conf,
					})
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	sort.Slice(readings, func(i, j int) bool { return readings[i].videoSec < readings[j].videoSec })
	return readings
}

func (a *KPLAligner) extractSingleFrame(ctx context.Context, mediaPath string, tSec float64) ([]byte, error) {
	// Hybrid seek: fast input seek to t-3s, then accurate output seek of 3s.
	fastSeek := math.Max(0, tSec-3.0)
	fineSeek := tSec - fastSeek

	cmd := exec.CommandContext(
		ctx,
		a.FFmpegPath,
		"-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", fastSeek),
		"-i", mediaPath,
		"-ss", fmt.Sprintf("%.3f", fineSeek),
		"-map", "0:v:0",
		"-frames:v", "1",
		"-vf", a.cropScaleFilter(),
		"-f", "rawvideo", "-pix_fmt", "gray",
		"pipe:1",
	)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if stdout.Len() != normClockWidth*normClockHeight {
		return nil, fmt.Errorf("unexpected frame bytes %d", stdout.Len())
	}
	return stdout.Bytes(), nil
}

// ransacClockAnchor finds the dominant anchor = videoSec - matchSec consistent within tolSec.
func ransacClockAnchor(readings []clockReading, tolSec float64) (float64, []clockReading) {
	bestInliers := []clockReading(nil)
	for _, cand := range readings {
		anchor := cand.videoSec - float64(cand.matchSec)
		var group []clockReading
		for _, r := range readings {
			diff := (r.videoSec - float64(r.matchSec)) - anchor
			if math.Abs(diff) <= tolSec {
				group = append(group, r)
			}
		}
		if len(group) > len(bestInliers) {
			bestInliers = group
		}
	}
	if len(bestInliers) == 0 {
		return 0, nil
	}
	anchors := make([]float64, len(bestInliers))
	for i, r := range bestInliers {
		anchors[i] = r.videoSec - float64(r.matchSec)
	}
	sort.Float64s(anchors)
	return anchors[len(anchors)/2], bestInliers
}

// refineAnchor extracts short 15fps windows around up to 3 inliers to pinpoint exact second transitions.
func (a *KPLAligner) refineAnchor(ctx context.Context, mediaPath string, inliers []clockReading, coarseAnchor float64) float64 {
	fps := a.RefineFPS
	if fps <= 0 {
		fps = 15.0
	}
	idxs := []int{len(inliers) / 4, len(inliers) / 2, (3 * len(inliers)) / 4}
	seen := map[int]bool{}
	var estimates []float64

	for _, idx := range idxs {
		if idx < 0 || idx >= len(inliers) || seen[idx] {
			continue
		}
		seen[idx] = true
		center := inliers[idx].videoSec
		winStart := math.Max(0, center-0.6)
		winDur := 2.4
		frames, err := a.extractWindowFrames(ctx, mediaPath, winStart, winDur, fps)
		if err != nil || len(frames) < 6 {
			continue
		}
		type dec struct {
			idx int
			sec int
		}
		var seq []dec
		for i, f := range frames {
			sec, _, ok := ReadKPLClock(f, normClockWidth, normClockHeight)
			if !ok {
				continue
			}
			// Keep only readings close to coarseAnchor.
			tFrame := winStart + float64(i)/fps
			if math.Abs((tFrame-float64(sec))-coarseAnchor) <= 1.5 {
				seq = append(seq, dec{idx: i, sec: sec})
			}
		}
		// Find clean transitions S -> S+1 supported by >=2 frames on each side.
		for k := 1; k < len(seq)-2; k++ {
			if seq[k-1].sec == seq[k].sec && seq[k+1].sec == seq[k].sec+1 && seq[k+2].sec == seq[k+1].sec {
				if seq[k+1].idx-seq[k].idx <= 2 {
					midIdx := 0.5 * float64(seq[k].idx+seq[k+1].idx)
					tickVideoSec := winStart + midIdx/fps
					estimates = append(estimates, tickVideoSec-float64(seq[k+1].sec))
				}
			}
		}
	}

	if len(estimates) == 0 {
		return coarseAnchor
	}
	sort.Float64s(estimates)
	return estimates[len(estimates)/2]
}

func (a *KPLAligner) extractWindowFrames(ctx context.Context, mediaPath string, startSec, durSec, fps float64) ([][]byte, error) {
	fastSeek := math.Max(0, startSec-3.0)
	fineSeek := startSec - fastSeek

	vf := fmt.Sprintf("fps=%.3f,%s", fps, a.cropScaleFilter())
	cmd := exec.CommandContext(
		ctx,
		a.FFmpegPath,
		"-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", fastSeek),
		"-i", mediaPath,
		"-ss", fmt.Sprintf("%.3f", fineSeek),
		"-t", fmt.Sprintf("%.3f", durSec),
		"-map", "0:v:0",
		"-vf", vf,
		"-f", "rawvideo", "-pix_fmt", "gray",
		"pipe:1",
	)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	frameSize := normClockWidth * normClockHeight
	raw := stdout.Bytes()
	n := len(raw) / frameSize
	frames := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		frames = append(frames, raw[i*frameSize:(i+1)*frameSize])
	}
	return frames, nil
}
