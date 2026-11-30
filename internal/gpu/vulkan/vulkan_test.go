//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"bytes"
	"image"
	"sync"
	"testing"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

func buildParityScene(w, h int) (*scene.Scene, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	imgs := gpu.NewImageCache(1 << 20)

	gSlot, _ := maskAtlas.Alloc(6, 6, 1)
	gPix := make([]byte, 36)
	for i := range gPix {
		gPix[i] = 255
	}
	maskAtlas.Put(gSlot, gPix, 6)

	cSlot, _ := colorAtlas.Alloc(4, 4, 1)
	cPix := make([]byte, 4*4*4)
	for i := 0; i < len(cPix); i += 4 {
		cPix[i+1] = 200
		cPix[i+3] = 255
	}
	colorAtlas.Put(cSlot, cPix, 16)

	subSlot, _ := colorAtlas.Alloc(4, 4, 1)
	subPix := make([]byte, 4*4*4)
	for i := 0; i < len(subPix); i += 4 {
		subPix[i+0] = 255
		subPix[i+1] = 180
		subPix[i+2] = 90
		subPix[i+3] = 255
	}
	colorAtlas.Put(subSlot, subPix, 16)

	mSlot, _ := shapeAtlas.Alloc(4, 4, 1)
	mPix := make([]byte, 16)
	for i := range mPix {
		mPix[i] = 200
	}
	shapeAtlas.Put(mSlot, mPix, 4)

	imgPix := make([]byte, 4*4*4)
	for i := 0; i < len(imgPix); i += 4 {
		imgPix[i+0] = 240
		imgPix[i+1] = 120
		imgPix[i+2] = 20
		imgPix[i+3] = 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, imgPix)

	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.5}})
	pBorder, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.9, 1}})

	sc.Layers().Set(0, scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	subLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.IdentityTransform(),
		ClipBounds: platform.RectF{X: 8, Y: 8, W: float64(w - 16), H: float64(h - 16)},
		ClipRadii:  [4]float32{8, 8, 8, 8},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, float32(w), float32(h), [4]float32{}, 0, scene.PackRGBA8(24, 28, 36, 255)),
		scene.ShadowPrimitive(0, 14, 14, 40, 24, [4]float32{6, 6, 6, 6}, 6, 1, pShadow),
		scene.InlineRectPrimitive(0, 14, 14, 40, 24, [4]float32{6, 6, 6, 6}, 2, scene.PackRGBA8(60, 130, 220, 255)),
	})

	rectWithBorder := scene.RectPrimitive(subLayer, 20, 20, 10, 10, [4]float32{2, 2, 2, 2}, 1, pShadow, pBorder)
	glyph := scene.GlyphPrimitive(subLayer, scene.AtlasMask, uint16(gSlot.Page), 32, 20, 6, 6, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk)
	emoji := scene.GlyphPrimitive(subLayer, scene.AtlasColor, uint16(cSlot.Page), 40, 20, 4, 4, float32(cSlot.X), float32(cSlot.Y), float32(cSlot.W), float32(cSlot.H), scene.PrimFlagColored, 0)
	subGlyph := scene.GlyphPrimitive(subLayer, scene.AtlasColor, uint16(subSlot.Page), 46, 20, 4, 4, float32(subSlot.X), float32(subSlot.Y), float32(subSlot.W), float32(subSlot.H), scene.PrimFlagSubpixel, pInk)
	imgPrim := scene.ImagePrimitive(subLayer, 1, 20, 34, 8, 8, 0, 0, 1, 1, 2, 0)
	clipMaskPrim := scene.Primitive{
		Kind:      scene.PrimClipMask,
		AtlasKind: scene.AtlasShape,
		Flags:     0,
		LayerID:   subLayer,
		AuxID:     uint16(mSlot.Page),
		Bounds:    [4]float32{34, 34, 8, 8},
		UVOrRadii: [4]float32{float32(mSlot.X), float32(mSlot.Y), float32(mSlot.W), float32(mSlot.H)},
	}
	sc.AllocChunk(subLayer, 1, []scene.Primitive{rectWithBorder, glyph, emoji, subGlyph, imgPrim, clipMaskPrim})

	return sc, gpu.Resources{
		MaskAtlas:  maskAtlas,
		ShapeAtlas: shapeAtlas,
		ColorAtlas: colorAtlas,
		Images:     imgs,
	}
}

func requireVulkanDevice(t *testing.T, validation bool) *Device {
	t.Helper()
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: validation})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	return dev
}

func TestVulkanOffscreenVsSoftwareParity(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	sc, res := buildParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)

	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()
	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	if _, err := sw.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	if _, err := vk.Render(plan, res); err != nil {
		t.Fatal(err)
	}

	swPix := make([]byte, w*h*4)
	vkPix := make([]byte, w*h*4)
	if _, _, _, ok := sw.Readback(swPix); !ok {
		t.Fatal("software readback failed")
	}
	if _, _, _, ok := vk.Readback(vkPix); !ok {
		t.Fatal("vulkan readback failed")
	}

	maxDelta := 0
	mismatches := 0
	for i := 0; i < len(swPix); i++ {
		d := int(swPix[i]) - int(vkPix[i])
		if d < 0 {
			d = -d
		}
		if d > maxDelta {
			maxDelta = d
		}
		if d > 2 {
			mismatches++
			if mismatches <= 5 {
				px := (i / 4) % w
				py := (i / 4) / w
				ch := i % 4
				t.Logf("pixel (%d,%d) ch %d delta=%d: sw=%d vk=%d", px, py, ch, d, swPix[i], vkPix[i])
			}
		}
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d", errs)
	}
	if mismatches > 0 {
		t.Fatalf("Vulkan offscreen vs software parity failed: %d channel mismatches > 2 (maxDelta=%d)", mismatches, maxDelta)
	}
	t.Logf("Vulkan vs software parity verified: %dx%d pixels, maxDelta=%d/255, validationErrors=0", w, h, maxDelta)
}

func TestVulkanBackdropBlurB5AndStencilClip(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	rotLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.Transform2D{0.96, 0.28, -0.28, 0.96, 20, 4},
		ClipBounds: platform.RectF{X: 0, Y: 0, W: 36, H: 36},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect, // triggers ClipStencil
	})

	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.8, 0.9, 1.0, 0.35}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(16, 24, 48, 255)),
		scene.InlineRectPrimitive(0, 8, 8, 20, 48, [4]float32{}, 0, scene.PackRGBA8(240, 60, 80, 255)),
	})
	sc.AllocChunk(rotLayer, 1, []scene.Primitive{
		scene.InlineRectPrimitive(rotLayer, 2, 2, 16, 16, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(40, 220, 120, 255)),
	})
	blurPrim := scene.BackdropBlurPrimitive(0, 12, 16, 40, 32, [4]float32{6, 6, 6, 6}, 10)
	blurPrim.ParamID = pTint
	sc.AllocChunk(0, 2, []scene.Primitive{blurPrim})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	stats, err := vk.Render(plan, gpu.Resources{})
	if err != nil {
		t.Fatalf("Vulkan Render failed: %v", err)
	}
	if stats.BlurPasses != 1 {
		t.Fatalf("expected 1 B5 blur pass, got %+v", stats)
	}

	pix := make([]byte, w*h*4)
	if _, _, _, ok := vk.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d", errs)
	}
	off := (32*w + 32) * 4
	if pix[off] <= 16 || pix[off+3] != 255 {
		t.Fatalf("expected frosted blurred pixel at (32,32), got %v", pix[off:off+4])
	}
}

func TestVulkanPartialDamageEquivalence(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	sc, res := buildParityScene(w, h)
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)

	rPartial, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rPartial.Destroy()
	if _, err := rPartial.Render(plan1, res); err != nil {
		t.Fatal(err)
	}
	if err := rPartial.Present(); err != nil {
		t.Fatal(err)
	}

	sc.AllocChunk(0, 2, []scene.Primitive{
		scene.InlineRectPrimitive(0, 48, 46, 12, 12, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(220, 40, 60, 255)),
	})
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if plan2.FullDamage || len(plan2.DamageRects) == 0 {
		t.Fatalf("expected incremental partial damage, got FullDamage=%v", plan2.FullDamage)
	}
	if _, err := rPartial.Render(plan2, res); err != nil {
		t.Fatal(err)
	}

	rFull, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rFull.Destroy()
	planFull := *plan2
	planFull.FullDamage = true
	if _, err := rFull.Render(&planFull, res); err != nil {
		t.Fatal(err)
	}

	pixPartial := make([]byte, w*h*4)
	pixFull := make([]byte, w*h*4)
	rPartial.Readback(pixPartial)
	rFull.Readback(pixFull)

	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d", errs)
	}
	if !bytes.Equal(pixPartial, pixFull) {
		for i := 0; i < len(pixPartial); i += 4 {
			if !bytes.Equal(pixPartial[i:i+4], pixFull[i:i+4]) {
				px := (i / 4) % w
				py := (i / 4) / w
				t.Fatalf("Vulkan partial vs full mismatch at (%d,%d): partial=%v full=%v", px, py, pixPartial[i:i+4], pixFull[i:i+4])
			}
		}
	}
}

func TestVulkanResidencyAndResizeRecovery(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	sc, res := buildParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := vk.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	golden := make([]byte, w*h*4)
	vk.Readback(golden)

	vk.SetResidency(platform.ResidencyTier1A)
	vk.SetResidency(platform.ResidencyTier1B)
	vk.SetResidency(platform.ResidencyHidden)
	vk.SetResidency(platform.ResidencyLowMemory)
	vk.SetResidency(platform.ResidencyActive)

	planRecover := *plan
	planRecover.FullDamage = true
	if _, err := vk.Render(&planRecover, res); err != nil {
		t.Fatal(err)
	}
	recovered := make([]byte, w*h*4)
	vk.Readback(recovered)

	if !bytes.Equal(golden, recovered) {
		t.Fatal("Vulkan render output mismatch after LowMemory -> Active residency cycle")
	}

	// Verify resize cycle cleans old images/views without validation errors.
	vk.Resize(96, 80, 1)
	planResized := sc.Compile(image.Rect(0, 0, 96, 80), 1, 0)
	if _, err := vk.Render(planResized, res); err != nil {
		t.Fatal(err)
	}
	if err := vk.Present(); err != nil {
		t.Fatal(err)
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d", errs)
	}
}

func TestVulkanSteadyFrameZeroAllocs(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, false)
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	sc, res := buildParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	for range maxInFlight {
		if _, err := vk.Render(plan, res); err != nil {
			t.Fatal(err)
		}
		_ = vk.Present()
	}

	planSteady := *plan
	planSteady.FullDamage = false
	planSteady.BufferAge = 1
	planSteady.DamageRects = []image.Rectangle{image.Rect(8, 8, 48, 48)}
	planSteady.LayersDirty = false
	planSteady.SlabDirty = nil
	planSteady.ParamDirty = nil

	allocs := testing.AllocsPerRun(15, func() {
		_, _ = vk.Render(&planSteady, res)
		_ = vk.Present()
	})
	if !raceDetectorEnabled && allocs != 0 {
		t.Fatalf("steady Vulkan Render+Present allocated %.1f times/run (want 0)", allocs)
	}
}

func TestVulkanConcurrentRenderersSharedDevice(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := SharedDevice()
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 64, 64

	var wg sync.WaitGroup
	for g := range 2 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			r, err := NewOffscreenRenderer(dev, w, h, 1)
			if err != nil {
				t.Errorf("worker %d NewOffscreenRenderer: %v", worker, err)
				return
			}
			defer r.Destroy()

			sc, res := buildParityScene(w, h)
			plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
			buf := make([]byte, w*h*4)
			for range 6 {
				if _, err := r.Render(plan, res); err != nil {
					t.Errorf("worker %d Render: %v", worker, err)
					return
				}
				if _, _, _, ok := r.Readback(buf); !ok {
					t.Errorf("worker %d Readback failed", worker)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestVulkanStagingGrowthDescReuseAndLazyStencil(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	// Verify lazy stencilTex is not allocated for frames without ClipStencil.
	scNoStencil := scene.NewScene(nil)
	scNoStencil.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	scNoStencil.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
	})
	if _, err := vk.Render(scNoStencil.Compile(image.Rect(0, 0, w, h), 1, 0), gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if err := vk.Present(); err != nil {
		t.Fatal(err)
	}
	if vk.stencilTex.img != 0 {
		t.Fatalf("expected lazy stencilTex to remain unallocated without ClipStencil")
	}

	// Verify mid-frame staging growth (>64 KiB across multiple uploads) without UAF.
	pa := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 256, MaxPageSize: 256, MaxPages: 4})
	slotA, _ := pa.Alloc(64, 64, 1)
	slotB, _ := pa.Alloc(200, 200, 1)
	pa.Put(slotA, make([]byte, 64*64*4), 64*4)
	pa.Put(slotB, make([]byte, 200*200*4), 200*4)

	// Verify ClipStencil + ShaderShadow + ShaderRect coalescing.
	scStencil := scene.NewScene(nil)
	scStencil.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	rotLayer, _ := scStencil.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.Transform2D{0.98, 0.20, -0.20, 0.98, 12, 6},
		ClipBounds: platform.RectF{X: 0, Y: 0, W: 40, H: 40},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
	})
	pShadow, _ := scStencil.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.5}})
	scStencil.AllocChunk(rotLayer, 0, []scene.Primitive{
		scene.ShadowPrimitive(rotLayer, 4, 4, 24, 24, [4]float32{4, 4, 4, 4}, 6, 1, pShadow),
		scene.InlineRectPrimitive(rotLayer, 4, 4, 24, 24, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(80, 160, 240, 255)),
	})
	planStencil := scStencil.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := vk.Render(planStencil, gpu.Resources{ColorAtlas: pa}); err != nil {
		t.Fatal(err)
	}
	if err := vk.Present(); err != nil {
		t.Fatal(err)
	}
	if vk.stencilTex.img == 0 {
		t.Fatalf("expected stencilTex to be lazily allocated on ClipStencil frame")
	}

	// Verify deferred-per-slot descriptor reuse across multiple offscreen Resizes:
	// Resize waits for idle, drains prior slot's deferredDescSets into freeDescSets,
	// retires oldDS to deferredDescSets[activeSlot], and pops from freeDescSets.
	for i := range 5 {
		vk.Resize(w+i*8, h+i*8, 1)
	}
	if len(vk.store.freeDescSets) != 0 {
		t.Fatalf("expected freeDescSets to be drained/reused across Resizes, got %d", len(vk.store.freeDescSets))
	}
	slot := vk.store.activeSlot % maxInFlight
	if len(vk.store.deferredDescSets[slot]) != 1 {
		t.Fatalf("expected 1 deferred descriptor set in slot %d, got %d", slot, len(vk.store.deferredDescSets[slot]))
	}
	if len(vk.store.descPools) != 1 {
		t.Fatalf("expected 1 descriptor pool (reusing sets), got %d", len(vk.store.descPools))
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanPoolGrowthImageSuballocEvictionAndStencilWrap(t *testing.T) {
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	// 1. Verify vkImageMemPool suballocates <=4 MiB textures into 16 MiB blocks
	// and falls back to dedicated vkAllocateMemory for >4 MiB textures.
	var cs callScratch
	t1, ok := dev.createTexture2D(&cs, 256, 256, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok || !t1.poolAlloc.pooled {
		t.Fatalf("expected 256x256 texture to suballocate from vkImageMemPool, ok=%v pooled=%v", ok, t1.poolAlloc.pooled)
	}
	t2, ok := dev.createTexture2D(&cs, 256, 256, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok || !t2.poolAlloc.pooled || t2.mem != t1.mem || t2.poolAlloc.offset == t1.poolAlloc.offset {
		t.Fatalf("expected second small texture to share pool block at distinct offset")
	}
	tBig, ok := dev.createTexture2D(&cs, 1500, 1500, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok || tBig.poolAlloc.pooled {
		t.Fatalf("expected >4 MiB texture to fall back to dedicated allocation, ok=%v pooled=%v", ok, tBig.poolAlloc.pooled)
	}
	dev.destroyTexture(&cs, &t1)
	dev.destroyTexture(&cs, &t2)
	dev.destroyTexture(&cs, &tBig)

	// 2. Verify descriptor pool grows past 512 sets without hard-capping.
	store, err := newVKUploadStore(dev)
	if err != nil {
		t.Fatalf("newVKUploadStore: %v", err)
	}
	defer store.destroy()

	dummyTex, ok := dev.createTexture2D(&cs, 16, 16, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit)
	if !ok {
		t.Fatal("dummy texture failed")
	}
	defer dev.destroyTexture(&cs, &dummyTex)

	allocated := make([]vkDescriptorSet, 0, 560)
	for range 560 {
		ds := store.allocTexDescriptor(dummyTex.view)
		if ds == 0 {
			t.Fatalf("allocTexDescriptor failed at %d (pool growth failed)", len(allocated))
		}
		allocated = append(allocated, ds)
	}
	if len(store.descPools) < 2 {
		t.Fatalf("expected descPools to grow >= 2 for 560 sets, got %d", len(store.descPools))
	}
	for _, ds := range allocated {
		store.freeTexDescriptor(ds)
	}
	store.gcSlot(store.activeSlot)
	if len(store.freeDescSets) != 560 {
		t.Fatalf("expected 560 recycled descriptors in freeDescSets after gcSlot, got %d", len(store.freeDescSets))
	}

	// 3. Verify ImageCache eviction sweep via EvictEpoch() + Has() and monotonic stencilRef > 255 wrap.
	const w, h = 64, 64
	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	imgs := gpu.NewImageCache(1 << 20)
	pix := make([]byte, 4*4*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i+0] = 200
		pix[i+3] = 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, pix)
	imgs.Put(2, 4, 4, 16, gpu.FormatRGBA8Premul, pix)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.ImagePrimitive(0, 1, 0, 0, 8, 8, 0, 0, 1, 1, 0, 0),
		scene.ImagePrimitive(0, 2, 10, 0, 8, 8, 0, 0, 1, 1, 0, 0),
	})
	if _, err := vk.Render(sc.Compile(image.Rect(0, 0, w, h), 1, 0), gpu.Resources{Images: imgs}); err != nil {
		t.Fatal(err)
	}
	if err := vk.Present(); err != nil {
		t.Fatal(err)
	}
	if len(vk.store.images) != 2 {
		t.Fatalf("expected 2 cached GPU images, got %d", len(vk.store.images))
	}

	imgs.Delete(2)
	sc2 := scene.NewScene(nil)
	sc2.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	// Add >256 distinct ClipStencil layers + backdrop blur to exercise stencilRef wrap & post-blur Clear.
	for i := range 260 {
		l, _ := sc2.Layers().Alloc(scene.LayerDesc{
			Parent:     0,
			Transform:  scene.Transform2D{0.99, 0.1, -0.1, 0.99, float32(i % 16), float32(i % 16)},
			ClipBounds: platform.RectF{X: 0, Y: 0, W: 16, H: 16},
			Opacity:    1,
			Flags:      scene.LayerVisible | scene.LayerClipRect,
		})
		sc2.AllocChunk(l, int32(i), []scene.Primitive{
			scene.InlineRectPrimitive(l, 2, 2, 8, 8, [4]float32{}, 0, scene.PackRGBA8(50, 120, 200, 255)),
		})
		if i == 100 {
			sc2.AllocChunk(0, 500, []scene.Primitive{
				scene.BackdropBlurPrimitive(0, 8, 8, 24, 24, [4]float32{4, 4, 4, 4}, 6),
			})
		}
	}
	if _, err := vk.Render(sc2.Compile(image.Rect(0, 0, w, h), 1, 0), gpu.Resources{Images: imgs}); err != nil {
		t.Fatal(err)
	}
	if err := vk.Present(); err != nil {
		t.Fatal(err)
	}
	if _, exists := vk.store.images[2]; exists {
		t.Fatalf("expected evicted image ID 2 to be swept from GPU cache")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}
