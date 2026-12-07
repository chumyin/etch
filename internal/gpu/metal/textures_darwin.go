//go:build darwin

package metal

import (
	"image"
	"os"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

// --- B1 ring-staged MTLStorageModePrivate / UMA shared atlas and image textures ---

type gpuAtlasPage struct {
	tex          id
	w            int
	h            int
	bpp          int
	pixelFmt     uint64
	gen          uint64
	byteSize     uint64
	volatile     bool
	uploadedOnce bool
}

type gpuExtTex struct {
	kind       gpu.ExternalHandleKind
	tex        id
	texUV      id
	w, h       int
	uvW, uvH   int
	fmt        gpu.TextureFormat
	cs         gpu.YCbCrColorSpace
	rng        gpu.YCbCrRange
	gen        uint32
	lastUsed   uint64
	byteSize   uint64
	srcHandle  uintptr
	iosurf     uintptr
}

type gpuImageTex struct {
	tex      id
	w        int
	h        int
	fmt      gpu.ImageFormat
	pixelFmt uint64
	gen      uint64
	lastUsed uint64
	byteSize uint64
	volatile bool
}

type stagedUploadStore struct {
	mtlDev id
	queue  id

	useSharedTextures     bool
	beforeSharedOverwrite func()

	stageBuf       [maxInFlight]umaBuffer
	retiredObjs    [maxInFlight][]id      // per-slot retired buffers/textures released after waitUntilCompleted
	retiredIOSurfs [maxInFlight][]uintptr // per-slot retired IOSurface refs released after waitUntilCompleted
	stageOffset    uint64
	stageSlot      int
	activeCmd      id
	activeBlit     id

	atlasPages [3][maxTrackedAtlasPages]gpuAtlasPage
	images     map[uint16]gpuImageTex
	extImages  map[uint16]gpuExtTex
	whiteTex   id
	zeroTex    id

	lastEvictEpoch    uint64
	lastExtEvictEpoch uint64
	frameUploaded     uint64
	frameCopies      uint32
	needResync       bool
	hasVolatileAtlas bool
}

func newStagedUploadStore(mtlDev id) *stagedUploadStore {
	useShared := mtlDev != 0 && msg0(mtlDev, selHasUnifiedMemory)&0xff != 0 && os.Getenv("ETCH_METAL_STAGED_BLIT") != "1"
	return newStagedUploadStoreWithMode(mtlDev, useShared)
}

func newStagedUploadStoreWithMode(mtlDev id, useShared bool) *stagedUploadStore {
	s := &stagedUploadStore{
		mtlDev:            mtlDev,
		useSharedTextures: useShared,
		images:            make(map[uint16]gpuImageTex, 32),
		extImages:         make(map[uint16]gpuExtTex, 16),
	}
	for i := range s.stageBuf {
		s.stageBuf[i].writeCombined = true
	}
	return s
}

func (s *stagedUploadStore) retireObj(obj id) {
	if obj != 0 {
		s.retiredObjs[s.stageSlot] = append(s.retiredObjs[s.stageSlot], obj)
	}
}

func (s *stagedUploadStore) retireIOSurf(surf uintptr) {
	if surf != 0 {
		s.retiredIOSurfs[s.stageSlot] = append(s.retiredIOSurfs[s.stageSlot], surf)
	}
}

func (s *stagedUploadStore) retireExtEntry(ext gpuExtTex) {
	s.retireObj(ext.tex)
	s.retireObj(ext.texUV)
	s.retireIOSurf(ext.iosurf)
}

func (s *stagedUploadStore) drainAllRetired() {
	hasAny := false
	for i := range s.retiredObjs {
		if len(s.retiredObjs[i]) > 0 || len(s.retiredIOSurfs[i]) > 0 {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	for i := range s.retiredObjs {
		for _, obj := range s.retiredObjs[i] {
			releaseObj(obj)
		}
		s.retiredObjs[i] = s.retiredObjs[i][:0]
		for _, surf := range s.retiredIOSurfs[i] {
			ioSurfaceReleaseUse(surf)
		}
		s.retiredIOSurfs[i] = s.retiredIOSurfs[i][:0]
	}
}

func (s *stagedUploadStore) destroy() {
	s.endBlitIfOpen()
	s.activeCmd = 0

	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	for i := range s.stageBuf {
		s.stageBuf[i].destroy()
		for _, obj := range s.retiredObjs[i] {
			releaseObj(obj)
		}
		s.retiredObjs[i] = nil
		for _, surf := range s.retiredIOSurfs[i] {
			ioSurfaceReleaseUse(surf)
		}
		s.retiredIOSurfs[i] = nil
	}
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			releaseObj(s.atlasPages[k][p].tex)
			s.atlasPages[k][p] = gpuAtlasPage{}
		}
	}
	for idKey, img := range s.images {
		releaseObj(img.tex)
		delete(s.images, idKey)
	}
	for idKey, ext := range s.extImages {
		releaseObj(ext.tex)
		releaseObj(ext.texUV)
		ioSurfaceReleaseUse(ext.iosurf)
		delete(s.extImages, idKey)
	}
	releaseObj(s.whiteTex)
	s.whiteTex = 0
	releaseObj(s.zeroTex)
	s.zeroTex = 0
}

// resetSession drops session-scoped atlas pages and cached image textures after
// GPU idle while preserving whiteTex and warm staging buffers.
func (s *stagedUploadStore) resetSession() {
	s.endBlitIfOpen()
	s.activeCmd = 0
	s.drainAllRetired()

	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			if s.atlasPages[k][p].tex != 0 {
				releaseObj(s.atlasPages[k][p].tex)
			}
			s.atlasPages[k][p] = gpuAtlasPage{}
		}
	}
	for idKey, img := range s.images {
		if img.tex != 0 {
			releaseObj(img.tex)
		}
		delete(s.images, idKey)
	}
	for idKey, ext := range s.extImages {
		releaseObj(ext.tex)
		releaseObj(ext.texUV)
		ioSurfaceReleaseUse(ext.iosurf)
		delete(s.extImages, idKey)
	}
	s.lastEvictEpoch = 0
	s.lastExtEvictEpoch = 0
	s.needResync = false
	s.hasVolatileAtlas = false
}

func (s *stagedUploadStore) beginFrame(cmd id, slotIdx int) {
	if len(s.retiredObjs[slotIdx]) > 0 || len(s.retiredIOSurfs[slotIdx]) > 0 {
		runtime.LockOSThread()
		pool := poolPush()
		for _, obj := range s.retiredObjs[slotIdx] {
			releaseObj(obj)
		}
		s.retiredObjs[slotIdx] = s.retiredObjs[slotIdx][:0]
		for _, surf := range s.retiredIOSurfs[slotIdx] {
			ioSurfaceReleaseUse(surf)
		}
		s.retiredIOSurfs[slotIdx] = s.retiredIOSurfs[slotIdx][:0]
		poolPop(pool)
		runtime.UnlockOSThread()
	}
	s.activeCmd = cmd
	s.activeBlit = 0
	s.stageSlot = slotIdx
	s.stageOffset = 0
	s.frameUploaded = 0
	s.frameCopies = 0
	s.needResync = false
}

func (s *stagedUploadStore) ensureWhiteTex() id {
	if s.whiteTex != 0 {
		return s.whiteTex
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	if s.useSharedTextures {
		tex := createSharedTexture2D(s.mtlDev, mtlPixelFormatR8Unorm, 1, 1, mtlTextureUsageShaderRead)
		if tex == 0 {
			return 0
		}
		px := byte(0xFF)
		texReplaceRegion(tex, mtlRegion{Size: mtlSize{W: 1, H: 1, D: 1}}, 0, unsafe.Pointer(&px), 1)
		runtime.KeepAlive(&px)
		s.whiteTex = tex
		return tex
	}

	tex := createPrivateTexture2D(s.mtlDev, mtlPixelFormatR8Unorm, 1, 1, mtlTextureUsageShaderRead)
	if tex == 0 {
		return 0
	}
	buf, ptr, off := s.allocStage(1)
	if ptr == nil {
		releaseObj(tex)
		return 0
	}
	*(*byte)(ptr) = 0xFF
	blit := s.ensureBlit()
	if blit == 0 {
		releaseObj(tex)
		return 0
	}
	blitCopyBufferToTexture(
		blit,
		buf, off, 1, 1,
		mtlSize{W: 1, H: 1, D: 1},
		tex, 0, 0,
		mtlOrigin{},
	)
	s.whiteTex = tex
	return tex
}

func (s *stagedUploadStore) ensureZeroTex() id {
	if s.zeroTex != 0 {
		return s.zeroTex
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	if s.useSharedTextures {
		tex := createSharedTexture2D(s.mtlDev, mtlPixelFormatRGBA8Unorm, 1, 1, mtlTextureUsageShaderRead)
		if tex == 0 {
			return 0
		}
		var zero [4]byte
		texReplaceRegion(tex, mtlRegion{Size: mtlSize{W: 1, H: 1, D: 1}}, 0, unsafe.Pointer(&zero[0]), 4)
		runtime.KeepAlive(&zero)
		s.zeroTex = tex
		return tex
	}

	tex := createPrivateTexture2D(s.mtlDev, mtlPixelFormatRGBA8Unorm, 1, 1, mtlTextureUsageShaderRead)
	if tex == 0 {
		return 0
	}
	buf, ptr, off := s.allocStage(4)
	if ptr == nil {
		releaseObj(tex)
		return 0
	}
	*(*uint32)(ptr) = 0
	blit := s.ensureBlit()
	if blit == 0 {
		releaseObj(tex)
		return 0
	}
	blitCopyBufferToTexture(
		blit,
		buf, off, 4, 4,
		mtlSize{W: 1, H: 1, D: 1},
		tex, 0, 0,
		mtlOrigin{},
	)
	s.zeroTex = tex
	return tex
}

func (s *stagedUploadStore) endBlitIfOpen() {
	if s.activeBlit != 0 {
		runtime.LockOSThread()
		pool := poolPush()
		msg0(s.activeBlit, selEndEncoding)
		releaseObj(s.activeBlit)
		s.activeBlit = 0
		poolPop(pool)
		runtime.UnlockOSThread()
	}
}

func (s *stagedUploadStore) ensureBlit() id {
	if s.activeBlit != 0 {
		return s.activeBlit
	}
	if s.activeCmd == 0 && s.queue != 0 {
		cmd := msg0(s.queue, selCommandBufferWithUnretainedRefs)
		if cmd != 0 {
			msg0(cmd, selRetain)
			s.activeCmd = cmd
		}
	}
	if s.activeCmd != 0 {
		blit := msg0(s.activeCmd, selBlitCommandEncoder)
		if blit != 0 {
			msg0(blit, selRetain)
			s.activeBlit = blit
		}
	}
	return s.activeBlit
}

func (s *stagedUploadStore) allocStage(size uint64) (buf id, ptr unsafe.Pointer, offset uint64) {
	sb := &s.stageBuf[s.stageSlot]
	aligned := (s.stageOffset + 15) &^ 15
	need := aligned + size
	if sb.buf == 0 || sb.volatile || sb.capBytes < need {
		// Retire old buffer safely for reuse after GPU completes if data already encoded in it.
		if sb.buf != 0 && aligned > 0 {
			s.retireObj(sb.buf)
			sb.buf = 0
			sb.ptr = nil
			sb.capBytes = 0
			sb.volatile = false
			aligned = 0
			need = size
		}
		sb.ensure(s.mtlDev, max(need, defaultStagingBytes))
	}
	if sb.ptr == nil {
		return 0, nil, 0
	}
	ptr = unsafe.Add(sb.ptr, aligned)
	s.stageOffset = aligned + size
	return sb.buf, ptr, aligned
}

// checkPurgedAtlases inspects tracked GPU atlas textures before AtlasSync.Sync
// runs; any kind with an MTLPurgeableStateEmpty page has that dead texture
// retired and its tracking reset via atlasSync.ResetKind so it re-uploads in one pass.
// Active non-volatile pages are only probed on startup or every 256 frames to avoid
// per-frame kernel purgeable-state synchronization overhead.
func (s *stagedUploadStore) checkPurgedAtlases(atlasSync *gpu.AtlasSync, frame uint64) {
	probeNonVolatile := frame <= 4 || frame%256 == 0
	if !s.hasVolatileAtlas && !probeNonVolatile {
		return
	}

	for k := range s.atlasPages {
		purged := false
		for p := range s.atlasPages[k] {
			slot := &s.atlasPages[k][p]
			if slot.tex == 0 || (!slot.volatile && !probeNonVolatile) {
				continue
			}
			state := mtlPurgeableStateKeepCurrent
			if slot.volatile {
				slot.volatile = false
				state = mtlPurgeableStateNonVolatile
			}
			prev := msg1(slot.tex, selSetPurgeableState, uintptr(state))
			if uint64(prev) == mtlPurgeableStateEmpty {
				s.retireObj(slot.tex)
				*slot = gpuAtlasPage{}
				purged = true
			}
		}
		if purged && atlasSync != nil {
			atlasSync.ResetKind(scene.AtlasKind(k))
		}
	}
	s.hasVolatileAtlas = false
}

// sweepEvictedImages retires GPU image textures that were evicted or replaced
// in cache, skipping the map scan when EvictEpoch has not changed.
func (s *stagedUploadStore) sweepEvictedImages(cache *gpu.ImageCache) {
	if cache == nil || len(s.images) == 0 {
		return
	}
	epoch := cache.EvictEpoch()
	if epoch == s.lastEvictEpoch {
		return
	}
	s.lastEvictEpoch = epoch
	for idKey, gt := range s.images {
		if !cache.Has(idKey, gt.gen) {
			s.retireObj(gt.tex)
			delete(s.images, idKey)
		}
	}
}

// EnsurePage satisfies gpu.AtlasUploader.
func (s *stagedUploadStore) EnsurePage(kind scene.AtlasKind, page atlas.PageID, width, height, bpp int, gen uint64) {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages || width <= 0 || height <= 0 {
		return
	}
	pf := mtlPixelFormatR8Unorm
	if bpp == 4 {
		pf = mtlPixelFormatRGBA8Unorm
	}
	slot := &s.atlasPages[kind][page]
	if slot.tex != 0 && slot.w == width && slot.h == height && slot.pixelFmt == pf && (!s.useSharedTextures || slot.gen == gen) {
		if slot.volatile {
			runtime.LockOSThread()
			pool := poolPush()
			slot.volatile = false
			prev := msg1(slot.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
			poolPop(pool)
			runtime.UnlockOSThread()
			if uint64(prev) == mtlPurgeableStateEmpty {
				s.retireObj(slot.tex)
				*slot = gpuAtlasPage{}
				s.needResync = true
				goto allocNew
			}
		}
		slot.gen = gen
		return
	}
allocNew:
	s.retireObj(slot.tex)
	var tex id
	if s.useSharedTextures {
		tex = createSharedTexture2D(s.mtlDev, pf, width, height, mtlTextureUsageShaderRead)
	} else {
		tex = createPrivateTexture2D(s.mtlDev, pf, width, height, mtlTextureUsageShaderRead)
	}
	*slot = gpuAtlasPage{
		tex:      tex,
		w:        width,
		h:        height,
		bpp:      bpp,
		pixelFmt: pf,
		gen:      gen,
		byteSize: uint64(width * height * bpp),
	}
}

func copyStridedBytes(dst, src []byte, rh, rowBytes, stride int) {
	if stride == rowBytes {
		copy(dst, src[:rowBytes*rh])
		return
	}
	for y := 0; y < rh; y++ {
		copy(dst[y*rowBytes:(y+1)*rowBytes], src[y*stride:y*stride+rowBytes])
	}
}

// UploadRect satisfies gpu.AtlasUploader using direct UMA shared replaceRegion
// on unified memory or B1 staging ring blit copy into MTLStorageModePrivate textures.
func (s *stagedUploadStore) UploadRect(kind scene.AtlasKind, page atlas.PageID, rect image.Rectangle, pix []byte, stride int) {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages || rect.Empty() || len(pix) == 0 {
		return
	}
	slot := &s.atlasPages[kind][page]
	if slot.tex == 0 {
		return
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	if slot.volatile {
		slot.volatile = false
		msg1(slot.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
	}
	rw, rh := rect.Dx(), rect.Dy()
	rowBytes := rw * slot.bpp
	totalBytes := uint64(rowBytes * rh)
	if totalBytes == 0 || stride < rowBytes || len(pix) < (rh-1)*stride+rowBytes {
		return
	}
	if s.useSharedTextures {
		if kind == scene.AtlasShape && slot.uploadedOnce && s.beforeSharedOverwrite != nil {
			s.beforeSharedOverwrite()
		}
		texReplaceRegion(
			slot.tex,
			mtlRegion{
				Origin: mtlOrigin{X: uint64(rect.Min.X), Y: uint64(rect.Min.Y), Z: 0},
				Size:   mtlSize{W: uint64(rw), H: uint64(rh), D: 1},
			},
			0,
			unsafe.Pointer(&pix[0]),
			uint64(stride),
		)
		runtime.KeepAlive(pix)
		slot.uploadedOnce = true
		s.frameUploaded += totalBytes
		s.frameCopies++
		return
	}
	buf, ptr, off := s.allocStage(totalBytes)
	if ptr == nil {
		return
	}
	copyStridedBytes(unsafe.Slice((*byte)(ptr), totalBytes), pix, rh, rowBytes, stride)
	blit := s.ensureBlit()
	if blit == 0 {
		return
	}
	blitCopyBufferToTexture(
		blit,
		buf, off, uint64(rowBytes), totalBytes,
		mtlSize{W: uint64(rw), H: uint64(rh), D: 1},
		slot.tex, 0, 0,
		mtlOrigin{X: uint64(rect.Min.X), Y: uint64(rect.Min.Y), Z: 0},
	)
	s.frameUploaded += totalBytes
	s.frameCopies++
}

// ReleasePage satisfies gpu.AtlasUploader.
func (s *stagedUploadStore) ReleasePage(kind scene.AtlasKind, page atlas.PageID) {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages {
		return
	}
	slot := &s.atlasPages[kind][page]
	if slot.tex != 0 {
		s.retireObj(slot.tex)
		*slot = gpuAtlasPage{}
	}
}

func (s *stagedUploadStore) atlasTexture(kind scene.AtlasKind, page uint16) id {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages {
		return 0
	}
	p := &s.atlasPages[kind][page]
	if p.tex != 0 && p.volatile {
		runtime.LockOSThread()
		pool := poolPush()
		p.volatile = false
		prev := msg1(p.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
		poolPop(pool)
		runtime.UnlockOSThread()
		if uint64(prev) == mtlPurgeableStateEmpty {
			s.retireObj(p.tex)
			*p = gpuAtlasPage{}
			s.needResync = true
		}
	}
	return p.tex
}

func (s *stagedUploadStore) imageTexture(imageID uint16) id {
	if gt, ok := s.images[imageID]; ok {
		return gt.tex
	}
	return 0
}

// ensureImage uploads or re-uploads imageID into a MTLStorageModePrivate texture
// via the B1 staging ring whenever its ImageCache generation changed.
func (s *stagedUploadStore) ensureImage(cache *gpu.ImageCache, imageID uint16, curFrame uint64) id {
	if cache == nil || imageID == 0 {
		return 0
	}
	imgFrame := cache.Frame()
	if imgFrame == 0 {
		imgFrame = curFrame
	}
	entry, ok := cache.Get(imageID, imgFrame)
	if !ok || entry.Width <= 0 || entry.Height <= 0 || len(entry.Pix) == 0 {
		return 0
	}

	pf := mtlPixelFormatRGBA8Unorm
	var swizzle uint32
	switch entry.Format {
	case gpu.FormatBGRA8Premul:
		pf = mtlPixelFormatBGRA8Unorm
	case gpu.FormatA8:
		pf = mtlPixelFormatR8Unorm
		swizzle = mtlTextureSwizzleRRRR
	}

	gt, exists := s.images[imageID]
	reupload := !exists || gt.w != entry.Width || gt.h != entry.Height || gt.pixelFmt != pf || gt.fmt != entry.Format || gt.gen != entry.Generation
	if !reupload && !(exists && gt.tex != 0 && gt.volatile) {
		gt.lastUsed = curFrame
		s.images[imageID] = gt
		return gt.tex
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	if exists && gt.tex != 0 && gt.volatile {
		gt.volatile = false
		prev := msg1(gt.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
		if uint64(prev) == mtlPurgeableStateEmpty {
			s.retireObj(gt.tex)
			gt.tex = 0
			reupload = true
		}
	}
	if !reupload {
		gt.lastUsed = curFrame
		s.images[imageID] = gt
		return gt.tex
	}

	rowBytes := entry.Width * entry.Format.BytesPerPixel()
	totalBytes := uint64(rowBytes * entry.Height)
	if totalBytes == 0 || entry.Stride < rowBytes || len(entry.Pix) < (entry.Height-1)*entry.Stride+rowBytes {
		return 0
	}

	if s.useSharedTextures {
		newTex := createTexture2DWithSwizzle(s.mtlDev, pf, entry.Width, entry.Height, mtlStorageModeShared, mtlTextureUsageShaderRead, swizzle)
		if newTex == 0 {
			return 0
		}
		// Retire any prior texture so in-flight GPU reads are never overwritten on re-upload.
		s.retireObj(gt.tex)
		gt.tex = newTex
		gt.w = entry.Width
		gt.h = entry.Height
		gt.fmt = entry.Format
		gt.pixelFmt = pf
		gt.byteSize = totalBytes
		texReplaceRegion(
			gt.tex,
			mtlRegion{Size: mtlSize{W: uint64(entry.Width), H: uint64(entry.Height), D: 1}},
			0,
			unsafe.Pointer(&entry.Pix[0]),
			uint64(entry.Stride),
		)
		runtime.KeepAlive(entry.Pix)
		s.frameUploaded += totalBytes
		s.frameCopies++
		gt.gen = entry.Generation
		gt.lastUsed = curFrame
		s.images[imageID] = gt
		return gt.tex
	}

	blit := s.ensureBlit()
	if blit == 0 {
		return 0
	}
	buf, ptr, off := s.allocStage(totalBytes)
	if ptr == nil {
		return 0
	}

	if !exists || gt.w != entry.Width || gt.h != entry.Height || gt.pixelFmt != pf || gt.fmt != entry.Format || gt.tex == 0 {
		newTex := createTexture2DWithSwizzle(s.mtlDev, pf, entry.Width, entry.Height, mtlStorageModePrivate, mtlTextureUsageShaderRead, swizzle)
		if newTex == 0 {
			return 0
		}
		s.retireObj(gt.tex)
		gt.tex = newTex
		gt.w = entry.Width
		gt.h = entry.Height
		gt.fmt = entry.Format
		gt.pixelFmt = pf
		gt.byteSize = totalBytes
	}

	copyStridedBytes(unsafe.Slice((*byte)(ptr), totalBytes), entry.Pix, entry.Height, rowBytes, entry.Stride)
	blitCopyBufferToTexture(
		blit,
		buf, off, uint64(rowBytes), totalBytes,
		mtlSize{W: uint64(entry.Width), H: uint64(entry.Height), D: 1},
		gt.tex, 0, 0,
		mtlOrigin{X: 0, Y: 0, Z: 0},
	)
	s.frameUploaded += totalBytes
	s.frameCopies++
	gt.gen = entry.Generation
	gt.lastUsed = curFrame
	s.images[imageID] = gt
	return gt.tex
}

func (s *stagedUploadStore) dropImage(imageID uint16) {
	if gt, ok := s.images[imageID]; ok {
		s.retireObj(gt.tex)
		delete(s.images, imageID)
	}
}

func (s *stagedUploadStore) sweepEvictedExtImages(reg *gpu.TextureRegistry) {
	if reg == nil || len(s.extImages) == 0 {
		return
	}
	epoch := reg.EvictEpoch()
	if epoch == s.lastExtEvictEpoch {
		return
	}
	s.lastExtEvictEpoch = epoch
	for idKey, ext := range s.extImages {
		if _, ok := reg.Get(idKey); !ok {
			s.retireExtEntry(ext)
			delete(s.extImages, idKey)
		}
	}
}

func (s *stagedUploadStore) extTexture(texID uint16) (gpuExtTex, bool) {
	ext, ok := s.extImages[texID]
	return ext, ok && ext.tex != 0
}

func (s *stagedUploadStore) ensureExternal(reg *gpu.TextureRegistry, texID uint16, curFrame uint64) id {
	if reg == nil || texID == 0 {
		return 0
	}
	entry, ok := reg.Get(texID)
	if !ok || !entry.HasCur {
		return 0
	}
	desc := entry.Desc
	ext, exists := s.extImages[texID]
	if exists && ext.gen == entry.Gen && ext.tex != 0 {
		ext.lastUsed = curFrame
		s.extImages[texID] = ext
		return ext.tex
	}

	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	switch desc.Kind {
	case gpu.ExternalHandleMTLTexture:
		mtlTex := id(desc.Handle)
		if mtlTex == 0 {
			return 0
		}
		// Keep retained reference until retired in the GPU ring.
		if exists {
			s.retireExtEntry(ext)
		}
		msg0(mtlTex, selRetain)
		nxt := gpuExtTex{
			kind:      desc.Kind,
			tex:       mtlTex,
			w:         desc.Width,
			h:         desc.Height,
			fmt:       desc.Format,
			cs:        desc.ColorSpace,
			rng:       desc.Range,
			gen:       entry.Gen,
			lastUsed:  curFrame,
			srcHandle: desc.Handle,
		}
		s.extImages[texID] = nxt
		return mtlTex

	case gpu.ExternalHandleIOSurface:
		surf := desc.Handle
		if surf == 0 {
			return 0
		}
		sw, sh, ioFmt, planes := ioSurfaceDims(surf)
		if sw <= 0 {
			sw = desc.Width
		}
		if sh <= 0 {
			sh = desc.Height
		}
		if sw <= 0 || sh <= 0 {
			return 0
		}
		ioSurfaceRetainUse(surf)
		const (
			fourCCBGRA = 0x42475241
			fourCCRGBA = 0x52474241
			fourCC420v = 0x34323076
			fourCC420f = 0x34323066
		)
		isNV12 := desc.Format == gpu.TexFormatNV12 || planes >= 2 || ioFmt == fourCC420v || ioFmt == fourCC420f
		if isNV12 {
			yTex := createIOSurfaceTexture2D(s.mtlDev, mtlPixelFormatR8Unorm, sw, sh, surf, 0)
			uvW, uvH := ioSurfacePlaneDims(surf, 1)
			if uvW <= 0 || uvH <= 0 {
				uvW = (sw + 1) / 2
				uvH = (sh + 1) / 2
			}
			uvTex := createIOSurfaceTexture2D(s.mtlDev, mtlPixelFormatRG8Unorm, uvW, uvH, surf, 1)
			if yTex == 0 || uvTex == 0 {
				releaseObj(yTex)
				releaseObj(uvTex)
				ioSurfaceReleaseUse(surf)
				return 0
			}
			if exists {
				s.retireExtEntry(ext)
			}
			rng := desc.Range
			if ioFmt == fourCC420f {
				rng = gpu.YCbCrRangeFull
			}
			nxt := gpuExtTex{
				kind:      desc.Kind,
				tex:       yTex,
				texUV:     uvTex,
				w:         sw,
				h:         sh,
				uvW:       uvW,
				uvH:       uvH,
				fmt:       gpu.TexFormatNV12,
				cs:        desc.ColorSpace,
				rng:       rng,
				gen:       entry.Gen,
				lastUsed:  curFrame,
				srcHandle: surf,
				iosurf:    surf,
			}
			s.extImages[texID] = nxt
			return yTex
		}
		pf := mtlPixelFormatBGRA8Unorm
		fmtOut := gpu.TexFormatBGRA8Premul
		if ioFmt == fourCCRGBA || (ioFmt == 0 && desc.Format == gpu.TexFormatRGBA8Premul) {
			pf = mtlPixelFormatRGBA8Unorm
			fmtOut = gpu.TexFormatRGBA8Premul
		} else if desc.Format == gpu.TexFormatRGBA8Premul && ioFmt != fourCCBGRA {
			pf = mtlPixelFormatRGBA8Unorm
			fmtOut = gpu.TexFormatRGBA8Premul
		}
		tex := createIOSurfaceTexture2D(s.mtlDev, pf, sw, sh, surf, 0)
		if tex == 0 {
			ioSurfaceReleaseUse(surf)
			return 0
		}
		if exists {
			s.retireExtEntry(ext)
		}
		nxt := gpuExtTex{
			kind:      desc.Kind,
			tex:       tex,
			w:         sw,
			h:         sh,
			fmt:       fmtOut,
			gen:       entry.Gen,
			lastUsed:  curFrame,
			srcHandle: surf,
			iosurf:    surf,
		}
		s.extImages[texID] = nxt
		return tex

	case gpu.ExternalHandleSoftwareBuffer:
		if desc.Width <= 0 || desc.Height <= 0 || len(desc.CPUPixels) == 0 {
			return 0
		}
		if desc.Format == gpu.TexFormatNV12 {
			yStride := desc.CPUStride
			if yStride <= 0 {
				yStride = desc.Width
			}
			uvW := (desc.Width + 1) / 2
			uvH := (desc.Height + 1) / 2
			uvStride := desc.CPUChromaStride
			if uvStride <= 0 {
				uvStride = uvW * 2
			}
			if len(desc.CPUPixels) < (desc.Height-1)*yStride+desc.Width || len(desc.CPUChroma) < (uvH-1)*uvStride+uvW*2 {
				return 0
			}
			yTex := s.uploadBufferTex2D(mtlPixelFormatR8Unorm, desc.Width, desc.Height, desc.CPUPixels, yStride, desc.Width)
			uvTex := s.uploadBufferTex2D(mtlPixelFormatRG8Unorm, uvW, uvH, desc.CPUChroma, uvStride, uvW*2)
			if yTex == 0 || uvTex == 0 {
				releaseObj(yTex)
				releaseObj(uvTex)
				return 0
			}
			if exists {
				s.retireExtEntry(ext)
			}
			nxt := gpuExtTex{
				kind:     desc.Kind,
				tex:      yTex,
				texUV:    uvTex,
				w:        desc.Width,
				h:        desc.Height,
				uvW:      uvW,
				uvH:      uvH,
				fmt:      gpu.TexFormatNV12,
				cs:       desc.ColorSpace,
				rng:      desc.Range,
				gen:      entry.Gen,
				lastUsed: curFrame,
				byteSize: uint64(desc.Width*desc.Height + uvW*uvH*2),
			}
			s.extImages[texID] = nxt
			return yTex
		}
		pf := mtlPixelFormatRGBA8Unorm
		if desc.Format == gpu.TexFormatBGRA8Premul {
			pf = mtlPixelFormatBGRA8Unorm
		}
		stride := desc.CPUStride
		rowBytes := desc.Width * 4
		if stride <= 0 {
			stride = rowBytes
		}
		if stride < rowBytes || len(desc.CPUPixels) < (desc.Height-1)*stride+rowBytes {
			return 0
		}
		tex := s.uploadBufferTex2D(pf, desc.Width, desc.Height, desc.CPUPixels, stride, rowBytes)
		if tex == 0 {
			return 0
		}
		if exists {
			s.retireExtEntry(ext)
		}
		nxt := gpuExtTex{
			kind:     desc.Kind,
			tex:      tex,
			w:        desc.Width,
			h:        desc.Height,
			fmt:      desc.Format,
			gen:      entry.Gen,
			lastUsed: curFrame,
			byteSize: uint64(rowBytes * desc.Height),
		}
		s.extImages[texID] = nxt
		return tex
	}
	return 0
}

func (s *stagedUploadStore) uploadBufferTex2D(pf uint64, w, h int, pix []byte, stride, rowBytes int) id {
	totalBytes := uint64(rowBytes * h)
	if s.useSharedTextures {
		tex := createSharedTexture2D(s.mtlDev, pf, w, h, mtlTextureUsageShaderRead)
		if tex == 0 {
			return 0
		}
		texReplaceRegion(
			tex,
			mtlRegion{Size: mtlSize{W: uint64(w), H: uint64(h), D: 1}},
			0,
			unsafe.Pointer(&pix[0]),
			uint64(stride),
		)
		runtime.KeepAlive(pix)
		s.frameUploaded += totalBytes
		s.frameCopies++
		return tex
	}
	blit := s.ensureBlit()
	if blit == 0 {
		return 0
	}
	buf, ptr, off := s.allocStage(totalBytes)
	if ptr == nil {
		return 0
	}
	tex := createPrivateTexture2D(s.mtlDev, pf, w, h, mtlTextureUsageShaderRead)
	if tex == 0 {
		return 0
	}
	copyStridedBytes(unsafe.Slice((*byte)(ptr), totalBytes), pix, h, rowBytes, stride)
	blitCopyBufferToTexture(
		blit,
		buf, off, uint64(rowBytes), totalBytes,
		mtlSize{W: uint64(w), H: uint64(h), D: 1},
		tex, 0, 0,
		mtlOrigin{X: 0, Y: 0, Z: 0},
	)
	s.frameUploaded += totalBytes
	s.frameCopies++
	return tex
}

func createIOSurfaceTexture2D(mtlDev id, pixelFmt uint64, w, h int, surf uintptr, plane uint64) id {
	if mtlDev == 0 || surf == 0 || w <= 0 || h <= 0 {
		return 0
	}
	desc := msg4(id(clsMTLTextureDescriptor), selTexture2DDescriptorWithPixelFormat,
		uintptr(pixelFmt), uintptr(w), uintptr(h), 0)
	if desc == 0 {
		return 0
	}
	msg1(desc, selSetStorageMode, uintptr(mtlStorageModeShared))
	msg1(desc, selSetUsage, uintptr(mtlTextureUsageShaderRead|mtlTextureUsageRenderTarget))
	return msg3(mtlDev, selNewTextureWithDescIOSurfacePlane, uintptr(desc), surf, uintptr(plane))
}

func createPrivateTexture2D(mtlDev id, pixelFmt uint64, w, h int, usage uint64) id {
	return createTexture2DWithSwizzle(mtlDev, pixelFmt, w, h, mtlStorageModePrivate, usage, 0)
}

func createSharedTexture2D(mtlDev id, pixelFmt uint64, w, h int, usage uint64) id {
	return createTexture2DWithSwizzle(mtlDev, pixelFmt, w, h, mtlStorageModeShared, usage, 0)
}

func createTexture2DWithSwizzle(mtlDev id, pixelFmt uint64, w, h int, storageMode, usage uint64, swizzle uint32) id {
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	desc := msg4(id(clsMTLTextureDescriptor), selTexture2DDescriptorWithPixelFormat,
		uintptr(pixelFmt), uintptr(w), uintptr(h), 0)
	msg1(desc, selSetStorageMode, uintptr(storageMode))
	msg1(desc, selSetUsage, uintptr(usage))
	if swizzle != 0 {
		msg1(desc, selSetSwizzle, uintptr(swizzle))
	}
	return msg1(mtlDev, selNewTextureWithDescriptor, uintptr(desc))
}

func createMemorylessTexture2D(mtlDev id, pixelFmt uint64, w, h int) id {
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	desc := msg4(id(clsMTLTextureDescriptor), selTexture2DDescriptorWithPixelFormat,
		uintptr(pixelFmt), uintptr(w), uintptr(h), 0)
	msg1(desc, selSetStorageMode, uintptr(mtlStorageModeMemoryless))
	msg1(desc, selSetUsage, uintptr(mtlTextureUsageRenderTarget))
	return msg1(mtlDev, selNewTextureWithDescriptor, uintptr(desc))
}
