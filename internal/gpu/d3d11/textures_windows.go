//go:build windows

package d3d11

import (
	"image"
	"unsafe"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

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
	isA8     bool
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
	whiteTex   uintptr
	whiteSRV   uintptr

	boxScratch     D3D11_BOX
	lastEvictEpoch uint64

	offerResScratch   [3 * maxTrackedAtlasPages]uintptr
	offerRefScratch   [3 * maxTrackedAtlasPages]offerPageRef
	reclaimResScratch [3 * maxTrackedAtlasPages]uint32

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
	_ = s.releaseAllPages()
	_ = s.releaseAllImages()
	comRelease(s.whiteSRV)
	comRelease(s.whiteTex)
	s.whiteSRV = 0
	s.whiteTex = 0
}

// resetSession discards cached session atlas pages and images while keeping
// whiteTex/whiteSRV alive and ready.
func (s *textureStore) resetSession() {
	_ = s.releaseAllPages()
	_ = s.releaseAllImages()
	s.lastEvictEpoch = 0
}

func (s *textureStore) updateTex2D(tex uintptr, w, h int, x, y int, pix []byte, stride int) {
	s.boxScratch = D3D11_BOX{
		Left:   uint32(x),
		Top:    uint32(y),
		Front:  0,
		Right:  uint32(x + w),
		Bottom: uint32(y + h),
		Back:   1,
	}
	comCall6(
		s.dev.d3dCtx,
		vtblID3D11DeviceContextUpdateSubresource,
		tex,
		0,
		uintptr(unsafe.Pointer(&s.boxScratch)),
		uintptr(unsafe.Pointer(&pix[0])),
		uintptr(stride),
		0,
	)
}

func (s *textureStore) ensureWhiteSRV() uintptr {
	if s.whiteSRV != 0 {
		return s.whiteSRV
	}
	tex, srv, err := createShaderTexture2D(s.dev, dxgiFormatR8Unorm, 1, 1)
	if err != nil {
		return 0
	}
	pixel := [1]byte{0xFF}
	s.updateTex2D(tex, 1, 1, 0, 0, pixel[:], 1)
	s.whiteTex = tex
	s.whiteSRV = srv
	return srv
}

func (s *textureStore) releaseAllPages() uint64 {
	var freed uint64
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			ap := &s.atlasPages[k][p]
			if ap.tex != 0 || ap.srv != 0 || ap.dxgiRes != 0 {
				freed += ap.byteSize
				comRelease(ap.dxgiRes)
				comRelease(ap.srv)
				comRelease(ap.tex)
				*ap = gpuAtlasPage{}
			}
		}
	}
	return freed
}

func (s *textureStore) releaseAllImages() uint64 {
	var freed uint64
	for idKey, img := range s.images {
		freed += img.byteSize
		comRelease(img.srv)
		comRelease(img.tex)
		delete(s.images, idKey)
	}
	return freed
}

func (s *textureStore) releaseColdImages(curFrame, maxAge uint64) uint64 {
	var freed uint64
	for idKey, img := range s.images {
		if curFrame >= img.lastUsed && curFrame-img.lastUsed >= maxAge {
			freed += img.byteSize
			comRelease(img.srv)
			comRelease(img.tex)
			delete(s.images, idKey)
		}
	}
	return freed
}

func (s *textureStore) offeredBytes() uint64 {
	var total uint64
	for k := range s.atlasPages {
		for p := range s.atlasPages[k] {
			ap := &s.atlasPages[k][p]
			if ap.tex != 0 && ap.offered {
				total += ap.byteSize
			}
		}
	}
	return total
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
	s.updateTex2D(slot.tex, rw, rh, rect.Min.X, rect.Min.Y, pix, stride)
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

func (s *textureStore) imageIsA8(imageID uint16) bool {
	if imageID == 0 {
		return false
	}
	return s.images[imageID].isA8
}

func (s *textureStore) ensureImage(cache *gpu.ImageCache, imageID uint16, curFrame uint64) uintptr {
	if cache == nil || imageID == 0 {
		return 0
	}
	imgFrame := cache.Frame()
	if imgFrame == 0 {
		imgFrame = curFrame
	}
	entry, ok := cache.Get(imageID, imgFrame)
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
		s.updateTex2D(gt.tex, entry.Width, entry.Height, 0, 0, entry.Pix, entry.Stride)
		s.frameUploaded += uint64(rowBytes * entry.Height)
		s.frameCopies++
	}
	gt.gen = entry.Generation
	gt.lastUsed = curFrame
	gt.isA8 = entry.Format == gpu.FormatA8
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
		return 0, 0, devHResultErr(dev, "CreateTexture2D(SRV)", hr)
	}
	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        fmtDXGI,
		ViewDimension: d3d11SRVDimensionTexture2D,
		Params:        [4]uint32{0, 1, 0, 0},
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, tex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(tex)
		return 0, 0, devHResultErr(dev, "CreateShaderResourceView(Texture2D)", hr)
	}
	return tex, srv, nil
}
