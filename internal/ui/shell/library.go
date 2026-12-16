package shell

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo/ui"
)

func findSource(list []config.Caster, key string) (config.Caster, bool) {
	for _, v := range list {
		if casterKey(v) == key {
			return v, true
		}
	}
	return config.Caster{}, false
}

// Keep room metadata separate from group and programme preferences.
// Library and groups are copy-on-write, so a failed Save cannot mutate the previous snapshot.
func syncLibrary(ws *config.Workspace) {
	entries := make([]config.Caster, 0, len(ws.Library))
	index := map[string]int{}
	for _, list := range [][]config.Caster{ws.Library, ws.Casters} {
		for _, v := range list {
			if v.URL == "" && v.SamplePath == "" {
				continue
			}
			if room, err := platform.ParseRoom(v.URL); err == nil {
				v.Platform, v.RoomID, v.URL = room.Platform, room.RoomID, room.CanonicalURL
				if v.Name == "" {
					v.Name = platformName(room.Platform) + " " + room.RoomID
				}
			}
			key := casterKey(v)
			if v.ID == "" {
				v.ID = key
			}
			if v.Name == "" {
				v.Name = v.ID
			}
			v.Preference = config.Normal
			v.Quality = "" // Overrides belong only to this programme.
			if i, ok := index[key]; ok {
				entries[i] = v
			} else {
				index[key] = len(entries)
				entries = append(entries, v)
			}
		}
	}
	ws.Library = entries
}

func (st *State) SetRoster(roster []Preset) {
	st.Roster = roster
	st.rooms = nil
}

func (st *State) systemRooms() []config.Caster {
	// Read-only between roster replacements. Workspace edits copy individual entries.
	if st.rooms != nil {
		return st.rooms
	}
	out := make([]config.Caster, 0, len(st.Roster))
	for _, e := range st.Roster {
		if e.URL == "" {
			continue
		}
		c := casterForInput(e.input)
		c.Name, c.IsOfficial = e.Name, e.Official
		out = append(out, c)
	}
	st.rooms = out
	return out
}

// Only explicit actions copy presets into the workspace.
func (st *State) saveRooms(keys []string, join bool) error {
	if join && ui.Untrack(st.nonMatchOnly) {
		return nil
	}
	ws := st.Workspace.Peek()
	ws.Library = slices.Clone(ws.Library)
	ws.Unfavorited = slices.Clone(ws.Unfavorited)
	ws.Casters = slices.Clone(ws.Casters)
	system := st.systemRooms()
	for _, key := range keys {
		c, ok := findSource(ws.Library, key)
		if !ok {
			c, ok = findSource(system, key)
			if !ok {
				return errors.New("未找到该直播间")
			}
			ws.Library = append(ws.Library, c)
			if join && !slices.Contains(ws.Unfavorited, key) {
				ws.Unfavorited = append(ws.Unfavorited, key)
			}
		}
		if !join {
			ws.Unfavorited = slices.DeleteFunc(ws.Unfavorited, func(k string) bool { return k == key })
		}
		if join {
			if _, exists := findSource(ws.Casters, key); !exists {
				c.Enabled, c.Muted = true, false
				ws.Casters = append(ws.Casters, c)
			}
		}
	}
	return st.storeWorkspace(ws)
}

func (st *State) editRoom(key string, edit func(*config.Caster)) error {
	ws := st.Workspace.Peek()
	ws.Library = slices.Clone(ws.Library)
	ws.Casters = slices.Clone(ws.Casters)
	for _, list := range [][]config.Caster{ws.Library, ws.Casters} {
		for i := range list {
			if casterKey(list[i]) == key {
				edit(&list[i])
			}
		}
	}
	return st.storeWorkspace(ws)
}
func (st *State) forgetRoom(key string) error {
	ws := st.Workspace.Peek()
	match := func(v config.Caster) bool { return casterKey(v) == key }
	ws.Library = slices.DeleteFunc(slices.Clone(ws.Library), match)
	ws.Casters = slices.DeleteFunc(slices.Clone(ws.Casters), match)
	ws.Groups = slices.Clone(ws.Groups)
	for i, g := range ws.Groups {
		ws.Groups[i].Preferences = maps.Clone(g.Preferences)
		delete(ws.Groups[i].Preferences, key)
		ws.Groups[i].Members = slices.DeleteFunc(slices.Clone(g.Members), func(v string) bool { return v == key })
	}
	return st.storeWorkspace(ws)
}

// A legacy library entry is a favorite until explicitly unstarred.
// Keep profiles so groups and the on-air roster retain their stable keys.
func favorites(ws config.Workspace) []config.Caster {
	if len(ws.Unfavorited) == 0 {
		return ws.Library
	}
	hidden := make(map[string]bool, len(ws.Unfavorited))
	for _, key := range ws.Unfavorited {
		hidden[key] = true
	}
	return slices.DeleteFunc(slices.Clone(ws.Library), func(c config.Caster) bool { return hidden[casterKey(c)] })
}
func (st *State) unfavoriteRoom(key string) error {
	ws := st.Workspace.Peek()
	if slices.Contains(ws.Unfavorited, key) {
		return nil
	}
	ws.Unfavorited = append(slices.Clone(ws.Unfavorited), key)
	return st.storeWorkspace(ws)
}

func (st *State) importRooms(inputs []platform.Input, libraryOnly bool) (int, error) {
	if !libraryOnly {
		return st.add(inputs, nil)
	}
	ws := st.Workspace.Peek()
	ws.Library = slices.Clone(ws.Library)
	ws.Unfavorited = slices.Clone(ws.Unfavorited)
	system := st.systemRooms()
	added := 0
	for _, in := range inputs {
		key := inputKey(in)
		if _, ok := findSource(ws.Library, key); !ok {
			c, known := findSource(system, key)
			if !known {
				c = casterForInput(in)
			}
			ws.Library = append(ws.Library, c)
		} else if !slices.Contains(ws.Unfavorited, key) {
			continue
		}
		ws.Unfavorited = slices.DeleteFunc(ws.Unfavorited, func(k string) bool { return k == key })
		added++
	}
	if added == 0 {
		return 0, nil
	}
	if err := st.storeWorkspace(ws); err != nil {
		return 0, err
	}
	return added, nil
}

func (st *State) restoreGroup(g config.Group, index int) error {
	ws := st.Workspace.Peek()
	for _, other := range ws.Groups {
		if other.ID == g.ID {
			return nil
		}
		if strings.EqualFold(other.Name, g.Name) {
			return errors.New("组名已存在")
		}
	}
	ws.Groups = slices.Insert(slices.Clone(ws.Groups), min(index, len(ws.Groups)), g)
	return st.storeWorkspace(ws)
}
func (st *State) toggleRoom(key string) error {
	ws := st.Workspace.Peek()
	if v, ok := findSource(ws.Casters, key); ok {
		return st.removeCaster(v.ID)
	}
	return st.saveRooms([]string{key}, true)
}

func groupByID(ws config.Workspace, id string) config.Group {
	for _, g := range ws.Groups {
		if g.ID == id {
			return g
		}
	}
	return config.Group{}
}

func (st *State) setGroupPreference(id, key string, p config.Preference) error {
	ws := st.Workspace.Peek()
	i := slices.IndexFunc(ws.Groups, func(g config.Group) bool { return g.ID == id })
	if i < 0 || !slices.Contains(ws.Groups[i].Members, key) {
		return nil
	}
	ws.Groups = slices.Clone(ws.Groups)
	prefs := maps.Clone(ws.Groups[i].Preferences)
	if p == config.Normal {
		delete(prefs, key)
	} else {
		if prefs == nil {
			prefs = make(map[string]config.Preference)
		}
		prefs[key] = p
	}
	ws.Groups[i].Preferences = prefs
	return st.storeWorkspace(ws)
}

func (st *State) putGroup(g config.Group) error {
	g.Name = strings.TrimSpace(g.Name)
	ws := st.Workspace.Peek()
	if g.Name == "" {
		if g.ID != "" {
			return errors.New("请输入组名")
		}
		taken := make(map[string]bool, len(ws.Groups))
		for _, v := range ws.Groups {
			taken[strings.TrimSpace(v.Name)] = true
		}
		for n := 1; ; n++ {
			g.Name = fmt.Sprintf("主播组 %d", n)
			if !taken[g.Name] {
				break
			}
		}
	}
	if g.ID == "" {
		g.ID = rand.Text()
	}
	ws.Groups = slices.Clone(ws.Groups)
	idx := -1
	for i, v := range ws.Groups {
		if g.ID == v.ID {
			idx = i
		} else if strings.EqualFold(v.Name, g.Name) {
			return errors.New("组名已存在")
		}
	}
	ws.Library = slices.Clone(ws.Library)
	system := st.systemRooms()
	members := []string{}
	for _, key := range g.Members {
		if _, ok := findSource(ws.Library, key); !ok {
			if c, found := findSource(system, key); found {
				ws.Library = append(ws.Library, c)
			} else {
				continue
			}
		}
		if !slices.Contains(members, key) {
			members = append(members, key)
		}
	}
	if idx < 0 && len(members) == 0 {
		return errors.New("请先勾选主播")
	}
	g.Members = members
	g.Preferences = maps.Clone(g.Preferences)
	maps.DeleteFunc(g.Preferences, func(k string, p config.Preference) bool { return !slices.Contains(members, k) || p == config.Normal })
	if idx < 0 {
		ws.Groups = append(ws.Groups, g)
	} else {
		ws.Groups[idx] = g
	}
	return st.storeWorkspace(ws)
}
func (st *State) deleteGroup(id string) error {
	ws := st.Workspace.Peek()
	ws.Groups = slices.DeleteFunc(slices.Clone(ws.Groups), func(v config.Group) bool { return v.ID == id })
	return st.storeWorkspace(ws)
}
func (st *State) useGroup(id string) error {
	g := groupByID(st.Workspace.Peek(), id)
	return st.replaceRoster(g, g.Members)
}
func (st *State) replaceRoster(group config.Group, keys []string) error {
	ws := st.Workspace.Peek()
	var next []config.Caster
	for _, key := range keys {
		if v, ok := findSource(ws.Library, key); ok {
			if _, dup := findSource(next, key); dup {
				continue
			}
			v.Preference = group.Preferences[key]
			v.Enabled, v.Muted = true, false
			next = append(next, v)
		}
	}
	if len(next) == 0 {
		return errors.New("请先添加主播")
	}
	ws.Casters = next
	return st.storeWorkspace(ws)
}
