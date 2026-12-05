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
	t.Parallel()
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
	t.Parallel()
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

func renderSVGToPixels(t *testing.T, w, h int, doc *svg.Doc, opts svg.DrawOptions) []byte {
	t.Helper()
	hr, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer hr.Close()
	cv := canvas.NewCanvas(hr.Surface, 0, 0)
	defer cv.Free()
	var sink canvas.CanvasSink
	var p paint.Painter
	if doc.HasText() && opts.TextShaper == nil {
		opts.TextShaper = svg.NewTextSystemShaper(hr.Surface.Runtime().Text)
	}
	sink.Reset(cv, false)
	p.Reset(&sink)
	doc.Draw(&p, geom.RectF{W: float64(w), H: float64(h)}, opts)
	cv.CommitBase()
	if !hr.StepFrame(0) {
		t.Fatal("StepFrame failed")
	}
	_, _, pix := hr.Readback()
	out := make([]byte, len(pix))
	copy(out, pix)
	return out
}

func TestSVGE2ELeftTurnJoinsClosedDashesUserSpaceUseFallbackAndTextScale(t *testing.T) {
	t.Parallel()
	// 1. S-curve polyline with BOTH CCW left turn (40,30) and CW right turn (40,10) across miter, round, bevel.
	for _, join := range []string{"miter", "round", "bevel"} {
		doc := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 50">
			<path d="M 10 30 L 40 30 L 40 10 L 70 10" fill="none" stroke="white" stroke-width="10" stroke-linejoin="` + join + `" stroke-linecap="butt"/>
		</svg>`))
		pix := renderSVGToPixels(t, 80, 50, doc, svg.DrawOptions{})
		checkPts := [][2]int{{40, 30}, {42, 32}, {40, 10}, {38, 8}}
		if join != "miter" {
			checkPts = [][2]int{{40, 30}, {41, 31}, {40, 10}, {39, 9}}
		}
		for _, pt := range checkPts {
			c := pixelAt(pix, 80, pt[0], pt[1])
			if c[3] < 240 {
				t.Fatalf("join=%s corner winding hole at %v: got RGBA=%v", join, pt, c)
			}
		}
	}

	// 2. Closed dashed rectangle: verify seamless wrap-around join at vertex 0 (10, 10).
	dashRect := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 60 60">
		<rect x="10" y="10" width="40" height="40" fill="none" stroke="white" stroke-width="6" stroke-dasharray="16 8" stroke-linejoin="miter"/>
	</svg>`))
	pixDash := renderSVGToPixels(t, 60, 60, dashRect, svg.DrawOptions{})
	if c := pixelAt(pixDash, 60, 9, 9); c[3] < 240 {
		t.Fatalf("expected closed dashed vertex-0 miter corner at (9,9) filled, got RGBA=%v", c)
	}

	// 3. userSpaceOnUse default x2=100% resolves against SVG viewport (100px), not rect bbox.
	userGrad := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<defs>
			<linearGradient id="u" gradientUnits="userSpaceOnUse">
				<stop offset="0%" stop-color="#ff0000"/>
				<stop offset="100%" stop-color="#0000ff"/>
			</linearGradient>
		</defs>
		<rect x="50" y="10" width="40" height="20" fill="url(#u)"/>
	</svg>`))
	pixUG := renderSVGToPixels(t, 100, 100, userGrad, svg.DrawOptions{})
	cUG := pixelAt(pixUG, 100, 52, 20)
	if cUG[0] < 90 || cUG[2] < 90 {
		t.Fatalf("expected ~50/50 purple mid-ramp at x=52 under userSpaceOnUse, got RGBA=%v", cUG)
	}

	// 4. url(#missing) fallback color & <use> inheritance over ancestor <svg fill>.
	fbUse := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 80 40" fill="#00ff00">
		<defs>
			<rect id="box" x="0" y="0" width="20" height="20"/>
		</defs>
		<rect x="0" y="0" width="20" height="20" fill="url(#missing) #0000ff"/>
		<use href="#box" x="30" y="0" fill="#ff0000"/>
		<use href="#box" x="55" y="0"/>
	</svg>`))
	pixFU := renderSVGToPixels(t, 80, 40, fbUse, svg.DrawOptions{})
	if c := pixelAt(pixFU, 80, 10, 10); c[2] < 200 || c[0] > 20 {
		t.Fatalf("expected url(#missing) #0000ff fallback to blue at (10,10), got RGBA=%v", c)
	}
	if c := pixelAt(pixFU, 80, 40, 10); c[0] < 200 || c[1] > 20 {
		t.Fatalf("expected <use fill=red> to override <svg fill=green> at (40,10), got RGBA=%v", c)
	}
	if c := pixelAt(pixFU, 80, 65, 10); c[1] < 200 || c[0] > 20 {
		t.Fatalf("expected unstyled <use> to inherit <svg fill=green> at (65,10), got RGBA=%v", c)
	}

	// 5. Scaled <text> grows with SVG viewport scale!
	txtDoc := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 20"><text x="2" y="16" font-size="12" fill="white">HI</text></svg>`))
	pixSmall := renderSVGToPixels(t, 40, 20, txtDoc, svg.DrawOptions{})
	pixLarge := renderSVGToPixels(t, 160, 80, txtDoc, svg.DrawOptions{})
	litSmall, litLarge := 0, 0
	for i := 3; i < len(pixSmall); i += 4 {
		if pixSmall[i] > 32 {
			litSmall++
		}
	}
	for i := 3; i < len(pixLarge); i += 4 {
		if pixLarge[i] > 32 {
			litLarge++
		}
	}
	if litSmall == 0 || litLarge < litSmall*6 {
		t.Fatalf("expected scaled <text> at 4x size to cover >6x more lit pixels: small=%d large=%d", litSmall, litLarge)
	}

	// 6. Dead empty groups are pruned at compile time.
	pruned := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><defs><clipPath id="c"><rect width="10" height="10"/></clipPath></defs><g transform="translate(5 5)" opacity="0.5"><g clip-path="url(#c)"></g></g></svg>`))
	if pruned.OpCount() != 0 {
		t.Fatalf("expected dead empty groups pruned to OpCount=0, got %d", pruned.OpCount())
	}
}

func BenchmarkSVGParseLucideIcon(b *testing.B) {
	data := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/></svg>`)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := svg.ParseBasic(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSVGParseComplex(b *testing.B) {
	data := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 120">
		<style>.card{fill:var(--bg,#1e293b)} @media (prefers-color-scheme:dark){.card{fill:#0f172a}}</style>
		<defs>
			<linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0%" stop-color="currentColor"/><stop offset="100%" stop-color="#6366f1"/></linearGradient>
			<clipPath id="cp"><rect x="4" y="4" width="112" height="112" rx="12"/></clipPath>
		</defs>
		<g clip-path="url(#cp)">
			<rect class="card" x="4" y="4" width="112" height="112" rx="12"/>
			<path d="M20 90 C40 20 80 20 100 90" fill="none" stroke="url(#g)" stroke-width="6" stroke-dasharray="12 4" stroke-linecap="butt"/>
		</g>
	</svg>`)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := svg.Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
