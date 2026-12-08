package ui

import (
	"cmp"
	"slices"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/rt/engine"
)

func (v *View) onResidency(_ *engine.Surface, tier gpu.ResidencyTier) {
	if v == nil || v.detached.Load() || tier < gpu.ResidencyTier1B {
		return
	}
	v.TrimMemory(tier)
}

// TrimMemory shrinks trailing unallocated capacity in arena slabs, sparse tables,
// and oversized scratch buffers under ResidencyTier1B, ResidencyHidden, or
// ResidencyLowMemory pressure without relocating any live NodeID, ScopeID, or
// cold slab index.
func (v *View) TrimMemory(tier gpu.ResidencyTier) int {
	if v == nil || v.detached.Load() || tier < gpu.ResidencyTier1B {
		return 0
	}
	aggressive := tier >= gpu.ResidencyLowMemory
	var freeBits []uint64
	reclaimed := 0

	var r int
	v.nodes, v.freeNodes, freeBits, r = trimTrailingFree(v.nodes, v.freeNodes, freeBits, 1, 64, aggressive)
	reclaimed += r
	v.scopes, v.freeScopes, freeBits, r = trimTrailingFree(v.scopes, v.freeScopes, freeBits, 2, 16, aggressive)
	reclaimed += r
	v.coldLayouts, v.freeLayouts, freeBits, r = trimTrailingFree(v.coldLayouts, v.freeLayouts, freeBits, 1, 16, aggressive)
	reclaimed += r
	v.coldMeasureCaches, v.freeMeasureCaches, freeBits, r = trimTrailingFree(v.coldMeasureCaches, v.freeMeasureCaches, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldLayoutExtras, v.freeLayoutExtras, freeBits, r = trimTrailingFree(v.coldLayoutExtras, v.freeLayoutExtras, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldGrids, v.freeGrids, freeBits, r = trimTrailingFree(v.coldGrids, v.freeGrids, freeBits, 1, 4, aggressive)
	reclaimed += r
	reclaimed += v.compactGridTracks(aggressive)
	v.coldAnchors, v.freeAnchors, freeBits, r = trimTrailingFree(v.coldAnchors, v.freeAnchors, freeBits, 1, 4, aggressive)
	reclaimed += r
	if len(v.coldAnchorRefs) > len(v.coldAnchors) {
		clear(v.coldAnchorRefs[len(v.coldAnchors):])
		v.coldAnchorRefs = v.coldAnchorRefs[:len(v.coldAnchors)]
	}
	v.coldScrolls, v.freeScrolls, freeBits, r = trimTrailingFree(v.coldScrolls, v.freeScrolls, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.coldStickies, v.freeStickies, freeBits, r = trimTrailingFree(v.coldStickies, v.freeStickies, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.coldPaints, v.freePaints, freeBits, r = trimTrailingFree(v.coldPaints, v.freePaints, freeBits, 1, 16, aggressive)
	reclaimed += r
	v.brushSlots, v.freeBrushSlots, freeBits, r = trimTrailingFree(v.brushSlots, v.freeBrushSlots, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldStatePaints, v.freeStatePaints, freeBits, r = trimTrailingFree(v.coldStatePaints, v.freeStatePaints, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldStateExtras, v.freeStateExtras, freeBits, r = trimTrailingFree(v.coldStateExtras, v.freeStateExtras, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.coldBorders, v.freeBorders, freeBits, r = trimTrailingFree(v.coldBorders, v.freeBorders, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldShadows, v.freeShadows, freeBits, r = trimTrailingFree(v.coldShadows, v.freeShadows, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldBlurs, v.freeBlurs, freeBits, r = trimTrailingFree(v.coldBlurs, v.freeBlurs, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.coldFilters, v.freeFilters, freeBits, r = trimTrailingFree(v.coldFilters, v.freeFilters, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldCustomEffects, v.freeCustomEffects, freeBits, r = trimTrailingFree(v.coldCustomEffects, v.freeCustomEffects, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.coldLayers, v.freeLayers, freeBits, r = trimTrailingFree(v.coldLayers, v.freeLayers, freeBits, 1, 16, aggressive)
	reclaimed += r
	v.coldLayerLinks, v.freeLayerLinks, freeBits, r = trimTrailingFree(v.coldLayerLinks, v.freeLayerLinks, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldTransforms3D, v.freeTransforms3D, freeBits, r = trimTrailingFree(v.coldTransforms3D, v.freeTransforms3D, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.coldTransitions, v.freeTransitions, freeBits, r = trimTrailingFree(v.coldTransitions, v.freeTransitions, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.coldTextExtras, v.freeTextExtras, freeBits, r = trimTrailingFree(v.coldTextExtras, v.freeTextExtras, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.nodeHooks, v.freeHooks, freeBits, r = trimTrailingFree(v.nodeHooks, v.freeHooks, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.drawNodes, v.freeDraws, freeBits, r = trimTrailingFree(v.drawNodes, v.freeDraws, freeBits, 1, 2, aggressive)
	reclaimed += r
	v.rtAnchors, v.freeRtAnchors, freeBits, r = trimTrailingFree(v.rtAnchors, v.freeRtAnchors, freeBits, 1, 2, aggressive)
	reclaimed += r
	v.interacts, v.freeInteracts, freeBits, r = trimTrailingFree(v.interacts, v.freeInteracts, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.accessNodes, v.freeAccesses, freeBits, r = trimTrailingFree(v.accessNodes, v.freeAccesses, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.dragSources, v.freeDragSources, freeBits, r = trimTrailingFree(v.dragSources, v.freeDragSources, freeBits, 1, 2, aggressive)
	reclaimed += r
	v.dropTargets, v.freeDropTargets, freeBits, r = trimTrailingFree(v.dropTargets, v.freeDropTargets, freeBits, 1, 2, aggressive)
	reclaimed += r
	v.portalConfigs, v.freePortalConfigs, freeBits, r = trimTrailingFree(v.portalConfigs, v.freePortalConfigs, freeBits, 1, 2, aggressive)
	reclaimed += r
	v.textInputs, v.freeTextInputs, freeBits, r = trimTrailingFree(v.textInputs, v.freeTextInputs, freeBits, 1, 2, aggressive)
	reclaimed += r
	v.sharedSlots, v.freeSharedSlots, freeBits, r = trimTrailingFree(v.sharedSlots, v.freeSharedSlots, freeBits, 1, 8, aggressive)
	reclaimed += r
	v.colorBinds, v.freeColorBinds, freeBits, r = trimTrailingFree(v.colorBinds, v.freeColorBinds, freeBits, 1, 16, aggressive)
	reclaimed += r
	v.chunkMemos, v.freeChunkMemos, freeBits, r = trimTrailingFree(v.chunkMemos, v.freeChunkMemos, freeBits, 1, 16, aggressive)
	reclaimed += r

	v.pendingMu.Lock()
	if len(v.pendingTxtSlots) == 0 {
		v.coldTexts, v.freeTexts, freeBits, r = trimTrailingFree(v.coldTexts, v.freeTexts, freeBits, 1, 16, aggressive)
		reclaimed += r
		if len(v.pendingTxtQueued) > len(v.coldTexts) {
			v.pendingTxtQueued = v.pendingTxtQueued[:len(v.coldTexts)]
		}
		v.pendingTxtQueued, r = trimBoolCap(v.pendingTxtQueued, max(len(v.coldTexts), 16), aggressive)
		reclaimed += r
	}
	v.pendingMu.Unlock()

	v.chunkMemoIdx, r = trimTrailingZeroUint32(v.chunkMemoIdx, 1, 64, aggressive)
	reclaimed += r
	v.deferredSubtreeIdx, r = trimTrailingZeroUint32(v.deferredSubtreeIdx, 0, 16, aggressive)
	reclaimed += r
	v.flowIndices, v.freeFlowIdx, freeBits, r = trimTrailingFree(v.flowIndices, v.freeFlowIdx, freeBits, 1, 4, aggressive)
	reclaimed += r
	v.flowMarks, r = trimTrailingZeroUint32(v.flowMarks, 0, 64, aggressive)
	reclaimed += r
	reclaimed += trimEmptyScratch(&v.flowLiveScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.flowProtScratch, 16, aggressive)
	v.hitSubtreeBits, r = trimHitBits(v.hitSubtreeBits, len(v.nodes), aggressive)
	reclaimed += r
	v.deferBlockerBits, r = trimHitBits(v.deferBlockerBits, len(v.nodes), aggressive)
	reclaimed += r
	if len(v.textBlockPool) > 0 {
		for i, tb := range v.textBlockPool {
			if tb != nil {
				tb.Free()
				v.textBlockPool[i] = nil
			}
		}
		v.textBlockPool = v.textBlockPool[:0]
		if aggressive {
			v.textBlockPool = nil
		}
	}

	reclaimed += trimEmptyScratch(&v.primBuf, 256, aggressive)
	reclaimed += trimEmptyScratch(&v.layoutChildScratch, 256, aggressive)
	reclaimed += trimEmptyScratch(&v.layoutLineScratch, 128, aggressive)
	reclaimed += trimEmptyScratch(&v.gridTrackScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.gridItemScratch, 128, aggressive)
	reclaimed += trimEmptyScratch(&v.gridOccScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.preLayoutScratch, 256, aggressive)
	reclaimed += trimEmptyScratch(&v.customChildScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.onLayoutScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.scrollOffsetScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.focusOrderScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.layoutHitScratch, 64, aggressive)
	reclaimed += trimEmptyScratch(&v.ctx.oldSibScratch, 128, aggressive)
	if len(v.ctx.keyCachePool) > 0 {
		v.ctx.keyCachePool = nil
	}
	if aggressive {
		if len(v.accessLiveGen) > 0 {
			v.accessLiveGen = make(map[uint64]uint32)
		}
	}
	for i := 1; i < len(v.scopes); i++ {
		ss := &v.scopes[i]
		if cap(ss.forBoxFree) > 0 {
			reclaimed += cap(ss.forBoxFree) * int(unsafe.Sizeof(any(nil)))
			clear(ss.forBoxFree)
			ss.forBoxFree = nil
		}
	}
	v.layoutScratchHint = 0
	return reclaimed
}

func (v *View) compactGridTracks(aggressive bool) int {
	if len(v.gridTracks) == 0 && cap(v.gridTracks) == 0 {
		return 0
	}
	liveTracks := 0
	for i := 1; i < len(v.coldGrids); i++ {
		cg := v.coldGrids[i]
		liveTracks += int(cg.colLen) + int(cg.rowLen)
	}
	oldCap := cap(v.gridTracks)
	trackSize := int(unsafe.Sizeof(Track{}))
	if liveTracks == 0 {
		if !aggressive && oldCap <= 64 {
			if len(v.gridTracks) > 0 {
				clear(v.gridTracks)
				v.gridTracks = v.gridTracks[:0]
			}
			return 0
		}
		v.gridTracks = nil
		return oldCap * trackSize
	}
	if !slabOverThreshold(oldCap, liveTracks, 32, aggressive) && len(v.gridTracks) <= liveTracks*2+32 {
		return 0
	}
	targetCap := max(liveTracks, 32)
	if !aggressive {
		targetCap = max(liveTracks+liveTracks/4, 32)
	}
	packed := make([]Track, 0, targetCap)
	for i := 1; i < len(v.coldGrids); i++ {
		cg := &v.coldGrids[i]
		if cg.colLen > 0 {
			off := uint32(len(packed))
			packed = append(packed, v.gridTracks[cg.colOff:cg.colOff+uint32(cg.colLen)]...)
			cg.colOff = off
			cg.colCap = cg.colLen
		} else {
			cg.colOff = 0
			cg.colCap = 0
		}
		if cg.rowLen > 0 {
			off := uint32(len(packed))
			packed = append(packed, v.gridTracks[cg.rowOff:cg.rowOff+uint32(cg.rowLen)]...)
			cg.rowOff = off
			cg.rowCap = cg.rowLen
		} else {
			cg.rowOff = 0
			cg.rowCap = 0
		}
	}
	v.gridTracks = packed
	return max(oldCap-cap(packed), 0) * trackSize
}

func slabOverThreshold(curCap, need, minCap int, aggressive bool) bool {
	if curCap <= minCap || curCap <= need {
		return false
	}
	if aggressive {
		return curCap > max(need+need/4, minCap)
	}
	return curCap > max(need*2, minCap)
}

func trimTrailingFree[T any, I ~uint32](s []T, free []I, bits []uint64, minLen, minCap int, aggressive bool) ([]T, []I, []uint64, int) {
	if len(s) <= minLen && cap(s) <= minCap && cap(free) <= minCap {
		return s, free, bits, 0
	}
	words := (len(s) + 63) / 64
	if cap(bits) < words {
		bits = make([]uint64, words)
	} else {
		bits = bits[:words]
		clear(bits)
	}
	for _, f := range free {
		idx := int(f)
		if idx >= minLen && idx < len(s) {
			bits[idx>>6] |= 1 << (uint(idx) & 63)
		}
	}
	newLen := len(s)
	for newLen > minLen {
		idx := newLen - 1
		if bits[idx>>6]&(1<<(uint(idx)&63)) == 0 {
			break
		}
		newLen--
	}
	oldElemCap := cap(s)
	oldFreeCap := cap(free)
	if newLen < len(s) {
		clear(s[newLen:])
		s = s[:newLen]
		out := free[:0]
		for _, f := range free {
			if int(f) < newLen {
				out = append(out, f)
			}
		}
		clear(free[len(out):])
		free = out
	}
	if len(free) > 1 {
		// Sort descending so LIFO pops reuse lowest indices first and pack slabs downward.
		slices.SortFunc(free, func(a, b I) int { return cmp.Compare(b, a) })
	}
	if slabOverThreshold(cap(s), newLen, minCap, aggressive) {
		targetCap := max(newLen, minCap)
		if !aggressive {
			targetCap = max(newLen+newLen/4, minCap)
		}
		shrunk := make([]T, newLen, targetCap)
		copy(shrunk, s)
		s = shrunk
	}
	if slabOverThreshold(cap(free), len(free), minCap, aggressive) {
		var shrunkFree []I
		if len(free) > 0 || !aggressive {
			targetCap := max(len(free), minCap)
			shrunkFree = make([]I, len(free), targetCap)
			copy(shrunkFree, free)
		}
		free = shrunkFree
	}
	reclaimed := max(oldElemCap-cap(s), 0)*int(unsafe.Sizeof(*new(T))) +
		max(oldFreeCap-cap(free), 0)*int(unsafe.Sizeof(*new(I)))
	return s, free, bits, reclaimed
}

func trimTrailingZeroUint32(s []uint32, minLen, minCap int, aggressive bool) ([]uint32, int) {
	newLen := len(s)
	for newLen > minLen && s[newLen-1] == 0 {
		newLen--
	}
	oldCap := cap(s)
	s = s[:newLen]
	if slabOverThreshold(oldCap, newLen, minCap, aggressive) {
		targetCap := max(newLen, minCap)
		if !aggressive && newLen > 0 {
			targetCap = max(newLen+newLen/4, minCap)
		}
		shrunk := make([]uint32, newLen, targetCap)
		copy(shrunk, s)
		s = shrunk
	}
	return s, max(oldCap-cap(s), 0) * int(unsafe.Sizeof(uint32(0)))
}

func trimBoolCap(s []bool, minCap int, aggressive bool) ([]bool, int) {
	oldCap := cap(s)
	if !slabOverThreshold(oldCap, len(s), minCap, aggressive) {
		return s, 0
	}
	targetCap := max(len(s), minCap)
	shrunk := make([]bool, len(s), targetCap)
	copy(shrunk, s)
	return shrunk, max(oldCap-cap(shrunk), 0)
}

func trimHitBits(s []uint64, nodeLen int, aggressive bool) ([]uint64, int) {
	need := int(nodeLen>>6) + 1
	oldCap := cap(s)
	if len(s) > need {
		clear(s[need:])
		s = s[:need]
	}
	if slabOverThreshold(oldCap, len(s), 16, aggressive) {
		targetCap := max(len(s), 16)
		shrunk := make([]uint64, len(s), targetCap)
		copy(shrunk, s)
		s = shrunk
	}
	return s, max(oldCap-cap(s), 0) * 8
}

func trimEmptyScratch[T any](s *[]T, maxKeepCap int, aggressive bool) int {
	if len(*s) != 0 {
		return 0
	}
	oldCap := cap(*s)
	limit := maxKeepCap
	if aggressive {
		limit = min(maxKeepCap, 64)
	}
	if oldCap <= limit {
		return 0
	}
	*s = nil
	return oldCap * int(unsafe.Sizeof(*new(T)))
}
