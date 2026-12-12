package hit

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/input"
)

func TestRouterCursorInheritance(t *testing.T) {
	idx := NewIndex()
	idx.Load([]Region{
		{NodeID: 1, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{W: 200, H: 100}, Cursor: input.CursorPointer, Flags: FlagHoverable, Order: 1},
		{NodeID: 2, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40}, Flags: FlagHoverable, Order: 2},
		{NodeID: 3, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 110, Y: 10, W: 80, H: 40}, Cursor: input.CursorText, Flags: FlagHoverable, Order: 3},
		{NodeID: 4, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 10, Y: 60, W: 80, H: 30}, Flags: FlagHoverable | FlagOpaque, Order: 4},
	})
	vp := geom.RectF{W: 200, H: 100}
	r := NewRouter()

	// Child without explicit cursor inherits parent's CursorPointer.
	res := r.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 25}, idx, nil, nil, vp)
	if res.Cursor != input.CursorPointer || !res.CursorChanged {
		t.Fatalf("child cursor = %v (changed=%v), want CursorPointer", res.Cursor, res.CursorChanged)
	}
	// Child with explicit CursorText overrides parent.
	res = r.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: 130, Y: 25}, idx, nil, nil, vp)
	if res.Cursor != input.CursorText || !res.CursorChanged {
		t.Fatalf("explicit child cursor = %v (changed=%v), want CursorText", res.Cursor, res.CursorChanged)
	}
	// Opaque child without cursor blocks parent's cursor behind it.
	res = r.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 75}, idx, nil, nil, vp)
	if res.Cursor != input.CursorDefault || !res.CursorChanged {
		t.Fatalf("opaque child cursor = %v (changed=%v), want CursorDefault", res.Cursor, res.CursorChanged)
	}
}

func TestRouterScrollAxisDominanceChainingAndShiftWheel(t *testing.T) {
	idx := NewIndex()
	idx.Load([]Region{
		// Outer horizontal scroller (ch 10)
		{NodeID: 1, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{W: 400, H: 300}, Flags: FlagScrollable, ScrollChX: 10, Order: 1},
		// Outer vertical scroller (ch 11)
		{NodeID: 2, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{W: 400, H: 300}, Flags: FlagScrollable, ScrollChY: 11, Order: 2},
		// Inner vertical scroller (ch 12)
		{NodeID: 3, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 20, Y: 20, W: 200, H: 200}, Flags: FlagScrollable, ScrollChY: 12, Order: 3},
	})
	vp := geom.RectF{W: 400, H: 300}
	r := NewRouter()

	canMap := map[uint32]bool{10: true, 11: true, 12: false}
	r.SetScrollCanConsume(func(ch uint32, delta float32) bool { return canMap[ch] })

	// 1. Axis dominance: mostly horizontal swipe (DX=30, DY=2) over inner vertical scroller routes to outer horizontal scroller!
	res := r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DX: 30, DY: 2, ScrollPhase: input.ScrollPhaseBegan}, idx, nil, nil, vp)
	if !res.ScrollHandled || res.ScrollTarget != 1 || res.ScrollChX != 10 {
		t.Fatalf("horizontal dominant scroll got target=%d chX=%d handled=%v, want target=1 chX=10", res.ScrollTarget, res.ScrollChX, res.ScrollHandled)
	}
	r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, ScrollPhase: input.ScrollPhaseEnded}, idx, nil, nil, vp)

	// 2. Shift+wheel remaps DY -> DX and routes to horizontal scroller!
	res = r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: 40, Mods: input.ModShift}, idx, nil, nil, vp)
	if !res.ScrollHandled || res.ScrollTarget != 1 || res.ScrollChX != 10 {
		t.Fatalf("shift+wheel got target=%d chX=%d handled=%v, want target=1 chX=10", res.ScrollTarget, res.ScrollChX, res.ScrollHandled)
	}

	// 3. Nested vertical chaining: inner (ch 12) cannot consume -> chains to outer vertical (ch 11)!
	res = r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: -20, ScrollPhase: input.ScrollPhaseBegan}, idx, nil, nil, vp)
	if !res.ScrollHandled || res.ScrollTarget != 2 || res.ScrollChY != 11 {
		t.Fatalf("chained vertical scroll got target=%d chY=%d handled=%v, want target=2 chY=11", res.ScrollTarget, res.ScrollChY, res.ScrollHandled)
	}
	r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, ScrollPhase: input.ScrollPhaseEnded}, idx, nil, nil, vp)

	// 4. Ongoing gesture lock: when inner (ch 12) CAN consume at Began, it locks to inner even if canMap flips false mid-gesture!
	canMap[12] = true
	res = r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: -10, ScrollPhase: input.ScrollPhaseBegan}, idx, nil, nil, vp)
	if res.ScrollTarget != 3 {
		t.Fatalf("began target = %d, want 3", res.ScrollTarget)
	}
	canMap[12] = false
	res = r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: -10, ScrollPhase: input.ScrollPhaseChanged}, idx, nil, nil, vp)
	if res.ScrollTarget != 3 {
		t.Fatalf("mid-gesture changed target = %d, want locked 3", res.ScrollTarget)
	}
	r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, ScrollPhase: input.ScrollPhaseEnded}, idx, nil, nil, vp)

	// 5. Swipe-back passthrough: horizontal Swipe=true when no horizontal scroller can consume returns unhandled.
	canMap[10] = false
	res = r.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DX: -25, DY: 1, Swipe: true, ScrollPhase: input.ScrollPhaseBegan}, idx, nil, nil, vp)
	if res.ScrollHandled || res.NeedsL2 || res.ScrollTarget != 0 {
		t.Fatalf("unconsumable horizontal swipe got %+v, want unhandled", res)
	}
}
