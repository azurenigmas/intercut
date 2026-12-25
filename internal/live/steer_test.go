package live

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/azurenigmas/intercut/internal/media"
)

// steerProgramme prepares the standard fixture at a live-like position with an
// elapsed dwell so both the relay and the pinned branch of plan() are reachable.
func steerProgramme(t *testing.T, delay int) *programme {
	t.Helper()
	p := testProgramme(t, delay)
	p.cursor = 20 * media.LiveRate
	p.rendered = p.cursor
	p.emitted = p.cursor
	p.lastCut = 0
	p.session.ready.Store(true)
	p.session.applied.Store(int32(delay))
	return p
}

// steerSkip records one skip request exactly like syncSteering would.
func steerSkip(p *programme) {
	p.skip = &skipIntent{source: p.active.source.profile.ID, issued: p.rendered, expires: p.rendered + steerSkipWindow}
}

// pinCaster writes a configured pin exactly like a roster reconciliation
// would, keeping the configuration copy and the source metadata in step.
func pinCaster(s *Session, id string, pinned bool) {
	for i := range s.roster {
		if s.roster[i].ID == id {
			s.roster[i].Pinned = pinned
		}
	}
	src := s.sources[id]
	meta := src.meta()
	meta.Pinned = pinned
	src.pref.Store(&meta)
	src.profile.Pinned = pinned
}

// requestSkip drives the public request path on a programme that is on air.
func requestSkip(t *testing.T, p *programme) {
	t.Helper()
	p.syncSteering()
	if got := p.session.RequestSkipCurrent(); !got.Accepted {
		t.Fatalf("skip request rejected: %+v", got)
	}
	p.syncSteering()
	if p.skip == nil {
		t.Fatal("accepted skip request did not reach the programme")
	}
}

// TestSteerSkipUsesEarliestLegalTurn: two legal turns are offered; the skip
// takes the earlier legal seam and its explanation never falls back to the MPC
// reason. With no legal turn at all no shot is prepared.
func TestSteerSkipUsesEarliestLegalTurn(t *testing.T) {
	p := steerProgramme(t, 30)
	s := p.session
	ref, b, c := p.active.source, s.sources["b"], s.sources["c"]
	relaySpeech(ref, 18000, 20000, "上路已经到位")
	relaySpeech(b, 21400, 24000, "这一波")
	relaySpeech(c, 22000, 25000, "对面没有闪现了直接开团")
	// The unmodified relay solve prefers a different turn than the earliest
	// legal seam, so the assertion below proves the skip path did the choosing.
	if n := p.plan(); n == nil || n.source != c {
		t.Fatalf("relay solve changed its preference: %+v", n)
	}
	requestSkip(t, p)
	n := p.plan()
	if n == nil || n.source != b {
		t.Fatalf("skip did not choose the earliest legal turn: %+v", n)
	}
	if n.mode != "mpc" || n.reason != ReasonUserSkip || n.mask != EvidenceNone || n.bonus != 0 {
		t.Fatalf("skip explanation = mode %q reason %q mask %d bonus %v", n.mode, n.reason, n.mask, n.bonus)
	}
	if n.videoAt != 21240*48 {
		t.Fatalf("skip seam = %d, want the first legal seam at 21240 ms", n.videoAt)
	}
	if p.skip == nil {
		t.Fatal("an unconsumed skip must stay usable until the splice commits")
	}

	// With no legal turn left there is no shot at all, and the request is kept
	// for a later tick rather than silently dropped.
	for _, src := range []*source{b, c} {
		src.speech.Store(&speechView{version: 1})
	}
	if n := p.plan(); n != nil {
		t.Fatalf("skip cut without a legal turn: %+v", n)
	}
	if p.skip == nil {
		t.Fatal("failed skip attempt dropped the request")
	}
}

// TestSteerSkipKeepsDwellAndSeam: the skip never relaxes the minimum dwell or
// the two-sided silent seam that firstRelay already enforces.
func TestSteerSkipKeepsDwellAndSeam(t *testing.T) {
	p := steerProgramme(t, 12)
	s := p.session
	ref, b := p.active.source, s.sources["b"]
	relaySpeech(ref, 18000, 20000, "上路已经到位")
	relaySpeech(b, 21400, 24000, "这一波可以反打")
	requestSkip(t, p)

	// Freshly cut: the dwell has not elapsed at the candidate seam.
	p.lastCut = p.rendered - media.LiveRate
	if n := p.plan(); n != nil {
		t.Fatalf("skip cut before the minimum dwell: %+v", n)
	}
	if p.skip == nil {
		t.Fatal("dwell refusal dropped the request")
	}
	// Once the dwell has elapsed the same request finds the legal seam.
	p.lastCut = p.rendered - 8*media.LiveRate
	n := p.plan()
	if n == nil || n.source != b || n.reason != ReasonUserSkip || n.oldAt-p.lastCut < policy(12).MinTurnMs*48 {
		t.Fatalf("skip after the dwell = %+v", n)
	}

	// No silent seam on the incoming lane: speech runs through the seam.
	b.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{20000 * 16, 26000 * 16}}})
	if n := p.plan(); n != nil {
		t.Fatalf("skip cut without an incoming pause: %+v", n)
	}
	// No silent seam on the outgoing lane.
	ref.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{18000 * 16, 22000 * 16}}})
	b.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{21400 * 16, 24000 * 16}}})
	if n := p.plan(); n != nil {
		t.Fatalf("skip cut without an outgoing pause: %+v", n)
	}
}

// TestSteerSkipExpiryResetAndCommit: the request expires after eight seconds,
// a pending request is discarded by resetOutput, and one successful splice
// consumes it.
func TestSteerSkipExpiryResetAndCommit(t *testing.T) {
	p := steerProgramme(t, 30)
	s := p.session
	ref, b := p.active.source, s.sources["b"]
	relaySpeech(ref, 18000, 20000, "上路已经到位")
	relaySpeech(b, 21400, 24000, "这一波可以反打")
	requestSkip(t, p)
	issued := p.skip.issued
	if issued != p.rendered || p.skip.expires != issued+steerSkipWindow {
		t.Fatalf("skip window = %+v", p.skip)
	}
	// Within the window the request survives a sync.
	p.syncSteering()
	if p.skip == nil {
		t.Fatal("request expired inside its window")
	}
	// Past the window it is dropped.
	p.rendered = p.skip.expires + 1
	p.syncSteering()
	if p.skip != nil {
		t.Fatal("request survived its eight second window")
	}

	// Changing the on-air source drops the request.
	p.rendered = p.cursor
	steerSkip(p)
	a := s.sources["a"]
	p.active = decodedSlot(a, p.cursor)
	p.syncSteering()
	if p.skip != nil {
		t.Fatal("request survived a source change")
	}

	// One successful splice consumes it.
	p.active = decodedSlot(ref, p.cursor)
	steerSkip(p)
	n := p.plan()
	if n == nil || n.reason != ReasonUserSkip {
		t.Fatalf("skip shot = %+v", n)
	}
	commitFixture(t, p, n)
	if p.skip != nil {
		t.Fatal("committed splice did not consume the request")
	}

	// Leaving the delayed director (dropLookahead) clears it too.
	p.active = decodedSlot(ref, p.cursor)
	steerSkip(p)
	p.emitted = p.rendered - media.LiveRate/2
	p.dropLookahead()
	p.syncSteering()
	if p.skip != nil {
		t.Fatal("dropLookahead kept the request")
	}

	// resetOutput discards anything still queued before the reset.
	if got := s.RequestSkipCurrent(); !got.Accepted {
		t.Fatalf("skip request rejected: %+v", got)
	}
	p.syncSteering()
	if p.skip == nil {
		t.Fatal("request did not reach the programme")
	}
	p.resetOutput()
	if s.skipDone.Load() != s.skipReq.Load() {
		t.Fatalf("resetOutput kept a stale request: req %d done %d", s.skipReq.Load(), s.skipDone.Load())
	}
	if p.skip != nil || p.focusCaster != "" {
		t.Fatalf("resetOutput kept steering state: %+v", p.skip)
	}
	// A request issued before the reset can never be replayed afterwards.
	p.rendered = 20 * media.LiveRate
	p.cursor = p.rendered
	p.syncSteering()
	if p.skip != nil {
		t.Fatal("pre-reset request replayed into the new output generation")
	}
}

// TestSteerFocusRuntimePinned: a runtime focus pins one caster for this solve
// only, reports ReasonUserFocus with no evidence, leaves config and roster
// untouched, yields to a configured pin, never cuts to an ineligible target and
// still obeys dwell and seam guards.
func TestSteerFocusRuntimePinned(t *testing.T) {
	p := steerProgramme(t, 12)
	s := p.session
	ref, b, c := p.active.source, s.sources["b"], s.sources["c"]
	relaySpeech(ref, 18000, 20000, "上路已经到位")
	relaySpeech(b, 21400, 24000, "这一波可以反打")
	relaySpeech(c, 30000, 33000, "后期可以开龙")

	lease := s.SetTempFocus("b")
	if lease.Token == 0 || lease.Caster != "b" {
		t.Fatalf("lease = %+v", lease)
	}
	p.syncSteering()
	if p.focusCaster != "b" {
		t.Fatalf("focus did not reach the programme: %q", p.focusCaster)
	}
	n := p.plan()
	if n == nil || n.source != b {
		t.Fatalf("focused shot = %+v", n)
	}
	if n.reason != ReasonUserFocus || n.mask != EvidenceNone || n.mode != "mpc" || n.bonus != 0 {
		t.Fatalf("focus explanation = mode %q reason %q mask %d bonus %v", n.mode, n.reason, n.mask, n.bonus)
	}
	// Only this solve was pinned: nothing in the roster or the source profiles
	// was written.
	for _, caster := range s.roster {
		if caster.Pinned {
			t.Fatalf("runtime focus wrote the roster: %+v", caster)
		}
	}
	for _, src := range s.sources {
		if src.profile.Pinned {
			t.Fatalf("runtime focus wrote a source profile: %+v", src.profile)
		}
	}

	// A pending skip request cannot be recorded while a focus is held.
	if got := s.RequestSkipCurrent(); got.Accepted || got.Reason == "" {
		t.Fatalf("skip during focus = %+v", got)
	}

	// Dwell still applies to the focused handoff.
	p.lastCut = p.rendered - media.LiveRate
	if n := p.plan(); n != nil {
		t.Fatalf("focused cut before the minimum dwell: %+v", n)
	}
	// So does the two-sided silent seam.
	p.lastCut = 0
	b.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{19000 * 16, 26000 * 16}}})
	if n := p.plan(); n != nil {
		t.Fatalf("focused cut without a seam: %+v", n)
	}
	b.track.Load().lane.safety.Store(&nativeSpeechView{covered: 115 * analysisRate, raw: []speechSpan{{21400 * 16, 24000 * 16}}})

	// Releasing the lease restores ordinary planning.
	s.ReleaseTempFocus(lease)
	p.syncSteering()
	if p.focusCaster != "" {
		t.Fatalf("released focus stayed active: %q", p.focusCaster)
	}
	if n := p.plan(); n == nil || n.reason == ReasonUserFocus {
		t.Fatalf("released focus still pinned: %+v", n)
	}

	// A stale lease never releases a newer one.
	first := s.SetTempFocus("b")
	second := s.SetTempFocus("c")
	s.ReleaseTempFocus(first)
	p.syncSteering()
	if p.focusCaster != "c" {
		t.Fatalf("stale lease released the newer focus: %q", p.focusCaster)
	}
	s.ReleaseTempFocus(second)
	p.syncSteering()
	if p.focusCaster != "" {
		t.Fatal("focus not released")
	}

	// A configured pin wins over the runtime focus.
	pinCaster(s, "a", true)
	if got := s.RequestSkipCurrent(); got.Accepted || !strings.Contains(got.Reason, "固定") {
		t.Fatalf("skip with a configured pin = %+v", got)
	}
	s.SetTempFocus("b")
	p.syncSteering()
	if n := p.plan(); n == nil || n.reason != ReasonPinned || n.source == b {
		t.Fatalf("configured pin did not win: %+v", n)
	}

	// A target that is not a candidate cannot be pinned at all.
	pinCaster(s, "a", false)
	c.speech.Store(nil)
	s.SetTempFocus("c")
	p.syncSteering()
	if n := p.plan(); n != nil && n.reason == ReasonUserFocus {
		t.Fatalf("focused an ineligible target: %+v", n)
	}
}

// TestSteerConcurrentSafety hammers the public steering API from several
// goroutines while a programme thread keeps planning.
func TestSteerConcurrentSafety(t *testing.T) {
	p := steerProgramme(t, 30)
	s := p.session
	ref, b, c := p.active.source, s.sources["b"], s.sources["c"]
	relaySpeech(ref, 18000, 20000, "上路已经到位")
	relaySpeech(b, 21400, 24000, "这一波可以反打")
	relaySpeech(c, 22000, 25000, "对面没有闪现了")

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		for i := 0; i < 150; i++ {
			p.syncSteering()
			p.plan()
			p.rendered += media.LiveRate / 100
			p.cursor = p.rendered
		}
	}()
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var lease FocusLease
			for {
				select {
				case <-done:
					return
				default:
				}
				switch i {
				case 0:
					s.RequestSkipCurrent()
				case 1:
					lease = s.SetTempFocus("b")
				case 2:
					s.ReleaseTempFocus(lease)
				default:
					if s.HeardSample() < 0 {
						t.Error("negative heard sample")
						return
					}
					_ = s.ControlMonitor()
					_ = s.Monitor()
				}
			}
		}(i)
	}
	wg.Wait()
	s.ReleaseTempFocus(s.SetTempFocus("b"))
	p.syncSteering()
	if p.focusCaster != "" {
		t.Fatalf("focus left behind after concurrent release: %q", p.focusCaster)
	}
}

// TestExportHighlightSpecific: an export by ID never substitutes another
// candidate, and every refusal wraps ErrHighlightUnavailable.
func TestExportHighlightSpecific(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	// 20 s of material, heard clock at 70 s: the export window is [10 s, 20 s].
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 20)
	f.fill(t, 0, 20*48000)
	s := f.session
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 20*48000)
	high := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.9, peak: 19*48000 + 24000,
		coreStart: 18*48000 + 24000, coreEnd: 19*48000 + 24000,
		epoch: 1, continuity: 1, ident: "climax-high", content: "content-high",
	})
	low := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.5, peak: 11 * 48000,
		coreStart: 10*48000 + 24000, coreEnd: 11*48000 + 24000,
		epoch: 1, continuity: 1, ident: "climax-low", content: "content-low",
	})
	// Out of the 60 second export window.
	old := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.7, peak: 48000,
		coreStart: 24000, coreEnd: 72000,
		epoch: 1, continuity: 1, ident: "climax-old", content: "content-old",
	})
	// Certified but not available yet: its core has not been heard.
	dead := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.6, peak: 30 * 48000,
		coreStart: 29 * 48000, coreEnd: 71 * 48000,
		epoch: 1, continuity: 1, ident: "climax-dead", content: "content-dead",
	})
	s.heard.Store(70 * 48000)
	s.emittedTo.Store(70 * 48000)
	if ids := len(s.Highlights()); ids != 4 {
		t.Fatalf("highlights = %d, want 4 separate clusters", ids)
	}
	// Exporting the lower-scored ID must not substitute the higher one.
	dir := filepath.Join(t.TempDir(), "specific")
	result, err := s.ExportHighlight(t.Context(), low, dir)
	if err != nil {
		t.Fatal(err)
	}
	if result.ID != low || result.Kind != HighlightClimax || result.Score != 0.5 {
		t.Fatalf("result = %+v, want highlight %d", result, low)
	}
	for _, ev := range s.Highlights() {
		switch ev.ID {
		case low:
			if !ev.Exported {
				t.Fatal("exported highlight was not marked exported")
			}
		case high:
			if ev.Exported {
				t.Fatal("the higher candidate was substituted and marked exported")
			}
		}
	}
	// Already exported.
	again := filepath.Join(t.TempDir(), "again")
	if _, err := s.ExportHighlight(t.Context(), low, again); !errors.Is(err, ErrHighlightUnavailable) {
		t.Fatalf("already exported err = %v", err)
	}
	assertNoReplayArtifacts(t, again)
	// Unknown ID.
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := s.ExportHighlight(t.Context(), 1<<40, missing); !errors.Is(err, ErrHighlightUnavailable) {
		t.Fatalf("unknown id err = %v", err)
	}
	assertNoReplayArtifacts(t, missing)
	// Outside the 60 second export window.
	outside := filepath.Join(t.TempDir(), "outside")
	if _, err := s.ExportHighlight(t.Context(), old, outside); !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "outside-export-window") {
		t.Fatalf("out-of-window err = %v", err)
	}
	assertNoReplayArtifacts(t, outside)
	// Material unavailable.
	deadDir := filepath.Join(t.TempDir(), "dead")
	if _, err := s.ExportHighlight(t.Context(), dead, deadDir); !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "awaiting-heard") {
		t.Fatalf("unavailable material err = %v", err)
	}
	assertNoReplayArtifacts(t, deadDir)
	// Busy: another export already holds the session lock.
	s.replayMu.Lock()
	busy := filepath.Join(t.TempDir(), "busy")
	if _, err := s.ExportHighlight(t.Context(), high, busy); !errors.Is(err, ErrReplayBusy) {
		s.replayMu.Unlock()
		t.Fatalf("busy err = %v", err)
	}
	s.replayMu.Unlock()
	assertNoReplayArtifacts(t, busy)
	// The remaining named candidate still exports normally.
	final := filepath.Join(t.TempDir(), "final")
	if result, err := s.ExportHighlight(t.Context(), high, final); err != nil || result.ID != high {
		t.Fatalf("final export = %+v, %v", result, err)
	}
}

// TestMonitorMarksAndSameMonitor: Monitor() reports the certified highlights in
// programme milliseconds and the same shape sameMonitor compares.
func TestMonitorMarksAndSameMonitor(t *testing.T) {
	s := &Session{ctx: t.Context(), replay: newReplayHistory(), pcm: make(chan []float32, 3)}
	s.hl = newHighlightState(s, false, false)
	s.heard.Store(2 * 48000)
	s.emittedTo.Store(2 * 48000)
	q := &qualification{caster: "caster-a", label: "c1"}
	q.alive.Store(true)
	hl := s.hl
	hl.submit(highlightPayload{
		kind: HighlightClimax, score: 0.8, peak: 96000,
		coreStart: 90000, coreEnd: 100000, start: 0, end: 200000,
		tags: []string{"off", "peers"}, casters: []string{"c1"},
		epoch: 1, continuity: 1, ident: "climax-a", content: "content-a",
		deps: []*qualification{q},
	})
	events := s.Highlights()
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	m := s.Monitor()
	if len(m.Marks) != len(events) {
		t.Fatalf("marks = %+v", m.Marks)
	}
	for i, ev := range events {
		want := ProgramMark{ID: ev.ID, Kind: ev.Kind, PeakMS: ev.PeakSample / 48,
			Exported: ev.Exported, Exportable: ev.Exportable, Tags: strings.Join(ev.EvidenceTags, ",")}
		if m.Marks[i] != want {
			t.Fatalf("mark %d = %+v, want %+v", i, m.Marks[i], want)
		}
		if m.Marks[i].PeakMS != 2000 || m.Marks[i].Tags != "off,peers" {
			t.Fatalf("mark %d = %+v", i, m.Marks[i])
		}
	}
	// sameMonitor compares Marks with slices.Equal, which needs comparable
	// elements.
	if !slices.Equal(m.Marks, slices.Clone(m.Marks)) {
		t.Fatal("identical marks must compare equal")
	}
	changed := append([]ProgramMark(nil), m.Marks...)
	changed[0].Exported = !changed[0].Exported
	if slices.Equal(m.Marks, changed) {
		t.Fatal("a changed mark must compare different")
	}
	seen := map[ProgramMark]bool{m.Marks[0]: true}
	if !seen[m.Marks[0]] {
		t.Fatal("ProgramMark is not comparable")
	}
	// ControlMonitor leaves Marks empty so the controls never read the index.
	c := s.ControlMonitor()
	if c.Marks != nil || c.History != nil || c.Plan != nil {
		t.Fatalf("control monitor carried diagnostics: %+v", c)
	}
	if c.Direct != m.Direct || c.AppliedDelay != m.AppliedDelay {
		t.Fatalf("control monitor disagrees with the monitor: %+v vs %+v", c, m)
	}
}

// TestControlMonitorZeroAlloc: ControlMonitor must stay allocation free.
func TestControlMonitorZeroAlloc(t *testing.T) {
	s := &Session{ctx: t.Context()}
	s.ready.Store(true)
	s.applied.Store(12) // delayed programme: Direct stays false
	var got ProgramMonitor
	allocs := testing.AllocsPerRun(100, func() {
		got = s.ControlMonitor()
	})
	if allocs != 0 {
		t.Fatalf("ControlMonitor allocated %v times per run", allocs)
	}
	if got.Direct || got.AppliedDelay != 12 || got.Marks != nil {
		t.Fatalf("control monitor = %+v", got)
	}
}

// TestMarkerReasonSteer: the steer reasons survive into the exported markers.
func TestMarkerReasonSteer(t *testing.T) {
	for _, reason := range []string{ReasonUserSkip, ReasonUserFocus} {
		if markerReason(reason) != reason {
			t.Fatalf("markerReason(%q) = %q", reason, markerReason(reason))
		}
	}
	if markerReason("unknown-steer") != "" {
		t.Fatal("unknown reason must not be exported as a marker")
	}
	ev := HighlightEvent{ID: 7, Kind: HighlightClimax, Score: 0.8,
		PeakSample: 2 * media.LiveRate, CoreStartSample: 85000, CoreEndSample: 110000,
		StartSample: 0, EndSample: 4 * media.LiveRate, OutputEpoch: 1, ContinuityID: 1}
	cuts := []replayCut{{sample: 100000, id: 3, reason: ReasonUserSkip}, {sample: 120000, id: 4, reason: ReasonUserFocus}}
	plan, reason := planHighlightExport(ev, 30, 0, 4*media.LiveRate, cuts)
	if reason != "" {
		t.Fatalf("plan refused: %s", reason)
	}
	found := map[string]bool{}
	for _, marker := range plan.markers {
		if marker.Kind != media.MarkerCut {
			if len(marker.EvidenceTags) != 0 {
				t.Fatalf("steer highlight carries evidence tags: %+v", marker)
			}
			continue
		}
		found[marker.DirectorReason] = true
		if marker.DirectorReason == "" {
			t.Fatalf("steer cut lost its reason: %+v", marker)
		}
	}
	if !found[ReasonUserSkip] || !found[ReasonUserFocus] {
		t.Fatalf("steer markers = %v", found)
	}
}
