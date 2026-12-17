//go:build !(js && wasm)

package main

import (
	"context"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/kpl"
	"github.com/azurenigmas/intercut/internal/ui/shell"
)

type desktopSchedule struct {
	updateUI func(func())

	mu   sync.Mutex
	busy bool
}

func newDesktopSchedule(updateUI func(func())) *desktopSchedule {
	return &desktopSchedule{updateUI: updateUI}
}

func (s *desktopSchedule) emit(fn func(shell.ScheduleSnapshot), snap shell.ScheduleSnapshot) {
	if fn == nil {
		return
	}
	if s.updateUI != nil {
		s.updateUI(func() { fn(snap) })
		return
	}
	fn(snap)
}

func (s *desktopSchedule) Fetch(ctx context.Context, onChange func(shell.ScheduleSnapshot)) {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return
	}
	s.busy = true
	s.mu.Unlock()

	s.emit(onChange, shell.ScheduleSnapshot{Loading: true})
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		board, err := kpl.FetchBoard(reqCtx, nil, time.Now())

		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()

		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// A partial board cannot prove a rest day; the UI keeps the last good one.
			s.emit(onChange, shell.ScheduleSnapshot{Error: err.Error()})
			return
		}
		s.emit(onChange, shell.ScheduleSnapshot{Board: board})
	}()
}
