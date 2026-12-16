package align

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRansacClockAnchor(t *testing.T) {
	readings := []clockReading{
		{videoSec: 600, matchSec: 46, confidence: 0.95},
		{videoSec: 615, matchSec: 61, confidence: 0.96},
		{videoSec: 630, matchSec: 76, confidence: 0.94},
		{videoSec: 645, matchSec: 999, confidence: 0.75}, // outlier
		{videoSec: 660, matchSec: 106, confidence: 0.95},
	}
	anchor, inliers := ransacClockAnchor(readings, 1.5)
	if len(inliers) != 4 {
		t.Fatalf("expected 4 inliers, got %d", len(inliers))
	}
	if math.Abs(anchor-554.0) > 0.01 {
		t.Fatalf("expected anchor 554.0, got %.3f", anchor)
	}
}

func TestComputeRelativeOffsets(t *testing.T) {
	in := []Offset{
		{CasterID: "kewen", MatchZeroMs: 554000},
		{CasterID: "naigai", MatchZeroMs: 563100},
		{CasterID: "shijian", MatchZeroMs: 561050},
	}
	out := ComputeRelativeOffsets(in, 0)
	if out[0].OffsetMs != 0 {
		t.Fatalf("ref offset = %d, want 0", out[0].OffsetMs)
	}
	if out[1].OffsetMs != 9100 {
		t.Fatalf("naigai offset = %d, want 9100", out[1].OffsetMs)
	}
	if out[2].OffsetMs != 7050 {
		t.Fatalf("shijian offset = %d, want 7050", out[2].OffsetMs)
	}
}

func TestReadKPLClockSynthetic(t *testing.T) {
	// Synthesize a 120x44 grayscale image showing "12:34" on a dark background using our templates.
	img := make([]byte, normClockWidth*normClockHeight)
	for i := range img {
		img[i] = 18
	}
	cx := 57
	y0, y1 := 14, 28
	digits := [4]int{1, 2, 3, 4}
	for s, d := range digits {
		x0 := cx + kplDigitSlotOffsets[s][0]
		x1 := cx + kplDigitSlotOffsets[s][1]
		for y := y0; y <= y1; y++ {
			ty := (y - y0) * tplHeight / (y1 - y0 + 1)
			for x := x0; x < x1; x++ {
				tx := (x - x0) * tplWidth / (x1 - x0)
				v := 18 + int(kplDigitTemplates[d][ty*tplWidth+tx])*220/255
				if v > 255 {
					v = 255
				}
				img[y*normClockWidth+x] = byte(v)
			}
		}
	}
	// Draw colon dots at cx
	for dx := -1; dx <= 1; dx++ {
		img[(y0+3)*normClockWidth+cx+dx] = 220
		img[(y0+4)*normClockWidth+cx+dx] = 220
		img[(y1-3)*normClockWidth+cx+dx] = 220
		img[(y1-2)*normClockWidth+cx+dx] = 220
	}

	sec, conf, ok := ReadKPLClock(img, normClockWidth, normClockHeight)
	if !ok {
		t.Fatal("ReadKPLClock failed on synthetic 12:34 frame")
	}
	want := 12*60 + 34
	if sec != want {
		t.Fatalf("got %s (%d), want 12:34 (%d)", FormatMatchClock(sec), sec, want)
	}
	if conf < 0.85 {
		t.Fatalf("expected high confidence >=0.85, got %.3f", conf)
	}
}

func TestKPLAlignerRealSamples(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("set INTERCUT_RUN_SAMPLES=1 to run against local data/samples/*.mp4")
	}
	matches, err := filepath.Glob("../../data/samples/*.mp4")
	if err != nil || len(matches) < 2 {
		t.Skipf("need >=2 sample mp4 files, found %d", len(matches))
	}
	al, err := NewKPLAligner()
	if err != nil {
		t.Fatal(err)
	}
	var offsets []Offset
	for _, m := range matches {
		st := time.Now()
		off, err := al.EstimateOffset(context.Background(), filepath.Base(m), m)
		if err != nil {
			t.Fatalf("EstimateOffset(%s): %v", m, err)
		}
		t.Logf("%-45s matchZero=%.3fs range=%s..%s inliers=%d conf=%.3f elapsed=%.2fs",
			filepath.Base(m), float64(off.MatchZeroMs)/1000.0,
			FormatMatchClock(int(off.MatchStartMs/1000)),
			FormatMatchClock(int(off.MatchEndMs/1000)),
			off.Inliers, off.Confidence, time.Since(st).Seconds())
		offsets = append(offsets, off)
	}
	rel := ComputeRelativeOffsets(offsets, 0)
	for _, o := range rel {
		t.Logf("REL %-45s offset=%+6dms", o.CasterID, o.OffsetMs)
	}
}
