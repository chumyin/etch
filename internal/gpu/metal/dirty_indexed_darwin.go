//go:build darwin

package metal

import (
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func dirtyRectsDisjoint(rects []image.Rectangle) bool {
	if len(rects) <= 1 || len(rects) > 64 {
		return false
	}
	for i := 0; i < len(rects); i++ {
		for j := i + 1; j < len(rects); j++ {
			if rects[i].Overlaps(rects[j]) {
				return false
			}
		}
	}
	return true
}

func (r *Renderer) encodeDirtyIndexedBatches(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	batches []scene.DrawBatch,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
	targetRect, damageUnion image.Rectangle,
	fullScissor mtlScissorRect,
	hasDamageUnion, hasA8Clips bool,
	lastClipLayerID *scene.LayerID,
	lastBatchClip *image.Rectangle,
	hasClipCache *bool,
) (id, error) {
	ind := &r.indirect
	indices := ind.dirtyIndicesCPU[:0]
	depths := ind.dirtyDepthsCPU[:0]
	steps := ind.dirtySteps[:0]

	perDisjointDR := len(r.dirtyRects) > 1 && plan.Flags&scene.PlanHasBlur == 0 && dirtyRectsDisjoint(r.dirtyRects)
	largeSDFPxThreshold := int(256 * 256)
	if scale > 1 {
		largeSDFPxThreshold = int(256.0 * 256.0 * scale * scale)
	}

	var cur dirtyBatchStep
	hasCur := false

	flushCur := func() {
		if !hasCur {
			return
		}
		if cur.batchCount <= 1 {
			indices = indices[:cur.start]
			depths = depths[:cur.start]
			steps = append(steps, dirtyBatchStep{
				isRaw:    true,
				rawIdx:   cur.firstBatch,
				singleDR: cur.singleDR,
				drIdx:    cur.drIdx,
			})
		} else {
			steps = append(steps, cur)
		}
		hasCur = false
		cur = dirtyBatchStep{}
	}

	appendBatchPrims := func(b scene.DrawBatch, batchIdx int, isOpaque bool) uint32 {
		start := b.Range.Start
		cnt := b.Range.Count
		var order uint32
		hasDepth := t.needDepth && t.depthStep > 0 && batchIdx < len(t.orders)
		if hasDepth {
			order = t.orders[batchIdx]
		}
		if isOpaque {
			for k := int(cnt) - 1; k >= 0; k-- {
				indices = append(indices, start+uint32(k))
				if hasDepth {
					ord := float32(order + uint32(k))
					depths = append(depths, 1.0-(ord+1.0)*t.depthStep)
				} else {
					depths = append(depths, 0)
				}
			}
			return cnt
		}
		for k := uint32(0); k < cnt; k++ {
			indices = append(indices, start+k)
			if hasDepth {
				ord := float32(order + k)
				depths = append(depths, 1.0-(ord+1.0)*t.depthStep)
			} else {
				depths = append(depths, 0)
			}
		}
		return cnt
	}

	gatherPass := func(singleDR bool, singleDRIdx int) {
		var onlyDR image.Rectangle
		if singleDR {
			onlyDR = r.dirtyRects[singleDRIdx]
		}
		for i := 0; i < len(batches); i++ {
			batch := batches[i]
			if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
				continue
			}
			layer := plan.Layers[batch.LayerID]
			if !layer.Visible() || layer.Opacity <= 0 {
				continue
			}
			if batch.Shader != scene.ShaderBackdropBlur && batch.Flags&scene.BatchFlagUnbounded == 0 &&
				i < len(t.batchBounds) && !layer.IsTransform3D() {
				if singleDR {
					if sr, ok := batchScreenRect(t.batchBounds[i], false, layer, scale, targetRect); !ok || !sr.Overlaps(onlyDR) {
						continue
					}
				} else if hasDamageUnion {
					if sr, ok := batchScreenRect(t.batchBounds[i], false, layer, scale, targetRect); !ok || !sr.Overlaps(damageUnion) {
						continue
					}
				}
			}

			var hasClipMask uint32
			if hasA8Clips {
				_, hasClipMask = r.resolveClipMaskTex(true, layer, plan.Clips)
			}

			batchClip := targetRect
			if batch.Clip != scene.ClipNone && !t.skipClip {
				if *hasClipCache && batch.LayerID == *lastClipLayerID {
					batchClip = *lastBatchClip
				} else {
					cb := layer.ClipBounds
					if cb[2] <= 0 || cb[3] <= 0 {
						if !layer.HasClipChain() && layer.ClipTier() == scene.ClipA8Mask && hasClipMask == 0 {
							batchClip = targetRect
						} else {
							continue
						}
					} else {
						batchClip = image.Rect(
							int(math.Floor(float64(cb[0]*scale))),
							int(math.Floor(float64(cb[1]*scale))),
							int(math.Ceil(float64((cb[0]+cb[2])*scale))),
							int(math.Ceil(float64((cb[1]+cb[3])*scale))),
						).Intersect(targetRect)
					}
					*lastClipLayerID = batch.LayerID
					*lastBatchClip = batchClip
					*hasClipCache = true
				}
				if batchClip.Empty() {
					continue
				}
			}

			if batch.Shader == scene.ShaderBackdropBlur ||
				batch.Shader == scene.ShaderCustom ||
				batch.Shader == scene.ShaderClipMask ||
				batch.Shader == scene.ShaderGlyphSubpixel ||
				(batch.Shader == scene.ShaderImage && batch.AtlasKind != scene.ImageSourceCache) ||
				(t.needDepth && t.orders == nil) {
				flushCur()
				steps = append(steps, dirtyBatchStep{
					isRaw:    true,
					rawIdx:   i,
					singleDR: singleDR,
					drIdx:    uint16(singleDRIdx),
				})
				continue
			}

			var tex id
			switch batch.Shader {
			case scene.ShaderGlyphMask, scene.ShaderGlyphColor:
				tex = r.store.atlasTexture(batch.AtlasKind, uint16(batch.AtlasPage))
				if tex == 0 {
					continue
				}
			case scene.ShaderImage:
				tex = r.store.imageTexture(uint16(batch.AtlasPage))
				if tex == 0 {
					continue
				}
			}

			runUnbounded := batch.Flags&scene.BatchFlagUnbounded != 0 || i >= len(t.batchBounds)
			var runBounds geom.RectF
			if !runUnbounded {
				runBounds = t.batchBounds[i]
			}
			cullClip, ok := batchScreenRect(runBounds, runUnbounded, layer, scale, batchClip)
			if !ok {
				continue
			}

			var drMask uint64
			if singleDR {
				if cullClip.Intersect(onlyDR).Empty() {
					continue
				}
				drMask = 1 << singleDRIdx
			} else {
				for di, dr := range r.dirtyRects {
					if !cullClip.Intersect(dr).Empty() {
						if di < 63 {
							drMask |= 1 << di
						} else {
							drMask |= 1 << 63
						}
					}
				}
				if drMask == 0 {
					continue
				}
			}

			isOpaque := t.needDepth && batch.Flags&scene.BatchFlagOpaque != 0
			if batch.Flags&scene.BatchFlag3D != 0 ||
				hasClipMask != 0 ||
				batch.Clip == scene.ClipStencil ||
				batch.Clip == scene.ClipA8Mask ||
				((batch.Shader == scene.ShaderGlyphMask || batch.Shader == scene.ShaderGlyphColor || batch.Shader == scene.ShaderImage) && batch.AtlasPage >= 64) ||
				(batch.Shader == scene.ShaderGlyphMask && batch.AtlasKind != scene.AtlasMask) ||
				(!t.skipClip && !isOpaque && !scene.LayerClipSupportsInlineEval(layer, plan.Clips)) ||
				(isOpaque && !t.skipClip && batch.Clip != scene.ClipNone && batch.Clip != scene.ClipScissor) {
				flushCur()
				steps = append(steps, dirtyBatchStep{
					isRaw:    true,
					rawIdx:   i,
					singleDR: singleDR,
					drIdx:    uint16(singleDRIdx),
				})
				continue
			}

			var gKind dirtyGroupKind
			switch {
			case isOpaque:
				gKind = dirtyGroupOpaque
			case batch.Shader == scene.ShaderSDF:
				areaPx := int64(cullClip.Dx()) * int64(cullClip.Dy())
				if singleDR {
					inter := cullClip.Intersect(onlyDR)
					areaPx = int64(inter.Dx()) * int64(inter.Dy())
				} else if areaPx == 0 || runUnbounded || areaPx >= int64(largeSDFPxThreshold) {
					areaPx = int64(largeSDFPxThreshold)
				}
				if areaPx >= int64(largeSDFPxThreshold) || runUnbounded {
					gKind = dirtyGroupSDFOnly
				} else {
					gKind = dirtyGroupUI
				}
			case batch.Shader == scene.ShaderGlyphMask:
				gKind = dirtyGroupUI
			default:
				gKind = dirtyGroupSameShader
			}

			inlineClip := !t.skipClip && !isOpaque && (batch.Clip != scene.ClipNone || layer.ClipTier() != scene.ClipNone || layer.HasClipChain())

			canMerge := false
			if hasCur && cur.groupKind == gKind && cur.drMask == drMask && cur.hasClip == inlineClip {
				switch gKind {
				case dirtyGroupOpaque:
					canMerge = (batch.Clip == scene.ClipNone && cur.clip == scene.ClipNone && !layer.HasClipChain() && layer.ClipTier() == scene.ClipNone) ||
						(batch.Clip == scene.ClipScissor && cur.clip == scene.ClipScissor && batch.LayerID == cur.layerID)
				case dirtyGroupSDFOnly, dirtyGroupUI:
					canMerge = true
				case dirtyGroupSameShader:
					canMerge = cur.shader == batch.Shader && cur.atlasKind == batch.AtlasKind
				}
			}
			if !canMerge {
				flushCur()
				cur = dirtyBatchStep{
					firstBatch: i,
					groupKind:  gKind,
					shader:     batch.Shader,
					atlasKind:  batch.AtlasKind,
					clip:       batch.Clip,
					layerID:    batch.LayerID,
					hasClip:    inlineClip,
					singleDR:   singleDR,
					drIdx:      uint16(singleDRIdx),
					drMask:     drMask,
					clipRect:   batchClip,
					cullRect:   cullClip,
					start:      uint32(len(indices)),
				}
				hasCur = true
			} else {
				cur.clipRect = cur.clipRect.Union(batchClip)
				cur.cullRect = cur.cullRect.Union(cullClip)
			}

			cur.batchCount++
			cur.count += appendBatchPrims(batch, i, isOpaque)
			switch batch.Shader {
			case scene.ShaderSDF:
				cur.hasSDF = true
			case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderImage:
				page := uint16(batch.AtlasPage)
				hadPage := cur.hasGlyph || (cur.groupKind == dirtyGroupSameShader && cur.batchCount > 1)
				if batch.Shader == scene.ShaderGlyphMask {
					hadPage = cur.hasGlyph
					cur.hasGlyph = true
				}
				if !hadPage {
					cur.firstPage = page
				} else if page != cur.firstPage {
					cur.multiPage = true
				}
				cur.pages |= uint64(1) << page
			}
		}
		flushCur()
	}

	if perDisjointDR {
		for di := range r.dirtyRects {
			gatherPass(true, di)
		}
	} else {
		gatherPass(false, 0)
	}

	ind.dirtyIndicesCPU = indices
	ind.dirtyDepthsCPU = depths
	ind.dirtySteps = steps

	if len(steps) == 0 {
		return enc, nil
	}

	var base uint32
	sl := &ind.slots[r.curSlot]
	if nIdx := len(indices); nIdx > 0 {
		base = sl.dirtyCursor
		sl.ensureDirtyRoom(r.dev.mtlDev, base+uint32(nIdx))
		copy(unsafe.Slice((*uint32)(sl.dirtyIndices.ptr), int(base)+nIdx)[base:], indices)
		copy(unsafe.Slice((*float32)(sl.dirtyDepths.ptr), int(base)+nIdx)[base:], depths)
		sl.dirtyCursor = base + uint32(nIdx)
	}

	slabs := t.slabs
	if slabs == nil {
		slabs = &r.slabs
	}

	savedDirtyRects := r.dirtyRects
	for si := range steps {
		step := steps[si]
		if step.isRaw {
			if step.singleDR {
				r.dirtyRects = savedDirtyRects[step.drIdx : step.drIdx+1]
			}
			var err error
			enc, _, err = r.encodeSingleBatch(
				cmd, enc, t, st, step.rawIdx, batches, plan, res, scale, frame, stats,
				targetRect, damageUnion, fullScissor, hasDamageUnion, hasA8Clips,
				lastClipLayerID, lastBatchClip, hasClipCache, false,
			)
			r.dirtyRects = savedDirtyRects
			if err != nil {
				return enc, err
			}
			continue
		}

		isOpaque := step.groupKind == dirtyGroupOpaque
		var kind psoKind
		var tex id
		useBindless := false

		switch step.groupKind {
		case dirtyGroupOpaque:
			kind = psoSolidOpaqueIndexed
		case dirtyGroupSDFOnly:
			kind = psoRectShadowIndexed
		case dirtyGroupUI:
			if step.hasSDF && step.hasGlyph {
				if step.multiPage {
					kind = psoUIBatchBindlessIndexed
					useBindless = true
				} else {
					kind = psoUIBatchIndexed
					tex = r.store.atlasTexture(scene.AtlasMask, step.firstPage)
				}
			} else if step.hasGlyph {
				if step.multiPage {
					kind = psoGlyphMaskBindlessIndexed
					useBindless = true
				} else {
					kind = psoGlyphMaskIndexed
					tex = r.store.atlasTexture(scene.AtlasMask, step.firstPage)
				}
			} else {
				kind = psoRectShadowIndexed
			}
		case dirtyGroupSameShader:
			switch step.shader {
			case scene.ShaderSDFRich:
				kind = psoSDFRichIndexed
			case scene.ShaderCurve:
				kind = psoCurveIndexed
			case scene.ShaderGlyphColor:
				if step.multiPage {
					kind = psoGlyphColorBindlessIndexed
					useBindless = true
				} else {
					kind = psoGlyphColorIndexed
					tex = r.store.atlasTexture(step.atlasKind, step.firstPage)
				}
			case scene.ShaderImage:
				if step.multiPage {
					kind = psoImageBindlessIndexed
					useBindless = true
				} else {
					kind = psoImageIndexed
					tex = r.store.imageTexture(step.firstPage)
				}
			}
		}

		if useBindless {
			for s := range 64 {
				if step.pages&(uint64(1)<<s) != 0 {
					var pt id
					if step.shader == scene.ShaderImage && step.groupKind == dirtyGroupSameShader {
						pt = r.store.imageTexture(uint16(s))
					} else {
						ak := scene.AtlasMask
						if step.groupKind == dirtyGroupSameShader {
							ak = step.atlasKind
						}
						pt = r.store.atlasTexture(ak, uint16(s))
					}
					if pt != 0 {
						r.binds.ftexs[s] = uintptr(pt)
						continue
					}
				}
				r.binds.ftexs[s] = uintptr(r.store.whiteTex)
			}
		} else if (kind == psoUIBatchIndexed || kind == psoGlyphMaskIndexed || kind == psoGlyphColorIndexed || kind == psoImageIndexed) && tex == 0 {
			continue
		}

		r.fu.depthStep = t.depthStep
		if !st.buffersBound {
			r.fu.viewportW = float32(t.w)
			r.fu.viewportH = float32(t.h)
			if t.useFloatOrig {
				r.fu.passOriginX = t.passOrigFX
				r.fu.passOriginY = t.passOrigFY
			} else {
				r.fu.passOriginX = float32(t.origX)
				r.fu.passOriginY = float32(t.origY)
			}
			r.fu.flags = 0
			r.fu.imageIsA8 = 0
			r.bindFrameBuffers(enc, r.curSlot, slabs)
			st.buffersBound = true
			st.boundClipTex = r.store.whiteTex
			st.boundHasClipMask = 0
			st.boundImageA8 = 0
		}
		if !st.dirtyIdxBound || st.dirtyIdxBuf != sl.dirtyIndices.buf || st.dirtyIdxBase != base {
			off := uintptr(base) * 4
			r.binds.vbufs[0] = uintptr(sl.dirtyIndices.buf)
			r.binds.vbufs[1] = uintptr(sl.dirtyDepths.buf)
			r.binds.voffs[0] = off
			r.binds.voffs[1] = off
			r.binds.setVertexBuffers(enc, 5, 2)
			st.dirtyIdxBound = true
			st.dirtyIdxBuf = sl.dirtyIndices.buf
			st.dirtyIdxBase = base
		}
		if r.store.whiteTex != 0 && r.store.whiteTex != st.boundClipTex {
			msg2(enc, selSetFragmentTextureAtIndex, uintptr(r.store.whiteTex), 1)
			st.boundClipTex = r.store.whiteTex
		}
		if st.boundHasClipMask != 0 || st.boundImageA8 != 0 {
			r.fu.flags = 0
			r.fu.imageIsA8 = 0
			msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 3)
			st.boundHasClipMask = 0
			st.boundImageA8 = 0
		}

		hasClip := !t.skipClip && !isOpaque && step.hasClip
		pso, err := r.pipelineDepthClip(kind, st.encHasStencil, st.encHasDepth, hasClip)
		if err != nil {
			return 0, err
		}

		if isOpaque {
			if st.boundDSS != r.dev.dssOpaqueWrite {
				msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssOpaqueWrite))
				st.boundDSS = r.dev.dssOpaqueWrite
			}
		} else {
			wantDSS := r.dev.dssDisabled
			if st.encHasDepth {
				wantDSS = r.dev.dssTranslucentTest
			}
			if st.boundDSS != wantDSS {
				msg1(enc, selSetDepthStencilState, uintptr(wantDSS))
				st.boundDSS = wantDSS
			}
		}

		if pso != st.boundPSO {
			msg1(enc, selSetRenderPipelineState, uintptr(pso))
			st.boundPSO = pso
		}
		if useBindless {
			r.binds.setFragmentTextures(enc, 2, 64)
			st.boundTex2 = 0
		} else if tex != 0 && tex != st.boundTex {
			msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), 0)
			st.boundTex = tex
		}

		if step.singleDR {
			dr := savedDirtyRects[step.drIdx]
			if !step.cullRect.Intersect(dr).Empty() {
				area := step.clipRect.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
				if !area.Empty() {
					st.setScissorRect(enc, area)
					msg5(enc, selDrawPrimitivesInstanced,
						uintptr(mtlPrimitiveTypeTriangleStrip),
						0, 4,
						uintptr(step.count),
						uintptr(step.start),
					)
					stats.Draws++
					stats.Instances += step.count
				}
			}
			continue
		}

		for di, dr := range savedDirtyRects {
			bit := di
			if bit >= 63 {
				bit = 63
			}
			if step.drMask&(uint64(1)<<bit) == 0 || step.cullRect.Intersect(dr).Empty() {
				continue
			}
			area := step.clipRect.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
			if area.Empty() {
				continue
			}
			st.setScissorRect(enc, area)
			msg5(enc, selDrawPrimitivesInstanced,
				uintptr(mtlPrimitiveTypeTriangleStrip),
				0, 4,
				uintptr(step.count),
				uintptr(step.start),
			)
			stats.Draws++
			stats.Instances += step.count
		}
	}
	return enc, nil
}
