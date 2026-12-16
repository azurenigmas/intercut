package align

import (
	"context"
	"time"
)

// ROI defines a normalized [0,1] bounding box on a video frame (e.g. KPL top-center match clock).
type ROI struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// KPLDefaultClockROI marks the top-center match timer area below "VS" in standard 16:9 KPL broadcasts.
var KPLDefaultClockROI = ROI{
	X: 0.470,
	Y: 0.045,
	W: 0.060,
	H: 0.040,
}

// Offset records the time alignment of a caster stream relative to the reference timeline.
// Positive OffsetMs means the caster stream is behind the reference by OffsetMs milliseconds,
// so to play the same match moment as reference timestamp T_ref, read this stream at T_ref + OffsetMs.
type Offset struct {
	CasterID     string    `json:"caster_id"`
	OffsetMs     int64     `json:"offset_ms"`
	MatchZeroMs  int64     `json:"match_zero_ms"`            // Media timestamp (ms) when match clock hits 00:00
	MatchStartMs int64     `json:"match_start_ms,omitempty"` // Earliest detected in-game clock (ms)
	MatchEndMs   int64     `json:"match_end_ms,omitempty"`   // Latest detected in-game clock (ms)
	DurationMs   int64     `json:"duration_ms,omitempty"`    // Total source media duration (ms)
	Confidence   float64   `json:"confidence"`               // 0.0 - 1.0
	Inliers      int       `json:"inliers,omitempty"`
	MatchClock   string    `json:"match_clock,omitempty"`
	MeasuredAt   time.Time `json:"measured_at"`
}

// Aligner estimates per-caster timeline offsets from periodic keyframes or audio cues.
type Aligner interface {
	EstimateOffset(ctx context.Context, casterID string, mediaPath string) (Offset, error)
}
