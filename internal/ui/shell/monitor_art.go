package shell

import (
	"hash/fnv"
	"math"

	"github.com/azurenigmas/intercut/internal/ui/motion"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func familyIndex(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % uint32(len(theme.AllAccents)))
}

var fullArea = s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0))

func pulseDot(p *ui.Painter, x, y float32, col s.Color, period int64) {
	a := float32(.8)
	if period > 0 && !p.Preferences().ReduceMotion {
		a = .63 + .28*float32(math.Cos(2*math.Pi*float64(p.Now().UnixMilli()%period)/float64(period)))
		p.AnimationFrameRate(30)
	}
	p.Fill(ui.Rect{X: x - 3, Y: y - 3, W: 6, H: 6}, col.Alpha(a), 3)
}

func colorRim(st *State, radius float32, key func() string) {
	ui.Box().PassThrough(true).Style(fullArea, s.Radius(radius), s.BorderWidth(theme.Rim), ui.Animate(motion.ColorGlide), s.Dynamic(func() s.Attr {
		p := st.Theme.Palette.Get()
		if k := key(); k != "" {
			return s.BorderColor(p.FamilyOf(st.hue(k)).Foreground)
		}
		return s.BorderColor(p.Accent.Foreground)
	}))
}

func cornerMarks(p *ui.Painter, r ui.Rect, length float32, color s.Color) {
	cornerMarksWeighted(p, r, length, 1, color)
}

func cornerMarksWeighted(p *ui.Painter, r ui.Rect, length, stroke float32, color s.Color) {
	inset := stroke * 0.5
	for i := range 4 {
		x, y, sx, sy := r.X+inset, r.Y+inset, float32(1), float32(1)
		if i%2 != 0 {
			x, sx = r.X+r.W-inset, -1
		}
		if i/2 != 0 {
			y, sy = r.Y+r.H-inset, -1
		}
		p.Line(x, y, x+sx*length, y, stroke, color)
		p.Line(x, y, x, y+sy*length, stroke, color)
	}
}
