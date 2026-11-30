package atlas

import (
	"image"
	"testing"
)

func TestPagedAtlasGrowthPreservesExistingSlotsAndGens(t *testing.T) {
	pa := NewPaged(Options{
		BPP:         1,
		InitialSize: 64,
		MaxPageSize: 128,
		MaxPages:    4,
	})
	first, ok := pa.Alloc(20, 20, 1)
	if !ok || first.Page != 0 {
		t.Fatalf("first alloc failed: %+v ok=%v", first, ok)
	}
	pix := make([]byte, 20*20)
	for i := range pix {
		pix[i] = byte(i%251 + 1)
	}
	pa.Put(first, pix, 20)
	firstGen := pa.Page(first.Page).Generation()

	// Fill page 0 until page 1 opens; page 0 must keep its exact Gen and pixels.
	var slots []Slot
	slots = append(slots, first)
	for i := range 20 {
		s, ok := pa.Alloc(24, 24, 1)
		if !ok {
			t.Fatalf("alloc %d failed unexpectedly", i)
		}
		slots = append(slots, s)
		if s.Page > 0 {
			break
		}
	}
	if pa.PageCount() < 2 {
		t.Fatalf("expected second page to open, PageCount=%d", pa.PageCount())
	}
	if pa.Page(first.Page).Generation() != firstGen {
		t.Fatalf("page 0 generation bumped on page 1 open: got %d want %d", pa.Page(first.Page).Generation(), firstGen)
	}
	p0 := pa.Page(0)
	for y := range 20 {
		got := p0.Pix[(int(first.Y)+y)*p0.W+int(first.X) : (int(first.Y)+y)*p0.W+int(first.X)+20]
		want := pix[y*20 : (y+1)*20]
		for x := range 20 {
			if got[x] != want[x] {
				t.Fatalf("page 0 pixel mutated at (%d,%d): got %d want %d", x, y, got[x], want[x])
			}
		}
	}
}

func TestPagedAtlasPinProtectsAgainstReclaimAndShrink(t *testing.T) {
	pa := NewPaged(Options{
		BPP:         1,
		InitialSize: 64,
		MaxPageSize: 64,
		MaxPages:    3,
	})
	s0, ok := pa.Alloc(50, 50, 1)
	if !ok || s0.Page != 0 {
		t.Fatalf("s0=%+v ok=%v", s0, ok)
	}
	pa.Put(s0, make([]byte, 50*50), 50)
	s1, ok := pa.Alloc(50, 50, 2)
	if !ok || s1.Page != 1 {
		t.Fatalf("s1=%+v ok=%v", s1, ok)
	}
	pa.Put(s1, make([]byte, 50*50), 50)
	s2, ok := pa.Alloc(50, 50, 3)
	if !ok || s2.Page != 2 {
		t.Fatalf("s2=%+v ok=%v", s2, ok)
	}

	// Pin page 0 twice so page 1 is the oldest unpinned cold page.
	gen0 := pa.Page(0).Generation()
	if !pa.PinGen(0, gen0) || !pa.PinGen(0, gen0) {
		t.Fatal("PinGen(0) failed")
	}

	reclaimed, ok := pa.ReclaimColdPage(4)
	if !ok || reclaimed != 1 {
		t.Fatalf("ReclaimColdPage picked page %d (ok=%v), want 1 (page 0 pinned)", reclaimed, ok)
	}
	if pa.Page(0).Generation() != gen0 {
		t.Fatalf("pinned page 0 generation changed: %d -> %d", gen0, pa.Page(0).Generation())
	}

	// Shrink(1) must drop unpinned trailing pages (>1) while leaving pinned page 0 untouched.
	dropped := pa.Shrink(1)
	if len(dropped) == 0 {
		t.Fatalf("expected Shrink(1) to drop unpinned cold pages")
	}
	if pa.Page(0).Generation() != gen0 || !pa.Page(0).Pinned() {
		t.Fatalf("pinned page 0 disturbed by Shrink(1)")
	}

	// Only after both pins are released can page 0 become evictable.
	pa.UnpinGen(0, gen0)
	if !pa.Page(0).Pinned() {
		t.Fatal("expected page 0 still pinned at refcount 1")
	}
	pa.UnpinGen(0, gen0)
	if pa.Page(0).Pinned() {
		t.Fatal("expected page 0 unpinned at refcount 0")
	}
}

func TestPagedAtlasBoundedMultiRectChanges(t *testing.T) {
	pa := NewPaged(Options{BPP: 1, InitialSize: 1024, MaxPageSize: 1024, MaxPages: 1})
	p := pa.Page(0)
	v0 := p.Version()
	g0 := p.Generation()
	pix := make([]byte, 16*16)

	// Scatter 48 separated glyphs across a grid inside 1024x1024; Changes must
	// coalesce to <= maxUploadRects without exploding into a 1024x1024 union.
	for i := range 48 {
		col := i % 8
		row := i / 8
		x, y := col*120, row*160
		p.put(x, y, 16, 16, pix, 16)
	}
	rects, full := p.Changes(g0, v0)
	if full {
		t.Fatal("unexpected full invalidation")
	}
	if len(rects) == 0 || len(rects) > maxUploadRects {
		t.Fatalf("len(rects) = %d, want 1..%d", len(rects), maxUploadRects)
	}
	var area int
	for _, r := range rects {
		area += r.Dx() * r.Dy()
	}
	if area >= 600*600 {
		t.Fatalf("scattered coalesced area too large: %d (want bounded multi-rect)", area)
	}
}

func TestPagedAtlasLazyColorAndPinGen(t *testing.T) {
	pa := NewPaged(Options{
		BPP:           4,
		InitialSize:   128,
		MaxPageSize:   512,
		MaxPages:      4,
		LazyFirstPage: true,
	})
	if st := pa.Stats(); st.ActivePages != 0 || st.BackingBytes != 0 {
		t.Fatalf("lazy atlas preallocated pages: %+v", st)
	}
	slot, ok := pa.Alloc(4, 3, 1)
	if !ok || slot.Page != 0 {
		t.Fatalf("Alloc on lazy atlas failed: %+v ok=%v", slot, ok)
	}
	src := make([]byte, 4*3*4)
	for i := range src {
		src[i] = byte(i + 1)
	}
	v0 := pa.Page(0).Version()
	pa.Put(slot, src, 4*4)
	rects, full := pa.Page(0).Changes(slot.Gen, v0)
	if full || len(rects) != 1 || rects[0] != image.Rect(int(slot.X), int(slot.Y), int(slot.X)+5, int(slot.Y)+4) {
		t.Fatalf("unexpected dirty rect: rects=%+v full=%v", rects, full)
	}
	// Verify PinGen/UnpinGen reject stale generations after reclaim.
	oldGen := slot.Gen
	if !pa.PinGen(slot.Page, oldGen) {
		t.Fatal("PinGen with matching generation failed")
	}
	if pa.PinGen(slot.Page, oldGen+99) || pa.UnpinGen(slot.Page, oldGen+99) {
		t.Fatal("PinGen/UnpinGen accepted mismatched generation")
	}
	if !pa.UnpinGen(slot.Page, oldGen) {
		t.Fatal("UnpinGen with matching generation failed")
	}
	if _, ok := pa.ReclaimColdPage(2); !ok {
		t.Fatal("ReclaimColdPage failed")
	}
	if pa.PinGen(slot.Page, oldGen) {
		t.Fatal("PinGen accepted stale generation after reclaim")
	}
}

func TestPagedAtlasShrinkFreesBackingAndBumpsGenOnceInEnsurePageFor(t *testing.T) {
	pa := NewPaged(Options{BPP: 1, InitialSize: 256, MaxPageSize: 256, MaxPages: 1})
	g0 := pa.Page(0).Generation()
	if _, didReclaim, changed := pa.EnsurePageFor(1024, 1024, 1); !changed || !didReclaim {
		t.Fatalf("EnsurePageFor(1024, 1024) = (reclaim=%v, changed=%v), want true, true", didReclaim, changed)
	}
	if g1 := pa.Page(0).Generation(); g1 != g0+1 {
		t.Fatalf("EnsurePageFor bumped generation from %d to %d, want single bump %d", g0, g1, g0+1)
	}
	if cap(pa.Page(0).Pix) < 1024*1024 {
		t.Fatalf("expected >= 1MiB cap after EnsurePageFor, got %d", cap(pa.Page(0).Pix))
	}
	reclaimed := pa.Shrink(1)
	if len(reclaimed) != 1 || reclaimed[0] != 0 {
		t.Fatalf("Shrink(1) = %v, want [0]", reclaimed)
	}
	if got := cap(pa.Page(0).Pix); got > 256*256*2 {
		t.Fatalf("Shrink leaked oversized backing cap: %d", got)
	}
}
