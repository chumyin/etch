package scene

import (
	"math/bits"
	"slices"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
)

func computeChunkMeta(prims []Primitive, layer LayerID) (bounds geom.RectF, mask [2]uint64, atlasMask [3]uint64, hasBlur, hasGradient, hasMixedLayers bool) {
	first := true
	for i := range prims {
		p := &prims[i]
		if p.LayerID == 0 {
			p.LayerID = layer
		} else if p.LayerID != layer {
			hasMixedLayers = true
		}
		if p.Kind == PrimBackdropBlur && p.Extra[0] > 0 && p.Bounds[2] > 0 && p.Bounds[3] > 0 {
			hasBlur = true
		}
		if p.Flags&(PrimFlagGradient|PrimFlagBorderGradient) != 0 {
			hasGradient = true
		}
		if p.ParamID != 0 && p.Flags&PrimFlagInlineColor == 0 {
			w, bit := paramBloomBit(p.ParamID)
			mask[w] |= bit
		}
		if p.ExtraParamID != 0 && p.Flags&PrimFlagBorderGradient == 0 {
			w, bit := paramBloomBit(p.ExtraParamID)
			mask[w] |= bit
		}
		switch p.Kind {
		case PrimGlyph:
			if k := p.AtlasKind; k <= AtlasColor && p.AuxID < atlas.MaxPages {
				atlasMask[k] |= uint64(1) << p.AuxID
			}
		case PrimClipMask:
			if p.AuxID < atlas.MaxPages {
				atlasMask[AtlasShape] |= uint64(1) << p.AuxID
			}
		}
		lb := p.LocalBounds()
		if lb.W <= 0 || lb.H <= 0 {
			continue
		}
		if first {
			bounds = lb
			first = false
		} else {
			if lb.X < bounds.X {
				bounds.W = max(bounds.X+bounds.W, lb.X+lb.W) - lb.X
				bounds.X = lb.X
			} else if lb.X+lb.W > bounds.X+bounds.W {
				bounds.W = lb.X + lb.W - bounds.X
			}
			if lb.Y < bounds.Y {
				bounds.H = max(bounds.Y+bounds.H, lb.Y+lb.H) - lb.Y
				bounds.Y = lb.Y
			} else if lb.Y+lb.H > bounds.Y+bounds.H {
				bounds.H = lb.Y + lb.H - bounds.Y
			}
		}
	}
	return bounds, mask, atlasMask, hasBlur, hasGradient, hasMixedLayers
}

func (s *Slab) syncChunkAtlasMask(sl *chunkSlot, newMask [3]uint64) {
	if s.genPinner == nil {
		sl.atlasMask = [3]uint64{}
		sl.atlasPinEpoch = 0
		return
	}
	oldMask := sl.atlasMask
	if oldMask == ([3]uint64{}) && newMask == ([3]uint64{}) {
		return
	}
	if oldMask == newMask && s.pagePins != nil {
		allLive := true
		for k := range 3 {
			m := newMask[k]
			for m != 0 {
				bit := bits.TrailingZeros64(m)
				m &^= uint64(1) << bit
				pid := atlas.PageID(bit)
				curGen := s.genPinner.PageGen(AtlasKind(k), pid)
				pp := &s.pagePins[k][pid]
				if curGen == 0 || pp.refs == 0 || pp.gen != curGen || pp.epoch > sl.atlasPinEpoch {
					allLive = false
					break
				}
			}
			if !allLive {
				break
			}
		}
		if allLive {
			return
		}
	}
	oldEpoch := sl.atlasPinEpoch
	s.pinEpochSeq++
	curEpoch := s.pinEpochSeq

	// Pin newly referenced or repacked pages before unpinning released ones.
	var actualNew [3]uint64
	for k := range 3 {
		actualNew[k] = newMask[k]
		m := newMask[k]
		if m != 0 && s.pagePins == nil {
			s.pagePins = new([3][atlas.MaxPages]slabPagePin)
		}
		for m != 0 {
			bit := bits.TrailingZeros64(m)
			m &^= uint64(1) << bit
			pid := atlas.PageID(bit)
			pp := &s.pagePins[k][pid]
			wasPresent := oldMask[k]&(uint64(1)<<bit) != 0 && oldEpoch >= pp.epoch
			curGen := s.genPinner.PageGen(AtlasKind(k), pid)
			if curGen == 0 {
				actualNew[k] &^= uint64(1) << bit
				continue
			}
			if pp.refs == 0 || pp.gen != curGen {
				if pp.refs > 0 && pp.gen != curGen {
					// Forced repack recreated this page at curGen; advance epoch
					// so pre-repack chunks never unpin the fresh generation.
					pp.epoch = curEpoch
					pp.refs = 0
				}
				if !s.genPinner.PinPage(AtlasKind(k), pid, curGen) {
					actualNew[k] &^= uint64(1) << bit
					continue
				}
				pp.gen = curGen
				pp.refs = 1
			} else if !wasPresent {
				pp.refs++
			}
		}
	}

	// Unpin pages no longer referenced by this chunk (ignoring entries superseded by repack).
	if s.pagePins != nil {
		for k := range 3 {
			removed := oldMask[k] &^ actualNew[k]
			for removed != 0 {
				bit := bits.TrailingZeros64(removed)
				removed &^= uint64(1) << bit
				pid := atlas.PageID(bit)
				pp := &s.pagePins[k][pid]
				if pp.epoch > oldEpoch || pp.refs == 0 {
					continue
				}
				pp.refs--
				if pp.refs == 0 {
					s.genPinner.UnpinPage(AtlasKind(k), pid, pp.gen)
					pp.gen = 0
				}
			}
		}
	}

	sl.atlasMask = actualNew
	sl.atlasPinEpoch = curEpoch
}

func unionRectF(a, b geom.RectF) geom.RectF {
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

func (s *Slab) removeTrackingChunk(list *[]uint32, idxPtr func(*chunkSlot) *int32, sl *chunkSlot) {
	listIdx := idxPtr(sl)
	pos := int(*listIdx) - 1
	if pos < 0 {
		return
	}
	l := *list
	last := len(l) - 1
	if pos != last {
		moved := l[last]
		l[pos] = moved
		*idxPtr(&s.slots[moved]) = int32(pos + 1)
	}
	*list = l[:last]
	*listIdx = 0
}

func paramListIdxPtr(sl *chunkSlot) *int32 { return &sl.paramListIdx }
func brushListIdxPtr(sl *chunkSlot) *int32 { return &sl.brushListIdx }
func mixedListIdxPtr(sl *chunkSlot) *int32 { return &sl.mixedListIdx }
func layerListIdxPtr(sl *chunkSlot) *int32 { return &sl.layerListIdx }

func (s *Slab) ensureLayerList(layer LayerID) {
	need := int(layer) + 1
	if need <= len(s.layerChunks) {
		return
	}
	if cap(s.layerChunks) >= need {
		oldLen := len(s.layerChunks)
		s.layerChunks = s.layerChunks[:need]
		clear(s.layerChunks[oldLen:])
	} else {
		grown := make([][]uint32, need, max(cap(s.layerChunks)*2, need, 16))
		copy(grown, s.layerChunks)
		s.layerChunks = grown
	}
	if cap(s.layerGridVer) >= need {
		oldLen := len(s.layerGridVer)
		s.layerGridVer = s.layerGridVer[:need]
		clear(s.layerGridVer[oldLen:])
	} else {
		grown := make([]uint64, need, max(cap(s.layerGridVer)*2, need, 16))
		copy(grown, s.layerGridVer)
		s.layerGridVer = grown
	}
}

func (s *Slab) addLayerChunk(idx uint32, sl *chunkSlot) {
	if sl.layerListIdx != 0 {
		return
	}
	layer := sl.layer
	s.ensureLayerList(layer)
	s.layerChunks[layer] = append(s.layerChunks[layer], idx)
	sl.layerListIdx = int32(len(s.layerChunks[layer]))
	s.layerGridVer[layer]++
}

func (s *Slab) removeLayerChunk(sl *chunkSlot) {
	if sl.layerListIdx == 0 {
		return
	}
	layer := sl.layer
	s.removeTrackingChunk(&s.layerChunks[layer], layerListIdxPtr, sl)
	s.layerGridVer[layer]++
}

func (s *Slab) syncChunkTracking(idx uint32, sl *chunkSlot, wasBlur bool) {
	nowBlur := sl.hasBlur()
	if !wasBlur && nowBlur {
		s.blurChunkCount++
	} else if wasBlur && !nowBlur && s.blurChunkCount > 0 {
		s.blurChunkCount--
	}

	hasParam := (sl.paramMask[0] | sl.paramMask[1]) != 0
	if hasParam && sl.paramListIdx == 0 {
		s.paramChunks = append(s.paramChunks, idx)
		sl.paramListIdx = int32(len(s.paramChunks))
	} else if !hasParam && sl.paramListIdx != 0 {
		s.removeTrackingChunk(&s.paramChunks, paramListIdxPtr, sl)
	}

	hasBrush := sl.hasGradient()
	if hasBrush && sl.brushListIdx == 0 {
		s.brushChunks = append(s.brushChunks, idx)
		sl.brushListIdx = int32(len(s.brushChunks))
	} else if !hasBrush && sl.brushListIdx != 0 {
		s.removeTrackingChunk(&s.brushChunks, brushListIdxPtr, sl)
	}

	hasMixed := sl.hasMixedLayers()
	if hasMixed && sl.mixedListIdx == 0 {
		s.mixedLayerChunks = append(s.mixedLayerChunks, idx)
		sl.mixedListIdx = int32(len(s.mixedLayerChunks))
	} else if !hasMixed && sl.mixedListIdx != 0 {
		s.removeTrackingChunk(&s.mixedLayerChunks, mixedListIdxPtr, sl)
	}
}

func (s *Slab) clearChunkTracking(sl *chunkSlot) {
	if sl.hasBlur() && s.blurChunkCount > 0 {
		s.blurChunkCount--
	}
	if sl.paramListIdx != 0 {
		s.removeTrackingChunk(&s.paramChunks, paramListIdxPtr, sl)
	}
	if sl.brushListIdx != 0 {
		s.removeTrackingChunk(&s.brushChunks, brushListIdxPtr, sl)
	}
	if sl.mixedListIdx != 0 {
		s.removeTrackingChunk(&s.mixedLayerChunks, mixedListIdxPtr, sl)
	}
	if sl.layerListIdx != 0 {
		s.removeLayerChunk(sl)
	}
}

func (s *Slab) refreshChunkMeta(idx uint32, sl *chunkSlot, wasBlur, wasDirty bool) {
	bounds, mask, atlasMask, hasBlur, hasGradient, hasMixedLayers := computeChunkMeta(s.prims[sl.start:sl.start+sl.count], sl.layer)
	sl.localBounds = bounds
	sl.paramMask = mask
	sl.flags = packChunkFlags(true, wasDirty, hasBlur, hasGradient, sl.hasPrevBounds(), sl.wasVisible(), hasMixedLayers)
	s.syncChunkTracking(idx, sl, wasBlur)
	s.syncChunkAtlasMask(sl, atlasMask)
}

func (s *Slab) markSlotDirty(idx uint32, sl *chunkSlot) {
	if !sl.isDirty() {
		sl.flags |= chunkFlagDirty
		if !s.dirtyAll {
			if int(s.dirtyCount) < len(s.dirtyInline) {
				s.dirtyInline[s.dirtyCount] = idx
				s.dirtyCount++
			} else {
				s.dirtyAll = true
			}
		}
	}
}

func (s *Slab) appendDirty(start, count uint32) {
	if count == 0 {
		return
	}
	if n := len(s.dirty); n > 0 {
		last := &s.dirty[n-1]
		lastEnd := last.Start + last.Count
		end := start + count
		if start <= lastEnd && last.Start <= end {
			if start < last.Start {
				last.Start = start
			}
			if end > lastEnd {
				lastEnd = end
			}
			last.Count = lastEnd - last.Start
			return
		}
	}
	s.dirty = append(s.dirty, SlabRange{Start: start, Count: count})
}

const batchGradientFlags = PrimFlagGradient | PrimFlagBorderGradient

func primsBatchSignatureDiffers(a, b []Primitive, layer LayerID) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		p := &a[i]
		oldP := &b[i]
		al := p.LayerID
		if al == 0 {
			al = layer
		}
		if al != oldP.LayerID ||
			p.ShaderClass() != oldP.ShaderClass() ||
			(p.Kind == PrimBackdropBlur) != (oldP.Kind == PrimBackdropBlur) ||
			(p.Flags&batchGradientFlags) != (oldP.Flags&batchGradientFlags) ||
			((p.Kind == PrimGlyph || p.Kind == PrimClipMask || p.Kind == PrimImage) &&
				(p.AtlasKind != oldP.AtlasKind || p.AuxID != oldP.AuxID)) {
			return true
		}
	}
	return false
}

// UpdateChunk replaces a chunk's primitives, rewriting in place when len(prims)
// fits within the chunk's allocated slab capacity.
func (s *Slab) UpdateChunk(id ChunkID, prims []Primitive) bool {
	sl := s.slotFor(id)
	if sl == nil {
		return false
	}
	oldCount := int(sl.count)
	newCount := len(prims)
	oldBounds := sl.localBounds
	oldNonEmpty := sl.count > 0
	wasDirty := sl.isDirty()
	wasBlur := sl.hasBlur()
	wasMixed := sl.hasMixedLayers()
	batchChanged := true
	if uint32(newCount) <= sl.cap {
		if newCount == oldCount {
			batchChanged = primsBatchSignatureDiffers(prims, s.prims[sl.start:int(sl.start)+oldCount], sl.layer)
		}
		if newCount > 0 {
			copy(s.prims[sl.start:int(sl.start)+newCount], prims)
		}
		if newCount < oldCount {
			clear(s.prims[int(sl.start)+newCount : int(sl.start)+oldCount])
		}
		sl.count = uint32(newCount)
		s.refreshChunkMeta(id.Index(), sl, wasBlur, wasDirty)
		if newCount > 0 {
			s.appendDirty(sl.start, uint32(newCount))
		}
	} else {
		s.freeRange(sl.start, sl.cap)
		allocCap := chunkAllocCap(newCount)
		start := s.allocRange(allocCap)
		copy(s.prims[start:int(start)+newCount], prims)
		sl.start = start
		sl.cap = allocCap
		sl.count = uint32(newCount)
		s.refreshChunkMeta(id.Index(), sl, wasBlur, wasDirty)
		s.appendDirty(start, uint32(newCount))
	}
	if (sl.localBounds != oldBounds || (sl.count > 0) != oldNonEmpty || sl.hasMixedLayers() != wasMixed) && int(sl.layer) < len(s.layerGridVer) {
		s.layerGridVer[sl.layer]++
	}
	if sl.localBounds != oldBounds {
		s.boundsDirty = true
	}
	s.markSlotDirty(id.Index(), sl)
	s.livePrims += newCount - oldCount
	s.version++
	if batchChanged {
		s.batchMetaDirty = true
	}
	return true
}

// PatchPrimitive overwrites one 64-byte primitive inside chunk id in place,
// avoiding an O(N) chunk rescan when bounds and parameter references stay unchanged.
func (s *Slab) PatchPrimitive(id ChunkID, primIdx int, p Primitive) bool {
	sl := s.slotFor(id)
	if sl == nil || primIdx < 0 || primIdx >= int(sl.count) {
		return false
	}
	pos := sl.start + uint32(primIdx)
	if p.LayerID == 0 {
		p.LayerID = sl.layer
	}
	oldP := s.prims[pos]
	layerChanged := p.LayerID != oldP.LayerID
	if layerChanged ||
		p.ShaderClass() != oldP.ShaderClass() ||
		(p.Flags&batchGradientFlags) != (oldP.Flags&batchGradientFlags) ||
		((p.Kind == PrimGlyph || p.Kind == PrimClipMask || p.Kind == PrimImage) && (p.AtlasKind != oldP.AtlasKind || p.AuxID != oldP.AuxID)) {
		s.batchMetaDirty = true
	}
	s.prims[pos] = p
	fastOK := !layerChanged &&
		oldP.Kind == p.Kind &&
		oldP.ParamID == p.ParamID &&
		oldP.ExtraParamID == p.ExtraParamID &&
		(oldP.Flags&PrimFlagInlineColor) == (p.Flags&PrimFlagInlineColor) &&
		(oldP.Flags&(PrimFlagGradient|PrimFlagBorderGradient)) == (p.Flags&(PrimFlagGradient|PrimFlagBorderGradient)) &&
		p.LocalBounds() == oldP.LocalBounds()
	if fastOK && p.Kind == PrimBackdropBlur {
		fastOK = (p.Extra[0] > 0) == (oldP.Extra[0] > 0)
	}
	if !fastOK {
		oldBounds := sl.localBounds
		wasMixed := sl.hasMixedLayers()
		s.refreshChunkMeta(id.Index(), sl, sl.hasBlur(), sl.isDirty())
		if (sl.localBounds != oldBounds || sl.hasMixedLayers() != wasMixed) && int(sl.layer) < len(s.layerGridVer) {
			s.layerGridVer[sl.layer]++
		}
		if sl.localBounds != oldBounds {
			s.boundsDirty = true
		}
	} else if (p.Kind == PrimGlyph || p.Kind == PrimClipMask) &&
		(p.AtlasKind != oldP.AtlasKind || p.AuxID != oldP.AuxID) {
		_, _, atlasMask, _, _, _ := computeChunkMeta(s.prims[sl.start:sl.start+sl.count], sl.layer)
		s.syncChunkAtlasMask(sl, atlasMask)
	}
	s.markSlotDirty(id.Index(), sl)
	s.appendDirty(pos, 1)
	s.version++
	return true
}

// SetChunkLayer reassigns a chunk's layer and z-order, updating slab primitives in place.
func (s *Slab) SetChunkLayer(id ChunkID, layer LayerID, zOrder int32) bool {
	sl := s.slotFor(id)
	if sl == nil {
		return false
	}
	if sl.layer == layer && sl.zOrder == zOrder {
		return true
	}
	if sl.layer != layer {
		oldLayer := sl.layer
		s.removeLayerChunk(sl)
		if sl.count > 0 {
			for i := sl.start; i < sl.start+sl.count; i++ {
				if s.prims[i].LayerID == oldLayer || s.prims[i].LayerID == 0 {
					s.prims[i].LayerID = layer
				}
			}
			s.appendDirty(sl.start, sl.count)
		}
		sl.layer = layer
		if sl.hasMixedLayers() {
			s.refreshChunkMeta(id.Index(), sl, sl.hasBlur(), sl.isDirty())
		}
		s.addLayerChunk(id.Index(), sl)
	}
	sl.zOrder = zOrder
	s.markSlotDirty(id.Index(), sl)
	s.version++
	s.orderDirty = true
	s.batchMetaDirty = true
	return true
}

// AllocSeq returns the monotonically increasing chunk allocation sequence.
func (s *Slab) AllocSeq() uint64 { return s.allocSeq }

type layerOrderState struct {
	order    uint64
	maxClean uint64
}

// ChunkOrderSync tracks per-layer tie-break paint sequences during a tree-order
// walk, marking a chunk or layer dirty for incremental damage only when a clean
// entry crosses an earlier clean entry.
type ChunkOrderSync struct {
	layers     []layerOrderState
	layerState layerOrderState
}

// Reset clears per-layer counters while retaining backing storage for reuse.
func (s *ChunkOrderSync) Reset() {
	clear(s.layers)
	s.layerState = layerOrderState{}
}

// Visit assigns the next tree-order paint sequence to id on its owning layer.
func (s *ChunkOrderSync) Visit(sc *Scene, id ChunkID) {
	if sc == nil || !id.Valid() {
		return
	}
	sc.slab.syncChunkOrder(id, &s.layers)
}

// VisitLayer assigns the next tree-order tie-break sequence to a non-root layer.
func (s *ChunkOrderSync) VisitLayer(sc *Scene, id LayerID) {
	if sc == nil || id == 0 {
		return
	}
	s.layerState.order++
	sc.layers.syncOrder(id, s.layerState.order, &s.layerState.maxClean)
}

func (s *Slab) syncChunkOrder(id ChunkID, layers *[]layerOrderState) {
	sl := s.slotFor(id)
	if sl == nil {
		return
	}
	lid := int(sl.layer)
	if lid >= len(*layers) {
		*layers = growCopySlice(*layers, max(len(*layers)*2, lid+1))
	}
	st := &(*layers)[lid]
	st.order++
	nextSeq := st.order
	oldSeq := sl.allocSeq
	crossed := false
	if !sl.isDirty() {
		if oldSeq < st.maxClean {
			crossed = true
		} else {
			st.maxClean = oldSeq
		}
	}
	if oldSeq == nextSeq && !crossed {
		return
	}
	sl.allocSeq = nextSeq
	if nextSeq > s.allocSeq {
		s.allocSeq = nextSeq
	}
	if crossed {
		s.markSlotDirty(id.Index(), sl)
	}
	if lid < len(s.layerGridVer) {
		s.layerGridVer[lid]++
	}
	s.version++
	s.orderDirty = true
	s.batchMetaDirty = true
}

// SetChunkAtlasRefs updates explicit retained atlas page pins held by chunk id,
// pinning new references before unpinning replaced ones. If any new reference
// fails to pin, newly acquired pins are rolled back and false is returned.
func (s *Slab) SetChunkAtlasRefs(id ChunkID, refs []AtlasRef) bool {
	sl := s.slotFor(id)
	if sl == nil {
		return false
	}
	slotIdx := id.Index()
	var oldRefs []AtlasRef
	if s.explicitRefs != nil {
		oldRefs = s.explicitRefs[slotIdx]
	}
	if s.pinner != nil {
		for i, r := range refs {
			if !s.pinner.PinPage(r.Kind, r.Page, r.Gen) {
				for j := 0; j < i; j++ {
					prev := refs[j]
					s.pinner.UnpinPage(prev.Kind, prev.Page, prev.Gen)
				}
				return false
			}
		}
		for _, old := range oldRefs {
			s.pinner.UnpinPage(old.Kind, old.Page, old.Gen)
		}
	}
	if len(refs) == 0 {
		if s.explicitRefs != nil {
			delete(s.explicitRefs, slotIdx)
		}
	} else {
		if s.explicitRefs == nil {
			s.explicitRefs = make(map[uint32][]AtlasRef, 8)
		}
		s.explicitRefs[slotIdx] = append(oldRefs[:0], refs...)
	}
	return true
}

// DrainDirtyRanges sorts and merges overlapping or adjacent dirty primitive
// ranges into an internal reusable buffer (0 allocs in steady state), clamping
// away any trimmed trailing ranges released before drain.
func (s *Slab) DrainDirtyRanges() []SlabRange {
	if len(s.dirty) == 0 {
		return nil
	}
	slabLen := uint32(len(s.prims))
	slices.SortFunc(s.dirty, func(a, b SlabRange) int {
		if a.Start < b.Start {
			return -1
		}
		if a.Start > b.Start {
			return 1
		}
		if a.Count < b.Count {
			return -1
		}
		if a.Count > b.Count {
			return 1
		}
		return 0
	})
	out := s.dirtyOut[:0]
	var cur SlabRange
	hasCur := false
	for _, r := range s.dirty {
		if r.Start >= slabLen || r.Count == 0 {
			continue
		}
		if r.Start+r.Count > slabLen {
			r.Count = slabLen - r.Start
		}
		if !hasCur {
			cur = r
			hasCur = true
			continue
		}
		curEnd := cur.Start + cur.Count
		if r.Start <= curEnd {
			rEnd := r.Start + r.Count
			if rEnd > curEnd {
				cur.Count = rEnd - cur.Start
			}
		} else {
			out = append(out, cur)
			cur = r
		}
	}
	if hasCur && cur.Count > 0 {
		out = append(out, cur)
	}
	s.dirtyOut = out
	s.dirty = s.dirty[:0]
	return out
}

// ClearDirty resets per-chunk dirty flags after frame damage has been gathered.
func (s *Slab) ClearDirty() {
	if s.dirtyAll {
		for i := range s.slots {
			s.slots[i].flags &^= chunkFlagDirty
		}
		s.dirtyAll = false
	} else {
		for _, idx := range s.dirtyInline[:s.dirtyCount] {
			if int(idx) < len(s.slots) {
				s.slots[idx].flags &^= chunkFlagDirty
			}
		}
	}
	s.dirtyCount = 0
	s.orderDirty = false
	s.batchMetaDirty = false
	s.boundsDirty = false
}

// MarkLiveCurves sets mark[AuxID] = true for every PrimCurve primitive in alive chunks.
func (s *Slab) MarkLiveCurves(mark []bool) {
	if s == nil || len(mark) == 0 {
		return
	}
	for idx := range s.slots {
		sl := &s.slots[idx]
		if !sl.isAlive() || sl.count == 0 {
			continue
		}
		prims := s.prims[sl.start : sl.start+sl.count]
		for i := range prims {
			p := &prims[i]
			if p.Kind == PrimCurve && int(p.AuxID) < len(mark) {
				mark[p.AuxID] = true
			}
		}
	}
}

// RemapCurves updates PrimCurve AuxIDs in alive chunks according to remap and
// marks updated primitive slots dirty for incremental GPU slab upload.
func (s *Slab) RemapCurves(remap []uint16) {
	if s == nil || len(remap) == 0 {
		return
	}
	changed := false
	for idx := range s.slots {
		sl := &s.slots[idx]
		if !sl.isAlive() || sl.count == 0 {
			continue
		}
		prims := s.prims[sl.start : sl.start+sl.count]
		for i := range prims {
			p := &prims[i]
			if p.Kind != PrimCurve || int(p.AuxID) >= len(remap) {
				continue
			}
			if newID := remap[p.AuxID]; newID != 0 && newID != p.AuxID {
				p.AuxID = newID
				s.appendDirty(sl.start+uint32(i), 1)
				changed = true
			}
		}
	}
	if changed {
		s.version++
	}
}
