package components

import (
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// StagePopoverPanel decorates the root element MyGo's PopoverBase hands to its
// callback: Liquid Glass tier 0.25, vertical layout, 12/16 DIP padding and
// 8 DIP gap scaled by ControlMetrics, the concentric panel radius, and
// motion.Popover enter/exit. Callers add children in the same callback scope
// afterward, as stage.go does for the Delay and Quality popovers today.
//
// width must come from theme.DefaultLayout (StagePopoverCompact, Narrow or
// Wide) so no shell file writes a popover width magic number again.
func StagePopoverPanel(panel ui.Element, st *theme.Store, width func() float32) ui.Element {
	return GlassPanel(panel, st, .25).Style(
		s.Direction(s.Vertical),
		ui.Animate(motion.Popover),
		s.Enter(s.Opacity(0), s.Y(theme.Space06), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Y(theme.Space04), s.Scale(0.97)),
		s.Dynamic(func() s.Attr {
			m := st.Controls.Get()
			w := theme.DefaultLayout.StagePopoverNarrow
			if width != nil {
				if v := width(); v > 0 {
					w = v
				}
			}
			return s.Of(
				s.Padding(m.Space(theme.Space12), m.Space(theme.Space16)),
				s.Gap(m.Space(theme.Space08)),
				s.Width(w),
				s.Radius(m.PanelRadius),
			)
		}),
	)
}

// HighlightRowOptions configures HighlightRow. Every field is plain data, so
// the components package stays free of internal/live types.
type HighlightRowOptions struct {
	Label    string      // 类型徽章文字：“高能爆发”或“毒奶反转”
	Evidence string      // 证据短语，已由调用方格式化
	Age      string      // 距今年龄文字，如“12 秒前”，调用方用 tnum 排版
	Busy     func() bool // 导出中禁用“导出”按钮；可为 nil
	OnExport func()      // 点击“导出”
}

// HighlightRow renders one certified highlight: the type label over a muted
// evidence and age line on the leading side, a compact “导出” button on the
// trailing side. It uses only theme tokens, 4 DIP multiple spacing, and the
// concentric radius of a row nested inside a stage popover.
func HighlightRow(st *theme.Store, opts HighlightRowOptions) ui.Element {
	meta := opts.Age
	switch {
	case opts.Evidence != "" && opts.Age != "":
		meta = opts.Evidence + " · " + opts.Age
	case opts.Evidence != "":
		meta = opts.Evidence
	}
	return ui.Row().Style(
		s.Width(s.Fill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.BorderWidth(0),
		ui.Animate(motion.ThemeSurface),
		s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			bg := p.Stage.Card
			if bg.A == 0 {
				bg = p.Stage.Track
			}
			return s.Of(
				s.Gap(m.Space(theme.Space08)),
				s.Padding(m.Space(theme.Space08), m.Space(theme.Space12)),
				s.Radius(m.Concentric(m.PanelRadius, m.Space(theme.Space12))),
				s.Background(bg),
			)
		}),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
			Label(st, opts.Label, theme.TextLabel, false).Style(s.FontWeight(s.Medium), s.MinWidth(0), s.Ellipsis("…"))
			Label(st, meta, theme.TextCaption, true).Style(
				s.Font(theme.FigureFontFamily),
				s.FontFeatures("tnum"),
				s.MinWidth(0),
				s.Ellipsis("…"),
			)
		})
		Button(st, ButtonOptions{
			Label:    "导出",
			Tooltip:  "导出该条高能",
			Kind:     SubtleButton,
			Size:     CompactButton,
			Round:    true,
			Disabled: opts.Busy,
			OnClick:  opts.OnExport,
		})
	})
}
