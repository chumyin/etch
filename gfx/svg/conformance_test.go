package svg_test

import (
	"math"
	"slices"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
)

func TestUseSymbolInheritanceAndCycleGuard(t *testing.T) {
	t.Parallel()
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 50">
		<defs>
			<symbol id="badge" viewBox="0 0 20 20">
				<circle id="c1" cx="10" cy="10" r="8"/>
				<rect x="4" y="4" width="4" height="4" fill="#00ff00"/>
			</symbol>
			<g id="loopA"><use href="#loopB"/></g>
			<g id="loopB"><use href="#loopA"/></g>
		</defs>
		<use href="#badge" x="10" y="5" width="40" height="40" fill="#ff0000"/>
		<use href="#loopA"/>
	</svg>`)
	doc, err := svg.Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	rec := paint.NewRecorder(paint.RecorderOptions{})
	p := paint.NewPainter(rec)
	doc.Draw(p, geom.RectF{W: 100, H: 50})

	var fills []paint.RecordOp
	for _, op := range rec.Ops() {
		if op.Kind == paint.OpFillPath {
			fills = append(fills, op)
		}
	}
	if len(fills) != 2 {
		t.Fatalf("expected 2 FillPath ops from <symbol>, got %d", len(fills))
	}
	// First circle inherits red from <use>, second rect keeps explicit green.
	if fills[0].Color != paint.Hex(0xff0000) {
		t.Fatalf("expected circle to inherit use fill #ff0000, got %+v", fills[0].Color)
	}
	if fills[1].Color != paint.Hex(0x00ff00) {
		t.Fatalf("expected rect to keep explicit fill #00ff00, got %+v", fills[1].Color)
	}
}

func TestGradientInheritanceTransformSpreadAndLinearRGB(t *testing.T) {
	t.Parallel()
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<defs>
			<linearGradient id="base">
				<stop offset="0%" stop-color="#ff0000"/>
				<stop offset="100%" stop-color="#0000ff" stop-opacity="0.5"/>
			</linearGradient>
			<linearGradient id="grad1" href="#base" x1="0" y1="0" x2="1" y2="0" spreadMethod="reflect" color-interpolation="linearRGB" gradientTransform="rotate(90 0.5 0.5)"/>
			<radialGradient id="rad1" gradientUnits="userSpaceOnUse" cx="50" cy="50" r="40" fr="10" spreadMethod="repeat">
				<stop offset="0%" stop-color="currentColor"/>
				<stop offset="0.5" stop-color="white"/>
				<stop offset="1" stop-color="black"/>
			</radialGradient>
		</defs>
		<rect x="10" y="20" width="60" height="30" fill="url(#grad1)"/>
		<circle cx="50" cy="50" r="40" fill="url(#rad1)"/>
	</svg>`)

	doc, err := svg.Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !doc.UsesCurrentColor() {
		t.Fatal("expected radial gradient currentColor stop to mark UsesCurrentColor")
	}

	rec := paint.NewRecorder(paint.RecorderOptions{})
	p := paint.NewPainter(rec)
	doc.Draw(p, geom.RectF{W: 100, H: 100}, svg.DrawOptions{
		CurrentColor: paint.Hex(0x10B981),
	})

	ops := rec.Ops()
	if len(ops) != 2 {
		t.Fatalf("expected 2 filled gradient ops, got %d", len(ops))
	}
	b0 := ops[0].Brush
	if !ops[0].HasBrush || b0.Kind != paint.BrushLinear || b0.Spread != paint.SpreadReflect || b0.Interp != paint.InterpLinearRGB {
		t.Fatalf("unexpected inherited linear gradient brush: %+v", b0)
	}
	// objectBoundingBox (10,20,60,30) composed with rotate(90,0.5,0.5):
	// (0, 0.5) -> rotate90 around (0.5,0.5) = (0.5, 0) -> bbox = (10+30, 20+0) = (40, 20)
	gx, gy := paint.ApplyMat2D(b0.Transform, 0, 0.5)
	if math.Abs(float64(gx-40)) > 1e-3 || math.Abs(float64(gy-20)) > 1e-3 {
		t.Fatalf("unexpected objectBoundingBox*gradientTransform mapping: (%v,%v) != (40,20)", gx, gy)
	}

	b1 := ops[1].Brush
	if b1.Kind != paint.BrushRadial || b1.Spread != paint.SpreadRepeat || b1.InnerRadius != 10 || b1.Radius != 40 {
		t.Fatalf("unexpected radial gradient brush: %+v", b1)
	}
	if b1.Stops[0].Color != paint.Hex(0x10B981) {
		t.Fatalf("expected radial stop[0] currentColor=0x10B981, got %+v", b1.Stops[0].Color)
	}
}

func TestPaintOrderMarkersClipAndNonScalingStroke(t *testing.T) {
	t.Parallel()
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40">
		<defs>
			<clipPath id="cpRect"><rect x="4" y="4" width="32" height="32" rx="6"/></clipPath>
			<clipPath id="cpPoly"><polygon points="0,0 40,0 20,40"/></clipPath>
			<marker id="arrow" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
				<path d="M 0 0 L 10 5 L 0 10 z" fill="blue"/>
			</marker>
		</defs>
		<g clip-path="url(#cpRect)">
			<rect x="0" y="0" width="40" height="40" fill="red" stroke="black" stroke-width="2" paint-order="stroke fill"/>
		</g>
		<line x1="5" y1="20" x2="35" y2="20" stroke="black" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linecap="round" marker-start="url(#arrow)" marker-end="url(#arrow)"/>
		<g visibility="hidden">
			<circle cx="10" cy="10" r="4" fill="yellow"/>
			<circle cx="20" cy="20" r="4" fill="orange" visibility="visible"/>
		</g>
		<rect x="0" y="0" width="10" height="10" clip-path="url(#cpPoly)" fill="green"/>
	</svg>`)

	doc, err := svg.Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !slices.Contains(doc.Unsupported(), "clip-path-shape") {
		t.Fatalf("expected clip-path-shape reported for polygon clipPath, got %v", doc.Unsupported())
	}

	rec := paint.NewRecorder(paint.RecorderOptions{})
	p := paint.NewPainter(rec)
	// Draw into 80x80 (scale=2) -> non-scaling stroke of 2 must record StrokeWidth 1 in local coords!
	doc.Draw(p, geom.RectF{W: 80, H: 80})

	ops := rec.Ops()
	if len(ops) < 5 {
		t.Fatalf("expected >=5 ops, got %d", len(ops))
	}
	// Verify rounded clip from <clipPath id="cpRect">
	if ops[0].State.Clip.Radii != paint.Radii(12) {
		t.Fatalf("expected rounded clip scaled by 2 -> radius 12, got %+v", ops[0].State.Clip)
	}
	// First rect had paint-order="stroke fill" and StrokeWidth=2 with JoinMiter -> expanded FillPath BEFORE red fill!
	if ops[0].Color != paint.Black || ops[1].Color != paint.Hex(0xff0000) {
		t.Fatalf("expected stroke before fill via paint-order: op0=%+v op1=%+v", ops[0].Color, ops[1].Color)
	}

	sawScaledLine := false
	sawVisibleChild := false
	sawHiddenSibling := false
	markerArrows := 0
	for _, op := range ops {
		if op.Kind == paint.OpStrokePath && math.Abs(float64(op.StrokeWidth-1)) < 1e-4 {
			sawScaledLine = true
		}
		if op.Kind == paint.OpFillPath && op.Color == paint.Hex(0x0000ff) {
			markerArrows++
		}
		if op.Color == paint.Hex(0xffff00) {
			sawHiddenSibling = true
		}
		if op.Color == paint.Hex(0xffa500) {
			sawVisibleChild = true
		}
	}
	if !sawScaledLine {
		t.Fatal("expected non-scaling-stroke to divide width by scale 2 -> 1.0")
	}
	if markerArrows != 2 {
		t.Fatalf("expected 2 marker arrows (start+end), got %d", markerArrows)
	}
	if sawHiddenSibling || !sawVisibleChild {
		t.Fatalf("visibility inheritance failed: hidden=%v visibleChild=%v", sawHiddenSibling, sawVisibleChild)
	}
}
