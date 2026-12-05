package host

import (
	"bytes"
	"image"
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
	lastKey  driver.Key
	clicks   int
	doneCh   chan struct{}
}

func startMockClientSession(t *testing.T, addr string, width, height int, initRGBA uint32) (*testAppState, chan struct{}) {
	t.Helper()
	st := &testAppState{
		b:        client.NewBackend(addr),
		fillRGBA: initRGBA,
		doneCh:   make(chan struct{}),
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

	// Drive window creation on client's main thread.
	createdCh := make(chan error, 1)
	clientOnMain(st.b, func() {
		wh := &clientWinHandler{st: st, width: width, height: height}
		w, err := st.b.NewWindow(&driver.WindowOptions{
			Title:   "Live Client",
			Width:   width,
			Height:  height,
			Surface: true,
			Opacity: 1,
		}, wh)
		if err != nil {
			createdCh <- err
			return
		}
		st.w = w
		st.s = w.Surface()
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
			scene.InlineRectPrimitive(0, 0, 0, float32(width), float32(height), [4]float32{}, 0, st.fillRGBA),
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
func (a *clientAppHandler) QuitRequested() bool                  { return true }
func (a *clientAppHandler) Terminating()                         {}
func (a *clientAppHandler) Activated(bool)                       {}
func (a *clientAppHandler) DidBecomeActive()                     {}
func (a *clientAppHandler) DidResignActive()                     {}
func (a *clientAppHandler) OpenURLs([]string)                    {}
func (a *clientAppHandler) OpenFiles([]string)                   {}
func (a *clientAppHandler) MenuItemClicked(int)                  {}
func (a *clientAppHandler) ThemeChanged()                        {}
func (a *clientAppHandler) DisplaysChanged()                     {}
func (a *clientAppHandler) LocaleChanged()                       {}
func (a *clientAppHandler) PowerEvent(string)                    {}
func (a *clientAppHandler) NetworkChanged(driver.NetworkStatus)  {}
func (a *clientAppHandler) HotkeyPressed(int)                    {}
func (a *clientAppHandler) HotkeyBound(int, string)              {}
func (a *clientAppHandler) NotificationClicked(string)           {}
func (a *clientAppHandler) MemoryWarning()                       {}

type clientWinHandler struct {
	st            *testAppState
	width, height int
}

func (w *clientWinHandler) ShouldClose() bool   { return true }
func (w *clientWinHandler) Closed()             {}
func (w *clientWinHandler) Focused()            {}
func (w *clientWinHandler) Blurred()            {}
func (w *clientWinHandler) MenuItemClicked(int) {}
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
	// Advance past synced confirmation TTL cleanly and verify base purple frame fills the center.
	clockNS.Add(int64(2 * time.Second))
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	waitForPixel(t, h, 20, 90, [4]byte{180, 60, 200, 255})
}

func TestLiveHostStartupCompileErrorResilience(t *testing.T) {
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
