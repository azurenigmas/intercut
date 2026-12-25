package shell

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/ui/components"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ReplayService is the narrow surface the stage uses from the live session.
type ReplayService interface {
	Highlights() []live.HighlightEvent
	HeardSample() int64
	ExportLatestHighlight(ctx context.Context, directory string) (live.HighlightExportResult, error)
	ExportHighlight(ctx context.Context, id uint64, directory string) (live.HighlightExportResult, error)
	ExportReplay(ctx context.Context, duration time.Duration, directory string) error
	RequestSkipCurrent() live.SkipAck
	SetTempFocus(casterID string) live.FocusLease
	ReleaseTempFocus(lease live.FocusLease)
}

func (st *State) replayService() ReplayService {
	if st == nil || st.Replay == nil {
		return nil
	}
	return st.Replay()
}

func (st *State) beginExport(kind string) bool {
	if st.exportBusy == nil || st.exportBusy.Peek() != "" {
		return false
	}
	st.exportBusy.Set(kind)
	return true
}

func (st *State) finishExport() {
	if st.exportBusy != nil {
		st.exportBusy.Set("")
	}
}

func (st *State) post(fn func()) {
	if st.Post == nil {
		fn()
		return
	}
	st.Post(fn)
}

// notify sends a toast through the window's toaster. It is called on the UI
// thread and dropped before the view has bound a toaster.
func (st *State) notify(t ui.Toast) {
	if st.toast == nil {
		return
	}
	st.toast(t)
}

func (st *State) startHighlightExport() {
	svc := st.replayService()
	if svc == nil || st.NewExportDir == nil {
		return
	}
	if !st.beginExport("highlight") {
		return
	}
	dest, err := st.NewExportDir("highlight")
	if err != nil {
		st.finishExport()
		st.reportExport("highlight", "", 0, live.HighlightExportResult{}, err)
		return
	}
	go func() {
		res, err := svc.ExportLatestHighlight(context.Background(), dest)
		st.post(func() {
			st.finishExport()
			st.reportExport("highlight", dest, 0, res, err)
		})
	}()
}

func (st *State) startHighlightEventExport(id uint64) {
	svc := st.replayService()
	if svc == nil || st.NewExportDir == nil || id == 0 {
		return
	}
	if !st.beginExport("highlight") {
		return
	}
	dest, err := st.NewExportDir("highlight")
	if err != nil {
		st.finishExport()
		st.reportExport("highlight", "", 0, live.HighlightExportResult{}, err)
		return
	}
	go func() {
		res, err := svc.ExportHighlight(context.Background(), id, dest)
		st.post(func() {
			st.finishExport()
			st.reportExport("highlight", dest, 0, res, err)
		})
	}()
}

func (st *State) startReplayExport(d time.Duration) {
	svc := st.replayService()
	if svc == nil || st.NewExportDir == nil || d <= 0 {
		return
	}
	if !st.beginExport("replay") {
		return
	}
	dest, err := st.NewExportDir("replay")
	if err != nil {
		st.finishExport()
		st.reportExport("replay", "", d, live.HighlightExportResult{}, err)
		return
	}
	go func() {
		err := svc.ExportReplay(context.Background(), d, dest)
		st.post(func() {
			st.finishExport()
			st.reportExport("replay", dest, d, live.HighlightExportResult{}, err)
		})
	}()
}

func (st *State) reportExport(kind, dest string, d time.Duration, res live.HighlightExportResult, err error) {
	const toastID = "replay-export"
	if err != nil {
		switch {
		case errors.Is(err, live.ErrReplayBusy):
			st.notify(ui.Toast{ID: toastID, Title: "正在导出其他片段", Timeout: 2 * time.Second})
		case kind == "highlight" && (errors.Is(err, live.ErrNoHighlight) || errors.Is(err, live.ErrHighlightUnavailable)):
			st.notify(ui.Toast{
				ID:          toastID,
				Title:       "暂无可导出的高能片段",
				Description: "最近 60 秒没有完整可用的已认证高能",
				Action:      "改存最近 30 秒",
				Timeout:     6 * time.Second,
				OnAction:    func() { st.startReplayExport(30 * time.Second) },
			})
		default:
			st.notify(ui.Toast{ID: toastID, Type: "error", Title: "导出失败", Description: err.Error(), Timeout: 6 * time.Second})
		}
		return
	}
	dir := dest
	if kind == "highlight" && res.Directory != "" {
		dir = res.Directory
	}
	title := "已导出高能片段"
	if kind == "replay" {
		title = fmt.Sprintf("已导出最近 %d 秒回看", int(d/time.Second))
	}
	st.notify(ui.Toast{
		ID:          toastID,
		Title:       title,
		Description: "成片目录与同名 ZIP 已保存",
		Action:      "打开目录",
		Timeout:     6 * time.Second,
		OnAction:    func() { st.openExportDir(dir) },
	})
}

func (st *State) openExportDir(dir string) {
	if st.OpenPath == nil {
		st.notify(ui.Toast{ID: "replay-export", Type: "error", Title: "无法打开导出目录", Timeout: 6 * time.Second})
		return
	}
	if err := st.OpenPath(dir); err != nil {
		st.notify(ui.Toast{ID: "replay-export", Type: "error", Title: "无法打开导出目录", Description: err.Error(), Timeout: 6 * time.Second})
	}
}

func highlightKindLabel(kind string) string {
	switch kind {
	case live.HighlightClimax:
		return "高能爆发"
	case live.HighlightBoomerang:
		return "毒奶反转"
	default:
		return "高能"
	}
}

func highlightEvidenceLabel(tags []string) string {
	order := [...]struct{ tag, label string }{
		{"off", "官方高能"},
		{"peers", "多路共振"},
		{"chat", "弹幕共振"},
		{"cue", "解说高能"},
		{"reversal", "反转"},
	}
	have := make(map[string]bool, len(tags))
	for _, tag := range tags {
		have[tag] = true
	}
	parts := make([]string, 0, 2)
	for _, entry := range order {
		if have[entry.tag] {
			parts = append(parts, entry.label)
			if len(parts) == 2 {
				break
			}
		}
	}
	if len(parts) == 0 {
		return "已认证高能"
	}
	out := parts[0]
	for _, part := range parts[1:] {
		out += " · " + part
	}
	return out
}

func highlightAge(heard, peak int64) string {
	sec := max(int64(0), (heard-peak)/48000)
	return fmt.Sprintf("%d 秒前", sec)
}

func exportableHighlights(all []live.HighlightEvent) []live.HighlightEvent {
	out := make([]live.HighlightEvent, 0, len(all))
	for _, ev := range all {
		if ev.Exportable && !ev.Exported {
			out = append(out, ev)
		}
	}
	return out
}

type highlightRowView struct {
	Event live.HighlightEvent
	Age   string
}

type highlightRowKey struct {
	ID  uint64
	Age string
}

func replayPopover(st *State, store *theme.Store, anchor ui.Element, compact func() bool) {
	width := func() float32 {
		if compact() {
			return theme.DefaultLayout.StagePopoverCompact
		}
		return theme.DefaultLayout.StagePopoverWide
	}
	ui.PopoverBase(anchor, st.ReplayOpen, func(panel ui.Element) {
		components.StagePopoverPanel(panel, store, width)
		replayPopoverContent(st, store)
	}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10, EdgeMargin: 12})
}

func replayPopoverContent(st *State, store *theme.Store) {
	c := ui.Current()
	svc := st.replayService()
	var initial []live.HighlightEvent
	var initialHeard int64
	if svc != nil {
		initial = svc.Highlights()
		initialHeard = svc.HeardSample()
	}
	events := ui.NewSignalFunc[[]live.HighlightEvent](initial, nil)
	heard := ui.NewSignal(initialHeard)

	refresh := func() {
		svc := st.replayService()
		if svc == nil {
			events.Set(nil)
			heard.Set(0)
			return
		}
		events.Set(svc.Highlights())
		heard.Set(svc.HeardSample())
	}
	stopped := false
	var cancelTick func()
	stop := func() {
		stopped = true
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
	}
	ui.OnCleanup(stop)
	var schedule func()
	schedule = func() {
		if stopped {
			return
		}
		cancelTick = c.After(time.Second, func() {
			cancelTick = nil
			if stopped {
				return
			}
			refresh()
			schedule()
		})
	}
	schedule()

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
		components.Label(store, "高能与回看", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
		components.Label(store, func() string {
			n := len(exportableHighlights(events.Get()))
			if n == 0 {
				return "最近 60 秒"
			}
			return fmt.Sprintf("%d 条可导出", n)
		}, theme.TextCaption, true).Style(s.Font(theme.FigureFontFamily), s.FontFeatures("tnum"))
	})
	ui.Show(func() bool { return st.exportBusy.Get() != "" }, func() {
		ui.Row().Style(s.Align(s.Center), s.Dynamic(func() s.Attr {
			return s.Of(s.Gap(store.Controls.Get().Space(theme.Space08)))
		})).Children(func() {
			loading.Ring(loading.Options{Size: 14, Color: store.Palette.Peek().Accent.Foreground}).Label("正在导出…")
		})
	})
	ui.Show(func() bool { return len(exportableHighlights(events.Get())) == 0 }, func() {
		components.Label(store, "暂未捕获高能，可导出最近片段", theme.TextSmall, true)
	})
	ui.For(func() []highlightRowView {
		all := exportableHighlights(events.Get())
		if len(all) > 4 {
			all = all[:4]
		}
		now := heard.Get()
		rows := make([]highlightRowView, 0, len(all))
		for _, ev := range all {
			rows = append(rows, highlightRowView{Event: ev, Age: highlightAge(now, ev.PeakSample)})
		}
		return rows
	}, func(row highlightRowView) highlightRowKey {
		return highlightRowKey{ID: row.Event.ID, Age: row.Age}
	}, func(row highlightRowView) {
		ev := row.Event
		components.HighlightRow(store, components.HighlightRowOptions{
			Label:    highlightKindLabel(ev.Kind),
			Evidence: highlightEvidenceLabel(ev.EvidenceTags),
			Age:      row.Age,
			Busy:     func() bool { return st.exportBusy.Get() != "" },
			OnExport: func() { st.startHighlightEventExport(ev.ID) },
		})
	})

	components.HairlineH(store)
	components.Label(store, "快速回看", theme.TextLabel, false).Style(s.FontWeight(s.Medium))
	components.Label(store, "普通回看，不带高能标记", theme.TextCaption, true)
	ui.Row().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		return s.Of(s.Gap(store.Controls.Get().Space(theme.Space08)))
	})).Children(func() {
		for _, seconds := range []int{15, 30, 60} {
			n := seconds
			components.Button(store, components.ButtonOptions{
				Label:    fmt.Sprintf("%d 秒", n),
				Tooltip:  fmt.Sprintf("导出最近 %d 秒普通回看", n),
				Kind:     components.SubtleButton,
				Size:     components.CompactButton,
				Round:    true,
				Disabled: func() bool { return st.exportBusy.Get() != "" },
				OnClick: func() {
					st.startReplayExport(time.Duration(n) * time.Second)
					st.setPopover(PopoverNone)
				},
			}).Style(s.Grow(1), s.Basis(0))
		}
	})
}
