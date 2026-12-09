//go:build windows && (amd64 || arm64)

package d3d12

import (
	"sync"
	"unsafe"
)

var (
	fenceEvMu   sync.Mutex
	fenceEvPool []uintptr
)

func waitFence(fence uintptr, val uint64) {
	if fence == 0 || val == 0 {
		return
	}
	if uint64(com1(fence, slotFenceGetCompletedValue)) >= val {
		return
	}
	fenceEvMu.Lock()
	var ev uintptr
	if n := len(fenceEvPool); n > 0 {
		ev = fenceEvPool[n-1]
		fenceEvPool = fenceEvPool[:n-1]
	}
	fenceEvMu.Unlock()
	if ev == 0 && procCreateEventW != nil {
		ev, _, _ = procCreateEventW.Call(0, 0, 0, 0)
	}
	if ev == 0 {
		for uint64(com1(fence, slotFenceGetCompletedValue)) < val {
		}
		return
	}
	if !failed(com3(fence, slotFenceSetEventCompletion, uintptr(val), ev)) {
		procWaitForSingleObject.Call(ev, infiniteWait)
	}
	fenceEvMu.Lock()
	if len(fenceEvPool) < 8 {
		fenceEvPool = append(fenceEvPool, ev)
		ev = 0
	}
	fenceEvMu.Unlock()
	if ev != 0 {
		procCloseHandle.Call(ev)
	}
}

func createBufferResource(dev uintptr, heapType, resFlags, initState uint32, sizeBytes uint64) (uintptr, unsafe.Pointer, error) {
	sizeBytes = max((sizeBytes+255)&^255, 256)
	hp := d3d12HeapProperties{Type: heapType}
	desc := d3d12ResourceDesc{
		Dimension: d3d12ResDimBuffer, Width: sizeBytes, Height: 1,
		DepthOrArraySize: 1, MipLevels: 1, SampleCount: 1,
		Layout: d3d12TexLayoutRowMajor, Flags: resFlags,
	}
	var res uintptr
	hr := com8(dev, slotDevCreateCommittedResource,
		uintptr(unsafe.Pointer(&hp)), d3d12HeapFlagNone,
		uintptr(unsafe.Pointer(&desc)), uintptr(initState), 0,
		uintptr(unsafe.Pointer(&iidID3D12Resource)), uintptr(unsafe.Pointer(&res)),
	)
	if failed(hr) || res == 0 {
		return 0, nil, hrErr("CreateCommittedResource(buffer)", hr)
	}
	var ptr unsafe.Pointer
	if heapType == d3d12HeapTypeUpload || heapType == d3d12HeapTypeReadback {
		if hr := com4(res, slotResMap, 0, 0, uintptr(unsafe.Pointer(&ptr))); failed(hr) {
			releaseCOM(res)
			return 0, nil, hrErr("ID3D12Resource::Map", hr)
		}
	}
	return res, ptr, nil
}

type gpuBuf struct {
	res, stg       uintptr
	ptr            unsafe.Pointer
	capBytes       uint64
	stride         uint32
	elemCount      uint32
	pendingCopyLen uint64
	patchedIdxs    []uint32
	needDefault    bool
	isUAV          bool
	curState       uint32
}

func (b *gpuBuf) ensure(dev uintptr, needBytes uint64, stride uint32) bool {
	needBytes = max(needBytes, 256)
	b.stride = max(stride, 4)
	if b.res != 0 && b.capBytes >= needBytes {
		return false
	}
	b.destroy()
	newCap := max(b.capBytes*2, needBytes, 4096)
	flags := uint32(d3d12ResFlagNone)
	if b.isUAV {
		flags = d3d12ResFlagAllowUnorderedAccess
	}
	if b.needDefault {
		res, _, err := createBufferResource(dev, d3d12HeapTypeDefault, flags, d3d12ResStateCommon, newCap)
		if err != nil {
			return false
		}
		stg, ptr, err := createBufferResource(dev, d3d12HeapTypeUpload, d3d12ResFlagNone, d3d12ResStateGenericRead, newCap)
		if err != nil {
			releaseCOM(res)
			return false
		}
		b.res, b.stg, b.ptr, b.capBytes, b.curState = res, stg, ptr, newCap, d3d12ResStateCommon
	} else {
		res, ptr, err := createBufferResource(dev, d3d12HeapTypeUpload, d3d12ResFlagNone, d3d12ResStateGenericRead, newCap)
		if err != nil {
			return false
		}
		b.res, b.stg, b.ptr, b.capBytes, b.curState = res, 0, ptr, newCap, d3d12ResStateGenericRead
	}
	return true
}

func (b *gpuBuf) destroy() {
	releaseCOM(b.stg)
	releaseCOM(b.res)
	b.res, b.stg, b.ptr, b.capBytes, b.pendingCopyLen = 0, 0, nil, 0, 0
}

func uploadSlice[T any](dev uintptr, b *gpuBuf, stride uint32, s []T) uint64 {
	b.patchedIdxs = b.patchedIdxs[:0]
	if len(s) == 0 {
		b.ensure(dev, 256, stride)
		b.elemCount = 1
		b.pendingCopyLen = 0
		return 0
	}
	var z T
	sz := uint64(unsafe.Sizeof(z))
	bytes := uint64(len(s)) * sz
	b.ensure(dev, bytes, stride)
	b.elemCount = uint32(len(s))
	if b.ptr != nil {
		copy(unsafe.Slice((*byte)(b.ptr), bytes), unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), bytes))
		if b.needDefault {
			b.pendingCopyLen = bytes
		}
	}
	return bytes
}

func patchSlice[T any](b *gpuBuf, s []T, indices []uint32) uint64 {
	if len(indices) == 0 || len(s) == 0 || b.ptr == nil {
		return 0
	}
	var z T
	sz := uint64(unsafe.Sizeof(z))
	dst := unsafe.Slice((*T)(b.ptr), len(s))
	var uploaded uint64
	for _, idx := range indices {
		if i := int(idx); i < len(s) {
			dst[i] = s[i]
			uploaded += sz
			if b.needDefault {
				b.patchedIdxs = append(b.patchedIdxs, idx)
			}
		}
	}
	return uploaded
}

type cbvRing struct {
	res      uintptr
	ptr      unsafe.Pointer
	gpuVA    uint64
	capBytes uint64
	off      uint64
}

func (r *cbvRing) reset(dev uintptr) {
	if r.res == 0 {
		res, ptr, err := createBufferResource(dev, d3d12HeapTypeUpload, d3d12ResFlagNone, d3d12ResStateGenericRead, 64<<10)
		if err == nil {
			r.res, r.ptr, r.capBytes = res, ptr, 64<<10
			r.gpuVA = uint64(com1(res, slotResGetGPUVirtualAddr))
		}
	}
	r.off = 0
}

func (r *cbvRing) allocWrite(dev uintptr, src unsafe.Pointer, sz uintptr) uint64 {
	aligned := uint64((sz + cbvAlignBytes - 1) &^ (cbvAlignBytes - 1))
	if r.res == 0 || r.off+aligned > r.capBytes {
		return r.gpuVA
	}
	copy(unsafe.Slice((*byte)(unsafe.Add(r.ptr, r.off)), sz), unsafe.Slice((*byte)(src), sz))
	va := r.gpuVA + r.off
	r.off += aligned
	return va
}

func (r *cbvRing) destroy() {
	releaseCOM(r.res)
	r.res, r.ptr, r.gpuVA, r.capBytes, r.off = 0, nil, 0, 0, 0
}

type frameSlot struct {
	alloc    uintptr
	fenceVal uint64
	uploadedEpoch, uploadedFrameSeq uint64
	uploadedItems, uploadedBounds, uploadedGlyphs, uploadedGMetrics, uploadedCurves, uploadedBrushes, uploadedStops int
	cbv      cbvRing

	items, bounds, xforms, clips, params, glyphInsts, glyphMetrics gpuBuf
	curveShapes, curveSegs, curveBands, curveIndices               gpuBuf
	brushes, gradStops, patches, dirtyRects, spans, chunks         gpuBuf
	texSlotMap, texMetas, texTable                                 gpuBuf
	cullCounts, cullOffsets, visAllIds, visOpqIds, indArgs         gpuBuf
}

func (s *frameSlot) allBufs() [25]*gpuBuf {
	return [25]*gpuBuf{
		&s.items, &s.bounds, &s.xforms, &s.clips, &s.params, &s.glyphInsts, &s.glyphMetrics,
		&s.curveShapes, &s.curveSegs, &s.curveBands, &s.curveIndices,
		&s.brushes, &s.gradStops, &s.patches, &s.dirtyRects, &s.spans, &s.chunks,
		&s.texSlotMap, &s.texMetas, &s.texTable,
		&s.cullCounts, &s.cullOffsets, &s.visAllIds, &s.visOpqIds, &s.indArgs,
	}
}

func (s *frameSlot) init(dev uintptr, isUMA bool) error {
	if hr := com4(dev, slotDevCreateCommandAllocator, d3d12CmdListTypeDirect, uintptr(unsafe.Pointer(&iidID3D12CommandAllocator)), uintptr(unsafe.Pointer(&s.alloc))); failed(hr) {
		return hrErr("CreateCommandAllocator", hr)
	}
	s.items.isUAV = true
	s.bounds.isUAV = true
	s.cullCounts.isUAV = true
	s.cullOffsets.isUAV = true
	s.visAllIds.isUAV = true
	s.visOpqIds.isUAV = true
	s.indArgs.isUAV = true
	for i, b := range s.allBufs() {
		if i >= 20 { // GPU-written pools live in DEFAULT VRAM
			b.needDefault = true
		} else if !isUMA && (i == 0 || i == 1) { // items & bounds are GPU-patched on discrete GPUs
			b.needDefault = true
		}
	}
	return nil
}

func (s *frameSlot) ensureAllStatic(dev uintptr) {
	strides := [25]uint32{
		64, 32, 112, 48, 32, 8, 32,
		32, 32, 8, 4,
		64, 32, 96, 16, 16, 16,
		4, 32, 4,
		4, 4, 4, 4, uint32(unsafe.Sizeof(indirectCmdArgsGPU{})),
	}
	for i, b := range s.allBufs() {
		if b.res == 0 {
			b.ensure(dev, 256, strides[i])
			b.elemCount = 1
		}
	}
	if s.texSlotMap.capBytes < 65536*2 {
		s.texSlotMap.ensure(dev, 65536*2, 4)
		if s.texSlotMap.ptr != nil {
			clear(unsafe.Slice((*byte)(s.texSlotMap.ptr), 65536*2))
		}
	}
	if s.texMetas.capBytes < 64*32 {
		s.texMetas.ensure(dev, 64*32, 32)
	}
	if s.texTable.capBytes < 64*4 {
		s.texTable.ensure(dev, 64*4, 4)
	}
}

func (s *frameSlot) writeDescriptors(dev uintptr, heapCPU uint64, inc uint32, slotIdx int) {
	base := uint32(slotIdx * heapOffCountPerSlot)
	srvBuf := func(off int, b *gpuBuf) {
		if b.res == 0 {
			return
		}
		cnt := max(b.elemCount, 1)
		if uint64(cnt)*uint64(b.stride) > b.capBytes {
			cnt = max(uint32(b.capBytes/uint64(b.stride)), 1)
		}
		desc := d3d12SRVDesc{
			ViewDimension:           d3d12SRVDimBuffer,
			Shader4ComponentMapping: d3d12DefaultCompMap4,
		}
		desc.Data[1] = uint64(cnt) | (uint64(b.stride) << 32)
		h := uintptr(heapCPU + uint64(base+uint32(off))*uint64(inc))
		com4(dev, slotDevCreateShaderResourceView, b.res, uintptr(unsafe.Pointer(&desc)), h)
	}
	uavBuf := func(off int, b *gpuBuf) {
		if b.res == 0 {
			return
		}
		cnt := max(uint32(b.capBytes/uint64(b.stride)), 1)
		desc := d3d12UAVDesc{ViewDimension: d3d12UAVDimBuffer}
		desc.Data[1] = uint64(cnt) | (uint64(b.stride) << 32)
		h := uintptr(heapCPU + uint64(base+uint32(off))*uint64(inc))
		com5(dev, slotDevCreateUnorderedAccessView, b.res, 0, uintptr(unsafe.Pointer(&desc)), h)
	}
	srvBuf(heapOffItemsSRV, &s.items)
	srvBuf(heapOffBoundsSRV, &s.bounds)
	srvBuf(heapOffXformsSRV, &s.xforms)
	srvBuf(heapOffClipsSRV, &s.clips)
	srvBuf(heapOffParamsSRV, &s.params)
	srvBuf(heapOffGlyphInstsSRV, &s.glyphInsts)
	srvBuf(heapOffGlyphMetricsSRV, &s.glyphMetrics)
	srvBuf(heapOffCurveShapesSRV, &s.curveShapes)
	srvBuf(heapOffCurveSegsSRV, &s.curveSegs)
	srvBuf(heapOffCurveBandsSRV, &s.curveBands)
	srvBuf(heapOffCurveIndicesSRV, &s.curveIndices)
	srvBuf(heapOffBrushesSRV, &s.brushes)
	srvBuf(heapOffGradStopsSRV, &s.gradStops)
	srvBuf(heapOffTexSlotMapSRV, &s.texSlotMap)
	srvBuf(heapOffTexMetasSRV, &s.texMetas)
	srvBuf(heapOffTexTableSRV, &s.texTable)
	srvBuf(heapOffVisAllSRV, &s.visAllIds)
	srvBuf(heapOffVisOpqSRV, &s.visOpqIds)
	srvBuf(heapOffDirtyRectsSRV, &s.dirtyRects)
	srvBuf(heapOffSpansSRV, &s.spans)
	srvBuf(heapOffChunksSRV, &s.chunks)
	srvBuf(heapOffPatchesSRV, &s.patches)

	uavBuf(heapOffCullCountsUAV, &s.cullCounts)
	uavBuf(heapOffCullOffsetsUAV, &s.cullOffsets)
	uavBuf(heapOffVisAllUAV, &s.visAllIds)
	uavBuf(heapOffVisOpqUAV, &s.visOpqIds)
	uavBuf(heapOffIndArgsUAV, &s.indArgs)
	uavBuf(heapOffItemsUAV, &s.items)
	uavBuf(heapOffBoundsUAV, &s.bounds)
}

func (s *frameSlot) destroy() {
	for _, b := range s.allBufs() {
		b.destroy()
	}
	s.cbv.destroy()
	releaseCOM(s.alloc)
	s.alloc = 0
}

type descPool struct {
	heap                 uintptr
	cpuStart, gpuStart   uint64
	inc                  uint32
	cap, staticNext, dyn uint32
}

func newDescPool(dev uintptr, heapType, count uint32, shaderVis bool) (*descPool, error) {
	flags := uint32(d3d12DescHeapFlagNone)
	if shaderVis {
		flags = d3d12DescHeapFlagShaderVis
	}
	desc := d3d12DescriptorHeapDesc{Type: heapType, NumDescriptors: count, Flags: flags}
	var heap uintptr
	if hr := com4(dev, slotDevCreateDescriptorHeap, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&iidID3D12DescriptorHeap)), uintptr(unsafe.Pointer(&heap))); failed(hr) || heap == 0 {
		return nil, hrErr("CreateDescriptorHeap", hr)
	}
	inc := uint32(com2(dev, slotDevGetDescHandleIncrementSize, uintptr(heapType)))
	cpuStart := comGetCPUOrGPUHandle(heap, slotHeapGetCPUStart)
	var gpuStart uint64
	if shaderVis {
		gpuStart = comGetCPUOrGPUHandle(heap, slotHeapGetGPUStart)
	}
	return &descPool{heap: heap, cpuStart: cpuStart, gpuStart: gpuStart, inc: inc, cap: count, staticNext: 128, dyn: 1024}, nil
}

func (p *descPool) cpuAt(idx uint32) uintptr {
	return uintptr(p.cpuStart + uint64(idx)*uint64(p.inc))
}
func (p *descPool) gpuAt(idx uint32) uint64 {
	return p.gpuStart + uint64(idx)*uint64(p.inc)
}
func (p *descPool) allocStatic() uint32 {
	if p.staticNext >= 1024 {
		p.staticNext = 128
	}
	idx := p.staticNext
	p.staticNext++
	return idx
}
func (p *descPool) resetDyn() { p.dyn = 1024 }
func (p *descPool) allocDyn(n uint32) uint32 {
	if p.dyn+n > p.cap {
		p.dyn = 1024
	}
	idx := p.dyn
	p.dyn += n
	return idx
}
func (p *descPool) destroy() {
	releaseCOM(p.heap)
	p.heap = 0
}
