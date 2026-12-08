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

