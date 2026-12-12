//go:build darwin

package metal

import (
	"math"
	"math/rand/v2"
	"os"
	"sort"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

func medianFloat64(vals []float64) float64 {
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	if len(cp) == 0 {
		return 0
	}
	return cp[len(cp)/2]
}

func measureSiliconScene(t *testing.T, r *Renderer, sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources, iters int, mutate func(iter int)) (gpuP50US, cpuP50US float64) {
	t.Helper()
	warmStart := time.Now()
	for warm := 0; (warm < 40 || time.Since(warmStart) < 40*time.Millisecond) && warm < 200; warm++ {
		if mutate != nil {
			mutate(0)
		}
		if _, err := r.Render(sc, plan, res); err != nil {
			t.Fatalf("warmup Render: %v", err)
		}
		if r.curCmd != 0 {
			msg0(r.curCmd, selCommit)
			r.slots[r.curSlot].cmd, r.curSlot = r.curCmd, (r.curSlot+1)%maxInFlight
			r.curCmd = 0
			r.clearPassDescriptorTextures(false)
		}
	}
	r.waitAllInFlight()
	gpus := make([]float64, 0, iters)
	cpus := make([]float64, 0, iters)
	for i := range iters {
		if mutate != nil {
			mutate(i)
		}
		st, err := r.Render(sc, plan, res)
		if err != nil {
			t.Fatalf("Render[%d]: %v", i, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("Present[%d]: %v", i, err)
		}
		cpus = append(cpus, float64(st.EncodeNS)/1000.0)
		if g := r.LastGPUDurationUS(); g > 0 {
			gpus = append(gpus, g)
		}
	}
	return medianFloat64(gpus), medianFloat64(cpus)
}

func makeS4Scene() *scene.GPUScene {
	const W, H = 2560, 1600
	sc := testScene(W, H, 1)
	sc.ClearColor = [4]float32{0.05, 0.06, 0.08, 1}
	// Mix 1500 UI cards (back-to-front over 2560x1600 matching Exp C/G S4 density).
	for i := range 1500 {
		col := float32((i % 25) * 100)
		row := float32((i / 25) * 26)
		w, h := float32(92), float32(22)
		var fl scene.ItemFlags = scene.FlagOpaqueRect
		if i%5 == 4 {
			fl = scene.FlagRadii4Packed | scene.FlagSquircle
		}
		sc.Items = append(sc.Items, scene.Item{
			Geom: [4]float32{col, row, w, h},
			Color0: [4]float32{
				float32(20+(i*13)%180) / 255.0,
				float32(30+(i*29)%180) / 255.0,
				float32(50+(i*47)%180) / 255.0,
				1,
			},
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			ClipIdx: scene.ClipNone,
			Extra0:  testRadii4(6, 6, 6, 6),
			XFFlags: scene.PackXFFlags(0, fl),
		})
	}
	addTestBounds(sc)
	return sc
}

func TestSiliconFloorL0Gates2560x1600(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 2560x1600 silicon floor gate suite under -short")
	}
	const W, H = 2560, 1600
	r, err := NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	skipPerfGates := raceDetectorEnabled || os.Getenv("MTL_DEBUG_LAYER") == "1"

	// 1. S4_FullScreen_N1500 (GPUCullEZ): <= 445 us GPU
	scS4 := makeS4Scene()
	planS4 := compileTestPlan(r, scS4, scene.CullGPU, false)
	s4GPU, s4CPU := measureSiliconScene(t, r, scS4, planS4, gpu.Resources{}, 40, nil)
	t.Logf("GATE S4_FullScreen_N1500: GPU_p50=%.2f us (<=445), CPU_p50=%.2f us", s4GPU, s4CPU)
	if !skipPerfGates && s4GPU > 445.0 {
		t.Errorf("S4_FullScreen_N1500 GPU p50 = %.2f us > 445 us", s4GPU)
	}

	// 2. 0.1% Tiny Dirty (128x32, CPU_DrawList, 0 compute): <= 15.0 us GPU, <= 10.0 us CPU, 0 allocs
	scDirty := testScene(W, H, 1)
	scDirty.Items = []scene.Item{{
		Geom: [4]float32{100, 100, 128, 32}, Color0: [4]float32{0.2, 0.6, 1.0, 1},
		Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone,
		XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
	}}
	addTestBounds(scDirty)
	// Render 1 clean initial full frame so offscreen target is retained (BufferAge == 1).
	_, _ = r.Render(scDirty, compileTestPlan(r, scDirty, scene.CullCPU, false), gpu.Resources{})
	_ = r.Present()
	scDirty.DirtyRects = []geom.RectF{{X: 100, Y: 100, W: 128, H: 32}}
	planDirty := compileTestPlan(r, scDirty, scene.CullCPU, false)
	dirtyGPU, dirtyCPU := measureSiliconScene(t, r, scDirty, planDirty, gpu.Resources{}, 60, nil)
	allocsDirty := testing.AllocsPerRun(20, func() {
		_, _ = r.Render(scDirty, planDirty, gpu.Resources{})
		_ = r.Present()
	})
	t.Logf("GATE 0.1pct_TinyDirty: GPU_p50=%.2f us (<=15), CPU_p50=%.2f us (<=10), allocs=%.1f", dirtyGPU, dirtyCPU, allocsDirty)
	if !skipPerfGates && dirtyGPU > 15.0 {
		t.Errorf("0.1pct_TinyDirty GPU p50 = %.2f us > 15 us", dirtyGPU)
	}
	if !skipPerfGates && dirtyCPU > 10.0 {
		t.Errorf("0.1pct_TinyDirty CPU p50 = %.2f us > 10 us", dirtyCPU)
	}
	if allocsDirty != 0 {
		t.Errorf("0.1pct_TinyDirty allocated %.1f times, want 0", allocsDirty)
	}

	// 3. 16-Group 21-Blend + ColorFilter (TBDR Memoryless): <= 520 us GPU
	scBlend := makeS4Scene()
	scBlend.Items = scBlend.Items[:300]
	baseCnt := uint32(len(scBlend.Items))
	scBlend.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: baseCnt, LayerOpIdx: -1, DepthBiasPassA: true}}
	for g := range 16 {
		x, y := float32((g%4)*380), float32((g/4)*240)
		idx := uint32(len(scBlend.Items))
		scBlend.Items = append(scBlend.Items, scene.Item{
			Geom: [4]float32{x, y, 360, 220}, Color0: [4]float32{0.8, 0.3, 0.5, 0.72},
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone,
		})
		opIdx := int32(len(scBlend.LayerOps))
		bm := scene.BlendMode(g % int(scene.BlendPlusLighter+1))
		scBlend.LayerOps = append(scBlend.LayerOps,
			scene.LayerOp{Kind: scene.LayerOpPush, SpanIdx: uint32(len(scBlend.Spans)), Blend: bm, Opacity: 0.72, ColorFilter: [4]float32{1.05, 0.05, 0, 1}, Bounds: geom.RectF{X: float64(x), Y: float64(y), W: 360, H: 220}},
			scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: uint32(len(scBlend.Spans) + 1), Blend: bm, Opacity: 0.72, ColorFilter: [4]float32{1.05, 0.05, 0, 1}, Bounds: geom.RectF{X: float64(x), Y: float64(y), W: 360, H: 220}},
		)
		scBlend.Spans = append(scBlend.Spans, scene.SpanDesc{FirstItem: idx, ItemCount: 1, LayerOpIdx: opIdx})
	}
	addTestBounds(scBlend)
	planBlend := compileTestPlan(r, scBlend, scene.CullGPU, false)
	blendGPU, _ := measureSiliconScene(t, r, scBlend, planBlend, gpu.Resources{}, 30, nil)
	t.Logf("GATE 16Group_21Blend_CF: GPU_p50=%.2f us (<=520)", blendGPU)
	if !skipPerfGates && blendGPU > 520.0 {
		t.Errorf("16Group_21Blend_CF GPU p50 = %.2f us > 520 us", blendGPU)
	}

	// 4. 8-Group 256-seg Slug MaskLayer (Alpha/Lum/Inv): <= 1,100 us GPU
	ct := scene.NewCurveTable()
	cid, _, _ := ct.Intern(1, true, func(cb *scene.CurveBuilder) {
		cx, cy, rad := float32(150), float32(120), float32(90)
		for seg := range 64 {
			a0 := float64(seg) * (2 * math.Pi / 64)
			a1 := float64(seg+1) * (2 * math.Pi / 64)
			x0, y0 := cx+rad*float32(math.Cos(a0)), cy+rad*float32(math.Sin(a0))
			x1, y1 := cx+rad*float32(math.Cos(a1)), cy+rad*float32(math.Sin(a1))
			if seg == 0 {
				cb.MoveTo(x0, y0)
			}
			cb.LineTo(x1, y1)
		}
		cb.Close()
	})
	scMask := testScene(W, H, 1)
	scMask.CurveShapes = append([]scene.CurveShapeGPU(nil), ct.Shapes()...)
	scMask.CurveSegs = append([]scene.CurveSegGPU(nil), ct.Segs()...)
	scMask.CurveBands = append([]scene.CurveBandGPU(nil), ct.Bands()...)
	scMask.CurveIndices = append([]uint32(nil), ct.Indices()...)
	scMask.Items = append(scMask.Items, scene.Item{Geom: [4]float32{0, 0, W, H}, Color0: [4]float32{0.08, 0.1, 0.14, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect)})
	scMask.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1, DepthBiasPassA: true}}
	modes := []scene.MaskMode{scene.MaskAlpha, scene.MaskLuminance, scene.MaskInvertedAlpha}
	for g := range 8 {
		mm := modes[g%len(modes)]
		bx, by := float32((g%4)*400), float32((g/4)*300)
		cIdx := uint32(len(scMask.Items))
		scMask.Items = append(scMask.Items, scene.Item{Geom: [4]float32{bx, by, 300, 240}, Color0: [4]float32{0.2, 0.8, 0.4, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone})
		mIdx := uint32(len(scMask.Items))
		scMask.Items = append(scMask.Items, scene.Item{Geom: [4]float32{bx, by, 300, 240}, Color0: [4]float32{1, 1, 1, 1}, Param: [4]float32{math.Float32frombits(uint32(cid)), 0, 0, 0}, Kind: scene.PackItemKind(scene.KindCurve, 0, 0), ClipIdx: scene.ClipNone})
		pSp := uint32(len(scMask.Spans))
		scMask.Spans = append(scMask.Spans, scene.SpanDesc{FirstItem: cIdx, ItemCount: 1}, scene.SpanDesc{FirstItem: mIdx, ItemCount: 1})
		scMask.LayerOps = append(scMask.LayerOps,
			scene.LayerOp{Kind: scene.LayerOpPush, SpanIdx: pSp, Mask: mm, Opacity: 1, Bounds: geom.RectF{X: float64(bx), Y: float64(by), W: 300, H: 240}},
			scene.LayerOp{Kind: scene.LayerOpMaskBegin, SpanIdx: pSp + 1, Mask: mm, Bounds: geom.RectF{X: float64(bx), Y: float64(by), W: 300, H: 240}},
			scene.LayerOp{Kind: scene.LayerOpMaskEnd, SpanIdx: pSp + 2, Mask: mm, Bounds: geom.RectF{X: float64(bx), Y: float64(by), W: 300, H: 240}},
			scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: pSp + 2, Mask: mm, Opacity: 1, Bounds: geom.RectF{X: float64(bx), Y: float64(by), W: 300, H: 240}},
		)
	}
	addTestBounds(scMask)
	planMask := compileTestPlan(r, scMask, scene.CullGPU, false)
	maskGPU, _ := measureSiliconScene(t, r, scMask, planMask, gpu.Resources{}, 30, nil)
	t.Logf("GATE 8Group_Slug_MaskLayer: GPU_p50=%.2f us (<=1100)", maskGPU)
	if !skipPerfGates && maskGPU > 1100.0 {
		t.Errorf("8Group_Slug_MaskLayer GPU p50 = %.2f us > 1100 us", maskGPU)
	}

	// 5. Interleaved K=32 Span Pre-Depth Early-Z (matching Exp F1 N=1,500 layout): <= 370 us GPU
	scK32 := testScene(W, H, 1)
	scK32.GlyphMetrics = []scene.GlyphMetric{{U0: 0, V0: 0, DU: 0.05, DV: 0.05, W: 12, H: 16}}
	rngK32 := rand.New(rand.NewPCG(0xF1F10000, 32))
	scK32.Items = append(scK32.Items, scene.Item{
		Geom: [4]float32{0, 0, W, H}, Color0: [4]float32{0.06, 0.07, 0.09, 1},
		Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
	})
	for s := range 32 {
		base := uint32(len(scK32.Items))
		targetEnd := min((s+1)*(1500/32)+1, 1500)
		if s == 31 {
			targetEnd = 1500
		}
		for len(scK32.Items) < targetEnd {
			cw, ch := 220+rngK32.Float32()*240, 130+rngK32.Float32()*130
			cx, cy := 80+rngK32.Float32()*(float32(W)-cw-160), 80+rngK32.Float32()*(float32(H)-ch-160)
			cIdx := int32(len(scK32.Clips))
			scK32.Clips = append(scK32.Clips, scene.ClipNode{Rect: [4]float32{cx + 8, cy + 8, cw - 16, ch - 16}, Radii: [4]float32{8, 8, 8, 8}, ParentIdx: -1, Flags: uint32(scene.ClipFlagUniform)})
			bIdx := uint32(len(scK32.Brushes))
			if bIdx == 0 {
				scK32.Brushes = append(scK32.Brushes, scene.BrushGPU{})
				bIdx = 1
			}
			scK32.Brushes = append(scK32.Brushes, scene.BrushGPU{
				Kind:   scene.BrushLinearGradient,
				P0:     [2]float32{cx + 8, cy + 8},
				P1:     [2]float32{cx + cw - 8, cy + 38},
				Color0: [4]float32{0.2, 0.5, 0.85, 0.75},
				Color1: [4]float32{0.4, 0.2, 0.7, 0.65},
			})
			scK32.Items = append(scK32.Items,
				scene.Item{Geom: [4]float32{cx, cy + 4, cw, ch}, Color0: [4]float32{0, 0, 0, 0.35}, Param: [4]float32{10, 1, 12, 0}, Kind: scene.PackItemKind(scene.KindShadow, 0, 0), ClipIdx: scene.ClipNone},
				scene.Item{Geom: [4]float32{cx, cy, cw, ch}, Color0: [4]float32{0.18 + rngK32.Float32()*0.14, 0.22 + rngK32.Float32()*0.14, 0.28 + rngK32.Float32()*0.16, 1}, Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone, Extra0: 12, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect)},
				scene.Item{Geom: [4]float32{cx + 8, cy + 8, cw - 16, 30}, Kind: scene.PackItemKind(scene.KindGradient, scene.ParamID(bIdx), 0), ClipIdx: cIdx, Extra0: 8},
			)
			for g := 0; g < 6 && len(scK32.Items) < targetEnd; g++ {
				scK32.Items = append(scK32.Items, scene.Item{
					Geom: [4]float32{cx + 16 + float32(g*14), cy + 48, 12, 16}, Color0: [4]float32{0.9, 0.9, 0.95, 1},
					Param: [4]float32{0, 0, 0.05, 0.05}, Kind: scene.PackItemKind(scene.KindGlyph, 0, 0), ClipIdx: cIdx,
				})
			}
		}
		scK32.Items = scK32.Items[:targetEnd]
		scK32.Spans = append(scK32.Spans, scene.SpanDesc{FirstItem: base, ItemCount: uint32(targetEnd) - base, LayerOpIdx: -1, DepthBiasPassA: true})
	}
	scK32.Spans[0].FirstItem = 0
	scK32.Spans[0].ItemCount++
	addTestBounds(scK32)
	planK32 := compileTestPlan(r, scK32, scene.CullGPU, false)
	k32GPU, _ := measureSiliconScene(t, r, scK32, planK32, gpu.Resources{}, 30, nil)
	scK32NoEZ := *scK32
	scK32NoEZ.Spans = append([]scene.SpanDesc(nil), scK32.Spans...)
	for i := range scK32NoEZ.Spans {
		scK32NoEZ.Spans[i].DepthBiasPassA = false
	}
	k32NoEZGPU, _ := measureSiliconScene(t, r, &scK32NoEZ, compileTestPlan(r, &scK32NoEZ, scene.CullGPU, false), gpu.Resources{}, 30, nil)
	t.Logf("GATE K32_Span_PreDepth_EZ: GPU_p50=%.2f us (<=370), NoEZ_p50=%.2f us", k32GPU, k32NoEZGPU)
	if !skipPerfGates && k32GPU > 370.0 {
		t.Errorf("K32_Span_PreDepth_EZ GPU p50 = %.2f us > 370 us", k32GPU)
	}

	// 6. 4-Card Coalesced LayerEffect (EffectPad = 8 px): <= +25 us net over S4
	scEff := makeS4Scene()
	nBase := uint32(len(scEff.Items))
	scEff.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: nBase, LayerOpIdx: -1, DepthBiasPassA: true}}
	for c := range 4 {
		gx, gy := float32(100+c*560), float32(300)
		first := uint32(len(scEff.Items))
		for k := range 6 {
			scEff.Items = append(scEff.Items, scene.Item{
				Geom: [4]float32{gx + 8 + float32(k*58), gy + 16, 52, 200}, Color0: [4]float32{0.3 + float32(k)*0.1, 0.65, 0.9, 0.85},
				Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone, Extra0: 8,
			})
		}
		spIdx, opIdx := uint32(len(scEff.Spans)), int32(len(scEff.LayerOps))
		scEff.LayerOps = append(scEff.LayerOps,
			scene.LayerOp{Kind: scene.LayerOpPush, SpanIdx: spIdx, EffectPad: 8, Opacity: 0.92, Bounds: geom.RectF{X: float64(gx), Y: float64(gy), W: 380, H: 240}},
			scene.LayerOp{Kind: scene.LayerOpPop, SpanIdx: spIdx + 1, EffectPad: 8, Opacity: 0.92, Bounds: geom.RectF{X: float64(gx), Y: float64(gy), W: 380, H: 240}},
		)
		scEff.Spans = append(scEff.Spans, scene.SpanDesc{FirstItem: first, ItemCount: 6, LayerOpIdx: opIdx})
	}
	addTestBounds(scEff)
	planEff := compileTestPlan(r, scEff, scene.CullGPU, false)
	effGPU, _ := measureSiliconScene(t, r, scEff, planEff, gpu.Resources{}, 30, nil)
	t.Logf("GATE 4Card_LayerEffect: total=%.2f us, net=%.2f us (<=+25 vs S4 %.2f us)", effGPU, effGPU-s4GPU, s4GPU)
	if !skipPerfGates && effGPU-s4GPU > 25.0 {
		t.Errorf("4Card_LayerEffect net = %.2f us > +25 us", effGPU-s4GPU)
	}

	// Logged telemetry: 4-card coalesced ComputeROIBlur (BlurRadius=12, EffectPad=8)
	scBlur := makeS4Scene()
	scBlur.Spans = []scene.SpanDesc{{FirstItem: 0, ItemCount: nBase, LayerOpIdx: -1, DepthBiasPassA: true}}
	for c := range 4 {
		x, y := float32(100+c*480), float32(200)
		scBlur.Items = append(scBlur.Items, scene.Item{
			Geom: [4]float32{x, y, 400, 300}, Color0: [4]float32{1, 1, 1, 0.15},
			Kind: scene.PackItemKind(scene.KindBackdrop, 0, 0), ClipIdx: scene.ClipNone,
		})
		scBlur.LayerOps = append(scBlur.LayerOps, scene.LayerOp{
			Kind: scene.LayerOpEffect, SpanIdx: 1, BlurRadius: 12, EffectPad: 8,
			Bounds: geom.RectF{X: float64(x), Y: float64(y), W: 400, H: 300},
		})
	}
	scBlur.Spans = append(scBlur.Spans, scene.SpanDesc{FirstItem: nBase, ItemCount: 4, LayerOpIdx: -1})
	addTestBounds(scBlur)
	blurGPU, _ := measureSiliconScene(t, r, scBlur, compileTestPlan(r, scBlur, scene.CullGPU, false), gpu.Resources{}, 30, nil)
	t.Logf("INFO 4Card_BackdropBlur(r=12): total=%.2f us, net=%.2f us", blurGPU, blurGPU-s4GPU)

	// 7. StagingRing gpu_scatter_patch (2048 x 96B) & O(1) TransformBuf Pan
	scPatch := testScene(W, H, 1)
	scPatch.SnapGen = 1
	for range 20000 {
		scPatch.Items = append(scPatch.Items, scene.Item{
			Geom: [4]float32{0, 0, 20, 20}, Color0: [4]float32{0.2, 0.4, 0.6, 1},
			Kind: scene.PackItemKind(scene.KindRect, 0, 0), ClipIdx: scene.ClipNone, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
		})
	}
	addTestBounds(scPatch)
	scPatch.Patches = make([]scene.PatchRec, 2048)
	for i := range scPatch.Patches {
		scPatch.Patches[i] = scene.PatchRec{
			Item: scPatch.Items[i*9], Bounds: [4]float32{0, 0, 20, 20},
			Slot: uint32(i * 9), GlyphCount: 1, Flags: uint32(scene.PatchItem | scene.PatchBounds),
		}
	}
	planPatch := compileTestPlan(r, scPatch, scene.CullGPU, false)
	_, _ = r.Render(scPatch, planPatch, gpu.Resources{})
	_ = r.Present()

	// Measure StagingRing copy CPU time + O(1) Pan CPU encode time.
	allocsPan := testing.AllocsPerRun(20, func() {
		scPatch.Patches = scPatch.Patches[:0]
		scPatch.Transforms[0] = scene.TransformGPUFrom2D(scene.TranslateTransform(12, 8), 1, false)
		_, _ = r.Render(scPatch, planPatch, gpu.Resources{})
		_ = r.Present()
	})
	t.Logf("GATE O1_Pan_20k_Allocs=%.1f", allocsPan)
	if allocsPan != 0 {
		t.Errorf("O(1) Pan Render+Present allocated %.1f times, want 0", allocsPan)
	}
	t0 := time.Now()
	const panN = 50
	for i := range panN {
		scPatch.Transforms[0] = scene.TransformGPUFrom2D(scene.TranslateTransform(float32(i), float32(i)), 1, false)
		_, _ = r.Render(scPatch, planPatch, gpu.Resources{})
		msg0(r.curCmd, selCommit)
		r.slots[r.curSlot].cmd, r.curSlot = r.curCmd, (r.curSlot+1)%maxInFlight
		r.curCmd = 0
		r.clearPassDescriptorTextures(false)
		r.finishCmd(r.slots[r.curSlot].cmd)
		r.slots[r.curSlot].cmd = 0
	}
	panCPU := r.LastCPUEncodeUS()
	_ = time.Since(t0)
	r.waitAllInFlight()
	t.Logf("GATE O1_Pan_20k_FullRenderEncodeUS=%.2f us", panCPU)
}

func BenchmarkW1Metal3CPUEncode(b *testing.B) {
	const W, H = 2560, 1600
	r, err := NewOffscreenRenderer(W, H, 1)
	if err != nil {
		b.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	sc := makeS4Scene()
	sc.SnapGen = 1
	plan := compileTestPlan(r, sc, scene.CullGPU, false)
	for range 24 {
		if _, err := r.Render(sc, plan, gpu.Resources{}); err != nil {
			b.Fatalf("warmup Render: %v", err)
		}
		if err := r.Present(); err != nil {
			b.Fatalf("warmup Present: %v", err)
		}
	}
	r.waitAllInFlight()

	var totalEncodeNS int64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, err := r.Render(sc, plan, gpu.Resources{})
		if err != nil {
			b.Fatalf("Render: %v", err)
		}
		if err := r.Present(); err != nil {
			b.Fatalf("Present: %v", err)
		}
		totalEncodeNS += st.EncodeNS
	}
	b.StopTimer()
	b.ReportMetric(float64(totalEncodeNS)/float64(b.N)/1000.0, "encode_us/op")
}

func BenchmarkStagingRing2048Write(b *testing.B) {
	items := make([]scene.Item, 20000)
	bounds := make([]scene.CullBounds, 20000)
	patchSlots := make([]uint32, 2048)
	for i := range patchSlots {
		patchSlots[i] = uint32(i * 9)
	}
	r, err := NewOffscreenRenderer(2560, 1600, 1)
	if err != nil {
		b.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()
	slot := &r.slots[0]
	slot.items.ensure(r.dev.mtlDev, r.resSet, uint64(len(items))*uint64(unsafe.Sizeof(scene.Item{})))
	slot.bounds.ensure(r.dev.mtlDev, r.resSet, uint64(len(bounds))*uint64(unsafe.Sizeof(scene.CullBounds{})))
	dstItems := unsafe.Slice((*scene.Item)(slot.items.ptr), len(items))
	dstBounds := unsafe.Slice((*scene.CullBounds)(slot.bounds.ptr), len(bounds))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, idx := range patchSlots {
			dstItems[idx] = items[idx]
			dstBounds[idx] = bounds[idx]
		}
	}
}
