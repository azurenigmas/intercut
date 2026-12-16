package align

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLiveClockNormalizesNativeKPLFrame(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("set INTERCUT_RUN_SAMPLES=1 for KPL fixtures")
	}
	t.Chdir("../..")
	paths, err := filepath.Glob("data/samples/*时间*.mp4")
	if err != nil || len(paths) != 1 {
		t.Fatalf("%v %v", paths, err)
	}
	const width, height = 852, 480
	frame, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-ss", "610.5", "-i", paths[0], "-map", "0:V:0", "-an", "-frames:v", "1", "-threads:v", "1", "-pix_fmt", "nv12", "-f", "rawvideo", "pipe:1").Output()
	if err != nil || len(frame) != width*height*3/2 {
		t.Fatalf("%v (%d bytes)", err, len(frame))
	}
	sec, conf, ok := ReadLiveKPLClock(frame[:width*height], width, height, width, false)
	if !ok || sec < 47 || sec > 53 {
		t.Fatalf("timer %d confidence %.3f recognized %v", sec, conf, ok)
	}
}
