//go:build !windows

package window

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type stageWarmup struct{}

func newStageWarmup() *stageWarmup          { return nil }
func (*stageWarmup) bindClose(*mygo.Window) {}
func (*stageWarmup) trigger(ui.Preferences) {}
