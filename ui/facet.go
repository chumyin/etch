package ui

import (
	"math"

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
	Align        TextAlign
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

// BorderPosition controls how stroke thickness aligns to the box boundary.
type BorderPosition uint8

const (
	// BorderInside strokes inward from the box edge (default, matches CSS border-box).
	BorderInside BorderPosition = iota
	// BorderCenter centers the stroke half-inside and half-outside the box edge.
	BorderCenter
	// BorderOutside strokes outward from the box edge without shrinking content.
	BorderOutside
)

// Border configures a rounded, per-side, gradient, or styled stroke on a container node.
type Border struct {
	Width      float32
	Sides      [4]float32 // Top, Right, Bottom, Left overrides when non-zero
	Color      Color
	Brush      Brush
	Style      BorderStyle
	Position   BorderPosition
	DashPeriod float32
	DashLen    float32
	DashPhase  float32
}

// borderSpec stores only pointer-free border scalar fields inside noscan cold slabs.
type borderSpec struct {
	Width      float32
	Sides      [4]float32
	Color      Color
	Style      BorderStyle
	Position   BorderPosition
	DashPeriod float32
	DashLen    float32
	DashPhase  float32
}

func (b Border) spec() borderSpec {
	return borderSpec{
		Width:      b.Width,
		Sides:      b.Sides,
		Color:      b.Color,
		Style:      b.Style,
		Position:   b.Position,
		DashPeriod: b.DashPeriod,
		DashLen:    b.DashLen,
		DashPhase:  b.DashPhase,
	}
}

func (b borderSpec) toBorder() Border {
	return Border{
		Width:      b.Width,
		Sides:      b.Sides,
		Color:      b.Color,
		Style:      b.Style,
		Position:   b.Position,
		DashPeriod: b.DashPeriod,
		DashLen:    b.DashLen,
		DashPhase:  b.DashPhase,
	}
}

func (b borderSpec) active() bool {
	return b.Width > 0 || b.Sides[0] > 0 || b.Sides[1] > 0 || b.Sides[2] > 0 || b.Sides[3] > 0
}

// active reports whether b paints any visible stroke.
func (b Border) active() bool {
	return b.Width > 0 || b.Sides[0] > 0 || b.Sides[1] > 0 || b.Sides[2] > 0 || b.Sides[3] > 0
}

// BrushKind selects the shading mode for a declarative L2 Brush.
type BrushKind uint8

const (
	BrushNone BrushKind = iota
	BrushLinear
	BrushRadial
	BrushConic
)

// GradientSpread controls how gradient brushes sample outside [0, 1].
type GradientSpread uint8

const (
	SpreadPad GradientSpread = iota
	SpreadRepeat
	SpreadReflect
)

// GradientStop defines a normalized stop offset in [0, 1] and color for Brush gradients.
type GradientStop struct {
	Offset float32
	Color  Color
}

// ColorStop constructs a GradientStop at normalized offset [0, 1] with col.
func ColorStop(offset float32, col Color) GradientStop {
	return GradientStop{Offset: offset, Color: col}
}

// Brush describes a normalized box-relative linear, radial, or conic gradient
// fill or border stroke. Up to 2 stops remain completely pointer-free inline.
type Brush struct {
	Kind       BrushKind
	Spread     GradientSpread
	Space      MixSpace
	stopCount  uint8
	P0         [2]float32 // Linear start (0..1) or Radial/Conic center (0..1)
	P1         [2]float32 // Linear end (0..1), Radial (innerFrac, outerFrac), or Conic (startRad, sweepRad)
	stops      [2]GradientStop
	extraStops []GradientStop
}

func (b Brush) withStops(stops []GradientStop) Brush {
	n := min(len(stops), 255)
	b.stopCount = uint8(n)
	b.extraStops = nil
	if n > 0 {
		b.stops[0] = stops[0]
	}
	if n > 1 {
		b.stops[1] = stops[1]
	}
	if n > 2 {
		b.extraStops = make([]GradientStop, n-2)
		copy(b.extraStops, stops[2:n])
	}
	return b
}

// LinearGradient constructs a linear gradient Brush along CSS angleDeg
// (0 deg bottom->top, 90 deg left->right, 180 deg top->bottom, 135 deg top-left->bottom-right).
func LinearGradient(angleDeg float32, stops ...GradientStop) Brush {
	rad := float64(angleDeg) * (math.Pi / 180.0)
	ux := float32(math.Sin(rad))
	uy := float32(-math.Cos(rad))
	span := (absF32(ux) + absF32(uy)) * 0.5
	dx := ux * span
	dy := uy * span
	return Brush{
		Kind: BrushLinear,
		P0:   [2]float32{0.5 - dx, 0.5 - dy},
		P1:   [2]float32{0.5 + dx, 0.5 + dy},
	}.withStops(stops)
}

// LinearGradientPoints constructs a linear gradient Brush between normalized box points (x0,y0)->(x1,y1).
func LinearGradientPoints(x0, y0, x1, y1 float32, stops ...GradientStop) Brush {
	return Brush{
		Kind: BrushLinear,
		P0:   [2]float32{x0, y0},
		P1:   [2]float32{x1, y1},
	}.withStops(stops)
}

// RadialGradient constructs a radial gradient Brush centered at normalized (cx, cy) with
// innerFrac and outerFrac radii relative to max(width, height).
func RadialGradient(cx, cy, innerFrac, outerFrac float32, stops ...GradientStop) Brush {
	return Brush{
		Kind: BrushRadial,
		P0:   [2]float32{cx, cy},
		P1:   [2]float32{innerFrac, outerFrac},
	}.withStops(stops)
}

// ConicGradient constructs a conic sweep gradient centered at normalized (cx, cy) from startRad over sweepRad.
func ConicGradient(cx, cy, startRad, sweepRad float32, stops ...GradientStop) Brush {
	return Brush{
		Kind: BrushConic,
		P0:   [2]float32{cx, cy},
		P1:   [2]float32{startRad, sweepRad},
	}.withStops(stops)
}

// WithSpread returns a copy of b using spread outside [0, 1].
func (b Brush) WithSpread(s GradientSpread) Brush { b.Spread = s; return b }

// WithSpace returns a copy of b interpolating stops in color space sp (default MixOklab/MixSRGB).
func (b Brush) WithSpace(sp MixSpace) Brush { b.Space = sp; return b }

// Active reports whether b defines a renderable gradient brush.
func (b Brush) Active() bool { return b.Kind != BrushNone && b.stopCount > 0 }

// StopCount returns the number of color stops configured on b.
func (b Brush) StopCount() int { return int(b.stopCount) }

// StopAt returns the i-th color stop of b.
func (b Brush) StopAt(i int) GradientStop {
	if i < 0 || i >= int(b.stopCount) {
		return GradientStop{}
	}
	if i < 2 {
		return b.stops[i]
	}
	return b.extraStops[i-2]
}

func (b Brush) detached() Brush {
	if len(b.extraStops) > 0 {
		b.extraStops = b.extraStops[:len(b.extraStops):len(b.extraStops)]
	}
	return b
}

func brushEqual(a, b Brush) bool {
	if a.Kind != b.Kind || a.Spread != b.Spread || a.Space != b.Space ||
		a.stopCount != b.stopCount || a.P0 != b.P0 || a.P1 != b.P1 {
		return false
	}
	for i := range int(a.stopCount) {
		if a.StopAt(i) != b.StopAt(i) {
			return false
		}
	}
	return true
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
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

// FilterKind selects one declarative visual/backdrop filter effect.
type FilterKind uint8

const (
	FilterKindNone FilterKind = iota
	FilterKindBlur
	FilterKindSaturate
	FilterKindBrightness
	FilterKindContrast
	FilterKindGrayscale
)

// Filter configures an element or backdrop filter operation. Keeping Kind explicit
// avoids Go's zero-value trap so Factor=0 (e.g. FilterSaturate(0)) stays distinct from unset.
type Filter struct {
	Kind  FilterKind
	Value float32
}

func (f Filter) active() bool { return f.Kind != FilterKindNone }

// FilterBlur constructs a Gaussian blur filter with radiusDP in DIPs.
func FilterBlur(radiusDP float32) Filter {
	return Filter{Kind: FilterKindBlur, Value: max(radiusDP, 0)}
}

// FilterSaturate constructs a saturation multiplier filter (1 = unchanged, 0 = desaturated).
func FilterSaturate(factor float32) Filter {
	return Filter{Kind: FilterKindSaturate, Value: max(factor, 0)}
}

// FilterBrightness constructs a linear brightness multiplier filter (1 = unchanged, 0 = black).
func FilterBrightness(factor float32) Filter {
	return Filter{Kind: FilterKindBrightness, Value: max(factor, 0)}
}

// FilterContrast constructs a contrast multiplier filter (1 = unchanged).
func FilterContrast(factor float32) Filter {
	return Filter{Kind: FilterKindContrast, Value: max(factor, 0)}
}

// FilterGrayscale constructs a grayscale blend filter in [0, 1].
func FilterGrayscale(amount float32) Filter {
	if amount < 0 {
		amount = 0
	} else if amount > 1 {
		amount = 1
	}
	return Filter{Kind: FilterKindGrayscale, Value: amount}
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
	styleBgBrush
	styleFilters
	styleBackdropFilters
	stylePadLogical
	stylePadStart
	stylePadEnd
	styleTranslateX
	styleTranslateY
	styleScaleX
	styleScaleY
	styleRotate
	styleHitSlop
	styleOpaque
	stylePassThrough
	styleGroup
	styleInteractive
)

type styleInteractiveSpec struct {
	hasHover      bool
	hover         Style
	hasPress      bool
	press         Style
	hasFocus      bool
	focus         Style
	hasDisabled   bool
	disabled      Style
	hasTransition bool
	lookSpecs     []LookSpec
}

// Style is a reusable value bundle of node visual, layout, transform, and interactive-state
// properties applied via Handle.Apply with zero heap allocations when unused. Build fluently from ui.Style{}.
type Style struct {
	mask                 uint64
	w, h                 Size
	minW, minH           Size
	maxW, maxH           Size
	aspect               float32
	shrink               float32
	pad                  Edge
	hitSlop              Edge
	gapX, gapY           float32
	mainAlign            Align
	crossAlign           Align
	justify              Align
	alignSelf            Align
	alignContent         Align
	vis                  Visibility
	dir                  Dir
	bg, fg               Color
	bgBrush              Brush
	opacity              Float
	tx, ty               Float
	sx, sy               Float
	rot                  Float
	radii                [4]float32
	cornerStyle          CornerStyle
	border               Border
	shadow               Shadow
	extraShadows         []Shadow
	blur                 Blur
	filter               Filter
	extraFilters         []Filter
	backdropFilter       Filter
	extraBackdropFilters []Filter
	clip                 ClipMode
	blend                BlendMode
	originX              float32
	originY              float32
	cursor               input.Cursor
	zOrder               int32
	inter                *styleInteractiveSpec
}

func (s Style) Fill() Style        { return s.Size(Fill, Fill) }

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
func (s Style) Pad(e Edge) Style {
	s.mask |= stylePad
	s.mask &^= stylePadLogical | stylePadStart | stylePadEnd
	s.pad = e
	return s
}

// PadLogical sets direction-relative padding where e.Left is start and
// e.Right is end, automatically mirroring in RTL layout direction.
func (s Style) PadLogical(e Edge) Style {
	s.mask |= stylePad | stylePadLogical
	s.mask &^= stylePadStart | stylePadEnd
	s.pad = e
	return s
}

// PadStart sets logical start padding (left in LTR, right in RTL).
func (s Style) PadStart(dp float32) Style {
	s.mask |= stylePadStart
	s.pad.Left = dp
	return s
}

// PadEnd sets logical end padding (right in LTR, left in RTL).
func (s Style) PadEnd(dp float32) Style {
	s.mask |= stylePadEnd
	s.pad.Right = dp
	return s
}

func (s Style) PadAll(dp float32) Style  { return s.Pad(PadAll(dp)) }
func (s Style) PadXY(x, y float32) Style { return s.Pad(PadXY(x, y)) }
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
	s.mask &^= styleJustify
	s.mainAlign, s.crossAlign = main, cross
	return s
}

func (s Style) Translate(x, y Float) Style {
	s.mask |= styleTranslateX | styleTranslateY
	s.tx, s.ty = x, y
	return s
}
func (s Style) TranslateX(x Float) Style { s.mask |= styleTranslateX; s.tx = x; return s }
func (s Style) TranslateY(y Float) Style { s.mask |= styleTranslateY; s.ty = y; return s }
func (s Style) Scale(v Float) Style      { return s.ScaleXY(v, v) }
func (s Style) ScaleXY(sx, sy Float) Style {
	s.mask |= styleScaleX | styleScaleY
	s.sx, s.sy = sx, sy
	return s
}
func (s Style) Rotate(rad Float) Style    { s.mask |= styleRotate; s.rot = rad; return s }
func (s Style) HitSlop(e Edge) Style      { s.mask |= styleHitSlop; s.hitSlop = e; return s }
func (s Style) Opaque() Style             { s.mask |= styleOpaque; s.mask &^= stylePassThrough; return s }
func (s Style) PassThrough() Style        { s.mask |= stylePassThrough; s.mask &^= styleOpaque; return s }
func (s Style) Group() Style              { s.mask |= styleGroup; return s }

func (s *Style) cloneInteractive() *styleInteractiveSpec {
	if s.inter == nil {
		s.inter = &styleInteractiveSpec{}
	} else {
		cp := *s.inter
		if len(cp.lookSpecs) > 0 {
			cp.lookSpecs = append([]LookSpec(nil), cp.lookSpecs...)
		}
		s.inter = &cp
	}
	return s.inter
}

func (s Style) Hover(sub Style) Style {
	in := s.cloneInteractive()
	if in.hasHover {
		in.hover = in.hover.Merge(sub)
	} else {
		in.hover = sub
		in.hasHover = true
	}
	s.mask |= styleInteractive
	return s
}

func (s Style) Press(sub Style) Style {
	in := s.cloneInteractive()
	if in.hasPress {
		in.press = in.press.Merge(sub)
	} else {
		in.press = sub
		in.hasPress = true
	}
	s.mask |= styleInteractive
	return s
}

func (s Style) Focus(sub Style) Style {
	in := s.cloneInteractive()
	if in.hasFocus {
		in.focus = in.focus.Merge(sub)
	} else {
		in.focus = sub
		in.hasFocus = true
	}
	s.mask |= styleInteractive
	return s
}

func (s Style) DisabledStyle(sub Style) Style {
	in := s.cloneInteractive()
	if in.hasDisabled {
		in.disabled = in.disabled.Merge(sub)
	} else {
		in.disabled = sub
		in.hasDisabled = true
	}
	s.mask |= styleInteractive
	return s
}

func (s Style) HoverBg(c Color) Style      { return s.Hover(Style{}.Bg(c)) }
func (s Style) PressBg(c Color) Style      { return s.Press(Style{}.Bg(c)) }
func (s Style) FocusBorder(b Border) Style { return s.Focus(Style{}.Border(b)) }
func (s Style) LookTransition(spec ...LookSpec) Style {
	in := s.cloneInteractive()
	in.hasTransition = true
	in.lookSpecs = append(in.lookSpecs[:0], spec...)
	s.mask |= styleInteractive
	return s
}
func (s Style) Bg(c Color) Style      { s.mask |= styleBg; s.bg = c; return s }
func (s Style) BgBrush(b Brush) Style { s.mask |= styleBgBrush; s.bgBrush = b.detached(); return s }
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
func (s Style) Blur(b Blur) Style { s.mask |= styleBlur; s.blur = b; return s }

// Filters configures stacked visual filters on the node (zero-alloc for <= 1 filter).
func (s Style) Filters(filters ...Filter) Style {
	s.mask |= styleFilters
	s.filter = Filter{}
	s.extraFilters = nil
	for _, f := range filters {
		if !f.active() {
			continue
		}
		if !s.filter.active() {
			s.filter = f
		} else {
			s.extraFilters = append(s.extraFilters, f)
		}
	}
	return s
}

// BackdropFilters configures stacked backdrop filters behind the node (zero-alloc for <= 1 filter).
func (s Style) BackdropFilters(filters ...Filter) Style {
	s.mask |= styleBackdropFilters
	s.backdropFilter = Filter{}
	s.extraBackdropFilters = nil
	for _, f := range filters {
		if !f.active() {
			continue
		}
		if !s.backdropFilter.active() {
			s.backdropFilter = f
		} else {
			s.extraBackdropFilters = append(s.extraBackdropFilters, f)
		}
	}
	return s
}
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
		if m&stylePadLogical != 0 {
			s.mask |= stylePadLogical
		} else {
			s.mask &^= stylePadLogical
		}
		if m&stylePadStart == 0 {
			s.mask &^= stylePadStart
		}
		if m&stylePadEnd == 0 {
			s.mask &^= stylePadEnd
		}
	}
	if m&stylePadStart != 0 {
		s.pad.Left = over.pad.Left
	}
	if m&stylePadEnd != 0 {
		s.pad.Right = over.pad.Right
	}
	if m&styleGap != 0 {
		s.gapX, s.gapY = over.gapX, over.gapY
	}
	if m&styleAlign != 0 {
		s.mainAlign, s.crossAlign = over.mainAlign, over.crossAlign
		if m&styleJustify == 0 {
			s.mask &^= styleJustify
		}
	}
	if m&styleBg != 0 {
		s.bg = over.bg
	}
	if m&styleBgBrush != 0 {
		s.bgBrush = over.bgBrush.detached()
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
		s.border.Brush = over.border.Brush.detached()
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
	if m&styleFilters != 0 {
		s.filter = over.filter
		if len(over.extraFilters) > 0 {
			s.extraFilters = over.extraFilters[:len(over.extraFilters):len(over.extraFilters)]
		} else {
			s.extraFilters = nil
		}
	}
	if m&styleBackdropFilters != 0 {
		s.backdropFilter = over.backdropFilter
		if len(over.extraBackdropFilters) > 0 {
			s.extraBackdropFilters = over.extraBackdropFilters[:len(over.extraBackdropFilters):len(over.extraBackdropFilters)]
		} else {
			s.extraBackdropFilters = nil
		}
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
	if m&styleTranslateX != 0 {
		s.tx = over.tx
	}
	if m&styleTranslateY != 0 {
		s.ty = over.ty
	}
	if m&styleScaleX != 0 {
		s.sx = over.sx
	}
	if m&styleScaleY != 0 {
		s.sy = over.sy
	}
	if m&styleRotate != 0 {
		s.rot = over.rot
	}
	if m&styleHitSlop != 0 {
		s.hitSlop = over.hitSlop
	}
	if m&styleOpaque != 0 {
		s.mask &^= stylePassThrough
	}
	if m&stylePassThrough != 0 {
		s.mask &^= styleOpaque
	}
	if m&styleInteractive != 0 && over.inter != nil {
		if s.inter == nil {
			in := *over.inter
			if len(in.lookSpecs) > 0 {
				in.lookSpecs = append([]LookSpec(nil), in.lookSpecs...)
			}
			s.inter = &in
		} else {
			in := s.cloneInteractive()
			if over.inter.hasHover {
				s = s.Hover(over.inter.hover)
			}
			if over.inter.hasPress {
				s = s.Press(over.inter.press)
			}
			if over.inter.hasFocus {
				s = s.Focus(over.inter.focus)
			}
			if over.inter.hasDisabled {
				s = s.DisabledStyle(over.inter.disabled)
			}
			if over.inter.hasTransition {
				in = s.cloneInteractive()
				in.hasTransition = true
				in.lookSpecs = append([]LookSpec(nil), over.inter.lookSpecs...)
			}
		}
	}
	s.mask |= m
	return s
}
