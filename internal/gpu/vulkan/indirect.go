//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type cullGroupGPU struct {
	start      uint32
	count      uint32
	blockStart uint32
	blockCount uint32
	outBase    uint32
	pad0       uint32
	pad1       uint32
	pad2       uint32
}

type cullBlockMetaGPU struct {
	groupIdx      uint32
	localBlockIdx uint32
}

type cullUniformsGPU struct {
	scale       float32
	cullMinX    float32
	cullMinY    float32
	cullMaxX    float32
	cullMaxY    float32
	groupCount  uint32
	totalBlocks uint32
	pad0        uint32
}

type vkIndirectSlot struct {
	inIndices    vkBufferMem
	inDepths     vkBufferMem
	groups       vkBufferMem
	blockMeta    vkBufferMem
	visFlags     vkBufferMem
	blockCounts  vkBufferMem
	blockOffsets vkBufferMem
	outIndices   vkBufferMem
	outDepths    vkBufferMem
	drawArgs     vkBufferMem

	compDS        vkDescriptorSet
	vertDS        vkDescriptorSet
	boundPrimBuf  vkBuffer
	boundLayerBuf vkBuffer
	dsValid       bool

	epoch      uint64
	totalPrims int
	groupCount int
}

type vkIndirectState struct {
	slots        [maxInFlight]vkIndirectSlot
	descPool     vkDescriptorPool
	epoch        uint64
	totalBlocks  uint32
	groupScratch []cullGroupGPU
	metaScratch  []cullBlockMetaGPU
	barScratch   [3]vkBufferMemoryBarrier
	cuScratch    cullUniformsGPU
	curVertDS    vkDescriptorSet
}

func (s *vkIndirectState) initPool(d *Device) error {
	if s.descPool != 0 {
		return nil
	}
	var cs callScratch
	ps := vkDescriptorPoolSize{
		Type:            vkDescriptorTypeStorageBuffer,
		DescriptorCount: maxInFlight * 14,
	}
	dpCI := vkDescriptorPoolCreateInfo{
		SType:         vkStructureTypeDescriptorPoolCreateInfo,
		MaxSets:       maxInFlight * 2,
		PoolSizeCount: 1,
		PPoolSizes:    &ps,
	}
	if res := cs.call4(d.dp.createDescriptorPool, d.dev, uintptr(unsafe.Pointer(&dpCI)), 0, uintptr(unsafe.Pointer(&s.descPool))); res != vkSuccess {
		return d.vkErr("vkCreateDescriptorPool(indirect)", res)
	}

	var layouts [maxInFlight * 2]vkDescriptorSetLayout
	for i := range maxInFlight {
		layouts[i] = d.setLayoutComputeCull
		layouts[maxInFlight+i] = d.setLayoutIndirect
	}
	var sets [maxInFlight * 2]vkDescriptorSet
	allocInfo := vkDescriptorSetAllocateInfo{
		SType:              vkStructureTypeDescriptorSetAllocateInfo,
		DescriptorPool:     s.descPool,
		DescriptorSetCount: maxInFlight * 2,
		PSetLayouts:        &layouts[0],
	}
	if res := cs.call3(d.dp.allocateDescriptorSets, d.dev, uintptr(unsafe.Pointer(&allocInfo)), uintptr(unsafe.Pointer(&sets[0]))); res != vkSuccess {
		cs.call3NoPtr(d.dp.destroyDescriptorPool, d.dev, uintptr(s.descPool), 0)
		s.descPool = 0
		return d.vkErr("vkAllocateDescriptorSets(indirect)", res)
	}
	for i := range maxInFlight {
		s.slots[i].compDS = sets[i]
		s.slots[i].vertDS = sets[maxInFlight+i]
		s.slots[i].dsValid = false
	}
	return nil
}

func (s *vkIndirectState) destroy(d *Device) {
	var cs callScratch
	for i := range s.slots {
		sl := &s.slots[i]
		sl.inIndices.destroy(&cs, d)
		sl.inDepths.destroy(&cs, d)
		sl.groups.destroy(&cs, d)
		sl.blockMeta.destroy(&cs, d)
		sl.visFlags.destroy(&cs, d)
		sl.blockCounts.destroy(&cs, d)
		sl.blockOffsets.destroy(&cs, d)
		sl.outIndices.destroy(&cs, d)
		sl.outDepths.destroy(&cs, d)
		sl.drawArgs.destroy(&cs, d)
		sl.compDS = 0
		sl.vertDS = 0
		sl.boundPrimBuf = 0
		sl.boundLayerBuf = 0
		sl.dsValid = false
		sl.epoch = 0
		sl.totalPrims = 0
		sl.groupCount = 0
	}
	if s.descPool != 0 && d != nil && d.dev != 0 {
		cs.call3NoPtr(d.dp.destroyDescriptorPool, d.dev, uintptr(s.descPool), 0)
		s.descPool = 0
	}
	s.epoch = 0
}

func (sl *vkIndirectSlot) updateDescriptors(cs *callScratch, d *Device, primsBuf, layersBuf *vkBufferMem) {
	bufInfos := [12]vkDescriptorBufferInfo{
		{Buffer: primsBuf.buf, Offset: 0, Range: primsBuf.capBytes},
		{Buffer: layersBuf.buf, Offset: 0, Range: layersBuf.capBytes},
		{Buffer: sl.groups.buf, Offset: 0, Range: sl.groups.capBytes},
		{Buffer: sl.blockMeta.buf, Offset: 0, Range: sl.blockMeta.capBytes},
		{Buffer: sl.inIndices.buf, Offset: 0, Range: sl.inIndices.capBytes},
		{Buffer: sl.inDepths.buf, Offset: 0, Range: sl.inDepths.capBytes},
		{Buffer: sl.visFlags.buf, Offset: 0, Range: sl.visFlags.capBytes},
		{Buffer: sl.blockCounts.buf, Offset: 0, Range: sl.blockCounts.capBytes},
		{Buffer: sl.blockOffsets.buf, Offset: 0, Range: sl.blockOffsets.capBytes},
		{Buffer: sl.outIndices.buf, Offset: 0, Range: sl.outIndices.capBytes},
		{Buffer: sl.outDepths.buf, Offset: 0, Range: sl.outDepths.capBytes},
		{Buffer: sl.drawArgs.buf, Offset: 0, Range: sl.drawArgs.capBytes},
	}
	var writes [14]vkWriteDescriptorSet
	for b := range 12 {
		writes[b] = vkWriteDescriptorSet{
			SType:           vkStructureTypeWriteDescriptorSet,
			DstSet:          sl.compDS,
			DstBinding:      uint32(b),
			DescriptorCount: 1,
			DescriptorType:  vkDescriptorTypeStorageBuffer,
			PBufferInfo:     &bufInfos[b],
		}
	}
	writes[12] = vkWriteDescriptorSet{
		SType:           vkStructureTypeWriteDescriptorSet,
		DstSet:          sl.vertDS,
		DstBinding:      0,
		DescriptorCount: 1,
		DescriptorType:  vkDescriptorTypeStorageBuffer,
		PBufferInfo:     &bufInfos[9],
	}
	writes[13] = vkWriteDescriptorSet{
		SType:           vkStructureTypeWriteDescriptorSet,
		DstSet:          sl.vertDS,
		DstBinding:      1,
		DescriptorCount: 1,
		DescriptorType:  vkDescriptorTypeStorageBuffer,
		PBufferInfo:     &bufInfos[10],
	}
	cs.call5(d.dp.updateDescriptorSets, d.dev, 14, uintptr(unsafe.Pointer(&writes[0])), 0, 0)
	sl.boundPrimBuf = primsBuf.buf
	sl.boundLayerBuf = layersBuf.buf
	sl.dsValid = true
}

func (r *Renderer) encodeComputeCull(cmd vkCommandBuffer, slotIdx int, plan *scene.FramePlan, scale float32) error {
	if err := r.dev.ensureComputeCulling(); err != nil {
		return err
	}
	ind := &r.indirect
	if err := ind.initPool(r.dev); err != nil {
		return err
	}
	sl := &ind.slots[slotIdx]
	nPrims := len(plan.PrimIndices)
	nGroups := len(plan.IndirectGroups)

	if plan.IndirectDirty || ind.epoch == 0 {
		ind.epoch++
	}

	reallocated := false
	if sl.epoch != ind.epoch || sl.totalPrims != nPrims || sl.groupCount != nGroups {
		ind.groupScratch = ind.groupScratch[:0]
		ind.metaScratch = ind.metaScratch[:0]
		var totalBlocks uint32
		for gi := range plan.IndirectGroups {
			g := plan.IndirectGroups[gi]
			blocks := (g.Count + 255) / 256
			if blocks == 0 {
				blocks = 1
			}
			ind.groupScratch = append(ind.groupScratch, cullGroupGPU{
				start:      g.Start,
				count:      g.Count,
				blockStart: totalBlocks,
				blockCount: blocks,
				outBase:    g.Start,
			})
			for lb := uint32(0); lb < blocks; lb++ {
				ind.metaScratch = append(ind.metaScratch, cullBlockMetaGPU{
					groupIdx:      uint32(gi),
					localBlockIdx: lb,
				})
			}
			totalBlocks += blocks
		}
		ind.totalBlocks = totalBlocks

		ensureCopyU32 := func(b *vkBufferMem, src []uint32) {
			if b.ensure(&r.cs, r.dev, uint64(len(src))*4, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
				reallocated = true
			}
			if len(src) > 0 && b.ptr != nil {
				copy(unsafe.Slice((*uint32)(b.ptr), len(src)), src)
			}
		}
		ensureCopyF32 := func(b *vkBufferMem, src []float32) {
			if b.ensure(&r.cs, r.dev, uint64(len(src))*4, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
				reallocated = true
			}
			if len(src) > 0 && b.ptr != nil {
				copy(unsafe.Slice((*float32)(b.ptr), len(src)), src)
			}
		}
		ensureCopyU32(&sl.inIndices, plan.PrimIndices)
		ensureCopyF32(&sl.inDepths, plan.PrimDepths)

		if sl.groups.ensure(&r.cs, r.dev, uint64(nGroups)*uint64(unsafe.Sizeof(cullGroupGPU{})), vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}
		if nGroups > 0 && sl.groups.ptr != nil {
			copy(unsafe.Slice((*cullGroupGPU)(sl.groups.ptr), nGroups), ind.groupScratch)
		}
		if sl.blockMeta.ensure(&r.cs, r.dev, uint64(totalBlocks)*uint64(unsafe.Sizeof(cullBlockMetaGPU{})), vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}
		if totalBlocks > 0 && sl.blockMeta.ptr != nil {
			copy(unsafe.Slice((*cullBlockMetaGPU)(sl.blockMeta.ptr), int(totalBlocks)), ind.metaScratch)
		}

		if sl.visFlags.ensure(&r.cs, r.dev, uint64(nPrims)*4, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}
		if sl.blockCounts.ensure(&r.cs, r.dev, uint64(totalBlocks)*4, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}
		if sl.blockOffsets.ensure(&r.cs, r.dev, uint64(totalBlocks)*4, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}
		if sl.outIndices.ensure(&r.cs, r.dev, uint64(nPrims)*4, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}
		if sl.outDepths.ensure(&r.cs, r.dev, uint64(nPrims)*4, vkBufferUsageStorageBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}
		if sl.drawArgs.ensure(&r.cs, r.dev, uint64(nGroups)*uint64(unsafe.Sizeof(vkDrawIndirectCommand{})), vkBufferUsageStorageBufferBit|vkBufferUsageIndirectBufferBit, vkMemoryPropertyDeviceLocalBit) {
			reallocated = true
		}

		sl.epoch = ind.epoch
		sl.totalPrims = nPrims
		sl.groupCount = nGroups
	}

	if !sl.dsValid || reallocated || sl.boundPrimBuf != r.slabs.prims[slotIdx].buf || sl.boundLayerBuf != r.slabs.layers[slotIdx].buf {
		sl.updateDescriptors(&r.cs, r.dev, &r.slabs.prims[slotIdx], &r.slabs.layers[slotIdx])
	}

	cullRect := image.Rectangle{}
	for _, dr := range r.dirtyRects {
		cullRect = cullRect.Union(dr)
	}
	if cullRect.Empty() {
		return nil
	}
	ind.cuScratch = cullUniformsGPU{
		scale:       scale,
		cullMinX:    float32(cullRect.Min.X) - 2,
		cullMinY:    float32(cullRect.Min.Y) - 2,
		cullMaxX:    float32(cullRect.Max.X) + 2,
		cullMaxY:    float32(cullRect.Max.Y) + 2,
		groupCount:  uint32(nGroups),
		totalBlocks: ind.totalBlocks,
	}

	r.curTexDS = sl.compDS
	r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointCompute,
		uintptr(r.dev.plComputeCull), 0, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
	r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(r.dev.plComputeCull),
		vkShaderStageComputeBit, 0, unsafe.Sizeof(ind.cuScratch), uintptr(unsafe.Pointer(&ind.cuScratch)))

	// 1. Visibility test + per-block count -> visFlags, blockCounts.
	r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointCompute, uintptr(r.dev.cpsCullCount))
	r.cs.call4NoPtr(r.dev.dp.cmdDispatch, cmd, uintptr(ind.totalBlocks), 1, 1)

	ind.barScratch[0] = vkBufferMemoryBarrier{
		SType:               vkStructureTypeBufferMemoryBarrier,
		SrcAccessMask:       vkAccessShaderWriteBit,
		DstAccessMask:       vkAccessShaderReadBit,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Buffer:              sl.blockCounts.buf,
		Size:                sl.blockCounts.capBytes,
	}
	ind.barScratch[1] = vkBufferMemoryBarrier{
		SType:               vkStructureTypeBufferMemoryBarrier,
		SrcAccessMask:       vkAccessShaderWriteBit,
		DstAccessMask:       vkAccessShaderReadBit,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Buffer:              sl.visFlags.buf,
		Size:                sl.visFlags.capBytes,
	}
	r.cs.call10(r.dev.dp.cmdPipelineBarrier, cmd,
		vkPipelineStageComputeShaderBit, vkPipelineStageComputeShaderBit,
		0, 0, 0, 2, uintptr(unsafe.Pointer(&ind.barScratch[0])), 0, 0)

	// 2. Exclusive scan across each group's blocks -> blockOffsets, drawArgs.
	r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointCompute, uintptr(r.dev.cpsCullScan))
	r.cs.call4NoPtr(r.dev.dp.cmdDispatch, cmd, uintptr(nGroups), 1, 1)

	ind.barScratch[0] = vkBufferMemoryBarrier{
		SType:               vkStructureTypeBufferMemoryBarrier,
		SrcAccessMask:       vkAccessShaderWriteBit,
		DstAccessMask:       vkAccessShaderReadBit,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Buffer:              sl.blockOffsets.buf,
		Size:                sl.blockOffsets.capBytes,
	}
	r.cs.call10(r.dev.dp.cmdPipelineBarrier, cmd,
		vkPipelineStageComputeShaderBit, vkPipelineStageComputeShaderBit,
		0, 0, 0, 1, uintptr(unsafe.Pointer(&ind.barScratch[0])), 0, 0)

	// 3. Order-preserving scatter -> outIndices, outDepths.
	r.cs.call3NoPtr(r.dev.dp.cmdBindPipeline, cmd, vkPipelineBindPointCompute, uintptr(r.dev.cpsCullScatter))
	r.cs.call4NoPtr(r.dev.dp.cmdDispatch, cmd, uintptr(ind.totalBlocks), 1, 1)

	// Synchronize compute writes before indirect draws & vertex reads inside render pass.
	ind.barScratch[0] = vkBufferMemoryBarrier{
		SType:               vkStructureTypeBufferMemoryBarrier,
		SrcAccessMask:       vkAccessShaderWriteBit,
		DstAccessMask:       vkAccessIndirectCommandReadBit,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Buffer:              sl.drawArgs.buf,
		Size:                sl.drawArgs.capBytes,
	}
	ind.barScratch[1] = vkBufferMemoryBarrier{
		SType:               vkStructureTypeBufferMemoryBarrier,
		SrcAccessMask:       vkAccessShaderWriteBit,
		DstAccessMask:       vkAccessShaderReadBit,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Buffer:              sl.outIndices.buf,
		Size:                sl.outIndices.capBytes,
	}
	ind.barScratch[2] = vkBufferMemoryBarrier{
		SType:               vkStructureTypeBufferMemoryBarrier,
		SrcAccessMask:       vkAccessShaderWriteBit,
		DstAccessMask:       vkAccessShaderReadBit,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Buffer:              sl.outDepths.buf,
		Size:                sl.outDepths.capBytes,
	}
	r.cs.call10(r.dev.dp.cmdPipelineBarrier, cmd,
		vkPipelineStageComputeShaderBit,
		vkPipelineStageDrawIndirectBit|vkPipelineStageVertexShaderBit,
		0, 0, 0, 3, uintptr(unsafe.Pointer(&ind.barScratch[0])), 0, 0)
	return nil
}

func indexedPSOKindVK(g scene.IndirectGroup, needDepth bool) psoKind {
	if needDepth && g.Flags&scene.BatchFlagOpaque != 0 {
		return psoSolidOpaqueIndexed
	}
	switch g.Shader {
	case scene.ShaderSDFRich:
		return psoSDFRichIndexed
	case scene.ShaderCurve:
		return psoCurveIndexed
	case scene.ShaderGlyphMask:
		if g.Bindless {
			return psoGlyphMaskBindlessIndexed
		}
		return psoGlyphMaskIndexed
	case scene.ShaderGlyphColor:
		if g.Bindless {
			return psoGlyphColorBindlessIndexed
		}
		return psoGlyphColorIndexed
	case scene.ShaderImage:
		if g.Bindless {
			return psoImageBindlessIndexed
		}
		return psoImageIndexed
	default:
		return psoSDFIndexed
	}
}

func (r *Renderer) encodeIndirectGroups(
	cmd vkCommandBuffer,
	t vkTargetInfo,
	st *vkBatchState,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	stats *gpu.FrameStats,
) error {
	slotIdx := r.curSlot
	sl := &r.indirect.slots[slotIdx]
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	origin := image.Pt(t.origX, t.origY)
	hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0

	for gi := range plan.IndirectGroups {
		g := plan.IndirectGroups[gi]
		if g.Count == 0 || int(g.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := &plan.Layers[g.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		isOpaque := t.needDepth && g.Flags&scene.BatchFlagOpaque != 0
		clipDS, hasClipMask := r.store.whiteTex.descSet, uint32(0)
		if !isOpaque && hasA8Clips {
			clipDS, hasClipMask = r.resolveClipMaskDS(true, layer, plan.Clips)
		}

		batchClip := targetRect
		if g.Clip != scene.ClipNone {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
					batchClip = targetRect
				} else {
					continue
				}
			} else {
				batchClip = image.Rect(
					int(math.Floor(float64(cb[0]*scale))),
					int(math.Floor(float64(cb[1]*scale))),
					int(math.Ceil(float64((cb[0]+cb[2])*scale))),
					int(math.Ceil(float64((cb[1]+cb[3])*scale))),
				).Intersect(targetRect)
			}
			if batchClip.Empty() {
				continue
			}
		}

		var texDS vkDescriptorSet
		if !isOpaque {
			if g.Bindless {
				for k := range 64 {
					r.store.bindlessWantViews[k] = r.store.whiteTex.view
					r.store.bindlessWantSamplers[k] = r.dev.samplerLinear
				}
				bucket := 0
				switch g.Shader {
				case scene.ShaderGlyphMask:
					bucket = 0
				case scene.ShaderGlyphColor:
					bucket = 1
				case scene.ShaderImage:
					bucket = 2
				}
				if g.Shader == scene.ShaderImage {
					end := min(int(g.Start+g.Count), len(plan.PrimIndices))
					for k := int(g.Start); k < end; k++ {
						pid := plan.PrimIndices[k]
						if int(pid) >= len(plan.Primitives) {
							continue
						}
						p := plan.Primitives[pid]
						page := uint16(p.AuxID)
						if page >= 64 {
							continue
						}
						if vw := r.store.imageView(page); vw != 0 {
							r.store.bindlessWantViews[page] = vw
							if p.Flags&scene.PrimFlagFilterNearest != 0 {
								r.store.bindlessWantSamplers[page] = r.dev.samplerNearest
							}
						}
					}
				} else {
					for p := range 64 {
						if vw := r.store.atlasView(g.AtlasKind, atlas.PageID(p)); vw != 0 {
							r.store.bindlessWantViews[p] = vw
						}
					}
				}
				texDS = r.store.syncBindlessSet(slotIdx, bucket)
				if texDS == 0 {
					continue
				}
			} else {
				switch g.Shader {
				case scene.ShaderGlyphMask, scene.ShaderGlyphColor:
					texDS = r.store.atlasDescriptor(g.AtlasKind, atlas.PageID(g.AtlasPage))
				case scene.ShaderImage:
					imgID := uint16(g.AtlasPage)
					if int(g.Start) < len(plan.PrimIndices) && int(plan.PrimIndices[g.Start]) < len(plan.Primitives) &&
						plan.Primitives[plan.PrimIndices[g.Start]].Flags&scene.PrimFlagFilterNearest != 0 {
						texDS = r.store.imageDescriptorNearest(imgID)
					} else {
						texDS = r.store.imageDescriptor(imgID)
					}
				}
				if (g.Shader == scene.ShaderGlyphMask || g.Shader == scene.ShaderGlyphColor || g.Shader == scene.ShaderImage) && texDS == 0 {
					continue
				}
			}
		}

		kind := indexedPSOKindVK(g, t.needDepth)
		pl := r.dev.pipelineLayoutForKind(kind)
		if !st.slabsBound || st.boundPL != pl {
			r.fu.viewportW = float32(t.w)
			r.fu.viewportH = float32(t.h)
			r.fu.passOriginX = float32(t.origX)
			r.fu.passOriginY = float32(t.origY)
			r.fu.flags = hasClipMask
			r.fu.depthStep = 0
			r.bindSlabs(cmd, slotIdx, pl)
			r.indirect.curVertDS = sl.vertDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 3, 1, uintptr(unsafe.Pointer(&r.indirect.curVertDS)), 0, 0)
			st.slabsBound = true
			st.boundPL = pl
			st.boundHasClipMask = hasClipMask
			st.boundClipDS = 0
			st.boundTexDS = 0
		} else if hasClipMask != st.boundHasClipMask {
			r.fu.flags = hasClipMask
			r.cs.call6(r.dev.dp.cmdPushConstants, cmd, uintptr(pl),
				vkShaderStageVertexBit|vkShaderStageFragmentBit, 0, unsafe.Sizeof(r.fu), uintptr(unsafe.Pointer(&r.fu)))
			st.boundHasClipMask = hasClipMask
		}

		if clipDS != 0 && clipDS != st.boundClipDS {
			r.curTexDS = clipDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 2, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			st.boundClipDS = clipDS
		}
		if texDS != 0 && texDS != st.boundTexDS {
			r.curTexDS = texDS
			r.cs.call8(r.dev.dp.cmdBindDescriptorSets, cmd, vkPipelineBindPointGraphics,
				uintptr(pl), 1, 1, uintptr(unsafe.Pointer(&r.curTexDS)), 0, 0)
			st.boundTexDS = texDS
		}

		drawDepthMode := uint8(depthModeNone)
		if t.needDepth {
			if isOpaque {
				drawDepthMode = depthModeOpaqueWrite
			} else {
				drawDepthMode = depthModeTranslucentTest
			}
		}
		pso, err := r.pipelineDepth(kind, st.stBase, drawDepthMode)
		if err != nil {
			return err
		}
		r.bindPipelineIfChanged(cmd, st, pso)

		argOff := uintptr(gi) * unsafe.Sizeof(vkDrawIndirectCommand{})
		for _, dr := range r.dirtyRects {
			area := batchClip.Intersect(dr).Sub(origin)
			if area.Empty() {
				continue
			}
			r.setScissorIfChanged(cmd, st, area)
			r.cs.call5NoPtr(r.dev.dp.cmdDrawIndirect, cmd, uintptr(sl.drawArgs.buf), argOff, 1, 16)
			stats.Draws++
			stats.Instances += g.Count
		}
	}
	return nil
}
