//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"math"
	"strings"
	"testing"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/atlas"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/gpu/software"
)

func isVulkanUnavailable(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "dlopen failed") ||
		strings.Contains(s, "VkResult=-9") ||
		strings.Contains(s, "no compatible physical device") ||
		strings.Contains(s, "no physical devices found")
}

func testScene(w, h int, scale float32) *scene.GPUScene {
	return &scene.GPUScene{
		LayoutWidth:  float32(w) / scale,
		LayoutHeight: float32(h) / scale,
		Scale:        scale,
		Transforms:   []scene.TransformGPU{scene.TransformGPUFrom2D(scene.IdentityTransform(), scale, false)},
	}
}

func testRadii4(tl, tr, br, bl uint8) float32 {
	return math.Float32frombits(uint32(tl) | uint32(tr)<<8 | uint32(br)<<16 | uint32(bl)<<24)
}

func pxAt(pix []byte, w, x, y int) [4]uint8 {
	o := (y*w + x) * 4
	return [4]uint8{pix[o], pix[o+1], pix[o+2], pix[o+3]}
}

func compileTestPlan(r gpu.Renderer, sc *scene.GPUScene, cull scene.CullMode, imr bool) *gpu.RDGPlan {
	caps := r.Caps()
	if imr {
		caps.MaxMemorylessDepth = 0
	}
	var c gpu.RDGCompiler
	plan := &gpu.RDGPlan{}
	c.Compile(sc, caps, cull, geom.RectF{W: float64(sc.LayoutWidth), H: float64(sc.LayoutHeight)}, plan)
	return plan
}

func addTestBounds(sc *scene.GPUScene) {
	sc.Bounds = sc.Bounds[:0]
	for _, it := range sc.Items {
		gc := uint32(1)
		var lx0, ly0, lx1, ly1 float32
		kind, _, _ := scene.UnpackItemKind(it.Kind)
		switch kind {
		case scene.KindGlyphRun:
			gc = uint32(max(int(it.Param[1]), 1))
			lx0, ly0 = it.Geom[0]-4, it.Geom[1]-4
			lx1, ly1 = it.Geom[0]+128, it.Geom[1]+64
		case scene.KindBezier:
			lx0 = min(it.Geom[0], min(it.Geom[2], it.Param[0])) - it.Param[2] - 2
			ly0 = min(it.Geom[1], min(it.Geom[3], it.Param[1])) - it.Param[2] - 2
			lx1 = max(it.Geom[0], max(it.Geom[2], it.Param[0])) + it.Param[2] + 2
			ly1 = max(it.Geom[1], max(it.Geom[3], it.Param[1])) + it.Param[2] + 2
		case scene.KindCurve:
			sid := math.Float32bits(it.Param[0])
			if int(sid) < len(sc.CurveShapes) {
				bb := sc.CurveShapes[sid].BBox
				lx0, ly0, lx1, ly1 = bb[0]-2, bb[1]-2, bb[2]+2, bb[3]+2
			}
		case scene.KindShadow:
			pad := max(it.Param[1], 0) + 3*max(it.Param[0], 0.5) + 4
			lx0, ly0, lx1, ly1 = it.Geom[0]-pad, it.Geom[1]-pad, it.Geom[0]+it.Geom[2]+pad, it.Geom[1]+it.Geom[3]+pad
		default:
			lx0, ly0, lx1, ly1 = it.Geom[0]-4, it.Geom[1]-4, it.Geom[0]+it.Geom[2]+4, it.Geom[1]+it.Geom[3]+4
		}
		sc.Bounds = append(sc.Bounds, scene.CullBounds{
			LX0: lx0, LY0: ly0, LX1: lx1, LY1: ly1, XFFlags: it.XFFlags, GlyphCount: gc,
		})
	}
}

func renderBothParity(t *testing.T, w, h int, scale float32, sc *scene.GPUScene, res gpu.Resources, cull scene.CullMode) (vkPix, swPix []byte, r *Renderer) {
	t.Helper()
	if len(sc.Bounds) != len(sc.Items) {
		addTestBounds(sc)
	}
	var err error
	r, err = NewOffscreenRenderer(w, h, scale)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	sw := software.NewRenderer(w, h, scale)

	if _, err := r.Render(sc, compileTestPlan(r, sc, cull, true), res); err != nil {
		r.Destroy()
		t.Fatalf("Vulkan Render: %v", err)
	}
	if err := r.Present(); err != nil {
		r.Destroy()
		t.Fatalf("Vulkan Present: %v", err)
	}
	if _, err := sw.Render(sc, compileTestPlan(sw, sc, scene.CullCPU, false), res); err != nil {
		r.Destroy()
		t.Fatalf("Software Render: %v", err)
	}

	vkPix = make([]byte, w*h*4)
	if _, rw, rh, ok := r.Readback(vkPix); !ok || rw != w || rh != h {
		r.Destroy()
		t.Fatalf("Vulkan Readback failed ok=%v %dx%d", ok, rw, rh)
	}
	swPix = make([]byte, w*h*4)
	if _, rw, rh, ok := sw.Readback(swPix); !ok || rw != w || rh != h {
		r.Destroy()
		t.Fatalf("Software Readback failed ok=%v %dx%d", ok, rw, rh)
	}
	return vkPix, swPix, r
}

func assertRegionParity(t *testing.T, label string, vkPix, swPix []byte, strideW, x0, y0, x1, y1, maxDelta int) {
	t.Helper()
	worst := 0
	var worstX, worstY int
	var wA, wB [4]uint8
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			a, b := pxAt(vkPix, strideW, x, y), pxAt(swPix, strideW, x, y)
			for c := range 4 {
				d := int(a[c]) - int(b[c])
				if d < 0 {
					d = -d
				}
				if d > worst {
					worst, worstX, worstY, wA, wB = d, x, y, a, b
				}
			}
		}
	}
	if worst > maxDelta {
		t.Errorf("%s: max pixel delta=%d > %d at (%d,%d): vk=%v sw=%v", label, worst, maxDelta, worstX, worstY, wA, wB)
	}
}

func TestVulkanLifecycleCapsExportResidencyAndVVL(t *testing.T) {
	r, err := NewOffscreenRenderer(32, 24, 2)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer func() {
		r.Destroy()
		if v := r.dev.ValidationErrors(); v != 0 {
			t.Fatalf("unexpected Vulkan validation errors: %d", v)
		}
	}()
	if r.BufferAge() != 0 {
		t.Fatalf("expected BufferAge=0 before render, got %d", r.BufferAge())
	}
	caps := r.Caps()
	if caps.Backend != gpu.BackendVulkan || !caps.BackdropBlur || !caps.SupportsComputeROIBlur || !caps.ExternalYCbCr || !caps.SubtreeExport || !caps.CustomShaders {
		t.Fatalf("unexpected caps: %+v", caps)
	}
	if caps.HasLazilyAllocated != (caps.MaxMemorylessDepth > 0) {
		t.Fatalf("inconsistent TBDR caps: HasLazilyAllocated=%v MaxMemorylessDepth=%d", caps.HasLazilyAllocated, caps.MaxMemorylessDepth)
	}
	if err := r.Resize(48, 32, 2); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	r.SetMotionActive(true)
	r.SetMotionActive(false)
	sc := testScene(48, 32, 2)
	sc.ClearColor = [4]float32{0.2, 0.4, 0.6, 1}
	if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullCPU, true), gpu.Resources{}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if err := r.Present(); err != nil || r.BufferAge() != 1 {
		t.Fatalf("Present/BufferAge: err=%v age=%d", err, r.BufferAge())
	}
	if r.LastCPUEncodeUS() <= 0 {
		t.Fatalf("invalid timing cpu=%.2fus", r.LastCPUEncodeUS())
	}
	buf := make([]byte, 48*32*4)
	if _, w, h, ok := r.Readback(buf); !ok || w != 48 || h != 32 {
		t.Fatalf("Readback failed ok=%v %dx%d", ok, w, h)
	}
	if px := pxAt(buf, 48, 10, 10); px[0] < 48 || px[0] > 54 || px[1] < 99 || px[1] > 105 || px[2] < 150 || px[2] > 156 || px[3] != 255 {
		t.Fatalf("unexpected clear pixel: %v", px)
	}
	if desc, ok := r.ExportOffscreenTexture(); !ok || desc.Width != 48 || desc.Height != 32 || desc.Handle == 0 || desc.Kind != gpu.ExternalHandleVkImage || desc.SyncFence == 0 {
		t.Fatalf("ExportOffscreenTexture failed: ok=%v %+v", ok, desc)
	}
	r.SetResidency(gpu.ResidencyTier1A)
	r.SetResidency(gpu.ResidencyActive)
	if r.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
	}
}

func TestVulkanAllPrimitivesVsSoftwareParity(t *testing.T) {
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 128, MaxPageSize: 128, MaxPages: 4})
	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 128, MaxPageSize: 128, MaxPages: 4})

	var glyphMaskPix [16 * 16]byte
	for y := 2; y < 14; y++ {
		for x := 3; x < 13; x++ {
			glyphMaskPix[y*16+x] = 200
		}
	}
	ms, ok := maskAtlas.Alloc(16, 16, 1)
	if !ok {
		t.Fatal("maskAtlas.Alloc failed")
	}
	maskAtlas.Put(ms, glyphMaskPix[:], 16)

	var glyphColorPix [16 * 16 * 4]byte
	for y := 2; y < 14; y++ {
		for x := 2; x < 14; x++ {
			o := (y*16 + x) * 4
			glyphColorPix[o], glyphColorPix[o+1], glyphColorPix[o+2], glyphColorPix[o+3] = 240, 140, 40, 255
		}
	}
	cs, ok := colorAtlas.Alloc(16, 16, 1)
	if !ok {
		t.Fatal("colorAtlas.Alloc failed")
	}
	colorAtlas.Put(cs, glyphColorPix[:], 16*4)

	imgCache := gpu.NewImageCache(1 << 20)
	var imgPix [16 * 16 * 4]byte
	for y := range 16 {
		for x := range 16 {
			o := (y*16 + x) * 4
			imgPix[o], imgPix[o+1], imgPix[o+2], imgPix[o+3] = uint8(x*16), uint8(y*16), 180, 255
		}
	}
	imgH, ok := imgCache.AllocHandle(16, 16, 16*4, gpu.FormatRGBA8Premul, imgPix[:])
	if !ok {
		t.Fatal("imgCache.AllocHandle failed")
	}

	texReg := gpu.NewTextureRegistry()
	defer texReg.Close()
	var nvY [16 * 16]byte
	for i := range nvY {
		nvY[i] = 160
	}
	var nvUV [8 * 8 * 2]byte
	for i := 0; i < len(nvUV); i += 2 {
		nvUV[i], nvUV[i+1] = 100, 180
	}
	nvH, ok := texReg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 16, Height: 16, Format: gpu.TexFormatNV12,
		ColorSpace: gpu.YCbCrBT709, Range: gpu.YCbCrRangeLimited,
		CPUPixels: nvY[:], CPUStride: 16, CPUChroma: nvUV[:], CPUChromaStride: 16,
	})
	if !ok {
		t.Fatal("texReg.Register NV12 failed")
	}

	matReg := gpu.NewMaterialRegistry()
	defer matReg.Close()
	matDesc := gpu.MaterialDesc{
		Name:         "test_solid",
		EntryPoint:   "_etch_custom_fs",
		SPIRV:        testSolidSPIRV,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 { return in.Color },
	}
	matH, ok := matReg.Register(matDesc)
	if !ok {
		t.Fatal("matReg.Register failed")
	}

	ct := scene.NewCurveTable()
	curveID, curveBox, ok := ct.Intern(42, true, func(cb *scene.CurveBuilder) {
		cb.MoveTo(80, 44)
		cb.QuadTo(96, 38, 112, 44)
		cb.LineTo(112, 76)
		cb.LineTo(80, 76)
	})
	if !ok {
		t.Fatal("CurveTable.Intern failed")
	}

	sc := testScene(256, 192, 1)
	sc.ClearColor = [4]float32{0.05, 0.05, 0.08, 1}
	sc.Params = []scene.ParamEntry{
		{},
		{Color: [4]float32{0.9, 0.2, 0.3, 1}},
	}
	sc.GradStops = []scene.GradientStopGPU{
		{Color: [4]float32{1, 0, 0, 1}, Offset: 0},
		{Color: [4]float32{0, 1, 0, 1}, Offset: 0.5},
		{Color: [4]float32{0, 0, 1, 1}, Offset: 1},
	}
	sc.Brushes = []scene.BrushGPU{
		{},
		{Kind: scene.BrushLinearGradient, P0: [2]float32{96, 8}, P1: [2]float32{132, 8}, Color0: [4]float32{1, 0, 0, 1}, Color1: [4]float32{0, 0, 1, 1}},
		{Kind: scene.BrushLinearGradient, Flags: scene.PackMultiStopBrushFlags(scene.BrushSpreadClamp|scene.BrushFlagInterpOKLab, 0, 3), P0: [2]float32{140, 8}, P1: [2]float32{176, 36}},
	}
	sc.GlyphMetrics = []scene.GlyphMetric{
		{},
		{U0: float32(ms.X) / 128, V0: float32(ms.Y) / 128, DU: 16.0 / 128, DV: 16.0 / 128, W: 16, H: 16, Page: uint32(ms.Page)},
		{U0: float32(cs.X) / 128, V0: float32(cs.Y) / 128, DU: 16.0 / 128, DV: 16.0 / 128, W: 16, H: 16, Page: uint32(cs.Page), AtlasKind: 2},
	}
	sc.Glyphs = []scene.GlyphInst{
		{DXQ4: 0, DYQ4: 0, MetricIdx: 1},
		{DXQ4: 18 * 16, DYQ4: 0, MetricIdx: 1},
	}
	sc.CurveShapes, sc.CurveBands, sc.CurveIndices, sc.CurveSegs = ct.Shapes(), ct.Bands(), ct.Indices(), ct.Segs()

	sc.Items = []scene.Item{
		// 1. Squircle dashed border + ParamColor override
		{
			Kind: scene.PackItemKind(scene.KindRect, 1, 0), XFFlags: scene.PackXFFlags(0, scene.FlagParamColor|scene.FlagSquircle|scene.FlagBorderDashed|scene.FlagRadii4Packed),
			ClipIdx: -1, Geom: [4]float32{8, 8, 36, 28}, Param: [4]float32{2, 0.2, 0.8, 0.9}, Extra0: testRadii4(6, 6, 6, 6), Color0: [4]float32{0, 0, 0, 1},
		},
		// 2. Shadow outset
		{
			Kind: scene.PackItemKind(scene.KindShadow, 0, 0), XFFlags: scene.PackXFFlags(0, scene.FlagRadii4Packed),
			ClipIdx: -1, Geom: [4]float32{52, 8, 32, 24}, Param: [4]float32{6, 4, 4, 0}, Extra0: testRadii4(4, 4, 4, 4), Color0: [4]float32{0, 0, 0, 0.8},
		},
		// 3. Linear gradient Rect
		{
			Kind: scene.PackItemKind(scene.KindGradient, 1, 0), XFFlags: scene.PackXFFlags(0, scene.FlagRadii4Packed),
			ClipIdx: -1, Geom: [4]float32{96, 8, 36, 28}, Extra0: testRadii4(4, 4, 4, 4),
		},
		// 4. Oklab multi-stop gradient Rect
		{
			Kind: scene.PackItemKind(scene.KindGradient, 2, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{140, 8, 36, 28},
		},
		// 5. GlyphRun_8B w/ stem darkening
		{
			Kind: scene.PackItemKind(scene.KindGlyphRun, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{8, 48, 0, 2}, Param: [4]float32{math.Float32frombits(0), 2, 1, 0}, Color0: [4]float32{0.9, 0.9, 0.2, 1},
		},
		// 6. Color Glyph
		{
			Kind: scene.PackItemKind(scene.KindGlyph, 0, 0), XFFlags: scene.PackXFFlags(0, scene.FlagColorEmoji),
			ClipIdx: -1, Geom: [4]float32{52, 48, 16, 16}, Param: [4]float32{float32(cs.X) / 128, float32(cs.Y) / 128, 16.0 / 128, 16.0 / 128}, Extra0: float32(cs.Page), Color0: [4]float32{1, 1, 1, 1},
		},
		// 7. Slug Curve NonZero
		{
			Kind: scene.PackItemKind(scene.KindCurve, 0, scene.CurveFillNonZero), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{curveBox[0], curveBox[1], curveBox[2] - curveBox[0], curveBox[3] - curveBox[1]}, Param: [4]float32{math.Float32frombits(uint32(curveID))}, Color0: [4]float32{0.2, 0.7, 0.9, 1},
		},
		// 8. Quadratic Bezier stroke
		{
			Kind: scene.PackItemKind(scene.KindBezier, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{122, 70, 140, 46}, Param: [4]float32{158, 70, 3, 0}, Color0: [4]float32{0.9, 0.5, 0.1, 1},
		},
		// 9. Cached Image
		{
			Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.ImageID(imgH)), 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{172, 48, 24, 24}, Param: [4]float32{0, 0, 1, 1}, Color0: [4]float32{1, 1, 1, 1},
		},
		// 10. ExternalTexture NV12 BT709
		{
			Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.TextureID(nvH)), 0), XFFlags: scene.PackXFFlags(0, scene.FlagExternalTex),
			ClipIdx: -1, Geom: [4]float32{204, 48, 24, 24}, Param: [4]float32{0, 0, 1, 1}, Color0: [4]float32{1, 1, 1, 1},
		},
		// 11. CustomMaterial AOT SPIR-V
		{
			Kind: scene.PackItemKind(scene.KindCustom, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{8, 92, 32, 32}, Color0: [4]float32{0.7, 0.2, 0.8, 1},
		},
	}

	addTestBounds(sc)
	sc.Bounds[10].PSOBucket = scene.PackCustomRef(gpu.MaterialID(matH), 0)
	res := gpu.Resources{
		MaskAtlas: maskAtlas, ColorAtlas: colorAtlas,
		Images: imgCache, Textures: texReg, Materials: matReg,
	}
	vkPix, swPix, r := renderBothParity(t, 256, 192, 1, sc, res, scene.CullCPU)
	defer r.Destroy()
	if me, ok := matReg.Get(gpu.MaterialID(matH)); ok {
		if pso, err := r.dev.customPipeline(me, r.colorFmt, true, 1, 0); err != nil || pso == 0 {
			t.Fatalf("customPipeline error=%v pso=%d", err, pso)
		}
	}

	assertRegionParity(t, "linear_grad", vkPix, swPix, 256, 100, 12, 128, 32, 4)
	assertRegionParity(t, "oklab_grad", vkPix, swPix, 256, 144, 12, 172, 32, 4)
	assertRegionParity(t, "glyph_run", vkPix, swPix, 256, 12, 51, 20, 61, 4)
	assertRegionParity(t, "glyph_color", vkPix, swPix, 256, 55, 51, 65, 61, 3)
	assertRegionParity(t, "slug_curve", vkPix, swPix, 256, 92, 56, 104, 68, 4)
	assertRegionParity(t, "cached_img", vkPix, swPix, 256, 174, 50, 194, 70, 3)
	assertRegionParity(t, "ext_nv12", vkPix, swPix, 256, 206, 50, 226, 70, 4)
	assertRegionParity(t, "custom_mat", vkPix, swPix, 256, 10, 94, 38, 122, 3)
	if px := pxAt(vkPix, 256, 14, 14); px[0] < 150 {
		t.Fatalf("paramColor rect pixel too dim: %v", px)
	}
	if px := pxAt(vkPix, 256, 68, 20); px[3] != 255 {
		t.Fatalf("unexpected shadow alpha: %v", px)
	}
	if r.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
	}
}

func TestVulkan21BlendsMasksColorFilterExportPassAnd3DEarlyZ(t *testing.T) {
	w, h := 384, 128
	sc := testScene(w, h, 1)
	sc.ClearColor = [4]float32{0.1, 0.1, 0.15, 1}
	sc.Transforms = append(sc.Transforms, scene.TransformGPUFromMat4(
		scene.MulMat4(scene.Translate3DMat4(120, 80, 0), scene.MulMat4(scene.PerspectiveMat4(300), scene.RotateYMat4(0.45))),
		1, true,
	))

	sc.Items = append(sc.Items, scene.Item{
		Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
		ClipIdx: -1, Geom: [4]float32{0, 0, float32(w), 64}, Color0: [4]float32{0.25, 0.55, 0.75, 1},
	})
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: float64(w), H: 64}})

	for m := range 21 {
		x0 := float32(m * 16)
		base := uint32(len(sc.Items))
		sc.Items = append(sc.Items, scene.Item{
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{x0 + 2, 4, 12, 12}, Color0: [4]float32{0.85, 0.35, 0.25, 0.85},
		})
		opIdx := int32(len(sc.LayerOps))
		sc.LayerOps = append(sc.LayerOps, scene.LayerOp{
			Kind: scene.LayerOpPush, Blend: scene.BlendMode(m), Opacity: 0.9,
			ColorFilter: [4]float32{1, 0, 0, 0}, Bounds: geom.RectF{X: float64(x0), Y: 2, W: 16, H: 16},
		})
		sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: base, ItemCount: 1, LayerOpIdx: opIdx, Bounds: geom.RectF{X: float64(x0), Y: 2, W: 16, H: 16}})
		sc.LayerOps = append(sc.LayerOps, scene.LayerOp{
			Kind: scene.LayerOpPop, Blend: scene.BlendMode(m), Opacity: 0.9, Bounds: geom.RectF{X: float64(x0), Y: 2, W: 16, H: 16},
		})
	}

	baseEx := uint32(len(sc.Items))
	sc.Items = append(sc.Items, scene.Item{
		Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
		ClipIdx: -1, Geom: [4]float32{16, 32, 32, 24}, Color0: [4]float32{0.9, 0.8, 0.1, 1},
	})
	exBegin := int32(len(sc.LayerOps))
	sc.LayerOps = append(sc.LayerOps, scene.LayerOp{
		Kind: scene.LayerOpExport, ExportOnly: true, ExportID: 7, SpanIdx: uint32(len(sc.Spans)), Opacity: 1, Bounds: geom.RectF{X: 16, Y: 32, W: 32, H: 24},
	})
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: baseEx, ItemCount: 1, LayerOpIdx: exBegin, Bounds: geom.RectF{X: 16, Y: 32, W: 32, H: 24}})

	mBegin := int32(len(sc.LayerOps))
	baseM := uint32(len(sc.Items))
	sc.Items = append(sc.Items,
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{64, 32, 24, 24}, Color0: [4]float32{0.9, 0.2, 0.2, 1}},
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{64, 32, 12, 24}, Color0: [4]float32{1, 1, 1, 0.5}},
	)
	sc.LayerOps = append(sc.LayerOps,
		scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 1, ColorFilter: [4]float32{0.5, 0.5, 0, 1}, Bounds: geom.RectF{X: 64, Y: 32, W: 24, H: 24}},
		scene.LayerOp{Kind: scene.LayerOpMaskBegin, Mask: scene.MaskAlpha, Opacity: 1, Bounds: geom.RectF{X: 64, Y: 32, W: 24, H: 24}},
		scene.LayerOp{Kind: scene.LayerOpMaskEnd, Mask: scene.MaskAlpha, Opacity: 1, ColorFilter: [4]float32{0.5, 0.5, 0, 1}, Bounds: geom.RectF{X: 64, Y: 32, W: 24, H: 24}},
	)
	sc.Spans = append(sc.Spans,
		scene.SpanDesc{FirstItem: baseM, ItemCount: 1, LayerOpIdx: mBegin, Bounds: geom.RectF{X: 64, Y: 32, W: 24, H: 24}},
		scene.SpanDesc{FirstItem: baseM + 1, ItemCount: 1, LayerOpIdx: mBegin + 1, Bounds: geom.RectF{X: 64, Y: 32, W: 24, H: 24}},
	)

	baseFin := uint32(len(sc.Items))
	sc.Items = append(sc.Items,
		scene.Item{Kind: scene.PackItemKind(scene.KindBackdrop, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{220, 24, 32, 24}, Param: [4]float32{4, 0, 0, 0}},
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(1, scene.FlagOpaqueRect), ClipIdx: -1, Geom: [4]float32{0, 0, 40, 30}, Color0: [4]float32{0.1, 0.9, 0.3, 1}},
	)
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: baseFin, ItemCount: 2, LayerOpIdx: -1, Bounds: geom.RectF{W: float64(w), H: float64(h)}, DepthBiasPassA: true})

	vkPix, swPix, r := renderBothParity(t, w, h, 1, sc, gpu.Resources{}, scene.CullGPU)
	defer r.Destroy()

	for m := range 21 {
		cx := m*16 + 8
		assertRegionParity(t, "blend_mode", vkPix, swPix, w, cx-1, 7, cx+2, 11, 3)
	}
	assertRegionParity(t, "mask_alpha_cf", vkPix, swPix, w, 66, 36, 74, 48, 3)
	assertRegionParity(t, "backdrop_blur", vkPix, swPix, w, 224, 28, 248, 44, 5)

	exBuf := make([]byte, 32*24*4)
	if _, ew, eh, ok := r.ReadbackExportPass(7, exBuf); !ok || ew != 32 || eh != 24 {
		t.Fatalf("ReadbackExportPass(7) failed: ok=%v %dx%d", ok, ew, eh)
	}
	if px := pxAt(exBuf, 32, 16, 12); px[0] < 220 || px[1] < 190 || px[3] != 255 {
		t.Fatalf("unexpected ExportPass pixel: %v", px)
	}

	sc.Params = append(sc.Params, scene.ParamEntry{}, scene.ParamEntry{Color: [4]float32{0.2, 0.2, 0.95, 1}})
	patched := sc.Items[0]
	patched.Kind = scene.PackItemKind(scene.KindRect, 1, 0)
	patched.XFFlags = scene.PackXFFlags(0, scene.FlagParamColor)
	sc.Items[0] = patched
	sc.Bounds[0].LX0, sc.Bounds[0].LY0, sc.Bounds[0].LX1, sc.Bounds[0].LY1 = 0, 0, float32(w), 64
	sc.Patches = []scene.PatchRec{{Item: patched, Bounds: [4]float32{0, 0, float32(w), 64}, Slot: 0, SpanID: 0, GlyphCount: 1, Flags: uint32(scene.PatchItem | scene.PatchBounds)}}
	if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullGPU, true), gpu.Resources{}); err != nil {
		t.Fatalf("ScatterPatch Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("ScatterPatch Present: %v", err)
	}
	if r.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
	}
}

func TestVulkanBlurPoolReuseNoSquashAndNoStaleHijack(t *testing.T) {
	const W, H = 128, 256
	r, err := NewOffscreenRenderer(W, H, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer func() {
		r.Destroy()
		if v := r.dev.ValidationErrors(); v != 0 {
			t.Fatalf("VVL reported %d errors", v)
		}
	}()
	sw := software.NewRenderer(W, H, 1)

	renderFrame := func(sc *scene.GPUScene) (vkPix, swPix []byte) {
		addTestBounds(sc)
		if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullCPU, true), gpu.Resources{}); err != nil {
			t.Fatalf("Vulkan Render: %v", err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("Vulkan Present: %v", err)
		}
		if _, err := sw.Render(sc, compileTestPlan(sw, sc, scene.CullCPU, false), gpu.Resources{}); err != nil {
			t.Fatalf("Software Render: %v", err)
		}
		vkPix = make([]byte, W*H*4)
		if _, rw, rh, ok := r.Readback(vkPix); !ok || rw != W || rh != H {
			t.Fatalf("Vulkan Readback failed ok=%v %dx%d", ok, rw, rh)
		}
		swPix = make([]byte, W*H*4)
		if _, rw, rh, ok := sw.Readback(swPix); !ok || rw != W || rh != H {
			t.Fatalf("Software Readback failed ok=%v %dx%d", ok, rw, rh)
		}
		return vkPix, swPix
	}

	// Frame 1: tall backdrop blur (H=200) over red top half + blue bottom half.
	sc1 := testScene(W, H, 1)
	sc1.ClearColor = [4]float32{0, 0, 0, 1}
	sc1.Items = []scene.Item{
		{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{0, 0, W, 64}, Color0: [4]float32{0.9, 0.1, 0.1, 1}},
		{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{0, 64, W, 192}, Color0: [4]float32{0.1, 0.2, 0.9, 1}},
		{Kind: scene.PackItemKind(scene.KindBackdrop, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{8, 8, 112, 200}, Param: [4]float32{4, 0, 0, 0}},
	}
	sc1.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: 2, LayerOpIdx: -1, Bounds: geom.RectF{W: W, H: H}},
		{FirstItem: 2, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{X: 8, Y: 8, W: 112, H: 200}},
	}
	sc1.LayerOps = []scene.LayerOp{
		{Kind: scene.LayerOpBackdrop, SpanIdx: 1, EffectPad: 12, BlurRadius: 4, Bounds: geom.RectF{X: 8, Y: 8, W: 112, H: 200}},
	}
	vk1, sw1 := renderFrame(sc1)
	assertRegionParity(t, "frame1_tall_blur", vk1, sw1, W, 16, 16, 112, 52, 6)
	if len(r.blurPool) != 1 {
		t.Fatalf("expected 1 pooled blur target after frame 1, got %d", len(r.blurPool))
	}

	// Frame 2: shorter backdrop blur (H=48, all inside red top band) reusing the taller blurPool[0].
	// Without validW/validH UV sub-rect clamping, buv would sample blue/stale texels from y>=64!
	sc2 := testScene(W, H, 1)
	sc2.ClearColor = [4]float32{0, 0, 0, 1}
	sc2.Items = []scene.Item{
		{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{0, 0, W, 80}, Color0: [4]float32{0.9, 0.1, 0.1, 1}},
		{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{0, 80, W, 176}, Color0: [4]float32{0.1, 0.2, 0.9, 1}},
		{Kind: scene.PackItemKind(scene.KindBackdrop, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{8, 8, 112, 48}, Param: [4]float32{4, 0, 0, 0}},
	}
	sc2.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: 2, LayerOpIdx: -1, Bounds: geom.RectF{W: W, H: H}},
		{FirstItem: 2, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{X: 8, Y: 8, W: 112, H: 48}},
	}
	sc2.LayerOps = []scene.LayerOp{
		{Kind: scene.LayerOpBackdrop, SpanIdx: 1, EffectPad: 12, BlurRadius: 4, Bounds: geom.RectF{X: 8, Y: 8, W: 112, H: 48}},
	}
	vk2, sw2 := renderFrame(sc2)
	assertRegionParity(t, "frame2_reused_short_blur", vk2, sw2, W, 16, 16, 112, 48, 6)
	if len(r.blurPool) != 1 {
		t.Fatalf("expected bounded blurPool len=1 on reuse, got %d", len(r.blurPool))
	}

	// Frame 3: non-blur LayerOpPush/Pop at TargetIdx 0 (stale blur texture from Frame 2 must NOT hijack it).
	sc3 := testScene(W, H, 1)
	sc3.ClearColor = [4]float32{0.05, 0.05, 0.05, 1}
	sc3.Items = []scene.Item{
		{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{16, 16, 64, 48}, Color0: [4]float32{0.1, 0.85, 0.2, 1}},
	}
	sc3.LayerOps = []scene.LayerOp{
		{Kind: scene.LayerOpPush, Opacity: 0.75, Bounds: geom.RectF{X: 16, Y: 16, W: 64, H: 48}},
		{Kind: scene.LayerOpPop, Opacity: 0.75, Bounds: geom.RectF{X: 16, Y: 16, W: 64, H: 48}},
	}
	sc3.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: 1, LayerOpIdx: 0, Bounds: geom.RectF{X: 16, Y: 16, W: 64, H: 48}},
	}
	vk3, sw3 := renderFrame(sc3)
	assertRegionParity(t, "frame3_nonblur_layer_no_hijack", vk3, sw3, W, 20, 20, 76, 60, 4)

	r.ResetSession()
	if len(r.blurPool) != 0 {
		t.Fatalf("expected blurPool cleared on ResetSession, got %d", len(r.blurPool))
	}
}

func TestVulkanProgressiveBackdropBlurParity(t *testing.T) {
	const W, H = 128, 160
	layerRect := geom.RectF{X: 16, Y: 24, W: 96, H: 100}

	buildScene := func(progDir [2]float32, startFrac float32) *scene.GPUScene {
		sc := testScene(W, H, 1)
		sc.ClearColor = [4]float32{0, 0, 0, 1}
		const stripeW = 4
		for x := 0; x < W; x += stripeW {
			c := float32(0)
			if (x/stripeW)%2 == 0 {
				c = 1
			}
			sc.Items = append(sc.Items, scene.Item{
				Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
				ClipIdx: -1, Geom: [4]float32{float32(x), 0, stripeW, float32(H)}, Color0: [4]float32{c, c, c, 1},
			})
		}
		bgCount := uint32(len(sc.Items))
		sc.Items = append(sc.Items, scene.Item{
			Kind: scene.PackItemKind(scene.KindBackdrop, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{float32(layerRect.X), float32(layerRect.Y), float32(layerRect.W), float32(layerRect.H)},
			Param: [4]float32{12, progDir[0], progDir[1], startFrac},
		})
		sc.Spans = []scene.SpanDesc{
			{FirstItem: 0, ItemCount: bgCount, LayerOpIdx: -1, Bounds: geom.RectF{W: W, H: H}},
			{FirstItem: bgCount, ItemCount: 1, LayerOpIdx: -1, Bounds: layerRect},
		}
		sc.LayerOps = []scene.LayerOp{
			{
				Kind: scene.LayerOpBackdrop, SpanIdx: 1, EffectPad: 16, BlurRadius: 12,
				ProgDir: progDir, ProgStartFrac: startFrac, Bounds: layerRect,
			},
		}
		return sc
	}

	contrastAt := func(pix []byte, y int) int {
		pw := pxAt(pix, W, 50, y)
		pb := pxAt(pix, W, 54, y)
		d := int(pw[0]) - int(pb[0])
		if d < 0 {
			return -d
		}
		return d
	}

	t.Run("TopHeaderDirYMinus1", func(t *testing.T) {
		sc := buildScene([2]float32{0, -1}, 0)
		vkPix, swPix, r := renderBothParity(t, W, H, 1, sc, gpu.Resources{}, scene.CullGPU)
		defer r.Destroy()
		topC, midC, botC := contrastAt(vkPix, 26), contrastAt(vkPix, 74), contrastAt(vkPix, 121)
		if topC > 40 || botC < 245 || !(topC < midC && midC < botC) {
			t.Fatalf("DirY=-1 unexpected contrast progression: top=%d mid=%d bot=%d (sw: top=%d mid=%d bot=%d)",
				topC, midC, botC, contrastAt(swPix, 26), contrastAt(swPix, 74), contrastAt(swPix, 121))
		}
		assertRegionParity(t, "prog_dirY_minus1_sharp_edge", vkPix, swPix, W, 24, 118, 104, 123, 16)
		assertRegionParity(t, "prog_dirY_minus1_stripe_center", vkPix, swPix, W, 50, 118, 51, 123, 4)
		if r.dev.ValidationErrors() != 0 {
			t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
		}
	})

	t.Run("BottomFooterDirYPlus1", func(t *testing.T) {
		sc := buildScene([2]float32{0, 1}, 0)
		vkPix, swPix, r := renderBothParity(t, W, H, 1, sc, gpu.Resources{}, scene.CullCPU)
		defer r.Destroy()
		topC, midC, botC := contrastAt(vkPix, 26), contrastAt(vkPix, 74), contrastAt(vkPix, 121)
		if topC < 245 || botC > 40 || !(botC < midC && midC < topC) {
			t.Fatalf("DirY=+1 unexpected contrast progression: top=%d mid=%d bot=%d (sw: top=%d mid=%d bot=%d)",
				topC, midC, botC, contrastAt(swPix, 26), contrastAt(swPix, 74), contrastAt(swPix, 121))
		}
		assertRegionParity(t, "prog_dirY_plus1_sharp_edge", vkPix, swPix, W, 24, 25, 104, 30, 16)
		assertRegionParity(t, "prog_dirY_plus1_stripe_center", vkPix, swPix, W, 50, 25, 51, 30, 4)
		if r.dev.ValidationErrors() != 0 {
			t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
		}
	})

	t.Run("StartFracHalf", func(t *testing.T) {
		sc := buildScene([2]float32{0, -1}, 0.5)
		vkPix, swPix, r := renderBothParity(t, W, H, 1, sc, gpu.Resources{}, scene.CullGPU)
		defer r.Destroy()
		topC, midC, botC := contrastAt(vkPix, 26), contrastAt(vkPix, 78), contrastAt(vkPix, 121)
		if topC > 40 || midC != 255 || botC != 255 {
			t.Fatalf("StartFrac=0.5 unexpected contrasts: top=%d mid=%d bot=%d (sw: top=%d mid=%d bot=%d)",
				topC, midC, botC, contrastAt(swPix, 26), contrastAt(swPix, 78), contrastAt(swPix, 121))
		}
		assertRegionParity(t, "prog_startfrac_half_sharp_region", vkPix, swPix, W, 24, 76, 104, 123, 2)
		if r.dev.ValidationErrors() != 0 {
			t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
		}
	})
}

func TestVulkanPartialDirtyOverlapAndFullPoolDirtySameVersion(t *testing.T) {
	const W, H = 128, 128
	r, err := NewOffscreenRenderer(W, H, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer func() {
		r.Destroy()
		if v := r.dev.ValidationErrors(); v != 0 {
			t.Fatalf("VVL reported %d errors", v)
		}
	}()

	// Frame 1: translucent red rect over dark background (full frame, StoreVersion=7).
	sc := testScene(W, H, 1)
	sc.ClearColor = [4]float32{0.1, 0.1, 0.2, 1}
	sc.StoreVersion = 7
	sc.Items = []scene.Item{
		{
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{20, 20, 40, 40}, Color0: [4]float32{0.4, 0, 0, 0.5},
		},
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: W, H: H}}}
	addTestBounds(sc)

	if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullCPU, true), gpu.Resources{}); err != nil {
		t.Fatalf("Frame 1 Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Frame 1 Present: %v", err)
	}
	fullPix := make([]byte, W*H*4)
	if _, _, _, ok := r.Readback(fullPix); !ok {
		t.Fatal("Frame 1 Readback failed")
	}

	// Frame 2: overlapping fractional dirty rects covering the translucent rect.
	// Overlapping pixel rects MUST merge so the translucent rect is not double-blended!
	sc.DirtyRects = []geom.RectF{
		{X: 16.2, Y: 16.2, W: 28, H: 48},
		{X: 32.4, Y: 16.2, W: 32, H: 48},
	}
	if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullCPU, true), gpu.Resources{}); err != nil {
		t.Fatalf("Frame 2 Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Frame 2 Present: %v", err)
	}
	if len(r.dirtyPxRects) != 1 {
		t.Fatalf("expected overlapping dirty rects merged to 1 disjoint rect, got %d", len(r.dirtyPxRects))
	}
	dirtyPix := make([]byte, W*H*4)
	if _, _, _, ok := r.Readback(dirtyPix); !ok {
		t.Fatal("Frame 2 Readback failed")
	}
	assertRegionParity(t, "overlapping_partial_dirty_no_double_blend", dirtyPix, fullPix, W, 20, 20, 60, 60, 1)

	// Frame 3: change item color with SAME StoreVersion=7 and FullPoolDirty=true across all slots.
	sc.DirtyRects = nil
	sc.Items[0].Color0 = [4]float32{0.0, 0.8, 0.1, 1.0}
	sc.FullPoolDirty = true
	for frame := range maxInFlight + 1 {
		if frame > 0 {
			sc.FullPoolDirty = false
		}
		if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullCPU, true), gpu.Resources{}); err != nil {
			t.Fatalf("Frame 3.%d Render: %v", frame, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("Frame 3.%d Present: %v", frame, err)
		}
		pix := make([]byte, W*H*4)
		if _, _, _, ok := r.Readback(pix); !ok {
			t.Fatalf("Frame 3.%d Readback failed", frame)
		}
		if got := pxAt(pix, W, 40, 40); got[1] < 190 || got[0] > 15 {
			t.Fatalf("Frame 3.%d FullPoolDirty same-StoreVersion upload skipped! pixel=%v", frame, got)
		}
	}
}

func TestVulkanTBDRMemorylessLayersMasksBlendsAndMixedBlur(t *testing.T) {
	const w, h = 352, 128
	r, err := NewOffscreenRenderer(w, h, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer func() {
		r.Destroy()
		if v := r.dev.ValidationErrors(); v != 0 {
			t.Fatalf("VVL reported %d errors", v)
		}
	}()
	caps := r.Caps()
	if !caps.HasLazilyAllocated || caps.MaxMemorylessDepth == 0 {
		t.Skipf("Vulkan device lacks TBDR local_read + LAZILY_ALLOCATED: %+v", caps)
	}
	sw := software.NewRenderer(w, h, 1)

	// Scene A: pure memoryless TBDR (all 21 W3C blend modes + alpha mask + colorFilter + 4-level nested push/pop).
	sc := testScene(w, h, 1)
	sc.ClearColor = [4]float32{0.08, 0.1, 0.14, 1}
	sc.Items = append(sc.Items,
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect), ClipIdx: -1, Geom: [4]float32{0, 0, float32(w), float32(h)}, Color0: [4]float32{0.25, 0.45, 0.72, 1}},
	)
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: float64(w), H: float64(h)}, DepthBiasPassA: true})
	for m := range 21 {
		x := float32(m*16 + 2)
		spIdx := uint32(len(sc.Spans))
		opIdx := int32(len(sc.LayerOps))
		sc.LayerOps = append(sc.LayerOps,
			scene.LayerOp{Kind: scene.LayerOpPush, Blend: scene.BlendMode(m), SpanIdx: spIdx, Opacity: 0.85, Bounds: geom.RectF{X: float64(x), Y: 4, W: 12, H: 12}},
			scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: spIdx + 1},
		)
		base := uint32(len(sc.Items))
		sc.Items = append(sc.Items, scene.Item{
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1,
			Geom: [4]float32{x, 4, 12, 12}, Color0: [4]float32{0.92, 0.35, 0.18, 1},
		})
		sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: base, ItemCount: 1, LayerOpIdx: opIdx, Bounds: geom.RectF{X: float64(x), Y: 4, W: 12, H: 12}})
	}
	// Masked + ColorFilter TBDR layer (depth 2).
	mSp := uint32(len(sc.Spans))
	mOp := int32(len(sc.LayerOps))
	sc.LayerOps = append(sc.LayerOps,
		scene.LayerOp{Kind: scene.LayerOpPush, Blend: scene.BlendNormal, SpanIdx: mSp, Opacity: 0.9, ColorFilter: [4]float32{0.5, 0.5, 0.05, 1}, Bounds: geom.RectF{X: 16, Y: 28, W: 40, H: 36}},
		scene.LayerOp{Kind: scene.LayerOpMaskBegin, Mask: scene.MaskAlpha, SpanIdx: mSp + 1, Opacity: 1, Bounds: geom.RectF{X: 16, Y: 28, W: 40, H: 36}},
		scene.LayerOp{Kind: scene.LayerOpMaskEnd, SpanIdx: mSp + 2},
		scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: mSp + 2},
	)
	baseM := uint32(len(sc.Items))
	sc.Items = append(sc.Items,
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{16, 28, 40, 36}, Color0: [4]float32{0.95, 0.25, 0.15, 1}},
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{16, 28, 20, 36}, Color0: [4]float32{1, 1, 1, 0.7}},
	)
	sc.Spans = append(sc.Spans,
		scene.SpanDesc{FirstItem: baseM, ItemCount: 1, LayerOpIdx: mOp, Bounds: geom.RectF{X: 16, Y: 28, W: 40, H: 36}},
		scene.SpanDesc{FirstItem: baseM + 1, ItemCount: 1, LayerOpIdx: mOp + 1, Bounds: geom.RectF{X: 16, Y: 28, W: 40, H: 36}},
	)
	// 4-level nested TBDR layers (exercises Tier 2 / 5-attachment local_read!).
	nestRects := [4]geom.RectF{
		{X: 80, Y: 28, W: 80, H: 80},
		{X: 90, Y: 38, W: 60, H: 60},
		{X: 100, Y: 48, W: 40, H: 40},
		{X: 110, Y: 58, W: 20, H: 20},
	}
	nestColors := [4][4]float32{
		{0.9, 0.2, 0.2, 0.85},
		{0.2, 0.85, 0.3, 0.85},
		{0.2, 0.3, 0.95, 0.85},
		{0.95, 0.9, 0.15, 0.9},
	}
	for lv := range 4 {
		spIdx := uint32(len(sc.Spans))
		opIdx := int32(len(sc.LayerOps))
		sc.LayerOps = append(sc.LayerOps, scene.LayerOp{Kind: scene.LayerOpPush, Blend: scene.BlendNormal, SpanIdx: spIdx, Opacity: 0.8, Bounds: nestRects[lv]})
		base := uint32(len(sc.Items))
		r0 := nestRects[lv]
		sc.Items = append(sc.Items, scene.Item{
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1,
			Geom: [4]float32{float32(r0.X), float32(r0.Y), float32(r0.W), float32(r0.H)}, Color0: nestColors[lv],
		})
		sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: base, ItemCount: 1, LayerOpIdx: opIdx, Bounds: r0})
	}
	endNestSp := uint32(len(sc.Spans))
	for range 4 {
		sc.LayerOps = append(sc.LayerOps, scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: endNestSp})
	}
	addTestBounds(sc)

	plan := compileTestPlan(r, sc, scene.CullGPU, false)
	if plan.Mode != gpu.RDGLowerTBDRMemoryless {
		t.Fatalf("expected RDGLowerTBDRMemoryless plan, got %v", plan.Mode)
	}
	hasPush, hasPop := false, false
	for _, p := range plan.Passes {
		if p.Kind == gpu.RDGPassLayerPush {
			hasPush = true
		}
		if p.Kind == gpu.RDGPassLayerPop {
			hasPop = true
		}
	}
	if !hasPush || !hasPop {
		t.Fatalf("expected RDGPassLayerPush and RDGPassLayerPop in TBDR plan")
	}

	if _, err := r.Render(sc, plan, gpu.Resources{}); err != nil {
		t.Fatalf("TBDR Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("TBDR Present: %v", err)
	}
	if r.curTBDRTier != 2 || r.tbdrNeedPrivate {
		t.Fatalf("expected pure lazily-allocated tier 2 TBDR, got tier=%d needPrivate=%v", r.curTBDRTier, r.tbdrNeedPrivate)
	}
	vkPix := make([]byte, w*h*4)
	if _, rw, rh, ok := r.Readback(vkPix); !ok || rw != w || rh != h {
		t.Fatalf("TBDR Readback failed: ok=%v %dx%d", ok, rw, rh)
	}
	if _, err := sw.Render(sc, compileTestPlan(sw, sc, scene.CullCPU, false), gpu.Resources{}); err != nil {
		t.Fatalf("Software Render: %v", err)
	}
	swPix := make([]byte, w*h*4)
	sw.Readback(swPix)

	for m := range 21 {
		cx := m*16 + 8
		assertRegionParity(t, "tbdr_blend_mode", vkPix, swPix, w, cx-2, 6, cx+2, 12, 3)
	}
	assertRegionParity(t, "tbdr_mask_cf_left", vkPix, swPix, w, 18, 32, 34, 60, 3)
	assertRegionParity(t, "tbdr_mask_cf_right", vkPix, swPix, w, 38, 32, 54, 60, 3)
	assertRegionParity(t, "tbdr_nested_4_deep", vkPix, swPix, w, 82, 30, 158, 106, 4)

	// Scene B: Mixed TBDR + blurred child layer popping into TBDR parent (tbdrNeedPrivate = true + encodeTBDRScratchPop).
	sc2 := testScene(w, h, 1)
	sc2.ClearColor = [4]float32{0.1, 0.15, 0.25, 1}
	sc2.Items = append(sc2.Items,
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect), ClipIdx: -1, Geom: [4]float32{0, 0, float32(w), float32(h)}, Color0: [4]float32{0.15, 0.25, 0.4, 1}},
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{40, 20, 80, 60}, Color0: [4]float32{0.9, 0.4, 0.2, 1}},
		scene.Item{Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{56, 32, 48, 36}, Color0: [4]float32{0.2, 0.95, 0.4, 1}},
	)
	sc2.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: float64(w), H: float64(h)}},
		{FirstItem: 1, ItemCount: 1, LayerOpIdx: 0, Bounds: geom.RectF{X: 30, Y: 10, W: 100, H: 80}},
		{FirstItem: 2, ItemCount: 1, LayerOpIdx: 1, Bounds: geom.RectF{X: 48, Y: 24, W: 64, H: 52}},
	}
	sc2.LayerOps = []scene.LayerOp{
		{Kind: scene.LayerOpPush, Blend: scene.BlendNormal, SpanIdx: 1, Opacity: 0.9, Bounds: geom.RectF{X: 30, Y: 10, W: 100, H: 80}},
		{Kind: scene.LayerOpEffect, Blend: scene.BlendNormal, SpanIdx: 2, Opacity: 0.85, BlurRadius: 3, EffectPad: 10, Bounds: geom.RectF{X: 48, Y: 24, W: 64, H: 52}},
		{Kind: scene.LayerOpPop, SpanIdx: 3},
		{Kind: scene.LayerOpPop, SpanIdx: 3},
	}
	addTestBounds(sc2)
	plan2 := compileTestPlan(r, sc2, scene.CullCPU, false)
	if _, err := r.Render(sc2, plan2, gpu.Resources{}); err != nil {
		t.Fatalf("TBDR+Blur Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("TBDR+Blur Present: %v", err)
	}
	if !r.tbdrNeedPrivate {
		t.Fatalf("expected tbdrNeedPrivate=true when blurred child pops inside TBDR layer")
	}
	if _, _, _, ok := r.Readback(vkPix); !ok {
		t.Fatal("TBDR+Blur Readback failed")
	}
	if _, err := sw.Render(sc2, compileTestPlan(sw, sc2, scene.CullCPU, false), gpu.Resources{}); err != nil {
		t.Fatalf("Software Render sc2: %v", err)
	}
	sw.Readback(swPix)
	assertRegionParity(t, "tbdr_mixed_blur_child", vkPix, swPix, w, 64, 40, 96, 60, 8)
}

func TestVulkanI420ExternalTextureParity(t *testing.T) {
	const w, h = 128, 64
	texReg := gpu.NewTextureRegistry()
	defer texReg.Close()

	// 16x16 YCbCr planes with non-tight strides: Y=18, U/V=10 (> 8).
	const tw, th, yStride, uvStride = 16, 16, 18, 10
	cw, ch := gpu.ChromaSize420(tw, th)
	yPlane := make([]byte, th*yStride)
	uPlane := make([]byte, ch*uvStride)
	vPlane := make([]byte, ch*uvStride)
	uvInterleaved := make([]byte, ch*cw*2)
	for y := range th {
		for x := range tw {
			yPlane[y*yStride+x] = byte(60 + x*10)
		}
	}
	for y := range ch {
		for x := range cw {
			u := byte(90 + x*12)
			v := byte(210 - y*12)
			uPlane[y*uvStride+x] = u
			vPlane[y*uvStride+x] = v
			uvInterleaved[y*cw*2+x*2] = u
			uvInterleaved[y*cw*2+x*2+1] = v
		}
	}

	hI420, ok := texReg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: tw, Height: th,
		Format: gpu.TexFormatI420, ColorSpace: gpu.YCbCrBT709, Range: gpu.YCbCrRangeLimited,
		CPUPixels: yPlane, CPUStride: yStride, CPUChroma: uPlane, CPUChromaV: vPlane, CPUChromaStride: uvStride,
	})
	if !ok {
		t.Fatal("Register I420 failed")
	}
	hNV12, ok := texReg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: tw, Height: th,
		Format: gpu.TexFormatNV12, ColorSpace: gpu.YCbCrBT709, Range: gpu.YCbCrRangeLimited,
		CPUPixels: yPlane, CPUStride: yStride, CPUChroma: uvInterleaved, CPUChromaStride: cw * 2,
	})
	if !ok {
		t.Fatal("Register NV12 failed")
	}

	sc := testScene(w, h, 1)
	sc.SceneFlags = scene.SceneFlagHasImages
	sc.Items = []scene.Item{
		{Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.TextureID(hI420)), 0), XFFlags: scene.PackXFFlags(0, scene.FlagExternalTex), ClipIdx: -1, Geom: [4]float32{8, 8, 48, 48}, Color0: [4]float32{1, 1, 1, 1}, Param: [4]float32{0, 0, 1, 1}},
		{Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.TextureID(hNV12)), 0), XFFlags: scene.PackXFFlags(0, scene.FlagExternalTex), ClipIdx: -1, Geom: [4]float32{72, 8, 48, 48}, Color0: [4]float32{1, 1, 1, 1}, Param: [4]float32{0, 0, 1, 1}},
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 2, LayerOpIdx: -1, Bounds: geom.RectF{W: w, H: h}}}
	addTestBounds(sc)

	vkPix, swPix, r := renderBothParity(t, w, h, 1, sc, gpu.Resources{Textures: texReg}, scene.CullCPU)
	defer r.Destroy()
	assertRegionParity(t, "vk_i420_vs_sw", vkPix, swPix, w, 12, 12, 52, 52, 4)
	assertRegionParity(t, "vk_nv12_vs_sw", vkPix, swPix, w, 76, 12, 116, 52, 4)
	// Also compare Vulkan I420 region directly against Vulkan NV12 region.
	for y := 12; y < 52; y++ {
		for x := 0; x < 40; x++ {
			a := pxAt(vkPix, w, 12+x, y)
			b := pxAt(vkPix, w, 76+x, y)
			for c := range 4 {
				d := int(a[c]) - int(b[c])
				if d < 0 {
					d = -d
				}
				if d > 2 {
					t.Fatalf("I420 vs NV12 mismatch at (%d,%d) ch %d: i420=%v nv12=%v", x, y, c, a, b)
				}
			}
		}
	}
	if r.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
	}
}

func TestVulkanPoolSyncSparseUploadsAndSinglePatchAuthority(t *testing.T) {
	const w, h = 128, 128
	r, err := NewOffscreenRenderer(w, h, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer func() {
		r.Destroy()
		if v := r.dev.ValidationErrors(); v != 0 {
			t.Fatalf("VVL reported %d errors", v)
		}
	}()

	const nPool = 256
	sc := testScene(w, h, 1)
	sc.StoreVersion = 1
	sc.FullPoolDirty = true
	sc.Transforms = make([]scene.TransformGPU, nPool)
	for i := range sc.Transforms {
		sc.Transforms[i] = scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, 1, false)
	}
	sc.Clips = make([]scene.ClipNode, nPool)
	for i := range sc.Clips {
		sc.Clips[i] = scene.ClipNode{Rect: [4]float32{0, 0, w, h}, ParentIdx: -1, Flags: uint32(scene.ClipFlagAxisRect)}
	}
	sc.Params = make([]scene.ParamEntry, nPool)
	sc.Params[1] = scene.ParamEntry{Color: [4]float32{0.9, 0.1, 0.1, 1}}
	sc.Items = []scene.Item{
		{Kind: scene.PackItemKind(scene.KindRect, 1, 0), XFFlags: scene.PackXFFlags(2, scene.FlagParamColor), ClipIdx: 3, Geom: [4]float32{10, 10, 40, 40}},
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: w, H: h}}}
	addTestBounds(sc)

	// Warm all maxInFlight slots with full pool upload.
	sc.BeginPoolEpoch(scene.DirtyTrackAll)
	sc.MarkPoolDirty(scene.DirtyTrackTransforms, 0, nPool)
	sc.MarkPoolDirty(scene.DirtyTrackClips, 0, nPool)
	sc.MarkPoolDirty(scene.DirtyTrackParams, 0, nPool)
	var fullBytes uint64
	for f := range maxInFlight {
		if f > 0 {
			sc.FullPoolDirty = false
		}
		st, err := r.Render(sc, compileTestPlan(r, sc, scene.CullGPU, true), gpu.Resources{})
		if err != nil {
			t.Fatalf("warm %d Render: %v", f, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("warm %d Present: %v", f, err)
		}
		if f == 0 {
			fullBytes = st.UploadedBytes
		}
	}

	// Mutate 1 Transform (slot 2), 1 Clip (slot 3), 1 Param (slot 1), and 1 Item via PatchRec (single authority = CPU pool).
	sc.BeginPoolEpoch(scene.DirtyTrackAll)
	sc.Transforms[2] = scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 30, 30}, 1, false)
	sc.MarkPoolDirty(scene.DirtyTrackTransforms, 2, 1)
	sc.Clips[3] = scene.ClipNode{Rect: [4]float32{35, 35, 60, 60}, ParentIdx: -1, Flags: uint32(scene.ClipFlagAxisRect)}
	sc.MarkPoolDirty(scene.DirtyTrackClips, 3, 1)
	sc.Params[1] = scene.ParamEntry{Color: [4]float32{0.1, 0.9, 0.2, 1}}
	sc.MarkPoolDirty(scene.DirtyTrackParams, 1, 1)
	sc.Items[0].Geom = [4]float32{10, 10, 44, 44}
	sc.Bounds[0].LX1, sc.Bounds[0].LY1 = 54, 54
	sc.Patches = []scene.PatchRec{{Item: sc.Items[0], Bounds: [4]float32{10, 10, 54, 54}, Slot: 0, Flags: uint32(scene.PatchItem | scene.PatchBounds)}}

	pix := make([]byte, w*h*4)
	for f := range maxInFlight {
		if f > 0 {
			sc.Patches = sc.Patches[:0]
		}
		st, err := r.Render(sc, compileTestPlan(r, sc, scene.CullGPU, true), gpu.Resources{})
		if err != nil {
			t.Fatalf("sparse %d Render: %v", f, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("sparse %d Present: %v", f, err)
		}
		if st.UploadedBytes >= fullBytes/4 {
			t.Fatalf("sparse %d uploaded %d B, expected << full %d B", f, st.UploadedBytes, fullBytes)
		}
		if _, _, _, ok := r.Readback(pix); !ok {
			t.Fatalf("sparse %d Readback failed", f)
		}
		// Rect translated to (40,40)-(84,84) with green param color; old (20,20) must be clear.
		if g := pxAt(pix, w, 60, 60); g[1] < 210 || g[0] > 40 {
			t.Fatalf("sparse %d moved/recolored rect pixel wrong at (60,60): %v", f, g)
		}
		if old := pxAt(pix, w, 20, 20); old[0] > 20 || old[1] > 20 {
			t.Fatalf("sparse %d old rect still visible at (20,20): %v", f, old)
		}
	}
}

func TestVulkanGlyphNoSnapParity(t *testing.T) {
	const w, h = 64, 48
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 2})
	alpha := make([]byte, 8*8)
	for i := range alpha {
		alpha[i] = 255
	}
	slot, ok := maskAtlas.Alloc(8, 8, 1)
	if !ok {
		t.Fatal("MaskAtlas.Alloc failed")
	}
	maskAtlas.Put(slot, alpha, 8)
	sc := testScene(w, h, 1)
	sc.Items = []scene.Item{
		{
			Kind:    scene.PackItemKind(scene.KindGlyph, 0, 0),
			XFFlags: scene.PackXFFlags(0, scene.ItemFlags(1<<13)), // reserved bit 13 (formerly FlagSnapText)
			ClipIdx: -1,
			Geom:    [4]float32{10.35, 12.45, 8, 8},
			Color0:  [4]float32{1, 1, 1, 1},
			Param:   [4]float32{float32(slot.X) / 64, float32(slot.Y) / 64, 8.0 / 64, 8.0 / 64},
			Extra0:  float32(slot.Page),
		},
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: w, H: h}}}
	addTestBounds(sc)
	vkPix, swPix, r := renderBothParity(t, w, h, 1, sc, gpu.Resources{MaskAtlas: maskAtlas}, scene.CullCPU)
	defer r.Destroy()
	assertRegionParity(t, "glyph_nosnap", vkPix, swPix, w, 8, 10, 22, 24, 4)
	if r.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
	}
}

func TestVulkanGPUCullToCPUDrawListTransitionVVL(t *testing.T) {
	const w, h = 256, 256
	r, err := NewOffscreenRenderer(w, h, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer func() {
		r.Destroy()
		if v := r.dev.ValidationErrors(); v != 0 {
			t.Fatalf("VVL reported %d errors", v)
		}
	}()

	// > 1024 items so visAllIds / visOpqIds grow past the initial 4 KiB capacity under CullGPU,
	// and > 8 chunks (512 items) so cullCounts also grows on the same frame.
	sc := testScene(w, h, 1)
	const nItems = 1536
	sc.Items = make([]scene.Item, nItems)
	for i := range nItems {
		x, y := float32((i%32)*8), float32(((i/32)%32)*8)
		sc.Items[i] = scene.Item{
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
			ClipIdx: -1,
			Geom:    [4]float32{x, y, 8, 8},
			Color0:  [4]float32{0.2, 0.7, 0.4, 1},
		}
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: nItems, LayerOpIdx: -1, Bounds: geom.RectF{W: w, H: h}, DepthBiasPassA: true}}
	addTestBounds(sc)

	// Grow all in-flight slots under CullGPU first.
	for f := range maxInFlight {
		if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullGPU, true), gpu.Resources{}); err != nil {
			t.Fatalf("CullGPU %d Render: %v", f, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("CullGPU %d Present: %v", f, err)
		}
	}
	for i := range maxInFlight {
		s := &r.slots[i]
		if s.visAllIds.capBytes < nItems*4 || s.visOpqIds.capBytes < nItems*4 || s.cullOffsets.capBytes < (nItems/64)*8 {
			t.Fatalf("slot %d cull buffers under-allocated after CullGPU grow: visAll=%d visOpq=%d cullOff=%d",
				i, s.visAllIds.capBytes, s.visOpqIds.capBytes, s.cullOffsets.capBytes)
		}
	}

	// Switch to CullCPU on the same grown slots; uploadHostSlice must not violate VUID-vkCmdCopyBuffer-dstBuffer-00120.
	for f := range maxInFlight {
		if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullCPU, true), gpu.Resources{}); err != nil {
			t.Fatalf("CullCPU %d Render: %v", f, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("CullCPU %d Present: %v", f, err)
		}
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := r.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	if px := pxAt(pix, w, 12, 12); px[1] < 150 {
		t.Fatalf("expected rendered green rect after CullGPU->CullCPU transition, got %v", px)
	}
}

func TestVulkanAtlas16PagesAndGenBumpClear(t *testing.T) {
	// 1. Verify >= 16 atlas pages (page index 10 > old 8-page cap) bind and render cleanly.
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 16})
	var fill30 [30 * 30]byte
	for i := range fill30 {
		fill30[i] = 240
	}
	var page10Slot atlas.Slot
	for p := range 11 {
		s, ok := maskAtlas.Alloc(30, 30, uint64(p+1))
		if !ok {
			t.Fatalf("Alloc page %d failed", p)
		}
		maskAtlas.Put(s, fill30[:], 30)
		if int(s.Page) == 10 {
			page10Slot = s
		}
	}
	if int(page10Slot.Page) != 10 {
		t.Fatalf("expected slot on page 10, got %d", page10Slot.Page)
	}
	w, h := 64, 64
	sc := testScene(w, h, 1)
	sc.ClearColor = [4]float32{0, 0, 0, 1}
	sc.Items = []scene.Item{
		{
			Kind:    scene.PackItemKind(scene.KindGlyph, 0, uint8(scene.AtlasMask)),
			XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1,
			Geom:    [4]float32{8, 8, 30, 30},
			Color0:  [4]float32{1, 1, 1, 1},
			Param:   [4]float32{float32(page10Slot.X) / 32, float32(page10Slot.Y) / 32, 30.0 / 32, 30.0 / 32},
			Extra0:  float32(page10Slot.Page),
		},
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: float64(w), H: float64(h)}}}
	addTestBounds(sc)
	vkPix, swPix, r := renderBothParity(t, w, h, 1, sc, gpu.Resources{MaskAtlas: maskAtlas}, scene.CullCPU)
	defer r.Destroy()
	assertRegionParity(t, "atlas_page10", vkPix, swPix, w, 10, 10, 36, 36, 4)

	// 2. Verify gen-bumped page reuse clears stale VRAM texels outside the newly uploaded dirty rect.
	maskAtlas2 := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 1})
	var full62 [62 * 62]byte
	for i := range full62 {
		full62[i] = 255
	}
	s0, ok := maskAtlas2.Alloc(62, 62, 1)
	if !ok {
		t.Fatal("Alloc full62 failed")
	}
	maskAtlas2.Put(s0, full62[:], 62)

	scClear := testScene(64, 64, 1)
	scClear.ClearColor = [4]float32{0, 0, 0, 1}
	scClear.Items = []scene.Item{
		{
			Kind:    scene.PackItemKind(scene.KindGlyph, 0, uint8(scene.AtlasMask)),
			XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1,
			Geom:    [4]float32{0, 0, 64, 64},
			Color0:  [4]float32{1, 1, 1, 1},
			Param:   [4]float32{0, 0, 1, 1},
			Extra0:  0,
		},
	}
	scClear.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: 64, H: 64}}}
	addTestBounds(scClear)

	r2, err := NewOffscreenRenderer(64, 64, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r2.Destroy()
	plan := compileTestPlan(r2, scClear, scene.CullCPU, true)
	if _, err := r2.Render(scClear, plan, gpu.Resources{MaskAtlas: maskAtlas2}); err != nil {
		t.Fatalf("Render frame 1: %v", err)
	}
	if err := r2.Present(); err != nil {
		t.Fatalf("Present frame 1: %v", err)
	}
	// ForceReset page 0 (bumps gen, clears CPU page) and put only a tiny 8x8 rect at top-left.
	maskAtlas2.ForceReset()
	var small8 [8 * 8]byte
	for i := range small8 {
		small8[i] = 255
	}
	sSmall, ok := maskAtlas2.Alloc(8, 8, 2)
	if !ok {
		t.Fatal("Alloc small8 failed")
	}
	maskAtlas2.Put(sSmall, small8[:], 8)
	if _, err := r2.Render(scClear, plan, gpu.Resources{MaskAtlas: maskAtlas2}); err != nil {
		t.Fatalf("Render frame 2: %v", err)
	}
	if err := r2.Present(); err != nil {
		t.Fatalf("Present frame 2: %v", err)
	}
	out := make([]byte, 64*64*4)
	if _, _, _, ok := r2.Readback(out); !ok {
		t.Fatal("Readback failed")
	}
	// Bottom-right (48, 48) is outside the 8x8 dirty rect and MUST be cleared to 0, not stale 255.
	if px := pxAt(out, 64, 48, 48); px[0] > 2 || px[1] > 2 || px[2] > 2 {
		t.Fatalf("stale uncleared texel after gen bump at (48,48): got %v, want ~[0,0,0,255]", px)
	}
	if r.dev.ValidationErrors() != 0 || r2.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported errors: r=%d r2=%d", r.dev.ValidationErrors(), r2.dev.ValidationErrors())
	}
}

func TestVulkanSharedTextureRegistryFenceAndMultiWindowCustomPSO(t *testing.T) {
	texReg := gpu.NewTextureRegistry()
	defer texReg.Close()

	// Register a texture that is retired at a high fence (e.g. owned by another window).
	var pix [4 * 4 * 4]byte
	for i := range pix {
		pix[i] = 0xAA
	}
	releasedHigh := false
	hHigh, ok := texReg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 4, Height: 4, Format: gpu.TexFormatRGBA8Premul,
		CPUPixels: pix[:], CPUStride: 16,
		OnRelease: func() { releasedHigh = true },
	})
	if !ok {
		t.Fatal("Register hHigh failed")
	}
	texReg.RetireOnFence(gpu.TextureID(hHigh), 999)
	texReg.Delete(gpu.TextureID(hHigh))

	r1, err := NewOffscreenRenderer(32, 32, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer r1: %v", err)
	}
	defer r1.Destroy()
	r2, err := NewOffscreenRenderer(32, 32, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer r2: %v", err)
	}

	matReg := gpu.NewMaterialRegistry()
	defer matReg.Close()
	m1Desc := gpu.MaterialDesc{Name: "mw_custom", EntryPoint: "_etch_custom_fs", SPIRV: testMWRedSPIRV}
	matH, ok := matReg.Register(m1Desc)
	if !ok {
		t.Fatal("matReg.Register failed")
	}
	hExt, ok := texReg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 4, Height: 4, Format: gpu.TexFormatRGBA8Premul,
		CPUPixels: pix[:], CPUStride: 16,
	})
	if !ok {
		t.Fatal("Register hExt failed")
	}

	sc := testScene(32, 32, 1)
	sc.CustomBindings = []scene.CustomTexBinding{{}, {Tex: [4]uint16{gpu.TextureID(hExt)}}}
	sc.Items = []scene.Item{
		{Kind: scene.PackItemKind(scene.KindCustom, 0, 0), XFFlags: scene.PackXFFlags(0, 0), ClipIdx: -1, Geom: [4]float32{0, 0, 32, 32}, Color0: [4]float32{1, 1, 1, 1}},
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: 32, H: 32}}}
	addTestBounds(sc)
	sc.Bounds[0].PSOBucket = scene.PackCustomRef(gpu.MaterialID(matH), 1)
	res := gpu.Resources{Textures: texReg, Materials: matReg}

	// Render r2 with mat v1, leaving r2 mid-frame (before Present) while r1 updates mat to v2!
	plan2 := compileTestPlan(r2, sc, scene.CullCPU, true)
	if _, err := r2.Render(sc, plan2, res); err != nil {
		t.Fatalf("r2.Render v1: %v", err)
	}

	m2Desc := gpu.MaterialDesc{Name: "mw_custom", EntryPoint: "_etch_custom_fs", SPIRV: testMWGreenSPIRV}
	if _, ok := matReg.Update(matH, m2Desc); !ok {
		t.Fatal("matReg.Update v2 failed")
	}

	plan1 := compileTestPlan(r1, sc, scene.CullCPU, true)
	if _, err := r1.Render(sc, plan1, res); err != nil {
		t.Fatalf("r1.Render v2: %v", err)
	}
	if err := r1.Present(); err != nil {
		t.Fatalf("r1.Present v2: %v", err)
	}
	r1.waitAllInFlight()
	r1.dev.psoRetirer.Drain(false, r1.dev.destroyPipeline)

	// r2 has not yet presented its v1 frame; presenting and reading back r2 MUST still render v1 (red) without UAF/VVL error,
	// while r1 renders v2 (green)!
	buf1 := make([]byte, 32*32*4)
	if _, _, _, ok := r1.Readback(buf1); !ok {
		t.Fatal("r1 Readback failed")
	}
	if px := pxAt(buf1, 32, 16, 16); px[1] < 240 || px[0] > 10 {
		t.Fatalf("r1 expected green v2 custom shader, got %v", px)
	}
	if err := r2.Present(); err != nil {
		t.Fatalf("r2.Present v1: %v", err)
	}
	buf2 := make([]byte, 32*32*4)
	if _, _, _, ok := r2.Readback(buf2); !ok {
		t.Fatal("r2 Readback failed")
	}
	if px := pxAt(buf2, 32, 16, 16); px[0] < 240 || px[1] > 10 {
		t.Fatalf("r2 expected red v1 custom shader, got %v", px)
	}
	r2.Destroy()

	// Destroying r2 must NOT poison TextureRegistry with CompleteFence(^uint64(0))!
	if releasedHigh {
		t.Fatal("r2.Destroy() prematurely released hHigh (fence 999) on shared TextureRegistry")
	}
	r1.dev.psoRetirer.Drain(false, r1.dev.destroyPipeline)
	if r1.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", r1.dev.ValidationErrors())
	}
}

func TestVulkanMinimizedSwapchainExtentAndYCbCrOverflow(t *testing.T) {
	if _, ok := resolveSwapchainExtent(vkSurfaceCapabilitiesKHR{MaxImageExtent: vkExtent2D{0, 0}}, 800, 600); ok {
		t.Fatal("expected ok=false for MaxImageExtent {0,0}")
	}
	if _, ok := resolveSwapchainExtent(vkSurfaceCapabilitiesKHR{CurrentExtent: vkExtent2D{0, 0}, MaxImageExtent: vkExtent2D{1920, 1080}}, 800, 600); ok {
		t.Fatal("expected ok=false for CurrentExtent {0,0}")
	}
	ext, ok := resolveSwapchainExtent(vkSurfaceCapabilitiesKHR{
		CurrentExtent:  vkExtent2D{^uint32(0), ^uint32(0)},
		MinImageExtent: vkExtent2D{1, 1},
		MaxImageExtent: vkExtent2D{1920, 1080},
	}, 800, 600)
	if !ok || ext.Width != 800 || ext.Height != 600 {
		t.Fatalf("unexpected extent: ok=%v ext=%+v", ok, ext)
	}

	// Verify NV12/I420 cannot partially bind and wrap/alias chroma to slot 0 when nextTexIdx == maxBoundTextures-1.
	r, err := NewOffscreenRenderer(32, 32, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	texReg := gpu.NewTextureRegistry()
	defer texReg.Close()
	var yPlane [16 * 16]byte
	var uvPlane [8 * 8 * 2]byte
	hNV12, ok := texReg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 16, Height: 16, Format: gpu.TexFormatNV12,
		CPUPixels: yPlane[:], CPUStride: 16, CPUChroma: uvPlane[:], CPUChromaStride: 16,
	})
	if !ok {
		t.Fatal("Register NV12 failed")
	}

	// Fill 47 single-plane images + 1 NV12 (needs 2 slots -> would exceed 48).
	imgCache := gpu.NewImageCache(4 << 20)
	var px4 [4 * 4 * 4]byte
	sc := testScene(32, 32, 1)
	for range maxBoundTextures - 1 {
		ih, ok := imgCache.AllocHandle(4, 4, 16, gpu.FormatRGBA8Premul, px4[:])
		if !ok {
			t.Fatal("AllocHandle failed")
		}
		sc.Items = append(sc.Items, scene.Item{
			Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.ImageID(ih)), 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{0, 0, 4, 4}, Param: [4]float32{0, 0, 1, 1}, Color0: [4]float32{1, 1, 1, 1},
		})
	}
	sc.Items = append(sc.Items, scene.Item{
		Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.TextureID(hNV12)), 0), XFFlags: scene.PackXFFlags(0, scene.FlagExternalTex),
		ClipIdx: -1, Geom: [4]float32{0, 0, 16, 16}, Param: [4]float32{0, 0, 1, 1}, Color0: [4]float32{1, 1, 1, 1},
	})
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: uint32(len(sc.Items)), LayerOpIdx: -1, Bounds: geom.RectF{W: 32, H: 32}}}
	addTestBounds(sc)
	plan := compileTestPlan(r, sc, scene.CullCPU, true)
	if _, err := r.Render(sc, plan, gpu.Resources{Images: imgCache, Textures: texReg}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Present: %v", err)
	}
	if r.nextTexIdx != maxBoundTextures-1 {
		t.Fatalf("expected NV12 skipped at slot %d without consuming partial slot, got nextTexIdx=%d", maxBoundTextures-1, r.nextTexIdx)
	}
	for i := 8; i < r.nextMetaIdx; i++ {
		if r.texMetasHost[i].Flags&(1<<2|1<<6) != 0 && r.texMetasHost[i].UVTexIdx == 0 {
			t.Fatalf("NV12/I420 meta[%d] aliased chroma to slot 0: %+v", i, r.texMetasHost[i])
		}
	}
}

func TestVulkanImageUpdateInPlaceLive(t *testing.T) {
	r, err := NewOffscreenRenderer(32, 32, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	imgs := gpu.NewImageCache(1 << 20)
	red := make([]byte, 4*4*4)
	blue := make([]byte, 4*4*4)
	for i := 0; i < len(red); i += 4 {
		red[i+0], red[i+3] = 255, 255
		blue[i+2], blue[i+3] = 255, 255
	}
	h, ok := imgs.AllocHandle(4, 4, 16, gpu.FormatRGBA8Premul, red)
	if !ok {
		t.Fatal("AllocHandle failed")
	}
	imgID := gpu.ImageID(h)

	sc := testScene(32, 32, 1)
	sc.SceneFlags |= scene.SceneFlagHasImages
	sc.Items = []scene.Item{
		{
			Kind:    scene.PackItemKind(scene.KindImage, scene.ParamID(imgID), 0),
			XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1,
			Geom:    [4]float32{0, 0, 32, 32},
			Param:   [4]float32{0, 0, 1, 1},
			Color0:  [4]float32{1, 1, 1, 1},
		},
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: 32, H: 32}}}
	addTestBounds(sc)
	plan := compileTestPlan(r, sc, scene.CullCPU, true)
	res := gpu.Resources{Images: imgs}

	if _, err := r.Render(sc, plan, res); err != nil {
		t.Fatalf("Vulkan Render frame 1 failed: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Vulkan Present frame 1 failed: %v", err)
	}
	gt1 := r.store.images[imgID]
	if gt1.img == 0 || gt1.view == 0 {
		t.Fatal("expected cached Vulkan image after frame 1")
	}
	var pix []byte
	_, _, rgba1 := gpu.ReadbackPixels(r, 32, 32, &pix)
	off := (16*32 + 16) * 4
	if rgba1[off+0] < 240 || rgba1[off+2] > 15 || rgba1[off+3] < 240 {
		t.Fatalf("frame 1 center pixel = %v, want red", rgba1[off:off+4])
	}

	if err := imgs.UpdateHandle(h, 4, 4, 16, gpu.FormatRGBA8Premul, blue); err != nil {
		t.Fatalf("UpdateHandle(blue) failed: %v", err)
	}
	if _, err := r.Render(sc, plan, res); err != nil {
		t.Fatalf("Vulkan Render frame 2 failed: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Vulkan Present frame 2 failed: %v", err)
	}
	gt2 := r.store.images[imgID]
	if gt2.img != gt1.img || gt2.view != gt1.view {
		t.Fatalf("Vulkan image reallocated on in-place update: (%v,%v) -> (%v,%v)", gt1.img, gt1.view, gt2.img, gt2.view)
	}
	_, _, rgba2 := gpu.ReadbackPixels(r, 32, 32, &pix)
	if rgba2[off+0] > 15 || rgba2[off+2] < 240 || rgba2[off+3] < 240 {
		t.Fatalf("frame 2 center pixel = %v, want blue", rgba2[off:off+4])
	}
}

func BenchmarkVulkanCPUEncode(b *testing.B) {
	r, err := NewOffscreenRenderer(1280, 720, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			b.Skipf("vulkan unavailable: %v", err)
		}
		b.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	sc := testScene(1280, 720, 1)
	for i := range 200 {
		x, y := float32((i%20)*60), float32((i/20)*64)
		sc.Items = append(sc.Items, scene.Item{
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
			ClipIdx: -1, Geom: [4]float32{x, y, 52, 52}, Extra0: testRadii4(6, 6, 6, 6), Color0: [4]float32{0.2, 0.6, 0.9, 1},
		})
	}
	sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: uint32(len(sc.Items)), LayerOpIdx: -1, Bounds: geom.RectF{W: 1280, H: 720}, DepthBiasPassA: true}}
	if len(sc.Bounds) != len(sc.Items) {
		addTestBounds(sc)
	}
	plan := compileTestPlan(r, sc, scene.CullCPU, true)

	for range 6 {
		if _, err := r.Render(sc, plan, gpu.Resources{}); err != nil {
			b.Fatalf("warmup Render: %v", err)
		}
		if err := r.Present(); err != nil {
			b.Fatalf("warmup Present: %v", err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Render(sc, plan, gpu.Resources{}); err != nil {
			b.Fatalf("Render: %v", err)
		}
		if err := r.Present(); err != nil {
			b.Fatalf("Present: %v", err)
		}
	}
}

func TestVulkanOffscreenExportCompositeAndResizeVVL(t *testing.T) {
	ovR, err := NewOffscreenRenderer(128, 128, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer(overlay): %v", err)
	}
	defer ovR.Destroy()
	hostR, err := NewOffscreenRenderer(128, 128, 1)
	if err != nil {
		if isVulkanUnavailable(err) {
			t.Skipf("vulkan unavailable: %v", err)
		}
		t.Fatalf("NewOffscreenRenderer(host): %v", err)
	}
	defer hostR.Destroy()

	texReg := gpu.NewTextureRegistry()
	defer texReg.Close()
	texH := texReg.Alloc()
	if !texH.Valid() {
		t.Fatal("TextureRegistry.Alloc failed")
	}

	renderOverlay := func(w, h int, rectCol [4]float32) gpu.ExternalTextureDesc {
		sc := testScene(w, h, 1)
		sc.ClearColor = [4]float32{0, 0, 0, 0}
		sc.Items = []scene.Item{
			{
				Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
				XFFlags: scene.PackXFFlags(0, 0),
				ClipIdx: scene.ClipNone,
				Geom:    [4]float32{32, 32, 64, 64},
				Color0:  rectCol,
			},
		}
		sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: float64(w), H: float64(h)}}}
		addTestBounds(sc)
		if _, err := ovR.Render(sc, compileTestPlan(ovR, sc, scene.CullGPU, true), gpu.Resources{}); err != nil {
			t.Fatalf("ovR.Render %dx%d: %v", w, h, err)
		}
		if err := ovR.Present(); err != nil {
			t.Fatalf("ovR.Present %dx%d: %v", w, h, err)
		}
		desc, ok := ovR.ExportOffscreenTexture()
		if !ok || desc.Kind != gpu.ExternalHandleVkImage || desc.Handle == 0 || desc.AuxHandle == 0 ||
			desc.SyncFence == 0 || desc.SyncValue == 0 || desc.Width != w || desc.Height != h {
			t.Fatalf("ExportOffscreenTexture %dx%d invalid: ok=%v desc=%+v", w, h, ok, desc)
		}
		return desc
	}

	compositeHost := func(w, h int, desc gpu.ExternalTextureDesc) []byte {
		var ok bool
		texH, ok = texReg.Update(texH, desc)
		if !ok {
			t.Fatal("TextureRegistry.Update failed")
		}
		xfFlags := scene.PackXFFlags(0, scene.FlagExternalTex)
		sc := testScene(w, h, 1)
		sc.ClearColor = [4]float32{0, 0, 1, 1}
		sc.SceneFlags |= scene.SceneFlagHasImages
		sc.Items = []scene.Item{
			{
				Kind:    scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.TextureID(texH)), 0),
				XFFlags: xfFlags,
				ClipIdx: scene.ClipNone,
				Geom:    [4]float32{0, 0, float32(w), float32(h)},
				Color0:  [4]float32{1, 1, 1, 1},
				Param:   [4]float32{0, 0, 1, 1},
			},
		}
		sc.Bounds = []scene.CullBounds{{LX0: 0, LY0: 0, LX1: float32(w), LY1: float32(h), XFFlags: xfFlags, GlyphCount: 1}}
		sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: float64(w), H: float64(h)}}}
		if _, err := hostR.Render(sc, compileTestPlan(hostR, sc, scene.CullGPU, true), gpu.Resources{Textures: texReg}); err != nil {
			t.Fatalf("hostR.Render %dx%d: %v", w, h, err)
		}
		if err := hostR.Present(); err != nil {
			t.Fatalf("hostR.Present %dx%d: %v", w, h, err)
		}
		buf := make([]byte, w*h*4)
		if _, rw, rh, rok := hostR.Readback(buf); !rok || rw != w || rh != h {
			t.Fatalf("hostR.Readback %dx%d failed: ok=%v got %dx%d", w, h, rok, rw, rh)
		}
		return buf
	}

	// Frame 1: green overlay composited over blue background.
	desc1 := renderOverlay(128, 128, [4]float32{0, 1, 0, 1})
	buf1 := compositeHost(128, 128, desc1)
	if bg := pxAt(buf1, 128, 8, 8); bg[0] > 5 || bg[1] > 5 || bg[2] < 250 || bg[3] != 255 {
		t.Fatalf("frame 1 bg pixel = %v, want (0,0,255,255)", bg)
	}
	if ov := pxAt(buf1, 128, 64, 64); ov[0] > 5 || ov[1] < 250 || ov[2] > 5 || ov[3] != 255 {
		t.Fatalf("frame 1 overlay pixel = %v, want (0,255,0,255)", ov)
	}
	view1 := hostR.store.extImages[gpu.TextureID(texH)].tex.view

	// Frame 2: same-size update advances SyncValue; ensureExternal must reuse VkImageView cleanly.
	desc2 := renderOverlay(128, 128, [4]float32{1, 0, 0, 1})
	if desc2.SyncValue <= desc1.SyncValue {
		t.Fatalf("expected SyncValue to advance: %d -> %d", desc1.SyncValue, desc2.SyncValue)
	}
	buf2 := compositeHost(128, 128, desc2)
	if ov := pxAt(buf2, 128, 64, 64); ov[0] < 250 || ov[1] > 5 || ov[2] > 5 || ov[3] != 255 {
		t.Fatalf("frame 2 overlay pixel = %v, want (255,0,0,255)", ov)
	}
	if view2 := hostR.store.extImages[gpu.TextureID(texH)].tex.view; view2 != view1 {
		t.Fatalf("expected VkImageView reused on SyncValue-only update: %#x -> %#x", view1, view2)
	}

	// Frame 3 & 4: resize up and back down to verify safe VkImage retirement & sync.
	for _, step := range []struct {
		w, h int
		col  [4]float32
		want [4]byte
	}{
		{160, 160, [4]float32{1, 1, 0, 1}, [4]byte{255, 255, 0, 255}},
		{128, 128, [4]float32{0, 1, 1, 1}, [4]byte{0, 255, 255, 255}},
	} {
		if err := ovR.Resize(step.w, step.h, 1); err != nil {
			t.Fatalf("ovR.Resize(%dx%d): %v", step.w, step.h, err)
		}
		if err := hostR.Resize(step.w, step.h, 1); err != nil {
			t.Fatalf("hostR.Resize(%dx%d): %v", step.w, step.h, err)
		}
		d := renderOverlay(step.w, step.h, step.col)
		buf := compositeHost(step.w, step.h, d)
		got := pxAt(buf, step.w, 64, 64)
		for ch := range 4 {
			diff := int(got[ch]) - int(step.want[ch])
			if diff < -5 || diff > 5 {
				t.Fatalf("resize %dx%d overlay pixel = %v, want %v", step.w, step.h, got, step.want)
			}
		}
	}
	if hostR.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", hostR.dev.ValidationErrors())
	}
}

func TestVulkanZeroAlphaScratchGroupSkipped(t *testing.T) {
	const w, h = 128, 96
	sc := &scene.GPUScene{
		LayoutWidth: w, LayoutHeight: h, Scale: 1,
		ClearColor: [4]float32{0, 0, 0, 1},
		Transforms: []scene.TransformGPU{scene.TransformGPUFrom2D(scene.IdentityTransform(), 1, false)},
		Items: []scene.Item{
			{Geom: [4]float32{0, 0, w, h}, Color0: [4]float32{1, 0, 0, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: -1, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect)},
			{Geom: [4]float32{16, 16, 64, 48}, Color0: [4]float32{0, 1, 0, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: -1, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect)},
		},
		LayerOps: []scene.LayerOp{
			{Kind: scene.LayerOpPush, SpanIdx: 1, Opacity: 0, Blend: scene.BlendNormal, Bounds: geom.RectF{X: 16, Y: 16, W: 64, H: 48}},
			{Kind: scene.LayerOpPop, SpanIdx: 2},
		},
		Spans: []scene.SpanDesc{
			{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: w, H: h}, DepthBiasPassA: true},
			{FirstItem: 1, ItemCount: 1, LayerOpIdx: 0, Bounds: geom.RectF{X: 16, Y: 16, W: 64, H: 48}, DepthBiasPassA: true},
		},
	}
	addTestBounds(sc)
	sc.Bounds[0].SpanID, sc.Bounds[1].SpanID = 0, 1

	pix, _, r := renderBothParity(t, w, h, 1, sc, gpu.Resources{}, scene.CullGPU)
	defer r.Destroy()
	if len(r.targetSkipped) == 0 || !r.targetSkipped[0] {
		t.Fatalf("expected zero-alpha ScratchGroup target 0 skipped, targetSkipped=%v", r.targetSkipped)
	}
	if c := pxAt(pix, w, 40, 40); c[0] < 250 || c[1] > 5 || c[2] > 5 {
		t.Fatalf("pixel (40,40) = %v, want pure red", c)
	}
	if r.dev.ValidationErrors() != 0 {
		t.Fatalf("VVL reported %d errors", r.dev.ValidationErrors())
	}
}

func TestVulkanParamColorCurveCullAndReveal(t *testing.T) {
	const w, h = 64, 64
	for _, tc := range []struct {
		name string
		cull scene.CullMode
	}{
		{"CullCPU", scene.CullCPU},
		{"CullGPU", scene.CullGPU},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := NewOffscreenRenderer(w, h, 1)
			if err != nil {
				if isVulkanUnavailable(err) {
					t.Skipf("vulkan unavailable: %v", err)
				}
				t.Fatalf("NewOffscreenRenderer: %v", err)
			}
			defer func() {
				r.Destroy()
				if v := r.dev.ValidationErrors(); v != 0 {
					t.Fatalf("VVL reported %d errors", v)
				}
			}()

			tbl := scene.NewCurveTable()
			shapeID, _, ok := tbl.Intern(1, true, func(b *scene.CurveBuilder) {
				b.MoveTo(16, 16)
				b.LineTo(48, 16)
				b.LineTo(48, 48)
				b.LineTo(16, 48)
				b.Close()
			})
			if !ok || shapeID == 0 {
				t.Fatal("CurveTable.Intern failed")
			}

			sc := testScene(w, h, 1)
			sc.ClearColor = [4]float32{0, 0, 0, 1}
			sc.CurveShapes, sc.CurveSegs, sc.CurveBands, sc.CurveIndices = tbl.Shapes(), tbl.Segs(), tbl.Bands(), tbl.Indices()
			sc.CurveVersion = 1
			sc.Params = []scene.ParamEntry{
				{},
				{Color: [4]float32{0, 0, 0, 0}},
			}
			sc.Items = []scene.Item{
				{
					Geom:    [4]float32{16, 16, 32, 32},
					Param:   [4]float32{math.Float32frombits(uint32(shapeID))},
					Kind:    scene.PackItemKind(scene.KindCurve, 1, 1),
					ClipIdx: -1,
					XFFlags: scene.PackXFFlags(0, scene.FlagParamColor),
				},
			}
			sc.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, Bounds: geom.RectF{W: w, H: h}}}
			addTestBounds(sc)
			sc.BeginPoolEpoch(scene.DirtyTrackAll)
			sc.MarkPoolDirty(scene.DirtyTrackTransforms, 0, uint32(len(sc.Transforms)))
			sc.MarkPoolDirty(scene.DirtyTrackParams, 0, uint32(len(sc.Params)))

			pix := make([]byte, w*h*4)
			st, err := r.Render(sc, compileTestPlan(r, sc, tc.cull, true), gpu.Resources{})
			if err != nil {
				t.Fatalf("transparent Render: %v", err)
			}
			if err := r.Present(); err != nil {
				t.Fatalf("transparent Present: %v", err)
			}
			if tc.cull == scene.CullCPU && st.Instances != 0 {
				t.Fatalf("expected 0 instances for transparent ParamColor curve under CullCPU, got %d", st.Instances)
			}
			if _, _, _, ok := r.Readback(pix); !ok {
				t.Fatal("transparent Readback failed")
			}
			if c := pxAt(pix, w, 32, 32); c[0] > 4 || c[1] > 4 || c[2] > 4 {
				t.Fatalf("transparent curve center pixel = %v, want black clear", c)
			}

			// Mutate ParamEntry 1 to opaque blue and verify curve renders immediately.
			sc.FullPoolDirty = false
			sc.BeginPoolEpoch(scene.DirtyTrackAll)
			sc.Params[1].Color = [4]float32{0.1, 0.2, 0.95, 1}
			sc.MarkPoolDirty(scene.DirtyTrackParams, 1, 1)
			st, err = r.Render(sc, compileTestPlan(r, sc, tc.cull, true), gpu.Resources{})
			if err != nil {
				t.Fatalf("revealed Render: %v", err)
			}
			if err := r.Present(); err != nil {
				t.Fatalf("revealed Present: %v", err)
			}
			if tc.cull == scene.CullCPU && st.Instances != 1 {
				t.Fatalf("expected 1 instance for revealed ParamColor curve under CullCPU, got %d", st.Instances)
			}
			if _, _, _, ok := r.Readback(pix); !ok {
				t.Fatal("revealed Readback failed")
			}
			if c := pxAt(pix, w, 32, 32); c[2] < 220 || c[0] > 45 || c[1] > 70 {
				t.Fatalf("revealed curve center pixel = %v, want opaque blue", c)
			}
		})
	}
}
