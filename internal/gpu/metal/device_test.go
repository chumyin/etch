//go:build darwin

package metal

import (
	"image"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/platform"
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

	// Frame 1 modifies prim[1] -> slot 1 syncs full (since first time), slot 2 & slot 0 queue SlabDirty.
	p2b := p2
	p2b.InlineColor = scene.PackRGBA8(99, 88, 77, 255)
	plan.Primitives[1] = p2b
	plan.SlabDirty = []scene.SlabRange{{Start: 1, Count: 1}}
	plan.ParamDirty = nil
	plan.LayersDirty = false
	ring.syncSlot(1, plan)

	// Frame 2 modifies prim[0] -> slot 2 syncs full, slot 0 MUST have BOTH prim[1]=p2b AND prim[0]=p3!
	plan.Primitives[0] = p3
	plan.SlabDirty = []scene.SlabRange{{Start: 0, Count: 1}}
	ring.syncSlot(2, plan)

	// Frame 3 cycles back to slot 0 with no new edits -> accumulated dirty spans from frames 1 and 2 must flush cleanly!
	plan.SlabDirty = nil
	ring.syncSlot(0, plan)

	got0 := unsafe.Slice((*scene.Primitive)(ring.prims[0].ptr), 2)
	if got0[0].InlineColor != p3.InlineColor || got0[1].InlineColor != p2b.InlineColor {
		t.Fatalf("triple-buffer slot 0 stale after dirty accumulation: got=(%#x,%#x) want=(%#x,%#x)",
			got0[0].InlineColor, got0[1].InlineColor, p3.InlineColor, p2b.InlineColor)
	}
}

func TestB1StagedPrivateAtlasAndResidencyPurge(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}
	defer dev.Close()

	store := newStagedUploadStore(dev.mtlDev)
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

	if st.FullPages != 1 || store.frameCopies != 1 {
		t.Fatalf("expected 1 B1 initial page blit copy, sync=%+v copies=%d", st, store.frameCopies)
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

	var cs callScratch
	purgeBytes, _ := applyResidency(&cs, platform.ResidencyHidden, 10, 0, &slabs, store, &atlasSync)
	if purgeBytes == 0 {
		t.Fatal("expected non-zero purgeable byte count under ResidencyHidden")
	}
	applyResidency(&cs, platform.ResidencyActive, 11, 0, &slabs, store, &atlasSync)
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
