package ingest

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestRingEpochLimitAndCancellation(t *testing.T) {
	r := NewRing(120*time.Second, 12)
	epoch := r.begin()
	r.append(epoch, []byte("aaaa"), 900, 880, true, true, []byte("hdr"))
	r.append(epoch, []byte("bbbb"), 990, 970, true, false, nil)
	cursor, err := r.Open(t.Context(), epoch, 980)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 7)
	if _, err := io.ReadFull(cursor, out); err != nil || string(out) != "hdraaaa" {
		t.Fatalf("%q %v", out, err)
	}
	r.append(epoch, []byte("cccc"), 1800, 1780, true, true, nil)
	r.append(epoch, []byte("dddd"), 1890, 1870, true, false, nil)
	if _, err := cursor.Read(out); !errors.Is(err, ErrEvicted) {
		t.Fatalf("eviction %v", err)
	}
	if b, ok := r.Bounds(); !ok || b.Start != 1800 || b.End != 1890 || b.Bytes != 8 {
		t.Fatalf("bounds %+v %v", b, ok)
	}
	next := r.begin()
	if _, ok := r.Bounds(); ok {
		t.Fatal("old epoch was published as current")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := r.Wait(ctx, next); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait %v", err)
	}
}

func TestPCMBufferPreservesGapAndTrimsOverlap(t *testing.T) {
	b := NewPCMBuffer(1, 40)
	b.Add(PCM{Start: 10, Samples: []float32{1, 2, 3}})
	b.Add(PCM{Start: 12, Samples: []float32{30, 4, 5}})
	b.Add(PCM{Start: 16, Samples: []float32{7}})
	w := make([]float32, 5)
	if !b.Read(10, w) || w[2] != 3 || w[3] != 4 || w[4] != 5 {
		t.Fatal(w)
	}
	if b.Read(12, make([]float32, 5)) {
		t.Fatal("read crossed a packet gap")
	}
}

func TestAudioClockCorrectsOnlyMillisecondJitter(t *testing.T) {
	for _, rate := range []int{16000, 48000} {
		var clock audioClock
		tick := int64(rate / 1000)
		for i, offset := range []int64{0, tick, -tick, 0, tick + 1} {
			pts := int64(i*1024) + 234567
			want := pts
			if offset > tick {
				want += offset
			}
			if got := clock.start(pts+offset, 1024, rate); got != want {
				t.Fatal(rate, i, got, want)
			}
		}
	}
}

func TestSealedFileCanBeReadAfterIngestionEnds(t *testing.T) {
	r := NewRing(time.Minute, 100)
	epoch := r.begin()
	r.append(epoch, []byte("clip"), 100, 100, true, true, nil)
	r.seal(epoch)
	if b, ok := r.Bounds(); !ok || !b.Sealed {
		t.Fatalf("bounds %+v %v", b, ok)
	}
	input, err := r.Open(t.Context(), epoch, 100)
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(input)
	if err != nil || string(out) != "clip" {
		t.Fatalf("%q %v", out, err)
	}
}

func TestSnapshotRetainsAnOldEpochWithoutWaitingOrCrossingIt(t *testing.T) {
	r := NewRing(time.Minute, 16)
	epoch := r.begin()
	r.append(epoch, []byte("aaaa"), 100, 90, true, true, []byte("header"))
	r.append(epoch, []byte("bbbb"), 180, 170, true, false, nil)
	r.append(epoch, []byte("cccc"), 200, 190, true, true, nil)
	if _, _, err := r.Snapshot(epoch, 150, 300); !errors.Is(err, ErrEvicted) {
		t.Fatalf("snapshot returned unbuffered video: %v", err)
	}
	first, input, err := r.Snapshot(epoch, 150, 200)
	if err != nil || first != 100 {
		t.Fatalf("first = %d, error = %v", first, err)
	}
	next := r.begin()
	r.append(next, []byte("dddddddddddddddd"), 20, 10, true, true, nil)
	if _, _, err := r.Snapshot(epoch, 150, 200); !errors.Is(err, ErrEvicted) {
		t.Fatal(err)
	}
	out, err := io.ReadAll(input)
	if err != nil || string(out) != "headeraaaabbbbcccc" {
		t.Fatalf("snapshot changed after eviction: %q, %v", out, err)
	}
}

func TestLatestKeyframeDoesNotWaitOrCrossEpoch(t *testing.T) {
	r := NewRing(time.Minute, 100)
	epoch := r.begin()
	r.append(epoch, []byte("i"), 100, 90, true, true, []byte("tables"))
	if _, key := r.LatestKeyframe(epoch, 0); key != nil {
		t.Fatal("incomplete key")
	}
	r.append(epoch, []byte("more"), 0, 0, false, false, nil)
	r.append(epoch, []byte("p"), 150, 140, true, false, nil)
	at, key := r.LatestKeyframe(epoch, 100)
	if at != 100 || key == nil {
		t.Fatal("missing key")
	}
	if _, stale := r.LatestKeyframe(epoch, 101); stale != nil {
		t.Fatal("duplicate key")
	}
	r.begin()
	if _, stale := r.LatestKeyframe(epoch, 0); stale != nil {
		t.Fatal("old epoch")
	}
	if b, err := io.ReadAll(key); err != nil || string(b) != "tablesimore" {
		t.Fatal(string(b), err)
	}
}

func TestResumeAcrossPermanentHolesAndEviction(t *testing.T) {
	b := NewPCMBuffer(1, 16000)
	b.Add(PCM{Start: 100, Samples: make([]float32, 256)})
	if b.Resume(100, 512) != 100 {
		t.Fatal("skipped a pending tail")
	}
	b.Add(PCM{Start: 360, Samples: make([]float32, 600)})
	if b.Resume(100, 512) != 360 || b.Read(100, make([]float32, 512)) || !b.Read(360, make([]float32, 512)) {
		t.Fatal("missed gap")
	}
	for i := int64(0); i < 200000; i++ {
		b.Add(PCM{Start: 1000 + 512*i, Samples: make([]float32, 512)})
	}
	if b.Resume(100, 512) != b.First() || len(b.pieces) > 33 {
		t.Fatal("unbounded history", len(b.pieces))
	}
}

func TestMultiDayUnwrap(t *testing.T) {
	var near int64
	for n := int64(0); n < 8*tsWrap; n += Clock * 13 {
		for _, x := range []int64{n, n % tsWrap, (n+tsWrap/2)%tsWrap - tsWrap/2} {
			if unwrap(x, near) != n {
				t.Fatalf("tick %d near %d raw %d", n, near, x)
			}
		}
		near = n
	}
}
