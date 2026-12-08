package ui

import (
	"reflect"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/gfx/gpu"
)

func typeHasGCPointer(t reflect.Type) (string, bool) {
	switch t.Kind() {
	case reflect.Pointer, reflect.UnsafePointer, reflect.Chan, reflect.Func,
		reflect.Interface, reflect.Map, reflect.Slice, reflect.String:
		return t.String(), true
	case reflect.Array:
		return typeHasGCPointer(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if path, has := typeHasGCPointer(f.Type); has {
				return f.Name + "." + path, true
			}
		}
	}
	return "", false
}

func TestArenaSlabsZeroGCPointers(t *testing.T) {
	t.Parallel()
	if sz := unsafe.Sizeof(hotNode{}); sz > 96 {
		t.Fatalf("unsafe.Sizeof(hotNode{}) = %d, want <= 96", sz)
	}

	if sz := unsafe.Sizeof(chunkCommitMemo{}); sz > 32 {
		t.Fatalf("unsafe.Sizeof(chunkCommitMemo{}) = %d, want <= 32", sz)
	}
	if sz := unsafe.Sizeof(coldLayout{}); sz > 88 {
		t.Fatalf("unsafe.Sizeof(coldLayout{}) = %d, want <= 88", sz)
	}
	if sz := unsafe.Sizeof(coldMeasureCache{}); sz > 64 {
		t.Fatalf("unsafe.Sizeof(coldMeasureCache{}) = %d, want <= 64", sz)
	}

	checks := []struct {
		name string
		typ  reflect.Type
	}{
		{"hotNode", reflect.TypeOf(hotNode{})},
		{"coldLayout", reflect.TypeOf(coldLayout{})},
		{"coldMeasureCache", reflect.TypeOf(coldMeasureCache{})},
		{"measureCacheSlot", reflect.TypeOf(measureCacheSlot{})},
		{"coldLayoutExtra", reflect.TypeOf(coldLayoutExtra{})},
		{"coldGrid", reflect.TypeOf(coldGrid{})},
		{"Track", reflect.TypeOf(Track{})},
		{"coldAnchor", reflect.TypeOf(coldAnchor{})},
		{"coldScroll", reflect.TypeOf(coldScroll{})},
		{"coldSticky", reflect.TypeOf(coldSticky{})},
		{"coldPaint", reflect.TypeOf(coldPaint{})},
		{"coldStatePaint", reflect.TypeOf(coldStatePaint{})},
		{"coldStateExtra", reflect.TypeOf(coldStateExtra{})},
		{"coldBorder", reflect.TypeOf(coldBorder{})},
		{"coldShadow", reflect.TypeOf(coldShadow{})},
		{"coldBlur", reflect.TypeOf(coldBlur{})},
		{"coldFilter", reflect.TypeOf(coldFilter{})},
		{"colorBindingRes", reflect.TypeOf(colorBindingRes{})},
		{"coldLayer", reflect.TypeOf(coldLayer{})},
		{"coldTransform3D", reflect.TypeOf(coldTransform3D{})},
		{"coldTransition", reflect.TypeOf(coldTransition{})},
		{"coldLayerLinks", reflect.TypeOf(coldLayerLinks{})},
		{"chunkCommitMemo", reflect.TypeOf(chunkCommitMemo{})},
	}

	for _, c := range checks {
		if fieldPath, has := typeHasGCPointer(c.typ); has {
			t.Errorf("%s contains GC pointer field %q; expected 0 GC pointers (noscan slab)", c.name, fieldPath)
		}
	}
}

func TestSparseChunkMemoReuseAndDensity(t *testing.T) {
	t.Parallel()
	v := newViewCore(nil, nil, ViewOptions{})

	if _, ok := v.getChunkMemo(42); ok {
		t.Fatal("expected missing chunkMemo for unpopulated node 42")
	}

	// Sparse writes across high NodeIDs allocate only one slab entry per active node.
	ids := []NodeID{10, 500, 1000, 2999}
	for i, id := range ids {
		v.setChunkMemo(id, chunkCommitMemo{
			zOrder: int32(i + 1),
			ox:     float32(i * 10),
			oy:     float32(i * 20),
			first:  id,
			last:   id + 3,
			count:  uint32(i + 1),
		})
	}
	if got, want := v.chunkMemos.len(), 1+len(ids); got != want {
		t.Fatalf("len(v.chunkMemos) = %d, want %d (sparse slab)", got, want)
	}
	if v.chunkMemos.len() >= len(v.chunkMemoIdx)/10 {
		t.Fatalf("expected sparse chunkMemos (%d) << chunkMemoIdx (%d)", v.chunkMemos.len(), len(v.chunkMemoIdx))
	}

	// Deleting entries pushes their slab slots onto freeChunkMemos; re-inserting reuses them without growth.
	v.delChunkMemo(500)
	v.delChunkMemo(1000)
	if _, ok := v.getChunkMemo(500); ok {
		t.Fatal("expected getChunkMemo(500) == false after delChunkMemo")
	}
	if _, ok := v.getChunkMemo(1000); ok {
		t.Fatal("expected getChunkMemo(1000) == false after delChunkMemo")
	}

	v.setChunkMemo(1200, chunkCommitMemo{zOrder: 77, count: 9})
	v.setChunkMemo(1500, chunkCommitMemo{zOrder: 88, count: 12})
	if got, want := v.chunkMemos.len(), 1+len(ids); got != want {
		t.Fatalf("expected freelist reuse without growing chunkMemos: got len=%d, want %d", got, want)
	}

	if m, ok := v.getChunkMemo(2999); !ok || m.zOrder != 4 || m.count != 4 {
		t.Fatalf("getChunkMemo(2999) = (%+v, %v), want zOrder=4 count=4 ok=true", m, ok)
	}
	if m, ok := v.getChunkMemo(1500); !ok || m.zOrder != 88 || m.count != 12 {
		t.Fatalf("getChunkMemo(1500) = (%+v, %v), want zOrder=88 count=12 ok=true", m, ok)
	}
	// Idempotent delete is a no-op.
	v.delChunkMemo(500)
}

func TestTrimMemoryReclaimsTrailingCaps(t *testing.T) {
	t.Parallel()
	v := newViewCore(nil, nil, ViewOptions{})

	for i := 1; i <= 1024; i++ {
		id := v.allocNode(1, NodeKey(i), nodeBox)
		v.allocColdLayout(v.nodes.at(int(id)))
		ct := v.allocColdText(v.nodes.at(int(id)))
		ct.node = id
		if i%4 == 0 {
			v.setChunkMemo(id, chunkCommitMemo{count: 1})
		}
	}
	highNodesCap := v.nodes.cap()
	highLayoutsCap := v.coldLayouts.cap()
	highTextsCap := v.coldTexts.cap()
	highMemoIdxCap := cap(v.chunkMemoIdx)

	// Keep only the first 4 nodes; free the trailing 1020 nodes.
	for i := 5; i <= 1024; i++ {
		v.freeSubtree(NodeID(i))
	}
	reclaimed := v.TrimMemory(gpu.ResidencyHidden)
	if reclaimed <= 0 {
		t.Fatalf("expected positive reclaimed bytes, got %d", reclaimed)
	}
	if v.nodes.cap() >= highNodesCap/2 {
		t.Fatalf("expected cap(v.nodes) to shrink below %d, got %d", highNodesCap/2, v.nodes.cap())
	}
	if v.coldLayouts.cap() >= highLayoutsCap/2 {
		t.Fatalf("expected cap(v.coldLayouts) to shrink below %d, got %d", highLayoutsCap/2, v.coldLayouts.cap())
	}
	if v.coldTexts.cap() >= highTextsCap/2 {
		t.Fatalf("expected cap(v.coldTexts) to shrink below %d, got %d", highTextsCap/2, v.coldTexts.cap())
	}
	if cap(v.chunkMemoIdx) >= highMemoIdxCap/2 {
		t.Fatalf("expected cap(v.chunkMemoIdx) to shrink below %d, got %d", highMemoIdxCap/2, cap(v.chunkMemoIdx))
	}
	if _, ok := v.getChunkMemo(4); !ok {
		t.Fatal("expected surviving node 4 chunkMemo to remain valid after TrimMemory")
	}
}

func TestStylePointerFreeAndZeroValueColdSlabGuards(t *testing.T) {
	t.Parallel()
	if path, has := typeHasGCPointer(reflect.TypeFor[Style]()); has {
		t.Fatalf("ui.Style must remain GC-pointer-free, found %s", path)
	}
	if sz := unsafe.Sizeof(Style{}); sz > 128 {
		t.Fatalf("ui.Style unexpectedly large: %d B (want <= 128 B)", sz)
	}

	msg := NewState("Hello")
	tv, err := NewTestView(func(c *Ctx) {
		Box(c).
			Size(Px(120), Px(60)).
			MinW(Px(0)).
			MinH(Px(0)).
			MinSize(Px(0), Px(0)).
			MaxW(Auto).
			MaxH(Auto).
			MaxSize(Auto, Auto).
			Gap(0).
			RowColGap(0, 0).
			Pad(Edge{}).
			Clip(ClipNone).
			Translate(0, 0).
			TranslateX(0).
			TranslateY(0).
			Scale(1).
			ScaleXY(1, 1).
			Rotate(0).
			Disabled(false)

		WithTextStyle(c, TextStyle{Size: 14, Weight: 600}, func() {
			Provide(c, EnvFg, Hex(0x112233), func() {
				Row(c).Size(Px(100), Px(30)).Cross(AlignCenter).Body(func() {
					TextState(c, msg).Ellipsis()
				})
				Box(c).Size(Px(80), Px(30)).Center().Border(Stroke(1, Hex(0x445566))).PadTRBL(2, 4, 6, 8)
			})
		})
	}, TestViewOptions{Width: 240, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Node 2 is the first Box under root scope: all no-op defaults must keep cold slots unallocated.
	n := tv.View.nodes.at(2)
	if n.coldLayout != 0 || n.coldLayer != 0 || n.coldPaint != 0 {
		t.Fatalf("expected 0 cold slabs for default-valued Box, got coldLayout=%d coldLayer=%d coldPaint=%d",
			n.coldLayout, n.coldLayer, n.coldPaint)
	}
}
