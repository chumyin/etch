//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func buildVulkanBenchScene1000() (*scene.Scene, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 512, MaxPages: 4})
	gSlot, _ := maskAtlas.Alloc(10, 14, 1)
	pix := make([]byte, 10*14)
	for i := range pix {
		pix[i] = 240
	}
	maskAtlas.Put(gSlot, pix, 10)

	pCard, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.18, 0.21, 0.27, 1}})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.35}})

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for chunkIdx := range 10 {
		prims := make([]scene.Primitive, 0, 100)
		for j := range 50 {
			n := chunkIdx*50 + j
			x := float32((n % 25) * 75)
			y := float32((n / 25) * 52)
			prims = append(prims,
				scene.ShadowPrimitive(0, x, y, 64, 40, [4]float32{6, 6, 6, 6}, 6, 0, pShadow),
				scene.RectPrimitive(0, x, y, 64, 40, [4]float32{6, 6, 6, 6}, 0, pCard, 0),
			)
		}
		sc.AllocChunk(0, int32(chunkIdx), prims)
	}
	sc.AllocChunk(0, 100, []scene.Primitive{
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 20, 20, 10, 14, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk),
	})
	return sc, gpu.Resources{MaskAtlas: maskAtlas}
}

func submitAsyncOffscreen(r *Renderer) error {
	cmd := r.curCmd
	r.curCmd = 0
	slot := r.curSlot
	if res := vkCall1(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return vkErr("vkEndCommandBuffer", res)
	}
	fence := r.inFlightFences[slot]
	if res := vkCall3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot]))); res != vkSuccess {
		return vkErr("vkResetFences", res)
	}
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	r.dev.queueMu.Lock()
	res := vkCall4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
	if res == vkSuccess {
		r.slotPending[slot] = true
	}
	r.dev.queueMu.Unlock()
	return vkErr("vkQueueSubmit", res)
}

func BenchmarkVulkanEncodeSteadyFrame1000Prims(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 1920, 1080, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	sc, res := buildVulkanBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	for range maxInFlight {
		_, _ = r.Render(plan, res)
		_ = r.Present()
	}

	steady := *plan
	steady.FullDamage = false
	steady.BufferAge = 1
	steady.DamageRects = []image.Rectangle{image.Rect(0, 0, 1920, 1080)}
	steady.LayersDirty = false
	steady.LayerDirty = nil
	steady.SlabReallocated = false
	steady.SlabDirty = nil
	steady.ParamDirty = nil
	steady.ClipsDirty = false
	steady.BrushDirty = nil
	steady.StopsDirty = false
	steady.Transforms3DDirty = false

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Render(&steady, res); err != nil {
			b.Fatal(err)
		}
		if err := submitAsyncOffscreen(r); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVulkanAtlasUploadB1(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 256, 256, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	pa := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 256, MaxPageSize: 512, MaxPages: 4})
	slot, _ := pa.Alloc(64, 64, 1)
	rgba := make([]byte, 64*64*4)
	for i := range rgba {
		rgba[i] = byte(i)
	}
	res := gpu.Resources{ColorAtlas: pa}
	plan := &scene.FramePlan{
		Viewport:    image.Rect(0, 0, 256, 256),
		Scale:       1,
		FullDamage:  false,
		BufferAge:   1,
		DamageRects: []image.Rectangle{image.Rect(0, 0, 16, 16)},
		Layers:      []scene.LayerGPU{{Opacity: 1, Flags: scene.LayerGPUFlagVisible}},
	}
	for range maxInFlight {
		pa.Put(slot, rgba, 256)
		_, _ = r.Render(plan, res)
		_ = r.Present()
	}

	b.SetBytes(int64(len(rgba)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pa.Put(slot, rgba, 256)
		if _, err := r.Render(plan, res); err != nil {
			b.Fatal(err)
		}
		if err := submitAsyncOffscreen(r); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVulkanBackdropBlurB5(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 1280, 720, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 1280, 720, [4]float32{}, 0, scene.PackRGBA8(24, 30, 48, 255)),
		scene.InlineRectPrimitive(0, 100, 100, 400, 300, [4]float32{8, 8, 8, 8}, 0, scene.PackRGBA8(220, 80, 120, 255)),
		scene.BackdropBlurPrimitive(0, 200, 160, 500, 320, [4]float32{16, 16, 16, 16}, 12),
	})
	plan := sc.Compile(image.Rect(0, 0, 1280, 720), 1, 0)
	for range maxInFlight {
		_, _ = r.Render(plan, gpu.Resources{})
		_ = r.Present()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r.Render(plan, gpu.Resources{})
		_ = r.Present()
	}
}

func BenchmarkVulkanResidencyCycle(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 256, 256, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	sc, res := buildVulkanBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, 256, 256), 1, 0)
	_, _ = r.Render(plan, res)
	_ = r.Present()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.SetResidency(driver.ResidencyTier1A)
		r.SetResidency(driver.ResidencyTier1B)
		r.SetResidency(driver.ResidencyHidden)
		r.SetResidency(driver.ResidencyActive)
	}
}

func buildVulkanOverdrawScene4K() (*scene.Scene, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 128, MaxPageSize: 256, MaxPages: 2})
	gSlot, _ := maskAtlas.Alloc(12, 16, 1)
	pix := make([]byte, 12*16)
	for i := range pix {
		pix[i] = 220
	}
	maskAtlas.Put(gSlot, pix, 12)
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.96, 0.97, 0.99, 1}})

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for li := range 5 {
		lay, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Transform: scene.IdentityTransform(),
			Opacity:   1,
			Flags:     scene.LayerVisible,
		})
		colA := scene.PackRGBA8(uint8(24+li*20), uint8(32+li*18), uint8(52+li*16), 255)
		colB := scene.PackRGBA8(uint8(30+li*20), uint8(40+li*18), uint8(64+li*16), 255)
		sc.AllocChunk(lay, int32(li*2), []scene.Primitive{
			scene.InlineRectPrimitive(lay, 0, 0, 2560, 1440, [4]float32{}, 0, colA),
			scene.InlineRectPrimitive(lay, 40, 40, 2480, 1360, [4]float32{}, 0, colB),
		})
	}
	topPrims := make([]scene.Primitive, 0, 65)
	topPrims = append(topPrims, scene.InlineRectPrimitive(0, 80, 80, 640, 180, [4]float32{12, 12, 12, 12}, 0, scene.PackRGBA8(16, 24, 40, 180)))
	for i := range 64 {
		topPrims = append(topPrims, scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), float32(100+i*14), 120, 12, 16, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk))
	}
	sc.AllocChunk(0, 100, topPrims)
	return sc, gpu.Resources{MaskAtlas: maskAtlas}
}

func BenchmarkVulkanOverdraw5Layers4K(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 2560, 1440, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	sc, res := buildVulkanOverdrawScene4K()
	plan := sc.Compile(image.Rect(0, 0, 2560, 1440), 1, 0)
	for range maxInFlight {
		_, _ = r.Render(plan, res)
		_ = r.Present()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Render(plan, res); err != nil {
			b.Fatal(err)
		}
		if err := r.Present(); err != nil {
			b.Fatal(err)
		}
	}
}

func buildVulkanFragmented10kScene() (*scene.Scene, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 8})
	var slots [4]atlas.Slot
	pix := make([]byte, 20*20)
	for i := range pix {
		pix[i] = 240
	}
	for p := range 4 {
		slot, _ := maskAtlas.Alloc(20, 20, 1)
		maskAtlas.Put(slot, pix, 20)
		slots[p] = slot
	}
	pRect, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.18, 0.24, 0.34, 1}})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.94, 0.96, 1.0, 1}})

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for cIdx := range 200 {
		prims := make([]scene.Primitive, 0, 50)
		for j := range 25 {
			n := cIdx*25 + j
			x := float32((n % 95) * 20)
			y := float32((n / 95) * 20)
			sl := slots[n&3]
			prims = append(prims,
				scene.RectPrimitive(0, x, y, 16, 16, [4]float32{}, 0, pRect, 0),
				scene.GlyphPrimitive(0, scene.AtlasMask, uint16(sl.Page), x+2, y+2, 12, 12, float32(sl.X), float32(sl.Y), float32(sl.W), float32(sl.H), 0, pInk),
			)
		}
		sc.AllocChunk(0, int32(cIdx), prims)
	}
	return sc, gpu.Resources{MaskAtlas: maskAtlas}
}

func BenchmarkVulkanFragmented10kPrims(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 1920, 1080, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	sc, res := buildVulkanFragmented10kScene()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	for range maxInFlight {
		_, _ = r.Render(plan, res)
		_ = r.Present()
	}

	steady := *plan
	steady.FullDamage = false
	steady.BufferAge = 1
	steady.DamageRects = []image.Rectangle{image.Rect(0, 0, 1920, 1080)}
	steady.LayersDirty = false
	steady.LayerDirty = nil
	steady.SlabReallocated = false
	steady.SlabDirty = nil
	steady.ParamDirty = nil
	steady.ClipsDirty = false
	steady.BrushDirty = nil
	steady.StopsDirty = false
	steady.Transforms3DDirty = false

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Render(&steady, res); err != nil {
			b.Fatal(err)
		}
		if err := submitAsyncOffscreen(r); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVulkanRendererCreateDestroy(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r, err := NewOffscreenRenderer(dev, 640, 480, 1)
		if err != nil {
			b.Fatal(err)
		}
		r.Destroy()
	}
}

func BenchmarkVulkanSlabSyncSteady(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	slabs, err := newVKSlabRing(dev)
	if err != nil {
		b.Fatal(err)
	}
	defer slabs.destroy()

	sc, _ := buildVulkanBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	for slot := range maxInFlight {
		slabs.syncSlot(slot, plan)
	}
	steady := *plan
	steady.LayersDirty = false
	steady.LayerDirty = nil
	steady.SlabReallocated = false
	steady.SlabDirty = nil
	steady.ParamDirty = nil
	steady.ClipsDirty = false
	steady.BrushDirty = nil
	steady.StopsDirty = false
	steady.Transforms3DDirty = false
	steady.CurvesDirty = false

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slabs.syncSlot(i%maxInFlight, &steady)
	}
}

func BenchmarkVulkanBindlessAtlasSync(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()
	if !dev.hasBindless {
		b.Skip("bindless descriptors unsupported")
	}

	r, err := NewOffscreenRenderer(dev, 128, 128, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	sc, res := buildVulkanFragmented10kScene()
	plan := sc.Compile(image.Rect(0, 0, 128, 128), 1, 0)
	for range maxInFlight {
		_, _ = r.Render(plan, res)
		_ = r.Present()
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if ds := r.store.syncBindlessAtlas(i%maxInFlight, scene.AtlasMask); ds == 0 {
			b.Fatal("expected non-zero bindless atlas descriptor set")
		}
	}
}

func BenchmarkVulkanStagingCopy16KB(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	store, err := newVKUploadStore(dev)
	if err != nil {
		b.Fatal(err)
	}
	defer store.destroy()

	const size = 64 * 64 * 4
	pix := make([]byte, size)
	for i := range pix {
		pix[i] = byte(i)
	}
	store.beginUploads(0, 0)
	_, _, ptr, ok := store.allocStaging(size)
	if !ok || ptr == nil {
		b.Fatal("allocStaging failed")
	}

	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copyPixelsToStaging(ptr, pix, 64*4, 64, 64*4)
	}
}

func BenchmarkVulkanEncodeMultiBatch256Draws(b *testing.B) {
	if err := loadVulkanLoader(); err != nil {
		b.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDevice()
	if err != nil {
		b.Fatal(err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 128, 128, 1)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Destroy()

	// 256 distinct scissored layers with tiny 4x4 rects so GPU fill is negligible
	// and CPU command recording (clip resolution, batchScreenRect, FFI) dominates.
	sc := scene.NewScene(nil)
	pCard, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.4, 0.7, 0.8}})
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for i := range 256 {
		x := float32((i % 16) * 8)
		y := float32((i / 16) * 8)
		lay, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:     0,
			Transform:  scene.IdentityTransform(),
			ClipBounds: driver.RectF{X: float64(x), Y: float64(y), W: 6, H: 6},
			Opacity:    1,
			Flags:      scene.LayerVisible,
		})
		sc.AllocChunk(lay, int32(i), []scene.Primitive{
			scene.RectPrimitive(lay, x, y, 4, 4, [4]float32{1, 1, 1, 1}, 0, pCard, 0),
		})
	}
	plan := sc.Compile(image.Rect(0, 0, 128, 128), 1, 0)
	for range maxInFlight {
		_, _ = r.Render(plan, gpu.Resources{})
		_ = r.Present()
	}

	steady := *plan
	steady.FullDamage = false
	steady.BufferAge = 1
	steady.DamageRects = []image.Rectangle{image.Rect(0, 0, 128, 128)}
	steady.LayersDirty = false
	steady.LayerDirty = nil
	steady.SlabReallocated = false
	steady.SlabDirty = nil
	steady.ParamDirty = nil
	steady.ClipsDirty = false
	steady.BrushDirty = nil
	steady.StopsDirty = false
	steady.Transforms3DDirty = false
	steady.CurvesDirty = false

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Render(&steady, gpu.Resources{}); err != nil {
			b.Fatal(err)
		}
		if err := submitAsyncOffscreen(r); err != nil {
			b.Fatal(err)
		}
	}
}
