package live

import (
	"image"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/pip"
)

type cameraTracker struct {
	tracker pip.Tracker
	sample  ingest.Frame
	pending chan image.Rectangle
	hint    config.CameraCrop
}

func cameraTime(pts int64) time.Duration {
	return time.Duration(pts/ingest.Clock)*time.Second + time.Duration(pts%ingest.Clock)*time.Second/ingest.Clock
}

// Inference never waits on the presentation thread. There is at most one
// outstanding sample per active slot; no queue accumulates on a slow CPU.
func (c *cameraTracker) update(s *Session, f ingest.Frame, configured *config.CameraCrop) image.Rectangle {
	var hint config.CameraCrop
	if configured != nil && configured.Valid() {
		hint = *configured
	}
	if prev := c.sample.Image; prev != nil && (hint != c.hint || f.PTS < c.sample.PTS || prev.Width != f.Image.Width || prev.Height != f.Image.Height) {
		*c = cameraTracker{}
	}
	select {
	case r := <-c.pending:
		c.tracker.Observe(c.sample.Image, cameraTime(c.sample.PTS), r)
		c.pending = nil
	default:
	}
	at := cameraTime(f.PTS)
	if c.pending == nil && (c.sample.Image == nil || at-cameraTime(c.sample.PTS) >= pip.Interval) && s.ctx.Err() == nil {
		done := make(chan image.Rectangle, 1)
		c.pending, c.sample, c.hint = done, f, hint
		s.workers.Go(func() { done <- pip.Locate(f.Image, hint) })
	}
	return c.tracker.Panel(f.Image, at)
}
