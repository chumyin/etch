//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
)

const (
	maxInFlight          = 3
	maxTrackedDirtySpans = 64
	maxTrackedAtlasPages = 64
	defaultStagingBytes  = 64 << 10  // 64 KiB baseline staging ring
	maxIdleStagingBytes  = 256 << 10 // trim above 256 KiB on Tier1A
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

	prims        [maxInFlight]vkBufferMem
	layers       [maxInFlight]vkBufferMem
	params       [maxInFlight]vkBufferMem
	clips        [maxInFlight]vkBufferMem
	brushes      [maxInFlight]vkBufferMem
	gradStops    [maxInFlight]vkBufferMem
	xforms3D     [maxInFlight]vkBufferMem
	curveShapes  [maxInFlight]vkBufferMem
	curveSegs    [maxInFlight]vkBufferMem
	curveBands   [maxInFlight]vkBufferMem
	curveIndices [maxInFlight]vkBufferMem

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
	slotCurvesDirty   [maxInFlight]bool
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
		DescriptorCount: maxInFlight * 11,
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
		r.curveShapes[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.curveSegs[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.curveBands[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.curveIndices[i].ensure(&r.cs, d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		r.updateDescriptorSet(i)
	}
	return r, nil
}

func (r *vkSlabRing) updateDescriptorSet(slot int) {
	if r.descSets[slot] == 0 {
		return
	}
	bufInfos := [11]vkDescriptorBufferInfo{
		{Buffer: r.prims[slot].buf, Offset: 0, Range: r.prims[slot].capBytes},
		{Buffer: r.layers[slot].buf, Offset: 0, Range: r.layers[slot].capBytes},
		{Buffer: r.params[slot].buf, Offset: 0, Range: r.params[slot].capBytes},
		{Buffer: r.clips[slot].buf, Offset: 0, Range: r.clips[slot].capBytes},
		{Buffer: r.brushes[slot].buf, Offset: 0, Range: r.brushes[slot].capBytes},
		{Buffer: r.gradStops[slot].buf, Offset: 0, Range: r.gradStops[slot].capBytes},
		{Buffer: r.xforms3D[slot].buf, Offset: 0, Range: r.xforms3D[slot].capBytes},
		{Buffer: r.curveShapes[slot].buf, Offset: 0, Range: r.curveShapes[slot].capBytes},
		{Buffer: r.curveSegs[slot].buf, Offset: 0, Range: r.curveSegs[slot].capBytes},
		{Buffer: r.curveBands[slot].buf, Offset: 0, Range: r.curveBands[slot].capBytes},
		{Buffer: r.curveIndices[slot].buf, Offset: 0, Range: r.curveIndices[slot].capBytes},
	}
	var writes [11]vkWriteDescriptorSet
	for b := range 11 {
		writes[b] = vkWriteDescriptorSet{
			SType:           vkStructureTypeWriteDescriptorSet,
			DstSet:          r.descSets[slot],
			DstBinding:      uint32(b),
			DescriptorCount: 1,
			DescriptorType:  vkDescriptorTypeStorageBuffer,
			PBufferInfo:     &bufInfos[b],
		}
	}
	r.cs.call5(r.d.dp.updateDescriptorSets, r.d.dev, 11, uintptr(unsafe.Pointer(&writes[0])), 0, 0)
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
		r.curveShapes[i].destroy(&r.cs, r.d)
		r.curveSegs[i].destroy(&r.cs, r.d)
		r.curveBands[i].destroy(&r.cs, r.d)
		r.curveIndices[i].destroy(&r.cs, r.d)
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
			r.xforms3D[i].capBytes > maxBytes || r.curveShapes[i].capBytes > maxBytes ||
			r.curveSegs[i].capBytes > maxBytes || r.curveBands[i].capBytes > maxBytes ||
			r.curveIndices[i].capBytes > maxBytes {
			return true
		}
	}
	return false
}

func trimSlabBuf(cs *callScratch, d *Device, b *vkBufferMem, maxBytes uint64, dirtyFlag, syncedFlag *bool) uint64 {
	if b.capBytes <= maxBytes {
		return 0
	}
	released := b.capBytes
	b.destroy(cs, d)
	*dirtyFlag = true
	*syncedFlag = false
	return released
}

func (r *vkSlabRing) trim(maxBytes uint64) uint64 {
	var released uint64
	for i := range maxInFlight {
		released += trimSlabBuf(&r.cs, r.d, &r.prims[i], maxBytes, &r.slotFullPrim[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.layers[i], maxBytes, &r.slotFullLayer[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.params[i], maxBytes, &r.slotFullParam[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.clips[i], maxBytes, &r.slotClipsDirty[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.brushes[i], maxBytes, &r.slotFullBrush[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.gradStops[i], maxBytes, &r.slotStopsDirty[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.xforms3D[i], maxBytes, &r.slotXforms3DDirty[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.curveShapes[i], maxBytes, &r.slotCurvesDirty[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.curveSegs[i], maxBytes, &r.slotCurvesDirty[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.curveBands[i], maxBytes, &r.slotCurvesDirty[i], &r.slotSynced[i])
		released += trimSlabBuf(&r.cs, r.d, &r.curveIndices[i], maxBytes, &r.slotCurvesDirty[i], &r.slotSynced[i])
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
		r.slotCurvesDirty[i] = true
	}
}

func appendDirtySpans[R any](dst *[]R, full *bool, src []R) {
	if len(src) == 0 || *full {
		return
	}
	if len(*dst)+len(src) > maxTrackedDirtySpans {
		*full = true
		*dst = (*dst)[:0]
		return
	}
	*dst = append(*dst, src...)
}

func (r *vkSlabRing) syncSlot(slotIdx int, plan *scene.FramePlan) {
	if plan == nil {
		return
	}
	for i := range maxInFlight {
		if plan.SlabReallocated || !r.slotSynced[i] {
			r.slotFullPrim[i] = true
		} else {
			appendDirtySpans(&r.primDirty[i], &r.slotFullPrim[i], plan.SlabDirty)
		}

		if !r.slotSynced[i] {
			r.slotFullLayer[i] = true
		} else if !r.slotFullLayer[i] {
			if len(plan.LayerDirty) > 0 {
				appendDirtySpans(&r.layerDirty[i], &r.slotFullLayer[i], plan.LayerDirty)
			} else if plan.LayersDirty || len(plan.Layers) != r.slotLayerCount[i] {
				r.slotFullLayer[i] = true
				r.layerDirty[i] = r.layerDirty[i][:0]
			}
		}

		if !r.slotSynced[i] {
			r.slotFullParam[i] = true
		} else {
			appendDirtySpans(&r.paramDirty[i], &r.slotFullParam[i], plan.ParamDirty)
		}

		if plan.ClipsDirty || !r.slotSynced[i] {
			r.slotClipsDirty[i] = true
		}

		if !r.slotSynced[i] {
			r.slotFullBrush[i] = true
		} else {
			appendDirtySpans(&r.brushDirty[i], &r.slotFullBrush[i], plan.BrushDirty)
		}

		if plan.StopsDirty || !r.slotSynced[i] {
			r.slotStopsDirty[i] = true
		}

		if plan.Transforms3DDirty || !r.slotSynced[i] {
			r.slotXforms3DDirty[i] = true
		}

		if plan.CurvesDirty || !r.slotSynced[i] {
			r.slotCurvesDirty[i] = true
		}
	}

	descDirty := false
	if syncSlabDirty(&r.cs, r.d, &r.prims[slotIdx], plan.Primitives, r.slotFullPrim[slotIdx], r.primDirty[slotIdx]) {
		descDirty = true
	}
	r.slotFullPrim[slotIdx] = false
	r.primDirty[slotIdx] = r.primDirty[slotIdx][:0]

	if syncSlabDirty(&r.cs, r.d, &r.layers[slotIdx], plan.Layers, r.slotFullLayer[slotIdx], r.layerDirty[slotIdx]) {
		descDirty = true
	}
	r.slotFullLayer[slotIdx] = false
	r.layerDirty[slotIdx] = r.layerDirty[slotIdx][:0]
	r.slotLayerCount[slotIdx] = len(plan.Layers)

	if syncSlabDirty(&r.cs, r.d, &r.params[slotIdx], plan.Params, r.slotFullParam[slotIdx], r.paramDirty[slotIdx]) {
		descDirty = true
	}
	r.slotFullParam[slotIdx] = false
	r.paramDirty[slotIdx] = r.paramDirty[slotIdx][:0]

	if clipsRealloc, _ := ensureAndFullCopy(&r.cs, r.d, &r.clips[slotIdx], plan.Clips, r.slotClipsDirty[slotIdx]); clipsRealloc {
		descDirty = true
	}
	r.slotClipsDirty[slotIdx] = false

	if syncSlabDirty(&r.cs, r.d, &r.brushes[slotIdx], plan.Brushes, r.slotFullBrush[slotIdx], r.brushDirty[slotIdx]) {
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

	curvesDirty := r.slotCurvesDirty[slotIdx]
	if re, _ := ensureAndFullCopy(&r.cs, r.d, &r.curveShapes[slotIdx], plan.CurveShapes, curvesDirty); re || r.curveShapes[slotIdx].buf == 0 {
		if r.curveShapes[slotIdx].buf == 0 {
			r.curveShapes[slotIdx].ensure(&r.cs, r.d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		}
		descDirty = true
	}
	if re, _ := ensureAndFullCopy(&r.cs, r.d, &r.curveSegs[slotIdx], plan.CurveSegs, curvesDirty); re || r.curveSegs[slotIdx].buf == 0 {
		if r.curveSegs[slotIdx].buf == 0 {
			r.curveSegs[slotIdx].ensure(&r.cs, r.d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		}
		descDirty = true
	}
	if re, _ := ensureAndFullCopy(&r.cs, r.d, &r.curveBands[slotIdx], plan.CurveBands, curvesDirty); re || r.curveBands[slotIdx].buf == 0 {
		if r.curveBands[slotIdx].buf == 0 {
			r.curveBands[slotIdx].ensure(&r.cs, r.d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		}
		descDirty = true
	}
	if re, _ := ensureAndFullCopy(&r.cs, r.d, &r.curveIndices[slotIdx], plan.CurveIndices, curvesDirty); re || r.curveIndices[slotIdx].buf == 0 {
		if r.curveIndices[slotIdx].buf == 0 {
			r.curveIndices[slotIdx].ensure(&r.cs, r.d, 4096, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit)
		}
		descDirty = true
	}
	r.slotCurvesDirty[slotIdx] = false

	r.slotSynced[slotIdx] = true

	if descDirty {
		r.updateDescriptorSet(slotIdx)
	}
}

func ensureAndFullCopy[T any](cs *callScratch, d *Device, b *vkBufferMem, src []T, forceFull bool) (descDirty, copied bool) {
	need := uint64(len(src)) * uint64(unsafe.Sizeof(*new(T)))
	if b.ensure(cs, d, need, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
		if len(src) > 0 && b.ptr != nil {
			copy(unsafe.Slice((*T)(b.ptr), len(src)), src)
		}
		return true, true
	}
	if b.ptr == nil {
		return false, false
	}
	if forceFull {
		if len(src) > 0 {
			copy(unsafe.Slice((*T)(b.ptr), len(src)), src)
		}
		return false, true
	}
	return false, false
}

func syncSlabDirty[T any, R ~struct{ Start, Count uint32 }](cs *callScratch, d *Device, b *vkBufferMem, src []T, forceFull bool, dirty []R) bool {
	descDirty, copied := ensureAndFullCopy(cs, d, b, src, forceFull)
	if !copied && len(dirty) > 0 && len(src) > 0 && b.ptr != nil {
		dst := unsafe.Slice((*T)(b.ptr), len(src))
		for _, dr := range dirty {
			span := struct{ Start, Count uint32 }(dr)
			start := int(span.Start)
			if start >= len(src) {
				continue
			}
			end := min(start+int(span.Count), len(src))
			copy(dst[start:end], src[start:end])
		}
	}
	return descDirty
}
