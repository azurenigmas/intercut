package media

import (
	"bytes"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/azurenigmas/intercut/internal/pip"
)

// Use a red canvas and blue camera to independently measure the decoded
// window. The side mattes of a portrait insert must also replace the red.
func TestReplayPiPFixedWindow(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip(err)
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip(err)
	}
	work := t.TempDir()
	fixture := func(color string) []byte {
		path := filepath.Join(work, color+".ts")
		_, err := replayCommand(t.Context(), ff, "-v", "error", "-f", "lavfi", "-i", "color=c="+color+":s=852x480:r=10:d=1", "-c:v", "libx264", "-threads", "2", "-bf", "0", "-f", "mpegts", path)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	red, blue := fixture("red"), fixture("blue")
	for name, r := range map[string]image.Rectangle{"landscape": image.Rect(0, 336, 256, 480), "narrow": image.Rect(740, 0, 852, 84), "portrait": image.Rect(762, 0, 852, 140)} {
		t.Run(name, func(t *testing.T) {
			input := func(b []byte) ReplayInput { return ReplayInput{TS: bytes.NewReader(b), SpanTicks: 45000} }
			cam := input(blue)
			shot := ReplayShot{Frames: 5, Main: input(red), Camera: &cam, Crop: pip.Crop(r, 852, 480)}
			path := filepath.Join(work, name+".mp4")
			if err := renderReplayShot(t.Context(), ff, probe, work, path, shot, 852, 480, 10); err != nil {
				t.Fatal(err)
			}
			raw, err := replayCommand(t.Context(), ff, "-v", "error", "-i", path, "-frames:v", "1", "-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1")
			if err != nil || len(raw) != 852*480*3 {
				t.Fatalf("decode: %v", err)
			}
			box := image.Rect(650, 10, 842, 118)
			for i := 0; i < len(raw); i += 3 {
				pt := image.Pt(i/3%852, i/3/852)
				if (raw[i] < 128) != pt.In(box) {
					t.Fatalf("unexpected overlay at %v (red=%d)", pt, raw[i])
				}
			}
			if raw[(64*852+746)*3+2] < 180 {
				t.Fatal("missing blue camera")
			}
			if name != "landscape" && raw[(64*852+654)*3+2] > 70 {
				t.Fatal("side matte missing")
			}
		})
	}
}
