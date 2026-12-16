package media

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/azurenigmas/intercut/internal/config"
)

func TestReplayBundleRendersAndPreservesEditableTimeline(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not found")
	}
	work := t.TempDir()
	fixture := func(color string) []byte {
		t.Helper()
		path := filepath.Join(work, color+".ts")
		args := []string{"-v", "error", "-f", "lavfi", "-i", "color=c=" + color + ":s=160x90:r=10:d=3"}
		if color == "red" {
			args = append(args, "-vf", "drawbox=c=black:t=fill:enable='lt(t,1)'")
		}
		args = append(args, "-c:v", "libx264", "-g", "10", "-f", "mpegts", path)
		if _, err := replayCommand(t.Context(), ffmpeg, args...); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	main, overlay := fixture("red"), fixture("blue")
	input := func(data []byte) ReplayInput {
		return ReplayInput{TS: bytes.NewReader(data), SkipTicks: 72000, SpanTicks: 90000}
	}
	blue := input(overlay)
	work = filepath.Join(work, "带 空格")
	pcm := make([]float32, 4*LiveRate)
	for i := 0; i < len(pcm)/2; i++ {
		value := float32(.98 * math.Sin(2*math.Pi*1000*float64(i)/LiveRate))
		pcm[i*2], pcm[i*2+1] = value, value
	}
	err = WriteReplay(t.Context(), ffmpeg, work, ReplayBundle{Height: 90, FPS: 10, TruePeakDB: -3,
		PCM: pcm, Shots: []ReplayShot{
			{Source: "解说 & A", Frames: 10, Main: input(main)},
			{Source: "同场官方流", CameraSource: "解说", Start: 10, Frames: 10, Main: input(main), Camera: &blue,
				Crop: config.CameraCrop{X: .25, Y: .25, Width: .5, Height: .5}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	mp4 := filepath.Join(work, "programme.mp4")
	frames, err := replayCommand(t.Context(), ffprobe, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=nb_frames", "-of", "csv=p=0", mp4)
	if err != nil || strings.TrimSpace(string(frames)) != "20" {
		t.Fatalf("frames = %s, %v", frames, err)
	}
	samples, err := replayCommand(t.Context(), ffprobe, "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=duration_ts", "-of", "csv=p=0", mp4)
	if err != nil || strings.TrimSpace(string(samples)) != "96000" {
		t.Fatalf("samples = %s, %v", samples, err)
	}
	report, err := MeasureLoudness(t.Context(), ffmpeg, mp4, 0, 0)
	if err != nil || report.InputTP > -3 || report.InputTP < -5 {
		t.Fatalf("true peak = %.2f, %v", report.InputTP, err)
	}
	raw, err := replayCommand(t.Context(), ffmpeg, "-v", "error", "-ss", "0.4", "-i", mp4, "-frames:v", "1",
		"-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1")
	if err != nil || len(raw) != 160*90*3 || raw[0] < 200 {
		t.Fatalf("retained TS start offset was lost: %v", err)
	}
	graphic, err := replayCommand(t.Context(), ffmpeg, "-v", "error", "-ss", "1.5", "-i", mp4, "-frames:v", "1", "-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1")
	if err != nil || len(graphic) != 160*90*3 {
		t.Fatalf("cannot decode rendered frame: %v", err)
	}
	inside := (10*160 + 140) * 3
	outside := (60*160 + 60) * 3
	if graphic[inside+2] < 200 || graphic[outside] < 200 {
		t.Fatalf("unexpected PiP colors: %v, %v", graphic[inside:inside+3], graphic[outside:outside+3])
	}
	data, err := os.ReadFile(filepath.Join(work, "premiere.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var timeline struct {
		Version  int              `xml:"version,attr"`
		Sequence premiereSequence `xml:"sequence"`
	}
	if err := xml.Unmarshal(data, &timeline); err != nil {
		t.Fatal(err)
	}
	seq := timeline.Sequence
	if timeline.Version != 5 || seq.Duration != 20 || len(seq.Picture.Clips) != 2 ||
		seq.Picture.Clips[1].Start != 10 || seq.Picture.Clips[1].End != 20 || len(seq.Sound) != 2 ||
		!strings.Contains(seq.Picture.Clips[0].File.Path, "%20") || !strings.HasSuffix(seq.Picture.Clips[0].File.Path, "/media/0001.mp4") {
		t.Fatalf("invalid Premiere timeline: %+v", timeline)
	}
	zipped, err := zip.OpenReader(work + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	defer zipped.Close()
	if len(zipped.File) != 6 {
		t.Fatalf("unexpected ZIP contents: %v", zipped.File)
	}
	for _, f := range zipped.File {
		content, err := fs.ReadFile(zipped, f.Name)
		if err != nil {
			t.Fatal(err)
		}
		disk, err := os.ReadFile(filepath.Join(work, f.Name))
		if err != nil || !bytes.Equal(content, disk) {
			t.Fatalf("ZIP differs from editable directory for %s: %v", f.Name, err)
		}
	}
}
