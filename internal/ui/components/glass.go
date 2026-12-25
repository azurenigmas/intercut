package components

import (
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// studioGlass wraps MyGo's Liquid Glass material so hardware-accelerated
// windows receive full lens refraction, clarity, and interactive press swell,
// while ReduceTransparency or CPU test renderers fall back cleanly to crisp
// warm-obsidian fills without blur overhead.
type studioGlass struct {
	style       glass.Style
	tint        s.Color
	fallback    s.Color
	rim         s.Color
	clarity     float32
	interactive bool
}

type attachedStudioGlass struct {
	fallback s.Color
	rim      s.Color
	inner    ui.Material
}

func (g studioGlass) AttachMaterial(el ui.Element) ui.Material {
	inner := glass.Glass{
		Style:       g.style,
		Tint:        g.tint,
		Clarity:     g.clarity,
		Interactive: g.interactive,
	}
	return attachedStudioGlass{
		fallback: g.fallback,
		rim:      g.rim,
		inner:    inner.AttachMaterial(el),
	}
}

func paintStudioFallback(p *ui.Painter, box ui.Rect, radii [4]float32, fill, rim s.Color) {
	p.FillRadii(box, radii, fill)
	if rim.A > 0 {
		p.Border(box, rim, theme.Rim, max(radii[0], radii[1], radii[2], radii[3]))
	}
}

func (g studioGlass) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if p.Preferences().ReduceTransparency || !p.Accelerated() {
		paintStudioFallback(p, box, radii, g.fallback, g.rim)
		return
	}
	glass.Glass{
		Style:   g.style,
		Tint:    g.tint,
		Clarity: g.clarity,
	}.PaintMaterial(p, box, radii)
}

func (g attachedStudioGlass) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if p.Preferences().ReduceTransparency || !p.Accelerated() {
		paintStudioFallback(p, box, radii, g.fallback, g.rim)
		return
	}
	g.inner.PaintMaterial(p, box, radii)
}

// GlassPanel applies Intercut's Liquid Glass material to large floating panels
// (director dock, settings sheet, toast cards). Following MyGo's Liquid Glass
// optics, GPU glass relies on its native specular rim rather than a flat
// wireframe border; CPU / reduced-transparency / high-contrast modes draw a
// restrained hairline rim instead.
func GlassPanel(el ui.Element, st *theme.Store, clarity float32) ui.Element {
	prefs := ui.Current().Preferences
	return el.MaterialFunc(func() ui.Material {
		p := st.Palette.Get()
		base := p.Stage.Panel
		rim := p.Stage.Outline
		if !p.StageControls {
			base = p.Surface.Elevated
			rim = p.Border.Default
		}
		return studioGlass{
			style:    glass.Regular,
			tint:     base.Alpha(theme.StageGlassTint),
			fallback: base,
			rim:      rim,
			clarity:  clampClarity(clarity),
		}
	}).Style(s.Dynamic(func() s.Attr {
		p := st.Palette.Get()
		pr := prefs()
		text := p.Stage.Text
		if !p.StageControls {
			text = p.Text.Default
		}
		if pr.HighContrast {
			border := p.Border.Strong
			if p.StageControls {
				border = p.Stage.Icon
			}
			return s.Of(s.BorderWidth(theme.Rim), s.BorderColor(border), s.TextColor(text))
		}
		return s.Of(s.BorderWidth(0), s.TextColor(text))
	}))
}

// GlassControl applies interactive Liquid Glass to floating buttons, capsules,
// and dock triggers so they swell subtly on press and light their rim on hover.
func GlassControl(el ui.Element, st *theme.Store, tint func(theme.Palette) s.Color) ui.Element {
	prefs := ui.Current().Preferences
	return el.MaterialFunc(func() ui.Material {
		p := st.Palette.Get()
		base := p.Stage.Panel
		rim := p.Stage.Outline
		if !p.StageControls {
			base = p.Surface.Elevated
			rim = p.Border.Default
		}
		t := base.Alpha(theme.StageControlTint)
		if tint != nil {
			t = tint(p)
		}
		return studioGlass{
			style:       glass.Regular,
			tint:        t,
			fallback:    base,
			rim:         rim,
			clarity:     clampClarity(0.12),
			interactive: true,
		}
	}).Style(s.Dynamic(func() s.Attr {
		p := st.Palette.Get()
		pr := prefs()
		text := p.Stage.Text
		if !p.StageControls {
			text = p.Text.Default
		}
		if pr.HighContrast {
			return s.Of(s.BorderWidth(theme.Rim), s.BorderColor(p.Stage.Icon), s.TextColor(text))
		}
		return s.Of(s.BorderWidth(0), s.TextColor(text))
	}))
}

// GlassGroup creates a Liquid Glass container whose child panes merge smoothly
// along a shared bezel when close together (e.g. stage header pills and docks).
func GlassGroup(st *theme.Store, radius, merge float32) *glass.GroupElement {
	// Resolve at paint time in the enclosing native theme, including the
	// stage projection. Do not snapshot the selected accent on mount.
	base := s.Palette.Background
	if !st.Palette.Peek().StageControls {
		base = s.Palette.Surface
	}
	return glass.NewGroup(glass.Group{
		Style:   glass.Regular,
		Tint:    base.Alpha(theme.StageControlTint),
		Clarity: clampClarity(0.12),
		Radius:  radius,
		Merge:   merge,
	})
}

// clampClarity keeps the glass clarity parameter within MyGo's 0..1 range;
// the opaque fallback used for Reduce Transparency, high contrast and CPU
// test rendering does not depend on it.
func clampClarity(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ScrollFadeEdge paints a pass-through macOS-style scroll edge mask at the top
// or bottom of a ScrollView so scrolling content dissolves cleanly under chrome.
func ScrollFadeEdge(st *theme.Store, bottom, hard bool, height float32) ui.Element {
	pos := s.Top(0)
	if bottom {
		pos = s.Bottom(0)
	}
	return ui.Box().
		PassThrough(true).
		Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Right(0),
			pos,
			s.Height(height),
		).
		MaterialFunc(func() ui.Material {
			p := st.Palette.Get()
			bg := p.Stage.Panel
			if !p.StageControls {
				bg = p.Surface.Elevated
				if !p.Dark {
					bg = p.Surface.Background
				}
			}
			return glass.ScrollEdge{
				Hard:       hard,
				Bottom:     bottom,
				Background: bg,
			}
		})
}

func DockHandle(st *theme.Store, tr *ui.Transition, scale *ui.Animated, open func()) ui.Element {
	return GlassControl(ui.ButtonBase().Label("展开导播舱").Tooltip("展开导播舱 · Ctrl+B").OnClick(open), st, nil).Style(
		s.Position(s.Absolute), s.Right(theme.Space10), s.Top(s.Percent(50)), s.Padding(theme.Space10, 0), s.Direction(s.Vertical),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.Space06), s.Cursor(s.CursorPointer),
		s.FocusVisible(s.BorderColor(s.Palette.Accent)), ui.LivePose(ui.AnimatedPose{Scale: scale}), ui.Animate(tr),
		s.Enter(s.Opacity(0), s.X(theme.Space16)),
		s.Exit(s.Opacity(0), s.X(theme.Space12)),
		s.Dynamic(func() s.Attr {
			p := st.Palette.Get()
			m := st.Controls.Get()
			return s.Of(
				s.Width(m.AnchorSize), s.MinHeight(m.HeaderHeight), s.Radius(theme.Pill(m.HeaderHeight)), s.Y(-m.HeaderHeight/2),
				s.Hover(s.BorderColor(p.Stage.Focus), s.TextColor(p.Stage.Text)),
			)
		}))
}

// StagePill builds a Liquid Glass pane for the stage top bar, such as the
// on-air nameplate. Without onClick it renders a read-only nameplate.
func StagePill(st *theme.Store, label, tooltip string, onClick func(), body func()) ui.Element {
	clickable := onClick != nil
	var el ui.Element
	if clickable {
		el = ui.ButtonBase().Label(label).OnClick(onClick).Style(s.Cursor(s.CursorPointer), s.Pressed(s.Scale(0.97)))
		if tooltip != "" {
			el.Tooltip(tooltip)
		}
	} else {
		el = ui.Row().Label(label)
	}
	return el.Style(
		s.Direction(s.Horizontal),
		s.MaxWidth(260), s.Overflow(s.Clip),
		s.Padding(0, theme.Space12, 0, theme.Space08),
		s.Gap(theme.Space08),
		s.Align(s.Center),
		s.BorderWidth(0),
		s.Background(s.Transparent),
		ui.Animate(motion.DepthOverlay),
		s.Enter(s.Opacity(0), s.X(-6), s.Scale(0.96)),
		s.Exit(s.Opacity(0), s.Scale(0.96)),
		s.Dynamic(func() s.Attr {
			m := st.Controls.Get()
			sz := st.Settings.Get().UIFontSize
			p := st.Palette.Get()
			attr := s.Of(
				s.Height(m.Height),
				s.Radius(m.Height/2),
				s.FontSize(theme.TextSmall.Size(sz)),
				s.FixedLineHeight(theme.TextSmall.LineHeight(sz)),
				s.TextColor(p.Stage.Text),
			)
			if clickable {
				attr = s.Of(attr, s.Hover(s.Background(p.Stage.Hover)))
			}
			return attr
		}),
	).Children(body)
}
