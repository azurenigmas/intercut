package shell

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo/ui"
)

// Presence results are shared across the preferences page, the director dock
// and the standby card pool for a minute, so one room is never polled by
// several mounted panels at once.
const presenceTTL = time.Minute

type presenceEntry struct {
	status  platform.Presence
	checked time.Time
	call    *presenceCall
}

type presenceCall struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	status  platform.Presence
}

type presenceHub struct {
	mu      sync.Mutex
	entries map[string]*presenceEntry
}

func newPresenceHub() *presenceHub {
	return &presenceHub{entries: make(map[string]*presenceEntry)}
}

func (h *presenceHub) entry(key string) *presenceEntry {
	e := h.entries[key]
	if e == nil {
		e = &presenceEntry{status: platform.Unknown}
		h.entries[key] = e
	}
	return e
}

// peek returns a fresh cached result without starting network work.
func (h *presenceHub) peek(key string) (platform.Presence, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entries[key]
	if e == nil || e.call != nil || e.checked.IsZero() || time.Since(e.checked) >= presenceTTL {
		return platform.Unknown, false
	}
	return e.status, true
}

// fetch returns the cached status when fresh, or joins/starts one shared
// check. Canceling every waiter cancels the underlying check.
func (h *presenceHub) fetch(ctx context.Context, check func(context.Context, platform.Source) platform.Presence, r platform.Source, force bool) platform.Presence {
	key := inputKey(platform.Input{Room: r})
	h.mu.Lock()
	e := h.entry(key)
	if !force && e.call == nil && !e.checked.IsZero() && time.Since(e.checked) < presenceTTL {
		st := e.status
		h.mu.Unlock()
		return st
	}
	if e.call == nil {
		callCtx, cancel := context.WithCancel(context.Background())
		call := &presenceCall{done: make(chan struct{}), cancel: cancel}
		e.call = call
		go func() {
			res := check(callCtx, r)
			h.mu.Lock()
			if callCtx.Err() == nil {
				e.status = res
				e.checked = time.Now()
			}
			if e.call == call {
				e.call = nil
			}
			call.status = res
			close(call.done)
			h.mu.Unlock()
			cancel()
		}()
	}
	call := e.call
	call.waiters++
	h.mu.Unlock()
	select {
	case <-call.done:
		h.mu.Lock()
		call.waiters--
		h.mu.Unlock()
		return call.status
	case <-ctx.Done():
		h.mu.Lock()
		call.waiters--
		if call.waiters == 0 && e.call == call {
			// A prompt reopen must not join a cancelled request that is
			// still unwinding in the platform resolver.
			e.call = nil
			call.cancel()
		}
		h.mu.Unlock()
		return platform.Unknown
	}
}

// The watcher belongs to the mounted page or drawer. No network work survives closing it.
type roomPresence struct {
	unchecked bool
	states    map[string]*ui.Signal[platform.Presence]
	refresh   *ui.Signal[int]
	hub       *presenceHub
}

func newRoomPresence() *roomPresence {
	return &roomPresence{states: make(map[string]*ui.Signal[platform.Presence]), refresh: ui.NewSignal(0)}
}

// Local files and direct media URLs do not have a platform presence endpoint.
func (v *roomPresence) status(c config.Caster) platform.Presence {
	if v.unchecked || c.RoomID == "" {
		return platform.Online
	}
	return v.presence(casterKey(c)).Get()
}

func (v *roomPresence) groupMembers(ws config.Workspace, id string) ([]string, bool) {
	var keys []string
	for _, key := range groupByID(ws, id).Members {
		c, ok := findSource(ws.Library, key)
		if !ok {
			continue
		}
		switch v.status(c) {
		case platform.Checking:
			return nil, true
		case platform.Online:
			keys = append(keys, key)
		}
	}
	return keys, false
}

func (v *roomPresence) presence(key string) *ui.Signal[platform.Presence] {
	if v.states[key] == nil {
		v.states[key] = ui.NewSignal(platform.Unknown)
	}
	return v.states[key]
}
func (v *roomPresence) watch(ctx context.Context, st *State, candidates func() []config.Caster) {
	if st.CheckRoom == nil {
		// The isolated walkthrough and UI fixtures run without a network service.
		v.unchecked = true
		return
	}
	c := ui.Current()
	check := st.CheckRoom
	hub := st.presence
	v.hub = hub
	rooms := ui.NewMemoFunc(func() []platform.Source {
		var result []platform.Source
		for _, e := range candidates() {
			if r, err := platform.ParseRoom(e.URL); err == nil {
				result = append(result, r)
			}
		}
		return result
	}, slices.Equal[[]platform.Source])
	last := v.refresh.Peek()
	var cancelPrev func()
	stop := func() {
		if cancelPrev != nil {
			cancelPrev()
			cancelPrev = nil
		}
	}
	ui.OnCleanup(stop)
	ui.WatchFunc(func() []platform.Source { v.refresh.Get(); return rooms.Get() }, func(list, _ []platform.Source) {
		stop()
		force := false
		if n := v.refresh.Peek(); n != last {
			force = true
			last = n
		}
		child, cancel := context.WithCancel(ctx)
		cancelPrev = cancel
		if len(list) == 0 {
			return
		}
		var pending []platform.Source
		fresh := map[string]bool{}
		for _, r := range list {
			key := inputKey(platform.Input{Room: r})
			p := v.presence(key)
			if !force {
				if cached, ok := hub.peek(key); ok {
					if p.Peek() != cached {
						p.Set(cached)
					}
					continue
				}
			}
			pending = append(pending, r)
			fresh[key] = force
			// Only a room never checked shows 检测中. Rechecks keep the last result
			// so rows do not drop out of the join list every minute.
			if p.Peek() == platform.Unknown {
				p.Set(platform.Checking)
			}
		}
		again := c.After(presenceTTL, func() { v.refresh.Update(func(n int) int { return n + 1 }) })
		ui.OnCleanup(again)
		list = pending
		if len(list) == 0 {
			return
		}
		queue := make(chan platform.Source, len(list))
		for _, r := range list {
			queue <- r
		}
		close(queue)
		for range min(3, len(list)) {
			go func() {
				for r := range queue {
					if child.Err() != nil {
						return
					}
					key := inputKey(platform.Input{Room: r})
					result := hub.fetch(child, check, r, fresh[key])
					if child.Err() != nil {
						return
					}
					c.Post(func() {
						if child.Err() != nil {
							return
						}
						v.presence(key).Set(result)
					})
				}
			}()
		}
	}, nil)
}
