package scene

import (
	"image"
	"math"
)

// PassNone is the sentinel PassNode index indicating no parent or mask pass.
const PassNone uint16 = 0xffff

// PassKind identifies the purpose of a PassNode in the compiled frame pass graph.
type PassKind uint8

const (
	// PassRoot is the final swapchain / surface pass (always the last entry in FramePlan.Passes).
	PassRoot PassKind = iota
	// PassIsolate renders a layer subtree into a transient offscreen target for group opacity, blend, or masking.
	PassIsolate
	// PassMask renders a MaskLayer subtree exclusively into a mask target without emitting into parent color batches.
	PassMask
	// PassBlur renders a layer subtree into a transient target and applies a Gaussian/Dual-Kawase element blur.
	PassBlur
	// PassExport renders a layer subtree into a persistent export target identified by ExportID.
	PassExport
)

// PassOpKind selects the command recorded inside a PassNode.
type PassOpKind uint8

const (
	// OpDrawBatches executes a contiguous sub-slice of FramePlan.Batches into the current pass target.
	OpDrawBatches PassOpKind = iota
	// OpCompositePass composites a completed child PassNode onto the current pass target.
	OpCompositePass
)

// PassOp is a single ordered operation within a PassNode's pass command list.
type PassOp struct {
	Kind        PassOpKind
	PassIndex   uint16
	BatchStart  uint32
	BatchCount  uint32
	EarlyZStart uint32
	EarlyZCount uint32
	MaskPass    uint16
	Blend       BlendMode
	MaskMode    MaskMode
	Opacity             float32
	BlurRadius          float32
	ColorFilter         [3]float32
	BoundsPx            image.Rectangle
	HasColorFilter      bool
	EffectMaterial      uint16
	EffectPad           float32
	EffectTint          uint32
	EffectU0            [4]float32
	EffectU1            [4]float32
	EffectU2            [4]float32
	EffectTex           [3]uint16
	EffectFilterNearest bool
}

// PassNode describes one render pass in topological post-order (children and
// referenced mask passes always precede their consumers; PassRoot is always last).
type PassNode struct {
	Kind                PassKind
	LayerID             LayerID
	ParentPass          uint16
	MaskPass            uint16
	Blend               BlendMode
	MaskMode            MaskMode
	Opacity             float32
	BlurRadius          float32
	ColorFilter         [3]float32
	OpStart             uint32
	OpCount             uint32
	EarlyZTotalPrims    uint32
	ExportID            uint16
	ExportOnly          bool
	BoundsPx            image.Rectangle
	NeedsDstCopy        bool
	HasColorFilter      bool
	EffectMaterial      uint16
	EffectPad           float32
	EffectTint          uint32
	EffectU0            [4]float32
	EffectU1            [4]float32
	EffectU2            [4]float32
	EffectTex           [3]uint16
	EffectFilterNearest bool
}

// Ops returns the contiguous slice of PassOp commands belonging to n within plan.
func (n PassNode) Ops(plan *FramePlan) []PassOp {
	if plan == nil || n.OpCount == 0 || int(n.OpStart+n.OpCount) > len(plan.PassOps) {
		return nil
	}
	return plan.PassOps[n.OpStart : n.OpStart+n.OpCount]
}

type layerPassMeta struct {
	kind                PassKind
	ownsPass            bool
	blend               BlendMode
	maskMode            MaskMode
	maskLayer           LayerID
	opacity             float32
	blurRadius          float32
	colorFilter         [3]float32
	hasColorFilter      bool
	exportID            uint16
	exportOnly          bool
	effectMaterial      uint16
	effectPad           float32
	effectTint          uint32
	effectU0            [4]float32
	effectU1            [4]float32
	effectU2            [4]float32
	effectTex           [3]uint16
	effectFilterNearest bool
}

type passVisitItem struct {
	layer LayerID
	phase uint8
}

func (s *Scene) ensurePassScratch(nLayers int) {
	if cap(s.isMaskRoot) < nLayers {
		s.isMaskRoot = make([]bool, nLayers)
		s.inMaskSubtree = make([]LayerID, nLayers)
		s.layerRenderVisible = make([]bool, nLayers)
		s.layerNearestPass = make([]LayerID, nLayers)
		s.layerMaskTarget = make([]LayerID, nLayers)
		s.layerToPassIdx = make([]uint16, nLayers)
		s.layerPassMeta = make([]layerPassMeta, nLayers)
		s.layerPassDirty = make([]bool, nLayers)
		s.layerCurPassBounds = make([]image.Rectangle, nLayers)
		s.passChildHead = make([]int32, nLayers)
		s.passChildTail = make([]int32, nLayers)
		s.passChildNext = make([]int32, nLayers)
		s.passVisitState = make([]uint8, nLayers)
	} else {
		s.isMaskRoot = s.isMaskRoot[:nLayers]
		s.inMaskSubtree = s.inMaskSubtree[:nLayers]
		s.layerRenderVisible = s.layerRenderVisible[:nLayers]
		s.layerNearestPass = s.layerNearestPass[:nLayers]
		s.layerMaskTarget = s.layerMaskTarget[:nLayers]
		s.layerToPassIdx = s.layerToPassIdx[:nLayers]
		s.layerPassMeta = s.layerPassMeta[:nLayers]
		s.layerPassDirty = s.layerPassDirty[:nLayers]
		s.layerCurPassBounds = s.layerCurPassBounds[:nLayers]
		s.passChildHead = s.passChildHead[:nLayers]
		s.passChildTail = s.passChildTail[:nLayers]
		s.passChildNext = s.passChildNext[:nLayers]
		s.passVisitState = s.passVisitState[:nLayers]
	}
	clear(s.isMaskRoot)
	clear(s.inMaskSubtree)
	clear(s.layerRenderVisible)
	clear(s.layerNearestPass)
	clear(s.layerMaskTarget)
	clear(s.layerPassMeta)
	clear(s.layerPassDirty)
	clear(s.layerCurPassBounds)
	clear(s.passVisitState)
	for i := 0; i < nLayers; i++ {
		s.layerToPassIdx[i] = PassNone
		s.passChildHead[i] = -1
		s.passChildTail[i] = -1
		s.passChildNext[i] = -1
	}
}

func (s *Scene) resolveMaskRoots() {
	slots := s.layers.slots
	nLayers := len(slots)
	for _, id := range s.layerOrder {
		if id == 0 {
			continue
		}
		desc := slots[id].desc
		m := desc.MaskLayer
		if desc.MaskMode != MaskNone && m != 0 && m != id && int(m) < nLayers && slots[m].alive {
			s.isMaskRoot[m] = true
		}
	}
}

func (s *Scene) resolveLayerBlur(desc LayerDesc) (radius float32, paramDirty bool) {
	radius = desc.BlurRadius
	if desc.BlurParam != 0 {
		if e, ok := s.params.Get(desc.BlurParam); ok {
			if radius > 0 {
				radius *= e.Scalars[0]
			} else {
				radius = e.Scalars[0]
			}
		}
		paramDirty = s.params.IsDirty(desc.BlurParam)
	}
	if radius < 0 || math.IsNaN(float64(radius)) {
		radius = 0
	}
	return radius, paramDirty
}

func (s *Scene) emitPassGraph(viewport image.Rectangle, scale float32, dirtyParamMask [2]uint64, hadRemovals bool) {
	effScale := scale
	if effScale <= 0 {
		effScale = 1
	}

	s.batches = s.batches[:0]
	s.batchBounds = s.batchBounds[:0]
	s.passes = s.passes[:0]
	s.passOps = s.passOps[:0]
	s.planFlags = PlanHasPasses

	// Build pass child CSR lists in layerOrder (already sorted ascending by layerZ).
	for _, id := range s.layerOrder {
		if id == 0 {
			s.layerNearestPass[0] = 0
			continue
		}
		meta := s.layerPassMeta[id]
		p := s.layerParent[id]
		parentPassLayer := s.layerNearestPass[p]
		if meta.ownsPass {
			s.layerNearestPass[id] = id
			// Mask and ExportOnly subtrees never composite directly into their tree parent pass.
			if meta.kind != PassMask && !(meta.kind == PassExport && meta.exportOnly) {
				s.appendPassChild(parentPassLayer, id)
			}
		} else {
			s.layerNearestPass[id] = parentPassLayer
		}
	}

	// Iterative topological post-order DFS over detached ExportOnly subtrees first, then root 0,
	// guaranteeing PassRoot is always emitted last in FramePlan.Passes.
	visitRoot := func(start LayerID) {
		if s.passVisitState[start] != 0 {
			return
		}
		s.passVisitStack = append(s.passVisitStack[:0], passVisitItem{layer: start, phase: 0})
		for len(s.passVisitStack) > 0 {
			top := len(s.passVisitStack) - 1
			item := s.passVisitStack[top]
			if item.phase == 0 {
				if s.passVisitState[item.layer] != 0 {
					s.passVisitStack = s.passVisitStack[:top]
					continue
				}
				s.passVisitState[item.layer] = 1
				s.passVisitStack[top].phase = 1

				childStart := len(s.passVisitStack)
				for c := s.passChildHead[item.layer]; c != -1; c = s.passChildNext[c] {
					if s.passVisitState[c] == 0 {
						s.passVisitStack = append(s.passVisitStack, passVisitItem{layer: LayerID(c), phase: 0})
					}
				}
				// Reverse newly pushed children so the earliest child pops first.
				for l, r := childStart, len(s.passVisitStack)-1; l < r; l, r = l+1, r-1 {
					s.passVisitStack[l], s.passVisitStack[r] = s.passVisitStack[r], s.passVisitStack[l]
				}
				if ml := s.layerMaskTarget[item.layer]; ml != 0 && s.passVisitState[ml] == 0 {
					s.passVisitStack = append(s.passVisitStack, passVisitItem{layer: ml, phase: 0})
				}
				continue
			}

			s.passVisitStack = s.passVisitStack[:top]
			if s.passVisitState[item.layer] == 2 {
				continue
			}
			s.passVisitState[item.layer] = 2

			meta := s.layerPassMeta[item.layer]
			isDetached := item.layer == 0 || meta.kind == PassMask || (meta.kind == PassExport && meta.exportOnly)
			parentPass := PassNone
			if !isDetached {
				parentPass = s.layerToPassIdx[s.layerNearestPass[s.layerParent[item.layer]]]
			}
			maskPass := PassNone
			if ml := s.layerMaskTarget[item.layer]; ml != 0 {
				maskPass = s.layerToPassIdx[ml]
			}
			blurPx := float32(0)
			if (meta.kind == PassBlur || meta.kind == PassExport) && meta.blurRadius > 0 {
				blurPx = meta.blurRadius * effScale
			}
			passIdx := uint16(len(s.passes))
			s.layerToPassIdx[item.layer] = passIdx
			s.passes = append(s.passes, PassNode{
				Kind:                meta.kind,
				LayerID:             item.layer,
				ParentPass:          parentPass,
				MaskPass:            maskPass,
				Blend:               meta.blend,
				MaskMode:            meta.maskMode,
				Opacity:             meta.opacity,
				BlurRadius:          blurPx,
				ColorFilter:         meta.colorFilter,
				HasColorFilter:      meta.hasColorFilter,
				ExportID:            meta.exportID,
				ExportOnly:          meta.exportOnly,
				NeedsDstCopy:        meta.blend != BlendNormal,
				EffectMaterial:      meta.effectMaterial,
				EffectPad:           meta.effectPad,
				EffectTint:          meta.effectTint,
				EffectU0:            meta.effectU0,
				EffectU1:            meta.effectU1,
				EffectU2:            meta.effectU2,
				EffectTex:           meta.effectTex,
				EffectFilterNearest: meta.effectFilterNearest,
			})
			if meta.effectMaterial != 0 {
				s.planFlags |= PlanHasCustom
			}
		}
	}
	for _, id := range s.layerOrder {
		if id == 0 {
			continue
		}
		meta := s.layerPassMeta[id]
		if meta.ownsPass && meta.kind == PassExport && meta.exportOnly {
			visitRoot(id)
		}
	}
	visitRoot(0)

	// Fix ParentPass indices (parents are emitted AFTER children, so fill ParentPass once all IDs are assigned).
	for i := range s.passes {
		pn := &s.passes[i]
		isDetached := pn.Kind == PassRoot || pn.Kind == PassMask || (pn.Kind == PassExport && pn.ExportOnly)
		if !isDetached {
			pn.ParentPass = s.layerToPassIdx[s.layerNearestPass[s.layerParent[pn.LayerID]]]
		} else {
			pn.ParentPass = PassNone
		}
	}

	numPasses := len(s.passes)
	s.ensurePassOpScratch(numPasses)

	// Bucket sorted visible chunks into their target PassNode via CSR, and track per-pass content dirtiness.
	slots := s.slab.slots
	hasAnyDirtyParam := (dirtyParamMask[0] | dirtyParamMask[1]) != 0
	hasAnyDirtyBrush := s.brushes.HasDirty()

	for _, idx := range s.chunkOrder {
		sl := &slots[idx]
		if sl.count == 0 {
			continue
		}
		layer := s.resolvedLayers[sl.layer]
		clip := layer.ClipTier()
		if clip != ClipNone && (layer.ClipBounds[2] <= 0 || layer.ClipBounds[3] <= 0) {
			continue
		}
		passLayer := s.layerNearestPass[sl.layer]
		pIdx := s.layerToPassIdx[passLayer]
		if pIdx == PassNone {
			continue
		}
		s.passChunkCount[pIdx]++
		if sl.hasPrevBounds() {
			rPx := rectFToPixelRect(sl.prevWorldBounds, effScale)
			if !rPx.Empty() {
				s.passes[pIdx].BoundsPx = unionPixelRect(s.passes[pIdx].BoundsPx, rPx)
			}
		}
		if sl.isDirty() || s.layerDirty[sl.layer] || s.chunkHasDirtyParamOrBrush(sl, dirtyParamMask, hasAnyDirtyParam, hasAnyDirtyBrush) {
			s.passContentDirty[pIdx] = true
		}
	}

	totalBucketed := uint32(0)
	for p := 0; p < numPasses; p++ {
		s.passChunkStart[p] = totalBucketed
		s.passChunkCursor[p] = totalBucketed
		totalBucketed += s.passChunkCount[p]
	}
	s.passChunkStart[numPasses] = totalBucketed
	if cap(s.passChunks) < int(totalBucketed) {
		s.passChunks = make([]uint32, totalBucketed)
	} else {
		s.passChunks = s.passChunks[:totalBucketed]
	}

	for _, idx := range s.chunkOrder {
		sl := &slots[idx]
		if sl.count == 0 {
			continue
		}
		layer := s.resolvedLayers[sl.layer]
		clip := layer.ClipTier()
		if clip != ClipNone && (layer.ClipBounds[2] <= 0 || layer.ClipBounds[3] <= 0) {
			continue
		}
		pIdx := s.layerToPassIdx[s.layerNearestPass[sl.layer]]
		if pIdx == PassNone {
			continue
		}
		pos := s.passChunkCursor[pIdx]
		s.passChunks[pos] = idx
		s.passChunkCursor[pIdx] = pos + 1
	}

	// Bottom-up bounds resolution (post-order: children precede parents), blur halo expansion, and damage propagation.
	layerSlots := s.layers.slots
	for p := 0; p < numPasses; p++ {
		pn := &s.passes[p]
		b := pn.BoundsPx
		if pn.Kind == PassBlur && pn.BlurRadius > 0 && !b.Empty() {
			halo := int(math.Ceil(3.0 * float64(pn.BlurRadius)))
			b = expandPassHaloClipped(b, halo, pn.LayerID, s.layerParent, s.resolvedLayers, effScale)
		}
		if pn.EffectMaterial != 0 && pn.EffectPad > 0 && !b.Empty() {
			halo := int(math.Ceil(float64(pn.EffectPad * effScale)))
			if halo > 0 {
				b = expandPassHaloClipped(b, halo, pn.LayerID, s.layerParent, s.resolvedLayers, effScale)
			}
		}
		if !viewport.Empty() && !b.Empty() && !(pn.Kind == PassExport && pn.ExportOnly) {
			b = b.Intersect(viewport)
		}
		pn.BoundsPx = b
		s.layerCurPassBounds[pn.LayerID] = b
		if pn.Kind == PassMask && hadRemovals {
			s.passContentDirty[p] = true
		}

		if pn.MaskPass != PassNone && int(pn.MaskPass) < numPasses {
			if s.passContentDirty[pn.MaskPass] || s.layerPassDirty[s.passes[pn.MaskPass].LayerID] {
				s.passContentDirty[p] = true
				s.layerPassDirty[pn.LayerID] = true
			}
		}
		if pn.ParentPass != PassNone && int(pn.ParentPass) < numPasses {
			if !b.Empty() {
				s.passes[pn.ParentPass].BoundsPx = unionPixelRect(s.passes[pn.ParentPass].BoundsPx, b)
			}
			if s.passContentDirty[p] || s.layerPassDirty[pn.LayerID] {
				s.passContentDirty[pn.ParentPass] = true
			}
		}
	}

	// Record damage for dirty/changed pass metadata, removed passes, and mask dependencies.
	for i, prevMeta := range s.prevLayerPassMeta {
		if !prevMeta.ownsPass {
			continue
		}
		var prevB image.Rectangle
		if i < len(s.prevLayerPassBounds) {
			prevB = s.prevLayerPassBounds[i]
		}
		if i >= len(layerSlots) || !layerSlots[i].alive || !s.layerPassMeta[i].ownsPass {
			if !prevB.Empty() {
				s.recordDamagePixelRect(LayerID(i), prevB)
			}
		}
	}
	for p := 0; p < numPasses; p++ {
		pn := &s.passes[p]
		id := pn.LayerID
		if s.layerPassDirty[id] || ((pn.Kind == PassMask || pn.EffectMaterial != 0) && s.passContentDirty[p]) {
			if int(id) < len(s.prevLayerPassBounds) && !s.prevLayerPassBounds[id].Empty() {
				s.recordDamagePixelRect(id, s.prevLayerPassBounds[id])
			}
			if !pn.BoundsPx.Empty() {
				s.recordDamagePixelRect(id, pn.BoundsPx)
			}
		}
	}

	// Emit PassOps & DrawBatches for each PassNode using a 2-cursor merge over sorted chunks & child passes.
	for p := 0; p < numPasses; p++ {
		pn := &s.passes[p]
		opStart := uint32(len(s.passOps))

		chunkStart := s.passChunkStart[p]
		chunkEnd := s.passChunkStart[p+1]
		ci := chunkStart
		cChild := s.passChildHead[pn.LayerID]

		for ci < chunkEnd || cChild != -1 {
			if cChild != -1 && s.layerToPassIdx[cChild] == PassNone {
				cChild = s.passChildNext[cChild]
				continue
			}

			var childRank int32
			if cChild != -1 {
				childRank = s.layerZ[cChild]
			}
			emitChunks := ci < chunkEnd && (cChild == -1 || s.layerZ[slots[s.passChunks[ci]].layer] < childRank)
			if emitChunks {
				batchStart := uint32(len(s.batches))
				minBatchIdx := int(batchStart)
				for ci < chunkEnd {
					sl := &slots[s.passChunks[ci]]
					if cChild != -1 && s.layerZ[sl.layer] >= childRank {
						break
					}
					s.emitChunkBatches(sl, minBatchIdx)
					ci++
				}
				batchCount := uint32(len(s.batches)) - batchStart
				if batchCount > 0 {
					s.passOps = append(s.passOps, PassOp{
						Kind:       OpDrawBatches,
						PassIndex:  PassNone,
						MaskPass:   PassNone,
						BatchStart: batchStart,
						BatchCount: batchCount,
					})
				}
				continue
			}

			childPassIdx := s.layerToPassIdx[cChild]
			cNode := s.passes[childPassIdx]
			if !cNode.BoundsPx.Empty() {
				s.passOps = append(s.passOps, PassOp{
					Kind:                OpCompositePass,
					PassIndex:           childPassIdx,
					MaskPass:            cNode.MaskPass,
					Blend:               cNode.Blend,
					MaskMode:            cNode.MaskMode,
					Opacity:             cNode.Opacity,
					BlurRadius:          cNode.BlurRadius,
					ColorFilter:         cNode.ColorFilter,
					HasColorFilter:      cNode.HasColorFilter,
					BoundsPx:            cNode.BoundsPx,
					EffectMaterial:      cNode.EffectMaterial,
					EffectPad:           cNode.EffectPad,
					EffectTint:          cNode.EffectTint,
					EffectU0:            cNode.EffectU0,
					EffectU1:            cNode.EffectU1,
					EffectU2:            cNode.EffectU2,
					EffectTex:           cNode.EffectTex,
					EffectFilterNearest: cNode.EffectFilterNearest,
				})
			}
			cChild = s.passChildNext[cChild]
		}

		pn.OpStart = opStart
		pn.OpCount = uint32(len(s.passOps)) - opStart
	}

	s.syncPrevPassState(len(layerSlots))
}

func (s *Scene) appendPassChild(parent, child LayerID) {
	c := int32(child)
	s.passChildNext[c] = -1
	tail := s.passChildTail[parent]
	if tail == -1 {
		s.passChildHead[parent] = c
	} else {
		s.passChildNext[tail] = c
	}
	s.passChildTail[parent] = c
}

func (s *Scene) ensurePassOpScratch(numPasses int) {
	if cap(s.passChunkStart) < numPasses+1 {
		s.passChunkStart = make([]uint32, numPasses+1)
		s.passChunkCursor = make([]uint32, numPasses+1)
		s.passChunkCount = make([]uint32, numPasses)
		s.passContentDirty = make([]bool, numPasses)
	} else {
		s.passChunkStart = s.passChunkStart[:numPasses+1]
		s.passChunkCursor = s.passChunkCursor[:numPasses+1]
		s.passChunkCount = s.passChunkCount[:numPasses]
		s.passContentDirty = s.passContentDirty[:numPasses]
	}
	clear(s.passChunkCount)
	clear(s.passContentDirty)
}

func (s *Scene) syncPrevPassState(nLayers int) {
	if cap(s.prevLayerPassMeta) < nLayers {
		s.prevLayerPassMeta = make([]layerPassMeta, nLayers)
	} else {
		s.prevLayerPassMeta = s.prevLayerPassMeta[:nLayers]
	}
	copy(s.prevLayerPassMeta, s.layerPassMeta[:nLayers])

	if cap(s.prevLayerPassBounds) < nLayers {
		s.prevLayerPassBounds = make([]image.Rectangle, nLayers)
	} else {
		s.prevLayerPassBounds = s.prevLayerPassBounds[:nLayers]
	}
	copy(s.prevLayerPassBounds, s.layerCurPassBounds[:nLayers])
}

func (s *Scene) clearPrevPassesAndDamage() {
	for i, meta := range s.prevLayerPassMeta {
		if meta.ownsPass && i < len(s.prevLayerPassBounds) && !s.prevLayerPassBounds[i].Empty() {
			s.recordDamagePixelRect(LayerID(i), s.prevLayerPassBounds[i])
		}
	}
	s.prevLayerPassMeta = s.prevLayerPassMeta[:0]
	s.prevLayerPassBounds = s.prevLayerPassBounds[:0]
}

func expandPassHaloClipped(b image.Rectangle, halo int, layerID LayerID, layerParent []LayerID, resolved []LayerGPU, effScale float32) image.Rectangle {
	b = b.Inset(-halo)
	if layerID != 0 {
		parentLayer := layerParent[layerID]
		if parentLayer != 0 {
			pGPU := resolved[parentLayer]
			if pGPU.ClipTier() != ClipNone && pGPU.ClipBounds[2] > 0 && pGPU.ClipBounds[3] > 0 {
				clipPx := rectFToPixelRect(arrToRect(pGPU.ClipBounds), effScale)
				b = b.Intersect(clipPx)
			}
		}
	}
	return b
}

func unionPixelRect(a, b image.Rectangle) image.Rectangle {
	if a.Empty() {
		return b
	}
	if b.Empty() {
		return a
	}
	return a.Union(b)
}

func clamp01f(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
