package svg_test

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
)

func TestParseAndBasicRecorder(t *testing.T) {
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

	rec := paint.NewRecorder(paint.RecorderOptions{})
	p := paint.NewPainter(rec)
	doc.Draw(p, geom.RectF{X: 0, Y: 0, W: 48, H: 48}, svg.DrawOptions{
		CurrentColor: paint.Hex(0x38BDF8),
	})
	ops := rec.Ops()
	if len(ops) != 2 {
		t.Fatalf("expected 2 recorded ops, got %d", len(ops))
	}
	if ops[0].Color != paint.Hex(0x38BDF8) {
		t.Fatalf("expected CurrentColor resolved to 0x38BDF8, got %+v", ops[0].Color)
	}

	// OverrideColor tints regardless of fill colors.
	rec.Reset()
	p.Reset(rec)
	doc.Draw(p, geom.RectF{W: 24, H: 24}, svg.DrawOptions{
		OverrideColor: paint.Hex(0x22C55E),
		HasOverride:   true,
	})
	if rec.Ops()[0].Color != paint.Hex(0x22C55E) {
		t.Fatalf("expected OverrideColor=0x22C55E, got %+v", rec.Ops()[0].Color)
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
	rec := paint.NewRecorder(paint.RecorderOptions{})
	p := paint.NewPainter(rec)
	doc.Draw(p, geom.RectF{W: 120, H: 40}, svg.DrawOptions{
		TextShaper: svg.NewTextSystemShaper(sys),
	})
	sawText := false
	for _, op := range rec.Ops() {
		if op.Kind == paint.OpText && op.TextLayout != nil {
			sawText = true
			if op.TextPos.X >= 60 {
				t.Fatalf("expected middle anchor to shift X < 60, got %v", op.TextPos.X)
			}
		}
	}
	if !sawText {
		t.Fatal("expected OpText emitted via NewTextSystemShaper")
	}
}

type noopDrawSink struct{}

func (noopDrawSink) FillRect(*paint.DrawState, geom.RectF, [4]float32, paint.Color)          {}
func (noopDrawSink) Border(*paint.DrawState, geom.RectF, paint.BorderStyle)                  {}
func (noopDrawSink) Shadow(*paint.DrawState, geom.RectF, paint.ShadowStyle)                  {}
func (noopDrawSink) FillPath(*paint.DrawState, []paint.PathCmd, paint.FillRule, paint.Color) {}
func (noopDrawSink) StrokePath(*paint.DrawState, []paint.PathCmd, float32, paint.Color)      {}
func (noopDrawSink) FillPathBrush(*paint.DrawState, []paint.PathCmd, uint64, paint.FillRule, paint.Brush) {
}
func (noopDrawSink) StrokePathBrush(*paint.DrawState, []paint.PathCmd, uint64, float32, paint.Brush) {
}
func (noopDrawSink) Image(*paint.DrawState, geom.RectF, [4]float32, gpu.ImageHandle, geom.RectF, paint.Color) {
}
func (noopDrawSink) Text(*paint.DrawState, paint.PtF, *text.Layout, paint.Color) {}
func (noopDrawSink) TextColored(*paint.DrawState, paint.PtF, *text.Layout, paint.Color, []paint.TextColorSpan) {
}
func (noopDrawSink) OverlayFill(*paint.DrawState, geom.RectF, [4]float32, paint.Color) {}

// BenchmarkDocDrawGradientZeroAlloc checks zero-allocation emission of a dynamic
// currentColor + gradient SVG through paint.Painter.
func BenchmarkDocDrawGradientZeroAlloc(b *testing.B) {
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
	var sink noopDrawSink
	p := paint.NewPainter(sink)
	bounds := geom.RectF{X: 0, Y: 0, W: 48, H: 48}
	opts := svg.DrawOptions{CurrentColor: paint.Hex(0x38BDF8)}

	// Warm up Painter stopScratch for steady-state draw.
	doc.Draw(p, bounds, opts)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Reset(sink)
		doc.Draw(p, bounds, opts)
	}
}
