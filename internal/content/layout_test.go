package content

import "testing"

func TestLayoutAndMotionRejectWeakSignals(t *testing.T) {
	y := patterned()
	if ObserverLayout(y) || ObserverLayout(nil) {
		t.Fatal("texture or malformed frame")
	}
	s := Fingerprint(y)
	other := s
	for i := 0; i < 20; i++ {
		other[i] = 0
	}
	if s.Moving(&other) {
		t.Fatal("changed top overlay")
	}
	for i := 90; i < 110; i++ {
		other[i] = 255
	}
	if !s.Moving(&other) {
		t.Fatal("center change")
	}
}

func TestThumbnailLuma(t *testing.T) {
	dst := make([]byte, Width*Height)
	src := []byte{16, 235, 0, 16, 235, 0}
	if !Thumbnail(dst, src, 2, 2, 3, false) || dst[0] != 0 || dst[Width-1] != 255 {
		t.Fatal("stride or limited range")
	}
	if !Thumbnail(dst, src, 2, 2, 3, true) || dst[0] != 16 || dst[Width-1] != 235 {
		t.Fatal("full range")
	}
	if Thumbnail(dst, src, 2, 3, 3, true) || Thumbnail(nil, src, 2, 2, 3, true) {
		t.Fatal("invalid plane")
	}
}

func BenchmarkThumbnail(b *testing.B) {
	dst := make([]byte, Width*Height)
	src := make([]byte, 1920*1080)
	b.ReportAllocs()
	for b.Loop() {
		Thumbnail(dst, src, 1920, 1080, 1920, false)
	}
}
