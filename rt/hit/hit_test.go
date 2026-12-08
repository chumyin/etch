package hit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"image"
	"math"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
	"unsafe"
)

func TestHitIndexRemoveOwner(t *testing.T) {
	idx := NewIndex()
	idx.Add(Region{NodeID: 1, Owner: 10, Bounds: geom.RectF{W: 10, H: 10}, Flags: FlagHoverable})
	idx.Add(Region{NodeID: 2, Owner: 20, Bounds: geom.RectF{W: 10, H: 10}, Flags: FlagHoverable})
	idx.Add(Region{NodeID: 3, Owner: 10, Bounds: geom.RectF{W: 10, H: 10}, Flags: FlagHoverable})
	idx.Add(Region{NodeID: 4, Owner: 30, Bounds: geom.RectF{W: 10, H: 10}, Flags: FlagHoverable})

	allocs := testing.AllocsPerRun(20, func() {
		idx.Add(Region{NodeID: 5, Owner: 99, Bounds: geom.RectF{W: 10, H: 10}, Flags: FlagHoverable})
		if removed := idx.RemoveOwner(99); removed != 1 {
			t.Fatalf("expected 1 removed for owner 99, got %d", removed)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op for Add+RemoveOwner, got %v", allocs)
	}

	if removed := idx.RemoveOwner(10); removed != 2 || idx.Len() != 2 {
		t.Fatalf("expected RemoveOwner(10) to remove 2 leaving 2, got removed=%d len=%d", removed, idx.Len())
	}
	if _, ok := idx.Find(2); !ok {
		t.Fatal("expected NodeID 2 (owner 20) to remain")
	}
	if _, ok := idx.Find(4); !ok {
		t.Fatal("expected NodeID 4 (owner 30) to remain")
	}
	if !idx.RemoveOwnedNode(20, 2) || idx.RemoveOwnedNode(20, 4) {
		t.Fatal("expected RemoveOwnedNode to respect both owner and nodeID")
	}
}

func diamondHit100x100(lx, ly float32) bool {
	dx := lx - 150
	dy := ly - 50
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx+dy <= 40
}

func BenchmarkHitUpdateBounds(b *testing.B) {
	idx := NewIndex()
	for i := 1; i <= 200; i++ {
		idx.Add(Region{
			NodeID: uint64(i),
			Bounds: geom.RectF{X: float64(i), Y: 10, W: 40, H: 20},
			Flags:  FlagHoverable,
		})
	}
	_, _ = idx.Find(100)
	rect := geom.RectF{X: 50, Y: 20, W: 40, H: 20}

	b.ReportAllocs()
	for b.Loop() {
		idx.UpdateBounds(100, rect)
	}
}

func assertNoGoPointers(t *testing.T, typ reflect.Type, path string) {
	t.Helper()
	switch typ.Kind() {
	case reflect.Ptr, reflect.UnsafePointer, reflect.Func, reflect.Map, reflect.Slice, reflect.String, reflect.Interface, reflect.Chan:
		t.Fatalf("%s contains Go pointer/reference type %v (%v)", path, typ, typ.Kind())
	case reflect.Array:
		assertNoGoPointers(t, typ.Elem(), path+"[]")
	case reflect.Struct:
		for i := range typ.NumField() {
			f := typ.Field(i)
			assertNoGoPointers(t, f.Type, path+"."+f.Name)
		}
	}
}

func TestHitRegionCoreNoscanAndSparseCustomHit(t *testing.T) {
	t.Parallel()
	assertNoGoPointers(t, reflect.TypeOf(hitRegionCore{}), "hitRegionCore")

	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}
	idx := NewIndex()
	hitOdd := func(lx, ly float32) bool { return int(lx+ly)%2 == 1 }
	hitLeft := func(lx, ly float32) bool { return lx < 25 }
	hitRight := func(lx, ly float32) bool { return lx >= 25 }

	// Duplicate NodeIDs and zero NodeIDs with distinct CustomHit callbacks.
	idx.Add(Region{NodeID: 0, Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50}, Flags: FlagHoverable, CustomHit: hitLeft})
	idx.Add(Region{NodeID: 0, Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50}, Flags: FlagHoverable, CustomHit: hitRight})
	idx.Add(Region{NodeID: 7, Owner: 1, Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50}, Flags: FlagHoverable, CustomHit: hitLeft})
	idx.Add(Region{NodeID: 7, Owner: 2, Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50}, Flags: FlagHoverable, CustomHit: hitRight})
	idx.Add(Region{NodeID: 9, Owner: 1, Bounds: geom.RectF{X: 100, Y: 100, W: 50, H: 50}, Flags: FlagHoverable, CustomHit: hitOdd})

	if len(idx.customHits) != 5 {
		t.Fatalf("customHits len = %d, want 5", len(idx.customHits))
	}
	if r, ok := idx.HitTest(nil, vp, 10, 10); !ok || r.NodeID != 7 || r.Owner != 1 {
		t.Fatalf("expected dup NodeID=7 Owner=1 at (10,10), got %+v ok=%v", r, ok)
	}
	if r, ok := idx.HitTest(nil, vp, 35, 10); !ok || r.NodeID != 7 || r.Owner != 2 {
		t.Fatalf("expected dup NodeID=7 Owner=2 at (35,10), got %+v ok=%v", r, ok)
	}

	// UpdateRegion swapping CustomHit func -> new func -> nil -> func.
	if !idx.UpdateRegion(Region{NodeID: 9, Owner: 1, Bounds: geom.RectF{X: 100, Y: 100, W: 50, H: 50}, Flags: FlagHoverable, CustomHit: func(lx, ly float32) bool { return lx > 120 }}) {
		t.Fatal("UpdateRegion failed")
	}
	if _, ok := idx.HitTest(nil, vp, 110, 110); ok {
		t.Fatal("expected miss at (110,110) after CustomHit update")
	}
	if r, ok := idx.HitTest(nil, vp, 130, 110); !ok || r.NodeID != 9 {
		t.Fatalf("expected hit at (130,110) after CustomHit update, got %+v ok=%v", r, ok)
	}
	if !idx.UpdateRegion(Region{NodeID: 9, Owner: 1, Bounds: geom.RectF{X: 100, Y: 100, W: 50, H: 50}, Flags: FlagHoverable, CustomHit: nil}) {
		t.Fatal("UpdateRegion clear CustomHit failed")
	}
	if r, ok := idx.HitTest(nil, vp, 110, 110); !ok || r.NodeID != 9 {
		t.Fatalf("expected hit at (110,110) after clearing CustomHit, got %+v ok=%v", r, ok)
	}

	// RemoveOwner releases CustomHit slots to free-list and clears closure pointers.
	if removed := idx.RemoveOwner(1); removed != 2 {
		t.Fatalf("RemoveOwner(1) = %d, want 2", removed)
	}
	if len(idx.freeCustomHits) == 0 {
		t.Fatal("expected freed CustomHit slots in freeCustomHits")
	}
	idx.Reset()
	if len(idx.customHits) != 0 || len(idx.freeCustomHits) != 0 {
		t.Fatalf("Reset did not clear customHits: len=%d free=%d", len(idx.customHits), len(idx.freeCustomHits))
	}
}

func assertRegionsMatchParity(t *testing.T, label string, got, want []Region) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: hit count mismatch: grid=%d linear=%d", label, len(got), len(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.NodeID != w.NodeID || g.Layer != w.Layer || g.Owner != w.Owner ||
			g.Flags != w.Flags || g.ZOrder != w.ZOrder || g.Order != w.Order ||
			g.Bounds != w.Bounds || (g.CustomHit != nil) != (w.CustomHit != nil) {
			t.Fatalf("%s[%d]: mismatch grid=%+v linear=%+v", label, i, g, w)
		}
	}
}

func TestIndexRemoveWhereZeroAllocs(t *testing.T) {
	idx := NewIndex()
	for i := 1; i <= 500; i++ {
		idx.Add(Region{NodeID: uint64(i), Bounds: geom.RectF{X: 0, Y: float64(i), W: 10, H: 1}})
	}
	removed := idx.RemoveWhere(func(id uint64) bool { return id > 10 && id <= 490 })
	if removed != 480 {
		t.Fatalf("removed = %d, want 480", removed)
	}
	if idx.Len() != 20 {
		t.Fatalf("remaining Len = %d, want 20", idx.Len())
	}
	allocs := testing.AllocsPerRun(20, func() {
		idx.RemoveWhere(func(uint64) bool { return false })
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on RemoveWhere no-op scan, got %v", allocs)
	}
}

