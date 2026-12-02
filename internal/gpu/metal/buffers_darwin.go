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

const (
	maxInFlight          = 3
	maxTrackedDirtySpans = 64
	maxTrackedAtlasPages = 64
	defaultStagingBytes  = 64 << 10  // 64 KiB baseline staging ring
	maxIdleStagingBytes  = 256 << 10 // trim back above 256 KiB on Tier1A
)

var (
	primStrideBytes    = uint64(unsafe.Sizeof(scene.Primitive{}))       // 64 B
	layerStrideBytes   = uint64(unsafe.Sizeof(scene.LayerGPU{}))        // 64 B
	clipStrideBytes    = uint64(unsafe.Sizeof(scene.ClipNodeGPU{}))     // 64 B
	paramStrideBytes   = uint64(unsafe.Sizeof(scene.ParamEntry{}))      // 32 B
	brushStrideBytes   = uint64(unsafe.Sizeof(scene.BrushGPU{}))        // 64 B
	stopStrideBytes    = uint64(unsafe.Sizeof(scene.GradientStopGPU{})) // 32 B
	xform3DStrideBytes = uint64(unsafe.Sizeof(scene.Transform3DGPU{}))  // 128 B
)

type umaBuffer struct {
	buf           id
	ptr           unsafe.Pointer
	capBytes      uint64
	volatile      bool
	writeCombined bool
}

func (b *umaBuffer) ensure(mtlDev id, needBytes uint64) (reallocated bool) {
	if needBytes == 0 {
		needBytes = 64
	}
	if b.buf != 0 && !b.volatile && b.capBytes >= needBytes {
		return false
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	if b.buf != 0 && b.volatile {
		b.volatile = false
		prev := msg1(b.buf, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
		if uint64(prev) == mtlPurgeableStateEmpty {
			releaseObj(b.buf)
			b.buf = 0
			b.ptr = nil
			b.capBytes = 0
			reallocated = true
		}
	}
	if b.buf != 0 && b.capBytes >= needBytes {
		return reallocated
	}
	newCap := max(b.capBytes*2, needBytes, 4096)
	opts := mtlResourceStorageModeShared
	if b.writeCombined {
		opts = mtlResourceSharedWriteCombined
	}
	newBuf := msg2(mtlDev, selNewBufferWithLengthOptions, uintptr(newCap), uintptr(opts))
	if newBuf == 0 {
		return false
	}
	if b.buf != 0 {
		releaseObj(b.buf)
	}
	b.buf = newBuf
	b.ptr = msgPtr0(newBuf, selContents)
	b.capBytes = newCap
	b.volatile = false
	return true
}

func (b *umaBuffer) destroy() {
	if b.buf != 0 {
		runtime.LockOSThread()
		pool := poolPush()
		releaseObj(b.buf)
		poolPop(pool)
		runtime.UnlockOSThread()
	}
	b.buf = 0
	b.ptr = nil
	b.capBytes = 0
	b.volatile = false
}

// umaSlabRing manages triple-buffered MTLStorageModeShared buffers for
// Primitives, Layers, Clips, Params, and Brushes with per-slot dirty
// accumulation so every ring slot stays synchronized without unnecessary full
// copies on incremental frames.
type umaSlabRing struct {
	mtlDev id

	prims     [maxInFlight]umaBuffer
	layers    [maxInFlight]umaBuffer
	clips     [maxInFlight]umaBuffer
	params    [maxInFlight]umaBuffer
	brushes   [maxInFlight]umaBuffer
	gradStops [maxInFlight]umaBuffer
	xforms3D  [maxInFlight]umaBuffer

	slotSynced        [maxInFlight]bool
	slotFullPrim      [maxInFlight]bool
	slotFullLayer     [maxInFlight]bool
	slotClipsDirty    [maxInFlight]bool
	slotFullParam     [maxInFlight]bool
	slotFullBrush     [maxInFlight]bool
	slotStopsDirty    [maxInFlight]bool
	slotXforms3DDirty [maxInFlight]bool
	slotLayerCount    [maxInFlight]int
	primDirtyScratch  [maxInFlight][maxTrackedDirtySpans]scene.SlabRange
	primDirty         [maxInFlight][]scene.SlabRange
	layerDirtyBuf     [maxInFlight][maxTrackedDirtySpans]scene.ParamRange
	layerDirty        [maxInFlight][]scene.ParamRange
	paramDirtyBuf     [maxInFlight][maxTrackedDirtySpans]scene.ParamRange
	paramDirty        [maxInFlight][]scene.ParamRange
	brushDirtyBuf     [maxInFlight][maxTrackedDirtySpans]scene.ParamRange
	brushDirty        [maxInFlight][]scene.ParamRange
}

func newUMASlabRing(mtlDev id) umaSlabRing {
	var r umaSlabRing
	r.mtlDev = mtlDev
	for i := range maxInFlight {
		r.prims[i].writeCombined = true
		r.layers[i].writeCombined = true
		r.clips[i].writeCombined = true
		r.params[i].writeCombined = true
		r.brushes[i].writeCombined = true
		r.gradStops[i].writeCombined = true
		r.xforms3D[i].writeCombined = true
		r.primDirty[i] = r.primDirtyScratch[i][:0]
		r.layerDirty[i] = r.layerDirtyBuf[i][:0]
		r.paramDirty[i] = r.paramDirtyBuf[i][:0]
		r.brushDirty[i] = r.brushDirtyBuf[i][:0]
	}
	return r
}

func (r *umaSlabRing) destroy() {
	for i := range maxInFlight {
		r.prims[i].destroy()
		r.layers[i].destroy()
		r.clips[i].destroy()
		r.params[i].destroy()
		r.brushes[i].destroy()
		r.gradStops[i].destroy()
		r.xforms3D[i].destroy()
	}
}

func (r *umaSlabRing) invalidateAll() {
	for i := range maxInFlight {
		r.slotSynced[i] = false
		r.slotFullPrim[i] = true
		r.slotFullLayer[i] = true
		r.slotClipsDirty[i] = true
		r.slotFullParam[i] = true
		r.slotFullBrush[i] = true
		r.slotStopsDirty[i] = true
		r.slotXforms3DDirty[i] = true
		r.slotLayerCount[i] = 0
	}
}

func queueParamRanges(dst []scene.ParamRange, full *bool, src []scene.ParamRange) []scene.ParamRange {
	if len(src) == 0 || *full {
		return dst
	}
	if len(dst)+len(src) > maxTrackedDirtySpans {
		*full = true
		return dst[:0]
	}
	return append(dst, src...)
}

func flushParamTable[T any](buf *umaBuffer, mtlDev id, src []T, stride uint64, dirty []scene.ParamRange, full bool) {
	need := uint64(len(src)) * stride
	if buf.ensure(mtlDev, need) || full {
		if len(src) > 0 && buf.ptr != nil {
			dst := unsafe.Slice((*T)(buf.ptr), len(src))
			copy(dst, src)
		}
		return
	}
	if len(dirty) > 0 && len(src) > 0 && buf.ptr != nil {
		dst := unsafe.Slice((*T)(buf.ptr), len(src))
		for _, pr := range dirty {
			start := int(pr.Start)
			end := start + int(pr.Count)
			if start >= 0 && end <= len(src) && start < end {
				copy(dst[start:end], src[start:end])
			}
		}
	}
}

// syncSlot records frame deltas across all 3 ring slots and flushes pending
// updates into slotIdx in zero allocations.
func (r *umaSlabRing) syncSlot(slotIdx int, plan *scene.FramePlan) {
	if plan == nil {
		return
	}

	// Queue deltas onto all 3 ring slots first.
	for i := range maxInFlight {
		if plan.SlabReallocated || !r.slotSynced[i] {
			r.slotFullPrim[i] = true
		} else if !r.slotFullPrim[i] && len(plan.SlabDirty) > 0 {
			if len(r.primDirty[i])+len(plan.SlabDirty) > maxTrackedDirtySpans {
				r.slotFullPrim[i] = true
				r.primDirty[i] = r.primDirty[i][:0]
			} else {
				r.primDirty[i] = append(r.primDirty[i], plan.SlabDirty...)
			}
		}

		if !r.slotSynced[i] {
			r.slotFullLayer[i] = true
		} else if !r.slotFullLayer[i] {
			if len(plan.LayerDirty) > 0 {
				r.layerDirty[i] = queueParamRanges(r.layerDirty[i], &r.slotFullLayer[i], plan.LayerDirty)
			} else if plan.LayersDirty || len(plan.Layers) != r.slotLayerCount[i] {
				r.slotFullLayer[i] = true
				r.layerDirty[i] = r.layerDirty[i][:0]
			}
		}

		if plan.ClipsDirty || !r.slotSynced[i] {
			r.slotClipsDirty[i] = true
		}

		if !r.slotSynced[i] {
			r.slotFullParam[i] = true
		} else {
			r.paramDirty[i] = queueParamRanges(r.paramDirty[i], &r.slotFullParam[i], plan.ParamDirty)
		}

		if !r.slotSynced[i] {
			r.slotFullBrush[i] = true
		} else {
			r.brushDirty[i] = queueParamRanges(r.brushDirty[i], &r.slotFullBrush[i], plan.BrushDirty)
		}

		if plan.StopsDirty || !r.slotSynced[i] {
			r.slotStopsDirty[i] = true
		}

		if plan.Transforms3DDirty || !r.slotSynced[i] {
			r.slotXforms3DDirty[i] = true
		}
	}

	// Flush accumulated updates for the active ring slot.
	primNeed := uint64(len(plan.Primitives)) * primStrideBytes
	if r.prims[slotIdx].ensure(r.mtlDev, primNeed) || r.slotFullPrim[slotIdx] {
		if len(plan.Primitives) > 0 && r.prims[slotIdx].ptr != nil {
			dst := unsafe.Slice((*scene.Primitive)(r.prims[slotIdx].ptr), len(plan.Primitives))
			copy(dst, plan.Primitives)
		}
	} else if len(r.primDirty[slotIdx]) > 0 && len(plan.Primitives) > 0 && r.prims[slotIdx].ptr != nil {
		dst := unsafe.Slice((*scene.Primitive)(r.prims[slotIdx].ptr), len(plan.Primitives))
		for _, dr := range r.primDirty[slotIdx] {
			start := int(dr.Start)
			end := start + int(dr.Count)
			if start >= 0 && end <= len(plan.Primitives) && start < end {
				copy(dst[start:end], plan.Primitives[start:end])
			}
		}
	}
	r.primDirty[slotIdx] = r.primDirty[slotIdx][:0]
	r.slotFullPrim[slotIdx] = false

	flushParamTable(&r.layers[slotIdx], r.mtlDev, plan.Layers, layerStrideBytes, r.layerDirty[slotIdx], r.slotFullLayer[slotIdx])
	r.layerDirty[slotIdx] = r.layerDirty[slotIdx][:0]
	r.slotFullLayer[slotIdx] = false
	r.slotLayerCount[slotIdx] = len(plan.Layers)

	clipNeed := uint64(len(plan.Clips)) * clipStrideBytes
	if r.clips[slotIdx].ensure(r.mtlDev, clipNeed) || r.slotClipsDirty[slotIdx] {
		if len(plan.Clips) > 0 && r.clips[slotIdx].ptr != nil {
			dst := unsafe.Slice((*scene.ClipNodeGPU)(r.clips[slotIdx].ptr), len(plan.Clips))
			copy(dst, plan.Clips)
		}
	}
	r.slotClipsDirty[slotIdx] = false

	flushParamTable(&r.params[slotIdx], r.mtlDev, plan.Params, paramStrideBytes, r.paramDirty[slotIdx], r.slotFullParam[slotIdx])
	r.paramDirty[slotIdx] = r.paramDirty[slotIdx][:0]
	r.slotFullParam[slotIdx] = false

	flushParamTable(&r.brushes[slotIdx], r.mtlDev, plan.Brushes, brushStrideBytes, r.brushDirty[slotIdx], r.slotFullBrush[slotIdx])
	r.brushDirty[slotIdx] = r.brushDirty[slotIdx][:0]
	r.slotFullBrush[slotIdx] = false

	stopsNeed := uint64(len(plan.GradientStops)) * stopStrideBytes
	if r.gradStops[slotIdx].ensure(r.mtlDev, stopsNeed) || r.slotStopsDirty[slotIdx] {
		if len(plan.GradientStops) > 0 && r.gradStops[slotIdx].ptr != nil {
			dst := unsafe.Slice((*scene.GradientStopGPU)(r.gradStops[slotIdx].ptr), len(plan.GradientStops))
			copy(dst, plan.GradientStops)
		}
	}
	r.slotStopsDirty[slotIdx] = false

	x3dNeed := max(uint64(len(plan.Transforms3D))*xform3DStrideBytes, xform3DStrideBytes)
	if r.xforms3D[slotIdx].ensure(r.mtlDev, x3dNeed) || r.slotXforms3DDirty[slotIdx] {
		if len(plan.Transforms3D) > 0 && r.xforms3D[slotIdx].ptr != nil {
			dst := unsafe.Slice((*scene.Transform3DGPU)(r.xforms3D[slotIdx].ptr), len(plan.Transforms3D))
			copy(dst, plan.Transforms3D)
		}
	}
	r.slotXforms3DDirty[slotIdx] = false

	r.slotSynced[slotIdx] = true
}

// --- B1 ring-staged MTLStorageModePrivate atlas and image textures ---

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
	cs     callScratch

	useSharedTextures     bool
	beforeSharedOverwrite func()

	stageBuf    [maxInFlight]umaBuffer
	retiredObjs [maxInFlight][]id // per-slot retired buffers/textures released after waitUntilCompleted
	stageOffset uint64
	stageSlot   int
	activeCmd   id
	activeBlit  id

	atlasPages [3][maxTrackedAtlasPages]gpuAtlasPage
	images     map[uint16]gpuImageTex
	whiteTex   id

	lastEvictEpoch uint64
	frameUploaded  uint64
	frameCopies    uint32
	needResync     bool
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

func (s *stagedUploadStore) drainAllRetired() {
	hasAny := false
	for i := range s.retiredObjs {
		if len(s.retiredObjs[i]) > 0 {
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
			s.cs.releaseObj(obj)
		}
		s.retiredObjs[i] = s.retiredObjs[i][:0]
	}
}

func (s *stagedUploadStore) destroy() {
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
	releaseObj(s.whiteTex)
	s.whiteTex = 0
}

func (s *stagedUploadStore) beginFrame(cmd id, slotIdx int) {
	if len(s.retiredObjs[slotIdx]) > 0 {
		runtime.LockOSThread()
		pool := s.cs.poolPush()
		for _, obj := range s.retiredObjs[slotIdx] {
			s.cs.releaseObj(obj)
		}
		s.retiredObjs[slotIdx] = s.retiredObjs[slotIdx][:0]
		s.cs.poolPop(pool)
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
	pool := s.cs.poolPush()
	defer runtime.UnlockOSThread()
	defer s.cs.poolPop(pool)

	if s.useSharedTextures {
		tex := createSharedTexture2D(s.mtlDev, mtlPixelFormatR8Unorm, 1, 1, mtlTextureUsageShaderRead)
		if tex == 0 {
			return 0
		}
		px := byte(0xFF)
		s.cs.texReplaceRegion(tex, mtlRegion{Size: mtlSize{W: 1, H: 1, D: 1}}, 0, unsafe.Pointer(&px), 1)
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
		s.cs.releaseObj(tex)
		return 0
	}
	*(*byte)(ptr) = 0xFF
	blit := s.ensureBlit()
	if blit == 0 {
		s.cs.releaseObj(tex)
		return 0
	}
	s.cs.blitCopyBufferToTexture(
		blit,
		buf, off, 1, 1,
		mtlSize{W: 1, H: 1, D: 1},
		tex, 0, 0,
		mtlOrigin{},
	)
	s.whiteTex = tex
	return tex
}

func (s *stagedUploadStore) endBlitIfOpen() {
	if s.activeBlit != 0 {
		runtime.LockOSThread()
		pool := s.cs.poolPush()
		s.cs.msg0(s.activeBlit, selEndEncoding)
		s.cs.releaseObj(s.activeBlit)
		s.activeBlit = 0
		s.cs.poolPop(pool)
		runtime.UnlockOSThread()
	}
}

func (s *stagedUploadStore) ensureBlit() id {
	if s.activeBlit != 0 {
		return s.activeBlit
	}
	if s.activeCmd == 0 && s.queue != 0 {
		cmd := s.cs.msg0(s.queue, selCommandBufferWithUnretainedRefs)
		if cmd != 0 {
			s.cs.msg0(cmd, selRetain)
			s.activeCmd = cmd
		}
	}
	if s.activeCmd != 0 {
		blit := s.cs.msg0(s.activeCmd, selBlitCommandEncoder)
		if blit != 0 {
			s.cs.msg0(blit, selRetain)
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
func (s *stagedUploadStore) checkPurgedAtlases(atlasSync *gpu.AtlasSync) {
	runtime.LockOSThread()
	pool := s.cs.poolPush()
	defer runtime.UnlockOSThread()
	defer s.cs.poolPop(pool)

	for k := range s.atlasPages {
		purged := false
		for p := range s.atlasPages[k] {
			slot := &s.atlasPages[k][p]
			if slot.tex == 0 {
				continue
			}
			state := mtlPurgeableStateKeepCurrent
			if slot.volatile {
				slot.volatile = false
				state = mtlPurgeableStateNonVolatile
			}
			prev := s.cs.msg1(slot.tex, selSetPurgeableState, uintptr(state))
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
			pool := s.cs.poolPush()
			slot.volatile = false
			prev := msg1(slot.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
			s.cs.poolPop(pool)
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
	pool := s.cs.poolPush()
	defer runtime.UnlockOSThread()
	defer s.cs.poolPop(pool)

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
		s.cs.texReplaceRegion(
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
	dst := unsafe.Slice((*byte)(ptr), totalBytes)
	if stride == rowBytes {
		copy(dst, pix[:totalBytes])
	} else {
		for y := 0; y < rh; y++ {
			copy(dst[y*rowBytes:(y+1)*rowBytes], pix[y*stride:y*stride+rowBytes])
		}
	}
	blit := s.ensureBlit()
	if blit == 0 {
		return
	}
	s.cs.blitCopyBufferToTexture(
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
		pool := s.cs.poolPush()
		p.volatile = false
		prev := msg1(p.tex, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))
		s.cs.poolPop(pool)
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
	pool := s.cs.poolPush()
	defer runtime.UnlockOSThread()
	defer s.cs.poolPop(pool)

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

	if s.useSharedTextures {
		// Retire any prior texture so in-flight GPU reads are never overwritten on re-upload.
		s.retireObj(gt.tex)
		gt.tex = createSharedTexture2DWithSwizzle(s.mtlDev, pf, entry.Width, entry.Height, mtlTextureUsageShaderRead, swizzle)
		gt.w = entry.Width
		gt.h = entry.Height
		gt.fmt = entry.Format
		gt.pixelFmt = pf
		gt.byteSize = uint64(entry.Width * entry.Height * entry.Format.BytesPerPixel())
		rowBytes := entry.Width * entry.Format.BytesPerPixel()
		totalBytes := uint64(rowBytes * entry.Height)
		if gt.tex != 0 && totalBytes > 0 && entry.Stride >= rowBytes && len(entry.Pix) >= (entry.Height-1)*entry.Stride+rowBytes {
			s.cs.texReplaceRegion(
				gt.tex,
				mtlRegion{Size: mtlSize{W: uint64(entry.Width), H: uint64(entry.Height), D: 1}},
				0,
				unsafe.Pointer(&entry.Pix[0]),
				uint64(entry.Stride),
			)
			runtime.KeepAlive(entry.Pix)
			s.frameUploaded += totalBytes
			s.frameCopies++
		}
		gt.gen = entry.Generation
		gt.lastUsed = curFrame
		s.images[imageID] = gt
		return gt.tex
	}

	if !exists || gt.w != entry.Width || gt.h != entry.Height || gt.pixelFmt != pf || gt.fmt != entry.Format || gt.tex == 0 {
		s.retireObj(gt.tex)
		gt.tex = createPrivateTexture2DWithSwizzle(s.mtlDev, pf, entry.Width, entry.Height, mtlTextureUsageShaderRead, swizzle)
		gt.w = entry.Width
		gt.h = entry.Height
		gt.fmt = entry.Format
		gt.pixelFmt = pf
		gt.byteSize = uint64(entry.Width * entry.Height * entry.Format.BytesPerPixel())
	}

	rowBytes := entry.Width * entry.Format.BytesPerPixel()
	totalBytes := uint64(rowBytes * entry.Height)
	buf, ptr, off := s.allocStage(totalBytes)
	if ptr == nil {
		return 0
	}
	dst := unsafe.Slice((*byte)(ptr), totalBytes)
	if entry.Stride == rowBytes {
		copy(dst, entry.Pix[:totalBytes])
	} else {
		for y := 0; y < entry.Height; y++ {
			copy(dst[y*rowBytes:(y+1)*rowBytes], entry.Pix[y*entry.Stride:y*entry.Stride+rowBytes])
		}
	}
	if blit := s.ensureBlit(); blit != 0 {
		s.cs.blitCopyBufferToTexture(
			blit,
			buf, off, uint64(rowBytes), totalBytes,
			mtlSize{W: uint64(entry.Width), H: uint64(entry.Height), D: 1},
			gt.tex, 0, 0,
			mtlOrigin{X: 0, Y: 0, Z: 0},
		)
		s.frameUploaded += totalBytes
		s.frameCopies++
	}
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

func createPrivateTexture2D(mtlDev id, pixelFmt uint64, w, h int, usage uint64) id {
	return createTexture2DWithSwizzle(mtlDev, pixelFmt, w, h, mtlStorageModePrivate, usage, 0)
}

func createPrivateTexture2DWithSwizzle(mtlDev id, pixelFmt uint64, w, h int, usage uint64, swizzle uint32) id {
	return createTexture2DWithSwizzle(mtlDev, pixelFmt, w, h, mtlStorageModePrivate, usage, swizzle)
}

func createSharedTexture2D(mtlDev id, pixelFmt uint64, w, h int, usage uint64) id {
	return createTexture2DWithSwizzle(mtlDev, pixelFmt, w, h, mtlStorageModeShared, usage, 0)
}

func createSharedTexture2DWithSwizzle(mtlDev id, pixelFmt uint64, w, h int, usage uint64, swizzle uint32) id {
	return createTexture2DWithSwizzle(mtlDev, pixelFmt, w, h, mtlStorageModeShared, usage, swizzle)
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
