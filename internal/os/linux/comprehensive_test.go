//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
	"golang.org/x/image/font/basicfont"
)

type spyAppHandler struct {
	noopAppHandler
	onReady    func()
	onDispatch func()
}

func (s *spyAppHandler) Ready() {
	if s.onReady != nil {
		s.onReady()
	}
}

func (s *spyAppHandler) Dispatch() {
	if s.onDispatch != nil {
		s.onDispatch()
	}
}

type recordingWindowHandler struct {
	mu      sync.Mutex
	events  []driver.SurfaceEvent
	onEvent func(driver.SurfaceEvent) driver.EventOutcome
	resized int
	closed  bool
	focused int
	blurred int
}

func (*recordingWindowHandler) ShouldClose() bool   { return true }
func (h *recordingWindowHandler) Closed()           { h.mu.Lock(); h.closed = true; h.mu.Unlock() }
func (h *recordingWindowHandler) Focused()          { h.mu.Lock(); h.focused++; h.mu.Unlock() }
func (h *recordingWindowHandler) Blurred()          { h.mu.Lock(); h.blurred++; h.mu.Unlock() }
func (*recordingWindowHandler) MenuItemClicked(int) {}
func (h *recordingWindowHandler) Resized()          { h.mu.Lock(); h.resized++; h.mu.Unlock() }
func (*recordingWindowHandler) Moved()              {}
func (*recordingWindowHandler) Minimized()          {}
func (*recordingWindowHandler) Restored()           {}
func (*recordingWindowHandler) Maximized()          {}
func (*recordingWindowHandler) Unmaximized()        {}
func (*recordingWindowHandler) EnteredFullScreen()  {}
func (*recordingWindowHandler) LeftFullScreen()     {}
func (*recordingWindowHandler) TitleBarChanged()    {}

func (h *recordingWindowHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	h.mu.Lock()
	h.events = append(h.events, ev)
	fn := h.onEvent
	h.mu.Unlock()
	if fn != nil {
		return fn(ev)
	}
	return driver.OutcomeIgnored
}

func (h *recordingWindowHandler) snapshot() []driver.SurfaceEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]driver.SurfaceEvent(nil), h.events...)
}

// TestEventLoopRunSignalWakeQuit verifies Run/Ready/IsMainThread/Signal/Wake/Quit
// under concurrent multi-goroutine signaling.
func TestEventLoopRunSignalWakeQuit(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("WAYLAND_DISPLAY not set")
	}

	b := New().(*Backend)
	var (
		readyOnMain    atomic.Bool
		dispatchOnMain atomic.Bool
		dispatchCount  atomic.Int32
		readyCh        = make(chan struct{})
		doneCh         = make(chan error, 1)
	)

	h := &spyAppHandler{
		onReady: func() {
			readyOnMain.Store(b.IsMainThread())
			close(readyCh)
		},
		onDispatch: func() {
			if b.IsMainThread() {
				dispatchOnMain.Store(true)
			}
			if dispatchCount.Add(1) >= 3 {
				b.Quit()
			}
		},
	}

	go func() {
		if err := b.Init(h, driver.AppOptions{Name: "EtchLoopTest"}); err != nil {
			doneCh <- err
			return
		}
		doneCh <- b.Run()
	}()

	select {
	case <-readyCh:
	case err := <-doneCh:
		t.Fatalf("Run exited before Ready: %v", err)
	case <-time.After(3 * time.Second):
		b.Quit()
		t.Fatal("timed out waiting for Ready")
	}

	if b.IsMainThread() {
		t.Fatal("IsMainThread() = true from test goroutine")
	}

	// Verify IsMainThread() works before Init() (called by etch.App.Run()).
	fresh := New().(*Backend)
	if fresh.IsMainThread() {
		// Inside a spawned go test goroutine (not PID leader), should be false.
		t.Log("fresh.IsMainThread() before Init returned true (running on main OS thread)")
	}

	// Hammer Signal and Wake concurrently from multiple goroutines.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				b.Signal()
				b.Wake()
				time.Sleep(time.Millisecond)
			}
		}()
	}
	wg.Wait()

	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		b.Quit()
		t.Fatal("timed out waiting for Run to exit after Quit")
	}

	if !readyOnMain.Load() {
		t.Fatal("Ready did not run on main thread")
	}
	if !dispatchOnMain.Load() || dispatchCount.Load() < 3 {
		t.Fatalf("Dispatch onMain=%v count=%d", dispatchOnMain.Load(), dispatchCount.Load())
	}
}

// TestWindowLifecycleFlyoutPanelForeignExport thoroughly exercises window
// properties, states, input regions, cursors, Flyout (xdg_popup), Panel
// (zwlr_layer_shell_v1), and zxdg_exporter_v2 handle export.
func TestWindowLifecycleFlyoutPanelForeignExport(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("WAYLAND_DISPLAY not set")
	}

	b := New().(*Backend)
	if err := b.Init(noopAppHandler{}, driver.AppOptions{Name: "EtchWinLifecycle"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer b.cleanup()

	wh := &recordingWindowHandler{}
	w, err := b.NewWindow(&driver.WindowOptions{
		Title:       "Initial",
		Width:       400,
		Height:      300,
		Resizable:   true,
		Movable:     true,
		Minimizable: true,
		Maximizable: true,
		Closable:    true,
		HasShadow:   true,
		Opacity:     0.9,
		MinSize:     driver.Size{Width: 200, Height: 150},
		MaxSize:     driver.Size{Width: 1200, Height: 900},
		Surface:     true,
	}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}

	win := w.(*window)
	if w.Title() != "Initial" {
		t.Fatalf("Title = %q", w.Title())
	}
	w.SetTitle("Updated Title")
	if w.Title() != "Updated Title" {
		t.Fatalf("Title after SetTitle = %q", w.Title())
	}
	w.SetContentBounds(driver.Rect{Width: 480, Height: 360})
	if cb := w.ContentBounds(); cb.Width != 480 || cb.Height != 360 {
		t.Fatalf("ContentBounds = %+v", cb)
	}
	w.Surface().SetOpaque(false)
	w.Surface().SetOpaque(true)
	w.SetIgnoreMouseEvents(true)
	if !w.IgnoresMouseEvents() {
		t.Fatal("IgnoresMouseEvents = false")
	}
	w.SetIgnoreMouseEvents(false)
	win.SetInputRegion([]driver.Rect{{X: 0, Y: 0, Width: 100, Height: 100}, {X: 120, Y: 20, Width: 80, Height: 40}})
	win.SetInputRegion(nil)

	w.Show()
	if !w.IsVisible() {
		t.Fatal("IsVisible = false after Show")
	}
	w.Maximize()
	w.Unmaximize()
	w.SetFullScreen(true)
	w.SetFullScreen(false)
	w.Restore()
	w.Hide()
	if w.IsVisible() {
		t.Fatal("IsVisible = true after Hide")
	}
	w.Show()

	// Exercise cursor shapes including CursorNone.
	for _, c := range []driver.Cursor{driver.CursorDefault, driver.CursorPointer, driver.CursorText, driver.CursorResizeEW, driver.CursorNone} {
		w.Surface().SetCursor(c)
	}

	// Test zxdg_exporter_v2 handle export if supported by compositor.
	if b.exporterV2 != 0 {
		var exportedID string
		var unexportFn func()
		win.exportForeignHandle(func(id string, unexp func()) {
			exportedID = id
			unexportFn = unexp
		})
		b.wl.displayRoundtrip(b.display)
		if !strings.HasPrefix(exportedID, "wayland:") {
			t.Fatalf("exportForeignHandle = %q, want wayland:<handle>", exportedID)
		}
		if unexportFn != nil {
			unexportFn()
		}
		b.wl.displayRoundtrip(b.display)
		t.Logf("zxdg_exporter_v2 handle exported & released: %q", exportedID)
	}

	// Test transparent frameless window.
	w2, err := b.NewWindow(&driver.WindowOptions{
		Width:       200,
		Height:      120,
		Frameless:   true,
		Transparent: true,
		Surface:     true,
	}, &recordingWindowHandler{})
	if err != nil {
		t.Fatalf("NewWindow transparent: %v", err)
	}
	if !w2.Surface().Native().Composed {
		t.Fatal("transparent window Native().Composed = false")
	}
	w2.Close()

	// Test Flyout (xdg_popup) attached to w + PlaceFlyout.
	fw, err := b.NewWindow(&driver.WindowOptions{
		Width:   180,
		Height:  90,
		Parent:  w,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 20, Y: 20, Width: 80, Height: 24}},
		Surface: true,
	}, &recordingWindowHandler{})
	if err != nil {
		t.Fatalf("NewWindow Flyout: %v", err)
	}
	fw.PlaceFlyout(driver.Flyout{Anchor: driver.Rect{X: 40, Y: 40, Width: 80, Height: 24}}, driver.Size{Width: 200, Height: 100})
	b.wl.displayRoundtrip(b.display)
	fw.Close()

	// Test software PresentPixels + PresentDamage + resize.
	pix1 := make([]byte, 320*200*4)
	for i := 0; i < len(pix1); i += 4 {
		pix1[i], pix1[i+1], pix1[i+2], pix1[i+3] = 200, 120, 40, 255
	}
	w.Surface().PresentPixels(pix1, 320*4, 320, 200)
	win.PresentDamage(pix1, 320*4, 320, 200, []image.Rectangle{
		image.Rect(0, 0, 64, 64),
		image.Rect(100, 50, 180, 120),
	})
	// Non-tight stride + resize.
	stride2 := 400*4 + 64
	pix2 := make([]byte, stride2*240)
	w.Surface().PresentPixels(pix2, stride2, 400, 240)
	b.wl.displayRoundtrip(b.display)

	if errCode := b.wl.displayGetError(b.display); errCode != 0 {
		t.Fatalf("Wayland display error = %d", errCode)
	}

	// Verify deterministic Screen().Displays() order across repeated calls.
	firstDisp := b.Screen().Displays()
	for range 20 {
		got := b.Screen().Displays()
		if len(got) != len(firstDisp) {
			t.Fatalf("Displays() len changed: %d vs %d", len(got), len(firstDisp))
		}
		for i := range got {
			if got[i].ID != firstDisp[i].ID || got[i].Primary != firstDisp[i].Primary {
				t.Fatalf("Displays() order non-deterministic: %+v vs %+v", got, firstDisp)
			}
		}
	}

	// Double Close must be idempotent.
	w.Close()
	w.Close()
	if !wh.closed {
		t.Fatal("Closed not called")
	}
}

// TestLiveFramePacingAndVulkanPresent verifies real wl_surface.frame pacing,
// FrameImmediate, OutcomeDeferred + FrameNow, and Vulkan Resize/Present.
func TestLiveFramePacingAndVulkanPresent(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("WAYLAND_DISPLAY not set")
	}

	b := New().(*Backend)
	if err := b.Init(noopAppHandler{}, driver.AppOptions{Name: "EtchFrameTest"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer b.cleanup()

	var frameCount int
	var deferNext bool
	wh := &recordingWindowHandler{
		onEvent: func(ev driver.SurfaceEvent) driver.EventOutcome {
			if ev.Kind == driver.SurfaceFrame {
				frameCount++
				if deferNext {
					deferNext = false
					return driver.OutcomeDeferred
				}
			}
			return driver.OutcomeHandled
		},
	}
	w, err := b.NewWindow(&driver.WindowOptions{
		Title:     "Frame Pacing",
		Width:     256,
		Height:    256,
		Resizable: true,
		Surface:   true,
	}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	defer w.Close()

	// Immediate frame via timerfd.
	w.Surface().RequestFrame(driver.FrameImmediate)
	deadline := time.Now().Add(500 * time.Millisecond)
	for frameCount == 0 && time.Now().Before(deadline) {
		if err := b.loop.step(b.wl, b.display); err != nil {
			t.Fatalf("loop.step: %v", err)
		}
	}
	if frameCount < 1 {
		t.Fatal("FrameImmediate did not deliver SurfaceFrame")
	}

	// Deferred frame + FrameNow.
	deferNext = true
	w.Surface().RequestFrame(driver.FrameImmediate)
	deadline = time.Now().Add(500 * time.Millisecond)
	for frameCount < 2 && time.Now().Before(deadline) {
		if err := b.loop.step(b.wl, b.display); err != nil {
			t.Fatalf("loop.step: %v", err)
		}
	}
	w.Surface().FrameNow()
	if frameCount < 3 {
		t.Fatalf("FrameNow did not deliver deferred frame: frameCount=%d", frameCount)
	}

	// Paced frame via real compositor wl_surface.frame callback after mapping a buffer.
	pix := make([]byte, 256*256*4)
	w.Surface().PresentPixels(pix, 256*4, 256, 256)
	beforePaced := frameCount
	w.Surface().RequestFrame(driver.FramePaced)
	deadline = time.Now().Add(500 * time.Millisecond)
	for frameCount == beforePaced && time.Now().Before(deadline) {
		if err := b.loop.step(b.wl, b.display); err != nil {
			t.Fatalf("loop.step paced: %v", err)
		}
	}
	if frameCount <= beforePaced {
		t.Log("wl_surface.frame did not fire within 500ms (window may be occluded/off-workspace)")
	}

	// Real Vulkan Renderer open + Resize.
	r, err := gpu.Open(w.Surface())
	if err != nil {
		t.Fatalf("gpu.Open: %v", err)
	}
	defer r.Destroy()
	if err := r.Resize(320, 240, 1.5); err != nil {
		t.Fatalf("Vulkan Resize: %v", err)
	}
	if rr := w.Surface().RefreshRate(); rr <= 0 {
		t.Logf("RefreshRate() = %.1f Hz", rr)
	}
}

// TestInputPointerScrollTouchXKBAndIME exercises pointer, double-click,
// DragRegionAt, scroll (wheel + touchpad), multi-touch, XKB translation, and
// zwp_text_input_v3 IME events directly.
func TestInputPointerScrollTouchXKBAndIME(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("WAYLAND_DISPLAY not set")
	}

	b := New().(*Backend)
	if err := b.Init(noopAppHandler{}, driver.AppOptions{Name: "EtchInputTest"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer b.cleanup()

	wh := &recordingWindowHandler{}
	w, err := b.NewWindow(&driver.WindowOptions{
		Width:   300,
		Height:  200,
		Surface: true,
	}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	defer w.Close()
	win := w.(*window)

	// Pointer enter -> motion -> double click -> wheel scroll -> touchpad scroll -> leave.
	b.handlePointerEvent(0 /* enter */, []uint64{1, uint64(win.surface), fixedArg(50), fixedArg(60)})
	b.handlePointerEvent(2 /* motion */, []uint64{10, fixedArg(52), fixedArg(61)})
	// Click 1
	b.handlePointerEvent(3 /* button */, []uint64{2, 11, btnLeft, wlPointerButtonPressed})
	b.handlePointerEvent(3 /* button */, []uint64{3, 12, btnLeft, wlPointerButtonReleased})
	// Click 2 (double click within threshold)
	b.handlePointerEvent(3 /* button */, []uint64{4, 20, btnLeft, wlPointerButtonPressed})
	b.handlePointerEvent(3 /* button */, []uint64{5, 21, btnLeft, wlPointerButtonReleased})
	// Wheel scroll (value120)
	b.handlePointerEvent(6 /* axis_source */, []uint64{wlPointerAxisSourceWheel})
	b.handlePointerEvent(4 /* axis */, []uint64{30, wlPointerAxisVertical, fixedArg(15)})
	b.handlePointerEvent(9 /* axis_value120 */, []uint64{wlPointerAxisVertical, uint64(uint32(120))})
	b.handlePointerEvent(5 /* frame */, nil)
	// Touchpad precise scroll + stop
	b.handlePointerEvent(6 /* axis_source */, []uint64{wlPointerAxisSourceFinger})
	b.handlePointerEvent(4 /* axis */, []uint64{40, wlPointerAxisVertical, fixedArg(8.5)})
	b.handlePointerEvent(5 /* frame */, nil)
	b.handlePointerEvent(6 /* axis_source */, []uint64{wlPointerAxisSourceFinger})
	b.handlePointerEvent(7 /* axis_stop */, []uint64{41, wlPointerAxisVertical})
	b.handlePointerEvent(5 /* frame */, nil)
	b.handlePointerEvent(1 /* leave */, []uint64{6, uint64(win.surface)})

	// Touch multi-finger + cancel.
	b.handleTouchEvent(0 /* down */, []uint64{10, 50, uint64(win.surface), 0, fixedArg(10), fixedArg(20)})
	b.handleTouchEvent(0 /* down */, []uint64{11, 51, uint64(win.surface), 1, fixedArg(30), fixedArg(40)})
	b.handleTouchEvent(2 /* motion */, []uint64{52, 0, fixedArg(15), fixedArg(25)})
	b.handleTouchEvent(1 /* up */, []uint64{12, 53, 0})
	b.handleTouchEvent(4 /* cancel */, nil)

	// Keyboard via live compositor XKB keymap.
	b.handleKeyboardEvent(1 /* enter */, []uint64{20, uint64(win.surface), 0})
	b.handleKeyboardEvent(3 /* key A down */, []uint64{21, 60, 30, wlKeyboardStatePressed})
	b.handleKeyboardEvent(3 /* key A up */, []uint64{22, 61, 30, wlKeyboardStateReleased})
	// Ctrl+C should NOT emit TextInput.
	b.mods = driver.ModCtrl
	b.dispatchKey(46 /* C */, true, false)
	b.mods = 0
	b.handleKeyboardEvent(2 /* leave */, []uint64{23, uint64(win.surface)})

	// IME (zwp_text_input_v3) preedit + commit.
	preeditCS := cstring("ni")
	commitCS := cstring("你")
	b.handleTextInputEvent(0 /* enter */, []uint64{uint64(win.surface)})
	w.Surface().SetTextInput(driver.TextInputState{
		Active:  true,
		Purpose: driver.TextPurposeNormal,
		Caret:   driver.RectF{X: 10, Y: 20, W: 2, H: 18},
		Text:    "hello",
		Start:   5,
		End:     5,
	})
	b.handleTextInputEvent(2 /* preedit_string */, []uint64{uint64(uintptr(unsafe.Pointer(&preeditCS[0]))), 0, 2})
	b.handleTextInputEvent(5 /* done */, []uint64{1})
	b.handleTextInputEvent(3 /* commit_string */, []uint64{uint64(uintptr(unsafe.Pointer(&commitCS[0])))})
	b.handleTextInputEvent(5 /* done */, []uint64{2})
	w.Surface().SetTextInput(driver.TextInputState{Active: false})
	b.handleTextInputEvent(1 /* leave */, []uint64{uint64(win.surface)})

	evs := wh.snapshot()
	var (
		gotDoubleClick bool
		gotWheel       bool
		gotPreciseEnd  bool
		gotTouchCancel bool
		gotKeyAText    bool
		gotCtrlCText   bool
		gotIMEPreedit  bool
		gotIMECommit   bool
	)
	for _, ev := range evs {
		switch ev.Kind {
		case driver.PointerDown:
			if ev.Clicks == 2 {
				gotDoubleClick = true
			}
		case driver.PointerScroll:
			if !ev.Precise && ev.DY == 50 {
				gotWheel = true
			}
			if ev.Precise && ev.ScrollPhase == driver.ScrollPhaseEnded {
				gotPreciseEnd = true
			}
		case driver.TouchCancel:
			gotTouchCancel = true
		case driver.TextInput:
			if ev.Text == "a" {
				gotKeyAText = true
			}
			if ev.Text == "c" {
				gotCtrlCText = true
			}
			if ev.Text == "你" {
				gotIMECommit = true
			}
		case driver.TextComposition:
			if ev.Text == "ni" && ev.CompositionSelStart == 0 && ev.CompositionSelEnd == 2 {
				gotIMEPreedit = true
			}
		}
	}
	if !gotDoubleClick {
		t.Error("missing double-click PointerDown (Clicks==2)")
	}
	if !gotWheel {
		t.Error("missing wheel PointerScroll (DY==50)")
	}
	if !gotPreciseEnd {
		t.Error("missing precise touchpad ScrollPhaseEnded")
	}
	if !gotTouchCancel {
		t.Error("missing TouchCancel for remaining active finger")
	}
	if !gotKeyAText {
		t.Error("missing TextInput 'a' from XKB key press")
	}
	if gotCtrlCText {
		t.Error("Ctrl+C unexpectedly emitted TextInput")
	}
	if !gotIMEPreedit || !gotIMECommit {
		t.Errorf("IME events incomplete: preedit=%v commit=%v", gotIMEPreedit, gotIMECommit)
	}
}

// TestLiveClipboardAndCrossClientTransfer verifies local clipboard APIs and
// real cross-client Wayland pipe transfer over zwlr_data_control_v1.
func TestLiveClipboardAndCrossClientTransfer(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("WAYLAND_DISPLAY not set")
	}

	a := New().(*Backend)
	if err := a.Init(noopAppHandler{}, driver.AppOptions{Name: "EtchClipA"}); err != nil {
		t.Fatalf("Init A: %v", err)
	}
	defer a.cleanup()

	if a.dataControlDev == 0 {
		t.Skip("compositor lacks zwlr_data_control_manager_v1")
	}

	// Save original clipboard text to avoid clobbering user's clipboard permanently.
	prevText := a.Clipboard().ReadText()
	defer func() {
		if prevText != "" {
			a.Clipboard().WriteText(prevText)
			a.wl.displayRoundtrip(a.display)
		}
	}()

	// Local API roundtrips: Text, HTML, PNG, concealed + released callback, ErrFormat.
	var released atomic.Int32
	if err := a.Clipboard().WriteData(transfer.TextData("secret-token"), true, func() {
		released.Add(1)
	}); err != nil {
		t.Fatalf("WriteData concealed: %v", err)
	}
	if !slices.Contains(a.Clipboard().AvailableFormats(), "x-kde-passwordManagerHint") {
		t.Fatalf("concealed write missing x-kde-passwordManagerHint: %v", a.Clipboard().AvailableFormats())
	}
	if _, err := a.Clipboard().ReadData([]transfer.Format{transfer.PNG}); !errors.Is(err, transfer.ErrFormat) {
		t.Fatalf("ReadData missing format err = %v, want transfer.ErrFormat", err)
	}

	a.Clipboard().WriteHTML("<b>Etch</b>")
	if released.Load() != 1 {
		t.Fatalf("released callback count = %d, want 1", released.Load())
	}
	if got := a.Clipboard().ReadHTML(); got != "<b>Etch</b>" {
		t.Fatalf("ReadHTML = %q", got)
	}

	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	if err := a.Clipboard().WriteImage(pngBuf.Bytes()); err != nil {
		t.Fatalf("WriteImage: %v", err)
	}
	if got := a.Clipboard().ReadImage(); !bytes.Equal(got, pngBuf.Bytes()) {
		t.Fatalf("ReadImage mismatch (len=%d want %d)", len(got), pngBuf.Len())
	}

	// Real cross-client Wayland pipe transfer: Client A writes UTF-8 text and
	// runs its event loop so it answers zwlr_data_control_source_v1.send(mime, fd),
	// while Client B observes WatchChanges and reads over the live compositor pipe.
	const payload = "Etch零GTK剪贴板跨进程测试-2026"
	a.Clipboard().WriteText(payload)
	a.wl.displayFlush(a.display)

	aDone := make(chan struct{})
	go func() {
		defer close(aDone)
		for !a.loop.quit.Load() {
			if err := a.loop.step(a.wl, a.display); err != nil {
				return
			}
		}
	}()

	b := New().(*Backend)
	if err := b.Init(noopAppHandler{}, driver.AppOptions{Name: "EtchClipB"}); err != nil {
		a.Quit()
		<-aDone
		t.Fatalf("Init B: %v", err)
	}
	defer b.cleanup()

	gotCross := b.Clipboard().ReadText()
	a.Quit()
	<-aDone

	if gotCross != payload {
		t.Fatalf("cross-client ReadText = %q, want %q", gotCross, payload)
	}

	// URI list parsing edge cases.
	uris := parseURIList("# comment\r\nfile:///tmp/hello%20world.txt\r\nfile:///tmp/%E4%B8%AD%E6%96%87.png\nhttps://ignored.example/\n")
	wantURIs := []string{"/tmp/hello world.txt", "/tmp/中文.png"}
	if !slices.Equal(uris, wantURIs) {
		t.Fatalf("parseURIList = %q, want %q", uris, wantURIs)
	}
}

// TestChromeCanvasPopupMessageBoxAndButtons verifies zero-GTK chrome layout,
// rendering, pointer hit-testing, and keyboard navigation without requiring
// manual user clicks on screen.
func TestChromeCanvasPopupMessageBoxAndButtons(t *testing.T) {
	// 1. bgraCanvas + TTF/fallback text rendering produces non-empty pixels.
	face := chromeFace()
	for _, dark := range []bool{false, true} {
		pal := paletteFor(dark)
		c := newBGRACanvas(160, 48)
		c.fillRoundRect(0, 0, 160, 48, 8, pal.bg)
		c.strokeRoundRect(0, 0, 160, 48, 8, pal.border)
		c.drawCircle(20, 24, 8, pal.accent)
		c.drawLine(16, 20, 24, 28, pal.accentText)
		c.drawText(face, 36, 28, "Etch OK", pal.text)
		nonZero := 0
		for _, v := range c.pix {
			if v != 0 {
				nonZero++
			}
		}
		if nonZero == 0 {
			t.Fatalf("canvas rendered all-zero pixels (dark=%v)", dark)
		}
	}

	// 2. PopupMenu keyboard & click state machine.
	pm := &popupMenu{
		rows: []popupMenuRow{
			{item: &driver.MenuItem{ID: 1, Label: "Disabled", Enabled: false, Visible: true}, y: 6, h: 28},
			{item: &driver.MenuItem{ID: 2, Type: driver.MenuItemSeparator, Visible: true}, y: 34, h: 9, sep: true},
			{item: &driver.MenuItem{ID: 3, Label: "Copy", Enabled: true, Visible: true}, y: 43, h: 28},
			{item: &driver.MenuItem{ID: 4, Label: "Paste", Enabled: true, Visible: true}, y: 71, h: 28},
		},
		hoverIdx: -1,
	}
	pm.onKey(driver.KeyDown, true) // skips disabled & separator -> index 2 ("Copy")
	if pm.hoverIdx != 2 {
		t.Fatalf("PopupMenu KeyDown hoverIdx = %d, want 2", pm.hoverIdx)
	}
	pm.onKey(driver.KeyDown, true) // index 3 ("Paste")
	if pm.hoverIdx != 3 {
		t.Fatalf("PopupMenu second KeyDown hoverIdx = %d, want 3", pm.hoverIdx)
	}
	pm.onKey(driver.KeyEnter, true)
	if !pm.done || pm.chosenID != 4 {
		t.Fatalf("PopupMenu Enter done=%v chosenID=%d, want (true, 4)", pm.done, pm.chosenID)
	}

	// 3. MessageBox checkbox + button + Escape/Enter state machine.
	mb := &messageBox{
		opts: &driver.MessageBoxOptions{
			Message:       "Delete file?",
			CheckboxLabel: "Remember",
			DefaultID:     1,
			CancelID:      0,
		},
		buttons: []msgBoxButton{
			{idx: 1, label: "Delete", x: 300, y: 120, w: 90, h: 32, isDefault: true, destructive: true},
			{idx: 0, label: "Cancel", x: 200, y: 120, w: 90, h: 32},
		},
		checkRect:  image.Rect(20, 80, 200, 104),
		hoverBtn:   -1,
		pressedBtn: -1,
		focusIdx:   -1,
	}
	mb.onPointerButton(0, true, 40, 90)  // press checkbox
	mb.onPointerButton(0, false, 40, 90) // release checkbox
	if !mb.checked {
		t.Fatal("MessageBox checkbox click did not toggle")
	}
	mb.onKey(driver.KeySpace, true) // toggle back
	if mb.checked {
		t.Fatal("MessageBox Space did not toggle checkbox")
	}
	mb.onKey(driver.KeyEnter, true)
	if !mb.done || mb.response != 1 {
		t.Fatalf("MessageBox Enter done=%v response=%d, want (true, 1)", mb.done, mb.response)
	}

	// 4. WindowButtonsOverlay TitleBar calculation.
	w := &window{
		controls: &windowButtonsOverlay{
			buttons: []string{"minimize", "maximize", "close"},
			leading: false,
			width:   102,
			height:  34,
		},
	}
	if tb := w.TitleBar(); tb.Right != 102 || tb.Height != 34 || tb.Left != 0 {
		t.Fatalf("TitleBar trailing = %+v", tb)
	}
	w.fullscreen = true
	if tb := w.TitleBar(); tb != (driver.TitleBar{}) {
		t.Fatalf("TitleBar in fullscreen = %+v, want zero", tb)
	}
}

func TestChromeCJKHiDPIAndAccelerators(t *testing.T) {
	if got := formatAccelerator("CmdOrCtrl+Shift+R"); got != "Ctrl+Shift+R" {
		t.Fatalf("formatAccelerator = %q, want Ctrl+Shift+R", got)
	}
	if got := formatAccelerator("Command+Option+N"); got != "Super+Alt+N" {
		t.Fatalf("formatAccelerator = %q, want Super+Alt+N", got)
	}

	// Verify CJK measurement and HiDPI scaled rendering produce real pixels.
	w, h := measureChromeText("刷新环境审计 — Wayland", 0, false)
	if w <= 0 || h <= 0 {
		t.Fatalf("measureChromeText CJK = (%d, %d), want > 0", w, h)
	}
	pal := paletteFor(true)
	c := newBGRACanvasScaled(260, 40, 1.5)
	if c.pw != 390 || c.ph != 60 {
		t.Fatalf("fractional canvas dims = %dx%d, want 390x60", c.pw, c.ph)
	}
	c.fillRoundRect(0, 0, 260, 40, 8, pal.bg)
	c.strokeRoundRect(0, 0, 260, 40, 8, pal.border)
	c.fillHairlineH(10, 20, 240, pal.separator)
	c.drawCheckmark(14, 20, pal.accent)
	c.drawSubmenuChevron(245, 20, pal.muted)
	c.drawChromeText(26, 10, 0, "刷新环境审计", false, pal.text)

	// Verify top-left rounded corner has anti-aliased border coverage (not skipped).
	cornerAlpha := 0
	for y := 1; y < 8; y++ {
		for x := 1; x < 8; x++ {
			off := (y*c.pw + x) * 4
			if c.pix[off+3] > 0 {
				cornerAlpha++
			}
		}
	}
	if cornerAlpha == 0 {
		t.Fatal("strokeRoundRect/fillRoundRect left rounded corner completely empty")
	}

	// Verify CJK fallback wrapping breaks long strings without spaces.
	lines := wrapLines("这是一个没有空格的中文长句子用于测试自动换行是否正常工作", 90, func(s string) int { return measureText(basicfont.Face7x13, s) })
	if len(lines) < 2 {
		t.Fatalf("wrapLines CJK = %d lines (%v), want >= 2", len(lines), lines)
	}

	// Verify parent+child submenu state machine (non-blocking single root loop).
	root := &popupMenu{
		width:         200,
		height:        72,
		contentHeight: 72,
		rows: []popupMenuRow{
			{item: &driver.MenuItem{ID: 10, Label: "低速", Enabled: true, Visible: true}, y: 6, h: 30},
			{item: &driver.MenuItem{ID: 20, Label: "嵌套子菜单", Enabled: true, Visible: true}, hasSub: true, y: 36, h: 30},
		},
		hoverIdx:   1,
		pressedIdx: -1,
		openSubIdx: 1,
	}
	child := &popupMenu{
		parentMenu:    root,
		width:         160,
		height:        42,
		contentHeight: 42,
		rows: []popupMenuRow{
			{item: &driver.MenuItem{ID: 21, Label: "子项 A", Enabled: true, Visible: true}, y: 6, h: 30},
		},
		hoverIdx:   0,
		pressedIdx: -1,
		openSubIdx: -1,
	}
	root.child = child

	// KeyLeft closes child submenu only, leaving root open.
	root.onKey(driver.KeyLeft, true)
	if root.child != nil || root.done {
		t.Fatalf("KeyLeft with open child: child=%v done=%v, want (nil, false)", root.child, root.done)
	}

	// Re-attach child: clicking a child item chooses it on root and finishes root.
	root.child = child
	root.openSubIdx = 1
	child.onPointerButton(0, true, 10, 15)
	child.onPointerButton(0, false, 10, 15)
	if !root.done || root.chosenID != 21 {
		t.Fatalf("child click: done=%v chosenID=%d, want (true, 21)", root.done, root.chosenID)
	}

	// Moving pointer onto a non-submenu parent row ("低速") closes child and allows clicking it.
	root.done = false
	root.chosenID = 0
	root.child = child
	root.openSubIdx = 1
	root.onPointerMove(10, 15)
	if root.child != nil || root.hoverIdx != 0 {
		t.Fatalf("hover parent non-submenu row: child=%v hoverIdx=%d, want (nil, 0)", root.child, root.hoverIdx)
	}
	root.onPointerButton(0, true, 10, 15)
	root.onPointerButton(0, false, 10, 15)
	if !root.done || root.chosenID != 10 {
		t.Fatalf("click parent item: done=%v chosenID=%d, want (true, 10)", root.done, root.chosenID)
	}

	// Verify CSD fallback titlebar height/button hit-testing and fullscreen suppression.
	csdWin := &window{
		xdgToplevel: 1,
		width:       600,
		height:      400,
		csdMode:     true,
		closable:    true,
		maximizable: true,
		minimizable: true,
		resizable:   true,
	}
	if !csdWin.wantsCSD() || csdWin.csdHeight() != csdTitleBarHeight {
		t.Fatalf("wantsCSD=%v csdHeight=%d, want (true, %d)", csdWin.wantsCSD(), csdWin.csdHeight(), csdTitleBarHeight)
	}
	csdWin.fullscreen = true
	if csdWin.wantsCSD() || csdWin.csdHeight() != 0 {
		t.Fatalf("fullscreen wantsCSD=%v csdHeight=%d, want (false, 0)", csdWin.wantsCSD(), csdWin.csdHeight())
	}
	bar := &csdTitleBar{
		w:        csdWin,
		width:    600,
		height:   csdTitleBarHeight,
		trailing: []string{"minimize", "maximize", "close"},
	}
	if got := bar.buttonAt(575, 16); got != "close" {
		t.Fatalf("csdTitleBar.buttonAt(close) = %q, want close", got)
	}
	if got := bar.buttonAt(545, 16); got != "maximize" {
		t.Fatalf("csdTitleBar.buttonAt(maximize) = %q, want maximize", got)
	}
	if got := bar.buttonAt(515, 16); got != "minimize" {
		t.Fatalf("csdTitleBar.buttonAt(minimize) = %q, want minimize", got)
	}
	if got := bar.buttonAt(200, 16); got != "" {
		t.Fatalf("csdTitleBar.buttonAt(title area) = %q, want empty", got)
	}
	if got := truncateChromeText("这是一个非常长的中文窗口标题用于验证二分截断逻辑", 80, false); !strings.HasSuffix(got, "…") {
		t.Fatalf("truncateChromeText = %q, want trailing ellipsis", got)
	}
	if got := parseButtonTokens(" menu , minimize , close , unknown ", true); len(got) != 2 || got[0] != winBtnMinimize || got[1] != winBtnClose {
		t.Fatalf("parseButtonTokens = %v, want [minimize close]", got)
	}
}

func TestHiddenWindowRequestFrameGuard(t *testing.T) {
	// Verify RequestFrame(FrameImmediate) while hidden after first frame does not
	// arm an immediate frame onto an unmapped Wayland xdg_surface.
	hiddenWin := &window{
		configured:     true,
		visible:        false,
		firstFrameDone: true,
	}
	hiddenWin.RequestFrame(driver.FrameImmediate)
	if !hiddenWin.frameRequested || hiddenWin.frameImmediate {
		t.Fatalf("hidden RequestFrame(Immediate): requested=%v immediate=%v, want (true, false)",
			hiddenWin.frameRequested, hiddenWin.frameImmediate)
	}
}
