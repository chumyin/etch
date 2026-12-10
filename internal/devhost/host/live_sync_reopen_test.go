package host

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestDevToolsLiveSync_FrameDrivenAndIdleZero(t *testing.T) {
	t.Parallel()

	// Upstream Process B ctl server with probe initially OFF (MaskOff), matching
	// `etch dev --live` default before DevTools opens.
	upRec := probe.NewRecorderMask(probe.MaskOff)
	upSrv, err := ctl.Listen(shortSocketAddr(t), upRec, ctl.Hooks{})
	if err != nil {
		t.Fatalf("ctl.Listen upstream: %v", err)
	}
	defer upSrv.Close()

	h, err := New(Config{
		Addr:            shortSocketAddr(t),
		CtlAddr:         shortSocketAddr(t),
		UpstreamCtlAddr: upSrv.Addr(),
		SHMDir:          t.TempDir(),
		GPUPref:         "software",
		AppName:         "LiveSyncTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	defer h.Quit()

	// Short throttle interval for fast deterministic testing.
	h.mount.liveMu.Lock()
	h.mount.liveInterval = 25 * time.Millisecond
	h.mount.liveMu.Unlock()

	sendFrame := func(seq uint64) {
		pkt := &proto.FramePacket{
			Header: proto.FrameHeader2{
				Version:     proto.FrameVersion2,
				FrameSeq:    seq,
				TimestampNS: int64(driver.MonotonicNow()),
			},
			Scene: scene.GPUScene{
				LayoutWidth:  320,
				LayoutHeight: 200,
				Scale:        1,
				ClearColor:   [4]float32{0.1, 0.1, 0.1, 1},
			},
			Telemetry: proto.FrameTelemetry{
				ItemCount: uint32(seq),
			},
		}
		raw := proto.AppendETCHFRM2(nil, pkt)
		ack, ok := h.handleFrame(proto.FrameReady{
			WinID:    1,
			Slot:     -1,
			ByteLen:  uint32(len(raw)),
			FrameSeq: seq,
		}, raw)
		if !ok || ack.Contended {
			t.Fatalf("handleFrame(%d) failed: ok=%v ack=%+v", seq, ok, ack)
		}
	}

	// 1. While DevTools is CLOSED, rendering frames must NOT schedule any live timer or refresh.
	sendFrame(1)
	h.mount.liveMu.Lock()
	closedTimer := h.mount.liveTimer
	h.mount.liveMu.Unlock()
	if closedTimer != nil {
		t.Fatalf("expected nil liveTimer while DevTools is closed")
	}

	// 2. Open DevTools on TabPerf. Upstream probe is initially off, so hostFallbackFrames
	// must still return frame 1, and syncUpstreamProbeAsync must enable upstream probe.
	h.mount.OpenTab(devtools.TabPerf)
	st := h.mount.Store()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st.Rev.Peek() > 0 && upRec.Mask()&probe.MaskFrame != 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if upRec.Mask()&probe.MaskFrame == 0 {
		t.Fatalf("expected DevTools open to enable upstream MaskFrame, got mask=%v", upRec.Mask())
	}

	// 3. Submit a burst of frames (recording on both host & upstream) and verify
	// Perf tab automatically advances without manual Refresh.
	initialRev := st.Rev.Peek()
	for seq := uint64(2); seq <= 5; seq++ {
		upRec.Record(probe.FrameRecord{
			Frame:     seq,
			Timestamp: driver.MonotonicNow(),
			Total:     2 * time.Millisecond,
		})
		sendFrame(seq)
		time.Sleep(3 * time.Millisecond)
	}

	deadline = time.Now().Add(2 * time.Second)
	var gotFrames int
	for time.Now().Before(deadline) {
		gotFrames = st.FrameCount()
		if gotFrames >= 4 && st.Rev.Peek() > initialRev {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if gotFrames < 4 {
		t.Fatalf("expected Perf tab st.Frames to advance live to >=4 frames, got %d", gotFrames)
	}

	// 4. Once app frames stop, trailing timer must drain and stay nil (zero idle wakeups).
	time.Sleep(80 * time.Millisecond)
	h.mount.liveMu.Lock()
	idleTimer := h.mount.liveTimer
	h.mount.liveMu.Unlock()
	if idleTimer != nil {
		t.Fatalf("expected nil liveTimer after burst settles (zero idle wakeups)")
	}

	// 5. Closing DevTools clears the upstream probe bits DevTools enabled.
	cfg := h.mount.Config()
	cfg.Open = false
	if _, err := h.mount.SetConfig(cfg); err != nil {
		t.Fatalf("SetConfig(close): %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if upRec.Mask()&probe.MaskFrame == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if upRec.Mask()&probe.MaskFrame != 0 {
		t.Fatalf("expected closing DevTools to clear upstream MaskFrame, got mask=%v", upRec.Mask())
	}
}

type reopenAppHandler struct {
	activatedCh chan bool
}

func (a *reopenAppHandler) Ready()                     {}
func (a *reopenAppHandler) Dispatch()                  {}
func (a *reopenAppHandler) Post(fn func()) bool        { return false }
func (a *reopenAppHandler) QuitRequested() bool        { return true }
func (a *reopenAppHandler) Terminating()               {}
func (a *reopenAppHandler) Activated(hasVisible bool)  { a.activatedCh <- hasVisible }
func (a *reopenAppHandler) DidBecomeActive()           {}
func (a *reopenAppHandler) DidResignActive()           {}
func (a *reopenAppHandler) OpenURLs([]string)          {}
func (a *reopenAppHandler) OpenFiles([]string)         {}
func (a *reopenAppHandler) MenuItemClicked(int)        {}
func (a *reopenAppHandler) ThemeChanged()              {}
func (a *reopenAppHandler) DisplaysChanged()           {}
func (a *reopenAppHandler) LocaleChanged()             {}
func (a *reopenAppHandler) PowerEvent(string)          {}
func (a *reopenAppHandler) NetworkChanged(driver.NetworkStatus) {
}
func (a *reopenAppHandler) HotkeyPressed(int)          {}
func (a *reopenAppHandler) HotkeyBound(int, string)    {}
func (a *reopenAppHandler) NotificationClicked(string) {}
func (a *reopenAppHandler) MemoryWarning()             {}

type reopenWinHandler struct {
	closedCh chan struct{}
}

func (w *reopenWinHandler) ShouldClose() bool                                  { return true }
func (w *reopenWinHandler) Closed()                                            { close(w.closedCh) }
func (w *reopenWinHandler) Focused()                                           {}
func (w *reopenWinHandler) Blurred()                                           {}
func (w *reopenWinHandler) MenuItemClicked(int)                                {}
func (w *reopenWinHandler) Resized()                                           {}
func (w *reopenWinHandler) Moved()                                             {}
func (w *reopenWinHandler) Minimized()                                         {}
func (w *reopenWinHandler) Restored()                                          {}
func (w *reopenWinHandler) Maximized()                                         {}
func (w *reopenWinHandler) Unmaximized()                                       {}
func (w *reopenWinHandler) EnteredFullScreen()                                 {}
func (w *reopenWinHandler) LeftFullScreen()                                    {}
func (w *reopenWinHandler) TitleBarChanged()                                   {}
func (w *reopenWinHandler) SurfaceEvent(driver.SurfaceEvent) driver.EventOutcome { return driver.OutcomeHandled }

func TestLiveHost_ClosePrimaryWindowAndReopenFromDock(t *testing.T) {
	t.Parallel()

	mb := mock.New()
	mb.FramesOnShow = true

	liveHost, err := New(Config{
		Backend: mb,
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "DockReopenTest",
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

	// Start Process B client backend connected to Process A.
	appH := &reopenAppHandler{activatedCh: make(chan bool, 4)}
	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(appH, driver.AppOptions{Name: "DockReopenTest"}); err != nil {
		t.Fatalf("client.Init: %v", err)
	}
	cliErr := make(chan error, 1)
	go func() { cliErr <- cli.Run() }()
	defer func() {
		cli.Quit()
		<-cliErr
	}()

	// 1. Create window #1 and submit a frame.
	wh1 := &reopenWinHandler{closedCh: make(chan struct{})}
	w1, err := cli.NewWindow(&driver.WindowOptions{Title: "Win1", Width: 640, Height: 480, Surface: true}, wh1)
	if err != nil {
		t.Fatalf("NewWindow #1: %v", err)
	}
	w1.Show()

	r1 := client.NewWindowRenderer(cli, uint32(w1.Handle()))
	sc := &scene.GPUScene{
		LayoutWidth:  640,
		LayoutHeight: 480,
		Scale:        1,
		ClearColor:   [4]float32{0.1, 0.2, 0.3, 1},
	}
	if _, err := r1.Render(sc, nil, gpu.Resources{}); err != nil {
		t.Fatalf("r1.Render: %v", err)
	}
	if err := r1.Present(); err != nil {
		t.Fatalf("r1.Present: %v", err)
	}

	// Capture renderer pointer after window #1 rendered.
	var destroyedCount atomic.Int32
	origRenderer, ok := runOnMainResult(liveHost, func() gpu.Renderer {
		return liveHost.renderer
	})
	if !ok || origRenderer == nil {
		t.Fatalf("expected non-nil host renderer after first frame")
	}
	_ = destroyedCount

	// 2. Simulate macOS user clicking the red close button on WinID == 1.
	if !liveHost.runOnMainSafe(func() {
		(&hostWindowHandler{h: liveHost, winID: 1}).Closed()
	}) {
		t.Fatalf("runOnMainSafe(Closed) failed")
	}

	// Renderer must be torn down immediately so it never dangles on the dead CAMetalLayer.
	afterCloseRenderer, ok := runOnMainResult(liveHost, func() gpu.Renderer {
		return liveHost.renderer
	})
	if !ok || afterCloseRenderer != nil {
		t.Fatalf("expected host renderer to be nil after primary window closed, got %v", afterCloseRenderer)
	}

	select {
	case <-wh1.closedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for client WinEvClosed")
	}

	// 3. Simulate macOS Dock click (applicationShouldHandleReopen:hasVisibleWindows:NO).
	liveHost.Activated(false)
	select {
	case hasVis := <-appH.activatedCh:
		if hasVis {
			t.Fatalf("expected Activated(false), got true")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for client Activated(false)")
	}

	// 4. App creates window #2 in response to Dock click, shows it, and renders a frame.
	wh2 := &reopenWinHandler{closedCh: make(chan struct{})}
	w2, err := cli.NewWindow(&driver.WindowOptions{Title: "Win2", Width: 800, Height: 600, Surface: true}, wh2)
	if err != nil {
		t.Fatalf("NewWindow #2: %v", err)
	}
	w2.Show()

	r2 := client.NewWindowRenderer(cli, uint32(w2.Handle()))
	sc2 := &scene.GPUScene{
		LayoutWidth:  800,
		LayoutHeight: 600,
		Scale:        1,
		ClearColor:   [4]float32{0.3, 0.2, 0.1, 1},
	}
	if _, err := r2.Render(sc2, nil, gpu.Resources{}); err != nil {
		t.Fatalf("r2.Render: %v", err)
	}
	if err := r2.Present(); err != nil {
		t.Fatalf("r2.Present: %v", err)
	}

	newRenderer, ok := runOnMainResult(liveHost, func() gpu.Renderer {
		return liveHost.renderer
	})
	if !ok || newRenderer == nil {
		t.Fatalf("expected fresh host renderer after reopening window")
	}
	if newRenderer == origRenderer {
		t.Fatalf("expected fresh host renderer instance after close+reopen, got stale pointer")
	}
}
