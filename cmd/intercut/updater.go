//go:build !(js && wasm)

package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/ui/shell"
	"github.com/egoist/mygo"
)

type desktopUpdater struct {
	updateUI func(func())

	mu        sync.Mutex
	available *mygo.Update
	busy      bool
}

func newDesktopUpdater(updateUI func(func())) *desktopUpdater {
	return &desktopUpdater{updateUI: updateUI}
}

func (u *desktopUpdater) Enabled() bool {
	return mygo.Updater.Enabled()
}

func (u *desktopUpdater) CurrentVersion() string {
	return mygo.App.Version()
}

func (u *desktopUpdater) emit(fn func(shell.UpdateSnapshot), snap shell.UpdateSnapshot) {
	if fn == nil {
		return
	}
	if u.updateUI != nil {
		u.updateUI(func() { fn(snap) })
		return
	}
	fn(snap)
}

func (u *desktopUpdater) Check(ctx context.Context, onChange func(shell.UpdateSnapshot)) {
	if !u.Enabled() {
		u.emit(onChange, shell.UpdateSnapshot{Status: shell.UpdateDisabled})
		return
	}
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return
	}
	u.busy = true
	u.mu.Unlock()

	u.emit(onChange, shell.UpdateSnapshot{Status: shell.UpdateChecking})
	go func() {
		up, err := mygo.Updater.Check(ctx)
		u.mu.Lock()
		u.busy = false
		if err == nil {
			u.available = up
		}
		u.mu.Unlock()

		if err != nil {
			if errors.Is(err, mygo.ErrUpdatesDisabled) {
				u.emit(onChange, shell.UpdateSnapshot{Status: shell.UpdateDisabled})
				return
			}
			u.emit(onChange, shell.UpdateSnapshot{Status: shell.UpdateError, Detail: err.Error()})
			return
		}
		if up == nil {
			u.emit(onChange, shell.UpdateSnapshot{Status: shell.UpdateUpToDate})
			return
		}
		u.emit(onChange, shell.UpdateSnapshot{
			Status:  shell.UpdateAvailable,
			Version: up.Version,
			Notes:   up.Notes,
			Date:    up.Date,
		})
	}()
}

func (u *desktopUpdater) Install(ctx context.Context, onChange func(shell.UpdateSnapshot)) {
	u.mu.Lock()
	up := u.available
	if up == nil || u.busy {
		u.mu.Unlock()
		return
	}
	u.busy = true
	u.mu.Unlock()

	u.emit(onChange, shell.UpdateSnapshot{
		Status:  shell.UpdateDownloading,
		Version: up.Version,
		Notes:   up.Notes,
		Date:    up.Date,
	})
	go func() {
		var last time.Time
		err := up.Install(ctx, func(downloaded, total int64) {
			now := time.Now()
			if downloaded < total && now.Sub(last) < 40*time.Millisecond {
				return
			}
			last = now
			u.emit(onChange, shell.UpdateSnapshot{
				Status:     shell.UpdateDownloading,
				Version:    up.Version,
				Notes:      up.Notes,
				Date:       up.Date,
				Downloaded: downloaded,
				Total:      total,
			})
		})
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
		if err != nil {
			u.emit(onChange, shell.UpdateSnapshot{
				Status:  shell.UpdateError,
				Version: up.Version,
				Detail:  err.Error(),
			})
			return
		}
		u.emit(onChange, shell.UpdateSnapshot{
			Status:  shell.UpdateReady,
			Version: up.Version,
			Notes:   up.Notes,
			Date:    up.Date,
		})
	}()
}

func (u *desktopUpdater) Relaunch() {
	mygo.App.Relaunch()
}
