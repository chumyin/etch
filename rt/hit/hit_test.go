package hit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"image"
	"math"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
	"unsafe"
)

func TestHitIndexTransformClipAndZeroAllocSweep(t *testing.T) {
	sc := scene.NewScene(nil)
	// Scaled + translated + rounded-clipped container layer.
	clipLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
		Opacity:    1,
		Transform:  scene.TranslateTransform(100, 50),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 80, H: 80},
		ClipRadii:  [4]float32{20, 20, 20, 20},
	})
	childLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    clipLayer,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.Transform2D{2, 0, 0, 2, 10, 10}, // scale 2x + offset (10,10) -> world origin (110, 60)
	})
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)

	idx := NewIndex()
	idx.Add(Region{
		NodeID: 1,
		Layer:  0,
		Flags:  FlagHoverable | FlagOpaque,
		Bounds: geom.RectF{X: 0, Y: 0, W: 400, H: 400},
		Cursor: input.CursorDefault,
	})
	idx.Add(Region{
		NodeID: 2,
		Layer:  childLayer,
		Flags:  FlagHoverable | FlagPressable,
		Bounds: geom.RectF{X: 0, Y: 0, W: 60, H: 60}, // maps to world [110..230, 60..180], clipped by clipLayer [100..180, 50..130] with R=20
		Cursor: input.CursorPointer,
	})
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}
	idx.Prepare(plan, vp)

	// Inside child & inside clip: world (140, 90) -> hit NodeID 2.
	reg, ok := idx.HitTest(plan, vp, 140, 90)
	if !ok || reg.NodeID != 2 || reg.Cursor != input.CursorPointer {
		t.Fatalf("expected hit NodeID 2 at (140, 90), got %+v ok=%v", reg, ok)
	}
	// Inside child local coords [190, 90] is OUTSIDE clipLayer [100..180] -> falls through to NodeID 1.
	reg, ok = idx.HitTest(plan, vp, 190, 90)
	if !ok || reg.NodeID != 1 {
		t.Fatalf("expected clip fallback to NodeID 1 at (190, 90), got %+v ok=%v", reg, ok)
	}
	// Inside corner outside R=20 rounded clip corner of clipLayer at (101, 51) -> clipped out of 2, hits 1.
	reg, ok = idx.HitTest(plan, vp, 101, 51)
	if !ok || reg.NodeID != 1 {
		t.Fatalf("expected rounded clip corner exclusion at (101, 51), got %+v ok=%v", reg, ok)
	}

	// Verify 0 allocs/op on prepared HitTest sweeps.
	allocs := testing.AllocsPerRun(100, func() {
		r, hitOK := idx.HitTest(plan, vp, 140, 90)
		if !hitOK || r.NodeID != 2 {
			t.Fatal("unexpected miss")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on HitTest sweep, got %v", allocs)
	}
}

func TestRouterHoverPressCaptureFocusAndZeroL2Wakeup(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := binding.NewTable()
	look := tbl.AddLook(binding.DefaultLookSpec)
	pid, _ := sc.Params().Alloc(scene.ParamEntry{})
	tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tbl.AddColorToken(binding.PremulRGBA(0, 0, 0, 1)), Hover: tbl.AddColorToken(binding.PremulRGBA(1, 1, 1, 1)), Look: look})
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 200, H: 200}

	idx := NewIndex()
	idx.Add(Region{
		NodeID: 42,
		Layer:  0,
		Look:   look,
		Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40},
		Cursor: input.CursorPointer,
		Flags:  FlagHoverable | FlagPressable | FlagFocusable | FlagCapturable,
		// HasHandler == false: entire hover/press transition stays in L1!
	})
	idx.Prepare(plan, vp)

	router := NewRouter()
	res := router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 25}, idx, plan, vp, tbl, mot)
	if !res.HoverChanged || res.NeedsL2 || tbl.LookFlagsOf(look)&binding.LookHovered == 0 {
		t.Fatalf("expected LookHovered without L2 wakeup, got res=%+v flags=%v", res, tbl.LookFlagsOf(look))
	}

	// Press + drag past TouchSlop stays captured even outside node bounds.
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, X: 30, Y: 25}, idx, plan, vp, tbl, mot)
	if !res.PressChanged || !res.FocusChanged || tbl.LookFlagsOf(look)&(binding.LookPressed|binding.LookFocused) != binding.LookPressed|binding.LookFocused {
		t.Fatalf("expected LookPressed+LookFocused on down, got res=%+v flags=%v", res, tbl.LookFlagsOf(look))
	}
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 180, Y: 180}, idx, plan, vp, tbl, mot)
	if !res.HasHit || res.Hit.NodeID != 42 || !res.DragExceeded {
		t.Fatalf("expected capture + DragExceeded outside bounds, got %+v", res)
	}
	// Release outside after drag slop -> no click, LookPressed cleared.
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, X: 180, Y: 180}, idx, plan, vp, tbl, mot)
	if res.ClickedNode != 0 || tbl.LookFlagsOf(look)&binding.LookPressed != 0 || router.Captured() != 0 {
		t.Fatalf("expected clean release without click, got res=%+v flags=%v", res, tbl.LookFlagsOf(look))
	}

	// Blur clears Hover/Press/Focus cleanly.
	router.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceBlur}, idx, plan, vp, tbl, mot)
	if tbl.LookFlagsOf(look) != 0 || router.Focused() != 0 {
		t.Fatalf("expected SurfaceBlur to clear all Look flags, got %v", tbl.LookFlagsOf(look))
	}

	// PointerUp with Canceled==true suppresses ClickedNode and clears press/capture.
	router.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, X: 30, Y: 25}, idx, plan, vp, tbl, mot)
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, Canceled: true, X: 30, Y: 25}, idx, plan, vp, tbl, mot)
	if res.ClickedNode != 0 || router.Captured() != 0 || router.Pressed() != 0 {
		t.Fatalf("expected Canceled PointerUp to suppress click and release capture, got %+v", res)
	}

	// Secondary button release while primary button is held preserves primary capture/press.
	router.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, X: 30, Y: 25}, idx, plan, vp, tbl, mot)
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 1, X: 30, Y: 25}, idx, plan, vp, tbl, mot)
	if router.Captured() != 42 || router.Pressed() != 42 || res.ClickedNode != 0 {
		t.Fatalf("expected secondary PointerUp not to release primary capture, got %+v captured=%d", res, router.Captured())
	}
}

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

func TestHitIndexLayerPaintRankAndExplicitZ(t *testing.T) {
	sc := scene.NewScene(nil)
	layerA, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, ZOrder: 0, Transform: scene.IdentityTransform()})
	layerB, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, ZOrder: 10, Transform: scene.IdentityTransform()})

	vp := geom.RectF{X: 0, Y: 0, W: 200, H: 200}
	plan := sc.Compile(image.Rect(0, 0, 200, 200), 1, 0)

	idx := NewIndex()
	// Register popover layerB BEFORE base layerA, both with Region.ZOrder == 0.
	idx.Add(Region{NodeID: 2, Layer: layerB, Bounds: geom.RectF{X: 20, Y: 20, W: 60, H: 60}, Flags: FlagHoverable})
	idx.Add(Region{NodeID: 1, Layer: layerA, Bounds: geom.RectF{X: 20, Y: 20, W: 60, H: 60}, Flags: FlagHoverable})
	idx.Prepare(plan, vp)

	// layerB paints on top of layerA, so NodeID 2 must win even though added first.
	reg, ok := idx.HitTest(plan, vp, 40, 40)
	if !ok || reg.NodeID != 2 {
		t.Fatalf("expected layerB (NodeID 2) to win via LayerPaintRank, got %+v ok=%v", reg, ok)
	}

	// Reorder layerA above layerB without modifying hit.Index; Prepare picks up new LayerPaintRank.
	descA, _ := sc.Layers().Get(layerA)
	descA.ZOrder = 20
	sc.Layers().Set(layerA, descA)
	plan2 := sc.Compile(image.Rect(0, 0, 200, 200), 1, 0)
	idx.Prepare(plan2, vp)
	reg, ok = idx.HitTest(plan2, vp, 40, 40)
	if !ok || reg.NodeID != 1 {
		t.Fatalf("expected layerA (NodeID 1) to win after ZOrder raise, got %+v ok=%v", reg, ok)
	}

	// FlagExplicitZ overrides LayerPaintRank: explicit Z=1000 on layerB beats layerA,
	// while explicit Z=-1 stays behind both.
	idx.Add(Region{NodeID: 3, Layer: layerB, ZOrder: 1000, Bounds: geom.RectF{X: 20, Y: 20, W: 60, H: 60}, Flags: FlagHoverable | FlagExplicitZ})
	idx.Add(Region{NodeID: 4, Layer: layerA, ZOrder: -1, Bounds: geom.RectF{X: 20, Y: 20, W: 60, H: 60}, Flags: FlagHoverable | FlagExplicitZ})
	idx.Prepare(plan2, vp)
	var all [8]Region
	hits := idx.HitTestAll(all[:0], plan2, vp, 40, 40)
	if len(hits) != 4 || hits[0].NodeID != 3 || hits[1].NodeID != 1 || hits[2].NodeID != 2 || hits[3].NodeID != 4 {
		t.Fatalf("unexpected explicit+rank hit order: %+v", hits)
	}

	allocs := testing.AllocsPerRun(50, func() {
		r, hitOK := idx.HitTest(plan2, vp, 40, 40)
		if !hitOK || r.NodeID != 3 {
			t.Fatal("unexpected miss")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on PaintRank HitTest, got %v", allocs)
	}
}

func TestRouterHoverChainAndOpaqueBarrier(t *testing.T) {
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := binding.NewTable()
	cardLook := tbl.AddLook(binding.DefaultLookSpec)
	btnLook := tbl.AddLook(binding.DefaultLookSpec)
	badgeLook := tbl.AddLook(binding.DefaultLookSpec)
	plan := sc.Compile(image.Rect(0, 0, 300, 200), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 300, H: 200}

	idx := NewIndex()
	idx.Add(Region{
		NodeID: 1,
		Look:   cardLook,
		Bounds: geom.RectF{X: 10, Y: 10, W: 200, H: 120},
		Flags:  FlagHoverable | FlagOpaque,
	})
	idx.Add(Region{
		NodeID: 2,
		Look:   btnLook,
		Bounds: geom.RectF{X: 30, Y: 30, W: 80, H: 40},
		Cursor: input.CursorPointer,
		Flags:  FlagHoverable | FlagPressable, // non-opaque: hover propagates to parent card
	})
	idx.Add(Region{
		NodeID: 3,
		Look:   badgeLook,
		Bounds: geom.RectF{X: 140, Y: 30, W: 50, H: 40},
		Flags:  FlagHoverable | FlagOpaque, // opaque barrier stops hover propagation to card
	})
	idx.Prepare(plan, vp)

	router := NewRouter()
	var chain [8]uint64

	// Hover child button -> both btnLook and cardLook receive LookHovered with NeedsL2=false.
	res := router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50}, idx, plan, vp, tbl, mot)
	if !res.HoverChanged || res.NeedsL2 || router.Hovered() != 2 {
		t.Fatalf("expected hover node 2 without L2 wakeup, got res=%+v hovered=%d", res, router.Hovered())
	}
	got := router.HoveredChain(chain[:0])
	if len(got) != 2 || got[0] != 2 || got[1] != 1 {
		t.Fatalf("expected hover chain [2 1], got %v", got)
	}
	if tbl.LookFlagsOf(btnLook)&binding.LookHovered == 0 || tbl.LookFlagsOf(cardLook)&binding.LookHovered == 0 {
		t.Fatalf("expected both btnLook and cardLook hovered, got btn=%v card=%v", tbl.LookFlagsOf(btnLook), tbl.LookFlagsOf(cardLook))
	}

	// Move from child button onto card area -> cardLook remains hovered without flicker.
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20}, idx, plan, vp, tbl, mot)
	if !res.HoverChanged || router.Hovered() != 1 || tbl.LookFlagsOf(btnLook)&binding.LookHovered != 0 || tbl.LookFlagsOf(cardLook)&binding.LookHovered == 0 {
		t.Fatalf("expected cardLook to remain hovered cleanly, got res=%+v card=%v btn=%v", res, tbl.LookFlagsOf(cardLook), tbl.LookFlagsOf(btnLook))
	}

	// Move onto opaque badge -> badge hovered, cardLook cleared by FlagOpaque barrier.
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 160, Y: 50}, idx, plan, vp, tbl, mot)
	got = router.HoveredChain(chain[:0])
	if len(got) != 1 || got[0] != 3 || tbl.LookFlagsOf(cardLook)&binding.LookHovered != 0 || tbl.LookFlagsOf(badgeLook)&binding.LookHovered == 0 {
		t.Fatalf("expected FlagOpaque barrier to isolate badge [3], got chain=%v card=%v badge=%v", got, tbl.LookFlagsOf(cardLook), tbl.LookFlagsOf(badgeLook))
	}

	// Verify 0 allocs/op alternating across child button and opaque badge.
	i := 0
	allocs := testing.AllocsPerRun(50, func() {
		i++
		if i&1 == 0 {
			router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50}, idx, plan, vp, tbl, mot)
		} else {
			router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 160, Y: 50}, idx, plan, vp, tbl, mot)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on Router hover chain transitions, got %v", allocs)
	}
}

func TestHitPassThroughAndModalStack(t *testing.T) {
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := binding.NewTable()
	bgLook := tbl.AddLook(binding.DefaultLookSpec)
	modalLook := tbl.AddLook(binding.DefaultLookSpec)

	modalLayer, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, ZOrder: 10, Transform: scene.IdentityTransform()})
	nestedLayer, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, ZOrder: 20, Transform: scene.IdentityTransform()})
	overlayLayer, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, ZOrder: 30, Transform: scene.IdentityTransform()})
	plan := sc.Compile(image.Rect(0, 0, 300, 200), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 300, H: 200}

	idx := NewIndex()
	// Background interactive button.
	idx.Add(Region{NodeID: 1, Layer: 0, Look: bgLook, Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40}, Flags: FlagHoverable | FlagPressable | FlagOpaque})
	// Pass-through top decorative overlay covering entire viewport: must never intercept hits!
	idx.Add(Region{NodeID: 2, Layer: overlayLayer, Bounds: geom.RectF{X: 0, Y: 0, W: 300, H: 200}, Flags: FlagHoverable | FlagOpaque | FlagPassThrough})
	// Modal button inside modalLayer.
	idx.Add(Region{NodeID: 10, Layer: modalLayer, Look: modalLook, Bounds: geom.RectF{X: 120, Y: 40, W: 90, H: 40}, Flags: FlagHoverable | FlagPressable | FlagOpaque})
	// Nested modal button inside nestedLayer.
	idx.Add(Region{NodeID: 20, Layer: nestedLayer, Bounds: geom.RectF{X: 220, Y: 40, W: 60, H: 40}, Flags: FlagHoverable | FlagPressable | FlagOpaque})
	idx.Prepare(plan, vp)

	// FlagPassThrough skips NodeID 2 and hits NodeID 1 underneath.
	reg, ok := idx.HitTest(plan, vp, 30, 30)
	if !ok || reg.NodeID != 1 {
		t.Fatalf("expected FlagPassThrough to fall through to NodeID 1, got %+v ok=%v", reg, ok)
	}

	router := NewRouter()
	// Hover background button first, then push modal -> background LookHovered clears immediately.
	router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 30}, idx, plan, vp, tbl, mot)
	if tbl.LookFlagsOf(bgLook)&binding.LookHovered == 0 {
		t.Fatal("expected bgLook hovered before modal push")
	}
	if !router.PushModal(ModalScope{ID: 99, Layer: modalLayer, DismissOnOut: true}, tbl, mot) {
		t.Fatal("expected PushModal(99) to succeed")
	}
	if tbl.LookFlagsOf(bgLook)&binding.LookHovered != 0 {
		t.Fatal("expected PushModal to clear underlying LookHovered")
	}

	// Hover & click over background button -> blocked, triggers DismissedModal == 99 without pressing NodeID 1.
	res := router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 30}, idx, plan, vp, tbl, mot)
	if res.HasHit || tbl.LookFlagsOf(bgLook)&binding.LookHovered != 0 {
		t.Fatalf("expected modal to block underlying hover, got %+v", res)
	}
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, X: 30, Y: 30}, idx, plan, vp, tbl, mot)
	if res.HasHit || res.DismissedModal != 99 || !res.NeedsL2 || router.Pressed() != 0 {
		t.Fatalf("expected outside click to report DismissedModal=99 and block press, got %+v pressed=%d", res, router.Pressed())
	}

	// Clicking modal button succeeds cleanly.
	router.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, X: 140, Y: 60}, idx, plan, vp, tbl, mot)
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, X: 140, Y: 60}, idx, plan, vp, tbl, mot)
	if !res.HasHit || res.ClickedNode != 10 || res.DismissedModal != 0 {
		t.Fatalf("expected click on modal button 10, got %+v", res)
	}

	// Push nested modal: blocks modal 99's button, allows nested button 20.
	if !router.PushModal(ModalScope{ID: 100, Layer: nestedLayer, DismissOnOut: true}, tbl, mot) {
		t.Fatal("expected nested PushModal(100) to succeed")
	}
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, X: 140, Y: 60}, idx, plan, vp, tbl, mot)
	if res.HasHit || res.DismissedModal != 100 {
		t.Fatalf("expected nested modal 100 to block modal 99 button, got %+v", res)
	}
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 240, Y: 60}, idx, plan, vp, tbl, mot)
	if !res.HasHit || res.Hit.NodeID != 20 {
		t.Fatalf("expected nested modal button 20 hit, got %+v", res)
	}

	// Verify 0 allocs/op on modal-blocked move.
	allocs := testing.AllocsPerRun(50, func() {
		router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 30}, idx, plan, vp, tbl, mot)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on modal-filtered Router sweep, got %v", allocs)
	}

	if !router.PopModal(100) || router.ModalDepth() != 1 || !router.PopModal(99) || router.ModalDepth() != 0 {
		t.Fatalf("expected clean modal stack pops, depth=%d", router.ModalDepth())
	}
	// After popping both modals, underlying NodeID 1 hits again.
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 30}, idx, plan, vp, tbl, mot)
	if !res.HasHit || res.Hit.NodeID != 1 {
		t.Fatalf("expected NodeID 1 hit restored after PopModal, got %+v", res)
	}
}

func TestRouterScrollRoutingAxisChainingAndModalBlock(t *testing.T) {
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := binding.NewTable()
	feedY := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 200}, 100)
	carouselX := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 120}, 20)
	modalLayer, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, ZOrder: 10, Transform: scene.IdentityTransform()})
	plan := sc.Compile(image.Rect(0, 0, 300, 200), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 300, H: 200}

	idx := NewIndex()
	// Outer vertical feed (NodeID 1).
	idx.Add(Region{
		NodeID:  1,
		Bounds:  geom.RectF{X: 0, Y: 0, W: 300, H: 200},
		Flags:   FlagScrollable | FlagOpaque,
		ScrollY: feedY,
	})
	// Inner horizontal-only carousel (NodeID 2, non-opaque so vertical scroll chains to feed 1).
	idx.Add(Region{
		NodeID:  2,
		Bounds:  geom.RectF{X: 40, Y: 40, W: 160, H: 80},
		Flags:   FlagScrollable,
		ScrollX: carouselX,
	})
	// Handler-backed scroll area (NodeID 3).
	idx.Add(Region{
		NodeID:     3,
		Bounds:     geom.RectF{X: 220, Y: 40, W: 60, H: 80},
		Flags:      FlagScrollable | FlagOpaque,
		HasHandler: true,
	})
	idx.Prepare(plan, vp)

	router := NewRouter()
	// Vertical trackpad scroll over horizontal carousel chains cleanly to outer vertical feed with 0 L2 wakeups.
	res := router.HandleEvent(input.SurfaceEvent{
		Kind:        input.PointerScroll,
		X:           80,
		Y:           60,
		DY:          -30,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseBegan,
		Timestamp:   16 * time.Millisecond,
	}, idx, plan, vp, tbl, mot)
	if !res.ScrollHandled || res.NeedsL2 || res.ScrollTarget != 1 {
		t.Fatalf("expected vertical scroll to chain to feedY (1) with NeedsL2=false, got %+v", res)
	}
	res = router.HandleEvent(input.SurfaceEvent{
		Kind:        input.PointerScroll,
		X:           80,
		Y:           60,
		DY:          -20,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseEnded,
		Timestamp:   32 * time.Millisecond,
	}, idx, plan, vp, tbl, mot)
	val, ok := mot.Value(feedY)
	if !res.ScrollHandled || res.NeedsL2 || !ok || val >= 100 {
		t.Fatalf("expected feedY offset to decrease (<100), got val=%v ok=%v res=%+v", val, ok, res)
	}

	// Horizontal wheel scroll over carousel hits NodeID 2 directly.
	res = router.HandleEvent(input.SurfaceEvent{
		Kind:    input.PointerScroll,
		X:       80,
		Y:       60,
		DX:      15,
		Precise: false,
	}, idx, plan, vp, tbl, mot)
	if !res.ScrollHandled || res.NeedsL2 || res.ScrollTarget != 2 {
		t.Fatalf("expected horizontal scroll to hit carousel (2) cleanly, got %+v", res)
	}

	// HasHandler scroll area wakes L2.
	res = router.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerScroll,
		X:    240,
		Y:    60,
		DY:   10,
	}, idx, plan, vp, tbl, mot)
	if !res.HasHit || res.ScrollTarget != 3 || !res.NeedsL2 || res.ScrollHandled {
		t.Fatalf("expected HasHandler scroll region 3 to require L2, got %+v", res)
	}

	// Active modal blocks background scroll.
	router.PushModal(ModalScope{ID: 77, Layer: modalLayer}, tbl, mot)
	res = router.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 80, Y: 60, DY: -10, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, idx, plan, vp, tbl, mot)
	if res.HasHit || res.ScrollHandled {
		t.Fatalf("expected modal barrier to block background scroll, got %+v", res)
	}
	router.PopModal(77)

	// Verify 0 allocs/op on pure L1 scroll routing.
	allocs := testing.AllocsPerRun(50, func() {
		r := router.HandleEvent(input.SurfaceEvent{
			Kind:        input.PointerScroll,
			X:           80,
			Y:           60,
			DY:          -2,
			Precise:     true,
			ScrollPhase: input.ScrollPhaseChanged,
			Timestamp:   48 * time.Millisecond,
		}, idx, plan, vp, tbl, mot)
		if !r.ScrollHandled || r.NeedsL2 {
			t.Fatal("unexpected non-handled scroll in alloc check")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on PointerScroll L1 routing, got %v", allocs)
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

func TestHitIndexSlopAndCustomGeometry(t *testing.T) {
	sc := scene.NewScene(nil)
	clipLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: geom.RectF{X: 14, Y: 0, W: 280, H: 200},
	})
	plan := sc.Compile(image.Rect(0, 0, 300, 200), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 300, H: 200}

	idx := NewIndex()
	// Background pane behind custom shapes.
	idx.Add(Region{NodeID: 1, Layer: 0, Bounds: geom.RectF{X: 0, Y: 0, W: 300, H: 200}, Flags: FlagHoverable | FlagOpaque})
	// Thin 2px split divider at x=[20..22] expanded outward by 8px horizontally -> [12..30], clipped at x=14 by clipLayer!
	idx.Add(Region{
		NodeID:  2,
		Layer:   clipLayer,
		Bounds:  geom.RectF{X: 20, Y: 10, W: 2, H: 100},
		HitSlop: [4]float32{0, 8, 0, 8},
		Cursor:  input.CursorResizeEW,
		Flags:   FlagHoverable | FlagDraggable | FlagOpaque,
	})
	// Custom diamond centered at (150, 50) inside [100..200, 0..100].
	idx.Add(Region{
		NodeID:    3,
		Layer:     0,
		Bounds:    geom.RectF{X: 100, Y: 0, W: 100, H: 100},
		Flags:     FlagHoverable | FlagOpaque,
		CustomHit: diamondHit100x100,
	})
	idx.Prepare(plan, vp)

	// Within HitSlop inside clip -> hits divider 2.
	for _, px := range []float32{15, 21, 29} {
		r, ok := idx.HitTest(plan, vp, px, 50)
		if !ok || r.NodeID != 2 || r.Cursor != input.CursorResizeEW {
			t.Fatalf("expected HitSlop divider hit at x=%v, got %+v ok=%v", px, r, ok)
		}
	}
	// At x=13 (within HitSlop [12..30], but outside clipLayer [14..]) -> falls back to background 1.
	if r, ok := idx.HitTest(plan, vp, 13, 50); !ok || r.NodeID != 1 {
		t.Fatalf("expected clipLayer to bound HitSlop at x=13, got %+v ok=%v", r, ok)
	}
	// Outside HitSlop (x=31) -> background 1.
	if r, ok := idx.HitTest(plan, vp, 31, 50); !ok || r.NodeID != 1 {
		t.Fatalf("expected miss outside HitSlop at x=31, got %+v ok=%v", r, ok)
	}

	// Custom diamond center hits NodeID 3; corner of bounding box falls through to background 1.
	if r, ok := idx.HitTest(plan, vp, 150, 50); !ok || r.NodeID != 3 {
		t.Fatalf("expected diamond center hit NodeID 3, got %+v ok=%v", r, ok)
	}
	if r, ok := idx.HitTest(plan, vp, 105, 5); !ok || r.NodeID != 1 {
		t.Fatalf("expected diamond corner miss falling through to NodeID 1, got %+v ok=%v", r, ok)
	}

	allocs := testing.AllocsPerRun(50, func() {
		r, ok := idx.HitTest(plan, vp, 150, 50)
		if !ok || r.NodeID != 3 {
			t.Fatal("unexpected custom hit miss")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on HitSlop + CustomHit sweep, got %v", allocs)
	}
}

func TestHitIndexO1FindUpdateBoundsAndRegion(t *testing.T) {
	sc := scene.NewScene(nil)
	plan := sc.Compile(image.Rect(0, 0, 800, 600), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 800, H: 600}

	idx := NewIndex()
	for i := 1; i <= 200; i++ {
		z := int32(0)
		if i == 150 {
			z = -5 // force sort reordering during Prepare
		}
		idx.Add(Region{
			NodeID: uint64(i),
			ZOrder: z,
			Bounds: geom.RectF{X: float64(i * 2), Y: 10, W: 20, H: 20},
			Flags:  FlagHoverable,
		})
	}
	idx.Prepare(plan, vp)

	// Verify Find works cleanly after re-sort.
	if r, ok := idx.Find(150); !ok || r.ZOrder != -5 {
		t.Fatalf("expected Find(150) after sort to have ZOrder -5, got %+v ok=%v", r, ok)
	}
	if !idx.Remove(42) {
		t.Fatal("expected Remove(42) to succeed")
	}
	if _, ok := idx.Find(42); ok {
		t.Fatal("expected Find(42) false after Remove")
	}
	if idx.UpdateBounds(42, geom.RectF{W: 10, H: 10}) {
		t.Fatal("expected UpdateBounds(42) false after Remove")
	}

	// UpdateBounds + Prepare reflects moved region on hit test.
	newBounds := geom.RectF{X: 500, Y: 300, W: 60, H: 40}
	if !idx.UpdateBounds(100, newBounds) {
		t.Fatal("expected UpdateBounds(100) to succeed")
	}
	if r, ok := idx.HitTest(plan, vp, 520, 320); !ok || r.NodeID != 100 {
		t.Fatalf("expected moved NodeID 100 at (520, 320), got %+v ok=%v", r, ok)
	}

	// UpdateRegion updates Cursor/Flags/ZOrder cleanly while preserving Order if omitted.
	old120, _ := idx.Find(120)
	if !idx.UpdateRegion(Region{
		NodeID: 120,
		ZOrder: 99,
		Bounds: geom.RectF{X: 500, Y: 300, W: 60, H: 40},
		Cursor: input.CursorPointer,
		Flags:  FlagHoverable | FlagOpaque,
	}) {
		t.Fatal("expected UpdateRegion(120) to succeed")
	}
	updated120, _ := idx.Find(120)
	if updated120.Order != old120.Order || updated120.Cursor != input.CursorPointer {
		t.Fatalf("unexpected UpdateRegion result: %+v (oldOrder=%d)", updated120, old120.Order)
	}
	if r, ok := idx.HitTest(plan, vp, 520, 320); !ok || r.NodeID != 120 {
		t.Fatalf("expected NodeID 120 with higher ZOrder to beat NodeID 100, got %+v ok=%v", r, ok)
	}

	// Verify 0 allocs/op on Find, UpdateBounds, and UpdateRegion after warm-up.
	allocs := testing.AllocsPerRun(50, func() {
		if _, ok := idx.Find(100); !ok {
			t.Fatal("Find failed")
		}
		if !idx.UpdateBounds(100, newBounds) {
			t.Fatal("UpdateBounds failed")
		}
		if !idx.UpdateRegion(updated120) {
			t.Fatal("UpdateRegion failed")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op for Find+UpdateBounds+UpdateRegion, got %v", allocs)
	}
}

func TestHitIndexLazyPerLayerTransformInvalidation(t *testing.T) {
	sc := scene.NewScene(nil)
	layer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.TranslateTransform(10, 20),
	})
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	idx := NewIndex()
	for i := range 50 {
		idx.Add(Region{
			NodeID: uint64(i + 1),
			Layer:  layer,
			Bounds: geom.RectF{X: float64(i * 5), Y: 0, W: 20, H: 20},
			Flags:  FlagHoverable | FlagOpaque,
		})
	}
	// Do NOT call Prepare manually: HitTest lazily prepares on first query.
	if r, ok := idx.HitTest(plan, vp, 15, 25); !ok || r.NodeID == 0 {
		t.Fatalf("expected lazy Prepare hit at (15,25), got %+v ok=%v", r, ok)
	}

	// Translate layer without calling idx.Prepare: HitTest notices plan.LayersVersion change!
	sc.Layers().SetTransform(layer, scene.TranslateTransform(200, 150))
	plan2 := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	if _, ok := idx.HitTest(plan2, vp, 15, 25); ok {
		t.Fatal("expected old world pos (15,25) to miss after layer transform")
	}
	if r, ok := idx.HitTest(plan2, vp, 205, 155); !ok || r.NodeID == 0 {
		t.Fatalf("expected new world pos (205,155) to hit lazily, got %+v ok=%v", r, ok)
	}

	// Steady HitTest/HitTestAll after warm-up stays strictly 0 allocs/op.
	var buf [8]Region
	allocs := testing.AllocsPerRun(50, func() {
		hits := idx.HitTestAll(buf[:0], plan2, vp, 205, 155)
		if len(hits) == 0 {
			t.Fatal("unexpected empty hit slice")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op after lazy per-layer Prepare, got %v", allocs)
	}
}

func TestHitPreparedRegionSizeAndPreCull(t *testing.T) {
	t.Parallel()
	if sz := unsafe.Sizeof(preparedRegion{}); sz != 16 {
		t.Fatalf("preparedRegion size = %d B, want 16 B", sz)
	}
	sc := scene.NewScene(nil)
	clippedLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ClipBounds: geom.RectF{X: 100, Y: 100, W: 50, H: 50},
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
	})
	emptyClipLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ClipBounds: geom.RectF{},
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
	})
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	idx := NewIndex()
	// 0: FlagPassThrough -> pre-culled
	idx.Add(Region{NodeID: 1, Layer: clippedLayer, Bounds: geom.RectF{X: 110, Y: 110, W: 30, H: 30}, Flags: FlagHoverable | FlagPassThrough})
	// 1: Inert -> pre-culled
	idx.Add(Region{NodeID: 2, Layer: clippedLayer, Bounds: geom.RectF{X: 110, Y: 110, W: 30, H: 30}})
	// 2: Outside clippedLayer bounds -> pre-culled
	idx.Add(Region{NodeID: 3, Layer: clippedLayer, Bounds: geom.RectF{X: 10, Y: 10, W: 30, H: 30}, Flags: FlagHoverable})
	// 3: Empty scissor clip layer -> pre-culled
	idx.Add(Region{NodeID: 4, Layer: emptyClipLayer, Bounds: geom.RectF{X: 10, Y: 10, W: 30, H: 30}, Flags: FlagHoverable})
	// 4: Partially overlapping clippedLayer -> AABB tightened to [110..150, 110..150]
	idx.Add(Region{NodeID: 5, Layer: clippedLayer, Bounds: geom.RectF{X: 110, Y: 110, W: 80, H: 80}, Flags: FlagHoverable})
	idx.Prepare(plan, vp)

	for i := range idx.regions {
		got := idx.prepared[i]
		switch id := idx.regions[i].NodeID; id {
		case 1, 2:
			if got != culledAABB {
				t.Fatalf("node %d expected pre-culled AABB, got %+v", id, got)
			}
		case 5:
			want := preparedRegion{minX: 110, minY: 110, maxX: 190, maxY: 190}
			if got != want {
				t.Fatalf("node 5 local AABB = %+v, want %+v", got, want)
			}
		}
	}
	if int(emptyClipLayer) >= len(idx.preparedLayers) || idx.preparedLayers[emptyClipLayer].visible {
		t.Fatalf("expected empty scissor clip layer %d marked non-visible", emptyClipLayer)
	}
	if r, ok := idx.HitTest(plan, vp, 160, 160); ok {
		t.Fatalf("expected hit outside layer clip to miss, got %+v", r)
	}
	if r, ok := idx.HitTest(plan, vp, 20, 20); ok {
		t.Fatalf("expected hit on node 3/4 outside clip or on empty clip layer to miss, got %+v", r)
	}
	if r, ok := idx.HitTest(plan, vp, 120, 120); !ok || r.NodeID != 5 {
		t.Fatalf("expected hit on region 5 at (120,120), got %+v ok=%v", r, ok)
	}
	// NaN coordinates must never match.
	if r, ok := idx.HitTest(plan, vp, float32(math.NaN()), float32(math.NaN())); ok {
		t.Fatalf("NaN coordinates matched region %+v", r)
	}
}

func TestHitIndexSwapRemoveAndDuplicates(t *testing.T) {
	sc := scene.NewScene(nil)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)

	idx := NewIndex()
	for i := range 20 {
		idx.Add(Region{NodeID: uint64(i + 1), Owner: 1, Bounds: geom.RectF{X: 0, Y: float64(i * 10), W: 50, H: 10}, Flags: FlagHoverable})
	}
	allocs := testing.AllocsPerRun(50, func() {
		idx.Add(Region{NodeID: 999, Owner: 1, Bounds: geom.RectF{X: 0, Y: 0, W: 10, H: 10}, Flags: FlagHoverable})
		if !idx.Remove(999) {
			t.Fatal("Remove(999) failed")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op for Add+Remove fast path, got %v", allocs)
	}

	// Overlapping regions must still resolve in exact ascending Order after swap-remove.
	idx.Reset()
	idx.Add(Region{NodeID: 1, Owner: 1, Order: 1, Bounds: geom.RectF{X: 0, Y: 0, W: 40, H: 40}, Flags: FlagHoverable})
	idx.Add(Region{NodeID: 2, Owner: 1, Order: 2, Bounds: geom.RectF{X: 0, Y: 0, W: 40, H: 40}, Flags: FlagHoverable})
	idx.Add(Region{NodeID: 3, Owner: 1, Order: 3, Bounds: geom.RectF{X: 0, Y: 0, W: 40, H: 40}, Flags: FlagHoverable})
	if !idx.Remove(1) {
		t.Fatal("Remove(1) failed")
	}
	if r, ok := idx.HitTest(plan, vp, 10, 10); !ok || r.NodeID != 3 {
		t.Fatalf("expected Order=3 region 3 on top after swap-remove of region 1, got %+v ok=%v", r, ok)
	}

	// Duplicate NodeID across different owners falls back safely to linear compaction.
	idx.Reset()
	idx.Add(Region{NodeID: 7, Owner: 10, Bounds: geom.RectF{X: 0, Y: 0, W: 20, H: 20}, Flags: FlagHoverable})
	idx.Add(Region{NodeID: 7, Owner: 20, Bounds: geom.RectF{X: 30, Y: 0, W: 20, H: 20}, Flags: FlagHoverable})
	if !idx.RemoveOwnedNode(10, 7) || idx.Len() != 1 {
		t.Fatalf("expected RemoveOwnedNode(10, 7) to remove 1 leaving 1, len=%d", idx.Len())
	}
	if !idx.Remove(7) || idx.Len() != 0 {
		t.Fatalf("expected Remove(7) to clear remaining duplicate, len=%d", idx.Len())
	}
}

func BenchmarkHitSweep100Regions(b *testing.B) {
	sc := scene.NewScene(nil)
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 800, H: 600}
	idx := NewIndex()
	for i := range 100 {
		x := float64((i % 10) * 70)
		y := float64((i / 10) * 50)
		idx.Add(Region{
			NodeID: uint64(i + 1),
			Bounds: geom.RectF{X: x, Y: y, W: 60, H: 40},
			Flags:  FlagHoverable | FlagOpaque,
		})
	}
	idx.Prepare(plan, vp)

	b.ReportAllocs()
	for b.Loop() {
		px := float32(math.Mod(float64(b.N*17), 700))
		idx.HitTest(plan, vp, px, 220)
	}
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

func TestRouterHoverLeaveNestedScrollAxisLockPauseLiftAndOpacityParam(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	opParam, _ := sc.Params().Alloc(scene.ParamEntry{Scalars: [4]float32{1}})
	modalLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent: 0, Flags: scene.LayerVisible, Opacity: 1, OpacityParam: opParam, Transform: scene.IdentityTransform(),
	})

	scrollY := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 300, Friction: 3.2}, 0)
	scrollX := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 200, Friction: 3.2}, 0)

	idx := NewIndex()
	idx.Add(Region{NodeID: 1, Bounds: vp, Flags: FlagScrollable, ScrollY: scrollY, ZOrder: 1})
	idx.Add(Region{NodeID: 2, Bounds: geom.RectF{X: 20, Y: 20, W: 200, H: 150}, Flags: FlagScrollable, ScrollX: scrollX, ZOrder: 2})
	idx.Add(Region{NodeID: 3, Bounds: geom.RectF{X: 30, Y: 30, W: 80, H: 40}, Flags: FlagOpaque | FlagHoverable, HasHandler: true, ZOrder: 3})
	idx.Add(Region{NodeID: 4, Layer: modalLayer, Bounds: geom.RectF{X: 300, Y: 300, W: 80, H: 80}, Flags: FlagOpaque | FlagHoverable, HasHandler: true, ZOrder: 10})

	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	r := NewRouter()

	// 1. Enter handler node 3, then leave to empty space / PointerLeave -> NeedsL2 must be true on departure.
	res := r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50}, idx, plan, vp, nil, mot)
	if !res.NeedsL2 || r.Hovered() != 3 {
		t.Fatalf("expected hover enter on 3 with NeedsL2=true, got %+v", res)
	}
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 10, Y: 10}, idx, plan, vp, nil, mot)
	if !res.HoverChanged || !res.NeedsL2 {
		t.Fatalf("expected departing HasHandler hover to report NeedsL2=true, got %+v", res)
	}
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 50, Y: 50}, idx, plan, vp, nil, mot)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerLeave}, idx, plan, vp, nil, mot)
	if !res.HoverChanged || !res.NeedsL2 {
		t.Fatalf("expected PointerLeave from handler to report NeedsL2=true, got %+v", res)
	}

	// 2. FlagOpaque child (3) over horizontal carousel (2) inside vertical scroller (1):
	// MayBegin(0,0) followed by vertical Changed must scroll vertical scroller (1), NOT lock carousel (2).
	ts := 10 * time.Millisecond
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, ScrollPhase: input.ScrollPhaseMayBegin, Precise: true, Timestamp: ts}, idx, plan, vp, nil, mot)
	ts += 16 * time.Millisecond
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: 40, ScrollPhase: input.ScrollPhaseChanged, Precise: true, Timestamp: ts}, idx, plan, vp, nil, mot)
	if !res.ScrollHandled || res.ScrollTarget != 1 {
		t.Fatalf("expected vertical scroll through FlagOpaque child to hit ScrollY node 1, got target=%d handled=%v", res.ScrollTarget, res.ScrollHandled)
	}

	// 3. Pausing >50ms with zero delta before ScrollPhaseEnded zeros momentum velocity.
	ts += 80 * time.Millisecond
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, ScrollPhase: input.ScrollPhaseEnded, Precise: true, Timestamp: ts}, idx, plan, vp, nil, mot)
	if act, _ := mot.Step(ts+16*time.Millisecond, false); act != 0 {
		t.Fatalf("expected pause-before-lift to zero velocity (active=0), got active=%d", act)
	}

	// 4. Vanished capture notifies L2 even if fallback hits background.
	r.SetCapture(999)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 10, Y: 10}, idx, plan, vp, nil, mot)
	if !res.NeedsL2 || r.Captured() != 0 {
		t.Fatalf("expected vanished capture to clear and notify L2, got captured=%d res=%+v", r.Captured(), res)
	}

	// 5. Animating modalLayer OpacityParam to 0 immediately makes node 4 unclickable without LayersVersion change.
	if hitReg, ok := idx.HitTest(plan, vp, 320, 320); !ok || hitReg.NodeID != 4 {
		t.Fatalf("expected node 4 hit when opacity=1, got %+v ok=%v", hitReg, ok)
	}
	sc.Params().SetScalars(opParam, [4]float32{0})
	plan = sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	if r2, ok := idx.HitTest(plan, vp, 320, 320); ok && r2.NodeID == 4 {
		t.Fatalf("expected node 4 unclickable immediately after OpacityParam=0, got %+v", r2)
	}
}

func TestRouterPolicyDelegationFlagPreserveFocusAndDragSlop(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	idx := NewIndex()
	idx.Add(Region{NodeID: 1, Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40}, Flags: FlagFocusable | FlagPressable | FlagOpaque})
	idx.Add(Region{NodeID: 2, Bounds: geom.RectF{X: 100, Y: 10, W: 80, H: 40}, Flags: FlagPressable | FlagPreserveFocus | FlagOpaque | FlagHoverable})
	idx.Add(Region{NodeID: 4, Bounds: geom.RectF{X: 100, Y: 60, W: 80, H: 40}, Flags: FlagFocusable | FlagPressable | FlagPreserveFocus | FlagOpaque | FlagHoverable})
	idx.Add(Region{NodeID: 3, Bounds: geom.RectF{X: 200, Y: 10, W: 80, H: 40}, Flags: FlagDraggable | FlagOpaque})

	r := NewRouter()
	// Focus node 1.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20, Button: 0}, idx, plan, vp, nil, nil)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 20, Y: 20, Button: 0}, idx, plan, vp, nil, nil)
	if r.Focused() != 1 {
		t.Fatalf("expected node 1 focused, got %d", r.Focused())
	}

	// Clicking FlagPreserveFocus node 2 must preserve focus on 1 even under default policy.
	res := r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 110, Y: 20, Button: 0}, idx, plan, vp, nil, nil)
	if res.FocusChanged || r.Focused() != 1 {
		t.Fatalf("expected FlagPreserveFocus to preserve focus on node 1, focused=%d res=%+v", r.Focused(), res)
	}
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 110, Y: 20, Button: 0}, idx, plan, vp, nil, nil)

	// Clicking a keyboard-focusable + FlagPreserveFocus toolbar button (node 4) must not steal focus on PointerDown.
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 110, Y: 70, Button: 0}, idx, plan, vp, nil, nil)
	if res.FocusChanged || r.Focused() != 1 {
		t.Fatalf("expected FlagFocusable|FlagPreserveFocus not to steal focus from node 1, focused=%d res=%+v", r.Focused(), res)
	}
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 110, Y: 70, Button: 0}, idx, plan, vp, nil, nil)

	// Under NoAutoFocusClear + NoAutoModalDismiss + NoPressCapture + tight DragSlop(2.0):
	r.SetPolicy(RouterPolicy{
		NoAutoFocusClear:   true,
		NoAutoModalDismiss: true,
		NoPressCapture:     true,
		DragSlop:           2,
	})
	r.PushModal(ModalScope{ID: 77, Layer: 0, MinZOrder: 0, DismissOnOut: true}, nil, nil)
	// Empty click neither auto-dismisses modal nor clears focus.
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 380, Y: 380, Button: 0}, idx, plan, vp, nil, nil)
	if res.DismissedModal != 0 || res.FocusChanged || r.Focused() != 1 {
		t.Fatalf("expected NoAutoFocusClear/NoAutoModalDismiss to keep focus=1 & modal=0, got res=%+v", res)
	}
	r.PopModal(77)

	// NoPressCapture allows hover tracking while pressing FlagPressable (non-capturable) node 2.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 110, Y: 20, Button: 0}, idx, plan, vp, nil, nil)
	if r.Captured() != 0 {
		t.Fatalf("expected NoPressCapture not to capture plain FlagPressable, got %d", r.Captured())
	}
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 350, Y: 350}, idx, plan, vp, nil, nil)
	if r.Hovered() != 0 {
		t.Fatalf("expected hover to clear when moving outside non-captured pressed button, hovered=%d", r.Hovered())
	}
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 350, Y: 350, Button: 0}, idx, plan, vp, nil, nil)

	// Custom DragSlop=2 triggers DragExceeded cleanly at delta=3.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 220, Y: 20, Button: 0}, idx, plan, vp, nil, nil)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 223, Y: 20}, idx, plan, vp, nil, nil)
	if !res.DragExceeded {
		t.Fatal("expected DragExceeded at dx=3 with DragSlop=2")
	}
}

func TestHitIndex3DPerspectiveAndBackfaceCull(t *testing.T) {
	sc := scene.NewScene(nil)
	cardLayer, ok := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible | scene.LayerBackfaceCull,
		Opacity:   1,
		Transform: scene.TranslateTransform(160, 120),
	})
	if !ok {
		t.Fatal("alloc cardLayer failed")
	}
	// Card spans local [-60, -40]..[+60, +40] rotated around Y with perspective(240).
	rot45 := scene.MulMat4(scene.PerspectiveMat4(240), scene.RotateYMat4(45*math.Pi/180))
	sc.Layers().SetTransform3D(cardLayer, rot45)

	idx := NewIndex()
	idx.Add(Region{
		NodeID: 42,
		Layer:  cardLayer,
		Bounds: geom.RectF{X: -60, Y: -40, W: 120, H: 80},
		Radii:  [4]float32{12, 12, 12, 12},
		Flags:  FlagOpaque | FlagHoverable,
	})

	vp := geom.RectF{X: 0, Y: 0, W: 320, H: 240}
	plan := sc.Compile(image.Rect(0, 0, 320, 240), 1, 0)

	// Center projects to (160, 120).
	if r, hitOK := idx.HitTest(plan, vp, 160, 120); !hitOK || r.NodeID != 42 {
		t.Fatalf("expected center hit on 42, got %+v ok=%v", r, hitOK)
	}

	// Far-left tilted edge approaches viewer (w < 1 -> enlarged > 40 DIP half-height):
	// (-55, 0) projects closer and wider, whereas (+55, 0) shrinks away from viewer.
	mWorld := plan.Transforms3D[int(plan.Layers[cardLayer].Transform[0])].M
	nx, ny, _, okN := scene.ProjectPoint(mWorld, -50, -35)
	if !okN {
		t.Fatal("expected near corner projection")
	}
	if r, hitOK := idx.HitTest(plan, vp, nx, ny); !hitOK || r.NodeID != 42 {
		t.Fatalf("expected foreshortened interior point (%v, %v) to hit 42, got %+v ok=%v", nx, ny, r, hitOK)
	}
	// Rounding at exact sharp corner (-60, -40) must reject under r=12 rounded hit-test.
	cx, cy, _, okC := scene.ProjectPoint(mWorld, -59.5, -39.5)
	if !okC {
		t.Fatal("expected corner projection")
	}
	if _, hitOK := idx.HitTest(plan, vp, cx, cy); hitOK {
		t.Fatalf("expected rounded corner (%v, %v) to miss due to Radii=12", cx, cy)
	}

	// Zero allocs/op on 3D HitTest sweep.
	if allocs := testing.AllocsPerRun(50, func() {
		_, _ = idx.HitTest(plan, vp, 160, 120)
	}); allocs != 0 {
		t.Fatalf("3D HitTest allocs = %v, want 0", allocs)
	}

	// Flip past 90deg -> BackfaceCull hides card from HitTest.
	rot135 := scene.MulMat4(scene.PerspectiveMat4(240), scene.RotateYMat4(135*math.Pi/180))
	sc.Layers().SetTransform3D(cardLayer, rot135)
	planBack := sc.Compile(image.Rect(0, 0, 320, 240), 1, 1)
	if _, hitOK := idx.HitTest(planBack, vp, 160, 120); hitOK {
		t.Fatal("expected backface-culled card to miss HitTest")
	}
}

func TestHitIndexWorldToLocalSetOrderNoopUpdateAndRouterPushModal(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	layer2D, ok := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.Transform2D{2, 0, 0, 2, 100, 50},
	})
	if !ok {
		t.Fatal("alloc layer2D failed")
	}
	layerTop, ok := sc.Layers().Alloc(scene.LayerDesc{
		Parent:  0,
		Flags:   scene.LayerVisible,
		Opacity: 1,
		ZOrder:  10,
	})
	if !ok {
		t.Fatal("alloc layerTop failed")
	}
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	idx := NewIndex()
	reg := Region{
		NodeID:     10,
		Layer:      layer2D,
		Bounds:     geom.RectF{X: 15, Y: 10, W: 40, H: 20},
		Flags:      FlagOpaque | FlagHoverable,
		HasHandler: true,
	}
	idx.Add(reg)
	idx.Add(Region{NodeID: 20, Layer: layerTop, Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50}, Flags: FlagOpaque})

	// WorldToLocal converts across 2x scale + layer pos + node bounds into (0..w, 0..h).
	// Node local (5, 4) -> layer-local (20, 14) -> world (140, 78).
	lx, ly, okL := idx.WorldToLocal(10, plan, vp, 140, 78)
	if !okL || math.Abs(float64(lx-5)) > 1e-3 || math.Abs(float64(ly-4)) > 1e-3 {
		t.Fatalf("WorldToLocal = (%v,%v,%v), want (5,4,true)", lx, ly, okL)
	}

	// No-op UpdateRegion does NOT re-dirty index.
	if !idx.UpdateRegion(reg) {
		t.Fatal("expected UpdateRegion(10) true")
	}
	if idx.dirty {
		t.Fatal("expected identical UpdateRegion to keep idx.dirty=false")
	}

	// SetOrder updates order without resetting other fields and dirties only when changed.
	if !idx.SetOrder(10, 77) || !idx.dirty {
		t.Fatal("expected SetOrder to mark dirty when order changed")
	}
	idx.Prepare(plan, vp)
	if !idx.SetOrder(10, 77) || idx.dirty {
		t.Fatal("expected identical SetOrder to stay clean")
	}

	// Router PushModal updates existing ID in place without reordering top modal or clearing capture.
	rt := NewRouter()
	rt.PushModal(ModalScope{ID: 1, Layer: layer2D, DismissOnOut: false}, nil, nil)
	rt.PushModal(ModalScope{ID: 2, Layer: layerTop, DismissOnOut: false}, nil, nil)
	rt.SetCapture(10)
	rt.PushModal(ModalScope{ID: 1, Layer: layer2D, DismissOnOut: true}, nil, nil)
	top, okTop := rt.ActiveModal()
	if !okTop || top.ID != 2 {
		t.Fatalf("PushModal update reordered top modal: top=%+v ok=%v", top, okTop)
	}
	if rt.Captured() != 10 {
		t.Fatalf("PushModal in-place update cleared capture: got %d", rt.Captured())
	}
	if filtered := rt.FilterHits([]Region{{NodeID: 10, Layer: layer2D}, {NodeID: 20, Layer: layerTop}}, plan); len(filtered) != 1 || filtered[0].NodeID != 20 {
		t.Fatalf("FilterHits mismatch: %+v", filtered)
	}
}

func TestHitIndexPlanTransitionToNilAndRouterNilAndFocusClear(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	translatedLayer, ok := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.TranslateTransform(100, 100),
	})
	if !ok {
		t.Fatal("alloc translatedLayer failed")
	}
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	idx := NewIndex()
	idx.Add(Region{
		NodeID: 1,
		Layer:  translatedLayer,
		Bounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50},
		Flags:  FlagHoverable | FlagOpaque,
	})

	// With plan, translatedLayer maps (0..50, 0..50) -> world (100..150, 100..150).
	if r, hitOK := idx.HitTest(plan, vp, 120, 120); !hitOK || r.NodeID != 1 {
		t.Fatalf("expected hit with plan at (120,120), got %+v ok=%v", r, hitOK)
	}
	// Transitioning to plan == nil must invalidate cached preparedLayers and fall back to identity.
	if _, hitOK := idx.HitTest(nil, vp, 120, 120); hitOK {
		t.Fatal("expected miss at (120,120) after transitioning to nil plan")
	}
	if r, hitOK := idx.HitTest(nil, vp, 20, 20); !hitOK || r.NodeID != 1 {
		t.Fatalf("expected identity hit at (20,20) with nil plan, got %+v ok=%v", r, hitOK)
	}
	// Transitioning back from nil -> plan must re-apply translatedLayer.
	if r, hitOK := idx.HitTest(plan, vp, 120, 120); !hitOK || r.NodeID != 1 {
		t.Fatalf("expected hit after transitioning nil -> plan, got %+v ok=%v", r, hitOK)
	}

	// Nil *Router getters are safe.
	var nilRouter *Router
	if nilRouter.Pressed() != 0 || nilRouter.Captured() != 0 || nilRouter.Focused() != 0 || nilRouter.Cursor() != input.CursorDefault {
		t.Fatal("expected zero values from nil Router getters")
	}

	// SetFocus(0, staleLook, ...) must still clear LookFocused on the previously focused look.
	tbl := binding.NewTable()
	mot := motion.NewManager()
	look := tbl.AddLook(binding.DefaultLookSpec)
	rt := NewRouter()
	if !rt.SetFocus(7, look, tbl, mot) || tbl.LookFlagsOf(look)&binding.LookFocused == 0 {
		t.Fatal("expected LookFocused set on focus")
	}
	if !rt.SetFocus(0, look, tbl, mot) || rt.Focused() != 0 || tbl.LookFlagsOf(look)&binding.LookFocused != 0 {
		t.Fatalf("expected SetFocus(0, look) to clear LookFocused, flags=%v focused=%d", tbl.LookFlagsOf(look), rt.Focused())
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

func TestHitSpatialGridParityWithLinear(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	smallLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		ZOrder:    1,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	scrollLayer1, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ZOrder:     2,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: geom.RectF{X: 20, Y: 20, W: 760, H: 560},
	})
	scrollLayer2, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
		ZOrder:     3,
		Opacity:    1,
		Transform:  scene.TranslateTransform(40, 30),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 500, H: 400},
		ClipRadii:  [4]float32{24, 24, 24, 24},
	})
	overlayLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		ZOrder:    4,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})

	compiled := sc.Compile(image.Rect(0, 0, 800, 600), 1, 1)
	plan := *compiled
	plan.Layers = append([]scene.LayerGPU(nil), compiled.Layers...)
	vp := geom.RectF{X: 0, Y: 0, W: 800, H: 600}

	idxGrid := NewIndex()
	idxLin := NewIndex()
	addBoth := func(r Region) {
		idxGrid.Add(r)
		idxLin.Add(r)
	}

	rng := rand.New(rand.NewPCG(42, 99))
	// Small layer (< 128).
	for i := range 20 {
		addBoth(Region{
			NodeID: uint64(100 + i),
			Layer:  smallLayer,
			Bounds: geom.RectF{X: float64(i * 35), Y: float64((i % 4) * 120), W: 60, H: 90},
			Flags:  FlagHoverable | FlagScrollable,
			ZOrder: int32(i % 5),
		})
	}
	// Large layer 1 (>= 128) with mixed FlagOpaque, FlagExplicitZ, FlagPassThrough, Radii, HitSlop, CustomHit, and oversize region.
	addBoth(Region{
		NodeID: 5000,
		Layer:  scrollLayer1,
		Bounds: geom.RectF{X: 0, Y: 0, W: 2400, H: 3000},
		Flags:  FlagHoverable | FlagScrollable,
		ZOrder: -10,
	})
	for i := range 320 {
		x := float64(rng.IntN(2000))
		y := float64(rng.IntN(2600))
		w := float64(20 + rng.IntN(140))
		h := float64(16 + rng.IntN(80))
		flags := FlagHoverable | FlagPressable
		if i%3 == 0 {
			flags |= FlagOpaque
		}
		if i%13 == 0 {
			flags |= FlagPassThrough
		}
		if i%17 == 0 {
			flags |= FlagExplicitZ
		}
		var radii [4]float32
		if i%7 == 0 {
			radii = [4]float32{6, 6, 6, 6}
		}
		var slop [4]float32
		if i%9 == 0 {
			slop = [4]float32{3, 3, 3, 3}
		}
		var custom func(float32, float32) bool
		if i%19 == 0 {
			custom = func(lx, ly float32) bool { return int(lx+ly)%2 == 0 }
		}
		addBoth(Region{
			NodeID:    uint64(1000 + i),
			Layer:     scrollLayer1,
			Bounds:    geom.RectF{X: x, Y: y, W: w, H: h},
			HitSlop:   slop,
			Radii:     radii,
			Flags:     flags,
			ZOrder:    int32(rng.IntN(40) - 10),
			CustomHit: custom,
		})
	}
	// Large layer 2 (>= 128) overlapping layer 1 with ExplicitZ regions.
	for i := range 180 {
		x := float64(rng.IntN(800))
		y := float64(rng.IntN(900))
		flags := FlagHoverable
		if i%4 == 0 {
			flags |= FlagOpaque
		}
		if i%11 == 0 {
			flags |= FlagExplicitZ
		}
		addBoth(Region{
			NodeID: uint64(3000 + i),
			Layer:  scrollLayer2,
			Bounds: geom.RectF{X: x, Y: y, W: 70, H: 40},
			Flags:  flags,
			ZOrder: int32(rng.IntN(30)),
		})
	}
	// Small overlay layer + out-of-range fallback layer.
	addBoth(Region{
		NodeID: 9001,
		Layer:  overlayLayer,
		Bounds: geom.RectF{X: 300, Y: 200, W: 120, H: 80},
		Flags:  FlagHoverable | FlagOpaque,
		ZOrder: 5,
	})
	addBoth(Region{
		NodeID: 9002,
		Layer:  scene.LayerID(99),
		Bounds: geom.RectF{X: 100, Y: 100, W: 80, H: 80},
		Flags:  FlagHoverable,
	})

	idxGrid.Prepare(&plan, vp)
	idxLin.Prepare(&plan, vp)
	// Force idxLin to stay on the linear scan path while sharing exact same prepared order/AABBs.
	idxLin.ensureGridMeta(len(plan.Layers))
	idxLin.hasAnyGrid = false

	// Run initial query so idxGrid lazily builds grids for scrollLayer1 and scrollLayer2.
	_, _ = idxGrid.HitTest(&plan, vp, 250, 250)
	if !idxGrid.layerGridActive[scrollLayer1] || !idxGrid.layerGridActive[scrollLayer2] {
		t.Fatal("expected spatial grids active for >= 128 region layers")
	}
	if !idxGrid.layerGrids[scrollLayer1].built || !idxGrid.layerGrids[scrollLayer2].built {
		t.Fatal("expected grids to be built lazily on query")
	}

	var gridAll, linAll, gridScroll, linScroll []Region
	scrollOffsets := [][2]float32{{0, 0}, {0, -240}, {-150, -600}, {-400, -1200}}
	for step, off := range scrollOffsets {
		if step > 0 {
			plan.Layers[scrollLayer1].Transform = scene.TranslateTransform(off[0], off[1])
			plan.Layers[scrollLayer2].Transform = scene.TranslateTransform(40+off[0]*0.5, 30+off[1]*0.5)
			plan.LayersVersion++

			// Clear built flags? NO — verify Prepare does NOT invalidate built grids on transform-only update!
			idxGrid.Prepare(&plan, vp)
			idxLin.Prepare(&plan, vp)
			if !idxGrid.gridMetaValid || !idxGrid.layerGrids[scrollLayer1].built || !idxGrid.layerGrids[scrollLayer2].built {
				t.Fatalf("step %d: transform-only Prepare invalidated spatial grids", step)
			}
		}

		for q := range 120 {
			px := float32(rng.IntN(820) - 10)
			py := float32(rng.IntN(620) - 10)

			gTop, gOK := idxGrid.HitTest(&plan, vp, px, py)
			lTop, lOK := idxLin.HitTest(&plan, vp, px, py)
			if gOK != lOK {
				t.Fatalf("step=%d q=%d (%.1f,%.1f): HitTest ok mismatch: grid=%v lin=%v", step, q, px, py, gOK, lOK)
			}
			if gOK {
				assertRegionsMatchParity(t, "HitTest", []Region{gTop}, []Region{lTop})
			}

			gridAll = idxGrid.HitTestAll(gridAll[:0], &plan, vp, px, py)
			linAll = idxLin.HitTestAll(linAll[:0], &plan, vp, px, py)
			assertRegionsMatchParity(t, "HitTestAll", gridAll, linAll)

			gridScroll = idxGrid.HitTestScroll(gridScroll[:0], &plan, vp, px, py)
			linScroll = idxLin.HitTestScroll(linScroll[:0], &plan, vp, px, py)
			assertRegionsMatchParity(t, "HitTestScroll", gridScroll, linScroll)
		}
	}
}

func TestRouterClickDragSlopAndOverlaySemantics(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	idx := NewIndex()
	// 1. Plain FlagPressable button (non-draggable): 10..110 x 10..40
	idx.Add(Region{NodeID: 10, Bounds: geom.RectF{X: 10, Y: 10, W: 100, H: 30}, Flags: FlagHoverable | FlagPressable | FlagOpaque})
	// 2. Draggable + Pressable node: 10..110 x 60..90
	idx.Add(Region{NodeID: 20, Bounds: geom.RectF{X: 10, Y: 60, W: 100, H: 30}, Flags: FlagHoverable | FlagPressable | FlagDraggable | FlagOpaque})
	// 3. Button with a non-opaque overlay above it: 10..110 x 110..140
	idx.Add(Region{NodeID: 30, Bounds: geom.RectF{X: 10, Y: 110, W: 100, H: 30}, Flags: FlagHoverable | FlagPressable | FlagOpaque, ZOrder: 1})
	idx.Add(Region{NodeID: 31, Bounds: geom.RectF{X: 10, Y: 110, W: 100, H: 30}, Flags: FlagHoverable, ZOrder: 2})
	idx.Prepare(plan, vp)

	r := NewRouter()

	// Mouse PointerDown -> PointerMove >= TouchSlop inside non-draggable FlagPressable button -> PointerUp inside -> click!
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, Pointer: input.PointerMouse, X: 20, Y: 25}, idx, plan, vp, nil, nil)
	res := r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, Buttons: 1, Pointer: input.PointerMouse, X: 95, Y: 25}, idx, plan, vp, nil, nil)
	if !res.DragExceeded {
		t.Fatal("expected DragExceeded=true after mouse movement >= TouchSlop")
	}
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, Pointer: input.PointerMouse, X: 95, Y: 25}, idx, plan, vp, nil, nil)
	if res.ClickedNode != 10 {
		t.Fatalf("mouse slide inside non-draggable button: ClickedNode=%d, want 10", res.ClickedNode)
	}

	// Mouse PointerDown -> move outside bounds -> move back inside -> PointerUp inside -> click!
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, Pointer: input.PointerMouse, X: 20, Y: 25}, idx, plan, vp, nil, nil)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, Buttons: 1, Pointer: input.PointerMouse, X: 250, Y: 250}, idx, plan, vp, nil, nil)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, Buttons: 1, Pointer: input.PointerMouse, X: 35, Y: 25}, idx, plan, vp, nil, nil)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, Pointer: input.PointerMouse, X: 35, Y: 25}, idx, plan, vp, nil, nil)
	if res.ClickedNode != 10 {
		t.Fatalf("mouse drag-out-and-back on non-draggable button: ClickedNode=%d, want 10", res.ClickedNode)
	}

	// Mouse PointerDown -> move outside bounds -> PointerUp outside bounds -> no click!
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, Pointer: input.PointerMouse, X: 20, Y: 25}, idx, plan, vp, nil, nil)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, Buttons: 1, Pointer: input.PointerMouse, X: 250, Y: 250}, idx, plan, vp, nil, nil)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, Pointer: input.PointerMouse, X: 250, Y: 250}, idx, plan, vp, nil, nil)
	if res.ClickedNode != 0 {
		t.Fatalf("release outside bounds: ClickedNode=%d, want 0", res.ClickedNode)
	}

	// Touch PointerDown -> PointerMove >= TouchSlop inside button -> PointerUp inside -> no click!
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, Pointer: input.PointerTouch, X: 20, Y: 25}, idx, plan, vp, nil, nil)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, Buttons: 1, Pointer: input.PointerTouch, X: 50, Y: 25}, idx, plan, vp, nil, nil)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, Pointer: input.PointerTouch, X: 50, Y: 25}, idx, plan, vp, nil, nil)
	if res.ClickedNode != 0 {
		t.Fatalf("touch slide >= TouchSlop inside button: ClickedNode=%d, want 0", res.ClickedNode)
	}

	// Draggable node moved >= TouchSlop inside itself -> no click!
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, Pointer: input.PointerMouse, X: 20, Y: 75}, idx, plan, vp, nil, nil)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, Buttons: 1, Pointer: input.PointerMouse, X: 50, Y: 75}, idx, plan, vp, nil, nil)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, Pointer: input.PointerMouse, X: 50, Y: 75}, idx, plan, vp, nil, nil)
	if res.ClickedNode != 0 {
		t.Fatalf("draggable moved >= TouchSlop inside node: ClickedNode=%d, want 0", res.ClickedNode)
	}

	// Non-opaque overlay over FlagPressable button: PointerDown on button -> PointerUp hits [overlay, button] -> click!
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, X: 20, Y: 125}, idx, plan, vp, nil, nil)
	// Replace node 30 press manually to simulate press down reaching button before overlay appeared, or verify non-opaque overlay above pressable.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, X: 20, Y: 125}, idx, plan, vp, nil, nil)
	// Force pressedNode = 30 via an index without overlay, then add overlay before PointerUp.
	idxOv := NewIndex()
	idxOv.Add(Region{NodeID: 30, Bounds: geom.RectF{X: 10, Y: 110, W: 100, H: 30}, Flags: FlagHoverable | FlagPressable | FlagOpaque, ZOrder: 1})
	idxOv.Prepare(plan, vp)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, X: 20, Y: 125}, idxOv, plan, vp, nil, nil)
	idxOv.Add(Region{NodeID: 31, Bounds: geom.RectF{X: 10, Y: 110, W: 100, H: 30}, Flags: FlagHoverable, ZOrder: 2})
	idxOv.Prepare(plan, vp)
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerUp, Button: 0, X: 20, Y: 125}, idxOv, plan, vp, nil, nil)
	if res.ClickedNode != 30 {
		t.Fatalf("release under non-opaque overlay: ClickedNode=%d, want 30", res.ClickedNode)
	}

	// Stale press/capture is cleared when a new primary PointerDown hits empty space.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, X: 20, Y: 25}, idx, plan, vp, nil, nil)
	if r.Pressed() != 10 || r.Captured() != 10 {
		t.Fatalf("expected pressed=10 captured=10, got pressed=%d captured=%d", r.Pressed(), r.Captured())
	}
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerDown, Button: 0, Buttons: 1, X: 350, Y: 350}, idx, plan, vp, nil, nil)
	if r.Pressed() != 0 || r.Captured() != 0 {
		t.Fatalf("expected stale press/capture cleared on empty PointerDown, got pressed=%d captured=%d", r.Pressed(), r.Captured())
	}
}

func TestRouterScrollHandlerFlagAndMomentumNodeLock(t *testing.T) {
	sc := scene.NewScene(nil)
	plan := sc.Compile(image.Rect(0, 0, 400, 400), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 400}

	mot := motion.NewManager()
	scrollA := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 200}, 0)
	scrollB := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 200}, 0)

	idx := NewIndex()
	// 1. Scroll container WITH non-scroll pointer handlers (HasHandler=true) but NO FlagScrollHandler stays in L1.
	idx.Add(Region{
		NodeID:     10,
		Bounds:     geom.RectF{X: 0, Y: 0, W: 200, H: 400},
		ScrollY:    scrollA,
		Flags:      FlagScrollable | FlagHoverable | FlagPressable,
		HasHandler: true,
	})
	// 2. Scroll container WITH FlagScrollHandler routes to L2.
	idx.Add(Region{
		NodeID:     20,
		Bounds:     geom.RectF{X: 200, Y: 0, W: 200, H: 400},
		ScrollY:    scrollB,
		Flags:      FlagScrollable | FlagScrollHandler,
		HasHandler: true,
	})
	idx.Prepare(plan, vp)

	r := NewRouter()
	allocs := testing.AllocsPerRun(50, func() {
		res := r.HandleEvent(input.SurfaceEvent{
			Kind:        input.PointerScroll,
			X:           80,
			Y:           100,
			DY:          5,
			Precise:     true,
			ScrollPhase: input.ScrollPhaseChanged,
			Timestamp:   16 * time.Millisecond,
		}, idx, plan, vp, nil, mot)
		if !res.ScrollHandled || res.NeedsL2 || res.ScrollTarget != 10 {
			t.Fatalf("expected L1 scroll handling on FlagScrollable without FlagScrollHandler, got %+v", res)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on L1 scroll with HasHandler=true, got %v", allocs)
	}

	// FlagScrollHandler region (NodeID 20) wakes L2.
	resH := r.HandleEvent(input.SurfaceEvent{
		Kind:        input.PointerScroll,
		X:           280,
		Y:           100,
		DY:          10,
		Precise:     true,
		ScrollPhase: input.ScrollPhaseBegan,
	}, idx, plan, vp, nil, mot)
	if !resH.NeedsL2 || resH.ScrollHandled || resH.ScrollTarget != 20 {
		t.Fatalf("expected FlagScrollHandler node 20 to wake L2, got %+v", resH)
	}
	// Release node 20 lock cleanly.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 280, Y: 100, ScrollPhase: input.ScrollPhaseCancelled, Precise: true}, idx, plan, vp, nil, mot)

	// Finger gesture on NodeID 10 ends -> OS Momentum=true continuation stays locked to 10 even if cursor sits over NodeID 20.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 80, Y: 100, DY: 20, Precise: true, ScrollPhase: input.ScrollPhaseBegan}, idx, plan, vp, nil, mot)
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 80, Y: 100, DY: 0, Precise: true, ScrollPhase: input.ScrollPhaseEnded}, idx, plan, vp, nil, mot)
	resMom := r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 280, Y: 100, DY: 12, Precise: true, Momentum: true, ScrollPhase: input.ScrollPhaseChanged}, idx, plan, vp, nil, mot)
	if !resMom.ScrollHandled || resMom.ScrollTarget != 10 {
		t.Fatalf("expected OS momentum to stay locked to node 10, got %+v", resMom)
	}
	// Ending momentum clears lock.
	r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 280, Y: 100, ScrollPhase: input.ScrollPhaseEnded, Precise: true, Momentum: true}, idx, plan, vp, nil, mot)
	resNext := r.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 280, Y: 100, DY: 10, Precise: true, ScrollPhase: input.ScrollPhaseBegan}, idx, plan, vp, nil, mot)
	if resNext.ScrollTarget != 20 {
		t.Fatalf("expected lock released after momentum end, hitting node 20, got %+v", resNext)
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

func TestRouterLookChangedOnlyWhenLookIDMutated(t *testing.T) {
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := binding.NewTable()
	look := tbl.AddLook(binding.DefaultLookSpec)
	plan := sc.Compile(image.Rect(0, 0, 300, 200), 1, 0)
	vp := geom.RectF{X: 0, Y: 0, W: 300, H: 200}

	idx := NewIndex()
	// Region 1: Look == 0, DragWindow background without Look bindings.
	idx.Add(Region{
		NodeID: 1,
		Look:   0,
		Bounds: geom.RectF{X: 0, Y: 0, W: 300, H: 200},
		Flags:  FlagDragWindow,
	})
	// Region 2: non-zero LookID.
	idx.Add(Region{
		NodeID: 2,
		Look:   look,
		Bounds: geom.RectF{X: 40, Y: 40, W: 80, H: 40},
		Flags:  FlagHoverable | FlagPressable | FlagFocusable,
	})
	idx.Prepare(plan, vp)

	r := NewRouter()
	// Entering region 1 (Look == 0): HoverChanged is true, LookChanged must be false.
	res := r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 10, Y: 10}, idx, plan, vp, tbl, mot)
	if !res.HoverChanged || res.LookChanged {
		t.Fatalf("enter Look==0 region: HoverChanged=%v LookChanged=%v, want (true, false)", res.HoverChanged, res.LookChanged)
	}
	// Moving within region 1: both false.
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20}, idx, plan, vp, tbl, mot)
	if res.HoverChanged || res.LookChanged {
		t.Fatalf("move within Look==0 region: HoverChanged=%v LookChanged=%v, want (false, false)", res.HoverChanged, res.LookChanged)
	}
	// Leaving surface from region 1: LookChanged must remain false.
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerLeave}, idx, plan, vp, tbl, mot)
	if !res.HoverChanged || res.LookChanged {
		t.Fatalf("leave Look==0 region: HoverChanged=%v LookChanged=%v, want (true, false)", res.HoverChanged, res.LookChanged)
	}
	// Entering region 2 (non-zero LookID): LookChanged must be true.
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 60, Y: 55}, idx, plan, vp, tbl, mot)
	if !res.HoverChanged || !res.LookChanged {
		t.Fatalf("enter Look!=0 region: HoverChanged=%v LookChanged=%v, want (true, true)", res.HoverChanged, res.LookChanged)
	}
	// Moving back onto region 1 (exiting region 2's LookID): LookChanged must be true.
	res = r.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 10, Y: 10}, idx, plan, vp, tbl, mot)
	if !res.HoverChanged || !res.LookChanged {
		t.Fatalf("exit Look!=0 region: HoverChanged=%v LookChanged=%v, want (true, true)", res.HoverChanged, res.LookChanged)
	}
}
