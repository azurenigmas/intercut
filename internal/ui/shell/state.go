package shell

import (
	"context"
	"image"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/sfx"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

type Page uint8

const (
	Home Page = iota
	Stage
	Settings
	Preferences
	About
	Specimen
)

// StagePopover names the one stage popover allowed open at a time.
type StagePopover uint8

const (
	PopoverNone StagePopover = iota
	PopoverDelay
	PopoverQuality
	PopoverReplay
)

// popover reads the three boolean popover signals back into the single
// state machine value. PopoverBase dismisses its own signal (outside press
// or Escape), so the owner reads the enum live instead of caching it.
func (st *State) popover() StagePopover {
	if st.DelayOpen.Peek() {
		return PopoverDelay
	}
	if st.QualityOpen.Peek() {
		return PopoverQuality
	}
	if st.ReplayOpen.Peek() {
		return PopoverReplay
	}
	return PopoverNone
}

// setPopover writes the three signals so at most one is true. It plays no
// sound and reads no other signal.
func (st *State) setPopover(p StagePopover) {
	st.DelayOpen.Set(p == PopoverDelay)
	st.QualityOpen.Set(p == PopoverQuality)
	st.ReplayOpen.Set(p == PopoverReplay)
}

// togglePopover closes p when it is open and otherwise opens it alone.
func (st *State) togglePopover(p StagePopover) {
	if st.popover() == p {
		st.setPopover(PopoverNone)
		return
	}
	st.setPopover(p)
}

// DelayOptions maps the segmented control to the three lookahead tiers.
var DelayOptions = [...]int{12, 30, 60}

type State struct {
	activeCount     *ui.Memo[int]
	activeRooms     *ui.Memo[map[string]bool]
	exclusiveRoom   *ui.Memo[string]
	currentPhase    *ui.Memo[monitorPhase]
	rooms           []config.Caster
	Accounts        AccountService
	Updater         UpdateService
	Schedule        ScheduleService
	updateState     *ui.Signal[UpdateSnapshot]
	scheduleState   *ui.Signal[ScheduleSnapshot]
	accountsOpen    *ui.Signal[bool]
	versionOpen     *ui.Signal[bool]
	firstGuide      bool
	guide           *ui.Signal[int]
	diagnostics     *ui.Signal[bool]
	cancelPasteHint func()
	pasteHint       *ui.Signal[string]
	cancelSteerHint func()
	prefsTab        int

	FullScreen     *ui.Signal[bool]
	fullExitShown  *ui.Signal[bool]
	fullExitHover  *ui.Signal[bool]
	SetFullScreen  func(bool)
	OnAppearance   func(theme.Settings)
	OnGPUReady     func(ui.Preferences)
	DelayOpen      *ui.Signal[bool]
	QualityOpen    *ui.Signal[bool]
	ReplayOpen     *ui.Signal[bool]
	CheckRoom      func(context.Context, platform.Source) platform.Presence
	Theme          *theme.Store
	StageTheme     *theme.Store
	Page           *ui.Signal[Page]
	hasWindow      bool
	gpuReady       bool
	InspectorOpen  *ui.Signal[bool]
	ViewportWidth  *ui.Signal[int]
	ViewportHeight *ui.Signal[int]

	VisualMode     *ui.Signal[int]
	DelayIndex     *ui.Signal[int]
	PreviewLive    *ui.Signal[bool]
	Muted          *ui.Signal[bool]
	SilentMode     bool
	ClipboardWatch *ui.Signal[bool]
	AutoDock       *ui.Signal[bool]
	CutFlash       *ui.Signal[bool]
	SoundFX        *ui.Signal[bool]
	Sfx            *sfx.Controller
	muteSfx        bool
	importGen      uint64
	importCancel   context.CancelFunc
	presence       *presenceHub
	stageOn        atomic.Bool
	diagOn         atomic.Bool
	Monitor        *ui.Signal[live.ProgramMonitor]
	dragOver       *ui.Signal[bool]
	dropColor      *ui.Signal[string]
	dropAt         *ui.Signal[ui.Point]
	idle           *ui.Signal[bool]
	pointer        ui.Point
	sourceHues     *ui.Memo[map[string]int]
	inputBusy      *ui.Signal[bool]
	SpecimenCount  *ui.Signal[int]
	ActiveTab      *ui.Signal[int]
	pipCorner      *ui.Signal[int]

	Workspace     *ui.Signal[config.Workspace]
	Status        *ui.Signal[[]live.Status]
	PlayingSource *ui.Signal[string]
	Problem       *ui.Signal[string]
	Roster        []Preset
	Save          func(config.Workspace) error
	Refresh       func()
	Apply         func(config.Workspace)
	Playback      func(on, muted bool)
	ImportInputs  func(context.Context, string) []platform.Input
	ScanClipboard func()
	DragPoint     func() ui.Point
	sortOrder     *ui.Signal[[]string]

	bitmap       *ui.Bitmap
	cameraBitmap *ui.Bitmap
	camera       *ui.Signal[cameraView]
	cameraView   ui.Element
	hasPicture   *ui.Signal[bool]

	// Replay is the narrow live-session surface injected by cmd/intercut.
	Replay        func() ReplayService
	Post          func(func())
	NewExportDir  func(kind string) (string, error)
	OpenPath      func(string) error
	exportBusy    *ui.Signal[string]
	SteerHint     *ui.Signal[string]
	TempFocus     *ui.Signal[string]
	focusLease    live.FocusLease
	stopFocusCap  func()
	toast         func(ui.Toast) string
	clipboardText *ui.Signal[string]
	offer         *ui.Signal[importOffer]
	importFlight  *ui.Signal[string]
	linkInput     *ui.Signal[string]
	linkPending   bool
	dismissed     map[string]bool
}

const TabStage = 0

type cameraView struct {
	source  string
	region  ui.Rect
	missing bool
}

func NewState(initial theme.Settings, workspace config.Workspace) *State {
	workspace.Normalize()
	syncLibrary(&workspace)
	prefs := workspace.Interface
	if prefs != nil {
		if prefs.Appearance != 0 {
			initial.Appearance = theme.Appearance(prefs.Appearance)
		}
		initial.Accent = theme.Accent(prefs.Accent)
		initial.UIFontSize = prefs.FontSize
	}
	mode := 0
	if workspace.Settings.VisualMode == config.ModePiP {
		mode = 1
	}
	delay := 2
	for i, seconds := range DelayOptions {
		if seconds == workspace.Settings.BufferSeconds {
			delay = i
		}
	}
	blank := image.NewRGBA(image.Rect(0, 0, 2, 2))
	appearance := theme.NewStore(initial)
	st := &State{
		accountsOpen:  ui.NewSignal(false),
		versionOpen:   ui.NewSignal(false),
		updateState:   ui.NewSignal(UpdateSnapshot{}),
		scheduleState: ui.NewSignalFunc(ScheduleSnapshot{}, nil),
		guide:         ui.NewSignal(-1), diagnostics: ui.NewSignal(prefs != nil && prefs.Diagnostics), pasteHint: ui.NewSignal(""),
		FullScreen:     ui.NewSignal(false),
		fullExitShown:  ui.NewSignal(false),
		fullExitHover:  ui.NewSignal(false),
		DelayOpen:      ui.NewSignal(false),
		QualityOpen:    ui.NewSignal(false),
		ReplayOpen:     ui.NewSignal(false),
		sortOrder:      ui.NewSignalFunc([]string(nil), nil),
		Theme:          appearance,
		StageTheme:     appearance.ForStage(),
		Page:           ui.NewSignal(Home),
		InspectorOpen:  ui.NewSignal(false),
		ViewportWidth:  ui.NewSignal(1280),
		ViewportHeight: ui.NewSignal(800),
		VisualMode:     ui.NewSignal(mode),
		DelayIndex:     ui.NewSignal(delay),
		PreviewLive:    ui.NewSignal(true),
		Muted:          ui.NewSignal(true),
		ClipboardWatch: ui.NewSignal(prefs == nil || !prefs.ClipboardOff),
		AutoDock:       ui.NewSignal(prefs == nil || !prefs.HideDock),
		CutFlash:       ui.NewSignal(!workspace.Settings.HideCutFlash),
		SoundFX:        ui.NewSignal(prefs == nil || !prefs.SoundOff),
		Monitor:        ui.NewSignalFunc(live.ProgramMonitor{}, sameMonitor),
		dragOver:       ui.NewSignal(false),
		dropColor:      ui.NewSignal(""),
		dropAt:         ui.NewSignal(ui.Point{}),
		idle:           ui.NewSignal(false),
		inputBusy:      ui.NewSignal(false),
		SpecimenCount:  ui.NewSignal(60),
		ActiveTab:      ui.NewSignal(TabStage),
		pipCorner:      ui.NewSignal(3), // Default bottom-right safe corner
		Workspace:      ui.NewSignalFunc(workspace, nil),
		Status:         ui.NewSignalFunc([]live.Status(nil), slices.Equal[[]live.Status]),
		PlayingSource:  ui.NewSignal(""),
		Problem:        ui.NewSignal(""),
		bitmap:         ui.NewBitmap(blank),
		cameraBitmap:   ui.NewBitmap(blank),
		camera:         ui.NewSignal(cameraView{}),
		hasPicture:     ui.NewSignal(false),
		clipboardText:  ui.NewSignal(""),
		offer:          ui.NewSignal(importOffer{}),
		importFlight:   ui.NewSignal(""),
		linkInput:      ui.NewSignal(""),
		dismissed:      make(map[string]bool),
		exportBusy:     ui.NewSignal(""),
		SteerHint:      ui.NewSignal(""),
		TempFocus:      ui.NewSignal(""),
	}
	st.presence = newPresenceHub()
	st.diagOn.Store(st.diagnostics.Peek())
	st.Sfx = sfx.New(sfx.Gate{
		Enabled: func() bool { return st.SoundFX.Peek() },
		Muted:   st.soundBlocked,
	})
	// Rebuild the input filter only when the workspace changes.
	st.activeRooms = ui.NewMemoFunc(func() map[string]bool {
		casters := st.Workspace.Get().Casters
		active := make(map[string]bool, len(casters))
		for i := range casters {
			c := &casters[i]
			if c.Enabled && !c.Muted {
				active[c.ID] = true
			}
		}
		return active
	}, maps.Equal)
	// Session.Status reports actual readers, not all configured rooms.
	// An isolated non-match reader is the current direct feed. A non-match
	// background reader in a healthy pool must never lock the whole dock.
	st.exclusiveRoom = ui.NewMemo(func() string {
		var id string
		var kind content.Kind
		alive := 0
		statuses := st.Status.Get()
		for i := range statuses {
			v := &statuses[i]
			if v.Lost {
				continue
			}
			alive++
			if alive > 1 {
				return ""
			}
			id, kind = v.ID, v.Content
		}
		if alive == 1 && kind == content.NonMatch {
			return id
		}
		return ""
	})
	st.activeCount = ui.NewMemo(st.countSources)
	st.currentPhase = ui.NewMemo(st.computePhase)
	st.sourceHues = ui.NewMemoFunc(func() map[string]int {
		colors := map[string]int{}
		used := [len(theme.AllAccents)]bool{}
		assign := func(key string) int {
			if v, ok := colors[key]; ok {
				return v
			}
			i := familyIndex(key)
			for j := range len(used) {
				k := (i + j) % len(used)
				if !used[k] {
					i = k
					break
				}
			}
			used[i] = true
			colors[key] = i
			return i
		}
		casters := st.Workspace.Get().Library
		keys := make([]string, 0, len(casters))
		for _, v := range casters {
			keys = append(keys, casterKey(v))
		}
		slices.Sort(keys)
		for _, key := range keys {
			assign(key)
		}
		for _, v := range casters {
			colors[v.ID] = colors[casterKey(v)]
		}
		for _, v := range st.Roster {
			assign(v.key)
		}
		return colors
	}, maps.Equal)
	return st
}

func (st *State) MarkNativeWindow() { st.hasWindow = true }

// LiveBackdrop reports whether the stage is currently displaying live video.
func (st *State) LiveBackdrop() bool {
	return st.Page.Peek() == Stage && st.hasPicture.Peek()
}

func (st *State) hue(id string) int {
	if v, ok := st.sourceHues.Get()[id]; ok {
		return v
	}
	return familyIndex(id)
}

func (st *State) DelaySeconds() int {
	idx := st.DelayIndex.Get()
	if idx < 0 || idx >= len(DelayOptions) {
		return 60
	}
	return DelayOptions[idx]
}

func (st *State) sourceCount() int    { return st.activeCount.Get() }
func (st *State) phase() monitorPhase { return st.currentPhase.Get() }

func (st *State) nonMatchOnly() bool { return st.exclusiveRoom.Get() != "" }

func (st *State) countSources() int {
	if st.nonMatchOnly() {
		return 1
	}
	count := 0
	for _, caster := range st.Workspace.Get().Casters {
		if caster.Enabled && !caster.Muted && (caster.URL != "" || caster.SamplePath != "") {
			count++
		}
	}
	return count
}

func (st *State) openPreferences(tab int) {
	st.prefsTab = tab
	st.setPage(Preferences)
}

func (st *State) setPage(page Page) {
	if page != st.Page.Peek() {
		st.cancelImports()
	}
	if page != About {
		st.versionOpen.Set(false)
	}
	if page != Stage {
		st.closePaste()
		st.InspectorOpen.Set(false)
		st.setPopover(PopoverNone)
		st.releaseTempFocus()
		if st.FullScreen.Peek() {
			st.fullscreen(false)
		}
		st.fullExitShown.Set(false)
		st.fullExitHover.Set(false)
		if page != Preferences {
			st.offer.Set(importOffer{})
		}
		st.importFlight.Set("")
	}
	st.Page.Set(page)
	st.stageOn.Store(page == Stage)
	if (page == Stage || page == Preferences) && st.ScanClipboard != nil && st.ClipboardWatch.Peek() {
		st.ScanClipboard()
	}
}

func sameMonitor(a, b live.ProgramMonitor) bool {
	return a.NowMS == b.NowMS && a.Direct == b.Direct && a.AppliedDelay == b.AppliedDelay &&
		a.MeterReady == b.MeterReady && a.Levels == b.Levels &&
		slices.Equal(a.History, b.History) && slices.Equal(a.Plan, b.Plan) &&
		slices.Equal(a.Marks, b.Marks)
}

// Discard retired inputs from snapshots queued before a workspace edit.
func (st *State) UpdateMonitor(statuses []live.Status, monitor live.ProgramMonitor) {
	active := st.activeRooms.Peek()
	existing := st.Status.Peek()
	different := false
	kept := 0
	for i := range statuses {
		v := &statuses[i]
		if !active[v.ID] {
			continue
		}
		if !different && (kept >= len(existing) || existing[kept] != *v) {
			different = true
		}
		kept++
	}
	if different || kept != len(existing) {
		current := make([]live.Status, 0, kept)
		for i := range statuses {
			v := &statuses[i]
			if active[v.ID] {
				current = append(current, *v)
			}
		}
		st.Status.Set(current)
	}
	if ui.Untrack(st.nonMatchOnly) {
		st.setPopover(PopoverNone)
		if st.Page.Peek() != Preferences {
			st.offer.Set(importOffer{})
			st.dragOver.Set(false)
		}
	}
	if len(active) == 0 {
		monitor = live.ProgramMonitor{}
	}
	st.Monitor.Set(monitor)
}

// Present runs on the window thread, using the output sample clock's two layers.
func (st *State) Present(p live.Presentation) {
	if p.Frame.Image == nil {
		return
	}
	valid := false
	for _, c := range st.Workspace.Peek().Casters {
		if c.ID == p.Source && c.Enabled && !c.Muted {
			valid = true
			break
		}
	}
	if !valid {
		return
	}
	st.PlayingSource.Set(p.Source)
	st.bitmap.UpdateYUV(p.Frame.Image)
	st.hasPicture.Set(true)
	cv := cameraView{source: p.Source, missing: p.CameraMissing}
	if cam := p.Camera; cam != nil && cam.Frame.Image != nil {
		img, crop := cam.Frame.Image, cam.Crop
		if st.camera.Peek().source != p.Source {
			st.cameraBitmap = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 2)))
		}
		st.cameraBitmap.UpdateYUV(img)
		w, h := float32(img.Width), float32(img.Height)
		cv.region = ui.Rect{X: float32(crop.X) * w, Y: float32(crop.Y) * h, W: float32(crop.Width) * w, H: float32(crop.Height) * h}
	}
	st.camera.Set(cv)
	st.cameraView.Repaint()
}

// soundBlocked reports every condition that keeps interface cues silent:
// the -silent flag, the global mute, tests/onboarding demos, and live
// programme audio playing with sound (so UI cues never mix into the show).
func (st *State) soundBlocked() bool {
	if st == nil || st.muteSfx || st.SilentMode {
		return true
	}
	if st.Muted.Peek() {
		return true
	}
	return st.Page.Peek() == Stage && ui.Untrack(st.phase) == phaseLive && st.PreviewLive.Peek()
}

// Do not route stage shortcuts through a text field or an open overlay.
func (st *State) stageShortcutAllowed(c *ui.Context) bool {
	return st.Page.Peek() == Stage && !c.FocusTakesText() && st.guide.Peek() < 0 &&
		!st.accountsOpen.Peek() && !st.versionOpen.Peek() && !st.DelayOpen.Peek() && !st.QualityOpen.Peek() &&
		!st.ReplayOpen.Peek()
}

func (st *State) sfxTick()    { st.Sfx.Play(sfx.Tick) }
func (st *State) sfxConfirm() { st.Sfx.Play(sfx.Confirm) }
func (st *State) sfxFold()    { st.Sfx.Play(sfx.Fold) }

// cancelImports invalidates pending link imports so a late async result can
// never land after navigation or a newer submission.
func (st *State) cancelImports() {
	st.importGen++
	if st.importCancel != nil {
		st.importCancel()
		st.importCancel = nil
	}
	st.linkPending = false
	if st.inputBusy != nil {
		st.inputBusy.Set(false)
	}
}

// allMuted reports a configured stage whose every source is muted or
// disabled: distinct from an empty roster and from failed connections.
func (st *State) allMuted() bool {
	return st != nil && st.Problem.Get() == "" && !st.inputBusy.Get() &&
		st.sourceCount() == 0 && len(st.Workspace.Get().Casters) > 0
}

// StageVisible reports from the playback goroutine whether the stage UI is on
// screen, so telemetry is neither computed nor delivered for hidden pages.
func (st *State) StageVisible() bool { return st.stageOn.Load() }

// DiagnosticsEnabled mirrors the diagnostics switch for the playback goroutine.
func (st *State) DiagnosticsEnabled() bool { return st.diagOn.Load() }

// setDock opens or closes the director dock. Explicit user toggles emit the
// fold cue; navigation-driven closes stay silent.
func (st *State) setDock(open, user bool) {
	if st.InspectorOpen.Peek() == open {
		return
	}
	if open {
		st.setPopover(PopoverNone)
	}
	st.InspectorOpen.Set(open)
	if user {
		st.sfxFold()
	}
}
