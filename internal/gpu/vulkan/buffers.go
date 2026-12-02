//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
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
	maxIdleStagingBytes  = 256 << 10 // trim above 256 KiB on Tier1A
)

var (
	primStrideBytes  = uint64(unsafe.Sizeof(scene.Primitive{}))   // 64 B
	layerStrideBytes = uint64(unsafe.Sizeof(scene.LayerGPU{}))    // 64 B
	paramStrideBytes = uint64(unsafe.Sizeof(scene.ParamEntry{}))  // 32 B
	clipStrideBytes  = uint64(unsafe.Sizeof(scene.ClipNodeGPU{})) // 64 B
	brushStrideBytes = uint64(unsafe.Sizeof(scene.BrushGPU{}))    // 64 B
)

type vkBufferMem struct {
	buf      vkBuffer
	mem      vkDeviceMemory
	ptr      unsafe.Pointer
	capBytes uint64
}

func (b *vkBufferMem) ensure(cs *callScratch, d *Device, needBytes uint64, usage, preferredProps uint32) (reallocated bool) {
	if needBytes == 0 {
		needBytes = 64
	}
	if b.buf != 0 && b.capBytes >= needBytes {
		return false
	}
	newCap := max(b.capBytes*2, needBytes, 4096)

	var nb vkBufferMem
	bci := vkBufferCreateInfo{
		SType:       vkStructureTypeBufferCreateInfo,
		Size:        newCap,
		Usage:       usage,
		SharingMode: vkSharingModeExclusive,
	}
	if res := cs.call4(d.dp.createBuffer, d.dev, uintptr(unsafe.Pointer(&bci)), 0, uintptr(unsafe.Pointer(&nb.buf))); res != vkSuccess || nb.buf == 0 {
		return false
	}

	var req vkMemoryRequirements
	cs.call3(d.dp.getBufferMemoryReqs, d.dev, uintptr(nb.buf), uintptr(unsafe.Pointer(&req)))
	memIdx, _, ok := d.findMemoryType(
		req.MemoryTypeBits,
		vkMemoryPropertyHostVisibleBit|vkMemoryPropertyHostCoherentBit,
		preferredProps,
	)
	if !ok {
		cs.call3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
		return false
	}

	mai := vkMemoryAllocateInfo{
		SType:           vkStructureTypeMemoryAllocateInfo,
		AllocationSize:  req.Size,
		MemoryTypeIndex: memIdx,
	}
	if res := cs.call4(d.dp.allocateMemory, d.dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&nb.mem))); res != vkSuccess || nb.mem == 0 {
		cs.call3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
		return false
	}
	if res := cs.call4(d.dp.bindBufferMemory, d.dev, uintptr(nb.buf), uintptr(nb.mem), 0); res != vkSuccess {
		cs.call3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
		cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(nb.mem), 0)
		return false
	}
	var mapped unsafe.Pointer
	if res := cs.call6(d.dp.mapMemory, d.dev, uintptr(nb.mem), 0, uintptr(newCap), 0, uintptr(unsafe.Pointer(&mapped))); res != vkSuccess || mapped == nil {
		cs.call3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(nb.buf), 0)
		cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(nb.mem), 0)
		return false
	}

	b.destroy(cs, d)
	nb.ptr = mapped
	nb.capBytes = newCap
	*b = nb
	return true
}

func (b *vkBufferMem) destroy(cs *callScratch, d *Device) {
	if b.buf == 0 && b.mem == 0 {
		return
	}
	if b.ptr != nil && b.mem != 0 {
		cs.call2NoPtr(d.dp.unmapMemory, d.dev, uintptr(b.mem))
		b.ptr = nil
	}
	if b.buf != 0 {
		cs.call3NoPtr(d.dp.destroyBuffer, d.dev, uintptr(b.buf), 0)
		b.buf = 0
	}
	if b.mem != 0 {
		cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(b.mem), 0)
		b.mem = 0
	}
	b.capBytes = 0
}

// vkSlabRing manages triple-buffered host-coherent SSBO slabs + pre-allocated
// set-0 descriptor sets for zero-allocation steady-state frame submission.
type vkSlabRing struct {
	d  *Device
	cs callScratch

	prims     [maxInFlight]vkBufferMem
	layers    [maxInFlight]vkBufferMem
	params    [maxInFlight]vkBufferMem
	clips     [maxInFlight]vkBufferMem
	brushes   [maxInFlight]vkBufferMem
	gradStops [maxInFlight]vkBufferMem
	xforms3D  [maxInFlight]vkBufferMem

	descPool vkDescriptorPool
	descSets [maxInFlight]vkDescriptorSet

	slotSynced        [maxInFlight]bool
	slotFullPrim      [maxInFlight]bool
	slotFullLayer     [maxInFlight]bool
	slotLayerCount    [maxInFlight]int
	slotFullParam     [maxInFlight]bool
	slotFullBrush     [maxInFlight]bool
	slotClipsDirty    [maxInFlight]bool
	slotStopsDirty    [maxInFlight]bool
	slotXforms3DDirty [maxInFlight]bool
	primDirtyScratch  [maxInFlight][maxTrackedDirtySpans]scene.SlabRange
	primDirty         [maxInFlight][]scene.SlabRange
	layerDirtyScratch [maxInFlight][maxTrackedDirtySpans]scene.ParamRange
	layerDirty        [maxInFlight][]scene.ParamRange
	paramDirtyBuf     [maxInFlight][maxTrackedDirtySpans]scene.ParamRange
	paramDirty        [maxInFlight][]scene.ParamRange
	brushDirtyBuf     [maxInFlight][maxTrackedDirtySpans]scene.ParamRange
	brushDirty        [maxInFlight][]scene.ParamRange
}

func newVKSlabRing(d *Device) (vkSlabRing, error) {
	var r vkSlabRing
	r.d = d
	for i := range maxInFlight {
		r.primDirty[i] = r.primDirtyScratch[i][:0]
		r.layerDirty[i] = r.layerDirtyScratch[i][:0]
		r.paramDirty[i] = r.paramDirtyBuf[i][:0]
		r.brushDirty[i] = r.brushDirtyBuf[i][:0]
	}

	ps := vkDescriptorPoolSize{
		Type:            vkDescriptorTypeStorageBuffer,
		DescriptorCount: maxInFlight * 7,
	}
	dpCI := vkDescriptorPoolCreateInfo{
		SType:         vkStructureTypeDescriptorPoolCreateInfo,
		MaxSets:       maxInFlight,
		PoolSizeCount: 1,
		PPoolSizes:    &ps,
	}
	if res := r.cs.call4(d.dp.createDescriptorPool, d.dev, uintptr(unsafe.Pointer(&dpCI)), 0, uintptr(unsafe.Pointer(&r.descPool))); res != vkSuccess {
		return r, d.vkErr("vkCreateDescriptorPool(slab)", res)
	}

	layouts := [maxInFlight]vkDescriptorSetLayout{d.setLayoutSSBO, d.setLayoutSSBO, d.setLayoutSSBO}
	allocInfo := vkDescriptorSetAllocateInfo{
		SType:              vkStructureTypeDescriptorSetAllocateInfo,
		DescriptorPool:     r.descPool,
		DescriptorSetCount: maxInFlight,
		PSetLayouts:        &layouts[0],
	}
	if res := r.cs.call3(d.dp.allocateDescriptorSets, d.dev, uintptr(unsafe.Pointer(&allocInfo)), uintptr(unsafe.Pointer(&r.descSets[0]))); res != vkSuccess {
		r.destroy()
		return r, d.vkErr("vkAllocateDescriptorSets(slab)", res)
	}

	// Ensure initial baseline buffers exist and descriptors are written upfront.
	for i := range maxInFlight {
		r.prims[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.layers[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.params[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.clips[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.brushes[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.gradStops[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.xforms3D[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.updateDescriptorSet(i)
	}
	return r, nil
}

func (r *vkSlabRing) updateDescriptorSet(slot int) {
	if r.descSets[slot] == 0 {
		return
	}
	bufInfos := [7]vkDescriptorBufferInfo{
		{Buffer: r.prims[slot].buf, Offset: 0, Range: r.prims[slot].capBytes},
		{Buffer: r.layers[slot].buf, Offset: 0, Range: r.layers[slot].capBytes},
		{Buffer: r.params[slot].buf, Offset: 0, Range: r.params[slot].capBytes},
		{Buffer: r.clips[slot].buf, Offset: 0, Range: r.clips[slot].capBytes},
		{Buffer: r.brushes[slot].buf, Offset: 0, Range: r.brushes[slot].capBytes},
		{Buffer: r.gradStops[slot].buf, Offset: 0, Range: r.gradStops[slot].capBytes},
		{Buffer: r.xforms3D[slot].buf, Offset: 0, Range: r.xforms3D[slot].capBytes},
	}
	var writes [7]vkWriteDescriptorSet
	for b := range 7 {
		writes[b] = vkWriteDescriptorSet{
			SType:           vkStructureTypeWriteDescriptorSet,
			DstSet:          r.descSets[slot],
			DstBinding:      uint32(b),
			DescriptorCount: 1,
			DescriptorType:  vkDescriptorTypeStorageBuffer,
			PBufferInfo:     &bufInfos[b],
		}
	}
	r.cs.call5(r.d.dp.updateDescriptorSets, r.d.dev, 7, uintptr(unsafe.Pointer(&writes[0])), 0, 0)
}

func (r *vkSlabRing) destroy() {
	for i := range maxInFlight {
		r.prims[i].destroy(&r.cs, r.d)
		r.layers[i].destroy(&r.cs, r.d)
		r.params[i].destroy(&r.cs, r.d)
		r.clips[i].destroy(&r.cs, r.d)
		r.brushes[i].destroy(&r.cs, r.d)
		r.gradStops[i].destroy(&r.cs, r.d)
		r.xforms3D[i].destroy(&r.cs, r.d)
	}
	if r.descPool != 0 {
		r.cs.call3NoPtr(r.d.dp.destroyDescriptorPool, r.d.dev, uintptr(r.descPool), 0)
		r.descPool = 0
	}
	r.descSets = [maxInFlight]vkDescriptorSet{}
}

func (r *vkSlabRing) hasOversized(maxBytes uint64) bool {
	for i := range maxInFlight {
		if r.prims[i].capBytes > maxBytes || r.layers[i].capBytes > maxBytes ||
			r.params[i].capBytes > maxBytes || r.clips[i].capBytes > maxBytes ||
			r.brushes[i].capBytes > maxBytes || r.gradStops[i].capBytes > maxBytes ||
			r.xforms3D[i].capBytes > maxBytes {
			return true
		}
	}
	return false
}

func (r *vkSlabRing) trim(maxBytes uint64) uint64 {
	var released uint64
	for i := range maxInFlight {
		if r.prims[i].capBytes > maxBytes {
			released += r.prims[i].capBytes
			r.prims[i].destroy(&r.cs, r.d)
			r.slotFullPrim[i] = true
			r.slotSynced[i] = false
		}
		if r.layers[i].capBytes > maxBytes {
			released += r.layers[i].capBytes
			r.layers[i].destroy(&r.cs, r.d)
			r.slotFullLayer[i] = true
			r.slotSynced[i] = false
		}
		if r.params[i].capBytes > maxBytes {
			released += r.params[i].capBytes
			r.params[i].destroy(&r.cs, r.d)
			r.slotFullParam[i] = true
			r.slotSynced[i] = false
		}
		if r.clips[i].capBytes > maxBytes {
			released += r.clips[i].capBytes
			r.clips[i].destroy(&r.cs, r.d)
			r.slotClipsDirty[i] = true
			r.slotSynced[i] = false
		}
		if r.brushes[i].capBytes > maxBytes {
			released += r.brushes[i].capBytes
			r.brushes[i].destroy(&r.cs, r.d)
			r.slotFullBrush[i] = true
			r.slotSynced[i] = false
		}
		if r.gradStops[i].capBytes > maxBytes {
			released += r.gradStops[i].capBytes
			r.gradStops[i].destroy(&r.cs, r.d)
			r.slotStopsDirty[i] = true
			r.slotSynced[i] = false
		}
		if r.xforms3D[i].capBytes > maxBytes {
			released += r.xforms3D[i].capBytes
			r.xforms3D[i].destroy(&r.cs, r.d)
			r.slotXforms3DDirty[i] = true
			r.slotSynced[i] = false
		}
	}
	return released
}

func (r *vkSlabRing) invalidateAll() {
	for i := range maxInFlight {
		r.slotSynced[i] = false
		r.slotFullPrim[i] = true
		r.slotFullLayer[i] = true
		r.slotFullParam[i] = true
		r.slotFullBrush[i] = true
		r.slotClipsDirty[i] = true
		r.slotStopsDirty[i] = true
		r.slotXforms3DDirty[i] = true
	}
}

func (r *vkSlabRing) syncSlot(slotIdx int, plan *scene.FramePlan) {
	if plan == nil {
		return
	}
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
				if len(r.layerDirty[i])+len(plan.LayerDirty) > maxTrackedDirtySpans {
					r.slotFullLayer[i] = true
					r.layerDirty[i] = r.layerDirty[i][:0]
				} else {
					r.layerDirty[i] = append(r.layerDirty[i], plan.LayerDirty...)
				}
			} else if plan.LayersDirty || len(plan.Layers) != r.slotLayerCount[i] {
				r.slotFullLayer[i] = true
				r.layerDirty[i] = r.layerDirty[i][:0]
			}
		}

		if !r.slotSynced[i] {
			r.slotFullParam[i] = true
		} else if len(plan.ParamDirty) > 0 && !r.slotFullParam[i] {
			if len(r.paramDirty[i])+len(plan.ParamDirty) > maxTrackedDirtySpans {
				r.slotFullParam[i] = true
				r.paramDirty[i] = r.paramDirty[i][:0]
			} else {
				r.paramDirty[i] = append(r.paramDirty[i], plan.ParamDirty...)
			}
		}

		if plan.ClipsDirty || !r.slotSynced[i] {
			r.slotClipsDirty[i] = true
		}

		if !r.slotSynced[i] {
			r.slotFullBrush[i] = true
		} else if len(plan.BrushDirty) > 0 && !r.slotFullBrush[i] {
			if len(r.brushDirty[i])+len(plan.BrushDirty) > maxTrackedDirtySpans {
				r.slotFullBrush[i] = true
				r.brushDirty[i] = r.brushDirty[i][:0]
			} else {
				r.brushDirty[i] = append(r.brushDirty[i], plan.BrushDirty...)
			}
		}

		if plan.StopsDirty || !r.slotSynced[i] {
			r.slotStopsDirty[i] = true
		}

		if plan.Transforms3DDirty || !r.slotSynced[i] {
			r.slotXforms3DDirty[i] = true
		}
	}

	descDirty := false
	primFull, primCopied := ensureAndFullCopy(&r.cs, r.d, &r.prims[slotIdx], plan.Primitives, r.slotFullPrim[slotIdx])
	descDirty = descDirty || primFull
	if !primCopied && len(r.primDirty[slotIdx]) > 0 && len(plan.Primitives) > 0 {
		dst := unsafe.Slice((*scene.Primitive)(r.prims[slotIdx].ptr), len(plan.Primitives))
		for _, dr := range r.primDirty[slotIdx] {
			start := int(dr.Start)
			if start >= len(plan.Primitives) {
				continue
			}
			end := min(start+int(dr.Count), len(plan.Primitives))
			copy(dst[start:end], plan.Primitives[start:end])
		}
	}
	r.slotFullPrim[slotIdx] = false
	r.primDirty[slotIdx] = r.primDirty[slotIdx][:0]

	if syncParamSlab(&r.cs, r.d, &r.layers[slotIdx], plan.Layers, r.slotFullLayer[slotIdx], r.layerDirty[slotIdx]) {
		descDirty = true
	}
	r.slotFullLayer[slotIdx] = false
	r.layerDirty[slotIdx] = r.layerDirty[slotIdx][:0]
	r.slotLayerCount[slotIdx] = len(plan.Layers)

	if syncParamSlab(&r.cs, r.d, &r.params[slotIdx], plan.Params, r.slotFullParam[slotIdx], r.paramDirty[slotIdx]) {
		descDirty = true
	}
	r.slotFullParam[slotIdx] = false
	r.paramDirty[slotIdx] = r.paramDirty[slotIdx][:0]

	if clipsRealloc, _ := ensureAndFullCopy(&r.cs, r.d, &r.clips[slotIdx], plan.Clips, r.slotClipsDirty[slotIdx]); clipsRealloc {
		descDirty = true
	}
	r.slotClipsDirty[slotIdx] = false

	if syncParamSlab(&r.cs, r.d, &r.brushes[slotIdx], plan.Brushes, r.slotFullBrush[slotIdx], r.brushDirty[slotIdx]) {
		descDirty = true
	}
	r.slotFullBrush[slotIdx] = false
	r.brushDirty[slotIdx] = r.brushDirty[slotIdx][:0]

	if stopsRealloc, _ := ensureAndFullCopy(&r.cs, r.d, &r.gradStops[slotIdx], plan.GradientStops, r.slotStopsDirty[slotIdx]); stopsRealloc {
		descDirty = true
	}
	r.slotStopsDirty[slotIdx] = false

	if x3dRealloc, _ := ensureAndFullCopy(&r.cs, r.d, &r.xforms3D[slotIdx], plan.Transforms3D, r.slotXforms3DDirty[slotIdx]); x3dRealloc {
		descDirty = true
	}
	if r.xforms3D[slotIdx].buf == 0 {
		if r.xforms3D[slotIdx].ensure(&r.cs, r.d, 128, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			descDirty = true
		}
	}
	r.slotXforms3DDirty[slotIdx] = false

	r.slotSynced[slotIdx] = true

	if descDirty {
		r.updateDescriptorSet(slotIdx)
	}
}

func ensureAndFullCopy[T any](cs *callScratch, d *Device, b *vkBufferMem, src []T, forceFull bool) (descDirty, copied bool) {
	need := uint64(len(src)) * uint64(unsafe.Sizeof(*new(T)))
	if b.ensure(cs, d, need, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
		if len(src) > 0 {
			copy(unsafe.Slice((*T)(b.ptr), len(src)), src)
		}
		return true, true
	}
	if forceFull {
		if len(src) > 0 {
			copy(unsafe.Slice((*T)(b.ptr), len(src)), src)
		}
		return false, true
	}
	return false, false
}

func syncParamSlab[T any](cs *callScratch, d *Device, b *vkBufferMem, src []T, forceFull bool, dirty []scene.ParamRange) bool {
	descDirty, copied := ensureAndFullCopy(cs, d, b, src, forceFull)
	if !copied && len(dirty) > 0 && len(src) > 0 {
		dst := unsafe.Slice((*T)(b.ptr), len(src))
		for _, dr := range dirty {
			start := int(dr.Start)
			if start >= len(src) {
				continue
			}
			end := min(start+int(dr.Count), len(src))
			copy(dst[start:end], src[start:end])
		}
	}
	return descDirty
}

type vkTex struct {
	img            vkImage
	view           vkImageView
	mem            vkDeviceMemory
	poolAlloc      vkImagePoolAlloc
	descSet        vkDescriptorSet
	descSetNearest vkDescriptorSet
	w              int
	h              int
	bpp            int
	fmt            uint32
	gen            uint64
	lastUsed       uint64
	byteSize       uint64
	layout         uint32
	dirtyTransfer  bool
}

func vkFormatForBPP(bpp int) uint32 {
	if bpp == 1 {
		return vkFormatR8Unorm
	}
	return vkFormatR8G8B8A8Unorm
}

func vkFormatForImage(format gpu.ImageFormat) uint32 {
	switch format {
	case gpu.FormatBGRA8Premul:
		return vkFormatB8G8R8A8Unorm
	case gpu.FormatA8:
		return vkFormatR8Unorm
	default:
		return vkFormatR8G8B8A8Unorm
	}
}

func (d *Device) createTexture2D(cs *callScratch, w, h uint32, vkFmt uint32, usage uint32) (vkTex, bool) {
	return d.createTexture2DSwizzled(cs, w, h, vkFmt, usage, vkComponentMapping{})
}

func (d *Device) createTexture2DSwizzled(cs *callScratch, w, h uint32, vkFmt uint32, usage uint32, swizzle vkComponentMapping) (vkTex, bool) {
	return d.createTexture2DMipsSwizzled(cs, w, h, 1, vkFmt, usage, swizzle)
}

func (d *Device) createTexture2DMipsSwizzled(cs *callScratch, w, h, mipLevels uint32, vkFmt uint32, usage uint32, swizzle vkComponentMapping) (vkTex, bool) {
	if mipLevels < 1 {
		mipLevels = 1
	}
	var t vkTex
	t.w = int(w)
	t.h = int(h)
	t.fmt = vkFmt
	t.layout = vkImageLayoutUndefined

	ici := vkImageCreateInfo{
		SType:         vkStructureTypeImageCreateInfo,
		ImageType:     vkImageType2D,
		Format:        vkFmt,
		Extent:        vkExtent3D{Width: max(w, 1), Height: max(h, 1), Depth: 1},
		MipLevels:     mipLevels,
		ArrayLayers:   1,
		Samples:       vkSampleCount1Bit,
		Tiling:        vkImageTilingOptimal,
		Usage:         usage,
		SharingMode:   vkSharingModeExclusive,
		InitialLayout: vkImageLayoutUndefined,
	}
	if res := cs.call4(d.dp.createImage, d.dev, uintptr(unsafe.Pointer(&ici)), 0, uintptr(unsafe.Pointer(&t.img))); res != vkSuccess || t.img == 0 {
		return vkTex{}, false
	}

	var req vkMemoryRequirements
	cs.call3(d.dp.getImageMemoryReqs, d.dev, uintptr(t.img), uintptr(unsafe.Pointer(&req)))
	pref := uint32(0)
	isTransient := usage&vkImageUsageTransientAttachmentBit != 0
	if isTransient {
		pref = vkMemoryPropertyLazilyAllocatedBit
	}
	memIdx, _, ok := d.findMemoryType(req.MemoryTypeBits, vkMemoryPropertyDeviceLocalBit, pref)
	if !ok {
		memIdx, _, ok = d.findMemoryType(req.MemoryTypeBits, 0, pref)
	}
	if !ok {
		cs.call3NoPtr(d.dp.destroyImage, d.dev, uintptr(t.img), 0)
		return vkTex{}, false
	}

	var bindOffset uint64
	if !isTransient && req.Size <= vkImagePoolMaxSuballoc {
		if pa, ok := d.imgPool.alloc(d, req, memIdx, false); ok {
			t.poolAlloc = pa
			t.mem = pa.mem
			bindOffset = pa.offset
		}
	}
	if t.mem == 0 {
		mai := vkMemoryAllocateInfo{
			SType:           vkStructureTypeMemoryAllocateInfo,
			AllocationSize:  req.Size,
			MemoryTypeIndex: memIdx,
		}
		if res := cs.call4(d.dp.allocateMemory, d.dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&t.mem))); res != vkSuccess || t.mem == 0 {
			cs.call3NoPtr(d.dp.destroyImage, d.dev, uintptr(t.img), 0)
			return vkTex{}, false
		}
	}
	if res := cs.call4(d.dp.bindImageMemory, d.dev, uintptr(t.img), uintptr(t.mem), uintptr(bindOffset)); res != vkSuccess {
		d.destroyTexture(cs, &t)
		return vkTex{}, false
	}

	aspect := uint32(vkImageAspectColorBit)
	if vkFmt == vkFormatS8Uint || vkFmt == vkFormatD24UnormS8Uint || vkFmt == vkFormatD32SfloatS8Uint {
		aspect = vkImageAspectStencilBit
	}
	ivci := vkImageViewCreateInfo{
		SType:      vkStructureTypeImageViewCreateInfo,
		Image:      t.img,
		ViewType:   vkImageViewType2D,
		Format:     vkFmt,
		Components: swizzle,
		SubresourceRange: vkImageSubresourceRange{
			AspectMask: aspect,
			LevelCount: mipLevels,
			LayerCount: 1,
		},
	}
	if res := cs.call4(d.dp.createImageView, d.dev, uintptr(unsafe.Pointer(&ivci)), 0, uintptr(unsafe.Pointer(&t.view))); res != vkSuccess || t.view == 0 {
		d.destroyTexture(cs, &t)
		return vkTex{}, false
	}
	t.byteSize = req.Size
	return t, true
}

func (d *Device) createTexture2DViewLevel(cs *callScratch, img vkImage, vkFmt uint32, level uint32) vkImageView {
	ivci := vkImageViewCreateInfo{
		SType:    vkStructureTypeImageViewCreateInfo,
		Image:    img,
		ViewType: vkImageViewType2D,
		Format:   vkFmt,
		SubresourceRange: vkImageSubresourceRange{
			AspectMask:   vkImageAspectColorBit,
			BaseMipLevel: level,
			LevelCount:   1,
			LayerCount:   1,
		},
	}
	var vw vkImageView
	if res := cs.call4(d.dp.createImageView, d.dev, uintptr(unsafe.Pointer(&ivci)), 0, uintptr(unsafe.Pointer(&vw))); res != vkSuccess {
		return 0
	}
	return vw
}

func (d *Device) destroyTexture(cs *callScratch, t *vkTex) {
	if t == nil || (t.view == 0 && t.img == 0 && t.mem == 0 && !t.poolAlloc.pooled) {
		return
	}
	if t.view != 0 {
		cs.call3NoPtr(d.dp.destroyImageView, d.dev, uintptr(t.view), 0)
		t.view = 0
	}
	if t.img != 0 {
		cs.call3NoPtr(d.dp.destroyImage, d.dev, uintptr(t.img), 0)
		t.img = 0
	}
	if t.poolAlloc.pooled {
		d.imgPool.free(d, t.poolAlloc)
		t.poolAlloc = vkImagePoolAlloc{}
		t.mem = 0
	} else if t.mem != 0 {
		cs.call3NoPtr(d.dp.freeMemory, d.dev, uintptr(t.mem), 0)
		t.mem = 0
	}
	t.byteSize = 0
	t.dirtyTransfer = false
	t.layout = vkImageLayoutUndefined
}

func cmdTransitionImage(
	cs *callScratch,
	d *Device,
	cmd vkCommandBuffer,
	bar *vkImageMemoryBarrier,
	img vkImage,
	aspect vkFlags,
	oldLayout, newLayout uint32,
	srcAccess, dstAccess vkFlags,
	srcStage, dstStage vkFlags,
) {
	cmdTransitionImageLevels(cs, d, cmd, bar, img, aspect, 0, 1, oldLayout, newLayout, srcAccess, dstAccess, srcStage, dstStage)
}

func cmdTransitionImageLevels(
	cs *callScratch,
	d *Device,
	cmd vkCommandBuffer,
	bar *vkImageMemoryBarrier,
	img vkImage,
	aspect vkFlags,
	baseLevel, levelCount uint32,
	oldLayout, newLayout uint32,
	srcAccess, dstAccess vkFlags,
	srcStage, dstStage vkFlags,
) {
	*bar = vkImageMemoryBarrier{
		SType:               vkStructureTypeImageMemoryBarrier,
		SrcAccessMask:       srcAccess,
		DstAccessMask:       dstAccess,
		OldLayout:           oldLayout,
		NewLayout:           newLayout,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               img,
		SubresourceRange: vkImageSubresourceRange{
			AspectMask:   aspect,
			BaseMipLevel: baseLevel,
			LevelCount:   levelCount,
			LayerCount:   1,
		},
	}
	cs.call10(d.dp.cmdPipelineBarrier, cmd,
		uintptr(srcStage), uintptr(dstStage),
		0, 0, 0, 0, 0,
		1, uintptr(unsafe.Pointer(bar)))
}

const descPoolBatchSize = 512

// vkUploadStore manages the B1 persistent staging ring buffer, GPU atlas pages,
// cached decoded images, and pre-allocated set-1 texture descriptors.
type vkUploadStore struct {
	d  *Device
	cs callScratch

	descPools           []vkDescriptorPool
	freeDescSets        []vkDescriptorSet
	deferredDescSets    [maxInFlight][]vkDescriptorSet
	atlasPages          [3][maxTrackedAtlasPages]vkTex
	images              map[uint16]*vkTex
	whiteTex            vkTex
	lastImageEvictEpoch uint64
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
}

func newVKUploadStore(d *Device) (*vkUploadStore, error) {
	s := &vkUploadStore{
		d:            d,
		descPools:    make([]vkDescriptorPool, 0, 2),
		images:       make(map[uint16]*vkTex, 32),
		freeDescSets: make([]vkDescriptorSet, 0, 16),
	}
	if err := s.addDescPool(); err != nil {
		return nil, err
	}
	return s, nil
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
	if res := s.cs.call4(s.d.dp.createDescriptorPool, s.d.dev, uintptr(unsafe.Pointer(&dpCI)), 0, uintptr(unsafe.Pointer(&pool))); res != vkSuccess || pool == 0 {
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
		res := s.cs.call3(s.d.dp.allocateDescriptorSets, s.d.dev, uintptr(unsafe.Pointer(&allocInfo)), uintptr(unsafe.Pointer(&ds)))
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
	s.cs.call5(s.d.dp.updateDescriptorSets, s.d.dev, 1, uintptr(unsafe.Pointer(&w)), 0, 0)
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
}

func (s *vkUploadStore) flushCopyRegions() {
	if s.copyCount == 0 || s.activeCmd == 0 {
		s.copyCount = 0
		s.copyBuf = 0
		s.copyImg = 0
		return
	}
	s.cs.call6(s.d.dp.cmdCopyBufferToImage, s.activeCmd,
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
		s.cs.call10(s.d.dp.cmdPipelineBarrier, s.activeCmd,
			uintptr(vkPipelineStageTransferBit), uintptr(vkPipelineStageFragmentShaderBit),
			0, 0, 0, 0, 0,
			uintptr(n), uintptr(unsafe.Pointer(&s.dirtyBars[0])))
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

func (s *vkUploadStore) gcSlot(slot int) {
	slot = slot % maxInFlight
	if len(s.deferred[slot]) > 0 {
		for i := range s.deferred[slot] {
			s.d.destroyTexture(&s.cs, &s.deferred[slot][i])
		}
		s.deferred[slot] = s.deferred[slot][:0]
	}
	if len(s.deferredBufs[slot]) > 0 {
		for i := range s.deferredBufs[slot] {
			s.deferredBufs[slot][i].destroy(&s.cs, s.d)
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
	var aligned uint64
	if align&(align-1) == 0 {
		aligned = (s.stageOffset + align - 1) &^ (align - 1)
	} else {
		aligned = ((s.stageOffset + align - 1) / align) * align
	}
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
		pref := uint32(0)
		if s.d.unifiedMemory {
			pref = vkMemoryPropertyDeviceLocalBit
		}
		if !ring.ensure(&s.cs, s.d, targetCap, vkBufferUsageTransferSrcBit, pref) {
			return 0, 0, nil, false
		}
	}
	s.stageOffset = need
	return ring.buf, aligned, unsafe.Add(ring.ptr, aligned), true
}

func (s *vkUploadStore) ensureWhiteTex() vkDescriptorSet {
	if s.whiteTex.img != 0 {
		return s.whiteTex.descSet
	}
	cmd := s.ensureActiveCmd()
	if cmd == 0 {
		return 0
	}
	nt, ok := s.d.createTexture2D(&s.cs, 1, 1, vkFormatR8Unorm,
		vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok {
		return 0
	}
	stBuf, stOff, stPtr, ok := s.allocStaging(1)
	if !ok {
		s.d.destroyTexture(&s.cs, &nt)
		return 0
	}
	*(*byte)(stPtr) = 0xFF
	if s.copyCount > 0 {
		s.flushCopyRegions()
	}
	cmdTransitionImage(&s.cs, s.d, cmd, &s.barScratch, nt.img, vkImageAspectColorBit,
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
	nt, ok := s.d.createTexture2D(&s.cs, uint32(w), uint32(h), vkFormatForBPP(bpp),
		vkImageUsageSampledBit|vkImageUsageTransferDstBit)
	if !ok {
		s.freeTexDescriptor(oldDS)
		return
	}
	nt.bpp = bpp
	nt.gen = gen
	nt.descSet = s.reuseTexDescriptor(oldDS, nt.view)
	*ap = nt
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
	if totalBytes == 0 || len(pix) < (h-1)*stride+rowBytes {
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
	dst := unsafe.Slice((*byte)(stPtr), totalBytes)
	if stride == rowBytes {
		copy(dst, pix[:totalBytes])
	} else {
		for y := range h {
			copy(dst[y*rowBytes:(y+1)*rowBytes], pix[y*stride:y*stride+rowBytes])
		}
	}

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
		cmdTransitionImage(&s.cs, s.d, cmd, &s.barScratch, ap.img, vkImageAspectColorBit,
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
	vkFmt := vkFormatForImage(ent.Format)
	cur := s.images[idKey]
	if cur != nil && cur.img != 0 && cur.gen == ent.Generation && cur.w == ent.Width && cur.h == ent.Height && cur.fmt == vkFmt {
		cur.lastUsed = curFrame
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
	nt, created := s.d.createTexture2D(&s.cs, uint32(ent.Width), uint32(ent.Height), vkFmt,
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
	bpp := ent.Format.BytesPerPixel()
	nt.bpp = bpp
	nt.gen = ent.Generation
	nt.lastUsed = curFrame
	nt.descSet = s.reuseTexDescriptor(oldDS, nt.view)
	if oldNearestDS != 0 {
		s.freeTexDescriptor(oldNearestDS)
		nt.descSetNearest = s.allocTexDescriptorWithSampler(nt.view, s.d.samplerNearest)
	}

	if cur == nil {
		cur = new(vkTex)
		s.images[idKey] = cur
	}
	*cur = nt

	rowBytes := ent.Width * bpp
	totalBytes := uint64(rowBytes * ent.Height)
	if cmd := s.ensureActiveCmd(); cmd != 0 && len(ent.Pix) >= (ent.Height-1)*ent.Stride+rowBytes {
		if stBuf, stOff, stPtr, ok := s.allocStaging(totalBytes); ok {
			dst := unsafe.Slice((*byte)(stPtr), totalBytes)
			if ent.Stride == rowBytes {
				copy(dst, ent.Pix[:totalBytes])
			} else {
				for y := range ent.Height {
					copy(dst[y*rowBytes:(y+1)*rowBytes], ent.Pix[y*ent.Stride:y*ent.Stride+rowBytes])
				}
			}
			if s.copyCount > 0 {
				s.flushCopyRegions()
			}
			cmdTransitionImage(&s.cs, s.d, cmd, &s.barScratch, cur.img, vkImageAspectColorBit,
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
	}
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

func (s *vkUploadStore) destroy() {
	for slot := range maxInFlight {
		s.gcSlot(slot)
		s.stageBuf[slot].destroy(&s.cs, s.d)
	}
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			s.d.destroyTexture(&s.cs, &s.atlasPages[k][p])
			s.atlasPages[k][p] = vkTex{}
		}
	}
	for idKey, img := range s.images {
		s.d.destroyTexture(&s.cs, img)
		delete(s.images, idKey)
	}
	s.d.destroyTexture(&s.cs, &s.whiteTex)
	s.whiteTex = vkTex{}
	s.freeDescSets = nil
	for i := range maxInFlight {
		s.deferredDescSets[i] = nil
	}
	for _, pool := range s.descPools {
		if pool != 0 {
			s.cs.call3NoPtr(s.d.dp.destroyDescriptorPool, s.d.dev, uintptr(pool), 0)
		}
	}
	s.descPools = nil
}
