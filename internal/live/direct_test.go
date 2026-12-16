package live

import (
	"context"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

func TestSingleSourceIgnoresDelayButKeepsPreference(t *testing.T) {
	s := New(t.Context(), Options{Resolver: platform.ResolverFunc(func(ctx context.Context, _ platform.Input) (platform.Stream, error) {
		<-ctx.Done()
		return platform.Stream{}, ctx.Err()
	})})
	defer func() { s.Close(); <-s.Done() }()
	a := config.Caster{ID: "a", Enabled: true, URL: "https://www.douyu.com/36252"}
	b := config.Caster{ID: "b", Enabled: true, URL: "https://www.huya.com/660000", Muted: true}
	s.SetSources([]config.Caster{a, b})
	if s.playbackDelay() != 0 {
		t.Fatal("muted source enabled editing")
	}
	s.SetDelay(30)
	if s.playbackDelay() != 0 || s.Delay() != 30 {
		t.Fatal("lost director preference")
	}
	first := s.snapshot()[0]
	b.Muted = false
	s.SetSources([]config.Caster{a, b})
	if s.playbackDelay() != 0 || len(s.snapshot()) != 1 || s.snapshot()[0] != first || s.Delay() != 30 {
		t.Fatal("unverified second room enabled editing")
	}
	confirmMatch(s, first, 0)
	if len(s.snapshot()) != 2 || s.playbackDelay() != 0 {
		t.Fatal("second room must verify independently")
	}
	confirmMatch(s, s.snapshot()[1], 0)
	if s.playbackDelay() != 30 || s.snapshot()[0] != first {
		t.Fatal("second source restarted first or lost delay")
	}
	s.SetSources([]config.Caster{b})
	if s.playbackDelay() != 0 {
		t.Fatal("did not return to live")
	}
}

func TestDirectMasterDoesNotHoldDirectorLookahead(t *testing.T) {
	m := media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), playbackBudget(60))
	var samples int
	emit := func(b []float32) { samples += len(b) }
	m.SetBudget(playbackBudget(0), emit)
	block := make([]float32, media.LiveRate/10*2)
	m.Push(block, emit)
	if samples == 0 {
		t.Fatal("no audio in the first 100 ms")
	}
	old := samples
	m.SetBudget(playbackBudget(12), emit)
	m.Push(block, emit)
	if samples != old {
		t.Fatal("director did not restore lookahead")
	}
}

func TestDirectDropsOnlyUnpublishedFuture(t *testing.T) {
	s := &Session{committed: []ProgramSpan{{Start: 0}, {Start: 1200}}}
	p := programme{session: s, emitted: media.LiveRate, rendered: media.LiveRate * 7, pendingPCM: [][]float32{{1, 1}}, history: []director.Cut{{}}}
	p.dropLookahead()
	if p.rendered != p.emitted || p.emitted != media.LiveRate || len(s.committed) != 1 || len(p.pendingPCM) != 0 || len(p.history) != 0 {
		t.Fatal("incorrect clock after seek")
	}
}

func confirmMatch(s *Session, src *source, start time.Duration) {
	l := src.input.Load()
	if l == nil {
		l = &lane{}
		src.input.Store(l)
	}
	for i := range 2 {
		s.observeContent(src, l, (start.Milliseconds()+int64(i)*1000)*90, content.Evidence{Score: .95})
	}
}

func TestDirectReturnWaitsForPauseAndDropsLookahead(t *testing.T) {
	p := fixtureProgramme(t, 60, 115, "ref")
	p.session.opts.VADDLL = "fixture"
	src := p.session.sources["ref"]
	l := src.input.Load()
	l.pcm = ingest.NewPCMBuffer(1, 115*analysisRate)
	l.pcm.Add(ingest.PCM{Start: 0, Samples: make([]float32, 115*analysisRate)})
	// Outgoing speech occupies [19s, 22s]; near live edge [112s, 115s] is speech,
	// while [110s, 112s] is quiet and covered.
	l.safety.Store(&nativeSpeechView{
		covered: 114 * analysisRate,
		raw:     []speechSpan{{19000 * 16, 22000 * 16}, {112000 * 16, 115000 * 16}},
	})
	// Mid-speech on outgoing lane: must wait rather than cut mid-sentence.
	p.cursor = 20 * media.LiveRate
	p.rendered = 26 * media.LiveRate
	p.emitted = 20 * media.LiveRate
	p.prepareDirect(0)
	if p.next != nil {
		t.Fatalf("cut mid-speech when leaving delayed mode: %+v", p.next)
	}
	// Once outgoing lane reaches a certified pause, directEntry finds the
	// quiet region before 112s and splice drops lookahead with guard passing.
	p.cursor = 23 * media.LiveRate
	p.lastPlan = time.Time{}
	tDirect, at := directEntry(src)
	if tDirect == nil || !quietRange(tDirect, at, at) || at/48 >= 112000 {
		t.Fatalf("directEntry missed certified pause: t=%v at=%dms", tDirect, at/48)
	}
	old := p.cursor + media.LiveFade/2
	n := &transition{source: src, track: tDirect, slot: decodedSlot(src, at), oldAt: old, videoAt: old, newAt: at, delay: 0, mode: "mode", guarded: true}
	addTone(p.active, old)
	p.pendingPCM = [][]float32{{1, 1}}
	if !p.splice(n) {
		t.Fatal("guarded return to direct failed splice")
	}
	if p.delay != 0 || len(p.pendingPCM) != 0 || p.rendered != p.emitted+media.LiveFade {
		t.Fatalf("did not drop lookahead cleanly: delay=%d pending=%d rendered=%d emitted=%d", p.delay, len(p.pendingPCM), p.rendered, p.emitted)
	}
}
