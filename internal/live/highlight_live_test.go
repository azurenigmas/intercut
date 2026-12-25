package live

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

func configCaster(id string, official bool) config.Caster {
	return config.Caster{ID: id, Enabled: true, IsOfficial: official}
}

func alignTrackLocked() align.TrackStatus { return align.TrackStatus{State: align.StateLocked} }

// hlProgramme builds a deterministic programme fixture for highlight tests.
func hlProgramme(t *testing.T, delay int, seconds int64, ids ...string) *programme {
	t.Helper()
	p := fixtureProgramme(t, delay, seconds, ids...)
	s := p.session
	s.start = time.Now()
	s.runID = 77
	s.nextQualID.Store(100)
	p.delay = delay
	return p
}

func segOf(caster string, start, end int64, text string, energy float64) director.Segment {
	return director.Segment{CasterID: caster, StartMs: start, EndMs: end, SourceStart: start, SourceEnd: end,
		Text: text, EnergyScore: energy, RMSdB: -28, CleanStart: true, CleanEnd: true}
}

func setSpeech(src *source, segs ...director.Segment) {
	for i := range segs {
		segs[i].CasterID = src.profile.ID
	}
	v := &speechView{version: src.track.Load().version, segments: segs}
	if old := src.speech.Load(); old != nil && len(old.rms) > 0 {
		v.rms, v.rmsOrigin = old.rms, old.rmsOrigin
	}
	src.speech.Store(v)
}

// setNoisyRMS writes a per-room RMS envelope with independent amplitude wobble
// so the crosstalk filter sees genuinely independent audio rather than bleed.
func setNoisyRMS(src *source, originMS, totalMS, loudFrom, loudTo int64, seed uint32, level float64) {
	n := int(totalMS/32) + 2
	rms := make([]float64, n)
	x := seed
	next := func() float64 {
		x = x*1664525 + 1013904223
		return float64((x>>9)&0xffff) / float64(1<<16)
	}
	for i := range rms {
		rms[i] = 0.002 + 0.004*next()
	}
	for ms := loudFrom; ms < loudTo; ms += 32 {
		idx := int((ms - originMS) / 32)
		if idx >= 0 && idx < n {
			rms[idx] = level * (0.45 + 1.1*next())
		}
	}
	src.speech.Store(&speechView{version: src.track.Load().version, rms: rms, rmsOrigin: originMS * 16})
}

// playBlocks simulates successful programme reads from src over durMS from
// aligned time aMS written to output position oMS.
func playBlocks(p *programme, src *source, aMS, oMS, durMS int64) {
	p.active = decodedSlot(src, aMS*48)
	p.cursor, p.rendered = aMS*48, oMS*48
	for pos := int64(0); pos < durMS*48; pos += programBlock {
		size := min(int64(programBlock), durMS*48-pos)
		p.recordBlock(true, false, p.cursor, size)
		p.cursor += size
		p.rendered += size
	}
}

// playGap records a zero-filled missing region on the output clock.
func playGap(p *programme, fromO, toO int64) {
	p.cursor, p.rendered = fromO, fromO
	for pos := fromO; pos < toO; pos += programBlock {
		size := min(int64(programBlock), toO-pos)
		p.recordBlock(false, false, p.cursor, size)
		p.cursor += size
		p.rendered += size
	}
}

func setHeard(s *Session, H int64) {
	s.heard.Store(H)
	s.emittedTo.Store(H)
}

// hlProgrammeNoOfficial builds a fixture with no official source at all.
func hlProgrammeNoOfficial(t *testing.T, delay int, seconds int64, ids ...string) *programme {
	t.Helper()
	s := &Session{ctx: t.Context(), sources: map[string]*source{}, focus: ids[0], replay: newReplayHistory(), pcm: make(chan []float32, 3)}
	s.SetDelay(delay)
	for _, id := range ids {
		c := configCaster(id, false)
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
		src.track.Store(&tracking{lane: l, permit: src.admission.Load(), version: 1, status: alignTrackLocked()})
		src.speech.Store(&speechView{version: 1})
	}
	s.start = time.Now()
	s.runID = 78
	s.nextQualID.Store(200)
	p := &programme{session: s, delay: delay, active: decodedSlot(s.sources[ids[0]], 0), master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(delay))}
	return p
}

// officialEnergy writes an official RMS envelope with a loud band so the
// un-chat-enhanced official curve exceeds the 0.55 evidence threshold.
func officialEnergy(src *source, originMS, totalMS, loudFrom, loudTo int64) {
	officialEnergyBands(src, originMS, totalMS, [][2]int64{{loudFrom, loudTo}})
}

func officialEnergyBands(src *source, originMS, totalMS int64, bands [][2]int64) {
	n := int(totalMS/32) + 2
	rms := make([]float64, n)
	for i := range rms {
		rms[i] = 0.01
	}
	for _, b := range bands {
		for ms := b[0]; ms < b[1]; ms += 32 {
			idx := int((ms - originMS) / 32)
			if idx >= 0 && idx < n {
				rms[idx] = 0.3
			}
		}
	}
	src.speech.Store(&speechView{version: src.track.Load().version, rms: rms, rmsOrigin: originMS * 16})
}

func TestHeardCertificationRequiresCompletePurePlayback(t *testing.T) {
	p := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
	s := p.session
	a := s.sources["a"]
	setSpeech(a, segOf("a", 10000, 13000, "这一波团灭对面五个人", 1.2))
	// The whole utterance must be rendered: a partial span certifies nothing.
	playBlocks(p, a, 9000, 9000, 3000) // covers [9000,12000) only
	setHeard(s, 13000*48)
	p.settle(true)
	if len(s.heardList) != 0 {
		t.Fatalf("partial playback certified: %+v", s.heardList)
	}
	// Extend the same mapping so the whole sentence is heard.
	playBlocks(p, a, 9000, 9000, 6000)
	setHeard(s, 12000*48)
	p.settle(true)
	if len(s.heardList) != 0 {
		t.Fatal("certified before H reached the projected end")
	}
	setHeard(s, 13000*48+48)
	p.settle(true)
	if len(s.heardList) != 1 {
		t.Fatalf("expected exactly one certified utterance, got %d", len(s.heardList))
	}
	hb := s.heardList[0]
	if hb.oStart != 10000*48 || hb.oEnd < 13000*48 || hb.caster != "a" || hb.continuity == 0 {
		t.Fatalf("unexpected certification %+v", hb)
	}
	// Repeated settle and repeated reports of the same H never double count.
	for i := 0; i < 20; i++ {
		p.settle(true)
		speechRevBump(s)
	}
	if len(s.heardList) != 1 {
		t.Fatalf("duplicate certification: %d", len(s.heardList))
	}
	// A replay at another output position is a new playback of the same content.
	playBlocks(p, a, 9000, 20000, 6000)
	setHeard(s, 26000*48)
	p.settle(true)
	if len(s.heardList) != 2 {
		t.Fatalf("replayed playback not certified: %d", len(s.heardList))
	}
	if s.heardList[0].content != s.heardList[1].content || s.heardList[0].playback == s.heardList[1].playback {
		t.Fatal("replay must share the content key but keep its own playback key")
	}
}

func speechRevBump(s *Session) { s.speechRev.Add(1) }

func TestHeardRejectsGapRampAndMappingBreak(t *testing.T) {
	p := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
	s := p.session
	a := s.sources["a"]
	setSpeech(a, segOf("a", 10000, 13000, "这一波团灭对面五个人", 1.2))
	// Pure [9000,11000) then a missing block across the sentence.
	playBlocks(p, a, 9000, 9000, 2000)
	playGap(p, 11000*48, 12000*48)
	playBlocks(p, a, 12000, 12000, 2000)
	setHeard(s, 15000*48)
	p.settle(true)
	if len(s.heardList) != 0 {
		t.Fatal("utterance touching a media gap was certified")
	}
	// Ramp blocks are non-certifiable as well.
	p2 := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
	s2 := p2.session
	a2 := s2.sources["a"]
	setSpeech(a2, segOf("a", 9000, 12000, "这一波团灭对面五个人", 1.2))
	p2.active = decodedSlot(a2, 9000*48)
	p2.cursor, p2.rendered = 9000*48, 9000*48
	for pos := int64(0); pos < 6000*48; pos += programBlock {
		size := min(int64(programBlock), 6000*48-pos)
		p2.recordBlock(true, pos < 240, p2.cursor, size)
		p2.cursor += size
		p2.rendered += size
	}
	setHeard(s2, 15000*48)
	p2.settle(true)
	if len(s2.heardList) != 0 {
		t.Fatal("utterance inside a recovery ramp was certified")
	}
	// A different mapping (retime-like break) must not certify one sentence.
	p3 := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
	s3 := p3.session
	a3 := s3.sources["a"]
	setSpeech(a3, segOf("a", 10000, 13500, "这一波团灭对面五个人", 1.2))
	playBlocks(p3, a3, 9000, 9000, 2000)   // [9000,11000)
	playBlocks(p3, a3, 15000, 11000, 3000) // retimed mapping [11000,14000) -> A [15000,18000)
	setHeard(s3, 15000*48)
	p3.settle(true)
	if len(s3.heardList) != 0 {
		t.Fatal("utterance crossing a mapping discontinuity was certified")
	}
}

func TestHeardBackfillWindowIsBounded(t *testing.T) {
	p := hlProgramme(t, 30, 200, "ref", "a", "b", "c")
	s := p.session
	a := s.sources["a"]
	playBlocks(p, a, 1000, 1000, 40000)
	setHeard(s, 41000*48)
	p.settle(true)
	// The analysis result arrives late, still within 60 s of H.
	setSpeech(a, segOf("a", 10000, 13000, "这一波团灭对面五个人", 1.2))
	p.settle(true)
	if len(s.heardList) != 1 {
		t.Fatalf("late result inside the backfill window was lost: %d", len(s.heardList))
	}
	// A result older than 60 s before H cannot be backfilled.
	setSpeech(a, segOf("a", 20000, 23000, "这一波团灭对面五个人", 1.2), segOf("a", 10000, 13000, "另一句完全不同的话", 1.2))
	setHeard(s, 90000*48)
	p.settle(true)
	for _, h := range s.heardList {
		if h.oStart == 20000*48 {
			t.Fatal("stale analysis result was backfilled outside 60 s")
		}
	}
}

func TestClimaxEventRequiresIndependentEvidence(t *testing.T) {
	p := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
	s := p.session
	a := s.sources["a"]
	officialEnergy(s.sources["ref"], 0, 40000, 30000, 34000)
	setSpeech(a, segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	playBlocks(p, a, 19000, 19000, 21000)
	setHeard(s, 36000*48)
	p.settle(true)
	events := s.Highlights()
	if len(events) != 1 {
		t.Fatalf("expected one climax event, got %d", len(events))
	}
	ev := events[0]
	if ev.Kind != HighlightClimax || ev.Score < 0.649 || ev.Score > 0.651 {
		t.Fatalf("unexpected event %+v", ev)
	}
	if ev.CoreStartSample != 30000*48 || ev.CoreEndSample != 33000*48+45 {
		t.Fatalf("unexpected O coordinates %+v", ev)
	}
	peak := (ev.CoreStartSample + ev.CoreEndSample) / 2
	if ev.PeakSample != peak {
		t.Fatalf("peak %d is not the anchor midpoint %d", ev.PeakSample, peak)
	}
	if ev.StartSample != peak-12*media.LiveRate || ev.EndSample != peak+8*media.LiveRate {
		t.Fatalf("unexpected recommended range %d..%d", ev.StartSample, ev.EndSample)
	}
	if !strings.Contains(strings.Join(ev.EvidenceTags, ","), "off") || !strings.Contains(strings.Join(ev.EvidenceTags, ","), "cue") {
		t.Fatalf("missing evidence tags %v", ev.EvidenceTags)
	}
	if len(ev.Casters) != 1 || ev.Casters[0] == "a" || !strings.HasPrefix(ev.Casters[0], "c") {
		t.Fatalf("casters must be anonymous labels, got %v", ev.Casters)
	}
	label := ev.Casters[0]
	if ev.RunID != 77 || ev.ID == 0 || ev.Revision != 1 {
		t.Fatalf("identity %+v", ev)
	}
	// Query copies must never alias internal state.
	ev.EvidenceTags[0] = "tampered"
	ev.Casters[0] = "tampered"
	again := s.Highlights()
	if len(again) != 1 || again[0].Casters[0] != label || again[0].EvidenceTags[0] == "tampered" {
		t.Fatalf("returned slice aliases internal state: %+v", again)
	}
	// A sentence without a cue cannot form a highlight on a single source.
	p2 := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
	s2 := p2.session
	officialEnergy(s2.sources["ref"], 0, 40000, 30000, 34000)
	setSpeech(s2.sources["a"], segOf("a", 30000, 33000, "大家打得都挺不错的呀", 1.2))
	playBlocks(p2, s2.sources["a"], 19000, 19000, 21000)
	setHeard(s2, 36000*48)
	p2.settle(true)
	if evs := s2.Highlights(); len(evs) != 0 {
		t.Fatalf("single-source climax without cue was recorded: %+v", evs)
	}
}

// noisePCM fills a lane with deterministic, mutually uncorrelated noise so the
// shared-opening waveform guard can confirm independence.
func noisePCM(l *lane, seed uint32, seconds int64) {
	l.pcm = ingest.NewPCMBuffer(1, (seconds+5)*analysisRate)
	n := int((seconds + 5) * analysisRate)
	data := make([]float32, n)
	x := seed
	for i := range data {
		x = x*1664525 + 1013904223
		data[i] = float32(int32(x>>8)-0x800000) / float32(1<<23) * 0.2
	}
	l.pcm.Add(ingest.PCM{Start: 0, Samples: data})
}

func TestPeersRequireIndependentWaveformWithoutOfficial(t *testing.T) {
	p := hlProgrammeNoOfficial(t, 30, 130, "a", "b", "c")
	s := p.session
	loudText := []string{"这一波直接团灭对面五个人", "这波打得对面完全没脾气", "这边节奏已经完全起来了"}
	for i, src := range []*source{s.sources["a"], s.sources["b"], s.sources["c"]} {
		setNoisyRMS(src, 0, 40000, 30000+int64(i)*100, 31600+int64(i)*100, uint32(11+i*97), 0.25)
		// Five quiet prior sentences establish the per-room baseline.
		var prior []director.Segment
		for k := 0; k < 6; k++ {
			q := segOf(src.profile.ID, 10000+int64(k)*1500, 11000+int64(k)*1500, fmt.Sprintf("%s%d", []string{"甲方独有说法", "乙方另外表述", "丙家不同口风"}[i], k), 1.0)
			q.RMSdB = -42
			prior = append(prior, q)
		}
		loud := segOf(src.profile.ID, 30000+int64(i)*100, 31600+int64(i)*100, loudText[i], 1.2)
		loud.RMSdB = -28
		prior = append(prior, loud)
		setSpeech(src, prior...)
		noisePCM(src.track.Load().lane, uint32(1000+i*7919), 130)
	}
	playBlocks(p, s.sources["a"], 19000, 19000, 21000)
	setHeard(s, 36000*48)
	p.settle(true)
	events := s.Highlights()
	if len(events) != 1 {
		t.Fatalf("expected peers+cue event without official, got %d", len(events))
	}
	tags := strings.Join(events[0].EvidenceTags, ",")
	if !strings.Contains(tags, "peers") || !strings.Contains(tags, "cue") {
		t.Fatalf("unexpected tags %v", events[0].EvidenceTags)
	}
	// Without a completed waveform check the same evidence must not pass.
	for _, src := range s.sources {
		src.track.Load().lane.pcm = nil
	}
	p2 := hlProgrammeNoOfficial(t, 30, 130, "a", "b", "c")
	s2 := p2.session
	for i, src := range []*source{s2.sources["a"], s2.sources["b"], s2.sources["c"]} {
		setNoisyRMS(src, 0, 40000, 30000+int64(i)*100, 31600+int64(i)*100, uint32(11+i*97), 0.25)
		var prior []director.Segment
		for k := 0; k < 6; k++ {
			q := segOf(src.profile.ID, 10000+int64(k)*1500, 11000+int64(k)*1500, fmt.Sprintf("%s%d", []string{"甲方独有说法", "乙方另外表述", "丙家不同口风"}[i], k), 1.0)
			q.RMSdB = -42
			prior = append(prior, q)
		}
		loud := segOf(src.profile.ID, 30000+int64(i)*100, 31600+int64(i)*100, loudText[i], 1.2)
		loud.RMSdB = -28
		prior = append(prior, loud)
		setSpeech(src, prior...)
	}
	playBlocks(p2, s2.sources["a"], 19000, 19000, 21000)
	setHeard(s2, 36000*48)
	p2.settle(true)
	if evs := s2.Highlights(); len(evs) != 0 {
		t.Fatalf("unchecked peers were accepted: %+v", evs)
	}
}

func TestReversalRequiresBothHeardWithinGapWindow(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	a := s.sources["a"]
	officialEnergy(s.sources["ref"], 0, 60000, 48000, 52000)
	setSpeech(a, segOf("a", 42000, 45000, "这条风暴龙王我们必拿", 1.2))
	setSpeech(s.sources["b"], segOf("b", 48200, 51200, "这条风暴龙王竟然被对面抢了", 1.2))
	// Play both sentences on one continuity: setup on a, payoff on b, over 3 s gap.
	playBlocks(p, a, 41000, 41000, 6000)
	playBlocks(p, s.sources["b"], 47000, 47000, 5500)
	setHeard(s, 50000*48)
	p.settle(true)
	for _, ev := range s.Highlights() {
		if ev.Kind == HighlightBoomerang {
			t.Fatal("reversal confirmed before the payoff was heard")
		}
	}
	setHeard(s, 54000*48)
	p.settle(true)
	var boom *HighlightEvent
	for _, ev := range s.Highlights() {
		if ev.Kind == HighlightBoomerang {
			copied := ev
			boom = &copied
		}
	}
	if boom == nil {
		t.Fatal("no reversal after both sentences were fully heard")
	}
	if boom.Setup == nil || boom.Payoff == nil || boom.Setup.StartSample != 42000*48 || boom.Payoff.EndSample < 51200*48 {
		t.Fatalf("unexpected reversal phrases %+v", boom)
	}
	if boom.CoreStartSample != 42000*48 || boom.CoreEndSample < 51200*48 {
		t.Fatalf("unexpected reversal core %+v", boom)
	}
	if boom.StartSample != 40000*48 || boom.EndSample != boom.Payoff.EndSample+3*media.LiveRate {
		t.Fatalf("unexpected reversal range %d..%d", boom.StartSample, boom.EndSample)
	}

	// A gap outside [3000,25000] ms on the output clock must not pair.
	p2 := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s2 := p2.session
	officialEnergy(s2.sources["ref"], 0, 60000, 50000, 54000)
	setSpeech(s2.sources["a"], segOf("a", 42000, 45000, "这条风暴龙王我们必拿", 1.2))
	setSpeech(s2.sources["b"], segOf("b", 47999, 50999, "这条风暴龙王竟然被对面抢了", 1.2))
	playBlocks(p2, s2.sources["a"], 41000, 41000, 6000)
	playBlocks(p2, s2.sources["b"], 47000, 47000, 5000)
	setHeard(s2, 54000*48)
	p2.settle(true)
	for _, ev := range s2.Highlights() {
		if ev.Kind == HighlightBoomerang {
			t.Fatalf("reversal paired at a 2999 ms gap: %+v", ev)
		}
	}
}

func TestResetBreaksContinuityAndKeepsHeardHistory(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	a := s.sources["a"]
	officialEnergy(s.sources["ref"], 0, 46000, 30000, 34000)
	setSpeech(a, segOf("a", 12000, 15000, "这条风暴龙王我们必拿", 1.2))
	playBlocks(p, a, 11000, 11000, 6000)
	setHeard(s, 17000*48)
	p.settle(true)
	if len(s.heardList) != 1 {
		t.Fatal("setup was not certified")
	}
	oldEpoch := s.audioInit().epoch
	oldContinuity := s.heardList[0].continuity
	p.emitted = s.emittedTo.Load()
	p.resetOutput()
	if s.audioInit().epoch <= oldEpoch || s.audioInit().continuity <= oldContinuity {
		t.Fatalf("reset did not open a new epoch/continuity: epoch %d cont %d", s.audioInit().epoch, s.audioInit().continuity)
	}
	if len(s.heardList) != 1 {
		t.Fatal("reset discarded already heard history")
	}
	// A response in the new continuity can never pair with the old setup,
	// and a playback from the old epoch is never re-attributed after reset.
	setSpeech(a, segOf("b", 18000, 21000, "这条风暴龙王竟然被对面抢了", 1.2))
	s.speechRev.Add(1)
	playBlocks(p, a, 17000, 17000, 6000)
	setHeard(s, 24000*48)
	p.settle(true)
	for _, ev := range s.Highlights() {
		if ev.Kind == HighlightBoomerang {
			t.Fatalf("reversal paired across an output reset: %+v", ev)
		}
		if ev.ID > 0 && ev.PeakSample == (12000+15000)*48/2 && ev.OutputEpoch != s.audioInit().epoch {
			t.Fatalf("old playback attributed to the new epoch: %+v", ev)
		}
	}
	// Repeated reset at the same heard point is idempotent for retained data:
	// already heard spans survive and nothing beyond the cursor appears.
	before := len(s.audioInit().spans)
	p.emitted = s.emittedTo.Load()
	p.resetOutput()
	if len(s.audioInit().spans) != before {
		t.Fatalf("reset changed retained heard spans: %d then %d", before, len(s.audioInit().spans))
	}
	for _, sp := range s.audioInit().spans {
		if sp.o1 > s.heard.Load() {
			t.Fatalf("span extends past the heard cursor: %+v", sp)
		}
	}
}

func TestDropLookaheadTruncatesAudioTable(t *testing.T) {
	p := hlProgramme(t, 30, 60, "ref", "a", "b", "c")
	s := p.session
	a := s.sources["a"]
	playBlocks(p, a, 15000, 15000, 15000)
	p.emitted = 20000 * 48
	p.rendered = 30000 * 48
	s.audioInit().heardCuts = append(s.audioInit().heardCuts, pendingCut{cutID: 1, center: 25000 * 48}, pendingCut{cutID: 2, center: 15000 * 48})
	p.dropLookahead()
	spans := s.audioInit().spans
	if len(spans) != 1 || spans[0].o1 != 20000*48 {
		t.Fatalf("unpublished audio kept: %+v", spans)
	}
	cuts := s.audioInit().heardCuts
	if len(cuts) != 1 || cuts[0].cutID != 2 {
		t.Fatalf("hearsay cut retained: %+v", cuts)
	}
}

func TestHighlightLogProtocolSummaryAndPrivacy(t *testing.T) {
	run := func(includeText bool) (string, string) {
		p := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
		s := p.session
		var logBuf, traceBuf bytes.Buffer
		s.opts.HighlightLog = &logBuf
		s.opts.HighlightIncludeText = includeText
		s.traceRaw = &traceBuf
		s.trace = json.NewEncoder(&traceBuf)
		s.hl = newHighlightState(s, true, includeText)
		officialEnergy(s.sources["ref"], 0, 40000, 30000, 34000)
		setSpeech(s.sources["a"], segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
		s.emitHighlightProtocol()
		playBlocks(p, s.sources["a"], 19000, 19000, 21000)
		setHeard(s, 36000*48)
		p.settle(true)
		p.settle(true)
		p.settle(true)
		s.emitHighlightSummary()
		_ = s.closeHighlightLog()
		return logBuf.String(), traceBuf.String()
	}
	logText, traceText := run(false)
	lines := strings.Split(strings.TrimSpace(logText), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected protocol, create and summary records, got %q", logText)
	}
	var first, create, summary map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first["event"] != "highlight_protocol" || first["version"].(float64) != 1 || first["run_id"].(float64) != 77 {
		t.Fatalf("bad protocol record %v", first)
	}
	creates := 0
	for _, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal(err)
		}
		switch rec["event"] {
		case "highlight":
			if rec["op"] == "create" {
				creates++
				create = rec
			}
		case "highlight_summary":
			summary = rec
		}
	}
	if creates != 1 || create == nil {
		t.Fatalf("expected exactly one create across repeated settles, got %d", creates)
	}
	if summary == nil || summary["candidate_count"].(float64) < 1 {
		t.Fatalf("missing summary %v", summary)
	}
	if _, ok := create["setup"]; ok {
		t.Fatal("climax record must not carry reversal phrases")
	}
	// No real caster IDs, paths or transcript text in default records.
	for _, forbidden := range []string{"\"a\"", "\"ref\"", "团灭", "http", "cookie", "token"} {
		if strings.Contains(logText, forbidden) {
			t.Fatalf("default log leaked %q: %s", forbidden, logText)
		}
	}
	if !strings.Contains(traceText, "\"event\":\"highlight_protocol\"") || !strings.Contains(traceText, "\"event\":\"highlight\"") {
		t.Fatalf("trace did not reuse highlight records: %s", traceText)
	}
	// Explicit include-text writes a bounded, sanitized summary only to the
	// explicit log; the trace highlight record never carries it.
	withText, withTrace := run(true)
	if !strings.Contains(withText, "\"text\":") {
		t.Fatalf("include-text did not add a summary: %s", withText)
	}
	if strings.Contains(withTrace, "\"text\":") || strings.Contains(withTrace, "团灭") {
		t.Fatalf("trace highlight event leaked the transcript summary: %s", withTrace)
	}
	// Both writers receive the same logical records; the trace copy is the
	// log copy with the text field removed.
	logLines := strings.Split(strings.TrimSpace(withText), "\n")
	traceLines := strings.Split(strings.TrimSpace(withTrace), "\n")
	if len(logLines) != len(traceLines) {
		t.Fatalf("trace and log record counts differ: %d vs %d", len(logLines), len(traceLines))
	}
	for i := range logLines {
		var lr, tr map[string]any
		if err := json.Unmarshal([]byte(logLines[i]), &lr); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(traceLines[i]), &tr); err != nil {
			t.Fatal(err)
		}
		delete(lr, "text")
		lj, _ := json.Marshal(lr)
		tj, _ := json.Marshal(tr)
		if string(lj) != string(tj) {
			t.Fatalf("trace record %d differs beyond text: %s vs %s", i, lj, tj)
		}
	}
	var rec map[string]any
	for _, line := range logLines {
		_ = json.Unmarshal([]byte(line), &rec)
		if rec["event"] == "highlight" && rec["op"] == "create" {
			break
		}
	}
	text, _ := rec["text"].(string)
	if len([]rune(text)) == 0 || len([]rune(text)) > 48 {
		t.Fatalf("text summary is unbounded: %q", text)
	}
	if sanitizeHighlightText("看这里 https://example.com 密码 token=abc") != "" {
		t.Fatal("secret or link was not stripped")
	}
	if got := sanitizeHighlightText("控住\x00了他"); got != "" {
		t.Fatalf("control character accepted: %q", got)
	}
}

func TestSyncHighlightsSettlesAndHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := New(ctx, Options{})
	defer func() { s.Close(); <-s.Done() }()
	// Settling at the current heard cursor returns promptly and does not wait
	// for future highlights.
	syncCtx, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if err := s.SyncHighlights(syncCtx); err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	dead, cancelDead := context.WithCancel(ctx)
	cancelDead()
	if err := s.SyncHighlights(dead); err == nil {
		t.Fatal("cancelled context was ignored")
	}
}

func TestPictureForGenerationGuardsHeardAndMonotonicity(t *testing.T) {
	s := &Session{ctx: t.Context()}
	s.generation.Store(5)
	s.emittedTo.Store(2 * media.LiveRate)
	if _, ok := s.PictureForGeneration(4, 2*time.Second); ok {
		t.Fatal("stale generation rendered")
	}
	if s.heard.Load() != 0 {
		t.Fatalf("stale generation moved heard: %d", s.heard.Load())
	}
	// Without scenery the frame is unavailable, but the heard cursor is
	// still updated for a valid generation.
	if _, ok := s.PictureForGeneration(5, 2*time.Second); ok {
		t.Fatal("frame without scenes")
	}
	if s.heard.Load() != int64(media.SamplesAt(2*time.Second, media.LiveRate)) {
		t.Fatalf("valid generation did not update heard: %d", s.heard.Load())
	}
	at := s.heard.Load()
	// A late lower report cannot move the cursor backwards.
	s.PictureForGeneration(5, time.Second)
	if s.heard.Load() != at {
		t.Fatalf("heard regressed from %d to %d", at, s.heard.Load())
	}
	// Legacy callers keep working.
	s.Picture(3 * time.Second)
	if s.heard.Load() <= at {
		t.Fatal("legacy Picture did not advance heard")
	}
}

func TestHighlightIndexClustersDedupeAndExports(t *testing.T) {
	s := &Session{ctx: t.Context(), start: time.Now(), runID: 9}
	s.replay = newReplayHistory()
	hl := newHighlightState(s, false, false)
	s.hl = hl
	setHeard(s, 1000000)
	mk := func(ident string, peak int64, score float64, kind string, content string) highlightPayload {
		return highlightPayload{key: playbackKey{epoch: 1, start: peak}, ident: ident, content: content, kind: kind,
			score: score, peak: peak, coreStart: peak - 1000, coreEnd: peak + 1000, start: peak - 5000, end: peak + 5000,
			epoch: 1, continuity: 3, tags: []string{"off"}}
	}
	// Same candidate recomputed 100 times yields a single create.
	ops := hl.submit(mk("c1", 100000, 0.7, HighlightClimax, "x1"))
	if len(ops) != 1 || ops[0].op != "create" || ops[0].snap.revision != 1 {
		t.Fatalf("expected one create, got %+v", ops)
	}
	for i := 0; i < 100; i++ {
		if got := hl.submit(mk("c1", 100000, 0.7, HighlightClimax, "x1")); len(got) != 0 {
			t.Fatalf("recomputation emitted %+v", got)
		}
	}
	if hl.summary.CandidateCount != 1 || hl.summary.MergedCount != 0 {
		t.Fatalf("recomputation changed counters: %+v", hl.summary)
	}
	// A second distinct playback 7999 ms later joins the same cluster.
	ops = hl.submit(mk("c2", 100000+7999*media.LiveRate/1000, 0.8, HighlightClimax, "x2"))
	if len(ops) != 1 || ops[0].op != "update" || ops[0].snap.id != 1 {
		t.Fatalf("expected merge update, got %+v", ops)
	}
	if hl.summary.CandidateCount != 2 || hl.summary.MergedCount != 1 {
		t.Fatalf("merge counters wrong: %+v", hl.summary)
	}
	// Reversal prefers to represent the cluster and keeps its own fields.
	rev := mk("c3", 100000+3000*media.LiveRate/1000, 0.62, HighlightBoomerang, "x3")
	rev.setup = &HighlightPhrase{Caster: "c1", StartSample: 1, EndSample: 2}
	rev.payoff = &HighlightPhrase{Caster: "c2", StartSample: 3, EndSample: 4}
	ops = hl.submit(rev)
	if len(ops) != 1 || ops[0].op != "update" || ops[0].snap.kind != HighlightBoomerang {
		t.Fatalf("reversal merge failed: %+v", ops)
	}
	clusters := hl.snapshots()
	if len(clusters) != 1 || clusters[0].kind != HighlightBoomerang || clusters[0].score != 0.62 {
		t.Fatalf("representative not chosen from one member: %+v", clusters)
	}
	if clusters[0].start != rev.peak-5000 || clusters[0].end != rev.peak+5000 {
		t.Fatal("cluster fields were mixed between members")
	}
	// A candidate 8.001 s beyond the cluster head starts another cluster.
	ops = hl.submit(mk("c4", 100000+8001*media.LiveRate/1000, 0.61, HighlightClimax, "x4"))
	if len(ops) != 1 || ops[0].op != "create" || ops[0].snap.id != 2 {
		t.Fatalf("expected separate cluster, got %+v", ops)
	}
	// Natural metadata expiry emits expire with a strictly greater revision
	// and never counts as a dropped log record.
	lastPeak := int64(100000 + 8001*media.LiveRate/1000)
	ops = hl.converge(lastPeak + highlightRetention + 1)
	expires := 0
	for _, pe := range ops {
		if pe.op != "expire" {
			continue
		}
		expires++
		if pe.snap.revision < 2 {
			t.Fatalf("terminal expire did not bump revision: %+v", pe)
		}
	}
	if expires != 2 || len(hl.snapshots()) != 0 {
		t.Fatalf("expire records %d, remaining %d", expires, len(hl.snapshots()))
	}
	if hl.summary.DroppedCount != 0 {
		t.Fatal("natural expiry must not be counted as dropped")
	}
}

// A late candidate arriving out of order re-sorts the cluster window instead
// of chaining nearest neighbours into an unbounded group.
func TestHighlightIndexLateCandidateReclustersStably(t *testing.T) {
	s := &Session{ctx: t.Context(), start: time.Now(), runID: 10}
	s.replay = newReplayHistory()
	hl := newHighlightState(s, false, false)
	s.hl = hl
	mk := func(ident string, peakMS int64, score float64) highlightPayload {
		peak := peakMS * media.LiveRate / 1000
		return highlightPayload{key: playbackKey{epoch: 1, start: peak}, ident: ident, content: ident, kind: HighlightClimax,
			score: score, peak: peak, coreStart: peak - 1000, coreEnd: peak + 1000, start: peak - 2000, end: peak + 2000,
			epoch: 1, continuity: 2}
	}
	// Peaks arrive in reverse order: 16 s, 8 s, 0 s.
	hl.submit(mk("p16", 16000, 0.7))
	hl.submit(mk("p8", 8000, 0.75))
	hl.submit(mk("p0", 0, 0.8))
	clusters := hl.snapshots()
	if len(clusters) != 2 {
		t.Fatalf("16/8/0 seconds must not form one unbounded cluster: %+v", clusters)
	}
	// The cluster whose old head (8 s) now anchors the 0/8 s window keeps
	// its published id; the 16 s remainder gets a new id.
	ids := map[int64]uint64{}
	for _, c := range clusters {
		ids[c.peak/media.LiveRate*1000] = c.id
	}
	if ids[0] != 1 || ids[16000] != 2 {
		t.Fatalf("re-clustered ids are not stable: %+v", clusters)
	}
	if hl.summary.CandidateCount != 3 || hl.summary.MergedCount != 1 {
		t.Fatalf("counters after re-cluster: %+v", hl.summary)
	}
	// Recomputing the same candidates never emits or changes ids.
	if ops := hl.submit(mk("p0", 0, 0.8)); len(ops) != 0 {
		t.Fatalf("stable recompute emitted %+v", ops)
	}
}

func TestHighlightIndexRevocationAndAuthorization(t *testing.T) {
	p := hlProgramme(t, 30, 115, "ref", "a", "b", "c")
	s := p.session
	logBuf := new(bytes.Buffer)
	s.opts.HighlightLog = logBuf
	s.hl = newHighlightState(s, true, false)
	a := s.sources["a"]
	officialEnergy(s.sources["ref"], 0, 40000, 30000, 34000)
	setSpeech(a, segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	playBlocks(p, a, 19000, 19000, 21000)
	setHeard(s, 36000*48)
	p.settle(true)
	events := s.Highlights()
	if len(events) != 1 {
		t.Fatalf("setup failed: %d", len(events))
	}
	ev := events[0]
	hb := s.heardList[0]
	if !s.authorizeHighlight(ev.ID, ev.Revision) {
		t.Fatal("valid highlight was not authorized")
	}
	if s.authorizeHighlight(ev.ID, ev.Revision+9) {
		t.Fatal("wrong revision was authorized")
	}
	// Revoke the source qualification: the index converges and immediate
	// queries refuse the event.
	s.mu.Lock()
	s.revokeLocked(a)
	s.mu.Unlock()
	if s.authorizeHighlight(ev.ID, ev.Revision) {
		t.Fatal("revoked qualification was still authorized")
	}
	for _, e := range s.Highlights() {
		if e.ID == ev.ID {
			t.Fatalf("revoked event still listed: %+v", e)
		}
	}
	p.settle(true)
	if len(s.Highlights()) != 0 {
		t.Fatal("converged index still holds the revoked cluster")
	}
	if len(s.heardList) != 0 {
		t.Fatalf("revoked heard history was retained: %+v", s.heardList)
	}
	// Further settles can never rebuild an event from stale heard history.
	speechRevBump(s)
	for i := 0; i < 3; i++ {
		p.settle(true)
	}
	if len(s.Highlights()) != 0 {
		t.Fatal("revoked heard history rebuilt the index")
	}
	_ = s.closeHighlightLog()
	if got := strings.Count(logBuf.String(), "\"op\":\"create\""); got != 1 {
		t.Fatalf("unexpected create records after revocation: %d", got)
	}
	// The already authorized snapshot still records its delivery.
	s.markHighlightExported(ev.ID, ev.Revision)
	wantContent := "climax|" + itoa64(int64(hb.content.qual)) + "|" + itoa64(int64(hb.content.lane)) + "|" + itoa64(int64(hb.content.version)) + "|" + itoa64(hb.content.start) + "|" + itoa64(hb.content.end)
	if hl := s.highlightStateMaybe(); hl.summary.ExportedCount != 1 || hl.exportedContent[wantContent] == 0 {
		t.Fatalf("authorized export was not recorded: %+v %v want %s", hl.summary, hl.exportedContent, wantContent)
	}
	if !strings.Contains(logBuf.String(), "\"op\":\"revoke\"") {
		t.Fatalf("revocation not logged: %s", logBuf.String())
	}
}

func TestM3PlanningBonusOnlyOnAllowedTiers(t *testing.T) {
	for _, delay := range []int{12, 30, 60} {
		p := hlProgramme(t, delay, 130, "ref", "a", "b", "c")
		s := p.session
		a := s.sources["a"]
		officialEnergy(s.sources["ref"], 0, 46000, 40000, 44000)
		// Heard assertion on a, then a legal candidate response on b.
		setSpeech(a, segOf("a", 32000, 35000, "这条风暴龙王我们必拿", 1.2))
		playBlocks(p, a, 31000, 31000, 6000)
		setHeard(s, 37200*48)
		p.settle(true)
		if len(s.heardList) != 1 {
			t.Fatalf("delay %d: assertion not heard", delay)
		}
		b := s.sources["b"]
		setSpeech(b, segOf("b", 42000, 45000, "这条风暴龙王竟然被对面抢了", 1.2))
		to := director.LiveTurn{Segment: segOf("b", 42000, 45000, "这条风暴龙王竟然被对面抢了", 1.2)}
		tr := &transition{source: b, track: b.track.Load(), oldAt: 41900 * 48, newAt: 41900 * 48, videoAt: 41900 * 48, mode: "mpc"}
		pc := planContext{delay: delay, startMS: 30000, endMS: 46000, segments: []director.Segment{
			segOf("a", 32000, 35000, "这条风暴龙王我们必拿", 1.2), to.Segment}}
		bonus, kind := p.firstHopBonus(pc, "a", to, tr)
		if delay == 12 {
			if bonus != 0 || kind != "" {
				t.Fatalf("12 s tier received reversal bonus %v %q", bonus, kind)
			}
			continue
		}
		if bonus <= 0 || kind != "boomerang" || bonus > director.BonusReversalMax+1e-9 {
			t.Fatalf("%d s tier reversal bonus %v %q", delay, bonus, kind)
		}
		if reason, mask := mpcReason(kind, "mpc-climax"); reason != ReasonBoomerang || mask != EvidenceBoomerang {
			t.Fatalf("explanation %q %d", reason, mask)
		}
	}
}

func TestM2FirstHopBonusNeedsCoveredSentenceAndCaps(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	b := s.sources["b"]
	setSpeech(b, segOf("b", 40000, 43000, "对面风暴龙王这一波血亏", 1.2))
	to := director.LiveTurn{Segment: segOf("b", 40000, 43000, "对面风暴龙王这一波血亏", 1.2)}
	tr := &transition{source: b, track: b.track.Load(), oldAt: 39900 * 48, newAt: 39900 * 48, videoAt: 39900 * 48, mode: "mpc"}
	prev := segOf("a", 32000, 35000, "这波风暴龙王我们打得太赚了", 1.2)
	setSpeech(s.sources["a"], prev)
	// Covered by the plan entry point and ending before the audio centre.
	pc := planContext{delay: 30, startMS: 30000, endMS: 46000, segments: []director.Segment{prev, to.Segment}}
	bonus, kind := p.firstHopBonus(pc, "a", to, tr)
	if kind != "contrast" || bonus <= 0 || bonus > director.BonusContrast+1e-9 {
		t.Fatalf("expected contrast bonus, got %v %q", bonus, kind)
	}
	if reason, mask := mpcReason(kind, "mpc-fairness"); reason != ReasonContrast || mask != EvidenceContrast {
		t.Fatalf("explanation %q %d", reason, mask)
	}
	// A sentence starting before the actual entry point is not covered.
	pc.startMS = 33000
	if b, k := p.firstHopBonus(pc, "a", to, tr); b != 0 || k != "" {
		t.Fatalf("uncovered sentence earned bonus %v %q", b, k)
	}
	// A sentence ending after the audio centre is not fully covered either.
	pc.startMS = 30000
	tr.oldAt = 34000 * 48
	if b, k := p.firstHopBonus(pc, "a", to, tr); b != 0 || k != "" {
		t.Fatalf("sentence ending after the centre earned bonus %v %q", b, k)
	}
	// Complementary relation uses its own lower cap.
	setSpeech(s.sources["a"], segOf("a", 32000, 35000, "下路团灭对方", 1.2))
	setSpeech(b, segOf("b", 40000, 43000, "下路趁机带兵线推高地", 1.2))
	speechRevBump(s)
	to.Segment = segOf("b", 40000, 43000, "下路趁机带兵线推高地", 1.2)
	tr.oldAt = 39900 * 48
	pc.segments = []director.Segment{segOf("a", 32000, 35000, "下路团灭对方", 1.2), to.Segment}
	bonus, kind = p.firstHopBonus(pc, "a", to, tr)
	if kind != "complementary" || bonus <= 0 || bonus > director.BonusComplementary+1e-9 {
		t.Fatalf("expected complementary bonus, got %v %q", bonus, kind)
	}
}

// relayFixture builds a two-candidate relay where c has a slightly higher
// base score than b. b can only win through an earned M2 or M3 bonus.
func relayFixture(t *testing.T, delay int, bText, cText string, heardAssertion bool) (*programme, *source, *source, *source, []director.LiveTurn, planContext) {
	t.Helper()
	p := hlProgramme(t, delay, 130, "ref", "a", "b", "c")
	s := p.session
	a, b, c := s.sources["a"], s.sources["b"], s.sources["c"]
	p.active = decodedSlot(a, 0)
	if heardAssertion {
		officialEnergy(s.sources["ref"], 0, 60000, 39000, 44000)
		setSpeech(a, segOf("a", 30000, 33000, "这条风暴龙王我们必拿", 1.2))
		// Play and certify the assertion, then advance the programme cursor.
		playBlocks(p, a, 29000, 29000, 5000)
		setHeard(s, 34000*48)
		p.settle(true)
		if len(s.heardList) != 1 {
			t.Fatalf("assertion not certified: %d", len(s.heardList))
		}
	} else {
		officialEnergy(s.sources["ref"], 0, 60000, 39000, 44000)
	}
	setSpeech(a, segOf("a", 37000, 40000, "这波风暴龙王我们打得太赚了", 1.2))
	setSpeech(b, segOf("b", 40400, 43400, bText, 1.2))
	setSpeech(c, segOf("c", 40400, 43400, cText, 1.2))
	s.speechRev.Add(1)
	if heardAssertion {
		// Keep the assertion speech view for the active source? The evidence
		// view rebuilds from live speech views, so the active sentence and
		// the heard assertion cannot both be the newest one; restore the
		// active sentence and keep the certified assertion in heardList.
		setSpeech(a, segOf("a", 37000, 40000, "这波风暴龙王我们打得太赚了", 1.2))
	}
	p.cursor = 38000 * 48
	p.rendered = p.cursor
	p.lastCut = 30000 * 48
	turns := []director.LiveTurn{
		{Segment: segOf("b", 40400, 43400, bText, 1.2), Score: 1.0},
		{Segment: segOf("c", 40400, 43400, cText, 1.2), Score: 1.4},
	}
	pc := planContext{delay: delay, startMS: 30000, endMS: 45000, byID: map[string]*source{"b": b, "c": c}, tracks: map[string]*tracking{"b": b.track.Load(), "c": c.track.Load()}}
	return p, a, b, c, turns, pc
}

func TestM2ContrastBonusChangesRelayWinner(t *testing.T) {
	// Variant 1: b replies with an explicit contrast to the on-air claim.
	p, _, b, _, turns, pc := relayFixture(t, 30, "对面风暴龙王这一波血亏", "这边节奏已经完全起来了", false)
	s := p.session
	n, chosen := p.relayPath(policy(30), turns, []director.Segment{
		segOf("a", 37000, 40000, "这波风暴龙王我们打得太赚了", 1.2), turns[0].Segment, turns[1].Segment}, pc.byID, pc.tracks, 46000, pc)
	if n == nil || n.source != b || chosen.CasterID != "b" {
		t.Fatalf("contrast reply did not win: %+v %+v", n, chosen)
	}
	if n.reason != ReasonContrast || n.mask != EvidenceContrast || n.bonus <= 0 || n.bonus > director.BonusContrast+1e-9 {
		t.Fatalf("unexpected explanation %+v", n)
	}
	_ = s
	// Variant 2: neutral wording everywhere earns no bonus and the higher
	// base score wins.
	p2, _, _, c, turns2, pc2 := relayFixture(t, 30, "这边节奏已经完全起来了", "我们后面再慢慢看情况吧", false)
	n2, chosen2 := p2.relayPath(policy(30), turns2, []director.Segment{
		segOf("a", 37000, 40000, "这一波大家注意站位", 1.2), turns2[0].Segment, turns2[1].Segment}, pc2.byID, pc2.tracks, 46000, pc2)
	if n2 == nil || n2.source != c || chosen2.CasterID != "c" {
		t.Fatalf("higher base turn did not win without a relation: %+v %+v", n2, chosen2)
	}
	if n2.bonus != 0 || n2.bonusKind != "" || n2.reason != "" && n2.reason != ReasonRelay {
		t.Fatalf("unexpected fallback reason %+v", n2)
	}
}

func TestM3ReversalBonusOnlyOnAllowedTiersChangesWinner(t *testing.T) {
	for _, delay := range []int{12, 30} {
		p, _, b, c, turns, pc := relayFixture(t, delay, "这条风暴龙王竟然被对面抢了", "这边节奏已经完全起来了", true)
		s := p.session
		n, chosen := p.relayPath(policy(delay), turns, []director.Segment{turns[0].Segment, turns[1].Segment}, pc.byID, pc.tracks, 46000, pc)
		if n == nil {
			t.Fatalf("delay %d: no transition", delay)
		}
		if delay == 12 {
			// The reversal reward is restricted to the 30/60 s tiers.
			if n.source != c || chosen.CasterID != "c" || n.bonus != 0 || n.bonusKind != "" {
				t.Fatalf("12 s tier used reversal bonus: %+v", n)
			}
			continue
		}
		if n.source != b || chosen.CasterID != "b" {
			t.Fatalf("30 s tier reversal did not win: %+v %+v", n, chosen)
		}
		if n.reason != ReasonBoomerang || n.mask != EvidenceBoomerang || n.bonus <= 0 || n.bonus > director.BonusReversalMax+1e-9 {
			t.Fatalf("unexpected reversal explanation %+v", n)
		}
		if len(s.heardList) != 1 {
			t.Fatal("assertion lost")
		}
	}
}
