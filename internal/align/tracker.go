package align

import (
	"math"
)

// TrackState models the alignment lifecycle of a single live or offline stream.
type TrackState string

const (
	StateAcquiring   TrackState = "ACQUIRING"
	StateLocked      TrackState = "LOCKED"
	StateDegraded    TrackState = "DEGRADED"
	StateReacquiring TrackState = "REACQUIRING"
)

// TrackerConfig tunes the dual-track (audio GCC-PHAT + visual KPL clock) alpha-beta
// drift filter and two-sided CUSUM step-jump detector.
type TrackerConfig struct {
	MinAudioPSR         float64 // Minimum GCC-PHAT PSR to accept an audio observation (default 8.0)
	MinVisualConf       float64 // Minimum KPL clock template NCC confidence (default 0.72)
	VisualOccludeMisses int     // Consecutive low-conf visual reads before marking HUD occluded (default 3)
	Alpha               float64 // Alpha-beta offset gain (default 0.25)
	Beta                float64 // Alpha-beta drift-rate gain (default 0.025)
	CUSUMSlackMs        float64 // Deadband slack for two-sided CUSUM (default 40ms)
	CUSUMThresholdMs    float64 // Cumulative residual threshold triggering REACQUIRING (default 150ms)
	LockConfirmCount    int     // Consecutive consistent observations required to enter LOCKED (default 2)
	LockToleranceMs     float64 // Max spread between consecutive acquisition reads (default 55ms)
	AcquireMaxGapSec    float64 // Max wall-clock gap between acquisition confirmations before expiry (default 8s)
	DegradeTimeoutSec   float64 // Seconds without any accepted correction before DEGRADED (default 12s)
	MaxDriftMsPerSec    float64 // Physical crystal drift clamp (default 0.25 ms/s = 250 ppm)
}

// DefaultTrackerConfig returns production defaults for KPL live and offline alignment.
func DefaultTrackerConfig() TrackerConfig {
	return TrackerConfig{
		MinAudioPSR:         8.0,
		MinVisualConf:       0.72,
		VisualOccludeMisses: 3,
		Alpha:               0.25,
		Beta:                0.025,
		CUSUMSlackMs:        40.0,
		CUSUMThresholdMs:    150.0,
		LockConfirmCount:    2,
		LockToleranceMs:     55.0,
		AcquireMaxGapSec:    8.0,
		DegradeTimeoutSec:   12.0,
		MaxDriftMsPerSec:    0.25,
	}
}

func (c TrackerConfig) withDefaults() TrackerConfig {
	d := DefaultTrackerConfig()
	if c.MinAudioPSR <= 0 {
		c.MinAudioPSR = d.MinAudioPSR
	}
	if c.MinVisualConf <= 0 {
		c.MinVisualConf = d.MinVisualConf
	}
	if c.VisualOccludeMisses <= 0 {
		c.VisualOccludeMisses = d.VisualOccludeMisses
	}
	if c.Alpha <= 0 || c.Alpha > 1 {
		c.Alpha = d.Alpha
	}
	if c.Beta <= 0 || c.Beta > 1 {
		c.Beta = d.Beta
	}
	if c.CUSUMSlackMs <= 0 {
		c.CUSUMSlackMs = d.CUSUMSlackMs
	}
	if c.CUSUMThresholdMs <= 0 {
		c.CUSUMThresholdMs = d.CUSUMThresholdMs
	}
	if c.LockConfirmCount <= 0 {
		c.LockConfirmCount = d.LockConfirmCount
	}
	if c.LockToleranceMs <= 0 {
		c.LockToleranceMs = d.LockToleranceMs
	}
	if c.AcquireMaxGapSec <= 0 {
		c.AcquireMaxGapSec = d.AcquireMaxGapSec
	}
	if c.DegradeTimeoutSec <= 0 {
		c.DegradeTimeoutSec = d.DegradeTimeoutSec
	}
	if c.MaxDriftMsPerSec <= 0 {
		c.MaxDriftMsPerSec = d.MaxDriftMsPerSec
	}
	return c
}

// TrackStatus is an immutable snapshot of a StreamTracker's current alignment state.
type TrackStatus struct {
	CasterID             string     `json:"caster_id"`
	State                TrackState `json:"state"`
	OffsetMs             float64    `json:"offset_ms"`
	DriftPPM             float64    `json:"drift_ppm"`
	LastResidualMs       float64    `json:"last_residual_ms"`
	CUSUMPosMs           float64    `json:"cusum_pos_ms"`
	CUSUMNegMs           float64    `json:"cusum_neg_ms"`
	VisualOccluded       bool       `json:"visual_occluded"`
	AudioAnchored        bool       `json:"audio_anchored"`
	VisualAnchored       bool       `json:"visual_anchored"`
	HasCoarseVisual      bool       `json:"has_coarse_visual,omitempty"`
	CoarseVisualOffsetMs float64    `json:"coarse_visual_offset_ms,omitempty"`
	StepJumps            int        `json:"step_jumps"`
}

// EligibleForDirector reports whether this stream is cleanly locked and safe to cut to.
func (s TrackStatus) EligibleForDirector() bool {
	return s.State == StateLocked
}

// StreamTracker fuses continuous audio GCC-PHAT delay tracking with opportunistic KPL
// visual clock anchors via an alpha-beta drift estimator and two-sided CUSUM step detector.
type StreamTracker struct {
	casterID string
	cfg      TrackerConfig

	state          TrackState
	offsetMs       float64
	driftMsPerSec  float64
	lastWallSec    float64
	hasWallSec     bool
	lastUpdateSec  float64
	hasUpdate      bool
	lastValidSec   float64
	hasValid       bool
	lastResidualMs float64

	// Two-sided CUSUM accumulators + consecutive anomaly counters for detecting caster pause/seek
	// or CDN PTS jumps without letting separated single glitches kick a locked stream.
	cusumPos       float64
	cusumNeg       float64
	cusumConsecPos int
	cusumConsecNeg int

	// Acquisition consistency buffer.
	acqCandidateMs float64
	acqCount       int
	acqLastSec     float64

	// Visual HUD occlusion & coarse whole-second hint tracking.
	visualMisses         int
	visualOccluded       bool
	audioAnchored        bool
	visualAnchored       bool
	hasCoarseVisual      bool
	coarseVisualOffsetMs float64
	stepJumps            int
}

// NewStreamTracker creates an alignment state machine for one caster stream.
func NewStreamTracker(casterID string, cfg TrackerConfig) *StreamTracker {
	return &StreamTracker{
		casterID: casterID,
		cfg:      cfg.withDefaults(),
		state:    StateAcquiring,
	}
}

// PredictOffsetMs extrapolates the current offset to wallSec using the tracked crystal drift rate.
func (t *StreamTracker) PredictOffsetMs(wallSec float64) float64 {
	if !t.hasUpdate {
		return t.offsetMs
	}
	dt := wallSec - t.lastUpdateSec
	if dt < 0 {
		dt = 0
	}
	return t.offsetMs + t.driftMsPerSec*dt
}

// EligibleForDirector reports whether this stream is locked and allowed in director scheduling.
func (t *StreamTracker) EligibleForDirector() bool {
	return t.state == StateLocked
}

// Status returns a snapshot of the tracker's state.
func (t *StreamTracker) Status() TrackStatus {
	return TrackStatus{
		CasterID:             t.casterID,
		State:                t.state,
		OffsetMs:             math.Round(t.offsetMs*100) / 100,
		DriftPPM:             math.Round(t.driftMsPerSec*1000.0*100) / 100, // 1 ms/s == 1000 ppm
		LastResidualMs:       math.Round(t.lastResidualMs*100) / 100,
		CUSUMPosMs:           math.Round(t.cusumPos*100) / 100,
		CUSUMNegMs:           math.Round(t.cusumNeg*100) / 100,
		VisualOccluded:       t.visualOccluded,
		AudioAnchored:        t.audioAnchored,
		VisualAnchored:       t.visualAnchored,
		HasCoarseVisual:      t.hasCoarseVisual,
		CoarseVisualOffsetMs: math.Round(t.coarseVisualOffsetMs*100) / 100,
		StepJumps:            t.stepJumps,
	}
}

func (t *StreamTracker) acceptWallSec(wallSec float64) bool {
	if math.IsNaN(wallSec) || math.IsInf(wallSec, 0) || t.hasWallSec && wallSec < t.lastWallSec {
		return false
	}
	t.lastWallSec = wallSec
	t.hasWallSec = true
	return true
}

// ObserveAudio ingests one continuous audio GCC-PHAT observation (works during BP, pauses,
// interviews, and HUD occlusions). Out-of-order timestamps (wallSec < lastWallSec) are ignored.
func (t *StreamTracker) ObserveAudio(wallSec float64, obs AudioLagObservation) TrackStatus {
	if !t.acceptWallSec(wallSec) {
		return t.Status()
	}
	if !obs.Valid || math.IsNaN(obs.PSR) || math.IsInf(obs.PSR, 0) || math.IsNaN(obs.OffsetMs) || math.IsInf(obs.OffsetMs, 0) || obs.PSR < t.cfg.MinAudioPSR {
		t.checkDegradeTimeout(wallSec)
		return t.Status()
	}
	t.audioAnchored = true
	t.ingestMeasurement(wallSec, obs.OffsetMs, 1.0, false)
	return t.Status()
}

// ObserveVisualClock ingests one coarse whole-second KPL top-bar match clock OCR reading.
// Because an integer MM:SS clock carries up to +/-500ms quantization error even after midpoint
// centering, coarse OCR is recorded only as a search-window hint (CoarseVisualOffsetMs) and
// never grants StateLocked director eligibility. Call ObserveAudio or ObserveVisualTick to lock.
func (t *StreamTracker) ObserveVisualClock(wallSec float64, streamTimeMs int64, matchSec int, conf float64, refMatchZeroMs int64, ok bool) TrackStatus {
	if !t.acceptWallSec(wallSec) {
		return t.Status()
	}
	if !ok || math.IsNaN(conf) || math.IsInf(conf, 0) || conf < t.cfg.MinVisualConf || matchSec < 0 {
		t.visualMisses++
		if t.visualMisses >= t.cfg.VisualOccludeMisses {
			t.visualOccluded = true
		}
		t.checkDegradeTimeout(wallSec)
		return t.Status()
	}

	t.visualMisses = 0
	t.visualOccluded = false

	// Whole-second OCR carries [0..1000ms) quantization lag; subtract 500ms midpoint bias
	// and store solely as a coarse hint without transitioning to LOCKED or mutating offsetMs.
	casterMatchZeroMs := float64(streamTimeMs) - (float64(matchSec)*1000.0 + 500.0)
	t.coarseVisualOffsetMs = casterMatchZeroMs - float64(refMatchZeroMs)
	t.hasCoarseVisual = true

	t.checkDegradeTimeout(wallSec)
	return t.Status()
}

// ObserveVisualTick ingests a high-precision S -> S+1 second-transition edge (accurate to ~16-33ms,
// zero whole-second quantization bias), safely acquiring or pinning video-to-audio PTS alignment.
func (t *StreamTracker) ObserveVisualTick(wallSec float64, tickStreamTimeMs int64, newMatchSec int, conf float64, refMatchZeroMs int64) TrackStatus {
	if !t.acceptWallSec(wallSec) {
		return t.Status()
	}
	if math.IsNaN(conf) || math.IsInf(conf, 0) || conf < t.cfg.MinVisualConf || newMatchSec < 0 {
		t.visualMisses++
		if t.visualMisses >= t.cfg.VisualOccludeMisses {
			t.visualOccluded = true
		}
		t.checkDegradeTimeout(wallSec)
		return t.Status()
	}

	t.visualMisses = 0
	t.visualOccluded = false

	casterMatchZeroMs := float64(tickStreamTimeMs) - float64(newMatchSec)*1000.0
	visOffsetMs := casterMatchZeroMs - float64(refMatchZeroMs)

	if t.state == StateLocked && t.audioAnchored {
		pred := t.PredictOffsetMs(wallSec)
		if math.Abs(visOffsetMs-pred) > 250.0 {
			t.checkDegradeTimeout(wallSec)
			return t.Status()
		}
		t.visualAnchored = true
		t.ingestMeasurement(wallSec, visOffsetMs, 0.35, true)
		return t.Status()
	}

	t.visualAnchored = true
	t.ingestMeasurement(wallSec, visOffsetMs, 0.85, false)
	return t.Status()
}

// Tick checks heartbeat staleness even when no observation arrived in this cycle.
func (t *StreamTracker) Tick(wallSec float64) TrackStatus {
	if !t.acceptWallSec(wallSec) {
		return t.Status()
	}
	t.checkDegradeTimeout(wallSec)
	return t.Status()
}

func (t *StreamTracker) checkDegradeTimeout(wallSec float64) {
	if t.state == StateLocked && t.hasValid && wallSec-t.lastValidSec >= t.cfg.DegradeTimeoutSec {
		t.state = StateDegraded
	}
}

func (t *StreamTracker) ingestMeasurement(wallSec float64, obsMs float64, weight float64, visualFuseOnly bool) {
	switch t.state {
	case StateAcquiring, StateReacquiring:
		t.handleAcquire(wallSec, obsMs)
		return

	case StateDegraded:
		pred := t.PredictOffsetMs(wallSec)
		if math.Abs(obsMs-pred) <= t.cfg.LockToleranceMs*2.0 {
			t.state = StateLocked
			t.cusumPos = 0
			t.cusumNeg = 0
			t.cusumConsecPos = 0
			t.cusumConsecNeg = 0
			t.lastValidSec = wallSec
			t.hasValid = true
			t.updateAlphaBeta(wallSec, obsMs, weight)
		} else {
			t.state = StateReacquiring
			t.acqCount = 0
			t.handleAcquire(wallSec, obsMs)
		}
		return

	case StateLocked:
		pred := t.PredictOffsetMs(wallSec)
		residual := obsMs - pred
		t.lastResidualMs = residual

		if !visualFuseOnly {
			// Two-sided CUSUM step-jump detector requiring >= 2 CONSECUTIVE same-sign anomalies:
			// - A normal in-band reading (|r| <= slack) resets consecutive counters and clears CUSUM
			//   so separated single glitches (+400, 0, +400) never accumulate to kick a healthy stream.
			// - Per-observation CUSUM increment is capped at 75% of threshold so 1 glitch alone never kicks.
			maxStep := 0.75 * t.cfg.CUSUMThresholdMs
			switch {
			case residual > t.cfg.CUSUMSlackMs:
				inc := residual - t.cfg.CUSUMSlackMs
				if inc > maxStep {
					inc = maxStep
				}
				t.cusumPos += inc
				t.cusumConsecPos++
				t.cusumNeg = 0
				t.cusumConsecNeg = 0
			case residual < -t.cfg.CUSUMSlackMs:
				inc := -residual - t.cfg.CUSUMSlackMs
				if inc > maxStep {
					inc = maxStep
				}
				t.cusumNeg += inc
				t.cusumConsecNeg++
				t.cusumPos = 0
				t.cusumConsecPos = 0
			default:
				t.cusumPos = 0
				t.cusumNeg = 0
				t.cusumConsecPos = 0
				t.cusumConsecNeg = 0
			}

			if (t.cusumPos >= t.cfg.CUSUMThresholdMs && t.cusumConsecPos >= 2) ||
				(t.cusumNeg >= t.cfg.CUSUMThresholdMs && t.cusumConsecNeg >= 2) {
				// Step jump confirmed by consecutive consistent shifts (caster pause/seek or CDN jump).
				t.state = StateReacquiring
				t.stepJumps++
				t.cusumPos = 0
				t.cusumNeg = 0
				t.cusumConsecPos = 0
				t.cusumConsecNeg = 0
				t.acqCount = 1
				t.acqCandidateMs = obsMs
				t.acqLastSec = wallSec
				return
			}

			// Reject large unconfirmed outliers without refreshing lastValidSec, and check staleness
			// so a stream feeding perpetual invalid/outlier residuals cleanly degrades instead of staying LOCKED.
			if math.Abs(residual) > t.cfg.CUSUMSlackMs*2.5 {
				t.checkDegradeTimeout(wallSec)
				return
			}
		}

		t.lastValidSec = wallSec
		t.hasValid = true
		t.updateAlphaBeta(wallSec, obsMs, weight)
	}
}

func (t *StreamTracker) handleAcquire(wallSec float64, obsMs float64) {
	if t.acqCount == 0 || wallSec < t.acqLastSec || wallSec-t.acqLastSec > t.cfg.AcquireMaxGapSec {
		t.acqCandidateMs = obsMs
		t.acqCount = 1
		t.acqLastSec = wallSec
		t.lastResidualMs = 0
		return
	}
	diff := math.Abs(obsMs - t.acqCandidateMs)
	if diff <= t.cfg.LockToleranceMs {
		// Running mean across confirmation window.
		t.acqCount++
		t.acqCandidateMs = t.acqCandidateMs + (obsMs-t.acqCandidateMs)/float64(t.acqCount)
		t.acqLastSec = wallSec
		t.lastResidualMs = diff
		if t.acqCount >= t.cfg.LockConfirmCount {
			t.offsetMs = t.acqCandidateMs
			// Reset drift on reacquisition after a step jump so old slope doesn't extrapolate badly.
			t.driftMsPerSec = 0
			t.lastUpdateSec = wallSec
			t.hasUpdate = true
			t.lastValidSec = wallSec
			t.hasValid = true
			t.cusumPos = 0
			t.cusumNeg = 0
			t.cusumConsecPos = 0
			t.cusumConsecNeg = 0
			t.state = StateLocked
			t.acqCount = 0
		}
		return
	}
	// Inconsistent jump during acquisition -> restart confirmation on the newer reading.
	t.acqCandidateMs = obsMs
	t.acqCount = 1
	t.acqLastSec = wallSec
	t.lastResidualMs = diff
}

func (t *StreamTracker) updateAlphaBeta(wallSec float64, obsMs float64, weight float64) {
	if !t.hasUpdate {
		t.offsetMs = obsMs
		t.driftMsPerSec = 0
		t.lastUpdateSec = wallSec
		t.hasUpdate = true
		return
	}
	dt := wallSec - t.lastUpdateSec
	if dt < 0.05 {
		dt = 0.05
	}
	pred := t.offsetMs + t.driftMsPerSec*dt
	r := obsMs - pred
	t.lastResidualMs = r

	alpha := t.cfg.Alpha * weight
	beta := t.cfg.Beta * weight
	t.offsetMs = pred + alpha*r
	t.driftMsPerSec += (beta / dt) * r
	if t.driftMsPerSec > t.cfg.MaxDriftMsPerSec {
		t.driftMsPerSec = t.cfg.MaxDriftMsPerSec
	} else if t.driftMsPerSec < -t.cfg.MaxDriftMsPerSec {
		t.driftMsPerSec = -t.cfg.MaxDriftMsPerSec
	}
	t.lastUpdateSec = wallSec
}

// AnchorCandidate describes a candidate reference stream when no official feed is configured.
type AnchorCandidate struct {
	CasterID   string
	IsOfficial bool
	Healthy    bool
	JitterMs   float64
	Priority   float64
}

// SelectReferenceAnchor picks the best reference stream (preferring a healthy official stream,
// otherwise the healthiest low-jitter co-streamer) and supports failover when the active anchor degrades.
func SelectReferenceAnchor(candidates []AnchorCandidate, currentAnchor string) string {
	// 1. Always prefer a healthy official stream.
	for _, c := range candidates {
		if c.IsOfficial && c.Healthy {
			return c.CasterID
		}
	}
	// 2. Keep current non-official anchor if still healthy (hysteresis against anchor thrashing).
	if currentAnchor != "" {
		for _, c := range candidates {
			if c.CasterID == currentAnchor && c.Healthy {
				return currentAnchor
			}
		}
	}
	// 3. Elect highest-priority, lowest-jitter healthy stream.
	bestID := ""
	bestScore := -1e9
	for _, c := range candidates {
		if !c.Healthy {
			continue
		}
		sc := c.Priority*10.0 - c.JitterMs*0.2
		if sc > bestScore {
			bestScore = sc
			bestID = c.CasterID
		}
	}
	return bestID
}
