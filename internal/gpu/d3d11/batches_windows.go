//go:build windows

package d3d11

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func (r *Renderer) bindFrameState(slabs *slabStore) {
	ctx := r.dev.d3dCtx
	comCall1(ctx, vtblID3D11DeviceContextIASetInputLayout, r.dev.primIdxLayout)
	r.vbScratch = slabs.primIdxBuf()
	r.vbStride = 4
	r.vbOffset = 0
	comCall5(
		ctx,
		vtblID3D11DeviceContextIASetVertexBuffers,
		0,
		1,
		uintptr(unsafe.Pointer(&r.vbScratch)),
		uintptr(unsafe.Pointer(&r.vbStride)),
		uintptr(unsafe.Pointer(&r.vbOffset)),
	)
	comCall1(ctx, vtblID3D11DeviceContextIASetPrimitiveTopology, d3d11PrimitiveTopologyTriangleStrip)

	r.vsCBScratch = slabs.frameCB.buf
	comCall3(ctx, vtblID3D11DeviceContextVSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&r.vsCBScratch)))

	r.psCBs = [2]uintptr{slabs.frameCB.buf, slabs.blurCB.buf}
	comCall3(ctx, vtblID3D11DeviceContextPSSetConstantBuffers, 0, 2, uintptr(unsafe.Pointer(&r.psCBs[0])))

	r.vsSRVs = [3]uintptr{slabs.activePrimsSRV(), slabs.activeLayersSRV(), slabs.activeParamsSRV()}
	comCall3(ctx, vtblID3D11DeviceContextVSSetShaderResources, 0, 3, uintptr(unsafe.Pointer(&r.vsSRVs[0])))

	r.psSRVs = [5]uintptr{
		slabs.activePrimsSRV(),
		slabs.activeLayersSRV(),
		slabs.activeParamsSRV(),
		slabs.activeClipsSRV(),
		slabs.activeBrushesSRV(),
	}
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 0, 5, uintptr(unsafe.Pointer(&r.psSRVs[0])))
	r.srvScratch = slabs.activeGradStopsSRV()
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 7, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	r.srvScratch = slabs.activeXforms3DSRV()
	comCall3(ctx, vtblID3D11DeviceContextVSSetShaderResources, 8, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 8, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
	if cs := slabs.activeCurveShapesSRV(); cs != 0 {
		r.curveSRVs = [4]uintptr{
			cs,
			slabs.activeCurveSegsSRV(),
			slabs.activeCurveBandsSRV(),
			slabs.activeCurveIndicesSRV(),
		}
		comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 11, 4, uintptr(unsafe.Pointer(&r.curveSRVs[0])))
	}

	r.samplers = [2]uintptr{r.dev.samplerLinear, r.dev.samplerPoint}
	comCall3(ctx, vtblID3D11DeviceContextPSSetSamplers, 0, 2, uintptr(unsafe.Pointer(&r.samplers[0])))
}

func (r *Renderer) clearDirtyRects(st *renderStateCache) {
	if len(r.dirtyRects) == 0 {
		return
	}
	if r.dev.d3dCtx1 != 0 && r.dev.hasClearView {
		for i, dr := range r.dirtyRects {
			r.presentScratch[i] = rectToD3D11(dr)
		}
		comCall4(
			r.dev.d3dCtx1,
			vtblID3D11DeviceContext1ClearView,
			r.targetRTV,
			uintptr(unsafe.Pointer(&r.clearZero[0])),
			uintptr(unsafe.Pointer(&r.presentScratch[0])),
			uintptr(len(r.dirtyRects)),
		)
		return
	}
	ctx := r.dev.d3dCtx
	st.setInputLayout(ctx, 0)
	st.setVS(ctx, r.dev.vsFullscreen)
	st.setPS(ctx, r.dev.psZeroClear)
	st.setBlend(ctx, r.dev.blendDisabled)
	st.setDSSIfChanged(ctx, r.dev.dssDisabled)
	for _, dr := range r.dirtyRects {
		st.setScissor(r, dr)
		comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
	}
}

func (r *Renderer) resolveClipMaskSRV(hasShapeAtlas bool, layer scene.LayerGPU, clips []scene.ClipNodeGPU) (srv uintptr, hasMask uint32) {
	if hasShapeAtlas {
		if page, ok := gpu.ResolveClipMaskPage(layer, clips); ok {
			if s := r.store.atlasSRV(scene.AtlasShape, page); s != 0 {
				return s, 1
			}
		}
	}
	return r.store.ensureWhiteSRV(), 0
}

func (r *Renderer) batchSRV(batch scene.DrawBatch) uintptr {
	switch batch.Shader {
	case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
		return r.store.atlasSRV(batch.AtlasKind, uint16(batch.AtlasPage))
	case scene.ShaderClipMask:
		return r.store.atlasSRV(scene.AtlasShape, uint16(batch.AtlasPage))
	case scene.ShaderImage:
		if batch.AtlasKind == scene.ImageSourceExternal {
			if ext := r.store.extTexture(uint16(batch.AtlasPage)); ext != nil {
				return ext.srv
			}
			return 0
		}
		return r.store.imageSRV(uint16(batch.AtlasPage))
	default:
		return 0
	}
}

func batchRequiresSRV(s scene.ShaderClass) bool {
	return s == scene.ShaderGlyphMask || s == scene.ShaderGlyphColor ||
		s == scene.ShaderGlyphSubpixel || s == scene.ShaderImage ||
		s == scene.ShaderClipMask
}

func (r *Renderer) encodeBatches(
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	fullRect image.Rectangle,
	tv *d3dTargetView,
	batches []scene.DrawBatch,
	st *renderStateCache,
	stats *gpu.FrameStats,
) error {
	ctx := r.dev.d3dCtx
	tvFull := image.Rect(0, 0, tv.w, tv.h)
	for i := 0; i < len(batches); {
		batch := batches[i]
		if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
			i++
			continue
		}
		layer := plan.Layers[batch.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			i++
			continue
		}

		clipSRV, hasClipMask := st.whiteSRV, uint32(0)
		if st.hasA8Clips {
			clipSRV, hasClipMask = r.resolveClipMaskSRV(true, layer, plan.Clips)
		}

		batchClipWorld := fullRect
		if batch.Clip != scene.ClipNone {
			cb := layer.ClipBounds
			if cb[2] <= 0 || cb[3] <= 0 {
				if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
					batchClipWorld = fullRect
				} else {
					i++
					continue
				}
			} else {
				batchClipWorld = image.Rect(
					int(math.Floor(float64(cb[0]*scale))),
					int(math.Floor(float64(cb[1]*scale))),
					int(math.Ceil(float64((cb[0]+cb[2])*scale))),
					int(math.Ceil(float64((cb[1]+cb[3])*scale))),
				)
			}
		}
		batchClip := batchClipWorld.Sub(image.Pt(tv.originX, tv.originY)).Intersect(tvFull)
		if batchClip.Empty() {
			i++
			continue
		}

		if batch.Shader == scene.ShaderBackdropBlur {
			startIdx := int(batch.Range.Start)
			endIdx := startIdx + int(batch.Range.Count)
			for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
				p := plan.Primitives[pIdx]
				rendered, err := r.encodeBackdropBlurOn(p, layer, plan.Params, plan.Transforms3D, scale, batchClip, tv, clipSRV, hasClipMask, st)
				if err != nil {
					return err
				}
				if rendered {
					stats.BlurPasses++
					stats.Draws++
					stats.Instances++
				}
			}
			i++
			continue
		}

		srv := r.batchSRV(batch)
		if batchRequiresSRV(batch.Shader) && srv == 0 {
			i++
			continue
		}

		imgA8 := uint32(0)
		var uvSRV uintptr
		isExtNV12 := false
		isCustom := false
		var customVS, customPS, customBlend uintptr
		if batch.Shader == scene.ShaderCustom {
			if res.Materials == nil {
				i++
				continue
			}
			matEntry, ok := res.Materials.Get(uint16(batch.AtlasPage))
			if !ok {
				i++
				continue
			}
			var err error
			customPS, customBlend, err = r.dev.customPixelShader(matEntry)
			if err != nil {
				return err
			}
			if customPS == 0 {
				i++
				continue
			}
			customVS = r.dev.vsCustom
			isCustom = true
			var texIDs [4]uint16
			var blurRadiusDIP float32
			if int(batch.Range.Start) < len(plan.Primitives) {
				pr := plan.Primitives[batch.Range.Start]
				if pr.Flags&scene.PrimFlagCustomBinding != 0 {
					bid := int(pr.ExtraParamID)
					if bid > 0 && bid < len(plan.CustomBindings) {
						cb := plan.CustomBindings[bid]
						texIDs = cb.Tex
						blurRadiusDIP = cb.BackdropBlur
					}
				} else {
					texIDs[0] = uint16(pr.ExtraParamID)
				}
				if matEntry.Desc.ReadsBackdrop {
					var bdLayer scene.LayerGPU
					if int(pr.LayerID) < len(plan.Layers) {
						bdLayer = plan.Layers[pr.LayerID]
					}
					bdRT, err := r.captureBackdropCustomOn(pr, bdLayer, plan.Transforms3D, scale, blurRadiusDIP, tv, st, stats)
					if err != nil {
						return err
					}
					if bdRT != nil {
						srv = bdRT.srv
					}
				}
			}
			if srv == 0 && texIDs[0] != 0 {
				if ext := r.store.extTexture(texIDs[0]); ext != nil {
					srv = ext.srv
				}
			}
			if srv == 0 {
				srv = r.store.ensureZeroSRV()
			}
			zeroSRV := r.store.ensureZeroSRV()
			for slot := 1; slot < gpu.MaxCustomTextures; slot++ {
				s := zeroSRV
				if tid := texIDs[slot]; tid != 0 {
					if ext := r.store.extTexture(tid); ext != nil && ext.srv != 0 {
						s = ext.srv
					}
				}
				r.customSRVs[slot-1] = s
			}
			uvSRV = r.customSRVs[0]
		} else if batch.Shader == scene.ShaderImage {
			if batch.AtlasKind == scene.ImageSourceExternal {
				if ext := r.store.extTexture(uint16(batch.AtlasPage)); ext != nil && ext.isNV12 {
					isExtNV12 = true
					uvSRV = ext.srvUV
					imgA8 = uint32(ext.cs&3) | (uint32(ext.rng&1) << 2)
				}
			} else if r.store.imageIsA8(uint16(batch.AtlasPage)) {
				imgA8 = 1
			}
		}
		if err := r.updateFrameCBIfNeeded(st, float32(tv.w), float32(tv.h), float32(tv.originX), float32(tv.originY), imgA8, hasClipMask); err != nil {
			return err
		}
		if clipSRV != 0 && clipSRV != st.boundClipSRV {
			r.srvScratch = clipSRV
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 6, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			st.boundClipSRV = clipSRV
		}

		rangeStart := batch.Range.Start
		rangeCount := batch.Range.Count
		i++

		if batch.Clip == scene.ClipStencil && tv.dsv != 0 {
			if !tv.stencilCleared || tv.stencilRef == 255 {
				if !tv.stencilCleared && r.dev.d3dCtx1 != 0 {
					comCall1(r.dev.d3dCtx1, vtblID3D11DeviceContext1DiscardView, tv.dsv)
				}
				r.clearStencilZeroOn(tv, st)
				tv.stencilCleared = true
				tv.stencilRef = 0
			}
			tv.stencilRef++

			st.setInputLayout(ctx, r.dev.primIdxLayout)
			vsStencil := r.dev.vsQuad
			if batch.Shader == scene.ShaderSDF || batch.Shader == scene.ShaderSDFRich {
				vsStencil = r.dev.vsSDF
			}
			st.setVS(ctx, vsStencil)
			st.setPS(ctx, r.dev.psStencilWrite)
			st.setBlend(ctx, r.dev.blendNoColorWrite)
			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilWrite, uintptr(tv.stencilRef))
			st.boundDSS = r.dev.dssStencilWrite

			for _, dr := range tv.dirtyRects {
				area := batchClip.Intersect(dr)
				if area.Empty() {
					continue
				}
				st.setScissor(r, area)
				comCall4(ctx, vtblID3D11DeviceContextDrawInstanced, 4, uintptr(rangeCount), 0, uintptr(rangeStart))
			}

			comCall2(ctx, vtblID3D11DeviceContextOMSetDepthStencilState, r.dev.dssStencilTest, uintptr(tv.stencilRef))
			st.boundDSS = r.dev.dssStencilTest
		} else {
			st.setDSSIfChanged(ctx, r.dev.dssDisabled)
		}

		st.setInputLayout(ctx, r.dev.primIdxLayout)
		vs, ps, blend := r.dev.shaderPairForClass(batch.Shader)
		if isCustom {
			vs, ps, blend = customVS, customPS, customBlend
		} else if isExtNV12 {
			ps = r.dev.psImageYCbCr
		}
		st.setVS(ctx, vs)
		st.setPS(ctx, ps)
		st.setBlend(ctx, blend)
		if srv != 0 && srv != st.boundSRV {
			r.srvScratch = srv
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 5, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			st.boundSRV = srv
		}
		if isCustom {
			wantSamp := r.dev.samplerLinear
			if int(batch.Range.Start) < len(plan.Primitives) && plan.Primitives[batch.Range.Start].Flags&scene.PrimFlagFilterNearest != 0 {
				wantSamp = r.dev.samplerPoint
			}
			r.srvScratch = wantSamp
			comCall3(ctx, vtblID3D11DeviceContextPSSetSamplers, 2, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
		}
		if isCustom {
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 15, 3, uintptr(unsafe.Pointer(&r.customSRVs[0])))
			st.boundUVSRV = r.customSRVs[0]
		} else if isExtNV12 && uvSRV != 0 && uvSRV != st.boundUVSRV {
			r.srvScratch = uvSRV
			comCall3(ctx, vtblID3D11DeviceContextPSSetShaderResources, 15, 1, uintptr(unsafe.Pointer(&r.srvScratch)))
			st.boundUVSRV = uvSRV
		}

		for _, dr := range tv.dirtyRects {
			area := batchClip.Intersect(dr)
			if area.Empty() {
				continue
			}
			st.setScissor(r, area)
			comCall4(ctx, vtblID3D11DeviceContextDrawInstanced, 4, uintptr(rangeCount), 0, uintptr(rangeStart))
			stats.Draws++
			stats.Instances += rangeCount
			if isCustom {
				stats.CustomDraws += rangeCount
			}
		}
	}
	return nil
}

func (r *Renderer) clearStencilZeroOn(tv *d3dTargetView, st *renderStateCache) {
	ctx := r.dev.d3dCtx
	st.setInputLayout(ctx, 0)
	st.setVS(ctx, r.dev.vsFullscreen)
	st.setPS(ctx, 0)
	st.setBlend(ctx, r.dev.blendNoColorWrite)
	st.setDSSIfChanged(ctx, r.dev.dssStencilClear)
	st.setScissor(r, image.Rect(0, 0, tv.w, tv.h))
	comCall2(ctx, vtblID3D11DeviceContextDraw, 3, 0)
}
