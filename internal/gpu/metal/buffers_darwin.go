//go:build darwin

package metal

import (
	"runtime"
	"unsafe"
)

const (
	maxInFlight, maxTrackedAtlasPages, maxBoundTextures = 3, 8, 48
	defaultStagingBytes, maxIdleStagingBytes            = 64 << 10, 256 << 10
)

type (
	umaBuffer struct {
		buf                     id
		ptr                     unsafe.Pointer
		capBytes                uint64
		volatile, writeCombined bool
	}
	frameUniformsGPU struct {
		ItemCount, SpanCount                                 uint32
		VPW, VPH, Scale                                      float32
		DirtyRectCount, PatchCount, ChunkCount               uint32
		OriginX, OriginY, TargetW, TargetH, DstOffX, DstOffY float32
		BackdropCount, Pad1                                  uint32
	}
	spanDescGPU struct{ FirstItem, ItemCount, ChunkStart, ChunkCount uint32 }
	texMetaGPU  struct {
		TexIdx, UVTexIdx, Flags, Pad uint32
		ROIRect                      [4]float32
	}
	groupOpUniformsGPU struct {
		Rect, AtlasRect, MaskRect, ColorFilter [4]float32
		VPW, VPH, Alpha                        float32
		BlendMode, MaskMode                    uint32
		DstSlot, SrcSlot, MaskSlot             uint32
		ScratchW, ScratchH, EffectPad, Pad0    float32
	}
	blurParamsGPU struct {
		ROIOriginPx, ROISizePx [2]int32
		RadiusPx               float32
		Pad0, Pad1, Pad2       uint32
	}
	frameSlot struct {
		cmd                                                                                                                 id
		items, bounds, xforms, clips, params, glyphInsts, glyphMetrics, curveShapes, curveSegs, curveBands, curveIndices    umaBuffer
		brushes, gradStops, patches, dirtyRects, spans, texSlotMap, texMetas, cullCounts, cullOffsets, visAllIds, visOpqIds umaBuffer
		indArgs                                                                                                             umaBuffer
	}
)

func (b *umaBuffer) ensure(mtlDev id, rs *residencySet, needBytes uint64) bool {
	needBytes = max(needBytes, 64)
	if b.buf != 0 && !b.volatile && b.capBytes >= needBytes {
		return false
	}
	runtime.LockOSThread()
	pool := poolPush()
	defer func() { poolPop(pool); runtime.UnlockOSThread() }()
	realloc := false
	if b.buf != 0 && b.volatile {
		b.volatile = false
		if uint64(msg1(b.buf, selSetPurgeableState, uintptr(mtlPurgeableStateNonVolatile))) == mtlPurgeableStateEmpty {
			rs.releaseTex(b.buf)
			b.buf, b.ptr, b.capBytes, realloc = 0, nil, 0, true
		}
	}
	if b.buf != 0 && b.capBytes >= needBytes {
		return realloc
	}
	newCap, opts := max(b.capBytes*2, needBytes, 4096), mtlResourceStorageModeShared
	if b.writeCombined {
		opts = mtlResourceSharedWriteCombined
	}
	newBuf := msg2(mtlDev, selNewBufferWithLengthOptions, uintptr(newCap), uintptr(opts))
	if newBuf == 0 {
		return false
	}
	rs.releaseTex(b.buf)
	b.buf, b.ptr, b.capBytes, b.volatile = newBuf, msgPtr0(newBuf, selContents), newCap, false
	rs.add(newBuf)
	return true
}
func (b *umaBuffer) destroy(rs *residencySet) {
	rs.releaseTex(b.buf)
	b.buf, b.ptr, b.capBytes, b.volatile = 0, nil, 0, false
}
func uploadSlice[T any](mtlDev id, rs *residencySet, b *umaBuffer, s []T) uint64 {
	if len(s) == 0 {
		b.ensure(mtlDev, rs, 64)
		return 0
	}
	var z T
	bytes := uint64(len(s)) * uint64(unsafe.Sizeof(z))
	if b.ensure(mtlDev, rs, bytes); b.ptr != nil {
		copy(unsafe.Slice((*byte)(b.ptr), bytes), unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), bytes))
	}
	return bytes
}
func (s *frameSlot) allBufs() [23]*umaBuffer {
	return [23]*umaBuffer{&s.items, &s.bounds, &s.xforms, &s.clips, &s.params, &s.glyphInsts, &s.glyphMetrics, &s.curveShapes, &s.curveSegs, &s.curveBands, &s.curveIndices, &s.brushes, &s.gradStops, &s.patches, &s.dirtyRects, &s.spans, &s.texSlotMap, &s.texMetas, &s.cullCounts, &s.cullOffsets, &s.visAllIds, &s.visOpqIds, &s.indArgs}
}
func (s *frameSlot) initWriteCombined() {
	for i, b := range s.allBufs() {
		if i < 18 {
			b.writeCombined = true
		}
	}
}
func (s *frameSlot) ensureAllStatic(mtlDev id, rs *residencySet) {
	for _, b := range s.allBufs() {
		if b.buf == 0 {
			b.ensure(mtlDev, rs, 64)
		}
	}
	if s.texSlotMap.capBytes < 65536*2 {
		s.texSlotMap.ensure(mtlDev, rs, 65536*2)
		if s.texSlotMap.ptr != nil {
			clear(unsafe.Slice((*byte)(s.texSlotMap.ptr), 65536*2))
		}
	}
	if s.texMetas.capBytes < 64*32 {
		s.texMetas.ensure(mtlDev, rs, 64*32)
	}
}
func (s *frameSlot) destroy(rs *residencySet) {
	for _, b := range s.allBufs() {
		b.destroy(rs)
	}
}
