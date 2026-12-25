package shell

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo/ui"
)

//go:embed roster.example.json
var exampleRoster []byte

type Preset struct {
	Name     string        `json:"name"`
	Platform platform.Kind `json:"platform"`
	URL      string        `json:"url,omitempty"`
	Avatar   string        `json:"avatar,omitempty"`
	Official bool          `json:"official,omitempty"`

	input      platform.Input
	key        string
	bitmap     *ui.Bitmap
	avatarPath string
}

// Custom avatar files are decoded only when a row actually needs the picture,
// keeping startup and the Home first frame free of image decoding.
var avatarBitmaps sync.Map // path -> *ui.Bitmap (or nil)

func (e Preset) resolveAvatar() Preset {
	if e.bitmap != nil || e.avatarPath == "" {
		return e
	}
	if v, ok := avatarBitmaps.Load(e.avatarPath); ok {
		e.bitmap, _ = v.(*ui.Bitmap)
		return e
	}
	var bitmap *ui.Bitmap
	if data, err := os.ReadFile(e.avatarPath); err == nil {
		bitmap, _ = ui.DecodeBitmap(data)
	}
	avatarBitmaps.Store(e.avatarPath, bitmap)
	e.bitmap = bitmap
	return e
}

// LoadRoster reads the local preset list. Local entries take precedence over bundled rooms with the same key.
func LoadRoster(path string) ([]Preset, error) {
	if path == "" {
		return defaultRoster()
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return defaultRoster()
	}
	if err != nil {
		return nil, err
	}
	entries, err := parseRoster(path, data)
	if err != nil {
		return nil, err
	}
	defaults, err := bundledRoster()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.URL != "" {
			seen[e.key] = true
		}
	}
	for _, e := range defaults {
		if !seen[e.key] {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

var bundledRoster = sync.OnceValues(func() ([]Preset, error) { return parseRoster("", exampleRoster) })

func defaultRoster() ([]Preset, error) {
	entries, err := bundledRoster()
	return slices.Clone(entries), err
}

func parseRoster(path string, data []byte) ([]Preset, error) {
	var entries []Preset
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for i := range entries {
		e := &entries[i]
		e.key = fmt.Sprintf("preset:%d", i)
		if e.URL != "" {
			room, err := platform.ParseRoom(e.URL)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", e.Name, err)
			}
			e.Platform = room.Platform
			e.input.Room = room
			e.key = inputKey(e.input)
			if seen[e.key] {
				return nil, fmt.Errorf("主播库有重复房间：%s", room.CanonicalURL)
			}
			seen[e.key] = true
		}
		if e.Avatar != "" {
			pathname := e.Avatar
			if !filepath.IsAbs(pathname) {
				pathname = filepath.Join(filepath.Dir(path), pathname)
			}
			e.avatarPath = pathname
		}
	}
	return entries, nil
}

func inputKey(in platform.Input) string { return config.InputKey(in) }

func casterKey(c config.Caster) string { return c.Key() }

func casterForInput(in platform.Input) config.Caster {
	c := config.Caster{
		ID: inputKey(in), URL: in.Address, Enabled: true,
	}
	if room := in.Room; room.RoomID != "" {
		c.Platform, c.RoomID, c.URL = room.Platform, room.RoomID, room.CanonicalURL
		c.Name = platformName(room.Platform) + " " + room.RoomID
	} else if in.File {
		c.Name, c.SamplePath, c.URL = filepath.Base(in.Address), in.Address, ""
	} else if address, err := url.Parse(in.Address); err == nil {
		c.Name = address.Hostname() + address.EscapedPath()
	}
	return c
}

func (st *State) storeWorkspace(ws config.Workspace) error {
	prev := st.Workspace.Peek()
	syncLibrary(&ws)
	if st.Save != nil {
		if err := st.Save(ws); err != nil {
			return err
		}
	}
	st.Workspace.Set(ws)
	if ui.Untrack(st.sourceCount) < 2 {
		// Delay and replay need a multi-source stage; the quality popover
		// remains useful for a single stream and keeps its open selection.
		if st.popover() == PopoverDelay || st.popover() == PopoverReplay {
			st.setPopover(PopoverNone)
		}
	}
	if prev.Settings == ws.Settings && reflect.DeepEqual(prev.Casters, ws.Casters) {
		return nil
	}
	st.UpdateMonitor(st.Status.Peek(), st.Monitor.Peek())
	if !slices.ContainsFunc(ws.Casters, func(c config.Caster) bool { return c.ID == st.PlayingSource.Peek() && c.Enabled && !c.Muted }) {
		st.hasPicture.Set(false)
		st.PlayingSource.Set("")
		// A removed paused frame cannot be resumed. Allow the next source
		// to produce its first frame while the standby controls are disabled.
		st.PreviewLive.Set(true)
	}
	if st.Apply != nil {
		st.Apply(ws)
	}
	return nil
}

func (st *State) add(inputs []platform.Input, preset *Preset) (int, error) {
	if ui.Untrack(st.nonMatchOnly) {
		return 0, nil
	}
	ws := st.Workspace.Peek()
	ws.Casters = slices.Clone(ws.Casters)
	existing := make(map[string]int, len(ws.Casters))
	for i, c := range ws.Casters {
		existing[casterKey(c)] = i
	}
	added := 0
	ws.HiddenPresets = slices.Clone(ws.HiddenPresets)
	for _, in := range inputs {
		c := casterForInput(in)
		ws.HiddenPresets = slices.DeleteFunc(ws.HiddenPresets, func(k string) bool { return k == c.ID })
		if i, ok := existing[c.ID]; ok {
			if !ws.Casters[i].Enabled || ws.Casters[i].Muted {
				ws.Casters[i].Enabled, ws.Casters[i].Muted = true, false
				added++
			}
			continue
		}
		if old, ok := findSource(ws.Library, c.ID); ok {
			c = old
			c.Enabled = true
			c.Muted = false
		} else if known, ok := findSource(st.systemRooms(), c.ID); ok && preset == nil {
			c = known
		} else if preset != nil {
			c.Name, c.IsOfficial = preset.Name, preset.Official
		}
		existing[inputKey(in)] = len(ws.Casters)
		ws.Casters = append(ws.Casters, c)
		added++
	}
	if added == 0 {
		return 0, nil
	}
	if err := st.storeWorkspace(ws); err != nil {
		return 0, err
	}
	if key := st.offer.Peek().key; key != "" {
		if _, ok := existing[key]; ok {
			st.dismissOffer()
		}
	}
	return added, nil
}

func (st *State) changeCaster(id string, edit func(*config.Caster)) error {
	ws := st.Workspace.Peek()
	ws.Casters = slices.Clone(ws.Casters)
	for i := range ws.Casters {
		if ws.Casters[i].ID == id {
			edit(&ws.Casters[i])
			return st.storeWorkspace(ws)
		}
	}
	return nil
}

func (st *State) removeCaster(id string) error {
	ws := st.Workspace.Peek()
	ws.Casters = slices.DeleteFunc(slices.Clone(ws.Casters), func(c config.Caster) bool { return c.ID == id })
	return st.storeWorkspace(ws)
}

func platformName(k platform.Kind) string {
	switch k {
	case platform.Bilibili:
		return "B站"
	case platform.Huya:
		return "虎牙"
	case platform.Douyu:
		return "斗鱼"
	case platform.Douyin:
		return "抖音"
	default:
		return "直链"
	}
}

func (st *State) sourceOrder() []string {
	var ids []string
	for _, c := range st.Workspace.Get().Casters {
		ids = append(ids, c.ID)
	}
	return ids
}

func (st *State) reorder(id, before string, commit bool) error {
	ws := st.Workspace.Peek()
	from := slices.IndexFunc(ws.Casters, func(c config.Caster) bool { return c.ID == id })
	to := slices.IndexFunc(ws.Casters, func(c config.Caster) bool { return c.ID == before })
	if from < 0 || to < 0 || from == to {
		return nil
	}
	rows := slices.Clone(ws.Casters)
	item := rows[from]
	rows = slices.Delete(rows, from, from+1)
	ws.Casters = slices.Insert(rows, to, item)
	if commit {
		return st.storeWorkspace(ws)
	}
	ids := make([]string, len(ws.Casters))
	for i, c := range ws.Casters {
		ids[i] = c.ID
	}
	st.sortOrder.Set(ids)
	return nil
}
