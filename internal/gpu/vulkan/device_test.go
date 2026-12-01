//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

func TestVulkanDeviceCreationAndValidation(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()

	// Verify lock-free PSO cache compiles stencil write + blur + SDF + subpixel pipelines cleanly.
	for _, kind := range []psoKind{
		psoSDF, psoSDFRich, psoGlyphSubpixel, psoBlurDown, psoBlurUp, psoBackdropComposite, psoStencilWrite, psoStencilWriteSDF,
	} {
		stMode := uint8(stencilModeNone)
		if kind == psoStencilWrite || kind == psoStencilWriteSDF {
			stMode = stencilModeDisabled
		}
		pso, err := dev.pipeline(kind, vkFormatR8G8B8A8Unorm, stMode)
		if err != nil || pso == 0 {
			t.Fatalf("pipeline(%d) failed: pso=%d err=%v", kind, pso, err)
		}
	}
	t.Logf("hasDualSrcBlend=%v hasIncrementalPresent=%v unifiedMemory=%v",
		dev.hasDualSrcBlend, dev.hasIncrementalPresent, dev.unifiedMemory)

	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}

func TestVulkanSlabRingAndResidency(t *testing.T) {
	if err := loadVulkanLoader(); err != nil {
		t.Skipf("Vulkan unavailable: %v", err)
	}
	dev, err := NewDeviceWithOptions(DeviceOptions{Validation: true})
	if err != nil {
		t.Fatalf("NewDeviceWithOptions: %v", err)
	}
	defer dev.Close()

	slabs, err := newVKSlabRing(dev)
	if err != nil {
		t.Fatalf("newVKSlabRing: %v", err)
	}
	defer slabs.destroy()

	store, err := newVKUploadStore(dev)
	if err != nil {
		t.Fatalf("newVKUploadStore: %v", err)
	}
	defer store.destroy()

	plan := &scene.FramePlan{
		Viewport:    image.Rect(0, 0, 128, 128),
		Scale:       1,
		LayersDirty: true,
		Layers:      []scene.LayerGPU{{Opacity: 1, Flags: scene.LayerGPUFlagVisible}},
		Primitives:  []scene.Primitive{scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255))},
		Params:      []scene.ParamEntry{{Color: [4]float32{1, 1, 1, 1}}},
	}
	slabs.syncSlot(0, plan)
	slabs.syncSlot(1, plan)
	slabs.syncSlot(2, plan)

	pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	slot, ok := pa.Alloc(16, 16, 1)
	if !ok {
		t.Fatal("atlas Alloc failed")
	}
	pix := make([]byte, 16*16)
	pa.Put(slot, pix, 16)

	var sync gpu.AtlasSync
	// Allocate command pool & buffer to test EnsurePage + staging upload barrier cleanly.
	cpCI := vkCommandPoolCreateInfo{
		SType:            vkStructureTypeCommandPoolCreateInfo,
		Flags:            vkCommandPoolCreateResetCommandBufferBit,
		QueueFamilyIndex: dev.qFamily,
	}
	var cp vkCommandPool
	if res := dev.cs.call4(dev.dp.createCommandPool, dev.dev, uintptr(unsafe.Pointer(&cpCI)), 0, uintptr(unsafe.Pointer(&cp))); res != vkSuccess {
		t.Fatalf("vkCreateCommandPool failed: %d", res)
	}
	defer dev.cs.call3(dev.dp.destroyCommandPool, dev.dev, uintptr(cp), 0)

	cbAI := vkCommandBufferAllocateInfo{
		SType:              vkStructureTypeCommandBufferAllocateInfo,
		CommandPool:        cp,
		Level:              vkCommandBufferLevelPrimary,
		CommandBufferCount: 1,
	}
	var cmd vkCommandBuffer
	if res := dev.cs.call3(dev.dp.allocateCommandBuffers, dev.dev, uintptr(unsafe.Pointer(&cbAI)), uintptr(unsafe.Pointer(&cmd))); res != vkSuccess {
		t.Fatalf("vkAllocateCommandBuffers failed: %d", res)
	}
	beginInfo := vkCommandBufferBeginInfo{
		SType: vkStructureTypeCommandBufferBeginInfo,
		Flags: vkCommandBufferUsageOneTimeSubmitBit,
	}
	dev.cs.call2(dev.dp.beginCommandBuffer, cmd, uintptr(unsafe.Pointer(&beginInfo)))
	store.beginUploads(cmd, 0)
	sync.SyncKind(scene.AtlasMask, pa, store)
	store.endUploads()
	dev.cs.call1(dev.dp.endCommandBuffer, cmd)

	// Submit and wait idle before releasing residency.
	waitIdle := func() {
		dev.queueMu.Lock()
		dev.cs.call1(dev.dp.queueWaitIdle, dev.queue)
		dev.queueMu.Unlock()
	}
	si := vkSubmitInfo{
		SType:              vkStructureTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    &cmd,
	}
	dev.queueMu.Lock()
	if res := dev.cs.call4(dev.dp.queueSubmit, dev.queue, 1, uintptr(unsafe.Pointer(&si)), 0); res != vkSuccess {
		dev.queueMu.Unlock()
		t.Fatalf("vkQueueSubmit failed: %d", res)
	}
	dev.cs.call1(dev.dp.queueWaitIdle, dev.queue)
	dev.queueMu.Unlock()

	if ds := store.atlasDescriptor(scene.AtlasMask, slot.Page); ds == 0 {
		t.Fatal("expected non-zero atlas descriptor set")
	}

	released := applyResidency(dev, platform.ResidencyLowMemory, 100, store, &sync, waitIdle)
	if released == 0 {
		t.Fatal("expected non-zero released memory on ResidencyLowMemory")
	}
	if errs := dev.ValidationErrors(); errs != 0 {
		t.Fatalf("Vulkan validation errors = %d, want 0", errs)
	}
}
