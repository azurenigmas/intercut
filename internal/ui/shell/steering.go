package shell

import (
	"slices"
	"time"

	"github.com/azurenigmas/intercut/internal/live"
	"github.com/egoist/mygo/ui"
)

var focusKeys = [...]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4}

// stageSteering registers the stage-only steering shortcuts and focus watch.
// stageView is mounted only while the stage is visible and not fullscreen, so
// leaving the stage or entering fullscreen unmounts every binding and releases
// any held runtime focus.
func stageSteering(st *State) {
	c := ui.Current()
	ui.Shortcut(0, ui.KeyF9, func() {
		if c.ShortcutRepeated() || !st.stageShortcutAllowed(c) || ui.Untrack(st.phase) != phaseLive || !st.hasPicture.Peek() {
			return
		}
		st.startHighlightExport()
	})
	ui.Shortcut(0, ui.KeyN, func() {
		if c.ShortcutRepeated() || !st.stageSteerAllowed(c) {
			return
		}
		st.requestSkip(c)
	})
	ui.Watch(st.desiredTempFocus(c), func(next, prev string) {
		if next == prev {
			return
		}
		st.applyTempFocus(next)
	})
	ui.Watch(st.PlayingSource.Get, func(next, prev string) {
		if next != prev {
			st.clearSteerHint()
		}
	})
	ui.OnCleanup(func() {
		st.clearSteerHint()
		st.releaseTempFocus()
	})
}

func (st *State) stageSteerAllowed(c *ui.Context) bool {
	if !st.stageShortcutAllowed(c) || !st.PreviewLive.Peek() || ui.Untrack(st.phase) != phaseLive ||
		!st.hasPicture.Peek() || ui.Untrack(st.sourceCount) < 2 {
		return false
	}
	m := st.Monitor.Peek()
	return !m.Direct && m.AppliedDelay > 0 && st.replayService() != nil
}

// focusTargets lists the non-official casters the 1-4 keys may focus, in
// workspace order (never drag-preview order). A configured pin keeps the
// persistent focus authoritative, so no temporary focus is offered.
func (st *State) focusTargets() []string {
	casters := st.Workspace.Peek().Casters
	for _, c := range casters {
		if c.Pinned {
			return nil
		}
	}
	var ids []string
	for _, c := range casters {
		if c.Enabled && !c.Muted && !c.IsOfficial && (c.URL != "" || c.SamplePath != "") {
			ids = append(ids, c.ID)
			if len(ids) == len(focusKeys) {
				break
			}
		}
	}
	return ids
}

// desiredTempFocus returns the getter for ui.Watch. Only a held focus key
// subscribes the remaining gates, so idle ticks stay off the focus path; while
// a key is held, workspace, keys, preview, monitor and phase changes all
// re-evaluate the held focus, while callbacks run only when the target changes.
func (st *State) desiredTempFocus(c *ui.Context) func() string {
	return func() string {
		keys := c.KeysDown()
		held := -1
		for i, key := range focusKeys {
			if slices.Contains(keys, key) {
				held = i
				break
			}
		}
		if held < 0 {
			return ""
		}
		_ = st.Page.Get()
		_ = st.guide.Get()
		_ = st.accountsOpen.Get()
		_ = st.versionOpen.Get()
		_ = st.DelayOpen.Get()
		_ = st.QualityOpen.Get()
		_ = st.ReplayOpen.Get()
		_ = st.PreviewLive.Get()
		_ = st.Status.Get()
		_ = st.Monitor.Get()
		_ = st.Workspace.Get()
		_ = st.hasPicture.Get()
		_ = st.phase()
		_ = st.sourceCount()
		if !st.stageSteerAllowed(c) {
			return ""
		}
		targets := st.focusTargets()
		if held < len(targets) {
			return targets[held]
		}
		return ""
	}
}

func (st *State) applyTempFocus(next string) {
	if next == "" {
		st.releaseTempFocus()
		return
	}
	c := ui.Current()
	st.releaseTempFocus()
	svc := st.replayService()
	if svc == nil {
		return
	}
	lease := svc.SetTempFocus(next)
	if lease.Token == 0 {
		return
	}
	st.focusLease = lease
	st.TempFocus.Set(next)
	st.sfxTick()
	var capCancel, checkCancel func()
	stop := func() {
		if capCancel != nil {
			capCancel()
			capCancel = nil
		}
		if checkCancel != nil {
			checkCancel()
			checkCancel = nil
		}
	}
	st.stopFocusCap = stop
	capCancel = c.After(30*time.Second, func() { st.releaseTempFocus() })
	var check func()
	check = func() {
		if st.focusLease.Token == 0 {
			return
		}
		if c.FocusTakesText() || !ui.Untrack(func() bool { return st.stageSteerAllowed(c) }) {
			st.releaseTempFocus()
			return
		}
		checkCancel = c.After(200*time.Millisecond, check)
	}
	checkCancel = c.After(200*time.Millisecond, check)
}

func (st *State) releaseTempFocus() {
	if st.stopFocusCap != nil {
		st.stopFocusCap()
		st.stopFocusCap = nil
	}
	if st.focusLease.Token != 0 {
		if svc := st.replayService(); svc != nil {
			svc.ReleaseTempFocus(st.focusLease)
		}
		st.focusLease = live.FocusLease{}
	}
	if st.TempFocus != nil {
		st.TempFocus.Set("")
	}
}

func (st *State) requestSkip(c *ui.Context) {
	svc := st.replayService()
	if svc == nil {
		return
	}
	ack := svc.RequestSkipCurrent()
	if !ack.Accepted {
		reason := ack.Reason
		if reason == "" {
			reason = "当前无法跳过"
		}
		st.notify(ui.Toast{ID: "steer-skip", Title: reason, Timeout: 1800 * time.Millisecond})
		return
	}
	const hint = "句末换人"
	st.clearSteerHint()
	st.SteerHint.Set(hint)
	st.sfxTick()
	st.cancelSteerHint = c.After(2500*time.Millisecond, func() {
		st.cancelSteerHint = nil
		if st.SteerHint.Peek() == hint {
			st.SteerHint.Set("")
		}
	})
}

func (st *State) clearSteerHint() {
	if st.cancelSteerHint != nil {
		st.cancelSteerHint()
		st.cancelSteerHint = nil
	}
	if st.SteerHint != nil && st.SteerHint.Peek() != "" {
		st.SteerHint.Set("")
	}
}
