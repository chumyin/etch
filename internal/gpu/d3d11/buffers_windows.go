//go:build windows

package d3d11

import (
	"image"
	"runtime"
	"unsafe"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/scene"
)

const (
	maxTrackedAtlasPages = 64
	slabRingSlots        = 3
	maxTrackedDirtySpans = 64
)

var (
	primStrideBytes  = uint32(unsafe.Sizeof(scene.Primitive{}))  // 64 B
	layerStrideBytes = uint32(unsafe.Sizeof(scene.LayerGPU{}))   // 64 B
	paramStrideBytes = uint32(unsafe.Sizeof(scene.ParamEntry{})) // 32 B
)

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
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return hresultErr("CreateBuffer(PrimIndex)", hr)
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
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return false, hresultErr("CreateBuffer(Structured)", hr)
	}

	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        dxgiFormatUnknown,
		ViewDimension: d3d11SRVDimensionBuffer,
		Params:        [4]uint32{0, uint32(newCap), 0, 0},
	}
	var srv uintptr
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, buf, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(buf)
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return false, hresultErr("CreateShaderResourceView(Buffer)", hr)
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
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return hresultErr("Map(StructuredBuffer/Discard)", hr)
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
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return hresultErr("Map(StructuredBuffer/NoOverwrite)", hr)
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
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return hresultErr("CreateBuffer(ConstantBuffer)", hr)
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
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return hresultErr("Map(ConstantBuffer)", hr)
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

	prims   [slabRingSlots]dynamicStructuredBuf
	layers  [slabRingSlots]dynamicStructuredBuf
	params  [slabRingSlots]dynamicStructuredBuf
	primIdx immutableIndexBuf

	frameCB dynamicConstBuf
	blurCB  dynamicConstBuf

	slotSynced       [slabRingSlots]bool
	slotFullPrim     [slabRingSlots]bool
	slotFullParam    [slabRingSlots]bool
	slotLayersDirty  [slabRingSlots]bool
	primDirtyScratch [slabRingSlots][maxTrackedDirtySpans]dirtySpan
	primDirty        [slabRingSlots][]dirtySpan
	paramDirtyBuf    [slabRingSlots][maxTrackedDirtySpans]dirtySpan
	paramDirty       [slabRingSlots][]dirtySpan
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
		s.params[i].stride = paramStrideBytes
		s.primDirty[i] = s.primDirtyScratch[i][:0]
		s.paramDirty[i] = s.paramDirtyBuf[i][:0]
	}
	if err := s.frameCB.ensure(dev, uint32(unsafe.Sizeof(FrameUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	if err := s.blurCB.ensure(dev, uint32(unsafe.Sizeof(BlurUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	return s, nil
}

func (s *slabStore) invalidateAll() {
	for i := range slabRingSlots {
		s.slotSynced[i] = false
		s.slotFullPrim[i] = true
		s.slotFullParam[i] = true
		s.slotLayersDirty[i] = true
		s.primDirty[i] = s.primDirty[i][:0]
		s.paramDirty[i] = s.paramDirty[i][:0]
	}
}

func (s *slabStore) trim() {
	for i := range slabRingSlots {
		s.prims[i].destroy()
		s.layers[i].destroy()
		s.params[i].destroy()
	}
	s.primIdx.destroy()
	s.invalidateAll()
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

func (s *slabStore) syncStructured(
	buf *dynamicStructuredBuf,
	elemCount int,
	src unsafe.Pointer,
	full *bool,
	dirty *[]dirtySpan,
) error {
	reallocated, err := buf.ensure(s.dev, elemCount)
	if err != nil {
		return err
	}
	if reallocated || *full || (s.ringCount == 1 && len(*dirty) > 0) {
		if err := buf.uploadFull(s.dev, src, elemCount); err != nil {
			return err
		}
	} else if len(*dirty) > 0 {
		if err := buf.uploadNoOverwrite(s.dev, src, elemCount, *dirty); err != nil {
			return err
		}
	}
	*dirty = (*dirty)[:0]
	*full = false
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

	for i := range s.ringCount {
		if plan.SlabReallocated || !s.slotSynced[i] {
			s.slotFullPrim[i] = true
			s.primDirty[i] = s.primDirty[i][:0]
		} else {
			queueDirtySpans(&s.primDirty[i], &s.slotFullPrim[i], plan.SlabDirty)
		}

		if !s.slotSynced[i] {
			s.slotFullParam[i] = true
			s.paramDirty[i] = s.paramDirty[i][:0]
		} else {
			queueDirtySpans(&s.paramDirty[i], &s.slotFullParam[i], plan.ParamDirty)
		}

		if plan.LayersDirty || !s.slotSynced[i] {
			s.slotLayersDirty[i] = true
		}
	}

	var primPtr unsafe.Pointer
	if len(plan.Primitives) > 0 {
		primPtr = unsafe.Pointer(&plan.Primitives[0])
	}
	if err := s.syncStructured(&s.prims[slot], len(plan.Primitives), primPtr, &s.slotFullPrim[slot], &s.primDirty[slot]); err != nil {
		return err
	}

	layerRealloc, err := s.layers[slot].ensure(s.dev, len(plan.Layers))
	if err != nil {
		return err
	}
	if layerRealloc || s.slotLayersDirty[slot] {
		var layerPtr unsafe.Pointer
		if len(plan.Layers) > 0 {
			layerPtr = unsafe.Pointer(&plan.Layers[0])
		}
		if err := s.layers[slot].uploadFull(s.dev, layerPtr, len(plan.Layers)); err != nil {
			return err
		}
	}
	s.slotLayersDirty[slot] = false

	var paramPtr unsafe.Pointer
	if len(plan.Params) > 0 {
		paramPtr = unsafe.Pointer(&plan.Params[0])
	}
	if err := s.syncStructured(&s.params[slot], len(plan.Params), paramPtr, &s.slotFullParam[slot], &s.paramDirty[slot]); err != nil {
		return err
	}

	s.slotSynced[slot] = true
	return nil
}

func (s *slabStore) activePrimsSRV() uintptr  { return s.prims[s.activeSlot].srv }
func (s *slabStore) activeLayersSRV() uintptr { return s.layers[s.activeSlot].srv }
func (s *slabStore) activeParamsSRV() uintptr { return s.params[s.activeSlot].srv }
func (s *slabStore) primIdxBuf() uintptr      { return s.primIdx.buf }

func (s *slabStore) destroy() {
	s.trim()
	s.frameCB.destroy()
	s.blurCB.destroy()
}

type gpuAtlasPage struct {
	tex      uintptr
	srv      uintptr
	dxgiRes  uintptr
	w        int
	h        int
	bpp      int
	dxgiFmt  uint32
	gen      uint64
	byteSize uint64
	offered  bool
}

type gpuImageTex struct {
	tex      uintptr
	srv      uintptr
	w        int
	h        int
	dxgiFmt  uint32
	gen      uint64
	lastUsed uint64
	byteSize uint64
}

type offerPageRef struct {
	kind uint8
	page uint8
}

// textureStore manages GPU-resident atlas pages (via gpu.AtlasUploader) and
// decoded ImageCache textures synchronized via UpdateSubresource.
type textureStore struct {
	dev *Device

	atlasPages [3][maxTrackedAtlasPages]gpuAtlasPage
	images     map[uint16]gpuImageTex

	boxScratch     D3D11_BOX
	lastEvictEpoch uint64

	offerResScratch     [3 * maxTrackedAtlasPages]uintptr
	offerRefScratch     [3 * maxTrackedAtlasPages]offerPageRef
	reclaimResScratch   [3 * maxTrackedAtlasPages]uint32

	frameUploaded uint64
	frameCopies   uint32
}

func newTextureStore(dev *Device) *textureStore {
	return &textureStore{
		dev:    dev,
		images: make(map[uint16]gpuImageTex, 32),
	}
}

func (s *textureStore) beginFrame() {
	s.frameUploaded = 0
	s.frameCopies = 0
}

func (s *textureStore) destroy() {
	s.releaseAllPages()
	s.releaseAllImages()
}

func (s *textureStore) releaseAllPages() {
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			ap := &s.atlasPages[k][p]
			comRelease(ap.dxgiRes)
			comRelease(ap.srv)
			comRelease(ap.tex)
			*ap = gpuAtlasPage{}
		}
	}
}

func (s *textureStore) releaseAllImages() {
	for idKey, img := range s.images {
		comRelease(img.srv)
		comRelease(img.tex)
		delete(s.images, idKey)
	}
}

func (s *textureStore) releaseColdImages(curFrame, maxAge uint64) {
	for idKey, img := range s.images {
		if curFrame >= img.lastUsed && curFrame-img.lastUsed >= maxAge {
			comRelease(img.srv)
			comRelease(img.tex)
			delete(s.images, idKey)
		}
	}
}

func (s *textureStore) sweepEvictedImages(cache *gpu.ImageCache) {
	if cache == nil {
		return
	}
	epoch := cache.EvictEpoch()
	if epoch == s.lastEvictEpoch {
		return
	}
	s.lastEvictEpoch = epoch
	for idKey, img := range s.images {
		if !cache.Has(idKey, img.gen) {
			comRelease(img.srv)
			comRelease(img.tex)
			delete(s.images, idKey)
		}
	}
}

func (s *textureStore) offerPages(dxgiDev4 uintptr) {
	if dxgiDev4 == 0 {
		return
	}
	n := 0
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			ap := &s.atlasPages[k][p]
			if ap.tex != 0 && ap.dxgiRes != 0 && !ap.offered {
				s.offerResScratch[n] = ap.dxgiRes
				s.offerRefScratch[n] = offerPageRef{kind: uint8(k), page: uint8(p)}
				n++
			}
		}
	}
	if n == 0 {
		return
	}
	hr := comCall4(
		dxgiDev4,
		vtblIDXGIDevice4OfferResources1,
		uintptr(n),
		uintptr(unsafe.Pointer(&s.offerResScratch[0])),
		dxgiOfferResourcePriorityNormal,
		dxgiOfferResourceFlagAllowDecommit,
	)
	if comFailed(hr) {
		hr = comCall4(
			dxgiDev4,
			vtblIDXGIDevice4OfferResources1,
			uintptr(n),
			uintptr(unsafe.Pointer(&s.offerResScratch[0])),
			dxgiOfferResourcePriorityNormal,
			0,
		)
	}
	if !comFailed(hr) {
		for i := 0; i < n; i++ {
			ref := s.offerRefScratch[i]
			s.atlasPages[ref.kind][ref.page].offered = true
		}
	}
}

func (s *textureStore) reclaimPages(dxgiDev4 uintptr) (discarded bool) {
	n := 0
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			ap := &s.atlasPages[k][p]
			if ap.offered {
				if ap.dxgiRes != 0 {
					s.offerResScratch[n] = ap.dxgiRes
					s.offerRefScratch[n] = offerPageRef{kind: uint8(k), page: uint8(p)}
					s.reclaimResScratch[n] = dxgiReclaimResourceResultOK
					n++
				}
				ap.offered = false
			}
		}
	}
	if n == 0 || dxgiDev4 == 0 {
		return false
	}
	hr := comCall3(
		dxgiDev4,
		vtblIDXGIDevice4ReclaimResources1,
		uintptr(n),
		uintptr(unsafe.Pointer(&s.offerResScratch[0])),
		uintptr(unsafe.Pointer(&s.reclaimResScratch[0])),
	)
	if comFailed(hr) {
		s.releaseAllPages()
		return true
	}
	for i := 0; i < n; i++ {
		if s.reclaimResScratch[i] != dxgiReclaimResourceResultOK {
			ref := s.offerRefScratch[i]
			s.ReleasePage(scene.AtlasKind(ref.kind), atlas.PageID(ref.page))
			discarded = true
		}
	}
	return discarded
}

// EnsurePage satisfies gpu.AtlasUploader.
func (s *textureStore) EnsurePage(kind scene.AtlasKind, page atlas.PageID, width, height, bpp int, gen uint64) {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages || width <= 0 || height <= 0 {
		return
	}
	fmtDXGI := uint32(dxgiFormatR8Unorm)
	if bpp == 4 {
		fmtDXGI = dxgiFormatR8G8R8A8Unorm
	}
	slot := &s.atlasPages[kind][page]
	if slot.tex != 0 && slot.w == width && slot.h == height && slot.dxgiFmt == fmtDXGI {
		slot.gen = gen
		return
	}
	comRelease(slot.dxgiRes)
	comRelease(slot.srv)
	comRelease(slot.tex)
	tex, srv, err := createShaderTexture2D(s.dev, fmtDXGI, width, height)
	if err != nil {
		*slot = gpuAtlasPage{}
		return
	}
	dxgiRes := comQueryInterface(tex, &IID_IDXGIResource)
	*slot = gpuAtlasPage{
		tex:      tex,
		srv:      srv,
		dxgiRes:  dxgiRes,
		w:        width,
		h:        height,
		bpp:      bpp,
		dxgiFmt:  fmtDXGI,
		gen:      gen,
		byteSize: uint64(width * height * bpp),
	}
}

// UploadRect satisfies gpu.AtlasUploader.
func (s *textureStore) UploadRect(kind scene.AtlasKind, page atlas.PageID, rect image.Rectangle, pix []byte, stride int) {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages || rect.Empty() || len(pix) == 0 {
		return
	}
	slot := &s.atlasPages[kind][page]
	if slot.tex == 0 {
		return
	}
	if rect.Min.X < 0 || rect.Min.Y < 0 || rect.Max.X > slot.w || rect.Max.Y > slot.h {
		return
	}
	rw, rh := rect.Dx(), rect.Dy()
	rowBytes := rw * slot.bpp
	if stride < rowBytes || len(pix) < (rh-1)*stride+rowBytes {
		return
	}
	s.boxScratch = D3D11_BOX{
		Left:   uint32(rect.Min.X),
		Top:    uint32(rect.Min.Y),
		Front:  0,
		Right:  uint32(rect.Max.X),
		Bottom: uint32(rect.Max.Y),
		Back:   1,
	}
	comCall6(
		s.dev.d3dCtx,
		vtblID3D11DeviceContextUpdateSubresource,
		slot.tex,
		0,
		uintptr(unsafe.Pointer(&s.boxScratch)),
		uintptr(unsafe.Pointer(&pix[0])),
		uintptr(stride),
		0,
	)
	s.frameUploaded += uint64(rowBytes * rh)
	s.frameCopies++
}

// ReleasePage satisfies gpu.AtlasUploader.
func (s *textureStore) ReleasePage(kind scene.AtlasKind, page atlas.PageID) {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages {
		return
	}
	slot := &s.atlasPages[kind][page]
	if slot.tex != 0 || slot.srv != 0 || slot.dxgiRes != 0 {
		comRelease(slot.dxgiRes)
		comRelease(slot.srv)
		comRelease(slot.tex)
		*slot = gpuAtlasPage{}
	}
}

func (s *textureStore) atlasSRV(kind scene.AtlasKind, page uint16) uintptr {
	if int(kind) >= len(s.atlasPages) || int(page) >= maxTrackedAtlasPages {
		return 0
	}
	return s.atlasPages[kind][page].srv
}

func (s *textureStore) imageSRV(imageID uint16) uintptr {
	if imageID == 0 {
		return 0
	}
	return s.images[imageID].srv
}

func (s *textureStore) ensureImage(cache *gpu.ImageCache, imageID uint16, curFrame uint64) uintptr {
	if cache == nil || imageID == 0 {
		return 0
	}
	entry, ok := cache.Get(imageID, curFrame)
	if !ok || entry.Width <= 0 || entry.Height <= 0 || len(entry.Pix) == 0 {
		return 0
	}

	fmtDXGI := uint32(dxgiFormatR8G8R8A8Unorm)
	switch entry.Format {
	case gpu.FormatBGRA8Premul:
		fmtDXGI = dxgiFormatB8G8R8A8Unorm
	case gpu.FormatA8:
		fmtDXGI = dxgiFormatR8Unorm
	}

	gt, exists := s.images[imageID]
	reupload := !exists || gt.w != entry.Width || gt.h != entry.Height || gt.dxgiFmt != fmtDXGI || gt.gen != entry.Generation || gt.tex == 0
	if !reupload {
		gt.lastUsed = curFrame
		s.images[imageID] = gt
		return gt.srv
	}

	if !exists || gt.w != entry.Width || gt.h != entry.Height || gt.dxgiFmt != fmtDXGI || gt.tex == 0 {
		comRelease(gt.srv)
		comRelease(gt.tex)
		tex, srv, err := createShaderTexture2D(s.dev, fmtDXGI, entry.Width, entry.Height)
		if err != nil {
			delete(s.images, imageID)
			return 0
		}
		gt.tex = tex
		gt.srv = srv
		gt.w = entry.Width
		gt.h = entry.Height
		gt.dxgiFmt = fmtDXGI
		gt.byteSize = uint64(entry.Width * entry.Height * entry.Format.BytesPerPixel())
	}

	rowBytes := entry.Width * entry.Format.BytesPerPixel()
	if entry.Stride >= rowBytes && len(entry.Pix) >= (entry.Height-1)*entry.Stride+rowBytes {
		s.boxScratch = D3D11_BOX{
			Left:   0,
			Top:    0,
			Front:  0,
			Right:  uint32(entry.Width),
			Bottom: uint32(entry.Height),
			Back:   1,
		}
		comCall6(
			s.dev.d3dCtx,
			vtblID3D11DeviceContextUpdateSubresource,
			gt.tex,
			0,
			uintptr(unsafe.Pointer(&s.boxScratch)),
			uintptr(unsafe.Pointer(&entry.Pix[0])),
			uintptr(entry.Stride),
			0,
		)
		s.frameUploaded += uint64(rowBytes * entry.Height)
		s.frameCopies++
	}
	gt.gen = entry.Generation
	gt.lastUsed = curFrame
	s.images[imageID] = gt
	return gt.srv
}

func createShaderTexture2D(dev *Device, fmtDXGI uint32, w, h int) (tex, srv uintptr, err error) {
	desc := D3D11_TEXTURE2D_DESC{
		Width:      uint32(w),
		Height:     uint32(h),
		MipLevels:  1,
		ArraySize:  1,
		Format:     fmtDXGI,
		SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:      d3d11UsageDefault,
		BindFlags:  d3d11BindShaderResource,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return 0, 0, hresultErr("CreateTexture2D(SRV)", hr)
	}
	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        fmtDXGI,
		ViewDimension: d3d11SRVDimensionTexture2D,
		Params:        [4]uint32{0, 1, 0, 0},
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, tex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(tex)
		if IsDeviceRemoved(hr) {
			dev.markLostLocked()
		}
		return 0, 0, hresultErr("CreateShaderResourceView(Texture2D)", hr)
	}
	return tex, srv, nil
}
