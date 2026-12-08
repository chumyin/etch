package ui

import (
	"testing"
	"time"
	"unsafe"
)

func TestPagedSlabAdaptiveAndPointerStability(t *testing.T) {
	t.Parallel()

	s := newPagedSlab[hotNode](1, 64)
	if len(s.pages) != 1 || s.cap() != 64 || s.len() != 1 {
		t.Fatalf("initial pagedSlab state = pages=%d cap=%d len=%d, want 1/64/1", len(s.pages), s.cap(), s.len())
	}

	var p4096 uintptr
	var free []NodeID
	for i := 1; i < 20000; i++ {
		idx := s.push(hotNode{zOrder: int32(i)})
		if idx == slabPageSize {
			p4096 = uintptr(unsafe.Pointer(s.at(idx)))
		}
	}
	if len(s.pages) < 5 {
		t.Fatalf("expected >= 5 pages at len=20000, got %d", len(s.pages))
	}
	for pi := 1; pi < len(s.pages); pi++ {
		if len(s.pages[pi]) != slabPageSize || cap(s.pages[pi]) != slabPageSize {
			t.Fatalf("tail page %d size = %d/%d, want %d", pi, len(s.pages[pi]), cap(s.pages[pi]), slabPageSize)
		}
	}
	if got := uintptr(unsafe.Pointer(s.at(slabPageSize))); got != p4096 {
		t.Fatalf("page-1 element pointer moved on growth: got=%#x want=%#x", got, p4096)
	}
	for i := range 20000 {
		if i > 0 && s.at(i).zOrder != int32(i) {
			t.Fatalf("element %d corrupted: zOrder=%d", i, s.at(i).zOrder)
		}
	}

	// Reclaim trailing tail pages in O(1).
	for i := slabPageSize; i < s.len(); i++ {
		free = append(free, NodeID(i))
	}
	var bits []uint64
	free, bits, reclaimed := trimTrailingFreePaged(&s, free, bits, 1, 64, false)
	if len(s.pages) != 1 || s.cap() != slabPageSize || s.len() != slabPageSize || reclaimed <= 0 {
		t.Fatalf("after tail reclaim: pages=%d cap=%d len=%d reclaimed=%d", len(s.pages), s.cap(), s.len(), reclaimed)
	}

	// Aggressive shrink below page 0 threshold reclaims down to minCap=64.
	for i := 16; i < s.len(); i++ {
		free = append(free, NodeID(i))
	}
	free, _, reclaimed2 := trimTrailingFreePaged(&s, free, bits, 1, 64, true)
	if len(s.pages) != 1 || s.cap() != 64 || s.len() != 16 || len(free) != 0 || reclaimed2 <= 0 {
		t.Fatalf("after aggressive trim: pages=%d cap=%d len=%d free=%d reclaimed=%d",
			len(s.pages), s.cap(), s.len(), len(free), reclaimed2)
	}
}

func TestViewTinyTreeStaysOnSmallPageZero(t *testing.T) {
	t.Parallel()

	tv, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(40), Px(20))
	}, TestViewOptions{Width: 100, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if got := len(tv.View.nodes.pages); got != 1 {
		t.Fatalf("tiny view node pages = %d, want 1", got)
	}
	if got := tv.View.nodes.cap(); got != 64 {
		t.Fatalf("tiny view node cap = %d, want 64", got)
	}
}

func TestMultiChildPositionalSwapRecyclesBeforeAllocAndKeyedPrependPreservesState(t *testing.T) {
	t.Parallel()

	swapMiddle := NewState(false)
	items := NewState([]string{"A", "B"})

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(160)).Body(func() {
			Box(c).Size(Px(20), Px(10))
			if swapMiddle.Get(c) {
				Row(c).Size(Px(30), Px(12))
			} else {
				Box(c).Size(Px(30), Px(12))
			}
			Box(c).Size(Px(20), Px(10))
			For(c, items.Get(c), func(s string) string { return s }, func(c *Ctx, s string) {
				Text(c, s, TextStyle{Size: 12})
			})
		})
	}, TestViewOptions{Width: 200, Height: 160, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	baseLen := tv.View.nodes.len()
	colID := tv.View.nodes.at(int(tv.View.rootNode)).firstChild
	firstBox := tv.View.nodes.at(int(colID)).firstChild
	midBox := tv.View.nodes.at(int(firstBox)).nextSibling
	thirdBox := tv.View.nodes.at(int(midBox)).nextSibling
	scopeA := tv.View.nodes.at(int(thirdBox)).nextSibling
	if scopeA == 0 || tv.View.nodes.at(int(scopeA)).kind != nodeScope {
		t.Fatalf("expected keyed scopeA after 3 positional children, got %d", scopeA)
	}

	// Swapping middle Box -> Row in multi-child positional container recycles midBox ID immediately.
	swapMiddle.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if gotLen := tv.View.nodes.len(); gotLen != baseLen {
		t.Fatalf("nodes.len() grew on multi-child positional kind swap: got %d want %d", gotLen, baseLen)
	}
	midAfter := tv.View.nodes.at(int(firstBox)).nextSibling
	if midAfter != midBox || tv.View.nodes.at(int(midAfter)).kind != nodeRow {
		t.Fatalf("expected recycled node ID %d as Row, got id=%d kind=%d", midBox, midAfter, tv.View.nodes.at(int(midAfter)).kind)
	}

	// Prepending keyed sibling preserves existing Key("A") NodeID and Scope.
	items.Set([]string{"X", "A", "B"})
	tv.StepFrame(32 * time.Millisecond)
	cur := tv.View.nodes.at(int(thirdBox)).nextSibling
	scopeX := cur
	scopeAAfter := tv.View.nodes.at(int(scopeX)).nextSibling
	if scopeAAfter != scopeA {
		t.Fatalf("expected keyed prepend to preserve scopeA NodeID=%d, got %d", scopeA, scopeAAfter)
	}
}
