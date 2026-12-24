// Package sfx plays Intercut's short interface sound effects.
//
// The sounds are tiny PCM WAV cues played through MyGo's audio mixer. Nothing
// decodes or opens the audio device until an allowed cue plays, so startup and
// restored preferences never touch audio hardware. Callers gate cues on mute,
// silent modes and tests; tests can inject a fake Player.
package sfx

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
)

// Kind names one short interface cue.
type Kind string

const (
	Tick    Kind = "tick"
	Confirm Kind = "confirm"
	Fold    Kind = "fold"
)

// Player plays one cue. It reports whether the cue was actually emitted.
type Player interface {
	Play(Kind) bool
}

// Gate decides whether interface sound may sound right now: the user's
// preference and every mute/silent condition, including live programme audio.
type Gate struct {
	Enabled func() bool
	Muted   func() bool
}

// Controller throttles and dispatches interface cues.
type Controller struct {
	mu      sync.Mutex
	gate    Gate
	player  Player
	last    time.Time
	minGap  time.Duration
	now     func() time.Time
	testing func() bool
}

// New returns a controller for gate with the real MyGo audio player. In tests
// the real player stays silent until SetPlayer injects a fake.
func New(gate Gate) *Controller {
	return &Controller{
		gate:    gate,
		player:  mygoPlayer{},
		minGap:  55 * time.Millisecond,
		now:     time.Now,
		testing: testing.Testing,
	}
}

// SetPlayer replaces the cue player (tests inject a fake here).
func (c *Controller) SetPlayer(p Player) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.player = p
	c.mu.Unlock()
}

// Play emits k when the preference permits it, every mute/silent gate is
// clear, and the throttle window has passed.
func (c *Controller) Play(k Kind) bool {
	if c == nil {
		return false
	}
	if k != Tick && k != Confirm && k != Fold {
		return false
	}
	if c.gate.Enabled != nil && !c.gate.Enabled() {
		return false
	}
	if c.gate.Muted != nil && c.gate.Muted() {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.player == nil {
		return false
	}
	if c.minGap > 0 && !c.last.IsZero() && c.now().Sub(c.last) < c.minGap {
		return false
	}
	if c.testing != nil && c.testing() {
		if _, real := c.player.(mygoPlayer); real {
			return false
		}
	}
	if !c.player.Play(k) {
		return false
	}
	c.last = c.now()
	return true
}

// mygoPlayer decodes embedded WAV data once per cue and plays it through
// MyGo's audio mixer, which opens the system output only when a voice starts.
type mygoPlayer struct{}

var decoded sync.Map // Kind -> *audio.Sound

func (mygoPlayer) Play(k Kind) bool {
	data := asset(k)
	if len(data) == 0 {
		return false
	}
	if v, ok := decoded.Load(k); ok {
		if s, ok := v.(*audio.Sound); ok {
			s.Play()
			return true
		}
		return false
	}
	sound, err := audio.DecodeSound(data)
	if err != nil {
		return false
	}
	decoded.Store(k, sound)
	sound.Play()
	return true
}
