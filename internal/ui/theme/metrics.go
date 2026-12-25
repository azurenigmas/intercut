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

	// Stage popover widths are the only widths callers may pass to a stage
	// popover panel, so no shell file ever writes a magic number again.
	StagePopoverCompact float32 // 紧凑舞台（compactStage）弹层宽
	StagePopoverNarrow  float32 // 清晰度弹层宽
	StagePopoverWide    float32 // 播放延迟与高能回看弹层宽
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

	StagePopoverCompact: 224,
	StagePopoverNarrow:  304,
	StagePopoverWide:    360,
}

// ControlMetrics defines control sizing, icon proportions, spacing scale and
// corner radii. Radii form a layered scale: pill/circle controls use half
// their height, ordinary buttons and segmented tracks use a modest radius
// (12 DIP at the reference size) that scales with height, and nested shapes
// stay concentric with their container.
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
	// Scale is the typography ratio (fontSize / DefaultUIFontSize) used to
	// scale padding, gaps and nested radii. Zero is treated as 1.
	Scale float32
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
	Radius:            12,
	InnerRadius:       9,
	PillRadius:        16,
	BadgeHeight:       20,
	RowHeight:         40,
	PanelRadius:       18,
	DockRadius:        21,
	Scale:             1,
}

// Scaled returns ControlMetrics proportionally scaled to fontSize.
func (m ControlMetrics) Scaled(fontSize float32) ControlMetrics {
	k := scaleFactor(fontSize)
	height := m.Height * k
	radius := m.Radius * k
	return ControlMetrics{
		Height:            height,
		InlineHeight:      m.InlineHeight * k,
		HeaderHeight:      m.HeaderHeight * k,
		SheetHeaderHeight: m.SheetHeaderHeight * k,
		AnchorSize:        m.AnchorSize, // Keep anchor geometry fixed for crisp hit area & glyph alignment.
		AvatarSize:        m.AvatarSize * k,
		TallySize:         m.TallySize,
		Icon:              m.Icon * k,
		RowIcon:           m.RowIcon * k,
		InlineIcon:        m.InlineIcon * k,
		Radius:            radius,
		InnerRadius:       max(4*k, radius-(Space02+Rim)*k),
		PillRadius:        height / 2,
		BadgeHeight:       m.BadgeHeight * k,
		RowHeight:         m.RowHeight * k,
		PanelRadius:       m.PanelRadius * k,
		DockRadius:        height/2 + (Space04+Rim)*k,
		Scale:             k,
	}
}

// Space scales a spacing token by the same ratio as typography and controls.
func (m ControlMetrics) Space(v float32) float32 {
	if m.Scale <= 0 {
		return v
	}
	return v * m.Scale
}

// ButtonRadius returns the layered corner radius for a button or segmented
// track of the given height. At the reference size a 32 DIP control gets
// 12 DIP and a 26 DIP compact control gets 9.75 DIP; full rounds use Pill.
func (m ControlMetrics) ButtonRadius(height float32) float32 {
	base := m.Height
	radius := m.Radius
	if base <= 0 {
		base = DefaultControls.Height
		radius = DefaultControls.Radius
	}
	r := height * radius / base
	if minR := 6 * max(m.Scale, .5); r < minR {
		r = minR
	}
	if half := height / 2; r > half {
		r = half
	}
	return r
}

// Pill returns a full capsule radius for the given height.
func Pill(height float32) float32 { return height / 2 }

// Concentric returns the inner radius that stays concentric inside outer
// after padding: max(4 DIP, outer - padding), scaled with the UI.
//
// Both outer and padding are DIP values already multiplied by Scale, and the
// 4 DIP floor scales with the UI as well, so a nested shape never pinches to
// a hard corner at MinUIFontSize or balloons at MaxUIFontSize. Callers pass
// the container radius and the container padding that separates the two
// shapes:
//
//   - a stage popover uses ControlMetrics.PanelRadius as its outer radius;
//   - a row inside that popover uses Concentric(PanelRadius, Space(Space12)),
//     matching the popover's horizontal padding;
//   - a compact button inside that row uses ButtonRadius(InlineHeight), which
//     never exceeds half its height.
//
// Pair the radius with 4 DIP multiple spacing tokens (Space04/08/12/16/20/24,
// each through Space) for new surfaces; Space02/Space06/Space10 remain only
// in pre-existing code.
func (m ControlMetrics) Concentric(outer, padding float32) float32 {
	floor := float32(4)
	if m.Scale > 0 {
		floor = 4 * m.Scale
	}
	return max(floor, outer-padding)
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
