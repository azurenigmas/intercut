package media

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/director"
)

func replayFixtureTS(t *testing.T, ffmpeg, work, color string) []byte {
	t.Helper()
	path := filepath.Join(work, color+".ts")
	args := []string{"-v", "error", "-f", "lavfi", "-i", "color=c=" + color + ":s=160x90:r=10:d=2",
		"-c:v", "libx264", "-g", "10", "-pix_fmt", "yuv420p", "-f", "mpegts", path}
	if _, err := replayCommand(t.Context(), ffmpeg, args...); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func replayTestPCM(frames, fps int) []float32 {
	span := int64(frames) * LiveRate / int64(fps)
	pcm := make([]float32, span*2)
	for i := int64(0); i < span; i++ {
		v := float32(.5 * math.Sin(2*math.Pi*440*float64(i)/LiveRate))
		pcm[i*2], pcm[i*2+1] = v, v
	}
	return pcm
}

func replayTestBundle(t *testing.T, main, overlay []byte, meta *ReplayExportMeta, markers []ReplayMarker) ReplayBundle {
	t.Helper()
	input := func(data []byte) ReplayInput {
		return ReplayInput{TS: bytes.NewReader(data), SkipTicks: 0, SpanTicks: 90000}
	}
	cam := input(overlay)
	return ReplayBundle{Height: 90, FPS: 10, TruePeakDB: -3, PCM: replayTestPCM(20, 10),
		Meta: meta, Markers: markers,
		Shots: []ReplayShot{
			{Source: "caster-a", Frames: 10, Main: input(main)},
			{Source: "caster-b", Start: 10, Frames: 10, Main: input(main), Camera: &cam,
				Crop: config.CameraCrop{X: .25, Y: .25, Width: .5, Height: .5}},
		}}
}

func TestReplayExportMetaMarkersTimelineAndXML(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	work := t.TempDir()
	fixture := replayFixtureTS(t, ffmpeg, work, "red")
	meta := &ReplayExportMeta{Mode: "highlight", HighlightID: 7, Kind: "boomerang", Score: 0.83,
		EvidenceTags: []string{"off", "peers"}, StartSample: 1000, EndSample: 1000 + 96000,
		Text: "下路团灭对方后推高地"}
	markers := []ReplayMarker{
		{ID: 7, Kind: MarkerPayoff, InFrame: 8, OutFrame: 15, EvidenceTags: []string{"off", "peers"}},
		{ID: 7, Kind: MarkerSetup, InFrame: 2, OutFrame: 5, EvidenceTags: []string{"off", "peers"}},
		{ID: 3, Kind: MarkerCut, InFrame: 4, OutFrame: 5, DirectorReason: ReasonClimaxName()},
		{ID: 3, Kind: MarkerCut, InFrame: 4, OutFrame: 5, DirectorReason: ReasonClimaxName()},
	}
	out := filepath.Join(work, "out", "highlight")
	bundle := replayTestBundle(t, fixture, fixture, meta, markers)
	if err := WriteReplay(t.Context(), ffmpeg, out, bundle); err != nil {
		t.Fatal(err)
	}
	// timeline.json keeps the original fields and adds bounded metadata.
	raw, err := os.ReadFile(filepath.Join(out, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var timeline struct {
		FPS        int               `json:"fps"`
		Frames     int64             `json:"frames"`
		Audio      string            `json:"audio"`
		Shots      []json.RawMessage `json:"shots"`
		ExportMeta *ReplayExportMeta `json:"export_meta"`
		Markers    []ReplayMarker    `json:"markers"`
	}
	if err := json.Unmarshal(raw, &timeline); err != nil {
		t.Fatal(err)
	}
	if timeline.FPS != 10 || timeline.Frames != 20 || timeline.Audio != "programme.wav" || len(timeline.Shots) != 2 {
		t.Fatalf("timeline fields changed: %+v", timeline)
	}
	if timeline.ExportMeta == nil || timeline.ExportMeta.Mode != "highlight" || timeline.ExportMeta.HighlightID != 7 ||
		timeline.ExportMeta.Kind != "boomerang" || timeline.ExportMeta.Score != 0.83 ||
		timeline.ExportMeta.StartSample != 1000 || timeline.ExportMeta.EndSample != 1000+96000 ||
		strings.Join(timeline.ExportMeta.EvidenceTags, ",") != "off,peers" ||
		timeline.ExportMeta.Text != "下路团灭对方后推高地" {
		t.Fatalf("export_meta mismatch: %+v", timeline.ExportMeta)
	}
	if strings.Contains(string(raw), "http://") || strings.Contains(string(raw), "@") {
		t.Fatal("summary must stay free of links and handles")
	}
	if len(timeline.Markers) != 3 {
		t.Fatalf("markers = %+v", timeline.Markers)
	}
	// Sorted by in_frame, kind, id; duplicate cut marker collapsed.
	wantKinds := []string{MarkerSetup, MarkerCut, MarkerPayoff}
	for i, kind := range wantKinds {
		if timeline.Markers[i].Kind != kind {
			t.Fatalf("marker %d = %+v, want kind %s", i, timeline.Markers[i], kind)
		}
	}
	if timeline.Markers[1].DirectorReason != "mpc-climax" || timeline.Markers[1].InFrame != 4 || timeline.Markers[1].OutFrame != 5 {
		t.Fatalf("cut marker = %+v", timeline.Markers[1])
	}
	if _, err := os.Stat(filepath.Join(out, "export.meta")); !os.IsNotExist(err) {
		t.Fatal("unexpected extra metadata file")
	}
	// premiere.xml has the same markers and keeps its original structure.
	data, err := os.ReadFile(filepath.Join(out, "premiere.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "<!DOCTYPE xmeml>") {
		t.Fatal("missing xmeml doctype")
	}
	var doc struct {
		Version  int              `xml:"version,attr"`
		Sequence premiereSequence `xml:"sequence"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != 5 || doc.Sequence.Duration != 20 || len(doc.Sequence.Picture.Clips) != 2 ||
		len(doc.Sequence.Sound) != 2 || len(doc.Sequence.Markers) != 3 {
		t.Fatalf("unexpected XML structure: %+v", doc.Sequence)
	}
	for i, marker := range timeline.Markers {
		x := doc.Sequence.Markers[i]
		if x.In != marker.InFrame || x.Out != marker.OutFrame || x.Name != markerLabel(marker) || x.Comment != markerComment(marker) {
			t.Fatalf("XML marker %d = %+v does not match %+v", i, x, marker)
		}
		for _, part := range []string{x.Name, x.Comment} {
			if strings.ContainsAny(part, " \t\r\n") && !strings.Contains(part, "tags=") {
				t.Fatalf("marker text is not a stable code: %q", part)
			}
		}
	}
	if strings.Contains(string(data), "staging") || strings.Contains(string(data), ".intercut-replay-") {
		t.Fatal("staging path leaked into premiere.xml")
	}
	if strings.Contains(string(data), "下路团灭对方后推高地") || strings.Contains(strings.ToLower(string(data)), "<text>") {
		t.Fatal("premiere.xml must never contain transcript text")
	}
	if !strings.Contains(string(doc.Sequence.Picture.Clips[0].File.Path), "/media/0001.mp4") {
		t.Fatalf("unexpected clip path: %s", doc.Sequence.Picture.Clips[0].File.Path)
	}
	// ZIP matches the editable directory byte for byte.
	zipped, err := zip.OpenReader(out + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	defer zipped.Close()
	if len(zipped.File) != 6 {
		t.Fatalf("unexpected ZIP contents: %d", len(zipped.File))
	}
	for _, f := range zipped.File {
		content, err := fs.ReadFile(zipped, f.Name)
		if err != nil {
			t.Fatal(err)
		}
		disk, err := os.ReadFile(filepath.Join(out, f.Name))
		if err != nil || !bytes.Equal(content, disk) {
			t.Fatalf("ZIP differs from directory for %s: %v", f.Name, err)
		}
	}
}

// ReasonClimaxName is the stable director reason code used by marker fixtures.
func ReasonClimaxName() string { return "mpc-climax" }

func TestReplayNormalExportKeepsMarkerFreeXML(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	work := t.TempDir()
	fixture := replayFixtureTS(t, ffmpeg, work, "red")
	out := filepath.Join(work, "out", "plain")
	if err := WriteReplay(t.Context(), ffmpeg, out, replayTestBundle(t, fixture, fixture, nil, nil)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var timeline map[string]json.RawMessage
	if err := json.Unmarshal(raw, &timeline); err != nil {
		t.Fatal(err)
	}
	if _, ok := timeline["export_meta"]; ok {
		t.Fatal("plain export must not carry export_meta")
	}
	if _, ok := timeline["markers"]; ok {
		t.Fatal("plain export must not carry markers")
	}
	if _, ok := timeline["text"]; ok {
		t.Fatal("plain export must not carry a summary")
	}
	data, err := os.ReadFile(filepath.Join(out, "premiere.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "<marker>") {
		t.Fatal("plain export must not write markers")
	}
}

func TestReplayMarkerValidation(t *testing.T) {
	validMeta := &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
		EvidenceTags: []string{"off"}, StartSample: 0, EndSample: 48000}
	cases := []struct {
		name    string
		meta    *ReplayExportMeta
		markers []ReplayMarker
		wantErr bool
	}{
		{"climax-ok", validMeta, []ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3}}, false},
		{"climax-missing-anchor", validMeta, nil, true},
		{"boomerang-missing-payoff", &ReplayExportMeta{Mode: "highlight", HighlightID: 2, Kind: "boomerang", Score: 0.8,
			StartSample: 0, EndSample: 48000},
			[]ReplayMarker{{ID: 2, Kind: MarkerSetup, InFrame: 1, OutFrame: 3}}, true},
		{"boomerang-ok", &ReplayExportMeta{Mode: "highlight", HighlightID: 2, Kind: "boomerang", Score: 0.8,
			StartSample: 0, EndSample: 48000},
			[]ReplayMarker{{ID: 2, Kind: MarkerSetup, InFrame: 1, OutFrame: 3}, {ID: 2, Kind: MarkerPayoff, InFrame: 4, OutFrame: 6}}, false},
		{"bad-mode", &ReplayExportMeta{Mode: "recent", HighlightID: 1, Kind: "climax", Score: 0.7,
			StartSample: 0, EndSample: 48000}, nil, true},
		{"bad-kind", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "other", Score: 0.7,
			StartSample: 0, EndSample: 48000}, nil, true},
		{"bad-score", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 1.2,
			StartSample: 0, EndSample: 48000}, nil, true},
		{"bad-span", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
			StartSample: 0, EndSample: 47999}, nil, true},
		{"bad-tag", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
			EvidenceTags: []string{"full transcript"}, StartSample: 0, EndSample: 48000}, nil, true},
		{"text-valid-48", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
			StartSample: 0, EndSample: 48000, Text: strings.Repeat("好", 48)},
			[]ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3}}, false},
		{"text-too-long", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
			StartSample: 0, EndSample: 48000, Text: strings.Repeat("好", 49)},
			[]ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3}}, true},
		{"text-control", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
			StartSample: 0, EndSample: 48000, Text: "bad\nline"},
			[]ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3}}, true},
		{"text-link", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
			StartSample: 0, EndSample: 48000, Text: "see https://example.invalid"},
			[]ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3}}, true},
		{"text-handle", &ReplayExportMeta{Mode: "highlight", HighlightID: 1, Kind: "climax", Score: 0.7,
			StartSample: 0, EndSample: 48000, Text: "@caster 说得好"},
			[]ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3}}, true},
		{"marker-out-of-range", validMeta, []ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 0, OutFrame: 11},
			{ID: 1, Kind: MarkerCut, InFrame: 0, OutFrame: 1}}, true},
		{"marker-inverted", validMeta, []ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 3, OutFrame: 3}}, true},
		{"bad-reason", validMeta, []ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 0, OutFrame: 2},
			{ID: 1, Kind: MarkerCut, InFrame: 2, OutFrame: 3, DirectorReason: "because I said"}}, true},
		{"markers-without-meta", nil, []ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 0, OutFrame: 2}}, true},
		{"duplicate-role-allowed", validMeta, []ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3},
			{ID: 1, Kind: MarkerCut, InFrame: 1, OutFrame: 2}}, false},
		{"same-frame-different-role", validMeta, []ReplayMarker{{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3},
			{ID: 1, Kind: MarkerCut, InFrame: 1, OutFrame: 2}, {ID: 2, Kind: MarkerCut, InFrame: 1, OutFrame: 2}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := normalizeReplayMarkers(tc.meta, tc.markers, 10, 48000)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
	// Conflicting duplicate role must be rejected instead of silently merged.
	_, err := normalizeReplayMarkers(validMeta, []ReplayMarker{
		{ID: 1, Kind: MarkerAnchor, InFrame: 1, OutFrame: 3},
		{ID: 1, Kind: MarkerAnchor, InFrame: 2, OutFrame: 4},
		{ID: 1, Kind: MarkerCut, InFrame: 4, OutFrame: 5},
	}, 10, 48000)
	if err == nil {
		t.Fatal("conflicting duplicate markers must fail")
	}
}

func TestReplayWriteRejectsExistingTargetsWithoutDeleting(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	work := t.TempDir()
	fixture := replayFixtureTS(t, ffmpeg, work, "red")
	bundle := replayTestBundle(t, fixture, fixture, nil, nil)

	// Existing output directory.
	dir := filepath.Join(work, "existing-dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteReplay(t.Context(), ffmpeg, dir, bundle); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing directory: err = %v", err)
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "keep" {
		t.Fatalf("existing directory contents changed: %v %q", err, data)
	}
	if _, err := os.Stat(dir + ".zip"); !os.IsNotExist(err) {
		t.Fatalf("archive must not be created: %v", err)
	}

	// Existing ZIP archive but free directory path.
	zipDir := filepath.Join(work, "existing-zip")
	zipKeep := filepath.Join(zipDir+".zip", "keep")
	if err := os.MkdirAll(filepath.Dir(zipKeep), 0o755); err != nil {
		t.Fatal(err)
	}
	// Use a regular file archive target.
	if err := os.RemoveAll(zipDir + ".zip"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipDir+".zip", []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteReplay(t.Context(), ffmpeg, zipDir, bundle); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing archive: err = %v", err)
	}
	if data, err := os.ReadFile(zipDir + ".zip"); err != nil || string(data) != "keep" {
		t.Fatalf("existing archive changed: %v %q", err, data)
	}
	if _, err := os.Stat(zipDir); !os.IsNotExist(err) {
		t.Fatalf("directory must not be created: %v", err)
	}
}

func TestReplaySecondPublishFailureRollsBackDirectory(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	work := t.TempDir()
	fixture := replayFixtureTS(t, ffmpeg, work, "red")
	bundle := replayTestBundle(t, fixture, fixture, nil, nil)
	out := filepath.Join(work, "out", "rollback")
	absOut, err := filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("injected archive publish failure")
	prev := replayRename
	defer func() { replayRename = prev }()
	replayRename = func(old, new string) error {
		if new == absOut+".zip" {
			return sentinel
		}
		return os.Rename(old, new)
	}
	err = WriteReplay(t.Context(), ffmpeg, out, bundle)
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want injected failure", err)
	}
	if _, statErr := os.Stat(absOut); !os.IsNotExist(statErr) {
		t.Fatalf("published directory was not rolled back: %v", statErr)
	}
	if _, statErr := os.Stat(absOut + ".zip"); !os.IsNotExist(statErr) {
		t.Fatalf("archive unexpectedly exists: %v", statErr)
	}
	// Retry succeeds once the failure is cleared (fresh readers per attempt).
	replayRename = os.Rename
	if err := WriteReplay(t.Context(), ffmpeg, out, replayTestBundle(t, fixture, fixture, nil, nil)); err != nil {
		t.Fatalf("retry after rollback failed: %v", err)
	}
}

func TestReplaySecondPublishFailureReportsResidualDirectory(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	work := t.TempDir()
	fixture := replayFixtureTS(t, ffmpeg, work, "red")
	bundle := replayTestBundle(t, fixture, fixture, nil, nil)
	out := filepath.Join(work, "out", "residual")
	absOut, err := filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	publishErr := errors.New("injected archive publish failure")
	rollbackErr := errors.New("injected rollback failure")
	prev := replayRename
	defer func() { replayRename = prev }()
	replayRename = func(old, new string) error {
		if new == absOut+".zip" {
			return publishErr
		}
		if old == absOut {
			// Rollback renames the published directory back into the stage.
			return rollbackErr
		}
		return os.Rename(old, new)
	}
	err = WriteReplay(t.Context(), ffmpeg, out, bundle)
	if !errors.Is(err, publishErr) {
		t.Fatalf("err = %v, want publish failure wrapped", err)
	}
	if !strings.Contains(err.Error(), absOut) || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("rollback failure must report residual location: %v", err)
	}
	if _, statErr := os.Stat(absOut); statErr != nil {
		t.Fatalf("residual directory should remain after failed rollback: %v", statErr)
	}
	t.Cleanup(func() { _ = os.RemoveAll(absOut) })
}

func TestReplayConcurrentArchiveTargetRollsBack(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	work := t.TempDir()
	fixture := replayFixtureTS(t, ffmpeg, work, "red")
	bundle := replayTestBundle(t, fixture, fixture, nil, nil)
	out := filepath.Join(work, "out", "race")
	absOut, err := filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	prev := replayRename
	defer func() { replayRename = prev }()
	replayRename = func(old, new string) error {
		if new == absOut {
			// A concurrent writer creates the archive target between the
			// directory rename and the archive rename.
			if err := os.WriteFile(absOut+".zip", []byte("other"), 0o644); err != nil {
				return err
			}
		}
		return os.Rename(old, new)
	}
	err = WriteReplay(t.Context(), ffmpeg, out, bundle)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v, want target conflict", err)
	}
	if _, statErr := os.Stat(absOut); !os.IsNotExist(statErr) {
		t.Fatalf("directory must be rolled back: %v", statErr)
	}
	if data, err := os.ReadFile(absOut + ".zip"); err != nil || string(data) != "other" {
		t.Fatalf("concurrent archive was modified: %v %q", err, data)
	}
}

func TestProjectRenderedSegmentsSingleCutAndJCut(t *testing.T) {
	if _, err := ProjectRenderedSegments(nil, 30, 30, false); err == nil {
		t.Fatal("empty plan must fail")
	}
	single := []director.Cut{{CasterID: "a", TimelineIn: 0, TimelineOut: 10000, SourceIn: 0, SourceOut: 10000}}
	proj, err := ProjectRenderedSegments(single, 30, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	if proj.FPS != 30 || proj.FrameTotal != 300 || proj.TotalSamples != 300*1600 || len(proj.Segments) != 1 {
		t.Fatalf("unexpected single projection: %+v", proj)
	}
	seg := proj.Segments[0]
	if seg.FrameStart != 0 || seg.FrameCount != 300 || seg.StartSample != 0 || seg.EndSample != proj.TotalSamples ||
		seg.AudioStartSample != 0 || seg.AudioEndSample != proj.TotalSamples ||
		seg.FadeInStart != 0 || seg.FadeInEnd != 0 || seg.FadeOutStart != proj.TotalSamples || seg.FadeOutEnd != proj.TotalSamples ||
		seg.SoloStartSample != 0 || seg.SoloEndSample != proj.TotalSamples || seg.StartMs != 0 || seg.EndMs != 10000 {
		t.Fatalf("unexpected single segment: %+v", seg)
	}

	cuts := []director.Cut{
		{CasterID: "a", TimelineIn: 0, TimelineOut: 5012, SourceIn: 1000, SourceOut: 6012},
		{CasterID: "b", TimelineIn: 5012, TimelineOut: 10000, SourceIn: 6012, SourceOut: 11000, AudioLeadInMs: 200},
	}
	proj, err = ProjectRenderedSegments(cuts, 30, 30, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(proj.Segments) != 2 || proj.FrameTotal != 300 || proj.TotalSamples != 480000 || proj.CrossfadeFrames != 1440 {
		t.Fatalf("unexpected projection: %+v", proj)
	}
	seams := ComputeRenderedAudioSeams(cuts, 30, 30)
	if len(seams) != 1 {
		t.Fatal("missing rendered seam")
	}
	a, b := proj.Segments[0], proj.Segments[1]
	if a.FrameStart != 0 || a.FrameCount != 150 || a.StartSample != 0 || a.EndSample != 240000 ||
		b.FrameStart != 150 || b.FrameCount != 150 || b.StartSample != 240000 || b.EndSample != 480000 {
		t.Fatalf("frame spans changed: %+v %+v", a, b)
	}
	if a.AudioEndSample != 230400 || b.AudioStartSample != 230400 {
		t.Fatalf("J-cut seam not applied: %+v %+v", a, b)
	}
	// Solo ranges exclude the 30 ms crossfade halves around the seam.
	if a.SoloEndSample != 230400-720 || b.SoloStartSample != 230400+720 {
		t.Fatalf("solo ranges wrong: %d %d", a.SoloEndSample, b.SoloStartSample)
	}
	if a.AudioEndMs != seams[0].PrevSeamMs || b.AudioStartMs != seams[0].CurSeamMs {
		t.Fatalf("aligned seam mismatch: %.3f/%.3f vs %.3f/%.3f", a.AudioEndMs, b.AudioStartMs, seams[0].PrevSeamMs, seams[0].CurSeamMs)
	}
	if !b.JCut || a.JCut {
		t.Fatalf("J-cut flags wrong: %+v %+v", a, b)
	}
	if a.SoloStartMs != a.StartMs || b.SoloEndMs != b.EndMs {
		t.Fatalf("outer edges should stay fully audible: %+v %+v", a, b)
	}

	// Loudnorm mode has no J/L seam offsets and is explicitly an estimate.
	loud, err := ProjectRenderedSegments(cuts, 30, 15, true)
	if err != nil {
		t.Fatal(err)
	}
	if !loud.LoudnormEstimate || len(loud.Segments) != 2 {
		t.Fatalf("unexpected loudnorm projection: %+v", loud)
	}
	l0, l1 := loud.Segments[0], loud.Segments[1]
	if l0.AudioEndSample != l0.EndSample || l1.AudioStartSample != l1.StartSample || l0.AudioStartSample != 0 || l1.AudioEndSample != loud.TotalSamples {
		t.Fatalf("loudnorm must not shift audio seams: %+v %+v", l0, l1)
	}
	if l0.FadeOutEnd != l0.EndSample || l0.FadeOutStart >= l0.EndSample || l0.SoloEndSample != l0.FadeOutStart {
		t.Fatalf("loudnorm fades wrong: %+v", l0)
	}
	if l0.EndMs != l0.AudioEndMs || l1.StartMs != l1.AudioStartMs {
		t.Fatalf("loudnorm timeline wrong: %+v %+v", l0, l1)
	}
}
