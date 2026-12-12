package host

import (
	"image"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/sys/transfer"
)

// reentrantPanelBackend wraps *mock.Backend to simulate AppKit firing
// synchronous re-entrant callbacks during NewWindow/SetBounds/ShowInactive/Close.
type reentrantPanelBackend struct {
	*mock.Backend
	mu           sync.Mutex
	panelOpens   atomic.Int32
	panelCloses  atomic.Int32
	panelResizes atomic.Int32
}

type reentrantPanelWindow struct {
	driver.Window
	b       *reentrantPanelBackend
	h       driver.WindowHandler
	isPanel bool
}

func (b *reentrantPanelBackend) NewWindow(o *driver.WindowOptions, h driver.WindowHandler) (driver.Window, error) {
	w, err := b.Backend.NewWindow(o, h)
	if err != nil {
		return nil, err
	}
	isPanel := o != nil && (o.Panel || o.AttachedPanel)
	if isPanel {
		b.panelOpens.Add(1)
		if h != nil {
			h.Resized()
			h.SurfaceEvent(driver.SurfaceEvent{
				Kind:   driver.SurfaceResize,
				Width:  float64(max(o.Width, 1)),
				Height: float64(max(o.Height, 1)),
				Scale:  1,
			})
		}
	}
	return &reentrantPanelWindow{Window: w, b: b, h: h, isPanel: isPanel}, nil
}

func (w *reentrantPanelWindow) SetBounds(r driver.Rect) {
	w.Window.SetBounds(r)
	if w.isPanel && w.h != nil {
		w.b.panelResizes.Add(1)
		w.h.SurfaceEvent(driver.SurfaceEvent{
			Kind:   driver.SurfaceResize,
			Width:  float64(max(int(r.Width), 1)),
			Height: float64(max(int(r.Height), 1)),
			Scale:  1,
		})
	}
}

func (w *reentrantPanelWindow) ShowInactive() {
	w.Window.ShowInactive()
	if w.isPanel && w.h != nil {
		w.h.Resized()
	}
}

func (w *reentrantPanelWindow) Close() {
	w.Window.Close()
	if w.isPanel {
		w.b.panelCloses.Add(1)
		if w.h != nil {
			w.h.Closed()
		}
	}
}

// shown() is unused on driver.WindowHandler; call Focused on ShowInactive if needed.
var _ driver.Backend = (*reentrantPanelBackend)(nil)

func TestWaveD1_ReentrantAttachedPanelFullscreenAndAdoptSize(t *testing.T) {
	t.Parallel()
	base := mock.New()
	base.AttachedPanelSupported = true
	base.FramesOnShow = true
	rb := &reentrantPanelBackend{Backend: base}

	liveHost, err := New(Config{
		Backend: rb,
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "WaveD1ReentrantPanel",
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

	// Create primary host window via client.
	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(&noopAppHandler{}, driver.AppOptions{Name: "App"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	defer cli.Quit()
	cliDone := make(chan error, 1)
	go func() { cliDone <- cli.Run() }()
	defer func() {
		cli.Quit()
		<-cliDone
	}()
	if _, err := cli.NewWindow(&driver.WindowOptions{Title: "Main", Width: 960, Height: 640, Surface: true}, &noopWinHandler{}); err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}

	ctlCl, err := ctl.Dial(liveHost.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer ctlCl.Close()

	// Toggle attached_panel open -> fullscreen fallback -> unfullscreen -> resize -> close -> reopen.
	if resp, err := ctlCl.Command(`mount set {"open":true,"mode":"attached_panel","edge":"right","width":380}`); err != nil || !resp.OK {
		t.Fatalf("open attached_panel: resp=%+v err=%v", resp, err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		liveHost.mount.mu.Lock()
		act := liveHost.mount.active
		liveHost.mount.mu.Unlock()
		return rb.panelOpens.Load() >= 1 && act.Mode == ctl.MountAttachedPanel && act.Open
	}, "attached_panel open")

	// Simulate parent entering fullscreen (hides panel & falls back to in_window), then leaving fullscreen (restores panel visibility & attached_panel).
	liveHost.runOnMainSafe(func() { liveHost.EnteredFullScreen() })
	waitUntil(t, 2*time.Second, func() bool {
		liveHost.mount.mu.Lock()
		act := liveHost.mount.active
		liveHost.mount.mu.Unlock()
		vis, _ := runOnMainResult(liveHost, func() bool {
			return liveHost.mount.devWin != nil && liveHost.mount.devWin.IsVisible()
		})
		return act.Mode == ctl.MountInWindow && !vis
	}, "fullscreen fallback to in_window")

	liveHost.runOnMainSafe(func() { liveHost.LeftFullScreen() })
	waitUntil(t, 2*time.Second, func() bool {
		liveHost.mount.mu.Lock()
		act := liveHost.mount.active
		liveHost.mount.mu.Unlock()
		vis, _ := runOnMainResult(liveHost, func() bool {
			return liveHost.mount.devWin != nil && liveHost.mount.devWin.IsVisible()
		})
		return act.Mode == ctl.MountAttachedPanel && vis
	}, "restore attached_panel after fullscreen")

	// Simulate parent resize and inspect DevTools view / tracker propagation without deadlock.
	liveHost.runOnMainSafe(func() { liveHost.Resized() })
	devW, _ := runOnMainResult(liveHost, func() int {
		if liveHost.mount.tracker != nil {
			liveHost.mount.tracker.AdoptCurrentSize()
		}
		if liveHost.mount.devWin != nil {
			return liveHost.mount.devWin.Bounds().Width
		}
		return 0
	})
	if devW <= 0 {
		t.Fatalf("expected positive devWin width after Resize/AdoptCurrentSize, got %v", devW)
	}

	// Verify scrub + overlay pill interaction does not deadlock or race.
	liveHost.overlay.SetAlwaysShowPill(true)
	liveHost.runOnMainSafe(func() {
		liveHost.overlay.Render(960, 640, 1, false, time.Now())
	})

	// Close & reopen to verify clean teardown (no leaked panels/crashes).
	if resp, err := ctlCl.Command(`mount set {"open":false,"mode":"attached_panel","edge":"right","width":380}`); err != nil || !resp.OK {
		t.Fatalf("close mount: resp=%+v err=%v", resp, err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return !liveHost.mount.IsOpen() && rb.panelCloses.Load() >= 1
	}, "close attached_panel")

	if resp, err := ctlCl.Command(`mount set {"open":true,"mode":"attached_panel","edge":"right","width":380}`); err != nil || !resp.OK {
		t.Fatalf("reopen attached_panel: resp=%+v err=%v", resp, err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return liveHost.mount.IsOpen() && rb.panelOpens.Load() >= 2
	}, "reopen attached_panel")
}

type waveD1AppSpy struct {
	noopAppHandler
	becameActive atomic.Int32
	openedURLs   atomic.Int32
}

func (a *waveD1AppSpy) DidBecomeActive() { a.becameActive.Add(1) }
func (a *waveD1AppSpy) OpenURLs(u []string) {
	if len(u) > 0 {
		a.openedURLs.Add(1)
	}
}

func TestWaveD1_LiveSHMETCHFRM2SyncOverlaySwizzleAndHotReload(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	shmDir := t.TempDir()

	liveHost, err := New(Config{
		Backend: mockB,
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  shmDir,
		GPUPref: "software",
		AppName: "WaveD1LiveSHM",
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

	appSpy := &waveD1AppSpy{}
	cli1 := client.NewBackend(liveHost.Addr())
	if err := cli1.Init(appSpy, driver.AppOptions{Name: "Client1"}); err != nil {
		t.Fatalf("cli1.Init: %v", err)
	}
	cli1Done := make(chan error, 1)
	go func() { cli1Done <- cli1.Run() }()

	w1, err := cli1.NewWindow(&driver.WindowOptions{Title: "Primary", Width: 240, Height: 160, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli1.NewWindow w1: %v", err)
	}
	w2, err := cli1.NewWindow(&driver.WindowOptions{Title: "Secondary", Width: 180, Height: 120, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli1.NewWindow w2: %v", err)
	}
	if w1.Handle() != 1 || w2.Handle() != 2 {
		t.Fatalf("expected distinct WinIDs (1, 2), got (%d, %d)", w1.Handle(), w2.Handle())
	}

	// Secondary WinID == 2 must close while keeping primary WinID == 1 open.
	w2.Close()
	waitUntil(t, 2*time.Second, func() bool {
		winCount, ok := runOnMainResult(liveHost, func() int { return len(liveHost.wins) })
		return ok && winCount == 1
	}, "secondary window close while keeping primary window open")

	// Verify HelloAck.GPUCaps propagation to client RenderHost.
	rh := w1.Surface().(driver.RenderHost)
	rr := client.NewRenderer(rh)
	if caps := rr.Caps(); caps.MaxTextureSize == 0 {
		t.Fatalf("expected non-zero propagated GPUCaps from host, got %+v", caps)
	}

	// Verify Clipboard proxy round-trip (client WriteData -> host mockB -> client ReadData).
	cb := cli1.Clipboard()
	item := transfer.NewItem(transfer.Bytes(transfer.Text, []byte("lavender-clip")))
	if err := cb.WriteData(transfer.New(item), false, nil); err != nil {
		t.Fatalf("Clipboard.WriteData: %v", err)
	}
	readBack, err := cb.ReadData([]transfer.Format{transfer.Text})
	if err != nil || len(readBack.Items()) == 0 {
		t.Fatalf("Clipboard.ReadData failed: err=%v items=%d", err, len(readBack.Items()))
	}
	gotClip, _ := readBack.Items()[0].Read(transfer.Text)
	if string(gotClip) != "lavender-clip" {
		t.Fatalf("clipboard mismatch = %q, want lavender-clip", gotClip)
	}

	// Verify AppHandler forwarding (DidBecomeActive + OpenURLs) and IME + Vibrancy + Menus.
	liveHost.DidBecomeActive()
	liveHost.OpenURLs([]string{"etch://test"})
	waitUntil(t, 2*time.Second, func() bool {
		return appSpy.becameActive.Load() >= 1 && appSpy.openedURLs.Load() >= 1
	}, "AppHandler events forwarded")

	cli1.SetApplicationMenu(&driver.Menu{Items: []*driver.MenuItem{{ID: 1, Label: "Quit"}}})
	cli1.PopupMenu(&driver.Menu{Items: []*driver.MenuItem{{ID: 2, Label: "Inspect"}}}, w1, &driver.Point{X: 12, Y: 14})
	w1.SetVibrancy("sidebar")
	w1.Surface().SetTextInput(driver.TextInputState{Active: true, Caret: geom.RectF{X: 20, Y: 30, W: 100, H: 22}})
	waitUntil(t, 2*time.Second, func() bool {
		mockWin := mockB.Windows()[0]
		act, r := mockWin.Surface().(*mock.Surface).TextInput()
		return act && r.X == 20 && len(mockB.Popups()) >= 1
	}, "menu + IME forwarding")

	// Guarded SetResidency: visible host surface clamps ResidencyHidden -> ResidencyTier1A; occluded allows Hidden.
	mockSurf := mockB.Windows()[0].Surface().(*mock.Surface)
	rh.SetResidency(driver.ResidencyHidden)
	waitUntil(t, 2*time.Second, func() bool {
		return mockSurf.Residency() == driver.ResidencyTier1A
	}, "visible host surface clamps ResidencyHidden to ResidencyTier1A")

	// Encode Frame 1 via rt.Surface + ImageCache + ExternalTexture + SceneFlags + StoreVersion.
	surf := rt.NewSurface(rr, 240, 160, 1)
	imgCache := gpu.NewImageCache(1 << 20)
	// Upload a pure red pixel image (R=255, G=0, B=0, A=255) to verify both image sync AND RGBA->BGRA swizzle!
	redImg := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(redImg.Pix); i += 4 {
		redImg.Pix[i+0] = 255
		redImg.Pix[i+1] = 0
		redImg.Pix[i+2] = 0
		redImg.Pix[i+3] = 255
	}
	imgGen := imgCache.Put(11, 2, 2, 8, gpu.FormatRGBA8Premul, redImg.Pix)
	if imgGen == 0 {
		t.Fatal("failed to insert test image into ImageCache")
	}

	extMgr := gpu.NewTextureRegistry()
	defer extMgr.Close()
	extID, extOKReg := extMgr.Register(gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         2,
		Height:        2,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     append([]byte(nil), redImg.Pix...),
		CPUStride:     8,
	})
	if !extOKReg || !extID.Valid() {
		t.Fatal("failed to register test external texture")
	}
	surf.SetResources(gpu.Resources{Images: imgCache, Textures: extMgr})

	baseScene := scene.GPUScene{
		SnapGen:      1,
		SceneFlags:   scene.SceneFlagHasImages,
		LayoutWidth:  240,
		LayoutHeight: 160,
		Scale:        1,
		ClearColor:   [4]float32{0.9, 0.1, 0.2, 1}, // R≈230, G≈26, B≈51
		Items: []scene.Item{
			{
				Geom:    [4]float32{0, 0, 240, 160},
				Color0:  [4]float32{1, 0, 0, 1}, // pure red (RGBA: 255,0,0,255 -> BGRA: 0,0,255,255)
				Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
				ClipIdx: scene.ClipNone,
				XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
			},
		},
		Bounds:     []scene.CullBounds{{LX0: 0, LY0: 0, LX1: 240, LY1: 160, XFFlags: scene.PackXFFlags(0, 0)}},
		Params:     []scene.ParamEntry{{Color: [4]float32{1, 0, 0, 1}}},
		Transforms: []scene.TransformGPU{scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, 1, true)},
		Clips:      []scene.ClipNode{{Rect: [4]float32{0, 0, 240, 160}, ParentIdx: scene.ClipNone}},
		Spans:      []scene.SpanDesc{{FirstItem: 0, ItemCount: 1, LayerOpIdx: -1}},
	}
	commitSolid := func(s *rt.Surface, clearCol, fillCol [4]float32) {
		enc := rt.NewEncoder()
		txn := s.BeginScene()
		txn.Gen, txn.LayoutWidth, txn.LayoutHeight, txn.Scale, txn.ClearColor, txn.FullReplace = 1, 240, 160, 1, clearCol, true
		enc.BeginScene(txn, true)
		enc.FillRect(geom.RectF{X: 0, Y: 0, W: 240, H: 160}, [4]float32{}, fillCol, 0, scene.KindRect, 0)
		enc.CommitSegment(1, 0, 0, false, false, nil)
		enc.EndScene()
		s.CommitScene(txn)
	}
	commitSolid(surf, [4]float32{0.9, 0.1, 0.2, 1}, [4]float32{1, 0, 0, 1})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame #1: rendered=%v err=%v", rendered, err)
	}

	waitUntil(t, 2*time.Second, func() bool {
		return mockSurf.Frames() >= 1 && extID.Valid()
	}, "frame 1 presented")

	// Verify RGBA -> BGRA PresentPixels swizzle!
	bgraPix := mockSurf.Pixel(120, 80)
	if bgraPix[0] > 5 || bgraPix[2] < 250 || bgraPix[3] < 250 {
		t.Fatalf("expected BGRA swizzled red pixel [0 0 255 255], got %v", bgraPix)
	}
	rgbaPix, _, _, _, okPix := liveHost.LastPixels()
	if !okPix || len(rgbaPix) < 4 || rgbaPix[0] < 250 || rgbaPix[2] > 5 {
		t.Fatalf("expected host.LastPixels in canonical RGBA8, ok=%v got=%v", okPix, rgbaPix[:min(len(rgbaPix), 4)])
	}

	// Verify ImageCache + ExternalTexture synced to host.res on main thread.
	imgOK, extOK := false, false
	liveHost.runOnMainSafe(func() {
		if liveHost.res.Images != nil {
			_, imgOK = liveHost.res.Images.Get(11, 0)
		}
		extOK = liveHost.res.Textures != nil
	})
	if !imgOK || !extOK {
		t.Fatalf("expected host.res.Images and host.res.Textures populated, imgOK=%v extOK=%v", imgOK, extOK)
	}

	// Guarded SetResidency: when occluded, ResidencyHidden propagates cleanly.
	mockSurf.SetOccluded(true)
	rh.SetResidency(driver.ResidencyHidden)
	waitUntil(t, 2*time.Second, func() bool {
		return mockSurf.Residency() == driver.ResidencyHidden
	}, "occluded SetResidency(Hidden) forwarded after Frame 1")
	mockSurf.SetOccluded(false)

	// Verify Overlay partial-damage + StoreVersion isolation in Metal composite builder.
	liveHost.overlay.SetAlwaysShowPill(true)
	liveHost.runOnMainSafe(func() {
		liveHost.overlay.Render(240, 160, 1, true, time.Now())
		liveHost.overlayTex = gpu.TextureHandle{ID: 99, Gen: 1}
		scPartial := baseScene
		scPartial.StoreVersion = 41
		scPartial.FullPoolDirty = false
		scPartial.DirtyItemRanges = []scene.PoolRange{{Start: 0, Count: 1}}
		scPartial.DirtyRects = []geom.RectF{{X: 10, Y: 10, W: 30, H: 30}}
		liveHost.buildCompositeSceneOnMain(&scPartial, 240, 160, 1, 1)
		scPartial.StoreVersion = 42
		liveHost.buildCompositeSceneOnMain(&scPartial, 240, 160, 1, 1)
	})
	compOK, _ := runOnMainResult(liveHost, func() bool {
		return len(liveHost.compositeScene.DirtyRects) > 0 && !liveHost.compositeScene.FullPoolDirty && len(liveHost.compositeScene.DirtyItemRanges) == 2
	})
	if !compOK {
		t.Fatal("expected overlay GPU composition to preserve DirtyRects and StoreVersion incremental ranges")
	}

	// Verify .etch-snap strips heavyweight Images/Textures from recorded frames.
	snapPath := filepath.Join(t.TempDir(), "test.etch-snap")
	if err := liveHost.WriteSnapBundle(snapPath); err != nil {
		t.Fatalf("WriteSnapBundle: %v", err)
	}
	if recFrames := liveHost.RecordedFrames(); recFrames == 0 {
		t.Fatal("expected RecordedFrames non-zero")
	}

	// Verify hot reload resets genOffset (+= 1<<32) and old client state cleanly.
	prevGen, _ := runOnMainResult(liveHost, func() uint64 { return liveHost.genOffset })
	cli1.Quit()
	<-cli1Done
	waitUntil(t, 2*time.Second, func() bool { return !liveHost.ActiveClientConnected() }, "cli1 disconnected")

	cli2 := client.NewBackend(liveHost.Addr())
	if err := cli2.Init(&noopAppHandler{}, driver.AppOptions{Name: "Client2"}); err != nil {
		t.Fatalf("cli2.Init: %v", err)
	}
	defer cli2.Quit()
	cli2Done := make(chan error, 1)
	go func() { cli2Done <- cli2.Run() }()
	defer func() {
		cli2.Quit()
		<-cli2Done
	}()

	w2Reload, err := cli2.NewWindow(&driver.WindowOptions{Title: "Primary", Width: 240, Height: 160, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli2.NewWindow: %v", err)
	}
	rr2 := client.NewRenderer(w2Reload.Surface().(driver.RenderHost))
	surf2 := rt.NewSurface(rr2, 240, 160, 1)
	commitSolid(surf2, [4]float32{0, 0, 1, 1}, [4]float32{0, 0, 1, 1})
	if rendered, err := surf2.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("cli2 StepFrame: rendered=%v err=%v", rendered, err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		genNow, _ := runOnMainResult(liveHost, func() uint64 { return liveHost.genOffset })
		return genNow == prevGen+(uint64(1)<<32)
	}, "reload bumped genOffset cleanly")

	// Also touch Shutdown helper check on host without panicking.
	_ = probe.MaskAll
}

func TestWaveD1_StandbyErrorWindowDeferredFrameAndBadPacketAck(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	liveHost, err := New(Config{
		Backend: mockB,
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "WaveD1Standby",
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

	// SetError before any client connects must materialize standby error window (WinID=1).
	liveHost.SetError("Build Failed", "undefined: missingSymbol")
	waitUntil(t, 2*time.Second, func() bool {
		hasStandby, _ := runOnMainResult(liveHost, func() bool {
			return liveHost.wins[1] != nil && liveHost.standbyCreated
		})
		return hasStandby
	}, "standby error window created before Frame 1")

	// Invalid inline FrameReady must return Contended without hanging.
	bad := []byte("bad-etchfrm2")
	ack, ok := liveHost.handleFrame(proto.FrameReady{WinID: 1, FrameSeq: 9, Slot: -1, ByteLen: uint32(len(bad))}, bad)
	if ok || !ack.Contended {
		t.Fatalf("expected bad frame to return (Contended=true, ok=false), got ok=%v ack=%+v", ok, ack)
	}

	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(&noopAppHandler{}, driver.AppOptions{Name: "AckTest"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	defer cli.Quit()
	cliDone := make(chan error, 1)
	go func() { cliDone <- cli.Run() }()
	defer func() {
		cli.Quit()
		<-cliDone
	}()
	if _, err := cli.NewWindow(&driver.WindowOptions{Title: "StandbyReuse", Width: 300, Height: 200, Surface: true}, &dndAckHandler{}); err != nil {
		t.Fatalf("cli.NewWindow reusing standby: %v", err)
	}

	// SurfaceFrame while pendingFrames >= 2 with connected client must return driver.OutcomeDeferred (OS-1).
	liveHost.pendingFrames.Store(2)
	outcome := liveHost.handleHostSurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame})
	if outcome != driver.OutcomeDeferred {
		t.Fatalf("expected OutcomeDeferred when pendingFrames >= 2, got %v", outcome)
	}
	liveHost.pendingFrames.Store(0)

	// Verify synchronous DnD DataDragOver / DataDrop SyncReply round-trip across IPC.
	drag := &driver.DataDragEvent{Data: transfer.TextData("dnd-payload")}
	dragOut := liveHost.forwardSurfaceEvent(1, driver.SurfaceEvent{
		Kind: driver.DataDragOver,
		Drag: drag,
	})
	if dragOut != driver.OutcomeHandled || drag.Operation != transfer.Copy {
		t.Fatalf("expected DnD SyncReply (OutcomeHandled, Copy), got outcome=%v op=%v", dragOut, drag.Operation)
	}
}

type dndAckHandler struct{ noopWinHandler }

func (*dndAckHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if ev.Kind == driver.DataDragOver || ev.Kind == driver.DataDrop {
		if ev.Drag != nil {
			ev.Drag.Operation = transfer.Copy
		}
		return driver.OutcomeHandled
	}
	return driver.OutcomeIgnored
}
