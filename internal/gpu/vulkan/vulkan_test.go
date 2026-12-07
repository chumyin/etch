//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"bytes"
	"errors"
	"image"
	"math"
	"sync"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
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
		ClipBounds: driver.RectF{X: 8, Y: 8, W: float64(w - 16), H: float64(h - 16)},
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
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 36, H: 36},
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

	vk.SetResidency(driver.ResidencyTier1A)
	vk.SetResidency(driver.ResidencyTier1B)
	vk.SetResidency(driver.ResidencyHidden)
	vk.SetResidency(driver.ResidencyLowMemory)
	vk.SetResidency(driver.ResidencyActive)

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
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 40, H: 40},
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
	t1, ok := dev.createTexture2D(256, 256, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok || !t1.poolAlloc.pooled {
		t.Fatalf("expected 256x256 texture to suballocate from vkImageMemPool, ok=%v pooled=%v", ok, t1.poolAlloc.pooled)
	}
	t2, ok := dev.createTexture2D(256, 256, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok || !t2.poolAlloc.pooled || t2.mem != t1.mem || t2.poolAlloc.offset == t1.poolAlloc.offset {
		t.Fatalf("expected second small texture to share pool block at distinct offset")
	}
	tBig, ok := dev.createTexture2D(1500, 1500, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok || tBig.poolAlloc.pooled {
		t.Fatalf("expected >4 MiB texture to fall back to dedicated allocation, ok=%v pooled=%v", ok, tBig.poolAlloc.pooled)
	}
	dev.destroyTexture(&t1)
	dev.destroyTexture(&t2)
	dev.destroyTexture(&tBig)

	// 2. Verify descriptor pool grows past 512 sets without hard-capping.
	store, err := newVKUploadStore(dev)
	if err != nil {
		t.Fatalf("newVKUploadStore: %v", err)
	}
	defer store.destroy()

	dummyTex, ok := dev.createTexture2D(16, 16, vkFormatR8G8B8A8Unorm, vkImageUsageSampledBit)
	if !ok {
		t.Fatal("dummy texture failed")
	}
	defer dev.destroyTexture(&dummyTex)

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
			ClipBounds: driver.RectF{X: 0, Y: 0, W: 16, H: 16},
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

func TestVulkanSharedDeviceLossInvalidationAndIdempotentCleanup(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev1, err := SharedDevice()
	if err != nil {
		t.Fatalf("SharedDevice: %v", err)
	}
	r, err := NewOffscreenRenderer(dev1, 32, 32, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}

	// Simulate VK_ERROR_DEVICE_LOST on queue/acquire/present/wait error path.
	for _, op := range []string{"vkQueueSubmit", "vkAcquireNextImageKHR", "vkQueuePresentKHR", "vkWaitForFences"} {
		lostErr := dev1.vkErr(op, vkErrorDeviceLost)
		if !errors.Is(lostErr, gpu.ErrDeviceLost) {
			t.Fatalf("vkErr(%s, DEVICE_LOST) = %v, want gpu.ErrDeviceLost", op, lostErr)
		}
	}

	// Renderer operations on a lost device must surface gpu.ErrDeviceLost cleanly.
	if _, err := r.Render(&scene.FramePlan{}, gpu.Resources{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Render on lost device = %v, want gpu.ErrDeviceLost", err)
	}
	if err := r.Present(); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Present on lost device = %v, want gpu.ErrDeviceLost", err)
	}
	if err := r.Resize(64, 64, 1); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Resize on lost device = %v, want gpu.ErrDeviceLost", err)
	}

	// SharedDevice must allocate a fresh healthy device instead of handing back the lost one.
	dev2, err := SharedDevice()
	if err != nil {
		t.Fatalf("SharedDevice after loss: %v", err)
	}
	if dev2 == dev1 || dev2.lost.Load() || dev2.closed.Load() {
		t.Fatalf("expected fresh healthy SharedDevice after loss")
	}

	// Destroy and Close must be idempotent.
	r.Destroy()
	r.Destroy()
	dev1.Close()
	dev1.Close()

	// Fresh device must render cleanly.
	r2, err := NewOffscreenRenderer(dev2, 32, 32, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer(dev2): %v", err)
	}
	sc := scene.NewScene(nil)
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 32, 32, [4]float32{}, 0, scene.PackRGBA8(10, 80, 160, 255)),
	})
	if _, err := r2.Render(sc.Compile(image.Rect(0, 0, 32, 32), 1, 0), gpu.Resources{}); err != nil {
		t.Fatalf("render on recovered device failed: %v", err)
	}
	pix := make([]byte, 32*32*4)
	if _, _, _, ok := r2.Readback(pix); !ok || pix[0] != 10 || pix[1] != 80 || pix[2] != 160 || pix[3] != 255 {
		t.Fatalf("unexpected pixel on recovered device: ok=%v px=%v", ok, pix[:4])
	}
	r2.Destroy()
	r2.Destroy()
	dev2.Close()
}

func TestVulkanClipChainAndBackdropCompositeClip(t *testing.T) {
	const w, h = 96, 96
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})

	// Outer rounded clip [10, 10, 76, 76] with large corner radii (20px).
	outer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
		Opacity:    1,
		Transform:  scene.TranslateTransform(10, 10),
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 76, H: 76},
		ClipRadii:  [4]float32{20, 20, 20, 20},
	})
	// Inner 45-degree rotated rectangular clip centered near (48, 48) -> creates ClipNodeGPU chain.
	c := float32(math.Cos(math.Pi / 4))
	s := float32(math.Sin(math.Pi / 4))
	inner, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     outer,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		Opacity:    1,
		Transform:  scene.Transform2D{c, s, -s, c, 38, 0},
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 44, H: 44},
	})

	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.9, 0.4, 0.6}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(12, 16, 24, 255)),
	})
	// Fill inner layer and also composite backdrop blur under the same ClipNodeGPU chain.
	sc.AllocChunk(inner, 1, []scene.Primitive{
		scene.InlineRectPrimitive(inner, -40, -40, 140, 140, [4]float32{}, 0, scene.PackRGBA8(220, 40, 60, 255)),
	})
	// Grandchild with inherited ClipNodeGPU chain hosting a backdrop blur.
	blurLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    inner,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	blur := scene.BackdropBlurPrimitive(blurLayer, -20, -20, 90, 90, [4]float32{}, 6)
	blur.ParamID = pTint
	sc.AllocChunk(blurLayer, 2, []scene.Primitive{blur})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if plan.Flags&scene.PlanHasClipChains == 0 || len(plan.Clips) < 2 {
		t.Fatalf("expected ClipNodeGPU chain in plan, flags=%v clips=%d", plan.Flags, len(plan.Clips))
	}
	if _, err := vk.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := vk.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}

	at := func(x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
	}
	// Center of rotated inner clip: transform maps (22, 22) -> (48, 31.1) -> inside BOTH outer and inner clips.
	inside := at(48, 32)
	if inside[1] < 140 {
		t.Fatalf("expected tinted backdrop blur inside ClipNodeGPU chain at (48,32), got %v", inside)
	}
	// Point (14, 14) is inside outer rect [10..86]x[10..86] and its world AABB, but outside outer's 20px rounded corner AND outside rotated inner clip -> background!
	outsideCorner := at(14, 14)
	if outsideCorner[0] > 16 || outsideCorner[1] > 20 || outsideCorner[2] > 28 {
		t.Fatalf("expected background at clipped outer rounded corner (14,14), got %v", outsideCorner)
	}
	// Point (20, 48) is inside outer rounded clip, inside rotated AABB, but outside 45-deg rotated diamond -> background!
	outsideRot := at(20, 48)
	if outsideRot[0] > 16 || outsideRot[1] > 20 || outsideRot[2] > 28 {
		t.Fatalf("expected background outside rotated inner ClipNodeGPU at (20,48), got %v", outsideRot)
	}
}

func TestVulkanBrushGradientsAndIGNDithering(t *testing.T) {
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

	bLin, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P0:     [2]float32{0, 0},
		P1:     [2]float32{64, 0},
		Color0: [4]float32{1, 0, 0, 1},
		Color1: [4]float32{0, 0, 1, 1},
		Stops:  [2]float32{0, 1},
	})
	bRad, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushRadialGradient,
		P0:     [2]float32{32, 48},
		P1:     [2]float32{2, 14},
		Color0: [4]float32{0, 1, 0, 1},
		Color1: [4]float32{1, 1, 0, 1},
		Stops:  [2]float32{0, 1},
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.GradientRectPrimitive(0, 0, 0, 64, 32, [4]float32{}, 0, bLin, 0),
		scene.GradientRectPrimitive(0, 16, 32, 32, 32, [4]float32{}, 0, bRad, 0),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := vk.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := vk.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}

	at := func(x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
	}
	// Linear gradient left/mid/right within <= 2/255 of exact linear interpolation (accounting for IGN dither <= 0.5/255).
	pLeft := at(0, 8)
	pMid := at(32, 8)
	pRight := at(63, 8)
	if pLeft[0] < 252 || pLeft[2] > 3 || pRight[2] < 250 || pRight[0] > 5 {
		t.Fatalf("linear gradient endpoints unexpected: left=%v right=%v", pLeft, pRight)
	}
	if math.Abs(float64(pMid[0])-129) > 4 || math.Abs(float64(pMid[2])-126) > 4 {
		t.Fatalf("linear gradient midpoint unexpected: mid=%v", pMid)
	}
	// Verify IGN dithering produces subtle spatial variation along a constant-t column (x=32, y=0..15).
	minR, maxR := uint8(255), uint8(0)
	for y := range 16 {
		r := at(32, y)[0]
		minR = min(minR, r)
		maxR = max(maxR, r)
	}
	if maxR == minR {
		t.Fatalf("expected IGN dither variation along vertical gradient isoline, got constant R=%d", minR)
	}

	// Radial gradient center=(32,48) innerR=2 outerR=14: center is green (0,255,0), outer is yellow (255,255,0).
	radCenter := at(32, 48)
	radMid := at(40, 48) // dist = 8.0 -> t = (8-2)/12 = 0.5 -> ~ (128, 255, 0)
	radOuter := at(47, 48)
	if radCenter[0] > 2 || radCenter[1] < 253 || radCenter[2] > 2 {
		t.Fatalf("radial center unexpected: %v", radCenter)
	}
	if math.Abs(float64(radMid[0])-128) > 12 || radMid[1] < 252 {
		t.Fatalf("radial midpoint unexpected: %v", radMid)
	}
	if radOuter[0] < 252 || radOuter[1] < 252 {
		t.Fatalf("radial outer unexpected: %v", radOuter)
	}

	// Update BrushGPU via BrushDirty and re-render.
	sc.Brushes().Set(bLin, scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P0:     [2]float32{0, 0},
		P1:     [2]float32{64, 0},
		Color0: [4]float32{0, 1, 1, 1},
		Color1: [4]float32{0, 1, 1, 1},
		Stops:  [2]float32{0, 1},
	})
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, vk.BufferAge())
	if len(plan2.BrushDirty) == 0 {
		t.Fatal("expected BrushDirty after BrushTable.Set")
	}
	if _, err := vk.Render(plan2, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	vk.Readback(pix)
	if p := at(0, 8); p[0] > 2 || p[1] < 253 || p[2] < 253 {
		t.Fatalf("expected updated cyan gradient after BrushDirty, got %v", p)
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanImageFlagsA8SwizzleSnapTextAndColoredGlyphTint(t *testing.T) {
	const w, h = 96, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	imgs := gpu.NewImageCache(1 << 20)

	// 1. 4x4 A8 mask glyph for SnapText at fractional DIP coordinates.
	gSlot, _ := maskAtlas.Alloc(4, 4, 1)
	gPix := make([]byte, 16)
	for i := range gPix {
		gPix[i] = 255
	}
	maskAtlas.Put(gSlot, gPix, 4)

	// 2. 2x2 colored emoji glyph (pure opaque white so tinting is exact).
	cSlot, _ := colorAtlas.Alloc(2, 2, 1)
	cPix := []byte{
		255, 255, 255, 255, 255, 255, 255, 255,
		255, 255, 255, 255, 255, 255, 255, 255,
	}
	colorAtlas.Put(cSlot, cPix, 8)

	// 3. 2x2 checkerboard RGBA image for PrimFlagFilterNearest vs linear and PrimFlagNormalizedUV.
	chkPix := []byte{
		255, 0, 0, 255, 0, 255, 0, 255,
		0, 0, 255, 255, 255, 255, 255, 255,
	}
	imgs.Put(1, 2, 2, 8, gpu.FormatRGBA8Premul, chkPix)

	// 4. 4x4 FormatA8 image for white-alpha swizzle (cov = 128).
	a8Pix := make([]byte, 16)
	for i := range a8Pix {
		a8Pix[i] = 128
	}
	imgs.Put(2, 4, 4, 4, gpu.FormatA8, a8Pix)

	// 5. 4x4 solid orange image for 4-corner rounded radii test.
	orgPix := make([]byte, 4*4*4)
	for i := 0; i < len(orgPix); i += 4 {
		orgPix[i+0] = 240
		orgPix[i+1] = 120
		orgPix[i+2] = 20
		orgPix[i+3] = 255
	}
	imgs.Put(3, 4, 4, 16, gpu.FormatRGBA8Premul, orgPix)

	sc := scene.NewScene(nil)
	pWhite, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	pMagenta, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.8, 0.2, 0.9, 1}})
	pBlueTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.4, 1.0, 1.0}})

	sc.Layers().Set(0, scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
	})

	// Inline-colored glyph + ParamID-tinted glyph + SnapText glyph at (10.4, 10.6) -> snaps to (10, 11).
	inlineTintGlyph := scene.GlyphPrimitive(0, scene.AtlasColor, uint16(cSlot.Page), 20, 10, 4, 4,
		float32(cSlot.X), float32(cSlot.Y), 2, 2,
		scene.PrimFlagColored|scene.PrimFlagInlineColor, 0)
	inlineTintGlyph.InlineColor = scene.PackRGBA8(60, 180, 90, 255)

	paramTintGlyph := scene.GlyphPrimitive(0, scene.AtlasColor, uint16(cSlot.Page), 28, 10, 4, 4,
		float32(cSlot.X), float32(cSlot.Y), 2, 2,
		scene.PrimFlagColored, pMagenta)

	snapGlyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 10.4, 10.6, 4, 4,
		float32(gSlot.X), float32(gSlot.Y), 4, 4,
		scene.PrimFlagSnapText, pWhite)

	// Same imageID=1 with mixed linear + nearest in one batch!
	imgNearest := scene.ImagePrimitiveRounded(0, 1, 4, 24, 16, 16, 0, 0, 1, 1, [4]float32{}, 0,
		scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest)
	imgLinear := scene.ImagePrimitiveRounded(0, 1, 24, 24, 16, 16, 0, 0, 1, 1, [4]float32{}, 0,
		scene.PrimFlagNormalizedUV)

	// FormatA8 untinted (white-alpha) & tinted.
	imgA8Untinted := scene.ImagePrimitiveRounded(0, 2, 46, 24, 8, 8, 0, 0, 1, 1, [4]float32{}, 0,
		scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest)
	imgA8Tinted := scene.ImagePrimitiveRounded(0, 2, 58, 24, 8, 8, 0, 0, 1, 1, [4]float32{}, pBlueTint,
		scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest)

	// 4-corner radii: TL=0 (sharp), TR=10 (rounded), BR=0 (sharp), BL=8 (rounded).
	img4Corner := scene.ImagePrimitiveRounded(0, 3, 70, 24, 20, 20, 0, 0, 1, 1, [4]float32{0, 10, 0, 8}, 0,
		scene.PrimFlagNormalizedUV)

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		snapGlyph,
		inlineTintGlyph,
		paramTintGlyph,
		imgNearest,
		imgLinear,
		imgA8Untinted,
		imgA8Tinted,
		img4Corner,
	})

	res := gpu.Resources{MaskAtlas: maskAtlas, ColorAtlas: colorAtlas, Images: imgs}
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := vk.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := vk.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}

	at := func(x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
	}

	// SnapText: (10.4, 10.6) snaps to (10, 11) -> pixel (10, 11) is solid white (255), pixel (10, 10) is black (0).
	if p := at(10, 10); p[0] != 0 {
		t.Fatalf("expected snapped glyph to leave row 10 empty, got %v", p)
	}
	if p := at(10, 11); p[0] != 255 || p[1] != 255 || p[2] != 255 {
		t.Fatalf("expected snapped glyph crisp white at (10,11), got %v", p)
	}

	// Tinted colored glyphs: InlineColor (60,180,90) and ParamID (204,51,230).
	if p := at(21, 11); p[0] != 60 || p[1] != 180 || p[2] != 90 || p[3] != 255 {
		t.Fatalf("inline-tinted colored glyph got %v, want [60 180 90 255]", p)
	}
	if p := at(29, 11); math.Abs(float64(p[0])-204) > 2 || math.Abs(float64(p[1])-51) > 2 || math.Abs(float64(p[2])-230) > 2 {
		t.Fatalf("param-tinted colored glyph got %v, want ~[204 51 230 255]", p)
	}

	// Nearest vs Linear checkerboard: at (11, 28) (right next to quadrant seam x=12), nearest stays pure red (255,0,0),
	// whereas linear at (31, 28) (right next to seam x=32) blends red+green!
	nearPx := at(11, 28)
	linPx := at(31, 28)
	if nearPx[0] != 255 || nearPx[1] != 0 || nearPx[2] != 0 {
		t.Fatalf("PrimFlagFilterNearest leaked across seam at (11,28): %v", nearPx)
	}
	if linPx[1] == 0 || linPx[0] == 255 {
		t.Fatalf("expected linear filtering blend near seam at (31,28), got %v", linPx)
	}

	// FormatA8 white-alpha swizzle over black background: untinted cov=128 -> [128,128,128,255], tinted blue -> ~[26,51,128,255].
	a8U := at(50, 28)
	if math.Abs(float64(a8U[0])-128) > 2 || math.Abs(float64(a8U[1])-128) > 2 || math.Abs(float64(a8U[2])-128) > 2 {
		t.Fatalf("FormatA8 untinted white-alpha got %v, want ~[128 128 128 255]", a8U)
	}
	a8T := at(62, 28)
	if math.Abs(float64(a8T[0])-26) > 2 || math.Abs(float64(a8T[1])-51) > 2 || math.Abs(float64(a8T[2])-128) > 2 {
		t.Fatalf("FormatA8 tinted white-alpha got %v, want ~[26 51 128 255]", a8T)
	}

	// 4-corner radii on img4Corner at (70, 24, 20, 20):
	// TL (70, 24) & BR (89, 43) are sharp (radius 0 -> orange), TR (89, 24) & BL (70, 43) are rounded out (black).
	if p := at(70, 24); p[0] < 200 {
		t.Fatalf("expected sharp TL corner (r=0) at (70,24), got %v", p)
	}
	if p := at(89, 43); p[0] < 200 {
		t.Fatalf("expected sharp BR corner (r=0) at (89,43), got %v", p)
	}
	if p := at(89, 24); p[0] > 5 {
		t.Fatalf("expected rounded TR corner (r=10) clipped at (89,24), got %v", p)
	}
	if p := at(70, 43); p[0] > 5 {
		t.Fatalf("expected rounded BL corner (r=8) clipped at (70,43), got %v", p)
	}
}

func TestVulkanBufferAgeAndZeroDamageDirtyFlush(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	// 1. Offscreen BufferAge lifecycle: 0 -> 1 -> Resize -> 0 -> 1.
	if age := vk.BufferAge(); age != 0 {
		t.Fatalf("initial offscreen BufferAge = %d, want 0", age)
	}

	// Verify per-swapchain-image age tracking logic across 3 images.
	wsiMock := &Renderer{
		dev: dev,
		wsi: vkSwapchainState{
			swapchain:  1,
			images:     []vkImage{1, 2, 3},
			layouts:    []uint32{vkImageLayoutPresentSrcKHR, vkImageLayoutPresentSrcKHR, vkImageLayoutPresentSrcKHR},
			lastFrames: []uint64{0, 0, 0},
		},
	}
	if age := wsiMock.BufferAge(); age != 0 {
		t.Fatalf("WSI initial BufferAge = %d, want 0", age)
	}
	wsiMock.frameSeq.Store(2)
	wsiMock.wsi.lastFrames[0] = 1
	wsiMock.wsi.lastFrames[1] = 2
	if age := wsiMock.BufferAge(); age != 0 {
		t.Fatalf("WSI BufferAge with unseen image 2 = %d, want 0", age)
	}
	wsiMock.frameSeq.Store(3)
	wsiMock.wsi.lastFrames[2] = 3
	if age := wsiMock.BufferAge(); age != 3 {
		t.Fatalf("WSI steady triple-buffered BufferAge = %d, want 3", age)
	}
	clear(wsiMock.wsi.lastFrames)
	if age := wsiMock.BufferAge(); age != 0 {
		t.Fatalf("WSI BufferAge after clear = %d, want 0", age)
	}

	// Dormant 3rd swapchain image older than maxTrackedBufferAge must not poison active 2-image BufferAge.
	wsiMock.frameSeq.Store(100)
	wsiMock.wsi.lastFrames[0] = 100
	wsiMock.wsi.lastFrames[1] = 99
	wsiMock.wsi.lastFrames[2] = 3
	if age := wsiMock.BufferAge(); age != 2 {
		t.Fatalf("WSI 2-active + 1-dormant BufferAge = %d, want 2", age)
	}
	wsiMock.acquirer.hasResult = true
	wsiMock.acquirer.res = vkSuccess
	wsiMock.acquirer.imgIdx = 2
	if age := wsiMock.BufferAge(); age != 0 {
		t.Fatalf("WSI peek dormant image 2 BufferAge = %d, want 0", age)
	}
	wsiMock.acquirer.imgIdx = 0
	if age := wsiMock.BufferAge(); age != 1 {
		t.Fatalf("WSI peek active image 0 BufferAge = %d, want 1", age)
	}
	wsiMock.acquirer.hasResult = false

	// 2. Render frame 1, then mutate params/brushes/clips/layers/slab/atlas/images on a 0-damage frame.
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	gSlot, _ := maskAtlas.Alloc(4, 4, 1)
	maskPix := make([]byte, 16)
	for i := range maskPix {
		maskPix[i] = 20
	}
	maskAtlas.Put(gSlot, maskPix, 4)

	imgs := gpu.NewImageCache(1 << 20)
	imgPix := make([]byte, 4*4*4)
	for i := 0; i < len(imgPix); i += 4 {
		imgPix[i+0] = 10
		imgPix[i+3] = 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, imgPix)

	sc := scene.NewScene(nil)
	pColor, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.1, 0.1, 1}})
	bID, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P1:     [2]float32{10, 0},
		Color0: [4]float32{0.1, 0.1, 0.1, 1},
		Color1: [4]float32{0.1, 0.1, 0.1, 1},
		Stops:  [2]float32{0, 1},
	})
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	clipLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 64, H: 64},
	})

	cRect := sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		scene.RectPrimitive(0, 4, 4, 8, 8, [4]float32{}, 0, pColor, 0),
		scene.GradientRectPrimitive(0, 16, 4, 8, 8, [4]float32{}, 0, bID, 0),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 28, 4, 4, 4, float32(gSlot.X), float32(gSlot.Y), 4, 4, 0, pColor),
		scene.ImagePrimitive(0, 1, 36, 4, 8, 8, 0, 0, 1, 1, 0, 0),
	})
	sc.AllocChunk(clipLayer, 1, []scene.Primitive{
		scene.InlineRectPrimitive(clipLayer, 48, 4, 8, 8, [4]float32{}, 0, scene.PackRGBA8(200, 100, 50, 255)),
	})

	res := gpu.Resources{MaskAtlas: maskAtlas, Images: imgs}
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, vk.BufferAge())
	if _, err := vk.Render(plan1, res); err != nil {
		t.Fatal(err)
	}
	if err := vk.Present(); err != nil {
		t.Fatal(err)
	}
	if age := vk.BufferAge(); age != 1 {
		t.Fatalf("offscreen BufferAge after render = %d, want 1", age)
	}

	// Mutate everything, then construct an explicit 0-damage FramePlan carrying those dirty spans!
	sc.Params().SetColor(pColor, [4]float32{0.9, 0.2, 0.2, 1})
	sc.Brushes().Set(bID, scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P1:     [2]float32{10, 0},
		Color0: [4]float32{0.2, 0.9, 0.2, 1},
		Color1: [4]float32{0.2, 0.9, 0.2, 1},
		Stops:  [2]float32{0, 1},
	})
	sc.Layers().SetOpacity(clipLayer, 0.5)
	sc.UpdateChunk(cRect, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		scene.RectPrimitive(0, 4, 4, 8, 8, [4]float32{}, 0, pColor, 0),
		scene.GradientRectPrimitive(0, 16, 4, 8, 8, [4]float32{}, 0, bID, 0),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 28, 4, 4, 4, float32(gSlot.X), float32(gSlot.Y), 4, 4, 0, pColor),
		scene.ImagePrimitive(0, 1, 36, 4, 8, 8, 0, 0, 1, 1, 0, 0),
	})
	for i := range maskPix {
		maskPix[i] = 255
	}
	maskAtlas.Put(gSlot, maskPix, 4)
	for i := 0; i < len(imgPix); i += 4 {
		imgPix[i+0] = 20
		imgPix[i+1] = 220
		imgPix[i+2] = 240
		imgPix[i+3] = 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, imgPix)

	planZero := sc.Compile(image.Rect(0, 0, w, h), 1, vk.BufferAge())
	// Force 0-damage on planZero so we specifically test the 0-damage pending-dirty upload flush!
	planZero.FullDamage = false
	planZero.DamageRects = nil
	planZero.DamageUnion = image.Rectangle{}

	stZero, err := vk.Render(planZero, res)
	if err != nil {
		t.Fatal(err)
	}
	if stZero.StagedCopies == 0 || stZero.UploadedBytes == 0 {
		t.Fatalf("expected 0-damage frame to flush atlas/image uploads, got %+v", stZero)
	}
	if err := vk.Present(); err != nil {
		t.Fatal(err)
	}

	// Frame 3: render damage ONLY with NO dirty spans on plan3 (proving Frame 2 actually flushed them!).
	plan3 := *planZero
	plan3.SlabDirty = nil
	plan3.ParamDirty = nil
	plan3.BrushDirty = nil
	plan3.LayerDirty = nil
	plan3.LayersDirty = false
	plan3.ClipsDirty = false
	plan3.SlabReallocated = false
	plan3.DamageRects = []image.Rectangle{image.Rect(0, 0, w, 16)}
	if _, err := vk.Render(&plan3, res); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := vk.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	at := func(x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
	}
	if p := at(6, 6); p[0] < 220 {
		t.Fatalf("0-damage ParamDirty dropped: (6,6)=%v", p)
	}
	if p := at(18, 6); p[1] < 220 {
		t.Fatalf("0-damage BrushDirty dropped: (18,6)=%v", p)
	}
	if p := at(30, 6); p[0] < 220 {
		t.Fatalf("0-damage AtlasSync dropped: (30,6)=%v", p)
	}
	if p := at(40, 8); p[1] < 200 || p[2] < 220 {
		t.Fatalf("0-damage ImageCache upload dropped: (40,8)=%v", p)
	}
	if p := at(50, 8); math.Abs(float64(p[0])-100) > 4 {
		t.Fatalf("0-damage LayerDirty dropped: (50,8)=%v, want R~100", p)
	}

	// Resize resets offscreen BufferAge back to 0.
	if err := vk.Resize(80, 80, 1); err != nil {
		t.Fatal(err)
	}
	if age := vk.BufferAge(); age != 0 {
		t.Fatalf("offscreen BufferAge after Resize = %d, want 0", age)
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func buildClipA8ParityScene(w, h int) (*scene.Scene, gpu.Resources, scene.LayerID) {
	shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	slot, ok := shapeAtlas.Alloc(62, 62, 1)
	if !ok {
		panic("shapeAtlas alloc failed")
	}
	pix := make([]byte, 62*62)
	for y := range 62 {
		for x := range 62 {
			dx := float64(x) + 0.5 - 31.0
			dy := float64(y) + 0.5 - 31.0
			dist := math.Hypot(dx, dy)
			a := 0.0
			if dist <= 24.0 {
				a = 1.0
			} else if dist < 28.0 {
				a = (28.0 - dist) / 4.0
			}
			pix[y*62+x] = byte(math.Round(a * 255.0))
		}
	}
	shapeAtlas.Put(slot, pix, 62)

	sc := scene.NewScene(nil)
	bgLayer := scene.LayerID(0)
	sc.Layers().Set(bgLayer, scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	singleA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:    scene.IdentityTransform(),
		ClipBounds:   driver.RectF{X: 8, Y: 8, W: 24, H: 24},
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})
	ang := 0.25
	c, s := float32(math.Cos(ang)), float32(math.Sin(ang))
	cx, cy := float32(48), float32(20)
	rotParent, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:  scene.Transform2D{c, s, -s, c, cx - c*cx + s*cy, cy - s*cx - c*cy},
		ClipBounds: driver.RectF{X: 36, Y: 8, W: 24, H: 24},
		ClipRadii:  [4]float32{4, 4, 4, 4},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})
	chainA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:       rotParent,
		Transform:    scene.IdentityTransform(),
		ClipBounds:   driver.RectF{X: 40, Y: 12, W: 16, H: 16},
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})
	blurA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:    scene.IdentityTransform(),
		ClipBounds:   driver.RectF{X: 8, Y: 36, W: 24, H: 20},
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})
	emptyA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:    scene.IdentityTransform(),
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})

	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.3, 0.4}})
	sc.AllocChunk(bgLayer, 0, []scene.Primitive{
		scene.InlineRectPrimitive(bgLayer, 0, 0, float32(w), float32(h), [4]float32{}, 0, scene.PackRGBA8(20, 24, 30, 255)),
		scene.InlineRectPrimitive(bgLayer, 8, 38, 24, 16, [4]float32{}, 0, scene.PackRGBA8(200, 90, 40, 255)),
	})
	sc.AllocChunk(singleA8, 1, []scene.Primitive{
		scene.InlineRectPrimitive(singleA8, 4, 4, 32, 32, [4]float32{}, 0, scene.PackRGBA8(230, 70, 60, 255)),
	})
	sc.AllocChunk(chainA8, 2, []scene.Primitive{
		scene.InlineRectPrimitive(chainA8, 34, 6, 28, 28, [4]float32{}, 0, scene.PackRGBA8(50, 210, 230, 255)),
	})
	blurPrim := scene.BackdropBlurPrimitive(blurA8, 8, 36, 24, 20, [4]float32{4, 4, 4, 4}, 6)
	blurPrim.ParamID = pTint
	sc.AllocChunk(blurA8, 3, []scene.Primitive{blurPrim})
	sc.AllocChunk(emptyA8, 4, []scene.Primitive{
		scene.InlineRectPrimitive(emptyA8, 42, 42, 12, 12, [4]float32{}, 0, scene.PackRGBA8(80, 220, 120, 255)),
	})
	return sc, gpu.Resources{ShapeAtlas: shapeAtlas}, chainA8
}

func TestVulkanClipA8MaskParity(t *testing.T) {
	const w, h = 64, 64
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()
	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	sc, res, chainA8 := buildClipA8ParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if !plan.Layers[chainA8].HasClipChain() {
		t.Fatalf("expected layer %d to have ClipChain for rotated parent + ClipA8Mask child", chainA8)
	}

	swPix := make([]byte, w*h*4)
	vkPix := make([]byte, w*h*4)
	for _, tc := range []struct {
		name     string
		res      gpu.Resources
		maxDelta int
	}{
		{name: "with_shape_atlas", res: res, maxDelta: 2},
		{name: "nil_shape_atlas_fallback", res: gpu.Resources{}, maxDelta: 2},
	} {
		if _, err := sw.Render(plan, tc.res); err != nil {
			t.Fatalf("%s sw.Render: %v", tc.name, err)
		}
		if _, err := vk.Render(plan, tc.res); err != nil {
			t.Fatalf("%s vk.Render: %v", tc.name, err)
		}
		if _, _, _, ok := sw.Readback(swPix); !ok {
			t.Fatalf("%s sw readback failed", tc.name)
		}
		if _, _, _, ok := vk.Readback(vkPix); !ok {
			t.Fatalf("%s vk readback failed", tc.name)
		}
		maxDelta := 0
		mismatches := 0
		blurRect := image.Rect(8, 36, 32, 56)
		for y := range h {
			for x := range w {
				inBlur := image.Pt(x, y).In(blurRect)
				limit := tc.maxDelta
				if inBlur {
					limit = 8
				}
				base := (y*w + x) * 4
				for ch := range 4 {
					d := int(swPix[base+ch]) - int(vkPix[base+ch])
					if d < 0 {
						d = -d
					}
					if !inBlur && d > maxDelta {
						maxDelta = d
					}
					if d > limit {
						mismatches++
						if mismatches <= 5 {
							t.Logf("%s pixel (%d,%d) ch %d delta=%d: sw=%d vk=%d", tc.name, x, y, ch, d, swPix[base+ch], vkPix[base+ch])
						}
					}
				}
			}
		}
		if errs := dev.ValidationErrors(); errs != 0 {
			t.Fatalf("%s Vulkan validation errors = %d", tc.name, errs)
		}
		if mismatches > 0 {
			t.Fatalf("%s ClipA8Mask parity failed: %d channel mismatches (non-blur maxDelta=%d)", tc.name, mismatches, maxDelta)
		}
		if tc.res.ShapeAtlas != nil {
			o := (37*w + 9) * 4
			if vkPix[o] != 20 || vkPix[o+1] != 24 || vkPix[o+2] != 30 {
				t.Fatalf("%s expected masked corner (9,37) to remain clipped background (20,24,30), got %v", tc.name, vkPix[o:o+4])
			}
		}
		t.Logf("%s ClipA8Mask parity verified: non-blur maxDelta=%d/255", tc.name, maxDelta)
	}
}

func TestProgressiveBlurRootPassReusesPassRTs(t *testing.T) {
	const w, h = 128, 128
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	vk, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer vk.Destroy()

	sc := scene.NewScene(nil)
	lBlur, _ := sc.Layers().Alloc(scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	bgParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.3, 1}})
	_ = sc.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, bgParam, 0),
	})
	cBlur := sc.AllocChunk(lBlur, 1, []scene.Primitive{
		scene.ProgressiveBackdropBlurPrimitive(lBlur, 8, 8, 96, 28, [4]float32{8, 8, 8, 8}, 10, 0, 1, 0.1, scene.PrimFlagInlineColor),
		scene.ProgressiveBackdropBlurPrimitive(lBlur, 8, 88, 96, 28, [4]float32{8, 8, 8, 8}, 10, 0, -1, 0.1, scene.PrimFlagInlineColor),
	})

	for i := range 40 {
		sc.Params().Set(bgParam, scene.ParamEntry{Color: [4]float32{0.1 + float32(i%5)*0.05, 0.2, 0.35, 1}})
		plan := sc.Compile(image.Rect(0, 0, w, h), 1, i+1)
		if _, err := vk.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("frame %d render: %v", i, err)
		}
		if len(vk.passRTs) > 2 {
			t.Fatalf("frame %d: passRTs leaked (len=%d > 2)", i, len(vk.passRTs))
		}
		for idx, rt := range vk.passRTs {
			if rt.inUse {
				t.Fatalf("frame %d: passRT[%d] remained inUse=true after Render", i, idx)
			}
		}
	}
	if len(vk.passRTs) == 0 {
		t.Fatal("expected pooled passRTs to be acquired during progressive blur frames")
	}

	sc.FreeChunk(cBlur)
	for i := range 35 {
		sc.Params().Set(bgParam, scene.ParamEntry{Color: [4]float32{0.15 + float32(i%5)*0.04, 0.25, 0.35, 1}})
		plan := sc.Compile(image.Rect(0, 0, w, h), 1, 41+i)
		if _, err := vk.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("cooldown frame %d render: %v", i, err)
		}
	}
	if len(vk.passRTs) != 0 {
		t.Fatalf("expected stale passRTs to be reaped after 35 frames without blur, got len=%d", len(vk.passRTs))
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d", errs)
	}
}

func TestBackdropBlurEarlyReturnKeepsRenderPassActive(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 64, 64, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	// Prime offscreen target and white texture via a normal frame.
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(40, 80, 120, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, 64, 64), 1, 1)
	if _, err := r.Render(plan, gpu.Resources{}); err != nil {
		t.Fatalf("Render prime: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Present prime: %v", err)
	}

	// Open a dynamic rendering pass manually and invoke encodeBackdropBlur where
	// acquirePassRT fails (dimensions > MaxImageDimension2D). Dynamic rendering
	// must remain active so the caller's cmdEndRendering is balanced.
	r.uploadSlot = 0
	r.curSlot = 0
	r.curCmd = 0
	cmd := r.ensureUploadCmd()
	if cmd == 0 {
		t.Fatalf("ensureUploadCmd failed: %v", r.uploadErr)
	}
	cmdTransitionImage(r.dev, cmd, &r.barScratch, r.offscreenTex.img, vkImageAspectColorBit,
		r.offscreenTex.layout, vkImageLayoutColorAttachmentOptimal,
		vkAccessColorAttachmentWriteBit, vkAccessColorAttachmentReadBit|vkAccessColorAttachmentWriteBit,
		vkPipelineStageColorAttachmentOutputBit, vkPipelineStageColorAttachmentOutputBit)
	r.offscreenTex.layout = vkImageLayoutColorAttachmentOptimal

	r.dirtyRects = append(r.dirtyScratch[:0], image.Rect(0, 0, 64, 64))
	r.beginDynamicRenderingArea(cmd, r.offscreenTex.view, 0, 0, 64, 64, vkAttachmentLoadOpLoad, vkAttachmentLoadOpDontCare)

	layer := scene.LayerGPU{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible}
	blurPrim := scene.BackdropBlurPrimitive(0, 8, 8, 48, 48, [4]float32{4, 4, 4, 4}, 10)
	oversizedTarget := vkTargetInfo{
		img:            r.offscreenTex.img,
		vw:             r.offscreenTex.view,
		ds:             r.offscreenTex.descSet,
		w:              1 << 20,
		h:              1 << 20,
		canSample:      true,
		canTransferSrc: true,
	}
	reopened, err := r.encodeBackdropBlur(cmd, oversizedTarget, &blurPrim, &layer, nil, nil, 1, 0, image.Rect(0, 0, 64, 64), image.Rect(0, 0, 64, 64), r.store.whiteTex.descSet, 0, 2)
	if err != nil || reopened {
		t.Fatalf("oversized encodeBackdropBlur = (%v, %v), want (false, nil)", reopened, err)
	}

	// Also exercise the non-sampleable (canSample=false, canTransferSrc=true) Kawase path.
	nonSampleTarget := vkTargetInfo{
		img:            r.offscreenTex.img,
		vw:             r.offscreenTex.view,
		w:              64,
		h:              64,
		canSample:      false,
		canTransferSrc: true,
	}
	reopened, err = r.encodeBackdropBlur(cmd, nonSampleTarget, &blurPrim, &layer, nil, nil, 1, 0, image.Rect(0, 0, 64, 64), image.Rect(0, 0, 64, 64), r.store.whiteTex.descSet, 0, 2)
	if err != nil || !reopened {
		t.Fatalf("non-sampleable encodeBackdropBlur = (%v, %v), want (true, nil)", reopened, err)
	}
	vkCall1NoPtr(r.dev.dp.cmdEndRendering, cmd)
	r.releaseFramePassRTs(2)
	if err := r.Present(); err != nil {
		t.Fatalf("Present after backdrop blur: %v", err)
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestReadbackBeforeRenderValidation(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 32, 32, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	buf := make([]byte, 32*32*4)
	stride, w, h, ok := r.Readback(buf)
	if !ok || stride != 32*4 || w != 32 || h != 32 {
		t.Fatalf("Readback before Render = (%d, %d, %d, %v), want (%d, 32, 32, true)", stride, w, h, ok, 32*4)
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestPrepareImageAndBufferCopyGuards(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()

	store, err := newVKUploadStore(dev)
	if err != nil {
		t.Fatalf("newVKUploadStore: %v", err)
	}
	defer store.destroy()

	cache := gpu.NewImageCache(1 << 20)
	pix := make([]byte, 4*4*4)
	cache.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, pix)

	// Without an active command buffer, prepareImage must not commit an
	// uninitialized (VK_IMAGE_LAYOUT_UNDEFINED) texture into store.images.
	store.beginUploads(0, 0)
	store.prepareImage(1, cache, 1)
	if ds := store.imageDescriptor(1); ds != 0 {
		t.Fatalf("prepareImage without active cmd committed descriptor %d, want 0", ds)
	}

	// ensureAndFullCopy / syncSlabDirty must not panic if vkBufferMem has nil ptr
	// (e.g. when buffer allocation fails under OOM).
	var emptyBuf vkBufferMem
	emptyBuf.buf = 1 // pretend capBytes >= need with nil mapped ptr
	emptyBuf.capBytes = 4096
	src := []scene.ParamEntry{{Color: [4]float32{1, 1, 1, 1}}}
	dirty := []scene.ParamRange{{Start: 0, Count: 1}}
	if descDirty, copied := ensureAndFullCopy(dev, &emptyBuf, src, true); descDirty || copied {
		t.Fatalf("ensureAndFullCopy with nil ptr = (%v, %v), want (false, false)", descDirty, copied)
	}
	if descDirty := syncSlabDirty(dev, &emptyBuf, src, false, dirty); descDirty {
		t.Fatalf("syncSlabDirty with nil ptr = true, want false")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanMultipleBindlessRunsPreserveEarlierDescriptors(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()
	if !dev.hasBindless {
		t.Skip("device lacks descriptor indexing / bindless support")
	}

	const w, h = 128, 64
	r, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	// Force 3 distinct mask atlas pages (pages 0, 1, 2) with half-empty patterns so
	// accidentally sampling whiteTex (0xFF) turns the empty half solid white.
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 16, MaxPageSize: 16, MaxPages: 4})
	allocHalfMask := func(leftFilled bool) atlas.Slot {
		s, ok := maskAtlas.Alloc(12, 12, 1)
		if !ok {
			t.Fatal("maskAtlas.Alloc failed")
		}
		pix := make([]byte, 12*12)
		for y := range 12 {
			for x := range 12 {
				if (leftFilled && x < 6) || (!leftFilled && x >= 6) {
					pix[y*12+x] = 255
				}
			}
		}
		maskAtlas.Put(s, pix, 12)
		return s
	}
	s0 := allocHalfMask(true)  // page 0: left half lit, right half empty
	s1 := allocHalfMask(false) // page 1: right half lit, left half empty
	s2 := allocHalfMask(true)  // page 2: left half lit, right half empty
	if s0.Page == s1.Page || s1.Page == s2.Page || s0.Page == s2.Page {
		t.Fatalf("expected 3 distinct atlas pages, got %d, %d, %d", s0.Page, s1.Page, s2.Page)
	}

	imgs := gpu.NewImageCache(1 << 20)
	putSolidImg := func(id uint16, cr, cg, cb uint8) {
		pix := make([]byte, 4*4*4)
		for i := 0; i < len(pix); i += 4 {
			pix[i+0], pix[i+1], pix[i+2], pix[i+3] = cr, cg, cb, 255
		}
		imgs.Put(id, 4, 4, 16, gpu.FormatRGBA8Premul, pix)
	}
	putSolidImg(1, 220, 40, 40)  // red
	putSolidImg(2, 40, 220, 40)  // green
	putSolidImg(3, 40, 40, 220)  // blue
	putSolidImg(4, 220, 220, 40) // yellow

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	whiteInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	glyphAt := func(x, y float32, s atlas.Slot) scene.Primitive {
		return scene.GlyphPrimitive(0, scene.AtlasMask, uint16(s.Page), x, y, 12, 12, float32(s.X), float32(s.Y), float32(s.W), float32(s.H), 0, whiteInk)
	}
	imgAt := func(x, y float32, id uint16) scene.Primitive {
		return scene.ImagePrimitive(0, id, x, y, 12, 12, 0, 0, 1, 1, 0, 0)
	}
	// Run 1 (pages 0+1) -> SDF separator -> Run 2 (pages 1+2, omitting page 0).
	// Also test two disjoint bindless image runs: images (1+2) -> SDF -> images (3+4).
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		glyphAt(4, 4, s0),
		glyphAt(20, 4, s1),
		scene.InlineRectPrimitive(0, 40, 4, 4, 4, [4]float32{}, 0, scene.PackRGBA8(10, 10, 10, 255)),
		glyphAt(52, 4, s1),
		glyphAt(68, 4, s2),

		imgAt(4, 28, 1),
		imgAt(20, 28, 2),
		scene.InlineRectPrimitive(0, 40, 28, 4, 4, [4]float32{}, 0, scene.PackRGBA8(10, 10, 10, 255)),
		imgAt(52, 28, 3),
		imgAt(68, 28, 4),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	res := gpu.Resources{MaskAtlas: maskAtlas, Images: imgs}
	if _, err := r.Render(plan, res); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Present: %v", err)
	}

	got := make([]byte, w*h*4)
	stride, rw, rh, ok := r.Readback(got)
	if !ok || rw != w || rh != h {
		t.Fatalf("Readback failed: ok=%v %dx%d", ok, rw, rh)
	}
	px := func(x, y int) [4]uint8 {
		off := y*stride + x*4
		return [4]uint8{got[off], got[off+1], got[off+2], got[off+3]}
	}

	// Run 1 page 0 glyph at (4..16, 4..16): left half white, right half must stay black (not whiteTex).
	if c := px(6, 10); c[0] < 240 || c[1] < 240 || c[2] < 240 {
		t.Fatalf("run1 page0 lit half = %v, want white", c)
	}
	if c := px(13, 10); c[0] > 10 || c[1] > 10 || c[2] > 10 {
		t.Fatalf("run1 page0 empty half = %v, want black (bindless slot 0 was overwritten)", c)
	}
	// Run 2 page 2 glyph at (68..80, 4..16): left half white, right half black.
	if c := px(70, 10); c[0] < 240 {
		t.Fatalf("run2 page2 lit half = %v, want white", c)
	}
	if c := px(77, 10); c[0] > 10 {
		t.Fatalf("run2 page2 empty half = %v, want black", c)
	}
	// Run 1 image 1 (red) at (10, 34) and image 2 (green) at (26, 34) must not be overwritten by Run 2 (images 3+4).
	if c := px(10, 34); c[0] < 200 || c[1] > 60 || c[2] > 60 {
		t.Fatalf("run1 image1 pixel = %v, want red", c)
	}
	if c := px(26, 34); c[1] < 200 || c[0] > 60 || c[2] > 60 {
		t.Fatalf("run1 image2 pixel = %v, want green", c)
	}
	if c := px(58, 34); c[2] < 200 || c[0] > 60 || c[1] > 60 {
		t.Fatalf("run2 image3 pixel = %v, want blue", c)
	}
	if c := px(74, 34); c[0] < 200 || c[1] < 200 || c[2] > 60 {
		t.Fatalf("run2 image4 pixel = %v, want yellow", c)
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanIndirectBindlessDisjointAndSamplerConflict(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()
	if !dev.hasBindless {
		t.Skip("device lacks descriptor indexing / bindless support")
	}

	const w, h = 160, 96
	vp := image.Rect(0, 0, w, h)
	r, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	imgs := gpu.NewImageCache(1 << 20)
	checker := []byte{
		240, 40, 40, 255, 40, 40, 240, 255,
		40, 240, 40, 255, 240, 240, 40, 255,
	}
	imgs.Put(1, 2, 2, 8, gpu.FormatRGBA8Premul, checker)
	putSolid := func(id uint16, cr, cg, cb uint8) {
		pix := make([]byte, 4*4*4)
		for i := 0; i < len(pix); i += 4 {
			pix[i+0], pix[i+1], pix[i+2], pix[i+3] = cr, cg, cb, 255
		}
		imgs.Put(id, 4, 4, 16, gpu.FormatRGBA8Premul, pix)
	}
	putSolid(2, 40, 220, 80)
	putSolid(3, 60, 120, 240)
	putSolid(4, 240, 200, 40)

	runCase := func(name string, conflictSampler bool) {
		t.Helper()
		sc := scene.NewScene(nil)
		sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		prims := make([]scene.Primitive, 0, 2200)
		prims = append(prims, scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 14, 24, 255)))
		// Populate >= 2048 primitives split into disjoint bindless image runs to trigger indirect compute culling.
		for k := range 1050 {
			id := uint16(1 + (k % 2))
			x := float32(8 + (k%2)*28)
			prims = append(prims, scene.ImagePrimitive(0, id, x, 12, 20, 20, 0, 0, 1, 1, 0, 0))
		}
		prims = append(prims, scene.InlineRectPrimitive(0, 68, 12, 4, 4, [4]float32{}, 0, scene.PackRGBA8(30, 40, 60, 255)))
		for k := range 1050 {
			id := uint16(3 + (k % 2))
			x := float32(80 + (k%2)*28)
			prims = append(prims, scene.ImagePrimitive(0, id, x, 12, 20, 20, 0, 0, 1, 1, 0, 0))
		}
		if conflictSampler {
			prims = append(prims, scene.InlineRectPrimitive(0, 68, 52, 4, 4, [4]float32{}, 0, scene.PackRGBA8(30, 40, 60, 255)))
			nearest1 := scene.ImagePrimitive(0, 1, 8, 52, 20, 20, 0, 0, 1, 1, 0, 0)
			nearest1.Flags |= scene.PrimFlagFilterNearest
			prims = append(prims, nearest1, scene.ImagePrimitive(0, 3, 36, 52, 20, 20, 0, 0, 1, 1, 0, 0))
		}
		sc.AllocChunk(0, 0, prims)

		plan := sc.Compile(vp, 1, 0)
		if plan.Flags&scene.PlanHasIndirect == 0 {
			t.Fatalf("%s: expected PlanHasIndirect to be set (prims=%d)", name, len(plan.PrimIndices))
		}
		res := gpu.Resources{Images: imgs}
		if _, err := r.Render(plan, res); err != nil {
			t.Fatalf("%s: Render: %v", name, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("%s: Present: %v", name, err)
		}
		vkPix := make([]byte, w*h*4)
		if _, _, _, ok := r.Readback(vkPix); !ok {
			t.Fatalf("%s: Vulkan Readback failed", name)
		}

		sw := software.NewRenderer(w, h, 1)
		defer sw.Destroy()
		if _, err := sw.Render(plan, res); err != nil {
			t.Fatalf("%s: software Render: %v", name, err)
		}
		swPix := make([]byte, w*h*4)
		if _, _, _, ok := sw.Readback(swPix); !ok {
			t.Fatalf("%s: software Readback failed", name)
		}
		for i := range vkPix {
			diff := int(vkPix[i]) - int(swPix[i])
			if diff < 0 {
				diff = -diff
			}
			if diff > 3 {
				px := (i / 4) % w
				py := (i / 4) / w
				t.Fatalf("%s: pixel mismatch at (%d,%d) ch=%d: vk=%d sw=%d", name, px, py, i%4, vkPix[i], swPix[i])
			}
		}
	}

	runCase("disjoint-indirect-bindless", false)
	runCase("sampler-conflict-fallback", true)
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanResetSessionAndRenderOverlay(t *testing.T) {
	dev := requireVulkanDevice(t, true)
	defer dev.Close()

	const w, h = 64, 64
	r, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	appAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
	appSlot, _ := appAtlas.Alloc(8, 8, 1)
	appMask := make([]byte, 64)
	for i := range appMask {
		appMask[i] = 255
	}
	appAtlas.Put(appSlot, appMask, 8)
	scApp := scene.NewScene(nil)
	scApp.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	appGlyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(appSlot.Page), 6, 6, 12, 12, float32(appSlot.X), float32(appSlot.Y), float32(appSlot.W), float32(appSlot.H), scene.PrimFlagInlineColor, 0)
	appGlyph.InlineColor = scene.PackRGBA8(20, 220, 40, 255)
	scApp.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
		appGlyph,
	})

	ovAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
	ovSlot, _ := ovAtlas.Alloc(8, 8, 1)
	ovMask := make([]byte, 64)
	for y := range 8 {
		for x := range 8 {
			if x >= 4 {
				ovMask[y*8+x] = 255
			}
		}
	}
	ovAtlas.Put(ovSlot, ovMask, 8)
	scOv := scene.NewScene(nil)
	scOv.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	ovGlyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(ovSlot.Page), 36, 36, 16, 16, float32(ovSlot.X), float32(ovSlot.Y), float32(ovSlot.W), float32(ovSlot.H), scene.PrimFlagInlineColor, 0)
	ovGlyph.InlineColor = scene.PackRGBA8(240, 240, 240, 255)
	scOv.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 32, 32, 24, 24, [4]float32{}, 0, scene.PackRGBA8(60, 60, 60, 255)),
		ovGlyph,
	})

	appPlan := scApp.Compile(image.Rect(0, 0, w, h), 1, 0)
	ovPlan := scOv.Compile(image.Rect(0, 0, w, h), 1, 1)

	if _, err := r.Render(appPlan, gpu.Resources{MaskAtlas: appAtlas}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RenderOverlay(ovPlan, gpu.Resources{MaskAtlas: ovAtlas}); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	stride, _, _, ok := r.Readback(pix)
	if !ok {
		t.Fatal("Readback failed")
	}
	pxAt := func(x, y int) [4]byte {
		off := y*stride + x*4
		return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}
	if got := pxAt(10, 10); got[1] < 200 {
		t.Fatalf("expected green app glyph preserved, got %v", got)
	}
	if got := pxAt(38, 42); got[0] > 80 {
		t.Fatalf("expected overlay left half background, got %v", got)
	}
	if got := pxAt(48, 42); got[0] < 220 {
		t.Fatalf("expected overlay right half white glyph from isolated ovAtlas, got %v", got)
	}

	r.ResetSession()
	if r.BufferAge() != 0 {
		t.Fatalf("BufferAge after ResetSession = %d, want 0", r.BufferAge())
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanIndirectDirtyEpochAcrossPartialDamage(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()

	const w, h = 256, 256
	vp := image.Rect(0, 0, w, h)
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 4})
	slot0, _ := at.Alloc(16, 16, 1)
	px := make([]byte, 16*16)
	for i := range px {
		px[i] = 200
	}
	at.Put(slot0, px, 16)

	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.95, 0.95, 1, 1}})
	pBg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.08, 0.12, 0.22, 1}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, pBg, 0),
	})
	var chunks [80]scene.ChunkID
	for i := range 80 {
		y := float32((i % 20) * 12)
		x := float32((i / 20) * 60)
		// Emit 26 prims per chunk (>2048 total) so Frame 1 & Frame 3 take the GPU compute-cull indirect path.
		chPrims := make([]scene.Primitive, 0, 26)
		for k := range 13 {
			pxOff := float32(k%3) * 2
			chPrims = append(chPrims,
				scene.InlineRectPrimitive(0, x+2+pxOff, y+2, 18, 8, [4]float32{}, 0, scene.PackRGBA8(60, 140, 220, 255)),
				scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot0.Page), x+24+pxOff, y+2, 8, 8, float32(slot0.X), float32(slot0.Y), 8, 8, 0, pInk),
			)
		}
		chunks[i] = sc.AllocChunk(0, int32(i+1), chPrims)
	}

	res := gpu.Resources{MaskAtlas: at}
	r, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Destroy()

	// Frame 1: full damage triggers useIndirect (epoch = 1).
	plan1 := sc.Compile(vp, 1, 0)
	if _, err := r.Render(plan1, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if r.indirect.epoch != 1 {
		t.Fatalf("Frame 1 indirect.epoch = %d, want 1", r.indirect.epoch)
	}

	// Frame 2: swap chunk[5] under tiny partial damage (<1/3 area) so encodeBatches runs,
	// skipping encodeComputeCull, while r.indirect.epoch must advance (1 -> 2).
	sc.FreeChunk(chunks[5])
	ch5 := make([]scene.Primitive, 0, 26)
	for k := range 13 {
		pxOff := float32(k%3) * 2
		ch5 = append(ch5,
			scene.InlineRectPrimitive(0, 2+pxOff, 62, 18, 8, [4]float32{}, 0, scene.PackRGBA8(240, 80, 40, 255)),
			scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot0.Page), 24+pxOff, 62, 8, 8, float32(slot0.X), float32(slot0.Y), 8, 8, 0, pInk),
		)
	}
	chunks[5] = sc.AllocChunk(0, 1005, ch5)
	plan2 := sc.Compile(vp, 1, 1)
	if !plan2.IndirectDirty {
		t.Fatalf("expected Frame 2 IndirectDirty=true after FreeChunk+AllocChunk")
	}
	plan2Part := *plan2
	plan2Part.FullDamage = false
	plan2Part.DamageRects = []image.Rectangle{image.Rect(0, 60, 40, 74)}
	plan2Part.DamageUnion = image.Rect(0, 60, 40, 74)
	if _, err := r.Render(&plan2Part, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if r.indirect.epoch != 2 {
		t.Fatalf("Frame 2 partial-damage render must advance indirect.epoch to 2, got %d", r.indirect.epoch)
	}

	// Frame 3: full damage with IndirectDirty=false must see epoch=2, re-upload indices, and match reference.
	plan3 := *plan2
	plan3.FullDamage = true
	plan3.IndirectDirty = false
	plan3.BufferAge = 0
	if _, err := r.Render(&plan3, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planRef := plan3
	planRef.Flags &^= scene.PlanHasIndirect
	if _, err := rRef.Render(&planRef, res); err != nil {
		t.Fatal(err)
	}
	if err := rRef.Present(); err != nil {
		t.Fatal(err)
	}

	pixGot := make([]byte, w*h*4)
	pixWant := make([]byte, w*h*4)
	r.Readback(pixGot)
	rRef.Readback(pixWant)
	if !bytes.Equal(pixGot, pixWant) {
		t.Fatal("stale indirect index epoch after partial damage caused Vulkan/MoltenVK pixel mismatch vs reference")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanDirectIndexedGroupCollapseParity(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()

	const w, h = 256, 256
	vp := image.Rect(0, 0, w, h)
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 4})
	slot0, _ := at.Alloc(16, 16, 1)
	slot1, _ := at.Alloc(16, 16, 1)
	px := make([]byte, 16*16)
	for i := range px {
		px[i] = 200
	}
	at.Put(slot0, px, 16)
	at.Put(slot1, px, 16)

	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.95, 0.95, 1, 1}})
	pBg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.08, 0.12, 0.22, 1}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, pBg, 0),
	})
	var chunks [80]scene.ChunkID
	for i := range 80 {
		y := float32((i % 20) * 12)
		x := float32((i / 20) * 60)
		sl := slot0
		if i%2 == 1 {
			sl = slot1
		}
		chunks[i] = sc.AllocChunk(0, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(0, x+2, y+2, 20, 8, [4]float32{}, 0, scene.PackRGBA8(60, 140, 220, 255)),
			scene.GlyphPrimitive(0, scene.AtlasMask, uint16(sl.Page), x+24, y+2, 8, 8, float32(sl.X), float32(sl.Y), 8, 8, 0, pInk),
		})
	}

	res := gpu.Resources{MaskAtlas: at}
	r, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Destroy()

	// Frame 1: mid-size scene (161 prims < 2048) collapses via useDirectIndexed when len(IndirectGroups) < len(Batches).
	plan1 := sc.Compile(vp, 1, 0)
	if plan1.Flags&scene.PlanHasIndirect == 0 || len(plan1.IndirectGroups) >= len(plan1.Batches) {
		t.Fatalf("expected collapsed IndirectGroups < Batches: groups=%d batches=%d flags=%v", len(plan1.IndirectGroups), len(plan1.Batches), plan1.Flags)
	}
	st1, err := r.Render(plan1, res)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if st1.Draws != uint32(len(plan1.IndirectGroups)) {
		t.Fatalf("Frame 1 Draws = %d, want collapsed IndirectGroups = %d (batches=%d)", st1.Draws, len(plan1.IndirectGroups), len(plan1.Batches))
	}
	if r.indirect.directEpoch != 1 {
		t.Fatalf("Frame 1 directEpoch = %d, want 1", r.indirect.directEpoch)
	}

	// Frame 2: swap chunk[5] via tiny partial damage (<1/3 area) -> directEpoch must still advance to 2.
	sc.FreeChunk(chunks[5])
	chunks[5] = sc.AllocChunk(0, 1005, []scene.Primitive{
		scene.InlineRectPrimitive(0, 2, 62, 20, 8, [4]float32{}, 0, scene.PackRGBA8(240, 80, 40, 255)),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot0.Page), 24, 62, 8, 8, float32(slot0.X), float32(slot0.Y), 8, 8, 0, pInk),
	})
	plan2 := sc.Compile(vp, 1, 1)
	plan2Part := *plan2
	plan2Part.FullDamage = false
	plan2Part.DamageRects = []image.Rectangle{image.Rect(0, 60, 40, 74)}
	plan2Part.DamageUnion = image.Rect(0, 60, 40, 74)
	if _, err := r.Render(&plan2Part, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if r.indirect.directEpoch != 2 {
		t.Fatalf("Frame 2 directEpoch = %d, want 2", r.indirect.directEpoch)
	}

	// Frame 3: full damage with IndirectDirty=false must re-upload direct indices cleanly and match reference.
	plan3 := *plan2
	plan3.FullDamage = true
	plan3.IndirectDirty = false
	plan3.BufferAge = 0
	st3, err := r.Render(&plan3, res)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if st3.Draws != uint32(len(plan3.IndirectGroups)) {
		t.Fatalf("Frame 3 Draws = %d, want %d", st3.Draws, len(plan3.IndirectGroups))
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planRef := plan3
	planRef.Flags &^= scene.PlanHasIndirect
	if _, err := rRef.Render(&planRef, res); err != nil {
		t.Fatal(err)
	}
	if err := rRef.Present(); err != nil {
		t.Fatal(err)
	}

	pixGot := make([]byte, w*h*4)
	pixWant := make([]byte, w*h*4)
	r.Readback(pixGot)
	rRef.Readback(pixWant)
	if !bytes.Equal(pixGot, pixWant) {
		t.Fatal("direct indexed group collapse pixel mismatch vs batch reference on MoltenVK")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanSpecClipAndEarlyZParity(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	const w, h = 128, 128
	devVal, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions(val): %v", err)
	}
	defer devVal.Close()
	rVal, err := NewOffscreenRenderer(devVal, w, h, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer(val): %v", err)
	}
	defer rVal.Destroy()

	// Verify SPEC_HAS_CLIP=1 (scissored layers) + SPEC_HAS_CLIP=0 + Early-Z parity against software.
	scEZ := scene.NewScene(nil)
	scEZ.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for li := range 3 {
		lay, _ := scEZ.Layers().Alloc(scene.LayerDesc{Parent: 0, Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		scEZ.AllocChunk(lay, int32(li), []scene.Primitive{
			scene.InlineRectPrimitive(lay, float32(li*8), float32(li*8), 96, 96, [4]float32{}, 0, scene.PackRGBA8(uint8(40+li*60), uint8(80+li*40), uint8(160-li*30), 255)),
		})
	}
	clippedLay, _ := scEZ.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.IdentityTransform(),
		ClipBounds: driver.RectF{X: 16, Y: 16, W: 40, H: 40},
		Opacity:    1,
		Flags:      scene.LayerVisible,
	})
	scEZ.AllocChunk(clippedLay, 10, []scene.Primitive{
		scene.InlineRectPrimitive(clippedLay, 20, 20, 48, 48, [4]float32{6, 6, 6, 6}, 0, scene.PackRGBA8(220, 50, 90, 180)),
	})
	planEZ := scEZ.Compile(image.Rect(0, 0, w, h), 1, 0)
	if planEZ.Flags&scene.PlanHasOpaqueEarlyZ == 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ set, flags=%v", planEZ.Flags)
	}
	if _, err := rVal.Render(planEZ, gpu.Resources{}); err != nil {
		t.Fatalf("Render(EarlyZ): %v", err)
	}
	if err := rVal.Present(); err != nil {
		t.Fatalf("Present(EarlyZ): %v", err)
	}
	ezPix := make([]byte, w*h*4)
	if _, _, _, ok := rVal.Readback(ezPix); !ok {
		t.Fatal("Readback(EarlyZ) failed")
	}
	if errs := devVal.ValidationErrors(); errs != 0 {
		t.Fatalf("EarlyZ validation errors = %d, want 0", errs)
	}
	sw := software.NewRenderer(w, h, 1)
	if _, err := sw.Render(planEZ, gpu.Resources{}); err != nil {
		t.Fatalf("software Render(EarlyZ): %v", err)
	}
	swPix := make([]byte, w*h*4)
	if _, _, _, ok := sw.Readback(swPix); !ok {
		t.Fatal("software Readback(EarlyZ) failed")
	}
	maxD := 0
	for i := range ezPix {
		d := int(ezPix[i]) - int(swPix[i])
		if d < 0 {
			d = -d
		}
		if d > maxD {
			maxD = d
		}
	}
	if maxD > 1 {
		t.Fatalf("SPEC_HAS_CLIP/EarlyZ vs software maxDelta = %d, want <= 1", maxD)
	}
}

func TestWSIPresentModeSelection(t *testing.T) {
	allModes := presentModeMaskImmediate | presentModeMaskMailbox | presentModeMaskFIFO
	fifoAndMailbox := presentModeMaskMailbox | presentModeMaskFIFO

	if got := selectPresentMode(allModes, vkPresentModeFIFOKHR, false, true); got != vkPresentModeMailboxKHR {
		t.Fatalf("displayLink paced mode = %d, want MAILBOX (%d)", got, vkPresentModeMailboxKHR)
	}
	if got := selectPresentMode(presentModeMaskFIFO, vkPresentModeFIFOKHR, false, true); got != vkPresentModeFIFOKHR {
		t.Fatalf("displayLink paced without MAILBOX = %d, want FIFO (%d)", got, vkPresentModeFIFOKHR)
	}
	if got := selectPresentMode(allModes, vkPresentModeFIFOKHR, false, false); got != vkPresentModeFIFOKHR {
		t.Fatalf("non-displayLink mode = %d, want FIFO (%d)", got, vkPresentModeFIFOKHR)
	}
	if got := selectPresentMode(allModes, vkPresentModeFIFOKHR, true, true); got != vkPresentModeImmediateKHR {
		t.Fatalf("uncapped mode with IMMEDIATE = %d, want IMMEDIATE (%d)", got, vkPresentModeImmediateKHR)
	}
	if got := selectPresentMode(fifoAndMailbox, vkPresentModeFIFOKHR, true, false); got != vkPresentModeMailboxKHR {
		t.Fatalf("uncapped mode without IMMEDIATE = %d, want MAILBOX (%d)", got, vkPresentModeMailboxKHR)
	}
	if got := selectPresentMode(0, vkPresentModeImmediateKHR, false, false); got != vkPresentModeImmediateKHR {
		t.Fatalf("fallback mode 0 (IMMEDIATE) = %d, want %d", got, vkPresentModeImmediateKHR)
	}
}

func TestWSIDeferredResizeCoalescing(t *testing.T) {
	dev := &Device{}
	r := &Renderer{
		dev:    dev,
		width:  100,
		height: 80,
		scale:  1,
		wsi: vkSwapchainState{
			surface:    1,
			swapchain:  42,
			width:      100,
			height:     80,
			images:     []vkImage{1, 2, 3},
			layouts:    []uint32{vkImageLayoutPresentSrcKHR, vkImageLayoutPresentSrcKHR, vkImageLayoutPresentSrcKHR},
			lastFrames: []uint64{1, 2, 3},
		},
	}
	r.frameSeq.Store(3)

	if age := r.BufferAge(); age != 3 {
		t.Fatalf("initial WSI BufferAge = %d, want 3", age)
	}
	// Rapid Resize calls must coalesce into wsiDirty without touching the swapchain yet.
	for i := 1; i <= 5; i++ {
		if err := r.Resize(100+i*16, 80+i*12, 2); err != nil {
			t.Fatalf("Resize #%d: %v", i, err)
		}
	}
	if !r.wsiDirty {
		t.Fatal("expected wsiDirty=true after WSI Resize")
	}
	if r.wsi.swapchain != 42 {
		t.Fatalf("swapchain changed eagerly to %d, want deferred rebuild", r.wsi.swapchain)
	}
	if r.width != 180 || r.height != 140 || r.scale != 2 {
		t.Fatalf("deferred target = %dx%d @ %.1f, want 180x140 @ 2.0", r.width, r.height, r.scale)
	}
	if age := r.BufferAge(); age != 0 {
		t.Fatalf("BufferAge while wsiDirty = %d, want 0", age)
	}
	if !r.Ready(nil) {
		t.Fatal("expected Ready=true while wsiDirty so Render rebuilds swapchain")
	}
}
