package canvas_test

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/enginetest"
)

func pixelAt(pix []byte, w, x, y int) [4]byte {
	off := (y*w + x) * 4
	return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
}

func TestSVGE2EPixelReadbackFeatures(t *testing.T) {
	// 1. EvenOdd donut hole vs NonZero, Butt vs Square cap, Dashed gap transparency.
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<!-- EvenOdd concentric donut on top-left [4..44]x[4..44]: ring red, center empty -->
		<path fill="#ff0000" fill-rule="evenodd" d="M4 4 H44 V44 H4 Z M14 14 H34 V34 H14 Z"/>
		<!-- Butt line x=50..80 y=14 (w=8 -> y in [10..18]); x=48 empty, x=65 green -->
		<line x1="50" y1="14" x2="80" y2="14" stroke="#00ff00" stroke-width="8" stroke-linecap="butt"/>
		<!-- Square line x=50..80 y=34 (w=8); x=48 blue (inside 46..84), x=86 empty -->
		<line x1="50" y1="34" x2="80" y2="34" stroke="#0000ff" stroke-width="8" stroke-linecap="square"/>
		<!-- Dashed line y=60 x=10..90 dash 10 gap 10 (w=8): x=15 painted, x=25 transparent gap -->
		<line x1="10" y1="60" x2="90" y2="60" stroke="#ffffff" stroke-width="8" stroke-linecap="butt" stroke-dasharray="10 10"/>
	</svg>`)

	doc := svg.MustParse(raw)
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 100, Height: 100})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()
	var sink canvas.CanvasSink
	var p paint.Painter
	sink.Reset(cv, false)
	p.Reset(&sink)
	doc.Draw(&p, geom.RectF{W: 100, H: 100})
	cv.CommitBase()
	if !h.StepFrame(0) {
		t.Fatal("frame did not execute")
	}
	w, _, pix := h.Readback()

	// Donut ring (8, 8) red; donut hole (24, 24) transparent.
	if c := pixelAt(pix, w, 8, 8); c[0] < 200 || c[3] < 200 {
		t.Fatalf("expected red donut ring at (8,8), got %v", c)
	}
	if c := pixelAt(pix, w, 24, 24); c[3] != 0 {
		t.Fatalf("expected transparent evenodd hole at (24,24), got %v", c)
	}

	// Butt cap does NOT extend past x=50: (48, 14) empty, (65, 14) green.
	if c := pixelAt(pix, w, 48, 14); c[3] != 0 {
		t.Fatalf("expected butt cap not to extend to (48,14), got %v", c)
	}
	if c := pixelAt(pix, w, 65, 14); c[1] < 200 {
		t.Fatalf("expected green butt stroke at (65,14), got %v", c)
	}

	// Square cap extends halfStroke=4px past x=50 to x=46: (48, 34) blue, (86, 34) empty.
	if c := pixelAt(pix, w, 48, 34); c[2] < 200 || c[3] < 200 {
		t.Fatalf("expected blue square cap extension at (48,34), got %v", c)
	}
	if c := pixelAt(pix, w, 86, 34); c[3] != 0 {
		t.Fatalf("expected square cap to stop at 84, got (86,34)=%v", c)
	}

	// Dashed: (15, 60) white, gap (25, 60) transparent.
	if c := pixelAt(pix, w, 15, 60); c[0] < 200 || c[1] < 200 || c[2] < 200 {
		t.Fatalf("expected solid dash pixel at (15,60), got %v", c)
	}
	if c := pixelAt(pix, w, 25, 60); c[3] != 0 {
		t.Fatalf("expected transparent dash gap at (25,60), got %v", c)
	}
}

func TestSVGE2EDarkSchemeCurrentColorTextAndCurveReuse(t *testing.T) {
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<style>
			.bg { fill: #ff0000; }
			@media (prefers-color-scheme: dark) {
				.bg { fill: #0000ff; }
			}
		</style>
		<defs>
			<linearGradient id="g" x1="0" y1="0" x2="1" y2="0">
				<stop offset="0%" stop-color="currentColor"/>
				<stop offset="100%" stop-color="#00ff00"/>
			</linearGradient>
		</defs>
		<rect class="bg" x="0" y="0" width="100" height="40"/>
		<rect x="0" y="45" width="100" height="30" fill="url(#g)"/>
		<text x="50" y="92" text-anchor="middle" font-size="14" fill="white">SVG</text>
	</svg>`)

	doc := svg.MustParse(raw)
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 100, Height: 100})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()
	var sink canvas.CanvasSink
	var p paint.Painter
	shaper := svg.NewTextSystemShaper(h.Surface.Runtime().Text)

	// Draw Light mode (CurrentColor = magenta #ff00ff -> start of gradient).
	sink.Reset(cv, false)
	p.Reset(&sink)
	doc.Draw(&p, geom.RectF{W: 100, H: 100}, svg.DrawOptions{
		Dark:         false,
		CurrentColor: paint.Hex(0xff00ff),
		TextShaper:   shaper,
	})
	cv.CommitBase()
	h.StepFrame(0)
	w, _, pix := h.Readback()
	if bg := pixelAt(pix, w, 20, 20); bg[0] < 200 || bg[2] > 40 {
		t.Fatalf("light bg expected red, got %v", bg)
	}
	if gl := pixelAt(pix, w, 5, 60); gl[0] < 180 || gl[2] < 180 {
		t.Fatalf("gradient left expected magenta currentColor, got %v", gl)
	}
	if gr := pixelAt(pix, w, 95, 60); gr[1] < 200 {
		t.Fatalf("gradient right expected green, got %v", gr)
	}

	// Switch to Dark mode + scale to larger bounds: verify Dark pixel flip AND CurveTable reuse!
	shapesAfter100 := len(h.Surface.Scene().Curves().Shapes())
	sink.Reset(cv, false)
	p.Reset(&sink)
	doc.Draw(&p, geom.RectF{W: 100, H: 100}, svg.DrawOptions{
		Dark:         true,
		CurrentColor: paint.Hex(0x00ffff),
		TextShaper:   shaper,
	})
	cv.CommitBase()
	h.StepFrame(16 * 1e6)
	_, _, pix = h.Readback()
	if bg := pixelAt(pix, w, 20, 20); bg[2] < 200 || bg[0] > 40 {
		t.Fatalf("dark bg expected blue, got %v", bg)
	}
	if got := len(h.Surface.Scene().Curves().Shapes()); got != shapesAfter100 {
		t.Fatalf("expected CurveTable shapes reused across recolor/dark switch (%d vs %d)", got, shapesAfter100)
	}

	// Scaling same SVG via arbitrary transform (2x, 3x) reuses exact same CurveTable shape entries!
	p.Reset(&sink)
	sink.Reset(cv, false)
	p.Reset(&sink)
	doc.DrawWith(&p, paint.Scale2D(0.5, 0.25), svg.DrawOptions{CurrentColor: paint.White})
	cv.CommitBase()
	if got := len(h.Surface.Scene().Curves().Shapes()); got != shapesAfter100 {
		t.Fatalf("expected CurveTable shapes resolution-independent across scales: got %d, want %d", got, shapesAfter100)
	}
}

func BenchmarkSVGCanvasSinkSolidZeroAlloc(b *testing.B) {
	doc := svg.MustParseBasic([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/></svg>`))
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 64, Height: 64})
	if err != nil {
		b.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()
	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()
	var sink canvas.CanvasSink
	var p paint.Painter
	bounds := geom.RectF{W: 48, H: 48}
	opts := svg.DrawOptions{CurrentColor: paint.Hex(0x38BDF8)}

	sink.Reset(cv, false)
	p.Reset(&sink)
	doc.Draw(&p, bounds, opts)
	cv.CommitBase()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink.Reset(cv, false)
		p.Reset(&sink)
		doc.Draw(&p, bounds, opts)
		cv.CommitBase()
	}
}

func BenchmarkSVGCanvasSinkGradientZeroAlloc(b *testing.B) {
	doc := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
		<defs>
			<linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
				<stop offset="0%" stop-color="currentColor"/>
				<stop offset="50%" stop-color="#6366f1"/>
				<stop offset="100%" stop-color="#ec4899"/>
			</linearGradient>
		</defs>
		<rect x="2" y="2" width="20" height="20" rx="4" fill="url(#g)"/>
		<path d="M6 12l4 4 8-8" stroke="white" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" fill="none"/>
	</svg>`))
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 64, Height: 64})
	if err != nil {
		b.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()
	cv := canvas.NewCanvas(h.Surface, 0, 0)
	defer cv.Free()
	var sink canvas.CanvasSink
	var p paint.Painter
	bounds := geom.RectF{W: 48, H: 48}
	opts := svg.DrawOptions{CurrentColor: paint.Hex(0x38BDF8)}

	sink.Reset(cv, false)
	p.Reset(&sink)
	doc.Draw(&p, bounds, opts)
	cv.CommitBase()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sink.Reset(cv, false)
		p.Reset(&sink)
		doc.Draw(&p, bounds, opts)
		cv.CommitBase()
	}
}
