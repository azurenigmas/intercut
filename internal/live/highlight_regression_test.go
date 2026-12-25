package live

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

// officialAddSegments replaces the official speech view while keeping its
// RMS envelope, so text-overlap evidence can arrive late.
func officialAddSegments(src *source, segs ...director.Segment) {
	old := src.speech.Load()
	v := &speechView{version: src.track.Load().version}
	if old != nil {
		v.rms, v.rmsOrigin = old.rms, old.rmsOrigin
	}
	for i := range segs {
		segs[i].CasterID = src.profile.ID
	}
	v.segments = segs
	src.speech.Store(v)
}

func noiseData(seed uint32, n int) []float32 {
	data := make([]float32, n)
	x := seed
	for i := range data {
		x = x*1664525 + 1013904223
		data[i] = float32(int32(x>>8)-0x800000) / float32(1<<23) * 0.2
	}
	return data
}

func setPCMData(src *source, data []float32, seconds int64) {
	l := src.track.Load().lane
	l.pcm = ingest.NewPCMBuffer(1, (seconds+5)*analysisRate)
	l.pcm.Add(ingest.PCM{Start: 0, Samples: data})
}

// A content boundary observed at ingest time already separates sentences on
// the aligned timeline, even though a delayed programme only hears both
// sides later (including late ASR results). Certification order alone must
// never let a reversal cross the boundary.
func TestReversalBoundaryUsesAlignedTimelineNotCertification(t *testing.T) {
	build := func(boundaryMS int64) *programme {
		p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
		s := p.session
		officialEnergyBands(s.sources["ref"], 0, 70000, [][2]int64{{48000, 56000}})
		setSpeech(s.sources["a"], segOf("a", 42000, 45000, "这条风暴龙王我们必拿", 1.2))
		setSpeech(s.sources["b"], segOf("b", 48200, 51200, "这条风暴龙王竟然被对面抢了", 1.2))
		// The replay starts mid-window; ingest observes it long before the
		// 30 s delayed programme plays either sentence.
		s.noteContentBoundary(content.Evidence{Feature: "replay", Score: 0.9}, boundaryMS)
		playBlocks(p, s.sources["a"], 41000, 41000, 6000)
		playBlocks(p, s.sources["b"], 47000, 47000, 5500)
		setHeard(s, 50000*48)
		p.settle(true)
		// The transcript of the response arrives late.
		s.speechRev.Add(1)
		setHeard(s, 54000*48)
		p.settle(true)
		return p
	}
	boomerangs := func(p *programme) int {
		n := 0
		for _, ev := range p.session.Highlights() {
			if ev.Kind == HighlightBoomerang {
				n++
			}
		}
		return n
	}
	// Boundary between the two sentences blocks the pair although both are
	// certified after the boundary was observed.
	if p := build(46000); boomerangs(p) != 0 {
		t.Fatal("reversal paired across a timeline boundary observed before certification")
	}
	// Boundary inside the response also blocks it.
	if p := build(49000); boomerangs(p) != 0 {
		t.Fatal("reversal paired when the boundary falls inside the response")
	}
	// A boundary before the assertion opens a new context that both share.
	if p := build(40000); boomerangs(p) != 1 {
		t.Fatal("reversal inside one context was rejected")
	}
}

// A shared official bed is never two independent peer votes, even when the
// official branch supplies Off evidence and no official transcript exists.
func TestPeersSharedOfficialBedNeverCountsEvenWithOff(t *testing.T) {
	build := func(shared bool) *programme {
		p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
		s := p.session
		officialEnergy(s.sources["ref"], 0, 50000, 31000, 36000)
		texts := map[string]string{"a": "大家注意保持站位", "b": "这边先稳住局面"}
		data := map[string][]float32{}
		if shared {
			seed := noiseData(4242, (130+5)*analysisRate)
			for _, id := range []string{"ref", "a", "b"} {
				data[id] = seed
			}
		} else {
			data["ref"] = noiseData(9003, (130+5)*analysisRate)
			data["a"] = noiseData(9001, (130+5)*analysisRate)
			data["b"] = noiseData(9002, (130+5)*analysisRate)
		}
		for id, d := range data {
			setPCMData(s.sources[id], d, 130)
		}
		for i, id := range []string{"a", "b"} {
			src := s.sources[id]
			setNoisyRMS(src, 0, 50000, 32000+int64(i)*100, 33600+int64(i)*100, uint32(11+i*97), 0.25)
			var prior []director.Segment
			for k := 0; k < 6; k++ {
				q := segOf(src.profile.ID, 12000+int64(k)*1500, 13000+int64(k)*1500,
					[]string{"甲方独有说法", "乙方另外表述"}[i]+itoa(k), 1.0)
				q.RMSdB = -42
				prior = append(prior, q)
			}
			loud := segOf(src.profile.ID, 32000+int64(i)*100, 33600+int64(i)*100, texts[id], 1.2)
			loud.RMSdB = -28
			prior = append(prior, loud)
			setSpeech(src, prior...)
		}
		playBlocks(p, s.sources["a"], 19000, 19000, 21000)
		setHeard(s, 38000*48)
		p.settle(true)
		return p
	}
	// Off is valid, but both rooms carry the same official audio: the waveform
	// check rejects them as peers and no cue exists, so nothing is recorded.
	if evs := build(true).session.Highlights(); len(evs) != 0 {
		t.Fatalf("shared official bed counted as independent peers: %+v", evs)
	}
	// Independent room audio passes the same check while Off stays valid, so
	// skipping the waveform check for Off-valid windows would have changed
	// the earlier result.
	evs := build(false).session.Highlights()
	if len(evs) != 1 {
		t.Fatalf("independent peers with Off were rejected: %+v", evs)
	}
	tags := strings.Join(evs[0].EvidenceTags, ",")
	if !strings.Contains(tags, "off") || !strings.Contains(tags, "peers") {
		t.Fatalf("unexpected tags %v", evs[0].EvidenceTags)
	}
	if evs[0].Score < 0.749 || evs[0].Score > 0.751 {
		t.Fatalf("unexpected Off+Peers score %v", evs[0].Score)
	}
}

// Late crosstalk evidence retracts an already published false positive:
// reclassification failure removes the candidate instead of merely skipping
// a resubmission, and M3 planning uses the marked snapshot.
func TestLateCrosstalkEvidenceRetractsEvent(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	var logBuf bytes.Buffer
	s.opts.HighlightLog = &logBuf
	s.hl = newHighlightState(s, true, false)
	s.emitHighlightProtocol()
	officialEnergy(s.sources["ref"], 0, 40000, 29000, 34000)
	setSpeech(s.sources["a"], segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	playBlocks(p, s.sources["a"], 19000, 19000, 21000)
	setHeard(s, 36000*48)
	p.settle(true)
	events := s.Highlights()
	if len(events) != 1 || events[0].Kind != HighlightClimax {
		t.Fatalf("setup failed: %+v", events)
	}
	if !s.authorizeHighlight(events[0].ID, events[0].Revision) {
		t.Fatal("control authorization failed")
	}
	// The official transcript arrives late with the same words at the same
	// time: the anchor is crosstalk, not independent commentary.
	officialAddSegments(s.sources["ref"], segOf("ref", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	s.speechRev.Add(1)
	p.settle(true)
	if evs := s.Highlights(); len(evs) != 0 {
		t.Fatalf("crosstalk evidence did not retract the event: %+v", evs)
	}
	if s.authorizeHighlight(events[0].ID, events[0].Revision) {
		t.Fatal("retracted event was still authorized")
	}
	src := s.sources["a"]
	relocked := *src.track.Load()
	relocked.version++
	src.track.Store(&relocked)
	setSpeech(src)
	s.speechRev.Add(1)
	p.settle(true)
	if len(s.Highlights()) != 0 {
		t.Fatal("re-lock resurrected a previously rejected playback")
	}
	_ = s.closeHighlightLog()
	log := logBuf.String()
	if !strings.Contains(log, `"op":"revoke"`) {
		t.Fatalf("retraction not logged: %s", log)
	}
	if strings.Count(log, `"op":"create"`) != 1 {
		t.Fatalf("retraction caused a duplicate create: %s", log)
	}
}

func TestM3PlanningUsesMarkedSetup(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	officialEnergy(s.sources["ref"], 0, 46000, 39000, 44000)
	setSpeech(s.sources["a"], segOf("a", 30000, 33000, "这条风暴龙王我们必拿", 1.2))
	playBlocks(p, s.sources["a"], 29000, 29000, 6000)
	setHeard(s, 34000*48)
	p.settle(true)
	if len(s.heardList) != 1 {
		t.Fatalf("assertion not heard: %d", len(s.heardList))
	}
	b := s.sources["b"]
	setSpeech(b, segOf("b", 40400, 43400, "这条风暴龙王竟然被对面抢了", 1.2))
	to := director.LiveTurn{Segment: segOf("b", 40400, 43400, "这条风暴龙王竟然被对面抢了", 1.2)}
	tr := &transition{source: b, track: b.track.Load(), oldAt: 41900 * 48, newAt: 41900 * 48, videoAt: 41900 * 48, mode: "mpc"}
	pc := planContext{delay: 30, startMS: 30000, endMS: 46000}
	bonus, kind := p.firstHopBonus(pc, "a", to, tr)
	if bonus <= 0 || kind != "boomerang" {
		t.Fatalf("control planning bonus missing: %v %q", bonus, kind)
	}
	// Late official transcript proves the assertion was official crosstalk.
	officialAddSegments(s.sources["ref"], segOf("ref", 30000, 33000, "这条风暴龙王我们必拿", 1.2))
	s.speechRev.Add(1)
	if bonus, kind := p.firstHopBonus(pc, "a", to, tr); bonus != 0 || kind != "" {
		t.Fatalf("crosstalk setup earned a planning bonus: %v %q", bonus, kind)
	}
}

// An incomplete transcript (unclean boundary) never becomes a heard anchor
// or reversal phrase, so it cannot generate a highlight with Off alone.
func TestIncompleteSentenceCannotBecomeHighlight(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		cleanStart, cleanEnd bool
	}{
		{"unclean-end", true, false},
		{"unclean-start", false, true},
		{"unclean-both", false, false},
	} {
		p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
		s := p.session
		officialEnergy(s.sources["ref"], 0, 40000, 29000, 34000)
		seg := segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2)
		seg.CleanStart, seg.CleanEnd = tc.cleanStart, tc.cleanEnd
		setSpeech(s.sources["a"], seg)
		playBlocks(p, s.sources["a"], 19000, 19000, 21000)
		setHeard(s, 36000*48)
		p.settle(true)
		if len(s.heardList) != 0 {
			t.Fatalf("%s: incomplete sentence certified: %+v", tc.name, s.heardList)
		}
		if evs := s.Highlights(); len(evs) != 0 {
			t.Fatalf("%s: incomplete sentence produced an event: %+v", tc.name, evs)
		}
	}
	// Control: the same sentence with clean boundaries does qualify.
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	officialEnergy(s.sources["ref"], 0, 40000, 29000, 34000)
	setSpeech(s.sources["a"], segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	playBlocks(p, s.sources["a"], 19000, 19000, 21000)
	setHeard(s, 36000*48)
	p.settle(true)
	if len(s.Highlights()) != 1 {
		t.Fatal("complete sentence control failed")
	}
	// A reversal needs both phrases complete: an unclean response is never
	// certified and cannot pair even with a clean assertion.
	p2 := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s2 := p2.session
	officialEnergyBands(s2.sources["ref"], 0, 60000, [][2]int64{{48000, 52000}})
	setSpeech(s2.sources["a"], segOf("a", 42000, 45000, "这条风暴龙王我们必拿", 1.2))
	setSpeech(s2.sources["b"], segOf("b", 48200, 51200, "这条风暴龙王竟然被对面抢了", 1.2))
	unclean := segOf("b", 48200, 51200, "这条风暴龙王竟然被对面抢了", 1.2)
	unclean.CleanEnd = false
	setSpeech(s2.sources["b"], unclean)
	playBlocks(p2, s2.sources["a"], 41000, 41000, 6000)
	playBlocks(p2, s2.sources["b"], 47000, 47000, 5500)
	setHeard(s2, 54000*48)
	p2.settle(true)
	for _, ev := range s2.Highlights() {
		if ev.Kind == HighlightBoomerang {
			t.Fatalf("unclean response formed a reversal: %+v", ev)
		}
	}
}

// Unchanged inputs skip evidence recomputation entirely; a chat update only
// reclassifies from cached Off/Peers; a new analysis version invalidates and
// recomputes.
func TestHighlightEvidenceCacheIsIncremental(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	s.start = time.Now().Add(-40 * time.Second)
	officialEnergy(s.sources["ref"], 0, 40000, 29000, 34000)
	setSpeech(s.sources["a"], segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	playBlocks(p, s.sources["a"], 19000, 19000, 21000)
	setHeard(s, 36000*48)
	p.settle(true)
	if len(s.Highlights()) != 1 {
		t.Fatal("setup failed")
	}
	base := s.rt.evidenceComputes.Load()
	if base == 0 {
		t.Fatal("evidence was never computed")
	}
	for i := 0; i < 20; i++ {
		p.settle(true)
	}
	if got := s.rt.evidenceComputes.Load(); got != base {
		t.Fatalf("unchanged inputs recomputed evidence: %d -> %d", base, got)
	}
	// Chat evidence arrives in the anchor window: evidence components stay
	// cached, only chat recombines and reclassifies. The real session source
	// qualifications and their tracking version (1) feed the scoring radar.
	qa := s.sources["a"].track.Load().qualification()
	qb := s.sources["b"].track.Load().qualification()
	if qa == nil || qb == nil || !qa.valid() || !qb.valid() {
		t.Fatal("missing live session qualifications")
	}
	if s.sources["a"].track.Load().version != 1 {
		t.Fatalf("unexpected fixture version %d", s.sources["a"].track.Load().version)
	}
	for i := int64(0); i < 12; i++ {
		for k := 0; k < 3; k++ {
			msgA := "a-" + itoa64(i) + "-" + itoa64(int64(k))
			msgB := "b-" + itoa64(i) + "-" + itoa64(int64(k))
			if !s.chat.addQualifiedMessage(qa, 1, msgA, i*2000) || !s.chat.addQualifiedMessage(qb, 1, msgB, i*2000) {
				t.Fatal("baseline chat contribution rejected")
			}
		}
	}
	for i := int64(14); i <= 15; i++ {
		for k := 0; k < 8; k++ {
			msgA := "a-" + itoa64(i) + "-" + itoa64(int64(k))
			msgB := "b-" + itoa64(i) + "-" + itoa64(int64(k))
			if !s.chat.addQualifiedMessage(qa, 1, msgA, i*2000) || !s.chat.addQualifiedMessage(qb, 1, msgB, i*2000) {
				t.Fatal("burst chat contribution rejected")
			}
		}
	}
	p.settle(true)
	if got := s.rt.evidenceComputes.Load(); got != base {
		t.Fatalf("chat-only change recomputed Off/Peers: %d -> %d", base, got)
	}
	evs := s.Highlights()
	if len(evs) != 1 || !strings.Contains(strings.Join(evs[0].EvidenceTags, ","), "chat") {
		t.Fatalf("chat evidence not applied: %+v", evs)
	}
	if evs[0].Score < 0.89 || evs[0].Score > 0.91 {
		t.Fatalf("unexpected Off+Cue+Chat score %v", evs[0].Score)
	}
	// A new transcript outside this window must leave its evidence intact.
	setSpeech(s.sources["b"], segOf("b", 68000, 70000, "上路带线", 1.0))
	s.speechRev.Add(1)
	p.settle(true)
	if got := s.rt.evidenceComputes.Load(); got != base {
		t.Fatalf("out-of-window transcript invalidated cached signals: %d -> %d", base, got)
	}
	// An overlapping peer changes only the peer signal.
	setSpeech(s.sources["b"], segOf("b", 31000, 32000, "上路带线", 1.0))
	s.speechRev.Add(1)
	p.settle(true)
	if got := s.rt.evidenceComputes.Load(); got != base+1 {
		t.Fatalf("peer update did not invalidate exactly one signal: %d -> %d", base, got)
	}
}

// Re-clustering is incremental: a change in one continuity leaves other
// continuity clusters, their ids and revisions untouched.
func TestHighlightIndexOnlyTouchesChangedContinuity(t *testing.T) {
	s := &Session{ctx: t.Context(), start: time.Now(), runID: 31}
	s.replay = newReplayHistory()
	hl := newHighlightState(s, false, false)
	s.hl = hl
	mk := func(ident string, peakMS int64, score float64, continuity uint64) highlightPayload {
		peak := peakMS * media.LiveRate / 1000
		return highlightPayload{key: playbackKey{epoch: 1, start: peak}, ident: ident, content: ident, kind: HighlightClimax,
			score: score, peak: peak, coreStart: peak - 1000, coreEnd: peak + 1000, start: peak - 2000, end: peak + 2000,
			epoch: 1, continuity: continuity}
	}
	if ops := hl.submit(mk("a1", 1000, 0.7, 1)); len(ops) != 1 || ops[0].op != "create" || ops[0].snap.id != 1 {
		t.Fatalf("first cluster: %+v", ops)
	}
	if ops := hl.submit(mk("b1", 20000, 0.7, 2)); len(ops) != 1 || ops[0].op != "create" || ops[0].snap.id != 2 {
		t.Fatalf("second cluster: %+v", ops)
	}
	rev1 := hl.snapshots()
	var revOf1 uint64
	for _, c := range rev1 {
		if c.id == 1 {
			revOf1 = c.revision
		}
	}
	// A merged candidate in continuity 2 only rebuilds that continuity.
	ops := hl.submit(mk("b2", 22000, 0.8, 2))
	if len(ops) != 1 || ops[0].op != "update" || ops[0].snap.id != 2 {
		t.Fatalf("continuity 2 update: %+v", ops)
	}
	for _, c := range hl.snapshots() {
		if c.id == 1 && c.revision != revOf1 {
			t.Fatalf("clean continuity cluster was rebuilt: %+v", c)
		}
	}
	// Retracting the continuity 2 candidate leaves continuity 1 untouched.
	desired := map[playbackKey][]highlightPayload{
		{epoch: 1, start: 20000 * media.LiveRate / 1000}: nil,
		{epoch: 1, start: 22000 * media.LiveRate / 1000}: nil,
	}
	ops = hl.syncPlaybacks(desired)
	for _, pe := range ops {
		if pe.snap.id == 1 {
			t.Fatalf("unrelated continuity changed during retraction: %+v", pe)
		}
	}
	for _, c := range hl.snapshots() {
		if c.id == 1 && c.revision != revOf1 {
			t.Fatalf("clean continuity revision changed: %+v", c)
		}
	}
}

// M3 planning compares the heard assertion's aligned timeline end with the
// candidate response's aligned timeline start. After a delayed jump the
// output timeline (O) differs from the aligned timeline (A); mixing them
// would wrongly reject an already heard setup.
func TestM3PlanningSetupCoverageUsesAlignedTimeline(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	officialEnergy(s.sources["ref"], 0, 70000, 47000, 54000)
	setSpeech(s.sources["a"], segOf("a", 42000, 45000, "这条风暴龙王我们必拿", 1.2))
	// Played after a delayed jump: A is [42000,48000) but O is [102000,108000).
	playBlocks(p, s.sources["a"], 42000, 102000, 6000)
	setHeard(s, 106000*48)
	p.settle(true)
	if len(s.heardList) != 1 {
		t.Fatalf("assertion not certified: %d", len(s.heardList))
	}
	hb := s.heardList[0]
	if hb.endMS != 45001 && hb.endMS != 45000 {
		t.Fatalf("unexpected aligned end %d", hb.endMS)
	}
	if hb.oEnd < 102000*48 {
		t.Fatalf("unexpected output position %d", hb.oEnd)
	}
	b := s.sources["b"]
	setSpeech(b, segOf("b", 48200, 51200, "这条风暴龙王竟然被对面抢了", 1.2))
	to := director.LiveTurn{Segment: segOf("b", 48200, 51200, "这条风暴龙王竟然被对面抢了", 1.2)}
	tr := &transition{source: b, track: b.track.Load(), oldAt: 48100 * 48, newAt: 48100 * 48, videoAt: 48100 * 48, mode: "mpc"}
	pc := planContext{delay: 30, startMS: 30000, endMS: 60000}
	bonus, kind := p.firstHopBonus(pc, "a", to, tr)
	if bonus <= 0 || kind != "boomerang" {
		t.Fatalf("already heard setup after a delayed jump was rejected: %v %q (setup O end %d, response A start %d)",
			bonus, kind, hb.oEnd, to.StartMs)
	}
	// A response that starts before the assertion ends on the aligned
	// timeline is still rejected.
	early := director.LiveTurn{Segment: segOf("b", 44000, 47000, "这条风暴龙王竟然被对面抢了", 1.2)}
	if bonus, kind := p.firstHopBonus(pc, "a", early, tr); bonus != 0 || kind != "" {
		t.Fatalf("response before assertion end earned bonus: %v %q", bonus, kind)
	}
}
