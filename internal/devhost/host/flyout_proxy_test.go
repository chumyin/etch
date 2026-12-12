package host

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/internal/rt"
)

type spyFlyoutHandler struct {
	mu          sync.Mutex
	surfaceEvs  []driver.SurfaceEvent
	movedCount  atomic.Int32
	closedCount atomic.Int32
	closedCh    chan struct{}
	closeOnce   sync.Once
}

func newSpyFlyoutHandler() *spyFlyoutHandler {
	return &spyFlyoutHandler{closedCh: make(chan struct{})}
}

func (s *spyFlyoutHandler) ShouldClose() bool { return true }
func (s *spyFlyoutHandler) Closed() {
	s.closedCount.Add(1)
	s.closeOnce.Do(func() { close(s.closedCh) })
}
func (s *spyFlyoutHandler) Focused()            {}
func (s *spyFlyoutHandler) Blurred()            {}
func (s *spyFlyoutHandler) MenuItemClicked(int) {}
func (s *spyFlyoutHandler) Resized()            {}
func (s *spyFlyoutHandler) Moved()              { s.movedCount.Add(1) }
func (s *spyFlyoutHandler) Minimized()          {}
func (s *spyFlyoutHandler) Restored()           {}
func (s *spyFlyoutHandler) Maximized()          {}
func (s *spyFlyoutHandler) Unmaximized()        {}
func (s *spyFlyoutHandler) EnteredFullScreen()  {}
func (s *spyFlyoutHandler) LeftFullScreen()     {}
func (s *spyFlyoutHandler) TitleBarChanged()    {}
func (s *spyFlyoutHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	s.mu.Lock()
	s.surfaceEvs = append(s.surfaceEvs, ev)
	s.mu.Unlock()
	return driver.OutcomeHandled
}

func (s *spyFlyoutHandler) countSurfaceKind(kind driver.SurfaceEventKind) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, ev := range s.surfaceEvs {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

func TestFlyoutWindowProxyingParentChainRenderEventsAndReloadCleanup(t *testing.T) {
	t.Parallel()
	mockB := mock.New()

	liveHost, err := New(Config{
		Backend: mockB,
		Addr:    shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "FlyoutProxyE2E",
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

	// --- Session 1 (Process B #1) ---
	cli1 := client.NewBackend(liveHost.Addr())
	if err := cli1.Init(&noopAppHandler{}, driver.AppOptions{Name: "App1"}); err != nil {
		t.Fatalf("cli1.Init: %v", err)
	}
	cli1Done := make(chan error, 1)
	go func() { cli1Done <- cli1.Run() }()

	h1 := newSpyFlyoutHandler()
	w1, err := cli1.NewWindow(&driver.WindowOptions{
		Title: "Primary", Width: 640, Height: 480, Surface: true,
	}, h1)
	if err != nil {
		t.Fatalf("NewWindow primary: %v", err)
	}
	if w1.Handle() != 1 {
		t.Fatalf("primary winID = %d, want 1", w1.Handle())
	}

	// Render primary window frame 1 and capture baseline state.
	rr1 := client.NewRenderer(w1.Surface().(driver.RenderHost))
	surf1 := rt.NewSurface(rr1, 640, 480, 1)
	enc := rt.NewEncoder()
	commitSolid := func(s *rt.Surface, gen uint64, w, h float32, col [4]float32, devNode uint64) {
		txn := s.BeginScene()
		txn.Gen, txn.LayoutWidth, txn.LayoutHeight, txn.Scale, txn.ClearColor, txn.FullReplace = gen, w, h, 1, [4]float32{0.02, 0.02, 0.02, 1}, true
		enc.BeginScene(txn, true)
		item := enc.FillRect(geom.RectF{X: 0, Y: 0, W: float64(w), H: float64(h)}, [4]float32{}, col, 0, scene.KindRect, 0)
		if devNode != 0 {
			enc.TagDevItem(item.Slot, devNode)
		}
		enc.CommitSegment(1, 0, 0, true, false, nil)
		enc.EndScene()
		s.CommitScene(txn)
	}
	rr1.SetDevItemToNode([]uint64{101})
	rr1.SetTelemetry(proto.FrameTelemetry{GlyphRunCount: 7})
	commitSolid(surf1, 1, 640, 480, [4]float32{0.1, 0.2, 0.9, 1}, 101)
	if rendered, err := surf1.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("primary StepFrame failed: rendered=%v err=%v", rendered, err)
	}
	snapsBefore := liveHost.RecordedFrames()
	if snapsBefore != 1 {
		t.Fatalf("expected 1 recorded snap before flyout, got %d", snapsBefore)
	}

	// 1. Create child flyout (WinID == 2, Parent = w1) and grandchild submenu flyout (WinID == 3, Parent = w2).
	h2 := newSpyFlyoutHandler()
	flyout2Opts := &driver.Flyout{
		Anchor:    driver.Rect{X: 40, Y: 60, Width: 100, Height: 28},
		Side:      driver.SideBottom,
		Align:     driver.AlignStart,
		Gap:       4,
		Focusable: true,
		Radius:    8,
		FadeIn:    true,
	}
	w2, err := cli1.NewWindow(&driver.WindowOptions{
		Width: 200, Height: 140, Frameless: true, Transparent: true,
		Parent: w1, Flyout: flyout2Opts, Surface: true,
	}, h2)
	if err != nil {
		t.Fatalf("NewWindow child flyout: %v", err)
	}
	if w2.Handle() != 2 {
		t.Fatalf("child flyout winID = %d, want 2", w2.Handle())
	}
	if w2.IsVisible() {
		t.Fatalf("newly created flyout should start hidden (IsVisible=false)")
	}

	h3 := newSpyFlyoutHandler()
	flyout3Opts := &driver.Flyout{
		Anchor:    driver.Rect{X: 0, Y: 32, Width: 200, Height: 28},
		Side:      driver.SideRight,
		Align:     driver.AlignStart,
		Gap:       2,
		Focusable: true,
		Radius:    8,
	}
	w3, err := cli1.NewWindow(&driver.WindowOptions{
		Width: 160, Height: 90, Frameless: true, Transparent: true,
		Parent: w2, Flyout: flyout3Opts, Surface: true,
	}, h3)
	if err != nil {
		t.Fatalf("NewWindow grandchild flyout: %v", err)
	}
	if w3.Handle() != 3 {
		t.Fatalf("grandchild flyout winID = %d, want 3", w3.Handle())
	}

	// Verify activeWinID stayed on primary window (WinID == 1) and Process A parent chain is intact.
	mockWins := mockB.Windows()
	if len(mockWins) != 3 {
		t.Fatalf("expected 3 mock windows (primary + flyout + submenu), got %d", len(mockWins))
	}
	mw1, mw2, mw3 := mockWins[0], mockWins[1], mockWins[2]
	if mw2.Opts.Flyout == nil || mw2.Opts.Parent != mw1 {
		t.Fatalf("expected mw2.Opts.Flyout != nil and mw2.Opts.Parent == mw1; got flyout=%v parent=%v", mw2.Opts.Flyout, mw2.Opts.Parent)
	}
	if mw3.Opts.Flyout == nil || mw3.Opts.Parent != mw2 {
		t.Fatalf("expected mw3.Opts.Flyout != nil and mw3.Opts.Parent == mw2; got flyout=%v parent=%v", mw3.Opts.Flyout, mw3.Opts.Parent)
	}

	// 2. Verify PlaceFlyout and ShowInactive forward cleanly to Process A's backend window.
	placedFlyout := *flyout2Opts
	placedFlyout.Anchor = driver.Rect{X: 120, Y: 90, Width: 80, Height: 24}
	w2.PlaceFlyout(placedFlyout, driver.Size{Width: 240, Height: 180})
	w2.ShowInactive()
	waitUntil(t, 2*time.Second, func() bool {
		b := mw2.Bounds()
		return mw2.IsVisible() && b.Width == 240 && b.Height == 180
	}, "mw2 PlaceFlyout + ShowInactive applied on Process A")
	waitUntil(t, 2*time.Second, func() bool { return h2.movedCount.Load() >= 1 }, "h2 received Moved event after PlaceFlyout")

	// 3. Render frames on WinID == 2 (and resize viewport) without clobbering WinID == 1 state.
	rr2 := client.NewRenderer(w2.Surface().(driver.RenderHost))
	surf2 := rt.NewSurface(rr2, 240, 180, 1)
	commitSolid(surf2, 1, 240, 180, [4]float32{0.95, 0.2, 0.1, 1}, 202)
	if rendered, err := surf2.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("flyout StepFrame #1 failed: rendered=%v err=%v", rendered, err)
	}
	// Resize flyout viewport and render a 2nd frame to verify child renderer resize path.
	surf2.Resize(260, 200, 1)
	commitSolid(surf2, 2, 260, 200, [4]float32{0.2, 0.9, 0.3, 1}, 202)
	if rendered, err := surf2.StepFrame(16*time.Millisecond, 32*time.Millisecond); !rendered || err != nil {
		t.Fatalf("flyout StepFrame #2 (resized) failed: rendered=%v err=%v", rendered, err)
	}

	// Confirm child renderer exists for WinID == 2 and primary WinID == 1 state is completely intact!
	hasChildRend2, _ := runOnMainResult(liveHost, func() bool {
		cr := liveHost.childRenderers[2]
		return cr != nil && cr.r != nil && cr.w == 260 && cr.h == 200
	})
	if !hasChildRend2 {
		t.Fatalf("expected childRenderers[2] to exist at 260x200")
	}
	if snapsAfter := liveHost.RecordedFrames(); snapsAfter != snapsBefore {
		t.Fatalf("flyout frames must not pollute primary snapRing: before=%d after=%d", snapsBefore, snapsAfter)
	}
	tel1, ok := liveHost.LastTelemetry()
	if !ok || tel1.GlyphRunCount != 7 {
		t.Fatalf("primary LastTelemetry clobbered by flyout: ok=%v tel=%+v", ok, tel1)
	}
	_, _, pw, ph, pok := liveHost.LastPixels()
	if !pok || pw != 640 || ph != 480 {
		t.Fatalf("primary LastPixels clobbered by flyout: ok=%v %dx%d", pok, pw, ph)
	}
	hit, hok := liveHost.PickAt(100, 100)
	if !hok || hit.NodeID != 101 {
		t.Fatalf("primary PickAt clobbered by flyout: ok=%v hit=%+v", hok, hit)
	}

	// 4. Route surface input events & native outside-dismiss close cleanly to WinID == 2.
	mw2.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: 25, Y: 40})
	mw2.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: 25, Y: 40, Button: 0})
	mw2.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeyEscape})
	waitUntil(t, 2*time.Second, func() bool {
		return h2.countSurfaceKind(driver.PointerMove) >= 1 &&
			h2.countSurfaceKind(driver.PointerDown) >= 1 &&
			h2.countSurfaceKind(driver.KeyPressed) >= 1
	}, "h2 received PointerMove + PointerDown + KeyPressed")
	if h1.countSurfaceKind(driver.PointerDown) != 0 || h1.countSurfaceKind(driver.KeyPressed) != 0 {
		t.Fatalf("primary window handler unexpectedly received flyout input events")
	}

	// Simulate native macOS NSPanel outside-click dismiss (ShouldClose + Close on Process A).
	liveHost.runOnMainSafe(func() {
		if mw2.H.ShouldClose() {
			mw2.Close()
		}
	})
	select {
	case <-h2.closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Process B flyout h2.Closed() after native dismiss")
	}
	cleaned2, _ := runOnMainResult(liveHost, func() bool {
		return liveHost.wins[2] == nil && liveHost.childRenderers[2] == nil && liveHost.wins[1] != nil
	})
	if !cleaned2 {
		t.Fatalf("expected WinID 2 and childRenderers[2] cleaned up on native dismiss while WinID 1 remains")
	}
	if h1.closedCount.Load() != 0 {
		t.Fatalf("primary window must NOT receive Closed when flyout dismisses")
	}

	// 5. Render a frame on grandchild WinID == 3, then simulate hot-reload / client swap.
	rr3 := client.NewRenderer(w3.Surface().(driver.RenderHost))
	surf3 := rt.NewSurface(rr3, 160, 90, 1)
	commitSolid(surf3, 1, 160, 90, [4]float32{0.8, 0.8, 0.1, 1}, 303)
	if rendered, err := surf3.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("submenu StepFrame failed: rendered=%v err=%v", rendered, err)
	}
	hasChildRend3, _ := runOnMainResult(liveHost, func() bool {
		return liveHost.wins[3] != nil && liveHost.childRenderers[3] != nil
	})
	if !hasChildRend3 {
		t.Fatalf("expected WinID 3 and childRenderers[3] active before hot reload")
	}

	// Disconnect Process B #1 and connect Process B #2 (hot reload).
	cli1.Quit()
	<-cli1Done

	waitUntil(t, 2*time.Second, func() bool {
		ok, _ := runOnMainResult(liveHost, func() bool {
			return len(liveHost.wins) == 1 && liveHost.wins[1] != nil && len(liveHost.childRenderers) == 0
		})
		return ok
	}, "hot-reload disconnect cleans up orphan WinID > 1 flyouts and childRenderers")

	cli2 := client.NewBackend(liveHost.Addr())
	if err := cli2.Init(&noopAppHandler{}, driver.AppOptions{Name: "App2"}); err != nil {
		t.Fatalf("cli2.Init: %v", err)
	}
	cli2Done := make(chan error, 1)
	go func() { cli2Done <- cli2.Run() }()
	defer func() {
		cli2.Quit()
		<-cli2Done
	}()

	w1Reloaded, err := cli2.NewWindow(&driver.WindowOptions{
		Title: "Primary Reloaded", Width: 640, Height: 480, Surface: true,
	}, newSpyFlyoutHandler())
	if err != nil {
		t.Fatalf("cli2.NewWindow primary: %v", err)
	}
	if w1Reloaded.Handle() != 1 {
		t.Fatalf("reloaded primary winID = %d, want 1 (reused)", w1Reloaded.Handle())
	}

	// Verify opening & showing a fresh flyout AFTER hot reload works even with reusedStartup=true!
	wPostReloadFlyout, err := cli2.NewWindow(&driver.WindowOptions{
		Width: 180, Height: 120, Frameless: true, Transparent: true,
		Parent: w1Reloaded, Flyout: flyout2Opts, Surface: true,
	}, newSpyFlyoutHandler())
	if err != nil {
		t.Fatalf("cli2.NewWindow post-reload flyout: %v", err)
	}
	if wPostReloadFlyout.Handle() <= 1 {
		t.Fatalf("post-reload flyout got WinID %d, want > 1", wPostReloadFlyout.Handle())
	}
	wPostReloadFlyout.Show()
	waitUntil(t, 2*time.Second, func() bool {
		wins := mockB.Windows()
		return len(wins) == 4 && wins[3].IsVisible()
	}, "post-reload flyout Show() makes native window visible")

	// Closing post-reload flyout from Process B cleans up host map & child renderer.
	rrPost := client.NewRenderer(wPostReloadFlyout.Surface().(driver.RenderHost))
	surfPost := rt.NewSurface(rrPost, 180, 120, 1)
	commitSolid(surfPost, 1, 180, 120, [4]float32{0.5, 0.5, 0.9, 1}, 0)
	if rendered, err := surfPost.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("post-reload flyout StepFrame failed: rendered=%v err=%v", rendered, err)
	}
	wPostReloadFlyout.Close()
	waitUntil(t, 2*time.Second, func() bool {
		ok, _ := runOnMainResult(liveHost, func() bool {
			return len(liveHost.wins) == 1 && len(liveHost.childRenderers) == 0
		})
		return ok
	}, "Process B Close() removes flyout from host wins and childRenderers")
}
