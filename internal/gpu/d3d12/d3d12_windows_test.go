//go:build windows && (amd64 || arm64)

package d3d12

import (
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/atlas"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

// Compile-time Windows/amd64 & arm64 C++ D3D12 ABI layout proofs.
var (
	_ [656]byte = [unsafe.Sizeof(d3d12GraphicsPipelineStateDesc{})]byte{}
	_ [552]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.InputElementDescs)]byte{}
	_ [568]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.IBStripCutValue)]byte{}
	_ [572]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.PrimitiveTopologyType)]byte{}
	_ [576]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.NumRenderTargets)]byte{}
	_ [580]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.RTVFormats)]byte{}
	_ [612]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.DSVFormat)]byte{}
	_ [616]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.SampleCount)]byte{}
	_ [624]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.NodeMask)]byte{}
	_ [56]byte  = [unsafe.Sizeof(d3d12ComputePipelineStateDesc{})]byte{}
	_ [32]byte  = [unsafe.Sizeof(d3d12ResourceBarrier{})]byte{}
	_ [24]byte  = [unsafe.Sizeof(d3d12RenderPassBeginningAccess{})]byte{}
	_ [56]byte  = [unsafe.Sizeof(d3d12RenderPassEndingAccess{})]byte{}
	_ [88]byte  = [unsafe.Sizeof(d3d12RenderPassRenderTargetDesc{})]byte{}
	_ [168]byte = [unsafe.Sizeof(d3d12RenderPassDepthStencilDesc{})]byte{}
)

func TestWindowsCOMStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(d3d12ResourceDesc{}); got != 56 {
		t.Fatalf("sizeof(d3d12ResourceDesc) = %d, want 56", got)
	}
	if got := unsafe.Sizeof(d3d12ClearValue{}); got != 20 {
		t.Fatalf("sizeof(d3d12ClearValue) = %d, want 20", got)
	}
	if got := unsafe.Sizeof(d3d12SRVDesc{}); got != 40 {
		t.Fatalf("sizeof(d3d12SRVDesc) = %d, want 40", got)
	}
	if got := unsafe.Sizeof(d3d12UAVDesc{}); got != 40 {
		t.Fatalf("sizeof(d3d12UAVDesc) = %d, want 40", got)
	}
	if got := unsafe.Sizeof(d3d12TextureCopyLocation{}); got != 48 {
		t.Fatalf("sizeof(d3d12TextureCopyLocation) = %d, want 48", got)
	}
	if got := unsafe.Sizeof(dxgiSwapChainDesc1{}); got != 48 {
		t.Fatalf("sizeof(dxgiSwapChainDesc1) = %d, want 48", got)
	}
	if got := unsafe.Sizeof(d3d12GraphicsPipelineStateDesc{}); got != 656 {
		t.Fatalf("sizeof(d3d12GraphicsPipelineStateDesc) = %d, want 656", got)
	}
	var pso d3d12GraphicsPipelineStateDesc
	if off := unsafe.Offsetof(pso.InputElementDescs); off != 552 {
		t.Fatalf("offsetof(PSO.InputElementDescs) = %d, want 552", off)
	}
	if off := unsafe.Offsetof(pso.IBStripCutValue); off != 568 {
		t.Fatalf("offsetof(PSO.IBStripCutValue) = %d, want 568", off)
	}
	if off := unsafe.Offsetof(pso.PrimitiveTopologyType); off != 572 {
		t.Fatalf("offsetof(PSO.PrimitiveTopologyType) = %d, want 572", off)
	}
	if off := unsafe.Offsetof(pso.NumRenderTargets); off != 576 {
		t.Fatalf("offsetof(PSO.NumRenderTargets) = %d, want 576", off)
	}
	if off := unsafe.Offsetof(pso.RTVFormats); off != 580 {
		t.Fatalf("offsetof(PSO.RTVFormats) = %d, want 580", off)
	}
	if off := unsafe.Offsetof(pso.DSVFormat); off != 612 {
		t.Fatalf("offsetof(PSO.DSVFormat) = %d, want 612", off)
	}
	if off := unsafe.Offsetof(pso.SampleCount); off != 616 {
		t.Fatalf("offsetof(PSO.SampleCount) = %d, want 616", off)
	}
	if off := unsafe.Offsetof(pso.NodeMask); off != 624 {
		t.Fatalf("offsetof(PSO.NodeMask) = %d, want 624", off)
	}
	if got := unsafe.Sizeof(d3d12ComputePipelineStateDesc{}); got != 56 {
		t.Fatalf("sizeof(d3d12ComputePipelineStateDesc) = %d, want 56", got)
	}
	if got := unsafe.Sizeof(d3d12ResourceBarrier{}); got != 32 {
		t.Fatalf("sizeof(d3d12ResourceBarrier) = %d, want 32", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassBeginningAccess{}); got != 24 {
		t.Fatalf("sizeof(d3d12RenderPassBeginningAccess) = %d, want 24", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassEndingAccess{}); got != 56 {
		t.Fatalf("sizeof(d3d12RenderPassEndingAccess) = %d, want 56", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassRenderTargetDesc{}); got != 88 {
		t.Fatalf("sizeof(d3d12RenderPassRenderTargetDesc) = %d, want 88", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassDepthStencilDesc{}); got != 168 {
		t.Fatalf("sizeof(d3d12RenderPassDepthStencilDesc) = %d, want 168", got)
	}
	if slotSwapSetMaxFrameLatency != 31 || slotSwapGetFrameLatencyWaitableObj != 33 || slotSwapGetCurrentBackBufferIndex != 36 {
		t.Fatalf("unexpected IDXGISwapChain2/3 slots: maxLat=%d waitObj=%d curIdx=%d",
			slotSwapSetMaxFrameLatency, slotSwapGetFrameLatencyWaitableObj, slotSwapGetCurrentBackBufferIndex)
	}
	if d3d12BarrierSyncCopy != 0x200 || d3d12BarrierAccessCopySource != 0x1000 || d3d12BarrierLayoutRenderTarget != 2 || d3d12BarrierLayoutShaderResource != 6 {
		t.Fatalf("unexpected Enhanced Barrier constants")
	}
	if got := unsafe.Sizeof(d3d12RootSigDesc1{}); got != 40 {
		t.Fatalf("sizeof(d3d12RootSigDesc1) = %d, want 40", got)
	}
	if got := unsafe.Sizeof(d3d12IndirectArgDesc{}); got != 16 {
		t.Fatalf("sizeof(d3d12IndirectArgDesc) = %d, want 16", got)
	}
	if got := unsafe.Sizeof(d3d12CommandSignatureDesc{}); got != 24 {
		t.Fatalf("sizeof(d3d12CommandSignatureDesc) = %d, want 24", got)
	}
}

func TestDescPoolStaticExhaustionReturnsInvalidSentinel(t *testing.T) {
	p := &descPool{staticStart: 128, staticEnd: 130, staticNext: 128}
	if a := p.allocStatic(); a != 128 {
		t.Fatalf("first alloc = %d, want 128", a)
	}
	if b := p.allocStatic(); b != 129 {
		t.Fatalf("second alloc = %d, want 129", b)
	}
	if c := p.allocStatic(); c != invalidDescIdx {
		t.Fatalf("exhausted alloc = %d, want invalidDescIdx (%d)", c, invalidDescIdx)
	}
	// Freeing invalidDescIdx or out-of-range indices must be a no-op.
	p.freeStatic(invalidDescIdx)
	p.freeStatic(0)
	if c := p.allocStatic(); c != invalidDescIdx {
		t.Fatalf("alloc after invalid free = %d, want invalidDescIdx", c)
	}
	p.freeStatic(128)
	if a := p.allocStatic(); a != 128 {
		t.Fatalf("realloc after free(128) = %d, want 128", a)
	}
}

func dumpD3D12InfoQueue(t *testing.T, dev uintptr) int {
	t.Helper()
	if dev == 0 {
		return 0
	}
	iidIQ := parseGUID("0742a90b-c387-483f-b946-30a7e4e61458")
	iq := queryCOM(dev, &iidIQ)
	if iq == 0 {
		return 0
	}
	defer releaseCOM(iq)
	// ID3D12InfoQueue vtable: 4=ClearStoredMessages, 5=GetMessage, 8=GetNumStoredMessages
	n := uint64(com1(iq, 8))
	errs := 0
	for i := uint64(0); i < n && i < 64; i++ {
		var sz uintptr
		_ = com4(iq, 5, uintptr(i), 0, uintptr(unsafe.Pointer(&sz)))
		if sz == 0 {
			continue
		}
		buf := make([]byte, sz)
		if !failed(com4(iq, 5, uintptr(i), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))) && sz > 32 {
			sev := *(*uint32)(unsafe.Pointer(&buf[4]))
			pDesc := *(*uintptr)(unsafe.Pointer(&buf[16]))
			dLen := *(*uintptr)(unsafe.Pointer(&buf[24]))
			if pDesc != 0 && dLen > 0 && dLen < 4096 {
				msg := string(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&pDesc))), dLen))
				t.Logf("D3D12_DEBUG[%d] sev=%d: %s", i, sev, msg)
				if sev <= 1 { // CORRUPTION or ERROR
					errs++
				}
			}
		}
	}
	com1(iq, 4) // ClearStoredMessages
	return errs
}

func TestD3D12OffscreenRenderAndReadback(t *testing.T) {
	dev, err := SharedDevice()
	if err != nil {
		t.Fatalf("SharedDevice failed: %v", err)
	}
	defer func() {
		if errs := dumpD3D12InfoQueue(t, dev.dev); errs > 0 {
			t.Errorf("D3D12 debug layer reported %d error(s)", errs)
		}
	}()

	r, err := NewOffscreenRenderer(128, 128, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer failed: %v", err)
	}
	defer r.Destroy()

	// Verify custom SM 5.1 material compilation via inbox d3dcompiler_47.dll.
	matReg := gpu.NewMaterialRegistry()
	matH, ok := matReg.Register(gpu.MaterialDesc{
		Name:           "test_solid",
		BlendMode:      gpu.MaterialBlendPremul,
		PortableSource: "return vec4(0.0, 0.0, 1.0, 1.0);",
	})
	if !ok {
		t.Fatal("MaterialRegistry.Register failed")
	}
	matEntry, ok := matReg.Get(matH.ID)
	if !ok {
		t.Fatal("MaterialRegistry.Get failed")
	}
	if pso, perr := dev.customPipeline(matEntry, dxgiFormatR8G8B8A8Unorm, false); perr != nil || pso == 0 {
		t.Fatalf("customPipeline(SM 5.1) failed: pso=%#x err=%v", pso, perr)
	}

	// Verify rects + rounded alpha + custom shader under both CPU & GPU cull.
	for _, cull := range []scene.CullMode{scene.CullCPU, scene.CullGPU} {
		sc := &scene.GPUScene{
			Scale:         1,
			LayoutWidth:   128,
			LayoutHeight:  128,
			ClearColor:    [4]float32{0.1, 0.2, 0.3, 1.0},
			FullPoolDirty: true,
			Transforms:    []scene.TransformGPU{scene.TransformGPUFrom2D(geom.Identity(), 1, false)},
			Items: []scene.Item{
				{
					Geom:    [4]float32{16, 16, 64, 64},
					Color0:  [4]float32{1.0, 0.0, 0.0, 1.0},
					Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
					ClipIdx: -1,
					XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
				},
				{
					Geom:    [4]float32{48, 48, 48, 48},
					Color0:  [4]float32{0.0, 0.5, 0.0, 0.5},
					Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
					ClipIdx: -1,
					Extra0:  8,
					XFFlags: scene.PackXFFlags(0, 0),
				},
				{
					Geom:    [4]float32{80, 16, 32, 32},
					Color0:  [4]float32{1.0, 1.0, 1.0, 1.0},
					Kind:    scene.PackItemKind(scene.KindCustom, 0, 0),
					ClipIdx: -1,
					XFFlags: scene.PackXFFlags(0, 0),
				},
			},
			Bounds: []scene.CullBounds{
				{LX0: 16, LY0: 16, LX1: 80, LY1: 80, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect), GlyphCount: 1},
				{LX0: 48, LY0: 48, LX1: 96, LY1: 96, XFFlags: scene.PackXFFlags(0, 0), GlyphCount: 1},
				{LX0: 80, LY0: 16, LX1: 112, LY1: 48, XFFlags: scene.PackXFFlags(0, 0), PSOBucket: scene.PackCustomRef(matH.ID, 0), GlyphCount: 1},
			},
		}
		var comp gpu.RDGCompiler
		var plan gpu.RDGPlan
		comp.Compile(sc, r.Caps(), cull, geom.RectF{W: 128, H: 128}, &plan)
		if _, err := r.Render(sc, &plan, gpu.Resources{Materials: matReg}); err != nil {
			t.Fatalf("cull=%v Render failed: %v", cull, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("cull=%v Present failed: %v", cull, err)
		}
		buf := make([]byte, 128*128*4)
		stride, w, h, ok := r.Readback(buf)
		if !ok || w != 128 || h != 128 {
			t.Fatalf("cull=%v Readback failed: ok=%v %dx%d", cull, ok, w, h)
		}
		px := func(x, y int) [4]byte {
			o := y*stride + x*4
			return [4]byte{buf[o], buf[o+1], buf[o+2], buf[o+3]}
		}
		bg := px(4, 4)
		red := px(32, 32)
		ov := px(64, 64)
		blue := px(96, 32)
		t.Logf("cull=%v bg=%v red=%v overlap=%v customBlue=%v", cull, bg, red, ov, blue)
		if bg[0] < 20 || bg[0] > 32 || bg[1] < 45 || bg[1] > 58 || bg[2] < 70 || bg[2] > 84 || bg[3] != 255 {
			t.Fatalf("cull=%v bg pixel = %v, want ~(26,51,77,255)", cull, bg)
		}
		if red[0] < 250 || red[1] > 5 || red[2] > 5 || red[3] != 255 {
			t.Fatalf("cull=%v red rect pixel = %v, want (255,0,0,255)", cull, red)
		}
		if ov[0] < 120 || ov[0] > 136 || ov[1] < 120 || ov[1] > 136 || ov[2] > 5 || ov[3] != 255 {
			t.Fatalf("cull=%v overlap pixel = %v, want ~(128,128,0,255)", cull, ov)
		}
		if blue[0] > 5 || blue[1] > 5 || blue[2] < 250 || blue[3] != 255 {
			t.Fatalf("cull=%v custom shader pixel = %v, want (0,0,255,255)", cull, blue)
		}
	}
}

func TestD3D12GlyphBackdropAndScratchLayer(t *testing.T) {
	dev, err := SharedDevice()
	if err != nil {
		t.Fatalf("SharedDevice failed: %v", err)
	}
	defer func() {
		if errs := dumpD3D12InfoQueue(t, dev.dev); errs > 0 {
			t.Errorf("D3D12 debug layer reported %d error(s)", errs)
		}
	}()

	r, err := NewOffscreenRenderer(128, 128, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer failed: %v", err)
	}
	defer r.Destroy()

	// Build a 1-channel mask atlas with a solid 16x16 white coverage block.
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 128, MaxPageSize: 128, MaxPages: 2})
	block := make([]byte, 16*16)
	for i := range block {
		block[i] = 255
	}
	slot, ok := maskAtlas.Alloc(16, 16, 1)
	if !ok {
		t.Fatal("maskAtlas.Alloc failed")
	}
	maskAtlas.Put(slot, block, 16)
	u0 := float32(slot.X) / 128
	v0 := float32(slot.Y) / 128
	u1 := float32(slot.X+slot.W) / 128
	v1 := float32(slot.Y+slot.H) / 128

	// Scene:
	// - Span 0: black/white stripes across y=[0..64], plus black bottom half y=[64..128]
	// - Span 1 (LayerOpBackdrop): blur over x=[16..80], y=[8..56]
	// - Span 2 (LayerOpBegin + LayerOpEnd opacity=0.5): red rect at x=[80..120], y=[72..112]
	// - Span 3: KindGlyph using maskAtlas at x=[16..32], y=[80..96] in bright green
	sc := &scene.GPUScene{
		Scale:         1,
		LayoutWidth:   128,
		LayoutHeight:  128,
		ClearColor:    [4]float32{0, 0, 0, 1},
		FullPoolDirty: true,
		Transforms:    []scene.TransformGPU{scene.TransformGPUFrom2D(geom.Identity(), 1, false)},
	}
	for x := 0; x < 96; x += 4 {
		c := float32(0)
		if (x/4)%2 == 0 {
			c = 1
		}
		sc.Items = append(sc.Items, scene.Item{
			Geom:    [4]float32{float32(x), 0, 4, 64},
			Color0:  [4]float32{c, c, c, 1},
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			ClipIdx: scene.ClipNone,
		})
		sc.Bounds = append(sc.Bounds, scene.CullBounds{
			LX0: float32(x), LY0: 0, LX1: float32(x + 4), LY1: 64, GlyphCount: 1,
		})
	}
	bgCount := uint32(len(sc.Items))
	// Backdrop item (span 1)
	sc.Items = append(sc.Items, scene.Item{
		Geom:    [4]float32{16, 8, 64, 48},
		Color0:  [4]float32{0, 0, 0, 0},
		Param:   [4]float32{8, 0, 0, 0},
		Kind:    scene.PackItemKind(scene.KindBackdrop, 0, 0),
		ClipIdx: scene.ClipNone,
	})
	sc.Bounds = append(sc.Bounds, scene.CullBounds{LX0: 16, LY0: 8, LX1: 80, LY1: 56, GlyphCount: 1})
	// Scratch layer red rect (span 2)
	sc.Items = append(sc.Items, scene.Item{
		Geom:    [4]float32{80, 72, 40, 40},
		Color0:  [4]float32{1, 0, 0, 1},
		Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
		ClipIdx: scene.ClipNone,
	})
	sc.Bounds = append(sc.Bounds, scene.CullBounds{LX0: 80, LY0: 72, LX1: 120, LY1: 112, GlyphCount: 1})
	// Glyph item (span 3)
	sc.Items = append(sc.Items, scene.Item{
		Geom:    [4]float32{16, 80, 16, 16},
		Color0:  [4]float32{0, 1, 0, 1},
		Param:   [4]float32{u0, v0, u1, v1},
		Kind:    scene.PackItemKind(scene.KindGlyph, scene.ParamID(slot.Page), uint8(scene.AtlasMask)),
		ClipIdx: scene.ClipNone,
	})
	sc.Bounds = append(sc.Bounds, scene.CullBounds{LX0: 16, LY0: 80, LX1: 32, LY1: 96, GlyphCount: 1})

	sc.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: bgCount},
		{FirstItem: bgCount, ItemCount: 1},
		{FirstItem: bgCount + 1, ItemCount: 1},
		{FirstItem: bgCount + 2, ItemCount: 1},
	}
	sc.LayerOps = []scene.LayerOp{
		{Kind: scene.LayerOpBackdrop, SpanIdx: 1, EffectPad: 12, BlurRadius: 8, Bounds: geom.RectF{X: 16, Y: 8, W: 64, H: 48}},
		{Kind: scene.LayerOpPush, SpanIdx: 2, Opacity: 0.5, Bounds: geom.RectF{X: 80, Y: 72, W: 40, H: 40}},
		{Kind: scene.LayerOpPop, SpanIdx: 3},
	}

	var comp gpu.RDGCompiler
	var plan gpu.RDGPlan
	comp.Compile(sc, r.Caps(), scene.CullGPU, geom.RectF{W: 128, H: 128}, &plan)
	if _, err := r.Render(sc, &plan, gpu.Resources{MaskAtlas: maskAtlas}); err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	buf := make([]byte, 128*128*4)
	stride, w, h, ok := r.Readback(buf)
	if !ok || w != 128 || h != 128 {
		t.Fatalf("Readback failed: ok=%v %dx%d", ok, w, h)
	}
	px := func(x, y int) [4]byte {
		o := y*stride + x*4
		return [4]byte{buf[o], buf[o+1], buf[o+2], buf[o+3]}
	}
	blurW := px(42, 32)
	blurB := px(46, 32)
	scratch := px(100, 92)
	glyph := px(24, 88)
	t.Logf("blurW=%v blurB=%v scratchRed50=%v glyphGreen=%v", blurW, blurB, scratch, glyph)
	diff := int(blurW[0]) - int(blurB[0])
	if diff < 0 {
		diff = -diff
	}
	if blurW[0] < 60 || blurW[0] > 200 || diff > 40 {
		t.Fatalf("backdrop blur did not blur stripes: blurW=%v blurB=%v", blurW, blurB)
	}
	if scratch[0] < 110 || scratch[0] > 145 || scratch[1] > 5 || scratch[2] > 5 {
		t.Fatalf("scratch layer 50%% red = %v, want ~(128,0,0,255)", scratch)
	}
	if glyph[0] > 5 || glyph[1] < 245 || glyph[2] > 5 || glyph[3] != 255 {
		t.Fatalf("glyph green = %v, want (0,255,0,255)", glyph)
	}
}
