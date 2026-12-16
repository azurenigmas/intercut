package asr

import (
	"math"
	"os"
	"testing"
)

func TestFrameVAD(t *testing.T) {
	const path = "../../data/sidecar/ten-vad/ten_vad.dll"
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("local TEN runtime")
	}
	for range 2 {
		v, err := NewFrameVAD(path)
		if err != nil {
			t.Fatal(err)
		}
		var x [256]float32
		for range 40 {
			v.Probability(x[:])
		}
		if p := v.Probability(x[:]); !(p >= 0 && p < .5) {
			t.Fatalf("silence probability %v", p)
		}
		if !math.IsNaN(float64(v.Probability(x[:10]))) {
			t.Fatal("partial input admitted")
		}
		v.Close()
		v.Close()
		if !math.IsNaN(float64(v.Probability(x[:]))) {
			t.Fatal("closed detector admitted audio")
		}
	}
}
