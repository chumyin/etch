//go:build windows

package d3d11

import (
	"image"
	"unsafe"
)

type d3dPassRT struct {
	tex        uintptr
	rtv        uintptr
	srv        uintptr
	stencilTex uintptr
	dsv        uintptr
	w          int
	h          int
	usedW      int
	usedH      int
	originX    int
	originY    int
	inUse      bool
	lastFrame  uint64
}

type d3dTargetView struct {
	tex            uintptr
	rtv            uintptr
	srv            uintptr
	dsv            uintptr
	w              int
	h              int
	originX        int
	originY        int
	dirtyRects     []image.Rectangle
	stencilCleared bool
	stencilRef     uint8
}

func (r *Renderer) rootTargetView() d3dTargetView {
	return d3dTargetView{
		tex:        r.targetTex,
		rtv:        r.targetRTV,
		srv:        r.targetSRV,
		dsv:        r.stencilDSV,
		w:          r.width,
		h:          r.height,
		dirtyRects: r.dirtyRects,
	}
}

func createRTTexture2D(dev *Device, fmtDXGI uint32, w, h int) (tex, rtv, srv uintptr, err error) {
	desc := D3D11_TEXTURE2D_DESC{
		Width:      uint32(max(w, 1)),
		Height:     uint32(max(h, 1)),
		MipLevels:  1,
		ArraySize:  1,
		Format:     fmtDXGI,
		SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:      d3d11UsageDefault,
		BindFlags:  d3d11BindRenderTarget | d3d11BindShaderResource,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		return 0, 0, 0, devHResultErr(dev, "CreateTexture2D(RT)", hr)
	}
	rtvDesc := D3D11_RENDER_TARGET_VIEW_DESC{
		Format:        fmtDXGI,
		ViewDimension: d3d11RTVDimensionTexture2D,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateRenderTargetView, tex, uintptr(unsafe.Pointer(&rtvDesc)), uintptr(unsafe.Pointer(&rtv))); comFailed(hr) || rtv == 0 {
		comRelease(tex)
		return 0, 0, 0, devHResultErr(dev, "CreateRenderTargetView(RT)", hr)
	}
	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        fmtDXGI,
		ViewDimension: d3d11SRVDimensionTexture2D,
		Params:        [4]uint32{0, 1, 0, 0},
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, tex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); comFailed(hr) || srv == 0 {
		comRelease(rtv)
		comRelease(tex)
		return 0, 0, 0, devHResultErr(dev, "CreateShaderResourceView(RT)", hr)
	}
	return tex, rtv, srv, nil
}

func createStencilTexture2D(dev *Device, w, h int) (tex, dsv uintptr, err error) {
	desc := D3D11_TEXTURE2D_DESC{
		Width:      uint32(max(w, 1)),
		Height:     uint32(max(h, 1)),
		MipLevels:  1,
		ArraySize:  1,
		Format:     dxgiFormatD24UnormS8Uint,
		SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:      d3d11UsageDefault,
		BindFlags:  d3d11BindDepthStencil,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		return 0, 0, devHResultErr(dev, "CreateTexture2D(Stencil)", hr)
	}
	dsvDesc := D3D11_DEPTH_STENCIL_VIEW_DESC{
		Format:        dxgiFormatD24UnormS8Uint,
		ViewDimension: d3d11DSVDimensionTexture2D,
	}
	if hr := comCall3(dev.d3dDev, vtblID3D11DeviceCreateDepthStencilView, tex, uintptr(unsafe.Pointer(&dsvDesc)), uintptr(unsafe.Pointer(&dsv))); comFailed(hr) || dsv == 0 {
		comRelease(tex)
		return 0, 0, devHResultErr(dev, "CreateDepthStencilView", hr)
	}
	return tex, dsv, nil
}

func (r *Renderer) createTargetViews() error {
	r.resetFullFramesNeeded()
	if r.isOffscreen {
		desc := D3D11_TEXTURE2D_DESC{
			Width:      uint32(r.width),
			Height:     uint32(r.height),
			MipLevels:  1,
			ArraySize:  1,
			Format:     r.pixelFmt,
			SampleDesc: DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
			Usage:      d3d11UsageDefault,
			BindFlags:  d3d11BindRenderTarget | d3d11BindShaderResource,
		}
		if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&r.targetTex))); comFailed(hr) || r.targetTex == 0 {
			return devHResultErr(r.dev, "CreateTexture2D(Offscreen)", hr)
		}
	} else {
		if hr := comCall3(r.swapChain1, vtblIDXGISwapChainGetBuffer, 0, uintptr(unsafe.Pointer(&IID_ID3D11Texture2D)), uintptr(unsafe.Pointer(&r.targetTex))); comFailed(hr) || r.targetTex == 0 {
			return devHResultErr(r.dev, "IDXGISwapChain::GetBuffer", hr)
		}
	}

	rtvDesc := D3D11_RENDER_TARGET_VIEW_DESC{
		Format:        r.pixelFmt,
		ViewDimension: d3d11RTVDimensionTexture2D,
	}
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateRenderTargetView, r.targetTex, uintptr(unsafe.Pointer(&rtvDesc)), uintptr(unsafe.Pointer(&r.targetRTV))); comFailed(hr) || r.targetRTV == 0 {
		err := devHResultErr(r.dev, "CreateRenderTargetView", hr)
		r.releaseTargetViews()
		return err
	}

	srvDesc := D3D11_SHADER_RESOURCE_VIEW_DESC{
		Format:        r.pixelFmt,
		ViewDimension: d3d11SRVDimensionTexture2D,
		Params:        [4]uint32{0, 1, 0, 0},
	}
	// Swap chain backbuffers on some drivers may disallow SRV creation; blur falls back to blurSrcTex.
	var srv uintptr
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateShaderResourceView, r.targetTex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&srv))); !comFailed(hr) {
		r.targetSRV = srv
	}
	return nil
}

func (r *Renderer) releaseTargetViews() {
	comRelease(r.targetSRV)
	comRelease(r.targetRTV)
	comRelease(r.targetTex)
	r.targetSRV = 0
	r.targetRTV = 0
	r.targetTex = 0
	r.releaseBlurSource()
}

func (r *Renderer) ensureStencil() {
	if r.stencilDSV != 0 || r.width <= 0 || r.height <= 0 {
		return
	}
	tex, dsv, err := createStencilTexture2D(r.dev, r.width, r.height)
	if err != nil {
		return
	}
	r.stencilTex = tex
	r.stencilDSV = dsv
}

func (r *Renderer) releaseStencil() {
	_ = r.releaseStencilBytes()
}

func (r *Renderer) releaseStencilBytes() uint64 {
	var freed uint64
	if r.stencilTex != 0 {
		freed = uint64(max(r.width, 0)) * uint64(max(r.height, 0)) * 4
	}
	comRelease(r.stencilDSV)
	comRelease(r.stencilTex)
	r.stencilDSV = 0
	r.stencilTex = 0
	return freed
}

func (r *Renderer) acquirePassRT(w, h int, frame uint64) (*d3dPassRT, error) {
	pw := max(w, 1)
	ph := max(h, 1)
	bestIdx := -1
	bestArea := int(1<<30 - 1)
	for i := range r.passPool {
		rt := &r.passPool[i]
		if rt.inUse || rt.tex == 0 {
			continue
		}
		if rt.w >= pw && rt.h >= ph && rt.w <= pw*2 && rt.h <= ph*2 {
			area := rt.w * rt.h
			if area < bestArea {
				bestArea = area
				bestIdx = i
			}
		}
	}
	if bestIdx >= 0 {
		rt := &r.passPool[bestIdx]
		rt.inUse = true
		rt.lastFrame = frame
		return rt, nil
	}

	// Reuse any free slot by reallocating its backing texture if oversized/undersized.
	allocIdx := -1
	for i := range r.passPool {
		if !r.passPool[i].inUse {
			allocIdx = i
			break
		}
	}
	if allocIdx < 0 {
		r.passPool = append(r.passPool, d3dPassRT{})
		allocIdx = len(r.passPool) - 1
	}
	rt := &r.passPool[allocIdx]
	rt.release()

	tex, rtv, srv, err := createRTTexture2D(r.dev, r.pixelFmt, pw, ph)
	if err != nil {
		return nil, err
	}
	rt.tex = tex
	rt.rtv = rtv
	rt.srv = srv
	rt.w = pw
	rt.h = ph
	rt.inUse = true
	rt.lastFrame = frame
	return rt, nil
}

func (rt *d3dPassRT) release() uint64 {
	var freed uint64
	if rt.tex != 0 {
		freed += uint64(rt.w) * uint64(rt.h) * 4
	}
	if rt.stencilTex != 0 {
		freed += uint64(rt.w) * uint64(rt.h) * 4
	}
	comRelease(rt.srv)
	comRelease(rt.rtv)
	comRelease(rt.tex)
	comRelease(rt.dsv)
	comRelease(rt.stencilTex)
	*rt = d3dPassRT{}
	return freed
}

func (r *Renderer) ensurePassRTStencil(rt *d3dPassRT) error {
	if rt.dsv != 0 {
		return nil
	}
	tex, dsv, err := createStencilTexture2D(r.dev, rt.w, rt.h)
	if err != nil {
		return err
	}
	rt.stencilTex = tex
	rt.dsv = dsv
	return nil
}

func (r *Renderer) releasePassPool() {
	_ = r.releasePassPoolBytes()
}

func (r *Renderer) acquireExportPassRT(exportID uint16, w, h int, frame uint64) (*d3dPassRT, error) {
	pw := max(w, 1)
	ph := max(h, 1)
	if r.exportRTs == nil {
		r.exportRTs = make(map[uint16]*d3dPassRT, 4)
	}
	rt := r.exportRTs[exportID]
	if rt != nil && rt.tex != 0 && rt.w == pw && rt.h == ph {
		rt.inUse = true
		rt.lastFrame = frame
		return rt, nil
	}
	if rt != nil {
		rt.release()
	}
	tex, rtv, srv, err := createRTTexture2D(r.dev, r.pixelFmt, pw, ph)
	if err != nil {
		return nil, err
	}
	if rt == nil {
		rt = new(d3dPassRT)
		r.exportRTs[exportID] = rt
	}
	*rt = d3dPassRT{
		tex:       tex,
		rtv:       rtv,
		srv:       srv,
		w:         pw,
		h:         ph,
		usedW:     pw,
		usedH:     ph,
		inUse:     true,
		lastFrame: frame,
	}
	return rt, nil
}

func (r *Renderer) releaseExportRTs() uint64 {
	var freed uint64
	for id, rt := range r.exportRTs {
		if rt != nil {
			freed += rt.release()
		}
		delete(r.exportRTs, id)
	}
	return freed
}

func (r *Renderer) releasePassPoolBytes() uint64 {
	var freed uint64
	for i := range r.passPool {
		freed += r.passPool[i].release()
	}
	r.passPool = r.passPool[:0]
	for i := range r.passRTs {
		r.passRTs[i] = nil
	}
	for _, rt := range r.customBackdropPool {
		if rt != nil {
			freed += rt.release()
		}
	}
	r.customBackdropPool = r.customBackdropPool[:0]
	return freed
}

func (r *Renderer) releaseDstSnap() {
	_ = r.releaseDstSnapBytes()
}

func (r *Renderer) releaseDstSnapBytes() uint64 {
	var freed uint64
	if r.dstSnapTex != 0 {
		freed = uint64(r.dstSnapW) * uint64(r.dstSnapH) * 4
	}
	comRelease(r.dstSnapSRV)
	comRelease(r.dstSnapTex)
	r.dstSnapSRV = 0
	r.dstSnapTex = 0
	r.dstSnapW = 0
	r.dstSnapH = 0
	return freed
}

func (r *Renderer) ensureDstSnap(w, h int) error {
	needW := max(w, r.width, 1)
	needH := max(h, r.height, 1)
	if r.dstSnapTex != 0 && r.dstSnapW >= needW && r.dstSnapH >= needH {
		return nil
	}
	comRelease(r.dstSnapSRV)
	comRelease(r.dstSnapTex)
	r.dstSnapSRV = 0
	r.dstSnapTex = 0
	tex, srv, err := createShaderTexture2D(r.dev, r.pixelFmt, needW, needH)
	if err != nil {
		r.dstSnapW = 0
		r.dstSnapH = 0
		return err
	}
	r.dstSnapTex = tex
	r.dstSnapSRV = srv
	r.dstSnapW = needW
	r.dstSnapH = needH
	return nil
}

func rectToD3D11(r image.Rectangle) D3D11_RECT {
	return D3D11_RECT{
		Left:   int32(r.Min.X),
		Top:    int32(r.Min.Y),
		Right:  int32(r.Max.X),
		Bottom: int32(r.Max.Y),
	}
}
