package asr

import (
	"math"
	"os"
	"testing"
)

func openTestSilero(t testing.TB) *SileroFrames {
	t.Helper()
	const dll = "../../data/sidecar/sherpa-onnx/lib/onnxruntime.dll"
	const model = "../../data/models/silero_vad.onnx"
	for _, name := range []string{dll, model} {
		if _, err := os.Stat(name); os.IsNotExist(err) {
			t.Skip("local Silero assets")
		}
	}
	v, err := NewSileroFrames(dll, model)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	return v
}

func TestSileroNativeFrames(t *testing.T) {
	// Reference h/c sequence from the same model in Python ONNX Runtime.
	expected := []float64{.042143762, .022373557, .044333637, .034519464, .023743212, .015654862}
	a, b := openTestSilero(t), openTestSilero(t)
	var pcm [512]float32
	for i, want := range expected {
		for j := range pcm {
			pcm[j] = float32(((j+512*i)*37)%255-127) / 1024
		}
		for _, v := range []*SileroFrames{a, b} {
			if p := v.Probability(pcm[:]); !(math.Abs(float64(p)-want) < .00005) {
				t.Fatalf("frame %d got %v want %v", i, p, want)
			}
		}
		if i == 0 && !math.IsNaN(float64(a.Probability(pcm[:50]))) {
			t.Fatal("partial frame changed state")
		}
	}
	a.Close()
	if !math.IsNaN(float64(a.Probability(pcm[:]))) {
		t.Fatal("closed session classified audio")
	}
}

func BenchmarkSileroNativeFrames(b *testing.B) {
	v := openTestSilero(b)
	var pcm [512]float32
	b.ReportAllocs()
	for b.Loop() {
		v.Probability(pcm[:])
	}
}
