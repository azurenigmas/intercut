package live

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
	"github.com/azurenigmas/intercut/internal/platform"
)

// buildDecodableRings generates one real MPEG-TS fixture with PTS starting at
// zero and indexes an independent copy into each source ring. The resulting
// rings can be snapshotted and decoded by the actual FFmpeg export path.
func buildDecodableRings(t *testing.T, ffmpeg string, seconds int, ids ...string) map[string]*ingest.Ring {
	t.Helper()
	work := t.TempDir()
	tsPath := filepath.Join(work, "real.ts")
	args := []string{"-v", "error", "-f", "lavfi", "-i",
		fmt.Sprintf("color=c=red:s=160x90:r=10:d=%d", seconds),
		"-c:v", "libx264", "-g", "10", "-bf", "0", "-pix_fmt", "yuv420p",
		"-muxdelay", "0", "-muxpreload", "0", "-output_ts_offset", "0",
		"-f", "mpegts", tsPath}
	cmd := exec.CommandContext(t.Context(), ffmpeg, args...)
	platform.HideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("real TS fixture: %v: %s", err, out)
	}
	data, err := os.ReadFile(tsPath)
	if err != nil {
		t.Fatal(err)
	}
	rings := make(map[string]*ingest.Ring, len(ids))
	for _, id := range ids {
		ring := ingest.NewRing(time.Duration(seconds+10)*time.Second, ingest.DefaultBytes)
		epochs := make(chan uint64, 1)
		capture := ingest.Capture{Ring: ring}
		if err := capture.IndexTS(t.Context(), bytes.NewReader(data), true, func(_ context.Context, epoch uint64) {
			epochs <- epoch
		}); err != nil {
			t.Fatalf("index real TS for %s: %v", id, err)
		}
		<-epochs
		bounds, ok := ring.Bounds()
		if !ok || bounds.Start != 0 || bounds.End < int64(seconds-1)*ingest.Clock {
			t.Fatalf("ring bounds for %s = %+v", id, bounds)
		}
		rings[id] = ring
	}
	return rings
}

// newCertifiedRealProgramme builds a deterministic delayed programme with
// real decodable TS rings, controlled speech views and official energy so the
// production certification path (settle -> certify -> evidence -> index)
// produces the highlight without any injected payload.
func newCertifiedRealProgramme(t *testing.T, ffmpeg string) *programme {
	t.Helper()
	ids := []string{"ref", "a", "b", "c"}
	rings := buildDecodableRings(t, ffmpeg, 40, ids...)
	s := &Session{ctx: t.Context(), sources: map[string]*source{}, focus: "ref",
		replay: newReplayHistory(), pcm: make(chan []float32, 3)}
	settings := config.Default().Settings
	settings.OutputFPS = 30
	settings.OutputHeight = 90
	settings.TruePeakDB = -3
	s.opts.FFmpeg = ffmpeg
	s.opts.Settings = settings
	s.SetDelay(30)
	for _, id := range ids {
		c := config.Caster{ID: id, Enabled: true, IsOfficial: id == "ref"}
		ring := rings[id]
		bounds, _ := ring.Bounds()
		src := &source{profile: c, ring: ring}
		s.sources[id] = src
		s.roster = append(s.roster, c)
		l := &lane{epoch: bounds.Epoch}
		src.input.Store(l)
		confirmMatch(s, src, 0)
		l.safety.Store(&nativeSpeechView{covered: 38 * analysisRate})
		src.track.Store(&tracking{lane: l, permit: src.admission.Load(), version: 1,
			status: align.TrackStatus{State: align.StateLocked}, reference: c.IsOfficial})
		src.speech.Store(&speechView{version: 1})
	}
	s.start = time.Now()
	s.runID = 91
	s.nextQualID.Store(50)
	return &programme{session: s, delay: 30, active: decodedSlot(s.sources["ref"], 0),
		master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(30))}
}

// TestExportLatestHighlightCertifiedRealPath exercises the complete positive
// path: real decodable TS, programme PCM, controlled speechView, production
// heard certification and classification, then ExportLatestHighlight and its
// published directory/ZIP/XML.
func TestExportLatestHighlightCertifiedRealPath(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	p := newCertifiedRealProgramme(t, ffmpeg)
	s := p.session
	a := s.sources["a"]
	// Official energy peak around the utterance window plus one loud cue.
	officialEnergyBands(s.sources["ref"], 0, 70000, [][2]int64{{28000, 34000}})
	setSpeech(a, segOf("a", 30000, 33000, "这一波直接团灭对面五个人", 1.2))
	// The programme plays this caster's aligned audio [17s, 36s) into output
	// [17s, 36s). recordBlock creates the real audio spans with qualification.
	playBlocks(p, a, 17000, 17000, 19000)

	// Visual history and programme PCM for the real export window. The TS
	// ring is the same real source used for presentation.
	vis := &slot{source: a, track: a.track.Load()}
	h := s.replay
	for at := int64(0); at < 40*48000; at += 4800 {
		h.addVisual(at, visual{main: vis, mediaOffset: 0})
	}
	h.addVisual(40*48000, visual{main: vis, mediaOffset: 0})
	addProgrammePCM(h, 0, 40*48000)

	setHeard(s, 36000*48)
	p.settle(true)
	events := s.Highlights()
	if len(events) != 1 {
		t.Fatalf("production certification produced %d events, want 1: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Kind != HighlightClimax || ev.Score < 0.6 || !ev.Exportable || ev.UnavailableReason != "" {
		t.Fatalf("unexpected certified event: %+v", ev)
	}
	if ev.Setup != nil || ev.Payoff != nil {
		t.Fatalf("climax event must not carry reversal phrases: %+v", ev)
	}
	if ev.CoreStartSample < 30000*48 || ev.CoreStartSample > 30000*48+48 ||
		ev.CoreEndSample < 33000*48 || ev.CoreEndSample > 33000*48+96 {
		t.Fatalf("core range = %d..%d, want around %d..%d", ev.CoreStartSample, ev.CoreEndSample, 30000*48, 33000*48)
	}
	if ev.PeakSample < ev.CoreStartSample || ev.PeakSample > ev.CoreEndSample {
		t.Fatalf("peak %d outside core %d..%d", ev.PeakSample, ev.CoreStartSample, ev.CoreEndSample)
	}

	out := filepath.Join(t.TempDir(), "certified")
	result, err := s.ExportLatestHighlight(t.Context(), out)
	if err != nil {
		t.Fatalf("real export failed: %v", err)
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	// Preferred window is [peak-12s, peak+8s), bounded by the heard limit
	// H=36s and the audio continuity segment [17s,36s). The frame count is
	// floor(available*fps/48000), the span is floor(frames*48000/fps).
	upper := int64(36000 * 48)
	if result.StartSample != ev.StartSample || result.StartSample < 17000*48 || result.StartSample > ev.CoreStartSample {
		t.Fatalf("result window start = %+v, event = %+v", result, ev)
	}
	wantFrames := (upper - result.StartSample) * 30 / 48000
	wantSpan := wantFrames * 48000 / 30
	if result.Frames != wantFrames || result.EndSample != result.StartSample+wantSpan ||
		result.EndSample > upper || result.EndSample < ev.CoreEndSample {
		t.Fatalf("result window = %+v, want frames %d span %d", result, wantFrames, wantSpan)
	}
	if result.ID != ev.ID || result.Kind != HighlightClimax || result.Score != ev.Score || result.Directory != absOut {
		t.Fatalf("result identity = %+v, event = %+v", result, ev)
	}
	mp4 := filepath.Join(out, "programme.mp4")
	if frames := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=nb_frames", "-of", "csv=p=0", mp4); frames != fmt.Sprintf("%d", result.Frames) {
		t.Fatalf("video frames = %s, want %d", frames, result.Frames)
	}
	if samples := replayProbe(t, "ffprobe", "-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=duration_ts", "-of", "csv=p=0", mp4); samples != fmt.Sprintf("%d", wantSpan) {
		t.Fatalf("audio duration_ts = %s, want %d", samples, wantSpan)
	}
	if info, err := os.Stat(filepath.Join(out, "programme.wav")); err != nil || info.Size() != 44+wantSpan*2*2 {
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
	if timeline.FPS != 30 || timeline.Frames != result.Frames || timeline.Audio != "programme.wav" || len(timeline.Shots) != 1 {
		t.Fatalf("timeline = %+v", timeline)
	}
	if timeline.ExportMeta == nil || timeline.ExportMeta.Mode != "highlight" || timeline.ExportMeta.HighlightID != ev.ID ||
		timeline.ExportMeta.Kind != HighlightClimax || timeline.ExportMeta.StartSample != result.StartSample ||
		timeline.ExportMeta.EndSample != result.EndSample || timeline.ExportMeta.Text != "" {
		t.Fatalf("export_meta = %+v", timeline.ExportMeta)
	}
	if strings.Contains(string(raw), "\"text\"") {
		t.Fatal("default certified export must not contain summary text")
	}
	var anchor *media.ReplayMarker
	for i := range timeline.Markers {
		if timeline.Markers[i].Kind == "anchor" {
			anchor = &timeline.Markers[i]
		}
	}
	wantIn := (ev.CoreStartSample - result.StartSample) * 30 / 48000
	wantOut := ((ev.CoreEndSample-result.StartSample)*30 + 48000 - 1) / 48000
	if anchor == nil || anchor.ID != ev.ID || anchor.InFrame != wantIn || anchor.OutFrame != wantOut {
		t.Fatalf("anchor marker = %+v, want %d..%d", anchor, wantIn, wantOut)
	}
	xmlData, err := os.ReadFile(filepath.Join(out, "premiere.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(xmlData), "<!DOCTYPE xmeml>") {
		t.Fatal("missing xmeml doctype")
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
	if doc.Version != 5 || doc.Sequence.Duration != result.Frames || len(doc.Sequence.Markers) != len(timeline.Markers) {
		t.Fatalf("xml sequence = %+v", doc.Sequence)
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
	if strings.Contains(string(xmlData), "团灭") || strings.Contains(strings.ToLower(string(xmlData)), "<text>") {
		t.Fatal("certified XML leaked transcript text")
	}
	// ZIP mirrors the editable directory byte for byte.
	zipped, err := zip.OpenReader(out + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	defer zipped.Close()
	if len(zipped.File) != 5 {
		t.Fatalf("unexpected ZIP entry count: %d", len(zipped.File))
	}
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
	if after := s.Highlights(); len(after) != 1 || !after[0].Exported || after[0].ID != ev.ID {
		t.Fatalf("exported state = %+v", after)
	}
}
