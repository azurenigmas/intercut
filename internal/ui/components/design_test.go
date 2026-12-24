package components

import "testing"

func TestGlassClarityClamped(t *testing.T) {
	for _, tc := range []struct{ in, want float32 }{{-0.2, 0}, {0, 0}, {0.18, 0.18}, {0.25, 0.25}, {1, 1}, {1.5, 1}} {
		if got := clampClarity(tc.in); got != tc.want {
			t.Fatalf("clampClarity(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
