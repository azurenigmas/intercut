package theme

// Reference typography families on Windows 11 with crisp CJK fallback.
const (
	UIFontFamily   = "Segoe UI Variable Text, Segoe UI Variable, Segoe UI, Microsoft YaHei UI, sans-serif"
	MonoFontFamily = "Cascadia Mono, Consolas, Microsoft YaHei UI, monospace"
	// FigureFontFamily sets clocks, scores and counts in the UI face with
	// tabular numerals (pair with FontFeatures("tnum")), so figures align
	// without the code-editor look of a monospace face.
	FigureFontFamily = "Segoe UI Variable Display, Segoe UI Variable, Segoe UI, Microsoft YaHei UI, sans-serif"
)

// Reference UI size and bounds.
const (
	MinUIFontSize     float32 = 12
	DefaultUIFontSize float32 = 14
	MaxUIFontSize     float32 = 20
)

// Rim is the hairline border width used across framed surfaces and controls.
const Rim float32 = 1

// Spacing tokens in DIPs at the reference UI scale.
const (
	Space02 float32 = 2
	Space04 float32 = 4
	Space06 float32 = 6
	Space08 float32 = 8
	Space10 float32 = 10
	Space12 float32 = 12
	Space16 float32 = 16
	Space20 float32 = 20
	Space24 float32 = 24
	Space32 float32 = 32
)

// LayoutMetrics defines the structural chrome geometry of the main window.
type LayoutMetrics struct {
	Titlebar           float32
	StatusBar          float32
	ChromeGutter       float32
	ContentGutter      float32
	DockOffset         float32
	InspectorWidth     float32
	DockMinWidth       float32
	DockMaxWidth       float32
	CompactStageMargin float32
	SettingsMaxWidth   float32
	SettingsMaxHeight  float32
	PiPMaxWidth        float32
}

// DefaultLayout is the reference window geometry at DefaultUIFontSize.
var DefaultLayout = LayoutMetrics{
	Titlebar:           40,
	StatusBar:          28,
	ChromeGutter:       12,
	ContentGutter:      20,
	DockOffset:         18,
	InspectorWidth:     320,
	DockMinWidth:       320,
	DockMaxWidth:       360,
	CompactStageMargin: 440,
	SettingsMaxWidth:   620,
	SettingsMaxHeight:  690,
	PiPMaxWidth:        208,
}

// ControlMetrics defines control sizing, icon proportions, and corner radii.
type ControlMetrics struct {
	Height            float32
	InlineHeight      float32
	HeaderHeight      float32
	SheetHeaderHeight float32
	AnchorSize        float32
	AvatarSize        float32
	TallySize         float32
	Icon              float32
	RowIcon           float32
	InlineIcon        float32
	Radius            float32
	InnerRadius       float32
	PillRadius        float32
	BadgeHeight       float32
	RowHeight         float32
	PanelRadius       float32
	DockRadius        float32
}

// DefaultControls is the reference control geometry at DefaultUIFontSize.
var DefaultControls = ControlMetrics{
	Height:            32,
	InlineHeight:      26,
	HeaderHeight:      44,
	SheetHeaderHeight: 52,
	AnchorSize:        34,
	AvatarSize:        28,
	TallySize:         7,
	Icon:              16,
	RowIcon:           15,
	InlineIcon:        13,
	Radius:            10,
	InnerRadius:       7,
	PillRadius:        18,
	BadgeHeight:       20,
	RowHeight:         40,
	PanelRadius:       18,
	DockRadius:        20,
}

// Scaled returns ControlMetrics proportionally scaled to fontSize.
func (m ControlMetrics) Scaled(fontSize float32) ControlMetrics {
	k := scaleFactor(fontSize)
	return ControlMetrics{
		Height:            m.Height * k,
		InlineHeight:      m.InlineHeight * k,
		HeaderHeight:      m.HeaderHeight * k,
		SheetHeaderHeight: m.SheetHeaderHeight * k,
		AnchorSize:        m.AnchorSize, // Keep anchor geometry fixed for crisp hit area & glyph alignment.
		AvatarSize:        m.AvatarSize * k,
		TallySize:         m.TallySize,
		Icon:              m.Icon * k,
		RowIcon:           m.RowIcon * k,
		InlineIcon:        m.InlineIcon * k,
		Radius:            m.Radius * k,
		InnerRadius:       m.InnerRadius * k,
		PillRadius:        m.PillRadius * k,
		BadgeHeight:       m.BadgeHeight * k,
		RowHeight:         m.RowHeight * k,
		PanelRadius:       m.PanelRadius * k,
		DockRadius:        m.DockRadius * k,
	}
}

// TextSize names the disciplined chrome typography hierarchy.
type TextSize uint8

const (
	TextDisplay TextSize = iota + 1
	TextHeadline
	TextSubhead
	TextBody
	TextLabel
	TextSmall
	TextCaption
)

// Size returns the font size in DIPs for the given scale.
func (t TextSize) Size(uiFontSize float32) float32 {
	k := scaleFactor(uiFontSize)
	switch t {
	case TextDisplay:
		return 22 * k
	case TextHeadline:
		return 17 * k
	case TextSubhead:
		return 15 * k
	case TextBody:
		return 14 * k
	case TextLabel:
		return 13 * k
	case TextSmall:
		return 12 * k
	case TextCaption:
		return 11 * k
	default:
		return 13 * k
	}
}

// LineHeight returns the paired fixed line height in DIPs.
func (t TextSize) LineHeight(uiFontSize float32) float32 {
	k := scaleFactor(uiFontSize)
	switch t {
	case TextDisplay:
		return 28 * k
	case TextHeadline:
		return 24 * k
	case TextSubhead:
		return 22 * k
	case TextBody:
		return 20 * k
	case TextLabel:
		return 18 * k
	case TextSmall:
		return 16 * k
	case TextCaption:
		return 15 * k
	default:
		return 18 * k
	}
}

func scaleFactor(uiFontSize float32) float32 {
	if uiFontSize <= 0 {
		return 1
	}
	return uiFontSize / DefaultUIFontSize
}
