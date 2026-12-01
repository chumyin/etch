package ui

import "github.com/ekesti/etch/gfx/scene"

// SizeKind selects how an axis dimension is resolved during layout.
type SizeKind uint8

const (
	SizeAuto SizeKind = iota
	SizeFixed
	SizePercent
	SizeHug
	SizeFill
)

// Size specifies one axis sizing constraint in DIPs or weight/fraction.
type Size struct {
	Kind SizeKind
	Val  float32
}

// Auto leaves sizing to container defaults.
func Auto() Size { return Size{Kind: SizeAuto} }

// Fixed sizes an axis to an exact DIP length.
func Fixed(dp float32) Size { return Size{Kind: SizeFixed, Val: dp} }

// Percent sizes an axis to frac (0..1) of its parent's available inner extent.
func Percent(frac float32) Size { return Size{Kind: SizePercent, Val: frac} }

// Hug shrinks an axis to fit its content.
func Hug() Size { return Size{Kind: SizeHug} }

// Fill expands an axis to claim available space weighted by weight (<= 0 defaults to 1).
func Fill(weight float32) Size {
	if weight <= 0 {
		weight = 1
	}
	return Size{Kind: SizeFill, Val: weight}
}

// Edge holds per-side padding/margin insets in DIPs.
type Edge struct {
	Top, Right, Bottom, Left float32
}

// PadAll returns uniform insets on all four sides.
func PadAll(dp float32) Edge { return Edge{Top: dp, Right: dp, Bottom: dp, Left: dp} }

// PadXY returns symmetric horizontal and vertical insets.
func PadXY(x, y float32) Edge { return Edge{Top: y, Right: x, Bottom: y, Left: x} }

// PadTRBL returns explicit top, right, bottom, left insets.
func PadTRBL(t, r, b, l float32) Edge { return Edge{Top: t, Right: r, Bottom: b, Left: l} }

// Align selects main/cross alignment within containers.
type Align uint8

const (
	AlignStart Align = iota
	AlignCenter
	AlignEnd
	AlignStretch
	AlignBaseline
)

// ClipMode selects how a layered node clips descendants.
type ClipMode uint8

const (
	ClipNone ClipMode = iota
	ClipRect
	ClipRounded
	ClipSquircle
)

// Border configures a rounded, per-side, or styled stroke on a container node.
type Border struct {
	Width      float32
	Sides      [4]float32 // Top, Right, Bottom, Left overrides when non-zero
	Color      Color
	Style      scene.BorderSubStyle
	DashPeriod float32
	DashLen    float32
	DashPhase  float32
}

// active reports whether b paints any visible stroke.
func (b Border) active() bool {
	return b.Width > 0 || b.Sides[0] > 0 || b.Sides[1] > 0 || b.Sides[2] > 0 || b.Sides[3] > 0
}

// Shadow configures an analytic outer or inner box shadow.
type Shadow struct {
	Color   Color
	Blur    float32
	Spread  float32
	OffsetX float32
	OffsetY float32
	Inset   bool
}

// Blur configures backdrop blur for a box.
type Blur struct {
	Radius      float32
	Backdrop    bool
	Progressive bool
	DirX        float32
	DirY        float32
	StartFrac   float32
}

// FocusOpts configures programmatic focus requests.
type FocusOpts struct {
	Quiet         bool
	PreventScroll bool
}

// ScrollIntoOpts configures programmatic scroll-into-view requests.
type ScrollIntoOpts struct {
	Margin Edge
}

// Style is a reusable value bundle of node visual and layout properties applied
// via Handle.Apply with explicit presence flags so zero values (like Opacity=0) apply cleanly.
type Style struct {
	HasW       bool
	W          Size
	HasH       bool
	H          Size
	HasPad     bool
	Pad        Edge
	HasGap     bool
	GapX, GapY float32
	HasAlign   bool
	MainAlign  Align
	CrossAlign Align
	HasBg      bool
	Bg         Color
	HasOpacity bool
	Opacity    Float
	HasRadii   bool
	Radii      [4]float32
	Squircle   bool
	HasBorder  bool
	Border     Border
	HasShadow  bool
	Shadow     Shadow
	HasBlur    bool
	Blur       Blur
	HasClip    bool
	Clip       ClipMode
	HasIsolate bool
	Blend      scene.BlendMode
}
