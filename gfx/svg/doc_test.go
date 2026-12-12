package svg_test

import (
	"math"
	"slices"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/gfx/svgbridge"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
)

func collectOps(doc *svg.Doc, dst geom.RectF, opts svg.DrawOptions) []svg.Op {
	var ops []svg.Op
	doc.Emit(dst, opts, func(op *svg.Op) {
		ops = append(ops, *op)
	})
	return ops
}

func TestParseAndBasicEmit(t *testing.T) {
	t.Parallel()
	iconSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/></svg>`)
	doc, err := svg.ParseBasic(iconSVG)
	if err != nil {
		t.Fatalf("ParseBasic failed: %v", err)
	}
	w, h := doc.Size()
	if w != 24 || h != 24 {
		t.Fatalf("unexpected size: (%v, %v)", w, h)
	}
	if !doc.UsesCurrentColor() {
		t.Fatal("expected UsesCurrentColor=true")
	}
	if doc.PathCount() != 2 {
		t.Fatalf("expected 2 path ops, got %d", doc.PathCount())
	}

	sky := [4]float32{0x38 / 255.0, 0xBD / 255.0, 0xF8 / 255.0, 1}
	ops := collectOps(doc, geom.RectF{X: 0, Y: 0, W: 48, H: 48}, svg.DrawOptions{
		CurrentColor: sky,
	})
	var strokes []svg.Op
	for _, op := range ops {
		if op.Kind == svg.OpStrokePath {
			strokes = append(strokes, op)
		}
	}
	if len(strokes) != 2 {
		t.Fatalf("expected 2 stroke ops, got %d", len(strokes))
	}
	if strokes[0].Paint.Color != sky {
		t.Fatalf("expected CurrentColor resolved to %v, got %v", sky, strokes[0].Paint.Color)
	}

	// OverrideColor tints regardless of fill colors.
	green := [4]float32{0x22 / 255.0, 0xC5 / 255.0, 0x5E / 255.0, 1}
	ops = collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{
		OverrideColor: green,
		HasOverride:   true,
	})
	if ops[0].Paint.Color != green {
		t.Fatalf("expected OverrideColor=%v, got %v", green, ops[0].Paint.Color)
	}
}

func TestTextSystemShaperAndUnsupportedReport(t *testing.T) {
	t.Parallel()
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 40">
		<defs><filter id="f"/><pattern id="pat"/></defs>
		<rect width="120" height="40" fill="#111" filter="url(#f)"/>
		<text x="60" y="24" text-anchor="middle" font-size="14" fill="white">Hello Etch</text>
	</svg>`)
	doc, err := svg.Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !doc.HasText() {
		t.Fatal("expected HasText=true")
	}
	unsup := doc.Unsupported()
	if len(unsup) < 3 {
		t.Fatalf("expected unsupported items (<filter>, <pattern>, filter), got %v", unsup)
	}

	sys := text.Shared()
	ops := collectOps(doc, geom.RectF{W: 120, H: 40}, svg.DrawOptions{
		TextShaper: svg.NewTextSystemShaper(sys),
	})
	sawText := false
	for _, op := range ops {
		if op.Kind == svg.OpDrawText && op.TextLayout != nil {
			sawText = true
			if op.TextX >= 60 {
				t.Fatalf("expected middle anchor to shift X < 60, got %v", op.TextX)
			}
		}
	}
	if !sawText {
		t.Fatal("expected DrawText emitted via NewTextSystemShaper")
	}
}

func TestBuildCurveAndCurveTableIntegration(t *testing.T) {
	t.Parallel()
	doc := svg.MustParseBasic([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M2 12 C2 6 18 6 18 12 Z" fill="#ff0000"/></svg>`))
	ops := collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{})
	if len(ops) != 1 || ops[0].Kind != svg.OpFillPath {
		t.Fatalf("expected 1 fill op, got %+v", ops)
	}
	p := ops[0].Path
	if p.Hash() == 0 {
		t.Fatal("expected non-zero path Hash")
	}
	if p.Len() == 0 || p.Bounds().W <= 0 {
		t.Fatalf("expected non-empty path with bounds, got len=%d bounds=%+v", p.Len(), p.Bounds())
	}
	ct := scene.NewCurveTable()
	id1, bbox, ok := ct.Intern(p.Hash(), true, func(b *scene.CurveBuilder) { svgbridge.PathBuildCurve(p, b) })
	if !ok || id1 == 0 || bbox[2] <= bbox[0] {
		t.Fatalf("CurveTable.Intern failed: ok=%v id=%d bbox=%v", ok, id1, bbox)
	}
	id2, _, ok2 := ct.Lookup(p.Hash(), true)
	if !ok2 || id2 != id1 {
		t.Fatalf("expected O(1) Lookup hit with id=%d, got id=%d ok=%v", id1, id2, ok2)
	}
}

func TestDocEmitGradientZeroAlloc(t *testing.T) {
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
		<defs>
			<linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
				<stop offset="0%" stop-color="currentColor"/>
				<stop offset="50%" stop-color="#6366f1"/>
				<stop offset="100%" stop-color="#ec4899"/>
			</linearGradient>
		</defs>
		<rect x="2" y="2" width="20" height="20" rx="4" fill="url(#g)"/>
		<path d="M6 12l4 4 8-8" stroke="white" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" fill="none"/>
	</svg>`)
	doc := svg.MustParse(raw)
	opts := svg.DrawOptions{CurrentColor: [4]float32{1, 1, 1, 1}}
	bounds := geom.RectF{W: 24, H: 24}
	noop := func(*svg.Op) {}
	allocs := testing.AllocsPerRun(100, func() {
		doc.Emit(bounds, opts, noop)
	})
	if allocs > 0 {
		t.Fatalf("Doc.Emit allocated %.2f times/call, want 0", allocs)
	}
}

func BenchmarkDocEmitGradientZeroAlloc(b *testing.B) {
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
		<defs>
			<linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
				<stop offset="0%" stop-color="currentColor"/>
				<stop offset="50%" stop-color="#6366f1"/>
				<stop offset="100%" stop-color="#ec4899"/>
			</linearGradient>
		</defs>
		<rect x="2" y="2" width="20" height="20" rx="4" fill="url(#g)"/>
		<path d="M6 12l4 4 8-8" stroke="white" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" fill="none"/>
	</svg>`)
	doc := svg.MustParse(raw)
	opts := svg.DrawOptions{CurrentColor: [4]float32{1, 1, 1, 1}}
	bounds := geom.RectF{W: 24, H: 24}
	noop := func(*svg.Op) {}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc.Emit(bounds, opts, noop)
	}
}

func TestGradientsUseNestedSVGAndColorScheme(t *testing.T) {
	t.Parallel()
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<style>
			.box { fill: #111111; }
			@media (prefers-color-scheme: dark) {
				.box { fill: #ffffff; }
			}
		</style>
		<defs>
			<linearGradient id="base" spreadMethod="reflect" color-interpolation="linearRGB">
				<stop offset="0" stop-color="red"/>
				<stop offset="1" stop-color="blue"/>
			</linearGradient>
			<linearGradient id="grad1" href="#base" x1="0" y1="0" x2="1" y2="0" gradientTransform="rotate(90 0.5 0.5)"/>
			<radialGradient id="rad1" gradientUnits="userSpaceOnUse" cx="50" cy="50" r="40" fr="10" spreadMethod="repeat">
				<stop offset="0%" stop-color="currentColor"/>
				<stop offset="0.5" stop-color="white"/>
				<stop offset="1" stop-color="black"/>
			</radialGradient>
			<g id="badge"><circle cx="0" cy="0" r="5" fill="currentColor"/></g>
		</defs>
		<rect x="10" y="20" width="60" height="30" fill="url(#grad1)"/>
		<circle cx="50" cy="50" r="40" fill="url(#rad1)"/>
		<use href="#badge" x="80" y="15"/>
		<g opacity="0.5"><rect class="box" x="0" y="0" width="10" height="10"/></g>
	</svg>`)

	doc, err := svg.Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !doc.UsesCurrentColor() {
		t.Fatal("expected currentColor stop/use to mark UsesCurrentColor")
	}
	if !doc.UsesColorScheme() {
		t.Fatal("expected UsesColorScheme=true")
	}

	green := [4]float32{0x10 / 255.0, 0xB9 / 255.0, 0x81 / 255.0, 1}
	ops := collectOps(doc, geom.RectF{W: 100, H: 100}, svg.DrawOptions{
		CurrentColor: green,
	})

	var fills []svg.Op
	for _, op := range ops {
		if op.Kind == svg.OpFillPath {
			fills = append(fills, op)
		}
	}
	if len(fills) != 4 {
		t.Fatalf("expected 4 filled ops, got %d", len(fills))
	}
	b0 := fills[0].Paint
	if b0.Kind != svg.PaintLinearGradient || b0.Spread != svg.SpreadReflect || b0.Interp != svg.InterpLinearRGB {
		t.Fatalf("unexpected inherited linear gradient paint: %+v", b0)
	}
	// objectBoundingBox (10,20,60,30) + rotate(90,0.5,0.5):
	// p0=(0,0) -> (0.5,0)*scale(60,30)+(10,20) = (40,20)? Wait:
	// Rotate90(0.5,0.5)*(0,0): x'=0.5+0.5=1, y'=0.5-0.5=0 -> (70, 20);
	// p1=(1,0) -> (1,1) -> (70, 50)!
	// Check LinearEndpoints maps exact vertical gradient across bbox (x ignored, y: 20->50)!
	ep0, ep1 := b0.LinearEndpoints()
	if math.Abs(float64(ep0[0]-70)) > 1e-3 || math.Abs(float64(ep0[1]-20)) > 1e-3 ||
		math.Abs(float64(ep1[0]-70)) > 1e-3 || math.Abs(float64(ep1[1]-50)) > 1e-3 {
		t.Fatalf("unexpected LinearEndpoints: %v -> %v, want (70,20)->(70,50)", ep0, ep1)
	}

	b1 := fills[1].Paint
	if b1.Kind != svg.PaintRadialGradient || b1.Spread != svg.SpreadRepeat || b1.InnerRadius != 10 || b1.Radius != 40 {
		t.Fatalf("unexpected radial gradient paint: %+v", b1)
	}
	if b1.StopAt(0).Color != green {
		t.Fatalf("expected radial stop[0] currentColor=%v, got %v", green, b1.StopAt(0).Color)
	}

	// Dark scheme check: .box fill becomes white!
	ops = collectOps(doc, geom.RectF{W: 100, H: 100}, svg.DrawOptions{Dark: true})
	lastFill := ops[len(ops)-2] // before popOpacity
	if lastFill.Kind != svg.OpFillPath || lastFill.Paint.Color != ([4]float32{1, 1, 1, 1}) {
		t.Fatalf("expected dark scheme .box fill=white, got %+v", lastFill)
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

	// Draw into 80x80 (scale=2) -> non-scaling stroke of 2 must emit Width 1 in local coords!
	ops := collectOps(doc, geom.RectF{W: 80, H: 80}, svg.DrawOptions{})

	if len(ops) < 5 {
		t.Fatalf("expected >=5 ops, got %d", len(ops))
	}
	// op[0] is pushXF(scale=2), op[1] is pushClip(4,4,32,32, radii=6)
	if ops[1].Kind != svg.OpPushClip || ops[1].Radii != ([4]float32{6, 6, 6, 6}) {
		t.Fatalf("expected rounded clip radius 6 in local coords, got %+v", ops[1])
	}
	// First rect had paint-order="stroke fill" and StrokeWidth=2 with JoinMiter -> expanded FillPath BEFORE red fill!
	if ops[2].Paint.Color != ([4]float32{0, 0, 0, 1}) || ops[3].Paint.Color != ([4]float32{1, 0, 0, 1}) {
		t.Fatalf("expected stroke before fill via paint-order: op2=%v op3=%v", ops[2].Paint.Color, ops[3].Paint.Color)
	}

	sawScaledLine := false
	sawVisibleChild := false
	sawHiddenSibling := false
	markerArrows := 0
	for _, op := range ops {
		if op.Kind == svg.OpStrokePath && math.Abs(float64(op.Stroke.Width-1)) < 1e-4 {
			sawScaledLine = true
		}
		if op.Kind == svg.OpFillPath && op.Paint.Color == ([4]float32{0, 0, 1, 1}) {
			markerArrows++
		}
		if op.Paint.Color == ([4]float32{1, 1, 0, 1}) {
			sawHiddenSibling = true
		}
		if op.Paint.Color == ([4]float32{1, 0xA5 / 255.0, 0, 1}) {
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

func TestDrawOptionsHasCurrentColorTransparent(t *testing.T) {
	t.Parallel()
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
		<defs>
			<linearGradient id="g" x1="0" y1="0" x2="1" y2="0">
				<stop offset="0%" stop-color="currentColor"/>
				<stop offset="100%" stop-color="#ff0000"/>
			</linearGradient>
		</defs>
		<rect x="0" y="0" width="8" height="8" fill="currentColor"/>
		<path d="M2 12h20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
		<rect x="8" y="0" width="8" height="8" fill="url(#g)"/>
		<rect x="16" y="0" width="8" height="8" fill="#00ff00"/>
	</svg>`)
	doc, err := svg.Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	// Zero-value DrawOptions{} still defaults currentColor to opaque black [0,0,0,1].
	black := [4]float32{0, 0, 0, 1}
	opsDefault := collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{})
	var defFills, defStrokes []svg.Op
	for _, op := range opsDefault {
		switch op.Kind {
		case svg.OpFillPath:
			defFills = append(defFills, op)
		case svg.OpStrokePath:
			defStrokes = append(defStrokes, op)
		}
	}
	if len(defFills) != 3 || len(defStrokes) != 1 {
		t.Fatalf("default DrawOptions: expected 3 fills and 1 stroke, got %d fills and %d strokes", len(defFills), len(defStrokes))
	}
	if defFills[0].Paint.Color != black {
		t.Fatalf("default DrawOptions: expected solid currentColor fill=%v, got %v", black, defFills[0].Paint.Color)
	}
	if defStrokes[0].Paint.Color != black {
		t.Fatalf("default DrawOptions: expected currentColor stroke=%v, got %v", black, defStrokes[0].Paint.Color)
	}
	if defFills[1].Paint.StopAt(0).Color != black {
		t.Fatalf("default DrawOptions: expected gradient currentColor stop=%v, got %v", black, defFills[1].Paint.StopAt(0).Color)
	}

	// Transparent CurrentColor with HasCurrentColor: true renders transparent currentColor (not opaque black).
	transparent := [4]float32{0, 0, 0, 0}
	opsTrans := collectOps(doc, geom.RectF{W: 24, H: 24}, svg.DrawOptions{
		CurrentColor:    transparent,
		HasCurrentColor: true,
	})
	var transFills, transStrokes []svg.Op
	for _, op := range opsTrans {
		switch op.Kind {
		case svg.OpFillPath:
			transFills = append(transFills, op)
		case svg.OpStrokePath:
			transStrokes = append(transStrokes, op)
		}
	}
	if len(transStrokes) != 0 {
		t.Fatalf("HasCurrentColor transparent: expected 0 strokes (transparent omitted), got %d (%+v)", len(transStrokes), transStrokes)
	}
	if len(transFills) != 2 {
		t.Fatalf("HasCurrentColor transparent: expected 2 fills (gradient + green rect, solid currentColor omitted), got %d", len(transFills))
	}
	if transFills[0].Paint.Kind != svg.PaintLinearGradient {
		t.Fatalf("HasCurrentColor transparent: expected first fill to be linear gradient, got %+v", transFills[0].Paint)
	}
	if transFills[0].Paint.StopAt(0).Color != transparent {
		t.Fatalf("HasCurrentColor transparent: expected gradient stop[0]=%v, got %v", transparent, transFills[0].Paint.StopAt(0).Color)
	}
	if transFills[0].Paint.StopAt(1).Color != ([4]float32{1, 0, 0, 1}) {
		t.Fatalf("HasCurrentColor transparent: expected gradient stop[1]=red, got %v", transFills[0].Paint.StopAt(1).Color)
	}
	if transFills[1].Paint.Color != ([4]float32{0, 1, 0, 1}) {
		t.Fatalf("HasCurrentColor transparent: expected control green rect, got %v", transFills[1].Paint.Color)
	}
}
