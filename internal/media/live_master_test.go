package media

import (
	"context"
	"errors"
	"io"
	"math"
	"slices"
	"testing"
	"time"
)

func TestLiveMasterIgnoresInputBlockBoundaries(t *testing.T) {
	x := make([]float32, LiveRate*12*2)
	for i := 0; i < len(x)/2; i++ {
		a := 0.04
		if i > LiveRate*4 {
			a = .88
		}
		x[i*2] = float32(a * math.Sin(float64(i)*1.3))
		x[i*2+1] = float32(a * math.Sin(float64(i)*1.9))
	}
	for i := LiveRate * 5; i < LiveRate*8; i += 131 {
		x[i*2] = 1
		x[i*2+1] = -1
	}
	run := func(chunk int) []float32 {
		var out []float32
		m := NewLiveMaster(DefaultLookaheadMasterConfig(), Budget(12))
		for i := 0; i < len(x); i += chunk {
			m.Push(x[i:min(i+chunk, len(x))], func(samples []float32) { out = append(out, samples...) })
		}
		return out
	}
	a, b := run(len(x)), run(734)
	if len(a) < LiveRate*12 || !slices.Equal(a, b) {
		t.Fatalf("outputs differ (%d vs %d)", len(a), len(b))
	}
	if peak := MeasureTruePeakDBTP(a); peak > -0.999 {
		t.Fatalf("true peak %.5f", peak)
	}
}

func TestLiveDecoderWaitsAndCancels(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	pipe := make(chan []float32, 1)
	d := NewLiveDecoder(ctx, pipe)
	buf := make([]float32, 4)
	type result struct {
		n   int
		err error
	}
	read := func() <-chan result {
		ch := make(chan result, 1)
		go func() { n, err := d.Read(buf); ch <- result{n, err} }()
		return ch
	}
	r := read()
	select {
	case v := <-r:
		t.Fatalf("premature read %+v", v)
	case <-time.After(15 * time.Millisecond):
	}
	pipe <- []float32{1, -1, 1, -1}
	if v := <-r; v.n != 4 || v.err != nil || d.Delivered() != 2 {
		t.Fatal(v)
	}
	r = read()
	stop()
	if v := <-r; v.n != 0 || !errors.Is(v.err, io.EOF) {
		t.Fatal(v)
	}
}

func TestLiveFadeCanCrossAnyBlockBoundary(t *testing.T) {
	a, b := make([]float32, 2*LiveFade), make([]float32, 2*LiveFade)
	for i := range a {
		a[i] = .45
		b[i] = -.2
	}
	one, two := make([]float32, len(a)), make([]float32, len(a))
	corr := LiveCorrelation(a, b)
	BlendLive(one, a, b, 0, corr)
	const split = 278
	BlendLive(two[:split], a[:split], b[:split], 0, corr)
	BlendLive(two[split:], a[split:], b[split:], split/2, corr)
	if !slices.Equal(one, two) {
		t.Fatal("fade restarted at the PCM block boundary")
	}
}

func TestShorterBudgetReleasesCommittedAudioWithoutMoreInput(t *testing.T) {
	m := NewLiveMaster(DefaultLookaheadMasterConfig(), Budget(60))
	written := 0
	emit := func(block []float32) { written += len(block) }
	m.Push(make([]float32, 6*LiveRate*2), emit)
	if written != 0 {
		t.Fatal("long budget released unready samples")
	}
	m.SetBudget(Budget(12), emit)
	if written < 3*LiveRate*2 {
		t.Fatalf("shorter budget did not release the pending audio: %d samples", written)
	}
}

func TestLiveProgrammeConvergesWithGatedFeedback(t *testing.T) {
	m := NewLiveMaster(DefaultLookaheadMasterConfig(), Budget(12))
	var programme []float32
	block := make([]float32, liveHop*2)
	for h := 0; h < 450; h++ {
		level := .055
		switch (h / 15) % 4 {
		case 1:
			level = .125
		case 2:
			level = .009
		case 3:
			level = .26
		}
		for i := range liveHop {
			frame := h*liveHop + i
			block[i*2] = float32(level * math.Sin(float64(frame)*.137))
			block[i*2+1] = float32(level * math.Sin(float64(frame)*.199))
		}
		m.Push(block, func(pcm []float32) { programme = append(programme, pcm...) })
	}
	last := programme[len(programme)-25*LiveRate*2:]
	if lufs := MeasureIntegratedLUFS(last, LiveRate); lufs < -15 || lufs > -13 {
		t.Fatalf("settled programme loudness %.2f LUFS (bias %.2f dB, gain %.2f dB, n %d)", lufs, m.level.bias, m.lastGain, m.level.n)
	}
}

func TestLiveLimiterLeavesHeadroomAndControlsPhaseFlip(t *testing.T) {
	l := newLiveLimiter(-1)
	const size = LiveRate
	clean := make([]float32, size*2)
	level := math.Pow(10, -3.0/20)
	for i := 0; i < size; i++ {
		x := float32(level * math.Sin(2*math.Pi*1000*float64(i)/LiveRate))
		clean[i*2], clean[i*2+1] = x, x
	}
	out := l.push(clean)
	for i, x := range out {
		if math.Abs(float64(x-clean[i])) > 1e-5 {
			t.Fatalf("clean sine was limited at %d: %v → %v", i, clean[i], x)
		}
	}
	for i := 3600; i < 3728; i++ {
		sign := 1.0
		if i >= 3664 {
			sign = -1
		}
		x := float32(1.25 * sign * math.Sin(2*math.Pi*.475*float64(i)))
		clean[i*2], clean[i*2+1] = x, -x
	}
	l = newLiveLimiter(-1)
	out = nil
	for at := 0; at < len(clean); at += 374 {
		out = append(out, l.push(clean[at:min(len(clean), at+374)])...)
	}
	if peak := MeasureTruePeakDBTP(out); peak > -.999 {
		t.Fatalf("phase flip exceeded ceiling: %.4f dBTP", peak)
	}
}

func TestClosedLiveDecoderCannotConsumeNewGeneration(t *testing.T) {
	pipe := make(chan []float32, 1)
	old := NewLiveDecoder(t.Context(), pipe)
	pipe <- []float32{1, 1, 2, 2}
	dst := make([]float32, 2)
	if n, err := old.Read(dst); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	old.Close()
	pipe <- []float32{9, 9}
	if n, err := old.Read(dst); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatal("read after close", n, err)
	}
	fresh := NewLiveDecoder(t.Context(), pipe)
	defer fresh.Close()
	if n, err := fresh.Read(dst); n != 2 || err != nil || dst[0] != 9 {
		t.Fatal(n, err, dst)
	}
}
