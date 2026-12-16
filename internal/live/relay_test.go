package live

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

func relaySpeech(src *source, start, end int64, text string) {
	seg := director.Segment{CasterID: src.profile.ID, StartMs: start, EndMs: end, SourceStart: start, SourceEnd: end, Text: text, CleanStart: true, CleanEnd: true}
	src.speech.Store(&speechView{version: 1, segments: []director.Segment{seg}})
	src.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{start * 16, end * 16}}})
}

func TestRelayAlternativesAndLateGuard(t *testing.T) {
	for _, d := range []int{12, 30, 60} {
		p := testProgramme(t, d)
		p.cursor = 20 * media.LiveRate
		p.rendered = p.cursor
		a, b := p.session.sources["a"], p.session.sources["b"]
		relaySpeech(p.active.source, 18000, 22100, "前排扛了太多伤害")
		relaySpeech(a, 21400, 26200, "这一波确实开得很漂亮")
		relaySpeech(b, 22280, 24400, "对面没有闪现了")
		// The planned pre-roll crosses speech, but a narrower pause is safe.
		p.active.track.lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{18000 * 16, 22155 * 16}}})
		n := p.plan()
		if n == nil || n.source != b || n.videoAt < 22210*48 || n.videoAt > 22225*48 {
			t.Fatalf("%d: missed safe alternate %+v", d, n)
		}
		n.slot = decodedSlot(b, n.newAt)
		addTone(p.active, n.oldAt)
		b.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{22000 * 16, 24400 * 16}}})
		if p.splice(n) || p.plan() != nil {
			t.Fatal("late speech did not revoke cut")
		}
	}
}

func TestRelayRejectsBridgeAndRepeat(t *testing.T) {
	for _, delay := range []int{12, 30, 60} {
		p := testProgramme(t, delay)
		p.cursor = 80 * media.LiveRate
		p.rendered = p.cursor
		relaySpeech(p.active.source, 76000, 80000, "对面已经交了闪现")
		a := p.session.sources["a"]
		relaySpeech(a, 81300, 84500, "对面已经交了闪现")
		if p.plan() != nil {
			t.Fatal("repeated call was selected")
		}
		for _, bad := range []director.Segment{
			{IsOfficialOnly: true, CleanStart: true, CleanEnd: true},
			{IsAdOrFiller: true, CleanStart: true, CleanEnd: true},
			{CleanStart: true}, {CleanEnd: true},
		} {
			bad.CasterID = "a"
			bad.StartMs, bad.EndMs = 81300, 84500
			a.speech.Store(&speechView{version: 1, segments: []director.Segment{bad}})
			if p.plan() != nil {
				t.Fatalf("long dwell bypassed filter %+v", bad)
			}
		}
		relaySpeech(a, 81300, 84500, "这一波可以反打")
		a.track.Load().lane.safety.Store(&nativeSpeechView{covered: 80300 * 16})
		if p.plan() != nil {
			t.Fatal("cut without confirmed pause")
		}
	}
}

func TestPendingDelayKeepsDirecting(t *testing.T) {
	p := testProgramme(t, 30)
	p.session.start = time.Now()
	p.session.SetDelay(60) // no material at the requested time yet
	p.cursor = 20 * media.LiveRate
	p.rendered = p.cursor
	relaySpeech(p.session.sources["b"], 22500, 25900, "这波上路能推塔")
	p.prepare()
	n := p.next
	if n == nil || n.mode != "mpc" || n.delay != 30 {
		t.Fatalf("blocked by delay request %+v", n)
	}
	p.prepare()
	if p.next != n {
		t.Fatal("outstanding request revoked its own cut")
	}
	p.session.SetDelay(12)
	p.prepare()
	if p.next == n {
		t.Fatal("stale plan after a new request")
	}
}

func TestRelayNativeClockAndCooldown(t *testing.T) {
	for _, delay := range []int{12, 30, 60} {
		p := testProgramme(t, delay)
		p.cursor = 10 * media.LiveRate
		p.rendered = p.cursor
		p.lastCut = p.rendered - (policy(delay).MinTurnMs-1000)*48
		relaySpeech(p.active.source, 8800, 11000, "上路已经到位")
		b := p.session.sources["b"]
		relaySpeech(b, 13000, 16000, "中路也在往上靠")
		b.track.Load().offset = 1500 * 16
		n := p.plan()
		if n == nil || n.videoAt != 11340*48 || n.oldAt-p.lastCut < policy(delay).MinTurnMs*48 {
			t.Fatalf("clock or dwell %+v", n)
		}
	}
}

func TestRelayRotatesAtCompleteSentences(t *testing.T) {
	for _, delay := range []int{12, 30, 60} {
		p := testProgramme(t, delay)
		var shots int
		for i := 0; i < 13; i++ {
			start := int64(8000 + i*7500)
			src := p.session.sources[[]string{"a", "b", "c"}[i%3]]
			relaySpeech(src, start, start+3550, []string{"对面下路没人守塔", "接下来可以去开龙", "射手正在往这里靠"}[i%3])
			p.cursor, p.rendered = (start-1500)*48, (start-1500)*48
			n := p.plan()
			if n == nil || n.source != src || n.videoAt != (start-160)*48 {
				t.Fatalf("%ds missed reply %d: %+v", delay, i, n)
			}
			commitFixture(t, p, n)
			shots++
		}
		if len(p.history) != shots {
			t.Fatal("missing exposure history")
		}
	}
}

func TestDirectHandoffNeedsBothPauses(t *testing.T) {
	p := testProgramme(t, 30)
	s := p.session
	s.opts.VADDLL = "fixture"
	s.start = time.Now().Add(-45 * time.Second)
	p.delay = 0
	p.cursor = 45 * media.LiveRate
	old := p.cursor + media.LiveFade/2
	relaySpeech(p.active.source, 43000, 47000, "对面上路在清兵线")
	p.prepareDirect(30)
	if p.next != nil {
		t.Fatal("automatic startup interrupted direct speech")
	}
	for _, src := range s.sources {
		relaySpeech(src, 12000, 18000, "还需要等一个大招")
	}
	p.lastPlan = time.Time{}
	p.prepareDirect(30)
	if p.next != nil {
		t.Fatal("automatic startup sought into speech")
	}
	a := s.sources["a"]
	relaySpeech(a, 14700, 15100, "")
	src, tr, at := p.delayedEntry(s.preferred(), 15*media.LiveRate, 30)
	if src != a || at != 15175*48 {
		t.Fatalf("expected closest safe pause, got %v %d", src, at)
	}
	n := &transition{source: a, track: tr, slot: decodedSlot(a, at), oldAt: old, videoAt: old, newAt: at, delay: 30, mode: "mode", guarded: true}
	addTone(p.active, old)
	relaySpeech(a, 15000, 15700, "")
	if p.splice(n) {
		t.Fatal("new speech during prewarm was ignored")
	}
}

func TestRelayExitOpportunity(t *testing.T) {
	p := testProgramme(t, 60)
	p.cursor, p.rendered = 20*media.LiveRate, 20*media.LiveRate
	a, b, c := p.session.sources["a"], p.session.sources["b"], p.session.sources["c"]
	relaySpeech(a, 22000, 29500, "一波兵线上来就要开团了")
	relaySpeech(b, 22000, 25200, "还要等射手来了才好打")
	relaySpeech(c, 27400, 30800, "这边可以绕后直接切后排")
	n := p.plan()
	if n == nil || n.source != b {
		t.Fatalf("missed two clean turns %+v", n)
	}
	commitFixture(t, p, n)
	p.cursor, p.rendered = 26*media.LiveRate, 26*media.LiveRate
	n = p.plan()
	if n == nil || n.source != c {
		t.Fatalf("missed reply %+v", n)
	}
}

// A -> X is available right now but both speakers are then occupied.
// Waiting for B -> C -> B keeps a third clean turn within the horizon.
func TestRelayLooksBeyondFirstExit(t *testing.T) {
	p := fixtureProgramme(t, 60, 115, "ref", "a", "x", "b", "c")
	p.cursor, p.rendered = 20*media.LiveRate, 20*media.LiveRate
	a, x, b, c := p.session.sources["a"], p.session.sources["x"], p.session.sources["b"], p.session.sources["c"]
	relaySpeech(p.active.source, 24000, 29500, "对面这里还有人")
	relaySpeech(a, 22000, 25000, "中路先推掉一塔")
	relaySpeech(x, 28000, 31000, "等下一个大招")
	relaySpeech(b, 32000, 35000, "这个时间可以开龙")
	relaySpeech(c, 38000, 41000, "上路已经到了河道")
	b.speech.Load().segments = append(b.speech.Load().segments, director.Segment{CasterID: "b", StartMs: 46000, EndMs: 49000, Text: "对方的射手交闪了", CleanStart: true, CleanEnd: true})
	for src, span := range map[*source]speechSpan{a: {29000 * 16, 75000 * 16}, x: {31500 * 16, 75000 * 16}, b: {46000 * 16, 49000 * 16}} {
		v := src.track.Load().lane.safety.Load()
		v.raw = append(v.raw, span)
	}
	if n := p.plan(); n != nil {
		t.Fatalf("committed to a blocked route %+v", n)
	}
	p.cursor, p.rendered = 30*media.LiveRate, 30*media.LiveRate
	if n := p.plan(); n == nil || n.source != b {
		t.Fatalf("lost the viable route %+v", n)
	}
}

func TestRelaySeamNativeIntervals(t *testing.T) {
	p := testProgramme(t, 60)
	a, b := p.active.track, p.session.sources["a"].track.Load()
	// A 112ms pause leaves only 2ms after the two 55ms guards.
	a.lane.safety.Store(&nativeSpeechView{covered: 12000 * 16, raw: []speechSpan{{8000 * 16, 10002 * 16}, {10114 * 16, 10900 * 16}}})
	b.lane.safety.Store(&nativeSpeechView{covered: 12000 * 16, raw: []speechSpan{{10800 * 16, 11300 * 16}}})
	seam, ok := relaySeam(a, b, 10640*48, 9900*48, 10744*48, 10744*48)
	if !ok || seam < 10057*48 || seam > 10059*48 {
		t.Fatalf("missed safe sub-grid seam: %d", seam)
	}
	// A previous interjection on B must not slip into the longer lead.
	b.lane.safety.Store(&nativeSpeechView{covered: 12000 * 16, raw: []speechSpan{{10200 * 16, 10400 * 16}, {10800 * 16, 11300 * 16}}})
	if _, ok = relaySeam(a, b, 10640*48, 9900*48, 10744*48, 10744*48); ok {
		t.Fatal("included earlier speech")
	}
}

// A burst of PCM can advance the master faster than the wall-clock
// throttle. A newly reachable seam should be planned before it expires.
func TestRelayPlansWhileBufferFills(t *testing.T) {
	p := testProgramme(t, 60)
	p.cursor, p.rendered = 12*media.LiveRate, 12*media.LiveRate
	p.lastPlan = time.Now()
	p.lastMPC = p.lastPlan
	p.plannedThrough = p.rendered
	b := p.session.sources["b"]
	relaySpeech(b, 15800, 19000, "河道的视野已经排完了")
	p.prepare()
	if p.next != nil {
		t.Fatal("replanned without advancing")
	}
	p.cursor += 2 * media.LiveRate
	p.rendered += 2 * media.LiveRate
	p.emitted = p.rendered // leave opening a real decoder to the replay
	p.prepare()
	if p.next == nil || p.next.source != b || p.next.videoAt != 15640*48 {
		t.Fatalf("missed turn while catching up: %+v", p.next)
	}
}

// A small clock update may still move the protected edge into the next
// word. Exercise both directions and keep the original decoder mapping.
func TestTierBufferDelayRechecksBothClocks(t *testing.T) {
	for _, tc := range []struct {
		name             string
		prepared, latest int
		want             bool
	}{{"latest-near-speech", 0, 20, false}, {"slot-near-speech", 20, 0, false}, {"both-clear", 0, 5, true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := testProgramme(t, 60)
			const old, at = 10 * media.LiveRate, 40 * media.LiveRate
			a := p.session.sources["a"]
			relaySpeech(a, 40065, 41000, "")
			tr := a.track.Load()
			tr.offset = float64(tc.prepared * 16)
			n := &transition{source: a, track: tr, slot: decodedSlot(a, at), oldAt: old, videoAt: old, newAt: at, delay: 30, mode: "delay"}
			addTone(p.active, old)
			latest := *tr
			latest.offset = float64(tc.latest * 16)
			a.track.Store(&latest)
			if got := p.splice(n); got != tc.want {
				t.Fatalf("splice = %t, want %t", got, tc.want)
			}
			if !tc.want && (p.delay != 60 || len(p.session.scenes) != 0 || p.rendered != 0) {
				t.Fatal("failed guard changed programme state")
			}
		})
	}
}

func TestBridgeRechecksLatestClock(t *testing.T) {
	for _, tc := range []struct {
		name             string
		prepared, latest int
		want             bool
	}{{"latest-near-speech", 0, 20, false}, {"slot-near-speech", 20, 0, false}, {"both-clear", 0, 5, true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := testProgramme(t, 60)
			const at = 40 * media.LiveRate
			ref := p.active.source
			relaySpeech(ref, 40065, 41000, "")
			// Simulate same-source track version update (e.g. step jump).
			prepared := *ref.track.Load()
			prepared.version = 2
			prepared.offset = float64(tc.prepared * 16)
			latest := prepared
			latest.offset = float64(tc.latest * 16)
			ref.track.Store(&latest)
			n := &transition{source: ref, track: &prepared, slot: decodedSlot(ref, at), oldAt: at, videoAt: at, newAt: at, delay: 60, mode: "bridge"}
			addTone(p.active, at)
			if got := p.splice(n); got != tc.want {
				t.Fatalf("bridge splice = %t, want %t", got, tc.want)
			}
			if !tc.want && (len(p.session.scenes) != 0 || p.rendered != 0) {
				t.Fatal("failed bridge guard changed programme state")
			}
		})
	}
}
