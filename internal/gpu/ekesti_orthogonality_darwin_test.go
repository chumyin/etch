//go:build darwin

package gpu_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/ekesti/etch/internal/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/gpu/vulkan"
)

func TestEkestiOrthogonalityMatrixSuite(t *testing.T) {
	const W, H = 256, 256
	mtlR, err := metal.NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("metal.NewOffscreenRenderer: %v", err)
	}
	defer mtlR.Destroy()
	vkR, err := vulkan.NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("vulkan.NewOffscreenRenderer: %v", err)
	}
	defer vkR.Destroy()
	swR := software.NewRenderer(W, H, 1)
	defer swR.Destroy()

	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 1})
	gSlot, _ := maskAtlas.Alloc(8, 8, 1)
	gPix := make([]byte, 64)
	for i := range gPix {
		gPix[i] = 255
	}
	maskAtlas.Put(gSlot, gPix, 8)

	texReg := gpu.NewTextureRegistry()
	defer texReg.Close()
	yPlane := make([]byte, 16*16)
	for i := range yPlane {
		yPlane[i] = 235
	}
	uvPlane := make([]byte, 8*8*2)
	for i := 0; i < len(uvPlane); i += 2 {
		uvPlane[i], uvPlane[i+1] = 128, 128
	}
	nv12H, ok := texReg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 16, Height: 16, Format: gpu.TexFormatNV12,
		ColorSpace: gpu.YCbCrBT709, Range: gpu.YCbCrRangeLimited,
		CPUPixels: yPlane, CPUStride: 16, CPUChroma: uvPlane, CPUChromaStride: 16,
	})
	if !ok {
		t.Fatal("Register NV12 external texture failed")
	}

	ct := scene.NewCurveTable()
	curveID, curveBBox, _ := ct.Intern(11, true, func(cb *scene.CurveBuilder) {
		cb.MoveTo(140, 120)
		cb.QuadTo(175, 110, 210, 120)
		cb.LineTo(210, 180)
		cb.LineTo(140, 180)
		cb.Close()
	})
	res := gpu.Resources{MaskAtlas: maskAtlas, Textures: texReg}
	persp := scene.MulMat4(scene.Translate3DMat4(12, 12, 0), scene.MulMat4(scene.PerspectiveMat4(360), scene.RotateYMat4(0.32)))

	// Single orthogonality scene uniting:
	// - Span 0: Opaque BG + 3D Early-Z Pass A/B + GlyphRun_8B + ExternalTexture(NV12)
	// - Span 1..N: W3C Blends + ColorFilter
	// - Slug Curve MaskLayer (Luminance)
	// - LayerOpEffect Gaussian Blur
	// - ExportLayer (ExportOnly=true, ExportID=88)
	// - OS CompositorLayer / OverlayLayer / Anchor snapshot preservation
	sc := &scene.GPUScene{
		LayoutWidth: W, LayoutHeight: H, Scale: 1,
		ClearColor: [4]float32{0.05, 0.08, 0.12, 1},
		Transforms: []scene.TransformGPU{
			scene.TransformGPUFrom2D(scene.IdentityTransform(), 1, false),
			scene.TransformGPUFromMat4(persp, 1, false),
		},
		GlyphMetrics: []scene.GlyphMetric{
			{U0: float32(gSlot.X) / 64, V0: float32(gSlot.Y) / 64, DU: 8.0 / 64, DV: 8.0 / 64, W: 8, H: 8, Page: uint32(gSlot.Page)},
		},
		Glyphs: []scene.GlyphInst{
			{DXQ4: 0, DYQ4: 0, MetricIdx: 0},
			{DXQ4: 10 * 16, DYQ4: 0, MetricIdx: 0},
		},
		CurveShapes:  append([]scene.CurveShapeGPU(nil), ct.Shapes()...),
		CurveSegs:    append([]scene.CurveSegGPU(nil), ct.Segs()...),
		CurveBands:   append([]scene.CurveBandGPU(nil), ct.Bands()...),
		CurveIndices: append([]uint32(nil), ct.Indices()...),
		CompositorLayers: []scene.CompositorLayer{
			{ID: 700, Kind: scene.CompositorVibrancy, Rect: geom.RectF{X: 16, Y: 200, W: 64, H: 32}, ClipRadius: 6, Opacity: 1},
		},
		OverlayLayers: []scene.OverlayLayer{
			{ID: 701, Rect: geom.RectF{X: 88, Y: 200, W: 64, H: 32}, Opacity: 0.9},
		},
		Anchors: []scene.AnchorDesc{
			{NodeID: 702, XFIdx: 1, ClipIdx: scene.ClipNone, LocalRect: geom.RectF{X: 8, Y: 8, W: 40, H: 24}, Visible: true},
		},
	}

	sc.Items = []scene.Item{
		{Geom: [4]float32{0, 0, W, H}, Color0: [4]float32{0.15, 0.35, 0.55, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect)},
		{Geom: [4]float32{8, 8, 48, 36}, Color0: [4]float32{0.9, 0.25, 0.3, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(1, scene.FlagOpaqueRect)},
		{Geom: [4]float32{16, 68, 32, 14}, Color0: [4]float32{1, 1, 1, 1}, Param: [4]float32{math.Float32frombits(0), 2, 1, 0}, Kind: scene.PackItemKind(scene.KindGlyphRun, 0, 0), ClipIdx: scene.ClipNone},
		{Geom: [4]float32{80, 12, 32, 32}, Color0: [4]float32{1, 1, 1, 1}, Param: [4]float32{0, 0, 1, 1}, Kind: scene.PackItemKind(scene.KindImage, scene.ParamID(gpu.TextureID(nv12H)), 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagExternalTex|scene.FlagFilterNearest|scene.FlagOpaqueRect)},
	}
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: 0, ItemCount: 4, LayerOpIdx: -1, DepthBiasPassA: true, Bounds: geom.RectF{W: W, H: H}})

	blends := []scene.BlendMode{
		scene.BlendMultiply, scene.BlendScreen, scene.BlendOverlay, scene.BlendColorDodge,
		scene.BlendDifference, scene.BlendHue, scene.BlendLuminosity, scene.BlendPlusLighter,
	}
	for i, bm := range blends {
		x0 := float32(16 + i*24)
		base := uint32(len(sc.Items))
		sc.Items = append(sc.Items, scene.Item{
			Geom: [4]float32{x0, 88, 20, 20}, Color0: [4]float32{0.85, 0.35, 0.25, 0.85},
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone,
		})
		opIdx := int32(len(sc.LayerOps))
		sc.LayerOps = append(sc.LayerOps,
			scene.LayerOp{Kind: scene.LayerOpPush, SpanIdx: uint32(len(sc.Spans)), Blend: bm, Opacity: 0.9, ColorFilter: [4]float32{1, 0, 0, 1}, Bounds: geom.RectF{X: float64(x0), Y: 88, W: 20, H: 20}},
			scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: uint32(len(sc.Spans) + 1), Blend: bm, Opacity: 0.9, Bounds: geom.RectF{X: float64(x0), Y: 88, W: 20, H: 20}},
		)
		sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: base, ItemCount: 1, LayerOpIdx: opIdx, Bounds: geom.RectF{X: float64(x0), Y: 88, W: 20, H: 20}})
	}

	// Slug Curve MaskLayer (MaskLuminance).
	mOpIdx := int32(len(sc.LayerOps))
	mBase := uint32(len(sc.Items))
	sc.Items = append(sc.Items,
		scene.Item{Geom: [4]float32{140, 120, 70, 60}, Color0: [4]float32{0.2, 0.9, 0.3, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
		scene.Item{Geom: [4]float32{curveBBox[0], curveBBox[1], curveBBox[2] - curveBBox[0], curveBBox[3] - curveBBox[1]}, Color0: [4]float32{0.6, 0.6, 0.6, 1}, Param: [4]float32{math.Float32frombits(uint32(curveID))}, Kind: scene.PackItemKind(scene.KindCurve, 0, 0), ClipIdx: scene.ClipNone},
	)
	mSpanContent := uint32(len(sc.Spans))
	sc.LayerOps = append(sc.LayerOps,
		scene.LayerOp{Kind: scene.LayerOpPush, SpanIdx: mSpanContent, Opacity: 1, Bounds: geom.RectF{X: 136, Y: 108, W: 78, H: 76}},
		scene.LayerOp{Kind: scene.LayerOpMaskBegin, SpanIdx: mSpanContent + 1, Mask: scene.MaskLuminance, Opacity: 1, Bounds: geom.RectF{X: 136, Y: 108, W: 78, H: 76}},
		scene.LayerOp{Kind: scene.LayerOpMaskEnd, SpanIdx: mSpanContent + 2, Mask: scene.MaskLuminance},
		scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: mSpanContent + 2, Opacity: 1},
	)
	sc.Spans = append(sc.Spans,
		scene.SpanDesc{FirstItem: mBase, ItemCount: 1, LayerOpIdx: mOpIdx, Bounds: geom.RectF{X: 136, Y: 108, W: 78, H: 76}},
		scene.SpanDesc{FirstItem: mBase + 1, ItemCount: 1, LayerOpIdx: mOpIdx + 1, Bounds: geom.RectF{X: 136, Y: 108, W: 78, H: 76}},
	)

	// Split background + LayerOpEffect Gaussian Blur + ExportOnly pass.
	blurBase := uint32(len(sc.Items))
	sc.Items = append(sc.Items,
		scene.Item{Geom: [4]float32{16, 120, 48, 60}, Color0: [4]float32{1, 0, 0, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
		scene.Item{Geom: [4]float32{64, 120, 48, 60}, Color0: [4]float32{0, 0, 1, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
		scene.Item{Geom: [4]float32{44, 130, 40, 40}, Color0: [4]float32{}, Param: [4]float32{5, 0, 0, 0}, Kind: scene.PackItemKind(scene.KindBackdrop, 0, 0), ClipIdx: scene.ClipNone},
		scene.Item{Geom: [4]float32{160, 16, 32, 32}, Color0: [4]float32{0.95, 0.8, 0.15, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone},
	)
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: blurBase, ItemCount: 2, LayerOpIdx: -1, Bounds: geom.RectF{X: 16, Y: 120, W: 96, H: 60}})
	blurOpIdx := int32(len(sc.LayerOps))
	sc.LayerOps = append(sc.LayerOps, scene.LayerOp{Kind: scene.LayerOpEffect, SpanIdx: uint32(len(sc.Spans)), BlurRadius: 5, EffectPad: 8, Bounds: geom.RectF{X: 44, Y: 130, W: 40, H: 40}})
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: blurBase + 2, ItemCount: 1, LayerOpIdx: blurOpIdx, Bounds: geom.RectF{X: 44, Y: 130, W: 40, H: 40}})
	expOpIdx := int32(len(sc.LayerOps))
	sc.LayerOps = append(sc.LayerOps, scene.LayerOp{Kind: scene.LayerOpExport, ExportOnly: true, ExportID: 88, SpanIdx: uint32(len(sc.Spans)), Opacity: 1, Bounds: geom.RectF{X: 160, Y: 16, W: 32, H: 32}})
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: blurBase + 3, ItemCount: 1, LayerOpIdx: expOpIdx, Bounds: geom.RectF{X: 160, Y: 16, W: 32, H: 32}})

	bufM, bufV, bufS := renderThreeWay(t, "orthogonality", mtlR, vkR, swR, sc, res, scene.CullCPU, W, H)

	// Verify each region across Metal 3 == Vulkan 1.3 == Software Oracle.
	assertThreeWayBoxDiff(t, "ortho_3d_earlyz_center", bufM, bufV, bufS, W, 24, 24, 48, 36, 4)
	assertThreeWayBoxDiff(t, "ortho_glyphs", bufM, bufV, bufS, W, 18, 70, 32, 74, 4)
	assertThreeWayBoxDiff(t, "ortho_nv12", bufM, bufV, bufS, W, 84, 16, 108, 40, 4)
	for i, bm := range blends {
		x0 := 16 + i*24
		assertThreeWayBoxDiff(t, fmt.Sprintf("ortho_blend_%d", bm), bufM, bufV, bufS, W, x0+4, 92, x0+16, 104, 3)
	}
	assertThreeWayBoxDiff(t, "ortho_slug_mask_inside", bufM, bufV, bufS, W, 154, 134, 196, 168, 4)
	assertThreeWayBoxDiff(t, "ortho_blur_interior", bufM, bufV, bufS, W, 50, 136, 78, 164, 6)

	expM, expV, expS := make([]byte, 32*32*4), make([]byte, 32*32*4), make([]byte, 32*32*4)
	if _, _, _, ok := mtlR.ReadbackExportPass(88, expM); !ok {
		t.Fatal("metal ReadbackExportPass(88) failed")
	}
	if _, _, _, ok := vkR.ReadbackExportPass(88, expV); !ok {
		t.Fatal("vulkan ReadbackExportPass(88) failed")
	}
	if _, _, _, ok := swR.ReadbackExportPass(88, expS); !ok {
		t.Fatal("software ReadbackExportPass(88) failed")
	}
	assertThreeWayBoxDiff(t, "ortho_export_88", expM, expV, expS, 32, 4, 4, 28, 28, 3)

	// Verify OS Compositor Promotion descriptors survive RDG compilation untouched.
	if len(sc.CompositorLayers) != 1 || len(sc.OverlayLayers) != 1 || len(sc.Anchors) != 1 {
		t.Fatalf("OS promotion slices mutated: comp=%d ov=%d anc=%d", len(sc.CompositorLayers), len(sc.OverlayLayers), len(sc.Anchors))
	}
}
