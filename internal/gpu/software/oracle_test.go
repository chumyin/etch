package software

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func rgbaAt(pix []byte, w, x, y int) [4]uint8 {
	off := (y*w + x) * 4
	return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
}

func makeTestScene(w, h int, scale float32) *scene.GPUScene {
	return &scene.GPUScene{
		LayoutWidth:  float32(w) / scale,
		LayoutHeight: float32(h) / scale,
		Scale:        scale,
		Transforms:   []scene.TransformGPU{scene.TransformGPUFrom2D(scene.IdentityTransform(), scale, false)},
	}
}

func packRadii4(tl, tr, br, bl uint8) float32 {
	return math.Float32frombits(uint32(tl) | uint32(tr)<<8 | uint32(br)<<16 | uint32(bl)<<24)
}

func TestOracleLifecycleAndCaps(t *testing.T) {
	t.Parallel()
	r := NewRenderer(0, 0, 1)
	if _, err := r.Render(nil, nil, gpu.Resources{}); err != gpu.ErrFrameSkipped {
		t.Fatalf("expected ErrFrameSkipped on 0x0, got %v", err)
	}
	if err := r.Resize(32, 24, 2); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	if r.BufferAge() != 0 {
		t.Fatalf("expected BufferAge=0 before render, got %d", r.BufferAge())
	}
	caps := r.Caps()
	if caps.Backend != gpu.BackendSoftware || !caps.SupportsComputeROIBlur || !caps.ExternalYCbCr || !caps.SubtreeExport || !caps.CustomShaders {
		t.Fatalf("unexpected caps: %+v", caps)
	}
	sc := makeTestScene(32, 24, 2)
	sc.ClearColor = [4]float32{0.2, 0.4, 0.6, 1.0}
	if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatalf("Render nil plan failed: %v", err)
	}
	if err := r.Present(); err != nil || r.BufferAge() != 1 {
		t.Fatalf("Present/BufferAge failed: err=%v age=%d", err, r.BufferAge())
	}
	buf := make([]byte, 32*24*4)
	stride, w, h, ok := r.Readback(buf)
	if !ok || stride != 32*4 || w != 32 || h != 24 {
		t.Fatalf("Readback failed: ok=%v %dx%d stride=%d", ok, w, h, stride)
	}
	if px := rgbaAt(buf, 32, 5, 5); px != [4]uint8{51, 102, 153, 255} {
		t.Fatalf("unexpected clear pixel: %v", px)
	}
	desc, ok := r.ExportOffscreenTexture()
	if !ok || desc.Kind != gpu.ExternalHandleSoftwareBuffer || desc.Width != 32 || desc.Height != 24 {
		t.Fatalf("ExportOffscreenTexture failed: ok=%v %+v", ok, desc)
	}
	r.SetResidency(gpu.ResidencyLowMemory)
	r.Destroy()
	if _, ok := r.ExportOffscreenTexture(); ok {
		t.Fatal("expected ExportOffscreenTexture=false after Destroy")
	}
}

func TestOracleRectVariantsAndParamColor(t *testing.T) {
	t.Parallel()
	const W, H = 160, 64
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)
	sc.Params = []scene.ParamEntry{
		{},
		{Color: [4]float32{0.0, 0.8, 0.2, 1.0}},
	}
	sc.Items = []scene.Item{
		// 0: 4-radii packed + squircle + param color + solid border
		{
			Geom: [4]float32{4, 4, 48, 48}, Param: [4]float32{3, 1, 0, 0},
			Kind:    scene.PackItemKind(scene.KindRect, 1, 0),
			ClipIdx: scene.ClipNone, Extra0: packRadii4(14, 4, 14, 4),
			XFFlags: scene.PackXFFlags(0, scene.FlagParamColor|scene.FlagRadii4Packed|scene.FlagSquircle),
		},
		// 1: bevel + dashed border
		{
			Geom: [4]float32{60, 4, 48, 48}, Color0: [4]float32{0.1, 0.2, 0.9, 1.0},
			Param:   [4]float32{4, 1, 1, 0},
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			ClipIdx: scene.ClipNone, Extra0: 12,
			XFFlags: scene.PackXFFlags(0, scene.FlagBevel|scene.FlagBorderDashed),
		},
	}
	if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	// Center of rect 0 uses Param[1] green
	if p := rgbaAt(pix, W, 28, 28); p[1] < 200 || p[0] > 5 {
		t.Fatalf("expected green param fill at rect 0 center, got %v", p)
	}
	// Corner (5, 5) clipped by large TL radius 14 -> empty
	if p := rgbaAt(pix, W, 5, 5); p[3] != 0 {
		t.Fatalf("expected rounded TL corner clipped at (5,5), got %v", p)
	}
	// Top-right corner has small radius 4 -> right edge border hits at (50, 15)
	if p := rgbaAt(pix, W, 50, 15); p[0] < 200 || p[1] > 30 {
		t.Fatalf("expected red border near TR small radius, got %v", p)
	}
	// Bevel corner on rect 1 at (61, 5) should be clipped out
	if p := rgbaAt(pix, W, 61, 5); p[3] != 0 {
		t.Fatalf("expected bevel corner clipped at (61,5), got %v", p)
	}
}

func TestOracleGradientsLinearRadialConicOklab(t *testing.T) {
	t.Parallel()
	const W, H = 160, 48
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)
	sc.GradStops = []scene.GradientStopGPU{
		{Color: scene.SRGBToOklabPremul(1, 0, 0, 1), Offset: 0},
		{Color: scene.SRGBToOklabPremul(0, 1, 0, 1), Offset: 0.5},
		{Color: scene.SRGBToOklabPremul(0, 0, 1, 1), Offset: 1},
	}
	sc.Brushes = []scene.BrushGPU{
		{},
		{
			Kind: scene.BrushLinearGradient,
			P0:   [2]float32{2, 2}, P1: [2]float32{46, 46},
			Color0: [4]float32{1, 0, 0, 1}, Color1: [4]float32{0, 0, 1, 1},
		},
		{
			Kind: scene.BrushRadialGradient, Flags: scene.PackMultiStopBrushFlags(scene.BrushFlagInterpOKLab, 0, 3),
			P0: [2]float32{76, 24}, P1: [2]float32{0, 22},
		},
		{
			Kind: scene.BrushConicGradient,
			P0:   [2]float32{128, 24}, P1: [2]float32{0, 0},
			Color0: [4]float32{1, 1, 0, 1}, Color1: [4]float32{0, 0.5, 1, 1},
		},
	}
	sc.Items = []scene.Item{
		// 0: Linear 2-stop BrushGPU
		{
			Geom: [4]float32{2, 2, 44, 44},
			Kind: scene.PackItemKind(scene.KindGradient, 1, 0), ClipIdx: scene.ClipNone,
		},
		// 1: Radial Oklab multi-stop BrushGPU
		{
			Geom: [4]float32{54, 2, 44, 44},
			Kind: scene.PackItemKind(scene.KindGradient, 2, 0), ClipIdx: scene.ClipNone,
		},
		// 2: Conic 2-stop BrushGPU
		{
			Geom: [4]float32{106, 2, 44, 44},
			Kind: scene.PackItemKind(scene.KindGradient, 3, 0), ClipIdx: scene.ClipNone,
		},
	}
	if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	if left, right := rgbaAt(pix, W, 4, 24), rgbaAt(pix, W, 43, 24); left[0] <= right[0] || right[2] <= left[2] {
		t.Fatalf("linear gradient mismatch: left=%v right=%v", left, right)
	}
	// Radial center is Oklab stop 0 (red), mid-ring is green, edge is blue
	if c, edge := rgbaAt(pix, W, 76, 24), rgbaAt(pix, W, 96, 24); c[0] < 200 || edge[2] < 180 {
		t.Fatalf("radial Oklab gradient mismatch: center=%v edge=%v", c, edge)
	}
	// Conic varies around center
	if a, b := rgbaAt(pix, W, 110, 24), rgbaAt(pix, W, 146, 24); a == b {
		t.Fatalf("conic gradient should vary across angle, both=%v", a)
	}
}

func TestOracleShadowsOutsetAndInset(t *testing.T) {
	t.Parallel()
	const W, H = 128, 64
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)
	sc.Items = []scene.Item{
		// Outset shadow
		{
			Geom: [4]float32{16, 16, 32, 32}, Color0: [4]float32{0, 0, 0, 1},
			Param: [4]float32{8, 0, 4, 0}, Kind: scene.PackItemKind(scene.KindShadow, 0, 0), ClipIdx: scene.ClipNone,
		},
		// Inset shadow
		{
			Geom: [4]float32{76, 16, 32, 32}, Color0: [4]float32{1, 0, 0, 1},
			Param: [4]float32{8, 2, 4, 0}, Kind: scene.PackItemKind(scene.KindShadow, 0, 0), ClipIdx: scene.ClipNone,
			XFFlags: scene.PackXFFlags(0, scene.FlagInsetShadow),
		},
	}
	if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	if in, halo, far := rgbaAt(pix, W, 32, 32), rgbaAt(pix, W, 13, 32), rgbaAt(pix, W, 1, 1); in[3] <= halo[3] || halo[3] <= far[3] {
		t.Fatalf("outset shadow falloff wrong: in=%v halo=%v far=%v", in, halo, far)
	}
	if out, edge, center := rgbaAt(pix, W, 72, 32), rgbaAt(pix, W, 77, 32), rgbaAt(pix, W, 92, 32); out[3] != 0 || edge[0] <= center[0] {
		t.Fatalf("inset shadow wrong: out=%v edge=%v center=%v", out, edge, center)
	}
}

func TestOracle3DPerspectiveEarlyZAndBackfaceCull(t *testing.T) {
	t.Parallel()
	const W, H = 160, 120
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)

	mFront := scene.Translate3DMat4(80, 60, 0)
	mFront = scene.MulMat4(mFront, scene.PerspectiveMat4(400))
	mFront = scene.MulMat4(mFront, scene.RotateYMat4(35*math.Pi/180))
	xfFront := scene.TransformGPUFromMat4(mFront, 1, true)

	mBack := scene.Translate3DMat4(80, 60, 0)
	mBack = scene.MulMat4(mBack, scene.PerspectiveMat4(400))
	mBack = scene.MulMat4(mBack, scene.RotateYMat4(145*math.Pi/180))
	xfBack := scene.TransformGPUFromMat4(mBack, 1, true)
	if xfBack.FrontFacing != 0 {
		t.Fatalf("expected 145deg Y rotation to be backface culled")
	}

	sc.Transforms = append(sc.Transforms, xfFront, xfBack)
	sc.Items = []scene.Item{
		// 0: backmost large blue rect (will be occluded in center by item 1 Pass A!)
		{
			Geom: [4]float32{0, 0, W, H}, Color0: [4]float32{0, 0, 1, 1},
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone,
			XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
		},
		// 1: frontmost tilted 3D opaque green rect (Pass A writes z_A > z_B; Pass B must not self-occlude)
		{
			Geom: [4]float32{-40, -35, 80, 70}, Color0: [4]float32{0, 1, 0, 1},
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone,
			XFFlags: scene.PackXFFlags(1, scene.FlagOpaqueRect),
		},
		// 2: backface-culled red rect (must not draw)
		{
			Geom: [4]float32{-30, -30, 60, 60}, Color0: [4]float32{1, 0, 0, 1},
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone,
			XFFlags: scene.PackXFFlags(2, scene.FlagOpaqueRect),
		},
	}
	if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	// Verify every interior pixel of the tilted 3D plane is pure green (0 self-occlusion holes!) and backface red never drew
	for y := 45; y < 75; y++ {
		for x := 60; x < 100; x++ {
			if p := rgbaAt(pix, W, x, y); p != [4]uint8{0, 255, 0, 255} {
				t.Fatalf("expected solid green without Early-Z self-occlusion at (%d,%d), got %v", x, y, p)
			}
		}
	}
	// Verify depth buffer recorded PassADepth(1, 3) at center (80,60), rejecting Pass B on inset interior
	wantZA := scene.PassADepth(1, 3)
	if got := r.depthBuf[60*W+80]; math.Abs(float64(got-wantZA)) > 1e-6 {
		t.Fatalf("depthBuf[center] = %v, want PassADepth(1,3)=%v", got, wantZA)
	}
	// Outer background remains blue
	if p := rgbaAt(pix, W, 5, 5); p != [4]uint8{0, 0, 255, 255} {
		t.Fatalf("expected blue background at (5,5), got %v", p)
	}
}

func TestOracleNestedClipNodeChain(t *testing.T) {
	t.Parallel()
	const W, H = 100, 100
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)
	mRot := scene.Translate3DMat4(50, 50, 0)
	mRot = scene.MulMat4(mRot, scene.RotateZMat4(45*math.Pi/180))
	sc.Transforms = append(sc.Transforms, scene.TransformGPUFromMat4(mRot, 1, false))
	sc.Clips = []scene.ClipNode{
		// 0: outer rotated squircle clip centered at (50,50)
		{Rect: [4]float32{-30, -30, 60, 60}, Radii: [4]float32{8, 8, 8, 8}, ParentIdx: scene.ClipNone, XFIdx: 1, Flags: uint32(scene.ClipFlagSquircle)},
		// 1: inner axis-aligned bevel clip
		{Rect: [4]float32{30, 30, 40, 40}, Radii: [4]float32{10, 10, 10, 10}, ParentIdx: 0, XFIdx: 0, Flags: uint32(scene.ClipFlagBevel)},
	}
	sc.Items = []scene.Item{
		{
			Geom: [4]float32{0, 0, W, H}, Color0: [4]float32{1, 0, 0, 1},
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: 1,
			XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
		},
	}
	if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	if c := rgbaAt(pix, W, 50, 50); c != [4]uint8{255, 0, 0, 255} {
		t.Fatalf("expected red inside nested clip at center, got %v", c)
	}
	// (31,31) is clipped by inner bevel corner; (10,50) is outside inner clip
	if bv, out := rgbaAt(pix, W, 31, 31), rgbaAt(pix, W, 10, 50); bv[3] != 0 || out[3] != 0 {
		t.Fatalf("expected clipped outside nested clip: bevel=%v out=%v", bv, out)
	}
}

func TestOracleBezierAndSlugCurveNonZeroAndEvenOdd(t *testing.T) {
	t.Parallel()
	const W, H = 160, 80
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)

	ct := scene.NewCurveTable()
	addSquare := func(b *scene.CurveBuilder, x0, y0, x1, y1 float32, cw bool) {
		b.MoveTo(x0, y0)
		if cw {
			b.LineTo(x1, y0)
			b.LineTo(x1, y1)
			b.LineTo(x0, y1)
		} else {
			b.LineTo(x0, y1)
			b.LineTo(x1, y1)
			b.LineTo(x1, y0)
		}
		b.Close()
	}
	// Both outer and inner squares share CW winding: NonZero fills hole (winding=2), EvenOdd cuts hole (winding%2=0)!
	shapeID, _, ok := ct.Intern(1, true, func(b *scene.CurveBuilder) {
		addSquare(b, 10, 10, 60, 60, true)
		addSquare(b, 25, 25, 45, 45, true)
	})
	if !ok {
		t.Fatal("CurveTable.Intern failed")
	}
	shapeEO, _, ok := ct.Intern(2, true, func(b *scene.CurveBuilder) {
		addSquare(b, 80, 10, 130, 60, true)
		addSquare(b, 95, 25, 115, 45, true)
	})
	if !ok {
		t.Fatal("CurveTable.Intern EO failed")
	}
	sc.CurveShapes, sc.CurveBands, sc.CurveIndices, sc.CurveSegs = ct.Shapes(), ct.Bands(), ct.Indices(), ct.Segs()
	sc.Items = []scene.Item{
		{Geom: [4]float32{10, 10, 50, 50}, Color0: [4]float32{0, 1, 0, 1}, Param: [4]float32{math.Float32frombits(uint32(shapeID))}, Kind: scene.PackItemKind(scene.KindCurve, 0, 0), ClipIdx: scene.ClipNone},
		{Geom: [4]float32{80, 10, 50, 50}, Color0: [4]float32{0, 0, 1, 1}, Param: [4]float32{math.Float32frombits(uint32(shapeEO))}, Kind: scene.PackItemKind(scene.KindCurve, 0, 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagCurveEvenOdd)},
		// Quadratic bezier stroke across bottom
		{Geom: [4]float32{10, 72, 80, 62}, Param: [4]float32{150, 72, 2.5, 0}, Color0: [4]float32{1, 1, 0, 1}, Kind: scene.PackItemKind(scene.KindBezier, 0, 0), ClipIdx: scene.ClipNone},
	}
	if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	// NonZero hole (35,35) is filled green; EvenOdd hole (105,35) is empty, while ring (85,35) is blue
	if p := rgbaAt(pix, W, 35, 35); p[1] < 240 {
		t.Fatalf("expected NonZero concentric square filled at (35,35), got %v", p)
	}
	if ring, hole := rgbaAt(pix, W, 85, 35), rgbaAt(pix, W, 105, 35); ring[2] < 240 || hole[3] != 0 {
		t.Fatalf("EvenOdd ring/hole mismatch: ring=%v hole=%v", ring, hole)
	}
	// Bezier midpoint at t=0.5: x = 0.25*10 + 0.5*80 + 0.25*150 = 80, y = 0.25*72 + 0.5*62 + 0.25*72 = 67
	if bz := rgbaAt(pix, W, 80, 67); bz[0] < 240 || bz[1] < 240 {
		t.Fatalf("expected yellow bezier stroke at midpoint (80,67), got %v", bz)
	}
}

func TestOracleGlyphAndGlyphRun8B(t *testing.T) {
	t.Parallel()
	const W, H = 96, 48
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)

	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 2})
	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 64, MaxPages: 2})

	ms, ok := maskAtlas.Alloc(8, 8, 1)
	if !ok {
		t.Fatal("maskAtlas.Alloc failed")
	}
	maskPix := make([]byte, 8*8)
	for i := range maskPix {
		maskPix[i] = 128 // ~0.5 coverage -> stem-darkened pow(0.502, 0.84) ~= 0.560 -> ~143
	}
	maskAtlas.Put(ms, maskPix, 8)

	cs, ok := colorAtlas.Alloc(8, 8, 1)
	if !ok {
		t.Fatal("colorAtlas.Alloc failed")
	}
	colorPix := make([]byte, 8*8*4)
	for i := 0; i < len(colorPix); i += 4 {
		colorPix[i+0], colorPix[i+1], colorPix[i+2], colorPix[i+3] = 240, 120, 30, 255
	}
	colorAtlas.Put(cs, colorPix, 32)

	sc.GlyphMetrics = []scene.GlyphMetric{
		{U0: float32(ms.X) / 64, V0: float32(ms.Y) / 64, DU: 8.0 / 64, DV: 8.0 / 64, W: 8, H: 8, Page: uint32(ms.Page), AtlasKind: uint32(scene.AtlasMask)},
		{U0: float32(cs.X) / 64, V0: float32(cs.Y) / 64, DU: 8.0 / 64, DV: 8.0 / 64, W: 8, H: 8, Page: uint32(cs.Page), AtlasKind: uint32(scene.AtlasColor)},
	}
	// Standalone KindGlyph at (4,4) + GlyphRun_8B at (20,20) with 1 grayscale + 1 color emoji
	sc.Items = append(sc.Items, scene.Item{
		Geom: [4]float32{4, 4, 8, 8}, Color0: [4]float32{1, 1, 1, 1},
		Param: [4]float32{sc.GlyphMetrics[0].U0, sc.GlyphMetrics[0].V0, sc.GlyphMetrics[0].DU, sc.GlyphMetrics[0].DV},
		Kind:  scene.PackItemKind(scene.KindGlyph, 0, uint8(scene.AtlasMask)), ClipIdx: scene.ClipNone,
	})
	sc.Bounds = append(sc.Bounds, scene.CullBounds{LX0: 4, LY0: 4, LX1: 12, LY1: 12, GlyphCount: 1})
	scene.EmitGlyphRunChunks(sc, []scene.GlyphPosInput{
		{X: 0, Y: 0, MetricIdx: 0},
		{X: 14, Y: 0, MetricIdx: 1, Flags: uint16(scene.FlagColorEmoji)},
	}, 20, 20, [4]float32{1, 1, 1, 1}, 0, 0, scene.ClipNone, 0, scene.BucketUnified)

	res := gpu.Resources{MaskAtlas: maskAtlas, ColorAtlas: colorAtlas}
	if _, err := r.Render(sc, nil, res); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	wantDark := uint8(math.Pow(128.0/255.0, 0.84)*255.0 + 0.5)
	if g0 := rgbaAt(pix, W, 8, 8); g0[3] < wantDark-2 || g0[3] > wantDark+2 {
		t.Fatalf("stem-darkened KindGlyph alpha = %d, want ~%d", g0[3], wantDark)
	}
	if g1 := rgbaAt(pix, W, 24, 24); g1[3] < wantDark-2 || g1[3] > wantDark+2 {
		t.Fatalf("stem-darkened GlyphRun[0] alpha = %d, want ~%d", g1[3], wantDark)
	}
	if em := rgbaAt(pix, W, 38, 24); em != [4]uint8{240, 120, 30, 255} {
		t.Fatalf("color emoji GlyphRun[1] = %v, want [240 120 30 255]", em)
	}
}

func TestOracleImageCacheAndNV12ExternalTexture(t *testing.T) {
	t.Parallel()
	const W, H = 96, 48
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)

	ic := gpu.NewImageCache(64 * 1024)
	bgra := make([]byte, 16*16*4)
	for i := 0; i < len(bgra); i += 4 {
		bgra[i+0], bgra[i+1], bgra[i+2], bgra[i+3] = 250, 20, 10, 255 // B=250, G=20, R=10 -> RGBA (10,20,250,255)
	}
	imgH, ok := ic.AllocHandle(16, 16, 64, gpu.FormatBGRA8Premul, bgra)
	if !ok {
		t.Fatal("AllocHandle failed")
	}

	tr := gpu.NewTextureRegistry()
	// NV12 8x8 YCbCrBT709 Limited pure red (Y~63, Cb~102, Cr~240)
	yPlane := make([]byte, 8*8)
	for i := range yPlane {
		yPlane[i] = 63
	}
	uvPlane := make([]byte, 4*4*2)
	for i := 0; i < len(uvPlane); i += 2 {
		uvPlane[i+0], uvPlane[i+1] = 102, 240
	}
	texH, ok := tr.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 8, Height: 8,
		Format: gpu.TexFormatNV12, ColorSpace: gpu.YCbCrBT709, Range: gpu.YCbCrRangeLimited,
		CPUPixels: yPlane, CPUStride: 8, CPUChroma: uvPlane, CPUChromaStride: 8,
	})
	if !ok {
		t.Fatal("TextureRegistry.Register NV12 failed")
	}

	sc.Items = []scene.Item{
		{Geom: [4]float32{4, 4, 16, 16}, Color0: [4]float32{1, 1, 1, 1}, Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(imgH.ID), 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagFilterNearest)},
		{Geom: [4]float32{30, 4, 16, 16}, Color0: [4]float32{1, 1, 1, 1}, Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(texH.ID), 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagExternalTex)},
	}
	res := gpu.Resources{Images: ic, Textures: tr}
	if _, err := r.Render(sc, nil, res); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()
	if p := rgbaAt(pix, W, 12, 12); p != [4]uint8{10, 20, 250, 255} {
		t.Fatalf("BGRA8 ImageCache mismatch: got %v", p)
	}
	if p := rgbaAt(pix, W, 38, 12); p[0] < 220 || p[1] > 40 || p[2] > 40 || p[3] != 255 {
		t.Fatalf("NV12 BT709 Cr-saturated pixel expected reddish, got %v", p)
	}
}

func TestOracleAll21BlendModesColorFilterAndSlugMasks(t *testing.T) {
	t.Parallel()
	const W, H = 64, 64
	ct := scene.NewCurveTable()
	shapeID, _, ok := ct.Intern(9, true, func(b *scene.CurveBuilder) {
		b.MoveTo(16, 16)
		b.LineTo(48, 16)
		b.LineTo(48, 48)
		b.LineTo(16, 48)
		b.Close()
	})
	if !ok {
		t.Fatal("CurveTable.Intern failed")
	}

	// Test both TBDRMemoryless (Metal) and IMRL2Scratch (Vulkan) RDG lowering across all 21 BlendModes!
	capsList := []gpu.Caps{
		{Backend: gpu.BackendMetal, UnifiedMemory: true, MaxMemorylessDepth: 4},
		{Backend: gpu.BackendVulkan, IMRScratchBudgetBytes: gpu.DefaultIMRScratchBudgetBytes},
	}
	for _, caps := range capsList {
		r := NewRenderer(W, H, 1)
		var comp gpu.RDGCompiler
		var plan gpu.RDGPlan
		for mode := scene.BlendNormal; mode <= scene.BlendPlusLighter; mode++ {
			sc := makeTestScene(W, H, 1)
			sc.Items = []scene.Item{
				{Geom: [4]float32{0, 0, W, H}, Color0: [4]float32{0.2, 0.4, 0.7, 0.8}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
				{Geom: [4]float32{8, 8, 48, 48}, Color0: [4]float32{0.6, 0.3, 0.1, 0.7}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
			}
			sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1}, {FirstItem: 1, ItemCount: 1}}
			sc.LayerOps = []scene.LayerOp{
				{Kind: scene.LayerOpPush, SpanIdx: 1, Blend: mode, Opacity: 0.9, ColorFilter: [4]float32{0.8, 0.2, 0.05, 1}, Bounds: geom.RectF{W: W, H: H}},
				{Kind: scene.LayerOpPop, SpanIdx: 2},
			}
			comp.Compile(sc, caps, scene.CullCPU, geom.RectF{W: W, H: H}, &plan)
			if _, err := r.Render(sc, &plan, gpu.Resources{}); err != nil {
				t.Fatalf("caps=%v mode=%d Render failed: %v", caps.Backend, mode, err)
			}
			got := rgbaAt(r.Pixels(), W, 32, 32)
			// Verify valid premul RGB <= A and matches evalBlendMode directly
			if int(got[0]) > int(got[3])+1 || int(got[1]) > int(got[3])+1 || int(got[2]) > int(got[3])+1 {
				t.Fatalf("mode=%d invalid premul pixel %v", mode, got)
			}
			sr, sg, sb := applyColorFilterPremul(0.6*0.9, 0.3*0.9, 0.1*0.9, 0.7*0.9, [4]float32{0.8, 0.2, 0.05, 1})
			or, og, ob, oa := evalBlendMode(mode, sr, sg, sb, 0.7*0.9, 0.2, 0.4, 0.7, 0.8)
			if absInt(int(got[0])-int(toUint8(or))) > 2 || absInt(int(got[3])-int(toUint8(oa))) > 2 {
				t.Fatalf("caps=%v mode=%d pixel=%v want=(%d,%d,%d,%d)", caps.Backend, mode, got, toUint8(or), toUint8(og), toUint8(ob), toUint8(oa))
			}
		}
	}

	// Test all 3 MaskModes (MaskAlpha, MaskLuminance, MaskInvertedAlpha) with Slug curve mask!
	for _, mm := range []scene.MaskMode{scene.MaskAlpha, scene.MaskLuminance, scene.MaskInvertedAlpha} {
		r := NewRenderer(W, H, 1)
		sc := makeTestScene(W, H, 1)
		sc.CurveShapes, sc.CurveBands, sc.CurveIndices, sc.CurveSegs = ct.Shapes(), ct.Bands(), ct.Indices(), ct.Segs()
		sc.Items = []scene.Item{
			// Span 0 (mask): Slug square [16..48] with lum ~ 0.5
			{Geom: [4]float32{16, 16, 32, 32}, Color0: [4]float32{0.5, 0.5, 0.5, 1.0}, Param: [4]float32{math.Float32frombits(uint32(shapeID))}, Kind: scene.PackItemKind(scene.KindCurve, 0, 0), ClipIdx: scene.ClipNone},
			// Span 1 (content): full-screen red
			{Geom: [4]float32{0, 0, W, H}, Color0: [4]float32{1, 0, 0, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
		}
		sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1}, {FirstItem: 1, ItemCount: 1}}
		sc.LayerOps = []scene.LayerOp{
			{Kind: scene.LayerOpPush, SpanIdx: 0, Blend: scene.BlendNormal, Opacity: 1, Bounds: geom.RectF{W: W, H: H}},
			{Kind: scene.LayerOpMaskBegin, SpanIdx: 0, Mask: mm, Opacity: 1, Bounds: geom.RectF{W: W, H: H}},
			{Kind: scene.LayerOpMaskEnd, SpanIdx: 1},
			{Kind: scene.LayerOpPop, SpanIdx: 2},
		}
		if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		inside := rgbaAt(r.Pixels(), W, 32, 32)
		outside := rgbaAt(r.Pixels(), W, 4, 4)
		switch mm {
		case scene.MaskAlpha:
			if inside[0] < 245 || outside[3] != 0 {
				t.Fatalf("MaskAlpha mismatch: inside=%v outside=%v", inside, outside)
			}
		case scene.MaskLuminance:
			if inside[0] < 120 || inside[0] > 136 || outside[3] != 0 {
				t.Fatalf("MaskLuminance mismatch: inside=%v outside=%v", inside, outside)
			}
		case scene.MaskInvertedAlpha:
			if inside[3] != 0 || outside[0] < 245 {
				t.Fatalf("MaskInvertedAlpha mismatch: inside=%v outside=%v", inside, outside)
			}
		}
	}
}

func TestOracleEffectPadBackdropScatterExportAndCustom(t *testing.T) {
	t.Parallel()
	const W, H = 128, 96
	r := NewRenderer(W, H, 1)
	sc := makeTestScene(W, H, 1)

	mr := gpu.NewMaterialRegistry()
	matH, ok := mr.Register(gpu.MaterialDesc{
		Name: "tint_u", BlendMode: gpu.MaterialBlendAdd,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			return [4]float32{in.U0[0] * in.UV[0], in.U1[1], in.U2[2], 1}
		},
	})
	if !ok {
		t.Fatal("MaterialRegistry.Register failed")
	}
	sc.Params = []scene.ParamEntry{{}, {Color: [4]float32{0, 0.25, 0, 1}, Scalars: [4]float32{0, 0, 0.5, 0}}}
	sc.Items = []scene.Item{
		// 0: placeholder replaced by ScatterPatch!
		{Geom: [4]float32{0, 0, 40, 96}, Color0: [4]float32{0, 0, 0, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
		// 1: white bar right inside the EffectPad apron [36..44] around backdrop [40..80]!
		{Geom: [4]float32{32, 16, 10, 64}, Color0: [4]float32{1, 1, 1, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
		// 2: KindBackdrop sampling coalesced ROI blur [40..80] with EffectPad=8
		{Geom: [4]float32{40, 16, 40, 64}, Color0: [4]float32{0, 0, 0, 0}, Kind: scene.PackItemKind(scene.KindBackdrop, 0, 0), ClipIdx: scene.ClipNone, Extra0: 6},
		// 3: KindCustom additive shader at [88..120]
		{Geom: [4]float32{88, 16, 32, 64}, Param: [4]float32{0.5, 0, 0, 0}, Kind: scene.PackItemKind(scene.KindCustom, 1, 0), ClipIdx: scene.ClipNone},
	}
	sc.Bounds = []scene.CullBounds{
		{LX0: 0, LY0: 0, LX1: 40, LY1: 96},
		{LX0: 32, LY0: 16, LX1: 42, LY1: 80},
		{LX0: 40, LY0: 16, LX1: 80, LY1: 80},
		{LX0: 88, LY0: 16, LX1: 120, LY1: 80, PSOBucket: scene.PackCustomRef(matH.ID, 0)},
	}
	sc.Patches = []scene.PatchRec{{
		Slot: 0, Flags: uint32(scene.PatchItem),
		Item: scene.Item{Geom: [4]float32{0, 0, 32, 96}, Color0: [4]float32{0, 0, 0.5, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
	}}
	sc.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: 2},
		{FirstItem: 2, ItemCount: 1},
		{FirstItem: 3, ItemCount: 1},
	}
	sc.LayerOps = []scene.LayerOp{
		{Kind: scene.LayerOpBackdrop, SpanIdx: 1, EffectPad: 8, BlurRadius: 10, Bounds: geom.RectF{X: 40, Y: 16, W: 40, H: 64}},
		{Kind: scene.LayerOpExport, SpanIdx: 2, ExportID: 42, Bounds: geom.RectF{X: 40, Y: 16, W: 40, H: 64}},
	}
	res := gpu.Resources{Materials: mr}
	stats, err := r.Render(sc, nil, res)
	if err != nil {
		t.Fatal(err)
	}
	if stats.BlurPasses != 1 || stats.CustomDraws != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	// Item 0 patched to blue (not mutated on sc.Items!)
	if sc.Items[0].Color0[2] != 0 {
		t.Fatal("Render mutated caller's sc.Items")
	}
	if p := rgbaAt(r.Pixels(), W, 10, 10); p[2] < 120 {
		t.Fatalf("ScatterPatch blue rect expected at (10,10), got %v", p)
	}
	// Backdrop edge at x=43 receives blurred white glow from apron bar x=[32..42]
	if bd := rgbaAt(r.Pixels(), W, 43, 48); bd[0] < 10 {
		t.Fatalf("expected EffectPad apron blur bleed at x=43, got %v", bd)
	}
	// ExportLayer ReadbackExportPass(42)
	expBuf := make([]byte, 40*64*4)
	stride, ew, eh, ok := r.ReadbackExportPass(42, expBuf)
	if !ok || stride != 40*4 || ew != 40 || eh != 64 {
		t.Fatalf("ReadbackExportPass failed: ok=%v %dx%d stride=%d", ok, ew, eh, stride)
	}
	if ep, mainP := rgbaAt(expBuf, 40, 3, 32), rgbaAt(r.Pixels(), W, 43, 48); ep != mainP {
		t.Fatalf("ExportLayer pixel %v != main framebuffer %v", ep, mainP)
	}
	if _, ok := r.ExportPassTexture(42); !ok {
		t.Fatal("ExportPassTexture(42) failed")
	}
	// Custom shader additive pixel at (104, 48)
	if cp := rgbaAt(r.Pixels(), W, 104, 48); cp[1] < 50 || cp[2] < 120 {
		t.Fatalf("KindCustom output mismatch: %v", cp)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
