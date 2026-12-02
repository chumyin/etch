package scene

import (
	"math/bits"
	"slices"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
)

// ChunkID stably identifies a retained chunk inside a Slab, packing a non-zero
// 32-bit generation in the high word and slot index in the low word.
type ChunkID uint64

func makeChunkID(idx, gen uint32) ChunkID {
	return ChunkID(uint64(gen)<<32 | uint64(idx))
}

// Valid reports whether id can refer to an allocated chunk.
func (id ChunkID) Valid() bool { return id>>32 != 0 }

// Index returns the dense slot index of id.
func (id ChunkID) Index() uint32 { return uint32(id) }

// Gen returns the slot generation of id.
func (id ChunkID) Gen() uint32 { return uint32(id >> 32) }

// SlabRange identifies a contiguous primitive span inside a Slab.
type SlabRange struct {
	Start, Count uint32
}

// AtlasRef records a retained texture page reference held by a chunk.
type AtlasRef struct {
	Kind AtlasKind
	Page atlas.PageID
	Gen  uint64
}

// AtlasPinner pins and unpins atlas pages referenced by retained GPU chunks.
type AtlasPinner interface {
	PinPage(kind AtlasKind, page atlas.PageID, gen uint64) bool
	UnpinPage(kind AtlasKind, page atlas.PageID, gen uint64) bool
}

// AtlasGenPinner extends AtlasPinner with live page generation lookup for
// automatic zero-alloc chunk page pinning.
type AtlasGenPinner interface {
	AtlasPinner
	PageGen(kind AtlasKind, page atlas.PageID) uint64
}

type slabPagePin struct {
	refs  uint32
	gen   uint64
	epoch uint64
}

// SlabStats summarizes capacity, utilization, and churn of a Slab.
type SlabStats struct {
	LiveChunks     int
	LivePrimitives int
	SlabCapacity   int
	FreeBlocks     int
	BackingBytes   int
	Generation     uint64
	Version        uint64
}

type chunkFlags uint8

const (
	chunkFlagAlive chunkFlags = 1 << iota
	chunkFlagDirty
	chunkFlagHasBlur
	chunkFlagHasGradient
	chunkFlagHasPrevBounds
	chunkFlagWasVisible
)

type chunkSlot struct {
	localBounds     geom.RectF
	prevWorldBounds geom.RectF
	paramMask       [2]uint64
	atlasMask       [3]uint64
	atlasPinEpoch   uint64
	allocSeq        uint64
	gen             uint32
	start           uint32
	count           uint32
	cap             uint32
	zOrder          int32
	paramListIdx    int32
	brushListIdx    int32
	layer           LayerID
	flags           chunkFlags
}

func (c *chunkSlot) isAlive() bool       { return c.flags&chunkFlagAlive != 0 }
func (c *chunkSlot) isDirty() bool       { return c.flags&chunkFlagDirty != 0 }
func (c *chunkSlot) hasBlur() bool       { return c.flags&chunkFlagHasBlur != 0 }
func (c *chunkSlot) hasGradient() bool   { return c.flags&chunkFlagHasGradient != 0 }
func (c *chunkSlot) hasPrevBounds() bool { return c.flags&chunkFlagHasPrevBounds != 0 }
func (c *chunkSlot) wasVisible() bool    { return c.flags&chunkFlagWasVisible != 0 }

func packChunkFlags(alive, dirty, hasBlur, hasGradient, hasPrevBounds, wasVisible bool) chunkFlags {
	var f chunkFlags
	if alive {
		f |= chunkFlagAlive
	}
	if dirty {
		f |= chunkFlagDirty
	}
	if hasBlur {
		f |= chunkFlagHasBlur
	}
	if hasGradient {
		f |= chunkFlagHasGradient
	}
	if hasPrevBounds {
		f |= chunkFlagHasPrevBounds
	}
	if wasVisible {
		f |= chunkFlagWasVisible
	}
	return f
}

// Slab manages a contiguous slice of 64-byte Primitives partitioned into
// retained chunks with free-list coalescing, dirty upload-range coalescing,
// per-chunk parameter bloom masks, and automatic noscan atlas page pinning.
type Slab struct {
	prims        []Primitive
	slots        []chunkSlot
	freeSlots    []uint32
	paramChunks  []uint32
	brushChunks  []uint32
	dirtyInline  [16]uint32
	dirtyCount   uint8
	dirtyAll     bool
	freeRanges   []SlabRange
	dirty        []SlabRange
	dirtyOut     []SlabRange
	pinner       AtlasPinner
	genPinner    AtlasGenPinner
	pagePins     *[3][atlas.MaxPages]slabPagePin
	pinEpochSeq  uint64
	explicitRefs map[uint32][]AtlasRef

	liveChunks     int
	livePrims      int
	blurChunkCount int
	allocSeq       uint64
	gen            uint64
	version        uint64
	orderDirty     bool
	batchMetaDirty bool
}

// NewSlab creates a retained primitive Slab with optional page pinner.
func NewSlab(pinner AtlasPinner) *Slab {
	gp, _ := pinner.(AtlasGenPinner)
	return &Slab{
		prims:     make([]Primitive, 0, 256),
		slots:     make([]chunkSlot, 0, 64),
		pinner:    pinner,
		genPinner: gp,
		gen:       1,
	}
}

// SetPinner attaches or replaces the AtlasPinner used for chunk atlas refs.
func (s *Slab) SetPinner(pinner AtlasPinner) {
	s.pinner = pinner
	s.genPinner, _ = pinner.(AtlasGenPinner)
}

// LiveChunks returns the number of currently allocated chunks in O(1).
func (s *Slab) LiveChunks() int {
	if s == nil {
		return 0
	}
	return s.liveChunks
}

// LivePrims returns the total number of primitives across all live chunks in O(1).
func (s *Slab) LivePrims() int {
	if s == nil {
		return 0
	}
	return s.livePrims
}

func chunkAllocCap(count int) uint32 {
	if count <= 0 {
		return 0
	}
	if count <= 16 {
		return uint32((count + 3) &^ 3)
	}
	return uint32((count + 7) &^ 7)
}

func (s *Slab) allocRange(need uint32) uint32 {
	if need == 0 {
		return 0
	}
	for i := range s.freeRanges {
		fr := s.freeRanges[i]
		if fr.Count < need {
			continue
		}
		start := fr.Start
		if fr.Count == need {
			s.freeRanges = slices.Delete(s.freeRanges, i, i+1)
		} else {
			s.freeRanges[i].Start += need
			s.freeRanges[i].Count -= need
		}
		return start
	}
	start := uint32(len(s.prims))
	oldCap := cap(s.prims)
	newLen := len(s.prims) + int(need)
	if newLen > cap(s.prims) {
		grown := make([]Primitive, newLen, max(cap(s.prims)*2, newLen, 256))
		copy(grown, s.prims)
		s.prims = grown
		if cap(s.prims) != oldCap {
			s.gen++
		}
	} else {
		s.prims = s.prims[:newLen]
	}
	return start
}

func (s *Slab) freeRange(start, capLen uint32) {
	if capLen == 0 {
		return
	}
	// Clear unused range so stale draws or scans never see old primitives.
	clear(s.prims[start : start+capLen])
	r := SlabRange{Start: start, Count: capLen}
	idx, _ := slices.BinarySearchFunc(s.freeRanges, r.Start, func(a SlabRange, target uint32) int {
		if a.Start < target {
			return -1
		}
		if a.Start > target {
			return 1
		}
		return 0
	})
	s.freeRanges = slices.Insert(s.freeRanges, idx, r)
	// Merge with next if adjacent.
	if idx+1 < len(s.freeRanges) && s.freeRanges[idx].Start+s.freeRanges[idx].Count == s.freeRanges[idx+1].Start {
		s.freeRanges[idx].Count += s.freeRanges[idx+1].Count
		s.freeRanges = slices.Delete(s.freeRanges, idx+1, idx+2)
	}
	// Merge with previous if adjacent.
	if idx > 0 && s.freeRanges[idx-1].Start+s.freeRanges[idx-1].Count == s.freeRanges[idx].Start {
		s.freeRanges[idx-1].Count += s.freeRanges[idx].Count
		s.freeRanges = slices.Delete(s.freeRanges, idx, idx+1)
	}
	// Trim any trailing free block off the active slab length while preserving backing cap.
	for n := len(s.freeRanges); n > 0; n = len(s.freeRanges) {
		last := s.freeRanges[n-1]
		if last.Start+last.Count != uint32(len(s.prims)) {
			break
		}
		s.prims = s.prims[:last.Start]
		s.freeRanges = s.freeRanges[:n-1]
	}
}

func computeChunkMeta(prims []Primitive, layer LayerID) (bounds geom.RectF, mask [2]uint64, atlasMask [3]uint64, hasBlur, hasGradient bool) {
	first := true
	for i := range prims {
		p := &prims[i]
		p.LayerID = layer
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
	return bounds, mask, atlasMask, hasBlur, hasGradient
}

func (s *Slab) syncChunkAtlasMask(sl *chunkSlot, newMask [3]uint64) {
	if s.genPinner == nil {
		sl.atlasMask = newMask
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
				if curGen == 0 || pp.refs == 0 || pp.gen != curGen {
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
			wasPresent := oldMask[k]&(uint64(1)<<bit) != 0
			pid := atlas.PageID(bit)
			pp := &s.pagePins[k][pid]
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

func (s *Slab) removeParamChunk(sl *chunkSlot) {
	pos := int(sl.paramListIdx) - 1
	if pos < 0 {
		return
	}
	last := len(s.paramChunks) - 1
	if pos != last {
		moved := s.paramChunks[last]
		s.paramChunks[pos] = moved
		s.slots[moved].paramListIdx = int32(pos + 1)
	}
	s.paramChunks = s.paramChunks[:last]
	sl.paramListIdx = 0
}

func (s *Slab) removeBrushChunk(sl *chunkSlot) {
	pos := int(sl.brushListIdx) - 1
	if pos < 0 {
		return
	}
	last := len(s.brushChunks) - 1
	if pos != last {
		moved := s.brushChunks[last]
		s.brushChunks[pos] = moved
		s.slots[moved].brushListIdx = int32(pos + 1)
	}
	s.brushChunks = s.brushChunks[:last]
	sl.brushListIdx = 0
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
		s.removeParamChunk(sl)
	}

	hasBrush := sl.hasGradient()
	if hasBrush && sl.brushListIdx == 0 {
		s.brushChunks = append(s.brushChunks, idx)
		sl.brushListIdx = int32(len(s.brushChunks))
	} else if !hasBrush && sl.brushListIdx != 0 {
		s.removeBrushChunk(sl)
	}
}

func (s *Slab) clearChunkTracking(sl *chunkSlot) {
	if sl.hasBlur() && s.blurChunkCount > 0 {
		s.blurChunkCount--
	}
	if sl.paramListIdx != 0 {
		s.removeParamChunk(sl)
	}
	if sl.brushListIdx != 0 {
		s.removeBrushChunk(sl)
	}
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

// AllocChunk allocates a new chunk in layer initialized with prims.
func (s *Slab) AllocChunk(layer LayerID, zOrder int32, prims []Primitive) ChunkID {
	var idx uint32
	var gen uint32
	if n := len(s.freeSlots); n > 0 {
		idx = s.freeSlots[n-1]
		s.freeSlots = s.freeSlots[:n-1]
		gen = s.slots[idx].gen
		if gen == 0 {
			gen = 1
		}
	} else {
		idx = uint32(len(s.slots))
		gen = 1
		s.slots = append(s.slots, chunkSlot{gen: gen})
	}
	allocCap := chunkAllocCap(len(prims))
	start := s.allocRange(allocCap)
	count := uint32(len(prims))
	if count > 0 {
		copy(s.prims[start:start+count], prims)
	}
	bounds, mask, atlasMask, hasBlur, hasGradient := computeChunkMeta(s.prims[start:start+count], layer)
	s.allocSeq++
	sl := &s.slots[idx]
	*sl = chunkSlot{
		gen:         gen,
		start:       start,
		count:       count,
		cap:         allocCap,
		allocSeq:    s.allocSeq,
		layer:       layer,
		zOrder:      zOrder,
		flags:       packChunkFlags(true, false, hasBlur, hasGradient, false, false),
		localBounds: bounds,
		paramMask:   mask,
	}
	s.markSlotDirty(idx, sl)
	s.syncChunkTracking(idx, sl, false)
	s.syncChunkAtlasMask(sl, atlasMask)
	s.liveChunks++
	s.livePrims += int(count)
	s.version++
	s.orderDirty = true
	s.batchMetaDirty = true
	if count > 0 {
		s.appendDirty(start, count)
	}
	return makeChunkID(idx, gen)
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

func (s *Slab) slotFor(id ChunkID) *chunkSlot {
	if !id.Valid() {
		return nil
	}
	idx := id.Index()
	if int(idx) >= len(s.slots) {
		return nil
	}
	sl := &s.slots[idx]
	if !sl.isAlive() || sl.gen != id.Gen() {
		return nil
	}
	return sl
}

func primsBatchSignatureDiffers(a, b []Primitive) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		p := &a[i]
		oldP := &b[i]
		if p.ShaderClass() != oldP.ShaderClass() ||
			(p.Kind == PrimBackdropBlur) != (oldP.Kind == PrimBackdropBlur) ||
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
	wasDirty := sl.isDirty()
	wasBlur := sl.hasBlur()
	batchChanged := true
	if uint32(newCount) <= sl.cap {
		if newCount == oldCount {
			batchChanged = primsBatchSignatureDiffers(prims, s.prims[sl.start:int(sl.start)+oldCount])
		}
		if newCount > 0 {
			copy(s.prims[sl.start:int(sl.start)+newCount], prims)
		}
		if newCount < oldCount {
			clear(s.prims[int(sl.start)+newCount : int(sl.start)+oldCount])
		}
		bounds, mask, atlasMask, hasBlur, hasGradient := computeChunkMeta(s.prims[sl.start:int(sl.start)+newCount], sl.layer)
		sl.count = uint32(newCount)
		sl.localBounds = bounds
		sl.paramMask = mask
		sl.flags = packChunkFlags(true, wasDirty, hasBlur, hasGradient, sl.hasPrevBounds(), sl.wasVisible())
		s.syncChunkTracking(id.Index(), sl, wasBlur)
		s.syncChunkAtlasMask(sl, atlasMask)
		if newCount > 0 {
			s.appendDirty(sl.start, uint32(newCount))
		}
	} else {
		s.freeRange(sl.start, sl.cap)
		allocCap := chunkAllocCap(newCount)
		start := s.allocRange(allocCap)
		copy(s.prims[start:int(start)+newCount], prims)
		bounds, mask, atlasMask, hasBlur, hasGradient := computeChunkMeta(s.prims[start:int(start)+newCount], sl.layer)
		sl.start = start
		sl.cap = allocCap
		sl.count = uint32(newCount)
		sl.localBounds = bounds
		sl.paramMask = mask
		sl.flags = packChunkFlags(true, wasDirty, hasBlur, hasGradient, sl.hasPrevBounds(), sl.wasVisible())
		s.syncChunkTracking(id.Index(), sl, wasBlur)
		s.syncChunkAtlasMask(sl, atlasMask)
		s.appendDirty(start, uint32(newCount))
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
	p.LayerID = sl.layer
	oldP := s.prims[pos]
	if p.ShaderClass() != oldP.ShaderClass() ||
		((p.Kind == PrimGlyph || p.Kind == PrimClipMask || p.Kind == PrimImage) && (p.AtlasKind != oldP.AtlasKind || p.AuxID != oldP.AuxID)) {
		s.batchMetaDirty = true
	}
	s.prims[pos] = p
	fastOK := oldP.Kind == p.Kind &&
		oldP.ParamID == p.ParamID &&
		oldP.ExtraParamID == p.ExtraParamID &&
		(oldP.Flags&PrimFlagInlineColor) == (p.Flags&PrimFlagInlineColor) &&
		(oldP.Flags&(PrimFlagGradient|PrimFlagBorderGradient)) == (p.Flags&(PrimFlagGradient|PrimFlagBorderGradient)) &&
		p.LocalBounds() == oldP.LocalBounds()
	if fastOK && p.Kind == PrimBackdropBlur {
		fastOK = (p.Extra[0] > 0) == (oldP.Extra[0] > 0)
	}
	if !fastOK {
		wasBlur := sl.hasBlur()
		wasDirty := sl.isDirty()
		bounds, mask, atlasMask, hasBlur, hasGradient := computeChunkMeta(s.prims[sl.start:sl.start+sl.count], sl.layer)
		sl.localBounds = bounds
		sl.paramMask = mask
		sl.flags = packChunkFlags(true, wasDirty, hasBlur, hasGradient, sl.hasPrevBounds(), sl.wasVisible())
		s.syncChunkTracking(id.Index(), sl, wasBlur)
		s.syncChunkAtlasMask(sl, atlasMask)
	} else if (p.Kind == PrimGlyph || p.Kind == PrimClipMask) &&
		(p.AtlasKind != oldP.AtlasKind || p.AuxID != oldP.AuxID) {
		_, _, atlasMask, _, _ := computeChunkMeta(s.prims[sl.start:sl.start+sl.count], sl.layer)
		s.syncChunkAtlasMask(sl, atlasMask)
	}
	s.markSlotDirty(id.Index(), sl)
	s.appendDirty(pos, 1)
	s.version++
	return true
}

// Compact defragments live chunks into a contiguous prefix of the primitive slab,
// releasing internal fragmentation holes, bumping the slab generation, and
// scheduling a full slab range re-upload.
func (s *Slab) Compact() bool {
	if len(s.freeRanges) == 0 {
		return false
	}
	var liveIndices []int
	for i := range s.slots {
		if s.slots[i].isAlive() {
			liveIndices = append(liveIndices, i)
		}
	}
	slices.SortFunc(liveIndices, func(a, b int) int {
		if s.slots[a].start < s.slots[b].start {
			return -1
		}
		if s.slots[a].start > s.slots[b].start {
			return 1
		}
		return 0
	})
	writePos := uint32(0)
	for _, idx := range liveIndices {
		sl := &s.slots[idx]
		newCap := chunkAllocCap(int(sl.count))
		if sl.count > 0 && sl.start != writePos {
			copy(s.prims[writePos:writePos+sl.count], s.prims[sl.start:sl.start+sl.count])
		}
		if newCap > sl.count {
			clear(s.prims[writePos+sl.count : writePos+newCap])
		}
		sl.start = writePos
		sl.cap = newCap
		s.markSlotDirty(uint32(idx), sl)
		writePos += newCap
	}
	if int(writePos) < len(s.prims) {
		clear(s.prims[writePos:])
	}
	s.prims = s.prims[:writePos]
	s.freeRanges = s.freeRanges[:0]
	s.dirty = s.dirty[:0]
	if writePos > 0 {
		s.dirty = append(s.dirty, SlabRange{Start: 0, Count: writePos})
	}
	s.gen++
	s.version++
	s.batchMetaDirty = true
	return true
}

// ChunksForLayer appends every live ChunkID assigned to layer into dst.
func (s *Slab) ChunksForLayer(layer LayerID, dst []ChunkID) []ChunkID {
	for idx := range s.slots {
		sl := &s.slots[idx]
		if sl.isAlive() && sl.layer == layer {
			dst = append(dst, makeChunkID(uint32(idx), sl.gen))
		}
	}
	return dst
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
	if sl.layer != layer && sl.count > 0 {
		for i := sl.start; i < sl.start+sl.count; i++ {
			s.prims[i].LayerID = layer
		}
		s.appendDirty(sl.start, sl.count)
	}
	sl.layer = layer
	sl.zOrder = zOrder
	s.markSlotDirty(id.Index(), sl)
	s.version++
	s.orderDirty = true
	s.batchMetaDirty = true
	return true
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

// FreeChunk releases chunk id, unpins its atlas refs, coalesces its slab block,
// bumps the slot generation, and returns its last recorded world bounds.
func (s *Slab) FreeChunk(id ChunkID) (prevWorldBounds geom.RectF, hadPrev bool, ok bool) {
	sl := s.slotFor(id)
	if sl == nil {
		return geom.RectF{}, false, false
	}
	s.syncChunkAtlasMask(sl, [3]uint64{})
	slotIdx := id.Index()
	if s.explicitRefs != nil {
		if refs := s.explicitRefs[slotIdx]; len(refs) > 0 {
			if s.pinner != nil {
				for _, ref := range refs {
					s.pinner.UnpinPage(ref.Kind, ref.Page, ref.Gen)
				}
			}
			delete(s.explicitRefs, slotIdx)
		}
	}
	prevWorldBounds, hadPrev = sl.prevWorldBounds, sl.hasPrevBounds()
	s.clearChunkTracking(sl)
	s.freeRange(sl.start, sl.cap)
	s.livePrims -= int(sl.count)
	s.liveChunks--
	nextGen := sl.gen + 1
	if nextGen == 0 {
		nextGen = 1
	}
	*sl = chunkSlot{gen: nextGen}
	s.freeSlots = append(s.freeSlots, slotIdx)
	s.version++
	s.orderDirty = true
	s.batchMetaDirty = true
	return prevWorldBounds, hadPrev, true
}

// Primitives returns the contiguous GPU primitive slab slice (aliased).
func (s *Slab) Primitives() []Primitive { return s.prims }

// ChunkPrimitives returns the live primitive sub-slice for id (or nil).
func (s *Slab) ChunkPrimitives(id ChunkID) []Primitive {
	sl := s.slotFor(id)
	if sl == nil || sl.count == 0 {
		return nil
	}
	return s.prims[sl.start : sl.start+sl.count]
}

// ChunkRange returns the slab start and live count of id.
func (s *Slab) ChunkRange(id ChunkID) (SlabRange, bool) {
	sl := s.slotFor(id)
	if sl == nil {
		return SlabRange{}, false
	}
	return SlabRange{Start: sl.start, Count: sl.count}, true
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
}

// Stats returns a snapshot of chunk, primitive, memory, and fragmentation state.
func (s *Slab) Stats() SlabStats {
	return SlabStats{
		LiveChunks:     s.liveChunks,
		LivePrimitives: s.livePrims,
		SlabCapacity:   len(s.prims),
		FreeBlocks:     len(s.freeRanges),
		BackingBytes:   cap(s.prims) * 64,
		Generation:     s.gen,
		Version:        s.version,
	}
}
