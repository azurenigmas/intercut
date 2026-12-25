// Package theme translates Intercut's semantic material system into MyGo's
// native ui.Theme and reactive Palette signals.
package theme

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

// Settings holds the user's presentation preferences.
type Settings struct {
	Appearance Appearance
	Accent     Accent
	UIFontSize float32
}

// DefaultSettings returns Intercut's default dark studio presentation.
func DefaultSettings() Settings {
	return Settings{
		Appearance: Starfield,
		Accent:     Halo,
		UIFontSize: DefaultUIFontSize,
	}
}

// Normalized clamps font size and fills zero fields with safe defaults.
func (s Settings) Normalized() Settings {
	if s.Appearance != Daybreak {
		s.Appearance = Starfield
	}
	if int(s.Accent) >= len(AllAccents) {
		s.Accent = Halo
	}
	if s.UIFontSize <= 0 {
		s.UIFontSize = DefaultUIFontSize
	}
	s.UIFontSize = max(MinUIFontSize, min(MaxUIFontSize, s.UIFontSize))
	return s
}

// Palette resolves the full semantic palette for these settings.
func (s Settings) Palette() Palette {
	n := s.Normalized()
	return Resolve(n.Appearance, n.Accent)
}

// MyGoTheme projects the semantic palette onto MyGo's built-in 20-token
// ui.Theme so native controls, tooltips, scrollbars, and focus rings match
// Intercut seamlessly.
func (s Settings) MyGoTheme() *ui.Theme {
	n := s.Normalized()
	return n.nativeTheme(Resolve(n.Appearance, n.Accent))
}

func (n Settings) nativeTheme(p Palette) *ui.Theme {
	t := ui.DarkTheme()
	if !p.Dark {
		t = ui.LightTheme()
	}
	k := scaleFactor(n.UIFontSize)
	t.Dark = p.Dark
	t.Background = p.Surface.Background
	t.Surface = p.Element.Background
	t.SurfaceHover = p.Element.Hover
	t.SurfacePressed = p.Element.Pressed
	t.Border = p.Border.Default
	t.BorderStrong = p.Border.Strong
	t.Text = p.Text.Default
	t.TextMuted = p.Text.Muted
	t.Accent = p.Accent.Foreground
	t.AccentHover = p.Accent.Hover
	t.AccentPressed = p.Accent.Pressed
	t.AccentText = p.Accent.OnAccent
	t.InactiveAccent = p.Text.Muted
	t.Danger = p.Status.Danger.Foreground
	t.Warning = p.Status.Warning.Foreground
	t.Success = p.Status.Success.Foreground
	t.Selection = p.Accent.Muted
	t.Focus = p.Border.Focused
	t.FocusRingWidth = 1.5
	t.FocusRingOffset = 1.5
	t.Scrollbar = p.Scrollbar.Thumb
	t.ScrollbarWidth = 6 * k
	t.Inverse = p.Surface.Inverse
	t.InverseText = p.Text.OnInverse
	if p.StageControls && !p.Dark {
		base := Resolve(p.Appearance, p.AccentKind)
		t.Inverse = base.Surface.Inverse
		t.InverseText = base.Text.OnInverse
	}
	t.Radius = DefaultControls.Radius * k
	t.Spacing = Space04 * k
	t.FontSize = n.UIFontSize
	t.Font = UIFontFamily
	t.TooltipDelay = 520 * time.Millisecond
	return t
}

// HexBackground formats the resolved optical backdrop color as #rrggbb for
// initial OS window creation before the first GPU frame paints.
func (s Settings) HexBackground() string {
	bg := s.Palette().Surface.VignetteEdge
	return fmt.Sprintf("#%02x%02x%02x", bg.R, bg.G, bg.B)
}

// Store is the reactive theme controller shared across a window.
type Store struct {
	Settings *ui.Signal[Settings]
	Palette  *ui.Memo[Palette]
	Controls *ui.Memo[ControlMetrics]
}

// NewStore creates a reactive theme store initialized with initial.
func NewStore(initial Settings) *Store {
	sig := ui.NewSignal(initial.Normalized())
	pal := ui.NewMemo(func() Palette {
		return sig.Get().Palette()
	})
	ctrl := ui.NewMemo(func() ControlMetrics {
		return DefaultControls.Scaled(sig.Get().UIFontSize)
	})
	return &Store{
		Settings: sig,
		Palette:  pal,
		Controls: ctrl,
	}
}

// ForStage projects the reusable controls onto the video overlay palette.
func (st *Store) ForStage() *Store {
	return &Store{Settings: st.Settings, Controls: st.Controls, Palette: ui.NewMemo(func() Palette {
		p := st.Palette.Get()
		v := p.Stage
		p.StageControls = true
		p.Surface.Background, p.Surface.Panel, p.Surface.Elevated = v.Panel, v.Panel, v.Card
		p.Surface.Inset, p.Surface.Inverse = v.Track, v.Selected
		p.Text.Default, p.Text.Heading, p.Text.Muted, p.Text.OnInverse = v.Text, v.Text, v.Muted, v.Text
		p.Icon.Default, p.Icon.Muted = v.Text, v.Icon
		p.Border.Default, p.Border.Subtle, p.Border.Strong = v.Outline, v.Divider, v.Focus
		p.Border.Focused = p.Accent.Foreground
		p.Element = ElementColors{Background: v.Track, Hover: v.Hover, Pressed: v.Selected}
		p.Ghost.Hover, p.Ghost.Pressed = v.Hover, v.Selected
		return p
	})}
}

// NativeTheme gives a locally themed MyGo control the store's resolved colors.
func (st *Store) NativeTheme() *ui.Theme {
	return st.Settings.Get().nativeTheme(st.Palette.Get())
}

// Bind installs a reactive Effect that keeps MyGo's active window theme in
// sync with Settings. Call once at the root of the window's ui.View.
func (st *Store) Bind(c *ui.Context) {
	ui.Effect(func() {
		c.SetTheme(st.NativeTheme())
	})
}

// SetAppearance selects between Starfield (dark) and Daybreak (light).
func (st *Store) SetAppearance(a Appearance) {
	st.Settings.Update(func(cur Settings) Settings {
		cur.Appearance = a
		return cur.Normalized()
	})
}

// SetAccent selects one of the six Cosmofi accent families.
func (st *Store) SetAccent(a Accent) {
	st.Settings.Update(func(cur Settings) Settings {
		cur.Accent = a
		return cur.Normalized()
	})
}

// SetUIFontSize updates the global UI typography and control metric scale.
func (st *Store) SetUIFontSize(size float32) {
	st.Settings.Update(func(cur Settings) Settings {
		cur.UIFontSize = size
		return cur.Normalized()
	})
}
