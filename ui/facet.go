package ui

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
)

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

// InsetAll returns uniform insets on all four sides.
func InsetAll(dp float32) Edge { return PadAll(dp) }

// InsetXY returns symmetric horizontal and vertical insets.
func InsetXY(x, y float32) Edge { return PadXY(x, y) }

// InsetTRBL returns explicit top, right, bottom, left insets.
func InsetTRBL(t, r, b, l float32) Edge { return PadTRBL(t, r, b, l) }

// Align selects main/cross alignment or distribution within containers.
type Align uint8

const (
	AlignStart Align = iota
	AlignCenter
	AlignEnd
	AlignStretch
	AlignBaseline
	AlignSpaceBetween
	AlignSpaceAround
	AlignSpaceEvenly
)

// Visibility controls whether a node occupies layout space and/or commits paint.
type Visibility uint8

const (
	VisibilityVisible Visibility = iota
	VisibilityHidden
	VisibilityCollapsed
)

// Dir selects logical inline layout direction for containers and text.
type Dir uint8

const (
	DirAuto Dir = iota
	DirLTR
	DirRTL
)

// TruncateMode selects how MaxLines truncation places the ellipsis.
type TruncateMode uint8

const (
	TruncateNone TruncateMode = iota
	TruncateEnd
	TruncateMiddle
	TruncateStart
)

// TextOpts configures wrapping, alignment, truncation, and span styling on Text/TextState.
type TextOpts struct {
	MaxLines     int
	Ellipsis     string
	Truncate     TruncateMode
	NoWrap       bool
	NoBreakWords bool
	Align        text.Align
	Justify      bool
	Balance      bool
	Pretty       bool
	Indent       float32
	Spans        string
}

// ClipMode selects how a layered node clips descendants.
type ClipMode uint8

const (
	ClipNone ClipMode = iota
	ClipRect
	// ClipRounded clips descendants to the node's rounded Radii/Corners contour,
	// honoring the node's CornerStyle (such as CornerContinuous).
	ClipRounded
)

// CornerStyle selects the geometric continuity of rounded corners.
type CornerStyle uint8

const (
	// CornerCircular uses G1 circular-arc rounded corners (default).
	CornerCircular CornerStyle = iota
	// CornerContinuous uses G2 continuous-curvature squircle corners.
	CornerContinuous
	// CornerBevel selects G0 straight chamfered corners (rendered cleanly once backend bevel support lands).
	CornerBevel
)

// Border configures a rounded, per-side, or styled stroke on a container node.
type Border struct {
	Width      float32
	Sides      [4]float32 // Top, Right, Bottom, Left overrides when non-zero
	Color      Color
	Style      BorderStyle
	DashPeriod float32
	DashLen    float32
	DashPhase  float32
}

// active reports whether b paints any visible stroke.
func (b Border) active() bool {
	return b.Width > 0 || b.Sides[0] > 0 || b.Sides[1] > 0 || b.Sides[2] > 0 || b.Sides[3] > 0
}

// Shadow configures an analytic outer or inner box shadow.
// A shadow is active when its Color is visible (or dynamic) and Blur > 0,
// Spread != 0, OffsetX != 0, or OffsetY != 0 (supporting zero-blur ring shadows).
type Shadow struct {
	Color   Color
	Blur    float32
	Spread  float32
	OffsetX float32
	OffsetY float32
	Inset   bool
}

func (s Shadow) active() bool {
	return (s.Blur > 0 || s.Spread != 0 || s.OffsetX != 0 || s.OffsetY != 0) &&
		(s.Color.PackRGBA8() != 0 || s.Color.handle != 0)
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

// ScrollAxes selects which axes of a Scroll container can scroll.
type ScrollAxes uint8

const (
	ScrollNone       ScrollAxes = 0
	ScrollVertical   ScrollAxes = 1 << 0
	ScrollHorizontal ScrollAxes = 1 << 1
	ScrollBoth       ScrollAxes = ScrollVertical | ScrollHorizontal
)

// ScrollOpts configures momentum scrolling, rubber-band bounce, and snap points
// on GPU-bound Scroll containers. Zero Axes defaults to ScrollVertical.
type ScrollOpts struct {
	Axes            ScrollAxes
	Friction        float64
	BounceStiffness float64
	BounceDamping   float64
	SnapIntervalX   float32
	SnapIntervalY   float32
	SnapPointsX     []float32
	SnapPointsY     []float32
	// OnOffset fires in OnAnimate after scroll physics steps and before OnBuild
	// whenever the resolved scroll offset (x, y) changes.
	OnOffset func(x, y float32)
}

// StickyOpts configures GPU-linked sticky positioning inside an enclosing Scroll container.
type StickyOpts struct {
	Top       float32
	Bottom    float32
	Left      float32
	Right     float32
	PinTop    bool
	PinBottom bool
	PinLeft   bool
	PinRight  bool
}

func StickyTop(dp float32) StickyOpts    { return StickyOpts{Top: dp, PinTop: true} }
func StickyBottom(dp float32) StickyOpts { return StickyOpts{Bottom: dp, PinBottom: true} }
func StickyLeft(dp float32) StickyOpts   { return StickyOpts{Left: dp, PinLeft: true} }
func StickyRight(dp float32) StickyOpts  { return StickyOpts{Right: dp, PinRight: true} }

// AnchorSide specifies which side of the target node an anchored overlay prefers.
type AnchorSide uint8

const (
	AnchorBottom AnchorSide = iota
	AnchorTop
	AnchorLeft
	AnchorRight
)

// AnchorAlign specifies cross-axis alignment relative to the anchor target node.
type AnchorAlign uint8

const (
	AnchorStart AnchorAlign = iota
	AnchorCenter
	AnchorEnd
)

// AnchorOpts configures AnchorTo positioning, flipping, and viewport clamping.
type AnchorOpts struct {
	Side        AnchorSide
	Align       AnchorAlign
	Offset      float32
	CrossOffset float32
	NoFlip      bool
	NoClamp     bool
	Margin      float32
}

// TrackKind selects a Grid row or column sizing algorithm.
type TrackKind uint8

const (
	TrackKindAuto TrackKind = iota
	TrackKindFixed
	TrackKindFr
	TrackKindMinContent
	TrackKindMaxContent
	TrackKindFitContent
	TrackKindMinMax
)

// Track describes one Grid column or row track (12 B, 0 GC pointers).
type Track struct {
	Kind TrackKind
	Min  float32
	Max  float32
}

func TrackAuto() Track                  { return Track{Kind: TrackKindAuto} }
func TrackFixed(dp float32) Track       { return Track{Kind: TrackKindFixed, Min: dp, Max: dp} }
func TrackFr(fr float32) Track          { return Track{Kind: TrackKindFr, Min: fr} }
func TrackMinContent() Track            { return Track{Kind: TrackKindMinContent} }
func TrackMaxContent() Track            { return Track{Kind: TrackKindMaxContent} }
func TrackFitContent(max float32) Track { return Track{Kind: TrackKindFitContent, Max: max} }
func TrackMinMax(min, max float32) Track {
	return Track{Kind: TrackKindMinMax, Min: min, Max: max}
}

// GridAutoFlow selects how auto-placed children fill Grid cells.
type GridAutoFlow uint8

const (
	GridFlowRow GridAutoFlow = iota
	GridFlowColumn
	GridFlowRowDense
	GridFlowColumnDense
)

const (
	styleW uint64 = 1 << iota
	styleH
	stylePad
	styleGap
	styleAlign
	styleBg
	styleFg
	styleOpacity
	styleRadii
	styleCornerStyle
	styleBorder
	styleShadow
	styleBlur
	styleClip
	styleIsolate
	styleMinW
	styleMinH
	styleMaxW
	styleMaxH
	styleAspect
	styleShrink
	styleJustify
	styleAlignSelf
	styleAlignContent
	styleVisibility
	styleDir
	styleOrigin
	styleCursor
	styleZOrder
)

// Style is a reusable value bundle of node visual and layout properties applied
// via Handle.Apply with zero heap allocations. Build fluently from ui.Style{}.
type Style struct {
	mask         uint64
	w, h         Size
	minW, minH   Size
	maxW, maxH   Size
	aspect       float32
	shrink       float32
	pad          Edge
	gapX, gapY   float32
	mainAlign    Align
	crossAlign   Align
	justify      Align
	alignSelf    Align
	alignContent Align
	vis          Visibility
	dir          Dir
	bg, fg       Color
	opacity      Float
	radii        [4]float32
	cornerStyle  CornerStyle
	border       Border
	shadow       Shadow
	extraShadows []Shadow
	blur         Blur
	clip         ClipMode
	blend        BlendMode
	originX      float32
	originY      float32
	cursor       input.Cursor
	zOrder       int32
}

func (s Style) W(w Size) Style       { s.mask |= styleW; s.w = w; return s }
func (s Style) H(h Size) Style       { s.mask |= styleH; s.h = h; return s }
func (s Style) Size(w, h Size) Style { s.mask |= styleW | styleH; s.w, s.h = w, h; return s }
func (s Style) MinW(w Size) Style    { s.mask |= styleMinW; s.minW = w; return s }
func (s Style) MinH(h Size) Style    { s.mask |= styleMinH; s.minH = h; return s }
func (s Style) MinSize(w, h Size) Style {
	s.mask |= styleMinW | styleMinH
	s.minW, s.minH = w, h
	return s
}
func (s Style) MaxW(w Size) Style { s.mask |= styleMaxW; s.maxW = w; return s }
func (s Style) MaxH(h Size) Style { s.mask |= styleMaxH; s.maxH = h; return s }
func (s Style) MaxSize(w, h Size) Style {
	s.mask |= styleMaxW | styleMaxH
	s.maxW, s.maxH = w, h
	return s
}
func (s Style) Aspect(ratio float32) Style    { s.mask |= styleAspect; s.aspect = ratio; return s }
func (s Style) Shrink(weight float32) Style   { s.mask |= styleShrink; s.shrink = weight; return s }
func (s Style) Pad(e Edge) Style              { s.mask |= stylePad; s.pad = e; return s }
func (s Style) PadAll(dp float32) Style       { return s.Pad(PadAll(dp)) }
func (s Style) PadXY(x, y float32) Style      { return s.Pad(PadXY(x, y)) }
func (s Style) Justify(a Align) Style         { s.mask |= styleJustify; s.justify = a; return s }
func (s Style) AlignSelf(a Align) Style       { s.mask |= styleAlignSelf; s.alignSelf = a; return s }
func (s Style) AlignContent(a Align) Style    { s.mask |= styleAlignContent; s.alignContent = a; return s }
func (s Style) Visibility(v Visibility) Style { s.mask |= styleVisibility; s.vis = v; return s }
func (s Style) Dir(d Dir) Style               { s.mask |= styleDir; s.dir = d; return s }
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
// CornerStyle sets the rounded corner geometry style (CornerCircular, CornerContinuous, CornerBevel).
func (s Style) CornerStyle(cs CornerStyle) Style {
	s.mask |= styleCornerStyle
	s.cornerStyle = cs
	return s
}

// Cursor sets the pointer cursor shown while hovering this node.
func (s Style) Cursor(cur input.Cursor) Style {
	s.mask |= styleCursor
	s.cursor = cur
	return s
}

// ZOrder sets the node's sibling paint/layer stacking order.
func (s Style) ZOrder(z int32) Style {
	s.mask |= styleZOrder
	s.zOrder = z
	return s
}
func (s Style) Border(b Border) Style { s.mask |= styleBorder; s.border = b; return s }
func (s Style) Shadow(sh Shadow) Style {
	s.mask |= styleShadow
	s.shadow = sh
	s.extraShadows = nil
	return s
}

// Shadows configures multiple stacked outer and/or inset box shadows.
func (s Style) Shadows(shadows ...Shadow) Style {
	s.mask |= styleShadow
	s.shadow = Shadow{}
	s.extraShadows = nil
	for _, sh := range shadows {
		if !sh.active() {
			continue
		}
		if !s.shadow.active() {
			s.shadow = sh
		} else {
			s.extraShadows = append(s.extraShadows, sh)
		}
	}
	return s
}
func (s Style) Blur(b Blur) Style      { s.mask |= styleBlur; s.blur = b; return s }
func (s Style) Clip(c ClipMode) Style  { s.mask |= styleClip; s.clip = c; return s }
func (s Style) Isolate(b BlendMode) Style {
	s.mask |= styleIsolate
	s.blend = b
	return s
}

// TransformOrigin sets the fractional pivot within the node's border box for
// Scale and Rotate transforms: (0, 0) is top-left, (0.5, 0.5) is center.
func (s Style) TransformOrigin(ox, oy float32) Style {
	s.mask |= styleOrigin
	s.originX, s.originY = ox, oy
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
	if m&styleCornerStyle != 0 {
		s.cornerStyle = over.cornerStyle
	}
	if m&styleCursor != 0 {
		s.cursor = over.cursor
	}
	if m&styleZOrder != 0 {
		s.zOrder = over.zOrder
	}
	if m&styleBorder != 0 {
		s.border = over.border
	}
	if m&styleShadow != 0 {
		s.shadow = over.shadow
		if len(over.extraShadows) > 0 {
			s.extraShadows = over.extraShadows[:len(over.extraShadows):len(over.extraShadows)]
		} else {
			s.extraShadows = nil
		}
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
	if m&styleMinW != 0 {
		s.minW = over.minW
	}
	if m&styleMinH != 0 {
		s.minH = over.minH
	}
	if m&styleMaxW != 0 {
		s.maxW = over.maxW
	}
	if m&styleMaxH != 0 {
		s.maxH = over.maxH
	}
	if m&styleAspect != 0 {
		s.aspect = over.aspect
	}
	if m&styleShrink != 0 {
		s.shrink = over.shrink
	}
	if m&styleJustify != 0 {
		s.justify = over.justify
	}
	if m&styleAlignSelf != 0 {
		s.alignSelf = over.alignSelf
	}
	if m&styleAlignContent != 0 {
		s.alignContent = over.alignContent
	}
	if m&styleVisibility != 0 {
		s.vis = over.vis
	}
	if m&styleDir != 0 {
		s.dir = over.dir
	}
	if m&styleOrigin != 0 {
		s.originX, s.originY = over.originX, over.originY
	}
	s.mask |= m
	return s
}
