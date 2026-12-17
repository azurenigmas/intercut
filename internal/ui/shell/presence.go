package shell

import (
	"context"
	"slices"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo/ui"
)

// The watcher belongs to the mounted page or drawer. No network work survives closing it.
type roomPresence struct {
	unchecked bool
	states    map[string]*ui.Signal[platform.Presence]
	refresh   *ui.Signal[int]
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
	rooms := ui.NewMemoFunc(func() []platform.Source {
		var result []platform.Source
		for _, e := range candidates() {
			if r, err := platform.ParseRoom(e.URL); err == nil {
				result = append(result, r)
			}
		}
		return result
	}, slices.Equal[[]platform.Source])
	checked := map[string]time.Time{}
	last := v.refresh.Peek()
	ui.WatchFunc(func() []platform.Source { v.refresh.Get(); return rooms.Get() }, func(list, _ []platform.Source) {
		if n := v.refresh.Peek(); n != last {
			clear(checked)
			last = n
		}
		child, cancel := context.WithCancel(ctx)
		ui.OnCleanup(cancel)
		if len(list) == 0 {
			return
		}
		var pending []platform.Source
		for _, r := range list {
			key := inputKey(platform.Input{Room: r})
			if time.Since(checked[key]) < time.Minute {
				continue
			}
			pending = append(pending, r)
			// Only a room never checked shows 检测中. Rechecks keep the last result
			// so rows do not drop out of the join list every minute.
			if p := v.presence(key); p.Peek() == platform.Unknown {
				p.Set(platform.Checking)
			}
		}
		list = pending
		again := c.After(time.Minute, func() { v.refresh.Update(func(n int) int { return n + 1 }) })
		ui.OnCleanup(again)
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
					result := check(child, r)
					if child.Err() != nil {
						return
					}
					c.Post(func() {
						if child.Err() != nil {
							return
						}
						key := inputKey(platform.Input{Room: r})
						checked[key] = time.Now()
						v.presence(key).Set(result)
					})
				}
			}()
		}
	}, nil)
}
