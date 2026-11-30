//go:build windows

package d3d11

import (
	"image"
	"unsafe"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/scene"
)

const maxTrackedAtlasPages = 64

var (
	primStrideBytes  = uint32(unsafe.Sizeof(scene.Primitive{}))  // 64 B
	layerStrideBytes = uint32(unsafe.Sizeof(scene.LayerGPU{}))   // 64 B
	paramStrideBytes = uint32(unsafe.Sizeof(scene.ParamEntry{})) // 32 B
)

type dynamicStructuredBuf struct {
	buf      uintptr
	srv      uintptr
	capElems int
	stride   uint32
	synced   bool
	mapped   D3D11_MAPPED_SUBRESOURCE
}

func (b *dynamicStructuredBuf) ensure(d3dDev uintptr, needElems int) error {
	if b.buf != 0 && b.capElems >= needElems {
		return nil
	}
	newCap := max(b.capElems*2, needElems, 64)
	comRelease(b.srv)
	comRelease(b.buf)
	b.srv = 0
	b.buf = 0
	b.capElems = 0
	b.synced = false

	desc := D3D11_BUFFER_DESC{
		ByteWidth:           uint32(newCap) * b.stride,
		Usage:               d3d11UsageDynamic,
		BindFlags:           d3d11BindShaderResource,
		CPUAccessFlags:      d3d11CPUAccessWrite,
		MiscFlags:           d3d11ResourceMiscBufferStructured,
		StructureByteStride: b.stride,
	}
	var buf uintptr
	if hr := comCall3(d3dDev, vtblID3D11DeviceCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&buf))); comFailed(hr) || buf == 0 {
		return hresultErr("CreateBuffer(Structured)", hr)
	}

	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        dxgiFormatUnknown,
		ViewDimension: d3d11SRVDimensionBuffer,
		Params:        [4]uint32{0, uint32(newCap), 0, 0},
	}
	var srv uintptr
	if hr := comCall3(d3dDev, vtblID3D11DeviceCreateShaderResourceView, buf, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(buf)
		return hresultErr("CreateShaderResourceView(Buffer)", hr)
	}

	b.buf = buf
	b.srv = srv
	b.capElems = newCap
	return nil
}

func (b *dynamicStructuredBuf) upload(d3dCtx uintptr, src unsafe.Pointer, elemCount int) error {
	if b.buf == 0 || elemCount <= 0 || src == nil {
		b.synced = true
		return nil
	}
	b.mapped = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(d3dCtx, vtblID3D11DeviceContextMap, b.buf, 0, d3d11MapWriteDiscard, 0, uintptr(unsafe.Pointer(&b.mapped))); comFailed(hr) {
		return hresultErr("Map(StructuredBuffer)", hr)
	}
	if b.mapped.PData != 0 {
		nBytes := elemCount * int(b.stride)
		copy(unsafe.Slice((*byte)(nativePtr(b.mapped.PData)), nBytes), unsafe.Slice((*byte)(src), nBytes))
	}
	comCall2(d3dCtx, vtblID3D11DeviceContextUnmap, b.buf, 0)
	b.synced = true
	return nil
}

func (b *dynamicStructuredBuf) destroy() {
	comRelease(b.srv)
	comRelease(b.buf)
	b.srv = 0
	b.buf = 0
	b.capElems = 0
	b.synced = false
}

type dynamicConstBuf struct {
	buf       uintptr
	byteWidth uint32
	mapped    D3D11_MAPPED_SUBRESOURCE
}

func (c *dynamicConstBuf) ensure(d3dDev uintptr, byteWidth uint32) error {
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
	if hr := comCall3(d3dDev, vtblID3D11DeviceCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&buf))); comFailed(hr) || buf == 0 {
		return hresultErr("CreateBuffer(ConstantBuffer)", hr)
	}
	c.buf = buf
	c.byteWidth = aligned
	return nil
}

func (c *dynamicConstBuf) update(d3dCtx uintptr, src unsafe.Pointer, byteWidth uint32) error {
	if c.buf == 0 || src == nil || byteWidth == 0 {
		return nil
	}
	c.mapped = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(d3dCtx, vtblID3D11DeviceContextMap, c.buf, 0, d3d11MapWriteDiscard, 0, uintptr(unsafe.Pointer(&c.mapped))); comFailed(hr) {
		return hresultErr("Map(ConstantBuffer)", hr)
	}
	if c.mapped.PData != 0 {
		copy(unsafe.Slice((*byte)(nativePtr(c.mapped.PData)), byteWidth), unsafe.Slice((*byte)(src), byteWidth))
	}
	comCall2(d3dCtx, vtblID3D11DeviceContextUnmap, c.buf, 0)
	return nil
}

func (c *dynamicConstBuf) destroy() {
	comRelease(c.buf)
	c.buf = 0
	c.byteWidth = 0
}

type slabStore struct {
	d3dDev uintptr

	prims  dynamicStructuredBuf
	layers dynamicStructuredBuf
	params dynamicStructuredBuf

	frameCB dynamicConstBuf
	blurCB  dynamicConstBuf
	drawCB  dynamicConstBuf
}

func newSlabStore(d3dDev uintptr) (slabStore, error) {
	s := slabStore{
		d3dDev: d3dDev,
		prims:  dynamicStructuredBuf{stride: primStrideBytes},
		layers: dynamicStructuredBuf{stride: layerStrideBytes},
		params: dynamicStructuredBuf{stride: paramStrideBytes},
	}
	if err := s.frameCB.ensure(d3dDev, uint32(unsafe.Sizeof(FrameUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	if err := s.blurCB.ensure(d3dDev, uint32(unsafe.Sizeof(BlurUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	if err := s.drawCB.ensure(d3dDev, uint32(unsafe.Sizeof(drawUniforms{}))); err != nil {
		s.destroy()
		return slabStore{}, err
	}
	return s, nil
}

func (s *slabStore) sync(d3dCtx uintptr, plan *scene.FramePlan) error {
	if plan == nil {
		return nil
	}
	if err := s.prims.ensure(s.d3dDev, len(plan.Primitives)); err != nil {
		return err
	}
	if !s.prims.synced || plan.SlabReallocated || len(plan.SlabDirty) > 0 {
		var ptr unsafe.Pointer
		if len(plan.Primitives) > 0 {
			ptr = unsafe.Pointer(&plan.Primitives[0])
		}
		if err := s.prims.upload(d3dCtx, ptr, len(plan.Primitives)); err != nil {
			return err
		}
	}

	if err := s.layers.ensure(s.d3dDev, len(plan.Layers)); err != nil {
		return err
	}
	if !s.layers.synced || plan.LayersDirty {
		var ptr unsafe.Pointer
		if len(plan.Layers) > 0 {
			ptr = unsafe.Pointer(&plan.Layers[0])
		}
		if err := s.layers.upload(d3dCtx, ptr, len(plan.Layers)); err != nil {
			return err
		}
	}

	if err := s.params.ensure(s.d3dDev, len(plan.Params)); err != nil {
		return err
	}
	if !s.params.synced || len(plan.ParamDirty) > 0 {
		var ptr unsafe.Pointer
		if len(plan.Params) > 0 {
			ptr = unsafe.Pointer(&plan.Params[0])
		}
		if err := s.params.upload(d3dCtx, ptr, len(plan.Params)); err != nil {
			return err
		}
	}
	return nil
}

func (s *slabStore) destroy() {
	s.prims.destroy()
	s.layers.destroy()
	s.params.destroy()
	s.frameCB.destroy()
	s.blurCB.destroy()
	s.drawCB.destroy()
}

type gpuAtlasPage struct {
	tex      uintptr
	srv      uintptr
	w        int
	h        int
	bpp      int
	dxgiFmt  uint32
	gen      uint64
	byteSize uint64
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

// textureStore manages GPU-resident atlas pages (via gpu.AtlasUploader) and
// decoded ImageCache textures synchronized via UpdateSubresource.
type textureStore struct {
	d3dDev uintptr
	d3dCtx uintptr

	atlasPages [3][maxTrackedAtlasPages]gpuAtlasPage
	images     map[uint16]gpuImageTex

	boxScratch D3D11_BOX

	frameUploaded uint64
	frameCopies   uint32
}

func newTextureStore(d3dDev, d3dCtx uintptr) *textureStore {
	return &textureStore{
		d3dDev: d3dDev,
		d3dCtx: d3dCtx,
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
	comRelease(slot.srv)
	comRelease(slot.tex)
	tex, srv, err := createShaderTexture2D(s.d3dDev, fmtDXGI, width, height)
	if err != nil {
		*slot = gpuAtlasPage{}
		return
	}
	*slot = gpuAtlasPage{
		tex:      tex,
		srv:      srv,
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
		s.d3dCtx,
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
	if slot.tex != 0 || slot.srv != 0 {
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
		tex, srv, err := createShaderTexture2D(s.d3dDev, fmtDXGI, entry.Width, entry.Height)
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
			s.d3dCtx,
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

func createShaderTexture2D(d3dDev uintptr, fmtDXGI uint32, w, h int) (tex, srv uintptr, err error) {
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
	if hr := comCall3(d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		return 0, 0, hresultErr("CreateTexture2D(SRV)", hr)
	}
	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        fmtDXGI,
		ViewDimension: d3d11SRVDimensionTexture2D,
		Params:        [4]uint32{0, 1, 0, 0},
	}
	if hr := comCall3(d3dDev, vtblID3D11DeviceCreateShaderResourceView, tex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(tex)
		return 0, 0, hresultErr("CreateShaderResourceView(Texture2D)", hr)
	}
	return tex, srv, nil
}
