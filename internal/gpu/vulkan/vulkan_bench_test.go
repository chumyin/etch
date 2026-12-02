//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/platform"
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
	if res := r.cs.call1(r.dev.dp.endCommandBuffer, cmd); res != vkSuccess {
		return vkErr("vkEndCommandBuffer", res)
	}
	fence := r.inFlightFences[slot]
	if res := r.cs.call3(r.dev.dp.resetFences, r.dev.dev, 1, uintptr(unsafe.Pointer(&r.inFlightFences[slot]))); res != vkSuccess {
		return vkErr("vkResetFences", res)
	}
	r.siScratch = vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &r.cmds[slot],
	}
	r.dev.queueMu.Lock()
	res := r.cs.call4(r.dev.dp.queueSubmit, r.dev.queue, 1, uintptr(unsafe.Pointer(&r.siScratch)), uintptr(fence))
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
		r.SetResidency(platform.ResidencyTier1A)
		r.SetResidency(platform.ResidencyTier1B)
		r.SetResidency(platform.ResidencyHidden)
		r.SetResidency(platform.ResidencyActive)
	}
}
