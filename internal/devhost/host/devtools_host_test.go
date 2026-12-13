package host

import (
	"fmt"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/ui"
)

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting: %s", msg)
}

func openMockWindowsCount(b *mock.Backend) int {
	n := 0
	for _, w := range b.Windows() {
		if w != nil && !w.IsClosed() {
			n++
		}
	}
	return n
}

func toggleShortcutEvent() driver.SurfaceEvent {
	mods := input.ModCtrl | input.ModShift
	if runtime.GOOS == "darwin" {
		mods = input.ModSuper | input.ModAlt
	}
	return driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyI, Mods: mods}
}

func TestDevToolsHostFullE2EMountsTabsPickerOverrideScrubAndVault(t *testing.T) {
	rec := probe.Default()
	prevMask := rec.Mask()
	rec.SetMask(probe.MaskAll)
	defer rec.SetMask(prevMask)

	upAddr := shortSocketAddr(t)
	t.Setenv("ETCH_PROBE_ADDR", upAddr)
	upSrv, err := ctl.StartEnv(rec)
	if err != nil || upSrv == nil {
		t.Fatalf("ctl.StartEnv upstream: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	mockB := mock.New()
	mockB.AttachedPanelSupported = true
	shmDir := t.TempDir()

	// Process B upstream ui.View (automatically registers L2/L1 ctl handlers on upSrv).
	appSW := software.NewRenderer(360, 220, 1)
	defer appSW.Destroy()
	appView := uibridge.NewHeadlessView(appSW, 360, 220, 1, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Px(360)).H(ui.Px(220)).PadAll(12).Gap(8).Body(func() {
			ui.Box(c).TestID("hero-card").W(ui.Px(200)).H(ui.Px(90)).Bg(ui.Hex(0x2d2c3b)).Radius(8).
				OnClick(func(*ui.InputEvent) {})
			ui.Text(c, "Hello Lavender", ui.TextStyle{Size: 13}).TestID("hero-title")
		})
	}, ui.ViewOptions{}).(*ui.View)
	defer appView.Detach()
	appView.Dev().SetDiagnostics(true)
	_, _ = uibridge.StepFrame(appView, 16*time.Millisecond, 16*time.Millisecond)

	var heroID uint64
	waitUntil(t, 2*time.Second, func() bool {
		var nodes []ui.DevNodeInfo
		cl, err := ctl.Dial(upSrv.Addr())
		if err != nil {
			return false
		}
		_ = cl.DoJSON("tree", &nodes)
		_ = cl.Close()
		for _, n := range nodes {
			if n.TestID == "hero-card" {
				heroID = uint64(n.ID)
				return true
			}
		}
		return false
	}, "hero-card DevNode from app view")
	if heroID == 0 {
		t.Fatal("expected Process B hero-card DevNode")
	}

	liveHost, err := New(Config{
		Backend:         mockB,
		Addr:            shortSocketAddr(t),
		CtlAddr:         shortSocketAddr(t),
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          shmDir,
		GPUPref:         "software",
		AppName:         "HostFullE2E",
		ShowDiff:        true,
		AlwaysShowPill:  true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErr := make(chan error, 1)
	go func() { hostErr <- liveHost.Run() }()
	defer func() {
		liveHost.Quit()
		<-hostErr
	}()

	// Connect Process B #1 client and create persistent window + Vault state + ETCHFRM2 frame.
	cli1 := client.NewBackend(liveHost.Addr())
	if err := cli1.Init(&noopAppHandler{}, driver.AppOptions{Name: "App1"}); err != nil {
		t.Fatalf("cli1.Init: %v", err)
	}
	win1, err := cli1.NewWindow(&driver.WindowOptions{Title: "App1", Width: 360, Height: 220, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli1.NewWindow: %v", err)
	}
	if err := cli1.StatePut("session:counter", []byte(`{"count":7}`)); err != nil {
		t.Fatalf("StatePut: %v", err)
	}

	rr := client.NewRenderer(win1.Surface().(driver.RenderHost))
	surf := rt.NewSurface(rr, 360, 220, 1)
	enc := rt.NewEncoder()
	txn := surf.BeginScene()
	txn.Gen, txn.LayoutWidth, txn.LayoutHeight, txn.Scale, txn.ClearColor, txn.FullReplace = 1, 360, 220, 1, [4]float32{0.08, 0.09, 0.11, 1}, true
	enc.BeginScene(txn, true)
	item := enc.FillRect(geom.RectF{X: 12, Y: 12, W: 200, H: 90}, [4]float32{}, [4]float32{0.20, 0.22, 0.35, 1}, 0, scene.KindRect, 0)
	enc.TagDevItem(item.Slot, heroID)
	enc.CommitSegment(1, 0, 0, true, false, nil)
	enc.EndScene()
	rr.SetDevItemToNode([]uint64{heroID})
	rr.SetTelemetry(proto.FrameTelemetry{GlyphRunCount: 1, ActiveChannels: 2, ActiveHoverLeases: 1})
	surf.CommitScene(txn)
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame failed: rendered=%v err=%v", rendered, err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		_, _, w, ht, ok := liveHost.LastPixels()
		return ok && w == 360 && ht == 220
	}, "host rendered first ETCHFRM2 frame with overlay pill")

	// 1. Toggle DevTools via keyboard shortcut -> MountAttachedPanel creates companion window.
	if out := liveHost.SurfaceEvent(toggleShortcutEvent()); out != driver.OutcomeHandled {
		t.Fatalf("expected DevTools toggle shortcut handled, got %v", out)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return liveHost.mount.IsOpen() && openMockWindowsCount(mockB) == 2
	}, "AttachedPanel companion window opened")
	for _, mw := range mockB.Windows() {
		if mw.Opts != nil && mw.Opts.Title == "Etch DevTools" {
			if mw.Opacity() != 1 || mw.Opts.Opacity != 1 || !mw.Opts.HasShadow {
				t.Fatalf("AttachedPanel window Opacity=%v Opts.Opacity=%v HasShadow=%v, want (1, 1, true)",
					mw.Opacity(), mw.Opts.Opacity, mw.Opts.HasShadow)
			}
		}
	}

	// Parent Move/Resize keeps AttachedPanel synced cleanly.
	liveHost.Moved()
	liveHost.Resized()

	// Switch to DetachedWindow, then InWindow Drawer via mount set ctl command.
	hostCtl, err := ctl.Dial(liveHost.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial host: %v", err)
	}
	defer hostCtl.Close()

	var mc ctl.MountConfig
	if err := hostCtl.DoJSON(`mount set {"mode":"detached_window","open":true,"width":480,"height":540}`, &mc); err != nil {
		t.Fatalf("mount set detached: %v", err)
	}
	if mc.Mode != ctl.MountDetachedWindow || !mc.Open {
		t.Fatalf("expected detached_window open, got %+v", mc)
	}
	waitUntil(t, 2*time.Second, func() bool {
		for _, mw := range mockB.Windows() {
			if mw.Opts != nil && mw.Opts.Title == "Etch DevTools" && !mw.Opts.Panel && mw.Opacity() == 1 && mw.Opts.HasShadow {
				return true
			}
		}
		return false
	}, "DetachedWindow DevTools opened with Opacity=1 and HasShadow=true")
	if err := hostCtl.DoJSON(`mount set {"mode":"in_window","edge":"bottom","open":true,"width":360,"height":180}`, &mc); err != nil {
		t.Fatalf("mount set in_window: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return openMockWindowsCount(mockB) == 1 && liveHost.mount.Config().Mode == ctl.MountInWindow
	}, "switched cleanly back to InWindow drawer")

	// 2. Render Workbench across ALL 5 tabs against live Process A+B and verify AuditLayout == 0 issues.
	st := liveHost.mount.Store()
	st.RefreshMask(devtools.RefreshMaskAll)
	waitUntil(t, 2*time.Second, func() bool {
		_, ok := st.GetNode(heroID)
		return ok
	}, "devtools.Store loaded upstream hero node")

	wbSW := software.NewRenderer(800, 560, 1)
	defer wbSW.Destroy()
	wbView := uibridge.NewHeadlessView(wbSW, 800, 560, 1, func(c *ui.Ctx) {
		devtools.RenderView(c, st)
	}, ui.ViewOptions{DisableDevControl: true}).(*ui.View)
	defer wbView.Detach()

	for _, tab := range []devtools.TabID{devtools.TabElements, devtools.TabL1, devtools.TabPerf, devtools.TabControls, devtools.TabVault} {
		st.ActiveTab.Set(tab)
		st.RefreshMask(devtools.RefreshMaskTab)
		if tab == devtools.TabPerf {
			for _, sub := range []string{"timeline", "scrubber", "jank", "xray", "pixel", "tasks", "atlas"} {
				st.PerfSubView.Set(sub)
				uibridge.RebuildFrame(wbView)
				_, _ = uibridge.StepFrame(wbView, 16*time.Millisecond, 16*time.Millisecond)
				if rep := uibridge.AuditLayout(wbView); len(rep.Issues) > 0 {
					t.Fatalf("Perf/%s AuditLayout issues: %+v", sub, rep.Issues)
				}
			}
			continue
		}
		if tab == devtools.TabElements {
			for _, lens := range []devtools.TreeLens{devtools.LensL2, devtools.LensL1, devtools.LensL0} {
				st.ActiveLens.Set(lens)
				uibridge.RebuildFrame(wbView)
				_, _ = uibridge.StepFrame(wbView, 16*time.Millisecond, 16*time.Millisecond)
				if rep := uibridge.AuditLayout(wbView); len(rep.Issues) > 0 {
					t.Fatalf("Elements/lens=%v AuditLayout issues: %+v", lens, rep.Issues)
				}
			}
			continue
		}
		uibridge.RebuildFrame(wbView)
		_, _ = uibridge.StepFrame(wbView, 16*time.Millisecond, 16*time.Millisecond)
		if rep := uibridge.AuditLayout(wbView); len(rep.Issues) > 0 {
			t.Fatalf("Tab=%v AuditLayout issues: %+v", tab, rep.Issues)
		}
	}

	// 3. Picker hover + click selects heroID + Esc cancels cleanly.
	liveHost.picker.SetActive(true)
	liveHost.SurfaceEvent(driver.SurfaceEvent{Kind: input.PointerMove, X: 60, Y: 50})
	liveHost.SurfaceEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 60, Y: 50, Button: 1})
	if st.SelectedNodeID.Peek() != heroID || liveHost.picker.Active() {
		t.Fatalf("expected picker click to select heroID=%d and deactivate; selected=%d active=%v", heroID, st.SelectedNodeID.Peek(), liveHost.picker.Active())
	}
	liveHost.picker.SetActive(true)
	liveHost.SurfaceEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	if liveHost.picker.Active() {
		t.Fatal("expected Esc to deactivate HostPicker")
	}

	// 4. Live node override apply + reset round-trip through Host ctlBridge -> Process B.
	op := float32(0.45)
	st.ApplyNodeOverride(ctl.NodeOverridePatch{NodeID: heroID, Opacity: &op})
	waitUntil(t, 2*time.Second, func() bool {
		var nodes []ui.DevNodeInfo
		if err := hostCtl.DoJSON("tree", &nodes); err != nil {
			return false
		}
		for _, n := range nodes {
			if uint64(n.ID) == heroID && n.OverrideActive {
				return true
			}
		}
		return false
	}, "Process B received live override")
	st.ClearNodeOverride(heroID)
	waitUntil(t, 2*time.Second, func() bool {
		var nodes []ui.DevNodeInfo
		if err := hostCtl.DoJSON("tree", &nodes); err != nil {
			return false
		}
		for _, n := range nodes {
			if uint64(n.ID) == heroID && !n.OverrideActive {
				return true
			}
		}
		return false
	}, "Process B cleared live override")

	// 5. Frame capture + .etch-snap bundle export + live scrub & exit.
	var caps []ctl.FrameCaptureSummary
	if err := hostCtl.DoJSON("capture", &caps); err != nil || len(caps) == 0 {
		t.Fatalf("capture failed: err=%v caps=%+v", err, caps)
	}
	snapPath := filepath.Join(t.TempDir(), "host-e2e.etch-snap")
	if err := liveHost.WriteSnapBundle(snapPath); err != nil {
		t.Fatalf("WriteSnapBundle: %v", err)
	}
	if resp, err := hostCtl.Command(fmt.Sprintf("capture scrub %d 1 1", caps[len(caps)-1].CaptureID)); err != nil || !resp.OK {
		t.Fatalf("capture scrub failed: err=%v resp=%+v", err, resp)
	}
	if resp, err := hostCtl.Command("capture exit"); err != nil || !resp.OK {
		t.Fatalf("capture scrub exit failed: err=%v resp=%+v", err, resp)
	}

	// 6. StateVault persistence across Process B disconnect & reconnect.
	cli1.Quit()
	waitUntil(t, 2*time.Second, func() bool { return !liveHost.ActiveClientConnected() }, "Process B #1 disconnected")

	cli2 := client.NewBackend(liveHost.Addr())
	if err := cli2.Init(&noopAppHandler{}, driver.AppOptions{Name: "App2"}); err != nil {
		t.Fatalf("cli2.Init: %v", err)
	}
	defer cli2.Quit()
	gotVault, ok, err := cli2.StateGet("session:counter")
	if err != nil || !ok || string(gotVault) != `{"count":7}` {
		t.Fatalf("expected surviving StateVault entry across reload: ok=%v err=%v val=%q", ok, err, string(gotVault))
	}
}

func TestMountManagerAttachedPanelFallbackWhenUnsupported(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	mockB.AttachedPanelSupported = false
	liveHost, err := New(Config{
		Backend: mockB,
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErr := make(chan error, 1)
	go func() { hostErr <- liveHost.Run() }()
	defer func() {
		liveHost.Quit()
		<-hostErr
	}()

	actual, err := liveHost.mount.SetConfig(ctl.MountConfig{
		Mode:   ctl.MountAttachedPanel,
		Open:   true,
		Width:  360,
		Height: 500,
	})
	if err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	if actual.Mode != ctl.MountInWindow || !actual.Open {
		t.Fatalf("expected MountAttachedPanel to fall back to MountInWindow when unsupported, got %+v", actual)
	}
}

func TestOverlayRouteEventToggleDevToolsNoDeadlock(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	liveHost, err := New(Config{
		Backend: mockB,
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "OverlayDeadlockTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErr := make(chan error, 1)
	go func() { hostErr <- liveHost.Run() }()
	defer func() {
		liveHost.Quit()
		<-hostErr
	}()
	<-liveHost.backendReady

	// Create a persistent host window + mark app frame ready so scheduleOverlayComposite paths run.
	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(&noopAppHandler{}, driver.AppOptions{Name: "OverlayChild"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	defer cli.Quit()
	if _, err := cli.NewWindow(&driver.WindowOptions{Title: "W", Width: 800, Height: 600, Surface: true}, &noopWinHandler{}); err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}
	var btnBounds *ui.DevNodeInfo
	liveHost.runOnMainSafe(func() {
		liveHost.overlay.SetAlwaysShowPill(true)
		liveHost.overlay.Render(800, 600, 1, false, time.Now())
		if liveHost.overlay.view != nil {
			for _, n := range liveHost.overlay.view.Dev().TreeSnapshot() {
				if n.TestID == "dev-pill-etch-badge" {
					cp := n
					btnBounds = &cp
					break
				}
			}
		}
	})
	if btnBounds == nil || btnBounds.Bounds.W <= 0 || btnBounds.Bounds.H <= 0 {
		t.Fatalf("failed to find rendered dev-pill-etch-badge bounds: %+v", btnBounds)
	}

	cx := float64(btnBounds.Bounds.X + btnBounds.Bounds.W/2)
	cy := float64(btnBounds.Bounds.Y + btnBounds.Bounds.H/2)

	done := make(chan struct{})
	go func() {
		defer close(done)
		liveHost.runOnMainSafe(func() {
			liveHost.overlay.RouteEvent(driver.SurfaceEvent{Kind: input.PointerMove, X: cx, Y: cy})
			liveHost.overlay.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1})
			liveHost.overlay.RouteEvent(driver.SurfaceEvent{Kind: input.PointerUp, X: cx, Y: cy, Button: 0, Clicks: 1})
			liveHost.overlay.Render(800, 600, 1, false, time.Now().Add(time.Millisecond))
		})
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock in Overlay.RouteEvent toggling DevTools")
	}

	if !liveHost.mount.Config().Open {
		t.Fatalf("expected DevTools mount Open=true after clicking pill badge, got %+v", liveHost.mount.Config())
	}
}

func TestPillButtonsClickInsideEdgeDockAndRemotePickerE2E(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	liveHost, err := New(Config{
		Backend: mockB,
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "PillAndPickerE2E",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErr := make(chan error, 1)
	go func() { hostErr <- liveHost.Run() }()
	defer func() {
		liveHost.Quit()
		<-hostErr
	}()
	<-liveHost.backendReady

	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(&noopAppHandler{}, driver.AppOptions{Name: "PillPickerChild"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	defer cli.Quit()

	win, err := cli.NewWindow(&driver.WindowOptions{Title: "W", Width: 800, Height: 600, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}
	rr := client.NewRenderer(win.Surface().(driver.RenderHost))
	if rr == nil {
		t.Fatal("client.NewRenderer returned nil")
	}
	defer rr.Destroy()

	// Real ui.View using RemoteRenderer + rt.Surface (without manual SetDevItemToNode).
	surf := rt.NewSurface(rr, 800, 600, 1)
	cardColor := ui.NewState(ui.Hex(0x223344))
	var drawRef *ui.Ref
	var drawTick atomic.Int32
	v := uibridge.NewView(surf, func(c *ui.Ctx) {
		if drawRef == nil {
			drawRef = ui.UseRef(c)
		}
		ui.Col(c).Size(ui.Px(800), ui.Px(600)).Body(func() {
			ui.Scope(c, func(sc *ui.Ctx) {
				ui.Box(sc).TestID("live-card").Pos(20, 30).Size(ui.Px(160), ui.Px(80)).Bg(cardColor.Get(sc))
			})
			ui.Draw(c, func(cv *ui.Canvas, r geom.RectF) {
				alpha := float32(0.5)
				if drawTick.Load() > 0 {
					alpha = 0.9
				}
				cv.FillRect(geom.RectF{X: r.X, Y: r.Y, W: r.W, H: r.H}, ui.RGBA(0.2, 0.7, 0.4, alpha))
			}).Ref(drawRef).TestID("live-draw").Pos(20, 140).Size(ui.Px(120), ui.Px(60))
		})
	}, ui.ViewOptions{}).(*ui.View)
	defer v.Detach()
	v.Dev().SetDiagnostics(true)
	if _, err := uibridge.StepFrame(v, 16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 1: %v", err)
	}
	var cardID, drawID uint64
	for _, n := range v.Dev().TreeSnapshot() {
		if n.TestID == "live-card" {
			cardID = uint64(n.ID)
		} else if n.TestID == "live-draw" {
			drawID = uint64(n.ID)
		}
	}
	if cardID == 0 || drawID == 0 {
		t.Fatalf("failed to find node IDs in TreeSnapshot: card=%d draw=%d", cardID, drawID)
	}

	waitUntil(t, 2*time.Second, func() bool {
		h, ok := liveHost.PickAt(80, 60)
		h2, ok2 := liveHost.PickAt(60, 170)
		return ok && h.Hit && h.NodeID == cardID && ok2 && h2.Hit && h2.NodeID == drawID
	}, "RemoteRenderer transmits DevItemToNode for PickAt")

	// Fast-path retained Scope + RequestDraw leaf updates while devOn is active must preserve DevItemToNode.
	cardColor.Set(ui.Hex(0x445566))
	drawTick.Store(1)
	drawRef.RequestDraw()
	if _, err := uibridge.StepFrame(v, 16*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("StepFrame 2: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		h, ok := liveHost.PickAt(80, 60)
		h2, ok2 := liveHost.PickAt(60, 170)
		return ok && h.Hit && h.NodeID == cardID && ok2 && h2.Hit && h2.NodeID == drawID
	}, "DevItemToNode preserved across fast-path dirty segment emit")

	// Clicking dev-pill-picker-toggle inside EdgeDock must toggle picker active even with small pointer jitter.
	var pickerBtn *ui.DevNodeInfo
	liveHost.runOnMainSafe(func() {
		liveHost.overlay.SetAlwaysShowPill(true)
		liveHost.overlay.Render(800, 600, 1, false, time.Now())
		if liveHost.overlay.view != nil {
			for _, n := range liveHost.overlay.view.Dev().TreeSnapshot() {
				if n.TestID == "dev-pill-picker-toggle" {
					cp := n
					pickerBtn = &cp
					break
				}
			}
		}
	})
	if pickerBtn == nil || pickerBtn.Bounds.W <= 0 || pickerBtn.Bounds.H <= 0 {
		t.Fatalf("failed to find dev-pill-picker-toggle bounds: %+v", pickerBtn)
	}
	px := float64(pickerBtn.Bounds.X + pickerBtn.Bounds.W/2)
	py := float64(pickerBtn.Bounds.Y + pickerBtn.Bounds.H/2)
	liveHost.runOnMainSafe(func() {
		liveHost.overlay.RouteEvent(driver.SurfaceEvent{Kind: input.PointerMove, X: px, Y: py})
		liveHost.overlay.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: px, Y: py, Button: 0, Clicks: 1})
		liveHost.overlay.RouteEvent(driver.SurfaceEvent{Kind: input.PointerUp, X: px + 1, Y: py, Button: 0, Clicks: 1})
	})
	if !liveHost.picker.Active() {
		t.Fatalf("expected HostPicker active=true after clicking dev-pill-picker-toggle inside EdgeDock")
	}

	// SetTextInput(Active: true) must make KeyPressed return OutcomeTextInput on printable keys in --live mode.
	win.Surface().SetTextInput(driver.TextInputState{Active: true})
	waitUntil(t, 2*time.Second, func() bool {
		return liveHost.SurfaceEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyA}) == driver.OutcomeTextInput
	}, "live host KeyPressed OutcomeTextInput while TextInput active")
}

func TestCrossPlatformHostShortcutsXrayBackendAndStandbyHandover(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	liveHost, err := New(Config{
		Backend:        mockB,
		Addr:           shortSocketAddr(t),
		CtlAddr:        shortSocketAddr(t),
		SHMDir:         t.TempDir(),
		GPUPref:        "software",
		AppName:        "XPlatHostTest",
		AlwaysShowPill: true,
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErr := make(chan error, 1)
	go func() { hostErr <- liveHost.Run() }()
	defer func() {
		liveHost.Quit()
		<-hostErr
	}()
	<-liveHost.backendReady

	// 1. Standby error window handover applies real app geometry & copy shortcut works.
	var copiedText string
	liveHost.overlay.mu.Lock()
	origOnCopy := liveHost.overlay.onCopy
	liveHost.overlay.onCopy = func(txt string) { copiedText = txt }
	liveHost.overlay.mu.Unlock()
	liveHost.SetError("Compile Error", "undefined: Foo")
	waitUntil(t, 2*time.Second, func() bool {
		wins := mockB.Windows()
		return len(wins) == 1 && wins[0].Bounds().Width == 900
	}, "standby error window created at 900x600")

	liveHost.runOnMainSafe(func() {
		liveHost.overlay.Render(900, 600, 1, false, time.Now())
		liveHost.overlay.RouteEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyC, Mods: devtools.PrimaryMod()})
	})
	if copiedText != "Compile Error\n\nundefined: Foo" {
		t.Fatalf("expected ModPrimary+C on error card to copy error text, got %q", copiedText)
	}
	liveHost.overlay.mu.Lock()
	liveHost.overlay.onCopy = origOnCopy
	liveHost.overlay.mu.Unlock()
	liveHost.SetSynced(10 * time.Millisecond)

	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(&noopAppHandler{}, driver.AppOptions{Name: "HandoverApp"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	defer cli.Quit()
	win, err := cli.NewWindow(&driver.WindowOptions{
		Title:   "Real App",
		Width:   640,
		Height:  420,
		Center:  true,
		Surface: true,
	}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}
	if win.Handle() != 1 {
		t.Fatalf("standby handover winID = %d, want 1", win.Handle())
	}
	if b := mockB.Windows()[0].ContentBounds(); b.Width != 640 || b.Height != 420 {
		t.Fatalf("standby handover ContentBounds = %+v, want 640x420", b)
	}

	// 2. F12 toggles DevTools open; Ctrl+Shift+C / Cmd+Shift+C toggles picker while open; F12 closes it.
	if out := liveHost.SurfaceEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyF12}); out != driver.OutcomeHandled {
		t.Fatalf("F12 open outcome = %v, want Handled", out)
	}
	if !liveHost.mount.IsOpen() {
		t.Fatal("expected F12 to open DevTools")
	}
	if out := liveHost.SurfaceEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyC, Mods: devtools.PrimaryMod() | input.ModShift}); out != driver.OutcomeHandled || !liveHost.picker.Active() {
		t.Fatalf("inspector shortcut while DevTools open: outcome=%v active=%v", out, liveHost.picker.Active())
	}
	liveHost.picker.SetActive(false)
	if out := liveHost.SurfaceEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyF12}); out != driver.OutcomeHandled {
		t.Fatalf("F12 close outcome = %v, want Handled", out)
	}
	if liveHost.mount.IsOpen() {
		t.Fatal("expected second F12 to close DevTools")
	}

	// 3. Resolved backend is reported cleanly on status, xray, and audit parity.
	pkt := sampleScenePacket(1)
	raw := proto.EncodeETCHFRM2(&pkt)
	if _, ok := liveHost.handleFrame(proto.FrameReady{WinID: 1, Slot: -1, ByteLen: uint32(len(raw)), FrameSeq: 1}, raw); !ok {
		t.Fatal("handleFrame failed")
	}

	hostCtl, err := ctl.Dial(liveHost.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer hostCtl.Close()

	var st struct {
		Runtime *ctl.RuntimeInfo `json:"runtime"`
	}
	if err := hostCtl.DoJSON("status", &st); err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Runtime == nil || st.Runtime.Backend != "software" || st.Runtime.Surfaces != 1 {
		t.Fatalf("unexpected status.Runtime: %+v", st.Runtime)
	}

	var xb ctl.XrayBundle
	if err := hostCtl.DoJSON(ctl.CmdXray, &xb); err != nil {
		t.Fatalf("xray: %v", err)
	}
	if xb.Backend != "software" || xb.Surfaces != 1 {
		t.Fatalf("unexpected xray bundle backend/surfaces: %+v", xb)
	}

	var parity ctl.AuditParityResult
	if err := hostCtl.DoJSON(ctl.CmdAudit+" parity", &parity); err != nil {
		t.Fatalf("audit parity: %v", err)
	}
	if !parity.OK || parity.Backend != "software" {
		t.Fatalf("unexpected audit parity result: %+v", parity)
	}
}
