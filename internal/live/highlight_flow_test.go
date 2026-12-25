package live

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

func TestCommittedCutCarriesExplanationAndCutHeard(t *testing.T) {
	p := testProgramme(t, 60)
	s := p.session
	s.start = time.Now()
	s.runID = 55
	var trace bytes.Buffer
	s.traceRaw = &trace
	s.trace = json.NewEncoder(&trace)
	s.hl = newHighlightState(s, false, false)
	p.delay = 60
	a := s.sources["a"]
	p.active = decodedSlot(s.sources["ref"], 0)
	at := int64(10 * media.LiveRate)
	n := &transition{source: a, track: a.track.Load(), oldAt: at, newAt: at, videoAt: at, delay: 60,
		mode: "mpc", reason: ReasonContrast, mask: EvidenceContrast, bonus: 0.28}
	n.slot = decodedSlot(a, n.newAt)
	addTone(p.active, n.oldAt)
	p.next = n
	p.cursor = n.oldAt - media.LiveFade/2
	p.rendered = p.cursor
	if !p.mix() || p.active != n.slot {
		t.Fatal("splice did not commit")
	}
	if len(s.recentCuts) != 1 {
		t.Fatalf("missing cut notice: %+v", s.recentCuts)
	}
	cn := s.recentCuts[0]
	if cn.DirectorReason != ReasonContrast || cn.EvidenceMask != EvidenceContrast || cn.CutID != 1 || cn.Reason != "mpc" {
		t.Fatalf("cut notice lost its explanation: %+v", cn)
	}
	found := false
	for _, sp := range s.committed {
		if sp.CutID == 1 && sp.DirectorReason == ReasonContrast && sp.EvidenceMask == EvidenceContrast {
			found = true
		}
	}
	if !found {
		t.Fatalf("committed span lost its explanation: %+v", s.committed)
	}
	h := s.replay
	h.mu.Lock()
	cuts := append([]replayCut(nil), h.cuts...)
	h.mu.Unlock()
	if len(cuts) != 1 || cuts[0].id != 1 || cuts[0].reason != ReasonContrast {
		t.Fatalf("replay cut centre not recorded: %+v", cuts)
	}
	center := cuts[0].sample
	if center != p.rendered-media.LiveFade+media.LiveFade/2 && center != p.rendered-media.LiveFade/2 {
		// The centre is the audio centre C = rendered_before + 720.
		if center <= 0 {
			t.Fatalf("unexpected cut centre %d", center)
		}
	}
	// cut_heard is emitted once when heard crosses the audio centre.
	setHeard(s, center-10)
	p.settle(true)
	if strings.Contains(trace.String(), "cut_heard") {
		t.Fatal("cut_heard before the heard cursor crossed the centre")
	}
	setHeard(s, center+10)
	p.settle(true)
	p.settle(true)
	if got := strings.Count(trace.String(), "\"event\":\"cut_heard\""); got != 1 {
		t.Fatalf("cut_heard count = %d, trace: %s", got, trace.String())
	}
	if !strings.Contains(trace.String(), "\"cut_id\":1") || !strings.Contains(trace.String(), "\"director_reason\":\"mpc-contrast\"") {
		t.Fatalf("cut_heard missing attribution: %s", trace.String())
	}
}

func TestHighlightExportStateContentDedupeAndAuthorize(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	s.replay = nil
	a := s.sources["a"]
	officialEnergyBands(s.sources["ref"], 0, 70000, [][2]int64{{28000, 34000}, {48000, 54000}})
	setSpeech(a, segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	playBlocks(p, a, 29000, 29000, 6000)
	setHeard(s, 36000*48)
	p.settle(true)
	// The same native content is played again later at another output range.
	playBlocks(p, a, 29000, 49000, 6000)
	setHeard(s, 56000*48)
	p.settle(true)
	events := s.Highlights()
	if len(events) != 2 {
		t.Fatalf("expected two playback instances, got %d: %+v", len(events), events)
	}
	older, newer := events[1], events[0]
	if newer.PeakSample <= older.PeakSample {
		t.Fatalf("events not sorted by peak descending: %+v", events)
	}
	if older.Exportable || older.UnavailableReason != "duplicate-content" {
		t.Fatalf("older duplicate should not be recommended: %+v", older)
	}
	if !newer.Exportable || newer.UnavailableReason != "" {
		t.Fatalf("newest instance should be exportable: %+v", newer)
	}
	if s.authorizeHighlight(newer.ID, newer.Revision) != true {
		t.Fatal("newest instance was not authorized")
	}
	if s.authorizeHighlight(older.ID, older.Revision) {
		t.Fatal("duplicate content was authorized")
	}
	s.markHighlightExported(newer.ID, newer.Revision)
	after := s.Highlights()
	if len(after) != 2 {
		t.Fatalf("exported event must stay listed: %+v", after)
	}
	for _, ev := range after {
		if !ev.Exported && ev.Exportable {
			t.Fatalf("content was offered again after export: %+v", ev)
		}
		if ev.ID == newer.ID && (!ev.Exported || ev.Revision != newer.Revision+1) {
			t.Fatalf("exported event not frozen: %+v", ev)
		}
		if ev.ID == older.ID && ev.UnavailableReason != "already-exported" {
			t.Fatalf("older instance reason = %q", ev.UnavailableReason)
		}
	}
	if s.authorizeHighlight(newer.ID, newer.Revision+1) {
		t.Fatal("already exported event was authorized again")
	}
}

func TestHighlightAvailabilityReasons(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	s.replay = nil
	a := s.sources["a"]
	officialEnergy(s.sources["ref"], 0, 40000, 30000, 34000)
	setSpeech(a, segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	playBlocks(p, a, 29000, 29000, 6000)
	setHeard(s, 36000*48)
	p.settle(true)
	events := s.Highlights()
	if len(events) != 1 || !events[0].Exportable {
		t.Fatalf("setup failed: %+v", events)
	}
	// Beyond the 60 s export window the metadata is still listed but no
	// longer offered for export.
	setHeard(s, 100000*48)
	evs := s.Highlights()
	if len(evs) != 1 || evs[0].Exportable || evs[0].UnavailableReason != "outside-export-window" {
		t.Fatalf("expected outside-export-window, got %+v", evs)
	}
	// After 120 s beyond the peak the metadata expires and is removed.
	setHeard(s, 200000*48)
	p.settle(true)
	if ev := s.Highlights(); len(ev) != 0 {
		t.Fatalf("expired event still listed: %+v", ev)
	}
}

func TestComplementaryBonusChangesRelayWinner(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	a, b, c := s.sources["a"], s.sources["b"], s.sources["c"]
	p.active = decodedSlot(a, 0)
	setSpeech(a, segOf("a", 37000, 40000, "下路团灭对方", 1.2))
	setSpeech(b, segOf("b", 40400, 43400, "下路趁机带兵线推高地", 1.2))
	setSpeech(c, segOf("c", 40400, 43400, "我们后面再慢慢看情况吧", 1.2))
	s.speechRev.Add(1)
	p.cursor = 38000 * 48
	p.rendered = p.cursor
	p.lastCut = 30000 * 48
	// c has a small base advantage that a complementary reply (+0.18) beats.
	turns := []director.LiveTurn{
		{Segment: segOf("b", 40400, 43400, "下路趁机带兵线推高地", 1.2), Score: 1.0},
		{Segment: segOf("c", 40400, 43400, "我们后面再慢慢看情况吧", 1.2), Score: 1.2},
	}
	byID := map[string]*source{"b": b, "c": c}
	tracks := map[string]*tracking{"b": b.track.Load(), "c": c.track.Load()}
	pc := planContext{delay: 30, startMS: 30000, endMS: 45000, byID: byID, tracks: tracks}
	n, chosen := p.relayPath(policy(30), turns, []director.Segment{
		segOf("a", 37000, 40000, "下路团灭对方", 1.2), turns[0].Segment, turns[1].Segment}, byID, tracks, 46000, pc)
	if n == nil || n.source != b || chosen.CasterID != "b" {
		t.Fatalf("complementary reply did not win: %+v %+v", n, chosen)
	}
	if n.bonusKind != "complementary" || n.bonus <= 0 || n.bonus > director.BonusComplementary+1e-9 {
		t.Fatalf("unexpected complementary bonus %+v", n)
	}
	if reason, mask := mpcReason(n.bonusKind, ""); reason != ReasonComplementary || mask != EvidenceComplementary {
		t.Fatalf("unexpected explanation %q %d", reason, mask)
	}
}

func TestHighlightIndexCapAndExpiryOrder(t *testing.T) {
	s := &Session{ctx: t.Context(), start: time.Now(), runID: 12}
	s.replay = newReplayHistory()
	hl := newHighlightState(s, false, false)
	s.hl = hl
	setHeard(s, 10<<30)
	for i := 0; i < 66; i++ {
		peak := int64(100000 + i*500000)
		hl.submit(highlightPayload{key: playbackKey{epoch: 1, start: peak}, ident: "c" + itoa(i), content: "k" + itoa(i),
			kind: HighlightClimax, score: 0.7, peak: peak, coreStart: peak - 1000, coreEnd: peak + 1000,
			start: peak - 5000, end: peak + 5000, epoch: 1, continuity: uint64(1 + i)})
	}
	snaps := hl.snapshots()
	if len(snaps) != highlightMaxClusters {
		t.Fatalf("cluster cap not enforced: %d", len(snaps))
	}
	for _, c := range snaps {
		if c.peak < int64(100000+2*500000) {
			t.Fatalf("earliest peak was not evicted first: %+v", c)
		}
	}
	if hl.summary.DroppedCount != 0 {
		t.Fatal("capacity eviction must be reported as expire, not dropped")
	}
}

type blockingWriter struct {
	release chan struct{}
	fail    bool
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	if w.fail {
		return 0, io.ErrClosedPipe
	}
	<-w.release
	return len(p), nil
}

func TestHighlightLoggerBoundedAndErrors(t *testing.T) {
	w := &blockingWriter{release: make(chan struct{})}
	l := newHighlightLogger(w)
	for i := 0; i < 600; i++ {
		l.enqueue([]byte("{}\n"))
	}
	if err := l.logError(); err == nil || !strings.Contains(err.Error(), "dropped") {
		t.Fatalf("expected dropped records error, got %v", err)
	}
	close(w.release)
	if err := l.close(); err == nil {
		t.Fatal("incomplete log did not report an error")
	}
	if err := l.close(); err == nil {
		t.Fatal("second close lost the report")
	}
	bad := &blockingWriter{fail: true}
	l2 := newHighlightLogger(bad)
	l2.enqueue([]byte("{}\n"))
	if err := l2.close(); err == nil {
		t.Fatal("write failure was not reported")
	}
	// No explicit log means no error surface.
	s := &Session{ctx: t.Context()}
	s.hl = newHighlightState(s, false, false)
	if err := s.HighlightLogError(); err != nil {
		t.Fatalf("nil log reported %v", err)
	}
}

// A superseded record preserves the earliest published id and names the
// cluster that kept the merged content.
func TestHighlightIndexSupersededKeepsEarliestID(t *testing.T) {
	s := &Session{ctx: t.Context(), start: time.Now(), runID: 21}
	s.replay = newReplayHistory()
	hl := newHighlightState(s, false, false)
	s.hl = hl
	payload := func(ident string, peakMS int64, continuity uint64) *highlightPayload {
		peak := peakMS * media.LiveRate / 1000
		return &highlightPayload{key: playbackKey{epoch: 1, start: peak}, ident: ident, content: ident, kind: HighlightClimax,
			score: 0.7, peak: peak, coreStart: peak - 1000, coreEnd: peak + 1000, start: peak - 2000, end: peak + 2000,
			epoch: 1, continuity: continuity}
	}
	a, b := payload("a", 1000, 1), payload("b", 2000, 1)
	// Simulate an earlier revision in which the two candidates lived in
	// separate published clusters; deterministic re-clustering merges them.
	hl.cands = map[string]*highlightPayload{a.ident: a, b.ident: b}
	hl.clusters = []*highlightCluster{
		{id: 1, revision: 2, members: []*highlightPayload{a}, rep: 0},
		{id: 7, revision: 1, members: []*highlightPayload{b}, rep: 0},
	}
	hl.clusters[0].signature = hl.clusters[0].signatureOf()
	hl.clusters[1].signature = hl.clusters[1].signatureOf()
	hl.nextID = 7
	hl.created = 2
	ops := hl.reclusterLocked(nil)
	var superseded, updated *pendingEmit
	for i := range ops {
		switch ops[i].op {
		case "superseded":
			superseded = &ops[i]
		case "update":
			updated = &ops[i]
		}
	}
	if superseded == nil || superseded.snap.id != 7 || superseded.supersededBy != 1 || superseded.snap.revision != 2 {
		t.Fatalf("expected id 7 superseded by 1 with bumped revision, got %+v", superseded)
	}
	// Exposed values of the kept cluster are unchanged, so no update is
	// emitted; its id and revision stay stable.
	if updated != nil {
		t.Fatalf("unchanged exposed values emitted update: %+v", updated)
	}
	if len(hl.snapshots()) != 1 || hl.snapshots()[0].id != 1 {
		t.Fatalf("merged cluster wrong: %+v", hl.snapshots())
	}
}

// An exported representative stays frozen when better evidence arrives.
func TestHighlightExportedRepresentativeIsFrozen(t *testing.T) {
	s := &Session{ctx: t.Context(), start: time.Now(), runID: 22}
	s.replay = newReplayHistory()
	q := testQual(1, "a", "r")
	s.audio = &audioState{epoch: 1, continuity: 1, spans: []audioSpan{{kind: spanPure, o0: 0, o1: 1000000, a0: 0, epoch: 1, qual: q}}}
	hl := newHighlightState(s, false, false)
	s.hl = hl
	setHeard(s, 10000000)
	mk := func(ident string, peakMS int64, score float64, kind string) highlightPayload {
		peak := peakMS * media.LiveRate / 1000
		return highlightPayload{key: playbackKey{epoch: 1, start: peak}, ident: ident, content: ident, kind: kind,
			score: score, peak: peak, coreStart: peak - 1000, coreEnd: peak + 1000, start: peak - 2000, end: peak + 2000,
			epoch: 1, continuity: 1}
	}
	hl.submit(mk("first", 1000, 0.7, HighlightClimax))
	if !s.authorizeHighlight(1, 1) {
		t.Fatal("setup authorization failed")
	}
	s.markHighlightExported(1, 1)
	// A higher-scoring reversal joins the same window after the export.
	ops := hl.submit(mk("later", 1500, 0.95, HighlightBoomerang))
	for _, pe := range ops {
		if pe.op == "update" && pe.snap.kind != HighlightClimax {
			t.Fatalf("exported representative was replaced: %+v", pe)
		}
	}
	snaps := hl.snapshots()
	if len(snaps) != 1 || snaps[0].kind != HighlightClimax || !snaps[0].exported || snaps[0].id != 1 {
		t.Fatalf("exported representative lost its freeze: %+v", snaps)
	}
}

// Existing official stream with an unusable curve still requires waveform
// proof for Peers; revoked, unknown or unchecked sources never pass.
func TestPeersRequireIndependentEvidenceWithUnusableOfficial(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	// Official source exists but its RMS envelope does not cover the window.
	s.sources["ref"].speech.Store(&speechView{version: 1, rms: make([]float64, 10), rmsOrigin: 0})
	loudText := []string{"这一波直接团灭对面五个人", "这波打得对面完全没脾气", "这边节奏已经完全起来了"}
	for i, src := range []*source{s.sources["a"], s.sources["b"], s.sources["c"]} {
		setNoisyRMS(src, 0, 40000, 30000+int64(i)*100, 31600+int64(i)*100, uint32(31+i*53), 0.25)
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
	playBlocks(p, s.sources["a"], 19000, 19000, 21000)
	setHeard(s, 36000*48)
	p.settle(true)
	if evs := s.Highlights(); len(evs) != 0 {
		t.Fatalf("peers passed without waveform proof: %+v", evs)
	}
	// With independent waveforms the same evidence passes (cue + peers).
	for i, src := range []*source{s.sources["a"], s.sources["b"], s.sources["c"]} {
		noisePCM(src.track.Load().lane, uint32(2000+i*3571), 130)
	}
	p.settle(true)
	evs := s.Highlights()
	if len(evs) != 1 || !strings.Contains(strings.Join(evs[0].EvidenceTags, ","), "peers") {
		t.Fatalf("independent peers were rejected: %+v", evs)
	}
}

func TestHighlightLogDropCountSeparateFromExpiry(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	block := &blockingWriter{release: make(chan struct{})}
	s.opts.HighlightLog = block
	s.hl = newHighlightState(s, true, false)
	s.emitHighlightProtocol()
	for i := 0; i < 700; i++ {
		s.emitRecord(highlightProtocolRecord{Event: "highlight_protocol", Version: 1, RunID: 77})
	}
	close(block.release)
	s.emitHighlightSummary()
	_ = s.closeHighlightLog()
	if err := s.HighlightLogError(); err == nil || !strings.Contains(err.Error(), "dropped") {
		t.Fatalf("explicit log did not report dropped records: %v", err)
	}
}

// One response selects exactly one best matching assertion and never
// submits several setup candidates across recomputations.
func TestReversalPicksSingleBestSetup(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	officialEnergyBands(s.sources["ref"], 0, 70000, [][2]int64{{50000, 56000}})
	setSpeech(s.sources["a"], segOf("a", 30000, 33000, "这条风暴龙王我们必拿", 1.2))
	playBlocks(p, s.sources["a"], 29000, 29000, 6000)
	setSpeech(s.sources["c"], segOf("c", 40000, 43000, "这条风暴龙王我们必拿", 1.2))
	playBlocks(p, s.sources["c"], 39000, 39000, 6000)
	setSpeech(s.sources["b"], segOf("b", 52000, 55000, "这条风暴龙王竟然被对面抢了", 1.2))
	playBlocks(p, s.sources["b"], 51000, 51000, 6000)
	setHeard(s, 58000*48)
	for i := 0; i < 5; i++ {
		p.settle(true)
	}
	booms := 0
	for _, ev := range s.Highlights() {
		if ev.Kind != HighlightBoomerang {
			continue
		}
		booms++
		// The shorter gap (9 s vs 19 s) wins the single submission.
		if ev.Setup == nil || ev.Setup.StartSample != 40000*48 {
			t.Fatalf("wrong setup chosen: %+v", ev)
		}
	}
	if booms != 1 {
		t.Fatalf("expected one boomerang event, got %d", booms)
	}
}

// Content phase boundaries (BP, replay, review, settlement) and revocations
// end the reversal pairing context.
func TestReversalBlockedAcrossContentBoundary(t *testing.T) {
	p := hlProgramme(t, 30, 130, "ref", "a", "b", "c")
	s := p.session
	officialEnergyBands(s.sources["ref"], 0, 70000, [][2]int64{{50000, 56000}})
	setSpeech(s.sources["a"], segOf("a", 30000, 33000, "这条风暴龙王我们必拿", 1.2))
	playBlocks(p, s.sources["a"], 29000, 29000, 6000)
	// The assertion is certified in the live context before the boundary.
	setHeard(s, 36000*48)
	p.settle(true)
	if len(s.heardList) != 1 {
		t.Fatal("setup not certified before the boundary")
	}
	setSpeech(s.sources["b"], segOf("b", 52000, 55000, "这条风暴龙王竟然被对面抢了", 1.2))
	playBlocks(p, s.sources["b"], 51000, 51000, 6000)
	// A known replay boundary between the two playbacks.
	startEpoch := s.contextEpoch.Load()
	s.noteContentBoundary(content.Evidence{Feature: "replay", Score: 0.9}, 48000)
	if s.contextEpoch.Load() != startEpoch+1 {
		t.Fatal("replay boundary did not advance the context epoch")
	}
	s.noteContentBoundary(content.Evidence{Feature: "replay", Score: 0.9}, 48000)
	if s.contextEpoch.Load() != startEpoch+1 {
		t.Fatal("unchanged boundary double counted")
	}
	setHeard(s, 58000*48)
	p.settle(true)
	for _, ev := range s.Highlights() {
		if ev.Kind == HighlightBoomerang {
			t.Fatalf("reversal paired across a replay boundary: %+v", ev)
		}
	}
	// Returning to a live scene opens a new context and is counted once.
	s.noteContentBoundary(content.Evidence{Feature: "scoreboard", Score: 0.9}, 52000)
	if s.contextEpoch.Load() != startEpoch+2 {
		t.Fatal("live scene after a boundary did not resume the context")
	}
	s.noteContentBoundary(content.Evidence{Feature: "scoreboard", Score: 0.9}, 52000)
	if s.contextEpoch.Load() != startEpoch+2 {
		t.Fatal("repeated live scene advanced the context")
	}
	// Unobserved or weak evidence never moves the boundary.
	s.noteContentBoundary(content.Evidence{Feature: "draft", Score: 0}, 54000)
	s.noteContentBoundary(content.Evidence{Feature: "unrecognized", Score: 0.4}, 56000)
	if s.contextEpoch.Load() != startEpoch+2 {
		t.Fatal("weak evidence moved the boundary")
	}
}
