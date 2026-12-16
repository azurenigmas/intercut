package content

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDetectorHysteresis(t *testing.T) {
	var d Detector
	for _, step := range []struct {
		second int
		score  float64
		want   Kind
	}{
		{0, .99, Unknown}, {0, .99, Unknown}, {1, .79, Unknown}, {2, .95, Unknown}, {3, .81, Match},
		{4, 0, Match}, {5, .70, Match}, {6, .67, Match}, {7, .2, Match}, {8, .1, NonMatch},
		{9, .99, NonMatch}, {10, .79, NonMatch}, {12, .99, NonMatch}, {17, .99, Match}, {30, .99, Unknown},
	} {
		if got := d.Observe(time.Duration(step.second)*time.Second, Evidence{Score: step.score}); got != step.want {
			t.Fatalf("at %d got %s want %s", step.second, got, step.want)
		}
	}
}

func patterned() []byte {
	y := make([]byte, Width*Height)
	random := rand.New(rand.NewSource(21))
	for i := range y {
		y[i] = byte(24 + random.Intn(161))
	}
	return y
}

func TestRejectPersonalGameAndDesktop(t *testing.T) {
	// Retain the minimap area and VS graphic but remove broadcast side
	// ornaments. A title, a timer or a single logo must not grant entry.
	game := patterned()
	p := bank["versus"]
	for row := range p.h {
		i := (p.y+row)*Width + p.x
		copy(game[i:i+p.w], p.values[row*p.w:])
	}
	desktop := patterned()
	for i := range desktop {
		if i%Width > 60 && i%Width < 350 && i/Width > 30 && i/Width < 210 {
			desktop[i] = 240
		}
	}
	for name, y := range map[string][]byte{"self": game, "desktop": desktop, "black": make([]byte, Width*Height), "malformed": nil} {
		e := Inspect(y)
		if e.Score >= Hold {
			t.Fatalf("%s: %+v", name, e)
		}
		var d Detector
		d.Observe(0, e)
		if d.Observe(2*time.Second, e) != NonMatch {
			t.Fatal(name)
		}
	}
}

func TestOfficialPictureNeedsBothHalves(t *testing.T) {
	var a, b Signature
	for i := range a {
		a[i] = byte(i * 37)
		b[i] = a[i]/2 + 20
	}
	if a.Similarity(&b) < .99 {
		t.Fatal("contrast change")
	}
	clear(b[:len(b)/2])
	if a.Similarity(&b) != 0 {
		t.Fatal("half-screen match")
	}
}

func TestHeldOutKPL(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("requires local KPL recordings")
	}
	paths, _ := filepath.Glob("../../data/samples/*二路*.mp4")
	if len(paths) != 4 {
		t.Fatal("missing co-stream recordings")
	}
	for _, path := range paths {
		for _, sample := range []struct{ at, feature string }{{"255", "draft"}, {"660", "scoreboard"}, {"1750", "review"}, {"1860", "replay"}} {
			y, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-ss", sample.at, "-i", path, "-an", "-vf", "scale=426:240:flags=area,format=gray", "-frames:v", "1", "-threads:v", "1", "-f", "rawvideo", "pipe:1").Output()
			if err != nil {
				t.Fatal(err)
			}
			e := Inspect(y)
			t.Log(filepath.Base(path), sample.at, e)
			if (e.Feature != sample.feature && !(sample.feature == "scoreboard" && e.Feature == "player-view")) || e.Score < Enter {
				t.Errorf("want %s, got %+v", sample.feature, e)
			}
			if sample.feature == "scoreboard" {
				// Same game texture without official broadcast graphics.
				clear(y[:Width*22])
				if e := Inspect(y); e.Score >= Hold {
					t.Fatalf("stripped HUD %+v", e)
				}
			}
		}
	}
}

func BenchmarkInspect(b *testing.B) {
	y := patterned()
	b.ReportAllocs()
	for b.Loop() {
		Inspect(y)
	}
}
