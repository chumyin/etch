//go:build darwin

package metal

import (
	"image"
	"sync"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func TestDevicePSOCacheMultiFormat(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	formats := []uint64{mtlPixelFormatBGRA8Unorm, mtlPixelFormatRGBA8Unorm, mtlPixelFormatRGBA16Float}
	for _, pf := range formats {
		for _, cls := range []scene.ShaderClass{
			scene.ShaderSDF, scene.ShaderSDFRich, scene.ShaderGlyphMask, scene.ShaderGlyphColor,
			scene.ShaderGlyphSubpixel, scene.ShaderImage,
			scene.ShaderBackdropBlur, scene.ShaderClipMask,
		} {
			pso1, err := dev.pipelineForClass(cls, pf, mtlPixelFormatStencil8)
			if err != nil || pso1 == 0 {
				t.Fatalf("pipelineForClass(%v, %d) failed: %v", cls, pf, err)
			}
			pso2, err := dev.pipelineForClass(cls, pf, mtlPixelFormatStencil8)
			if err != nil || pso2 != pso1 {
				t.Fatalf("PSO cache miss on (%v, %d)", cls, pf)
			}
		}
	}
}

func TestUMATripleBufferDirtyAccumulation(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	ring := newUMASlabRing(dev.mtlDev)
	defer ring.destroy()

	p1 := scene.InlineRectPrimitive(0, 10, 10, 20, 20, [4]float32{}, 0, scene.PackRGBA8(1, 2, 3, 255))
	p2 := scene.InlineRectPrimitive(0, 30, 30, 20, 20, [4]float32{}, 0, scene.PackRGBA8(4, 5, 6, 255))
	p3 := scene.InlineRectPrimitive(0, 50, 50, 20, 20, [4]float32{}, 0, scene.PackRGBA8(7, 8, 9, 255))

	plan := &scene.FramePlan{
		Primitives:  []scene.Primitive{p1, p2},
		Layers:      []scene.LayerGPU{{Opacity: 1}},
		Params:      []scene.ParamEntry{{Color: [4]float32{0, 0, 0, 0}}, {Color: [4]float32{1, 0, 0, 1}}},
		LayersDirty: true,
	}
	// Frame 0 -> slot 0 syncs full.
	ring.syncSlot(0, plan)

	// Frame 1 modifies prim[1] -> slot 1 syncs full (since first time), slot 0 queues SlabDirty.
	p2b := p2
	p2b.InlineColor = scene.PackRGBA8(99, 88, 77, 255)
	plan.Primitives[1] = p2b
	plan.SlabDirty = []scene.SlabRange{{Start: 1, Count: 1}}
	plan.ParamDirty = nil
	plan.LayersDirty = false
	ring.syncSlot(1, plan)

	// Frame 2 cycles back to slot 0 while prim[0] also changes -> slot 0 MUST apply both queued prim[1]=p2b AND prim[0]=p3!
	plan.Primitives[0] = p3
	plan.SlabDirty = []scene.SlabRange{{Start: 0, Count: 1}}
	ring.syncSlot(0, plan)

	got0 := unsafe.Slice((*scene.Primitive)(ring.prims[0].ptr), 2)
	if got0[0].InlineColor != p3.InlineColor || got0[1].InlineColor != p2b.InlineColor {
		t.Fatalf("ring slot 0 stale after dirty accumulation: got=(%#x,%#x) want=(%#x,%#x)",
			got0[0].InlineColor, got0[1].InlineColor, p3.InlineColor, p2b.InlineColor)
	}
}

func TestB1StagedPrivateAtlasAndResidencyPurge(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	store := newStagedUploadStoreWithMode(dev.mtlDev, false)
	defer store.destroy()

	pa := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	slot, _ := pa.Alloc(4, 4, 1)
	rgba := make([]byte, 4*4*4)
	for i := 0; i < len(rgba); i += 4 {
		rgba[i+0] = 0xAA
		rgba[i+1] = 0xBB
		rgba[i+2] = 0xCC
		rgba[i+3] = 0xFF
	}
	pa.Put(slot, rgba, 16)

	cmd := msg0(dev.queue, selCommandBuffer)
	store.beginFrame(cmd, 0)
	var atlasSync gpu.AtlasSync
	st := atlasSync.SyncKind(scene.AtlasColor, pa, store)
	store.endBlitIfOpen()
	msg0(cmd, selCommit)
	msg0(cmd, selWaitUntilCompleted)

	if st.FullPages != 0 || st.PartialRects != 1 || store.frameCopies != 1 {
		t.Fatalf("expected 1 B1 initial partial page blit copy, sync=%+v copies=%d", st, store.frameCopies)
	}

	// Read back from MTLStorageModePrivate atlas texture to confirm staged blit succeeded.
	tex := store.atlasTexture(scene.AtlasColor, uint16(slot.Page))
	if tex == 0 {
		t.Fatal("atlasTexture returned 0")
	}
	out := make([]byte, 64)
	readBuf := msg2(dev.mtlDev, selNewBufferWithLengthOptions, 64, uintptr(mtlResourceStorageModeShared))
	defer releaseObj(readBuf)

	cmd2 := msg0(dev.queue, selCommandBuffer)
	blit2 := msg0(cmd2, selBlitCommandEncoder)
	blitCopyTextureToBuffer(blit2, tex, 0, 0, mtlOrigin{uint64(slot.X), uint64(slot.Y), 0}, mtlSize{4, 4, 1}, readBuf, 0, 16, 64)
	msg0(blit2, selEndEncoding)
	msg0(cmd2, selCommit)
	msg0(cmd2, selWaitUntilCompleted)

	copy(out, unsafe.Slice((*byte)(msgPtr0(readBuf, selContents)), 64))
	for i := range out {
		if out[i] != rgba[i] {
			t.Fatalf("staged private texture mismatch at byte %d: got %02x want %02x", i, out[i], rgba[i])
		}
	}

	// Exercise ResidencyHidden -> mark purgeable Volatile, then simulate Empty + Active recovery.
	slabs := newUMASlabRing(dev.mtlDev)
	defer slabs.destroy()
	slabs.prims[0].ensure(dev.mtlDev, 1024)

	purgeBytes, _ := applyResidency(driver.ResidencyHidden, 10, 0, &slabs, store, &atlasSync)
	if purgeBytes == 0 {
		t.Fatal("expected non-zero purgeable byte count under ResidencyHidden")
	}
	applyResidency(driver.ResidencyActive, 11, 0, &slabs, store, &atlasSync)
	_ = image.Rect(0, 0, 4, 4)
}

func TestDeviceLazyPSOCacheOnInit(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	dev.psoMu.RLock()
	initCount := len(dev.psos)
	dev.psoMu.RUnlock()
	if initCount != 0 {
		t.Fatalf("expected 0 eager PSOs on NewDevice, got %d", initCount)
	}

	pso1, err := dev.pipelineForClass(scene.ShaderSDF, mtlPixelFormatBGRA8Unorm, 0)
	if err != nil || pso1 == 0 {
		t.Fatalf("lazy pipelineForClass failed: %v", err)
	}
	dev.psoMu.RLock()
	afterOne := len(dev.psos)
	dev.psoMu.RUnlock()
	if afterOne != 1 {
		t.Fatalf("expected exactly 1 cached PSO after first draw lookup, got %d", afterOne)
	}

	pso2, err := dev.pipelineForClass(scene.ShaderSDF, mtlPixelFormatBGRA8Unorm, 0)
	if err != nil || pso2 != pso1 {
		t.Fatalf("repeat lookup missed cached PSO: %v (%x vs %x)", err, pso2, pso1)
	}
}

func TestUMASharedAtlasAndImageZeroBlitAndResidency(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()
	if !dev.hasUnifiedMemory {
		t.Skip("host Metal device does not report UnifiedMemory")
	}

	store := newStagedUploadStoreWithMode(dev.mtlDev, true)
	defer store.destroy()

	// 1. White fallback + Color/Mask atlases upload with zero blit commands or staging buffers.
	if wtex := store.ensureWhiteTex(); wtex == 0 {
		t.Fatal("ensureWhiteTex returned 0 in UMA mode")
	}
	paColor := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	cSlot, _ := paColor.Alloc(4, 4, 1)
	rgba := make([]byte, 4*4*4)
	for i := 0; i < len(rgba); i += 4 {
		rgba[i+0], rgba[i+1], rgba[i+2], rgba[i+3] = 0x11, 0x66, 0xCC, 0xFF
	}
	paColor.Put(cSlot, rgba, 16)

	paMask := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	mSlot, _ := paMask.Alloc(4, 4, 1)
	mask := []byte{10, 20, 30, 40, 50, 60, 70, 80, 90, 100, 110, 120, 130, 140, 150, 160}
	paMask.Put(mSlot, mask, 4)

	imgs := gpu.NewImageCache(1 << 20)
	imgs.Put(7, 4, 4, 16, gpu.FormatRGBA8Premul, rgba)

	store.beginFrame(0, 0)
	var atlasSync gpu.AtlasSync
	stColor := atlasSync.SyncKind(scene.AtlasColor, paColor, store)
	stMask := atlasSync.SyncKind(scene.AtlasMask, paMask, store)
	imgTex1 := store.ensureImage(imgs, 7, 1)
	store.endBlitIfOpen()

	if store.activeBlit != 0 || store.activeCmd != 0 {
		t.Fatalf("UMA shared upload unexpectedly opened Blit/Cmd: blit=%v cmd=%v", store.activeBlit, store.activeCmd)
	}
	for i := range store.stageBuf {
		if store.stageBuf[i].buf != 0 {
			t.Fatalf("UMA shared upload allocated unused staging buffer slot %d", i)
		}
	}
	if stColor.FullPages != 0 || stColor.PartialRects != 1 || stMask.FullPages != 0 || stMask.PartialRects != 1 || imgTex1 == 0 || store.frameCopies != 3 {
		t.Fatalf("unexpected UMA sync counts: color=%+v mask=%+v img=%v copies=%d", stColor, stMask, imgTex1, store.frameCopies)
	}

	// Verify shared texture contents directly via texGetBytes.
	gotColor := make([]byte, 64)
	texGetBytes(store.atlasTexture(scene.AtlasColor, uint16(cSlot.Page)), unsafe.Pointer(&gotColor[0]), 16,
		mtlRegion{Origin: mtlOrigin{X: uint64(cSlot.X), Y: uint64(cSlot.Y)}, Size: mtlSize{W: 4, H: 4, D: 1}}, 0)
	for i := range gotColor {
		if gotColor[i] != rgba[i] {
			t.Fatalf("UMA ColorAtlas byte %d = %02x, want %02x", i, gotColor[i], rgba[i])
		}
	}

	gotImg := make([]byte, 64)
	texGetBytes(imgTex1, unsafe.Pointer(&gotImg[0]), 16,
		mtlRegion{Size: mtlSize{W: 4, H: 4, D: 1}}, 0)
	for i := range gotImg {
		if gotImg[i] != rgba[i] {
			t.Fatalf("UMA Image byte %d = %02x, want %02x", i, gotImg[i], rgba[i])
		}
	}

	// 2. Updating image generation retires old shared texture rather than mutating it in place.
	rgba2 := make([]byte, 64)
	for i := 0; i < len(rgba2); i += 4 {
		rgba2[i+0], rgba2[i+3] = 0xEE, 0xFF
	}
	imgs.Put(7, 4, 4, 16, gpu.FormatRGBA8Premul, rgba2)
	imgTex2 := store.ensureImage(imgs, 7, 2)
	if imgTex2 == 0 || imgTex2 == imgTex1 || len(store.retiredObjs[0]) == 0 {
		t.Fatalf("image re-upload should retire old shared texture cleanly: t1=%v t2=%v retired=%d", imgTex1, imgTex2, len(store.retiredObjs[0]))
	}
	store.drainAllRetired()

	// 3. ResidencyHidden marks shared atlas/image textures Volatile and recovers cleanly on Active.
	slabs := newUMASlabRing(dev.mtlDev)
	defer slabs.destroy()
	slabs.prims[0].ensure(dev.mtlDev, 1024)
	purgeBytes, _ := applyResidency(driver.ResidencyHidden, 10, 0, &slabs, store, &atlasSync)
	if purgeBytes == 0 {
		t.Fatal("expected non-zero purgeable byte count for UMA shared textures under ResidencyHidden")
	}
	applyResidency(driver.ResidencyActive, 11, 0, &slabs, store, &atlasSync)
}

func TestMetalRendererZeroBlitOnUMA(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()
	if !dev.hasUnifiedMemory {
		t.Skip("host Metal device does not report UnifiedMemory")
	}

	r, err := NewOffscreenRenderer(dev, 64, 64, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()
	if !r.store.useSharedTextures {
		t.Skip("UMA shared textures disabled (ETCH_METAL_STAGED_BLIT or non-UMA device)")
	}

	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	ms, _ := maskAtlas.Alloc(4, 4, 1)
	maskAtlas.Put(ms, make([]byte, 16), 4)

	imgs := gpu.NewImageCache(1 << 20)
	pix := make([]byte, 16)
	pix[0], pix[3] = 255, 255
	imgs.Put(1, 2, 2, 8, gpu.FormatRGBA8Premul, pix)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(16, 20, 28, 255)),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(ms.Page), 8, 8, 4, 4, float32(ms.X), float32(ms.Y), 4, 4, 0, pInk),
		scene.ImagePrimitive(0, 1, 20, 20, 2, 2, 0, 0, 1, 1, 0, 0),
	})
	plan := sc.Compile(image.Rect(0, 0, 64, 64), 1, 0)
	res := gpu.Resources{MaskAtlas: maskAtlas, Images: imgs}
	if _, err := r.Render(plan, res); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Present: %v", err)
	}
	if r.store.activeBlit != 0 || r.store.stageBuf[0].buf != 0 {
		t.Fatalf("renderer opened Blit or allocated staging buffer on UMA: blit=%v stageBuf=%v", r.store.activeBlit, r.store.stageBuf[0].buf)
	}
}

func TestResidencyPurgedUMASlabBufferReallocates(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	r, err := NewOffscreenRenderer(dev, 64, 64, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	// Create >= 16 KiB of primitives so Metal's purgeable VM page tracking supports Empty.
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	prims := make([]scene.Primitive, 300) // 300 * 64B = 19,200 B > 16 KiB
	for i := range prims {
		prims[i] = scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(40, 120, 200, 255))
	}
	sc.AllocChunk(0, 0, prims)
	plan := sc.Compile(image.Rect(0, 0, 64, 64), 1, 0)
	if _, err := r.Render(plan, gpu.Resources{}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	golden := make([]byte, 64*64*4)
	if _, _, _, ok := r.Readback(golden); !ok {
		t.Fatal("Readback failed")
	}

	// Transition to Hidden (marks slabs Volatile), then simulate kernel reclamation (Empty).
	r.SetResidency(driver.ResidencyHidden)
	oldBuf := r.slabs.prims[0].buf
	if oldBuf == 0 || !r.slabs.prims[0].volatile {
		t.Fatalf("expected prims[0] volatile after Hidden, buf=%v volatile=%v", oldBuf, r.slabs.prims[0].volatile)
	}
	msg1(oldBuf, selSetPurgeableState, uintptr(mtlPurgeableStateEmpty))
	if cur := uint64(msg1(oldBuf, selSetPurgeableState, uintptr(mtlPurgeableStateKeepCurrent))); cur != mtlPurgeableStateEmpty {
		t.Fatalf("expected prims[0] purgeable state Empty (%d), got %d", mtlPurgeableStateEmpty, cur)
	}

	// Transitioning back to Active must destroy the purged MTLBuffer rather than retaining an Empty buffer.
	r.SetResidency(driver.ResidencyActive)
	if r.slabs.prims[0].buf != 0 {
		t.Fatalf("expected purged prims[0] buffer to be destroyed on ResidencyActive, still have buf=%v", r.slabs.prims[0].buf)
	}

	planRecover := *plan
	planRecover.FullDamage = true
	if _, err := r.Render(&planRecover, gpu.Resources{}); err != nil {
		t.Fatalf("Render after Empty recovery: %v", err)
	}
	recovered := make([]byte, 64*64*4)
	if _, _, _, ok := r.Readback(recovered); !ok {
		t.Fatal("Readback after recovery failed")
	}
	for i := range golden {
		if golden[i] != recovered[i] {
			t.Fatalf("output mismatch at byte %d after Empty slab recovery: got %d want %d", i, recovered[i], golden[i])
		}
	}
}

func TestStagedImageEnsureNoBlitAndRecovery(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	store := newStagedUploadStoreWithMode(dev.mtlDev, false)
	defer store.destroy()

	imgs := gpu.NewImageCache(1 << 20)
	pix := make([]byte, 4*4*4)
	for i := range pix {
		pix[i] = 0xAA
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, pix)

	// Without an active command buffer or queue, ensureBlit() returns 0;
	// ensureImage must not allocate or cache an uninitialized private texture.
	store.beginFrame(0, 0)
	if tex := store.ensureImage(imgs, 1, 1); tex != 0 {
		t.Fatalf("expected 0 texture when no blit encoder is available, got %v", tex)
	}
	if len(store.images) != 0 {
		t.Fatalf("expected no cached image entry when blit failed, got %d", len(store.images))
	}

	// With a valid command buffer, the same image must upload and cache cleanly.
	cmd := msg0(dev.queue, selCommandBuffer)
	store.beginFrame(cmd, 0)
	tex := store.ensureImage(imgs, 1, 2)
	store.endBlitIfOpen()
	msg0(cmd, selCommit)
	msg0(cmd, selWaitUntilCompleted)

	if tex == 0 || len(store.images) != 1 || store.frameCopies != 1 {
		t.Fatalf("expected clean staged upload recovery, tex=%v images=%d copies=%d", tex, len(store.images), store.frameCopies)
	}
}

func TestMetalPrewarmSharedDevice(t *testing.T) {
	PrewarmSharedDevice()
	var wg sync.WaitGroup
	devs := make([]*Device, 4)
	errs := make([]error, 4)
	for i := range devs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			devs[idx], errs[idx] = SharedDevice()
		}(i)
	}
	wg.Wait()
	for i := range devs {
		if errs[i] != nil {
			t.Fatalf("SharedDevice[%d] failed: %v", i, errs[i])
		}
		if devs[i] == nil || devs[i] != devs[0] {
			t.Fatalf("expected identical non-nil shared device, got[%d]=%p want=%p", i, devs[i], devs[0])
		}
	}
}

func TestMetalDeviceLazyFunctionSpecialization(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	dev.funcMu.Lock()
	initFuncs := len(dev.funcs)
	initClip0 := len(dev.funcsClip[0])
	initClip1 := len(dev.funcsClip[1])
	dev.funcMu.Unlock()
	if initFuncs != 0 || initClip0 != 0 || initClip1 != 0 {
		t.Fatalf("expected lazy shader function cache empty after NewDevice, got funcs=%d clip0=%d clip1=%d",
			initFuncs, initClip0, initClip1)
	}

	fn, err := dev.funcByName("vs_sdf")
	if err != nil || fn == 0 {
		t.Fatalf("funcByName(vs_sdf) failed: fn=%v err=%v", fn, err)
	}
	clipFn, err := dev.clipFuncByName(1, "fs_sdf")
	if err != nil || clipFn == 0 {
		t.Fatalf("clipFuncByName(1, fs_sdf) failed: fn=%v err=%v", clipFn, err)
	}
	dev.funcMu.Lock()
	afterFuncs := len(dev.funcs)
	afterClip1 := len(dev.funcsClip[1])
	dev.funcMu.Unlock()
	if afterFuncs != 1 || afterClip1 != 1 {
		t.Fatalf("expected 1 cached func and 1 cached clip1 func, got funcs=%d clip1=%d", afterFuncs, afterClip1)
	}
}
