package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/azurenigmas/intercut/internal/platform"
)

// Preference is relative to the other commentators in a group or programme.
type Preference string

const (
	Less   Preference = "less"
	Normal Preference = ""
	More   Preference = "more"
)

func (p Preference) Weight() float64 {
	switch p {
	case Less:
		return .5
	case More:
		return 2
	default:
		return 1
	}
}

// VisualMode selects how streams are composited.
type VisualMode string

const (
	ModeSwitch VisualMode = "switch" // V1: cut directly to active caster stream
	ModePiP    VisualMode = "pip"    // V2: official main feed + caster camera overlay
)

// Caster stores user preferences and source metadata for one co-streamer.
type Caster struct {
	Quality    string        `json:"quality,omitempty"`
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Platform   platform.Kind `json:"platform"`
	RoomID     string        `json:"room_id,omitempty"`
	URL        string        `json:"url,omitempty"`
	SamplePath string        `json:"sample_path,omitempty"` // For Stage 0 offline validation
	Preference Preference    `json:"preference,omitempty"`
	Enabled    bool          `json:"enabled"`
	IsOfficial bool          `json:"is_official,omitempty"` // Official broadcast feed used as acoustic reference & cold-spot fallback
	Pinned     bool          `json:"pinned,omitempty"`
	Muted      bool          `json:"muted,omitempty"`
	Camera     *CameraCrop   `json:"camera,omitempty"`
}

// CameraCrop locates a caster's camera in their own video in normalized units.
// A missing crop means the caster has no camera view.
type CameraCrop struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (c CameraCrop) Valid() bool {
	return c.X >= 0 && c.Y >= 0 && c.Width > 0 && c.Height > 0 && c.X+c.Width <= 1 && c.Y+c.Height <= 1
}

func InputKey(in platform.Input) string {
	if room := in.Room; room.RoomID != "" {
		return string(room.Platform) + ":" + room.RoomID
	}
	return fmt.Sprintf("direct:%x", sha256.Sum256([]byte(in.Address)))
}

func (c Caster) Key() string {
	if c.Platform != "" && c.RoomID != "" {
		return string(c.Platform) + ":" + c.RoomID
	}
	raw := c.URL
	if raw == "" {
		raw = c.SamplePath
	}
	if room, err := platform.ParseRoom(raw); err == nil {
		return InputKey(platform.Input{Room: room})
	}
	if raw == "" {
		return c.ID
	}
	if c.URL == "" {
		if abs, err := filepath.Abs(raw); err == nil {
			raw = abs
		}
	}
	return InputKey(platform.Input{Address: raw})
}

// UnmarshalJSON accepts legacy numeric weights without writing them back.
func (c *Caster) UnmarshalJSON(data []byte) error {
	type plain Caster
	var v struct {
		plain
		Weight float64 `json:"preference_weight"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*c = Caster(v.plain)
	switch c.Preference {
	case Less, More:
	case Normal:
		if v.Weight > 0 && v.Weight < .75 {
			c.Preference = Less
		} else if v.Weight > 1.5 {
			c.Preference = More
		}
	default:
		c.Preference = Normal
	}
	return nil
}

// Settings holds global playback, buffer, and audio normalization parameters.
type Settings struct {
	Quality       string     `json:"quality,omitempty"`
	HideCutFlash  bool       `json:"hide_cut_flash,omitempty"`
	GameTrack     string     `json:"game_track"`     // e.g. "kpl"
	VisualMode    VisualMode `json:"visual_mode"`    // "switch" (V1) or "pip" (V2)
	BufferSeconds int        `json:"buffer_seconds"` // Lookahead buffer pool, default 60
	TargetLUFS    float64    `json:"target_lufs"`    // Integrated loudness target, default -14.0
	TruePeakDB    float64    `json:"true_peak_db"`   // Limiter ceiling, default -1.0
	OutputHeight  int        `json:"output_height"`  // Default 1080
	OutputFPS     int        `json:"output_fps"`     // Default 60
	MaxTurnSec    float64    `json:"max_turn_sec"`   // Soft cap per caster turn before yielding
}

// Group references library entries by normalized room key, in display order.
type Group struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Preferences map[string]Preference `json:"preferences,omitempty"`
	Members     []string              `json:"members"`
}

type InterfaceSettings struct {
	Appearance   int     `json:"appearance,omitempty"`
	Accent       int     `json:"accent"`
	FontSize     float32 `json:"font_size"`
	ClipboardOff bool    `json:"clipboard_off,omitempty"`
	Diagnostics  bool    `json:"diagnostics,omitempty"`
	HideDock     bool    `json:"hide_dock,omitempty"`
	SoundOff     bool    `json:"sound_off,omitempty"`
}

// Workspace is the root persisted JSON configuration.
type Workspace struct {
	AccountIntroSeen bool               `json:"account_intro_seen,omitempty"`
	GuideVersion     int                `json:"guide_version,omitempty"`
	Unfavorited      []string           `json:"unfavorited,omitempty"`
	HiddenPresets    []string           `json:"hidden_presets,omitempty"`
	Library          []Caster           `json:"library,omitempty"`
	Groups           []Group            `json:"groups,omitempty"`
	Interface        *InterfaceSettings `json:"interface,omitempty"`
	Version          int                `json:"version"`
	Settings         Settings           `json:"settings"`
	Casters          []Caster           `json:"casters"`
}

// Default returns sane defaults tuned for KPL co-stream intercutting.
func Default() Workspace {
	return Workspace{
		Version: 1,
		Settings: Settings{
			GameTrack:     "kpl",
			VisualMode:    ModeSwitch,
			BufferSeconds: 60,
			TargetLUFS:    -14.0,
			TruePeakDB:    -1.0,
			OutputHeight:  1080,
			OutputFPS:     60,
			MaxTurnSec:    14.0,
		},
		Casters: []Caster{},
	}
}

// Normalize fills missing optional fields with safe defaults.
func (w *Workspace) Normalize() {
	def := Default()
	if w.Version <= 0 {
		w.Version = def.Version
	}
	if w.Settings.GameTrack == "" {
		w.Settings.GameTrack = def.Settings.GameTrack
	}
	if w.Settings.VisualMode == "" {
		w.Settings.VisualMode = def.Settings.VisualMode
	}
	if w.Settings.BufferSeconds <= 0 {
		w.Settings.BufferSeconds = def.Settings.BufferSeconds
	}
	if w.Settings.TargetLUFS == 0 {
		w.Settings.TargetLUFS = def.Settings.TargetLUFS
	}
	if w.Settings.TruePeakDB == 0 {
		w.Settings.TruePeakDB = def.Settings.TruePeakDB
	}
	if w.Settings.OutputHeight <= 0 {
		w.Settings.OutputHeight = def.Settings.OutputHeight
	}
	if w.Settings.OutputFPS <= 0 {
		w.Settings.OutputFPS = def.Settings.OutputFPS
	}
	if w.Settings.MaxTurnSec <= 0 {
		w.Settings.MaxTurnSec = def.Settings.MaxTurnSec
	}
}

// Migrate library defaults once, before the UI merges the current roster.
func (w *Workspace) migratePreferences() {
	legacy := map[string]Preference{}
	for i, c := range w.Library {
		if c.Preference != Normal {
			legacy[c.Key()] = c.Preference
			w.Library[i].Preference = Normal
		}
	}
	for i, g := range w.Groups {
		if g.Preferences != nil {
			continue
		}
		for _, key := range g.Members {
			if p := legacy[key]; p != Normal {
				if w.Groups[i].Preferences == nil {
					w.Groups[i].Preferences = map[string]Preference{}
				}
				w.Groups[i].Preferences[key] = p
			}
		}
	}
}

// Load reads a Workspace JSON file. If the file does not exist, Default() is returned.
func Load(path string) (Workspace, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Workspace{}, err
	}
	var w Workspace
	if err := json.Unmarshal(b, &w); err != nil {
		return Workspace{}, err
	}
	w.Normalize()
	w.migratePreferences()
	return w, nil
}

// Save writes a Workspace atomically to path.
func Save(path string, w Workspace) error {
	w.Normalize()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
