package live

import (
	"math"
	"slices"
	"testing"

	"github.com/azurenigmas/intercut/internal/media"
)

func TestPauseLevels(t *testing.T) {
	rms := make([]float64, 200)
	probs := make([]float32, 400)
	for i := range rms {
		rms[i] = .1
	}
	for i := 95; i < 105; i++ {
		rms[i] = .02
	}
	a := pauseLevels(rms, probs, nil)
	if a[0] <= 1 || a[399] <= 1 || a[100] <= 1 || a[200] >= 1 {
		t.Fatal("missing coverage or unverified acoustic valley")
	}
	for i := range rms {
		rms[i] *= .2
	}
	b := pauseLevels(rms, probs, nil)
	if math.Abs(float64(a[200]-b[200])) > .001 {
		t.Fatal("fixed gain changed the decision")
	}
	for i := 198; i < 204; i++ {
		probs[i] = .84
	}
	if pauseLevels(rms, probs, nil)[200] <= 1 || pauseLevels(rms, probs[:202], nil)[200] <= 1 {
		t.Fatal("speech or truncated classifier output admitted")
	}
	probs[200] = float32(math.NaN())
	if pauseLevels(rms, probs, nil)[200] <= 1 {
		t.Fatal("non-finite result admitted")
	}
	if pauseLevels(rms, nil, nil)[200] >= 1 {
		t.Fatal("strong valley lost in RMS-only fallback")
	}
}

func TestRelayFrameClockAtCommit(t *testing.T) {
	for _, delay := range []int{12, 30, 60} {
		for _, out := range []bool{false, true} {
			p := testProgramme(t, delay)
			p.cursor, p.rendered = 20*media.LiveRate, 20*media.LiveRate
			src := p.session.sources["b"]
			relaySpeech(src, 21800, 24800, "对方打野正在靠近")
			n := p.plan()
			if n == nil {
				t.Fatal("missing initial plan")
			}
			n.slot = decodedSlot(src, n.newAt)
			addTone(p.active, n.oldAt)
			if out {
				src = p.active.source
			}
			updated := *src.track.Load()
			updated.offset += 34 * 16
			src.track.Store(&updated)
			if p.splice(n) {
				t.Fatal("late offset larger than one frame admitted")
			}
			if out && p.retime() == nil {
				t.Fatal("ordinary editing stalled below old recovery threshold")
			}
		}
	}
}

func TestRelayQuietAlternativeAndRevalidation(t *testing.T) {
	p := testProgramme(t, 60)
	p.cursor, p.rendered = 20*media.LiveRate, 20*media.LiveRate
	src := p.session.sources["b"]
	relaySpeech(src, 22000, 25300, "对方的射手交闪了")
	tr := src.track.Load()
	base := *tr.lane.safety.Load()
	m := &pauseMap{origin: 20 * analysisRate, levels: make([]float32, 400), speech: make([]float32, 400)}
	for i := 110; i < 122; i++ {
		m.levels[i] = 2
	}
	base.pauses = m
	tr.lane.safety.Store(&base)
	n := p.plan()
	if n == nil || n.videoAt >= 21760*48 || n.videoAt < 21500*48 {
		t.Fatalf("missed quieter position %+v", n)
	}
	n.slot = decodedSlot(src, n.newAt)
	addTone(p.active, n.oldAt)
	changed := base
	late := *m
	late.speech = slices.Clone(m.speech)
	for i := 110; i < 116; i++ {
		late.speech[i] = .94
	}
	changed.pauses = &late
	tr.lane.safety.Store(&changed)
	if p.splice(n) {
		t.Fatal("ignored newly detected interjection in pre-roll")
	}
	late.speech = nil
	late.levels = slices.Clone(m.levels)
	for i := range late.levels {
		late.levels[i] = 2
	}
	if p.splice(n) || p.plan() != nil {
		t.Fatal("accepted an unverified fade")
	}
}

func BenchmarkPauseLevels(b *testing.B) {
	rms := make([]float64, 3750)
	for i := range rms {
		rms[i] = .1
	}
	probs := make([]float32, 2*len(rms))
	b.ReportAllocs()
	for b.Loop() {
		pauseLevels(rms, probs, nil)
	}
}

func TestRelayShortTierRecentlyClosedReply(t *testing.T) {
	p := testProgramme(t, 12)
	p.cursor, p.rendered = 20*media.LiveRate, 20*media.LiveRate
	b := p.session.sources["b"]
	relaySpeech(b, 20600, 27764, "对方的射手交闪了")
	for _, src := range []*source{p.active.source, b} {
		tr := src.track.Load()
		v := *tr.lane.safety.Load()
		v.pauses = &pauseMap{origin: 19 * analysisRate, levels: make([]float32, 200)}
		tr.lane.safety.Store(&v)
	}
	if n := p.plan(); n == nil || n.source != b || n.videoAt != 20440*48 {
		t.Fatalf("missed closed reply near short-tier horizon: %+v", n)
	}
	relaySpeech(b, 20600, 28001, "对方的射手交闪了")
	if n := p.plan(); n != nil {
		t.Fatal("reply beyond recognition horizon")
	}
}

func TestSileroGuardsBothHalfBlocks(t *testing.T) {
	rms := make([]float64, 100)
	for i := range rms {
		rms[i] = .1
	}
	for i := 46; i <= 54; i++ {
		rms[i] = .012
	}
	ten := make([]float32, 2*len(rms))
	silero := make([]float32, len(rms))
	check := func(x []float32, want bool) {
		t.Helper()
		costs := pauseLevels(rms, ten, x)
		for _, i := range []int{100, 101} {
			if (costs[i] <= 1) != want {
				t.Fatal(i, costs[i], want)
			}
		}
	}
	check(nil, true)
	check(silero, true)
	check(silero[:51], false)
	silero[49], silero[50], silero[51] = .6, .5, .4
	check(silero, false)
	silero[50] = .24
	check(silero, true)
	silero[52] = .7
	check(silero, false)
	silero[52] = 0
	silero[50] = float32(math.NaN())
	check(silero, false)
}

func TestRelayOnsetHeadroomAndInvalidLead(t *testing.T) {
	p := testProgramme(t, 60)
	tr := p.session.sources["b"].track.Load()
	m := &pauseMap{levels: make([]float32, 200), speech: make([]float32, 200)}
	tr.lane.safety.Store(&nativeSpeechView{pauses: m, covered: 3 * analysisRate})
	const onset = 2500 * 48
	through := int64(onset - onsetGuardMS*48)
	if got := relayLatest(tr, through); got != onset-144*48 {
		t.Fatal(got)
	}
	if !tr.clearLead(1500*48, through) {
		t.Fatal("quiet pre-roll rejected")
	}
	m.speech[111] = float32(math.NaN())
	if tr.clearLead(1500*48, through) {
		t.Fatal("unmeasured pre-roll admitted")
	}
}
