package hit

import (
	"math"
	"reflect"
	"testing"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/os/input"
)

func assertZeroPointers(t *testing.T, typ reflect.Type) {
	t.Helper()
	switch typ.Kind() {
	case reflect.Ptr, reflect.UnsafePointer, reflect.Func, reflect.Slice, reflect.Map, reflect.Chan, reflect.Interface, reflect.String:
		t.Fatalf("hitRegionCore contains Go pointer/reference type %v (%v)", typ, typ.Kind())
	case reflect.Array:
		assertZeroPointers(t, typ.Elem())
	case reflect.Struct:
		for i := range typ.NumField() {
			assertZeroPointers(t, typ.Field(i).Type)
		}
	}
}

func TestHitRegionCoreZeroPointers(t *testing.T) {
	assertZeroPointers(t, reflect.TypeFor[hitRegionCore]())
}

func TestIndexOrderingLookupWorldToLocalAndCustomHit(t *testing.T) {
	idx := NewIndex()
	vp := geom.RectF{X: 0, Y: 0, W: 800, H: 600}
	xforms := []scene.TransformGPU{
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 20, 10}, 1, false),
	}
	idx.Load([]Region{
		{NodeID: 1, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100}, Flags: FlagHoverable, ZOrder: 10, Order: 1},
		{NodeID: 2, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100}, Flags: FlagHoverable | FlagExplicitZ, ZOrder: 1, Order: 2},
		{NodeID: 3, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100}, Flags: FlagPassThrough | FlagOpaque | FlagExplicitZ, ZOrder: 99, Order: 3},
		{
			NodeID: 4, Gen: 2, ClipIdx: -1, Bounds: geom.RectF{X: 10, Y: 10, W: 40, H: 40},
			HitSlop: [4]float32{5, 5, 5, 5}, Radii: [4]float32{8, 8, 8, 8},
			Flags: FlagHoverable | FlagOpaque, ZOrder: 2, Order: 4,
			CustomHit: func(lx, ly float32) bool { return lx >= 15 && ly >= 15 },
		},
	})
	if idx.Len() != 4 || len(idx.Regions()) != 4 {
		t.Fatalf("unexpected len: %d", idx.Len())
	}
	if _, ok := idx.Lookup(1, 999); ok {
		t.Fatal("stale gen should fail lookup")
	}
	if r, ok := idx.Lookup(4, 2); !ok || r.CustomHit == nil {
		t.Fatal("expected custom hit func on Lookup")
	}
	// World (40, 30) unprojects to local (20, 20) for XFIdx 0 translate(20,10).
	lx, ly, ok := idx.WorldToLocal(4, 40, 30, xforms)
	if !ok || math.Abs(lx-10) > 1e-3 || math.Abs(ly-10) > 1e-3 {
		t.Fatalf("WorldToLocal got (%v, %v, %v)", lx, ly, ok)
	}
	// CustomHit rejects (12, 12) in XF local space even though inside HitSlop bounds; falls through to Node 2 (ExplicitZ) then Node 1.
	hits := idx.HitTest(32, 22, xforms, nil, vp, nil)
	if len(hits) != 2 || hits[0].NodeID != 2 || hits[1].NodeID != 1 {
		t.Fatalf("expected [2, 1] skipping passThrough(3) and rejected customHit(4), got %+v", hits)
	}
	// TopHit at (40, 30) hits Node 4 (FlagOpaque, ExplicitZ=0? Wait: Node 2 has FlagExplicitZ so Node 2 sorts frontmost!).
	// Wait: FlagExplicitZ sorts AFTER non-ExplicitZ in ascending order, so Node 2 (ExplicitZ) is at higher index = frontmost!
	top, ok := idx.TopHit(40, 30, xforms, nil, vp)
	if !ok || top.NodeID != 2 {
		t.Fatalf("expected ExplicitZ Node 2 frontmost, got %+v (ok=%v)", top, ok)
	}
	// Viewport bounds reject outside hits.
	if _, ok := idx.TopHit(900, 30, xforms, nil, vp); ok {
		t.Fatal("hit outside viewport should return false")
	}
	idx.Reset()
	if idx.Len() != 0 || idx.Regions() != nil {
		t.Fatal("expected empty after Reset")
	}
}

func TestTransform3DPerspectiveAndBackfaceCull(t *testing.T) {
	idx := NewIndex()
	vp := geom.RectF{X: 0, Y: 0, W: 800, H: 600}
	// Front-facing 3D card: translate to (200, 150) + subtle Y tilt + perspective.
	frontM := scene.MulMat4(
		scene.Translate3DMat4(200, 150, 0),
		scene.MulMat4(scene.PerspectiveMat4(800), scene.RotateYMat4(0.3)),
	)
	// Back-facing 3D card: rotated 180deg around Y.
	backM := scene.MulMat4(
		scene.Translate3DMat4(200, 150, 0),
		scene.MulMat4(scene.PerspectiveMat4(800), scene.RotateYMat4(math.Pi)),
	)
	xforms := []scene.TransformGPU{
		scene.TransformGPUFromMat4(frontM, 1, true),
		scene.TransformGPUFromMat4(backM, 1, true),
	}
	if xforms[0].FrontFacing == 0 || xforms[1].FrontFacing != 0 {
		t.Fatalf("unexpected FrontFacing flags: front=%d back=%d", xforms[0].FrontFacing, xforms[1].FrontFacing)
	}
	idx.Load([]Region{
		{NodeID: 10, Gen: 1, XFIdx: 0, ClipIdx: -1, Bounds: geom.RectF{X: -40, Y: -40, W: 80, H: 80}, Flags: FlagHoverable},
		{NodeID: 11, Gen: 1, XFIdx: 1, ClipIdx: -1, Bounds: geom.RectF{X: -40, Y: -40, W: 80, H: 80}, Flags: FlagHoverable},
	})
	top, ok := idx.TopHit(200, 150, xforms, nil, vp)
	if !ok || top.NodeID != 10 {
		t.Fatalf("expected front-facing Node 10, got %+v (ok=%v)", top, ok)
	}
	// Back-facing card should never hit even alone.
	idx.Load([]Region{
		{NodeID: 11, Gen: 1, XFIdx: 1, ClipIdx: -1, Bounds: geom.RectF{X: -40, Y: -40, W: 80, H: 80}, Flags: FlagHoverable},
	})
	if _, ok := idx.TopHit(200, 150, xforms, nil, vp); ok {
		t.Fatal("back-facing card should be culled")
	}
}

func TestNestedClipChainShapes(t *testing.T) {
	idx := NewIndex()
	vp := geom.RectF{X: 0, Y: 0, W: 500, H: 500}
	xforms := []scene.TransformGPU{
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, 1, false),
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 10, 10}, 1, false),
	}
	// Clip 0: uniform squircle [0, 0, 100, 100], radius 30 in XF 0.
	// Clip 1 (parent 0): bevel [10, 10, 80, 80], radius 25 in XF 1 (world [20, 20, 80, 80]).
	clips := []scene.ClipNode{
		{Rect: [4]float32{0, 0, 100, 100}, Radii: [4]float32{30, 0, 0, 0}, ParentIdx: -1, XFIdx: 0, Flags: uint32(scene.ClipFlagUniform | scene.ClipFlagSquircle)},
		{Rect: [4]float32{10, 10, 80, 80}, Radii: [4]float32{25, 25, 25, 25}, ParentIdx: 0, XFIdx: 1, Flags: uint32(scene.ClipFlagBevel)},
	}
	idx.Load([]Region{
		{NodeID: 1, Gen: 1, XFIdx: 0, ClipIdx: 1, Bounds: geom.RectF{X: 0, Y: 0, W: 150, H: 150}, Flags: FlagHoverable},
	})
	if _, ok := idx.TopHit(60, 60, xforms, clips, vp); !ok {
		t.Fatal("center (60, 60) should be inside both clips")
	}
	// Corner of bevel clip: world (22, 22) -> Clip 1 local (12, 12), which is (2, 2) from top-left of [10,10,80,80] (outside bevel corner r=25).
	if _, ok := idx.TopHit(22, 22, xforms, clips, vp); ok {
		t.Fatal("(22, 22) should be clipped by bevel corner")
	}
	// Outside outer squircle clip corner at (2, 2): rejected by parent Clip 0.
	if _, ok := idx.TopHit(2, 2, xforms, clips, vp); ok {
		t.Fatal("(2, 2) should be clipped by parent squircle")
	}
	// Test pure squircle vs rounded corner edge: for uniform r=40 on [0,0,100,100],
	// at offset qx=28, qy=28 from inner corner (world (12, 12)):
	// circle: (28/40)^2 + (28/40)^2 = 0.98 <= 1 (inside circle),
	// squircle: (28/40)^4 + (28/40)^4 = 0.4802 <= 1 (inside squircle).
	// Wait: at qx=36, qy=36 (world (4, 4)): circle=1.62 > 1 (outside), squircle=2*(0.9)^4=1.31 > 1 (outside).
	// At qx=33, qy=33 (world (7, 7)): circle=2*(0.825)^2=1.36 > 1 (outside circle), squircle=2*(0.825)^4=0.926 <= 1 (INSIDE squircle!).
	sqClip := []scene.ClipNode{
		{Rect: [4]float32{0, 0, 100, 100}, Radii: [4]float32{40, 0, 0, 0}, ParentIdx: -1, XFIdx: 0, Flags: uint32(scene.ClipFlagUniform | scene.ClipFlagSquircle)},
	}
	idx.Load([]Region{
		{NodeID: 2, Gen: 1, XFIdx: 0, ClipIdx: 0, Bounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100}, Flags: FlagHoverable},
	})
	if _, ok := idx.TopHit(7, 7, xforms, sqClip, vp); !ok {
		t.Fatal("(7, 7) should be inside squircle r=40 corner")
	}
	if _, ok := idx.TopHit(4, 4, xforms, sqClip, vp); ok {
		t.Fatal("(4, 4) should be outside squircle r=40 corner")
	}
}

func TestSpatialGridParityAndZeroRebuildOnPan(t *testing.T) {
	idx := NewIndex()
	vp := geom.RectF{X: 0, Y: 0, W: 4000, H: 4000}
	regions := make([]Region, 0, 600)
	for i := range 600 {
		x, y := float64((i%30)*40), float64((i/30)*40)
		regions = append(regions, Region{
			NodeID: uint64(i + 1), Gen: 1, XFIdx: uint16(i % 2), ClipIdx: -1,
			Bounds: geom.RectF{X: x, Y: y, W: 30, H: 30}, Flags: FlagHoverable, ZOrder: int32(i),
		})
	}
	// Also add one large unbounded region spanning many cells.
	regions = append(regions, Region{
		NodeID: 9999, Gen: 1, XFIdx: 0, ClipIdx: -1,
		Bounds: geom.RectF{X: 0, Y: 0, W: 1200, H: 800}, Flags: FlagHoverable, ZOrder: 9999,
	})
	idx.Load(regions)

	xforms := []scene.TransformGPU{
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 100, 50}, 1, false),
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 110, 50}, 1, false),
	}
	// Probe triggers lazy build of both XF grids.
	hits := idx.HitTest(115, 65, xforms, nil, vp, nil)
	if len(hits) == 0 || hits[0].NodeID != 9999 {
		t.Fatalf("expected unbounded Node 9999 first, got %+v", hits)
	}
	if len(idx.xfGrids) != 2 || !idx.xfGrids[0].built || !idx.xfGrids[1].built {
		t.Fatalf("expected both grids built lazily, got %+v", idx.xfGrids)
	}
	nodes0Ptr := &idx.xfGrids[0].nodes[0]

	// Pan both transforms without calling idx.Load: grid MUST NOT rebuild.
	xforms[0] = scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, -400, -200}, 1, false)
	xforms[1] = scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, -390, -200}, 1, false)
	hits = idx.HitTest(25, 25, xforms, nil, vp, hits[:0])
	if len(hits) == 0 || &idx.xfGrids[0].nodes[0] != nodes0Ptr {
		t.Fatal("spatial grid rebuilt during pan!")
	}
	// Verify parity against brute-force scan across all non-culled regions.
	var want []uint64
	for i := len(idx.regions) - 1; i >= 0; i-- {
		r := idx.regionAt(i)
		lx, ly, ok := unprojectXF(xforms, int(r.XFIdx), 25, 25)
		if ok && r.Bounds.Contains(float64(lx), float64(ly)) {
			want = append(want, r.NodeID)
		}
	}
	if len(hits) != len(want) {
		t.Fatalf("grid/linear count mismatch: got %d want %d", len(hits), len(want))
	}
	for i := range hits {
		if hits[i].NodeID != want[i] {
			t.Fatalf("order mismatch at %d: got %d want %d", i, hits[i].NodeID, want[i])
		}
	}
}

func TestRouterModalDragSlopCursorHoverABAAndScroll(t *testing.T) {
	vp := geom.RectF{X: 0, Y: 0, W: 800, H: 600}
	idx := NewIndex()
	router := NewRouter()

	loadBase := func(btnGen uint32) {
		idx.Load([]Region{
			{NodeID: 1, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600}, Flags: FlagDragWindow, ZOrder: 0},
			{NodeID: 2, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 10, Y: 10, W: 300, H: 300}, Flags: FlagHoverable | FlagScrollable, ZOrder: 1, ScrollChY: 42},
			{NodeID: 3, Gen: btnGen, ClipIdx: -1, Bounds: geom.RectF{X: 20, Y: 20, W: 100, H: 40}, Flags: FlagHoverable | FlagPressable | FlagFocusable | FlagOpaque, Cursor: input.CursorPointer, ZOrder: 2},
			{NodeID: 5, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 140, Y: 20, W: 60, H: 40}, Flags: FlagHoverable, Cursor: input.CursorText, ZOrder: 2},
			{NodeID: 4, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 200, Y: 200, W: 120, H: 120}, Flags: FlagHoverable | FlagDraggable | FlagOpaque, Cursor: input.CursorGrab, ZOrder: 3, HasHandler: true},
		})
	}
	loadBase(1)

	// 1. FlagDragWindow: moving over drag window triggers HoverChanged without waking L2 (!NeedsL2).
	res := router.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: 5, Y: 5}, idx, nil, nil, vp)
	if !res.HoverChanged || res.NeedsL2 || !res.HasHit || res.Hit.NodeID != 1 {
		t.Fatalf("unexpected dragWindow move res: %+v", res)
	}

	// 2. Transient Hover Leasing & ancestor chain: moving onto non-opaque Node 5 over Node 2 yields [5, 2] with !NeedsL2.
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: 150, Y: 30}, idx, nil, nil, vp)
	if !res.HoverChanged || !res.CursorChanged || res.Cursor != input.CursorText || res.NeedsL2 {
		t.Fatalf("expected transient hover with !NeedsL2 & CursorText, got %+v", res)
	}
	chain := router.HoveredChain(nil)
	if len(chain) != 2 || chain[0] != 5 || chain[1] != 2 {
		t.Fatalf("expected hover chain [5, 2], got %v", chain)
	}

	// Moving onto opaque Node 3 (!HasHandler) stops chain at [3] with CursorPointer and !NeedsL2.
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 40}, idx, nil, nil, vp)
	if !res.HoverChanged || !res.CursorChanged || res.Cursor != input.CursorPointer || res.NeedsL2 {
		t.Fatalf("expected hover on Node 3 with !NeedsL2 & CursorPointer, got %+v", res)
	}

	// 3. Scroll through FlagOpaque child (Node 3) still routes to FlagScrollable ancestor (Node 2) with !NeedsL2.
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerScroll, X: 40, Y: 40, DY: -12, ScrollPhase: input.ScrollPhaseBegan}, idx, nil, nil, vp)
	if !res.ScrollHandled || res.NeedsL2 || res.ScrollTarget != 2 || res.ScrollChY != 42 {
		t.Fatalf("expected L1 scroll on Node 2 ch 42, got %+v", res)
	}

	// 4. Press & ABA stale-Gen protection: down at gen=1, reload gen=2, HoverChanged fires on Gen change (!NeedsL2) and up drops ClickedNode!
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 40}, idx, nil, nil, vp)
	if router.Pressed() != 3 || router.PressedGen() != 1 || router.Focused() != 3 || !res.FocusChanged {
		t.Fatalf("unexpected press/focus state: pressed=%d gen=%d focus=%d", router.Pressed(), router.PressedGen(), router.Focused())
	}
	loadBase(2)
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerUp, X: 40, Y: 40}, idx, nil, nil, vp)
	if res.ClickedNode != 0 || !res.HoverChanged || !res.PressChanged || res.NeedsL2 {
		t.Fatalf("stale-gen ABA click should drop and update hover without waking L2, got %+v", res)
	}

	// 5. Drag slop cancels Draggable click after exceeding slop.
	router.SetPolicy(RouterPolicy{DragSlop: 6})
	router.Handle(input.SurfaceEvent{Kind: input.PointerDown, X: 220, Y: 220}, idx, nil, nil, vp)
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: 230, Y: 220}, idx, nil, nil, vp)
	if !res.DragExceeded || res.Hit.NodeID != 4 {
		t.Fatalf("expected DragExceeded on captured Node 4, got %+v", res)
	}
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerUp, X: 230, Y: 220}, idx, nil, nil, vp)
	if !res.DragExceeded || res.ClickedNode != 0 {
		t.Fatalf("draggable click should cancel after DragExceeded, got %+v", res)
	}

	// 6. Modal barrier blocks lower ZOrder and dismisses on outside click.
	if !router.PushModal(ModalScope{ID: 77, MinZOrder: 5, DismissOnOut: true}) {
		t.Fatal("PushModal failed")
	}
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerDown, X: 40, Y: 40}, idx, nil, nil, vp)
	if res.HasHit || res.DismissedModal != 77 || !res.NeedsL2 {
		t.Fatalf("expected modal dismissal for ID 77, got %+v", res)
	}
	if !router.PopModal(77) {
		t.Fatal("PopModal failed")
	}
}

func TestRouterWalksHitStackForPressPreserveFocusAndSecondaryClick(t *testing.T) {
	vp := geom.RectF{X: 0, Y: 0, W: 400, H: 300}
	idx := NewIndex()
	router := NewRouter()

	idx.Load([]Region{
		{NodeID: 10, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 0, Y: 0, W: 400, H: 300}, Flags: FlagFocusable, ZOrder: 0, HasHandler: true},
		{NodeID: 11, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 50, Y: 50, W: 60, H: 30}, Flags: FlagFocusable, ZOrder: 1},
		{NodeID: 12, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 150, Y: 50, W: 120, H: 40}, Flags: FlagHoverable | FlagPressable | FlagPreserveFocus, ZOrder: 2, HasHandler: true},
		{NodeID: 13, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 160, Y: 55, W: 80, H: 24}, Flags: FlagHoverable, ZOrder: 3},
	})

	// Focus Node 11 first.
	res := router.Handle(input.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: 60}, idx, nil, nil, vp)
	if router.Focused() != 11 || !res.FocusChanged {
		t.Fatalf("expected initial focus on 11, got %d (res=%+v)", router.Focused(), res)
	}
	router.Handle(input.SurfaceEvent{Kind: input.PointerUp, X: 60, Y: 60}, idx, nil, nil, vp)

	// Primary press/up on hover-only child Node 13 over pressable+PreserveFocus Node 12 over focusable Node 10:
	// arms Node 12 for Click and preserves existing focus on Node 11.
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerDown, X: 170, Y: 65}, idx, nil, nil, vp)
	if router.Pressed() != 12 {
		t.Fatalf("Pressed() = %d, want ancestor pressable 12", router.Pressed())
	}
	if router.Focused() != 11 || res.FocusChanged {
		t.Fatalf("PreserveFocus ancestor should preserve focus on 11, got %d (FocusChanged=%v)", router.Focused(), res.FocusChanged)
	}
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerUp, X: 170, Y: 65}, idx, nil, nil, vp)
	if res.ClickedNode != 12 {
		t.Fatalf("ClickedNode = %d, want 12", res.ClickedNode)
	}

	// Secondary click (ButtonSecondary) on non-handler child Node 13 over HasHandler ancestor Node 12 must wake L2.
	res = router.Handle(input.SurfaceEvent{Kind: input.PointerDown, X: 170, Y: 65, Button: input.ButtonSecondary}, idx, nil, nil, vp)
	if !res.NeedsL2 || !res.HasHit || res.Hit.NodeID != 13 {
		t.Fatalf("secondary down over handler ancestor = %+v, want NeedsL2=true Hit=13", res)
	}
}

func TestInertExplicitZOnlyRegionCulled(t *testing.T) {
	idx := NewIndex()
	vp := geom.RectF{X: 0, Y: 0, W: 200, H: 200}
	idx.Load([]Region{
		{NodeID: 1, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100}, Flags: FlagPressable, HasHandler: true, Order: 1},
		{NodeID: 2, Gen: 1, ClipIdx: -1, Bounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100}, Flags: FlagExplicitZ, ZOrder: 10, Order: 2},
	})
	hits := idx.HitTest(50, 50, nil, nil, vp, nil)
	if len(hits) != 1 || hits[0].NodeID != 1 {
		t.Fatalf("expected inert FlagExplicitZ-only region to be culled, got %+v", hits)
	}
}
