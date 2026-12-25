package media

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/pip"
	"github.com/azurenigmas/intercut/internal/platform"
)

type ReplayInput struct {
	TS        io.Reader
	SkipTicks int64
	SpanTicks int64
}

type ReplayShot struct {
	Source       string            `json:"source"`
	CameraSource string            `json:"camera_source,omitempty"`
	Start        int64             `json:"start_frame"`
	Frames       int64             `json:"frames"`
	Main         ReplayInput       `json:"-"`
	Camera       *ReplayInput      `json:"-"`
	Crop         config.CameraCrop `json:"-"`
}

type ReplayBundle struct {
	FPS        int
	Height     int
	TruePeakDB float64
	PCM        []float32
	Shots      []ReplayShot
	// Meta and Markers are only set for an explicitly authorized highlight
	// export. Normal replay exports keep them nil and the manifest/XML only
	// carry their original fields.
	Meta    *ReplayExportMeta
	Markers []ReplayMarker
	// Authorize is consulted before encoding and again immediately before
	// publication. A non-nil error aborts the export without touching the
	// destination paths or leaving a published directory behind.
	Authorize func() error
}

// replayRename is a test seam for the two-step publication (directory then
// archive) so the rollback path can be exercised deterministically.
var replayRename = os.Rename

// CheckReplayDestination verifies that neither the output directory nor its
// ZIP archive exists. It is exported so callers can fail fast on a conflict
// before snapshotting or encoding anything.
func CheckReplayDestination(directory string) error {
	if directory == "" {
		return errors.New("empty replay destination")
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	for _, path := range []string{directory, directory + ".zip"} {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("replay destination already exists: %s", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// WriteReplay renders frame-exact, ordered MP4 shots and muxes the same shots
// with the programme WAV. It publishes a matching ZIP alongside the directory.
func WriteReplay(ctx context.Context, ffmpeg, directory string, b ReplayBundle) error {
	if directory == "" || b.FPS < 1 || b.FPS > 120 || b.Height < 16 || b.Height > 2160 || len(b.Shots) == 0 {
		return errors.New("invalid replay output settings")
	}
	var frames int64
	for _, shot := range b.Shots {
		if shot.Start != frames || shot.Frames < 1 || shot.Main.TS == nil || shot.Main.SkipTicks < 0 || shot.Main.SpanTicks <= 0 ||
			shot.Camera != nil && (shot.Camera.TS == nil || shot.Camera.SkipTicks < 0 || shot.Camera.SpanTicks <= 0 || !shot.Crop.Valid()) {
			return fmt.Errorf("invalid replay shot at frame %d", frames)
		}
		frames += shot.Frames
	}
	span := frames * LiveRate / int64(b.FPS)
	if span*2 != int64(len(b.PCM)) {
		return errors.New("replay audio length does not match the timeline")
	}
	markers, err := normalizeReplayMarkers(b.Meta, b.Markers, frames, span)
	if err != nil {
		return err
	}
	directory, err = filepath.Abs(directory)
	if err != nil {
		return err
	}
	if err := CheckReplayDestination(directory); err != nil {
		return err
	}
	if b.Authorize != nil {
		if err := b.Authorize(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(directory), 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(directory), ".intercut-replay-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	output := filepath.Join(stage, "output")
	if err := os.MkdirAll(filepath.Join(output, "media"), 0o755); err != nil {
		return err
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return err
	}
	height := b.Height &^ 1
	width := (height * 16 / 9) &^ 1
	var concat strings.Builder
	type item struct {
		File string `json:"file"`
		ReplayShot
	}
	items := make([]item, 0, len(b.Shots))
	for i, shot := range b.Shots {
		name := fmt.Sprintf("media/%04d.mp4", i+1)
		if err := renderReplayShot(ctx, ffmpeg, ffprobe, stage, filepath.Join(output, name), shot, width, height, b.FPS); err != nil {
			return fmt.Errorf("replay shot %d (%s): %w", i+1, shot.Source, err)
		}
		items = append(items, item{File: name, ReplayShot: shot})
		fmt.Fprintf(&concat, "file '%s'\nduration %.9f\n", name, float64(shot.Frames)/float64(b.FPS))
	}
	manifest, err := json.MarshalIndent(struct {
		FPS        int               `json:"fps"`
		Frames     int64             `json:"frames"`
		Audio      string            `json:"audio"`
		Shots      []item            `json:"shots"`
		ExportMeta *ReplayExportMeta `json:"export_meta,omitempty"`
		Markers    []ReplayMarker    `json:"markers,omitempty"`
	}{b.FPS, frames, "programme.wav", items, b.Meta, markers}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(output, "timeline.json"), append(manifest, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(output, "concat.txt"), []byte(concat.String()), 0o644); err != nil {
		return err
	}
	if err := writeWAV16Stereo(filepath.Join(output, "programme.wav"), LiveRate, b.PCM); err != nil {
		return err
	}
	if err := muxReplay(ctx, ffmpeg, output, b.TruePeakDB); err != nil {
		return err
	}
	muxed, err := replayCommand(ctx, ffprobe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=nb_frames",
		"-of", "csv=p=0", filepath.Join(output, "programme.mp4"))
	if err != nil || strings.TrimSpace(string(muxed)) != strconv.FormatInt(frames, 10) {
		return fmt.Errorf("replay video frame check: got %q, want %d (probe error: %v)", strings.TrimSpace(string(muxed)), frames, err)
	}
	if err := os.Remove(filepath.Join(output, "concat.txt")); err != nil {
		return err
	}
	if err := writePremiereXML(filepath.Join(output, "premiere.xml"), directory, b.Shots, width, height, b.FPS, frames, markers); err != nil {
		return err
	}
	archive := filepath.Join(stage, "output.zip")
	if err := zipReplay(ctx, output, archive); err != nil {
		return err
	}
	return finishReplay(ctx, directory, output, archive, b.Authorize)
}

// finishReplay publishes the staged directory and then its archive. The two
// renames cannot be committed atomically; if the second step fails, the newly
// published directory is rolled back without touching any pre-existing file.
func finishReplay(ctx context.Context, directory, output, archive string, authorize func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if authorize != nil {
		if err := authorize(); err != nil {
			return err
		}
	}
	if err := CheckReplayDestination(directory); err != nil {
		return err
	}
	if err := replayRename(output, directory); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return rollbackReplay(directory, output, err)
	}
	// Re-check the archive target after publishing the directory: another
	// writer could have created it between the two steps.
	if _, err := os.Lstat(directory + ".zip"); err == nil {
		return rollbackReplay(directory, output, fmt.Errorf("replay destination already exists: %s.zip", directory))
	} else if !errors.Is(err, os.ErrNotExist) {
		return rollbackReplay(directory, output, err)
	}
	if err := replayRename(archive, directory+".zip"); err != nil {
		return rollbackReplay(directory, output, err)
	}
	return nil
}

func rollbackReplay(directory, restore string, cause error) error {
	if err := replayRename(directory, restore); err != nil {
		return fmt.Errorf("replay archive publishing failed: %w; rollback failed, partial export remains at %s: %v", cause, directory, err)
	}
	return fmt.Errorf("replay archive publishing failed: %w; published directory rolled back", cause)
}

func muxReplay(ctx context.Context, ffmpeg, directory string, ceiling float64) error {
	if ceiling == 0 {
		ceiling = DefaultLookaheadMasterConfig().TruePeakDB
	}
	if math.IsNaN(ceiling) || ceiling > 0 || ceiling < -20 {
		return fmt.Errorf("invalid replay true-peak ceiling %.2f dBTP", ceiling)
	}
	output := filepath.Join(directory, "programme.mp4")
	wav := filepath.Join(directory, "programme.wav")
	concat := filepath.Join(directory, "concat.txt")
	var gainDB float64
	for range 3 {
		_, err := replayCommand(ctx, ffmpeg, "-v", "error", "-nostdin", "-y", "-f", "concat", "-safe", "1",
			"-i", concat, "-i", wav, "-map", "0:v:0", "-map", "1:a:0", "-c:v", "copy",
			"-af", fmt.Sprintf("volume=%.3fdB", gainDB), "-c:a", "aac", "-b:a", "192k",
			"-movie_timescale", strconv.Itoa(LiveRate), "-movflags", "+faststart", output)
		if err != nil {
			return err
		}
		report, err := MeasureLoudness(ctx, ffmpeg, output, 0, 0)
		if err != nil {
			return err
		}
		if report.InputTP <= ceiling {
			return nil
		}
		// Try again from the untouched PCM master. AAC can overshoot the
		// PCM peak, so measure the encoded file before publishing it.
		gainDB -= report.InputTP - ceiling + 0.35
	}
	return fmt.Errorf("replay AAC exceeded %.2f dBTP after peak protection", ceiling)
}

func renderReplayShot(ctx context.Context, ffmpeg, ffprobe, work, output string, shot ReplayShot, width, height, fps int) error {
	args := []string{"-v", "error", "-nostdin", "-copyts", "-filter_complex_threads", "1"}
	var filters []string
	inputs := []ReplayInput{shot.Main}
	target := pip.Target(width, height)
	if shot.Camera != nil {
		if target.Empty() {
			return errors.New("replay frame too small for camera")
		}
		inputs = append(inputs, *shot.Camera)
	}
	for i, in := range inputs {
		path := filepath.Join(work, fmt.Sprintf("source-%d.ts", i))
		if err := writeReplayInput(ctx, path, in.TS); err != nil {
			return err
		}
		first, err := replayCommand(ctx, ffprobe, "-v", "error", "-select_streams", "v:0", "-read_intervals", "%+1", "-show_entries", "packet=pts", "-of", "csv=p=0", path)
		if err != nil {
			return err
		}
		field, _, _ := strings.Cut(string(first), "\n")
		field, _, _ = strings.Cut(field, ",")
		pts, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
		if err != nil {
			return fmt.Errorf("invalid first video timestamp: %w", err)
		}
		args = append(args, "-threads", "2", "-i", path)
		// Keep the source's retained PTS and normalize only after frame trim.
		step := float64(shot.Frames) * 90000 / (float64(fps) * float64(in.SpanTicks))
		chain := fmt.Sprintf("[%d:v]settb=1/90000,trim=start_pts=%d,setpts=(PTS-STARTPTS)*%.12f,", i, pts+in.SkipTicks, step)
		if i == 0 {
			chain += fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,", width, height, width, height)
		} else {
			c := shot.Crop
			// Round normalized coordinates back to source pixels before
			// chroma alignment. Truncating a decimal can lose a whole pair.
			chain += fmt.Sprintf("crop='max(2,round(iw*%.12f))':'max(2,round(ih*%.12f))':'round(iw*%.12f)':'round(ih*%.12f)',", c.Width, c.Height, c.X, c.Y)
			chain += fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,", target.Dx(), target.Dy(), target.Dx(), target.Dy())
		}
		chain += fmt.Sprintf("setsar=1,fps=%d,tpad=stop_mode=clone:stop_duration=1,format=yuv420p[v%d]", fps, i)
		filters = append(filters, chain)
	}
	video := "[v0]"
	if shot.Camera != nil {
		filters = append(filters, fmt.Sprintf("[v0][v1]overlay=x=%d:y=%d[out]", target.Min.X, target.Min.Y))
		video = "[out]"
	}
	args = append(args, "-filter_complex", strings.Join(filters, ";"), "-map", video, "-an",
		"-frames:v", strconv.FormatInt(shot.Frames, 10), "-c:v", "libx264", "-threads:v", "4")
	args = append(args, encoderQualityArgs("libx264", fps)...)
	args = append(args, "-video_track_timescale", strconv.Itoa(fps*1000), "-movflags", "+faststart", output)
	_, err := replayCommand(ctx, ffmpeg, args...)
	return err
}

func replayCommand(ctx context.Context, executable string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	platform.HideWindow(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(executable), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func writeReplayInput(ctx context.Context, path string, input io.Reader) error {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, replayRead{ctx, input})
	return errors.Join(copyErr, out.Close())
}

type replayRead struct {
	ctx context.Context
	in  io.Reader
}

func (r replayRead) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(p)
}

func zipReplay(ctx context.Context, directory, path string) error {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(out)
	walkErr := filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		// MP4 is already compressed. Store each entry so packaging won't
		// compete with the playback workers for encoding resources.
		item, err := archive.CreateHeader(&zip.FileHeader{Name: filepath.ToSlash(relative), Method: zip.Store})
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(item, replayRead{ctx, in})
		return errors.Join(err, in.Close())
	})
	return errors.Join(walkErr, archive.Close(), out.Close())
}
