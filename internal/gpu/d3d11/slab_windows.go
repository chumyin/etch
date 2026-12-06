//go:build windows

package d3d11

import (
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
)

const (
	maxTrackedAtlasPages = 64
	slabRingSlots        = 3
	maxTrackedDirtySpans = 64
)

var (
	primStrideBytes    = uint32(unsafe.Sizeof(scene.Primitive{}))       // 64 B
	layerStrideBytes   = uint32(unsafe.Sizeof(scene.LayerGPU{}))        // 64 B
	clipStrideBytes    = uint32(unsafe.Sizeof(scene.ClipNodeGPU{}))     // 64 B
	paramStrideBytes   = uint32(unsafe.Sizeof(scene.ParamEntry{}))      // 32 B
	brushStrideBytes      = uint32(unsafe.Sizeof(scene.BrushGPU{}))        // 64 B
	stopStrideBytes       = uint32(unsafe.Sizeof(scene.GradientStopGPU{})) // 32 B
	xform3DStrideBytes    = uint32(unsafe.Sizeof(scene.Transform3DGPU{}))  // 128 B
	curveShapeStrideBytes = uint32(unsafe.Sizeof(scene.CurveShapeGPU{}))   // 32 B
	curveSegStrideBytes   = uint32(unsafe.Sizeof(scene.CurveSegGPU{}))     // 32 B
	curveBandStrideBytes  = uint32(unsafe.Sizeof(scene.CurveBandGPU{}))    // 8 B
	curveIdxStrideBytes   = uint32(unsafe.Sizeof(uint32(0)))               // 4 B
)

func devHResultErr(dev *Device, op string, hr uintptr) error {
	if IsDeviceRemoved(hr) {
		dev.markLostLocked()
	}
	return hresultErr(op, hr)
}

type dirtySpan struct {
	Start uint32
	Count uint32
}

type immutableIndexBuf struct {
	buf      uintptr
	capElems int
}

func (b *immutableIndexBuf) ensure(dev *Device, needElems int) error {
	if b.buf != 0 && b.capElems >= needElems {
		return nil
	}
	newCap := max(b.capElems*2, needElems, 256)
	comRelease(b.buf)
	b.buf = 0
	b.capElems = 0

	indices := make([]uint32, newCap)
	for i := range indices {
		indices[i] = uint32(i)
	}
	desc := D3D11_BUFFER_DESC{
		ByteWidth: uint32(newCap) * 4,
		Usage:     d3d11UsageImmutable,
		BindFlags: d3d11BindVertexBuffer,
	}
	initData := D3D11_SUBRESOURCE_DATA{
		PSysMem: uintptr(unsafe.Pointer(&indices[0])),
	}
	var buf uintptr
	hr := comCall3(
		dev.d3dDev,
		vtblID3D11DeviceCreateBuffer,
		uintptr(unsafe.Pointer(&desc)),
		uintptr(unsafe.Pointer(&initData)),
		uintptr(unsafe.Pointer(&buf)),
	)
	runtime.KeepAlive(indices)
	if comFailed(hr) || buf == 0 {
		return devHResultErr(dev, "CreateBuffer(PrimIndex)", hr)
	}
	b.buf = buf
	b.capElems = newCap
	return nil
}

func (b *immutableIndexBuf) destroy() {
	comRelease(b.buf)
	b.buf = 0
	b.capElems = 0
}

type dynamicStructuredBuf struct {
	buf      uintptr
	srv      uintptr
	capElems int
	stride   uint32
	mapped   D3D11_MAPPED_SUBRESOURCE
}

func (b *dynamicStructuredBuf) ensure(dev *Device, needElems int) (reallocated bool, err error) {
	if b.buf != 0 && b.capElems >= needElems {
		return false, nil
	}
	newCap := max(b.capElems*2, needElems, 64)
	comRelease(b.srv)
	comRelease(b.buf)
	b.srv = 0
	b.buf = 0
	b.capElems = 0

	desc := D3D11_BUFFER_DESC{
		ByteWidth:           uint32(newCap) * b.stride,
		Usage:               d3d11UsageDynamic,
		BindFlags:           d3d11BindShaderResource,
		CPUAccessFlags:      d3d11CPUAccessWrite,
		MiscFlags:           d3d11ResourceMiscBufferStructured,
		StructureByteStride: b.stride,
	}
	var buf uintptr
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&buf))); comFailed(hr) || buf == 0 {
		return false, devHResultErr(dev, "CreateBuffer(Structured)", hr)
	}

	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        dxgiFormatUnknown,
		ViewDimension: d3d11SRVDimensionBuffer,
		Params:        [4]uint32{0, uint32(newCap), 0, 0},
	}
	var srv uintptr
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, buf, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(buf)
		return false, devHResultErr(dev, "CreateShaderResourceView(Buffer)", hr)
	}

	b.buf = buf
	b.srv = srv
	b.capElems = newCap
	return true, nil
}

func (b *dynamicStructuredBuf) uploadFull(dev *Device, src unsafe.Pointer, elemCount int) error {
	if b.buf == 0 || elemCount <= 0 || src == nil {
		return nil
	}
	b.mapped = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(dev.d3dCtx, vtblID3D11DeviceContextMap, b.buf, 0, d3d11MapWriteDiscard, 0, uintptr(unsafe.Pointer(&b.mapped))); comFailed(hr) {
		return devHResultErr(dev, "Map(StructuredBuffer/Discard)", hr)
	}
	if b.mapped.PData != 0 {
		nBytes := elemCount * int(b.stride)
		copy(unsafe.Slice((*byte)(nativePtr(b.mapped.PData)), nBytes), unsafe.Slice((*byte)(src), nBytes))
	}
	comCall2(dev.d3dCtx, vtblID3D11DeviceContextUnmap, b.buf, 0)
	return nil
}

func (b *dynamicStructuredBuf) uploadNoOverwrite(dev *Device, src unsafe.Pointer, elemCount int, spans []dirtySpan) error {
	if b.buf == 0 || elemCount <= 0 || src == nil || len(spans) == 0 {
		return nil
	}
	b.mapped = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(dev.d3dCtx, vtblID3D11DeviceContextMap, b.buf, 0, d3d11MapWriteNoOverwrite, 0, uintptr(unsafe.Pointer(&b.mapped))); comFailed(hr) {
		return devHResultErr(dev, "Map(StructuredBuffer/NoOverwrite)", hr)
	}
	if b.mapped.PData != 0 {
		stride := int(b.stride)
		totalBytes := elemCount * stride
		dstBytes := unsafe.Slice((*byte)(nativePtr(b.mapped.PData)), totalBytes)
		srcBytes := unsafe.Slice((*byte)(src), totalBytes)
		for _, sp := range spans {
			start := int(sp.Start)
			end := start + int(sp.Count)
			if start >= 0 && start < end && end <= elemCount {
				copy(dstBytes[start*stride:end*stride], srcBytes[start*stride:end*stride])
			}
		}
	}
	comCall2(dev.d3dCtx, vtblID3D11DeviceContextUnmap, b.buf, 0)
	return nil
}

func (b *dynamicStructuredBuf) destroy() {
	comRelease(b.srv)
	comRelease(b.buf)
	b.srv = 0
	b.buf = 0
	b.capElems = 0
}

type dynamicConstBuf struct {
	buf       uintptr
	byteWidth uint32
	mapped    D3D11_MAPPED_SUBRESOURCE
}

func (c *dynamicConstBuf) ensure(dev *Device, byteWidth uint32) error {
	if c.buf != 0 && c.byteWidth >= byteWidth {
		return nil
	}
	comRelease(c.buf)
	c.buf = 0
	c.byteWidth = 0

	aligned := (byteWidth + 15) &^ 15
	desc := D3D11_BUFFER_DESC{
		ByteWidth:      aligned,
		Usage:          d3d11UsageDynamic,
		BindFlags:      d3d11BindConstantBuffer,
		CPUAccessFlags: d3d11CPUAccessWrite,
	}
	var buf uintptr
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&buf))); comFailed(hr) || buf == 0 {
		return devHResultErr(dev, "CreateBuffer(ConstantBuffer)", hr)
	}
	c.buf = buf
	c.byteWidth = aligned
	return nil
}

func (c *dynamicConstBuf) update(dev *Device, src unsafe.Pointer, byteWidth uint32) error {
	if c.buf == 0 || src == nil || byteWidth == 0 {
		return nil
	}
	c.mapped = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(dev.d3dCtx, vtblID3D11DeviceContextMap, c.buf, 0, d3d11MapWriteDiscard, 0, uintptr(unsafe.Pointer(&c.mapped))); comFailed(hr) {
		return devHResultErr(dev, "Map(ConstantBuffer)", hr)
	}
	if c.mapped.PData != 0 {
		copy(unsafe.Slice((*byte)(nativePtr(c.mapped.PData)), byteWidth), unsafe.Slice((*byte)(src), byteWidth))
	}
	comCall2(dev.d3dCtx, vtblID3D11DeviceContextUnmap, c.buf, 0)
	return nil
}

func (c *dynamicConstBuf) destroy() {
	comRelease(c.buf)
	c.buf = 0
	c.byteWidth = 0
}

type slabStore struct {
	dev        *Device
	ringCount  int
	activeSlot int

	prims     [slabRingSlots]dynamicStructuredBuf
	layers    [slabRingSlots]dynamicStructuredBuf
	clips     [slabRingSlots]dynamicStructuredBuf
	params    [slabRingSlots]dynamicStructuredBuf
	brushes      [slabRingSlots]dynamicStructuredBuf
	gradStops    [slabRingSlots]dynamicStructuredBuf
	xforms3D     [slabRingSlots]dynamicStructuredBuf
	curveShapes  [slabRingSlots]dynamicStructuredBuf
	curveSegs    [slabRingSlots]dynamicStructuredBuf
	curveBands   [slabRingSlots]dynamicStructuredBuf
	curveIndices [slabRingSlots]dynamicStructuredBuf
	primIdx      immutableIndexBuf

	frameCB      dynamicConstBuf
	blurCB       dynamicConstBuf
	customPassCB dynamicConstBuf

	slotSynced        [slabRingSlots]bool
	slotFullPrim      [slabRingSlots]bool
	slotFullLayer     [slabRingSlots]bool
	slotClipsDirty    [slabRingSlots]bool
	slotFullParam     [slabRingSlots]bool
	slotFullBrush     [slabRingSlots]bool
	slotStopsDirty    [slabRingSlots]bool
	slotXforms3DDirty [slabRingSlots]bool
	slotCurvesDirty   [slabRingSlots]bool
	primDirtyScratch  [slabRingSlots][maxTrackedDirtySpans]dirtySpan
	primDirty         [slabRingSlots][]dirtySpan
	layerDirtyBuf     [slabRingSlots][maxTrackedDirtySpans]dirtySpan
	layerDirty        [slabRingSlots][]dirtySpan
	paramDirtyBuf     [slabRingSlots][maxTrackedDirtySpans]dirtySpan
	paramDirty        [slabRingSlots][]dirtySpan
	brushDirtyBuf     [slabRingSlots][maxTrackedDirtySpans]dirtySpan
	brushDirty        [slabRingSlots][]dirtySpan
	prevLayerCount    int
}

func newSlabStore(dev *Device) (slabStore, error) {
	ringCount := 1
	if dev.hasMapNoOverwriteSRV {
		ringCount = slabRingSlots
	}
	s := slabStore{
		dev:       dev,
		ringCount: ringCount,
	}
	for i := range slabRingSlots {
		s.prims[i].stride = primStrideBytes
		s.layers[i].stride = layerStrideBytes
		s.clips[i].stride = clipStrideBytes
		s.params[i].stride = paramStrideBytes
		s.brushes[i].stride = brushStrideBytes
		s.gradStops[i].stride = stopStrideBytes
		s.xforms3D[i].stride = xform3DStrideBytes
		s.curveShapes[i].stride = curveShapeStrideBytes
		s.curveSegs[i].stride = curveSegStrideBytes
		s.curveBands[i].stride = curveBandStrideBytes
		s.curveIndices[i].stride = curveIdxStrideBytes
		s.primDirty[i] = s.primDirtyScratch[i][:0]
		s.layerDirty[i] = s.layerDirtyBuf[i][:0]
		s.paramDirty[i] = s.paramDirtyBuf[i][:0]
		s.brushDirty[i] = s.brushDirtyBuf[i][:0]
	}
	if err := s.frameCB.ensure(dev, uint32(unsafe.Sizeof(FrameUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	if err := s.blurCB.ensure(dev, uint32(unsafe.Sizeof(BlurUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	if err := s.customPassCB.ensure(dev, uint32(unsafe.Sizeof(CustomPassUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	return s, nil
}

func (s *slabStore) invalidateAll() {
	for i := range slabRingSlots {
		s.slotSynced[i] = false
		s.slotFullPrim[i] = true
		s.slotFullLayer[i] = true
		s.slotClipsDirty[i] = true
		s.slotFullParam[i] = true
		s.slotFullBrush[i] = true
		s.slotStopsDirty[i] = true
		s.slotXforms3DDirty[i] = true
		s.slotCurvesDirty[i] = true
		s.primDirty[i] = s.primDirty[i][:0]
		s.layerDirty[i] = s.layerDirty[i][:0]
		s.paramDirty[i] = s.paramDirty[i][:0]
		s.brushDirty[i] = s.brushDirty[i][:0]
	}
	s.prevLayerCount = 0
}

func trimStructuredRing(ring *[slabRingSlots]dynamicStructuredBuf) uint64 {
	var freed uint64
	for i := range ring {
		if ring[i].buf != 0 {
			freed += uint64(ring[i].capElems) * uint64(ring[i].stride)
		}
		ring[i].destroy()
	}
	return freed
}

func (s *slabStore) trimBytes() uint64 {
	freed := trimStructuredRing(&s.prims) +
		trimStructuredRing(&s.layers) +
		trimStructuredRing(&s.clips) +
		trimStructuredRing(&s.params) +
		trimStructuredRing(&s.brushes) +
		trimStructuredRing(&s.gradStops) +
		trimStructuredRing(&s.xforms3D) +
		trimStructuredRing(&s.curveShapes) +
		trimStructuredRing(&s.curveSegs) +
		trimStructuredRing(&s.curveBands) +
		trimStructuredRing(&s.curveIndices)
	if s.primIdx.buf != 0 {
		freed += uint64(s.primIdx.capElems) * 4
	}
	s.primIdx.destroy()
	s.invalidateAll()
	return freed
}

func (s *slabStore) trim() {
	_ = s.trimBytes()
}

func queueDirtySpans[R interface{ ~struct{ Start, Count uint32 } }](
	dst *[]dirtySpan,
	full *bool,
	src []R,
) {
	if *full || len(src) == 0 {
		return
	}
	if len(*dst)+len(src) > maxTrackedDirtySpans {
		*full = true
		*dst = (*dst)[:0]
		return
	}
	for _, r := range src {
		v := struct{ Start, Count uint32 }(r)
		*dst = append(*dst, dirtySpan{Start: v.Start, Count: v.Count})
	}
}

func syncDirtyStructured[T any](
	dev *Device,
	ringCount int,
	buf *dynamicStructuredBuf,
	elems []T,
	full *bool,
	dirty *[]dirtySpan,
) error {
	reallocated, err := buf.ensure(dev, len(elems))
	if err != nil {
		return err
	}
	var src unsafe.Pointer
	if len(elems) > 0 {
		src = unsafe.Pointer(&elems[0])
	}
	if reallocated || *full || (ringCount == 1 && len(*dirty) > 0) {
		if err := buf.uploadFull(dev, src, len(elems)); err != nil {
			return err
		}
	} else if len(*dirty) > 0 {
		if err := buf.uploadNoOverwrite(dev, src, len(elems), *dirty); err != nil {
			return err
		}
	}
	*dirty = (*dirty)[:0]
	*full = false
	return nil
}

func syncFullStructured[T any](
	dev *Device,
	buf *dynamicStructuredBuf,
	elems []T,
	dirty *bool,
) error {
	reallocated, err := buf.ensure(dev, len(elems))
	if err != nil {
		return err
	}
	if reallocated || *dirty {
		var src unsafe.Pointer
		if len(elems) > 0 {
			src = unsafe.Pointer(&elems[0])
		}
		if err := buf.uploadFull(dev, src, len(elems)); err != nil {
			return err
		}
	}
	*dirty = false
	return nil
}

func (s *slabStore) sync(plan *scene.FramePlan, frame uint64) error {
	if plan == nil {
		return nil
	}
	slot := int(frame % uint64(s.ringCount))
	s.activeSlot = slot

	if err := s.primIdx.ensure(s.dev, len(plan.Primitives)); err != nil {
		return err
	}

	layerLenChanged := len(plan.Layers) != s.prevLayerCount
	s.prevLayerCount = len(plan.Layers)

	for i := range s.ringCount {
		if plan.SlabReallocated || !s.slotSynced[i] {
			s.slotFullPrim[i] = true
			s.primDirty[i] = s.primDirty[i][:0]
		} else {
			queueDirtySpans(&s.primDirty[i], &s.slotFullPrim[i], plan.SlabDirty)
		}

		if !s.slotSynced[i] || layerLenChanged || (plan.LayersDirty && len(plan.LayerDirty) == 0) {
			s.slotFullLayer[i] = true
			s.layerDirty[i] = s.layerDirty[i][:0]
		} else {
			queueDirtySpans(&s.layerDirty[i], &s.slotFullLayer[i], plan.LayerDirty)
		}

		if plan.ClipsDirty || !s.slotSynced[i] {
			s.slotClipsDirty[i] = true
		}

		if !s.slotSynced[i] {
			s.slotFullParam[i] = true
			s.paramDirty[i] = s.paramDirty[i][:0]
		} else {
			queueDirtySpans(&s.paramDirty[i], &s.slotFullParam[i], plan.ParamDirty)
		}

		if !s.slotSynced[i] {
			s.slotFullBrush[i] = true
			s.brushDirty[i] = s.brushDirty[i][:0]
		} else {
			queueDirtySpans(&s.brushDirty[i], &s.slotFullBrush[i], plan.BrushDirty)
		}

		if plan.StopsDirty || !s.slotSynced[i] {
			s.slotStopsDirty[i] = true
		}

		if plan.Transforms3DDirty || !s.slotSynced[i] {
			s.slotXforms3DDirty[i] = true
		}

		if plan.CurvesDirty || !s.slotSynced[i] {
			s.slotCurvesDirty[i] = true
		}
	}

	if err := syncDirtyStructured(s.dev, s.ringCount, &s.prims[slot], plan.Primitives, &s.slotFullPrim[slot], &s.primDirty[slot]); err != nil {
		return err
	}
	if err := syncDirtyStructured(s.dev, s.ringCount, &s.layers[slot], plan.Layers, &s.slotFullLayer[slot], &s.layerDirty[slot]); err != nil {
		return err
	}
	if err := syncFullStructured(s.dev, &s.clips[slot], plan.Clips, &s.slotClipsDirty[slot]); err != nil {
		return err
	}
	if err := syncDirtyStructured(s.dev, s.ringCount, &s.params[slot], plan.Params, &s.slotFullParam[slot], &s.paramDirty[slot]); err != nil {
		return err
	}
	if err := syncDirtyStructured(s.dev, s.ringCount, &s.brushes[slot], plan.Brushes, &s.slotFullBrush[slot], &s.brushDirty[slot]); err != nil {
		return err
	}
	if err := syncFullStructured(s.dev, &s.gradStops[slot], plan.GradientStops, &s.slotStopsDirty[slot]); err != nil {
		return err
	}
	if err := syncFullStructured(s.dev, &s.xforms3D[slot], plan.Transforms3D, &s.slotXforms3DDirty[slot]); err != nil {
		return err
	}
	if len(plan.CurveShapes) > 0 {
		dirty := s.slotCurvesDirty[slot]
		d1, d2, d3, d4 := dirty, dirty, dirty, dirty
		if err := syncFullStructured(s.dev, &s.curveShapes[slot], plan.CurveShapes, &d1); err != nil {
			return err
		}
		if err := syncFullStructured(s.dev, &s.curveSegs[slot], plan.CurveSegs, &d2); err != nil {
			return err
		}
		if err := syncFullStructured(s.dev, &s.curveBands[slot], plan.CurveBands, &d3); err != nil {
			return err
		}
		if err := syncFullStructured(s.dev, &s.curveIndices[slot], plan.CurveIndices, &d4); err != nil {
			return err
		}
		s.slotCurvesDirty[slot] = false
	}

	s.slotSynced[slot] = true
	return nil
}

func (s *slabStore) activePrimsSRV() uintptr        { return s.prims[s.activeSlot].srv }
func (s *slabStore) activeLayersSRV() uintptr       { return s.layers[s.activeSlot].srv }
func (s *slabStore) activeClipsSRV() uintptr        { return s.clips[s.activeSlot].srv }
func (s *slabStore) activeParamsSRV() uintptr       { return s.params[s.activeSlot].srv }
func (s *slabStore) activeBrushesSRV() uintptr      { return s.brushes[s.activeSlot].srv }
func (s *slabStore) activeGradStopsSRV() uintptr    { return s.gradStops[s.activeSlot].srv }
func (s *slabStore) activeXforms3DSRV() uintptr     { return s.xforms3D[s.activeSlot].srv }
func (s *slabStore) activeCurveShapesSRV() uintptr  { return s.curveShapes[s.activeSlot].srv }
func (s *slabStore) activeCurveSegsSRV() uintptr    { return s.curveSegs[s.activeSlot].srv }
func (s *slabStore) activeCurveBandsSRV() uintptr   { return s.curveBands[s.activeSlot].srv }
func (s *slabStore) activeCurveIndicesSRV() uintptr { return s.curveIndices[s.activeSlot].srv }
func (s *slabStore) primIdxBuf() uintptr            { return s.primIdx.buf }

func (s *slabStore) destroy() {
	s.trim()
	s.frameCB.destroy()
	s.blurCB.destroy()
	s.customPassCB.destroy()
}
