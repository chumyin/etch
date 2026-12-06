//go:build windows

package d3d11

import (
	"fmt"
	"image"
	"os"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

// Render encodes atlas sync, structured buffer uploads, B5 backdrop blur,
// partial-damage ClearView/scissor draw, and stencil-clipped batches.
func (r *Renderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if r == nil || r.dev == nil {
		return stats, gpu.ErrDeviceLost
	}
	if plan == nil {
		return stats, nil
	}

	// Validate device/viewport state and read wait handle safely under lock, then wait outside ctxMu.
	r.dev.lockCtx()
	if r.dev.closed.Load() {
		r.dev.unlockCtx()
		return stats, fmt.Errorf("%w: device is closed", gpu.ErrDeviceLost)
	}
	if r.dev.IsLost() {
		err := r.dev.lostError()
		r.dev.unlockCtx()
		return stats, err
	}
	if !plan.Viewport.Empty() && (plan.Viewport.Dx() != r.width || plan.Viewport.Dy() != r.height || r.minimized) {
		rerr, newlyLost := r.resizeLocked(plan.Viewport.Dx(), plan.Viewport.Dy(), plan.Scale)
		if newlyLost {
			r.dev.unlockCtx()
			r.dev.onDeviceLost()
			return stats, rerr
		}
		if rerr != nil {
			r.dev.unlockCtx()
			return stats, rerr
		}
	}
	if !r.isOffscreen && r.host != nil {
		if hw, hh, _ := r.host.Size(); hw <= 0 || hh <= 0 {
			r.minimized = true
			r.frameEncoded = false
			r.dev.unlockCtx()
			return stats, gpu.ErrFrameSkipped
		}
	}
	if r.minimized || r.width <= 0 || r.height <= 0 {
		r.frameEncoded = false
		r.dev.unlockCtx()
		return stats, gpu.ErrFrameSkipped
	}
	if r.resizeErr != nil {
		err := r.resizeErr
		r.dev.unlockCtx()
		return stats, err
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}
	var waitObj uintptr
	if !r.isOffscreen && r.waitableObj != 0 && !r.waitedFrame {
		waitObj = r.waitableObj
	}
	r.dev.unlockCtx()

	waited := false
	if waitObj != 0 {
		r1, _, _ := procWaitForSingleObjectEx.Call(waitObj, 1000, 0)
		if r1 == waitTimeout {
			return stats, gpu.ErrFrameSkipped
		}
		waited = (r1 == waitObject0)
	}

	r.dev.lockCtx()
	wasLost := r.dev.lost.Load()
	defer func() {
		newlyLost := !wasLost && r.dev.lost.Load()
		r.dev.unlockCtx()
		if newlyLost {
			r.dev.onDeviceLost()
		}
	}()

	if r.dev.closed.Load() {
		return stats, fmt.Errorf("%w: device is closed", gpu.ErrDeviceLost)
	}
	if r.dev.IsLost() {
		return stats, r.dev.lostError()
	}
	if r.minimized || r.width <= 0 || r.height <= 0 {
		r.frameEncoded = false
		return stats, gpu.ErrFrameSkipped
	}
	if r.resizeErr != nil {
		return stats, r.resizeErr
	}
	if waited && r.waitableObj == waitObj {
		r.waitedFrame = true
	}

	if r.residency != driver.ResidencyActive {
		r.reclaimOfferedResourcesLocked()
		r.residency = driver.ResidencyActive
		r.purgeableAmt = r.offeredAtlasBytes()
	}
	if r.targetRTV == 0 {
		if err := r.createTargetViews(); err != nil {
			if r.dev.IsLost() {
				return stats, r.dev.lostError()
			}
			return stats, err
		}
	}

	frame := r.frameSeq.Add(1)
	r.frameEncoded = false

	// Determine clamped damage rects (B3), promoting full damage before clear/draw
	// so Render and Present1 always agree. Under FLIP_SEQUENTIAL with BufferCount=2,
	// each back buffer starts blank and lags by 2 frames, so partial damage requires
	// both buffers to be primed (fullFramesNeeded == 0) and BufferAge >= swapChainBufCount.
	fullRect := image.Rect(0, 0, r.width, r.height)
	r.dirtyRects = r.dirtyScratch[:0]
	fullDamage := plan.FullDamage || plan.BufferAge == 0 || r.fullFramesNeeded > 0 ||
		(!r.isOffscreen && plan.BufferAge < swapChainBufCount)
	if !fullDamage {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if clamped.Empty() {
				continue
			}
			if clamped == fullRect || len(r.dirtyRects) >= len(r.presentScratch) {
				fullDamage = true
				break
			}
			r.dirtyRects = append(r.dirtyRects, clamped)
		}
	}
	if fullDamage {
		r.dirtyRects = append(r.dirtyRects[:0], fullRect)
		stats.FullDamage = true
	}
	r.fullDamage = fullDamage
	stats.DamageRects = uint32(len(r.dirtyRects))

	// Always flush pending dirty structured buffers, atlas sync, and image uploads
	// even on 0-damage frames so ring slots and textures never lose drained dirty spans.
	if err := r.slabs.sync(plan, frame); err != nil {
		if r.dev.IsLost() {
			return stats, r.dev.lostError()
		}
		return stats, err
	}
	r.store.beginFrame()
	r.store.sweepEvictedImages(res.Images)
	r.store.sweepEvictedExtTextures(res.Textures)
	r.atlasSync.Sync(res, r.store)
	if plan.Flags&scene.PlanHasImages != 0 {
		var prevCacheID, prevExtID uint16
		for i := range plan.Batches {
			b := plan.Batches[i]
			if b.Shader != scene.ShaderImage {
				continue
			}
			imgID := uint16(b.AtlasPage)
			if b.AtlasKind == scene.ImageSourceExternal {
				if res.Textures != nil && imgID != prevExtID {
					r.store.ensureExtTexture(res.Textures, imgID, frame)
					prevExtID = imgID
				}
			} else if res.Images != nil && imgID != prevCacheID {
				r.store.ensureImage(res.Images, imgID, frame)
				prevCacheID = imgID
			}
		}
	}
	if plan.Flags&scene.PlanHasCustom != 0 && res.Textures != nil {
		for i := range plan.Batches {
			b := plan.Batches[i]
			if b.Shader != scene.ShaderCustom {
				continue
			}
			end := min(int(b.Range.Start+b.Range.Count), len(plan.Primitives))
			for idx := int(b.Range.Start); idx < end; idx++ {
				pr := plan.Primitives[idx]
				if pr.Flags&scene.PrimFlagCustomBinding != 0 {
					bid := int(pr.ExtraParamID)
					if bid > 0 && bid < len(plan.CustomBindings) {
						cb := plan.CustomBindings[bid]
						for _, tid := range cb.Tex {
							if tid != 0 {
								r.store.ensureExtTexture(res.Textures, tid, frame)
							}
						}
					}
				} else if pr.ExtraParamID != 0 {
					r.store.ensureExtTexture(res.Textures, uint16(pr.ExtraParamID), frame)
				}
			}
		}
		for pi := range plan.Passes {
			for _, tid := range plan.Passes[pi].EffectTex {
				if tid != 0 {
					r.store.ensureExtTexture(res.Textures, tid, frame)
				}
			}
		}
	}

	if !fullDamage && len(r.dirtyRects) == 0 {
		r.store.releaseExtMutexes()
		stats.UploadedBytes = r.store.frameUploaded
		stats.StagedCopies = r.store.frameCopies
		stats.PurgeableBytes = r.purgeableAmt
		stats.EncodeNS = time.Since(start).Nanoseconds()
		return stats, nil
	}

	r.store.acquireExtMutexes()
	renderErr := r.renderFrameScene(plan, res, scale, fullRect, frame, &stats)
	r.store.releaseExtMutexes()
	if renderErr != nil {
		if r.dev.IsLost() {
			return stats, r.dev.lostError()
		}
		return stats, renderErr
	}

	r.frameEncoded = true
	stats.UploadedBytes = r.store.frameUploaded
	stats.StagedCopies = r.store.frameCopies
	stats.PurgeableBytes = r.purgeableAmt
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}

// Present submits the rendered frame via DXGI Present1 (with dirty rects when
// partial damage applies) or flushes the offscreen context.
func (r *Renderer) Present() error {
	if r == nil || r.dev == nil {
		return gpu.ErrDeviceLost
	}
	r.dev.lockCtx()
	if r.dev.closed.Load() {
		r.frameEncoded = false
		r.dev.unlockCtx()
		return fmt.Errorf("%w: device is closed", gpu.ErrDeviceLost)
	}
	if r.dev.IsLost() {
		r.frameEncoded = false
		err := r.dev.lostError()
		r.dev.unlockCtx()
		return err
	}
	if r.minimized || r.width <= 0 || r.height <= 0 {
		r.frameEncoded = false
		r.dev.unlockCtx()
		return gpu.ErrFrameSkipped
	}
	if !r.isOffscreen && r.host != nil {
		if hw, hh, _ := r.host.Size(); hw <= 0 || hh <= 0 {
			r.minimized = true
			r.frameEncoded = false
			r.dev.unlockCtx()
			return gpu.ErrFrameSkipped
		}
	}
	if !r.frameEncoded {
		r.dev.unlockCtx()
		return nil
	}

	r.frameEncoded = false
	if r.isOffscreen {
		comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
		if r.fullFramesNeeded > 0 && r.fullDamage {
			r.fullFramesNeeded--
		}
		r.dev.unlockCtx()
		return nil
	}
	if r.swapChain1 == 0 {
		r.dev.unlockCtx()
		return nil
	}

	r.presentParams = DXGI_PRESENT_PARAMETERS{}
	if r.fullFramesNeeded == 0 && !r.fullDamage && len(r.dirtyRects) > 0 && len(r.dirtyRects) <= len(r.presentScratch) {
		for i, dr := range r.dirtyRects {
			r.presentScratch[i] = rectToD3D11(dr)
		}
		r.presentParams.DirtyRectsCount = uint32(len(r.dirtyRects))
		r.presentParams.PDirtyRects = uintptr(unsafe.Pointer(&r.presentScratch[0]))
	}
	wasLost := r.dev.lost.Load()
	syncInterval := uintptr(1)
	if os.Getenv("ETCH_UNCAPPED") == "1" {
		syncInterval = 0
	}
	hr := comCall3(r.swapChain1, vtblIDXGISwapChain1Present1, syncInterval, 0, uintptr(unsafe.Pointer(&r.presentParams)))
	r.waitedFrame = false
	if comFailed(hr) {
		if uint32(hr) == dxgiErrorWasStillDrawing {
			r.dev.unlockCtx()
			return gpu.ErrFrameSkipped
		}
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		newlyLost := !wasLost && r.dev.lost.Load()
		var err error
		if newlyLost || r.dev.IsLost() {
			err = r.dev.lostError()
		} else {
			err = hresultErr("IDXGISwapChain1::Present1", hr)
		}
		r.dev.unlockCtx()
		if newlyLost {
			r.dev.onDeviceLost()
		}
		return err
	}
	if uint32(hr) == dxgiStatusOccluded {
		r.dev.unlockCtx()
		return gpu.ErrFrameSkipped
	}
	if r.fullFramesNeeded > 0 && r.fullDamage {
		r.fullFramesNeeded--
	}
	sendFirst := r.host != nil && !r.firstSent
	if sendFirst {
		r.firstSent = true
	}
	r.dev.unlockCtx()

	if sendFirst {
		r.host.FirstFrame()
	}
	return nil
}

// Readback copies the offscreen RGBA8_UNORM render target into dst via a
// D3D11_USAGE_STAGING texture.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if r == nil || r.dev == nil || !r.isOffscreen {
		return 0, 0, 0, false
	}

	r.dev.lockCtx()
	wasLost := r.dev.lost.Load()
	defer func() {
		newlyLost := !wasLost && r.dev.lost.Load()
		r.dev.unlockCtx()
		if newlyLost {
			r.dev.onDeviceLost()
		}
	}()
	if r.targetTex == 0 || r.width <= 0 || r.height <= 0 || r.dev.closed.Load() || r.dev.IsLost() {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}

	if err := r.ensureReadbackTexture(); err != nil {
		return stride, r.width, r.height, false
	}

	ctx := r.dev.d3dCtx
	comCall2(ctx, vtblID3D11DeviceContextCopyResource, r.readbackTex, r.targetTex)

	r.mappedScratch = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(ctx, vtblID3D11DeviceContextMap, r.readbackTex, 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&r.mappedScratch))); comFailed(hr) {
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		return stride, r.width, r.height, false
	}
	srcPitch := int(r.mappedScratch.RowPitch)
	if r.mappedScratch.PData == 0 || srcPitch < stride {
		comCall2(ctx, vtblID3D11DeviceContextUnmap, r.readbackTex, 0)
		return stride, r.width, r.height, false
	}
	src := unsafe.Slice((*byte)(nativePtr(r.mappedScratch.PData)), (r.height-1)*srcPitch+stride)
	for y := 0; y < r.height; y++ {
		copy(dst[y*stride:(y+1)*stride], src[y*srcPitch:y*srcPitch+stride])
	}
	comCall2(ctx, vtblID3D11DeviceContextUnmap, r.readbackTex, 0)
	if r.frameEncoded && r.fullFramesNeeded > 0 && r.fullDamage {
		r.fullFramesNeeded--
	}
	r.frameEncoded = false
	return stride, r.width, r.height, true
}

// ExportOffscreenTexture exports the headless offscreen ID3D11Texture2D handle.
func (r *Renderer) ExportOffscreenTexture() (gpu.ExternalTextureDesc, bool) {
	if r == nil || r.dev == nil || !r.isOffscreen {
		return gpu.ExternalTextureDesc{}, false
	}
	r.dev.lockCtx()
	defer r.dev.unlockCtx()
	if r.targetTex == 0 || r.width <= 0 || r.height <= 0 || r.dev.closed.Load() || r.dev.IsLost() {
		return gpu.ExternalTextureDesc{}, false
	}
	comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
	fmtExt := gpu.TexFormatRGBA8Premul
	if r.pixelFmt == dxgiFormatB8G8R8A8Unorm {
		fmtExt = gpu.TexFormatBGRA8Premul
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleD3D11Texture,
		Width:         r.width,
		Height:        r.height,
		Format:        fmtExt,
		Premultiplied: true,
		BackendHint:   gpu.BackendD3D11,
		Handle:        r.targetTex,
	}, true
}

// ExportPassTexture returns a zero-copy ID3D11Texture2D descriptor for a PassExport target.
func (r *Renderer) ExportPassTexture(exportID uint16) (gpu.ExternalTextureDesc, bool) {
	if r == nil || r.dev == nil || exportID == 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	r.dev.lockCtx()
	defer r.dev.unlockCtx()
	if r.dev.closed.Load() || r.dev.IsLost() {
		return gpu.ExternalTextureDesc{}, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.tex == 0 || rt.w <= 0 || rt.h <= 0 {
		return gpu.ExternalTextureDesc{}, false
	}
	comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
	fmtExt := gpu.TexFormatRGBA8Premul
	if r.pixelFmt == dxgiFormatB8G8R8A8Unorm {
		fmtExt = gpu.TexFormatBGRA8Premul
	}
	return gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleD3D11Texture,
		Width:         rt.w,
		Height:        rt.h,
		Format:        fmtExt,
		Premultiplied: true,
		BackendHint:   gpu.BackendD3D11,
		Handle:        rt.tex,
	}, true
}

// ReadbackExportPass reads back a PassExport target as tightly-packed RGBA8 pixels.
func (r *Renderer) ReadbackExportPass(exportID uint16, dst []byte) (stride, width, height int, ok bool) {
	if r == nil || r.dev == nil || exportID == 0 {
		return 0, 0, 0, false
	}
	r.dev.lockCtx()
	wasLost := r.dev.lost.Load()
	defer func() {
		newlyLost := !wasLost && r.dev.lost.Load()
		r.dev.unlockCtx()
		if newlyLost {
			r.dev.onDeviceLost()
		}
	}()
	if r.dev.closed.Load() || r.dev.IsLost() {
		return 0, 0, 0, false
	}
	rt := r.exportRTs[exportID]
	if rt == nil || rt.tex == 0 || rt.w <= 0 || rt.h <= 0 {
		return 0, 0, 0, false
	}
	stride = rt.w * 4
	need := stride * rt.h
	if len(dst) < need {
		return stride, rt.w, rt.h, false
	}
	desc := D3D11_TEXTURE2D_DESC{
		Width:          uint32(rt.w),
		Height:         uint32(rt.h),
		MipLevels:      1,
		ArraySize:      1,
		Format:         r.pixelFmt,
		SampleDesc:     DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:          d3d11UsageStaging,
		CPUAccessFlags: d3d11CPUAccessRead,
	}
	var stTex uintptr
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&stTex))); comFailed(hr) || stTex == 0 {
		return stride, rt.w, rt.h, false
	}
	defer comRelease(stTex)

	ctx := r.dev.d3dCtx
	comCall2(ctx, vtblID3D11DeviceContextCopyResource, stTex, rt.tex)
	r.mappedScratch = D3D11_MAPPED_SUBRESOURCE{}
	if hr := comCall5(ctx, vtblID3D11DeviceContextMap, stTex, 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&r.mappedScratch))); comFailed(hr) {
		if IsDeviceRemoved(hr) {
			r.dev.markLostLocked()
		}
		return stride, rt.w, rt.h, false
	}
	srcPitch := int(r.mappedScratch.RowPitch)
	if r.mappedScratch.PData == 0 || srcPitch < stride {
		comCall2(ctx, vtblID3D11DeviceContextUnmap, stTex, 0)
		return stride, rt.w, rt.h, false
	}
	src := unsafe.Slice((*byte)(nativePtr(r.mappedScratch.PData)), (rt.h-1)*srcPitch+stride)
	for y := 0; y < rt.h; y++ {
		copy(dst[y*stride:(y+1)*stride], src[y*srcPitch:y*srcPitch+stride])
	}
	comCall2(ctx, vtblID3D11DeviceContextUnmap, stTex, 0)
	if r.pixelFmt == dxgiFormatB8G8R8A8Unorm {
		for off := 0; off+3 < need; off += 4 {
			dst[off], dst[off+2] = dst[off+2], dst[off]
		}
	}
	return stride, rt.w, rt.h, true
}

func (r *Renderer) ensureReadbackTexture() error {
	if r.readbackTex != 0 {
		return nil
	}
	desc := D3D11_TEXTURE2D_DESC{
		Width:          uint32(r.width),
		Height:         uint32(r.height),
		MipLevels:      1,
		ArraySize:      1,
		Format:         r.pixelFmt,
		SampleDesc:     DXGI_SAMPLE_DESC{Count: 1, Quality: 0},
		Usage:          d3d11UsageStaging,
		CPUAccessFlags: d3d11CPUAccessRead,
	}
	var tex uintptr
	if hr := comCall3(r.dev.d3dDev, vtblID3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex))); comFailed(hr) || tex == 0 {
		return devHResultErr(r.dev, "CreateTexture2D(Staging)", hr)
	}
	r.readbackTex = tex
	return nil
}

func (r *Renderer) releaseReadbackBytes() uint64 {
	var freed uint64
	if r.readbackTex != 0 {
		freed = uint64(max(r.width, 0)) * uint64(max(r.height, 0)) * 4
	}
	comRelease(r.readbackTex)
	r.readbackTex = 0
	return freed
}
