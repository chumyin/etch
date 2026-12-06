//go:build windows

package d3d11

import (
	"fmt"
	"image"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

type d3dOverlayState struct {
	slabs        slabStore
	store        *textureStore
	atlasSync    gpu.AtlasSync
	dirtyScratch [32]image.Rectangle
}

func newD3DOverlayState(dev *Device) (*d3dOverlayState, error) {
	slabs, err := newSlabStore(dev)
	if err != nil {
		return nil, err
	}
	return &d3dOverlayState{
		slabs: slabs,
		store: newTextureStore(dev),
	}, nil
}

func (o *d3dOverlayState) destroy() {
	if o == nil {
		return
	}
	o.slabs.destroy()
	if o.store != nil {
		o.store.destroy()
		o.store = nil
	}
}

// ResetSession discards session-scoped D3D11 caches (atlases, cached images,
// transient blur/pass RTs, slab sync state, and swapchain damage history) while
// keeping the D3D11 device, PSOs, and swapchain warm.
func (r *Renderer) ResetSession() {
	if r == nil || r.dev == nil {
		return
	}
	r.dev.lockCtx()
	defer r.dev.unlockCtx()

	if r.dev.d3dCtx != 0 && !r.dev.closed.Load() {
		comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextClearState)
		comCall0(r.dev.d3dCtx, vtblID3D11DeviceContextFlush)
	}
	r.releaseBlurPyramidBytes()
	r.releaseBlurSourceBytes()
	r.releaseElemBlurPyramidBytes()
	r.releaseDstSnapBytes()
	r.releasePassPoolBytes()
	r.atlasSync.Reset()
	if r.store != nil {
		r.store.resetSession()
	}
	r.slabs.invalidateAll()
	r.resetFullFramesNeeded()
	r.frameEncoded = false
	r.dirtyRects = r.dirtyRects[:0]
}

// RenderOverlay composites a host-owned secondary FramePlan and isolated
// Resources onto the active D3D11 render target between Render and Present
// without clearing previous pixels or sharing app atlas/slab state.
func (r *Renderer) RenderOverlay(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	start := time.Now()
	var stats gpu.FrameStats
	if r == nil || r.dev == nil {
		return stats, gpu.ErrDeviceLost
	}
	if plan == nil || len(plan.Batches) == 0 {
		return stats, nil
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
	if r.minimized || r.width <= 0 || r.height <= 0 || r.targetRTV == 0 {
		return stats, gpu.ErrFrameSkipped
	}

	scale := plan.Scale
	if scale <= 0 {
		scale = r.scale
	}
	if scale <= 0 {
		scale = 1
	}

	if r.overlay == nil {
		ov, err := newD3DOverlayState(r.dev)
		if err != nil {
			if r.dev.IsLost() {
				return stats, r.dev.lostError()
			}
			return stats, err
		}
		r.overlay = ov
	}
	ov := r.overlay

	fullRect := image.Rect(0, 0, r.width, r.height)
	ovDirty := ov.dirtyScratch[:0]
	if plan.FullDamage || len(plan.DamageRects) == 0 {
		ovDirty = append(ovDirty, fullRect)
		stats.FullDamage = true
	} else {
		for _, dr := range plan.DamageRects {
			clamped := dr.Intersect(fullRect)
			if clamped.Empty() {
				continue
			}
			if clamped == fullRect || len(ovDirty) >= len(ov.dirtyScratch) {
				ovDirty = append(ovDirty[:0], fullRect)
				stats.FullDamage = true
				break
			}
			ovDirty = append(ovDirty, clamped)
		}
	}
	if len(ovDirty) == 0 {
		return stats, nil
	}
	stats.DamageRects = uint32(len(ovDirty))

	frame := r.frameSeq.Add(1)
	if err := ov.slabs.sync(plan, frame); err != nil {
		if r.dev.IsLost() {
			return stats, r.dev.lostError()
		}
		return stats, err
	}
	ov.store.beginFrame()
	ov.store.sweepEvictedImages(res.Images)
	ov.atlasSync.Sync(res, ov.store)
	if res.Images != nil && plan.Flags&scene.PlanHasImages != 0 {
		var prevImgID uint16
		for i := range plan.Batches {
			if plan.Batches[i].Shader == scene.ShaderImage {
				imgID := uint16(plan.Batches[i].AtlasPage)
				if imgID != prevImgID {
					ov.store.ensureImage(res.Images, imgID, frame)
					prevImgID = imgID
				}
			}
		}
	}

	prevStore := r.store
	prevFU := r.fu
	prevDirty := r.dirtyRects

	r.store = ov.store
	r.dirtyRects = ovDirty
	r.fu = FrameUniforms{
		ViewportW:    float32(r.width),
		ViewportH:    float32(r.height),
		Scale:        scale,
		ParamCount:   uint32(len(plan.Params)),
		ClipCount:    uint32(len(plan.Clips)),
		BrushCount:   uint32(len(plan.Brushes)),
		StopCount:    uint32(len(plan.GradientStops)),
		Xform3DCount: uint32(len(plan.Transforms3D)),
	}

	err := ov.slabs.frameCB.update(r.dev, unsafe.Pointer(&r.fu), uint32(unsafe.Sizeof(r.fu)))
	if err == nil {
		needStencil := plan.Flags&scene.PlanHasStencil != 0
		if needStencil {
			r.ensureStencil()
		}
		r.bindFrameState(&ov.slabs)

		ctx := r.dev.d3dCtx
		var st renderStateCache
		st.boundInputLayout = r.dev.primIdxLayout
		st.boundViewportW = float32(r.width)
		st.boundViewportH = float32(r.height)
		st.hasA8Clips = res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0
		st.needStencil = needStencil
		st.slabs = &ov.slabs
		if wsrv := r.store.ensureWhiteSRV(); wsrv != 0 {
			r.srvScratch = wsrv
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			st.boundClipSRV = wsrv
			st.whiteSRV = wsrv
		}

		rootTV := r.rootTargetView()
		err = r.bindTargetView(&rootTV, needStencil && rootTV.dsv != 0, &st)
		if err == nil {
			err = r.encodeBatches(plan, res, scale, fullRect, &rootTV, plan.Batches, &st, &stats)
			r.releaseCustomBackdropPoolMarks()
		}
		if rootTV.stencilCleared && rootTV.dsv != 0 && r.dev.d3dCtx1 != 0 {
			comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, rootTV.dsv)
		}
	}

	stats.UploadedBytes = ov.store.frameUploaded
	stats.StagedCopies = ov.store.frameCopies

	r.store = prevStore
	r.fu = prevFU

	if err != nil {
		r.dirtyRects = prevDirty
		if r.dev.IsLost() {
			return stats, r.dev.lostError()
		}
		return stats, err
	}

	merged := r.dirtyScratch[:0]
	for _, dr := range prevDirty {
		if !dr.Empty() && len(merged) < len(r.presentScratch) && len(merged) < len(r.dirtyScratch) {
			merged = append(merged, dr)
		}
	}
	for _, dr := range ovDirty {
		if len(merged) >= len(r.presentScratch) || len(merged) >= len(r.dirtyScratch) {
			merged = append(merged[:0], fullRect)
			r.fullDamage = true
			break
		}
		merged = append(merged, dr)
	}
	r.dirtyRects = merged
	r.frameEncoded = true
	stats.EncodeNS = time.Since(start).Nanoseconds()
	return stats, nil
}
