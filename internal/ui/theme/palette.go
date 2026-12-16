package theme

import (
	"math"

	s "github.com/egoist/mygo/style"
)

// Appearance identifies the theme in existing settings.
type Appearance uint8

const (
	Starfield Appearance = iota + 1
	Daybreak             // Legacy value. Resolve treats it as Starfield.
)

func (a Appearance) Label() string {
	return "星野"
}

// Accent selects one of the six low-saturation Cosmofi-grade hue families.
// The same six families also serve as harmonious broadcaster identity colors.
type Accent uint8

const (
	Halo Accent = iota
	Afterglow
	Remnant
	Unripe
	Life
	Regolith
)

var AllAccents = [...]Accent{Halo, Afterglow, Remnant, Unripe, Life, Regolith}

func (a Accent) Label() string {
	switch a {
	case Halo:
		return "光晕"
	case Afterglow:
		return "余晖"
	case Remnant:
		return "残星"
	case Unripe:
		return "青苔"
	case Life:
		return "翠生"
	case Regolith:
		return "暖砂"
	default:
		return "光晕"
	}
}

// Family holds the four calibrated roles of one hue.
type Family struct {
	Surface    s.Color
	Muted      s.Color
	Foreground s.Color
	Emphasis   s.Color
}

// Disciplined state and tint alpha ramps (ink laid over whatever surface a
// control stands on, never ad-hoc grays).
const (
	StateHover   float32 = 0.08
	StatePressed float32 = 0.12
	StateChosen  float32 = 0.16

	TintHint   float32 = 0.08
	TintFill   float32 = 0.16
	TintStrong float32 = 0.85
)

type Surfaces struct {
	Background s.Color
	Stage      s.Color
	Panel      s.Color
	Elevated   s.Color
	Inset      s.Color
	Chosen     s.Color
	Inverse    s.Color
	Backdrop   s.Color
	VideoWell  s.Color
}

type TextColors struct {
	Default   s.Color
	Heading   s.Color
	Muted     s.Color
	OnInverse s.Color
}

type IconColors struct {
	Default s.Color
	Muted   s.Color
	Accent  s.Color
}

type BorderColors struct {
	Default  s.Color
	Subtle   s.Color
	Strong   s.Color
	Focused  s.Color
	Selected s.Color
}

type ElementColors struct {
	Background s.Color
	Hover      s.Color
	Pressed    s.Color
}

type AccentColors struct {
	Foreground s.Color
	Hover      s.Color
	Pressed    s.Color
	Hint       s.Color
	Tint       s.Color
	Muted      s.Color
	Strong     s.Color
	OnAccent   s.Color
}

type StatusColor struct {
	Foreground s.Color
	Background s.Color
	Border     s.Color
}

type StatusColors struct {
	Info    StatusColor
	Warning StatusColor
	Success StatusColor
	Danger  StatusColor
}

type ScrollbarColors struct {
	Thumb      s.Color
	ThumbHover s.Color
}

// StageColors describes warm-obsidian translucent surfaces that sit above a
// changing video backdrop while maintaining WCAG AA contrast over both black
// and white broadcast frames.
type StageColors struct {
	Canvas, Panel, Track, Card, Hover, Selected s.Color
	Outline, Divider, Focus                     s.Color
	Text, Muted, Icon                           s.Color
}

const (
	StageFrostOpacity float32 = 0.88
	StageGlassTint    float32 = 0.78
	StageControlTint  float32 = 0.68
)

// Palette is the complete resolved semantic color sheet for one appearance and
// accent family.
type Palette struct {
	Dark       bool
	Appearance Appearance
	AccentKind Accent
	Surface    Surfaces
	Text       TextColors
	Icon       IconColors
	Border     BorderColors
	Element    ElementColors
	Ghost      ElementColors
	Accent     AccentColors
	Status     StatusColors
	Scrollbar  ScrollbarColors
	Families   [len(AllAccents)]Family

	Stage         StageColors
	StageControls bool
}

type rawScheme struct {
	background    s.Color
	stage         s.Color
	elevated      s.Color
	inset         s.Color
	videoWell     s.Color
	vignetteEdge  s.Color
	borderDefault s.Color
	borderSubtle  s.Color
	textPrimary   s.Color
	textEmphasis  s.Color
	textMuted     s.Color
	scrollThumb   s.Color
	scrollHover   s.Color
	backdrop      s.Color
	families      [len(AllAccents)]Family
}

var starfieldScheme = rawScheme{
	background:    s.Hex("#171716"),
	stage:         s.Hex("#1b1b19"),
	elevated:      s.Hex("#252423"),
	inset:         s.Hex("#21201f"),
	videoWell:     s.Hex("#111110"),
	vignetteEdge:  s.Hex("#0b0b0a"),
	borderDefault: s.Hex("#2c2c2a"),
	borderSubtle:  s.Hex("#262624"),
	textPrimary:   s.Hex("#c1bfb3"),
	textEmphasis:  s.Hex("#d9d7cd"),
	textMuted:     s.Hex("#92918b"),
	scrollThumb:   s.Hex("#3e3d3a"),
	scrollHover:   s.Hex("#565552"),
	backdrop:      s.RGBA(10, 10, 9, 0.56),
	families: [len(AllAccents)]Family{
		Halo:      {Surface: s.Hex("#2d2c3b"), Muted: s.Hex("#58566f"), Foreground: s.Hex("#a19ec2"), Emphasis: s.Hex("#8a83b0")},
		Afterglow: {Surface: s.Hex("#3b2828"), Muted: s.Hex("#955b5d"), Foreground: s.Hex("#dc8789"), Emphasis: s.Hex("#ce7076")},
		Remnant:   {Surface: s.Hex("#39282f"), Muted: s.Hex("#855b70"), Foreground: s.Hex("#c88da5"), Emphasis: s.Hex("#bc728f")},
		Unripe:    {Surface: s.Hex("#2d301f"), Muted: s.Hex("#5b6148"), Foreground: s.Hex("#a0a77b"), Emphasis: s.Hex("#8b965c")},
		Life:      {Surface: s.Hex("#21322a"), Muted: s.Hex("#4b6a5a"), Foreground: s.Hex("#7dad96"), Emphasis: s.Hex("#539579")},
		Regolith:  {Surface: s.Hex("#382b1f"), Muted: s.Hex("#735940"), Foreground: s.Hex("#bd9976"), Emphasis: s.Hex("#b78658")},
	},
}

// Resolve builds the semantic Palette for appearance and accent.
func Resolve(_ Appearance, accent Accent) Palette {
	raw := starfieldScheme
	if int(accent) >= len(raw.families) {
		accent = Halo
	}
	fam := raw.families[accent]
	ink := raw.textPrimary
	emphasis := raw.textEmphasis

	makeStatus := func(f Family) StatusColor {
		return StatusColor{
			Foreground: f.Foreground,
			Background: f.Surface,
			Border:     f.Muted.Alpha(0.55),
		}
	}

	accentHover := fam.Foreground.Mix(emphasis, 0.14)
	accentPressed := fam.Emphasis

	stagePanel := raw.background.Mix(raw.videoWell, 0.38).Mix(fam.Surface, .10)
	stageMuted := raw.textMuted.Mix(ink, 0.58)
	stage := StageColors{
		Canvas:   raw.videoWell,
		Panel:    stagePanel,
		Track:    emphasis.Alpha(0.05),
		Card:     emphasis.Alpha(0.045),
		Hover:    emphasis.Alpha(StateHover + 0.015),
		Selected: fam.Foreground.Alpha(StatePressed + 0.05),
		Outline:  emphasis.Alpha(0.09),
		Divider:  emphasis.Alpha(0.055),
		Focus:    fam.Foreground.Mix(emphasis, 0.35).Alpha(0.45),
		Text:     emphasis.Alpha(0.96),
		Muted:    stageMuted,
		Icon:     stageMuted.Mix(ink, 0.32),
	}

	return Palette{
		Dark:       true,
		Appearance: Starfield,
		AccentKind: accent,
		Surface: Surfaces{
			Background: raw.background,
			Stage:      raw.stage,
			Panel:      raw.background,
			Elevated:   raw.elevated,
			Inset:      raw.inset,
			Chosen:     ink.Alpha(StateChosen).Over(raw.background),
			Inverse:    emphasis,
			Backdrop:   raw.backdrop,
			VideoWell:  raw.videoWell,
		},
		Text: TextColors{
			Default:   ink,
			Heading:   emphasis,
			Muted:     raw.textMuted,
			OnInverse: raw.background,
		},
		Icon: IconColors{
			Default: ink,
			Muted:   raw.textMuted,
			Accent:  fam.Foreground,
		},
		Border: BorderColors{
			Default:  raw.borderDefault,
			Subtle:   raw.borderSubtle,
			Strong:   raw.borderDefault.Mix(ink, 0.25),
			Focused:  fam.Foreground,
			Selected: fam.Foreground,
		},
		Element: ElementColors{
			Background: raw.inset,
			Hover:      ink.Alpha(StateHover).Over(raw.inset),
			Pressed:    ink.Alpha(StatePressed).Over(raw.inset),
		},
		Ghost: ElementColors{
			Background: s.Transparent,
			Hover:      ink.Alpha(StateHover),
			Pressed:    ink.Alpha(StatePressed),
		},
		Accent: AccentColors{
			Foreground: fam.Foreground,
			Hover:      accentHover,
			Pressed:    accentPressed,
			Hint:       fam.Foreground.Alpha(TintHint),
			Tint:       fam.Foreground.Alpha(TintFill),
			Muted:      fam.Surface,
			Strong:     fam.Foreground.Alpha(TintStrong),
			OnAccent:   contrastText(fam.Foreground, raw.background, raw.stage),
		},
		Status: StatusColors{
			Info:    makeStatus(raw.families[Halo]),
			Warning: makeStatus(raw.families[Regolith]),
			Success: makeStatus(raw.families[Life]),
			Danger:  makeStatus(raw.families[Afterglow]),
		},
		Scrollbar: ScrollbarColors{
			Thumb:      raw.scrollThumb,
			ThumbHover: raw.scrollHover,
		},
		Families: raw.families,
		Stage:    stage,
	}
}

// FamilyOf returns a deterministic, harmonious broadcaster identity color
// family for an arbitrary index.
func (p Palette) FamilyOf(index int) Family {
	n := len(p.Families)
	i := ((index % n) + n) % n
	return p.Families[i]
}

// contrastText picks whichever candidate yields higher WCAG contrast on bg.
func contrastText(bg, darkCand, lightCand s.Color) s.Color {
	if contrastRatio(bg, darkCand) >= contrastRatio(bg, lightCand) {
		return darkCand
	}
	return lightCand
}

func contrastRatio(a, b s.Color) float64 {
	la := relLuminance(a)
	lb := relLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func relLuminance(c s.Color) float64 {
	lin := func(u uint8) float64 {
		v := float64(u) / 255.0
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}
