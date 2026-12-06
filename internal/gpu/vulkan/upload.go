//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"syscall"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

const descPoolBatchSize = 512

// vkUploadStore manages the B1 persistent staging ring buffer, GPU atlas pages,
// cached decoded images, and pre-allocated set-1 texture descriptors.
type vkUploadStore struct {
	d *Device

	descPools           []vkDescriptorPool
	freeDescSets        []vkDescriptorSet
	deferredDescSets    [maxInFlight][]vkDescriptorSet
	atlasPages          [3][maxTrackedAtlasPages]vkTex
	images              map[uint16]*vkTex
	extImages           map[uint16]*vkExtTex
	whiteTex            vkTex
	zeroTex             vkTex
	lastImageEvictEpoch uint64
	lastExtEvictEpoch   uint64
	deferred            [maxInFlight][]vkTex
	deferredBufs        [maxInFlight][]vkBufferMem

	stageBuf    [maxInFlight]vkBufferMem
	stageOffset uint64
	activeCmd   vkCommandBuffer
	activeSlot  int
	ensureCmdFn func() vkCommandBuffer

	uploadedBytes uint64
	stagedCopies  uint32

	// Heap-pinned scratch structs to keep steady-state uploads at 0 allocs.
	barScratch      vkImageMemoryBarrier
	dirtyTexScratch [64]*vkTex
	dirtyBars       [64]vkImageMemoryBarrier
	dirtyCount      int
	copyBuf         vkBuffer
	copyImg         vkImage
	copyRegions     [64]vkBufferImageCopy
	copyCount       int

	bindlessPool         vkDescriptorPool
	bindlessSets         [maxInFlight][3]vkDescriptorSet
	bindlessCachedViews  [maxInFlight][3][64]vkImageView
	bindlessCachedSamps  [maxInFlight][3][64]vkSampler
	bindlessAtlasGen     [maxInFlight][2]uint64
	atlasGen             [3]uint64
	bindlessInfoScratch  [64]vkDescriptorImageInfo
	bindlessWantViews    [64]vkImageView
	bindlessWantSamplers [64]vkSampler
	bindlessImgLocked    [64]vkSampler
	bindlessImgScratch   [64]vkSampler

	customTexPools   []vkDescriptorPool
	customTexSets    [maxInFlight][]vkDescriptorSet
	customTexCursor  [maxInFlight]int
	customTexInfos   [4]vkDescriptorImageInfo
	customTexWrites  [4]vkWriteDescriptorSet
}

type vkExtTex struct {
	tex      vkTex
	texUV    vkTex
	isNV12   bool
	cs       gpu.YCbCrColorSpace
	rng      gpu.YCbCrRange
	gen      uint64
	kind     gpu.ExternalHandleKind
	handle   uintptr
	uvHandle uintptr
	lastUsed uint64
}

func newVKUploadStore(d *Device) (*vkUploadStore, error) {
	s := &vkUploadStore{
		d:            d,
		descPools:    make([]vkDescriptorPool, 0, 2),
		images:       make(map[uint16]*vkTex, 32),
		extImages:    make(map[uint16]*vkExtTex, 8),
		freeDescSets: make([]vkDescriptorSet, 0, 16),
	}
	s.atlasGen = [3]uint64{1, 1, 1}
	if err := s.addDescPool(); err != nil {
		return nil, err
	}
	if d.hasBindless && d.setLayoutBindless != 0 {
		s.initBindlessPool()
	}
	return s, nil
}

func (s *vkUploadStore) initBindlessPool() {
	const numSets = maxInFlight * 3
	ps := vkDescriptorPoolSize{
		Type:            vkDescriptorTypeCombinedImageSampler,
		DescriptorCount: numSets * 64,
	}
	dpCI := vkDescriptorPoolCreateInfo{
		SType:         vkStructureTypeDescriptorPoolCreateInfo,
		Flags:         vkDescriptorPoolCreateUpdateAfterBindBit,
		MaxSets:       numSets,
		PoolSizeCount: 1,
		PPoolSizes:    &ps,
	}
	var pool vkDescriptorPool
	if res := vkCall4(s.d.dp.createDescriptorPool, s.d.dev, uintptr(unsafe.Pointer(&dpCI)), 0, uintptr(unsafe.Pointer(&pool))); res != vkSuccess || pool == 0 {
		return
	}
	var layouts [numSets]vkDescriptorSetLayout
	for i := range layouts {
		layouts[i] = s.d.setLayoutBindless
	}
	var sets [numSets]vkDescriptorSet
	allocInfo := vkDescriptorSetAllocateInfo{
		SType:              vkStructureTypeDescriptorSetAllocateInfo,
		DescriptorPool:     pool,
		DescriptorSetCount: numSets,
		PSetLayouts:        &layouts[0],
	}
	if res := vkCall3(s.d.dp.allocateDescriptorSets, s.d.dev, uintptr(unsafe.Pointer(&allocInfo)), uintptr(unsafe.Pointer(&sets[0]))); res != vkSuccess {
		vkCall3NoPtr(s.d.dp.destroyDescriptorPool, s.d.dev, uintptr(pool), 0)
		return
	}
	s.bindlessPool = pool
	for slot := range maxInFlight {
		for bucket := range 3 {
			s.bindlessSets[slot][bucket] = sets[slot*3+bucket]
		}
	}
}

func (s *vkUploadStore) syncBindlessSet(slot, bucket int) vkDescriptorSet {
	ds := s.bindlessSets[slot][bucket]
	if ds == 0 {
		return 0
	}
	changed := false
	for k := range 64 {
		if s.bindlessWantViews[k] != s.bindlessCachedViews[slot][bucket][k] ||
			s.bindlessWantSamplers[k] != s.bindlessCachedSamps[slot][bucket][k] {
			changed = true
			break
		}
	}
	if !changed {
		return ds
	}
	for k := range 64 {
		vw := s.bindlessWantViews[k]
		if vw == 0 {
			vw = s.whiteTex.view
		}
		sp := s.bindlessWantSamplers[k]
		if sp == 0 {
			sp = s.d.samplerLinear
		}
		s.bindlessInfoScratch[k] = vkDescriptorImageInfo{
			Sampler:     sp,
			ImageView:   vw,
			ImageLayout: vkImageLayoutShaderReadOnlyOptimal,
		}
		s.bindlessCachedViews[slot][bucket][k] = s.bindlessWantViews[k]
		s.bindlessCachedSamps[slot][bucket][k] = s.bindlessWantSamplers[k]
	}
	w := vkWriteDescriptorSet{
		SType:           vkStructureTypeWriteDescriptorSet,
		DstSet:          ds,
		DstBinding:      0,
		DescriptorCount: 64,
		DescriptorType:  vkDescriptorTypeCombinedImageSampler,
		PImageInfo:      &s.bindlessInfoScratch[0],
	}
	vkCall5(s.d.dp.updateDescriptorSets, s.d.dev, 1, uintptr(unsafe.Pointer(&w)), 0, 0)
	return ds
}

// syncBindlessAtlas populates all 64 slots of the atlas bindless descriptor set
// for kind so multiple bindless runs in the same frame share one stable table
// without overwriting pages needed by earlier draws in the command buffer.
func (s *vkUploadStore) syncBindlessAtlas(slot int, kind scene.AtlasKind) vkDescriptorSet {
	bucket := 0
	if kind == scene.AtlasColor {
		bucket = 1
	}
	ds := s.bindlessSets[slot][bucket]
	if ds == 0 {
		return 0
	}
	gen := s.atlasGen[kind]
	if s.bindlessAtlasGen[slot][bucket] == gen {
		return ds
	}
	for p := range 64 {
		s.bindlessWantViews[p] = s.atlasView(kind, atlas.PageID(p))
		s.bindlessWantSamplers[p] = s.d.samplerLinear
	}
	res := s.syncBindlessSet(slot, bucket)
	s.bindlessAtlasGen[slot][bucket] = gen
	return res
}

func (s *vkUploadStore) invalidateBindlessAtlas() {
	s.atlasGen[0]++
	s.atlasGen[1]++
	s.atlasGen[2]++
}

// syncBindlessImages populates all live image slots (< 64) in the bindless image
// descriptor set from s.bindlessImgScratch while preserving samplers already
// locked by earlier draws in this frame. Returns 0 on sampler conflict so the
// caller can fall back to per-image descriptors.
func (s *vkUploadStore) syncBindlessImages(slot int) vkDescriptorSet {
	const bucket = 2
	if s.bindlessSets[slot][bucket] == 0 {
		return 0
	}
	for id := range 64 {
		want := s.bindlessImgScratch[id]
		if want != 0 && s.bindlessImgLocked[id] != 0 && s.bindlessImgLocked[id] != want {
			return 0
		}
	}
	for id := range 64 {
		s.bindlessWantViews[id] = s.imageView(uint16(id))
		if want := s.bindlessImgScratch[id]; want != 0 {
			s.bindlessImgLocked[id] = want
		}
		s.bindlessWantSamplers[id] = s.bindlessImgLocked[id]
	}
	return s.syncBindlessSet(slot, bucket)
}

func (s *vkUploadStore) addDescPool() error {
	ps := vkDescriptorPoolSize{
		Type:            vkDescriptorTypeCombinedImageSampler,
		DescriptorCount: descPoolBatchSize,
	}
	dpCI := vkDescriptorPoolCreateInfo{
		SType:         vkStructureTypeDescriptorPoolCreateInfo,
		MaxSets:       descPoolBatchSize,
		PoolSizeCount: 1,
		PPoolSizes:    &ps,
	}
	var pool vkDescriptorPool
	if res := vkCall4(s.d.dp.createDescriptorPool, s.d.dev, uintptr(unsafe.Pointer(&dpCI)), 0, uintptr(unsafe.Pointer(&pool))); res != vkSuccess || pool == 0 {
		return s.d.vkErr("vkCreateDescriptorPool(tex)", res)
	}
	s.descPools = append(s.descPools, pool)
	return nil
}

func (s *vkUploadStore) allocTexDescriptor(view vkImageView) vkDescriptorSet {
	return s.allocTexDescriptorWithSampler(view, s.d.samplerLinear)
}

func (s *vkUploadStore) allocTexDescriptorWithSampler(view vkImageView, samp vkSampler) vkDescriptorSet {
	if view == 0 {
		return 0
	}
	if n := len(s.freeDescSets); n > 0 {
		ds := s.freeDescSets[n-1]
		s.freeDescSets = s.freeDescSets[:n-1]
		s.writeTexDescriptorWithSampler(ds, view, samp)
		return ds
	}
	if len(s.descPools) == 0 {
		if err := s.addDescPool(); err != nil {
			return 0
		}
	}
	layout := s.d.setLayoutSampler
	for attempt := 0; attempt < 2; attempt++ {
		pool := s.descPools[len(s.descPools)-1]
		var ds vkDescriptorSet
		allocInfo := vkDescriptorSetAllocateInfo{
			SType:              vkStructureTypeDescriptorSetAllocateInfo,
			DescriptorPool:     pool,
			DescriptorSetCount: 1,
			PSetLayouts:        &layout,
		}
		res := vkCall3(s.d.dp.allocateDescriptorSets, s.d.dev, uintptr(unsafe.Pointer(&allocInfo)), uintptr(unsafe.Pointer(&ds)))
		if res == vkSuccess && ds != 0 {
			s.writeTexDescriptorWithSampler(ds, view, samp)
			return ds
		}
		if err := s.addDescPool(); err != nil {
			return 0
		}
	}
	return 0
}

// freeTexDescriptor retires ds into the current frame slot's deferred list so
// it is never mutated or reused while still referenced by an in-flight command buffer.
func (s *vkUploadStore) freeTexDescriptor(ds vkDescriptorSet) {
	if ds != 0 {
		slot := s.activeSlot % maxInFlight
		s.deferredDescSets[slot] = append(s.deferredDescSets[slot], ds)
	}
}

func (s *vkUploadStore) reuseTexDescriptor(oldDS vkDescriptorSet, view vkImageView) vkDescriptorSet {
	if oldDS != 0 {
		s.freeTexDescriptor(oldDS)
	}
	if view == 0 {
		return 0
	}
	return s.allocTexDescriptor(view)
}

func (s *vkUploadStore) writeTexDescriptorWithSampler(ds vkDescriptorSet, view vkImageView, samp vkSampler) {
	if samp == 0 {
		samp = s.d.samplerLinear
	}
	imgInfo := vkDescriptorImageInfo{
		Sampler:     samp,
		ImageView:   view,
		ImageLayout: vkImageLayoutShaderReadOnlyOptimal,
	}
	w := vkWriteDescriptorSet{
		SType:           vkStructureTypeWriteDescriptorSet,
		DstSet:          ds,
		DstBinding:      0,
		DescriptorCount: 1,
		DescriptorType:  vkDescriptorTypeCombinedImageSampler,
		PImageInfo:      &imgInfo,
	}
	vkCall5(s.d.dp.updateDescriptorSets, s.d.dev, 1, uintptr(unsafe.Pointer(&w)), 0, 0)
}

func (s *vkUploadStore) ensureActiveCmd() vkCommandBuffer {
	if s.activeCmd == 0 && s.ensureCmdFn != nil {
		s.activeCmd = s.ensureCmdFn()
	}
	return s.activeCmd
}

func (s *vkUploadStore) beginUploads(cmd vkCommandBuffer, slot int) {
	s.activeCmd = cmd
	s.activeSlot = slot % maxInFlight
	s.stageOffset = 0
	s.uploadedBytes = 0
	s.stagedCopies = 0
	s.dirtyCount = 0
	s.copyCount = 0
	s.copyBuf = 0
	s.copyImg = 0
	clear(s.bindlessImgLocked[:])
}

func (s *vkUploadStore) flushCopyRegions() {
	if s.copyCount == 0 || s.activeCmd == 0 {
		s.copyCount = 0
		s.copyBuf = 0
		s.copyImg = 0
		return
	}
	vkCall6(s.d.dp.cmdCopyBufferToImage, s.activeCmd,
		uintptr(s.copyBuf), uintptr(s.copyImg), uintptr(vkImageLayoutTransferDstOptimal),
		uintptr(s.copyCount), uintptr(unsafe.Pointer(&s.copyRegions[0])))
	s.copyCount = 0
	s.copyBuf = 0
	s.copyImg = 0
}

func (s *vkUploadStore) flushDirtyBarriers() {
	if s.dirtyCount == 0 || s.activeCmd == 0 {
		s.dirtyCount = 0
		return
	}
	n := 0
	for i := 0; i < s.dirtyCount; i++ {
		t := s.dirtyTexScratch[i]
		s.dirtyTexScratch[i] = nil
		if t == nil || t.img == 0 || !t.dirtyTransfer {
			continue
		}
		s.dirtyBars[n] = vkImageMemoryBarrier{
			SType:               vkStructureTypeImageMemoryBarrier,
			SrcAccessMask:       vkAccessTransferWriteBit,
			DstAccessMask:       vkAccessShaderReadBit,
			OldLayout:           vkImageLayoutTransferDstOptimal,
			NewLayout:           vkImageLayoutShaderReadOnlyOptimal,
			SrcQueueFamilyIndex: vkQueueFamilyIgnored,
			DstQueueFamilyIndex: vkQueueFamilyIgnored,
			Image:               t.img,
			SubresourceRange: vkImageSubresourceRange{
				AspectMask: vkImageAspectColorBit,
				LevelCount: 1,
				LayerCount: 1,
			},
		}
		t.layout = vkImageLayoutShaderReadOnlyOptimal
		t.dirtyTransfer = false
		n++
	}
	s.dirtyCount = 0
	if n > 0 {
		vkCall10(s.d.dp.cmdPipelineBarrier, s.activeCmd,
			uintptr(vkPipelineStageTransferBit), uintptr(vkPipelineStageFragmentShaderBit),
			0, 0, 0, 0, 0,
			uintptr(n), uintptr(unsafe.Pointer(&s.dirtyBars[0])))
		s.invalidateBindlessAtlas()
	}
}

func (s *vkUploadStore) markDirtyTransfer(t *vkTex) {
	if t.dirtyTransfer {
		return
	}
	if s.dirtyCount == len(s.dirtyTexScratch) {
		s.flushCopyRegions()
		s.flushDirtyBarriers()
	}
	t.dirtyTransfer = true
	s.dirtyTexScratch[s.dirtyCount] = t
	s.dirtyCount++
}

func (s *vkUploadStore) queueCopyRegion(stBuf vkBuffer, t *vkTex, region vkBufferImageCopy) {
	if s.copyCount > 0 && (stBuf != s.copyBuf || t.img != s.copyImg || s.copyCount == len(s.copyRegions)) {
		s.flushCopyRegions()
	}
	s.copyBuf = stBuf
	s.copyImg = t.img
	s.copyRegions[s.copyCount] = region
	s.copyCount++
	s.markDirtyTransfer(t)
}

func (s *vkUploadStore) endUploads() {
	if s.activeCmd == 0 {
		return
	}
	s.flushCopyRegions()
	s.flushDirtyBarriers()
	s.activeCmd = 0
}

func (s *vkUploadStore) allocCustomTexSet(slot int, views [gpu.MaxCustomTextures]vkImageView, samplers [gpu.MaxCustomTextures]vkSampler) vkDescriptorSet {
	slot = slot % maxInFlight
	cur := s.customTexCursor[slot]
	if cur >= len(s.customTexSets[slot]) {
		const batch = 64
		ps := vkDescriptorPoolSize{
			Type:            vkDescriptorTypeCombinedImageSampler,
			DescriptorCount: batch * gpu.MaxCustomTextures,
		}
		dpCI := vkDescriptorPoolCreateInfo{
			SType:         vkStructureTypeDescriptorPoolCreateInfo,
			MaxSets:       batch,
			PoolSizeCount: 1,
			PPoolSizes:    &ps,
		}
		var pool vkDescriptorPool
		if res := vkCall4(s.d.dp.createDescriptorPool, s.d.dev, uintptr(unsafe.Pointer(&dpCI)), 0, uintptr(unsafe.Pointer(&pool))); res != vkSuccess || pool == 0 {
			return 0
		}
		s.customTexPools = append(s.customTexPools, pool)
		var layouts [batch]vkDescriptorSetLayout
		for i := range layouts {
			layouts[i] = s.d.setLayoutCustomTex
		}
		var sets [batch]vkDescriptorSet
		allocInfo := vkDescriptorSetAllocateInfo{
			SType:              vkStructureTypeDescriptorSetAllocateInfo,
			DescriptorPool:     pool,
			DescriptorSetCount: batch,
			PSetLayouts:        &layouts[0],
		}
		if res := vkCall3(s.d.dp.allocateDescriptorSets, s.d.dev, uintptr(unsafe.Pointer(&allocInfo)), uintptr(unsafe.Pointer(&sets[0]))); res != vkSuccess {
			return 0
		}
		s.customTexSets[slot] = append(s.customTexSets[slot], sets[:]...)
	}
	ds := s.customTexSets[slot][cur]
	s.customTexCursor[slot] = cur + 1

	s.ensureZeroTex()
	zeroView := s.zeroTex.view
	for k := range gpu.MaxCustomTextures {
		vw := views[k]
		if vw == 0 {
			vw = zeroView
		}
		sp := samplers[k]
		if sp == 0 {
			sp = s.d.samplerLinear
		}
		s.customTexInfos[k] = vkDescriptorImageInfo{
			Sampler:     sp,
			ImageView:   vw,
			ImageLayout: vkImageLayoutShaderReadOnlyOptimal,
		}
		s.customTexWrites[k] = vkWriteDescriptorSet{
			SType:           vkStructureTypeWriteDescriptorSet,
			DstSet:          ds,
			DstBinding:      uint32(k),
			DescriptorCount: 1,
			DescriptorType:  vkDescriptorTypeCombinedImageSampler,
			PImageInfo:      &s.customTexInfos[k],
		}
	}
	vkCall5(s.d.dp.updateDescriptorSets, s.d.dev, gpu.MaxCustomTextures, uintptr(unsafe.Pointer(&s.customTexWrites[0])), 0, 0)
	return ds
}

func (s *vkUploadStore) gcSlot(slot int) {
	slot = slot % maxInFlight
	s.customTexCursor[slot] = 0
	if len(s.deferred[slot]) > 0 {
		for i := range s.deferred[slot] {
			s.d.destroyTexture(&s.deferred[slot][i])
		}
		s.deferred[slot] = s.deferred[slot][:0]
	}
	if len(s.deferredBufs[slot]) > 0 {
		for i := range s.deferredBufs[slot] {
			s.deferredBufs[slot][i].destroy(s.d)
		}
		s.deferredBufs[slot] = s.deferredBufs[slot][:0]
	}
	if len(s.deferredDescSets[slot]) > 0 {
		s.freeDescSets = append(s.freeDescSets, s.deferredDescSets[slot]...)
		s.deferredDescSets[slot] = s.deferredDescSets[slot][:0]
	}
}

func (s *vkUploadStore) deferDestroy(t vkTex) {
	if t.img == 0 && t.view == 0 && t.mem == 0 && !t.poolAlloc.pooled {
		return
	}
	t.descSet = 0
	t.descSetNearest = 0
	slot := s.activeSlot % maxInFlight
	s.deferred[slot] = append(s.deferred[slot], t)
}

func (s *vkUploadStore) allocStaging(nbytes uint64) (buf vkBuffer, off uint64, ptr unsafe.Pointer, ok bool) {
	slot := s.activeSlot % maxInFlight
	ring := &s.stageBuf[slot]
	align := max(s.d.pdProps.Limits.OptimalBufferCopyOffsetAlignment, 16)
	aligned := alignUpU64(s.stageOffset, align)
	need := aligned + nbytes

	if ring.buf == 0 || ring.capBytes < need {
		oldCap := ring.capBytes
		if s.copyCount > 0 && s.copyBuf == ring.buf {
			s.flushCopyRegions()
		}
		if ring.buf != 0 && (s.stagedCopies > 0 || s.stageOffset > 0) {
			s.deferredBufs[slot] = append(s.deferredBufs[slot], *ring)
			*ring = vkBufferMem{}
		}
		s.stageOffset = 0
		aligned = 0
		need = nbytes
		targetCap := max(oldCap*2, need*2, defaultStagingBytes)
		// Prefer HOST_CACHED coherent RAM for CPU staging writes (4x+ faster than
		// uncached write-combined VRAM on unified-memory APUs while staying coherent).
		if !ring.ensure(s.d, targetCap, vkBufferUsageTransferSrcBit, vkMemoryPropertyHostCachedBit) {
			return 0, 0, nil, false
		}
	}
	s.stageOffset = need
	return ring.buf, aligned, unsafe.Add(ring.ptr, aligned), true
}

func copyPixelsToStaging(dstPtr unsafe.Pointer, pix []byte, rowBytes, h, stride int) {
	totalBytes := rowBytes * h
	dst := unsafe.Slice((*byte)(dstPtr), totalBytes)
	if stride == rowBytes {
		copy(dst, pix[:totalBytes])
		return
	}
	for y := range h {
		copy(dst[y*rowBytes:(y+1)*rowBytes], pix[y*stride:y*stride+rowBytes])
	}
}

func (s *vkUploadStore) ensureWhiteTex() vkDescriptorSet {
	if s.whiteTex.img != 0 {
		return s.whiteTex.descSet
	}
	cmd := s.ensureActiveCmd()
	if cmd == 0 {
		return 0
	}
	nt, ok := s.d.createTexture2D(1, 1, vkFormatR8Unorm,
		vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok {
		return 0
	}
	stBuf, stOff, stPtr, ok := s.allocStaging(1)
	if !ok {
		s.d.destroyTexture(&nt)
		return 0
	}
	*(*byte)(stPtr) = 0xFF
	if s.copyCount > 0 {
		s.flushCopyRegions()
	}
	cmdTransitionImage(s.d, cmd, &s.barScratch, nt.img, vkImageAspectColorBit,
		vkImageLayoutUndefined, vkImageLayoutTransferDstOptimal,
		0, vkAccessTransferWriteBit,
		vkPipelineStageTopOfPipeBit, vkPipelineStageTransferBit)
	nt.layout = vkImageLayoutTransferDstOptimal
	nt.bpp = 1
	nt.descSet = s.allocTexDescriptor(nt.view)
	s.whiteTex = nt
	s.queueCopyRegion(stBuf, &s.whiteTex, vkBufferImageCopy{
		BufferOffset:      stOff,
		BufferRowLength:   1,
		BufferImageHeight: 1,
		ImageSubresource: vkImageSubresourceLayers{
			AspectMask: vkImageAspectColorBit,
			LayerCount: 1,
		},
		ImageExtent: vkExtent3D{Width: 1, Height: 1, Depth: 1},
	})
	s.uploadedBytes++
	s.stagedCopies++
	return s.whiteTex.descSet
}

func (s *vkUploadStore) ensureZeroTex() vkDescriptorSet {
	if s.zeroTex.img != 0 {
		return s.zeroTex.descSet
	}
	cmd := s.ensureActiveCmd()
	if cmd == 0 {
		return 0
	}
	nt, ok := s.d.createTexture2D(1, 1, vkFormatR8G8B8A8Unorm,
		vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok {
		return 0
	}
	stBuf, stOff, stPtr, ok := s.allocStaging(4)
	if !ok {
		s.d.destroyTexture(&nt)
		return 0
	}
	*(*uint32)(stPtr) = 0
	if s.copyCount > 0 {
		s.flushCopyRegions()
	}
	cmdTransitionImage(s.d, cmd, &s.barScratch, nt.img, vkImageAspectColorBit,
		vkImageLayoutUndefined, vkImageLayoutTransferDstOptimal,
		0, vkAccessTransferWriteBit,
		vkPipelineStageTopOfPipeBit, vkPipelineStageTransferBit)
	nt.layout = vkImageLayoutTransferDstOptimal
	nt.bpp = 4
	nt.descSet = s.allocTexDescriptor(nt.view)
	s.zeroTex = nt
	s.queueCopyRegion(stBuf, &s.zeroTex, vkBufferImageCopy{
		BufferOffset:      stOff,
		BufferRowLength:   1,
		BufferImageHeight: 1,
		ImageSubresource: vkImageSubresourceLayers{
			AspectMask: vkImageAspectColorBit,
			LayerCount: 1,
		},
		ImageExtent: vkExtent3D{Width: 1, Height: 1, Depth: 1},
	})
	s.uploadedBytes += 4
	s.stagedCopies++
	return s.zeroTex.descSet
}

func (s *vkUploadStore) EnsurePage(kind scene.AtlasKind, page atlas.PageID, w, h, bpp int, gen uint64) {
	k := int(kind)
	p := int(page)
	if k < 0 || k >= len(s.atlasPages) || p < 0 || p >= maxTrackedAtlasPages || w <= 0 || h <= 0 {
		return
	}
	ap := &s.atlasPages[k][p]
	if ap.img != 0 && ap.w == w && ap.h == h && ap.bpp == bpp && ap.gen == gen {
		return
	}
	oldDS := ap.descSet
	if ap.img != 0 {
		if ap.img == s.copyImg {
			s.flushCopyRegions()
		}
		s.deferDestroy(*ap)
		*ap = vkTex{}
	}
	nt, ok := s.d.createTexture2D(uint32(w), uint32(h), vkFormatForBPP(bpp),
		vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok {
		s.freeTexDescriptor(oldDS)
		return
	}
	nt.bpp = bpp
	nt.gen = gen
	nt.descSet = s.reuseTexDescriptor(oldDS, nt.view)
	*ap = nt
	s.atlasGen[k]++
}

func (s *vkUploadStore) UploadRect(kind scene.AtlasKind, page atlas.PageID, rect image.Rectangle, pix []byte, stride int) {
	k := int(kind)
	p := int(page)
	if k < 0 || k >= len(s.atlasPages) || p < 0 || p >= maxTrackedAtlasPages || rect.Empty() {
		return
	}
	ap := &s.atlasPages[k][p]
	if ap.img == 0 {
		return
	}
	rowBytes := rect.Dx() * ap.bpp
	h := rect.Dy()
	totalBytes := uint64(rowBytes * h)
	if totalBytes == 0 || stride < rowBytes || len(pix) < (h-1)*stride+rowBytes {
		return
	}
	cmd := s.ensureActiveCmd()
	if cmd == 0 {
		return
	}
	stBuf, stOff, stPtr, ok := s.allocStaging(totalBytes)
	if !ok {
		return
	}
	copyPixelsToStaging(stPtr, pix, rowBytes, h, stride)

	if ap.layout != vkImageLayoutTransferDstOptimal {
		if s.copyCount > 0 {
			s.flushCopyRegions()
		}
		srcStage := uint32(vkPipelineStageTopOfPipeBit)
		srcAcc := uint32(0)
		if ap.layout == vkImageLayoutShaderReadOnlyOptimal {
			srcStage = vkPipelineStageFragmentShaderBit
			srcAcc = vkAccessShaderReadBit
		}
		cmdTransitionImage(s.d, cmd, &s.barScratch, ap.img, vkImageAspectColorBit,
			ap.layout, vkImageLayoutTransferDstOptimal,
			srcAcc, vkAccessTransferWriteBit,
			srcStage, vkPipelineStageTransferBit)
		ap.layout = vkImageLayoutTransferDstOptimal
	}

	s.queueCopyRegion(stBuf, ap, vkBufferImageCopy{
		BufferOffset:      stOff,
		BufferRowLength:   uint32(rect.Dx()),
		BufferImageHeight: uint32(h),
		ImageSubresource: vkImageSubresourceLayers{
			AspectMask: vkImageAspectColorBit,
			LayerCount: 1,
		},
		ImageOffset: vkOffset3D{X: int32(rect.Min.X), Y: int32(rect.Min.Y), Z: 0},
		ImageExtent: vkExtent3D{Width: uint32(rect.Dx()), Height: uint32(h), Depth: 1},
	})
	s.uploadedBytes += totalBytes
	s.stagedCopies++
}

func (s *vkUploadStore) ReleasePage(kind scene.AtlasKind, page atlas.PageID) {
	k := int(kind)
	p := int(page)
	if k < 0 || k >= len(s.atlasPages) || p < 0 || p >= maxTrackedAtlasPages {
		return
	}
	ap := &s.atlasPages[k][p]
	if ap.img != 0 {
		if ap.img == s.copyImg {
			s.flushCopyRegions()
		}
		s.deferDestroy(*ap)
		ds := ap.descSet
		*ap = vkTex{descSet: ds}
		s.atlasGen[k]++
	}
}

func (s *vkUploadStore) atlasDescriptor(kind scene.AtlasKind, page atlas.PageID) vkDescriptorSet {
	k := int(kind)
	p := int(page)
	if k < 0 || k >= len(s.atlasPages) || p < 0 || p >= maxTrackedAtlasPages {
		return 0
	}
	return s.atlasPages[k][p].descSet
}

func (s *vkUploadStore) prepareImage(idKey uint16, cache *gpu.ImageCache, curFrame uint64) {
	if cache == nil || idKey == 0 {
		return
	}
	imgFrame := cache.Frame()
	if imgFrame == 0 {
		imgFrame = curFrame
	}
	ent, ok := cache.Get(idKey, imgFrame)
	if !ok || ent.Width <= 0 || ent.Height <= 0 || len(ent.Pix) == 0 {
		return
	}
	bpp := ent.Format.BytesPerPixel()
	rowBytes := ent.Width * bpp
	totalBytes := uint64(rowBytes * ent.Height)
	if totalBytes == 0 || ent.Stride < rowBytes || len(ent.Pix) < (ent.Height-1)*ent.Stride+rowBytes {
		return
	}
	vkFmt := vkFormatForImage(ent.Format)
	cur := s.images[idKey]
	if cur != nil && cur.img != 0 && cur.gen == ent.Generation && cur.w == ent.Width && cur.h == ent.Height && cur.fmt == vkFmt {
		cur.lastUsed = curFrame
		return
	}

	cmd := s.ensureActiveCmd()
	if cmd == 0 {
		return
	}
	stBuf, stOff, stPtr, ok := s.allocStaging(totalBytes)
	if !ok {
		return
	}

	var oldDS, oldNearestDS vkDescriptorSet
	if cur != nil {
		oldDS = cur.descSet
		oldNearestDS = cur.descSetNearest
		if cur.img != 0 {
			if cur.img == s.copyImg {
				s.flushCopyRegions()
			}
			s.deferDestroy(*cur)
		}
	}
	nt, created := s.d.createTexture2D(uint32(ent.Width), uint32(ent.Height), vkFmt,
		vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !created {
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		if cur != nil {
			*cur = vkTex{}
			delete(s.images, idKey)
		}
		return
	}
	nt.bpp = bpp
	nt.gen = ent.Generation
	nt.lastUsed = curFrame
	nt.descSet = s.reuseTexDescriptor(oldDS, nt.view)
	if nt.descSet == 0 {
		s.freeTexDescriptor(oldNearestDS)
		s.d.destroyTexture(&nt)
		if cur != nil {
			*cur = vkTex{}
			delete(s.images, idKey)
		}
		return
	}
	if oldNearestDS != 0 {
		s.freeTexDescriptor(oldNearestDS)
		nt.descSetNearest = s.allocTexDescriptorWithSampler(nt.view, s.d.samplerNearest)
	}

	if cur == nil {
		cur = new(vkTex)
		s.images[idKey] = cur
	}
	*cur = nt

	copyPixelsToStaging(stPtr, ent.Pix, rowBytes, ent.Height, ent.Stride)
	if s.copyCount > 0 {
		s.flushCopyRegions()
	}
	cmdTransitionImage(s.d, cmd, &s.barScratch, cur.img, vkImageAspectColorBit,
		vkImageLayoutUndefined, vkImageLayoutTransferDstOptimal,
		0, vkAccessTransferWriteBit,
		vkPipelineStageTopOfPipeBit, vkPipelineStageTransferBit)
	cur.layout = vkImageLayoutTransferDstOptimal
	s.queueCopyRegion(stBuf, cur, vkBufferImageCopy{
		BufferOffset:      stOff,
		BufferRowLength:   uint32(ent.Width),
		BufferImageHeight: uint32(ent.Height),
		ImageSubresource:  vkImageSubresourceLayers{AspectMask: vkImageAspectColorBit, LayerCount: 1},
		ImageExtent:       vkExtent3D{Width: uint32(ent.Width), Height: uint32(ent.Height), Depth: 1},
	})
	s.uploadedBytes += totalBytes
	s.stagedCopies++
}

func (s *vkUploadStore) sweepEvictedImages(cache *gpu.ImageCache) {
	if cache == nil || len(s.images) == 0 {
		return
	}
	epoch := cache.EvictEpoch()
	if epoch == s.lastImageEvictEpoch {
		return
	}
	s.lastImageEvictEpoch = epoch
	for idKey, cur := range s.images {
		if cur == nil {
			delete(s.images, idKey)
			continue
		}
		if !cache.Has(idKey, cur.gen) {
			if cur.img != 0 {
				if cur.img == s.copyImg {
					s.flushCopyRegions()
				}
				s.deferDestroy(*cur)
			}
			s.freeTexDescriptor(cur.descSet)
			s.freeTexDescriptor(cur.descSetNearest)
			delete(s.images, idKey)
		}
	}
}

func (s *vkUploadStore) imageView(idKey uint16) vkImageView {
	if cur := s.images[idKey]; cur != nil && cur.img != 0 && cur.layout == vkImageLayoutShaderReadOnlyOptimal {
		return cur.view
	}
	return 0
}

func (s *vkUploadStore) atlasView(kind scene.AtlasKind, page atlas.PageID) vkImageView {
	if int(kind) < len(s.atlasPages) && int(page) < maxTrackedAtlasPages {
		ap := &s.atlasPages[kind][page]
		if ap.img != 0 && ap.layout == vkImageLayoutShaderReadOnlyOptimal {
			return ap.view
		}
	}
	return 0
}

func (s *vkUploadStore) imageDescriptor(idKey uint16) vkDescriptorSet {
	if cur := s.images[idKey]; cur != nil && cur.img != 0 {
		return cur.descSet
	}
	return 0
}

func (s *vkUploadStore) imageIsA8(idKey uint16) bool {
	cur := s.images[idKey]
	return cur != nil && cur.fmt == vkFormatR8Unorm
}

func (s *vkUploadStore) imageDescriptorNearest(idKey uint16) vkDescriptorSet {
	cur := s.images[idKey]
	if cur == nil || cur.img == 0 || cur.view == 0 {
		return 0
	}
	if cur.descSetNearest == 0 {
		cur.descSetNearest = s.allocTexDescriptorWithSampler(cur.view, s.d.samplerNearest)
	}
	return cur.descSetNearest
}

func (s *vkUploadStore) extDescriptorNearest(idKey uint16) vkDescriptorSet {
	ext := s.extImages[idKey]
	if ext == nil || ext.tex.img == 0 || ext.tex.view == 0 {
		return 0
	}
	if ext.tex.descSetNearest == 0 {
		ext.tex.descSetNearest = s.allocTexDescriptorWithSampler(ext.tex.view, s.d.samplerNearest)
	}
	return ext.tex.descSetNearest
}

func (s *vkUploadStore) extUVDescriptor(idKey uint16, nearest bool) vkDescriptorSet {
	ext := s.extImages[idKey]
	if ext == nil || !ext.isNV12 || ext.texUV.img == 0 || ext.texUV.view == 0 {
		return 0
	}
	if nearest {
		if ext.texUV.descSetNearest == 0 {
			ext.texUV.descSetNearest = s.allocTexDescriptorWithSampler(ext.texUV.view, s.d.samplerNearest)
		}
		return ext.texUV.descSetNearest
	}
	return ext.texUV.descSet
}

func (s *vkUploadStore) extTexture(idKey uint16) *vkExtTex {
	ext := s.extImages[idKey]
	if ext == nil || ext.tex.img == 0 {
		return nil
	}
	return ext
}

func (s *vkUploadStore) deferDestroyExt(ext *vkExtTex) {
	if ext == nil {
		return
	}
	freeTex := func(t *vkTex) {
		if t.img == s.copyImg {
			s.flushCopyRegions()
		}
		s.freeTexDescriptor(t.descSet)
		s.freeTexDescriptor(t.descSetNearest)
		t.descSet = 0
		t.descSetNearest = 0
		s.deferDestroy(*t)
		*t = vkTex{}
	}
	freeTex(&ext.tex)
	freeTex(&ext.texUV)
}

func vkFormatForExtTex(f gpu.TextureFormat) uint32 {
	if f == gpu.TexFormatBGRA8Premul {
		return vkFormatB8G8R8A8Unorm
	}
	return vkFormatR8G8B8A8Unorm
}

func (s *vkUploadStore) uploadSoftwarePlane(pix []byte, width, height, stride, bpp int, vkFmt uint32, dst *vkTex) bool {
	rowBytes := width * bpp
	totalBytes := uint64(rowBytes * height)
	if totalBytes == 0 || stride < rowBytes || len(pix) < (height-1)*stride+rowBytes {
		return false
	}
	cmd := s.ensureActiveCmd()
	if cmd == 0 {
		return false
	}
	stBuf, stOff, stPtr, ok := s.allocStaging(totalBytes)
	if !ok {
		return false
	}
	old := *dst
	canReuse := old.img != 0 && !old.unowned && old.w == width && old.h == height && old.fmt == vkFmt && old.bpp == bpp
	if canReuse {
		if s.copyCount > 0 && dst.img == s.copyImg {
			s.flushCopyRegions()
		}
	} else {
		oldDS := old.descSet
		oldNearestDS := old.descSetNearest
		if old.img != 0 {
			if old.img == s.copyImg {
				s.flushCopyRegions()
			}
			s.deferDestroy(old)
		}
		nt, created := s.d.createTexture2D(uint32(width), uint32(height), vkFmt,
			vkImageUsageSampledBit|vkImageUsageTransferDstBit)
		if !created {
			s.freeTexDescriptor(oldDS)
			s.freeTexDescriptor(oldNearestDS)
			*dst = vkTex{}
			return false
		}
		nt.bpp = bpp
		nt.descSet = s.reuseTexDescriptor(oldDS, nt.view)
		if nt.descSet == 0 {
			s.freeTexDescriptor(oldNearestDS)
			s.d.destroyTexture(&nt)
			*dst = vkTex{}
			return false
		}
		if oldNearestDS != 0 {
			s.freeTexDescriptor(oldNearestDS)
			nt.descSetNearest = s.allocTexDescriptorWithSampler(nt.view, s.d.samplerNearest)
		}
		*dst = nt
	}

	copyPixelsToStaging(stPtr, pix, rowBytes, height, stride)
	if s.copyCount > 0 {
		s.flushCopyRegions()
	}
	srcStage := vkFlags(vkPipelineStageTopOfPipeBit)
	srcAcc := vkFlags(0)
	if dst.layout == vkImageLayoutShaderReadOnlyOptimal {
		srcStage = vkPipelineStageFragmentShaderBit
		srcAcc = vkAccessShaderReadBit
	}
	cmdTransitionImage(s.d, cmd, &s.barScratch, dst.img, vkImageAspectColorBit,
		dst.layout, vkImageLayoutTransferDstOptimal,
		srcAcc, vkAccessTransferWriteBit,
		srcStage, vkPipelineStageTransferBit)
	dst.layout = vkImageLayoutTransferDstOptimal
	s.queueCopyRegion(stBuf, dst, vkBufferImageCopy{
		BufferOffset:      stOff,
		BufferRowLength:   uint32(width),
		BufferImageHeight: uint32(height),
		ImageSubresource:  vkImageSubresourceLayers{AspectMask: vkImageAspectColorBit, LayerCount: 1},
		ImageExtent:       vkExtent3D{Width: uint32(width), Height: uint32(height), Depth: 1},
	})
	s.uploadedBytes += totalBytes
	s.stagedCopies++
	return true
}

func (s *vkUploadStore) wrapUnownedImage(img vkImage, w, h int, vkFmt uint32, oldDS, oldNearestDS vkDescriptorSet) (vkTex, bool) {
	if img == 0 || w <= 0 || h <= 0 {
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	vw := s.d.createTexture2DViewLevel(img, vkFmt, 0)
	if vw == 0 {
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	ds := s.reuseTexDescriptor(oldDS, vw)
	if ds == 0 {
		s.freeTexDescriptor(oldNearestDS)
		vkCall3NoPtr(s.d.dp.destroyImageView, s.d.dev, uintptr(vw), 0)
		return vkTex{}, false
	}
	var dsNearest vkDescriptorSet
	if oldNearestDS != 0 {
		s.freeTexDescriptor(oldNearestDS)
		dsNearest = s.allocTexDescriptorWithSampler(vw, s.d.samplerNearest)
	}
	return vkTex{
		img:            img,
		view:           vw,
		descSet:        ds,
		descSetNearest: dsNearest,
		w:              w,
		h:              h,
		fmt:            vkFmt,
		layout:         vkImageLayoutShaderReadOnlyOptimal,
		unowned:        true,
	}, true
}

func (s *vkUploadStore) importDMABufPlane(fd int32, offset, stride uint32, modifier uint64, w, h int, vkFmt uint32, oldDS, oldNearestDS vkDescriptorSet) (vkTex, bool) {
	if !s.d.SupportsDMABuf() || fd < 0 || w <= 0 || h <= 0 {
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	dupFD, err := syscall.Dup(int(fd))
	if err != nil {
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	cmd := s.ensureActiveCmd()
	if cmd == 0 {
		_ = syscall.Close(dupFD)
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}

	extImg := vkExternalMemoryImageCreateInfo{
		SType:       vkStructureTypeExternalMemoryImageCreateInfo,
		HandleTypes: vkExternalMemoryHandleTypeDmaBufBit,
	}
	var layoutSub vkSubresourceLayout
	var drmInfo vkImageDrmFormatModifierExplicitCreateInfoEXT
	tiling := uint32(vkImageTilingLinear)
	pNext := uintptr(unsafe.Pointer(&extImg))
	if modifier != 0 && s.d.hasDRMModifiers {
		tiling = vkImageTilingDrmFormatModifierEXT
		layoutSub = vkSubresourceLayout{
			Offset:   vkDeviceSize(offset),
			RowPitch: vkDeviceSize(stride),
		}
		drmInfo = vkImageDrmFormatModifierExplicitCreateInfoEXT{
			SType:                       vkStructureTypeImageDrmFormatModifierExplicitCreateInfoEXT,
			PNext:                       pNext,
			DrmFormatModifier:           modifier,
			DrmFormatModifierPlaneCount: 1,
			PPlaneLayouts:               &layoutSub,
		}
		pNext = uintptr(unsafe.Pointer(&drmInfo))
	}
	ici := vkImageCreateInfo{
		SType:         vkStructureTypeImageCreateInfo,
		PNext:         pNext,
		ImageType:     vkImageType2D,
		Format:        vkFmt,
		Extent:        vkExtent3D{Width: uint32(w), Height: uint32(h), Depth: 1},
		MipLevels:     1,
		ArrayLayers:   1,
		Samples:       vkSampleCount1Bit,
		Tiling:        tiling,
		Usage:         vkImageUsageSampledBit,
		SharingMode:   vkSharingModeExclusive,
		InitialLayout: vkImageLayoutUndefined,
	}
	var t vkTex
	t.w = w
	t.h = h
	t.fmt = vkFmt
	if res := vkCall4(s.d.dp.createImage, s.d.dev, uintptr(unsafe.Pointer(&ici)), 0, uintptr(unsafe.Pointer(&t.img))); res != vkSuccess || t.img == 0 {
		_ = syscall.Close(dupFD)
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	var req vkMemoryRequirements
	vkCall3(s.d.dp.getImageMemoryReqs, s.d.dev, uintptr(t.img), uintptr(unsafe.Pointer(&req)))
	memIdx, _, ok := s.d.findMemoryType(req.MemoryTypeBits, vkMemoryPropertyDeviceLocalBit, 0)
	if !ok {
		memIdx, _, ok = s.d.findMemoryType(req.MemoryTypeBits, 0, 0)
	}
	if !ok {
		_ = syscall.Close(dupFD)
		s.d.destroyTexture(&t)
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	impFD := vkImportMemoryFdInfoKHR{
		SType:      vkStructureTypeImportMemoryFdInfoKHR,
		HandleType: vkExternalMemoryHandleTypeDmaBufBit,
		Fd:         int32(dupFD),
	}
	mai := vkMemoryAllocateInfo{
		SType:           vkStructureTypeMemoryAllocateInfo,
		PNext:           uintptr(unsafe.Pointer(&impFD)),
		AllocationSize:  req.Size,
		MemoryTypeIndex: memIdx,
	}
	if res := vkCall4(s.d.dp.allocateMemory, s.d.dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&t.mem))); res != vkSuccess || t.mem == 0 {
		_ = syscall.Close(dupFD)
		s.d.destroyTexture(&t)
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	// Vulkan owns dupFD on successful vkAllocateMemory.
	if res := vkCall4(s.d.dp.bindImageMemory, s.d.dev, uintptr(t.img), uintptr(t.mem), 0); res != vkSuccess {
		s.d.destroyTexture(&t)
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	t.view = s.d.createTexture2DViewLevel(t.img, vkFmt, 0)
	if t.view == 0 {
		s.d.destroyTexture(&t)
		s.freeTexDescriptor(oldDS)
		s.freeTexDescriptor(oldNearestDS)
		return vkTex{}, false
	}
	t.descSet = s.reuseTexDescriptor(oldDS, t.view)
	if t.descSet == 0 {
		s.freeTexDescriptor(oldNearestDS)
		s.d.destroyTexture(&t)
		return vkTex{}, false
	}
	if oldNearestDS != 0 {
		s.freeTexDescriptor(oldNearestDS)
		t.descSetNearest = s.allocTexDescriptorWithSampler(t.view, s.d.samplerNearest)
	}
	t.byteSize = req.Size
	cmdTransitionImage(s.d, cmd, &s.barScratch, t.img, vkImageAspectColorBit,
		vkImageLayoutUndefined, vkImageLayoutShaderReadOnlyOptimal,
		0, vkAccessShaderReadBit,
		vkPipelineStageTopOfPipeBit, vkPipelineStageFragmentShaderBit)
	t.layout = vkImageLayoutShaderReadOnlyOptimal
	return t, true
}

func (s *vkUploadStore) prepareExternalTexture(idKey uint16, reg *gpu.TextureRegistry, curFrame uint64) {
	if reg == nil || idKey == 0 {
		return
	}
	ent, ok := reg.Get(idKey)
	if !ok || !ent.HasCur || ent.Desc.Width <= 0 || ent.Desc.Height <= 0 {
		return
	}
	d := ent.Desc
	cur := s.extImages[idKey]
	if cur != nil && cur.gen == uint64(ent.Gen) && cur.kind == d.Kind &&
		cur.tex.img != 0 && cur.tex.w == d.Width && cur.tex.h == d.Height &&
		cur.handle == d.Handle && cur.uvHandle == d.AuxHandle {
		cur.lastUsed = curFrame
		return
	}

	var next vkExtTex
	next.gen = uint64(ent.Gen)
	next.kind = d.Kind
	next.cs = d.ColorSpace
	next.rng = d.Range
	next.handle = d.Handle
	next.uvHandle = d.AuxHandle
	next.lastUsed = curFrame
	next.isNV12 = d.Format == gpu.TexFormatNV12

	switch d.Kind {
	case gpu.ExternalHandleVkImage:
		var oldDS, oldNearest vkDescriptorSet
		var oldUVDS, oldUVNearest vkDescriptorSet
		if cur != nil {
			oldDS = cur.tex.descSet
			oldNearest = cur.tex.descSetNearest
			oldUVDS = cur.texUV.descSet
			oldUVNearest = cur.texUV.descSetNearest
			s.deferDestroy(cur.tex)
			cur.tex = vkTex{}
			s.deferDestroy(cur.texUV)
			cur.texUV = vkTex{}
		}
		if next.isNV12 {
			tY, okY := s.wrapUnownedImage(vkImage(d.Handle), d.Width, d.Height, vkFormatR8Unorm, oldDS, oldNearest)
			tUV, okUV := s.wrapUnownedImage(vkImage(d.AuxHandle), max(d.Width/2, 1), max(d.Height/2, 1), vkFormatR8G8Unorm, oldUVDS, oldUVNearest)
			if !okY || !okUV {
				if okY {
					s.freeTexDescriptor(tY.descSet)
					s.freeTexDescriptor(tY.descSetNearest)
					s.deferDestroy(tY)
				}
				if okUV {
					s.freeTexDescriptor(tUV.descSet)
					s.freeTexDescriptor(tUV.descSetNearest)
					s.deferDestroy(tUV)
				}
				return
			}
			next.tex = tY
			next.texUV = tUV
		} else {
			s.freeTexDescriptor(oldUVDS)
			s.freeTexDescriptor(oldUVNearest)
			t, okT := s.wrapUnownedImage(vkImage(d.Handle), d.Width, d.Height, vkFormatForExtTex(d.Format), oldDS, oldNearest)
			if !okT {
				return
			}
			next.tex = t
		}

	case gpu.ExternalHandleDMABuf:
		var oldDS, oldNearest vkDescriptorSet
		if cur != nil {
			oldDS = cur.tex.descSet
			oldNearest = cur.tex.descSetNearest
			if cur.tex.img == s.copyImg {
				s.flushCopyRegions()
			}
			s.deferDestroy(cur.tex)
			cur.tex = vkTex{}
			if cur.texUV.img != 0 {
				s.freeTexDescriptor(cur.texUV.descSet)
				s.freeTexDescriptor(cur.texUV.descSetNearest)
				s.deferDestroy(cur.texUV)
				cur.texUV = vkTex{}
			}
		}
		vkFmt := vkFormatForExtTex(d.Format)
		if next.isNV12 {
			vkFmt = vkFormatR8Unorm
		}
		t, okT := s.importDMABufPlane(d.FD, d.Offsets[0], d.Strides[0], d.DRMModifier, d.Width, d.Height, vkFmt, oldDS, oldNearest)
		if !okT {
			return
		}
		next.tex = t
		if next.isNV12 {
			tUV, okUV := s.importDMABufPlane(d.FD, d.Offsets[1], d.Strides[1], d.DRMModifier, max((d.Width+1)/2, 1), max((d.Height+1)/2, 1), vkFormatR8G8Unorm, 0, 0)
			if !okUV {
				s.freeTexDescriptor(t.descSet)
				s.freeTexDescriptor(t.descSetNearest)
				s.deferDestroy(t)
				return
			}
			next.texUV = tUV
		}

	case gpu.ExternalHandleSoftwareBuffer:
		isNew := cur == nil
		if isNew {
			cur = new(vkExtTex)
			s.extImages[idKey] = cur
		}
		if next.isNV12 {
			okY := s.uploadSoftwarePlane(d.CPUPixels, d.Width, d.Height, d.CPUStride, 1, vkFormatR8Unorm, &cur.tex)
			uvW := max((d.Width+1)/2, 1)
			uvH := max((d.Height+1)/2, 1)
			okUV := s.uploadSoftwarePlane(d.CPUChroma, uvW, uvH, d.CPUChromaStride, 2, vkFormatR8G8Unorm, &cur.texUV)
			if !okY || !okUV {
				s.deferDestroyExt(cur)
				delete(s.extImages, idKey)
				return
			}
		} else {
			if cur.texUV.img != 0 {
				s.freeTexDescriptor(cur.texUV.descSet)
				s.freeTexDescriptor(cur.texUV.descSetNearest)
				s.deferDestroy(cur.texUV)
				cur.texUV = vkTex{}
			}
			if !s.uploadSoftwarePlane(d.CPUPixels, d.Width, d.Height, d.CPUStride, 4, vkFormatForExtTex(d.Format), &cur.tex) {
				s.deferDestroyExt(cur)
				delete(s.extImages, idKey)
				return
			}
		}
		cur.gen = next.gen
		cur.kind = next.kind
		cur.isNV12 = next.isNV12
		cur.cs = next.cs
		cur.rng = next.rng
		cur.handle = next.handle
		cur.uvHandle = next.uvHandle
		cur.lastUsed = next.lastUsed
		return

	default:
		return
	}

	if cur == nil {
		cur = new(vkExtTex)
		s.extImages[idKey] = cur
	}
	*cur = next
}

func (s *vkUploadStore) sweepEvictedExtTextures(reg *gpu.TextureRegistry) {
	if len(s.extImages) == 0 {
		return
	}
	if reg == nil {
		for idKey, ext := range s.extImages {
			s.deferDestroyExt(ext)
			delete(s.extImages, idKey)
		}
		return
	}
	epoch := reg.EvictEpoch()
	if epoch == s.lastExtEvictEpoch {
		return
	}
	s.lastExtEvictEpoch = epoch
	for idKey, ext := range s.extImages {
		if ext == nil {
			delete(s.extImages, idKey)
			continue
		}
		ent, ok := reg.Get(idKey)
		if !ok || !ent.HasCur {
			s.deferDestroyExt(ext)
			delete(s.extImages, idKey)
		}
	}
}

func (s *vkUploadStore) destroy() {
	for slot := range maxInFlight {
		s.gcSlot(slot)
		s.stageBuf[slot].destroy(s.d)
	}
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			s.d.destroyTexture(&s.atlasPages[k][p])
			s.atlasPages[k][p] = vkTex{}
		}
	}
	for idKey, img := range s.images {
		s.d.destroyTexture(img)
		delete(s.images, idKey)
	}
	for idKey, ext := range s.extImages {
		s.d.destroyTexture(&ext.tex)
		s.d.destroyTexture(&ext.texUV)
		delete(s.extImages, idKey)
	}
	s.d.destroyTexture(&s.whiteTex)
	s.whiteTex = vkTex{}
	s.d.destroyTexture(&s.zeroTex)
	s.zeroTex = vkTex{}
	s.freeDescSets = nil
	for i := range maxInFlight {
		s.deferredDescSets[i] = nil
	}
	for _, pool := range s.descPools {
		if pool != 0 {
			vkCall3NoPtr(s.d.dp.destroyDescriptorPool, s.d.dev, uintptr(pool), 0)
		}
	}
	s.descPools = nil
	if s.bindlessPool != 0 {
		vkCall3NoPtr(s.d.dp.destroyDescriptorPool, s.d.dev, uintptr(s.bindlessPool), 0)
		s.bindlessPool = 0
		s.bindlessSets = [maxInFlight][3]vkDescriptorSet{}
	}
	for _, pool := range s.customTexPools {
		if pool != 0 {
			vkCall3NoPtr(s.d.dp.destroyDescriptorPool, s.d.dev, uintptr(pool), 0)
		}
	}
	s.customTexPools = nil
	for i := range maxInFlight {
		s.customTexSets[i] = nil
		s.customTexCursor[i] = 0
	}
}

// resetSession discards cached session atlas pages and images after all in-flight
// fences complete, recycling descriptor sets while keeping whiteTex and stage buffers warm.
func (s *vkUploadStore) resetSession() {
	for slot := range maxInFlight {
		s.gcSlot(slot)
	}
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			ap := &s.atlasPages[k][p]
			if ap.descSet != 0 {
				s.freeDescSets = append(s.freeDescSets, ap.descSet)
				ap.descSet = 0
			}
			s.d.destroyTexture(ap)
			s.atlasPages[k][p] = vkTex{}
		}
	}
	for idKey, img := range s.images {
		if img.descSet != 0 {
			s.freeDescSets = append(s.freeDescSets, img.descSet)
			img.descSet = 0
		}
		// descSetNearest uses samplerNearest rather than samplerLinear, so rewrite lazily or don't pool into linear freeDescSets;
		// clearing cache fields is safe since descriptor pool lifetime is renderer-scoped.
		s.d.destroyTexture(img)
		delete(s.images, idKey)
	}
	for idKey, ext := range s.extImages {
		if ext.tex.descSet != 0 {
			s.freeDescSets = append(s.freeDescSets, ext.tex.descSet)
			ext.tex.descSet = 0
		}
		if ext.texUV.descSet != 0 {
			s.freeDescSets = append(s.freeDescSets, ext.texUV.descSet)
			ext.texUV.descSet = 0
		}
		s.d.destroyTexture(&ext.tex)
		s.d.destroyTexture(&ext.texUV)
		delete(s.extImages, idKey)
	}
	s.lastExtEvictEpoch = 0
	s.bindlessCachedViews = [maxInFlight][3][64]vkImageView{}
	s.bindlessCachedSamps = [maxInFlight][3][64]vkSampler{}
	s.bindlessAtlasGen = [maxInFlight][2]uint64{}
	s.invalidateBindlessAtlas()
	s.bindlessImgLocked = [64]vkSampler{}
	s.lastImageEvictEpoch = 0
	s.activeCmd = 0
}
