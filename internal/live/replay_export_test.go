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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

// replayTestFixture builds a deterministic, decodable MPEG-TS ring and a bare
// Session wired to the replay history. No audio device or network is opened.
type replayTestFixture struct {
	session *Session
	slot    *slot
	track   *tracking
	source  *source
	ring    *ingest.Ring
	epoch   uint64
}

func newReplayTestFixture(t *testing.T, ffmpeg string, tsFPS, outputFPS, height int, seconds int) *replayTestFixture {
	t.Helper()
	work := t.TempDir()
	tsPath := filepath.Join(work, "fixture.ts")
	args := []string{"-v", "error", "-f", "lavfi", "-i",
		fmt.Sprintf("color=c=red:s=160x90:r=%d:d=%d", tsFPS, seconds+2),
		"-c:v", "libx264", "-g", strconv.Itoa(tsFPS), "-pix_fmt", "yuv420p", "-f", "mpegts", tsPath}
	cmd := exec.CommandContext(t.Context(), ffmpeg, args...)
	platform.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture ffmpeg: %v: %s", err, out)
	}
	data, err := os.ReadFile(tsPath)
	if err != nil {
		t.Fatal(err)
	}
	ring := ingest.NewRing(120*time.Second, ingest.DefaultBytes)
	capture := ingest.Capture{Ring: ring}
	opened := make(chan uint64, 1)
	if err := capture.IndexTS(t.Context(), bytes.NewReader(data), true, func(_ context.Context, epoch uint64) {
		opened <- epoch
	}); err != nil {
		t.Fatal(err)
	}
	epoch := <-opened
	bounds, ok := ring.Bounds()
	if !ok || bounds.End-bounds.Start < ingest.Clock*int64(seconds-1) {
		t.Fatalf("ring not indexed: %+v", bounds)
	}
	lane := &lane{epoch: epoch}
	q := &qualification{caster: "caster-a", label: "c1"}
	q.alive.Store(true)
	permit := &admission{lane: lane, qual: q}
	src := &source{profile: config.Caster{ID: "caster-a"}, ring: ring}
	src.admission.Store(permit)
	track := &tracking{lane: lane, permit: permit, version: 1,
		offset: float64(bounds.Start) * float64(analysisRate) / float64(ingest.Clock)}
	slot := &slot{source: src, track: track}
	settings := config.Default().Settings
	settings.OutputFPS = outputFPS
	settings.OutputHeight = height
	settings.TruePeakDB = -3
	s := &Session{ctx: t.Context(), opts: Options{FFmpeg: ffmpeg, Settings: settings}, replay: newReplayHistory()}
	t.Cleanup(func() { s.replay = nil })
	return &replayTestFixture{session: s, slot: slot, track: track, source: src, ring: ring, epoch: epoch}
}

// fill adds continuous visual coverage and programme PCM for [start, end).
func (f *replayTestFixture) fill(t *testing.T, start, end int64) {
	t.Helper()
	const block = 4800
	at := start
	for at < end {
		f.session.replay.addVisual(at, visual{main: f.slot, mediaOffset: 0})
		at += block
	}
	f.session.replay.addVisual(end, visual{main: f.slot, mediaOffset: 0})
	// Continuous sine programme audio in blocks of 100 ms.
	pcm := make([]float32, 0, (end-start)*2)
	for i := start; i < end; i++ {
		v := float32(.4 * math.Sin(2*math.Pi*440*float64(i)/48000))
		pcm = append(pcm, v, v)
	}
	for at := start; at < end; at += block {
		n := min(int64(block), end-at)
		f.session.replay.pcm.Add(ingest.PCM{Start: at, Samples: append([]float32(nil), pcm[(at-start)*2:(at-start+n)*2]...)})
	}
	f.session.replay.mu.Lock()
	f.session.replay.cuts = []replayCut{{sample: start + 24000, id: 11, reason: "mpc-climax"}}
	f.session.replay.mu.Unlock()
}

func (f *replayTestFixture) markHeard(at int64) {
	f.session.heard.Store(at)
	f.session.renderedTo.Store(at)
	f.session.emittedTo.Store(at)
}

func TestReplayHistoryTruncateVisualAndCoverage(t *testing.T) {
	h := newReplayHistory()
	// Three different layer stacks covering [0,3000).
	for _, at := range []int64{0, 1000, 2000, 3000} {
		h.addVisual(at, visual{mediaOffset: at})
	}
	h.pcm.Add(ingest.PCM{Start: 0, Samples: make([]float32, 3000*2)})
	if !h.coversReplay(0, 3000) {
		t.Fatal("contiguous history must cover the range")
	}
	if h.coversReplay(0, 3001) {
		t.Fatal("coverage must not exceed replay.at")
	}
	h.addCut(500, 5, "mpc-climax")
	h.addCut(1900, 6, "mpc-relay")
	h.addCut(2500, 7, "mpc-fairness")
	h.truncateVisual(2000)
	if len(h.scenes) != 2 || h.scenes[0].start != 0 || h.scenes[1].start != 1000 || h.scenes[1].end != 2000 {
		t.Fatalf("scenes after truncate = %+v", h.scenes)
	}
	if h.at != 2000 {
		t.Fatalf("replay.at = %d, want 2000", h.at)
	}
	if !h.coversReplay(0, 2000) || h.coversReplay(0, 2001) || h.coversReplay(1500, 2001) {
		t.Fatal("truncated coverage bounds wrong")
	}
	if len(h.cuts) != 2 || h.cuts[1].sample != 1900 {
		t.Fatalf("cuts after truncate = %+v", h.cuts)
	}
	// Repeated reset at the same heard point is idempotent.
	before := append([]replayScene(nil), h.scenes...)
	h.truncateVisual(2000)
	if h.at != 2000 || len(h.scenes) != len(before) || h.scenes[0] != before[0] || h.scenes[1] != before[1] || len(h.cuts) != 2 {
		t.Fatalf("repeat truncate changed state: %+v", h.scenes)
	}
	// A new generation whose first frame arrives later leaves a hole.
	h.addVisual(2500, visual{mediaOffset: 2500})
	if h.coversReplay(0, 2500) || h.coversReplay(2000, 2500) || h.coversReplay(1900, 2100) {
		t.Fatal("hole before the new generation must not be covered")
	}
	if !h.coversReplay(0, 2000) {
		t.Fatal("already-heard history must stay available")
	}
	h.addVisual(3000, visual{mediaOffset: 3000})
	if !h.coversReplay(2500, 3000) {
		t.Fatal("new generation coverage missing")
	}
	if h.coversReplay(0, 3000) {
		t.Fatal("coverage must not span the reset hole")
	}
	// Same layer stack after a hole must not extend into the gap either.
	h2 := newReplayHistory()
	h2.pcm.Add(ingest.PCM{Start: 0, Samples: make([]float32, 3000*2)})
	h2.addVisual(0, visual{mediaOffset: 7})
	h2.addVisual(1000, visual{mediaOffset: 7})
	h2.truncateVisual(1500)
	h2.addVisual(2000, visual{mediaOffset: 7})
	if h2.coversReplay(0, 2000) || h2.coversReplay(1400, 2100) {
		t.Fatalf("hole was silently bridged: %+v", h2.scenes)
	}
	if !h2.coversReplay(2000, 2000+1) {
		// H.at is 2000; end 2001 is beyond the covered upper bound.
		if h2.coversReplay(2000, 2001) {
			t.Fatal("coverage beyond replay.at")
		}
	}
	h2.addVisual(3000, visual{mediaOffset: 7})
	if !h2.coversReplay(2000, 3000) {
		t.Fatalf("new coverage after hole missing: %+v", h2.scenes)
	}
	// PCM holes are visible to coversReplay.
	h3 := newReplayHistory()
	h3.addVisual(0, visual{mediaOffset: 1})
	h3.addVisual(3000, visual{mediaOffset: 1})
	h3.pcm.Add(ingest.PCM{Start: 0, Samples: make([]float32, 1000*2)})
	h3.pcm.Add(ingest.PCM{Start: 2000, Samples: make([]float32, 1000*2)})
	if !h3.coversReplay(0, 1000) || !h3.coversReplay(2000, 3000) {
		t.Fatal("retained PCM ranges must be covered")
	}
	if h3.coversReplay(0, 3000) || h3.coversReplay(900, 2100) {
		t.Fatal("PCM hole must break coverage")
	}
}

func TestExportReplayRangeProducesFrameExactBundle(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 30, 30, 90, 3)
	f.fill(t, 0, 3*48000)
	f.markHeard(3 * 48000)
	out := filepath.Join(t.TempDir(), "range")
	// Non-frame-aligned range: 1.01 s at 30 fps gives 30 frames and a 1.0 s
	// span ending at endHeard.
	start, end := int64(48000), int64(48000+48500)
	if err := f.session.ExportReplayRange(t.Context(), start, end, out); err != nil {
		t.Fatal(err)
	}
	mp4 := filepath.Join(out, "programme.mp4")
	frames := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=nb_frames", "-of", "csv=p=0", mp4)
	span := int64(30) * 48000 / 30
	if frames != "30" {
		t.Fatalf("video frames = %q, want 30", frames)
	}
	samples := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=duration_ts", "-of", "csv=p=0", mp4)
	if samples != "48000" {
		t.Fatalf("audio duration_ts = %q, want 48000", samples)
	}
	if data, err := os.ReadFile(filepath.Join(out, "timeline.json")); err != nil {
		t.Fatal(err)
	} else {
		var timeline map[string]any
		if err := json.Unmarshal(data, &timeline); err != nil {
			t.Fatal(err)
		}
		if timeline["frames"].(float64) != 30 || timeline["fps"].(float64) != 30 {
			t.Fatalf("timeline = %v", timeline)
		}
		if _, ok := timeline["markers"]; ok {
			t.Fatal("range export must not write markers")
		}
	}
	if info, err := os.Stat(filepath.Join(out, "programme.wav")); err != nil || info.Size() != 44+span*2*2 {
		t.Fatalf("WAV size = %v, %v", info, err)
	}
	report, err := media.MeasureLoudness(t.Context(), ffmpeg, mp4, 0, 0)
	if err != nil || report.InputTP > -3 {
		t.Fatalf("AAC true peak %.2f dBTP exceeds -3 dBTP: %v", report.InputTP, err)
	}
	xmlData, err := os.ReadFile(filepath.Join(out, "premiere.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(xmlData), "<marker>") {
		t.Fatal("range export must keep marker-free XML")
	}
	var doc struct {
		Version  int            `xml:"version,attr"`
		Sequence premiereXmlSeq `xml:"sequence"`
	}
	if err := xml.Unmarshal(xmlData, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != 5 || doc.Sequence.Duration != 30 {
		t.Fatalf("xml document = %+v", doc)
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
}

type premiereXmlSeq struct {
	Duration int64 `xml:"duration"`
}

func replayProbe(t *testing.T, probe string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), probe, args...)
	platform.HideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v: %s", probe, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestExportReplayRangeValidation(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 10, 90, 3)
	f.fill(t, 0, 2*48000)
	f.markHeard(2 * 48000)
	dir := filepath.Join(t.TempDir(), "invalid")
	cases := []struct {
		name       string
		start, end int64
	}{
		{"negative-start", -1, 48000},
		{"empty-range", 48000, 48000},
		{"reversed-range", 96000, 48000},
		{"too-short", 0, 47999},
		{"too-long", 0, 61 * 48000},
		{"not-pictured", 96000, 144000},
		{"beyond-picture", 48000, 100000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := f.session.ExportReplayRange(t.Context(), tc.start, tc.end, dir)
			if err == nil {
				t.Fatal("expected error")
			}
			for _, path := range []string{dir, dir + ".zip"} {
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Fatalf("failed export created %s", path)
				}
			}
		})
	}
	// The range ending exactly at the heard limit with the current picture is
	// accepted and is not moved to the latest edge.
	if err := f.session.ExportReplayRange(t.Context(), 48000, 96000, dir); err != nil {
		t.Fatalf("valid range export failed: %v", err)
	}
	// A second export to the same directory must fail without touching files.
	if err := f.session.ExportReplayRange(t.Context(), 0, 48000, dir); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing target error = %v", err)
	}
	// Busy guard uses the single replay lock.
	if !f.session.replayMu.TryLock() {
		t.Fatal("lock should be free")
	}
	if err := f.session.ExportReplayRange(t.Context(), 0, 48000, dir+"-busy"); err == nil || !errors.Is(err, errReplayBusy) {
		t.Fatalf("busy error = %v", err)
	}
	f.session.replayMu.Unlock()
}

func TestPCMTruncateClosesVisualCoverage(t *testing.T) {
	h := newReplayHistory()
	h.addVisual(0, visual{mediaOffset: 1})
	h.addVisual(3000, visual{mediaOffset: 1})
	h.pcm.Add(ingest.PCM{Start: 0, Samples: make([]float32, 3000*2)})
	if !h.coversReplay(0, 3000) {
		t.Fatal("precondition: coverage missing")
	}
	h.pcm.Truncate(2000)
	if h.at != 2000 || h.scenes[len(h.scenes)-1].end != 2000 {
		t.Fatalf("pcm truncate did not close picture coverage: at=%d scenes=%+v", h.at, h.scenes)
	}
	if !h.coversReplay(0, 2000) || h.coversReplay(0, 2001) {
		t.Fatal("coverage after pcm truncate wrong")
	}
}

func TestPlanHighlightExportClimaxWindowAndMarkers(t *testing.T) {
	const rate = 48000
	ev := HighlightEvent{ID: 7, Revision: 3, Kind: HighlightClimax, Score: 0.82,
		PeakSample: 20 * rate, CoreStartSample: 19 * rate, CoreEndSample: 21 * rate,
		StartSample: 8 * rate, EndSample: 28 * rate, EvidenceTags: []string{"off", "peers"}}
	cuts := []replayCut{
		{sample: 8 * rate, id: 1, reason: "mpc-relay"},     // exactly at start bound
		{sample: 16 * rate, id: 2, reason: "mpc-climax"},   // inside
		{sample: 28 * rate, id: 3, reason: "mpc-fairness"}, // tail at right bound: excluded
		{sample: 4 * rate, id: 4, reason: "mpc-relay"},     // before clip: excluded
	}
	plan, reason := planHighlightExport(ev, 30, 0, 60*rate, cuts)
	if reason != "" {
		t.Fatal(reason)
	}
	if plan.start != 8*rate || plan.end != 28*rate || plan.frames != 600 || plan.span != 20*rate {
		t.Fatalf("window = %+v", plan)
	}
	if plan.meta == nil || plan.meta.Mode != "highlight" || plan.meta.HighlightID != 7 || plan.meta.Kind != HighlightClimax ||
		plan.meta.Score != 0.82 || plan.meta.StartSample != plan.start || plan.meta.EndSample != plan.end {
		t.Fatalf("meta = %+v", plan.meta)
	}
	var anchor, cutsFound int
	for _, m := range plan.markers {
		switch m.Kind {
		case "anchor":
			anchor++
			if m.ID != 7 || m.InFrame != 330 || m.OutFrame != 390 || strings.Join(m.EvidenceTags, ",") != "off,peers" {
				t.Fatalf("anchor marker = %+v", m)
			}
		case "cut":
			cutsFound++
			if m.OutFrame != m.InFrame+1 {
				t.Fatalf("cut marker must occupy one frame: %+v", m)
			}
			if m.InFrame == 0 && m.ID != 1 {
				t.Fatalf("unexpected start-bound cut: %+v", m)
			}
		}
	}
	if anchor != 1 || cutsFound != 2 {
		t.Fatalf("markers = %+v", plan.markers)
	}
	// Cut at the exact right bound must not be selected.
	for _, m := range plan.markers {
		if m.Kind == "cut" && m.ID == 3 {
			t.Fatal("cut at the right bound was included")
		}
	}

	// Peak margins may not cut off the anchor sentence: the core wins.
	wide := ev
	wide.CoreStartSample, wide.CoreEndSample = 5*rate, 30*rate
	wide.StartSample, wide.EndSample = 5*rate, 30*rate
	plan, reason = planHighlightExport(wide, 30, 0, 60*rate, nil)
	if reason != "" {
		t.Fatal(reason)
	}
	if plan.start != 5*rate || plan.end != 30*rate || plan.frames != 750 {
		t.Fatalf("anchor-override window = %+v", plan)
	}
	if len(plan.markers) != 1 || plan.markers[0].InFrame != 0 || plan.markers[0].OutFrame != 750 {
		t.Fatalf("anchor markers = %+v", plan.markers)
	}

	// Target cap of 45 seconds shrinks only context, never the core.
	long := HighlightEvent{ID: 9, Revision: 1, Kind: HighlightClimax, Score: 0.7,
		PeakSample: 44 * rate, CoreStartSample: 0, CoreEndSample: 44 * rate, StartSample: 0, EndSample: 52 * rate}
	plan, reason = planHighlightExport(long, 30, 0, 60*rate, nil)
	if reason != "" {
		t.Fatal(reason)
	}
	if plan.frames != 45*30 || plan.span != 45*rate || plan.start != 0 || plan.end != 45*rate {
		t.Fatalf("capped window = %+v", plan)
	}
	if plan.markers[0].InFrame != 0 || plan.markers[0].OutFrame != 44*30 {
		t.Fatalf("capped anchor marker = %+v", plan.markers[0])
	}

	// Core longer than 45 seconds is never auto-selected.
	tooLong := HighlightEvent{ID: 10, Revision: 1, Kind: HighlightClimax, Score: 0.7,
		PeakSample: 20 * rate, CoreStartSample: 0, CoreEndSample: 45*rate + 1, StartSample: 0, EndSample: 45*rate + 1}
	if _, reason := planHighlightExport(tooLong, 30, 0, 60*rate, nil); reason == "" {
		t.Fatal("oversized core must be rejected")
	}
	// Core beyond the heard/pictured upper bound cannot be truncated.
	late := HighlightEvent{ID: 11, Revision: 1, Kind: HighlightClimax, Score: 0.7,
		PeakSample: 20 * rate, CoreStartSample: 19 * rate, CoreEndSample: 21 * rate, StartSample: 19 * rate, EndSample: 21 * rate}
	if _, reason := planHighlightExport(late, 30, 0, 21*rate-1, nil); reason == "" {
		t.Fatal("unheard core end must be rejected")
	}
	// Core must still fit a complete frame interval of at least one second.
	tiny := HighlightEvent{ID: 12, Revision: 1, Kind: HighlightClimax, Score: 0.7,
		PeakSample: 100, CoreStartSample: 100, CoreEndSample: 200, StartSample: 100, EndSample: 200}
	if _, reason := planHighlightExport(tiny, 30, 0, 1000, nil); reason == "" {
		t.Fatal("sub-frame core with no context must be rejected")
	}
}

func TestPlanHighlightExportBoomerangWindowAndRoles(t *testing.T) {
	const rate = 48000
	ev := HighlightEvent{ID: 4, Revision: 2, Kind: HighlightBoomerang, Score: 0.91,
		PeakSample: 21 * rate, CoreStartSample: 10 * rate, CoreEndSample: 22 * rate,
		StartSample: 8 * rate, EndSample: 25 * rate, EvidenceTags: []string{"cue", "off"},
		Setup:  &HighlightPhrase{Caster: "c1", StartSample: 10 * rate, EndSample: 12 * rate},
		Payoff: &HighlightPhrase{Caster: "c2", StartSample: 20 * rate, EndSample: 22 * rate}}
	cuts := []replayCut{{sample: 16 * rate, id: 5, reason: "mpc-boomerang"}}
	plan, reason := planHighlightExport(ev, 30, 0, 60*rate, cuts)
	if reason != "" {
		t.Fatal(reason)
	}
	// Assertion minus 2 s to reply plus 3 s: [8 s, 25 s).
	if plan.start != 8*rate || plan.end != 25*rate || plan.frames != 17*30 || plan.span != 17*rate {
		t.Fatalf("boomerang window = %+v", plan)
	}
	roles := map[string]media.ReplayMarker{}
	for _, m := range plan.markers {
		roles[m.Kind] = m
	}
	setup, okSetup := roles["setup"]
	payoff, okPayoff := roles["payoff"]
	if !okSetup || !okPayoff {
		t.Fatalf("missing boomerang roles: %+v", plan.markers)
	}
	if setup.InFrame != 60 || setup.OutFrame != 120 || payoff.InFrame != 360 || payoff.OutFrame != 420 {
		t.Fatalf("role markers = %+v %+v", setup, payoff)
	}
	if setup.ID != 4 || payoff.ID != 4 || strings.Join(setup.EvidenceTags, ",") != "cue,off" {
		t.Fatalf("role metadata = %+v %+v", setup, payoff)
	}
	if cut, ok := roles["cut"]; !ok || cut.InFrame != 240 || cut.OutFrame != 241 || cut.DirectorReason != "mpc-boomerang" {
		t.Fatalf("cut marker = %+v", cut)
	}
	if _, ok := roles["anchor"]; ok {
		t.Fatal("boomerang must not emit a climax anchor")
	}

	missing := ev
	missing.Payoff = nil
	if _, reason := planHighlightExport(missing, 30, 0, 60*rate, nil); reason == "" {
		t.Fatal("missing payoff must be rejected")
	}
	badOrder := ev
	badOrder.Setup = &HighlightPhrase{Caster: "c1", StartSample: 22 * rate, EndSample: 24 * rate}
	if _, reason := planHighlightExport(badOrder, 30, 0, 60*rate, nil); reason == "" {
		t.Fatal("unordered phrases must be rejected")
	}
	// Peak is not used for boomerang margins; even a peak at the core start
	// still yields the setup-2s/payoff+3s window.
	earlyPeak := ev
	earlyPeak.PeakSample = 10 * rate
	plan, reason = planHighlightExport(earlyPeak, 30, 0, 60*rate, nil)
	if reason != "" || plan.start != 8*rate || plan.end != 25*rate {
		t.Fatalf("early peak window = %+v (%s)", plan, reason)
	}
	// Phrases that do not fit a sub-second retained window are rejected.
	if _, reason := planHighlightExport(ev, 30, 8*rate, 12*rate, nil); reason == "" {
		t.Fatal("truncated phrase range must be rejected")
	}
}

func TestPlanHighlightExportFrameRatesAndBounds(t *testing.T) {
	const rate = 48000
	ev := HighlightEvent{ID: 1, Revision: 1, Kind: HighlightClimax, Score: 0.75,
		PeakSample: 10 * rate, CoreStartSample: 9 * rate, CoreEndSample: 11 * rate,
		StartSample: 0, EndSample: 18 * rate}
	for _, fps := range []int{24, 30, 59, 60} {
		plan, reason := planHighlightExport(ev, fps, 0, 30*rate, nil)
		if reason != "" {
			t.Fatalf("fps %d: %s", fps, reason)
		}
		if plan.span != plan.frames*rate/int64(fps) {
			t.Fatalf("fps %d: span %d does not match frames %d", fps, plan.span, plan.frames)
		}
		if plan.end-plan.start != plan.span || plan.start > ev.CoreStartSample || plan.end < ev.CoreEndSample {
			t.Fatalf("fps %d: window %+v does not cover core %d..%d", fps, plan, ev.CoreStartSample, ev.CoreEndSample)
		}
		if plan.frames < int64(fps) {
			t.Fatalf("fps %d: export shorter than one second", fps)
		}
		anchor := plan.markers[0]
		if anchor.InFrame < 0 || anchor.OutFrame > plan.frames || anchor.InFrame >= anchor.OutFrame {
			t.Fatalf("fps %d: marker out of range: %+v", fps, anchor)
		}
	}
	// The lower bound trims only the pre-roll context, never the core.
	plan, reason := planHighlightExport(ev, 30, 9*rate-1000, 30*rate, nil)
	if reason != "" {
		t.Fatal(reason)
	}
	if plan.start < 9*rate-1000 || plan.start > ev.CoreStartSample || plan.end < ev.CoreEndSample {
		t.Fatalf("bounded window = %+v", plan)
	}
}
