package host

import (
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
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

func TestPill20SegmentsBadgeTogglePickerAndOverride(t *testing.T) {
	mockB := mock.New()
	var clockMu sync.Mutex
	now := time.Unix(1700000000, 0)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "Pill20Test",
		AlwaysShowPill: true,
		NowFn:          nowFn,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{
			Title:  "Pill20Test",
			Width:  800,
			Height: 600,
		}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.renderCompositeOnMain()
	})
	mw := mockB.Windows()[0]

	// Attach mock client session to verify Picker Mode intercepts events without forwarding.
	cConn, sConn := net.Pipe()
	t.Cleanup(func() { _ = cConn.Close() })
	sess := &clientSession{
		h:        h,
		conn:     sConn,
		writer:   proto.NewFrameWriter(sConn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}
	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	h.activeSess = sess
	h.sessMu.Unlock()
	t.Cleanup(sess.close)

	var evMu sync.Mutex
	var forwarded []proto.SurfaceEventMsg
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgSurfaceEvent {
				if msg, err := proto.DecodeSurfaceEvent(raw); err == nil {
					evMu.Lock()
					forwarded = append(forwarded, msg)
					evMu.Unlock()
				}
			}
		}
	}()

	findNode := func(testID string) (geom.RectF, bool) {
		for _, n := range h.overlay.view.DevTreeSnapshot() {
			if n.TestID == testID {
				return n.Bounds, true
			}
		}
		return geom.RectF{}, false
	}
	clickMain := func(b geom.RectF) {
		cx := b.X + b.W*0.5
		cy := b.Y + b.H*0.5
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: cx, Y: cy, Timestamp: h.overlay.nowDur()})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
	}

	var badgeB, pickB geom.RectF
	var hasOvr bool
	h.onMainSync(func() {
		var ok1, ok2 bool
		badgeB, ok1 = findNode("dev-pill-etch-badge")
		pickB, ok2 = findNode("dev-pill-picker-toggle")
		_, hasOvr = findNode("dev-pill-override-badge")
		if !ok1 || !ok2 {
			t.Fatalf("missing Pill 2.0 segments: badge=%v picker=%v", ok1, ok2)
		}
	})
	if hasOvr {
		t.Fatal("expected Override Badge hidden when no scrub/env/motion override is active")
	}

	// 1. Click Etch Badge -> opens DevTools, click again -> closes DevTools.
	h.onMainSync(func() {
		clickMain(badgeB)
		h.renderCompositeOnMain()
	})
	if !h.mount.isOpen() {
		t.Fatal("expected Etch Badge click to open DevTools")
	}
	h.onMainSync(func() {
		badgeB, _ = findNode("dev-pill-etch-badge")
		clickMain(badgeB)
		h.renderCompositeOnMain()
	})
	if h.mount.isOpen() {
		t.Fatal("expected second Etch Badge click to close DevTools")
	}

	// 2. Click Picker Toggle -> activates Canvas Picker Mode; Esc cancels without forwarding to app.
	h.onMainSync(func() {
		pickB, _ = findNode("dev-pill-picker-toggle")
		clickMain(pickB)
		h.renderCompositeOnMain()
	})
	if !h.Store().PickerActive.Peek() {
		t.Fatal("expected Picker Toggle click to enable PickerActive")
	}

	// Move pointer inside app area -> intercepted by picker, zero events forwarded to app.
	// Verify pick throttling (delta < 4 DIPs or < 33ms skips pick).
	h.onMainSync(func() {
		advance(50 * time.Millisecond)
		outMove := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 120, Y: 140})
		if h.mount.picker.allowPickMove(121, 141, nowFn()) {
			t.Fatal("expected delta < 4 DIPs to be throttled")
		}
		if h.mount.picker.allowPickMove(140, 160, nowFn()) {
			t.Fatal("expected move within 33ms throttle interval to be skipped")
		}
		advance(35 * time.Millisecond)
		if !h.mount.picker.allowPickMove(140, 160, nowFn()) {
			t.Fatal("expected move >= 4 DIPs after >= 33ms to be allowed")
		}
		outEsc := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeyEscape})
		if outMove != driver.OutcomeHandled || outEsc != driver.OutcomeHandled {
			t.Fatalf("expected picker move & esc handled, got move=%v esc=%v", outMove, outEsc)
		}
	})
	if h.Store().PickerActive.Peek() {
		t.Fatal("expected Esc to cancel PickerActive")
	}
	time.Sleep(20 * time.Millisecond)
	evMu.Lock()
	leaked := len(forwarded)
	forwarded = forwarded[:0]
	evMu.Unlock()
	if leaked != 0 {
		t.Fatalf("expected 0 events forwarded to client during Picker + Esc, got %d", leaked)
	}

	// 3. Re-enable picker, populate tree nodes, hover, and click -> selects node, opens TabElements, exits Picker.
	h.onMainSync(func() {
		st := h.Store()
		n1 := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600}, Visible: true}
		n2 := ui.DevNodeInfo{ID: 2, Parent: 1, Kind: "Row", TestID: "hero-card", Bounds: geom.RectF{X: 40, Y: 40, W: 220, H: 100}, Visible: true}
		st.Nodes = []ui.DevNodeInfo{n1, n2}
		st.NodeByID = map[uint64]ui.DevNodeInfo{1: n1, 2: n2}
		st.SetPickerActive(true)
		h.renderCompositeOnMain()

		advance(50 * time.Millisecond)
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 100, Y: 80})
		if st.HoveredNodeID.Peek() != 2 {
			t.Fatalf("expected HoveredNodeID=2, got %d", st.HoveredNodeID.Peek())
		}
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: 100, Y: 80, Button: 0, Clicks: 1})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: 100, Y: 80, Button: 0, Clicks: 1})
	})
	st := h.Store()
	if st.PickerActive.Peek() || st.SelectedNodeID.Peek() != 2 || st.ActiveTab.Peek() != devtools.TabElements || !h.mount.isOpen() {
		t.Fatalf("unexpected picker click state: picker=%v sel=%d tab=%v open=%v",
			st.PickerActive.Peek(), st.SelectedNodeID.Peek(), st.ActiveTab.Peek(), h.mount.isOpen())
	}

	// 4. Shift+Click in Picker Mode triggers JumpToPixel -> switches to TabPerf.
	h.onMainSync(func() {
		st.SetPickerActive(true)
		h.renderCompositeOnMain()
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: 90, Y: 70, Button: 0, Mods: driver.ModShift, Clicks: 1})
	})
	tabDeadline := time.Now().Add(time.Second)
	for time.Now().Before(tabDeadline) && st.ActiveTab.Peek() != devtools.TabPerf {
		time.Sleep(10 * time.Millisecond)
	}
	if st.ActiveTab.Peek() != devtools.TabPerf || st.PickerActive.Peek() {
		t.Fatalf("expected Shift+Click to jump to TabPerf and exit picker, got tab=%v picker=%v", st.ActiveTab.Peek(), st.PickerActive.Peek())
	}

	// 5. Override Badge appears when scrub is active and is clickable.
	h.onMainSync(func() {
		st.SetScrubLimit(2, -1)
		h.syncOverlayFromMount()
		h.renderCompositeOnMain()
		ovrB, ok := findNode("dev-pill-override-badge")
		if !ok || ovrB.W <= 0 {
			t.Fatalf("expected dev-pill-override-badge visible when scrub active, ok=%v bounds=%+v", ok, ovrB)
		}
		st.ActiveTab.Set(devtools.TabElements)
		clickMain(ovrB)
		if st.ActiveTab.Peek() != devtools.TabPerf {
			t.Fatalf("expected Override Badge click to jump to TabPerf during scrub, got %v", st.ActiveTab.Peek())
		}
		st.SetScrubLimit(-1, -1)
	})
}

func TestCanvasInspectorBoxPadFlexGapClipAuditAndHUD(t *testing.T) {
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
	for _, n := range tv.View.DevTreeSnapshot() {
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
	for _, n := range tv.View.DevTreeSnapshot() {
		if n.TestID == "dev-inspector-hud" {
			hudBounds = n.Bounds
		}
	}
	if !(hudBounds.Y >= rowNode.Bounds.Y+rowNode.Bounds.H) {
		t.Fatalf("expected HUD to auto-flip below top-edge element, got %+v", hudBounds)
	}
}

func TestMountManagerThreeTargetHotSwitchFullScreenAndFallback(t *testing.T) {
	prevDisplays := mock.Displays
	mock.Displays = []driver.Display{{
		ID:       1,
		Primary:  true,
		Bounds:   driver.Rect{X: 0, Y: 0, Width: 1600, Height: 1000},
		WorkArea: driver.Rect{X: 0, Y: 25, Width: 1600, Height: 975},
	}}
	t.Cleanup(func() { mock.Displays = prevDisplays })

	// Case A: AttachedPanelSupported = true -> hot-switching all 3 targets + FullScreen fallback & restore.
	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "MountTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{
			Title:  "Parent",
			X:      120,
			Y:      100,
			Width:  640,
			Height: 480,
		}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.win.Show()
		h.renderCompositeOnMain()
	})
	parentWin := mockB.Windows()[0]

	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cli.Close()

	// 1. MountInWindow -> renders animated split drawer inside overlay, strict input bounds.
	var mc ctl.MountConfig
	if err := cli.DoJSON(`dev-mount set {"mode":"in_window","edge":"bottom","open":true,"height":220}`, &mc); err != nil {
		t.Fatalf("dev-mount in_window: %v", err)
	}
	if mc.Mode != ctl.MountInWindow || !mc.Open || len(mockB.Windows()) != 1 {
		t.Fatalf("unexpected in_window state: mc=%+v wins=%d", mc, len(mockB.Windows()))
	}
	h.onMainSync(func() {
		h.renderCompositeOnMain()
		if !h.overlay.ContainsChromePoint(320, 420) {
			t.Fatal("expected point inside bottom drawer to be captured by overlay")
		}
		if h.overlay.ContainsChromePoint(320, 40) {
			t.Fatal("expected point in upper app region to pass through outside drawer")
		}
	})

	// 2. Hot-switch to MountAttachedPanel -> non-activating panel + CompanionTracker sync on move/resize.
	if err := cli.DoJSON(`dev-mount set {"mode":"attached_panel","edge":"right","open":true,"width":340,"height":480}`, &mc); err != nil {
		t.Fatalf("dev-mount attached_panel: %v", err)
	}
	if len(mockB.Windows()) != 2 {
		t.Fatalf("expected 2 windows (parent + attached panel), got %d", len(mockB.Windows()))
	}
	panelWin := mockB.Windows()[1]
	if !panelWin.Opts.Panel || !panelWin.Opts.AttachedPanel || panelWin.Opts.Parent != h.win {
		t.Fatalf("unexpected attached panel options: %+v", panelWin.Opts)
	}
	if !panelWin.IsVisible() || panelWin.IsFocused() {
		t.Fatalf("attached panel must be visible and non-activating: vis=%v focused=%v", panelWin.IsVisible(), panelWin.IsFocused())
	}
	wantPanelB := driver.Rect{X: 120 + 640 + 2, Y: 100, Width: 340, Height: 480}
	if panelWin.Bounds() != wantPanelB {
		t.Fatalf("initial attached panel bounds = %+v, want %+v", panelWin.Bounds(), wantPanelB)
	}

	// Move/resize parent -> CompanionTracker updates attached panel bounds!
	h.onMainSync(func() {
		parentWin.SetBounds(driver.Rect{X: 200, Y: 140, Width: 700, Height: 500})
		parentWin.H.Moved()
		parentWin.H.Resized()
	})
	wantMovedB := driver.Rect{X: 200 + 700 + 2, Y: 140, Width: 340, Height: 500}
	if panelWin.Bounds() != wantMovedB {
		t.Fatalf("attached panel did not follow parent move/resize: got=%+v want=%+v", panelWin.Bounds(), wantMovedB)
	}

	// Enter Full Screen -> hides panel & flips to MountInWindow; Exit Full Screen -> restores panel!
	h.onMainSync(func() {
		parentWin.H.EnteredFullScreen()
		h.renderCompositeOnMain()
	})
	if panelWin.IsVisible() || !h.overlay.inWindowOpen {
		t.Fatalf("expected panel hidden and inWindowOpen=true during Full Screen, got panelVis=%v inWin=%v", panelWin.IsVisible(), h.overlay.inWindowOpen)
	}
	h.onMainSync(func() {
		parentWin.H.LeftFullScreen()
		h.renderCompositeOnMain()
	})
	if !panelWin.IsVisible() || panelWin.IsFocused() || h.overlay.inWindowOpen {
		t.Fatalf("expected panel restored inactive and inWindowOpen=false after Full Screen exit, got panelVis=%v focused=%v inWin=%v",
			panelWin.IsVisible(), panelWin.IsFocused(), h.overlay.inWindowOpen)
	}

	// 3. Hot-switch to MountDetachedWindow -> closes attached panel, opens independent OS window.
	if err := cli.DoJSON(`dev-mount set {"mode":"detached_window","open":true,"width":520,"height":620}`, &mc); err != nil {
		t.Fatalf("dev-mount detached_window: %v", err)
	}
	if !panelWin.IsClosed() || len(mockB.Windows()) != 3 {
		t.Fatalf("expected attached panel closed and 3rd detached window created, panelClosed=%v wins=%d", panelWin.IsClosed(), len(mockB.Windows()))
	}
	detWin := mockB.Windows()[2]
	if detWin.Opts.AttachedPanel || detWin.Opts.Panel || !detWin.Opts.Surface || !detWin.IsVisible() {
		t.Fatalf("unexpected detached window state: opts=%+v vis=%v", detWin.Opts, detWin.IsVisible())
	}

	// Close DevTools -> detached window closes cleanly.
	h.CloseDevTools()
	if !detWin.IsClosed() {
		t.Fatal("expected CloseDevTools to close detached window")
	}

	// Case B: AttachedPanelSupported = false -> ApplyMount falls back cleanly to MountInWindow.
	mockB2 := mock.New()
	mockB2.AttachedPanelSupported = false
	h2, err := New(Config{Backend: mockB2, Addr: "127.0.0.1:0", GPUPref: "software", AlwaysShowPill: true})
	if err != nil {
		t.Fatalf("host.New 2: %v", err)
	}
	defer h2.Close()
	resolved, err := h2.ApplyMount(ctl.MountConfig{Mode: ctl.MountAttachedPanel, Open: true})
	if err != nil || resolved.Mode != ctl.MountInWindow {
		t.Fatalf("expected unsupported ApplyMount(attached_panel) to fall back to in_window, got (%+v, %v)", resolved, err)
	}
}

func TestDrawOrderScrubFilteringAndAtlasStats(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "ScrubTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	const W, H = 200, 120
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Scrub", Width: W, Height: H}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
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

func TestAttachedPanelUsesFramelessNonMovableWingOptions(t *testing.T) {
	prevDisplays := mock.Displays
	mock.Displays = []driver.Display{{
		ID:       1,
		Primary:  true,
		Bounds:   driver.Rect{X: 0, Y: 0, Width: 1600, Height: 1000},
		WorkArea: driver.Rect{X: 0, Y: 25, Width: 1600, Height: 975},
	}}
	t.Cleanup(func() { mock.Displays = prevDisplays })

	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "WingOptionsTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{
			Title:  "Parent",
			X:      100,
			Y:      80,
			Width:  640,
			Height: 480,
		}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.win.Show()
	})

	if _, err := h.ApplyMount(ctl.MountConfig{
		Mode:   ctl.MountAttachedPanel,
		Edge:   "right",
		Open:   true,
		Width:  360,
		Height: 640,
	}); err != nil {
		t.Fatalf("ApplyMount attached_panel: %v", err)
	}

	wins := mockB.Windows()
	if len(wins) != 2 {
		t.Fatalf("expected 2 windows, got %d", len(wins))
	}
	wing := wins[1]
	o := wing.Opts
	if !o.Frameless || o.CornerRadius != 10 || !o.HasShadow || !o.Resizable ||
		o.Closable || o.Minimizable || o.Maximizable || o.Movable ||
		!o.Panel || !o.AttachedPanel || o.Parent != h.win ||
		!o.UseContentSize || o.MinSize != (driver.Size{Width: 300, Height: 360}) {
		t.Fatalf("unexpected attached wing WindowOptions: %+v", o)
	}
	wantBounds := driver.Rect{X: 100 + 640 + 2, Y: 80, Width: 360, Height: 480}
	if wing.Bounds() != wantBounds {
		t.Fatalf("attached wing bounds = %+v, want %+v (Gap=2 flush wing)", wing.Bounds(), wantBounds)
	}

	if _, err := h.ApplyMount(ctl.MountConfig{
		Mode:   ctl.MountDetachedWindow,
		Open:   true,
		Width:  520,
		Height: 640,
	}); err != nil {
		t.Fatalf("ApplyMount detached_window: %v", err)
	}
	wins = mockB.Windows()
	if len(wins) != 3 {
		t.Fatalf("expected 3rd detached window, got %d", len(wins))
	}
	det := wins[2].Opts
	if det.Frameless || !det.Closable || !det.Minimizable || !det.Movable || !det.Resizable || det.AttachedPanel || det.Panel {
		t.Fatalf("unexpected detached WindowOptions: %+v", det)
	}
}

func TestAttachedWingManualResizePersistsAcrossParentDrag(t *testing.T) {
	prevDisplays := mock.Displays
	mock.Displays = []driver.Display{{
		ID:       1,
		Primary:  true,
		Bounds:   driver.Rect{X: 0, Y: 0, Width: 1600, Height: 900},
		WorkArea: driver.Rect{X: 0, Y: 25, Width: 1600, Height: 875},
	}}
	t.Cleanup(func() { mock.Displays = prevDisplays })

	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		GPUPref:        "software",
		AppName:        "WingResizeTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Main", X: 100, Y: 80, Width: 640, Height: 480}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.win.SetBounds(driver.Rect{X: 100, Y: 80, Width: 640, Height: 480})
	})

	if _, err := h.ApplyMount(ctl.MountConfig{
		Mode:   ctl.MountAttachedPanel,
		Edge:   "right",
		Open:   true,
		Width:  360,
		Height: 640,
	}); err != nil {
		t.Fatalf("ApplyMount attached_panel: %v", err)
	}

	wins := mockB.Windows()
	if len(wins) != 2 {
		t.Fatalf("expected 2 windows, got %d", len(wins))
	}
	wing := wins[1]

	// User manually resizes the wing's width AND height, then drags the parent window.
	h.onMainSync(func() {
		cur := wing.Bounds()
		cur.Width = 490
		cur.Height = 360
		wing.SetBounds(cur)
	})

	// Simulate dragging parent window via SetBounds + OnParentMovedOrResized.
	h.onMainSync(func() {
		h.win.SetBounds(driver.Rect{X: 220, Y: 130, Width: 640, Height: 480})
		h.mount.OnParentMovedOrResized()
	})

	got := wing.Bounds()
	want := driver.Rect{X: 220 + 640 + 2, Y: 130, Width: 490, Height: 360}
	if got != want {
		t.Fatalf("after parent drag wing reset manual size: got %+v, want %+v", got, want)
	}
	cfg := h.mount.config()
	if cfg.Width != 490 || cfg.Height != 360 {
		t.Fatalf("mountManager config did not persist manual size 490x360: %+v", cfg)
	}
}

func TestPickerHoverIsZeroUpstreamIPC(t *testing.T) {
	mockB := mock.New()
	var clockMu sync.Mutex
	now := time.Unix(1700000000, 0)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	nodes := []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", TestID: "root", Bounds: geom.RectF{X: 0, Y: 0, W: 450, H: 400}, Visible: true},
		{ID: 2, Parent: 1, Kind: "Row", TestID: "panel", Bounds: geom.RectF{X: 30, Y: 30, W: 320, H: 220}, Visible: true},
		{ID: 3, Parent: 2, Kind: "Box", TestID: "deep-btn", Bounds: geom.RectF{X: 60, Y: 60, W: 120, H: 80}, Visible: true},
		{ID: 4, Parent: 2, Kind: "Scope", TestID: "btn-scope", Bounds: geom.RectF{X: 60, Y: 60, W: 120, H: 80}, Visible: true},
		{ID: 5, Kind: "Scope", TestID: "outer-scope", Bounds: geom.RectF{X: 500, Y: 420, W: 120, H: 80}, Visible: true},
	}

	var cmdMu sync.Mutex
	var cmds []string
	recordCmd := func(name string) {
		cmdMu.Lock()
		cmds = append(cmds, name)
		cmdMu.Unlock()
	}
	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			recordCmd("tree")
			return nodes, nil
		},
		"pick": func(args []string, _ string) (any, error) {
			recordCmd("pick " + strings.Join(args, " "))
			return nodes, nil
		},
		"highlight": func(args []string, _ string) (any, error) {
			recordCmd("highlight " + strings.Join(args, " "))
			return map[string]any{"ok": true}, nil
		},
	})
	defer upSrv.Close()

	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          t.TempDir(),
		GPUPref:         "software",
		AppName:         "ZeroIPCPicker",
		AlwaysShowPill:  true,
		NowFn:           nowFn,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Picker", Width: 800, Height: 600}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.renderCompositeOnMain()
	})
	mw := mockB.Windows()[0]

	st := h.Store()
	if err := st.RefreshTreeSync(); err != nil {
		t.Fatalf("RefreshTreeSync: %v", err)
	}
	cmdMu.Lock()
	cmds = nil
	cmdMu.Unlock()

	h.onMainSync(func() {
		st.SetPickerActive(true)
		h.renderCompositeOnMain()
	})

	// Dispatch 50 PointerMove events over nested nodes and verify deepest concrete match
	// (concrete Box #3 beats Scope #4 and Row #2; Scope #5 matches only when no concrete node hits).
	for i := 0; i < 50; i++ {
		h.onMainSync(func() {
			advance(40 * time.Millisecond)
			switch i % 3 {
			case 0:
				x := 80.0 + float64(i%10)*2
				y := 90.0 + float64(i%5)*2
				mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: x, Y: y})
				if got := st.HoveredNodeID.Peek(); got != 3 {
					t.Fatalf("step %d (%v,%v): expected deepest concrete node 3 (not Scope 4), got %d", i, x, y, got)
				}
			case 1:
				x := 260.0 + float64(i%10)*2
				y := 180.0 + float64(i%5)*2
				mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: x, Y: y})
				if got := st.HoveredNodeID.Peek(); got != 2 {
					t.Fatalf("step %d (%v,%v): expected Row node 2, got %d", i, x, y, got)
				}
			default:
				x := 520.0 + float64(i%10)*2
				y := 450.0 + float64(i%5)*2
				mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: x, Y: y})
				if got := st.HoveredNodeID.Peek(); got != 5 {
					t.Fatalf("step %d (%v,%v): expected fallback Scope node 5, got %d", i, x, y, got)
				}
			}
		})
	}

	// Give any async worker a chance to flush so we prove zero upstream pick/highlight happened.
	time.Sleep(30 * time.Millisecond)
	cmdMu.Lock()
	gotCmds := append([]string(nil), cmds...)
	cmdMu.Unlock()
	for _, c := range gotCmds {
		if strings.HasPrefix(c, "pick") || strings.HasPrefix(c, "highlight") {
			t.Fatalf("expected 0 upstream pick/highlight calls during 50 PointerMoves, got %q (all=%v)", c, gotCmds)
		}
	}
}

func TestDevToolsRefreshDoesNotBlockMainThread(t *testing.T) {
	mockB := mock.New()
	var (
		cmdMu      sync.Mutex
		cmds       []string
		treeCalls  atomic.Int32
		auditCalls atomic.Int32
	)
	nodes := []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", TestID: "root", Bounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600}, Visible: true},
		{ID: 2, Parent: 1, Kind: "Box", TestID: "card", Bounds: geom.RectF{X: 20, Y: 20, W: 200, H: 100}, Visible: true},
	}

	slowHandler := func(name string, payload any) ctl.RawCommandHandler {
		return func(_ []string, _ string) (any, error) {
			time.Sleep(50 * time.Millisecond)
			cmdMu.Lock()
			cmds = append(cmds, name)
			cmdMu.Unlock()
			return payload, nil
		}
	}

	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			time.Sleep(50 * time.Millisecond)
			treeCalls.Add(1)
			cmdMu.Lock()
			cmds = append(cmds, "tree")
			cmdMu.Unlock()
			return nodes, nil
		},
		ctl.CmdAuditLayout: func(_ []string, _ string) (any, error) {
			time.Sleep(50 * time.Millisecond)
			auditCalls.Add(1)
			cmdMu.Lock()
			cmds = append(cmds, ctl.CmdAuditLayout)
			cmdMu.Unlock()
			return ctl.AuditLayoutResult{NodeCount: len(nodes)}, nil
		},
		ctl.CmdAuditIdle:    slowHandler(ctl.CmdAuditIdle, ctl.AuditIdleResult{Idle: true}),
		ctl.CmdNodeOverride: slowHandler(ctl.CmdNodeOverride, ctl.NodeOverrideResult{}),
		"env":               slowHandler("env", devtools.EnvState{Dark: true, Scale: 1}),
		"motion":            slowHandler("motion", map[string]any{"time_scale": 1.0}),
		"overlay":           slowHandler("overlay", map[string]string{"overlay": "off"}),
		"token":             slowHandler("token", devtools.TokenState{}),
		"frames":            slowHandler("frames", []probe.FrameRecord{}),
	})
	defer upSrv.Close()

	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          t.TempDir(),
		GPUPref:         "software",
		AppName:         "NonBlockingTest",
		AlwaysShowPill:  true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Async", Width: 800, Height: 600}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.renderCompositeOnMain()
	})

	st := h.Store()
	var openElapsed time.Duration
	var openErr error
	h.onMainSync(func() {
		start := time.Now()
		openErr = h.OpenDevTools()
		openElapsed = time.Since(start)
	})
	if openErr != nil {
		t.Fatalf("OpenDevTools: %v", openErr)
	}
	if openElapsed >= 5*time.Millisecond {
		t.Fatalf("OpenDevTools blocked main thread for %v (want <5ms)", openElapsed)
	}

	// Verify Store mutation methods also return immediately without blocking main thread.
	h.onMainSync(func() {
		start := time.Now()
		st.SelectNode(2)
		_ = st.SetEnv("dark=false")
		if d := time.Since(start); d >= 5*time.Millisecond {
			t.Fatalf("SelectNode/SetEnv blocked main thread for %v (want <5ms)", d)
		}
	})

	// Coalesce burst of rapid RefreshMaskTree requests while worker is busy.
	h.mount.scheduleRefresh(devtools.RefreshMaskTree)
	h.mount.scheduleRefresh(devtools.RefreshMaskTree)
	h.mount.scheduleRefresh(devtools.RefreshMaskTree)

	// Wait for async data (both tree and audit-layout) to arrive via coalesced worker + postMain.
	waitDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDeadline) {
		if st.NodeCount() == len(nodes) && st.SnapshotAuditLayout().NodeCount == len(nodes) && !st.LastSyncTime().IsZero() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.NodeCount() != len(nodes) {
		t.Fatalf("expected async Store.Nodes=%d, got %d", len(nodes), st.NodeCount())
	}
	if st.SnapshotAuditLayout().NodeCount != len(nodes) {
		t.Fatalf("expected async AuditLayout.NodeCount=%d, got %d", len(nodes), st.SnapshotAuditLayout().NodeCount)
	}

	// Opening TabElements must only have fetched tree + audit-layout (not frames/env/motion/overlay/audit-idle).
	if auditCalls.Load() == 0 || treeCalls.Load() == 0 {
		t.Fatalf("expected tree (%d) and audit-layout (%d) calls", treeCalls.Load(), auditCalls.Load())
	}
	if treeCalls.Load() > 3 {
		t.Fatalf("expected coalesced worker to keep tree calls small (<=3), got %d", treeCalls.Load())
	}
}

func TestStoreRefreshForTabSelectivityAndAsyncDispatch(t *testing.T) {
	var mu sync.Mutex
	var cmds []string
	rec := func(line string) {
		mu.Lock()
		cmds = append(cmds, line)
		mu.Unlock()
	}
	cli := &testStubDevClient{onCmd: rec}
	st := devtools.NewStore(cli)

	// 1. TabElements (no overrides): fetches ONLY tree + audit-layout.
	if err := st.RefreshForTab(devtools.TabElements); err != nil {
		t.Fatalf("RefreshForTab(TabElements): %v", err)
	}
	mu.Lock()
	gotElem := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	if len(gotElem) != 2 || gotElem[0] != "tree" || gotElem[1] != ctl.CmdAuditLayout {
		t.Fatalf("TabElements fetched %v, want [tree audit-layout]", gotElem)
	}

	// 2. TabPerf: fetches ONLY frames + jank-bundle + frame-capture list.
	if err := st.RefreshForTab(devtools.TabPerf); err != nil {
		t.Fatalf("RefreshForTab(TabPerf): %v", err)
	}
	mu.Lock()
	gotPerf := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	if len(gotPerf) != 3 || gotPerf[0] != "frames 0" || gotPerf[1] != ctl.CmdJankBundle+" 16" || gotPerf[2] != ctl.CmdFrameCapture+" list" {
		t.Fatalf("TabPerf fetched %v, want [frames 0, jank-bundle 16, frame-capture list]", gotPerf)
	}

	// 3. TabVault: fetches ONLY vault + tokens.
	if err := st.RefreshForTab(devtools.TabVault); err != nil {
		t.Fatalf("RefreshForTab(TabVault): %v", err)
	}
	mu.Lock()
	gotVault := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	if len(gotVault) != 2 || gotVault[0] != ctl.CmdVault+" list" || gotVault[1] != "token list" {
		t.Fatalf("TabVault fetched %v, want [vault list, token list]", gotVault)
	}

	// 4. TabControls: fetches env + motion + overlay + explain-input + token + audit-layout + audit-idle + vault.
	if err := st.RefreshForTab(devtools.TabControls); err != nil {
		t.Fatalf("RefreshForTab(TabControls): %v", err)
	}
	mu.Lock()
	gotCtrl := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	for _, forbidden := range []string{"tree", "frames 0", ctl.CmdFrameCapture} {
		for _, c := range gotCtrl {
			if strings.HasPrefix(c, forbidden) {
				t.Fatalf("TabControls unexpectedly fetched %q (all=%v)", c, gotCtrl)
			}
		}
	}
}

type testStubDevClient struct {
	onCmd func(string)
}

func (c *testStubDevClient) Command(line string) (ctl.Response, error) {
	if c.onCmd != nil {
		c.onCmd(line)
	}
	return ctl.Response{OK: true}, nil
}

func (c *testStubDevClient) DoJSON(line string, _ any) error {
	_, err := c.Command(line)
	return err
}

func (c *testStubDevClient) Capabilities() (ctl.Capabilities, error) {
	return ctl.Capabilities{LiveHost: true}, nil
}

func TestInWindowSashResizesDrawerSmoothlyWithoutUpstreamRPC(t *testing.T) {
	mockB := mock.New()
	var upCalls atomic.Int32
	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			upCalls.Add(1)
			return []ui.DevNodeInfo{}, nil
		},
	})
	defer upSrv.Close()

	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          t.TempDir(),
		GPUPref:         "software",
		AppName:         "SashTest",
		AlwaysShowPill:  true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Sash", Width: 800, Height: 600}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.renderCompositeOnMain()
	})
	mw := mockB.Windows()[0]

	if _, err := h.ApplyMount(ctl.MountConfig{
		Mode:   ctl.MountInWindow,
		Edge:   "bottom",
		Open:   true,
		Height: 260,
	}); err != nil {
		t.Fatalf("ApplyMount: %v", err)
	}
	// Let initial open refresh finish, then reset counter.
	time.Sleep(50 * time.Millisecond)
	upCalls.Store(0)

	var sashBounds geom.RectF
	h.onMainSync(func() {
		h.renderCompositeOnMain()
		for _, n := range h.overlay.view.DevTreeSnapshot() {
			if n.TestID == "dev-inwindow-sash" {
				sashBounds = n.Bounds
				break
			}
		}
	})
	if sashBounds.W <= 0 || sashBounds.H != 4 {
		t.Fatalf("expected 4px dev-inwindow-sash, got %+v", sashBounds)
	}

	// Drag sash upward by 80px -> height grows from 260 to 340, clamped <= 450 (75% of 600), min >= 220.
	sx := sashBounds.X + sashBounds.W*0.5
	sy := sashBounds.Y + sashBounds.H*0.5
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: sx, Y: sy, Timestamp: 10 * time.Millisecond})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: sx, Y: sy, Button: 0, Clicks: 1, Timestamp: 20 * time.Millisecond})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: sx, Y: sy - 80, Timestamp: 36 * time.Millisecond})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: sx, Y: sy - 400, Timestamp: 52 * time.Millisecond})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: sx, Y: sy - 400, Button: 0, Timestamp: 68 * time.Millisecond})
		h.renderCompositeOnMain()
	})

	gotH := h.Store().Mount.Peek().Height
	if gotH != 450 {
		t.Fatalf("expected sash drag clamped to 75%% viewport (450), got %d", gotH)
	}
	if upCalls.Load() != 0 {
		t.Fatalf("expected 0 upstream RPCs during in-window sash drag, got %d", upCalls.Load())
	}
	_ = fmt.Sprintf("verified sash drag height=%d", gotH)
}

type renderCountRenderer struct {
	renders  atomic.Int32
	presents atomic.Int32
	bufAge   int
}

func (r *renderCountRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendSoftware, MaxInFlight: 1}
}
func (r *renderCountRenderer) BufferAge() int                    { return r.bufAge }
func (r *renderCountRenderer) Resize(_, _ int, _ float32) error  { return nil }
func (r *renderCountRenderer) SetResidency(driver.ResidencyTier) {}
func (r *renderCountRenderer) Destroy()                          {}
func (r *renderCountRenderer) Render(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	r.renders.Add(1)
	return gpu.FrameStats{}, nil
}
func (r *renderCountRenderer) Present() error {
	r.presents.Add(1)
	return nil
}

func TestSurfaceFrameSinglePresentAndStationaryPillNeedsRender(t *testing.T) {
	mockB := mock.New()
	now := time.Unix(1700000000, 0)
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "SinglePresentTest",
		AlwaysShowPill: true,
		NowFn:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	spyR := &renderCountRenderer{bufAge: 1}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "SinglePresent", Width: 640, Height: 480}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.renderer.Destroy()
		h.renderer = spyR
		h.appPlan = scene.FramePlan{Viewport: image.Rect(0, 0, 640, 480), Scale: 1}
		h.hasAppFrame.Store(true)
		h.renderCompositeOnMain()
	})
	mw := mockB.Windows()[0]

	if spyR.presents.Load() != 1 {
		t.Fatalf("expected 1 initial present, got %d", spyR.presents.Load())
	}
	if h.overlay.NeedsRender(now) {
		t.Fatal("expected stationary persistent idle pill NeedsRender=false")
	}

	// Stationary pill + !needClient -> SurfaceFrame skips redundant render/present.
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	if spyR.presents.Load() != 1 {
		t.Fatalf("expected stationary SurfaceFrame to skip present (still 1), got %d", spyR.presents.Load())
	}

	// Attach client session and arm clientRequestedFrame -> SurfaceFrame forwards to client WITHOUT double-rendering stale appPlan!
	cConn, sConn := net.Pipe()
	t.Cleanup(func() { _ = cConn.Close() })
	sess := &clientSession{
		h:        h,
		conn:     sConn,
		writer:   proto.NewFrameWriter(sConn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}
	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	h.activeSess = sess
	h.sessMu.Unlock()
	t.Cleanup(sess.close)

	gotFrame := make(chan driver.SurfaceEvent, 8)
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgSurfaceEvent {
				if msg, err := proto.DecodeSurfaceEvent(raw); err == nil && msg.Event.Kind == driver.SurfaceFrame {
					gotFrame <- msg.Event
				}
			}
		}
	}()

	h.onMainSync(func() {
		h.clientRequestedFrame.Store(true)
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	select {
	case <-gotFrame:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for forwarded SurfaceFrame")
	}
	if spyR.presents.Load() != 1 || spyR.renders.Load() != 1 {
		t.Fatalf("expected 0 extra renders/presents on SurfaceFrame with needClient=true, got renders=%d presents=%d",
			spyR.renders.Load(), spyR.presents.Load())
	}

	// Occlusion guard: when occluded after firstSent, renderCompositeOnMain skips Present and arms needPresentOnShow;
	// SurfaceShown clears needPresentOnShow and presents once.
	h.onMainSync(func() {
		mw.Surface().(*mock.Surface).SetOccluded(true)
		h.renderCompositeOnMain()
	})
	if !h.needPresentOnShow || spyR.presents.Load() != 1 {
		t.Fatalf("expected needPresentOnShow=true and presents=1 while occluded, got needPresent=%v presents=%d",
			h.needPresentOnShow, spyR.presents.Load())
	}
	h.onMainSync(func() {
		mw.Surface().(*mock.Surface).SetOccluded(false)
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	})
	if h.needPresentOnShow || spyR.presents.Load() != 2 {
		t.Fatalf("expected SurfaceShown to clear needPresentOnShow and present once (2), got needPresent=%v presents=%d",
			h.needPresentOnShow, spyR.presents.Load())
	}
}

func TestChromeInspectorSelectedDoesNotMaskAndScrollClearsHover(t *testing.T) {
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
	mockB := mock.New()
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "ScrollHoverClearTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "ScrollTest", Width: 640, Height: 480}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		hst := h.Store()
		hst.Nodes = []ui.DevNodeInfo{n1}
		hst.NodeByID = map[uint64]ui.DevNodeInfo{1: n1}
		hst.HoverNode(1)
		h.renderCompositeOnMain()
	})
	if h.Store().HoveredNodeID.Peek() != 1 {
		t.Fatalf("expected HoveredNodeID=1 before scroll, got %d", h.Store().HoveredNodeID.Peek())
	}
	mw := mockB.Windows()[0]
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerScroll, X: 100, Y: 100, DY: -20})
	})
	if h.Store().HoveredNodeID.Peek() != 0 {
		t.Fatalf("expected PointerScroll to clear HoveredNodeID to 0, got %d", h.Store().HoveredNodeID.Peek())
	}
}

func TestPillDiagButtonOpensControlsAndWakesExternalDevSurf(t *testing.T) {
	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "DiagBtnWakeTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Main", Width: 800, Height: 600}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.win.Show()
	})

	// Seed AuditLayout warning without jank -> pill shows clickable dev-pill-diag-btn ("Warn 1").
	st := h.Store()
	h.onMainSync(func() {
		st.AuditLayout = ctl.AuditLayoutResult{
			NodeCount: 1,
			Issues:    []ctl.LayoutIssue{{Kind: "overflow", NodeID: 1}},
		}
		h.syncOverlayFromMount()
		h.renderCompositeOnMain()
	})

	var diagB geom.RectF
	var diagLabel string
	h.onMainSync(func() {
		for _, n := range h.overlay.view.DevTreeSnapshot() {
			if n.TestID == "dev-pill-diag-btn" {
				diagB = n.Bounds
				diagLabel = n.Label
				break
			}
		}
	})
	if diagB.W <= 0 || diagLabel != "Open diagnostics" {
		t.Fatalf("expected visible dev-pill-diag-btn, got bounds=%+v label=%q", diagB, diagLabel)
	}

	// Click dev-pill-diag-btn -> opens DevTools on TabControls (where Audit Issues lives) and opens external wing!
	mw := mockB.Windows()[0]
	h.onMainSync(func() {
		cx := diagB.X + diagB.W*0.5
		cy := diagB.Y + diagB.H*0.5
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: cx, Y: cy, Timestamp: h.overlay.nowDur()})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
	})
	if !h.mount.isOpen() || st.ActiveTab.Peek() != devtools.TabControls {
		t.Fatalf("expected clicking dev-pill-diag-btn to open TabControls, got open=%v tab=%v", h.mount.isOpen(), st.ActiveTab.Peek())
	}

	// Verify external devSurf requested an immediate frame on open, then wakes on postRefreshDone.
	if len(mockB.Windows()) < 2 {
		t.Fatalf("expected external DevTools wing window, got %d windows", len(mockB.Windows()))
	}
	devMockSurf := mockB.Windows()[1].Surface().(*mock.Surface)
	var openedWithFrame bool
	h.onMainSync(func() {
		openedWithFrame = devMockSurf.Frame()
	})
	if !openedWithFrame {
		t.Fatal("expected openExternalWindowOnMain to request an immediate frame on devSurf")
	}

	prevRev := st.Rev.Peek()
	h.mount.postRefreshDone(nil, true)
	wakeDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(wakeDeadline) && st.Rev.Peek() == prevRev {
		time.Sleep(5 * time.Millisecond)
	}
	if st.Rev.Peek() == prevRev {
		t.Fatal("expected postRefreshDone to bump store rev")
	}
	var wokeOnRefresh bool
	h.onMainSync(func() {
		wokeOnRefresh = devMockSurf.Frame()
	})
	if !wokeOnRefresh {
		t.Fatal("expected postRefreshDone to wake external devSurf via RequestFrame(probe.WakeDirty)")
	}
}

func TestEarlyFrameAckBeforePresentAndRefreshRate(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "EarlyAckTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	ackBeforePresent := make(chan bool, 1)
	presentGate := make(chan struct{})
	presentEntered := make(chan struct{})
	r := &blockingPresentRenderer{
		entered: presentEntered,
		gate:    presentGate,
	}

	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "EarlyAck", Width: 200, Height: 120}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		mockSurf := mockB.Windows()[0].Surface().(*mock.Surface)
		mockSurf.SetRefreshRate(120)
		if hz := h.detectRefreshRate(); hz != 120 {
			t.Fatalf("detectRefreshRate = %v, want 120", hz)
		}
		if m := h.captureMetricsOnMain(); m.RefreshRate != 120 {
			t.Fatalf("captureMetricsOnMain.RefreshRate = %v, want 120", m.RefreshRate)
		}
		h.renderer.Destroy()
		h.renderer = r
		h.lastPresentNS = 123456
	})

	cConn, err := proto.Dial(h.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cConn.Close()
	fw := proto.NewFrameWriter(cConn)
	fr := proto.NewFrameReader(cConn)
	helloPayload, _ := json.Marshal(proto.Hello{Version: proto.ProtocolVersion, PID: 1, AppName: "t"})
	if err := fw.WriteFrame(proto.MsgHello, helloPayload); err != nil {
		t.Fatalf("WriteFrame Hello: %v", err)
	}
	kind, raw, err := fr.ReadFrame()
	if err != nil || kind != proto.MsgHelloAck {
		t.Fatalf("ReadFrame HelloAck: kind=%v err=%v", kind, err)
	}
	ack, err := proto.DecodeJSON[proto.HelloAck](raw)
	if err != nil {
		t.Fatalf("Decode HelloAck: %v", err)
	}
	if ack.HostMonoNS <= 0 {
		t.Fatalf("expected positive HostMonoNS in HelloAck, got %d", ack.HostMonoNS)
	}
	if ack.RefreshRate != 120 {
		t.Fatalf("expected HelloAck.RefreshRate=120 from surface, got %v", ack.RefreshRate)
	}

	// Build an inline frame payload and send MsgFrameReady while Present() blocks on presentGate.
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	plan := sc.Compile(image.Rect(0, 0, 200, 120), 1, 0)
	var sw gpu.StreamWriter
	frameBytes, encErr := sw.EncodeFrame(nil, plan, gpu.Resources{}, true)
	if encErr != nil {
		t.Fatalf("EncodeFrame: %v", encErr)
	}
	readyBytes := proto.EncodeFrameReady(proto.FrameReady{
		WinID:    1,
		FrameSeq: 1,
		Slot:     -1,
		ByteLen:  uint32(len(frameBytes)),
		Width:    200,
		Height:   120,
		Scale:    1,
		Full:     true,
		Payload:  frameBytes,
	})
	go func() {
		kind, ackRaw, err := fr.ReadFrame()
		if err != nil || kind != proto.MsgFrameAck {
			ackBeforePresent <- false
			return
		}
		fAck, err := proto.DecodeFrameAck(ackRaw)
		ackBeforePresent <- (err == nil && fAck.FrameSeq == 1 && fAck.PresentNS == 123456)
	}()

	if err := fw.WriteFrame(proto.MsgFrameReady, readyBytes); err != nil {
		t.Fatalf("WriteFrame FrameReady: %v", err)
	}
	<-presentEntered
	select {
	case ok := <-ackBeforePresent:
		if !ok {
			t.Fatal("FrameAck had unexpected payload")
		}
	case <-time.After(time.Second):
		close(presentGate)
		t.Fatal("FrameAck did not arrive BEFORE blocking Present() completed")
	}
	close(presentGate)
}

type blockingPresentRenderer struct {
	entered     chan struct{}
	enteredOnce sync.Once
	gate        chan struct{}
}

func (r *blockingPresentRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendSoftware, MaxInFlight: 1}
}
func (r *blockingPresentRenderer) BufferAge() int                    { return 1 }
func (r *blockingPresentRenderer) Resize(_, _ int, _ float32) error  { return nil }
func (r *blockingPresentRenderer) SetResidency(driver.ResidencyTier) {}
func (r *blockingPresentRenderer) Destroy()                          {}
func (r *blockingPresentRenderer) Render(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, nil
}
func (r *blockingPresentRenderer) Present() error {
	r.enteredOnce.Do(func() { close(r.entered) })
	<-r.gate
	return nil
}

func makeLayerGPU(tx, ty float32) scene.LayerGPU {
	return scene.LayerGPU{
		Transform: scene.Transform2D{1, 0, 0, 1, tx, ty},
		Opacity:   1,
		Flags:     uint16(scene.LayerGPUFlagVisible),
	}
}

func TestResolveLiveNodeGeometryScrollNestedStickyAndPortal(t *testing.T) {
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

type damageRecordRenderer struct {
	inner       gpu.Renderer
	mu          sync.Mutex
	damageUnion []image.Rectangle
	residency   driver.ResidencyTier
}

func (r *damageRecordRenderer) Caps() gpu.Caps { return r.inner.Caps() }
func (r *damageRecordRenderer) BufferAge() int { return r.inner.BufferAge() }
func (r *damageRecordRenderer) Present() error { return r.inner.Present() }
func (r *damageRecordRenderer) Resize(w, h int, s float32) error {
	return r.inner.Resize(w, h, s)
}
func (r *damageRecordRenderer) SetResidency(t gpu.ResidencyTier) {
	r.mu.Lock()
	r.residency = t
	r.mu.Unlock()
	r.inner.SetResidency(t)
}
func (r *damageRecordRenderer) Destroy() { r.inner.Destroy() }
func (r *damageRecordRenderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	r.mu.Lock()
	r.damageUnion = append(r.damageUnion, plan.DamageUnion)
	r.mu.Unlock()
	return r.inner.Render(plan, res)
}

func TestOverlayTripleBufferDamageRepairHistory(t *testing.T) {
	mockB := mock.New()
	now := time.Unix(1700000000, 0)
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "TripleBufferRepair",
		AlwaysShowPill: false,
		NowFn:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	var rec *damageRecordRenderer
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Repair", Width: 640, Height: 480}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		rec = &damageRecordRenderer{inner: h.renderer}
		h.renderer = rec

		vp := image.Rect(0, 0, 640, 480)
		h.appPlan = scene.FramePlan{
			Viewport: vp,
			Scale:    1,
			Primitives: []scene.Primitive{
				scene.InlineRectPrimitive(0, 0, 0, 640, 480, [4]float32{}, 0, premulRGBA(255, 255, 255, 255)),
			},
			Layers:         []scene.LayerGPU{{Transform: scene.IdentityTransform(), ClipBounds: [4]float32{0, 0, 640, 480}, Opacity: 1, Flags: scene.LayerGPUFlagVisible}},
			LayerPaintRank: []uint16{0},
			Params:         []scene.ParamEntry{{}},
			Batches:        []scene.DrawBatch{{Range: scene.SlabRange{Start: 0, Count: 1}, Shader: scene.ShaderSDF}},
			BatchBounds:    []geom.RectF{{X: 0, Y: 0, W: 640, H: 480}},
			SlabDirty:      []scene.SlabRange{{Start: 0, Count: 1}},
			LayerDirty:     []scene.ParamRange{{Start: 0, Count: 1}},
			LayersDirty:    true,
		}
		h.hasAppFrame.Store(true)
	})

	st := h.Store()
	nRoot := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true}
	nA := ui.DevNodeInfo{ID: 2, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 20, W: 100, H: 40}, Visible: true}
	nB := ui.DevNodeInfo{ID: 3, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 200, W: 100, H: 40}, Visible: true}
	nC := ui.DevNodeInfo{ID: 4, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 380, W: 100, H: 40}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{nRoot, nA, nB, nC}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: nRoot, 2: nA, 3: nB, 4: nC}

	h.onMainSync(func() {
		st.SetPickerActive(true)
		st.HoverNode(2) // Frame 1: overlay at nA
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		st.HoverNode(3) // Frame 2: move to nB (repairs nA)
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		st.HoverNode(4) // Frame 3: move to nC (must repair BOTH nA and nB!)
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		st.SetPickerActive(false)
		st.HoverNode(0) // Frame 4: hide overlay (must repair all 3: nA, nB, nC)
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		// Frames 5-7: idle frames drain prevOverlayRects to empty.
		for i := 0; i < 3; i++ {
			h.appPlanFresh = false
			h.appPlan.DamageUnion = image.Rectangle{}
			h.renderCompositeOnMain()
		}
	})

	rec.mu.Lock()
	unions := append([]image.Rectangle(nil), rec.damageUnion...)
	rec.mu.Unlock()
	if len(unions) < 7 {
		t.Fatalf("expected 7 rendered frames, got %d", len(unions))
	}
	// Frame 4 (index 3) turned overlay off -> union must cover nA (y<=20) AND nC (y>=420).
	f4 := unions[3]
	if !(f4.Min.Y <= 20 && f4.Max.Y >= 420) {
		t.Fatalf("Frame 4 repair union = %v, want span covering nA..nC (MinY<=20 && MaxY>=420)", f4)
	}
	// Frame 7 (index 6) after 3 idle frames must have drained to empty repair damage.
	if f7 := unions[6]; !f7.Empty() {
		t.Fatalf("expected Frame 7 repair union to drain to empty after 3 frames, got %v", f7)
	}
}

func TestFocusAndSurfaceShownRecoverStrandedClientFrameAndPickerWake(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "RecoveryWake",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Wake", Width: 640, Height: 480}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
		h.hasAppFrame.Store(true)
	})
	mw := mockB.Windows()[0]

	cConn, sConn := net.Pipe()
	t.Cleanup(func() { _ = cConn.Close() })
	sess := &clientSession{
		h:        h,
		conn:     sConn,
		writer:   proto.NewFrameWriter(sConn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}
	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	h.activeSess = sess
	h.sessMu.Unlock()
	t.Cleanup(sess.close)

	var evMu sync.Mutex
	var forwarded []proto.SurfaceEventMsg
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgSurfaceEvent {
				if msg, err := proto.DecodeSurfaceEvent(raw); err == nil {
					evMu.Lock()
					forwarded = append(forwarded, msg)
					evMu.Unlock()
				}
			}
		}
	}()

	// 1. Stranded clientRequestedFrame + Occluded=false must clamp ResidencyTier1B -> Active,
	// and SurfaceShown must synthesize a recovery SurfaceFrame to Process B even when hasAppFrame=true.
	h.onMainSync(func() {
		h.clientRequestedFrame.Store(true)
		h.applySurfaceOpOnMain(sess, proto.SurfaceOp{Kind: proto.SurfOpSetResidency, Residency: driver.ResidencyTier1B})
	})
	ms := h.surf.(*mock.Surface)
	if ms.Residency() != driver.ResidencyActive {
		t.Fatalf("SurfOpSetResidency clamped = %v, want ResidencyActive while unoccluded + frame requested", ms.Residency())
	}

	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	})
	deadlineShown := time.Now().Add(time.Second)
	gotRecoveryFrame := false
	for time.Now().Before(deadlineShown) && !gotRecoveryFrame {
		evMu.Lock()
		for _, m := range forwarded {
			if m.Event.Kind == driver.SurfaceFrame {
				gotRecoveryFrame = true
				break
			}
		}
		evMu.Unlock()
		if !gotRecoveryFrame {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !gotRecoveryFrame {
		t.Fatal("expected SurfaceShown to synthesize recovery SurfaceFrame when clientRequestedFrame was stranded")
	}

	// 2. Exiting Picker on PointerDown must swallow matching PointerUp (no leak to Process B).
	evMu.Lock()
	forwarded = nil
	evMu.Unlock()

	st := h.Store()
	nRoot := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true}
	nBtn := ui.DevNodeInfo{ID: 2, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 50, Y: 50, W: 120, H: 40}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{nRoot, nBtn}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: nRoot, 2: nBtn}

	h.onMainSync(func() {
		st.SetPickerActive(true)
		h.renderCompositeOnMain()
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, Button: 0, X: 80, Y: 70})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, Button: 0, X: 80, Y: 70})
	})

	if st.PickerActive.Peek() {
		t.Fatal("expected Picker to exit on PointerDown")
	}
	evMu.Lock()
	for _, m := range forwarded {
		if m.Event.Kind == driver.PointerDown || m.Event.Kind == driver.PointerUp {
			t.Fatalf("expected no leaked PointerDown/PointerUp to Process B when exiting Picker, got %+v", m.Event.Kind)
		}
	}
	evMu.Unlock()
}

func TestPinnedFlexOverlayAndExplicitAuditOutlinesRenderAndClipLive(t *testing.T) {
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
	mockB := mock.New()
	var clockMu sync.Mutex
	now := time.Unix(1700000000, 0)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	var frameCmds atomic.Int32
	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"frames": func(_ []string, _ string) (any, error) {
			frameCmds.Add(1)
			return []probe.FrameRecord{{Seq: 1, Frame: 1, Total: 4 * time.Millisecond}}, nil
		},
	})
	defer upSrv.Close()

	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          t.TempDir(),
		GPUPref:         "software",
		AppName:         "LivePerfStream",
		AlwaysShowPill:  true,
		NowFn:           nowFn,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "PerfStream", Width: 640, Height: 480}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
	})

	st := h.Store()
	if err := h.OpenDevTools(); err != nil {
		t.Fatalf("OpenDevTools: %v", err)
	}

	// On TabElements: maybeStreamPerfOnMain must NOT trigger perf refresh.
	frameCmds.Store(0)
	h.onMainSync(func() {
		st.ActiveTab.Set(devtools.TabElements)
		advance(200 * time.Millisecond)
		h.maybeStreamPerfOnMain(nowFn().UnixNano())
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
		advance(200 * time.Millisecond)
		h.maybeStreamPerfOnMain(nowFn().UnixNano())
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
		advance(40 * time.Millisecond) // < 100ms throttle window -> skipped
		h.maybeStreamPerfOnMain(nowFn().UnixNano())
	})
	time.Sleep(30 * time.Millisecond)
	if frameCmds.Load() != 1 {
		t.Fatalf("expected throttled call (<100ms) to skip, got frameCmds=%d", frameCmds.Load())
	}

	h.onMainSync(func() {
		advance(120 * time.Millisecond) // >= 100ms -> allowed
		h.maybeStreamPerfOnMain(nowFn().UnixNano())
	})
	waitFrames(2)

	// Paused or non-Live must NOT trigger streaming.
	st.PerfRecording.Set(false)
	h.onMainSync(func() {
		advance(200 * time.Millisecond)
		h.maybeStreamPerfOnMain(nowFn().UnixNano())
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

	mockB := mock.New()
	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          t.TempDir(),
		GPUPref:         "software",
		AppName:         "PillJankTest",
		AlwaysShowPill:  true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-done
	})

	dl := time.Now().Add(2 * time.Second)
	for time.Now().Before(dl) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Main", Width: 800, Height: 600}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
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
		for _, n := range h.overlay.view.DevTreeSnapshot() {
			if n.TestID == "dev-pill-diag-btn" {
				diagB = n.Bounds
				break
			}
		}
	})
	if diagB.W <= 0 {
		t.Fatalf("expected clickable dev-pill-diag-btn for Jank, got %+v", diagB)
	}

	mw := mockB.Windows()[0]
	h.onMainSync(func() {
		cx := diagB.X + diagB.W*0.5
		cy := diagB.Y + diagB.H*0.5
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: cx, Y: cy, Timestamp: h.overlay.nowDur()})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
	})

	if !h.mount.isOpen() || st.ActiveTab.Peek() != devtools.TabPerf || st.SelectedJankSeq.Peek() != 404 {
		t.Fatalf("expected Jank pill click to open TabPerf with SelectedJankSeq=404, got open=%v tab=%v seq=%d",
			h.mount.isOpen(), st.ActiveTab.Peek(), st.SelectedJankSeq.Peek())
	}
}

func TestScrubReplaysFrozenCaptureIDBlocksLiveScrollAndExitsOnEsc(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend:        mockB,
		Addr:           "127.0.0.1:0",
		CtlAddr:        "127.0.0.1:0",
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "FrozenScrubTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-done
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	const W, H = 200, 120
	var cap1ID uint64
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "Frozen", Width: W, Height: H}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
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
	mw := mockB.Windows()[0]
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
		for _, n := range h.overlay.view.DevTreeSnapshot() {
			if n.TestID == "dev-scrub-canvas-banner" {
				hasBanner = true
				break
			}
		}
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
	mockB := mock.New()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "ScrollPreArmTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-done
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Title: "ScrollPreArm", Width: 320, Height: 240}, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
	})

	cConn, sConn := net.Pipe()
	t.Cleanup(func() { _ = cConn.Close() })
	sess := &clientSession{
		h:        h,
		conn:     sConn,
		writer:   proto.NewFrameWriter(sConn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}
	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	h.activeSess = sess
	h.sessMu.Unlock()
	t.Cleanup(sess.close)

	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			if _, _, err := fr.ReadFrame(); err != nil {
				return
			}
		}
	}()

	mw := mockB.Windows()[0]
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
