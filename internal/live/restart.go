package live

import "github.com/azurenigmas/intercut/internal/media"

// RequestRefresh invalidates queued UI callbacks immediately. Only the desktop
// output owner may acknowledge it, after detaching the old audio reader.
func (s *Session) RequestRefresh() {
	s.presentMu.Lock()
	defer s.presentMu.Unlock()
	s.requestRefreshLocked()
}

func (s *Session) requestRefreshLocked() {
	s.generation.Add(1)
	// Freeze progress at the last block already delivered to this reader.
	s.heard.Store(s.heardUpper())
}

func (s *Session) Generation() uint64 { return s.generation.Load() }

func (s *Session) refreshRetired() {
	s.presentMu.Lock()
	defer s.presentMu.Unlock()
	for _, sc := range s.scenes {
		if sc.slot != nil && sc.slot.source.retired.Load() {
			s.requestRefreshLocked()
			return
		}
	}
}

// RestartOutput synchronizes with the sole PCM producer. Never call on the UI thread.
func (s *Session) RestartOutput() (int64, bool) {
	done := make(chan struct{})
	select {
	case <-s.ctx.Done():
		return 0, false
	case s.restart <- done:
	}
	<-done
	return s.heard.Load(), true
}

func (p *programme) resetOutput() {
	p.session.lastPresent.Store(0)
	p.session.pressureUntil.Store(0)
	s := p.session
	// The heard boundary is sampled under presentMu so a concurrent
	// generation-checked picture progress update is either fully included
	// in the old generation or rejected after the reset.
	s.presentMu.Lock()
	at := min(s.heard.Load(), p.emitted)
	s.heard.Store(at)
	s.emittedTo.Store(at)
	for _, sc := range s.scenes {
		if sc.slot != nil && sc.slot.stopVideo != nil {
			sc.slot.stopVideo()
		}
	}
	for _, v := range []*slot{s.studio.main, s.studio.next} {
		if v != nil && v.stopVideo != nil {
			v.stopVideo()
		}
	}
	s.studio = pictureStudio{}
	s.scenes = nil
	s.presentMu.Unlock()
	s.ready.Store(false)
	s.renderedTo.Store(at)
	s.applied.Store(0)
	p.cancelNext()
	if p.active != nil {
		p.active.stop()
	}
	for _, r := range p.retiring {
		r.slot.stop()
	}
	// A concurrent decoder may take the last block during content revocation.
drain:
	for {
		select {
		case _, ok := <-s.pcm:
			if !ok {
				break drain
			}
		default:
			break drain
		}
	}
	if s.replay != nil {
		s.replay.pcm.Truncate(at)
		s.replay.truncateVisual(at)
	}
	// Freeze the old generation's audio table at the heard boundary and open
	// a new output epoch and continuity. Already heard history stays valid.
	s.audioInit().reset(at)
	s.telemetryMu.Lock()
	s.activeSource = ""
	s.audioLevel = 0
	s.meterReady = false
	s.preview = nil
	for len(s.committed) > 0 && s.committed[len(s.committed)-1].Start >= at/48 {
		s.committed = s.committed[:len(s.committed)-1]
	}
	s.telemetryMu.Unlock()
	cfg := media.DefaultLookaheadMasterConfig()
	cfg.TargetLUFS = s.opts.Settings.TargetLUFS
	cfg.TruePeakDB = s.opts.Settings.TruePeakDB
	// Drop a request that was queued before this reset so it can never be
	// replayed against the new output generation. Replacing the programme
	// below clears p.skip and p.focusCaster.
	s.skipDone.Store(s.skipReq.Load())
	*p = programme{session: s, emitted: at, rendered: at, lastCut: at, missing: p.missing, master: media.NewLiveMaster(cfg, playbackBudget(s.playbackDelay()))}
	s.event("output_reset", "heard_samples", at)
}
