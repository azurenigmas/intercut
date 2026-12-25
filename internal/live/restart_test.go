package live

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

func TestResetDiscardsOnlyUnheardOutput(t *testing.T) {
	s := &Session{ctx: t.Context(), pcm: make(chan []float32, 3), replay: newReplayHistory(), opts: Options{Settings: config.Default().Settings}}
	s.heard.Store(2)
	s.emittedTo.Store(3)
	s.ready.Store(true)
	s.pcm <- []float32{3, 3}
	s.replay.pcm.Add(ingest.PCM{Samples: []float32{1, 1, 2, 2, 3, 3}})
	retired := &source{}
	retired.retired.Store(true)
	canceled := false
	v := &slot{source: retired, stop: func() { canceled = true }}
	s.scenes = []scene{{slot: v}}
	s.refreshRetired()
	if s.Generation() != 1 {
		t.Fatal("queued retired output still valid")
	}
	p := programme{session: s, active: v, rendered: 4, emitted: 3, pendingPCM: [][]float32{{4, 4}}}
	p.resetOutput()
	if !canceled || s.Ready() || len(s.pcm) != 0 || p.active != nil || len(s.scenes) != 0 || len(p.pendingPCM) != 0 || p.rendered != 2 || p.emitted != 2 {
		t.Fatal("stale playback")
	}
	s.replay.pcm.Add(ingest.PCM{Start: 2, Samples: []float32{9, 9}})
	dst := make([]float32, 6)
	if !s.replay.pcm.Read(0, dst) || dst[0] != 1 || dst[2] != 2 || dst[4] != 9 {
		t.Fatal(dst)
	}
}

// Run against a local recording at live speed. Never open a system audio device.
func TestSilentRefreshAtLiveEdge(t *testing.T) {
	if os.Getenv("INTERCUT_REFRESH_SAMPLES") != "1" {
		t.Skip("set INTERCUT_REFRESH_SAMPLES=1 for real-time pause checks")
	}
	t.Chdir("../..")
	paths, _ := filepath.Glob("data/samples/*.mp4")
	if len(paths) == 0 {
		t.Fatal("missing recording")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 175*time.Second)
	defer cancel()
	s := New(ctx, Options{Settings: config.Default().Settings, FFmpeg: "ffmpeg", Resolver: platform.Chain{}})
	defer func() { s.Close(); <-s.Done() }()
	s.SetSources([]config.Caster{{ID: "solo", SamplePath: paths[0], Enabled: true}})
	src := s.snapshot()[0]
	wait := func() {
		t.Helper()
		for !s.Ready() {
			select {
			case <-ctx.Done():
				t.Fatal("no output", s.Status())
			case <-time.After(time.Millisecond * 20):
			}
		}
	}
	wait()
	for _, pause := range []int{5, 30, 90} {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Duration(pause) * time.Second):
		}
		_, edge := liveEdge(src)
		s.RequestRefresh()
		start := time.Now()
		base, ok := s.RestartOutput()
		if !ok {
			t.Fatal("closed")
		}
		wait()
		s.presentMu.Lock()
		scene := s.scenes[0]
		s.presentMu.Unlock()
		if scene.media < edge-media.LiveRate/4 || scene.start != base || s.snapshot()[0] != src {
			t.Fatalf("stale scene %+v edge %d", scene, edge)
		}
		select {
		case block := <-s.PCM():
			s.Picture(time.Duration(base+int64(len(block)/2)) * time.Second / media.LiveRate)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		t.Logf("pause=%ds restart=%v target_delta=%dms", pause, time.Since(start), (scene.media-edge)/48)
	}
	start := time.Now()
	before := s.Generation()
	s.SetSources(nil)
	if s.Generation() == before {
		t.Fatal("missing automatic reset on removal")
	}
	if _, ok := s.RestartOutput(); !ok {
		t.Fatal("unexpected closure")
	}
	t.Log("removed last source, cleared in", time.Since(start))
	select {
	case <-s.PCM():
		t.Fatal("residual PCM")
	case <-time.After(time.Second):
	}
}

func TestSilentDirectorRefresh(t *testing.T) {
	if os.Getenv("INTERCUT_REFRESH_SAMPLES") != "1" {
		t.Skip("set INTERCUT_REFRESH_SAMPLES=1 for real-time director checks")
	}
	t.Chdir("../..")
	paths, _ := filepath.Glob("data/samples/*.mp4")
	if len(paths) < 2 {
		t.Fatal("missing recordings")
	}
	// The two broadcasts can have different pre-show lengths, sometimes
	// longer than the entire refresh test. Locate the same match phase
	// before starting the real-time clock. Production still has to lock
	// independently, including any residual keyframe offset.
	locator, err := align.NewKPLAligner()
	if err != nil {
		t.Fatal(err)
	}
	locator.CoarseStep = 60
	dir := t.TempDir()
	for i, path := range paths[:2] {
		id := strconv.Itoa(i)
		offset, err := locator.EstimateOffset(t.Context(), id, path)
		if err != nil {
			t.Fatal(err)
		}
		start := strconv.FormatFloat(float64(offset.MatchZeroMs)/1000+25, 'f', 3, 64)
		t.Logf("source %d game zero %d ms, clip start %s s", i, offset.MatchZeroMs, start)
		paths[i] = filepath.Join(dir, id+".mp4")
		cmd := exec.CommandContext(t.Context(), locator.FFmpegPath, "-nostdin", "-v", "error", "-ss", start, "-i", path, "-map", "0:V:0", "-map", "0:a:0", "-t", "130", "-c", "copy", paths[i])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("prepare refresh clip: %v: %s", err, out)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	s := New(ctx, Options{Settings: config.Default().Settings, FFmpeg: "ffmpeg", Resolver: platform.Chain{}})
	defer func() { s.Close(); <-s.Done() }()
	a := config.Caster{ID: "a", IsOfficial: true, SamplePath: paths[0], Enabled: true}
	b := config.Caster{ID: "b", SamplePath: paths[1], Enabled: true}
	s.SetSources([]config.Caster{a, b})
	// Cold start is solo while content is unknown. This test exercises
	// refresh only once the original multi-room output is actually live.
	for !s.Ready() || s.AppliedDelay() == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("no director output", s.Status())
		case block := <-s.PCM():
			if len(block) > 0 {
				s.Picture(time.Duration(s.heard.Load()+int64(len(block)/2)) * time.Second / media.LiveRate)
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	wait := func() {
		t.Helper()
		for !s.Ready() {
			select {
			case <-ctx.Done():
				t.Fatal("no output", s.Status())
			case <-time.After(time.Millisecond * 20):
			}
		}
	}
	wait()
	for _, delay := range []int{12, 30, 60} {
		s.SetDelay(delay)
		s.RequestRefresh()
		target := s.elapsed(media.LiveRate) - int64(delay)*media.LiveRate
		if _, ok := s.RestartOutput(); !ok {
			t.Fatal("closed")
		}
		wait()
		s.presentMu.Lock()
		sc := s.scenes[0]
		s.presentMu.Unlock()
		delta := (sc.media - target) / 48
		t.Logf("delay=%ds target_delta=%dms", delay, delta)
		if delta < 0 || delta > 2000 || s.AppliedDelay() != delay {
			t.Fatal("wrong programme position")
		}
	}
	s.presentMu.Lock()
	current := s.scenes[0].slot.source.profile.ID
	s.presentMu.Unlock()
	keep := a
	if current == a.ID {
		keep = b
	}
	before := s.Generation()
	s.SetSources([]config.Caster{keep})
	if s.Generation() == before {
		t.Fatal("missing automatic reset on replacement")
	}
	if _, ok := s.RestartOutput(); !ok {
		t.Fatal("closed")
	}
	wait()
	s.presentMu.Lock()
	defer s.presentMu.Unlock()
	if s.scenes[0].slot.source.profile.ID != keep.ID || s.AppliedDelay() != 0 {
		t.Fatal("retired source still audible")
	}
}
