package live

import (
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"math/rand/v2"
	"testing"
)

func TestSharedOpening(t *testing.T) {
	p := fixtureProgramme(t, 12, 8, "ref", "a", "b")
	a := p.session.sources["a"].track.Load()
	b := p.session.sources["b"].track.Load()
	tracks := map[string]*tracking{"a": a, "b": b}
	rng := rand.New(rand.NewPCG(51, 33))
	x := make([]float32, analysisRate*6)
	y := make([]float32, len(x))
	add := func(v []float32) *ingest.PCMBuffer {
		pcm := ingest.NewPCMBuffer(1, int64(len(v)))
		pcm.Add(ingest.PCM{Samples: v})
		return pcm
	}
	for i := range x {
		x[i] = rng.Float32() - .5
		y[i] = rng.Float32() - .5
	}
	a.lane.pcm = add(x)
	if first, _ := p.sharedOpening(a, tracks, 1000, 3600); first >= 0 {
		t.Fatal("missing PCM was evidence")
	}
	b.lane.pcm = add(y)
	first, last := p.sharedOpening(a, tracks, 1000, 3600)
	if first >= .44*.44 || last >= .44*.44 {
		t.Fatal("independent speech", first, last)
	}
	// New source at the same session time must not reuse the old correlation.
	other := *b
	other.lane = &lane{}
	z := make([]float32, len(x))
	for i := range x[:len(x)-analysisRate/5] {
		z[i+analysisRate/5] = -x[i] * .2
	}
	other.lane.pcm = add(z)
	tracks["b"] = &other
	first, last = p.sharedOpening(a, tracks, 1000, 3600)
	if first < .99 || last < .99 {
		t.Fatal("common broadcast shifted by 200ms", first, last)
	}
	if fst, lst := p.sharedOpening(a, tracks, 1000, 3600); fst != first || lst != last {
		t.Fatal("unstable cache")
	}
}

func TestOpeningTranscriptGuard(t *testing.T) {
	a := director.Segment{CasterID: "a", StartMs: 2000, EndMs: 4100, Text: "现在赵云基本是游龙了"}
	b := a
	b.CasterID = "b"
	if !repeatsPeer(a, []director.Segment{a, b}) {
		t.Fatal("identical synchronous commentary")
	}
	b.StartMs, b.EndMs = 5000, 6400
	if repeatsPeer(a, []director.Segment{a, b}) {
		t.Fatal("future sentence was treated as simultaneous")
	}
}
