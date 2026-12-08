//go:build darwin

package metal

import (
	"fmt"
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

type mtlDrawIndirectArgs struct {
	vertexCount   uint32
	instanceCount uint32
	vertexStart   uint32
	baseInstance  uint32
}

type metalIndirectSlot struct {
	inIndices    umaBuffer
	inDepths     umaBuffer
	groups       umaBuffer
	blockMeta    umaBuffer
	visFlags     umaBuffer
	blockCounts  umaBuffer
	blockOffsets umaBuffer
	outIndices   umaBuffer
	outDepths    umaBuffer
	drawArgs     umaBuffer

	epoch      uint64
	totalPrims int
	groupCount int

	directEpoch      uint64
	directTotalPrims int
	directGroupCount int

	dirtyIndices umaBuffer
	dirtyDepths  umaBuffer
	dirtyCursor  uint32
	retiredBufs  []id
}

type dirtyGroupKind uint8

const (
	dirtyGroupNone dirtyGroupKind = iota
	dirtyGroupOpaque
	dirtyGroupSDFOnly
	dirtyGroupUI
	dirtyGroupSameShader
)

type dirtyBatchStep struct {
	isRaw      bool
	rawIdx     int
	batchCount int
	firstBatch int
	groupKind  dirtyGroupKind
	shader     scene.ShaderClass
	atlasKind  scene.AtlasKind
	clip       scene.ClipTier
	layerID    scene.LayerID
	hasSDF     bool
	hasGlyph   bool
	pages      uint64
	firstPage  uint16
	multiPage  bool
	hasClip    bool
	singleDR   bool
	drIdx      uint16
	drMask     uint64
	clipRect   image.Rectangle
	cullRect   image.Rectangle
	start      uint32
	count      uint32
}

type metalIndirectState struct {
	slots        [maxInFlight]metalIndirectSlot
	epoch        uint64
	directEpoch  uint64
	totalBlocks  uint32
	groupScratch []cullGroupGPU
	metaScratch  []cullBlockMetaGPU

	dirtyIndicesCPU []uint32
	dirtyDepthsCPU  []float32
	dirtySteps      []dirtyBatchStep
}

func (sl *metalIndirectSlot) releaseRetired() {
	for i, b := range sl.retiredBufs {
		if b != 0 {
			releaseObj(b)
			sl.retiredBufs[i] = 0
		}
	}
	sl.retiredBufs = sl.retiredBufs[:0]
}

// ensureDirtyRoom grows dirtyIndices/dirtyDepths for neededElems while deferring
// release of any prior buffer referenced earlier in the same unretained command buffer.
func (sl *metalIndirectSlot) ensureDirtyRoom(mtlDev id, neededElems uint32) {
	if neededElems == 0 {
		return
	}
	needBytes := uint64(neededElems) * 4
	copyBytes := uint64(sl.dirtyCursor) * 4
	ensureDirtyUMABuf(mtlDev, &sl.dirtyIndices, needBytes, copyBytes, &sl.retiredBufs)
	ensureDirtyUMABuf(mtlDev, &sl.dirtyDepths, needBytes, copyBytes, &sl.retiredBufs)
}

func ensureDirtyUMABuf(mtlDev id, b *umaBuffer, needBytes, copyBytes uint64, retired *[]id) {
	if b.buf == 0 || copyBytes == 0 {
		b.ensure(mtlDev, needBytes)
		return
	}
	if !b.volatile && b.capBytes >= needBytes {
		return
	}
	if b.capBytes >= needBytes {
		b.ensure(mtlDev, needBytes)
		return
	}
	newCap := max(b.capBytes*2, needBytes, 4096)
	newBuf := msg2(mtlDev, selNewBufferWithLengthOptions, uintptr(newCap), uintptr(mtlResourceStorageModeShared))
	if newBuf == 0 {
		return
	}
	ptr := msgPtr0(newBuf, selContents)
	nCopy := min(copyBytes, b.capBytes)
	if nCopy > 0 && b.ptr != nil && ptr != nil {
		copy(unsafe.Slice((*byte)(ptr), int(nCopy)), unsafe.Slice((*byte)(b.ptr), int(nCopy)))
	}
	*retired = append(*retired, b.buf)
	b.buf = newBuf
	b.ptr = ptr
	b.capBytes = newCap
	b.volatile = false
}

func (s *metalIndirectState) destroy() {
	for i := range s.slots {
		sl := &s.slots[i]
		sl.releaseRetired()
		sl.inIndices.destroy()
		sl.inDepths.destroy()
		sl.groups.destroy()
		sl.blockMeta.destroy()
		sl.visFlags.destroy()
		sl.blockCounts.destroy()
		sl.blockOffsets.destroy()
		sl.outIndices.destroy()
		sl.outDepths.destroy()
		sl.drawArgs.destroy()
		sl.dirtyIndices.destroy()
		sl.dirtyDepths.destroy()
		sl.epoch = 0
		sl.totalPrims = 0
		sl.groupCount = 0
		sl.directEpoch = 0
		sl.directTotalPrims = 0
		sl.directGroupCount = 0
		sl.dirtyCursor = 0
	}
	s.epoch = 0
	s.directEpoch = 0
}

func (d *Device) ensureComputeCulling() error {
	if d.cpsCullCount != 0 && d.cpsCullScan != 0 && d.cpsCullScatter != 0 {
		return nil
	}
	makeCPS := func(name string) (id, error) {
		fn := d.funcs[name]
		if fn == 0 {
			return 0, fmt.Errorf("metal: missing compute kernel %q", name)
		}
		var errObj id
		cps := msg2(d.mtlDev, selNewComputePipelineStateWithFunctionErr, uintptr(fn), uintptr(unsafe.Pointer(&errObj)))
		if cps == 0 {
			return 0, fmt.Errorf("metal: newComputePipelineState (%s): %s", name, nsErrorMessage(errObj))
		}
		return cps, nil
	}
	var err error
	if d.cpsCullCount == 0 {
		if d.cpsCullCount, err = makeCPS("cs_cull_count"); err != nil {
			return err
		}
	}
	if d.cpsCullScan == 0 {
		if d.cpsCullScan, err = makeCPS("cs_cull_scan"); err != nil {
			return err
		}
	}
	if d.cpsCullScatter == 0 {
		if d.cpsCullScatter, err = makeCPS("cs_cull_scatter"); err != nil {
			return err
		}
	}
	return nil
}

func (r *Renderer) encodeComputeCull(cmd id, slotIdx int, plan *scene.FramePlan, scale float32) error {
	if err := r.dev.ensureComputeCulling(); err != nil {
		return err
	}
	ind := &r.indirect
	sl := &ind.slots[slotIdx]
	nPrims := len(plan.PrimIndices)
	nGroups := len(plan.IndirectGroups)

	if ind.epoch == 0 {
		ind.epoch++
	}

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

		sl.inIndices.ensure(r.dev.mtlDev, uint64(nPrims)*4)
		copy(unsafe.Slice((*uint32)(sl.inIndices.ptr), nPrims), plan.PrimIndices)
		sl.inDepths.ensure(r.dev.mtlDev, uint64(nPrims)*4)
		copy(unsafe.Slice((*float32)(sl.inDepths.ptr), nPrims), plan.PrimDepths)
		sl.groups.ensure(r.dev.mtlDev, uint64(nGroups)*uint64(unsafe.Sizeof(cullGroupGPU{})))
		copy(unsafe.Slice((*cullGroupGPU)(sl.groups.ptr), nGroups), ind.groupScratch)
		sl.blockMeta.ensure(r.dev.mtlDev, uint64(totalBlocks)*uint64(unsafe.Sizeof(cullBlockMetaGPU{})))
		copy(unsafe.Slice((*cullBlockMetaGPU)(sl.blockMeta.ptr), int(totalBlocks)), ind.metaScratch)

		sl.visFlags.ensure(r.dev.mtlDev, uint64(nPrims)*4)
		sl.blockCounts.ensure(r.dev.mtlDev, uint64(totalBlocks)*4)
		sl.blockOffsets.ensure(r.dev.mtlDev, uint64(totalBlocks)*4)
		sl.outIndices.ensure(r.dev.mtlDev, uint64(nPrims)*4)
		sl.outDepths.ensure(r.dev.mtlDev, uint64(nPrims)*4)
		sl.drawArgs.ensure(r.dev.mtlDev, uint64(nGroups)*uint64(unsafe.Sizeof(mtlDrawIndirectArgs{})))

		sl.epoch = ind.epoch
		sl.totalPrims = nPrims
		sl.groupCount = nGroups
	}

	cullRect := image.Rectangle{}
	for _, dr := range r.dirtyRects {
		cullRect = cullRect.Union(dr)
	}
	if cullRect.Empty() {
		return nil
	}
	cu := cullUniformsGPU{
		scale:       scale,
		cullMinX:    float32(cullRect.Min.X) - 2,
		cullMinY:    float32(cullRect.Min.Y) - 2,
		cullMaxX:    float32(cullRect.Max.X) + 2,
		cullMaxY:    float32(cullRect.Max.Y) + 2,
		groupCount:  uint32(nGroups),
		totalBlocks: ind.totalBlocks,
	}

	ce := msg0(cmd, selComputeCommandEncoder)
	if ce == 0 {
		return fmt.Errorf("metal: failed to create compute encoder")
	}

	bindBuf := func(buf id, idx uintptr) {
		msg3(ce, selSetComputeBufferOffsetAtIndex, uintptr(buf), 0, idx)
	}
	bindBuf(r.slabs.prims[slotIdx].buf, 0)
	bindBuf(r.slabs.layers[slotIdx].buf, 1)
	bindBuf(sl.groups.buf, 2)
	bindBuf(sl.blockMeta.buf, 3)
	bindBuf(sl.inIndices.buf, 4)
	bindBuf(sl.inDepths.buf, 5)
	bindBuf(sl.visFlags.buf, 6)
	bindBuf(sl.blockCounts.buf, 7)
	bindBuf(sl.blockOffsets.buf, 8)
	bindBuf(sl.outIndices.buf, 9)
	bindBuf(sl.outDepths.buf, 10)
	bindBuf(sl.drawArgs.buf, 11)
	msg3(ce, selSetComputeBytesLengthAtIndex, uintptr(unsafe.Pointer(&cu)), unsafe.Sizeof(cu), 12)

	tg256 := mtlSize{W: 256, H: 1, D: 1}
	msg1(ce, selSetComputePipelineState, uintptr(r.dev.cpsCullCount))
	dispatchThreadgroups(ce, mtlSize{W: uint64(ind.totalBlocks), H: 1, D: 1}, tg256)

	msg1(ce, selSetComputePipelineState, uintptr(r.dev.cpsCullScan))
	dispatchThreadgroups(ce, mtlSize{W: uint64(nGroups), H: 1, D: 1}, tg256)

	msg1(ce, selSetComputePipelineState, uintptr(r.dev.cpsCullScatter))
	dispatchThreadgroups(ce, mtlSize{W: uint64(ind.totalBlocks), H: 1, D: 1}, tg256)

	msg0(ce, selEndEncoding)
	return nil
}

func indexedPSOKind(g scene.IndirectGroup, needDepth bool) psoKind {
	if needDepth && g.Flags&scene.BatchFlagOpaque != 0 {
		return psoSolidOpaqueIndexed
	}
	if g.UIBatch {
		if g.Bindless {
			return psoUIBatchBindlessIndexed
		}
		return psoUIBatchIndexed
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
		return psoRectShadowIndexed
	}
}

// uploadDirectIndexed uploads PrimIndices and PrimDepths for mid-size scenes so
// coalesced IndirectGroups can draw directly via drawPrimitives:baseInstance: without compute culling.
func (r *Renderer) uploadDirectIndexed(slotIdx int, plan *scene.FramePlan) {
	ind := &r.indirect
	sl := &ind.slots[slotIdx]
	nPrims := len(plan.PrimIndices)
	nGroups := len(plan.IndirectGroups)
	if nPrims == 0 || nGroups == 0 {
		return
	}
	if ind.directEpoch == 0 {
		ind.directEpoch++
	}
	if sl.directEpoch != ind.directEpoch || sl.directTotalPrims != nPrims || sl.directGroupCount != nGroups {
		sl.inIndices.ensure(r.dev.mtlDev, uint64(nPrims)*4)
		copy(unsafe.Slice((*uint32)(sl.inIndices.ptr), nPrims), plan.PrimIndices)
		sl.inDepths.ensure(r.dev.mtlDev, uint64(nPrims)*4)
		depthsDst := unsafe.Slice((*float32)(sl.inDepths.ptr), nPrims)
		if len(plan.PrimDepths) >= nPrims {
			copy(depthsDst, plan.PrimDepths[:nPrims])
		} else {
			nCopy := copy(depthsDst, plan.PrimDepths)
			clear(depthsDst[nCopy:])
		}
		sl.directEpoch = ind.directEpoch
		sl.directTotalPrims = nPrims
		sl.directGroupCount = nGroups
	}
}

func (r *Renderer) encodeIndirectGroups(
	enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	stats *gpu.FrameStats,
	direct bool,
) error {
	slotIdx := r.curSlot
	sl := &r.indirect.slots[slotIdx]
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	fullScissor := mtlScissorRect{X: 0, Y: 0, Width: uint64(t.w), Height: uint64(t.h)}
	if !st.hasScissor {
		st.lastScissor = fullScissor
		st.hasScissor = true
	}

	hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0
	for gi := range plan.IndirectGroups {
		g := plan.IndirectGroups[gi]
		if g.Count == 0 || int(g.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[g.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}

		isOpaque := t.needDepth && g.Flags&scene.BatchFlagOpaque != 0
		clipTex, hasClipMask := r.store.whiteTex, uint32(0)
		if !isOpaque && hasA8Clips {
			clipTex, hasClipMask = r.resolveClipMaskTex(true, layer, plan.Clips)
		}

		batchClip := targetRect
		if g.Clip != scene.ClipNone && !g.CrossLayerClip {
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

		kind := indexedPSOKind(g, t.needDepth)
		var tex id
		if !isOpaque {
			if g.Bindless {
				for s := range 64 {
					r.binds.ftexs[s] = uintptr(r.store.whiteTex)
				}
				switch g.Shader {
				case scene.ShaderGlyphMask, scene.ShaderGlyphColor:
					for p := range 64 {
						if pt := r.store.atlasTexture(g.AtlasKind, uint16(p)); pt != 0 {
							r.binds.ftexs[p] = uintptr(pt)
						}
					}
				case scene.ShaderImage:
					for p := range 64 {
						if pt := r.store.imageTexture(uint16(p)); pt != 0 {
							r.binds.ftexs[p] = uintptr(pt)
						}
					}
				}
			} else {
				switch g.Shader {
				case scene.ShaderGlyphMask, scene.ShaderGlyphColor:
					tex = r.store.atlasTexture(g.AtlasKind, uint16(g.AtlasPage))
				case scene.ShaderImage:
					tex = r.store.imageTexture(uint16(g.AtlasPage))
				}
				if (g.Shader == scene.ShaderGlyphMask || g.Shader == scene.ShaderGlyphColor || g.Shader == scene.ShaderImage) && tex == 0 {
					continue
				}
			}
		}

		if !st.buffersBound {
			r.fu.viewportW = float32(t.w)
			r.fu.viewportH = float32(t.h)
			r.fu.passOriginX = float32(t.origX)
			r.fu.passOriginY = float32(t.origY)
			r.fu.flags = hasClipMask
			r.fu.depthStep = t.depthStep
			r.bindFrameBuffers(enc, slotIdx, &r.slabs)
			if direct {
				r.binds.vbufs[0] = uintptr(sl.inIndices.buf)
				r.binds.vbufs[1] = uintptr(sl.inDepths.buf)
			} else {
				r.binds.vbufs[0] = uintptr(sl.outIndices.buf)
				r.binds.vbufs[1] = uintptr(sl.outDepths.buf)
			}
			r.binds.voffs[0], r.binds.voffs[1] = 0, 0
			r.binds.setVertexBuffers(enc, 5, 2)
			st.buffersBound = true
			st.boundClipTex = r.store.whiteTex
			st.boundHasClipMask = hasClipMask
		}
		if clipTex != 0 && clipTex != st.boundClipTex {
			msg2(enc, selSetFragmentTextureAtIndex, uintptr(clipTex), 1)
			st.boundClipTex = clipTex
		}
		if hasClipMask != st.boundHasClipMask {
			r.fu.flags = hasClipMask
			msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 3)
			st.boundHasClipMask = hasClipMask
		}

		hasClip := !isOpaque && (g.CrossLayerClip || g.Clip != scene.ClipNone || layer.ClipTier() != scene.ClipNone || layer.HasClipChain())
		pso, err := r.pipelineDepthClip(kind, st.encHasStencil, st.encHasDepth, hasClip)
		if err != nil {
			return err
		}

		if isOpaque {
			if st.boundDSS != r.dev.dssOpaqueWrite {
				msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssOpaqueWrite))
				st.boundDSS = r.dev.dssOpaqueWrite
			}
		} else {
			wantDSS := r.dev.dssDisabled
			if st.encHasDepth {
				wantDSS = r.dev.dssTranslucentTest
			}
			if st.boundDSS != wantDSS {
				msg1(enc, selSetDepthStencilState, uintptr(wantDSS))
				st.boundDSS = wantDSS
			}
		}

		if pso != st.boundPSO {
			msg1(enc, selSetRenderPipelineState, uintptr(pso))
			st.boundPSO = pso
		}
		if g.Bindless {
			r.binds.setFragmentTextures(enc, 2, 64)
		} else if tex != 0 && tex != st.boundTex {
			msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), 0)
			st.boundTex = tex
		}

		argOff := uintptr(gi) * unsafe.Sizeof(mtlDrawIndirectArgs{})
		for _, dr := range r.dirtyRects {
			area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
			if area.Empty() {
				continue
			}
			st.setScissorRect(enc, area)
			if direct {
				msg5(enc, selDrawPrimitivesInstanced,
					uintptr(mtlPrimitiveTypeTriangleStrip),
					0, 4,
					uintptr(g.Count),
					uintptr(g.Start),
				)
			} else {
				msg3(enc, selDrawPrimitivesIndirect, uintptr(mtlPrimitiveTypeTriangleStrip), uintptr(sl.drawArgs.buf), argOff)
			}
			stats.Draws++
			stats.Instances += g.Count
		}
	}
	return nil
}

// Keep unused import happy if atlas not referenced directly on darwin-only builds.
var _ = atlas.PageID(0)
