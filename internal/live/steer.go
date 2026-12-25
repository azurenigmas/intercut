package live

import (
	"time"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

// SkipAck is the synchronous answer to RequestSkipCurrent. Accepted means the
// request was recorded for the programme goroutine; it does not promise a cut.
type SkipAck struct {
	Accepted bool
	Reason   string // 不成功时的中文原因（供通知直接显示）
}

// FocusLease identifies one held runtime focus. Token 0 means none.
type FocusLease struct {
	Token  uint64
	Caster string
}

// skipIntent is the programme-side record of one accepted skip request. It is
// consumed by the first successful splice, expires after steerSkipWindow, and
// is dropped when the on-air source changes or the output resets.
type skipIntent struct {
	source  string // source on air when the request was issued
	issued  int64  // p.rendered (48 kHz programme samples)
	expires int64  // issued + steerSkipWindow
}

const steerSkipWindow = 8 * media.LiveRate

// steerFocusMax is only a UI fallback; the backend never expires a lease on
// wall-clock time.
const steerFocusMax = 30 * time.Second

// RequestSkipCurrent records one request to leave the current speaker at the
// next legal sentence end. Every check is read-only: atomics plus one short
// roster read before the leaf focus lock.
func (s *Session) RequestSkipCurrent() SkipAck {
	if s.ctx.Err() != nil {
		return SkipAck{Reason: "会话未运行"}
	}
	if !s.Ready() || s.AppliedDelay() <= 0 {
		return SkipAck{Reason: "当前不是多路延迟导播"}
	}
	s.mu.RLock()
	pinned := false
	for _, c := range s.roster {
		if c.Pinned {
			pinned = true
			break
		}
	}
	s.mu.RUnlock()
	if pinned {
		return SkipAck{Reason: "已固定主播，请先取消置顶"}
	}
	s.focusMu.Lock()
	focusing := s.focusCaster != ""
	s.focusMu.Unlock()
	if focusing {
		return SkipAck{Reason: "临时聚焦中"}
	}
	s.skipReq.Add(1)
	return SkipAck{Accepted: true}
}

// SetTempFocus holds a runtime-only focus on one caster. It never writes the
// configuration, the roster or the workspace, and returns the zero lease when
// asked for nobody or when the session is no longer running.
func (s *Session) SetTempFocus(casterID string) FocusLease {
	if casterID == "" || s.ctx.Err() != nil {
		return FocusLease{}
	}
	s.focusMu.Lock()
	defer s.focusMu.Unlock()
	s.focusToken++
	s.focusCaster = casterID
	return FocusLease{Token: s.focusToken, Caster: casterID}
}

// ReleaseTempFocus returns the MPC planner. An older lease never releases a
// newer one.
func (s *Session) ReleaseTempFocus(l FocusLease) {
	if l.Token == 0 {
		return
	}
	s.focusMu.Lock()
	if s.focusToken == l.Token {
		s.focusCaster = ""
	}
	s.focusMu.Unlock()
}

// HeardSample returns the current valid heard upper bound in programme
// samples. Callers outside the diagnostics loop use it for small age
// calculations only.
func (s *Session) HeardSample() int64 { return s.heardUpper() }

// syncSteering moves accepted UI requests into programme state. Only the
// programme goroutine calls it, once per tick before prepare.
func (p *programme) syncSteering() {
	s := p.session
	if req := s.skipReq.Load(); req != s.skipDone.Load() {
		s.skipDone.Store(req)
		if p.delay > 0 && p.active != nil {
			s.focusMu.Lock()
			focusing := s.focusCaster != ""
			s.focusMu.Unlock()
			if !focusing {
				p.skip = &skipIntent{source: p.active.source.profile.ID, issued: p.rendered, expires: p.rendered + steerSkipWindow}
			}
		}
	}
	s.focusMu.Lock()
	p.focusCaster = s.focusCaster
	s.focusMu.Unlock()
	// A request lives only while the same source is on air in the delayed
	// programme. The clock guard also covers a dropLookahead rewind, and
	// leaving the director clears it as well.
	if p.skip != nil && (p.active == nil || p.active.source.profile.ID != p.skip.source ||
		p.delay == 0 || p.rendered > p.skip.expires || p.rendered < p.skip.issued) {
		p.skip = nil
	}
}

// skipPath returns the earliest legal first hop to a different speaker among
// the scheduler's turns. It calls firstRelay exactly as relayPath does for a
// first hop, so dwell, return cooldown, sentence coverage, relaySeam, clock
// stability, content candidacy and usable() checks are unchanged.
func (p *programme) skipPath(c cutPolicy, turns []director.LiveTurn,
	sources map[string]*source, tracks map[string]*tracking,
	segments []director.Segment, start, end int64) (*transition, director.LiveTurn, bool) {
	if p.skip == nil || p.active == nil || p.skip.source != p.active.source.profile.ID {
		return nil, director.LiveTurn{}, false
	}
	active := p.active.source.profile.ID
	var best *transition
	var chosen director.LiveTurn
	for _, to := range turns {
		if to.CasterID == active {
			continue
		}
		if to.StartMs*48 <= p.skip.issued {
			continue
		}
		src, in := sources[to.CasterID], tracks[to.CasterID]
		if src == nil || in == nil || !relayClock(in) {
			continue
		}
		n := p.firstRelay(c, to, src, in, segments, start, end)
		if n == nil {
			continue
		}
		if best == nil || n.videoAt < best.videoAt || (n.videoAt == best.videoAt && to.StartMs < chosen.StartMs) {
			best, chosen = n, to
		}
	}
	if best == nil {
		return nil, director.LiveTurn{}, false
	}
	return best, chosen, true
}
