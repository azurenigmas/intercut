package live

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

func TestFaultRejoin(t *testing.T) {
	for _, d := range []int{12, 30, 60} {
		p := testProgramme(t, d)
		s := p.session
		src := s.sources["a"]
		old := src.track.Load()
		at := int64(18 * media.LiveRate)
		tr := &transition{source: src, track: old, slot: decodedSlot(src, at), mode: "mpc", oldAt: at, newAt: at, videoAt: at, delay: d}
		p.cursor = at - media.LiveFade/2
		addTone(p.active, at)
		tr.slot.videoReady.Store(false)
		if p.splice(tr) {
			t.Fatal("audio outran video")
		}
		tr.slot.videoReady.Store(true)
		old.lane.safety.Store(&nativeSpeechView{covered: 30 * analysisRate, raw: []speechSpan{{at/3 - 5, at/3 + 100}}})
		tr.mode = "media-gap"
		if p.splice(tr) {
			t.Fatal("gap entered a syllable")
		}
		old.lane.safety.Store(&nativeSpeechView{covered: 30 * analysisRate})
		tr.mode = "mpc"
		tr.videoAt = at + 9600
		old.lane.safety.Store(&nativeSpeechView{covered: 30 * analysisRate, raw: []speechSpan{{at/3 + 2450, at/3 + 4000}}})
		if p.splice(tr) {
			t.Fatal("uncertified J-cut lead")
		}
		tr.videoAt = at
		p.next = tr
		for _, sec := range []int64{10, 11, 12} {
			s.observeContent(src, old.lane, sec*ingest.Clock, content.Evidence{})
		}
		if p.invalidateContent() || p.next != nil || p.splice(tr) {
			t.Fatal("stale permit")
		}
		confirmMatch(s, src, 14*time.Second)
		if src.accepts(old) || src.admission.Load() == nil {
			t.Fatal("same-epoch admission resurrected")
		}
		// Feed an actual discontinuity to the transport demuxer. The previous
		// scene remains invalid even after content and tracker both recover.
		s.endLane(src)
		epoch := indexFixture(t, src.ring, 0, 1, 2, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24)
		if epoch != old.lane.epoch+2 {
			t.Fatal(epoch)
		}
		l := &lane{epoch: epoch}
		s.beginLane(t.Context(), src, l)
		confirmMatch(s, src, 15*time.Second)
		l.safety.Store(&nativeSpeechView{start: 15 * analysisRate, covered: 24 * analysisRate})
		tracker := newLiveTracker("a")
		for i, lag := range []float64{9000, 9000, 0, 0, 0} {
			st := tracker.ObserveAudio(float64(i), align.AudioLagObservation{OffsetMs: lag, Valid: true, PSR: 25})
			next := &tracking{lane: l, permit: src.admission.Load(), status: st, offset: st.OffsetMs * 16, version: 2}
			src.track.Store(next)
			if p.candidate(src, next, at) != (i == 4) || p.splice(tr) {
				t.Fatalf("delay=%d rejoined at step %d: %+v", d, i, st)
			}
		}
		tr.track = src.track.Load()
		tr.slot = decodedSlot(src, at)
		if !p.splice(tr) {
			t.Fatal("new epoch could not return")
		}
	}
}

func TestFaultNoSafeCandidate(t *testing.T) {
	for _, d := range []int{12, 30, 60} {
		p := testProgramme(t, d)
		p.cursor = 10 * media.LiveRate
		p.rendered = p.cursor
		for _, v := range p.session.snapshot() {
			v.transportFailed.Store(true)
			v.track.Store(nil)
		}
		if p.transportBridge(d) != nil || p.plan() != nil {
			t.Fatal("cut to unavailable stream")
		}
		if !p.mix() || p.missing != programBlock || p.cursor != 10*media.LiveRate+programBlock {
			t.Fatal("clock stopped in gap")
		}
	}
}

func TestNoUnverifiedTurnOrCooldownBypass(t *testing.T) {
	for _, d := range []int{12, 30, 60} {
		p := testProgramme(t, d)
		p.cursor = 10 * media.LiveRate
		p.rendered = p.cursor
		src := p.session.sources["a"]
		seg := director.Segment{CasterID: "a", StartMs: 12400, EndMs: 15500, EnergyScore: 2}
		src.speech.Store(&speechView{version: 1, segments: []director.Segment{seg}})
		if p.plan() != nil {
			t.Fatal("unclosed utterance")
		}
		seg.CleanStart, seg.CleanEnd = true, true
		src.speech.Store(&speechView{version: 1, segments: []director.Segment{seg}})
		p.lastCut = p.rendered - policy(d).MinTurnMs*48 + 1
		if p.plan() != nil {
			t.Fatal("cut before cooldown")
		}
		p.lastCut--
		n := p.plan()
		if n == nil || n.videoAt != 12240*48 {
			t.Fatalf("lost clean onset: %+v", n)
		}
		p.active.track.lane.safety.Store(&nativeSpeechView{covered: 30 * analysisRate, raw: []speechSpan{{11 * analysisRate, 13 * analysisRate}}})
		if p.plan() != nil {
			t.Fatal("interrupted outgoing speech")
		}
	}
}

func TestDriftingStereoAcrossSeams(t *testing.T) {
	for _, ppm := range []float64{-250, 170, 250} {
		v := programmeSlot(t, "drift")
		v.track.drift = ppm / 1e6
		at := int64(96*3600*media.LiveRate + 11)
		first := v.track.aligned(at, media.LiveRate)
		buf := make([]float32, media.LiveRate*2)
		for i := range len(buf) / 2 {
			buf[i*2] = float32(i)
			buf[i*2+1] = -float32(i)
		}
		v.audio.Add(ingest.PCM{Start: first, Samples: buf})
		for i := range 80 {
			size := 431 + i%7
			dst := make([]float32, size*2)
			if !v.read(at, dst) {
				t.Fatal("missed block")
			}
			for j := range size {
				want := float64(at+int64(j))*(1+ppm/1e6) - float64(first)
				if math.Abs(float64(dst[2*j])-want) > .005 || dst[2*j+1] != -dst[2*j] {
					t.Fatalf("phase discontinuity %v vs %v", dst[2*j], want)
				}
			}
			at += int64(size)
		}
	}
}

func TestConcurrentRefreshShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for range 25 {
		s := New(ctx, Options{Resolver: platform.ResolverFunc(func(ctx context.Context, _ platform.Input) (platform.Stream, error) {
			<-ctx.Done()
			return platform.Stream{}, ctx.Err()
		})})
		var wg sync.WaitGroup
		wg.Go(func() {
			for range 30 {
				s.SetSources([]config.Caster{{ID: "a", Enabled: true, URL: "https://www.huya.com/123"}})
				s.SetSources(nil)
			}
		})
		wg.Go(func() {
			for range 20 {
				s.SetDelay(30)
				s.Status()
				s.Picture(time.Second)
				s.Monitor()
				s.RestartOutput()
			}
		})
		wg.Go(func() {
			for range 10 {
				s.RestartOutput()
			}
			s.Close()
		})
		done := make(chan struct{})
		go func() { wg.Wait(); <-s.Done(); close(done) }()
		select {
		case <-ctx.Done():
			t.Fatal("workers failed to join")
		case <-done:
		}
	}
}

func TestStallWatchdogAndGapEnvelope(t *testing.T) {
	p := testProgramme(t, 12)
	s := p.session
	at := time.Unix(500, 0)
	p.emitted = media.LiveRate
	if p.stalled(at) || p.stalled(at.Add(time.Hour)) {
		t.Fatal("backpressure mistaken for stall")
	}
	s.heard.Store(p.emitted)
	if !p.stalled(at.Add(time.Hour+2*time.Second)) || p.active != nil || s.Generation() == 0 {
		t.Fatal("stuck decoder survived")
	}
	var g gapEnvelope
	g.apply([]float32{1, -1}, false)
	last := float32(1)
	for _, missing := range []bool{true, false} {
		for range 5 {
			block := make([]float32, 2*48)
			if !missing {
				for i := range block {
					block[i] = 1
				}
			}
			g.apply(block, missing)
			for i := 0; i < len(block); i += 2 {
				if math.Abs(float64(block[i]-last)) > .0042 {
					t.Fatalf("edge %f -> %f", last, block[i])
				}
				last = block[i]
			}
		}
	}
}

func TestDelayedDesktopDoesNotCollapsePool(t *testing.T) {
	p := testProgramme(t, 30)
	s := p.session
	s.applied.Store(30)
	s.setActiveSource(s.focus)
	src := s.directSource()
	for _, sec := range []int64{3, 4, 5} {
		s.observeContent(src, src.input.Load(), sec*ingest.Clock, content.Evidence{})
	}
	if len(s.preferred()) != 3 || s.directSource() == src || !p.invalidateContent() || s.playbackDelay() != 30 {
		t.Fatal("revoked desktop hijacked delayed programme")
	}
}

func TestRetimeMustNotSkipSpeech(t *testing.T) {
	p := testProgramme(t, 60)
	p.cursor = media.LiveRate * 20
	tr := *p.active.track
	tr.offset = analysisRate / 5
	p.active.source.track.Store(&tr)
	n := p.retime()
	if n == nil {
		t.Fatal("persisted obsolete clock")
	}
	n.slot = decodedSlot(n.source, n.newAt)
	addTone(p.active, n.oldAt)
	a := n.oldAt / 3
	tr.lane.safety.Store(&nativeSpeechView{covered: 40 * analysisRate, raw: []speechSpan{{a + 1200, a + 1600}}})
	if p.splice(n) {
		t.Fatal("clock correction crossed speech")
	}
	tr.lane.safety.Store(&nativeSpeechView{covered: 40 * analysisRate})
	if !p.splice(n) || p.retime() != nil {
		t.Fatal("did not converge at clean seam")
	}
}

func TestRapidCutRetention(t *testing.T) {
	p := testProgramme(t, 12)
	for i := 1; i <= 500; i++ {
		src := p.session.sources[[]string{"a", "b"}[i%2]]
		at := int64(i * media.LiveRate / 5)
		tr := &transition{source: src, track: src.track.Load(), mode: "bridge", oldAt: at, newAt: at, videoAt: at, delay: 12}
		commitFixture(t, p, tr)
		p.session.Picture(media.SampleTime(at, media.LiveRate))
		if len(p.session.scenes) > 1 || len(p.retiring) > 0 || len(p.session.recentCuts) > 6 {
			t.Fatal("stale slots retained")
		}
		p.pendingPCM = nil
	}
}

func TestFaultSilenceJitterAndReturn(t *testing.T) {
	for _, delay := range []int{12, 30, 60} {
		p := testProgramme(t, delay)
		p.cursor = 10 * media.LiveRate
		p.rendered = p.cursor
		active := p.active.source
		samples := make([]float64, 90)
		samples[44] = .1
		active.speech.Store(&speechView{version: 1, rmsOrigin: p.cursor / 3, rms: samples})
		if p.plan() != nil {
			t.Fatal("short pause caused failover")
		}
		active.speech.Store(&speechView{version: 1, rmsOrigin: p.cursor / 3, rms: make([]float64, 90)})
		bad := p.session.sources["a"]
		bad.transportFailed.Store(true)
		n := p.plan()
		if n == nil || n.mode != "bridge" || n.source == bad {
			t.Fatal("stuck on mute or chose broken lane")
		}
		n.slot = decodedSlot(n.source, n.newAt)
		addTone(p.active, n.oldAt)
		// A late spike between planning and the first fade sample must revoke
		// even a same-version, already decoded candidate.
		old := n.track
		shifted := *old
		shifted.offset += analysisRate * 9
		n.source.track.Store(&shifted)
		if p.splice(n) {
			t.Fatal("accepted post-plan time jump")
		}
		n.source.track.Store(old)
		if !p.splice(n) {
			t.Fatal("verified bridge failed")
		}
		p.rendered = p.cursor
		bad.transportFailed.Store(false)
		bad.speech.Store(&speechView{version: 1, segments: []director.Segment{{CasterID: "a", StartMs: 12000, EndMs: 15000, CleanStart: true, CleanEnd: true, EnergyScore: 2}}})
		if p.plan() != nil {
			t.Fatal("oscillated immediately after failover")
		}
	}
}

func TestReturnCooldown(t *testing.T) {
	for _, d := range []int{12, 30, 60} {
		p := testProgramme(t, d)
		p.cursor = media.LiveRate * 10
		p.rendered = p.cursor
		p.lastCut = p.rendered - policy(d).MinTurnMs*48
		p.history = []director.Cut{{CasterID: "a", TimelineIn: 0, TimelineOut: p.lastCut / 48}}
		p.session.sources["a"].speech.Store(&speechView{version: 1, segments: []director.Segment{{CasterID: "a", StartMs: 11500, EndMs: 14500, CleanStart: true, CleanEnd: true, EnergyScore: 2}}})
		if p.plan() != nil {
			t.Fatal("A-B-A return during cooldown")
		}
		p.lastCut -= policy(d).CommitHorizonMs * 48
		p.history[0].TimelineOut = p.lastCut / 48
		if p.plan() == nil {
			t.Fatal("return blocked after cooldown")
		}
	}
}

func TestTierBufferJitter(t *testing.T) {
	// The ring ends less than one second beyond the proposed cut. The
	// higher tiers must hold until their larger forward reserve is restored.
	for _, d := range []int{12, 30, 60} {
		p := testProgramme(t, d)
		src := p.session.sources["a"]
		p.cursor = media.LiveRate * 10
		p.rendered = p.cursor
		src.speech.Store(&speechView{version: 1, segments: []director.Segment{{CasterID: "a", StartMs: 12000, EndMs: 15000, CleanStart: true, CleanEnd: true, EnergyScore: 2}}})
		for _, end := range []int64{12, 13, 14, 15} {
			ring := ingest.NewRing(120*time.Second, ingest.DefaultBytes)
			var pts []int64
			for i := int64(0); i <= end; i++ {
				pts = append(pts, i)
			}
			indexFixture(t, ring, pts...)
			src.ring = ring
			cut := p.plan()
			want := end >= map[int]int64{12: 13, 30: 14, 60: 15}[d]
			if (cut != nil) != want {
				t.Fatalf("tier %d ring tail %d proposed %+v", d, end, cut)
			}
		}
	}
}

func TestPreferenceRejoinExcludesAbsence(t *testing.T) {
	p := programme{active: &slot{source: &source{profile: config.Caster{ID: "a"}}}}
	profiles := []director.CasterProfile{{CasterID: "a", PreferenceWeight: 1}, {CasterID: "b", PreferenceWeight: 2}}
	p.updateFairnessPool(profiles)
	p.rendered = 10 * 48000
	p.updateFairnessPool(profiles[:1])
	p.rendered = 70 * 48000
	p.updateFairnessPool(profiles)
	p.rendered += 2 * 48000
	p.updateFairnessPool(profiles)
	h := p.scheduleHistory(90000, 120000)
	if h.ConsecutiveMs != 72000 || len(h.Committed) != 1 || h.Committed[0].TimelineIn != 88000 {
		t.Fatal(h)
	}
}
