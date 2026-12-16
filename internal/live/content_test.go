package live

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

func TestContentPoolAndExclusiveCapture(t *testing.T) {
	type call struct {
		room string
		ctx  context.Context
	}
	calls := make(chan call, 16)
	s := New(t.Context(), Options{Resolver: platform.ResolverFunc(func(ctx context.Context, in platform.Input) (platform.Stream, error) {
		calls <- call{in.Room.RoomID, ctx}
		<-ctx.Done()
		return platform.Stream{}, ctx.Err()
	})})
	defer func() { s.Close(); <-s.Done() }()
	room := func(id string, official bool) config.Caster {
		return config.Caster{ID: id, URL: "https://www.huya.com/" + id, Enabled: true, IsOfficial: official}
	}
	roster := []config.Caster{room("111", true), room("222", false), room("333", false)}
	await := func() call {
		t.Helper()
		select {
		case c := <-calls:
			return c
		case <-time.After(time.Second):
			t.Fatal("reader did not start")
			return call{}
		}
	}
	s.SetSources(roster)
	only := await()
	a := s.directSource()
	if only.room != "222" || len(s.snapshot()) != 1 || len(s.preferred()) != 0 {
		t.Fatal("unknown room expanded roster")
	}
	l := &lane{}
	a.input.Store(l)
	negative := func(src *source, second int64) {
		s.observeContent(src, src.input.Load(), second*ingest.Clock, content.Evidence{Feature: "unrecognized"})
	}
	negative(a, 0)
	negative(a, 2)
	s.SetSources(roster)
	if len(s.snapshot()) != 1 || len(calls) != 0 || s.playbackDelay() != 0 || s.Status()[0].Content != content.NonMatch {
		t.Fatal("non-match started other readers")
	}
	confirmMatch(s, a, 4*time.Second)
	second, third := await(), await()
	if second.room == third.room || len(s.preferred()) != 1 || s.playbackDelay() != 0 {
		t.Fatal("candidate entered without verification")
	}
	b, c := s.snapshot()[0], s.snapshot()[2]
	confirmMatch(s, b, 5*time.Second)
	confirmMatch(s, c, 5*time.Second)
	if len(s.preferred()) != 3 || s.playbackDelay() == 0 {
		t.Fatal("verified match did not enter")
	}
	s.setActiveSource("222")
	negative(c, 7)
	negative(c, 9)
	if len(s.preferred()) != 2 || s.playbackDelay() == 0 || s.directSource() != a {
		t.Fatal("background desktop disturbed other rooms")
	}
	old := a.admission.Load()
	oldTrack := &tracking{permit: old, lane: l}
	a.track.Store(oldTrack)
	a.speech.Store(&speechView{})
	negative(a, 7)
	if !a.accepts(oldTrack) {
		t.Fatal("transient overlay evicted a match")
	}
	s.mu.Lock()
	warm := s.startSourceLocked(roster[2], 1)
	s.warming.Store(warm)
	s.mu.Unlock()
	warming := await()
	negative(a, 9)
	for _, c := range []call{second, third, warming} {
		if c.ctx.Err() == nil {
			t.Fatalf("reader %s survived eviction", c.room)
		}
	}
	if only.ctx.Err() != nil || len(s.snapshot()) != 1 || len(s.preferred()) != 0 || a.track.Load() != nil || a.speech.Load() != nil || s.warming.Load() != nil || s.playbackDelay() != 0 {
		t.Fatal("stale mix remained")
	}
	s.observeContent(a, l, 10*ingest.Clock, content.Evidence{Score: .95})
	if len(s.snapshot()) != 1 {
		t.Fatal("single positive reopened readers")
	}
	s.observeContent(a, l, 11*ingest.Clock, content.Evidence{Score: .95})
	if a.accepts(oldTrack) || a.admission.Load().first != 10*analysisRate || len(s.snapshot()) != 3 || s.playbackDelay() != 0 {
		t.Fatal("stale admission or buffered self-play reused")
	}
	confirmMatch(s, s.snapshot()[2], 12*time.Second)
	if s.playbackDelay() == 0 || len(s.preferred()) != 2 {
		t.Fatal("verified recovery did not restore director")
	}
	s.expireContent(time.Now().Add(content.Expiry + time.Second))
	if len(s.preferred()) > 0 {
		t.Fatal("probe timeout left a permit")
	}
}

func TestContentRevocationStopsQueuedAndActiveSlots(t *testing.T) {
	for _, mode := range []string{"mpc", "bridge", "media-gap", "mode", "delay", "rendition"} {
		t.Run(mode, func(t *testing.T) {
			s := &Session{ctx: t.Context(), pcm: make(chan []float32, 3), replay: newReplayHistory(), opts: Options{Settings: config.Default().Settings}}
			a, b := programmeSlot(t, "a"), programmeSlot(t, "b")
			p := programme{session: s, active: a, delay: 12, master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(12))}
			p.next = &transition{source: b.source, track: b.track, slot: b, mode: mode, delay: 12}
			b.source.admission.Store(nil)
			if p.splice(p.next) || p.invalidateContent() || p.next != nil {
				t.Fatal("banned incoming slot survived")
			}
			p.pendingPCM = [][]float32{{1, 1}}
			s.pcm <- []float32{1, 1}
			s.scenes = []scene{{slot: a}}
			a.source.admission.Store(nil)
			if !p.invalidateContent() || p.active != nil || len(p.pendingPCM)+len(s.pcm)+len(s.scenes) != 0 || s.Generation() == 0 {
				t.Fatal("unheard output was retained")
			}
		})
	}
}

// Real TS capture and thumbnail process, with a desktop-like interruption
// burned into a local broadcast. No output device, network or ASR required.
func TestContentSilentCapture(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("requires local KPL fixtures")
	}
	paths, _ := filepath.Glob("../../data/samples/*时间*.mp4")
	if len(paths) != 1 {
		t.Fatal("missing 时间 recording")
	}
	clip := filepath.Join(t.TempDir(), "cut.mp4")
	cmd := exec.CommandContext(t.Context(), "ffmpeg", "-v", "error", "-ss", "612", "-i", paths[0], "-t", "21", "-vf", "fps=10,drawbox=x=0:y=0:w=iw:h=ih:c=gray:t=fill:enable='between(t,6,12)',drawbox=x=50:y=60:w=600:h=300:c=white:t=fill:enable='between(t,6,12)'", "-c:v", "libx264", "-threads:v", "2", "-preset", "ultrafast", "-g", "10", "-sc_threshold", "0", "-c:a", "aac", clip)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	s := New(t.Context(), Options{FFmpeg: "ffmpeg", Settings: config.Default().Settings, Resolver: platform.Chain{}})
	defer func() { s.Close(); <-s.Done() }()
	s.SetSources([]config.Caster{{ID: "a", Enabled: true, SamplePath: clip}, {ID: "b", IsOfficial: true, Enabled: true, SamplePath: clip}})
	states := []content.Kind{content.Match, content.NonMatch, content.Match}
	deadline := time.After(22 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var last content.Kind
	for len(states) > 0 {
		select {
		case <-deadline:
			t.Fatalf("waiting for %v, got %v", states, last)
		case <-tick.C:
			status := s.Status()
			if len(status) == 0 {
				t.Fatal("lost focus")
			}
			v := status[0]
			if v.Content != last {
				t.Log(s.elapsed(1000), v.Content, v.Feature, v.Confidence, len(status))
				last = v.Content
				if last == content.Unknown {
					continue
				}
				if last != states[0] {
					t.Fatalf("unexpected %v", last)
				}
				if (last == content.Match) != (len(status) == 2) {
					t.Fatal("capture roster does not follow content")
				}
				states = states[1:]
			}
		}
	}
}

func TestReadmissionCannotSeekIntoSelfPlay(t *testing.T) {
	// The input epoch and room ID both survive. Only a fresh admission
	// separates this replay range from the earlier non-match interval.
	a, b := programmeSlot(t, "a"), programmeSlot(t, "b")
	s := &Session{ctx: t.Context(), pcm: make(chan []float32, 3)}
	p := programme{session: s, active: a, delay: 12, master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(12))}
	old := b.track
	fresh := &admission{lane: old.lane, first: analysisRate / 2}
	b.source.admission.Store(fresh)
	b.track = &tracking{lane: old.lane, version: 2, permit: fresh, status: old.status}
	b.source.track.Store(b.track)
	if b.source.accepts(old) {
		t.Fatal("revived old cut")
	}
	tr := &transition{source: b.source, track: b.track, slot: b, oldAt: 4800, newAt: 4800, videoAt: 4800, delay: 12, mode: "mode"}
	if p.splice(tr) {
		t.Fatal("read pre-match audio from the delay ring")
	}
	tr.newAt = media.LiveRate * 3 / 4
	if !p.splice(tr) || p.active != b || p.rendered != media.LiveFade {
		t.Fatal("did not return with the normal fade")
	}
	a.source.admission.Store(nil)
	if p.sendPCM([]float32{1, 1}) {
		t.Fatal("unheard fade still accepted after outgoing source revocation")
	}
}
