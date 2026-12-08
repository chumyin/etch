package host

import (
	"bytes"
	"image"
	"math"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
)

type testAppState struct {
	b        driver.Backend
	w        driver.Window
	s        driver.Surface
	r        gpu.Renderer
	sc       *scene.Scene
	chunk    scene.ChunkID
	res      gpu.Resources
	fillRGBA uint32
	lastKey    driver.Key
	clicks     int
	menuClicks chan int
	doneCh     chan struct{}
}

func startMockClientSession(t *testing.T, addr string, width, height int, initRGBA uint32) (*testAppState, chan struct{}) {
	return startMockClientSessionWithOpts(t, addr, &driver.WindowOptions{
		Title:   "Live Client",
		Width:   width,
		Height:  height,
		Surface: true,
		Opacity: 1,
	}, initRGBA)
}

func startMockClientSessionWithOpts(t *testing.T, addr string, opts *driver.WindowOptions, initRGBA uint32) (*testAppState, chan struct{}) {
	t.Helper()
	st := &testAppState{
		b:          client.NewBackend(addr),
		fillRGBA:   initRGBA,
		menuClicks: make(chan int, 8),
		doneCh:     make(chan struct{}),
	}
	readyCh := make(chan error, 1)

	go func() {
		defer close(st.doneCh)
		ah := &clientAppHandler{st: st, readyCh: readyCh}
		if err := st.b.Init(ah, driver.AppOptions{Name: "TestApp"}); err != nil {
			readyCh <- err
			return
		}
		_ = st.b.Run()
	}()

	if err := <-readyCh; err != nil {
		t.Fatalf("client Init/Run: %v", err)
	}

	width := max(opts.Width, 1)
	height := max(opts.Height, 1)
	winOpts := *opts
	winOpts.Surface = true
	if winOpts.Opacity <= 0 {
		winOpts.Opacity = 1
	}

	// Drive window creation on client's main thread.
	createdCh := make(chan error, 1)
	clientOnMain(st.b, func() {
		wh := &clientWinHandler{st: st, width: width, height: height}
		w, err := st.b.NewWindow(&winOpts, wh)
		if err != nil {
			createdCh <- err
			return
		}
		st.w = w
		st.s = w.Surface()
		if sw, sh, _ := st.s.Size(); sw > 0 && sh > 0 {
			wh.width = int(math.Round(sw))
			wh.height = int(math.Round(sh))
		}
		r, err := st.s.(driver.RendererProvider).OpenRenderer("auto")
		if err != nil {
			createdCh <- err
			return
		}
		st.r = r
		st.res = gpu.Resources{
			MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4}),
			ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4}),
			ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 64, MaxPages: 4}),
			Images:     gpu.NewImageCache(64 * 1024),
		}
		st.sc = scene.NewScene(nil)
		st.sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		st.chunk = st.sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, float32(wh.width), float32(wh.height), [4]float32{}, 0, st.fillRGBA),
		})
		st.w.Show()
		createdCh <- nil
	})
	if err := <-createdCh; err != nil {
		t.Fatalf("client NewWindow: %v", err)
	}
	return st, st.doneCh
}

func stopClientSession(st *testAppState) {
	if st == nil || st.b == nil {
		return
	}
	st.b.Quit()
	<-st.doneCh
}

type clientAppHandler struct {
	st      *testAppState
	readyCh chan error
}

var clientPostCh = make(chan func(), 64)

func clientOnMain(b driver.Backend, fn func()) {
	clientPostCh <- fn
	b.Signal()
}

func (a *clientAppHandler) Ready() { a.readyCh <- nil }
func (a *clientAppHandler) Dispatch() {
	for {
		select {
		case fn := <-clientPostCh:
			fn()
		default:
			return
		}
	}
}
func (a *clientAppHandler) Post(fn func()) bool {
	clientPostCh <- fn
	a.st.b.Signal()
	return true
}
func (a *clientAppHandler) QuitRequested() bool                 { return true }
func (a *clientAppHandler) Terminating()                        {}
func (a *clientAppHandler) Activated(bool)                      {}
func (a *clientAppHandler) DidBecomeActive()                    {}
func (a *clientAppHandler) DidResignActive()                    {}
func (a *clientAppHandler) OpenURLs([]string)                   {}
func (a *clientAppHandler) OpenFiles([]string)                  {}
func (a *clientAppHandler) MenuItemClicked(id int) {
	if a.st != nil && a.st.menuClicks != nil {
		select {
		case a.st.menuClicks <- id:
		default:
		}
	}
}
func (a *clientAppHandler) ThemeChanged()                       {}
func (a *clientAppHandler) DisplaysChanged()                    {}
func (a *clientAppHandler) LocaleChanged()                      {}
func (a *clientAppHandler) PowerEvent(string)                   {}
func (a *clientAppHandler) NetworkChanged(driver.NetworkStatus) {}
func (a *clientAppHandler) HotkeyPressed(int)                   {}
func (a *clientAppHandler) HotkeyBound(int, string)             {}
func (a *clientAppHandler) NotificationClicked(string)          {}
func (a *clientAppHandler) MemoryWarning()                      {}

type clientWinHandler struct {
	st            *testAppState
	width, height int
}

func (w *clientWinHandler) ShouldClose() bool   { return true }
func (w *clientWinHandler) Closed()             {}
func (w *clientWinHandler) Focused()            {}
func (w *clientWinHandler) Blurred()            {}
func (w *clientWinHandler) MenuItemClicked(id int) {
	if w.st != nil && w.st.menuClicks != nil {
		select {
		case w.st.menuClicks <- id:
		default:
		}
	}
}
func (w *clientWinHandler) Resized()            {}
func (w *clientWinHandler) Moved()              {}
func (w *clientWinHandler) Minimized()          {}
func (w *clientWinHandler) Restored()           {}
func (w *clientWinHandler) Maximized()          {}
func (w *clientWinHandler) Unmaximized()        {}
func (w *clientWinHandler) EnteredFullScreen()  {}
func (w *clientWinHandler) LeftFullScreen()     {}
func (w *clientWinHandler) TitleBarChanged()    {}

func (w *clientWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	st := w.st
	switch ev.Kind {
	case driver.PointerDown:
		st.clicks++
		st.fillRGBA = scene.PackRGBA8(40, 210, 120, 255)
		st.sc.UpdateChunk(st.chunk, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, float32(w.width), float32(w.height), [4]float32{}, 0, st.fillRGBA),
		})
		st.s.RequestFrame(driver.FrameImmediate)
		return driver.OutcomeHandled
	case driver.KeyPressed:
		st.lastKey = ev.Key
		return driver.OutcomeHandled
	case driver.SurfaceFrame:
		vp := image.Rect(0, 0, w.width, w.height)
		plan := st.sc.Compile(vp, 1, st.r.BufferAge())
		_, _ = st.r.Render(plan, st.res)
		_ = st.r.Present()
		return driver.OutcomeHandled
	}
	return driver.OutcomeIgnored
}

func pixelAt(pix []byte, stride, x, y int) [4]byte {
	off := y*stride + x*4
	if off+4 > len(pix) {
		return [4]byte{}
	}
	return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
}

func waitForClientRequest(t *testing.T, h *Host) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.clientRequestedFrame.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	if !h.clientRequestedFrame.Load() {
		t.Fatal("timed out waiting for client RequestFrame")
	}
}

func waitForPixelPred(t *testing.T, h *Host, x, y int, pred func([4]byte) bool, desc string) [4]byte {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pix, stride, _, _, ok := h.LastPixels()
		if ok {
			got := pixelAt(pix, stride, x, y)
			if pred(got) {
				return got
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	pix, stride, w, ht, ok := h.LastPixels()
	t.Fatalf("timed out waiting for %s at (%d,%d) (ok=%v size=%dx%d got=%v)",
		desc, x, y, ok, w, ht, pixelAt(pix, stride, x, y))
	return [4]byte{}
}

func waitForPixel(t *testing.T, h *Host, x, y int, want [4]byte) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pix, stride, _, _, ok := h.LastPixels()
		if ok && pixelAt(pix, stride, x, y) == want {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	pix, stride, w, ht, ok := h.LastPixels()
	t.Fatalf("timed out waiting for pixel (%d,%d)=%v (ok=%v size=%dx%d got=%v)",
		x, y, want, ok, w, ht, pixelAt(pix, stride, x, y))
}

func TestLiveHostClientPipelineInputAndPersistentWindowReload(t *testing.T) {
	mockB := mock.New()
	var clockNS atomic.Int64
	clockNS.Store(time.Unix(1700000000, 0).UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clockNS.Load()) }
	dir := t.TempDir()
	addr := filepath.Join(dir, "live.sock")
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	// If path could exceed unix socket 104-char limit in long macOS tmpdir, use short socket path.
	if len(addr) > 90 {
		addr = "127.0.0.1:0"
	}

	h, err := New(Config{
		Backend: mockB,
		Addr:    addr,
		SHMDir:  dir,
		GPUPref: "software",
		AppName: "EtchLiveTest",
		NowFn:   nowFn,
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

	// 1. Connect Client #1 drawing solid blue (20, 90, 220, 255).
	c1, _ := startMockClientSession(t, h.Addr(), 160, 120, scene.PackRGBA8(20, 90, 220, 255))
	mw := mockB.Windows()[0]
	// Wait for Process A to receive WinOpShow before ticking mock DisplayLink.
	showDeadline := time.Now().Add(time.Second)
	for time.Now().Before(showDeadline) && !h.clientRequestedFrame.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	// Simulate host DisplayLink/vsync tick for Frame #1 on mock backend.
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 80, 60, [4]byte{20, 90, 220, 255})

	// 2. Inject synchronous KeyPressed & PointerDown on Process A window -> verifies sync OutcomeHandled & state mutation -> Frame #2!
	var keyOut driver.EventOutcome
	h.onMainSync(func() {
		keyOut = mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeyR})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: 20, Y: 20, Button: 1})
	})
	if keyOut != driver.OutcomeHandled {
		t.Fatalf("sync KeyPressed outcome = %v, want OutcomeHandled", keyOut)
	}
	// Give Client #1 a moment to process PointerDown -> RequestFrame, then tick vsync on mock backend.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && !h.clientRequestedFrame.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 80, 60, [4]byte{40, 210, 120, 255})

	// 3. Disconnect Client #1, enter animated Building tooltip state, and verify Process A stays alive with 1 OS window and animates frames!
	stopClientSession(c1)
	h.SetBuilding("card.go")

	var frameT1, frameT2 []byte
	h.onMainSync(func() {
		clockNS.Add(int64(40 * time.Millisecond))
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	frameT1, _, _, _, _ = h.LastPixels()
	h.onMainSync(func() {
		clockNS.Add(int64(160 * time.Millisecond))
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	frameT2, _, _, _, _ = h.LastPixels()
	if bytes.Equal(frameT1, frameT2) {
		t.Fatal("expected animated Etch building tooltip pixels to change across time steps")
	}

	// 4. Connect Client #2 (purple 180, 60, 200, 255) -> verifies same OS window reused (WindowCount == 1) and pixels swap cleanly.
	c2, _ := startMockClientSession(t, h.Addr(), 160, 120, scene.PackRGBA8(180, 60, 200, 255))
	defer stopClientSession(c2)

	if gotWins := len(mockB.Windows()); gotWins != 1 {
		t.Fatalf("mock backend window count = %d after reload, want 1 (reused window)", gotWins)
	}
	// Wait for Client #2's first purple frame to render (top-left outside overlay pill) before advancing TTL clock.
	waitForPixel(t, h, 8, 8, [4]byte{180, 60, 200, 255})
	// Advance past synced confirmation TTL cleanly and verify base purple frame fills the center.
	clockNS.Add(int64(2 * time.Second))
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 80, 90, [4]byte{180, 60, 200, 255})
	waitForPixel(t, h, 20, 90, [4]byte{180, 60, 200, 255})
}

func TestLiveHostStartupCompileErrorResilience(t *testing.T) {
	t.Parallel()
	mockB := mock.New()
	dir := t.TempDir()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  dir,
		GPUPref: "software",
		AppName: "ErrTest",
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

	// SetError before any client connects must open standby live window cleanly.
	h.SetError("Compile Error", "main.go:14: undefined: bogusSymbol")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(mockB.Windows()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if len(mockB.Windows()) != 1 {
		t.Fatalf("expected 1 standby error window, got %d", len(mockB.Windows()))
	}

	// Sync key queries must return immediately without hanging while crashed/errored.
	mw := mockB.Windows()[0]
	var out driver.EventOutcome
	h.onMainSync(func() {
		out = mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.KeyPressed, Key: driver.KeyA})
	})
	if out != driver.OutcomeIgnored {
		t.Fatalf("KeyPressed during error overlay = %v, want OutcomeIgnored", out)
	}

	pix, _, w, ht, ok := h.LastPixels()
	if !ok || w <= 0 || ht <= 0 || len(pix) == 0 {
		t.Fatalf("expected rendered error overlay pixels, got ok=%v %dx%d", ok, w, ht)
	}
}

func runGlyphReloadParityCheck(t *testing.T, r gpu.Renderer) {
	t.Helper()
	const W, H = 128, 128

	dstRes := gpu.Resources{
		MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		Images:     gpu.NewImageCache(64 * 1024),
	}
	var reader gpu.StreamReader
	var dstPlan scene.FramePlan

	buildClientFrame := func(putsBeforeTarget int, leftFill, rightFill byte) []byte {
		mask := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
		var target atlas.Slot
		for i := range putsBeforeTarget {
			s, ok := mask.Alloc(16, 16, 1)
			if !ok {
				t.Fatalf("mask.Alloc %d failed", i)
			}
			pix := make([]byte, 16*16)
			for y := range 16 {
				for x := range 16 {
					if x < 8 {
						pix[y*16+x] = leftFill
					} else {
						pix[y*16+x] = rightFill
					}
				}
			}
			mask.Put(s, pix, 16)
			if i == 0 {
				target = s
			}
		}

		sc := scene.NewScene(nil)
		sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		glyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(target.Page), 0, 0, W, H, float32(target.X), float32(target.Y), float32(target.W), float32(target.H), scene.PrimFlagInlineColor, 0)
		glyph.InlineColor = scene.PackRGBA8(255, 255, 255, 255)
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
			glyph,
		})
		plan := sc.Compile(image.Rect(0, 0, W, H), 1, 0)
		var w gpu.StreamWriter
		pkt, err := w.EncodeFrame(nil, plan, gpu.Resources{MaskAtlas: mask}, true)
		if err != nil {
			t.Fatalf("EncodeFrame: %v", err)
		}
		return pkt
	}

	readPixel := func() ([4]byte, [4]byte) {
		rb, ok := r.(gpu.ReadbackRenderer)
		if !ok {
			t.Fatal("renderer does not implement ReadbackRenderer")
		}
		pix := make([]byte, W*H*4)
		stride, rw, rh, got := rb.Readback(pix)
		if !got || rw != W || rh != H {
			t.Fatalf("Readback failed: got=%v %dx%d", got, rw, rh)
		}
		at := func(x, y int) [4]byte {
			off := y*stride + x*4
			return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
		}
		return at(32, 64), at(96, 64)
	}

	// Client #1: 3 puts (version == 3), left half white (0xFF), right half black (0x00).
	pkt1 := buildClientFrame(3, 0xFF, 0x00)
	if _, err := reader.DecodeFrame(pkt1, &dstPlan, dstRes); err != nil {
		t.Fatalf("DecodeFrame 1: %v", err)
	}
	if _, err := r.Render(&dstPlan, dstRes); err != nil {
		t.Fatalf("Render 1: %v", err)
	}
	left1, right1 := readPixel()
	if left1[0] < 240 || right1[0] > 15 {
		t.Fatalf("client 1 unexpected glyph pixels: left=%v right=%v", left1, right1)
	}

	// Simulate Process A reload reset + Client #2 (1 put -> version == 1 < 3, inverted mask).
	if sr, ok := r.(gpu.SessionResetter); ok {
		sr.ResetSession()
	}
	reader.GenOffset += 1 << 32
	for id := atlas.PageID(0); id < atlas.MaxPages; id++ {
		dstRes.MaskAtlas.ReleasePageSnapshot(id)
	}
	pkt2 := buildClientFrame(1, 0x00, 0xFF)
	if _, err := reader.DecodeFrame(pkt2, &dstPlan, dstRes); err != nil {
		t.Fatalf("DecodeFrame 2: %v", err)
	}
	dstPlan.FullDamage = true
	dstPlan.DamageRects = append(dstPlan.DamageRects[:0], dstPlan.Viewport)
	dstPlan.DamageUnion = dstPlan.Viewport
	dstPlan.SlabReallocated = true
	dstPlan.LayersDirty = true
	if _, err := r.Render(&dstPlan, dstRes); err != nil {
		t.Fatalf("Render 2: %v", err)
	}
	left2, right2 := readPixel()
	if left2[0] > 15 || right2[0] < 240 {
		t.Fatalf("client 2 rendered stale/corrupt glyph mask after reload: left=%v right=%v", left2, right2)
	}
}

func TestLiveHostGlyphAtlasReloadParitySoftware(t *testing.T) {
	t.Parallel()
	sw := software.NewRenderer(128, 128, 1)
	defer sw.Destroy()
	runGlyphReloadParityCheck(t, sw)
}

func runOverlayOverEarlyZSceneCheck(t *testing.T, r gpu.Renderer) {
	t.Helper()
	const W, H = 640, 320
	vp := image.Rect(0, 0, W, H)

	res := gpu.Resources{
		MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 512, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		Images:     gpu.NewImageCache(64 * 1024),
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pLight, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.97, 0.98, 0.99, 1}})
	pAlpha, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.97, 0.98, 0.99, 0.1}})
	sc.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(248, 250, 252, 255)),
		scene.InlineRectPrimitive(0, 16, 16, 200, 120, [4]float32{8, 8, 8, 8}, 0, scene.PackRGBA8(240, 244, 248, 255)),
		scene.RectPrimitive(0, 160, 220, 320, 100, [4]float32{}, 0, pLight, 0),
		scene.RectPrimitive(0, 24, 24, 40, 40, [4]float32{}, 0, pAlpha, 0),
	})
	base := sc.Compile(vp, 1, 0)
	if base.Flags&scene.PlanHasOpaqueEarlyZ == 0 || len(base.EarlyZBatches) == 0 || base.EarlyZTotalPrims == 0 {
		t.Fatalf("test scene did not activate PlanHasOpaqueEarlyZ (flags=%v batches=%d prims=%d)", base.Flags, len(base.EarlyZBatches), base.EarlyZTotalPrims)
	}

	readAt := func(x, y int) [4]byte {
		rb, ok := r.(gpu.ReadbackRenderer)
		if !ok {
			t.Fatal("renderer does not implement ReadbackRenderer")
		}
		pix := make([]byte, W*H*4)
		stride, rw, rh, got := rb.Readback(pix)
		if !got || rw != W || rh != H {
			t.Fatalf("Readback failed: got=%v %dx%d", got, rw, rh)
		}
		off := y*stride + x*4
		return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	}

	ov := NewOverlay(nil)
	defer ov.Close()
	ov.SetBuilding("dashboard.go")

	ovR, ok := r.(gpu.OverlayRenderer)
	if !ok {
		t.Fatal("renderer does not implement gpu.OverlayRenderer")
	}
	var ovPlan scene.FramePlan
	now := time.Now()
	ovRes, _, active, _ := ov.BuildPlan(&ovPlan, vp, 1, now)
	if !active {
		t.Fatal("expected active building overlay")
	}
	if _, err := r.Render(base, res); err != nil {
		t.Fatalf("Render EarlyZ base: %v", err)
	}
	if _, err := ovR.RenderOverlay(&ovPlan, ovRes); err != nil {
		t.Fatalf("RenderOverlay building over EarlyZ scene: %v", err)
	}
	_ = r.Present()
	const sampleX, sampleY = W / 2, H - 18 - 34 + 4
	pillPx := readAt(sampleX, sampleY)
	maxCh := max(pillPx[0], max(pillPx[1], pillPx[2]))
	minCh := min(pillPx[0], min(pillPx[1], pillPx[2]))
	if pillPx[0] >= 60 || pillPx[1] >= 60 || pillPx[2] >= 60 || maxCh-minCh > 10 {
		t.Fatalf("bottom-center grayscale overlay pill invisible or tinted over EarlyZ scene: pixel(%d,%d)=%v, want dark neutral grayscale interior", sampleX, sampleY, pillPx)
	}

	// Hide overlay and repair the EarlyZ app frame under prevRect.
	ov.SetHidden()
	_, prevRect, activeAfter, _ := ov.BuildPlan(&ovPlan, vp, 1, now.Add(time.Millisecond))
	if activeAfter || prevRect.Empty() {
		t.Fatalf("expected activeAfter=false and non-empty prevRect, got active=%v prevRect=%v", activeAfter, prevRect)
	}
	base.FullDamage = false
	base.BufferAge = 1
	base.DamageRects = []image.Rectangle{prevRect}
	if _, err := r.Render(base, res); err != nil {
		t.Fatalf("Render overlay flush frame: %v", err)
	}
	_ = r.Present()
	restoredPx := readAt(sampleX, sampleY)
	if restoredPx[0] < 220 || restoredPx[1] < 220 || restoredPx[2] < 220 {
		t.Fatalf("bottom-center app background not restored after hiding overlay: pixel(%d,%d)=%v", sampleX, sampleY, restoredPx)
	}
}

func TestLiveHostOverlayOverEarlyZSoftware(t *testing.T) {
	t.Parallel()
	sw := software.NewRenderer(640, 320, 1)
	defer sw.Destroy()
	runOverlayOverEarlyZSceneCheck(t, sw)
}

type focusSpyBackend struct {
	driver.Backend
	wins []*focusSpyWindow
}

func (b *focusSpyBackend) NewWindow(opts *driver.WindowOptions, h driver.WindowHandler) (driver.Window, error) {
	w, err := b.Backend.NewWindow(opts, h)
	if err != nil {
		return nil, err
	}
	sw := &focusSpyWindow{Window: w}
	b.wins = append(b.wins, sw)
	return sw, nil
}

type focusSpyWindow struct {
	driver.Window
	focused           atomic.Bool
	showCalls         atomic.Int32
	showInactiveCalls atomic.Int32
	focusCalls        atomic.Int32
}

func (w *focusSpyWindow) Show() {
	w.showCalls.Add(1)
	w.focused.Store(true)
	w.Window.Show()
}

func (w *focusSpyWindow) ShowInactive() {
	w.showInactiveCalls.Add(1)
	w.Window.ShowInactive()
}

func (w *focusSpyWindow) Focus() {
	w.focusCalls.Add(1)
	w.focused.Store(true)
	w.Window.Focus()
}

func (w *focusSpyWindow) Blur() {
	w.focused.Store(false)
	w.Window.Blur()
}

func (w *focusSpyWindow) IsFocused() bool { return w.focused.Load() }

func TestLiveHostReloadPreservesFocusState(t *testing.T) {
	mockB := mock.New()
	spyB := &focusSpyBackend{Backend: mockB}

	h, err := New(Config{
		Backend: spyB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "FocusLiveTest",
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

	// 1. Connect Client #1 and render Frame #1 so initial Show() has landed on Process A.
	c1, _ := startMockClientSession(t, h.Addr(), 160, 120, scene.PackRGBA8(30, 80, 160, 255))
	mw := mockB.Windows()[0]
	showDeadline := time.Now().Add(time.Second)
	for time.Now().Before(showDeadline) && !h.clientRequestedFrame.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 20, 20, [4]byte{30, 80, 160, 255})

	var sw *focusSpyWindow
	h.onMainSync(func() {
		if len(spyB.wins) == 1 {
			sw = spyB.wins[0]
		}
	})
	if sw == nil {
		t.Fatal("expected 1 window")
	}
	if got := sw.showCalls.Load(); got != 1 {
		t.Fatalf("initial showCalls = %d, want 1", got)
	}

	// Simulate user switching focus to their editor before saving a file.
	h.onMainSync(func() {
		sw.Blur()
	})
	if sw.IsFocused() {
		t.Fatal("expected blurred window to report unfocused")
	}

	// 2. Reload to Client #2 (calls st.w.Show() and also st.w.Focus() during startup).
	stopClientSession(c1)
	c2, _ := startMockClientSession(t, h.Addr(), 160, 120, scene.PackRGBA8(180, 60, 200, 255))
	defer stopClientSession(c2)

	// Explicitly exercise client-side w.Focus() during startup before Frame #1.
	clientOnMain(c2.b, func() {
		c2.w.Focus()
	})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && !h.clientRequestedFrame.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 20, 20, [4]byte{180, 60, 200, 255})

	var winCount int
	h.onMainSync(func() {
		winCount = len(spyB.wins)
	})
	if winCount != 1 {
		t.Fatalf("window count after reload = %d, want 1", winCount)
	}
	if sw.IsFocused() {
		t.Fatal("reloaded window stole focus back despite being blurred prior to refresh")
	}
	if sc, fc := sw.showCalls.Load(), sw.focusCalls.Load(); sc != 1 || fc != 0 {
		t.Fatalf("unexpected focus/activate calls across reload: showCalls=%d focusCalls=%d, want 1 and 0", sc, fc)
	}
}

func TestLiveHostTier2StandbyToStyledWindow(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "StandbyTier2",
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

	h.SetError("Compile Error", "main.go:8: syntax error")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(mockB.Windows()) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if len(mockB.Windows()) != 1 {
		t.Fatalf("expected 1 standby window, got %d", len(mockB.Windows()))
	}
	standbyWin := mockB.Windows()[0]

	// Fix build and connect real app requesting custom frameless / hiddenInset chrome.
	c1, _ := startMockClientSessionWithOpts(t, h.Addr(), &driver.WindowOptions{
		Title:         "Custom Styled App",
		Width:         320,
		Height:        240,
		Frameless:     true,
		TitleBarStyle: "hiddenInset",
		Surface:       true,
		Opacity:       1,
	}, scene.PackRGBA8(40, 140, 220, 255))
	defer stopClientSession(c1)

	wins := mockB.Windows()
	if len(wins) != 2 {
		t.Fatalf("expected standby window replaced by styled window (total 2), got %d", len(wins))
	}
	if !standbyWin.IsClosed() {
		t.Fatal("expected standby window to be closed after replacement")
	}
	styledWin := wins[1]
	if styledWin.IsClosed() || !styledWin.Opts.Frameless || styledWin.Opts.TitleBarStyle != "hiddenInset" ||
		styledWin.Opts.Width != 320 || styledWin.Opts.Height != 240 {
		t.Fatalf("replacement window did not apply exact user style: closed=%v opts=%+v", styledWin.IsClosed(), styledWin.Opts)
	}

	reqDeadline := time.Now().Add(time.Second)
	for time.Now().Before(reqDeadline) && !h.clientRequestedFrame.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		styledWin.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 40, 40, [4]byte{40, 140, 220, 255})
	if h.windowLost.Load() {
		t.Fatal("replacing standby window must not set windowLost or quit host")
	}
}

func TestLiveHostTier2ImmutableStyleChangePreservesBoundsAndFocus(t *testing.T) {
	mockB := mock.New()
	spyB := &focusSpyBackend{Backend: mockB}
	h, err := New(Config{
		Backend: spyB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "Tier2StyleChange",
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

	c1, _ := startMockClientSessionWithOpts(t, h.Addr(), &driver.WindowOptions{
		Title:         "App V1",
		Width:         240,
		Height:        180,
		TitleBarStyle: "default",
	}, scene.PackRGBA8(30, 80, 160, 255))

	mw1 := mockB.Windows()[0]
	var sw1 *focusSpyWindow
	h.onMainSync(func() {
		sw1 = spyB.wins[0]
	})
	waitForClientRequest(t, h)
	h.onMainSync(func() {
		mw1.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 20, 20, [4]byte{30, 80, 160, 255})

	// User repositions/resizes window and switches focus to their editor.
	customBounds := driver.Rect{X: 120, Y: 80, Width: 300, Height: 220}
	h.onMainSync(func() {
		sw1.SetBounds(customBounds)
		sw1.Blur()
	})
	stopClientSession(c1)

	// Client #2 changes immutable chrome option (TitleBarStyle) with different initial Width/Height.
	c2, _ := startMockClientSessionWithOpts(t, h.Addr(), &driver.WindowOptions{
		Title:         "App V2",
		Width:         960,
		Height:        640,
		TitleBarStyle: "hiddenInset",
	}, scene.PackRGBA8(190, 90, 40, 255))
	defer stopClientSession(c2)

	if len(mockB.Windows()) != 2 || len(spyB.wins) != 2 {
		t.Fatalf("expected Tier 2 window recreate (2 windows total), got mock=%d spy=%d", len(mockB.Windows()), len(spyB.wins))
	}
	mw2 := mockB.Windows()[1]
	sw2 := spyB.wins[1]
	if !mw1.IsClosed() || mw2.IsClosed() || mw2.Opts.TitleBarStyle != "hiddenInset" {
		t.Fatalf("unexpected Tier 2 window state: w1Closed=%v w2Closed=%v w2Style=%q", mw1.IsClosed(), mw2.IsClosed(), mw2.Opts.TitleBarStyle)
	}
	if b := sw2.Bounds(); b != customBounds {
		t.Fatalf("Tier 2 recreated window lost bounds: got=%+v want=%+v", b, customBounds)
	}
	if sw2.IsFocused() || sw2.showCalls.Load() != 0 || sw2.showInactiveCalls.Load() == 0 {
		t.Fatalf("Tier 2 recreated window stole focus: focused=%v showCalls=%d showInactive=%d",
			sw2.IsFocused(), sw2.showCalls.Load(), sw2.showInactiveCalls.Load())
	}

	// Because oldWin was visible, recreateWindowOnMain shows mw2 inactive and WinOpShow
	// directly kicks Client #2 with SurfaceFrame without needing RequestFrame first.
	waitForPixel(t, h, 20, 20, [4]byte{190, 90, 40, 255})
}

func TestLiveHostStateVaultAcrossReloads(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "VaultLiveTest",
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

	c1, _ := startMockClientSession(t, h.Addr(), 160, 120, scene.PackRGBA8(10, 20, 30, 255))
	cb1 := c1.b.(*client.Backend)
	bigBlob := bytes.Repeat([]byte{0xAB, 0xCD, 0xEF, 0x01}, 16*1024) // 64 KiB
	if err := cb1.StatePut("nav.route", []byte(`{"page":"billing"}`)); err != nil {
		t.Fatalf("StatePut nav.route: %v", err)
	}
	if err := cb1.StatePut("scene.billing.blob", bigBlob); err != nil {
		t.Fatalf("StatePut bigBlob: %v", err)
	}
	stopClientSession(c1)

	discDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(discDeadline) && h.ActiveClientConnected() {
		time.Sleep(5 * time.Millisecond)
	}
	if keys, total := h.StateVaultStats(); keys != 2 || total != len(`{"page":"billing"}`)+len(bigBlob) {
		t.Fatalf("unexpected vault stats across reload: keys=%d total=%d", keys, total)
	}

	c2, _ := startMockClientSession(t, h.Addr(), 160, 120, scene.PackRGBA8(40, 50, 60, 255))
	defer stopClientSession(c2)
	cb2 := c2.b.(*client.Backend)

	gotRoute, found, err := cb2.StateGet("nav.route")
	if err != nil || !found || string(gotRoute) != `{"page":"billing"}` {
		t.Fatalf("Client #2 StateGet route failed: got=%q found=%v err=%v", gotRoute, found, err)
	}
	gotBlob, found, err := cb2.StateGet("scene.billing.blob")
	if err != nil || !found || !bytes.Equal(gotBlob, bigBlob) {
		t.Fatalf("Client #2 StateGet blob failed: len=%d found=%v err=%v", len(gotBlob), found, err)
	}
	all, err := cb2.StateGetAll()
	if err != nil || len(all) != 2 {
		t.Fatalf("Client #2 StateGetAll failed: len=%d err=%v", len(all), err)
	}

	h.ClearStateVault()
	if keys, total := h.StateVaultStats(); keys != 0 || total != 0 {
		t.Fatalf("expected empty vault after ClearStateVault, got %d/%d", keys, total)
	}
}

func TestLiveHostOverlayFadeRestoresAppPixelsCleanly(t *testing.T) {
	mockB := mock.New()
	var clockNS atomic.Int64
	clockNS.Store(time.Unix(1700000000, 0).UnixNano())

	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "FadeCleanTest",
		NowFn:   func() time.Time { return time.Unix(0, clockNS.Load()) },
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

	const W, H = 320, 200
	bgColor := scene.PackRGBA8(245, 247, 250, 255)
	c1, _ := startMockClientSession(t, h.Addr(), W, H, bgColor)
	defer stopClientSession(c1)

	mw := mockB.Windows()[0]
	waitForClientRequest(t, h)
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, W/2, H-18-17, [4]byte{245, 247, 250, 255})

	// Trigger synced pill over bright background and pump SurfaceFrame to composite it.
	h.SetSynced(25 * time.Millisecond)
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	sampleX, sampleY := W/2, H-18-30
	activePx := waitForPixelPred(t, h, sampleX, sampleY, func(px [4]byte) bool {
		return px[0] < 120
	}, "dark grayscale pill pixel")

	// Verify real Gaussian drop shadow casts a smooth monotonic falloff below pill bottom (y=182).
	pix, stride, _, _, ok := h.LastPixels()
	if !ok {
		t.Fatal("LastPixels unavailable during active pill shadow check")
	}
	shadowNear := pixelAt(pix, stride, W/2, H-18+3) // y=185 (near pill bottom)
	shadowFar := pixelAt(pix, stride, W/2, H-18+11) // y=193 (further into blur tail)
	if !(shadowNear[0] < shadowFar[0] && shadowFar[0] < 245) {
		t.Fatalf("expected smooth Gaussian shadow falloff (near < far < 245), got near=%v far=%v", shadowNear, shadowFar)
	}

	// Step halfway through fade (850ms) -> still composites cleanly.
	clockNS.Add(int64(850 * time.Millisecond))
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	fadePx := waitForPixelPred(t, h, sampleX, sampleY, func(px [4]byte) bool {
		return px[0] > activePx[0] && px[0] < 245
	}, "partial fade pixel")
	_ = fadePx

	// Expire past syncedDisplayTTL -> app pixels (both pill body & outer shadow halo) restore cleanly.
	clockNS.Add(int64(500 * time.Millisecond))
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, sampleX, sampleY, [4]byte{245, 247, 250, 255})
	waitForPixel(t, h, W/2, H-18+3, [4]byte{245, 247, 250, 255})
	waitForPixel(t, h, W/2, H-18+11, [4]byte{245, 247, 250, 255})
}

func TestLiveHostHotPatchUnifiedDiffAndToggle(t *testing.T) {
	mockB := mock.New()
	var clockNS atomic.Int64
	clockNS.Store(time.Unix(1700000000, 0).UnixNano())
	nowFn := func() time.Time { return time.Unix(0, clockNS.Load()) }

	h, err := New(Config{
		Backend:  mockB,
		Addr:     "127.0.0.1:0",
		SHMDir:   t.TempDir(),
		GPUPref:  "software",
		AppName:  "HotDiffTest",
		ShowDiff: true,
		NowFn:    nowFn,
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

	const W, H = 200, 160
	c1, _ := startMockClientSession(t, h.Addr(), W, H, scene.PackRGBA8(255, 255, 255, 255))
	defer stopClientSession(c1)

	mw := mockB.Windows()[0]
	waitForClientRequest(t, h)
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 40, 40, [4]byte{255, 255, 255, 255})

	pumpIncrementalCard := func(rgba uint32) {
		t.Helper()
		done := make(chan struct{})
		clientOnMain(c1.b, func() {
			defer close(done)
			c1.sc.UpdateChunk(c1.chunk, []scene.Primitive{
				scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
				scene.InlineRectPrimitive(0, 20, 20, 60, 40, [4]float32{}, 0, rgba),
			})
			c1.s.RequestFrame(driver.FrameImmediate)
		})
		<-done
		waitForClientRequest(t, h)
		h.onMainSync(func() {
			mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
		})
	}

	// Draw initial white background + blue card without BeginHotPatch -> zero diff boxes.
	pumpIncrementalCard(scene.PackRGBA8(30, 90, 210, 255))
	waitForPixel(t, h, 40, 40, [4]byte{30, 90, 210, 255})
	h.overlay.mu.Lock()
	initialDiffCount := len(h.overlay.diffRects)
	h.overlay.mu.Unlock()
	if initialDiffCount != 0 {
		t.Fatalf("expected 0 diff rects on initial incremental draw, got %d", initialDiffCount)
	}

	// Arm unified hot-patch window, mutate card to green -> same Host diff path emits card diff box!
	h.BeginHotPatch()
	pumpIncrementalCard(scene.PackRGBA8(40, 200, 110, 255))
	h.SetSynced(2 * time.Millisecond)

	waitDeadline := time.Now().Add(2 * time.Second)
	var rects []image.Rectangle
	for time.Now().Before(waitDeadline) {
		h.overlay.mu.Lock()
		rects = append([]image.Rectangle(nil), h.overlay.diffRects...)
		h.overlay.mu.Unlock()
		if len(rects) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(rects) != 1 || !image.Rect(20, 20, 80, 60).Overlaps(rects[0]) {
		t.Fatalf("expected unified Tier 0 diff rect covering card (20,20)-(80,60), got %v", rects)
	}

	// Toggling diff off clears diff boxes immediately and suppresses subsequent hot-patches.
	h.SetDiffEnabled(false)
	h.overlay.mu.Lock()
	afterDisable := len(h.overlay.diffRects)
	h.overlay.mu.Unlock()
	if afterDisable != 0 {
		t.Fatalf("expected SetDiffEnabled(false) to clear diffRects, got %d", afterDisable)
	}

	h.BeginHotPatch()
	pumpIncrementalCard(scene.PackRGBA8(220, 70, 50, 255))
	h.SetSynced(2 * time.Millisecond)
	waitForPixelPred(t, h, 40, 40, func(px [4]byte) bool { return px[0] > 180 }, "red card without diff")
	h.overlay.mu.Lock()
	disabledDiffCount := len(h.overlay.diffRects)
	h.overlay.mu.Unlock()
	if disabledDiffCount != 0 {
		t.Fatalf("expected 0 diff rects while disabled, got %d", disabledDiffCount)
	}

	// Re-enable diff, arm BeginHotPatch, then advance clock past hotPatchDiffWindow -> natural expiry without diff!
	h.SetDiffEnabled(true)
	h.BeginHotPatch()
	clockNS.Add(int64(hotPatchDiffWindow + 50*time.Millisecond))
	pumpIncrementalCard(scene.PackRGBA8(90, 90, 200, 255))
	waitForPixelPred(t, h, 40, 40, func(px [4]byte) bool { return px[2] > 180 }, "normal purple card after TTL")
	h.overlay.mu.Lock()
	expiredDiffCount := len(h.overlay.diffRects)
	h.overlay.mu.Unlock()
	if expiredDiffCount != 0 {
		t.Fatalf("expected 0 diff rects after expired hot-patch window, got %d", expiredDiffCount)
	}

	// Verify CancelHotPatch clears armed window immediately without waiting for TTL.
	h.BeginHotPatch()
	h.CancelHotPatch()
	if h.pendingDiffUntilNS.Load() != 0 {
		t.Fatal("expected CancelHotPatch to clear pendingDiffUntilNS immediately")
	}
}

func TestLivePopupMenuPaletteAndClickRoundTrip(t *testing.T) {
	mockB := mock.New()
	h, err := New(Config{
		Backend: mockB,
		Addr:    "127.0.0.1:0",
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "MenuRoundTripTest",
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

	c1, _ := startMockClientSession(t, h.Addr(), 320, 200, scene.PackRGBA8(20, 20, 20, 255))
	defer stopClientSession(c1)

	swatchCol := driver.Color{R: 239, G: 68, B: 68, A: 255}
	swatchIcon := driver.SwatchIcon(swatchCol)
	popupMenu := &driver.Menu{
		Items: []*driver.MenuItem{
			{ID: 10, Label: "Rename", Enabled: true, Visible: true, Icon: swatchIcon},
			{
				ID: 20, Label: "Color", Type: driver.MenuItemSubmenu, Enabled: true, Visible: true,
				Submenu: &driver.Menu{
					Palette: true,
					Items: []*driver.MenuItem{
						{ID: 21, Label: "Red", Type: driver.MenuItemRadio, Checked: true, Enabled: true, Visible: true, Swatch: &swatchCol, Icon: swatchIcon},
						{ID: 22, Label: "Blue", Type: driver.MenuItemRadio, Enabled: true, Visible: true, Swatch: &driver.Color{R: 59, G: 130, B: 246, A: 255}},
					},
				},
			},
		},
	}

	appMenu := &driver.Menu{
		Items: []*driver.MenuItem{{ID: 1, Label: "File", Enabled: true, Visible: true}},
	}
	doneSend := make(chan struct{})
	clientOnMain(c1.b, func() {
		defer close(doneSend)
		c1.b.SetApplicationMenu(appMenu)
		c1.b.UpdateMenuItem(&driver.MenuItem{ID: 1, Label: "File Updated", Enabled: false, Visible: true})
		c1.b.PopupMenu(popupMenu, c1.w, &driver.Point{X: 120, Y: 80})
	})
	<-doneSend

	deadline := time.Now().Add(2 * time.Second)
	var popups []mock.Popup
	for time.Now().Before(deadline) {
		popups = mockB.Popups()
		if len(popups) > 0 && mockB.AppMenu() != nil && len(mockB.MenuUpdates()) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(popups) != 1 {
		t.Fatalf("host Popups count = %d, want 1", len(popups))
	}
	got := popups[0]
	if got.Pos == nil || got.Pos.X != 120 || got.Pos.Y != 80 {
		t.Fatalf("popup Pos = %+v, want (120,80)", got.Pos)
	}
	if len(got.Menu.Items) != 2 || got.Menu.Items[0].Icon == nil || len(got.Menu.Items[0].Icon.PNG) == 0 {
		t.Fatalf("popup item 0 icon missing: %+v", got.Menu.Items)
	}
	pal := got.Menu.Items[1]
	if pal.Submenu == nil || !pal.Submenu.Palette || len(pal.Submenu.Items) != 2 {
		t.Fatalf("popup palette submenu = %+v", pal.Submenu)
	}
	if pal.Submenu.Items[0].Swatch == nil || *pal.Submenu.Items[0].Swatch != swatchCol {
		t.Fatalf("popup swatch 0 = %+v, want %+v", pal.Submenu.Items[0].Swatch, swatchCol)
	}
	if gotApp := mockB.AppMenu(); gotApp == nil || len(gotApp.Items) != 1 || gotApp.Items[0].ID != 1 {
		t.Fatalf("host AppMenu = %+v", gotApp)
	}
	if ups := mockB.MenuUpdates(); len(ups) != 1 || ups[0].Label != "File Updated" || ups[0].Enabled {
		t.Fatalf("host MenuUpdates = %+v", ups)
	}

	h.onMainSync(func() {
		mockB.ClickMenuItem(21)
	})
	select {
	case clickedID := <-c1.menuClicks:
		if clickedID != 21 {
			t.Fatalf("client MenuItemClicked = %d, want 21", clickedID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for MsgMenuClick on client")
	}

	h.onMainSync(func() {
		mockB.Windows()[0].ClickMenuItem(1)
	})
	select {
	case clickedID := <-c1.menuClicks:
		if clickedID != 1 {
			t.Fatalf("client window MenuItemClicked = %d, want 1", clickedID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for window MsgMenuClick on client")
	}
}

func TestLiveHostEarlyAckPipelinesAcrossMainThreadStall(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	addr := filepath.Join(dir, "live.sock")
	if len(addr) > 90 {
		addr = "127.0.0.1:0"
	}
	h, err := New(Config{
		Backend: mock.New(),
		Addr:    addr,
		SHMDir:  dir,
		GPUPref: "software",
		AppName: "EarlyAckPipeline",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	defer func() {
		h.Quit()
		<-hostDone
	}()

	const initRGBA = 0xFF102030 // opaque (R=0x30, G=0x20, B=0x10) in little-endian RGBA8
	st, _ := startMockClientSession(t, h.Addr(), 160, 120, initRGBA)
	defer stopClientSession(st)

	// Render initial full frame and verify host renders it.
	waitForClientRequest(t, h)
	initDone := make(chan error, 1)
	clientOnMain(st.b, func() {
		vp := image.Rect(0, 0, 160, 120)
		plan := st.sc.Compile(vp, 1, 0)
		_, rerr := st.r.Render(plan, st.res)
		initDone <- rerr
	})
	if rerr := <-initDone; rerr != nil {
		t.Fatalf("initial Render: %v", rerr)
	}
	waitForPixel(t, h, 40, 40, [4]byte{0x30, 0x20, 0x10, 0xFF})

	// Stall Process A's main thread so posted frames queue up behind it.
	enteredCh := make(chan struct{})
	blockCh := make(chan struct{})
	h.postMain(func() {
		close(enteredCh)
		<-blockCh
	})
	<-enteredCh

	// Steady delta frame #1 must receive early SHM ACK promptly (< 50ms) even while main is blocked.
	f1Done := make(chan time.Duration, 1)
	f1Err := make(chan error, 1)
	clientOnMain(st.b, func() {
		t0 := time.Now()
		st.sc.UpdateChunk(st.chunk, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(11, 22, 33, 255)),
		})
		plan := st.sc.Compile(image.Rect(0, 0, 160, 120), 1, st.r.BufferAge())
		_, rerr := st.r.Render(plan, st.res)
		f1Err <- rerr
		f1Done <- time.Since(t0)
	})
	if rerr := <-f1Err; rerr != nil {
		close(blockCh)
		t.Fatalf("delta frame 1 Render: %v", rerr)
	}
	if dur := <-f1Done; dur >= 50*time.Millisecond {
		close(blockCh)
		t.Fatalf("delta frame 1 Render blocked %v during main-thread stall, expected < 50ms early ACK", dur)
	}
	if got := h.pendingFrames.Load(); got != 1 {
		close(blockCh)
		t.Fatalf("pendingFrames after delta 1 = %d, want 1", got)
	}

	// Steady delta frame #2 while frame #1 is still pending must hit backpressure (wait until stall clears).
	f2Done := make(chan error, 1)
	clientOnMain(st.b, func() {
		st.sc.UpdateChunk(st.chunk, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(44, 55, 66, 255)),
		})
		plan := st.sc.Compile(image.Rect(0, 0, 160, 120), 1, st.r.BufferAge())
		_, rerr := st.r.Render(plan, st.res)
		f2Done <- rerr
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && h.pendingFrames.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	if got := h.pendingFrames.Load(); got != 2 {
		close(blockCh)
		t.Fatalf("pendingFrames with delta 2 queued = %d, want 2", got)
	}
	select {
	case err := <-f2Done:
		close(blockCh)
		t.Fatalf("delta frame 2 completed unexpectedly while slot backpressured: err=%v", err)
	case <-time.After(15 * time.Millisecond):
	}

	// Release Process A's main thread; delta 1 and delta 2 must apply in FIFO order and show final pixel.
	close(blockCh)
	select {
	case rerr := <-f2Done:
		if rerr != nil {
			t.Fatalf("delta frame 2 Render: %v", rerr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for delta frame 2 Render after stall released")
	}
	waitForPixel(t, h, 40, 40, [4]byte{44, 55, 66, 255})
}

func TestHostWinHandlerClosedDestroysRendererImmediately(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, err := New(Config{
		Backend: mock.New(),
		Addr:    "127.0.0.1:0",
		SHMDir:  dir,
		GPUPref: "software",
		AppName: "CloseRendererOrder",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()

	st, _ := startMockClientSession(t, h.Addr(), 160, 120, 0xFF102030)
	defer stopClientSession(st)

	var rendererBefore, rendererAfterNil bool
	h.onMainSync(func() {
		rendererBefore = h.renderer != nil
		h.win.Close()
		rendererAfterNil = h.renderer == nil
	})
	<-hostDone

	if !rendererBefore {
		t.Fatal("expected active host renderer before Closed()")
	}
	if !rendererAfterNil {
		t.Fatal("expected hostWinHandler.Closed() to destroy and clear h.renderer before native surface teardown")
	}
	if !h.windowLost.Load() {
		t.Fatal("expected windowLost=true after hostWinHandler.Closed()")
	}
}
