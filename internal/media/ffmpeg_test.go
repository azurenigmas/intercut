package media

import (
	"context"
	"strings"
	"testing"
)

func TestAudioNormalizeFilter(t *testing.T) {
	f := AudioNormalizeFilter(-14.0, -1.0)
	for _, want := range []string{"acompressor=", "loudnorm=I=-14.0:TP=-1.0", "alimiter="} {
		if !strings.Contains(f, want) {
			t.Fatalf("filter %q missing %q", f, want)
		}
	}
}

func TestDetectCapabilities(t *testing.T) {
	caps, err := DetectCapabilities(context.Background())
	if err != nil {
		t.Skipf("ffmpeg unavailable in test env: %v", err)
	}
	if caps.PreferredEnc == "" {
		t.Fatal("expected a non-empty preferred encoder")
	}
	t.Logf("ffmpeg=%s preferred=%s available=%v", caps.FFmpegPath, caps.PreferredEnc, caps.AvailableEnc)
}
