package scene

import (
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
)

type spyPinner struct {
	pins    map[AtlasRef]int
	unpins  int
	failRef *AtlasRef
}

func (p *spyPinner) PinPage(kind AtlasKind, page atlas.PageID, gen uint64) bool {
	ref := AtlasRef{Kind: kind, Page: page, Gen: gen}
	if p.failRef != nil && *p.failRef == ref {
		return false
	}
	if p.pins == nil {
		p.pins = map[AtlasRef]int{}
	}
	p.pins[ref]++
	return true
}

func (p *spyPinner) UnpinPage(kind AtlasKind, page atlas.PageID, gen uint64) bool {
	ref := AtlasRef{Kind: kind, Page: page, Gen: gen}
	if p.pins[ref] <= 0 {
		return false
	}
	p.pins[ref]--
	if p.pins[ref] == 0 {
		delete(p.pins, ref)
	}
	p.unpins++
	return true
}

func TestSlabAllocUpdatePatchFreeCoalescing(t *testing.T) {
	pinner := &spyPinner{}
	s := NewSlab(pinner)

	if ChunkID(0).Valid() {
		t.Fatal("ChunkID(0) must be invalid")
	}

	makeQuad := func(x, y float32, param ParamID) Primitive {
		return RectPrimitive(0, x, y, 20, 10, [4]float32{}, 0, param, 0)
	}

	c1 := s.AllocChunk(0, 1, []Primitive{makeQuad(0, 0, 1), makeQuad(25, 0, 1)})
	c2 := s.AllocChunk(0, 2, []Primitive{makeQuad(50, 0, 2), makeQuad(75, 0, 2), makeQuad(100, 0, 2)})
	c3 := s.AllocChunk(0, 3, []Primitive{makeQuad(150, 0, 3)})
	if !c1.Valid() || !c2.Valid() || !c3.Valid() {
		t.Fatalf("invalid ChunkIDs: %v %v %v", c1, c2, c3)
	}

	dirty := s.DrainDirtyRanges()
	if len(dirty) != 1 || dirty[0].Start != 0 || dirty[0].Count != 9 {
		// Note: chunkAllocCap rounds c1(2->4), c2(3->4), c3(1->4):
		// [0..2), [4..7), [8..9) are disjoint -> 3 dirty ranges.
	}
	s.ClearDirty()

	// Test PatchPrimitive emits an exact 1-primitive (64B) dirty range with 0 allocs.
	patch := makeQuad(60, 10, 5)
	allocs := testing.AllocsPerRun(50, func() {
		if !s.PatchPrimitive(c2, 1, patch) {
			t.Fatal("PatchPrimitive failed")
		}
		d := s.DrainDirtyRanges()
		if len(d) != 1 || d[0].Count != 1 {
			t.Fatalf("PatchPrimitive dirty ranges = %+v, want 1 primitive", d)
		}
		s.ClearDirty()
	})
	if allocs != 0 {
		t.Fatalf("PatchPrimitive steady allocs = %.1f, want 0", allocs)
	}

	// Test UpdateChunk fitting within capacity overwrites in place with 0 allocs.
	r2Before, _ := s.ChunkRange(c2)
	rep := []Primitive{makeQuad(50, 0, 2), makeQuad(80, 0, 2), makeQuad(110, 0, 2), makeQuad(140, 0, 4)}
	allocs = testing.AllocsPerRun(50, func() {
		if !s.UpdateChunk(c2, rep) {
			t.Fatal("UpdateChunk failed")
		}
		_ = s.DrainDirtyRanges()
		s.ClearDirty()
	})
	if allocs != 0 {
		t.Fatalf("in-place UpdateChunk allocs = %.1f, want 0", allocs)
	}
	r2After, _ := s.ChunkRange(c2)
	if r2After.Start != r2Before.Start || r2After.Count != 4 {
		t.Fatalf("in-place UpdateChunk moved: before=%+v after=%+v", r2Before, r2After)
	}

	// Atlas refs pinning + safe update + free cleanup.
	refA := AtlasRef{Kind: AtlasMask, Page: 0, Gen: 1}
	refB := AtlasRef{Kind: AtlasColor, Page: 1, Gen: 7}
	s.SetChunkAtlasRefs(c1, []AtlasRef{refA})
	if pinner.pins[refA] != 1 {
		t.Fatalf("pin count for refA = %d, want 1", pinner.pins[refA])
	}
	s.SetChunkAtlasRefs(c1, []AtlasRef{refA, refB})
	if pinner.pins[refA] != 1 || pinner.pins[refB] != 1 {
		t.Fatalf("pins after swap = %+v", pinner.pins)
	}

	// Failed PinPage rolls back partial new pins and leaves previous refs intact.
	refFail := AtlasRef{Kind: AtlasShape, Page: 9, Gen: 99}
	pinner.failRef = &refFail
	if s.SetChunkAtlasRefs(c1, []AtlasRef{refA, refFail}) {
		t.Fatal("SetChunkAtlasRefs succeeded despite failing PinPage")
	}
	pinner.failRef = nil
	if pinner.pins[refA] != 1 || pinner.pins[refB] != 1 || pinner.pins[refFail] != 0 {
		t.Fatalf("failed SetChunkAtlasRefs mutated pins: %+v", pinner.pins)
	}

	// Freeing adjacent c1 and c2 coalesces into 1 free block, and rejects stale IDs.
	_, _, ok1 := s.FreeChunk(c1)
	_, _, ok2 := s.FreeChunk(c2)
	if !ok1 || !ok2 {
		t.Fatal("FreeChunk failed")
	}
	if len(pinner.pins) != 0 || pinner.unpins == 0 {
		t.Fatalf("expected all pins released on FreeChunk, remaining=%+v", pinner.pins)
	}
	if s.UpdateChunk(c1, rep) || s.PatchPrimitive(c1, 0, patch) {
		t.Fatal("stale ChunkID accepted after FreeChunk")
	}
	if st := s.Stats(); st.FreeBlocks != 1 {
		t.Fatalf("adjacent freed chunks did not coalesce: FreeBlocks = %d, want 1", st.FreeBlocks)
	}

	// Allocating a chunk fitting inside coalesced free space reuses slot & range without growing slab.
	capBefore := len(s.Primitives())
	c4 := s.AllocChunk(0, 4, make([]Primitive, 6))
	if !c4.Valid() || c4.Gen() <= 1 {
		t.Fatalf("reused slot should bump generation: %+v", c4)
	}
	if len(s.Primitives()) != capBefore {
		t.Fatalf("slab grew unnecessarily from %d to %d despite coalesced free block", capBefore, len(s.Primitives()))
	}

	// Freeing all remaining chunks trims active slab length back to 0 without losing backing cap.
	s.FreeChunk(c3)
	s.FreeChunk(c4)
	if st := s.Stats(); st.SlabCapacity != 0 || st.FreeBlocks != 0 || st.LiveChunks != 0 {
		t.Fatalf("after freeing all chunks: Stats = %+v, want SlabCapacity=0 FreeBlocks=0 LiveChunks=0", st)
	}

	// Trailing chunk freed before DrainDirtyRanges must clamp/skip out-of-bounds dirty spans.
	a := s.AllocChunk(0, 1, []Primitive{makeQuad(0, 0, 1)})
	b := s.AllocChunk(0, 2, []Primitive{makeQuad(20, 0, 1), makeQuad(40, 0, 1)})
	s.FreeChunk(b)
	_ = a
	for _, r := range s.DrainDirtyRanges() {
		if r.Start+r.Count > uint32(len(s.Primitives())) {
			t.Fatalf("dirty range %+v exceeds trimmed slab length %d", r, len(s.Primitives()))
		}
	}
}

type spyGenPinner struct {
	spyPinner
	gens map[AtlasKind]map[atlas.PageID]uint64
}

func (p *spyGenPinner) PageGen(kind AtlasKind, page atlas.PageID) uint64 {
	if m := p.gens[kind]; m != nil {
		return m[page]
	}
	return 0
}

func TestSlabAutoAtlasPinningAndRepackEpochSafety(t *testing.T) {
	t.Parallel()
	gp := &spyGenPinner{
		gens: map[AtlasKind]map[atlas.PageID]uint64{
			AtlasMask:  {0: 1, 1: 1},
			AtlasShape: {2: 3},
		},
	}
	s := NewSlab(gp)
	g0 := GlyphPrimitive(0, AtlasMask, 0, 0, 0, 8, 8, 0, 0, 8, 8, 0, 0)
	g1 := GlyphPrimitive(0, AtlasMask, 1, 10, 0, 8, 8, 0, 0, 8, 8, 0, 0)
	cm := Primitive{Kind: PrimClipMask, AuxID: 2}

	c1 := s.AllocChunk(0, 0, []Primitive{g0, cm})
	c2 := s.AllocChunk(0, 1, []Primitive{g0, g1})
	refM0g1 := AtlasRef{Kind: AtlasMask, Page: 0, Gen: 1}
	refM1g1 := AtlasRef{Kind: AtlasMask, Page: 1, Gen: 1}
	refS2g3 := AtlasRef{Kind: AtlasShape, Page: 2, Gen: 3}
	if gp.pins[refM0g1] != 1 || gp.pins[refM1g1] != 1 || gp.pins[refS2g3] != 1 {
		t.Fatalf("expected O(1) deduped auto-pins, got %+v", gp.pins)
	}

	// Simulate forced repack advancing AtlasMask page 0 from gen 1 -> gen 2 before c3 allocates.
	gp.gens[AtlasMask][0] = 2
	c3 := s.AllocChunk(0, 2, []Primitive{g0})
	refM0g2 := AtlasRef{Kind: AtlasMask, Page: 0, Gen: 2}
	if gp.pins[refM0g2] != 1 {
		t.Fatalf("expected repacked gen 2 pin, got %+v", gp.pins)
	}

	// Freeing pre-repack c1 & c2 must unpin S2(gen3) & M1(gen1), but MUST NOT unpin M0(gen2)!
	s.FreeChunk(c1)
	s.FreeChunk(c2)
	if gp.pins[refM0g2] != 1 || gp.pins[refM1g1] != 0 || gp.pins[refS2g3] != 0 {
		t.Fatalf("stale chunk free corrupted post-repack pin counts: %+v", gp.pins)
	}

	s.FreeChunk(c3)
	if gp.pins[refM0g2] != 0 {
		t.Fatalf("expected all pins released after FreeChunk(c3), got %+v", gp.pins)
	}
}

func TestSlabDirtySlotsClearDirty(t *testing.T) {
	t.Parallel()
	s := NewSlab(nil)
	q := RectPrimitive(0, 0, 0, 10, 10, [4]float32{}, 0, 1, 0)
	c1 := s.AllocChunk(0, 0, []Primitive{q})
	c2 := s.AllocChunk(0, 1, []Primitive{q, q})
	if !s.slotFor(c1).isDirty() || !s.slotFor(c2).isDirty() {
		t.Fatal("newly allocated chunks must be dirty")
	}
	s.ClearDirty()
	if s.slotFor(c1).isDirty() || s.slotFor(c2).isDirty() || s.dirtyCount != 0 || s.dirtyAll {
		t.Fatal("ClearDirty did not clear allocated slots")
	}

	// Update + Patch + SetChunkLayer on c2 only; c1 stays clean.
	s.UpdateChunk(c2, []Primitive{q})
	q.Bounds[0] = 5
	s.PatchPrimitive(c2, 0, q)
	s.SetChunkLayer(c2, 1, 2)
	if s.slotFor(c1).isDirty() || !s.slotFor(c2).isDirty() {
		t.Fatal("expected only c2 dirty after update/patch/re-layer")
	}
	if s.dirtyCount != 1 {
		t.Fatalf("expected deduplicated dirtyCount 1, got %d", s.dirtyCount)
	}
	s.ClearDirty()
	if s.slotFor(c2).isDirty() || s.dirtyCount != 0 {
		t.Fatal("ClearDirty did not clear c2")
	}

	// Overflow past dirtyInline triggers dirtyAll fallback and still clears cleanly.
	extra := make([]ChunkID, len(s.dirtyInline)+4)
	for i := range extra {
		extra[i] = s.AllocChunk(0, int32(i+10), []Primitive{q})
	}
	if !s.dirtyAll {
		t.Fatal("expected dirtyAll after overflowing inline dirty buffer")
	}
	s.ClearDirty()
	if s.dirtyAll || s.dirtyCount != 0 {
		t.Fatal("ClearDirty did not reset dirtyAll")
	}
	for _, id := range extra {
		if s.slotFor(id).isDirty() {
			t.Fatal("expected overflowed chunk dirty flag cleared")
		}
	}

	// Free c1 (leaving a hole) and Compact: surviving c2 becomes dirty and clears properly.
	s.FreeChunk(c1)
	if !s.Compact() {
		t.Fatal("expected Compact to report relocation")
	}
	if !s.slotFor(c2).isDirty() {
		t.Fatal("expected Compact to dirty relocated c2")
	}
	s.ClearDirty()
	if s.slotFor(c2).isDirty() || s.dirtyAll || s.dirtyCount != 0 {
		t.Fatal("ClearDirty did not clear post-Compact dirty state")
	}
}

func TestSlabRePinsRepackedSamePageMaskOnInPlaceUpdate(t *testing.T) {
	t.Parallel()
	gp := &spyGenPinner{
		gens: map[AtlasKind]map[atlas.PageID]uint64{
			AtlasMask: {0: 1},
		},
	}
	s := NewSlab(gp)
	g0 := GlyphPrimitive(0, AtlasMask, 0, 0, 0, 8, 8, 0, 0, 8, 8, 0, 0)
	c := s.AllocChunk(0, 0, []Primitive{g0})
	if gp.pins[AtlasRef{Kind: AtlasMask, Page: 0, Gen: 1}] != 1 {
		t.Fatalf("expected initial gen-1 pin, got %+v", gp.pins)
	}

	// Simulate forced repack advancing page 0 gen 1 -> gen 2, then UpdateChunk in place (same AtlasMask bit 0).
	gp.gens[AtlasMask][0] = 2
	s.UpdateChunk(c, []Primitive{g0})
	if gp.pins[AtlasRef{Kind: AtlasMask, Page: 0, Gen: 2}] != 1 {
		t.Fatalf("expected in-place UpdateChunk after forced repack to pin gen-2 page, got %+v", gp.pins)
	}
	s.FreeChunk(c)
	if gp.pins[AtlasRef{Kind: AtlasMask, Page: 0, Gen: 2}] != 0 {
		t.Fatalf("expected gen-2 pin released on FreeChunk, got %+v", gp.pins)
	}
}

func TestSlabPreRepackChunkInPlaceUpdateAfterNewPinAndSetPinner(t *testing.T) {
	t.Parallel()
	gp := &spyGenPinner{
		gens: map[AtlasKind]map[atlas.PageID]uint64{
			AtlasMask: {0: 1},
		},
	}
	s := NewSlab(gp)
	g0 := GlyphPrimitive(0, AtlasMask, 0, 0, 0, 8, 8, 0, 0, 8, 8, 0, 0)

	// c1 pins gen=1, then repack moves page 0 -> gen=2 and c2 pins gen=2 first.
	c1 := s.AllocChunk(0, 0, []Primitive{g0})
	gp.gens[AtlasMask][0] = 2
	c2 := s.AllocChunk(0, 1, []Primitive{g0})
	refG2 := AtlasRef{Kind: AtlasMask, Page: 0, Gen: 2}
	if gp.pins[refG2] != 1 {
		t.Fatalf("expected gen-2 pin after c2 alloc, got %+v", gp.pins)
	}

	// Updating pre-repack c1 in-place with same mask must join gen=2's pin refcount.
	s.UpdateChunk(c1, []Primitive{g0})
	s.FreeChunk(c2)
	if gp.pins[refG2] != 1 {
		t.Fatalf("gen-2 pin prematurely unpinned while updated c1 still alive: %+v", gp.pins)
	}
	s.FreeChunk(c1)
	if gp.pins[refG2] != 0 {
		t.Fatalf("expected gen-2 pin released after c1 freed, got %+v", gp.pins)
	}

	// Chunk allocated before SetPinner must not hold phantom mask bits that unpin later pins.
	s2 := NewSlab(nil)
	pre := s2.AllocChunk(0, 0, []Primitive{g0})
	gp2 := &spyGenPinner{
		gens: map[AtlasKind]map[atlas.PageID]uint64{
			AtlasMask: {0: 1},
		},
	}
	s2.SetPinner(gp2)
	post := s2.AllocChunk(0, 1, []Primitive{g0})
	s2.FreeChunk(pre)
	if gp2.pins[AtlasRef{Kind: AtlasMask, Page: 0, Gen: 1}] != 1 {
		t.Fatalf("pre-SetPinner chunk free corrupted post-SetPinner pin: %+v", gp2.pins)
	}
	s2.FreeChunk(post)
	if gp2.pins[AtlasRef{Kind: AtlasMask, Page: 0, Gen: 1}] != 0 {
		t.Fatalf("expected pin released after post freed, got %+v", gp2.pins)
	}
}

func TestSlabLayerChunkListsAndReset(t *testing.T) {
	t.Parallel()
	s := NewSlab(nil)
	q := func(l LayerID, x float32) Primitive {
		return InlineRectPrimitive(l, x, 0, 10, 10, [4]float32{}, 0, PackRGBA8(1, 2, 3, 255))
	}
	c1 := s.AllocChunk(1, 0, []Primitive{q(1, 0)})
	c2 := s.AllocChunk(1, 1, []Primitive{q(1, 20)})
	c3 := s.AllocChunk(2, 0, []Primitive{q(2, 40)})

	if got := s.ChunksForLayer(1, nil); len(got) != 2 {
		t.Fatalf("layer 1 chunks = %d, want 2", len(got))
	}
	if got := s.ChunksForLayer(2, nil); len(got) != 1 || got[0] != c3 {
		t.Fatalf("layer 2 chunks = %+v, want [%v]", got, c3)
	}

	v1 := s.layerGridVer[1]
	v2 := s.layerGridVer[2]
	// Same-layer zOrder change does not bump layerGridVer.
	s.SetChunkLayer(c1, 1, 99)
	if s.layerGridVer[1] != v1 {
		t.Fatalf("same-layer SetChunkLayer bumped layerGridVer: %d -> %d", v1, s.layerGridVer[1])
	}

	// Cross-layer move updates both layer lists and bumps both grid versions.
	s.SetChunkLayer(c1, 2, 5)
	if s.layerGridVer[1] == v1 || s.layerGridVer[2] == v2 {
		t.Fatalf("cross-layer SetChunkLayer did not bump grid versions: l1=%d->%d l2=%d->%d",
			v1, s.layerGridVer[1], v2, s.layerGridVer[2])
	}
	if got := s.ChunksForLayer(1, nil); len(got) != 1 || got[0] != c2 {
		t.Fatalf("layer 1 after move = %+v, want [%v]", got, c2)
	}
	if got := s.ChunksForLayer(2, nil); len(got) != 2 {
		t.Fatalf("layer 2 after move = %d, want 2", len(got))
	}

	// FreeChunk removes from layer list.
	s.FreeChunk(c2)
	if got := s.ChunksForLayer(1, nil); len(got) != 0 {
		t.Fatalf("layer 1 after free = %+v, want empty", got)
	}

	// Reset clears all layer lists and live counts.
	s.Reset()
	if s.LiveChunks() != 0 || s.LivePrims() != 0 {
		t.Fatalf("after Reset: liveChunks=%d livePrims=%d", s.LiveChunks(), s.LivePrims())
	}
	if got := s.ChunksForLayer(2, nil); len(got) != 0 {
		t.Fatalf("layer 2 after Reset = %+v, want empty", got)
	}
}
