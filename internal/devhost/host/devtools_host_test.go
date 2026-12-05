package host

import (
	"image"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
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
			renderCanvasInspector(c, st, 640, 480, false, false)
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
			renderCanvasInspector(c, st, 640, 480, true, false)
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
	wantPanelB := driver.Rect{X: 120 + 640 + 8, Y: 100, Width: 340, Height: 480}
	if panelWin.Bounds() != wantPanelB {
		t.Fatalf("initial attached panel bounds = %+v, want %+v", panelWin.Bounds(), wantPanelB)
	}

	// Move/resize parent -> CompanionTracker updates attached panel bounds!
	h.onMainSync(func() {
		parentWin.SetBounds(driver.Rect{X: 200, Y: 140, Width: 700, Height: 500})
		parentWin.H.Moved()
		parentWin.H.Resized()
	})
	wantMovedB := driver.Rect{X: 200 + 700 + 8, Y: 140, Width: 340, Height: 500}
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
