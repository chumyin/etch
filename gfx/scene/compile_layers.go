package scene

import (
	"cmp"
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
)

func (s *Scene) ensureLayerScratch(n int) {
	s.resolvedLayers = growClearSlice(s.resolvedLayers, n)
	s.layerUnsnappedWT = growClearSlice(s.layerUnsnappedWT, n)
	s.layerInMotion = growClearSlice(s.layerInMotion, n)
	s.layerDirty = growClearSlice(s.layerDirty, n)

	s.prevLayerChunks = growClearSlice(s.prevLayerChunks, n)
	copy(s.prevLayerChunks, s.layerChunks)

	s.layerChunks = growClearSlice(s.layerChunks, n)
	s.clipHead = growFillSlice(s.clipHead, n, ClipNodeNone)
	s.layerClipNode = growClearSlice(s.layerClipNode, n)
	s.layerHasClip = growClearSlice(s.layerHasClip, n)
	s.layerClipDirty = growClearSlice(s.layerClipDirty, n)
}

func (s *Scene) ensure3DScratch(n int) {
	s.worldMat4 = growClearSlice(s.worldMat4, n)
	s.layerHas3DTree = growClearSlice(s.layerHas3DTree, n)
}

func (s *Scene) rebuildLayerOrder() {
	s.layerOrderSeq++
	n := s.layers.Len()
	s.layerVisited = growClearSlice(s.layerVisited, n)
	s.layerParent = growClearSlice(s.layerParent, n)
	s.layerZ = growClearSlice(s.layerZ, n)
	s.layerPaintRank = growClearSlice(s.layerPaintRank, n)
	s.firstChild = growFillSlice(s.firstChild, n, -1)
	s.nextSibling = growFillSlice(s.nextSibling, n, -1)

	// Validate parent chains and break any cycles safely onto root 0.
	slots := s.layers.slots
	s.layerVisited[0] = 2
	s.layerParent[0] = 0
	s.topoIDs = s.topoIDs[:0]

	for i := 1; i < n; i++ {
		if !slots[i].alive {
			continue
		}
		id := LayerID(i)
		s.topoIDs = append(s.topoIDs, id)
		if s.layerVisited[id] == 2 {
			continue
		}
		s.topoPath = s.topoPath[:0]
		cur := id
		var cycleNode LayerID
		hasCycle := false
		for cur != 0 && int(cur) < n && slots[cur].alive {
			state := s.layerVisited[cur]
			if state == 2 {
				break
			}
			if state == 1 {
				cycleNode = cur
				hasCycle = true
				break
			}
			s.layerVisited[cur] = 1
			s.topoPath = append(s.topoPath, cur)
			p := slots[cur].desc.Parent
			if int(p) >= n || !slots[p].alive || p == cur {
				p = 0
			}
			s.layerParent[cur] = p
			cur = p
		}
		if hasCycle {
			s.layerParent[cycleNode] = 0
		}
		for _, node := range s.topoPath {
			s.layerVisited[node] = 2
		}
	}

	// Sort non-root alive IDs by (ZOrder, allocSeq, LayerID) ascending, then
	// prepend in forward order so firstChild lists are descending and DFS pops ascending.
	slices.SortFunc(s.topoIDs, func(a, b LayerID) int {
		za := slots[a].desc.ZOrder
		zb := slots[b].desc.ZOrder
		if za != zb {
			return cmp.Compare(za, zb)
		}
		if sa, sb := slots[a].allocSeq, slots[b].allocSeq; sa != sb {
			return cmp.Compare(sa, sb)
		}
		return cmp.Compare(a, b)
	})
	for _, id := range s.topoIDs {
		p := s.layerParent[id]
		s.nextSibling[id] = s.firstChild[p]
		s.firstChild[p] = int32(id)
	}

	s.layerOrder = s.layerOrder[:0]
	s.dfsStack = append(s.dfsStack[:0], 0)
	for len(s.dfsStack) > 0 {
		top := len(s.dfsStack) - 1
		u := s.dfsStack[top]
		s.dfsStack = s.dfsStack[:top]

		rank := len(s.layerOrder)
		s.layerZ[u] = int32(rank)
		s.layerPaintRank[u] = uint16(min(rank, math.MaxUint16))
		s.layerOrder = append(s.layerOrder, u)

		for c := s.firstChild[u]; c != -1; c = s.nextSibling[c] {
			s.dfsStack = append(s.dfsStack, LayerID(c))
		}
	}
}

func (s *Scene) resolveLayers(scale float32, dirtyParamMask [2]uint64, layersDirty *bool) (clipTiersChanged, promotedDirty, passGraphDirty bool, clipTiers [4]uint16) {
	slots := s.layers.slots
	hasPromotedNow := len(s.compLayers) > 0
	s.clips = s.clips[:0]
	s.transforms3D = s.transforms3D[:0]

	has3DCandidate := s.layers.active3DCount > 0
	if has3DCandidate {
		s.ensure3DScratch(len(slots))
	}

	hasPassCandidate := s.prevHasPasses
	if !hasPassCandidate {
		for _, id := range s.layerOrder {
			if id == 0 {
				continue
			}
			desc := slots[id].desc
			if desc.Flags&LayerIsolate != 0 || desc.Blend != BlendNormal || desc.MaskMode != MaskNone || desc.BlurRadius > 0 || desc.BlurParam != 0 || desc.HasColorFilter || desc.EffectMaterial != 0 || (desc.Flags&LayerExportTexture != 0 && desc.ExportID != 0) {
				hasPassCandidate = true
				break
			}
		}
	}
	s.hasPasses = false
	if hasPassCandidate {
		s.ensurePassScratch(len(slots))
		s.resolveMaskRoots()
	}

	for _, id := range s.layerOrder {
		slot := &slots[id]
		desc := slot.desc
		parentID := s.layerParent[id]
		var pGPU LayerGPU
		if id != 0 {
			pGPU = s.resolvedLayers[parentID]
		}

		visible := desc.Flags&LayerVisible != 0 && !(int(id) < len(s.suppressedLayers) && s.suppressedLayers[id])
		if hasPassCandidate {
			if id != 0 {
				visible = visible && s.layerRenderVisible[parentID]
				if s.isMaskRoot[id] {
					s.inMaskSubtree[id] = id
				} else {
					s.inMaskSubtree[id] = s.inMaskSubtree[parentID]
				}
			}
		} else if id != 0 {
			visible = visible && pGPU.Visible()
		}

		unsnapped := desc.Transform
		wt := desc.Transform
		if id != 0 {
			unsnapped = MulTransform(s.layerUnsnappedWT[parentID], desc.Transform)
			if desc.Flags&LayerIgnoreParentSnap != 0 {
				wt = unsnapped
			} else {
				wt = MulTransform(pGPU.Transform, desc.Transform)
			}
		}
		s.layerUnsnappedWT[id] = unsnapped

		inMotion := desc.Flags&LayerInMotion != 0
		if id != 0 && s.layerInMotion[parentID] {
			inMotion = true
		}
		s.layerInMotion[id] = inMotion

		var flags uint16
		if visible {
			flags |= LayerGPUFlagVisible
		}
		if desc.Flags&LayerIsolate != 0 {
			flags |= LayerGPUFlagIsolate
		}

		is3D := false
		var worldM [16]float32
		if has3DCandidate {
			own3D := int(id) < len(s.layers.has3D) && s.layers.has3D[id]
			parent3D := id != 0 && s.layerHas3DTree[parentID]
			is3D = own3D || parent3D
			s.layerHas3DTree[id] = is3D
			if is3D {
				parentM := IdentityMat4()
				if id != 0 {
					if parent3D {
						parentM = s.worldMat4[parentID]
					} else {
						parentM = FromTransform2D(pGPU.Transform)
					}
				}
				localM := FromTransform2D(desc.Transform)
				if own3D {
					localM = MulMat4(localM, s.layers.transforms3D[id])
				}
				worldM = MulMat4(parentM, localM)
				s.worldMat4[id] = worldM
				flags |= LayerGPUFlagTransform3D
				if desc.Flags&LayerBackfaceCull != 0 {
					flags |= LayerGPUFlagBackfaceCull
				}
			}
		}

		if !is3D && !inMotion && desc.Flags&LayerSnapOnSettle != 0 && IsUnitTranslation(wt) {
			effScale := float64(scale)
			if effScale <= 0 {
				effScale = 1
			}
			wt[4] = float32(math.Round(float64(wt[4])*effScale) / effScale)
			wt[5] = float32(math.Round(float64(wt[5])*effScale) / effScale)
			flags |= LayerGPUFlagSnapText
		}

		op := desc.Opacity
		if id != 0 && (!hasPassCandidate || !s.isMaskRoot[id]) {
			op *= pGPU.Opacity
		}
		opacityParamDirty := false
		if desc.OpacityParam != 0 {
			if e, ok := s.params.Get(desc.OpacityParam); ok {
				op *= e.Scalars[0]
			}
			opacityParamDirty = s.params.IsDirty(desc.OpacityParam)
		}
		op = clamp01f(op)
		if hasPassCandidate {
			if !visible || op <= 0 {
				visible = false
				op = 0
				flags &^= LayerGPUFlagVisible
			}
			s.layerRenderVisible[id] = visible

			blurR, blurParamDirty := s.resolveLayerBlur(desc)
			m := desc.MaskLayer
			hasValidMask := id != 0 && visible && desc.MaskMode != MaskNone &&
				m != 0 && m != id && int(m) < len(slots) && slots[m].alive &&
				s.inMaskSubtree[id] != m

			var pMeta layerPassMeta
			if id != 0 && s.isMaskRoot[id] {
				pMeta = layerPassMeta{
					kind:       PassMask,
					ownsPass:   true,
					opacity:    1.0,
					blurRadius: blurR,
				}
				if hasValidMask {
					s.layerMaskTarget[id] = m
					pMeta.maskLayer = m
					pMeta.maskMode = desc.MaskMode
				}
				s.hasPasses = true
				if !visible {
					pMeta.opacity = 0
				}
			} else if id != 0 && visible && (desc.Flags&LayerIsolate != 0 || desc.Blend != BlendNormal || hasValidMask || blurR > 0 || desc.HasColorFilter || desc.EffectMaterial != 0 || (desc.Flags&LayerExportTexture != 0 && desc.ExportID != 0)) {
				kind := PassIsolate
				if desc.Flags&LayerExportTexture != 0 && desc.ExportID != 0 {
					kind = PassExport
				} else if blurR > 0 && desc.EffectMaterial == 0 {
					kind = PassBlur
				}
				pMeta = layerPassMeta{
					kind:                kind,
					ownsPass:            true,
					blend:               desc.Blend,
					opacity:             op,
					blurRadius:          blurR,
					colorFilter:         desc.ColorFilter,
					hasColorFilter:      desc.HasColorFilter,
					exportID:            desc.ExportID,
					exportOnly:          desc.Flags&LayerExportOnly != 0,
					effectMaterial:      desc.EffectMaterial,
					effectPad:           desc.EffectPad,
					effectTint:          desc.EffectTint,
					effectU0:            desc.EffectU0,
					effectU1:            desc.EffectU1,
					effectU2:            desc.EffectU2,
					effectTex:           desc.EffectTex,
					effectFilterNearest: desc.EffectFilterNearest,
				}
				if hasValidMask {
					s.layerMaskTarget[id] = m
					pMeta.maskLayer = m
					pMeta.maskMode = desc.MaskMode
				}
				s.hasPasses = true
				op = 1.0
				flags |= LayerGPUFlagIsolate
			}
			if id != 0 {
				s.layerPassMeta[id] = pMeta
				if int(id) >= len(s.prevLayerPassMeta) || s.prevLayerPassMeta[id] != pMeta || blurParamDirty {
					s.layerPassDirty[id] = true
					passGraphDirty = true
				}
			}
		}

		var tier ClipTier
		var clipBounds, clipRadii [4]float32
		var clipAux, clipHead uint16
		var hasChain, hasClipNode bool
		var clipNode ClipNodeGPU
		if is3D {
			xformIdx := len(s.transforms3D)
			s.transforms3D = append(s.transforms3D, BuildTransform3DGPU(worldM))
			wt = Transform2D{float32(xformIdx), 0, 0, 1, 0, 0}
			tier, clipBounds, clipRadii, clipAux, hasChain, clipHead = s.resolveLayerClip3D(id, desc, worldM, pGPU)
		} else {
			tier, clipBounds, clipRadii, clipAux, hasChain, clipHead, hasClipNode, clipNode = s.resolveLayerClip(id, desc, wt, pGPU)
		}
		s.clipHead[id] = clipHead
		s.layerHasClip[id] = hasClipNode
		s.layerClipNode[id] = clipNode
		flags |= uint16(tier) & LayerGPUClipTierMask
		if hasChain {
			flags |= LayerGPUFlagHasClipChain
		}
		if clipNode.Flags&ClipNodeFlagBevel != 0 ||
			(!hasClipNode && id != 0 && pGPU.Flags&LayerGPUFlagBevelClip != 0) ||
			(desc.Flags&LayerClipBevel != 0 && desc.Flags&(LayerClipRect|LayerClipRounded|LayerClipA8Mask) == 0) {
			flags |= LayerGPUFlagBevelClip
		} else if clipNode.Flags&ClipNodeFlagSquircle != 0 ||
			(!hasClipNode && id != 0 && pGPU.Flags&LayerGPUFlagSquircleClip != 0) ||
			(desc.Flags&LayerClipSquircle != 0 && desc.Flags&(LayerClipRect|LayerClipRounded|LayerClipA8Mask) == 0) {
			flags |= LayerGPUFlagSquircleClip
		}
		if visible && op > 0 && tier >= ClipScissor && tier <= ClipA8Mask &&
			(hasChain || (clipBounds[2] > 0 && clipBounds[3] > 0)) {
			clipTiers[tier-ClipScissor]++
		}

		gpu := LayerGPU{
			Transform:  wt,
			ClipBounds: clipBounds,
			ClipRadii:  clipRadii,
			Opacity:    op,
			Flags:      flags,
			ClipAux:    clipAux,
		}
		s.resolvedLayers[id] = gpu

		changed := int(id) >= len(s.prevLayers) || gpu != s.prevLayers[id]
		rankChanged := s.hasCompiled && (int(id) >= len(s.prevLayerZ) || s.layerZ[id] != s.prevLayerZ[id])
		ownClipChanged := !s.hasCompiled || int(id) >= len(s.prevLayerHasClip) ||
			hasClipNode != s.prevLayerHasClip[id] ||
			(hasClipNode && clipNode != s.prevLayerClipNode[id])
		clipChainChanged := ownClipChanged || (id != 0 && s.layerClipDirty[parentID])
		s.layerClipDirty[id] = clipChainChanged
		if int(id) >= len(s.prevLayers) ||
			gpu.ClipTier() != s.prevLayers[id].ClipTier() ||
			gpu.HasClipChain() != s.prevLayers[id].HasClipChain() ||
			gpu.IsTransform3D() != s.prevLayers[id].IsTransform3D() ||
			(gpu.HasClipChain() && clipChainChanged) ||
			(gpu.ClipTier() != ClipNone && ((gpu.ClipBounds[2] <= 0 || gpu.ClipBounds[3] <= 0) != (s.prevLayers[id].ClipBounds[2] <= 0 || s.prevLayers[id].ClipBounds[3] <= 0))) {
			clipTiersChanged = true
		}
		tree3DDirty := is3D && (slot.dirty || (id != 0 && s.layerHas3DTree[parentID] && s.layerDirty[parentID]))
		if changed || slot.dirty || tree3DDirty || opacityParamDirty || rankChanged || (s.hasCompiled && clipChainChanged) {
			s.layerDirty[id] = true
			if desc.Flags&LayerPromoted != 0 || hasPromotedNow {
				promotedDirty = true
			}
			if changed || opacityParamDirty || rankChanged || (s.hasCompiled && clipChainChanged) {
				*layersDirty = true
			}
		}
	}
	if hasPassCandidate {
		rootMeta := layerPassMeta{
			kind:     PassRoot,
			ownsPass: s.hasPasses,
			opacity:  1.0,
		}
		s.layerPassMeta[0] = rootMeta
		if len(s.prevLayerPassMeta) == 0 || s.prevLayerPassMeta[0] != rootMeta {
			s.layerPassDirty[0] = true
			passGraphDirty = true
		}
	}
	return clipTiersChanged, promotedDirty, passGraphDirty, clipTiers
}

func (s *Scene) resolveLayerClip3D(id LayerID, desc LayerDesc, worldM [16]float32, pGPU LayerGPU) (tier ClipTier, bounds, radii [4]float32, aux uint16, hasChain bool, head uint16) {
	parentHead := ClipNodeNone
	var pTier ClipTier
	var pRect geom.RectF
	if id != 0 {
		parentHead = s.clipHead[s.layerParent[id]]
		pTier = pGPU.ClipTier()
		pRect = arrToRect(pGPU.ClipBounds)
		if pTier != ClipNone && (pRect.W <= 0 || pRect.H <= 0) {
			return ClipScissor, [4]float32{}, [4]float32{}, 0, pGPU.HasClipChain(), parentHead
		}
	}
	hasA8 := desc.Flags&LayerClipA8Mask != 0
	hasRounded := desc.Flags&(LayerClipRounded|LayerClipSquircle|LayerClipBevel) != 0
	hasRect := desc.Flags&LayerClipRect != 0
	if !hasA8 && !hasRounded && !hasRect {
		if id == 0 {
			return ClipNone, [4]float32{}, [4]float32{}, 0, false, ClipNodeNone
		}
		return pTier, pGPU.ClipBounds, pGPU.ClipRadii, pGPU.ClipAux, pGPU.HasClipChain(), parentHead
	}
	wc, ok := ProjectRect(worldM, desc.ClipBounds)
	if !ok {
		return ClipScissor, [4]float32{}, [4]float32{}, 0, id != 0 && pGPU.HasClipChain(), parentHead
	}
	if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
		wc = intersectRectF(wc, pRect)
	}
	if hasA8 {
		return ClipA8Mask, rectToArr(wc), [4]float32{}, desc.ClipMaskSlot, id != 0 && pGPU.HasClipChain(), parentHead
	}
	return ClipScissor, rectToArr(wc), [4]float32{}, pGPU.ClipAux, id != 0 && pGPU.HasClipChain(), parentHead
}

func (s *Scene) resolveLayerClip(id LayerID, desc LayerDesc, wt Transform2D, pGPU LayerGPU) (tier ClipTier, bounds, radii [4]float32, aux uint16, hasChain bool, head uint16, hasNode bool, node ClipNodeGPU) {
	tier, bounds, radii, aux = classifyLayerClip(id, desc, wt, pGPU)
	hasA8 := desc.Flags&LayerClipA8Mask != 0
	hasRounded := desc.Flags&(LayerClipRounded|LayerClipSquircle|LayerClipBevel) != 0
	hasRect := desc.Flags&LayerClipRect != 0
	var nodeFlags uint16
	if desc.Flags&LayerClipBevel != 0 {
		nodeFlags |= ClipNodeFlagBevel
	} else if desc.Flags&LayerClipSquircle != 0 {
		nodeFlags |= ClipNodeFlagSquircle
	}
	parentHead := ClipNodeNone
	if id != 0 {
		parentHead = s.clipHead[s.layerParent[id]]
	}
	if !hasA8 && !hasRounded && !hasRect {
		if id != 0 && pGPU.HasClipChain() {
			return tier, bounds, radii, parentHead, true, parentHead, false, ClipNodeGPU{}
		}
		return tier, bounds, radii, aux, false, parentHead, false, ClipNodeGPU{}
	}
	nodeTier := ClipScissor
	switch {
	case hasA8:
		nodeTier = ClipA8Mask
	case hasRounded:
		nodeTier = ClipRoundedSDF
	}
	if nodeTier == ClipScissor && IsAxisAligned(wt) &&
		(parentHead == ClipNodeNone || (!pGPU.HasClipChain() && pGPU.ClipTier() == ClipScissor)) {
		node = ClipNodeGPU{
			InvXform:    IdentityTransform(),
			Bounds:      bounds,
			ParentIndex: ClipNodeNone,
			Tier:        uint16(ClipScissor),
		}
		idx := uint16(len(s.clips))
		s.clips = append(s.clips, node)
		return tier, bounds, radii, aux, false, idx, true, node
	}
	inv, okInv := InvertTransform(wt)
	node = ClipNodeGPU{
		InvXform:    inv,
		Bounds:      rectToArr(desc.ClipBounds),
		Radii:       desc.ClipRadii,
		ParentIndex: parentHead,
		Tier:        uint16(nodeTier),
		Aux:         desc.ClipMaskSlot,
		Flags:       nodeFlags,
	}
	idx := uint16(len(s.clips))
	s.clips = append(s.clips, node)
	head = idx
	if okInv && (parentHead != ClipNodeNone || !IsAxisAligned(wt)) {
		return tier, bounds, radii, head, true, head, true, node
	}
	return tier, bounds, radii, aux, false, head, true, node
}

func classifyLayerClip(id LayerID, desc LayerDesc, wt Transform2D, pGPU LayerGPU) (ClipTier, [4]float32, [4]float32, uint16) {
	hasA8 := desc.Flags&LayerClipA8Mask != 0
	hasRounded := desc.Flags&(LayerClipRounded|LayerClipSquircle|LayerClipBevel) != 0
	hasRect := desc.Flags&LayerClipRect != 0

	var pTier ClipTier
	var pRect geom.RectF
	if id != 0 {
		pTier = pGPU.ClipTier()
		pRect = arrToRect(pGPU.ClipBounds)
		if pTier != ClipNone && (pRect.W <= 0 || pRect.H <= 0) {
			return ClipScissor, [4]float32{}, [4]float32{}, 0
		}
	}

	if !hasA8 && !hasRounded && !hasRect {
		if id == 0 {
			return ClipNone, [4]float32{}, [4]float32{}, 0
		}
		return pTier, pGPU.ClipBounds, pGPU.ClipRadii, pGPU.ClipAux
	}

	if hasA8 {
		var bounds [4]float32
		if desc.ClipBounds.W > 0 && desc.ClipBounds.H > 0 {
			wc := TransformRect(wt, desc.ClipBounds)
			if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
				wc = intersectRectF(wc, pRect)
			}
			bounds = rectToArr(wc)
		} else if id != 0 {
			bounds = pGPU.ClipBounds
		}
		return ClipA8Mask, bounds, scaleRadii(desc.ClipRadii, wt), desc.ClipMaskSlot
	}

	axisAligned := IsAxisAligned(wt)
	wc := TransformRect(wt, desc.ClipBounds)

	if hasRounded {
		radii := scaleRadii(desc.ClipRadii, wt)
		if !axisAligned || (id != 0 && (pTier == ClipRoundedSDF || pTier == ClipStencil || pTier == ClipA8Mask)) {
			if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
				wc = intersectRectF(wc, pRect)
			}
			return ClipStencil, rectToArr(wc), radii, 0
		}
		if pTier == ClipScissor && pRect.W > 0 && pRect.H > 0 && !rectContains(pRect, wc) {
			wc = intersectRectF(wc, pRect)
			return ClipStencil, rectToArr(wc), radii, 0
		}
		return ClipRoundedSDF, rectToArr(wc), radii, 0
	}

	// LayerClipRect only.
	if !axisAligned {
		if pTier != ClipNone && pRect.W > 0 && pRect.H > 0 {
			wc = intersectRectF(wc, pRect)
		}
		return ClipStencil, rectToArr(wc), [4]float32{}, 0
	}
	if pTier == ClipNone || pTier == ClipScissor {
		if pTier == ClipScissor && pRect.W > 0 && pRect.H > 0 {
			wc = intersectRectF(wc, pRect)
		}
		return ClipScissor, rectToArr(wc), [4]float32{}, 0
	}
	if pRect.W > 0 && pRect.H > 0 && rectContains(wc, pRect) {
		return pTier, pGPU.ClipBounds, pGPU.ClipRadii, pGPU.ClipAux
	}
	if pRect.W > 0 && pRect.H > 0 {
		wc = intersectRectF(wc, pRect)
	}
	if pTier == ClipA8Mask {
		return ClipA8Mask, rectToArr(wc), [4]float32{}, pGPU.ClipAux
	}
	return ClipStencil, rectToArr(wc), [4]float32{}, 0
}

func scaleRadii(r [4]float32, wt Transform2D) [4]float32 {
	if !IsAxisAligned(wt) {
		return r
	}
	s := min(wt[0], wt[3])
	if s == 1 {
		return r
	}
	return [4]float32{r[0] * s, r[1] * s, r[2] * s, r[3] * s}
}
