package live

import (
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/media"
)

var qualityLevels = [...]string{"low", "medium", "high"}

func qualityIndex(q string) int {
	for i, v := range qualityLevels {
		if q == v {
			return i
		}
	}
	return 2
}
func (s *Session) SetQuality(q string) {
	s.automatic.Store(q == "" || q == "auto")
	s.quality.Store(int32(qualityIndex(q)))
}
func (s *Session) target(c config.Caster) int {
	if c.Quality != "" {
		return qualityIndex(c.Quality)
	}
	return int(s.quality.Load())
}
func priority(c config.Caster, active, next string) int {
	n := 0
	if c.ID == active || c.ID == next || c.IsOfficial {
		n++
	}
	if c.Quality != "" {
		n += 2
	}
	return n
}

// Only one extra network reader may be active. Keep the serving ring and
// decoder alive until the replacement covers the requested programme time.
func (s *Session) manageQuality() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	stable := time.Now()
	var old, warm *source
	var started, hold time.Time
	var desired int
	misses := 0
	retry := map[string]time.Time{}
	reduced := map[string]bool{}
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-tick.C:
			s.expireContent(now)
			list := s.snapshot()
			// Room IDs can change indefinitely during a session.
			s.mu.RLock()
			for id, until := range retry {
				if s.sources[id] == nil || !now.Before(until) {
					delete(retry, id)
				}
			}
			for id := range reduced {
				if s.sources[id] == nil {
					delete(reduced, id)
				}
			}
			s.mu.RUnlock()
			if warm != nil {
				delay := s.playbackDelay()
				invalid := warm.retired.Load() || old.admission.Load() == nil || old.retired.Load() || s.target(old.meta()) != desired || now.Sub(started) > time.Duration(delay+40)*time.Second
				ready := false
				if delay == 0 {
					t, _ := liveEdge(warm)
					ready = t != nil && warm.admission.Load() != nil
				} else {
					ready = usable(warm, warm.track.Load(), s.elapsed(media.LiveRate)-int64(delay)*media.LiveRate)
				}
				if b, ok := warm.ring.Bounds(); !ok || now.Sub(b.Arrival) > 1500*time.Millisecond || warm.transportFailed.Load() {
					ready = false
				}
				if !invalid && !ready {
					continue
				}
				s.mu.Lock()
				id := old.profile.ID
				if !invalid && s.warming.Load() == warm && old.admission.Load() != nil && warm.admission.Load() != nil && s.sources[id] == old && s.target(old.meta()) == desired {
					pref := old.meta()
					warm.pref.Store(&pref)
					s.sources[id] = warm
					old.superseded.Store(true)
					prev, next := old, warm
					next.previous.Store(prev)
					time.AfterFunc(8*time.Second, func() { prev.cancel(); next.previous.CompareAndSwap(prev, nil) })
					reduced[id] = warm.level < desired
					s.event("quality", "source", id, "level", qualityLevels[warm.level])
					hold = now.Add(10 * time.Second)
				} else {
					warm.cancel()
					retry[id] = now.Add(30 * time.Second)
				}
				s.warming.Store(nil)
				s.mu.Unlock()
				warm = nil
				old = nil
				stable = now
				continue
			}
			if now.Before(hold) {
				continue
			}
			s.telemetryMu.RLock()
			active, next := s.activeSource, ""
			if len(s.preview) > 0 {
				next = s.preview[0].Source
			}
			s.telemetryMu.RUnlock()
			stressed := s.elapsed(1000) < s.pressureUntil.Load()
			var lower, restore *source
			for _, src := range list {
				c := src.meta()
				if src.admission.Load() == nil {
					// No parallel quality reader in solo isolation. A manual
					// change replaces the one reader and rechecks its content.
					if c.RoomID != "" && src.level != s.target(c) && (!s.automatic.Load() || c.Quality != "") {
						s.mu.Lock()
						if s.sources[c.ID] == src && src.admission.Load() == nil {
							s.stopSourceLocked(src)
							s.sources[c.ID] = s.startSourceLocked(c, s.target(c))
						}
						s.mu.Unlock()
						s.refreshRetired()
					}
					continue
				}
				if c.RoomID == "" || now.Before(retry[c.ID]) {
					continue
				}
				b, ok := src.ring.Bounds()
				if ok && !b.Sealed && (now.Sub(b.Arrival) > 1500*time.Millisecond || b.CapacityLimited && src.level > 0) {
					stressed = true
				}
				target := s.target(c)
				if target < src.level || target > src.level && !reduced[c.ID] && (!s.automatic.Load() || c.Quality != "") {
					old = src
					desired = target
					break
				}
				if src.level > 0 && (lower == nil || priority(c, active, next) < priority(lower.meta(), active, next)) {
					lower = src
				}
				if src.level < target && (restore == nil || priority(c, active, next) > priority(restore.meta(), active, next)) {
					restore = src
				}
			}
			if stressed {
				stable = now
				misses++
			} else {
				misses = 0
			}
			level := desired
			if old == nil {
				if misses >= 2 && lower != nil {
					old = lower
					level = old.level - 1
					misses = 0
				} else if restore != nil && now.Sub(stable) >= 60*time.Second {
					old = restore
					level = old.level + 1
				} else {
					continue
				}
				desired = s.target(old.meta())
			}
			s.mu.Lock()
			if s.sources[old.profile.ID] != old || old.admission.Load() == nil || s.ctx.Err() != nil {
				old = nil
				s.mu.Unlock()
				continue
			}
			warm = s.startSourceLocked(old.meta(), level)
			started = now
			s.warming.Store(warm)
			s.mu.Unlock()
		}
	}
}
