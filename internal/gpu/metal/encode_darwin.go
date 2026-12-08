//go:build darwin

package metal

import (
	"fmt"
	"image"
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func rectUnionF(a, b geom.RectF) geom.RectF {
	if a.W <= 0 || a.H <= 0 {
		return b
	}
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	minX := min(a.X, b.X)
	minY := min(a.Y, b.Y)
	maxX := max(a.X+a.W, b.X+b.W)
	maxY := max(a.Y+a.H, b.Y+b.H)
	return geom.RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

func batchScreenRect(batchBounds geom.RectF, unbounded bool, layer scene.LayerGPU, scale float32, batchClip image.Rectangle) (image.Rectangle, bool) {
	if unbounded || batchBounds.W <= 0 || batchBounds.H <= 0 || layer.IsTransform3D() {
		return batchClip, true
	}
	if scale <= 0 {
		scale = 1
	}
	wb := scene.TransformRect(layer.Transform, batchBounds)
	if wb.W <= 0 || wb.H <= 0 {
		return image.Rectangle{}, false
	}
	r := image.Rect(
		int(math.Floor(wb.X*float64(scale)))-1,
		int(math.Floor(wb.Y*float64(scale)))-1,
		int(math.Ceil((wb.X+wb.W)*float64(scale)))+1,
		int(math.Ceil((wb.Y+wb.H)*float64(scale)))+1,
	).Intersect(batchClip)
	return r, !r.Empty()
}

type frameUniforms struct {
	viewportW    float32
	viewportH    float32
	scale        float32
	paramCount   uint32
	clipCount    uint32
	brushCount   uint32
	imageIsA8    uint32
	flags        uint32
	passOriginX  float32
	passOriginY  float32
	stopCount    uint32
	xform3DCount uint32
	depthOrder   float32
	depthStep    float32
	baseInstance uint32
	revEnd       uint32
}

type metalBatchState struct {
	buffersBound     bool
	dirtyIdxBound    bool
	dirtyIdxBuf      id
	dirtyIdxBase     uint32
	boundPSO         id
	boundTex         id
	boundTex2        id
	boundClipTex     id
	boundHasClipMask uint32
	boundImageA8     uint32
	boundDSS         id
	stencilRef       uint8
	lastStencilLayer scene.LayerID
	hasStencilLayer  bool
	lastScissor      mtlScissorRect
	hasScissor       bool
	encHasStencil    bool
	encHasDepth      bool
}

func (st *metalBatchState) reset(encHasStencil, encHasDepth bool, dssDisabled id) {
	st.encHasStencil = encHasStencil
	st.encHasDepth = encHasDepth
	st.buffersBound = false
	st.dirtyIdxBound = false
	st.dirtyIdxBuf = 0
	st.dirtyIdxBase = 0
	st.boundPSO = 0
	st.boundTex = 0
	st.boundTex2 = 0
	st.boundClipTex = 0
	st.boundHasClipMask = 0
	st.boundImageA8 = 0
	st.boundDSS = dssDisabled
	st.stencilRef = 0
	st.lastStencilLayer = 0
	st.hasStencilLayer = false
	st.hasScissor = false
}

func rectToScissor(area image.Rectangle) mtlScissorRect {
	return mtlScissorRect{
		X:      uint64(area.Min.X),
		Y:      uint64(area.Min.Y),
		Width:  uint64(area.Dx()),
		Height: uint64(area.Dy()),
	}
}

func (st *metalBatchState) setScissorRect(enc id, area image.Rectangle) {
	scRect := rectToScissor(area)
	if !st.hasScissor || scRect != st.lastScissor {
		setScissor(enc, scRect)
		st.lastScissor = scRect
		st.hasScissor = true
	}
}

func (r *Renderer) clearDirtyRects(enc id, targetW, targetH int, st *metalBatchState) error {
	clearPSO, err := r.pipelineDepth(psoClear, st.encHasStencil, st.encHasDepth)
	if err != nil {
		return err
	}
	msg1(enc, selSetRenderPipelineState, uintptr(clearPSO))
	st.boundPSO = clearPSO
	if (st.encHasStencil || st.encHasDepth) && st.boundDSS != r.dev.dssDisabled {
		msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssDisabled))
		st.boundDSS = r.dev.dssDisabled
	}
	if !st.hasScissor {
		st.lastScissor = mtlScissorRect{X: 0, Y: 0, Width: uint64(targetW), Height: uint64(targetH)}
		st.hasScissor = true
	}
	for _, dr := range r.dirtyRects {
		st.setScissorRect(enc, dr)
		msg3(enc, selDrawPrimitivesVertexStartCount, uintptr(mtlPrimitiveTypeTriangle), 0, 3)
	}
	return nil
}

func (r *Renderer) encodeBatches(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	batches []scene.DrawBatch,
	plan *scene.FramePlan,
	res gpu.Resources,
	scale float32,
	frame uint64,
	stats *gpu.FrameStats,
) (id, error) {
	targetRect := image.Rect(t.origX, t.origY, t.origX+t.w, t.origY+t.h)
	hasDamageUnion := false
	var damageUnion image.Rectangle
	if len(r.dirtyRects) > 0 {
		damageUnion = r.dirtyRects[0]
		for k := 1; k < len(r.dirtyRects); k++ {
			damageUnion = damageUnion.Union(r.dirtyRects[k])
		}
		damageUnion = damageUnion.Intersect(targetRect)
		hasDamageUnion = !damageUnion.Empty() && damageUnion != targetRect
	}
	fullScissor := mtlScissorRect{X: 0, Y: 0, Width: uint64(t.w), Height: uint64(t.h)}
	if !st.hasScissor {
		st.lastScissor = fullScissor
		st.hasScissor = true
	}

	var lastClipLayerID scene.LayerID
	var lastBatchClip image.Rectangle
	hasClipCache := false
	hasA8Clips := res.ShapeAtlas != nil && plan.Flags&scene.PlanHasClipMask != 0

	if len(batches) >= 2 {
		return r.encodeDirtyIndexedBatches(
			cmd, enc, t, st, batches, plan, res, scale, frame, stats,
			targetRect, damageUnion, fullScissor, hasDamageUnion, hasA8Clips,
			&lastClipLayerID, &lastBatchClip, &hasClipCache,
		)
	}

	for i := 0; i < len(batches); {
		var err error
		enc, i, err = r.encodeSingleBatch(
			cmd, enc, t, st, i, batches, plan, res, scale, frame, stats,
			targetRect, damageUnion, fullScissor, hasDamageUnion, hasA8Clips,
			&lastClipLayerID, &lastBatchClip, &hasClipCache, true,
		)
		if err != nil {
			return enc, err
		}
	}
	return enc, nil
}

func (r *Renderer) encodeSingleBatch(
	cmd, enc id,
	t mtlTargetInfo,
	st *metalBatchState,
	i int,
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
	allowCoalesce bool,
) (id, int, error) {
	batch := batches[i]
	if batch.Range.Count == 0 || int(batch.LayerID) >= len(plan.Layers) {
		return enc, i + 1, nil
	}
	layer := plan.Layers[batch.LayerID]
	if !layer.Visible() || layer.Opacity <= 0 {
		return enc, i + 1, nil
	}
	if hasDamageUnion && batch.Shader != scene.ShaderBackdropBlur &&
		batch.Flags&scene.BatchFlagUnbounded == 0 && i < len(t.batchBounds) && !layer.IsTransform3D() {
		if sr, ok := batchScreenRect(t.batchBounds[i], false, layer, scale, targetRect); !ok || !sr.Overlaps(damageUnion) {
			return enc, i + 1, nil
		}
	}

	clipTex, hasClipMask := r.store.whiteTex, uint32(0)
	if hasA8Clips {
		clipTex, hasClipMask = r.resolveClipMaskTex(true, layer, plan.Clips)
	}

	// Intersect batch clip rect with target bounds.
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
					return enc, i + 1, nil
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
			return enc, i + 1, nil
		}
	}

	if batch.Shader == scene.ShaderBackdropBlur {
		startIdx := int(batch.Range.Start)
		endIdx := startIdx + int(batch.Range.Count)
		for pIdx := startIdx; pIdx < endIdx && pIdx < len(plan.Primitives); pIdx++ {
			p := plan.Primitives[pIdx]
			blurClip, compositeROI := r.blurDamageBounds(p, layer, plan.Transforms3D, scale, batchClip)
			if compositeROI.Empty() {
				continue
			}
			if enc != 0 {
				msg0(enc, selEndEncoding)
				r.curEnc = 0
			}
			var err error
			enc, err = r.encodeBackdropBlur(cmd, t, p, batch.LayerID, layer, plan.Params, uint32(len(plan.Clips)), scale, blurClip, compositeROI, clipTex, hasClipMask, frame)
			if err != nil {
				return 0, i + 1, err
			}
			r.curEnc = enc
			st.reset(t.needStencil, t.needDepth, r.dev.dssDisabled)
			stats.BlurPasses++
			stats.Draws++
			stats.Instances++
		}
		return enc, i + 1, nil
	}

	firstIdx := i
	isOpaque := t.needDepth && batch.Flags&scene.BatchFlagOpaque != 0
	var kind psoKind
	var customPSO id
	var tex id
	var tex2 id
	var customTexs [gpu.MaxCustomTextures]id
	var isCustom bool
	var readsBackdrop bool
	var backdropBlur float32
	var wantImageA8 uint32
	useBindless := false
	runStart := batch.Range.Start
	runCount := batch.Range.Count
	var runBounds geom.RectF
	runUnbounded := batch.Flags&scene.BatchFlagUnbounded != 0 || i >= len(t.batchBounds)
	if !runUnbounded {
		runBounds = t.batchBounds[i]
	}

	var cullClip image.Rectangle
	var ok bool
	var hasBatchArea bool

	if isOpaque {
		kind = psoSolidOpaque
	} else if batch.Shader == scene.ShaderCustom {
		if res.Materials == nil {
			return enc, i + 1, nil
		}
		matID := uint16(batch.AtlasPage)
		matEntry, ok := res.Materials.Get(matID)
		if !ok {
			return enc, i + 1, nil
		}
		cpso, err := r.dev.customPipeline(matEntry, r.pixelFmt, st.encHasStencil || batch.Clip == scene.ClipStencil, t.needDepth)
		if err != nil {
			return 0, i + 1, err
		}
		if cpso == 0 {
			return enc, i + 1, nil
		}
		isCustom = true
		customPSO = cpso
		readsBackdrop = matEntry.Desc.ReadsBackdrop
		var texIDs [gpu.MaxCustomTextures]uint16
		if int(runStart) < len(plan.Primitives) {
			pr := plan.Primitives[runStart]
			if pr.Flags&scene.PrimFlagCustomBinding != 0 {
				bid := int(pr.ExtraParamID)
				if bid > 0 && bid < len(plan.CustomBindings) {
					cb := plan.CustomBindings[bid]
					texIDs = cb.Tex
					backdropBlur = cb.BackdropBlur
				}
			} else {
				texIDs[0] = uint16(pr.ExtraParamID)
			}
		}
		zero := r.store.ensureZeroTex()
		for k := range customTexs {
			if texIDs[k] != 0 {
				if ext, ok := r.store.extTexture(texIDs[k]); ok && ext.tex != 0 {
					customTexs[k] = ext.tex
					continue
				}
			}
			customTexs[k] = zero
		}
	} else {
		kind = psoKindForClass(batch.Shader)
		switch batch.Shader {
		case scene.ShaderGlyphMask, scene.ShaderGlyphColor, scene.ShaderGlyphSubpixel:
			tex = r.store.atlasTexture(batch.AtlasKind, uint16(batch.AtlasPage))
		case scene.ShaderClipMask:
			tex = r.store.atlasTexture(scene.AtlasShape, uint16(batch.AtlasPage))
		case scene.ShaderImage:
			if batch.AtlasKind == scene.ImageSourceExternal {
				ext, ok := r.store.extTexture(uint16(batch.AtlasPage))
				if !ok {
					tex = 0
				} else if ext.fmt == gpu.TexFormatNV12 {
					if ext.texUV != 0 {
						kind = psoImageYCbCr
						tex = ext.tex
						tex2 = ext.texUV
						wantImageA8 = (uint32(ext.cs) & 3) | ((uint32(ext.rng) & 1) << 2)
					}
				} else {
					tex = ext.tex
				}
			} else {
				tex = r.store.imageTexture(uint16(batch.AtlasPage))
			}
		}
		if (batch.Shader == scene.ShaderGlyphMask || batch.Shader == scene.ShaderGlyphColor ||
			batch.Shader == scene.ShaderGlyphSubpixel || batch.Shader == scene.ShaderImage ||
			batch.Shader == scene.ShaderClipMask) && tex == 0 {
			return enc, i + 1, nil
		}

		cullClip, ok = batchScreenRect(runBounds, runUnbounded, layer, scale, batchClip)
		if !ok {
			return enc, i + 1, nil
		}
		for _, dr := range r.dirtyRects {
			if !cullClip.Intersect(dr).Empty() {
				hasBatchArea = true
				break
			}
		}
		if !hasBatchArea {
			return enc, i + 1, nil
		}

		// Coalesce contiguous visible UI batches when allowCoalesce is enabled:
		// 1) Mixed ShaderSDF + ShaderGlyphMask (< 64 pages) via unified psoUIBatch / psoUIBatchBindless.
		// 2) Same-shader multi-page ShaderGlyphColor / cached ShaderImage via bindless arrays.
		if allowCoalesce && !isOpaque && (batch.Shader == scene.ShaderSDF || batch.Shader == scene.ShaderGlyphMask) &&
			batch.AtlasKind == scene.AtlasMask && batch.Flags&scene.BatchFlag3D == 0 && batch.Clip != scene.ClipStencil &&
			(batch.Clip == scene.ClipNone || (!layer.HasClipChain() && layer.ClipTier() == batch.Clip)) &&
			(batch.Shader != scene.ShaderGlyphMask || batch.AtlasPage < 64) {
			hasSDF := batch.Shader == scene.ShaderSDF
			hasGlyph := batch.Shader == scene.ShaderGlyphMask
			var glyphPages uint64
			var firstGlyphTex id
			var firstGlyphPage uint16
			multiGlyphPage := false
			if hasGlyph {
				glyphPages |= uint64(1) << batch.AtlasPage
				firstGlyphTex = tex
				firstGlyphPage = uint16(batch.AtlasPage)
			}
			endIdx := i
			prevEnd := runStart + runCount
			for j := i + 1; j < len(batches); j++ {
				nb := batches[j]
				if nb.Range.Count == 0 || int(nb.LayerID) >= len(plan.Layers) {
					break
				}
				if nb.Range.Start != prevEnd ||
					(nb.Shader != scene.ShaderSDF && nb.Shader != scene.ShaderGlyphMask) ||
					nb.AtlasKind != scene.AtlasMask ||
					nb.Clip != batch.Clip ||
					nb.Flags&scene.BatchFlag3D != 0 ||
					(t.needDepth && nb.Flags&scene.BatchFlagOpaque != 0) {
					break
				}
				if nb.Shader == scene.ShaderGlyphMask && nb.AtlasPage >= 64 {
					break
				}
				nl := plan.Layers[nb.LayerID]
				if !nl.Visible() || nl.Opacity <= 0 {
					break
				}
				if nb.Clip != scene.ClipNone {
					if nb.LayerID != batch.LayerID {
						break
					}
				} else if nl.HasClipChain() || nl.ClipTier() != scene.ClipNone {
					break
				}
				if t.needDepth && j < len(t.orders) && t.orders[j] != t.orders[j-1]+batches[j-1].Range.Count {
					break
				}
				var nextTex id
				if nb.Shader == scene.ShaderGlyphMask {
					nextTex = r.store.atlasTexture(scene.AtlasMask, uint16(nb.AtlasPage))
					if nextTex == 0 {
						break
					}
				}
				nbUnbounded := nb.Flags&scene.BatchFlagUnbounded != 0 || j >= len(t.batchBounds)
				var nbBounds geom.RectF
				if !nbUnbounded {
					nbBounds = t.batchBounds[j]
				}
				nbCull, nbOK := batchScreenRect(nbBounds, nbUnbounded, nl, scale, batchClip)
				if !nbOK {
					break
				}
				nbVis := false
				for _, dr := range r.dirtyRects {
					if !nbCull.Intersect(dr).Empty() {
						nbVis = true
						break
					}
				}
				if !nbVis {
					break
				}
				cullClip = cullClip.Union(nbCull)
				if nb.Shader == scene.ShaderSDF {
					hasSDF = true
				} else {
					hasGlyph = true
					p := uint16(nb.AtlasPage)
					if firstGlyphTex == 0 {
						firstGlyphTex = nextTex
						firstGlyphPage = p
					} else if p != firstGlyphPage {
						multiGlyphPage = true
					}
					glyphPages |= uint64(1) << p
				}
				prevEnd += nb.Range.Count
				endIdx = j
			}
			if endIdx > i {
				runCount = prevEnd - runStart
				if hasSDF && hasGlyph {
					if multiGlyphPage {
						for s := range 64 {
							if glyphPages&(uint64(1)<<s) != 0 {
								if pt := r.store.atlasTexture(scene.AtlasMask, uint16(s)); pt != 0 {
									r.binds.ftexs[s] = uintptr(pt)
								} else {
									r.binds.ftexs[s] = uintptr(r.store.whiteTex)
								}
							} else {
								r.binds.ftexs[s] = uintptr(r.store.whiteTex)
							}
						}
						useBindless = true
						kind = psoUIBatchBindless
						tex = 0
					} else {
						kind = psoUIBatch
						tex = firstGlyphTex
					}
				} else if hasGlyph && multiGlyphPage {
					for s := range 64 {
						if glyphPages&(uint64(1)<<s) != 0 {
							if pt := r.store.atlasTexture(scene.AtlasMask, uint16(s)); pt != 0 {
								r.binds.ftexs[s] = uintptr(pt)
							} else {
								r.binds.ftexs[s] = uintptr(r.store.whiteTex)
							}
						} else {
							r.binds.ftexs[s] = uintptr(r.store.whiteTex)
						}
					}
					useBindless = true
					kind = psoGlyphMaskBindless
					tex = 0
				}
				i = endIdx
			}
		} else if allowCoalesce && (batch.Shader == scene.ShaderGlyphColor || (batch.Shader == scene.ShaderImage && batch.AtlasKind == scene.ImageSourceCache)) &&
			batch.AtlasPage < 64 && batch.Clip != scene.ClipStencil &&
			(batch.Clip == scene.ClipNone || (!layer.HasClipChain() && layer.ClipTier() == batch.Clip)) {
			endIdx := i
			multiPage := false
			prevPage := batch.AtlasPage
			prevEnd := runStart + runCount
			for j := i + 1; j < len(batches); j++ {
				nb := batches[j]
				if nb.Range.Count == 0 || int(nb.LayerID) >= len(plan.Layers) {
					break
				}
				if nb.Range.Start != prevEnd ||
					nb.Shader != batch.Shader ||
					nb.AtlasKind != batch.AtlasKind ||
					nb.Clip != batch.Clip ||
					nb.AtlasPage >= 64 ||
					(t.needDepth && nb.Flags&scene.BatchFlagOpaque != 0) {
					break
				}
				nl := plan.Layers[nb.LayerID]
				if !nl.Visible() || nl.Opacity <= 0 {
					break
				}
				if nb.Clip != scene.ClipNone {
					if nb.LayerID != batch.LayerID {
						break
					}
				} else if nl.HasClipChain() || nl.ClipTier() != scene.ClipNone {
					break
				}
				if t.needDepth && j < len(t.orders) && t.orders[j] != t.orders[j-1]+batches[j-1].Range.Count {
					break
				}
				var nextTex id
				if nb.Shader == scene.ShaderImage {
					nextTex = r.store.imageTexture(uint16(nb.AtlasPage))
				} else {
					nextTex = r.store.atlasTexture(nb.AtlasKind, uint16(nb.AtlasPage))
				}
				if nextTex == 0 {
					break
				}
				if nb.AtlasPage != prevPage {
					multiPage = true
				}
				prevEnd += nb.Range.Count
				endIdx = j
			}
			if multiPage {
				useBindless = true
				runCount = prevEnd - runStart
				for s := range 64 {
					r.binds.ftexs[s] = uintptr(r.store.whiteTex)
				}
				for k := i; k <= endIdx; k++ {
					kb := batches[k]
					var kt id
					if kb.Shader == scene.ShaderImage {
						kt = r.store.imageTexture(uint16(kb.AtlasPage))
					} else {
						kt = r.store.atlasTexture(kb.AtlasKind, uint16(kb.AtlasPage))
					}
					if kt != 0 {
						r.binds.ftexs[kb.AtlasPage] = uintptr(kt)
					}
					if !runUnbounded {
						if k < len(t.batchBounds) && kb.LayerID == batch.LayerID && kb.Flags&scene.BatchFlagUnbounded == 0 && t.batchBounds[k].W > 0 && t.batchBounds[k].H > 0 {
							runBounds = rectUnionF(runBounds, t.batchBounds[k])
						} else {
							runUnbounded = true
						}
					}
				}
				switch batch.Shader {
				case scene.ShaderGlyphColor:
					kind = psoGlyphColorBindless
				case scene.ShaderImage:
					kind = psoImageBindless
				}
				tex = 0
				i = endIdx
				cullClip, ok = batchScreenRect(runBounds, runUnbounded, layer, scale, batchClip)
				if !ok {
					return enc, i + 1, nil
				}
			}
		}
	}

	if isOpaque || isCustom {
		cullClip, ok = batchScreenRect(runBounds, runUnbounded, layer, scale, batchClip)
		if !ok {
			return enc, i + 1, nil
		}
		for _, dr := range r.dirtyRects {
			if !cullClip.Intersect(dr).Empty() {
				hasBatchArea = true
				break
			}
		}
		if !hasBatchArea {
			return enc, i + 1, nil
		}
	}

	if isCustom && readsBackdrop && int(runStart) < len(plan.Primitives) {
		if enc != 0 {
			msg0(enc, selEndEncoding)
			r.curEnc = 0
		}
		bTex, bOK, err := r.captureBackdropCustom(cmd, t, plan.Primitives[runStart], layer, plan.Transforms3D, scale, backdropBlur, frame)
		if err != nil {
			return 0, i + 1, err
		}
		enc = r.beginRenderPass(cmd, t.tex, t.w, t.h, mtlLoadActionLoad, t.stencilTex, t.depthTex)
		if enc == 0 {
			return 0, i + 1, fmt.Errorf("metal: failed to reopen render encoder after custom backdrop capture")
		}
		r.curEnc = enc
		st.reset(t.needStencil, t.needDepth, r.dev.dssDisabled)
		if !bOK || bTex == 0 {
			return enc, i + 1, nil
		}
		customTexs[0] = bTex
	}

	useStencil := !isOpaque && batch.Clip == scene.ClipStencil && t.stencilTex != 0
	if useStencil {
		if !st.encHasStencil || ((!st.hasStencilLayer || batch.LayerID != st.lastStencilLayer) && st.stencilRef == 255) {
			msg0(enc, selEndEncoding)
			r.curEnc = 0
			enc = r.beginRenderPass(cmd, t.tex, t.w, t.h, mtlLoadActionLoad, t.stencilTex, t.depthTex)
			if enc == 0 {
				return 0, i + 1, fmt.Errorf("metal: failed to reopen stencil render encoder")
			}
			r.curEnc = enc
			st.reset(true, t.needDepth, r.dev.dssDisabled)
			st.lastScissor = fullScissor
			st.hasScissor = true
		}
	}

	if t.needDepth && firstIdx < len(t.orders) {
		r.fu.depthOrder = float32(t.orders[firstIdx])
		r.fu.depthStep = t.depthStep
		r.fu.baseInstance = runStart
		r.fu.revEnd = runStart + runCount - 1
	} else {
		r.fu.depthStep = 0
	}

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
		r.fu.flags = hasClipMask
		r.fu.imageIsA8 = wantImageA8
		slabs := t.slabs
		if slabs == nil {
			slabs = &r.slabs
		}
		r.bindFrameBuffers(enc, r.curSlot, slabs)
		st.buffersBound = true
		st.boundClipTex = r.store.whiteTex
		st.boundHasClipMask = hasClipMask
		st.boundImageA8 = wantImageA8
	} else if t.needDepth && firstIdx < len(t.orders) {
		msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 4)
	}
	if clipTex != 0 && clipTex != st.boundClipTex {
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(clipTex), 1)
		st.boundClipTex = clipTex
	}
	if hasClipMask != st.boundHasClipMask || wantImageA8 != st.boundImageA8 {
		r.fu.flags = hasClipMask
		r.fu.imageIsA8 = wantImageA8
		msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 3)
		st.boundHasClipMask = hasClipMask
		st.boundImageA8 = wantImageA8
	}

	var pso id
	if customPSO != 0 {
		pso = customPSO
	} else {
		hasClip := !t.skipClip && !isOpaque && (batch.Clip != scene.ClipNone || layer.ClipTier() != scene.ClipNone || layer.HasClipChain())
		var err error
		pso, err = r.pipelineDepthClip(kind, st.encHasStencil, st.encHasDepth, hasClip)
		if err != nil {
			return 0, i + 1, err
		}
	}

	// Handle Memoryless stencil and Early-Z depth state transitions.
	if isOpaque {
		if st.boundDSS != r.dev.dssOpaqueWrite {
			msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssOpaqueWrite))
			st.boundDSS = r.dev.dssOpaqueWrite
		}
	} else if useStencil {
		stWritePSO, err := r.pipelineDepthClip(psoStencilWrite, true, st.encHasDepth, false)
		if err != nil {
			return 0, i + 1, err
		}
		if st.boundPSO != stWritePSO {
			msg1(enc, selSetRenderPipelineState, uintptr(stWritePSO))
			st.boundPSO = stWritePSO
		}
		if st.boundDSS != r.dev.dssStencilWrite {
			msg1(enc, selSetDepthStencilState, uintptr(r.dev.dssStencilWrite))
			st.boundDSS = r.dev.dssStencilWrite
		}
		if !st.hasStencilLayer || batch.LayerID != st.lastStencilLayer {
			st.stencilRef++
			st.lastStencilLayer = batch.LayerID
			st.hasStencilLayer = true
			msg1(enc, selSetStencilReferenceValue, uintptr(st.stencilRef))
		}
		for _, dr := range r.dirtyRects {
			if cullClip.Intersect(dr).Empty() {
				continue
			}
			area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
			if area.Empty() {
				continue
			}
			st.setScissorRect(enc, area)
			msg5(enc, selDrawPrimitivesInstanced,
				uintptr(mtlPrimitiveTypeTriangleStrip),
				0, 4,
				uintptr(runCount),
				uintptr(runStart),
			)
		}
		wantDSS := r.dev.dssStencilTest
		if st.encHasDepth {
			wantDSS = r.dev.dssTranslucentStencilTest
		}
		msg1(enc, selSetDepthStencilState, uintptr(wantDSS))
		st.boundDSS = wantDSS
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
	} else if isCustom {
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(customTexs[0]), 0)
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(customTexs[1]), 2)
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(customTexs[2]), 3)
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(customTexs[3]), 4)
		st.boundTex = customTexs[0]
		st.boundTex2 = customTexs[1]
	} else {
		if tex != 0 && tex != st.boundTex {
			msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex), 0)
			st.boundTex = tex
		}
		if tex2 != 0 && tex2 != st.boundTex2 {
			msg2(enc, selSetFragmentTextureAtIndex, uintptr(tex2), 2)
			st.boundTex2 = tex2
		}
	}

	for _, dr := range r.dirtyRects {
		if cullClip.Intersect(dr).Empty() {
			continue
		}
		area := batchClip.Intersect(dr).Sub(image.Pt(t.origX, t.origY))
		if area.Empty() {
			continue
		}
		st.setScissorRect(enc, area)
		msg5(enc, selDrawPrimitivesInstanced,
			uintptr(mtlPrimitiveTypeTriangleStrip),
			0, 4,
			uintptr(runCount),
			uintptr(runStart),
		)
		stats.Draws++
		stats.Instances += runCount
		if batch.Shader == scene.ShaderCustom {
			stats.CustomDraws += runCount
		}
	}
	return enc, i + 1, nil
}

func (r *Renderer) bindFrameBuffers(enc id, slotIdx int, slabs *umaSlabRing) {
	pBuf := slabs.prims[slotIdx].buf
	lBuf := slabs.layers[slotIdx].buf
	cBuf := slabs.clips[slotIdx].buf
	uBuf := slabs.params[slotIdx].buf
	bBuf := slabs.brushes[slotIdx].buf
	sBuf := slabs.gradStops[slotIdx].buf
	xBuf := slabs.xforms3D[slotIdx].buf

	r.binds.vbufs[0] = uintptr(pBuf)
	r.binds.vbufs[1] = uintptr(lBuf)
	r.binds.vbufs[2] = uintptr(uBuf)
	r.binds.voffs[0], r.binds.voffs[1], r.binds.voffs[2] = 0, 0, 0
	nv := uint64(3)
	if xBuf != 0 {
		r.binds.vbufs[3] = uintptr(xBuf)
		r.binds.voffs[3] = 0
		nv = 4
	}
	r.binds.setVertexBuffers(enc, 0, nv)
	msg3(enc, selSetVertexBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 4)

	r.binds.fbufs[0] = uintptr(pBuf)
	r.binds.fbufs[1] = uintptr(lBuf)
	r.binds.fbufs[2] = uintptr(uBuf)
	r.binds.foffs[0], r.binds.foffs[1], r.binds.foffs[2] = 0, 0, 0
	r.binds.setFragmentBuffers(enc, 0, 3)
	msg3(enc, selSetFragmentBytesLengthAtIndex, uintptr(unsafe.Pointer(&r.fu)), unsafe.Sizeof(r.fu), 3)

	r.binds.fbufs[0] = uintptr(cBuf)
	if cBuf == 0 {
		r.binds.fbufs[0] = uintptr(slabs.ensureZeroBuf())
	}
	r.binds.fbufs[1] = uintptr(bBuf)
	if bBuf == 0 {
		r.binds.fbufs[1] = uintptr(slabs.ensureZeroBuf())
	}
	r.binds.foffs[0], r.binds.foffs[1] = 0, 0
	nfb := uint64(2)
	if sBuf != 0 {
		r.binds.fbufs[2] = uintptr(sBuf)
		r.binds.foffs[2] = 0
		nfb = 3
	}
	r.binds.setFragmentBuffers(enc, 4, nfb)
	csBuf := slabs.curveShapes[slotIdx].buf
	cgBuf := slabs.curveSegs[slotIdx].buf
	cbBuf := slabs.curveBands[slotIdx].buf
	ciBuf := slabs.curveIndices[slotIdx].buf
	if csBuf != 0 && cgBuf != 0 && cbBuf != 0 && ciBuf != 0 {
		r.binds.fbufs[0] = uintptr(csBuf)
		r.binds.fbufs[1] = uintptr(cgBuf)
		r.binds.fbufs[2] = uintptr(cbBuf)
		r.binds.fbufs[3] = uintptr(ciBuf)
		r.binds.foffs[0], r.binds.foffs[1], r.binds.foffs[2], r.binds.foffs[3] = 0, 0, 0, 0
		r.binds.setFragmentBuffers(enc, 7, 4)
	}
	if r.store.whiteTex != 0 {
		msg2(enc, selSetFragmentTextureAtIndex, uintptr(r.store.whiteTex), 1)
	}
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerLinear), 0)
	msg2(enc, selSetFragmentSamplerStateAtIndex, uintptr(r.dev.samplerNearest), 1)
}

func (r *Renderer) resolveClipMaskTex(hasShapeAtlas bool, layer scene.LayerGPU, clips []scene.ClipNodeGPU) (tex id, hasMask uint32) {
	if hasShapeAtlas {
		if page, ok := gpu.ResolveClipMaskPage(layer, clips); ok {
			if t := r.store.atlasTexture(scene.AtlasShape, page); t != 0 {
				return t, 1
			}
		}
	}
	return r.store.whiteTex, 0
}
