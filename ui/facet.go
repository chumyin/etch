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

// Common value constraints so typical layouts avoid extra constructor parens.
var (
	// Auto leaves sizing to container defaults (hugging content unless stretched by parent).
	Auto = Size{Kind: SizeAuto}
	// Hug shrinks an axis to fit its content.
	Hug = Size{Kind: SizeHug}
	// Fill expands an axis to claim available space with weight 1.
	Fill = Size{Kind: SizeFill, Val: 1}
)

// Px sizes an axis to an exact DIP length.
func Px(dp float32) Size { return Size{Kind: SizeFixed, Val: dp} }

// Fixed is an alias for Px.
func Fixed(dp float32) Size { return Px(dp) }

// Pct sizes an axis to frac (0..1) of its parent's available inner extent.
func Pct(frac float32) Size { return Size{Kind: SizePercent, Val: frac} }

// Percent is an alias for Pct.
func Percent(frac float32) Size { return Pct(frac) }

// Flex expands an axis to claim available space weighted by weight (<= 0 defaults to 1).
func Flex(weight float32) Size {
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

const (
	styleW uint32 = 1 << iota
	styleH
	stylePad
	styleGap
	styleAlign
	styleBg
	styleFg
	styleOpacity
	styleRadii
	styleSquircle
	styleBorder
	styleShadow
	styleBlur
	styleClip
	styleIsolate
)

// Style is a reusable value bundle of node visual and layout properties applied
// via Handle.Apply with zero heap allocations. Build fluently from ui.Style{}.
type Style struct {
	mask       uint32
	w, h       Size
	pad        Edge
	gapX, gapY float32
	mainAlign  Align
	crossAlign Align
	bg, fg     Color
	opacity    Float
	radii      [4]float32
	squircle   bool
	border     Border
	shadow     Shadow
	blur       Blur
	clip       ClipMode
	blend      scene.BlendMode
}

func (s Style) W(w Size) Style          { s.mask |= styleW; s.w = w; return s }
func (s Style) H(h Size) Style          { s.mask |= styleH; s.h = h; return s }
func (s Style) Size(w, h Size) Style    { s.mask |= styleW | styleH; s.w, s.h = w, h; return s }
func (s Style) Pad(e Edge) Style        { s.mask |= stylePad; s.pad = e; return s }
func (s Style) PadAll(dp float32) Style { return s.Pad(PadAll(dp)) }
func (s Style) PadXY(x, y float32) Style {
	return s.Pad(PadXY(x, y))
}
func (s Style) Gap(dp float32) Style {
	s.mask |= styleGap
	s.gapX, s.gapY = dp, dp
	return s
}
func (s Style) RowColGap(rowGap, colGap float32) Style {
	s.mask |= styleGap
	s.gapX, s.gapY = colGap, rowGap
	return s
}
func (s Style) Align(main, cross Align) Style {
	s.mask |= styleAlign
	s.mainAlign, s.crossAlign = main, cross
	return s
}
func (s Style) Bg(c Color) Style      { s.mask |= styleBg; s.bg = c; return s }
func (s Style) Fg(c Color) Style      { s.mask |= styleFg; s.fg = c; return s }
func (s Style) Opacity(a Float) Style { s.mask |= styleOpacity; s.opacity = a; return s }
func (s Style) Radius(r float32) Style {
	return s.Corners(r, r, r, r)
}
func (s Style) Corners(tl, tr, br, bl float32) Style {
	s.mask |= styleRadii
	s.radii = [4]float32{tl, tr, br, bl}
	return s
}
func (s Style) Squircle(on bool) Style  { s.mask |= styleSquircle; s.squircle = on; return s }
func (s Style) Border(b Border) Style   { s.mask |= styleBorder; s.border = b; return s }
func (s Style) Shadow(sh Shadow) Style  { s.mask |= styleShadow; s.shadow = sh; return s }
func (s Style) Blur(b Blur) Style       { s.mask |= styleBlur; s.blur = b; return s }
func (s Style) Clip(c ClipMode) Style   { s.mask |= styleClip; s.clip = c; return s }
func (s Style) Isolate(b BlendMode) Style {
	s.mask |= styleIsolate
	s.blend = b
	return s
}

// Merge overlays all fields set in over onto s and returns the combined Style.
func (s Style) Merge(over Style) Style {
	m := over.mask
	if m&styleW != 0 {
		s.w = over.w
	}
	if m&styleH != 0 {
		s.h = over.h
	}
	if m&stylePad != 0 {
		s.pad = over.pad
	}
	if m&styleGap != 0 {
		s.gapX, s.gapY = over.gapX, over.gapY
	}
	if m&styleAlign != 0 {
		s.mainAlign, s.crossAlign = over.mainAlign, over.crossAlign
	}
	if m&styleBg != 0 {
		s.bg = over.bg
	}
	if m&styleFg != 0 {
		s.fg = over.fg
	}
	if m&styleOpacity != 0 {
		s.opacity = over.opacity
	}
	if m&styleRadii != 0 {
		s.radii = over.radii
	}
	if m&styleSquircle != 0 {
		s.squircle = over.squircle
	}
	if m&styleBorder != 0 {
		s.border = over.border
	}
	if m&styleShadow != 0 {
		s.shadow = over.shadow
	}
	if m&styleBlur != 0 {
		s.blur = over.blur
	}
	if m&styleClip != 0 {
		s.clip = over.clip
	}
	if m&styleIsolate != 0 {
		s.blend = over.blend
	}
	s.mask |= m
	return s
}
