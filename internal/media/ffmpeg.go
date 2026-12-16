package media

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"time"
)

// Capabilities describes the locally detected FFmpeg binary and best available H.264 encoder.
type Capabilities struct {
	FFmpegPath   string   `json:"ffmpeg_path"`
	PreferredEnc string   `json:"preferred_encoder"`
	AvailableEnc []string `json:"available_encoders"`
}

// EncoderPreference lists H.264 encoders from highest-efficiency hardware to software fallback.
var EncoderPreference = []string{
	"h264_nvenc",
	"h264_amf",
	"h264_qsv",
	"h264_mf",
	"libx264",
}

// DetectCapabilities locates ffmpeg on PATH and probes which H.264 hardware encoders work on this machine.
func DetectCapabilities(ctx context.Context) (Capabilities, error) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return Capabilities{}, fmt.Errorf("media: ffmpeg not found in PATH: %w", err)
	}
	caps := Capabilities{
		FFmpegPath: path,
	}
	for _, enc := range EncoderPreference {
		if probeEncoder(ctx, path, enc) {
			caps.AvailableEnc = append(caps.AvailableEnc, enc)
			if caps.PreferredEnc == "" {
				caps.PreferredEnc = enc
			}
		}
	}
	if caps.PreferredEnc == "" {
		return caps, fmt.Errorf("media: no usable h264 encoder found")
	}
	return caps, nil
}

func probeEncoder(ctx context.Context, ffmpegPath, enc string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		probeCtx,
		ffmpegPath,
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=320x180:d=0.1",
		"-c:v", enc,
		"-f", "null", "-",
	)
	return cmd.Run() == nil
}

// AudioNormalizeFilter builds an FFmpeg audio filter chain that enforces consistent
// integrated loudness (default -14 LUFS) and a brick-wall true peak ceiling (-1 dBTP)
// to eliminate volume jumps and clipping across different casters.
func AudioNormalizeFilter(targetLUFS, truePeakDB float64) string {
	if targetLUFS == 0 {
		targetLUFS = -14.0
	}
	if truePeakDB == 0 {
		truePeakDB = -1.0
	}
	// Convert truePeakDB (with 0.3 dB headroom for AAC inter-sample overshoot) to linear amplitude
	// and disable alimiter's auto-makeup gain (level=disabled) so loudnorm's -14 LUFS target is preserved.
	limitLin := math.Pow(10.0, (truePeakDB-0.3)/20.0)
	if limitLin < 0.0625 {
		limitLin = 0.0625
	}
	if limitLin > 1.0 {
		limitLin = 1.0
	}
	return fmt.Sprintf(
		"acompressor=threshold=-18dB:ratio=3:attack=5:release=60,loudnorm=I=%.1f:TP=%.1f:LRA=7,alimiter=limit=%.4f:attack=2:release=40:level=disabled",
		targetLUFS, truePeakDB, limitLin,
	)
}
