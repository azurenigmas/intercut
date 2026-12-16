package director

// Segment represents one continuous utterance detected via VAD/ASR on a caster's aligned timeline.
type Segment struct {
	CasterID       string  `json:"caster_id"`
	StartMs        int64   `json:"start_ms"`                   // Aligned reference timeline start (ms)
	EndMs          int64   `json:"end_ms"`                     // Aligned reference timeline end (ms)
	SourceStart    int64   `json:"source_start"`               // Original stream/file timestamp (ms)
	SourceEnd      int64   `json:"source_end"`                 // Original stream/file timestamp (ms)
	Text           string  `json:"text"`                       // ASR transcript for ad/filler filtering & scoring
	RMSdB          float64 `json:"rms_db"`                     // Average loudness in dBFS
	PeakdB         float64 `json:"peak_db"`                    // Peak level in dBFS
	EnergyScore    float64 `json:"energy_score"`               // Normalized excitement / highlight score [0, 2+]
	IsAdOrFiller   bool    `json:"is_ad_or_filler,omitempty"`  // Promotional read, gift thanks, or tiny filler
	IsOfficialOnly bool    `json:"is_official_only,omitempty"` // Caster is silent; only shared official commentary is heard
	CrossCorr      float64 `json:"cross_corr,omitempty"`       // Max 20ms envelope correlation vs other aligned streams [0,1]
	CleanStart     bool    `json:"clean_start,omitempty"`      // Preceded by a genuine pause (safe cut-in point)
	CleanEnd       bool    `json:"clean_end,omitempty"`        // Followed by a genuine pause (safe cut-out point)
	BreathSplitsMs []int64 `json:"breath_splits_ms,omitempty"` // Internal deep breath-pause timestamps (aligned ms) for long monologues
}

// IsUsable reports whether this segment represents genuine, non-ad commentary from the caster.
func (s Segment) IsUsable() bool {
	return !s.IsAdOrFiller && !s.IsOfficialOnly
}

// Cut is a scheduled playback clip in the Edit Decision List (EDL).
type Cut struct {
	CasterID        string  `json:"caster_id"`
	TimelineIn      int64   `json:"timeline_in_ms"`
	TimelineOut     int64   `json:"timeline_out_ms"`
	SourceIn        int64   `json:"source_in_ms"`
	SourceOut       int64   `json:"source_out_ms"`
	AudioLeadInMs   int64   `json:"audio_lead_in_ms,omitempty"`   // J-Cut: audio enters earlier than video cut (+ms)
	AudioTrailOutMs int64   `json:"audio_trail_out_ms,omitempty"` // L-Cut: audio trails past video cut (+ms)
	Score           float64 `json:"score"`
	Reason          string  `json:"reason,omitempty"`
}

// GameEnergyCurve stores an objective [0, 1] match excitement time series sampled at StepMs intervals.
// Used by the MPC director to separate genuine teamfight climaxes from unmotivated loud chatter.
type GameEnergyCurve struct {
	OriginMs int64     `json:"origin_ms"`
	StepMs   int64     `json:"step_ms"`
	Values   []float64 `json:"values"`
}

// Plan is the ordered, non-overlapping sequence of Cuts generated for a buffer window or offline match.
type Plan struct {
	WindowStartMs int64 `json:"window_start_ms"`
	WindowEndMs   int64 `json:"window_end_ms"`
	Cuts          []Cut `json:"cuts"`
}

// CasterProfile carries per-caster scheduling weights into the director.
type CasterProfile struct {
	CasterID         string
	PreferenceWeight float64
	QualityFactor    float64
	IsOfficial       bool // Official broadcast feed used for cold-spot fallback, not competing as a co-streamer
	Pinned           bool
	Muted            bool
}

// Scheduler produces an EDL Plan from aligned multi-caster segments.
type Scheduler interface {
	Schedule(profiles []CasterProfile, segments []Segment, windowStartMs, windowEndMs int64) (Plan, error)
}
