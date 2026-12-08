//go:build darwin

package metal

import (
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
)

const (
	maxInFlight          = 2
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
	stopStrideBytes       = uint64(unsafe.Sizeof(scene.GradientStopGPU{})) // 32 B
	xform3DStrideBytes    = uint64(unsafe.Sizeof(scene.Transform3DGPU{}))  // 128 B
	curveShapeStrideBytes = uint64(unsafe.Sizeof(scene.CurveShapeGPU{}))   // 32 B
	curveSegStrideBytes   = uint64(unsafe.Sizeof(scene.CurveSegGPU{}))     // 32 B
	curveBandStrideBytes  = uint64(unsafe.Sizeof(scene.CurveBandGPU{}))    // 8 B
	curveIdxStrideBytes   = uint64(4)                                      // 4 B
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
	brushes      [maxInFlight]umaBuffer
	gradStops    [maxInFlight]umaBuffer
	xforms3D     [maxInFlight]umaBuffer
	curveShapes  [maxInFlight]umaBuffer
	curveSegs    [maxInFlight]umaBuffer
	curveBands   [maxInFlight]umaBuffer
	curveIndices [maxInFlight]umaBuffer
	zeroBuf      umaBuffer

	slotSynced        [maxInFlight]bool
	slotFullPrim      [maxInFlight]bool
	slotFullLayer     [maxInFlight]bool
	slotClipsDirty    [maxInFlight]bool
	slotFullParam     [maxInFlight]bool
	slotFullBrush     [maxInFlight]bool
	slotStopsDirty    [maxInFlight]bool
	slotXforms3DDirty [maxInFlight]bool
	slotCurvesDirty   [maxInFlight]bool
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
		r.curveShapes[i].writeCombined = true
		r.curveSegs[i].writeCombined = true
		r.curveBands[i].writeCombined = true
		r.curveIndices[i].writeCombined = true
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
		r.curveShapes[i].destroy()
		r.curveSegs[i].destroy()
		r.curveBands[i].destroy()
		r.curveIndices[i].destroy()
	}
	r.zeroBuf.destroy()
}

func (r *umaSlabRing) ensureZeroBuf() id {
	if r.zeroBuf.buf == 0 && r.mtlDev != 0 {
		if r.zeroBuf.ensure(r.mtlDev, 256) && r.zeroBuf.ptr != nil {
			clear(unsafe.Slice((*byte)(r.zeroBuf.ptr), r.zeroBuf.capBytes))
		}
	}
	return r.zeroBuf.buf
}

func (r *umaSlabRing) invalidateSlot(slot int) {
	r.slotSynced[slot] = false
	r.slotFullPrim[slot] = true
	r.slotFullLayer[slot] = true
	r.slotClipsDirty[slot] = true
	r.slotFullParam[slot] = true
	r.slotFullBrush[slot] = true
	r.slotStopsDirty[slot] = true
	r.slotXforms3DDirty[slot] = true
	r.slotCurvesDirty[slot] = true
	r.slotLayerCount[slot] = 0
	r.primDirty[slot] = r.primDirty[slot][:0]
	r.layerDirty[slot] = r.layerDirty[slot][:0]
	r.paramDirty[slot] = r.paramDirty[slot][:0]
	r.brushDirty[slot] = r.brushDirty[slot][:0]
}

func (r *umaSlabRing) invalidateAll() {
	for i := range maxInFlight {
		r.invalidateSlot(i)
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

		if plan.CurvesDirty || !r.slotSynced[i] {
			r.slotCurvesDirty[i] = true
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

	if len(plan.Clips) > 0 {
		clipNeed := uint64(len(plan.Clips)) * clipStrideBytes
		if r.clips[slotIdx].ensure(r.mtlDev, clipNeed) || r.slotClipsDirty[slotIdx] {
			if r.clips[slotIdx].ptr != nil {
				dst := unsafe.Slice((*scene.ClipNodeGPU)(r.clips[slotIdx].ptr), len(plan.Clips))
				copy(dst, plan.Clips)
			}
		}
		r.slotClipsDirty[slotIdx] = false
	}

	flushParamTable(&r.params[slotIdx], r.mtlDev, plan.Params, paramStrideBytes, r.paramDirty[slotIdx], r.slotFullParam[slotIdx])
	r.paramDirty[slotIdx] = r.paramDirty[slotIdx][:0]
	r.slotFullParam[slotIdx] = false

	if len(plan.Brushes) > 0 {
		flushParamTable(&r.brushes[slotIdx], r.mtlDev, plan.Brushes, brushStrideBytes, r.brushDirty[slotIdx], r.slotFullBrush[slotIdx])
		r.brushDirty[slotIdx] = r.brushDirty[slotIdx][:0]
		r.slotFullBrush[slotIdx] = false
	}

	if len(plan.GradientStops) > 0 {
		stopsNeed := uint64(len(plan.GradientStops)) * stopStrideBytes
		if r.gradStops[slotIdx].ensure(r.mtlDev, stopsNeed) || r.slotStopsDirty[slotIdx] {
			if r.gradStops[slotIdx].ptr != nil {
				dst := unsafe.Slice((*scene.GradientStopGPU)(r.gradStops[slotIdx].ptr), len(plan.GradientStops))
				copy(dst, plan.GradientStops)
			}
		}
		r.slotStopsDirty[slotIdx] = false
	}

	if len(plan.Transforms3D) > 0 {
		x3dNeed := uint64(len(plan.Transforms3D)) * xform3DStrideBytes
		if r.xforms3D[slotIdx].ensure(r.mtlDev, x3dNeed) || r.slotXforms3DDirty[slotIdx] {
			if r.xforms3D[slotIdx].ptr != nil {
				dst := unsafe.Slice((*scene.Transform3DGPU)(r.xforms3D[slotIdx].ptr), len(plan.Transforms3D))
				copy(dst, plan.Transforms3D)
			}
		}
		r.slotXforms3DDirty[slotIdx] = false
	}

	if len(plan.CurveShapes) > 0 {
		if r.curveShapes[slotIdx].ensure(r.mtlDev, uint64(len(plan.CurveShapes))*curveShapeStrideBytes) || r.slotCurvesDirty[slotIdx] {
			if r.curveShapes[slotIdx].ptr != nil {
				copy(unsafe.Slice((*scene.CurveShapeGPU)(r.curveShapes[slotIdx].ptr), len(plan.CurveShapes)), plan.CurveShapes)
			}
		}
		if len(plan.CurveSegs) > 0 && (r.curveSegs[slotIdx].ensure(r.mtlDev, uint64(len(plan.CurveSegs))*curveSegStrideBytes) || r.slotCurvesDirty[slotIdx]) {
			if r.curveSegs[slotIdx].ptr != nil {
				copy(unsafe.Slice((*scene.CurveSegGPU)(r.curveSegs[slotIdx].ptr), len(plan.CurveSegs)), plan.CurveSegs)
			}
		}
		if len(plan.CurveBands) > 0 && (r.curveBands[slotIdx].ensure(r.mtlDev, uint64(len(plan.CurveBands))*curveBandStrideBytes) || r.slotCurvesDirty[slotIdx]) {
			if r.curveBands[slotIdx].ptr != nil {
				copy(unsafe.Slice((*scene.CurveBandGPU)(r.curveBands[slotIdx].ptr), len(plan.CurveBands)), plan.CurveBands)
			}
		}
		if len(plan.CurveIndices) > 0 && (r.curveIndices[slotIdx].ensure(r.mtlDev, uint64(len(plan.CurveIndices))*curveIdxStrideBytes) || r.slotCurvesDirty[slotIdx]) {
			if r.curveIndices[slotIdx].ptr != nil {
				copy(unsafe.Slice((*uint32)(r.curveIndices[slotIdx].ptr), len(plan.CurveIndices)), plan.CurveIndices)
			}
		}
		r.slotCurvesDirty[slotIdx] = false
	}

	r.slotSynced[slotIdx] = true
}
