package svg

import (
	"fmt"
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
)

// FitMode controls how Doc.Emit fits the SVG's natural viewBox/size into target bounds.
type FitMode uint8

const (
	FitContain FitMode = iota
	FitCover
	FitFill
	FitNone
	FitScaleDown
)

// TextStyle describes font styling for an SVG <text> run.
type TextStyle struct {
	Family        string
	Size          float32
	Weight        float32
	Italic        bool
	LetterSpacing float32
}

// TextShaper shapes SVG <text> strings into Etch text.Layout instances.
// Passing nil leaves <text> elements unrendered while vector geometry still emits.
type TextShaper interface {
	Layout(content string, style TextStyle) *text.Layout
}

// DrawOptions configures runtime SVG emission parameters on Doc.Emit / Doc.EmitWith.
type DrawOptions struct {
	// CurrentColor resolves SVG `currentColor` values (premultiplied RGBA; defaults to opaque black when zero).
	CurrentColor [4]float32
	// OverrideColor replaces all drawn paints with a monochrome tint (premultiplied RGBA, preserving relative alpha) when HasOverride is true.
	OverrideColor [4]float32
	HasOverride   bool
	// Dark selects the @media (prefers-color-scheme: dark) variant when available.
	Dark bool
	// Fit controls aspect-ratio fitting inside bounds (defaults to FitContain).
	Fit FitMode
	// AlignX and AlignY control placement in [0, 1] when HasAlign is true (defaults to 0.5 centered).
	AlignX   float32
	AlignY   float32
	HasAlign bool
	// TextShaper shapes SVG <text> elements.
	TextShaper TextShaper
}

// PaintKind selects solid color vs linear/radial gradient paint.
type PaintKind uint8

const (
	PaintSolid PaintKind = iota
	PaintLinearGradient
	PaintRadialGradient
)

// GradientSpread selects out-of-range gradient coordinate behavior.
type GradientSpread uint8

const (
	SpreadPad GradientSpread = iota
	SpreadRepeat
	SpreadReflect
)

// GradientInterp selects gradient stop interpolation color space.
type GradientInterp uint8

const (
	InterpSRGB GradientInterp = iota
	InterpLinearRGB
)

// PaintStop is a single resolved gradient stop in premultiplied RGBA.
type PaintStop struct {
	Offset float32
	Color  [4]float32
}

const maxInlinePaintStops = 8

// Paint describes a resolved solid or gradient fill/stroke paint passed to EmitSink.
// All colors are premultiplied RGBA.
type Paint struct {
	Kind        PaintKind
	Color       [4]float32
	Spread      GradientSpread
	Interp      GradientInterp
	P0          [2]float32
	P1          [2]float32
	InnerRadius float32
	Radius      float32
	Transform   scene.Transform2D
	Stops       []PaintStop
	inlineStops [maxInlinePaintStops]PaintStop
	numStops    uint8
}

// StopCount returns the number of gradient stops on p.
func (p Paint) StopCount() int {
	if p.numStops > 0 {
		return int(p.numStops)
	}
	return len(p.Stops)
}

// StopAt returns the i-th gradient stop on p without heap allocation.
func (p Paint) StopAt(i int) PaintStop {
	if p.numStops > 0 {
		return p.inlineStops[i]
	}
	return p.Stops[i]
}

// LinearEndpoints returns the gradient vector (p0, p1) mapped into shape-local DIPs,
// preserving iso-color line perpendicularity across non-uniform Transform scaling/rotation.
func (p Paint) LinearEndpoints() (p0, p1 [2]float32) {
	q0x, q0y := applyTransformPt(p.Transform, p.P0[0], p.P0[1])
	p0 = [2]float32{q0x, q0y}
	dx := float64(p.P1[0] - p.P0[0])
	dy := float64(p.P1[1] - p.P0[1])
	d2 := dx*dx + dy*dy
	if d2 < 1e-12 {
		return p0, p0
	}
	m := p.Transform
	det := float64(m[0])*float64(m[3]) - float64(m[1])*float64(m[2])
	if math.Abs(det) < 1e-12 {
		q1x, q1y := applyTransformPt(m, p.P1[0], p.P1[1])
		return p0, [2]float32{q1x, q1y}
	}
	invDetD2 := 1.0 / (det * d2)
	nx := (float64(m[3])*dx - float64(m[1])*dy) * invDetD2
	ny := (-float64(m[2])*dx + float64(m[0])*dy) * invDetD2
	n2 := nx*nx + ny*ny
	if n2 < 1e-16 {
		q1x, q1y := applyTransformPt(m, p.P1[0], p.P1[1])
		return p0, [2]float32{q1x, q1y}
	}
	return p0, [2]float32{q0x + float32(nx/n2), q0y + float32(ny/n2)}
}

// RadialCircle returns the radial gradient center and (innerR, outerR) mapped into shape-local DIPs.
func (p Paint) RadialCircle() (center [2]float32, innerR, outerR float32) {
	cx, cy := applyTransformPt(p.Transform, p.P0[0], p.P0[1])
	s := transformScale(p.Transform)
	return [2]float32{cx, cy}, p.InnerRadius * s, p.Radius * s
}

// ToBrushGPU converts a gradient Paint into a scene.BrushGPU and ItemFlags,
// emitting opacity-scaled stops via emitStop.
func (p Paint) ToBrushGPU(stopStart uint16, opacity float32, emitStop func(scene.GradientStopGPU)) (scene.BrushGPU, scene.ItemFlags, bool) {
	n := p.StopCount()
	if n == 0 || (p.Kind != PaintLinearGradient && p.Kind != PaintRadialGradient) {
		return scene.BrushGPU{}, 0, false
	}
	scaleCol := func(c [4]float32) [4]float32 {
		return [4]float32{c[0] * opacity, c[1] * opacity, c[2] * opacity, c[3] * opacity}
	}
	for i := range n {
		st := p.StopAt(i)
		emitStop(scene.GradientStopGPU{Color: scaleCol(st.Color), Offset: st.Offset})
	}
	c0, c1 := scaleCol(p.StopAt(0).Color), scaleCol(p.StopAt(n-1).Color)
	flags := uint32(p.Spread)
	if p.Interp == InterpLinearRGB {
		flags |= scene.BrushFlagInterpLinear
	}
	bKind, gFl := scene.BrushLinearGradient, scene.FlagGradMultiStop
	p0, p1 := p.LinearEndpoints()
	if p.Kind == PaintRadialGradient {
		bKind, gFl = scene.BrushRadialGradient, gFl|scene.FlagGradRadial
		var r0, r1 float32
		p0, r0, r1 = p.RadialCircle()
		p1 = [2]float32{r0, r1}
	}
	return scene.BrushGPU{
		Kind: bKind, Flags: scene.PackMultiStopBrushFlags(flags, stopStart, uint8(n)),
		P0: p0, P1: p1, Color0: c0, Color1: c1, Stops: [2]float32{p.StopAt(0).Offset, p.StopAt(n - 1).Offset},
	}, gFl, true
}

// EmitSink receives compiled L0 vector and text operations during Doc.Emit / Doc.EmitWith.
type EmitSink interface {
	PushTransform(m scene.Transform2D)
	PopTransform()
	PushClipRect(rect geom.RectF, radii [4]float32)
	PopClip()
	PushOpacity(opacity float32)
	PopOpacity()
	FillPath(path Path, rule FillRule, paint Paint)
	StrokePath(path Path, stroke StrokeStyle, paint Paint)
	DrawText(x, y float32, layout *text.Layout, paint Paint)
}

// Doc is a compiled, immutable, goroutine-safe SVG document ready for zero-allocation
// emission onto any L0 EmitSink.
type Doc struct {
	viewBox          geom.RectF
	w, h             float32
	align            Align
	meetOrSlice      MeetOrSlice
	hasViewBox       bool
	ops              []drawOp
	darkOps          []drawOp
	pathCount        int
	textCount        int
	usesCurrentColor bool
	unsupported      []string
}

type opKind uint8

const (
	opPushTransform opKind = iota
	opPopTransform
	opPushClipRect
	opPushClipRounded
	opPopClip
	opPushOpacity
	opPopOpacity
	opFillPath
	opStrokePath
	opText
)

type gradStop struct {
	offset    float32
	color     [4]float32
	opacity   float32
	isCurrent bool
}

type compiledPaint struct {
	hasColor  bool
	isCurrent bool
	color     [4]float32 // premul RGBA; when isCurrent=true, color[3] holds element alpha

	hasGrad        bool
	gradKind       PaintKind
	spread         GradientSpread
	interp         GradientInterp
	userSpace      bool
	p0             [2]float32
	p1             [2]float32
	innerR         float32
	radius         float32
	gradMat        scene.Transform2D
	stops          []gradStop
	staticStops    []PaintStop
	hasCurrentStop bool
}

type textAnchor uint8

const (
	anchorStart textAnchor = iota
	anchorMiddle
	anchorEnd
)

type drawOp struct {
	kind       opKind
	mat        scene.Transform2D
	rect       geom.RectF
	radii      [4]float32
	opacity    float32
	path       Path
	fillRule   FillRule
	stroke     StrokeStyle
	nonScaling bool
	paint      compiledPaint
	textStr    string
	textPos    [2]float32
	textStyle  TextStyle
	textAnchor textAnchor
}

// Parse parses and compiles a full SVG document (including <style>, <text>, and <marker>).
func Parse(data []byte) (*Doc, error) {
	return parseSVG(data, false)
}

// MustParse parses data with Parse and panics on error.
func MustParse(data []byte) *Doc {
	d, err := Parse(data)
	if err != nil {
		panic(fmt.Sprintf("svg.MustParse: %v", err))
	}
	return d
}

// ParseBasic parses and compiles an SVG icon/vector document without CSS <style>
// sheets, <text>, or <marker> evaluation.
func ParseBasic(data []byte) (*Doc, error) {
	return parseSVG(data, true)
}

// MustParseBasic parses data with ParseBasic and panics on error.
func MustParseBasic(data []byte) *Doc {
	d, err := ParseBasic(data)
	if err != nil {
		panic(fmt.Sprintf("svg.MustParseBasic: %v", err))
	}
	return d
}

// Size returns the intrinsic document width and height in CSS pixels / DIPs.
func (d *Doc) Size() (w, h float32) {
	if d == nil {
		return 0, 0
	}
	return d.w, d.h
}

// ViewBox returns the SVG coordinate viewBox (matching (0, 0, w, h) when omitted).
func (d *Doc) ViewBox() geom.RectF {
	if d == nil {
		return geom.RectF{}
	}
	return d.viewBox
}

// UsesCurrentColor reports whether rendering varies with DrawOptions.CurrentColor.
func (d *Doc) UsesCurrentColor() bool {
	return d != nil && d.usesCurrentColor
}

// UsesColorScheme reports whether the document contains a distinct dark-scheme tree.
func (d *Doc) UsesColorScheme() bool {
	return d != nil && len(d.darkOps) > 0
}

// HasText reports whether the compiled document contains <text> draw operations.
func (d *Doc) HasText() bool {
	return d != nil && d.textCount > 0
}

// Unsupported returns a sorted, deduplicated list of SVG elements, CSS properties,
// selectors, or at-rules present in the source document that are omitted during Emit.
func (d *Doc) Unsupported() []string {
	if d == nil {
		return nil
	}
	return slices.Clone(d.unsupported)
}

// OpCount returns the number of flat compiled IR ops in the default scheme.
func (d *Doc) OpCount() int {
	if d == nil {
		return 0
	}
	return len(d.ops)
}

// PathCount returns the number of compiled fill/stroke path operations.
func (d *Doc) PathCount() int {
	if d == nil {
		return 0
	}
	return d.pathCount
}
