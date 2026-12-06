package host

import (
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestCanvasInspectorBoxPadFlexGapClipAuditAndHUD(t *testing.T) {
	t.Parallel()
	st := devtools.NewStore(nil)
	rowNode := ui.DevNodeInfo{
		ID:           10,
		Kind:         "Row",
		TestID:       "toolbar",
		Bounds:       geom.RectF{X: 40, Y: 100, W: 300, H: 60},
		Pad:          [4]float32{8, 12, 8, 12},
		Gap:          16,
		FlexDir:      "row",
		Clip:         "rounded",
		LayerID:      2,
		RebuildCount: 3,
		Visible:      true,
	}
	child1 := ui.DevNodeInfo{ID: 11, Parent: 10, Kind: "Box", Bounds: geom.RectF{X: 52, Y: 108, W: 80, H: 44}, Visible: true}
	child2 := ui.DevNodeInfo{ID: 12, Parent: 10, Kind: "Box", Bounds: geom.RectF{X: 148, Y: 108, W: 80, H: 44}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{rowNode, child1, child2}
	st.NodeByID = map[uint64]ui.DevNodeInfo{10: rowNode, 11: child1, 12: child2}
	st.NodeChildren = map[uint64][]uint64{10: {11, 12}}
	st.AuditLayout = ctl.AuditLayoutResult{
		NodeCount: 3,
		Issues: []ctl.LayoutIssue{
			{Kind: "overflow", NodeID: 10, Bounds: ctl.Rect{X: 40, Y: 100, W: 300, H: 60}},
		},
	}

	// 1. Idle & closed -> 0 primitives/nodes emitted.
	tvIdle, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().PassThrough().Body(func() {
			renderCanvasInspector(c, st, nil, 640, 480, false, false)
		})
	}, uitest.TestViewOptions{Width: 640, Height: 480, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView idle: %v", err)
	}
	tvIdle.StepFrame(0)
	idlePlan := tvIdle.Harness.Surface.Scene().Compile(image.Rect(0, 0, 640, 480), 1, 0)
	if len(idlePlan.Primitives) != 0 {
		t.Fatalf("expected 0 primitives when closed & picker off, got %d", len(idlePlan.Primitives))
	}
	tvIdle.Close()

	// 2. Hovered Row with Pad, Gap, Clip, Audit issue -> emits canvas overlays + HUD above element.
	st.HoverNode(10)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().PassThrough().Body(func() {
			renderCanvasInspector(c, st, nil, 640, 480, true, false)
		})
	}, uitest.TestViewOptions{Width: 640, Height: 480, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView active: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	activePlan := tv.Harness.Surface.Scene().Compile(image.Rect(0, 0, 640, 480), 1, 0)
	if len(activePlan.Primitives) < 10 {
		t.Fatalf("expected Box/Pad/Gap/Clip/Audit/HUD primitives, got %d", len(activePlan.Primitives))
	}
	var hudBounds geom.RectF
	var foundCanvas, foundHUD bool
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.TestID == "dev-picker-canvas" {
			foundCanvas = true
		}
		if n.TestID == "dev-inspector-hud" {
			foundHUD = true
			hudBounds = n.Bounds
		}
	}
	if !foundCanvas || !foundHUD {
		t.Fatalf("expected dev-picker-canvas and dev-inspector-hud, got canvas=%v hud=%v", foundCanvas, foundHUD)
	}
	if !(hudBounds.Y+hudBounds.H <= rowNode.Bounds.Y) {
		t.Fatalf("expected HUD positioned cleanly above element (y=100), got %+v", hudBounds)
	}

	// 3. Move inspected element to top edge (Y=2) -> HUD auto-flips BELOW element cleanly inside viewport!
	rowNode.Bounds.Y = 2
	st.NodeByID[10] = rowNode
	tv.View.Surface().MarkScopeDirty(1)
	tv.View.Surface().MarkDirty(input.DirtyAll)
	tv.StepFrame(16 * time.Millisecond)
	for _, n := range tv.View.Dev().TreeSnapshot() {
		if n.TestID == "dev-inspector-hud" {
			hudBounds = n.Bounds
		}
	}
	if !(hudBounds.Y >= rowNode.Bounds.Y+rowNode.Bounds.H) {
		t.Fatalf("expected HUD to auto-flip below top-edge element, got %+v", hudBounds)
	}
}

func TestDrawOrderScrubFilteringAndAtlasStats(t *testing.T) {
	const W, H = 200, 120
	h, _, _ := newTestHostWithWindow(t, Config{
		CtlAddr:        "127.0.0.1:0",
		AppName:        "ScrubTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Scrub", Width: W, Height: H})

	h.onMainSync(func() {
		sc := scene.NewScene(nil)
		sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		lid1, ok := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		if !ok {
			t.Fatal("Layers.Alloc failed")
		}
		sc.AllocChunk(0, 1, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(20, 30, 40, 255)),
		})
		sc.AllocChunk(lid1, 2, []scene.Primitive{
			scene.InlineRectPrimitive(lid1, 20, 20, 60, 60, [4]float32{}, 0, scene.PackRGBA8(220, 50, 50, 255)),
			scene.InlineRectPrimitive(lid1, 100, 20, 60, 60, [4]float32{}, 0, scene.PackRGBA8(50, 210, 90, 255)),
		})
		plan := sc.Compile(image.Rect(0, 0, W, H), 1, 0)
		// Force 2 separate batches across layers 0 and 1.
		h.appPlan = *plan
		h.appPlan.FullDamage = true
		h.hasAppFrame.Store(true)
		h.renderCompositeOnMain()
	})

	// Full frame: red at (40,40), green at (120,40).
	waitForPixel(t, h, 40, 40, [4]byte{220, 50, 50, 255})
	waitForPixel(t, h, 120, 40, [4]byte{50, 210, 90, 255})

	origBatchCount := len(h.appPlan.Batches)
	if origBatchCount < 2 {
		t.Fatalf("expected >= 2 batches in test scene, got %d", origBatchCount)
	}

	// Scrub to maxPrim=2 -> background (prim 0) + red rect (prim 1) rendered, green rect (prim 2) omitted!
	st := h.Store()
	h.onMainSync(func() {
		st.SetScrubLimit(2, -1)
		h.renderCompositeOnMain()
	})
	waitForPixel(t, h, 40, 40, [4]byte{220, 50, 50, 255})
	waitForPixel(t, h, 120, 40, [4]byte{20, 30, 40, 255})

	// Verify h.appPlan itself was NEVER mutated in place.
	if len(h.appPlan.Batches) != origBatchCount {
		t.Fatalf("h.appPlan.Batches mutated by scrub: got %d, want %d", len(h.appPlan.Batches), origBatchCount)
	}

	// Scrub to maxBatch=0 -> only batch 0 (background) rendered.
	h.onMainSync(func() {
		st.SetScrubLimit(-1, 0)
		h.renderCompositeOnMain()
	})
	waitForPixel(t, h, 40, 40, [4]byte{20, 30, 40, 255})

	// Reset scrub -> full frame restores cleanly!
	h.onMainSync(func() {
		st.SetScrubLimit(-1, -1)
		h.renderCompositeOnMain()
	})
	waitForPixel(t, h, 120, 40, [4]byte{50, 210, 90, 255})

	// Verify Atlas stats feeding into Store on refresh.
	h.onMainSync(func() {
		slot, ok := h.appRes.MaskAtlas.Alloc(16, 16, 1)
		if !ok {
			t.Fatal("MaskAtlas.Alloc failed")
		}
		h.appRes.MaskAtlas.Put(slot, make([]byte, 16*16), 16)
		h.mount.refreshAtlasStatsOnMain()
	})
	if len(st.Atlas.Kinds) != 3 || st.Atlas.TotalBytes == 0 {
		t.Fatalf("expected 3 atlas kinds and non-zero TotalBytes in Store.Atlas, got %+v", st.Atlas)
	}

	// Verify clampDrawOrderPlan performs 0 allocations when scrub is inactive (-1, -1).
	var dstPlan scene.FramePlan
	var bScratch []scene.DrawBatch
	var rScratch []geom.RectF
	var opScratch []scene.PassOp
	allocs := testing.AllocsPerRun(20, func() {
		got := clampDrawOrderPlan(&dstPlan, &h.appPlan, &bScratch, &rScratch, &opScratch, -1, -1)
		if got != &h.appPlan {
			t.Fatal("expected clampDrawOrderPlan to return src directly when scrub inactive")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs when scrub inactive, got %v", allocs)
	}
}

func TestChromeInspectorSelectedDoesNotMaskAndScrollClearsHover(t *testing.T) {
	t.Parallel()
	// 1. Verify renderCanvasInspector emits 0 primitives when devToolsOpen && !pickerActive && hoveredID == 0 && selectedID != 0,
	// and emits overlay primitives when hoveredID != 0.
	var upCmds []string
	var upMu sync.Mutex
	cli := &testStubDevClient{onCmd: func(line string) {
		upMu.Lock()
		upCmds = append(upCmds, line)
		upMu.Unlock()
	}}
	st := devtools.NewStore(cli)
	n1 := ui.DevNodeInfo{ID: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 20, W: 160, H: 80}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{n1}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: n1}
	st.SelectNode(1)

	upMu.Lock()
	for _, c := range upCmds {
		if strings.HasPrefix(c, "highlight") {
			t.Fatalf("SelectNode must not dispatch upstream highlight command, got %q", c)
		}
	}
	upMu.Unlock()

	tvSel, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().PassThrough().Body(func() {
			renderCanvasInspector(c, st, nil, 400, 300, false, true)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView selected-only: %v", err)
	}
	tvSel.StepFrame(0)
	selPlan := tvSel.Harness.Surface.Scene().Compile(image.Rect(0, 0, 400, 300), 1, 0)
	if len(selPlan.Primitives) != 0 {
		t.Fatalf("expected 0 primitives when selectedID!=0 but hoveredID==0 and picker off, got %d", len(selPlan.Primitives))
	}
	tvSel.Close()

	st.HoverNode(1)
	tvHover, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Fill().PassThrough().Body(func() {
			renderCanvasInspector(c, st, nil, 400, 300, false, true)
		})
	}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView hovered: %v", err)
	}
	tvHover.StepFrame(0)
	hoverPlan := tvHover.Harness.Surface.Scene().Compile(image.Rect(0, 0, 400, 300), 1, 0)
	if len(hoverPlan.Primitives) == 0 {
		t.Fatal("expected inspector overlay primitives when devToolsOpen && hoveredID != 0")
	}
	tvHover.Close()

	// 2. Verify PointerScroll passing through to app clears HoveredNodeID.
	h, _, mw := newTestHostWithWindow(t, Config{
		CtlAddr:        "127.0.0.1:0",
		AppName:        "ScrollHoverClearTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "ScrollTest", Width: 640, Height: 480})
	h.onMainSync(func() {
		hst := h.Store()
		hst.Nodes = []ui.DevNodeInfo{n1}
		hst.NodeByID = map[uint64]ui.DevNodeInfo{1: n1}
		hst.HoverNode(1)
		h.renderCompositeOnMain()
	})
	if h.Store().HoveredNodeID.Peek() != 1 {
		t.Fatalf("expected HoveredNodeID=1 before scroll, got %d", h.Store().HoveredNodeID.Peek())
	}
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerScroll, X: 100, Y: 100, DY: -20})
	})
	if h.Store().HoveredNodeID.Peek() != 0 {
		t.Fatalf("expected PointerScroll to clear HoveredNodeID to 0, got %d", h.Store().HoveredNodeID.Peek())
	}
}

func TestResolveLiveNodeGeometryScrollNestedStickyAndPortal(t *testing.T) {
	t.Parallel()
	// Tree:
	// 1: Root (0,0,1280,800)
	// 2: OuterScroll (LayerID=1, ScrollLayerID=2, Bounds=(240,64,1040,736), ScrollY=20)
	// 3: InnerScroll (LayerID=3, ScrollLayerID=4, Bounds=(260,300-20,600,300), ScrollX=10, ScrollY=30)
	// 4: InnerRow (Bounds=(280,500,400,52))
	// 5: StickyHdr (LayerID=5 inside OuterScroll, Bounds=(240,120,1040,40))
	// 6: OffscreenRow (Bounds=(240,20,992,52) inside OuterScroll)
	// 7: PortalTip (Parent=4, Portal=true, LayerID=6, Bounds=(400,220,120,32))
	n1 := ui.DevNodeInfo{ID: 1, Kind: "Box", Bounds: geom.RectF{X: 0, Y: 0, W: 1280, H: 800}, Visible: true}
	n2 := ui.DevNodeInfo{
		ID: 2, Parent: 1, Kind: "Col",
		Bounds:  geom.RectF{X: 240, Y: 64, W: 1040, H: 736},
		LayerID: 1, ScrollLayerID: 2, ScrollY: 20, Clip: "rect", Visible: true,
	}
	n3 := ui.DevNodeInfo{
		ID: 3, Parent: 2, Kind: "Col",
		Bounds:  geom.RectF{X: 260, Y: 280, W: 600, H: 300},
		LayerID: 3, ScrollLayerID: 4, ScrollX: 10, ScrollY: 30, Clip: "rect", Visible: true,
	}
	n4 := ui.DevNodeInfo{ID: 4, Parent: 3, Kind: "Row", Bounds: geom.RectF{X: 280, Y: 500, W: 400, H: 52}, Visible: true}
	n5 := ui.DevNodeInfo{ID: 5, Parent: 2, Kind: "Row", LayerID: 5, Bounds: geom.RectF{X: 240, Y: 120, W: 1040, H: 40}, Visible: true}
	n6 := ui.DevNodeInfo{ID: 6, Parent: 2, Kind: "Row", Bounds: geom.RectF{X: 240, Y: 20, W: 992, H: 52}, Visible: true}
	n7 := ui.DevNodeInfo{ID: 7, Parent: 4, Kind: "Box", Portal: true, LayerID: 6, Bounds: geom.RectF{X: 400, Y: 220, W: 120, H: 32}, Visible: true}

	byID := map[uint64]ui.DevNodeInfo{1: n1, 2: n2, 3: n3, 4: n4, 5: n5, 6: n6, 7: n7}

	// Live GPU layers:
	// OuterScroll liveScrollY = 185.5 (was 20 -> delta -165.5)
	// InnerScroll liveScrollX = 45 (was 10 -> delta -35), liveScrollY = 120 (was 30 -> delta -90)
	// StickyHdr pinned at screen Y = 64
	// PortalTip live layer translation (412, 230)
	layers := make([]scene.LayerGPU, 7)
	layers[1] = makeLayerGPU(240, 64)
	layers[2] = makeLayerGPU(240, 64-185.5)
	layers[3] = makeLayerGPU(260, 280-165.5)
	layers[4] = makeLayerGPU(260-45, (280-165.5)-120)
	layers[5] = makeLayerGPU(240, 64)
	layers[6] = makeLayerGPU(412, 230)

	g4 := resolveLiveNodeGeometry(n4, byID, layers, 1280, 800)
	// n4 was (280, 500). Outer delta = -165.5, Inner delta = (-35, -90) => (245, 244.5).
	if math.Abs(g4.bounds.X-245) > 1e-4 || math.Abs(g4.bounds.Y-244.5) > 1e-4 {
		t.Fatalf("nested scroll bounds = %+v, want X=245 Y=244.5", g4.bounds)
	}
	if !g4.hasClip || g4.visible.W <= 0 || g4.visible.H <= 0 {
		t.Fatalf("expected visible nested child clipped cleanly, got %+v", g4)
	}

	g5 := resolveLiveNodeGeometry(n5, byID, layers, 1280, 800)
	if math.Abs(g5.bounds.Y-64) > 1e-4 {
		t.Fatalf("sticky layer bounds Y = %v, want 64", g5.bounds.Y)
	}

	// Offscreen row scrolled further up -> completely above OuterScroll clip (Y=64).
	g6 := resolveLiveNodeGeometry(n6, byID, layers, 1280, 800)
	if g6.visible.W != 0 || g6.visible.H != 0 {
		t.Fatalf("expected completely scrolled-off row visible rect to be empty, got %+v", g6.visible)
	}

	// Portal child escapes OuterScroll/InnerScroll deltas & clip.
	g7 := resolveLiveNodeGeometry(n7, byID, layers, 1280, 800)
	if g7.hasClip || math.Abs(g7.bounds.X-412) > 1e-4 || math.Abs(g7.bounds.Y-230) > 1e-4 {
		t.Fatalf("portal geometry = %+v, want unclipped (412, 230)", g7)
	}
}

func TestLocalPickNodeAtLiveScrollLayersAndHeaderClip(t *testing.T) {
	t.Parallel()
	st := devtools.NewStore(nil)
	root := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 800, H: 400}, Visible: true}
	hdr := ui.DevNodeInfo{ID: 2, Parent: 1, Kind: "Row", Bounds: geom.RectF{X: 0, Y: 0, W: 800, H: 60}, Visible: true}
	scrollCol := ui.DevNodeInfo{
		ID: 3, Parent: 1, Kind: "Col",
		Bounds:  geom.RectF{X: 0, Y: 60, W: 800, H: 340},
		LayerID: 1, ScrollLayerID: 2, ScrollY: 0, Clip: "rect", Visible: true,
	}
	// Rows snapshotted at ScrollY=0:
	// rowA: Y=60..112 (will scroll behind header at ScrollY=185.5 -> Y=-125.5..-73.5)
	// rowB: Y=200..252 (will scroll to Y=14.5..66.5 -> partially behind header, visible portion Y=60..66.5)
	// rowC: Y=252..304 (will scroll to Y=66.5..118.5 -> directly under Y=90)
	rowA := ui.DevNodeInfo{ID: 4, Parent: 3, Kind: "Row", Bounds: geom.RectF{X: 0, Y: 60, W: 800, H: 52}, Visible: true}
	rowB := ui.DevNodeInfo{ID: 5, Parent: 3, Kind: "Row", Bounds: geom.RectF{X: 0, Y: 200, W: 800, H: 52}, Visible: true}
	rowC := ui.DevNodeInfo{ID: 6, Parent: 3, Kind: "Row", Bounds: geom.RectF{X: 0, Y: 252, W: 800, H: 52}, Visible: true}

	nodes := []ui.DevNodeInfo{root, hdr, scrollCol, rowA, rowB, rowC}
	byID := map[uint64]ui.DevNodeInfo{1: root, 2: hdr, 3: scrollCol, 4: rowA, 5: rowB, 6: rowC}
	st.Nodes = nodes
	st.NodeByID = byID

	layers := make([]scene.LayerGPU, 3)
	layers[1] = makeLayerGPU(0, 60)
	layers[2] = makeLayerGPU(0, 60-185.5)

	// Point inside rowB's scrolled bounds Y=30 (above scrollCol top Y=60, behind fixed header hdr).
	// Must hit hdr (ID=2), NOT rowB (ID=5)!
	gotHdr, ok := localPickNodeAt(st, layers, 800, 400, 100, 30)
	if !ok || gotHdr != 2 {
		t.Fatalf("pick at (100,30) behind header = (%d, %v), want header ID 2", gotHdr, ok)
	}

	// Point inside rowB's visible slice Y=63 (between 60 and 66.5) must hit rowB (ID=5).
	gotRowB, ok := localPickNodeAt(st, layers, 800, 400, 100, 63)
	if !ok || gotRowB != 5 {
		t.Fatalf("pick at (100,63) on partially scrolled rowB = (%d, %v), want ID 5", gotRowB, ok)
	}

	// Point at Y=90 (which was empty/other at ScrollY=0) must pick rowC (ID=6) after ScrollY=185.5.
	gotRowC, ok := localPickNodeAt(st, layers, 800, 400, 100, 90)
	if !ok || gotRowC != 6 {
		t.Fatalf("pick at (100,90) after 185.5px scroll = (%d, %v), want rowC ID 6", gotRowC, ok)
	}
}

func TestOverlayInspectorTracksLiveScrollLayersAndClipsOffscreen(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Close()

	st := devtools.NewStore(nil)
	root := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true}
	scrollCol := ui.DevNodeInfo{
		ID: 2, Parent: 1, Kind: "Col",
		Bounds:  geom.RectF{X: 0, Y: 60, W: 640, H: 420},
		LayerID: 1, ScrollLayerID: 2, ScrollY: 0, Clip: "rect", Visible: true,
	}
	row := ui.DevNodeInfo{ID: 3, Parent: 2, Kind: "Row", Bounds: geom.RectF{X: 20, Y: 260, W: 500, H: 52}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{root, scrollCol, row}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: root, 2: scrollCol, 3: row}
	st.HoverNode(3)

	ov.SetDevToolsState(st, true, false, ctl.MountConfig{}, false, false, 0, 0)
	layers := make([]scene.LayerGPU, 3)
	layers[1] = makeLayerGPU(0, 60)
	layers[2] = makeLayerGPU(0, 60)
	ov.SetAppLayers(layers)

	vp := image.Rect(0, 0, 640, 480)
	var plan scene.FramePlan
	_, _, active1, _ := ov.BuildPlan(&plan, vp, 1, now)
	if !active1 || len(plan.Primitives) == 0 {
		t.Fatalf("expected active inspector plan at initial scroll, active=%v prims=%d", active1, len(plan.Primitives))
	}
	initBounds := ov.lastSnap.liveTargetBounds
	if math.Abs(initBounds.Y-260) > 1e-4 {
		t.Fatalf("initial liveTargetBounds.Y = %v, want 260", initBounds.Y)
	}

	// Stationary check: no change -> NeedsRender == false.
	ov.mu.Lock()
	ov.forceStep = false
	ov.mu.Unlock()
	if ov.NeedsRender(now) {
		t.Fatal("expected NeedsRender=false before scroll")
	}

	// Scroll purely via live GPU layer transform (storeRev unchanged!).
	layers[2] = makeLayerGPU(0, 60-120)
	ov.SetAppLayers(layers)
	if !ov.NeedsRender(now) {
		t.Fatal("expected NeedsRender=true when hovered target scrolled via live appLayers")
	}
	_, _, active2, _ := ov.BuildPlan(&plan, vp, 1, now)
	if !active2 {
		t.Fatal("expected active overlay after live scroll")
	}
	scrolledBounds := ov.lastSnap.liveTargetBounds
	if math.Abs(scrolledBounds.Y-140) > 1e-4 {
		t.Fatalf("scrolled liveTargetBounds.Y = %v, want 140", scrolledBounds.Y)
	}

	// Scroll row completely offscreen above clip viewport (Y=260 - 260 = 0 < 60 clip top).
	layers[2] = makeLayerGPU(0, 60-260)
	ov.SetAppLayers(layers)
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	if ov.lastSnap.liveTargetVisible.H != 0 {
		t.Fatalf("expected empty visible rect when scrolled out of viewport, got %+v", ov.lastSnap.liveTargetVisible)
	}
	if len(plan.Primitives) != 0 {
		t.Fatalf("expected 0 overlay primitives when hovered node scrolled offscreen (pill off), got %d", len(plan.Primitives))
	}
}

func TestPinnedFlexOverlayAndExplicitAuditOutlinesRenderAndClipLive(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Close()

	st := devtools.NewStore(nil)
	root := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true}
	flexRow := ui.DevNodeInfo{
		ID: 2, Parent: 1, Kind: "Row", FlexDir: "row", Gap: 12,
		LayerID: 1, ScrollLayerID: 2, ScrollY: 0, Clip: "rect",
		Bounds: geom.RectF{X: 20, Y: 60, W: 500, H: 120}, Visible: true,
	}
	ch1 := ui.DevNodeInfo{ID: 3, Parent: 2, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 60, W: 100, H: 40}, Visible: true}
	ch2 := ui.DevNodeInfo{ID: 4, Parent: 2, Kind: "Box", Bounds: geom.RectF{X: 132, Y: 60, W: 100, H: 40}, Visible: true}
	offTarget := ui.DevNodeInfo{ID: 99, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 400, Y: 300, W: 80, H: 30}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{root, flexRow, ch1, ch2, offTarget}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: root, 2: flexRow, 3: ch1, 4: ch2, 99: offTarget}
	st.NodeChildren = map[uint64][]uint64{1: {2, 99}, 2: {3, 4}}
	st.AuditLayout = ctl.AuditLayoutResult{
		Issues: []ctl.LayoutIssue{{Kind: "zero_size", NodeID: 99, Bounds: ctl.Rect{X: 400, Y: 300, W: 80, H: 30}}},
	}

	vp := image.Rect(0, 0, 640, 480)
	layers := make([]scene.LayerGPU, 3)
	layers[1] = makeLayerGPU(20, 60)
	layers[2] = makeLayerGPU(20, 60)
	ov.SetAppLayers(layers)

	// 1. Default Picker active over root (#1) without ShowAuditOverlay: must NOT emit #99's audit outline.
	st.SetPickerActive(true)
	st.HoverNode(1)
	ov.SetDevToolsState(st, false, false, ctl.MountConfig{}, false, false, 1, 0)
	var plan scene.FramePlan
	_, _, activePicker, _ := ov.BuildPlan(&plan, vp, 1, now)
	if !activePicker {
		t.Fatal("expected overlay active during picker")
	}
	for _, p := range plan.Primitives {
		if p.Bounds[0] == 400 && p.Bounds[1] == 300 {
			t.Fatalf("unexpected off-target audit box emitted when ShowAuditOverlay is false: %+v", p)
		}
	}

	// 2. Turn off Picker, toggle PinnedFlex(2) -> overlay becomes active even with DevTools closed.
	st.SetPickerActive(false)
	st.TogglePinnedFlex(2)
	ov.SetDevToolsState(st, false, false, ctl.MountConfig{}, false, false, 1, 0)
	if !ov.IsActive(now) {
		t.Fatal("expected Overlay.IsActive=true when flex container #2 is pinned")
	}
	_, _, activePin, _ := ov.BuildPlan(&plan, vp, 1, now)
	if !activePin || len(plan.Primitives) == 0 {
		t.Fatalf("expected pinned flex primitives to render, active=%v prims=%d", activePin, len(plan.Primitives))
	}
	beforeScrollPrims := len(plan.Primitives)
	// Scroll parent layer down by 30px -> NeedsRender becomes true via pinnedLiveUnion.
	layers[1] = makeLayerGPU(20, 90)
	layers[2] = makeLayerGPU(20, 90)
	ov.SetAppLayers(layers)
	if !ov.NeedsRender(now) {
		t.Fatal("expected NeedsRender=true when pinned flex container moved on scroll")
	}
	_, _, _, _ = ov.BuildPlan(&plan, vp, 1, now)
	if len(plan.Primitives) != beforeScrollPrims {
		t.Fatalf("pinned flex primitive count drifted across scroll: got %d, want %d", len(plan.Primitives), beforeScrollPrims)
	}

	// 3. Explicit ShowAuditOverlay enables off-target audit boxes.
	st.ClearPinnedFlex()
	st.SetShowAuditOverlay(true)
	ov.SetDevToolsState(st, true, false, ctl.MountConfig{}, false, false, 1, 0)
	_, _, activeAudit, _ := ov.BuildPlan(&plan, vp, 1, now)
	if !activeAudit || len(plan.Primitives) == 0 {
		t.Fatalf("expected ShowAuditOverlay to emit audit outlines, active=%v prims=%d", activeAudit, len(plan.Primitives))
	}
}

func TestPerfLiveStreamThrottledOnFrameReadyAndSilentWhenIdleOrPaused(t *testing.T) {
	t.Parallel()
	clk := newTestClock(t)

	var frameCmds atomic.Int32
	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"frames": func(_ []string, _ string) (any, error) {
			frameCmds.Add(1)
			return []probe.FrameRecord{{Seq: 1, Frame: 1, Total: 4 * time.Millisecond}}, nil
		},
	})
	defer upSrv.Close()

	h, _, _ := newTestHostWithWindow(t, Config{
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		AppName:         "LivePerfStream",
		AlwaysShowPill:  true,
		NowFn:           clk.Now,
	}, proto.CreateWindow{Title: "PerfStream", Width: 640, Height: 480})

	st := h.Store()
	if err := h.OpenDevTools(); err != nil {
		t.Fatalf("OpenDevTools: %v", err)
	}

	// On TabElements: maybeStreamPerfOnMain must NOT trigger perf refresh.
	frameCmds.Store(0)
	h.onMainSync(func() {
		st.ActiveTab.Set(devtools.TabElements)
		clk.Advance(200 * time.Millisecond)
		h.maybeStreamPerfOnMain(clk.Now().UnixNano())
	})
	time.Sleep(40 * time.Millisecond)
	if frameCmds.Load() != 0 {
		t.Fatalf("expected 0 perf stream refreshes on TabElements, got %d", frameCmds.Load())
	}

	// Switch to TabPerf + Live + Recording -> triggers once, throttles <100ms, triggers again >=100ms.
	st.ActiveTab.Set(devtools.TabPerf)
	st.PerfLive.Set(true)
	st.PerfRecording.Set(true)
	h.onMainSync(func() {
		clk.Advance(200 * time.Millisecond)
		h.maybeStreamPerfOnMain(clk.Now().UnixNano())
	})
	waitFrames := func(want int32) {
		dl := time.Now().Add(time.Second)
		for time.Now().Before(dl) && frameCmds.Load() < want {
			time.Sleep(5 * time.Millisecond)
		}
		if frameCmds.Load() != want {
			t.Fatalf("frameCmds = %d, want %d", frameCmds.Load(), want)
		}
	}
	waitFrames(1)

	h.onMainSync(func() {
		clk.Advance(40 * time.Millisecond) // < 100ms throttle window -> skipped
		h.maybeStreamPerfOnMain(clk.Now().UnixNano())
	})
	time.Sleep(30 * time.Millisecond)
	if frameCmds.Load() != 1 {
		t.Fatalf("expected throttled call (<100ms) to skip, got frameCmds=%d", frameCmds.Load())
	}

	h.onMainSync(func() {
		clk.Advance(120 * time.Millisecond) // >= 100ms -> allowed
		h.maybeStreamPerfOnMain(clk.Now().UnixNano())
	})
	waitFrames(2)

	// Paused or non-Live must NOT trigger streaming.
	st.PerfRecording.Set(false)
	h.onMainSync(func() {
		clk.Advance(200 * time.Millisecond)
		h.maybeStreamPerfOnMain(clk.Now().UnixNano())
	})
	time.Sleep(30 * time.Millisecond)
	if frameCmds.Load() != 2 {
		t.Fatalf("expected paused profiler not to stream, got frameCmds=%d", frameCmds.Load())
	}
}

func TestPillJankBadgeOpensPerfWithInlineWaterfallSelected(t *testing.T) {
	upSrv, err := ctl.Listen("127.0.0.1:0", nil, ctl.Hooks{})
	if err != nil {
		t.Fatalf("upstream ctl listen: %v", err)
	}
	defer upSrv.Close()

	h, _, mw := newTestHostWithWindow(t, Config{
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		AppName:         "PillJankTest",
		AlwaysShowPill:  true,
	}, proto.CreateWindow{Title: "Main", Width: 800, Height: 600})
	h.onMainSync(func() {
		h.win.Show()
	})

	st := h.Store()
	h.onMainSync(func() {
		st.JankBundle = ctl.JankBundleResult{
			ThresholdMS: 16.6,
			Frames: []ctl.JankFrameEntry{
				{Seq: 404, TimestampNS: 1_000_000_000, TotalNS: 28_000_000, LayoutNS: 18_000_000},
			},
		}
		h.syncOverlayFromMount()
		h.renderCompositeOnMain()
	})

	var diagB geom.RectF
	h.onMainSync(func() {
		if n, ok := overlayFindNode(t, h, "dev-pill-diag-btn"); ok {
			diagB = n.Bounds
		}
	})
	if diagB.W <= 0 {
		t.Fatalf("expected clickable dev-pill-diag-btn for Jank, got %+v", diagB)
	}

	h.onMainSync(func() {
		overlayClick(t, h, mw, diagB)
	})

	if !h.mount.isOpen() || st.ActiveTab.Peek() != devtools.TabPerf || st.SelectedJankSeq.Peek() != 404 {
		t.Fatalf("expected Jank pill click to open TabPerf with SelectedJankSeq=404, got open=%v tab=%v seq=%d",
			h.mount.isOpen(), st.ActiveTab.Peek(), st.SelectedJankSeq.Peek())
	}
}

func TestScrubReplaysFrozenCaptureIDBlocksLiveScrollAndExitsOnEsc(t *testing.T) {
	t.Parallel()
	const W, H = 200, 120
	h, _, mw := newTestHostWithWindow(t, Config{
		CtlAddr:        "127.0.0.1:0",
		AppName:        "FrozenScrubTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Frozen", Width: W, Height: H})

	var cap1ID uint64
	h.onMainSync(func() {
		// Frame 1 (captured as Cap #1): dark bg + RED square at (30..90, 30..90).
		sc1 := scene.NewScene(nil)
		sc1.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		sc1.AllocChunk(0, 1, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(15, 20, 30, 255)),
			scene.InlineRectPrimitive(0, 30, 30, 60, 60, [4]float32{}, 0, scene.PackRGBA8(220, 50, 50, 255)),
		})
		p1 := sc1.Compile(image.Rect(0, 0, W, H), 1, 0)
		sum1 := h.xray.capture(p1, 1000)
		cap1ID = sum1.CaptureID

		// Frame 2 (live h.appPlan): BLUE square at (30..90, 30..90).
		sc2 := scene.NewScene(nil)
		sc2.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		sc2.AllocChunk(0, 2, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(15, 20, 30, 255)),
			scene.InlineRectPrimitive(0, 30, 30, 60, 60, [4]float32{}, 0, scene.PackRGBA8(40, 110, 230, 255)),
		})
		p2 := sc2.Compile(image.Rect(0, 0, W, H), 1, 0)
		h.appPlan = *p2
		h.appPlan.FullDamage = true
		h.hasAppFrame.Store(true)
		h.renderCompositeOnMain()
	})
	waitForPixel(t, h, 50, 50, [4]byte{40, 110, 230, 255})

	// Test frame-capture dump RPC for Cap #1.
	var dump ctl.FrameCaptureDump
	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cli.Close()
	if err := cli.DoJSON(fmt.Sprintf("frame-capture dump %d", cap1ID), &dump); err != nil {
		t.Fatalf("frame-capture dump %d failed: %v", cap1ID, err)
	}
	if dump.Summary.CaptureID != cap1ID || len(dump.Primitives) != 2 {
		t.Fatalf("unexpected capture dump: %+v", dump)
	}

	// Scrubbing Cap #1 (JumpToCapture + SetScrubLimit(2, -1)) MUST replay Cap #1 (RED), NOT live Frame 2 (BLUE)!
	st := h.Store()
	if err := st.RefreshPerfSync(); err != nil {
		t.Fatalf("RefreshPerfSync: %v", err)
	}
	h.onMainSync(func() {
		st.JumpToCapture(cap1ID)
		st.SetScrubLimit(2, -1)
		h.syncOverlayFromMount()
		h.renderCompositeOnMain()
	})
	waitForPixel(t, h, 50, 50, [4]byte{220, 50, 50, 255})

	// While frozen-scrub is active, app canvas PointerScroll is guarded & swallowed (OutcomeHandled).
	var scrollOutcome driver.EventOutcome
	h.onMainSync(func() {
		scrollOutcome = mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerScroll, X: 50, Y: 50, DY: 40, Timestamp: 16 * time.Millisecond})
	})
	if scrollOutcome != driver.OutcomeHandled {
		t.Fatalf("expected app canvas PointerScroll during Scrub to be blocked (OutcomeHandled), got %v", scrollOutcome)
	}

	// Verify top-center canvas Scrub banner exists.
	var hasBanner bool
	h.onMainSync(func() {
		_, hasBanner = overlayFindNode(t, h, "dev-scrub-canvas-banner")
	})
	if !hasBanner {
		t.Fatal("expected dev-scrub-canvas-banner visible during scrub")
	}

	// Pressing KeyEscape exits scrub mode and restores live Frame 2 (BLUE)!
	h.onMainSync(func() {
		out := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeyEscape, Timestamp: 32 * time.Millisecond})
		if out != driver.OutcomeHandled {
			t.Fatalf("expected Esc during scrub to return OutcomeHandled, got %v", out)
		}
	})
	if st.ScrubMaxPrim.Peek() != -1 || st.ScrubMaxBatch.Peek() != -1 {
		t.Fatalf("expected Esc to exit scrub (-1, -1), got (%d, %d)", st.ScrubMaxPrim.Peek(), st.ScrubMaxBatch.Peek())
	}
	waitForPixel(t, h, 50, 50, [4]byte{40, 110, 230, 255})
}

func TestHostPointerScrollPreArmsNextFrame(t *testing.T) {
	t.Parallel()
	h, _, mw := newTestHostWithWindow(t, Config{
		AppName: "ScrollPreArmTest",
	}, proto.CreateWindow{Title: "ScrollPreArm", Width: 320, Height: 240})

	_, cConn := attachMockClientPipe(t, h)
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			if _, _, err := fr.ReadFrame(); err != nil {
				return
			}
		}
	}()

	ms, ok := mw.Surface().(*mock.Surface)
	if !ok {
		t.Fatalf("expected *mock.Surface, got %T", mw.Surface())
	}

	// Zero-delta MayBegin should NOT pre-arm a client frame.
	h.clientRequestedFrame.Store(false)
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{
			Kind:        driver.PointerScroll,
			X:           120,
			Y:           160,
			Precise:     true,
			ScrollPhase: driver.ScrollPhaseMayBegin,
			Timestamp:   16 * time.Millisecond,
		})
	})
	if h.clientRequestedFrame.Load() {
		t.Fatal("expected zero-delta MayBegin not to pre-arm clientRequestedFrame")
	}

	// Non-zero PointerScroll immediately pre-arms next VSync with FramePaced.
	beforeReqs := len(ms.UrgencyHistory())
	var out driver.EventOutcome
	h.onMainSync(func() {
		out = mw.H.SurfaceEvent(driver.SurfaceEvent{
			Kind:        driver.PointerScroll,
			X:           120,
			Y:           160,
			DY:          24,
			Precise:     true,
			ScrollPhase: driver.ScrollPhaseChanged,
			Timestamp:   32 * time.Millisecond,
		})
	})
	if out != driver.OutcomeIgnored {
		t.Fatalf("expected host SurfaceEvent to forward PointerScroll (OutcomeIgnored), got %v", out)
	}
	if !h.clientRequestedFrame.Load() {
		t.Fatal("expected forwarding PointerScroll to pre-arm h.clientRequestedFrame for next VSync")
	}
	hist := ms.UrgencyHistory()
	if len(hist) <= beforeReqs || hist[len(hist)-1] != driver.FramePaced {
		t.Fatalf("expected surf.RequestFrame(FramePaced), history=%v (before=%d)", hist, beforeReqs)
	}
}
