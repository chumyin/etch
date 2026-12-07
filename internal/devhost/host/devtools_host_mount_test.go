package host

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

func TestPill20SegmentsBadgeTogglePickerAndOverride(t *testing.T) {
	t.Parallel()
	clk := newTestClock(t)
	h, _, mw := newTestHostWithWindow(t, Config{
		CtlAddr:        "127.0.0.1:0",
		AppName:        "Pill20Test",
		AlwaysShowPill: true,
		NowFn:          clk.Now,
	}, proto.CreateWindow{Title: "Pill20Test", Width: 800, Height: 600})
	h.onMainSync(func() {
		h.renderCompositeOnMain()
	})

	// Attach mock client session to verify Picker Mode intercepts events without forwarding.
	_, evLog := attachMockClientEventLog(t, h)

	var badgeB, pickB geom.RectF
	var hasOvr bool
	h.onMainSync(func() {
		n1, ok1 := overlayFindNode(t, h, "dev-pill-etch-badge")
		n2, ok2 := overlayFindNode(t, h, "dev-pill-picker-toggle")
		_, hasOvr = overlayFindNode(t, h, "dev-pill-override-badge")
		if !ok1 || !ok2 {
			t.Fatalf("missing Pill 2.0 segments: badge=%v picker=%v", ok1, ok2)
		}
		badgeB = n1.Bounds
		pickB = n2.Bounds
	})
	if hasOvr {
		t.Fatal("expected Override Badge hidden when no scrub/env/motion override is active")
	}

	// 1. Click Etch Badge -> opens DevTools, click again -> closes DevTools.
	h.onMainSync(func() {
		overlayClick(t, h, mw, badgeB)
		h.renderCompositeOnMain()
	})
	if !h.mount.isOpen() {
		t.Fatal("expected Etch Badge click to open DevTools")
	}
	h.onMainSync(func() {
		n, _ := overlayFindNode(t, h, "dev-pill-etch-badge")
		overlayClick(t, h, mw, n.Bounds)
		h.renderCompositeOnMain()
	})
	if h.mount.isOpen() {
		t.Fatal("expected second Etch Badge click to close DevTools")
	}

	// 2. Click Picker Toggle -> activates Canvas Picker Mode; Esc cancels without forwarding to app.
	h.onMainSync(func() {
		n, _ := overlayFindNode(t, h, "dev-pill-picker-toggle")
		pickB = n.Bounds
		overlayClick(t, h, mw, pickB)
		h.renderCompositeOnMain()
	})
	if !h.Store().PickerActive.Peek() {
		t.Fatal("expected Picker Toggle click to enable PickerActive")
	}

	// Move pointer inside app area -> intercepted by picker, zero events forwarded to app.
	// Verify pick throttling (delta < 4 DIPs or < 33ms skips pick).
	h.onMainSync(func() {
		clk.Advance(50 * time.Millisecond)
		outMove := mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 120, Y: 140})
		if h.mount.picker.allowPickMove(121, 141, clk.Now()) {
			t.Fatal("expected delta < 4 DIPs to be throttled")
		}
		if h.mount.picker.allowPickMove(140, 160, clk.Now()) {
			t.Fatal("expected move within 33ms throttle interval to be skipped")
		}
		clk.Advance(35 * time.Millisecond)
		if !h.mount.picker.allowPickMove(140, 160, clk.Now()) {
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
	if leaked := len(evLog.snapshot(true)); leaked != 0 {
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

		clk.Advance(50 * time.Millisecond)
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
		ovrNode, ok := overlayFindNode(t, h, "dev-pill-override-badge")
		if !ok || ovrNode.Bounds.W <= 0 {
			t.Fatalf("expected dev-pill-override-badge visible when scrub active, ok=%v bounds=%+v", ok, ovrNode.Bounds)
		}
		st.ActiveTab.Set(devtools.TabElements)
		overlayClick(t, h, mw, ovrNode.Bounds)
		if st.ActiveTab.Peek() != devtools.TabPerf {
			t.Fatalf("expected Override Badge click to jump to TabPerf during scrub, got %v", st.ActiveTab.Peek())
		}
		st.SetScrubLimit(-1, -1)
	})
}

func TestMountManagerThreeTargetHotSwitchFullScreenAndFallback(t *testing.T) {
	setMockPrimaryDisplay(t, 1600, 1000)

	// Case A: AttachedPanelSupported = true -> hot-switching all 3 targets + FullScreen fallback & restore.
	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, _, parentWin := newTestHostWithWindow(t, Config{
		Backend:        mockB,
		CtlAddr:        "127.0.0.1:0",
		AppName:        "MountTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Parent", X: 120, Y: 100, Width: 640, Height: 480})
	h.onMainSync(func() {
		h.win.Show()
		h.renderCompositeOnMain()
	})

	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cli.Close()

	// 1. MountInWindow -> renders animated split drawer inside overlay, strict input bounds.
	var mc ctl.MountConfig
	if err := cli.DoJSON(`mount set {"mode":"in_window","edge":"bottom","open":true,"height":220}`, &mc); err != nil {
		t.Fatalf("mount in_window: %v", err)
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
	if err := cli.DoJSON(`mount set {"mode":"attached_panel","edge":"right","open":true,"width":340,"height":480}`, &mc); err != nil {
		t.Fatalf("mount attached_panel: %v", err)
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
	if err := cli.DoJSON(`mount set {"mode":"detached_window","open":true,"width":520,"height":620}`, &mc); err != nil {
		t.Fatalf("mount detached_window: %v", err)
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

func TestAttachedPanelUsesFramelessNonMovableWingOptions(t *testing.T) {
	setMockPrimaryDisplay(t, 1600, 1000)

	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, _, _ := newTestHostWithWindow(t, Config{
		Backend:        mockB,
		CtlAddr:        "127.0.0.1:0",
		AppName:        "WingOptionsTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Parent", X: 100, Y: 80, Width: 640, Height: 480})
	h.onMainSync(func() {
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
	setMockPrimaryDisplay(t, 1600, 900)

	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, _, _ := newTestHostWithWindow(t, Config{
		Backend:        mockB,
		CtlAddr:        "127.0.0.1:0",
		AppName:        "WingResizeTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Main", X: 100, Y: 80, Width: 640, Height: 480})

	h.onMainSync(func() {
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

func TestInWindowSashResizesDrawerSmoothlyWithoutUpstreamRPC(t *testing.T) {
	t.Parallel()
	var upCalls atomic.Int32
	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			upCalls.Add(1)
			return []ui.DevNodeInfo{}, nil
		},
	})
	defer upSrv.Close()

	h, _, mw := newTestHostWithWindow(t, Config{
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		AppName:         "SashTest",
		AlwaysShowPill:  true,
	}, proto.CreateWindow{Title: "Sash", Width: 800, Height: 600})
	h.onMainSync(func() {
		h.renderCompositeOnMain()
	})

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
		if n, ok := overlayFindNode(t, h, "dev-inwindow-sash"); ok {
			sashBounds = n.Bounds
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

func TestPillDiagButtonOpensControlsAndWakesExternalDevSurf(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, _, mw := newTestHostWithWindow(t, Config{
		Backend:        mockB,
		CtlAddr:        "127.0.0.1:0",
		AppName:        "DiagBtnWakeTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Main", Width: 800, Height: 600})
	h.onMainSync(func() {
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
		if n, ok := overlayFindNode(t, h, "dev-pill-diag-btn"); ok {
			diagB = n.Bounds
			diagLabel = n.Label
		}
	})
	if diagB.W <= 0 || diagLabel != "Open diagnostics" {
		t.Fatalf("expected visible dev-pill-diag-btn, got bounds=%+v label=%q", diagB, diagLabel)
	}

	// Click dev-pill-diag-btn -> opens DevTools on TabControls (where Audit Issues lives) and opens external wing!
	h.onMainSync(func() {
		overlayClick(t, h, mw, diagB)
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

func TestPillL2WarningsBadgeAndClickToJump(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	h, _, mw := newTestHostWithWindow(t, Config{
		Backend:        mockB,
		CtlAddr:        "127.0.0.1:0",
		AppName:        "L2WarnPillTest",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Main", Width: 800, Height: 600})
	h.onMainSync(func() {
		h.win.Show()
	})

	st := h.Store()
	h.onMainSync(func() {
		st.Warnings = ctl.DevWarningsResult{
			Warnings: []ctl.DevDiagnostic{{
				Code:     "DUPLICATE_KEY",
				Severity: "warn",
				Message:  "duplicate key in sibling group",
				Callsite: "app.go:42",
				NodeID:   2,
				Count:    1,
			}},
			Total: 1,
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
		t.Fatalf("expected visible dev-pill-diag-btn for L2 warnings, got bounds=%+v", diagB)
	}

	h.onMainSync(func() {
		overlayClick(t, h, mw, diagB)
	})
	if !h.mount.isOpen() || st.ActiveTab.Peek() != devtools.TabControls {
		t.Fatalf("expected clicking dev-pill-diag-btn to open TabControls, got open=%v tab=%v", h.mount.isOpen(), st.ActiveTab.Peek())
	}
	if st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("expected SelectedNodeID=2 from L2 warning jump, got %d", st.SelectedNodeID.Peek())
	}
}
