package live

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

// Synthetic TS with valid packet headers, random access flags and PTS.
// Exercise demuxer, ring and epoch logic. Inject decoded media and VAD
// separately so the decision tests need no device, codec or wall clock.
func indexFixture(t *testing.T, ring *ingest.Ring, seconds ...int64) uint64 {
	t.Helper()
	var stream bytes.Buffer
	for _, pid := range []int{0, ingest.PMTPID, ingest.VideoPID} {
		for i, sec := range seconds {
			b := make([]byte, 188)
			b[0], b[1], b[2], b[3] = 0x47, 0x40|byte(pid>>8), byte(pid), 0x30|byte(i%16)
			b[4], b[5] = 1, 0x40
			p := b[6:]
			p[2], p[3], p[6], p[7], p[8] = 1, 0xe0, 0x80, 0x80, 5
			x := sec * ingest.Clock
			p[9], p[10], p[11], p[12], p[13] = 0x21|byte(x>>29)&14, byte(x>>22), byte(x>>14)|1, byte(x>>7), byte(x<<1)|1
			stream.Write(b)
			if pid != ingest.VideoPID {
				break
			}
		}
	}
	c := ingest.Capture{Ring: ring}
	if err := c.IndexTS(t.Context(), &stream, true, func(context.Context, uint64) {}); err != nil {
		t.Fatal(err)
	}
	b, ok := ring.Bounds()
	if !ok || b.End != seconds[len(seconds)-1]*ingest.Clock {
		t.Fatalf("fixture %+v", b)
	}
	return b.Epoch
}

func testProgramme(t *testing.T, delay int) *programme {
	t.Helper()
	return fixtureProgramme(t, delay, 115, "ref", "a", "b", "c")
}

func fixtureProgramme(t *testing.T, delay int, seconds int64, ids ...string) *programme {
	t.Helper()
	s := &Session{ctx: t.Context(), sources: map[string]*source{}, focus: "ref", replay: newReplayHistory(), pcm: make(chan []float32, 3)}
	s.SetDelay(delay)
	for _, id := range ids {
		c := config.Caster{ID: id, Enabled: true, IsOfficial: id == "ref"}
		src := &source{profile: c, ring: ingest.NewRing(time.Duration(seconds+5)*time.Second, ingest.DefaultBytes)}
		s.sources[id] = src
		s.roster = append(s.roster, c)
		var pts []int64
		for sec := int64(0); sec <= seconds; sec++ {
			pts = append(pts, sec)
		}
		l := &lane{epoch: indexFixture(t, src.ring, pts...)}
		src.input.Store(l)
		confirmMatch(s, src, 0)
		l.safety.Store(&nativeSpeechView{covered: seconds * analysisRate})
		src.track.Store(&tracking{lane: l, permit: src.admission.Load(), version: 1, status: align.TrackStatus{State: align.StateLocked}, reference: c.IsOfficial})
		src.speech.Store(&speechView{version: 1})
	}
	return &programme{session: s, delay: delay, active: decodedSlot(s.sources["ref"], 0), master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(delay))}
}

func decodedSlot(src *source, at int64) *slot {
	v := &slot{source: src, track: src.track.Load(), stop: func() {}, stopVideo: func() {}, video: make(chan ingest.Frame, 1), audio: ingest.NewPCMBuffer(2, media.LiveRate)}
	v.videoReady.Store(true)
	addTone(v, at)
	return v
}
func addTone(v *slot, at int64) {
	data := make([]float32, media.LiveFade*2)
	for i := range data {
		data[i] = .15
	}
	v.audio.Add(ingest.PCM{Start: v.track.aligned(at-media.LiveFade/2, media.LiveRate), Samples: data})
}

// Fast-forward uninteresting programme intervals. Run every actual crossfade
// through mix/splice and measure committed scenes on the output sample clock.
func commitFixture(t *testing.T, p *programme, n *transition) int64 {
	t.Helper()
	n.slot = decodedSlot(n.source, n.newAt)
	addTone(p.active, n.oldAt)
	p.next = n
	p.cursor = n.oldAt - media.LiveFade/2
	p.rendered = p.cursor
	if !p.mix() || p.active != n.slot || p.next != nil || p.missing != 0 {
		t.Fatalf("failed splice %+v", n)
	}
	scenes := p.session.scenes
	at := scenes[len(scenes)-1].start
	p.collectRetired(at)
	if len(p.retiring) != 0 {
		t.Fatal("retiring slot leaked")
	}
	return at
}

type observations struct {
	cuts, wrong, earlyMS, recoveryMS, longTurns int64
}

func (o observations) dwell() float64     { return 114 / float64(1+o.cuts) }
func (o observations) meanEarly() float64 { return float64(o.earlyMS) / float64(o.cuts-1) }

// External scoring reference: the match event is at the known unperturbed
// onset, with 160 ms pre-roll. More than one 30 fps frame off is a timing
// miss. This oracle never reads the selected tier's tolerances.
func replayFaults(t *testing.T, delay int) observations {
	t.Helper()
	p := testProgramme(t, delay)
	s := p.session
	var o observations
	// Real tracker response to isolated observations. The estimate moves
	// only partway towards the new offset; the rest is a measurable error.
	for i, residual := range []int64{0, 12, -20, -72, 8, -18, -52, 0, 16, 28, -4, 0} {
		base := int64(6000 + i*7500)
		p.cursor = base * 48
		p.rendered = p.cursor
		src := s.sources[[]string{"a", "b", "c"}[i%3]]
		for _, v := range s.sources {
			v.speech.Store(&speechView{version: 1})
		}
		tracker := align.NewStreamTracker(src.profile.ID, align.DefaultTrackerConfig())
		for k, x := range []int64{0, 0, residual} {
			tracker.ObserveAudio(float64(k), align.AudioLagObservation{Valid: true, PSR: 20, OffsetMs: float64(x)})
		}
		tr := *src.track.Load()
		tr.status = tracker.Status()
		tr.offset = tr.status.OffsetMs * 16
		src.track.Store(&tr)
		native := base + 1800
		onset := tr.timeline(native*16) / 16
		duration := int64(3000)
		if i == 1 {
			duration = 8000
		}
		if i == 11 {
			duration = 18000
		}
		seg := director.Segment{CasterID: src.profile.ID, StartMs: onset, EndMs: onset + duration, EnergyScore: 1.8, CleanStart: true, CleanEnd: true}
		src.speech.Store(&speechView{version: 1, segments: []director.Segment{seg}})
		tr.lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{native * 16, (native + duration) * 16}}})
		n := p.plan()
		if n == nil {
			continue
		}
		if n.source != src || n.mode != "mpc" || !quietRange(p.active.track, n.oldAt, n.videoAt) || !quietRange(n.track, n.newAt, n.videoAt) {
			t.Fatalf("unmotivated cut %+v", n)
		}
		at := commitFixture(t, p, n)
		o.cuts++
		if duration > 3000 {
			o.longTurns++
		}
		// Native onset is held fixed. A positive native offset brings the
		// event earlier on the common timeline.
		delta := at - (native-residual-160)*48
		if abs(float64(delta)) > media.LiveRate/30 {
			o.wrong++
		}
		o.earlyMS += max(0, -delta) / 48
	}
	// Concurrent outage with one rejected desktop and a failed microphone.
	// Keep the final two seconds for bridge recovery.
	p.cursor = 112 * media.LiveRate
	p.rendered = p.cursor
	failed := p.active.source
	failed.transportFailed.Store(true)
	failed.track.Store(nil)
	p.active.audio.Add(ingest.PCM{Start: p.active.track.aligned(p.cursor, media.LiveRate), Samples: make([]float32, media.LiveRate*2)})
	var others []*source
	for _, v := range s.snapshot() {
		if v != failed && !v.profile.IsOfficial {
			others = append(others, v)
		}
	}
	for _, sec := range []int64{93, 94, 95} {
		s.observeContent(others[0], others[0].input.Load(), sec*ingest.Clock, content.Evidence{})
	}
	if others[0].admission.Load() != nil {
		t.Fatal("desktop admitted")
	}
	others[1].speech.Store(&speechView{version: 1, rmsOrigin: p.cursor / 3, rms: make([]float64, 160)})
	ref := s.sources["ref"]
	ref.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate})
	n := p.transportBridge(delay)
	if n == nil || n.source != ref || n.mode != "bridge" {
		t.Fatalf("unsafe bridge %+v", n)
	}
	start := p.cursor
	o.recoveryMS = (commitFixture(t, p, n) - start) / 48
	o.cuts++
	return o
}

func TestFaultMatrix(t *testing.T) {
	var prev observations
	t.Log("delay_s cuts timing_misses mean_early_ms recovery_ms mean_dwell_s long_turns")
	for _, d := range []int{12, 30, 60} {
		o := replayFaults(t, d)
		t.Logf("%d %d %d %.2f %d %.2f %d", d, o.cuts, o.wrong, o.meanEarly(), o.recoveryMS, o.dwell(), o.longTurns)
		if o.cuts < 8 || o.wrong != 0 || o.recoveryMS > 1000 || o.dwell() < 5 {
			t.Errorf("bad service at %ds", d)
		}
		if d > 12 && (o.meanEarly() >= prev.meanEarly() || o.longTurns <= prev.longTurns) {
			t.Errorf("no strict improvement at %ds", d)
		}
		prev = o
	}
}
