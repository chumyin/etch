package svg

import (
	"fmt"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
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
