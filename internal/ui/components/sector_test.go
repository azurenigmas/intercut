package components

import (
	"image"
	"math"
	"testing"

	"github.com/azurenigmas/intercut/internal/ui/icons"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderSectorIcon(svg *ui.SVG, tile ui.Rect, bounded bool, w, h, scale float32) *image.RGBA {
	return ui.RenderDraw(int(w), int(h), scale, func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, s.RGBA(0, 0, 0, 255), 0)
		if bounded {
			sectorIcon(p, svg, tile, s.RGBA(255, 255, 255, 255))
		} else {
			p.Icon(svg, tile, s.RGBA(255, 255, 255, 255))
		}
	})
}

// The bounded mask must keep the icon's position, coverage and overall shape
// at both 1x and 2.5x while avoiding a full-size mask rasterization.
func TestSectorIconBoundedMaskFidelity(t *testing.T) {
	for _, tc := range []struct {
		name  string
		svg   *ui.SVG
		tile  ui.Rect
		w, h  float32
		scale float32
	}{
		{"left-2.5x", icons.Settings.SVG(), ui.Rect{X: 20, Y: 30, W: 352, H: 352}, 420, 420, 2.5},
		{"left-1x", icons.Settings.SVG(), ui.Rect{X: 20.4, Y: 30.6, W: 352, H: 352}, 400, 400, 1},
		{"moved-2.5x", icons.Heart.SVG(), ui.Rect{X: 40.3, Y: 41.7, W: 352, H: 352}, 460, 460, 2.5},
		{"small-direct", icons.Info.SVG(), ui.Rect{X: 12.5, Y: 12.5, W: 144, H: 144}, 180, 180, 2.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := renderSectorIcon(tc.svg, tc.tile, false, tc.w, tc.h, tc.scale)
			got := renderSectorIcon(tc.svg, tc.tile, true, tc.w, tc.h, tc.scale)
			if ref.Bounds() != got.Bounds() {
				t.Fatalf("bounds %v vs %v", ref.Bounds(), got.Bounds())
			}
			var sum, sum2, refSum, gotSum, refX, gotX, refY, gotY float64
			n := 0
			b := ref.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					r, g := ref.RGBAAt(x, y), got.RGBAAt(x, y)
					for _, d := range [3]float64{float64(r.R) - float64(g.R), float64(r.G) - float64(g.G), float64(r.B) - float64(g.B)} {
						ad := math.Abs(d)
						sum += ad
						sum2 += ad * ad
						n++
					}
					rv, gv := float64(r.R), float64(g.R)
					refSum, refX, refY = refSum+rv, refX+rv*(float64(x)+.5), refY+rv*(float64(y)+.5)
					gotSum, gotX, gotY = gotSum+gv, gotX+gv*(float64(x)+.5), gotY+gv*(float64(y)+.5)
				}
			}
			mean, rmse := sum/float64(n), math.Sqrt(sum2/float64(n))
			dx, dy := gotX/gotSum-refX/refSum, gotY/gotSum-refY/refSum
			ink := gotSum / refSum
			if math.Abs(dx) > 0.15 || math.Abs(dy) > 0.15 {
				t.Fatalf("centroid moved by %.3f, %.3f px", dx, dy)
			}
			if math.Abs(ink-1) > 0.005 {
				t.Fatalf("ink changed by %.4f", ink-1)
			}
			if mean > 3 || rmse > 15 {
				t.Fatalf("rendering diverged: mean=%.3f rmse=%.3f", mean, rmse)
			}
		})
	}
}
