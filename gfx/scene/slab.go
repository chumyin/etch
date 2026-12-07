package scene

import (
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
	chunkFlagMixedLayers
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
	mixedListIdx    int32
	layerListIdx    int32
	layer           LayerID
	flags           chunkFlags
}

func (c *chunkSlot) isAlive() bool        { return c.flags&chunkFlagAlive != 0 }
func (c *chunkSlot) isDirty() bool        { return c.flags&chunkFlagDirty != 0 }
func (c *chunkSlot) hasBlur() bool        { return c.flags&chunkFlagHasBlur != 0 }
func (c *chunkSlot) hasGradient() bool    { return c.flags&chunkFlagHasGradient != 0 }
func (c *chunkSlot) hasPrevBounds() bool  { return c.flags&chunkFlagHasPrevBounds != 0 }
func (c *chunkSlot) wasVisible() bool     { return c.flags&chunkFlagWasVisible != 0 }
func (c *chunkSlot) hasMixedLayers() bool { return c.flags&chunkFlagMixedLayers != 0 }

func packChunkFlags(alive, dirty, hasBlur, hasGradient, hasPrevBounds, wasVisible, hasMixedLayers bool) chunkFlags {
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
	if hasMixedLayers {
		f |= chunkFlagMixedLayers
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
	paramChunks      []uint32
	brushChunks      []uint32
	mixedLayerChunks []uint32
	layerChunks      [][]uint32
	layerGridVer []uint64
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
	boundsDirty    bool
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
	s.allocSeq++
	sl := &s.slots[idx]
	*sl = chunkSlot{
		gen:      gen,
		start:    start,
		count:    count,
		cap:      allocCap,
		allocSeq: s.allocSeq,
		layer:    layer,
		zOrder:   zOrder,
	}
	s.addLayerChunk(idx, sl)
	s.refreshChunkMeta(idx, sl, false, false)
	s.markSlotDirty(idx, sl)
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
	wasDirty := sl.isDirty()
	s.clearChunkTracking(sl)
	s.freeRange(sl.start, sl.cap)
	s.livePrims -= int(sl.count)
	s.liveChunks--
	nextGen := sl.gen + 1
	if nextGen == 0 {
		nextGen = 1
	}
	*sl = chunkSlot{gen: nextGen}
	if wasDirty {
		sl.flags |= chunkFlagDirty
	} else {
		s.markSlotDirty(slotIdx, sl)
	}
	s.freeSlots = append(s.freeSlots, slotIdx)
	s.version++
	s.orderDirty = true
	s.batchMetaDirty = true
	return prevWorldBounds, hadPrev, true
}

// ChunksForLayer appends every live ChunkID assigned to layer into dst.
func (s *Slab) ChunksForLayer(layer LayerID, dst []ChunkID) []ChunkID {
	if int(layer) >= len(s.layerChunks) {
		return dst
	}
	for _, idx := range s.layerChunks[layer] {
		sl := &s.slots[idx]
		if sl.isAlive() {
			dst = append(dst, makeChunkID(idx, sl.gen))
		}
	}
	return dst
}

// Reset frees all retained chunks, unpins their atlas references, and resets
// slab storage while preserving backing slice capacities.
func (s *Slab) Reset() {
	for idx := range s.slots {
		sl := &s.slots[idx]
		if !sl.isAlive() {
			continue
		}
		s.syncChunkAtlasMask(sl, [3]uint64{})
		if s.explicitRefs != nil {
			if refs := s.explicitRefs[uint32(idx)]; len(refs) > 0 {
				if s.pinner != nil {
					for _, ref := range refs {
						s.pinner.UnpinPage(ref.Kind, ref.Page, ref.Gen)
					}
				}
				delete(s.explicitRefs, uint32(idx))
			}
		}
	}
	clear(s.prims)
	s.prims = s.prims[:0]
	clear(s.slots)
	s.slots = s.slots[:0]
	s.freeSlots = s.freeSlots[:0]
	s.paramChunks = s.paramChunks[:0]
	s.brushChunks = s.brushChunks[:0]
	s.mixedLayerChunks = s.mixedLayerChunks[:0]
	for i := range s.layerChunks {
		if len(s.layerChunks[i]) > 0 {
			s.layerChunks[i] = s.layerChunks[i][:0]
			s.layerGridVer[i]++
		}
	}
	s.freeRanges = s.freeRanges[:0]
	s.dirty = s.dirty[:0]
	s.dirtyOut = s.dirtyOut[:0]
	s.dirtyCount = 0
	s.dirtyAll = false
	s.liveChunks = 0
	s.livePrims = 0
	s.blurChunkCount = 0
	s.gen++
	s.version++
	s.orderDirty = true
	s.batchMetaDirty = true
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
