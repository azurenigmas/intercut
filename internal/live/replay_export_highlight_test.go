package live

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

// addProgrammePCM appends a continuous test tone to the replay PCM buffer.
func addProgrammePCM(h *replayHistory, start, end int64) {
	const block = 4800
	for at := start; at < end; at += block {
		n := min(int64(block), end-at)
		samples := make([]float32, n*2)
		for i := int64(0); i < n; i++ {
			v := float32(.4 * math.Sin(2*math.Pi*440*float64(at+i)/48000))
			samples[i*2], samples[i*2+1] = v, v
		}
		h.pcm.Add(ingest.PCM{Start: at, Samples: samples})
	}
}

// addVisibleRange records one visual scene covering [start,end) with a frozen
// layer stack. A new layer forces a scene boundary at start.
func addVisibleRange(h *replayHistory, slot *slot, start, end int64) {
	const block = 4800
	for at := start; at < end; at += block {
		h.addVisual(at, visual{main: slot, mediaOffset: 0})
	}
	h.addVisual(end, visual{main: slot, mediaOffset: 0})
}

// submitCertifiedCandidate inserts one certified candidate through the same
// highlight index path the programme thread uses.
func installCertifiedAudioSpan(s *Session, q *qualification, epoch, continuity uint64, start, end int64) {
	a := s.audioInit()
	a.spanMu.Lock()
	a.spans = append(a.spans, audioSpan{kind: spanPure, o0: start, o1: end, qual: q, epoch: epoch, continuity: continuity})
	a.spanMu.Unlock()
}

func submitCertifiedCandidate(t *testing.T, s *Session, q *qualification, p highlightPayload) uint64 {
	t.Helper()
	hl := s.highlightStateInit()
	if p.key == (playbackKey{}) {
		p.key = playbackKey{epoch: 1, start: p.coreStart}
	}
	if p.ident == "" {
		p.ident = fmt.Sprintf("test-%s-%d", p.kind, p.peak)
	}
	if p.content == "" {
		p.content = p.ident
	}
	if len(p.casters) == 0 {
		p.casters = []string{"c1"}
	}
	if len(p.deps) == 0 {
		p.deps = []*qualification{q}
	}
	if p.tags == nil {
		p.tags = []string{"off", "peers"}
	}
	hl.submit(p)
	for _, snap := range hl.snapshots() {
		if snap.content == p.content && snap.peak == p.peak {
			return snap.id
		}
	}
	t.Fatalf("certified candidate was not inserted: %+v", p)
	return 0
}

func TestExportLatestHighlightPublishesEditableBundle(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	f.fill(t, 0, 3*48000)
	f.markHeard(3 * 48000)
	s := f.session
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
	id := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.82, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		tags: []string{"off", "peers"}, casters: []string{"c1"},
		epoch: 1, continuity: 1,
	})
	out := filepath.Join(t.TempDir(), "highlight")
	result, err := s.ExportLatestHighlight(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	if result.ID != id || result.Kind != HighlightClimax || result.Score != 0.82 ||
		result.StartSample != 0 || result.EndSample != 3*48000 || result.Frames != 90 || result.Directory != absOut {
		t.Fatalf("result = %+v", result)
	}
	mp4 := filepath.Join(out, "programme.mp4")
	if frames := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=nb_frames", "-of", "csv=p=0", mp4); frames != "90" {
		t.Fatalf("video frames = %s, want 90", frames)
	}
	if samples := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=duration_ts", "-of", "csv=p=0", mp4); samples != "144000" {
		t.Fatalf("audio duration_ts = %s, want 144000", samples)
	}
	if info, err := os.Stat(filepath.Join(out, "programme.wav")); err != nil || info.Size() != 44+3*48000*2*2 {
		t.Fatalf("WAV size = %v, %v", info, err)
	}
	report, err := media.MeasureLoudness(t.Context(), ffmpeg, mp4, 0, 0)
	if err != nil || report.InputTP > -3 {
		t.Fatalf("AAC true peak %.2f dBTP exceeds ceiling: %v", report.InputTP, err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var timeline struct {
		FPS        int                     `json:"fps"`
		Frames     int64                   `json:"frames"`
		Audio      string                  `json:"audio"`
		Shots      []json.RawMessage       `json:"shots"`
		ExportMeta *media.ReplayExportMeta `json:"export_meta"`
		Markers    []media.ReplayMarker    `json:"markers"`
	}
	if err := json.Unmarshal(raw, &timeline); err != nil {
		t.Fatal(err)
	}
	if timeline.FPS != 30 || timeline.Frames != 90 || timeline.Audio != "programme.wav" || len(timeline.Shots) != 1 {
		t.Fatalf("timeline = %+v", timeline)
	}
	if timeline.ExportMeta == nil || timeline.ExportMeta.Mode != "highlight" || timeline.ExportMeta.HighlightID != id ||
		timeline.ExportMeta.Kind != HighlightClimax || timeline.ExportMeta.Score != 0.82 ||
		timeline.ExportMeta.StartSample != 0 || timeline.ExportMeta.EndSample != 3*48000 ||
		strings.Join(timeline.ExportMeta.EvidenceTags, ",") != "off,peers" {
		t.Fatalf("export_meta = %+v", timeline.ExportMeta)
	}
	var anchor, cut *media.ReplayMarker
	for i := range timeline.Markers {
		switch timeline.Markers[i].Kind {
		case "anchor":
			anchor = &timeline.Markers[i]
		case "cut":
			cut = &timeline.Markers[i]
		}
	}
	// anchor [85000,110000) at 30 fps: in=floor(53.125)=53, out=ceil(68.75)=69.
	if anchor == nil || anchor.ID != id || anchor.InFrame != 53 || anchor.OutFrame != 69 {
		t.Fatalf("anchor marker = %+v", anchor)
	}
	// Fixture cut centre 24000: in=15, out=16.
	if cut == nil || cut.ID != 11 || cut.InFrame != 15 || cut.OutFrame != 16 || cut.DirectorReason != "mpc-climax" {
		t.Fatalf("cut marker = %+v", cut)
	}
	xmlData, err := os.ReadFile(filepath.Join(out, "premiere.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version  int `xml:"version,attr"`
		Sequence struct {
			Duration int64 `xml:"duration"`
			Markers  []struct {
				Name    string `xml:"name"`
				Comment string `xml:"comment"`
				In      int64  `xml:"in"`
				Out     int64  `xml:"out"`
			} `xml:"marker"`
		} `xml:"sequence"`
	}
	if err := xml.Unmarshal(xmlData, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != 5 || doc.Sequence.Duration != 90 || len(doc.Sequence.Markers) != len(timeline.Markers) {
		t.Fatalf("xml = %+v", doc.Sequence)
	}
	for i, m := range timeline.Markers {
		x := doc.Sequence.Markers[i]
		wantName := fmt.Sprintf("%s-%d", m.Kind, m.ID)
		wantComment := fmt.Sprintf("id=%d;kind=%s", m.ID, m.Kind)
		if m.DirectorReason != "" {
			wantComment += ";reason=" + m.DirectorReason
		}
		if len(m.EvidenceTags) > 0 {
			wantComment += ";tags=" + strings.Join(m.EvidenceTags, ",")
		}
		if x.In != m.InFrame || x.Out != m.OutFrame || x.Name != wantName || x.Comment != wantComment {
			t.Fatalf("xml marker %d mismatch: %+v vs %+v", i, x, m)
		}
	}
	zipped, err := zip.OpenReader(out + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	defer zipped.Close()
	for _, entry := range zipped.File {
		content, err := fs.ReadFile(zipped, entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		disk, err := os.ReadFile(filepath.Join(out, entry.Name))
		if err != nil || !bytes.Equal(content, disk) {
			t.Fatalf("ZIP differs for %s: %v", entry.Name, err)
		}
	}
	// The cluster is marked exported only after publication succeeded.
	events := s.Highlights()
	if len(events) != 1 || events[0].ID != id || !events[0].Exported {
		t.Fatalf("exported state = %+v", events)
	}
	// No second candidate: records exist but none usable -> unavailable, not "no highlight".
	if _, err := s.ExportLatestHighlight(t.Context(), filepath.Join(t.TempDir(), "again")); !errors.Is(err, ErrHighlightUnavailable) {
		t.Fatalf("second export err = %v, want ErrHighlightUnavailable", err)
	}
}

func TestExportLatestHighlightNoHighlightAndUnavailable(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 2)
	f.fill(t, 0, 2*48000)
	f.markHeard(2 * 48000)
	s := f.session
	dir := filepath.Join(t.TempDir(), "none")
	if _, err := s.ExportLatestHighlight(t.Context(), dir); !errors.Is(err, ErrNoHighlight) {
		t.Fatalf("err = %v, want ErrNoHighlight", err)
	}
	for _, path := range []string{dir, dir + ".zip"} {
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("ErrNoHighlight created %s", path)
		}
	}
	// A record whose core end has not been heard yet is unavailable with a reason.
	q := f.source.admission.Load().qual
	submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.9, peak: 150000,
		coreStart: 140000, coreEnd: 200000, start: 140000, end: 200000,
		epoch: 1, continuity: 1,
	})
	dir2 := filepath.Join(t.TempDir(), "late")
	_, err = s.ExportLatestHighlight(t.Context(), dir2)
	if !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "awaiting-heard") {
		t.Fatalf("err = %v, want awaiting-heard unavailable", err)
	}
	for _, path := range []string{dir2, dir2 + ".zip"} {
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("unavailable export created %s", path)
		}
	}
	if events := s.Highlights(); len(events) != 1 || events[0].Exported {
		t.Fatalf("unavailable candidate must not be marked exported: %+v", events)
	}
}

func TestExportLatestHighlightConflictDoesNotMarkExported(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	f.fill(t, 0, 3*48000)
	f.markHeard(3 * 48000)
	s := f.session
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
	id := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.8, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		epoch: 1, continuity: 1,
	})
	dir := filepath.Join(t.TempDir(), "conflict")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExportLatestHighlight(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v, want target conflict", err)
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "keep" {
		t.Fatalf("existing target modified: %v %q", err, data)
	}
	if events := s.Highlights(); len(events) != 1 || events[0].ID != id || events[0].Exported {
		t.Fatalf("conflict must not mark exported: %+v", events)
	}
	// The same cluster can still be exported to a new destination afterwards.
	retry := filepath.Join(t.TempDir(), "retry")
	result, err := s.ExportLatestHighlight(t.Context(), retry)
	if err != nil || result.ID != id {
		t.Fatalf("retry = %+v, %v", result, err)
	}
}

func TestExportLatestHighlightSkipsUnavailableCandidate(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	// 8 second fixture: [0,6s) has a decodable source, [6s,8s) references a
	// qualified but evicted source. Candidate 1 is higher scored and hits the
	// evicted tail; candidate 2 (boomerang) stays inside [0,6s).
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 8)
	s := f.session
	h := s.replay
	validEnd := int64(6 * 48000)
	total := int64(8 * 48000)

	badLane := &lane{epoch: 99}
	badQ := &qualification{caster: "caster-b", label: "c2"}
	badQ.alive.Store(true)
	badPermit := &admission{lane: badLane, qual: badQ}
	badSrc := &source{profile: config.Caster{ID: "caster-b"}, ring: ingest.NewRing(120*time.Second, 4096)}
	badSrc.admission.Store(badPermit)
	badTrack := &tracking{lane: badLane, permit: badPermit, version: 1}
	badSlot := &slot{source: badSrc, track: badTrack}

	addVisibleRange(h, f.slot, 0, validEnd)
	addVisibleRange(h, badSlot, validEnd, total)
	addProgrammePCM(h, 0, total)
	f.markHeard(total)
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, validEnd)
	installCertifiedAudioSpan(s, q, 1, 2, validEnd, total)

	// Higher-score climax near the evicted tail (would need the bad scene).
	idBad := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.95, peak: 7 * 48000,
		coreStart: 6*48000 + 24000, coreEnd: 7*48000 + 24000,
		start: 0, end: 400000,
		epoch: 1, continuity: 2, ident: "climax-tail", content: "content-climax-tail",
	})
	// Lesser-score boomerang fully inside the valid scene: setup 1.0-1.2s,
	// payoff 2.0-2.2s -> window [0.98s, 2.5s).
	idGood := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightBoomerang, score: 0.8, peak: 2*48000 + 9600,
		coreStart: 48000, coreEnd: 105600, start: 0, end: 249600,
		epoch: 1, continuity: 1, ident: "boomerang-good", content: "content-boomerang-good",
		setup:  &HighlightPhrase{Caster: "c1", StartSample: 48000, EndSample: 57600},
		payoff: &HighlightPhrase{Caster: "c2", StartSample: 96000, EndSample: 105600},
	})
	if idBad == idGood {
		t.Fatal("candidates merged unexpectedly")
	}
	out := filepath.Join(t.TempDir(), "fallback")
	result, err := s.ExportLatestHighlight(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	if result.ID != idGood || result.Kind != HighlightBoomerang || result.Score != 0.8 {
		t.Fatalf("result = %+v, want candidate %d", result, idGood)
	}
	// setup-2s clamps to 0, payoff+3s = 5.2s = 249600 samples -> 156 frames at 30 fps.
	if result.StartSample != 0 || result.EndSample != 249600 || result.Frames != 156 {
		t.Fatalf("unexpected boomerang window: %+v", result)
	}
	raw, err := os.ReadFile(filepath.Join(out, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var timeline struct {
		Frames     int64                   `json:"frames"`
		ExportMeta *media.ReplayExportMeta `json:"export_meta"`
		Markers    []media.ReplayMarker    `json:"markers"`
	}
	if err := json.Unmarshal(raw, &timeline); err != nil {
		t.Fatal(err)
	}
	if timeline.ExportMeta == nil || timeline.ExportMeta.HighlightID != idGood || timeline.ExportMeta.Kind != HighlightBoomerang {
		t.Fatalf("export_meta = %+v", timeline.ExportMeta)
	}
	var roles []string
	for _, m := range timeline.Markers {
		if m.ID == idGood {
			roles = append(roles, m.Kind)
		}
	}
	if strings.Join(roles, ",") != "setup,payoff" {
		t.Fatalf("boomerang markers = %+v", timeline.Markers)
	}
	events := s.Highlights()
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	for _, ev := range events {
		if ev.ID == idGood && !ev.Exported {
			t.Fatal("exported candidate not marked")
		}
		if ev.ID == idBad && ev.Exported {
			t.Fatal("skipped candidate must not be marked exported")
		}
	}
}

func withReplayAuthorizeHook(t *testing.T, fn func(HighlightEvent)) {
	t.Helper()
	prev := replayAuthorizeHook
	replayAuthorizeHook = fn
	t.Cleanup(func() { replayAuthorizeHook = prev })
}

func newHighlightExportFixture(t *testing.T, ffmpeg string) (*replayTestFixture, uint64) {
	t.Helper()
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	f.fill(t, 0, 3*48000)
	f.markHeard(3 * 48000)
	s := f.session
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
	id := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.82, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		epoch: 1, continuity: 1,
	})
	return f, id
}

func assertNoReplayArtifacts(t *testing.T, dir string) {
	t.Helper()
	for _, path := range []string{dir, dir + ".zip"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("failed export left artifact: %s", path)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".intercut-replay-") {
			t.Fatalf("staging directory left behind: %s", entry.Name())
		}
	}
}

func TestExportLatestHighlightRevokedBeforePublishAborts(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f, id := newHighlightExportFixture(t, ffmpeg)
	s := f.session
	q := f.source.admission.Load().qual
	calls := 0
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		calls++
		if calls == 2 {
			// Revocation after encoding but before final publication.
			q.alive.Store(false)
		}
	})
	out := filepath.Join(t.TempDir(), "revoked")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) {
		t.Fatalf("err = %v, want ErrHighlightUnavailable", err)
	}
	if calls != 2 {
		t.Fatalf("authorize calls = %d, want 2", calls)
	}
	assertNoReplayArtifacts(t, out)
	for _, ev := range s.Highlights() {
		if ev.ID == id && ev.Exported {
			t.Fatalf("revoked candidate must not be marked exported: %+v", ev)
		}
	}
}

func TestExportLatestHighlightTruncatedBeforePublishAborts(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f, id := newHighlightExportFixture(t, ffmpeg)
	s := f.session
	calls := 0
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		calls++
		if calls == 2 {
			// A reset consumed the tail after the snapshot was encoded.
			s.replay.pcm.Truncate(2 * 48000)
		}
	})
	out := filepath.Join(t.TempDir(), "truncated")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("err = %v, want retention abort", err)
	}
	if calls != 2 {
		t.Fatalf("authorize calls = %d, want 2", calls)
	}
	assertNoReplayArtifacts(t, out)
	events := s.Highlights()
	if len(events) != 1 || events[0].ID != id || events[0].Exported {
		t.Fatalf("truncated candidate must not be marked exported: %+v", events)
	}
}

func TestExportLatestHighlightConcurrentRequestIsBusy(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f, id := newHighlightExportFixture(t, ffmpeg)
	s := f.session
	entered := make(chan struct{})
	release := make(chan struct{})
	first := true
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		if first {
			first = false
			close(entered)
			<-release
		}
	})
	out := filepath.Join(t.TempDir(), "busy")
	done := make(chan error, 1)
	go func() {
		_, err := s.ExportLatestHighlight(t.Context(), out)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("export did not reach authorization")
	}
	if _, err := s.ExportLatestHighlight(t.Context(), out+"-second"); !errors.Is(err, errReplayBusy) {
		t.Fatalf("concurrent export err = %v, want busy", err)
	}
	if err := s.ExportReplayRange(t.Context(), 0, 48000, out+"-third"); !errors.Is(err, errReplayBusy) {
		t.Fatalf("concurrent range export err = %v, want busy", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first export failed: %v", err)
	}
	if events := s.Highlights(); len(events) != 1 || events[0].ID != id || !events[0].Exported {
		t.Fatalf("events = %+v", events)
	}
}

func TestExportLatestHighlightCanceledContext(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	f, _ := newHighlightExportFixture(t, ffmpeg)
	s := f.session
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out := filepath.Join(t.TempDir(), "canceled")
	if _, err := s.ExportLatestHighlight(ctx, out); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	assertNoReplayArtifacts(t, out)
	// Cancellation while encoding must also leave nothing published.
	ctx2, cancel2 := context.WithCancel(t.Context())
	withReplayAuthorizeHook(t, func(HighlightEvent) { cancel2() })
	out2 := filepath.Join(t.TempDir(), "canceled-mid")
	if _, err := s.ExportLatestHighlight(ctx2, out2); !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-cancel err = %v, want context.Canceled", err)
	}
	assertNoReplayArtifacts(t, out2)
	if events := s.Highlights(); len(events) != 1 || events[0].Exported {
		t.Fatalf("canceled export must not mark exported: %+v", events)
	}
}

func TestExportReplayDurationAndNonFrameRate(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	// 24 fps, original duration API: F = duration*fps exactly, no re-rounding.
	f := newReplayTestFixture(t, ffmpeg, 10, 24, 90, 3)
	f.fill(t, 0, 3*48000)
	f.markHeard(3 * 48000)
	s := f.session
	base := t.TempDir()
	if err := s.ExportReplay(t.Context(), 500*time.Millisecond, filepath.Join(base, "short")); err == nil {
		t.Fatal("sub-second duration must be rejected")
	}
	if err := s.ExportReplay(t.Context(), 61*time.Second, filepath.Join(base, "long")); err == nil {
		t.Fatal("duration over 60s must be rejected")
	}
	if err := s.ExportReplay(t.Context(), 60*time.Second, filepath.Join(base, "unplayed")); err == nil {
		t.Fatal("duration longer than played material must be rejected")
	}
	out := filepath.Join(base, "one-sec")
	if err := s.ExportReplay(t.Context(), time.Second, out); err != nil {
		t.Fatal(err)
	}
	if frames := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=nb_frames", "-of", "csv=p=0", filepath.Join(out, "programme.mp4")); frames != "24" {
		t.Fatalf("24 fps 1s frames = %s, want 24", frames)
	}
	// A range whose width is not a whole number of frames at 59 fps keeps
	// F = floor(width*fps/48000), span = floor(F*48000/fps) and end fixed.
	f59 := newReplayTestFixture(t, ffmpeg, 10, 59, 90, 3)
	f59.fill(t, 0, 3*48000)
	f59.markHeard(3 * 48000)
	out59 := filepath.Join(t.TempDir(), "fps59")
	if err := f59.session.ExportReplayRange(t.Context(), 0, 100000, out59); err != nil {
		t.Fatal(err)
	}
	// F = floor(100000*59/48000) = 122, span = floor(122*48000/59) = 99254.
	if frames := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=nb_frames", "-of", "csv=p=0", filepath.Join(out59, "programme.mp4")); frames != "122" {
		t.Fatalf("59 fps frames = %s, want 122", frames)
	}
	if samples := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=duration_ts", "-of", "csv=p=0", filepath.Join(out59, "programme.mp4")); samples != "99254" {
		t.Fatalf("59 fps audio samples = %s, want 99254", samples)
	}
	if info, err := os.Stat(filepath.Join(out59, "programme.wav")); err != nil || info.Size() != 44+99254*2*2 {
		t.Fatalf("59 fps WAV size = %v, %v", info, err)
	}
}

func TestExportLatestHighlightCameraFailureIsUnavailable(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	s := f.session
	h := s.replay
	// The camera layer is qualified but its ring snapshot is evicted.
	badLane := &lane{epoch: 77}
	badQ := &qualification{caster: "caster-cam", label: "c2"}
	badQ.alive.Store(true)
	badPermit := &admission{lane: badLane, qual: badQ}
	badSrc := &source{profile: config.Caster{ID: "caster-cam"}, ring: ingest.NewRing(120*time.Second, 4096)}
	badSrc.admission.Store(badPermit)
	badTrack := &tracking{lane: badLane, permit: badPermit, version: 1}
	badCam := &slot{source: badSrc, track: badTrack}
	const block = 4800
	for at := int64(0); at < 3*48000; at += block {
		h.addVisual(at, visual{main: f.slot, camera: badCam, mediaOffset: 0,
			crop: config.CameraCrop{X: .25, Y: .25, Width: .5, Height: .5}})
	}
	h.addVisual(3*48000, visual{main: f.slot, camera: badCam, mediaOffset: 0,
		crop: config.CameraCrop{X: .25, Y: .25, Width: .5, Height: .5}})
	addProgrammePCM(h, 0, 3*48000)
	f.markHeard(3 * 48000)
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
	submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.8, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		epoch: 1, continuity: 1,
	})
	out := filepath.Join(t.TempDir(), "camera")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "camera") {
		t.Fatalf("err = %v, want camera unavailable", err)
	}
	assertNoReplayArtifacts(t, out)
	// Ordinary range export does not run highlight qualification, but a broken
	// camera snapshot must still fail the export without publishing.
	out2 := filepath.Join(t.TempDir(), "camera-range")
	if err := s.ExportReplayRange(t.Context(), 0, 48000, out2); err == nil {
		t.Fatal("range export with evicted camera must fail")
	}
	assertNoReplayArtifacts(t, out2)
}

func TestExportLatestHighlightStaysInsideContinuitySegment(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	f.fill(t, 0, 3*48000)
	f.markHeard(3 * 48000)
	s := f.session
	q := f.source.admission.Load().qual
	// Two continuity segments: [0,1s) is continuity 1, [1s,3s) is continuity 2.
	a := s.audioInit()
	a.spanMu.Lock()
	a.spans = append(a.spans,
		audioSpan{kind: spanPure, o0: 0, o1: 48000, qual: q, epoch: 1, continuity: 1},
		audioSpan{kind: spanPure, o0: 48000, o1: 3 * 48000, qual: q, epoch: 1, continuity: 2})
	a.spanMu.Unlock()
	submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.8, peak: 115000,
		coreStart: 100000, coreEnd: 130000, start: 0, end: 144000,
		epoch: 1, continuity: 2,
	})
	out := filepath.Join(t.TempDir(), "continuity")
	result, err := s.ExportLatestHighlight(t.Context(), out)
	if err != nil {
		t.Fatal(err)
	}
	// Context may not cross into continuity 1: lower bound is 48000.
	if result.StartSample < 48000 || result.EndSample > 3*48000 {
		t.Fatalf("window crossed a continuity boundary: %+v", result)
	}
	if result.StartSample > 100000 || result.EndSample < 130000 {
		t.Fatalf("window dropped the core: %+v", result)
	}
}

// replayExtraSlot builds an additional qualified source/slot sharing the
// fixture ring, with its own admission token. Used to exercise context-only,
// camera and main-picture revocation.
func replayExtraSlot(ring *ingest.Ring, epoch uint64, offset float64, id string, q *qualification) *slot {
	q.alive.Store(true)
	l := &lane{epoch: epoch}
	permit := &admission{lane: l, qual: q}
	src := &source{profile: config.Caster{ID: id}, ring: ring}
	src.admission.Store(permit)
	return &slot{source: src, track: &tracking{lane: l, permit: permit, version: 1, offset: offset}}
}

func TestExportLatestHighlightRejectsContextPictureRevocation(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	s := f.session
	h := s.replay
	// Context scene [0,1s) uses a separate picture source; the core
	// [2s,3s) uses the valid main fixture source.
	qCtx := &qualification{caster: "caster-ctx", label: "cctx"}
	ctxSlot := replayExtraSlot(f.ring, f.epoch, f.track.offset, "caster-ctx", qCtx)
	for at := int64(0); at < 48000; at += 4800 {
		h.addVisual(at, visual{main: ctxSlot, mediaOffset: 0})
	}
	for at := int64(48000); at < 3*48000; at += 4800 {
		h.addVisual(at, visual{main: f.slot, mediaOffset: 0})
	}
	h.addVisual(3*48000, visual{main: f.slot, mediaOffset: 0})
	addProgrammePCM(h, 0, 3*48000)
	f.markHeard(3 * 48000)
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
	id := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.82, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		epoch: 1, continuity: 1,
	})
	calls := 0
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		calls++
		if calls == 2 {
			// Only the context picture qualification is revoked after
			// encoding; the core source, audio and evidence stay valid.
			qCtx.alive.Store(false)
		}
	})
	out := filepath.Join(t.TempDir(), "context")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "qualification") {
		t.Fatalf("err = %v, want context qualification abort", err)
	}
	if calls != 2 {
		t.Fatalf("authorize calls = %d, want 2", calls)
	}
	assertNoReplayArtifacts(t, out)
	for _, ev := range s.Highlights() {
		if ev.ID == id && ev.Exported {
			t.Fatal("context-revoked candidate must not be marked exported")
		}
	}
}

func TestExportLatestHighlightRejectsCameraRevocation(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	s := f.session
	h := s.replay
	qCam := &qualification{caster: "caster-cam", label: "ccam"}
	camSlot := replayExtraSlot(f.ring, f.epoch, f.track.offset, "caster-cam", qCam)
	crop := config.CameraCrop{X: .25, Y: .25, Width: .5, Height: .5}
	for at := int64(0); at < 3*48000; at += 4800 {
		h.addVisual(at, visual{main: f.slot, camera: camSlot, mediaOffset: 0, crop: crop})
	}
	h.addVisual(3*48000, visual{main: f.slot, camera: camSlot, mediaOffset: 0, crop: crop})
	addProgrammePCM(h, 0, 3*48000)
	f.markHeard(3 * 48000)
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
	id := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.82, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		epoch: 1, continuity: 1,
	})
	calls := 0
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		calls++
		if calls == 2 {
			// Only the PiP camera qualification is revoked after encoding.
			qCam.alive.Store(false)
		}
	})
	out := filepath.Join(t.TempDir(), "camera-revoked")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "qualification") {
		t.Fatalf("err = %v, want camera qualification abort", err)
	}
	if calls != 2 {
		t.Fatalf("authorize calls = %d, want 2", calls)
	}
	assertNoReplayArtifacts(t, out)
	for _, ev := range s.Highlights() {
		if ev.ID == id && ev.Exported {
			t.Fatal("camera-revoked candidate must not be marked exported")
		}
	}
}

func TestExportLatestHighlightRejectsMainPictureRevocation(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	s := f.session
	h := s.replay
	// The official main picture has its own qualification; the audio span
	// and evidence use the separate caster qualification.
	qMain := &qualification{caster: "official", label: "coff"}
	mainSlot := replayExtraSlot(f.ring, f.epoch, f.track.offset, "official", qMain)
	for at := int64(0); at < 3*48000; at += 4800 {
		h.addVisual(at, visual{main: mainSlot, mediaOffset: 0})
	}
	h.addVisual(3*48000, visual{main: mainSlot, mediaOffset: 0})
	addProgrammePCM(h, 0, 3*48000)
	f.markHeard(3 * 48000)
	q := f.source.admission.Load().qual
	installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
	id := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.82, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		epoch: 1, continuity: 1,
	})
	calls := 0
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		calls++
		if calls == 2 {
			// Only the main picture qualification is revoked after encoding.
			qMain.alive.Store(false)
		}
	})
	out := filepath.Join(t.TempDir(), "main-revoked")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "qualification") {
		t.Fatalf("err = %v, want main qualification abort", err)
	}
	if calls != 2 {
		t.Fatalf("authorize calls = %d, want 2", calls)
	}
	assertNoReplayArtifacts(t, out)
	for _, ev := range s.Highlights() {
		if ev.ID == id && ev.Exported {
			t.Fatal("main-picture-revoked candidate must not be marked exported")
		}
	}
}

func TestExportLatestHighlightAllowsNormalRetentionRollout(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f, id := newHighlightExportFixture(t, ffmpeg)
	s := f.session
	h := s.replay
	calls := 0
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		calls++
		if calls == 2 {
			// The frozen snapshot is already copied; normal retention rolls
			// the replay history window past it while encoding finishes.
			h.mu.Lock()
			h.scenes = nil
			h.mu.Unlock()
			h.pcm.PCMBuffer = ingest.NewPCMBuffer(2, 48000)
		}
	})
	out := filepath.Join(t.TempDir(), "aged")
	result, err := s.ExportLatestHighlight(t.Context(), out)
	if err != nil {
		t.Fatalf("normal retention roll-out must not abort publication: %v", err)
	}
	if result.ID != id || result.Frames != 90 {
		t.Fatalf("result = %+v", result)
	}
	if calls != 2 {
		t.Fatalf("authorize calls = %d, want 2", calls)
	}
	if events := s.Highlights(); len(events) != 1 || events[0].ID != id || !events[0].Exported {
		t.Fatalf("events = %+v", events)
	}
}

func TestExportLatestHighlightRejectsUnknownContinuity(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	f.fill(t, 0, 3*48000)
	f.markHeard(3 * 48000)
	s := f.session
	q := f.source.admission.Load().qual
	// No audio span table entry for this continuity segment.
	submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.8, peak: 2 * 48000,
		coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
		epoch: 1, continuity: 7,
	})
	out := filepath.Join(t.TempDir(), "unknown-continuity")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) || !strings.Contains(err.Error(), "continuity") {
		t.Fatalf("err = %v, want unknown continuity rejection", err)
	}
	assertNoReplayArtifacts(t, out)
}

func TestExportLatestHighlightIncludeTextBoundedAndPrivate(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	exportText := func(t *testing.T, include bool, text string) (string, string) {
		t.Helper()
		f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
		f.fill(t, 0, 3*48000)
		f.markHeard(3 * 48000)
		s := f.session
		s.opts.HighlightIncludeText = include
		q := f.source.admission.Load().qual
		installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
		submitCertifiedCandidate(t, s, q, highlightPayload{
			kind: HighlightClimax, score: 0.82, peak: 2 * 48000,
			coreStart: 85000, coreEnd: 110000, start: 0, end: 4 * 48000,
			epoch: 1, continuity: 1, text: text,
		})
		out := filepath.Join(t.TempDir(), "text")
		if _, err := s.ExportLatestHighlight(t.Context(), out); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(out, "timeline.json"))
		if err != nil {
			t.Fatal(err)
		}
		xmlData, err := os.ReadFile(filepath.Join(out, "premiere.xml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw), string(xmlData)
	}
	// Explicit include: bounded summary appears only in timeline.json.
	raw, xmlData := exportText(t, true, "这条风暴龙王竟然被对面抢了")
	var timeline struct {
		ExportMeta *media.ReplayExportMeta `json:"export_meta"`
	}
	if err := json.Unmarshal([]byte(raw), &timeline); err != nil {
		t.Fatal(err)
	}
	if timeline.ExportMeta == nil || timeline.ExportMeta.Text != "这条风暴龙王竟然被对面抢了" {
		t.Fatalf("export_meta text = %+v", timeline.ExportMeta)
	}
	if strings.Contains(xmlData, "风暴龙王") || strings.Contains(strings.ToLower(xmlData), "<text>") {
		t.Fatal("premiere.xml must never carry text")
	}
	// Overlong summary is truncated to 48 characters.
	raw, _ = exportText(t, true, strings.Repeat("龙", 60))
	if err := json.Unmarshal([]byte(raw), &timeline); err != nil {
		t.Fatal(err)
	}
	if timeline.ExportMeta == nil || utf8.RuneCountInString(timeline.ExportMeta.Text) != 48 {
		t.Fatalf("bounded text = %+v", timeline.ExportMeta)
	}
	// Unsafe summary (link/handle) is dropped completely.
	raw, xmlData = exportText(t, true, "看 https://evil.example 和 @caster token=abc")
	if strings.Contains(raw, "evil.example") || strings.Contains(raw, "@caster") || strings.Contains(raw, "\"text\"") {
		t.Fatalf("unsafe summary leaked: %s", raw)
	}
	if strings.Contains(xmlData, "evil.example") || strings.Contains(xmlData, "@caster") {
		t.Fatal("unsafe summary leaked into XML")
	}
	// Default export never contains the summary even when B stores text.
	raw, xmlData = exportText(t, false, "默认不应出现的句子")
	if strings.Contains(raw, "默认不应出现") || strings.Contains(raw, "\"text\"") {
		t.Fatalf("default export leaked text: %s", raw)
	}
	if strings.Contains(xmlData, "默认不应出现") {
		t.Fatal("default XML leaked text")
	}
}

func TestExportLatestHighlightRejectsContextAudioAndFadeRevocation(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f, id := newHighlightExportFixture(t, ffmpeg)
	s := f.session
	qA := f.source.admission.Load().qual
	// Replace the single span with a context/fade layout: the core is pure
	// qA, while context and the incoming fade's other side use qCtx.
	qCtx := &qualification{caster: "caster-ctx", label: "caudio"}
	qCtx.alive.Store(true)
	a := s.audioInit()
	a.spanMu.Lock()
	a.spans = []audioSpan{
		{kind: spanPure, o0: 0, o1: 84000, qual: qCtx, epoch: 1, continuity: 1},
		{kind: spanFade, o0: 84000, o1: 85440, qual: qA, other: qCtx, epoch: 1, continuity: 1},
		{kind: spanPure, o0: 85440, o1: 3 * 48000, qual: qA, epoch: 1, continuity: 1},
	}
	a.spanMu.Unlock()
	calls := 0
	withReplayAuthorizeHook(t, func(HighlightEvent) {
		calls++
		if calls == 2 {
			// Only the context/fade-side qualification is revoked after
			// encoding; the core pure audio qualification stays valid.
			qCtx.alive.Store(false)
		}
	})
	out := filepath.Join(t.TempDir(), "context-audio")
	_, err = s.ExportLatestHighlight(t.Context(), out)
	if !errors.Is(err, ErrHighlightUnavailable) {
		t.Fatalf("err = %v, want unavailable after context audio revocation", err)
	}
	if calls != 2 {
		t.Fatalf("authorize calls = %d, want 2", calls)
	}
	assertNoReplayArtifacts(t, out)
	for _, ev := range s.Highlights() {
		if ev.ID == id && ev.Exported {
			t.Fatal("context-audio-revoked candidate must not be marked exported")
		}
	}
}
