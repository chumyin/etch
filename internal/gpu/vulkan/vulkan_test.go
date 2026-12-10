//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"bytes"
	"math"
	"os/exec"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
)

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

func compileTestCustomSPIRV(t testing.TB, desc gpu.MaterialDesc) []byte {
	t.Helper()
	glslc, err := exec.LookPath("glslc")
	if err != nil {
		t.Fatalf("glslc not found: %v", err)
	}
	cmd := exec.Command(glslc, "--target-env=vulkan1.3", "--target-spv=spv1.6", "-O", "-fshader-stage=frag", "-x", "glsl", "-", "-o", "-")
	cmd.Stdin = bytes.NewReader([]byte(gpu.BuildPortableCustomGLSL(desc)))
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("glslc %s: %v (%s)", desc.Name, err, errBuf.String())
	}
	return out.Bytes()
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
	if caps.Backend != gpu.BackendVulkan || !caps.BackdropBlur || !caps.SupportsComputeROIBlur || !caps.ExternalYCbCr || !caps.SubtreeExport || !caps.CustomShaders || caps.MaxMemorylessDepth != 0 {
		t.Fatalf("unexpected caps: %+v", caps)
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
		Name:           "test_solid",
		PortableSource: `return frag.color;`,
		SoftwareFrag:   func(in gpu.CustomFragInput) [4]float32 { return in.Color },
	}
	matDesc.SPIRV = compileTestCustomSPIRV(t, matDesc)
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
			Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(imgH.ID), 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{172, 48, 24, 24}, Param: [4]float32{0, 0, 1, 1}, Color0: [4]float32{1, 1, 1, 1},
		},
		// 10. ExternalTexture NV12 BT709
		{
			Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(nvH.ID), 0), XFFlags: scene.PackXFFlags(0, scene.FlagExternalTex),
			ClipIdx: -1, Geom: [4]float32{204, 48, 24, 24}, Param: [4]float32{0, 0, 1, 1}, Color0: [4]float32{1, 1, 1, 1},
		},
		// 11. CustomMaterial PortableSource
		{
			Kind: scene.PackItemKind(scene.KindCustom, 0, 0), XFFlags: scene.PackXFFlags(0, 0),
			ClipIdx: -1, Geom: [4]float32{8, 92, 32, 32}, Color0: [4]float32{0.7, 0.2, 0.8, 1},
		},
	}

	addTestBounds(sc)
	sc.Bounds[10].PSOBucket = scene.PackCustomRef(matH.ID, 0)
	res := gpu.Resources{
		MaskAtlas: maskAtlas, ColorAtlas: colorAtlas,
		Images: imgCache, Textures: texReg, Materials: matReg,
	}
	vkPix, swPix, r := renderBothParity(t, 256, 192, 1, sc, res, scene.CullCPU)
	defer r.Destroy()
	if me, ok := matReg.Get(matH.ID); ok {
		if pso, err := r.dev.customPipeline(me, r.colorFmt, true, r.retirePipeline); err != nil || pso == 0 {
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
	sc.Patches = []scene.PatchRec{{Item: patched, Bounds: [4]float32{0, 0, float32(w), 64}, Slot: 0, SpanID: 0, GlyphCount: 1}}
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

func BenchmarkVulkanCPUEncode(b *testing.B) {
	r, err := NewOffscreenRenderer(1280, 720, 1)
	if err != nil {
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
