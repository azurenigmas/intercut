package live

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/kpl"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

func roomSource(official bool) *source {
	src := &source{profile: config.Caster{ID: "candidate", IsOfficial: official}}
	src.input.Store(&lane{room: true})
	return src
}

// No seasonal artwork. Repeated cards at different pitches and paired
// statistics should be useful only during a provider-confirmed match.
func layoutFrame(seed int64, pitch int) luma {
	const w, h = content.Width, content.Height
	y := make([]byte, w*h)
	r := rand.New(rand.NewSource(seed))
	for i := range y {
		row, x := i/w, i%w
		y[i] = byte(40 + r.Intn(140))
		if row < 19 && x >= 115 && x < 310 {
			y[i] = 26
			if (x+row)%6 == 0 {
				y[i] = 204
			}
		}
		if row >= 76 && row < 204 && (x < 36 || x >= w-36) {
			y[i] = 24
			if row%pitch < 5 {
				y[i] = 180
			}
		}
	}
	return luma{y, w, h, w, true}
}

func TestRecognitionPolicy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state kpl.Window
		still bool
		pitch int
		want  content.Kind
	}{
		{"redesign", kpl.Live, false, 22, content.Match},
		{"redesign-2", kpl.Live, false, 26, content.Match},
		{"replay-day-off", kpl.Outside, false, 24, content.NonMatch},
		{"missing-calendar", kpl.Unknown, false, 24, content.NonMatch},
		{"not-yet-live", kpl.Near, false, 24, content.NonMatch},
		{"screenshot", kpl.Live, true, 24, content.NonMatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Session{ctx: t.Context()}
			src := roomSource(false)
			for i := range int64(4) {
				seed := i
				if tc.still {
					seed = 0
				}
				s.inspectWindow(src, src.input.Load(), i*ingest.Clock, nil, layoutFrame(seed, tc.pitch), tc.state)
				if i == 0 && src.kind() != content.Unknown {
					t.Fatal("single hit")
				}
			}
			if src.kind() != tc.want {
				t.Fatal(src.kind(), src.evidence)
			}
			last := src.lastProbe
			s.inspectWindow(src, src.input.Load(), 2*ingest.Clock, nil, luma{}, kpl.Outside)
			if src.lastProbe != last {
				t.Fatal("old PTS refreshed permit")
			}
			for _, i := range []int64{4, 6} {
				s.inspectWindow(src, src.input.Load(), i*ingest.Clock, nil, layoutFrame(i, tc.pitch), kpl.Outside)
			}
			if src.kind() != content.NonMatch {
				t.Fatal("schedule veto failed")
			}
		})
	}
}

func TestOfficialGameClock(t *testing.T) {
	ref, src := roomSource(true), roomSource(false)
	ref.admission.Store(&admission{lane: ref.input.Load()})
	s := Session{ctx: t.Context(), sources: map[string]*source{"ref": ref}}
	now := time.Now()
	for i := range 2 {
		ref.gameClock.observe(now, int64(i)*ingest.Clock, 130+i)
		src.gameClock.observe(now, int64(i)*ingest.Clock, 10+i)
		if s.clockConflict(src, now) != (i == 1) {
			t.Fatal("need independent advancing readings")
		}
	}
	if s.clockConflict(src, now.Add(content.Expiry)) {
		t.Fatal("expired reading")
	}
	src.gameClock.observe(now, 2*ingest.Clock, 120)
	src.gameClock.observe(now, 3*ingest.Clock, 121)
	if s.clockConflict(src, now) {
		t.Fatal("reasonable stream lag")
	}
	s.clearContentLocked(src)
	if src.gameClock.seen {
		t.Fatal("epoch leak")
	}
}

func TestLiveRecognitionSamples(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("requires local KPL recordings")
	}
	paths, _ := filepath.Glob("../../data/samples/*二路*mp4")
	if len(paths) != 4 {
		t.Fatal("missing co-streams")
	}
	const w, h = 852, 480
	frame := func(p string, at int) luma {
		y, err := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-ss", strconv.Itoa(at), "-i", p, "-an", "-vf", "scale=852:480:flags=area,format=gray", "-frames:v", "1", "-threads:v", "1", "-f", "rawvideo", "pipe:1").Output()
		if err != nil || len(y) != w*h {
			t.Fatal(p, at, err)
		}
		return luma{y, w, h, w, true}
	}
	s := Session{ctx: t.Context()}
	small := make([]byte, content.Width*content.Height)
	official, _ := filepath.Glob("../../data/samples/*KPL*mp4")
	if len(official) != 1 {
		t.Fatal("missing official recording")
	}
	ref := roomSource(true)
	for i := range 3 {
		s.inspectWindow(ref, ref.input.Load(), int64(i)*2*ingest.Clock, small, frame(official[0], 910+2*i), kpl.Live)
	}
	if ref.admission.Load() == nil || ref.gameClock.verified.IsZero() {
		t.Fatal("no verified official clock", ref.evidence, ref.gameClock)
	}
	s.sources = map[string]*source{"ref": ref}
	for _, path := range paths {
		replay := roomSource(false)
		for i := range 3 {
			s.inspectWindow(replay, replay.input.Load(), int64(i)*2*ingest.Clock, small, frame(path, 1860+2*i), kpl.Live)
		}
		if replay.kind() != content.NonMatch {
			t.Error("cold replay admitted", path, replay.evidence)
		}
		other := roomSource(false)
		for i := range 4 {
			s.inspectWindow(other, other.input.Load(), int64(i)*2*ingest.Clock, small, frame(path, 900+2*i), kpl.Live)
		}
		if other.kind() != content.NonMatch || other.evidence.Feature != "different-game-clock" {
			t.Error("different clock", path, other.kind(), other.evidence, other.gameClock)
		}
		samples := []luma{frame(path, 810), frame(path, 812), frame(path, 814)}
		for _, tc := range []struct {
			name  string
			state kpl.Window
			want  content.Kind
		}{
			{"moving", kpl.Live, content.Match},
			{"day-off", kpl.Outside, content.NonMatch},
			{"pending", kpl.Checking, content.Unknown},
			{"still", kpl.Live, content.NonMatch},
			{"offline", kpl.Unknown, content.Match},
			{"new-art", kpl.Live, content.Match},
		} {
			src := roomSource(false)
			for i, f := range samples {
				if tc.name == "still" {
					f = samples[0]
				}
				if tc.name == "new-art" {
					f.plane = append([]byte(nil), f.plane...)
					for row := range 36 {
						for _, x := range []int{150, 658} {
							clear(f.plane[row*w+x : row*w+x+42])
						}
					}
				}
				s.inspectWindow(src, src.input.Load(), int64(i)*2*ingest.Clock, small, f, tc.state)
			}
			t.Log(filepath.Base(path), tc.name, src.kind(), src.evidence, src.gameClock.second)
			if src.kind() != tc.want {
				t.Errorf("%s %s got %v", path, tc.name, src.kind())
			}
			if tc.name == "new-art" && src.evidence.Feature != "observer-layout" {
				t.Error("layout not exercised")
			}
		}
	}
}

func BenchmarkLiveRecognition(b *testing.B) {
	s := Session{ctx: b.Context()}
	src := roomSource(false)
	frames := [2]luma{layoutFrame(1, 24), layoutFrame(2, 24)}
	b.ReportAllocs()
	var i int64
	for b.Loop() {
		s.inspectWindow(src, src.input.Load(), i*ingest.Clock, nil, frames[i%2], kpl.Live)
		i++
	}
}

// With keyframes eight seconds apart the second observation must come from
// the solo player's decoded luma plane. Consume PCM without an audio device.
func TestSilentLongGOPRecognition(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("requires local recording")
	}
	paths, _ := filepath.Glob("../../data/samples/*可温*.mp4")
	if len(paths) != 1 {
		t.Fatal("missing recording")
	}
	clip := filepath.Join(t.TempDir(), "long.mp4")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-ss", "810", "-i", paths[0], "-t", "12", "-vf", "fps=15", "-c:v", "libx264", "-threads:v", "2", "-preset", "ultrafast", "-g", "120", "-sc_threshold", "0", "-c:a", "aac", clip)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	s := New(t.Context(), Options{FFmpeg: "ffmpeg", Settings: config.Default().Settings, Resolver: platform.Chain{}})
	defer func() { s.Close(); <-s.Done() }()
	start := time.Now()
	s.SetSources([]config.Caster{{ID: "solo", SamplePath: clip, Enabled: true}})
	deadline := time.After(6 * time.Second)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline:
			t.Fatal("waited for next GOP", s.Status())
		case block := <-s.PCM():
			s.Picture(time.Duration(s.heard.Load()+int64(len(block)/2)) * time.Second / media.LiveRate)
		case <-tick.C:
			if s.Status()[0].Content == content.Match {
				t.Log("admission", time.Since(start))
				return
			}
		}
	}
}

func BenchmarkLiveWithClock(b *testing.B) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		b.Skip("requires local recording")
	}
	paths, _ := filepath.Glob("../../data/samples/*可温*.mp4")
	if len(paths) != 1 {
		b.Fatal("missing recording")
	}
	const w, h = 852, 480
	out, err := exec.CommandContext(b.Context(), "ffmpeg", "-v", "error", "-ss", "810", "-i", paths[0], "-an", "-vf", "fps=1,scale=852:480:flags=area,format=gray", "-frames:v", "2", "-threads:v", "1", "-f", "rawvideo", "pipe:1").Output()
	if err != nil || len(out) != 2*w*h {
		b.Fatal(err, len(out))
	}
	s := Session{ctx: b.Context(), sources: map[string]*source{"ref": roomSource(true)}}
	src := roomSource(false)
	small := make([]byte, content.Width*content.Height)
	b.ReportAllocs()
	var i int64
	for b.Loop() {
		offset := (i % 2) * w * h
		f := luma{out[offset : offset+w*h], w, h, w, true}
		s.inspectWindow(src, src.input.Load(), i*ingest.Clock, small, f, kpl.Live)
		i++
	}
	if !src.gameClock.seen {
		b.Fatal("OCR not exercised")
	}
}
