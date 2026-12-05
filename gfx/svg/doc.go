package svg

import (
	"fmt"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/text"
)

// FitMode controls how Doc.Draw fits the SVG's natural viewBox/size into target bounds.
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
// Passing nil leaves <text> elements unrendered while vector geometry still draws.
type TextShaper interface {
	Layout(content string, style TextStyle) *text.Layout
}

// DrawOptions configures runtime SVG rendering parameters on Doc.Draw.
type DrawOptions struct {
	// CurrentColor resolves SVG `currentColor` values (defaults to black when zero-alpha).
	CurrentColor paint.Color
	// OverrideColor replaces all drawn paints with a monochrome tint (preserving relative alpha) when HasOverride is true.
	OverrideColor paint.Color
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

// Doc is a compiled, immutable, goroutine-safe SVG document ready for zero-allocation
// emission onto any paint.Painter.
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
	color     paint.Color
	opacity   float32
	isCurrent bool
}

type compiledPaint struct {
	hasColor  bool
	isCurrent bool
	color     paint.Color

	hasGrad        bool
	gradKind       paint.BrushKind
	spread         paint.SpreadMethod
	interp         paint.ColorInterp
	userSpace      bool
	p0             paint.PtF
	p1             paint.PtF
	center         paint.PtF
	innerR         float32
	radius         float32
	gradMat        paint.Mat2D
	stops          []gradStop
	staticStops    []paint.GradientStop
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
	mat        paint.Mat2D
	rect       geom.RectF
	radii      [4]float32
	opacity    float32
	path       paint.Path
	fillRule   paint.FillRule
	strokeW    float32
	nonScaling bool
	paint      compiledPaint
	textStr    string
	textPos    paint.PtF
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
// selectors, or at-rules present in the source document that are omitted during Draw.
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
