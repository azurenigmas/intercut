package live

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

func TestCertificationUsesFrozenSessionClockOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset int64
		drift  float64
		extra  int64
	}{{"ahead", 32000, 0, 0}, {"behind", -32000, 0, 0}, {"drifting", 32000, .000125, 6}} {
		t.Run(tc.name, func(t *testing.T) {
			p := hlProgramme(t, 30, 60, "ref", "a")
			s := p.session
			src := s.sources["a"]
			clock := *src.track.Load()
			clock.offset, clock.at, clock.drift = float64(tc.offset), 160000, tc.drift
			src.track.Store(&clock)
			ns, ne := int64(160000)+tc.offset, int64(208000)+tc.offset+tc.extra
			seg := segOf("a", 10000, 13000, "这波风暴龙王我们打得太赚了", 1.2)
			seg.SourceStart, seg.SourceEnd = ns/16, ne/16
			src.speech.Store(&speechView{version: clock.version, segments: []director.Segment{seg}, natives: []speechSpan{{Start: ns, End: ne}}})
			playBlocks(p, src, 7000, 27000, 10000)
			const end = 33 * media.LiveRate
			p.certify(end - 1)
			if len(s.heardList) != 0 {
				t.Fatal("utterance certified before its last sample")
			}
			p.certify(end)
			if len(s.heardList) != 1 || s.heardList[0].oStart != 30*media.LiveRate || s.heardList[0].oEnd != end {
				t.Fatalf("incorrect projection %+v", s.heardList)
			}
		})
	}
}

func TestSameCasterSeekExcludesSkippedRelay(t *testing.T) {
	p := hlProgramme(t, 60, 190, "ref", "a", "b")
	a := p.session.sources["a"]
	p.active = decodedSlot(a, 0)
	old, next := int64(100*media.LiveRate), int64(130*media.LiveRate)
	commitFixture(t, p, &transition{source: a, track: a.track.Load(), oldAt: old, videoAt: old, newAt: next, delay: 30, mode: "delay"})
	if p.lastCut != 0 || p.semanticEntry != next+media.LiveFade/2 {
		t.Fatalf("exposure=%d semantic entry=%d", p.lastCut, p.semanticEntry)
	}
	pc := planContext{delay: 30, startMS: (p.semanticEntry + 47) / 48, endMS: 145000}
	to := director.LiveTurn{Segment: segOf("b", 134000, 136000, "对面风暴龙王这一波血亏", 1.2)}
	for _, start := range []int64{128000, 130000, 131000} {
		setSpeech(a, segOf("a", start, start+1000, "这波风暴龙王我们打得太赚了", 1.2))
		p.session.speechRev.Add(1)
		bonus, _ := p.firstHopBonus(pc, "a", to, &transition{oldAt: 133500 * 48})
		if (bonus > 0) != (start == 131000) {
			t.Fatalf("start=%d bonus=%f", start, bonus)
		}
	}
}

func TestRefreshFreezesHeardAtDeliveredBoundary(t *testing.T) {
	p := hlProgramme(t, 30, 60, "ref", "a")
	s := p.session
	s.PictureForGeneration(0, 5*time.Second)
	if s.heardUpper() != 0 {
		t.Fatal("no emitted block yet")
	}
	p.emitted = media.LiveRate
	s.emittedTo.Store(p.emitted)
	if s.heardUpper() != 0 {
		t.Fatal("earlier progress report credited a future block")
	}
	s.PictureForGeneration(0, 5*time.Second)
	s.RequestRefresh()
	s.PictureForGeneration(0, 8*time.Second)
	if s.heard.Load() != media.LiveRate {
		t.Fatal("old progress escaped refresh")
	}
	p.emitted += media.LiveRate
	s.emittedTo.Store(p.emitted)
	p.resetOutput()
	if p.emitted != media.LiveRate || s.emittedTo.Load() != p.emitted || s.heard.Load() != p.emitted {
		t.Fatal("restart counted the discarded prefetch")
	}
}
