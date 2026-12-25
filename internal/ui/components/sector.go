package components

import (
	"math"

	"github.com/azurenigmas/intercut/internal/ui/icons"
	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type Sector int

const (
	Left Sector = iota
	Right
	Bottom
)

// The same three half-lines define the hit regions and the gradient edges.
const slope = .57735027

func sectorAt(x, y float32) Sector {
	if y >= max(x, -x)*slope {
		return Bottom
	}
	if x < 0 {
		return Left
	}
	return Right
}

func (side Sector) vertex(r ui.Rect, t float32) ui.Point {
	v := ui.Point{X: r.W / 2, Y: r.H / 2}
	switch side {
	case Left:
		v.X += t * (r.W/2 + theme.Rim)
		v.Y += t * (r.H/2 + theme.Rim)
	case Right:
		v.X -= t * (r.W/2 + theme.Rim)
		v.Y += t * (r.H/2 + theme.Rim)
	case Bottom:
		v.Y -= t * (r.H/2 + slope*r.W/2 + theme.Rim)
	}
	return v
}

func (side Sector) tile(r ui.Rect) ui.Rect {
	size := min(408, r.W*.33, r.H*.44)
	x, y := r.X-.55*size, r.Y+r.H*.39-size/2
	switch side {
	case Right:
		// Keep the notch and pointed end inside the window, even at rest.
		size *= .82
		x, y = r.X+r.W-.71*size, r.Y+r.H*.39-size/2
	case Bottom:
		size = min(144, r.H*.18, r.W*.16)
		x, y = r.X+(r.W-size)/2, r.Y+r.H-size-r.H*.043
	}
	return ui.Rect{X: x, Y: y, W: size, H: size}
}

// A transformed thin rectangle stays a single GPU fill even on long diagonals.
// Stroking the same diagonal as a path rasterizes its bounding box.
func sectorRay(p *ui.Painter, origin, d ui.Point, start, length float32, ink s.Color) {
	p.Transform(ui.Matrix{A: d.X, B: d.Y, C: -d.Y, D: d.X, X: origin.X, Y: origin.Y}, func() {
		p.FillGradient(ui.Rect{X: start, W: length, H: theme.Rim}, ui.LinearGradient{
			Angle: 90, From: ink.Alpha(0), To: ink, End: .13,
		}, 0)
	})
}

func (side Sector) paint(p *ui.Painter, r ui.Rect, bg, border, ink s.Color, v, h float32) {
	if v >= 1 {
		p.Fill(r, bg, 0)
		return
	}
	vertex := side.vertex(r, v)
	if v > 0 || h > 0 {
		// One conic fill. There is no path coverage bitmap to regenerate
		// when the vertex moves outside the window.
		tint := bg.Mix(ink, .16*h*(1-v))
		tint = tint.Alpha(min(1, 2*v+.28*h))
		p.FillConicGradient(r, ui.ConicGradient{
			Center: ui.Point{X: vertex.X / r.W, Y: vertex.Y / r.H},
			Angle:  [...]float32{120, -120, 0}[side],
			Stops: []ui.GradientStop{
				{At: 1.0 / 3, Color: s.Transparent}, {At: 1.0 / 3, Color: tint},
				{At: 2.0 / 3, Color: tint}, {At: 2.0 / 3, Color: s.Transparent},
			},
		}, 0)
	}
	rays := [...]ui.Point{{Y: -1}, {X: .8660254, Y: .5}, {X: -.8660254, Y: .5}}
	origin := ui.Point{X: r.X + vertex.X, Y: r.Y + vertex.Y}
	length := float32(math.Hypot(float64(r.W), float64(r.H)))
	color := border.Mix(ink, h*.55).Alpha(.58 + .35*h)
	for i, d := range rays {
		// The third ray shares the moving vertex, fading into the corner
		// while the two edges of the selected sector push out.
		if v == 0 && i != int(side) {
			continue
		}
		rayColor := color
		if v > 0 && i == int((side+1)%3) {
			if v >= .5 {
				continue
			}
			rayColor = border.Alpha(.58 * (1 - 2*v))
		}
		start := min(224, r.W*.25) * (1 - v)
		if d.X == 0 {
			start *= .46
		}
		sectorRay(p, origin, d, start, length, rayColor)
	}
}

// sectorIconMaskMax bounds the rasterized mask of the large decorative sector
// icons in physical pixels. On high-DPI windows the full tile would rasterize
// an oversized mask on every cold start; a mask near this size is scaled back
// up over the tile by the painter instead.
const sectorIconMaskMax = 224

// snapDevice rounds a DIP coordinate to MyGo's device-pixel grid, matching how
// Painter.Icon snaps the rect it paints.
func snapDevice(v, scale float32) float32 {
	return float32(math.Floor(float64(v*scale) + 0.5 + 1e-3))
}

// sectorIcon paints the decorative SVG into a small, pixel-aligned mask and
// transforms it over the tile's snapped device rect, so size, position and
// pose stay identical while the mask stays bounded.
func sectorIcon(p *ui.Painter, svg *ui.SVG, tile ui.Rect, ink s.Color) {
	scale := p.Scale()
	if scale <= 0 {
		scale = 1
	}
	x0, y0 := snapDevice(tile.X, scale), snapDevice(tile.Y, scale)
	x1, y1 := snapDevice(tile.X+tile.W, scale), snapDevice(tile.Y+tile.H, scale)
	w, h := x1-x0, y1-y0
	if w <= sectorIconMaskMax && h <= sectorIconMaskMax {
		p.Icon(svg, tile, ink)
		return
	}
	maskW := min(w, float32(sectorIconMaskMax))
	maskH := min(h, float32(sectorIconMaskMax))
	p.Transform(ui.Matrix{
		A: w / maskW,
		D: h / maskH,
		X: x0 / scale,
		Y: y0 / scale,
	}, func() {
		p.Icon(svg, ui.Rect{W: maskW / scale, H: maskH / scale}, ink)
	})
}

// SectorScene lets the three buttons follow the same navigation playhead.
type SectorScene struct {
	accent, bg, border *ui.AnimatedColor
	moving             *ui.Memo[bool]
	Home               func() bool
	Expand, Visibility func() float32
}

func NewSectorScene(st *theme.Store, home func() bool, expand, visibility func() float32) SectorScene {
	anim := motion.GlideColor(motion.Theme)
	return SectorScene{Home: home, Expand: expand, Visibility: visibility,
		accent: ui.AnimateColorTo(func() s.Color { return st.Palette.Get().Accent.Foreground }, anim),
		bg:     ui.AnimateColorTo(func() s.Color { return st.Palette.Get().Surface.Background }, anim),
		border: ui.AnimateColorTo(func() s.Color { return st.Palette.Get().Border.Strong }, anim),
		moving: ui.NewMemo(func() bool { return expand() > 0 }),
	}
}

func (scene SectorScene) Button(st *theme.Store, side Sector, label string, icon icons.Name, active func() bool, open func()) {
	c := ui.Current()
	hover, focus := ui.NewSignal(false), ui.NewSignal(false)
	intensity := motion.Highlight(func() bool { return scene.Home() && (hover.Get() || focus.Get()) })
	accent := scene.accent
	// The three sectors are visible and clickable from the very first frame.
	button := ui.ButtonBase().Label(label).Tooltip(label).Disabled(func() bool { return !scene.Home() }).DimDisabled(false).
		OnHover(hover.Set).OnFocus(focus.Set).OnClick(open).
		HitTest(func(x, y float32, r ui.Rect) bool {
			return ui.Untrack(scene.Home) && sectorAt(x-r.X-r.W/2, y-r.Y-r.H/2) == side
		}).Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.Cursor(s.CursorPointer))
	button.Children(func() {
		// Keep the first paint above the renderer's zero-alpha culling
		// threshold so the large SVGs are rasterized before the pen is moving.
		lines := ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			ui.LiveOpacity(func() float32 {
				if active() && scene.moving.Get() {
					return 1
				}
				return scene.Visibility()
			})).Draw(func(p *ui.Painter, r ui.Rect) {
			if r.Empty() {
				return
			}
			v := ui.Untrack(scene.Expand)
			if v > 0 && !ui.Untrack(active) {
				return
			}
			side.paint(p, r, scene.bg.Peek(), scene.border.Peek(), accent.Peek(), v, intensity.Peek())
		})
		ui.Effect(func() {
			if active() {
				scene.Expand()
			} else {
				scene.moving.Get()
			}
			intensity.Get()
			accent.Get()
			scene.bg.Get()
			scene.border.Get()
			lines.Repaint()
		})
		art := ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Right(0),
			ui.LiveOpacity(scene.Visibility),
			ui.LivePose(func() s.Transform {
				if c.Preferences().ReduceMotion {
					return s.Transform{}
				}
				depart := 1 - scene.Visibility()
				t := theme.Space16*intensity.Get() - theme.Space32*1.45*depart
				sc := 1 + 0.05*depart
				switch side {
				case Right:
					return s.Transform{X: -t, Scale: sc}
				case Bottom:
					return s.Transform{Y: -t * .65, Scale: sc}
				default:
					return s.Transform{X: t, Scale: sc}
				}
			})).Draw(func(p *ui.Painter, r ui.Rect) {
			h := intensity.Peek()
			alpha := float32(.34) + .34*h
			if p.Preferences().HighContrast || focus.Peek() {
				alpha += .32
			}
			sectorIcon(p, icon.SVG(), side.tile(r), st.Palette.Peek().Text.Muted.Mix(accent.Peek(), h).Alpha(alpha))
		})
		ui.Effect(func() { intensity.Get(); accent.Get(); focus.Get(); st.Palette.Get(); art.Repaint() })
	})
}
