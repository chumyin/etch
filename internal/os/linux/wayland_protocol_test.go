//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bytes"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/wlx/proto/core"
	"github.com/ekesti/wlx/proto/wp"
	wlxdg "github.com/ekesti/wlx/proto/xdg"
	"github.com/ekesti/wlx/proto/zwp"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

type stateWindowHandler struct {
	recordingWindowHandler
	mu           sync.Mutex
	maximized    int
	unmaximized  int
	enteredFS    int
	leftFS       int
	minimized    int
	restored     int
	shouldClose  bool
	closeReplies int
}

func (h *stateWindowHandler) ShouldClose() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closeReplies++
	return h.shouldClose
}
func (h *stateWindowHandler) Maximized()         { h.mu.Lock(); h.maximized++; h.mu.Unlock() }
func (h *stateWindowHandler) Unmaximized()       { h.mu.Lock(); h.unmaximized++; h.mu.Unlock() }
func (h *stateWindowHandler) EnteredFullScreen() { h.mu.Lock(); h.enteredFS++; h.mu.Unlock() }
func (h *stateWindowHandler) LeftFullScreen()    { h.mu.Lock(); h.leftFS++; h.mu.Unlock() }
func (h *stateWindowHandler) Minimized()         { h.mu.Lock(); h.minimized++; h.mu.Unlock() }
func (h *stateWindowHandler) Restored()          { h.mu.Lock(); h.restored++; h.mu.Unlock() }

func roundtripOrFail(t *testing.T, b *Backend) {
	t.Helper()
	if err := b.conn.Roundtrip(); err != nil {
		t.Fatalf("Roundtrip: %v", err)
	}
}

// TestProtocolInitialConfigureBeforeBufferAttachAndHideShowRemap verifies two
// strict Wayland xdg_surface invariants:
//  1. A client MUST NOT attach a non-null buffer before acking the initial
//     xdg_surface.configure (protocol error 3 on Hyprland/wlroots/KWin).
//  2. Hide() -> RequestFrame() -> Show() does not leak frame requests while
//     unmapped and cleanly completes the new initial configure handshake on remap.
func TestProtocolInitialConfigureBeforeBufferAttachAndHideShowRemap(t *testing.T) {
	fc := startFakeCompositor(t, func(fc *fakeCompositor) {
		fc.autoConfigure = false
	})
	b := withFakeBackend(t, fc, nil)

	wh := &stateWindowHandler{shouldClose: true}
	winIface, err := b.NewWindow(&driver.WindowOptions{
		Title:   "InitGuard",
		Width:   400,
		Height:  300,
		Surface: true,
	}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := winIface.(*window)
	surfID := w.surface.ID()
	roundtripOrFail(t, b)

	// Attempt to present a software frame and request a frame BEFORE initial configure.
	pix := make([]byte, 64*64*4)
	w.PresentPixels(pix, 64*4, 64, 64)
	w.RequestFrame(driver.FramePaced)
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)

	// Now deliver initial configure from compositor.
	fc.mu.Lock()
	xs := fc.surfXdg[surfID]
	fc.mu.Unlock()
	if xs == nil || xs.toplevelID == 0 {
		t.Fatalf("fakeCompositor did not observe xdg_surface/toplevel for surface %d", surfID)
	}
	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "configure", int32(640), int32(480), []uint32{wlxdg.ToplevelStateActivated})
	_ = fc.sendEvent(xs.xdgSurfID, &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	if gw, gh, _ := w.Size(); gw != 640 || gh != 480 {
		t.Fatalf("size after initial configure = %.0fx%.0f, want 640x480", gw, gh)
	}
	if !w.IsFocused() {
		t.Fatal("expected IsFocused()=true after Activated configure")
	}
	w.Show()
	w.FirstFrame()
	fc.fireFramesFor(surfID, 100)
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)

	// Hide -> unmap -> RequestFrame while hidden must not queue a wl_surface.frame callback.
	w.Hide()
	roundtripOrFail(t, b)
	fc.mu.Lock()
	delete(fc.pendingFrames, surfID)
	fc.mu.Unlock()

	w.RequestFrame(driver.FramePaced)
	roundtripOrFail(t, b)
	fc.mu.Lock()
	hiddenFrames := len(fc.pendingFrames[surfID])
	fc.mu.Unlock()
	if hiddenFrames != 0 {
		t.Fatalf("hidden window queued %d wl_surface.frame callbacks, want 0", hiddenFrames)
	}

	// Show() issues a bufferless remap commit; present before remap configure must still hold off!
	w.Show()
	w.PresentPixels(pix, 64*4, 64, 64)
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)

	// Deliver new configure for remapped xdg_surface.
	fc.mu.Lock()
	xs2 := fc.surfXdg[surfID]
	fc.mu.Unlock()
	if xs2 == nil || xs2.toplevelID == 0 {
		t.Fatal("Show() lost xdg_surface/toplevel")
	}
	_ = fc.sendEvent(xs2.toplevelID, &wlxdg.ToplevelInterface, "configure", int32(640), int32(480), []uint32{wlxdg.ToplevelStateActivated})
	_ = fc.sendEvent(xs2.xdgSurfID, &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)
	if !w.IsVisible() {
		t.Fatal("expected IsVisible()=true after Show() configure")
	}
	// First frame after remap is timer-driven (w.unmapped==true) so the window attaches
	// a buffer instead of deadlocking on wl_surface.frame; stepLoop delivers it and clears unmapped.
	if err := b.stepLoop(); err != nil {
		t.Fatalf("stepLoop for remap frame: %v", err)
	}
	w.PresentPixels(pix, 64*4, 64, 64)
	roundtripOrFail(t, b)
	// Subsequent paced frames on the mapped surface use wl_surface.frame.
	wh.events = nil
	w.RequestFrame(driver.FramePaced)
	roundtripOrFail(t, b)
	if fired := fc.fireFramesFor(surfID, 12345); fired == 0 {
		t.Fatal("expected mapped visible window to register a wl_surface.frame callback")
	}
	roundtripOrFail(t, b)
	var sawFrame bool
	for _, ev := range wh.snapshot() {
		if ev.Kind == driver.SurfaceFrame {
			sawFrame = true
		}
	}
	if !sawFrame {
		t.Fatalf("expected SurfaceFrame after wl_callback.done, got %+v", wh.snapshot())
	}
	fc.assertNoViolations(t)
}

// TestProtocolNestedPopupStackOrderAndDismiss verifies xdg_popup topmost
// parenting and strict LIFO destruction order (preventing wlroots/Hyprland
// xdg_wm_base error 2: xdg_popup was not created on the topmost popup).
func TestProtocolNestedPopupStackOrderAndDismiss(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	parentH := &stateWindowHandler{shouldClose: true}
	pIface, err := b.NewWindow(&driver.WindowOptions{Title: "Parent", Width: 600, Height: 400, Surface: true}, parentH)
	if err != nil {
		t.Fatalf("NewWindow parent: %v", err)
	}
	roundtripOrFail(t, b)

	pop1H := &stateWindowHandler{shouldClose: true}
	pop1Iface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  pIface,
		Width:   200,
		Height:  160,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 20, Y: 20, Width: 40, Height: 24}},
		Surface: true,
	}, pop1H)
	if err != nil {
		t.Fatalf("NewWindow popup1: %v", err)
	}
	roundtripOrFail(t, b)

	pop2H := &stateWindowHandler{shouldClose: true}
	_, err = b.NewWindow(&driver.WindowOptions{
		Parent:  pop1Iface,
		Width:   150,
		Height:  120,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 180, Y: 10, Width: 20, Height: 20}},
		Surface: true,
	}, pop2H)
	if err != nil {
		t.Fatalf("NewWindow popup2: %v", err)
	}
	roundtripOrFail(t, b)

	fc.mu.Lock()
	stackLen := len(fc.popupStack)
	topPopID := fc.popupStack[len(fc.popupStack)-1]
	fc.mu.Unlock()
	if stackLen != 2 {
		t.Fatalf("popupStack len = %d, want 2", stackLen)
	}

	// Compositor dismisses topmost popup via popup_done -> must close cleanly.
	_ = fc.sendEvent(topPopID, &wlxdg.PopupInterface, "popup_done")
	roundtripOrFail(t, b)
	pop2H.mu.Lock()
	pop2Closed := pop2H.closed
	pop2H.mu.Unlock()
	if !pop2Closed {
		t.Fatal("expected popup2 Closed() after xdg_popup.popup_done")
	}

	// Now close popup1 and parent; verify zero LIFO violations.
	pop1Iface.Close()
	pIface.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// TestProtocolFractionalScaleDynamicChangesAndRotatedOutput verifies
// wp_fractional_scale_v1 live scale updates (1.25x -> 1.5x -> 2.0x -> 1.0x)
// and rotated wl_output dimension swapping without panics.
func TestProtocolFractionalScaleDynamicChangesAndRotatedOutput(t *testing.T) {
	fc := startFakeCompositor(t, func(fc *fakeCompositor) {
		fc.outputScale = 2
		fc.outputTransform = core.OutputTransform90
	})
	b := withFakeBackend(t, fc, nil)

	displays := b.Screen().Displays()
	if len(displays) != 1 {
		t.Fatalf("Displays len = %d, want 1", len(displays))
	}
	// Mode is 2560x1440 rotated 90deg at scale 2 -> logical 720x1280.
	if displays[0].Bounds.Width != 720 || displays[0].Bounds.Height != 1280 {
		t.Fatalf("rotated display bounds = %+v, want 720x1280", displays[0].Bounds)
	}

	wh := &stateWindowHandler{shouldClose: true}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "FracScale", Width: 500, Height: 400, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	fsID := fc.fracScaleBySurf[w.surface.ID()]
	fc.mu.Unlock()
	if fsID == 0 {
		t.Fatal("window did not bind wp_fractional_scale_v1")
	}

	for _, tc := range []struct {
		raw  uint32
		want float64
	}{
		{150, 1.25},
		{180, 1.5},
		{240, 2.0},
		{120, 1.0},
	} {
		_ = fc.sendEvent(fsID, &wp.FractionalScaleV1Interface, "preferred_scale", tc.raw)
		roundtripOrFail(t, b)
		if _, _, got := w.Size(); got != tc.want {
			t.Fatalf("preferred_scale(%d): scale = %v, want %v", tc.raw, got, tc.want)
		}
	}
	fc.assertNoViolations(t)
}

// TestProtocolInputRegionAndIgnoreMouseEvents mirrors Darwin/Windows
// input_region_test.go over real Wayland wl_surface.set_input_region requests.
func TestProtocolInputRegionAndIgnoreMouseEvents(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	wh := &stateWindowHandler{shouldClose: true}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "InputRegion", Width: 400, Height: 300, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	surfID := w.surface.ID()
	roundtripOrFail(t, b)

	rects := []driver.Rect{
		{X: 10, Y: 20, Width: 100, Height: 40},
		{X: 200, Y: 10, Width: 50, Height: 50},
	}
	w.SetInputRegion(rects)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	gotRects := append([]fakeRegionRect(nil), fc.surfInputRegions[surfID]...)
	isNull := fc.surfInputNull[surfID]
	fc.mu.Unlock()
	if isNull || len(gotRects) != 2 || gotRects[0] != (fakeRegionRect{10, 20, 100, 40}) || gotRects[1] != (fakeRegionRect{200, 10, 50, 50}) {
		t.Fatalf("set_input_region got (null=%v, rects=%+v), want 2 rects", isNull, gotRects)
	}

	// IgnoreMouseEvents(true) installs an empty (non-null) input region.
	w.SetIgnoreMouseEvents(true)
	roundtripOrFail(t, b)
	fc.mu.Lock()
	gotEmpty := append([]fakeRegionRect(nil), fc.surfInputRegions[surfID]...)
	isNull = fc.surfInputNull[surfID]
	fc.mu.Unlock()
	if isNull || len(gotEmpty) != 0 {
		t.Fatalf("SetIgnoreMouseEvents(true) got (null=%v, rects=%+v), want empty non-null region", isNull, gotEmpty)
	}

	// Disabling IgnoreMouseEvents restores the custom 2-rect region.
	w.SetIgnoreMouseEvents(false)
	roundtripOrFail(t, b)
	fc.mu.Lock()
	restored := append([]fakeRegionRect(nil), fc.surfInputRegions[surfID]...)
	fc.mu.Unlock()
	if len(restored) != 2 {
		t.Fatalf("SetIgnoreMouseEvents(false) did not restore custom rects: %+v", restored)
	}

	// Clearing custom input region restores NULL (full surface accepts input).
	w.SetInputRegion(nil)
	roundtripOrFail(t, b)
	fc.mu.Lock()
	isNull = fc.surfInputNull[surfID]
	fc.mu.Unlock()
	if !isNull {
		t.Fatal("SetInputRegion(nil) did not send NULL wl_region")
	}
	fc.assertNoViolations(t)
}

// TestProtocolToplevelStatesMaximizeFullscreenSuspendAndClose mirrors Windows
// maximize_test.go and window_state_test.go over real xdg_toplevel events.
func TestProtocolToplevelStatesMaximizeFullscreenSuspendAndClose(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	wh := &stateWindowHandler{shouldClose: false}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "States", Width: 500, Height: 400, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	xs := fc.surfXdg[w.surface.ID()]
	fc.mu.Unlock()

	// Maximize
	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "configure", int32(1920), int32(1080),
		[]uint32{wlxdg.ToplevelStateMaximized, wlxdg.ToplevelStateActivated})
	_ = fc.sendEvent(xs.xdgSurfID, &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)
	if !w.IsMaximized() || wh.maximized != 1 {
		t.Fatalf("maximize state = (%v, cb=%d), want (true, 1)", w.IsMaximized(), wh.maximized)
	}

	// Fullscreen (clears maximized)
	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "configure", int32(1920), int32(1080),
		[]uint32{wlxdg.ToplevelStateFullscreen, wlxdg.ToplevelStateActivated})
	_ = fc.sendEvent(xs.xdgSurfID, &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)
	if !w.IsFullScreen() || w.IsMaximized() || wh.enteredFS != 1 || wh.unmaximized != 1 {
		t.Fatalf("fullscreen state = (fs=%v max=%v enteredFS=%d unmax=%d)",
			w.IsFullScreen(), w.IsMaximized(), wh.enteredFS, wh.unmaximized)
	}

	// Suspended + deactivated
	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "configure", int32(800), int32(600),
		[]uint32{wlxdg.ToplevelStateSuspended})
	_ = fc.sendEvent(xs.xdgSurfID, &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)
	if w.IsFocused() || w.IsFullScreen() || wh.leftFS != 1 || wh.blurred < 1 {
		t.Fatalf("suspended state = (focused=%v fs=%v leftFS=%d blurred=%d)",
			w.IsFocused(), w.IsFullScreen(), wh.leftFS, wh.blurred)
	}

	// Close vetoed when ShouldClose returns false, accepted when true.
	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "close")
	roundtripOrFail(t, b)
	if w.closed || wh.closeReplies != 1 {
		t.Fatalf("vetoed close closed=%v replies=%d", w.closed, wh.closeReplies)
	}
	wh.mu.Lock()
	wh.shouldClose = true
	wh.mu.Unlock()
	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "close")
	roundtripOrFail(t, b)
	if !w.closed || !wh.closed {
		t.Fatal("accepted xdg_toplevel.close did not close window")
	}
	fc.assertNoViolations(t)
}

// TestProtocolClipboardWireRoundtripAndPeerTransfer verifies real FD pipe
// transfers in both directions (peer -> client 132KB payload, and client ->
// peer with concealed password-manager hint + cancelled release callback).
func TestProtocolClipboardWireRoundtripAndPeerTransfer(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	var watchCount atomic.Int32
	unwatch, err := b.Clipboard().WatchChanges(func() { watchCount.Add(1) })
	if err != nil {
		t.Fatalf("WatchChanges: %v", err)
	}
	defer unwatch()

	// 1. Peer -> Client: 132KB payload (> 64KB Linux pipe buffer) over real wl_data_offer.receive pipe.
	bigText := bytes.Repeat([]byte("WaylandClip-"), 11000)
	fc.sendSelectionOffer(map[string][]byte{
		"text/plain;charset=utf-8": bigText,
		"text/html":                []byte("<b>hi</b>"),
	})
	roundtripOrFail(t, b)
	if watchCount.Load() == 0 {
		t.Fatal("WatchChanges did not fire on peer selection")
	}

	gotData, err := b.Clipboard().ReadData([]transfer.Format{transfer.Text, transfer.HTML})
	if err != nil {
		t.Fatalf("ReadData from peer: %v", err)
	}
	gotText, err := gotData.Read(transfer.Text)
	if err != nil || !bytes.Equal(gotText, bigText) {
		t.Fatalf("peer text mismatch: len=%d want=%d err=%v", len(gotText), len(bigText), err)
	}
	gotHTML, err := gotData.Read(transfer.HTML)
	if err != nil || string(gotHTML) != "<b>hi</b>" {
		t.Fatalf("peer html = (%q, %v)", gotHTML, err)
	}

	// 2. Client -> Peer: WriteData(concealed=true) + wl_data_source.send pipe + cancelled.
	var released atomic.Bool
	srcData := transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("super-secret"))))
	if err := b.Clipboard().WriteData(srcData, true, func() { released.Store(true) }); err != nil {
		t.Fatalf("WriteData: %v", err)
	}
	roundtripOrFail(t, b)

	fc.mu.Lock()
	srcID := fc.lastSelectionID
	offered := append([]string(nil), fc.selectionMIMEs[srcID]...)
	fc.mu.Unlock()
	if srcID == 0 {
		t.Fatal("WriteData did not call wl_data_device.set_selection")
	}
	var hasHint bool
	for _, m := range offered {
		if m == "x-kde-passwordManagerHint" {
			hasHint = true
		}
	}
	if !hasHint {
		t.Fatalf("concealed WriteData missing x-kde-passwordManagerHint in offered MIMEs: %v", offered)
	}

	// Simulate another app requesting the clipboard via wl_data_source.send.
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rPipe.Close() }()
	_ = fc.sendEvent(srcID, &core.DataSourceInterface, "send", "text/plain;charset=utf-8", int(wPipe.Fd()))
	_ = wPipe.Close()

	// Dispatch client event loop so it writes to the pipe and closes its dup'd fd.
	roundtripOrFail(t, b)
	readBytes, err := io.ReadAll(rPipe)
	if err != nil || string(readBytes) != "super-secret" {
		t.Fatalf("peer read from client data_source = (%q, %v), want super-secret", readBytes, err)
	}

	// Peer steals clipboard -> compositor sends wl_data_source.cancelled.
	_ = fc.sendEvent(srcID, &core.DataSourceInterface, "cancelled")
	roundtripOrFail(t, b)
	if !released.Load() {
		t.Fatal("expected WriteData released callback after wl_data_source.cancelled")
	}
	fc.assertNoViolations(t)
}

// TestProtocolDnDWireEnterMotionDropAndLeave exercises real wl_data_device
// drag-and-drop enter -> motion -> drop (with URI list pipe read + finish) and
// a second cancelled enter -> leave drag sequence.
func TestProtocolDnDWireEnterMotionDropAndLeave(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	var droppedFiles []string
	var droppedText string
	var sawLeave bool
	wh := &stateWindowHandler{shouldClose: true}
	wh.onEvent = func(ev driver.SurfaceEvent) driver.EventOutcome {
		switch ev.Kind {
		case driver.FileDragOver:
			return driver.OutcomeHandled
		case driver.FileDrop:
			droppedFiles = append(droppedFiles, ev.Files...)
			return driver.OutcomeHandled
		case driver.DataDragOver:
			if ev.Drag != nil {
				ev.Drag.Operation = transfer.Copy
			}
			return driver.OutcomeHandled
		case driver.DataDrop:
			if ev.Drag != nil {
				if b, err := ev.Drag.Data.Read(transfer.Text); err == nil {
					droppedText = string(b)
				}
			}
			return driver.OutcomeHandled
		case driver.DataDragLeave:
			sawLeave = true
		}
		return driver.OutcomeIgnored
	}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "DnD", Width: 400, Height: 300, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	roundtripOrFail(t, b)

	// 1. Accepted drop with file URI list.
	offerID, _ := fc.startServerDnDOffer(
		map[string][]byte{"text/uri-list": []byte("file:///tmp/my%20doc.txt\r\n")},
		w.surface.ID(), 100, 120,
		core.DataDeviceManagerDndActionCopy|core.DataDeviceManagerDndActionMove,
	)
	_ = fc.sendEvent(fc.dataDevID, &core.DataDeviceInterface, "motion", uint32(55), 110.0, 130.0)
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	acc := fc.offerAccepted[offerID]
	fc.mu.Unlock()
	if acc != "text/uri-list" {
		t.Fatalf("DnD offer accepted MIME = %q, want text/uri-list", acc)
	}

	_ = fc.sendEvent(fc.dataDevID, &core.DataDeviceInterface, "drop")
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	if len(droppedFiles) != 1 || droppedFiles[0] != "/tmp/my doc.txt" {
		t.Fatalf("droppedFiles = %q, want [/tmp/my doc.txt]", droppedFiles)
	}
	fc.mu.Lock()
	fin := fc.offerFinished[offerID]
	fc.mu.Unlock()
	if !fin {
		t.Fatal("expected wl_data_offer.finish after handled DataDrop")
	}

	// 2. Multi-format external DataDrop (text/plain + text/html).
	offer2, _ := fc.startServerDnDOffer(
		map[string][]byte{"text/plain;charset=utf-8": []byte("hello dnd"), "text/html": []byte("<i>dnd</i>")},
		w.surface.ID(), 70, 80,
		core.DataDeviceManagerDndActionCopy,
	)
	roundtripOrFail(t, b)
	_ = fc.sendEvent(fc.dataDevID, &core.DataDeviceInterface, "drop")
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)
	if droppedText != "hello dnd" {
		t.Fatalf("DataDrop text = %q, want hello dnd", droppedText)
	}
	fc.mu.Lock()
	fin2 := fc.offerFinished[offer2]
	fc.mu.Unlock()
	if !fin2 {
		t.Fatal("expected wl_data_offer.finish after handled multi-format DataDrop")
	}

	// 3. Drag enter followed by leave (cancelled).
	_, _ = fc.startServerDnDOffer(
		map[string][]byte{"text/plain": []byte("cancel")},
		w.surface.ID(), 50, 50,
		core.DataDeviceManagerDndActionCopy,
	)
	_ = fc.sendEvent(fc.dataDevID, &core.DataDeviceInterface, "leave")
	roundtripOrFail(t, b)
	if !sawLeave {
		t.Fatal("expected DataDragLeave event on wl_data_device.leave")
	}
	fc.assertNoViolations(t)
}

// TestProtocolIMEv3WireAtomicCommitDeleteAndLeave tests the full
// zwp_text_input_v3 wire lifecycle: enter -> enable/surrounding/commit ->
// preedit+done -> delete_surrounding+commit+done -> preedit+leave cancel.
func TestProtocolIMEv3WireAtomicCommitDeleteAndLeave(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	wh := &stateWindowHandler{shouldClose: true}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "IME", Width: 400, Height: 300, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	w.SetTextInput(driver.TextInputState{
		Active: true,
		Text:   "hello",
		Start:  5,
		End:    5,
		Caret:  geom.RectF{X: 40, Y: 20, W: 2, H: 18},
	})
	roundtripOrFail(t, b)

	fc.mu.Lock()
	tiID := fc.textInputID
	fc.mu.Unlock()
	if tiID == 0 {
		t.Fatal("Backend did not bind zwp_text_input_v3")
	}

	// Enter -> backend must send enable + commit.
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "enter", w.surface.ID())
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	var sawEnable, sawCommit bool
	fc.mu.Lock()
	for _, r := range fc.reqs {
		if r.Iface == zwp.TextInputV3Interface.Name {
			if r.Name == "enable" {
				sawEnable = true
			}
			if r.Name == "commit" {
				sawCommit = true
			}
		}
	}
	fc.mu.Unlock()
	if !sawEnable || !sawCommit {
		t.Fatalf("expected zwp_text_input_v3 enable+commit on enter, got enable=%v commit=%v", sawEnable, sawCommit)
	}

	// Preedit "nihao" + done(1).
	wh.events = nil
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "preedit_string", "nihao", int32(0), int32(5))
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "done", uint32(1))
	roundtripOrFail(t, b)

	evs := wh.snapshot()
	if len(evs) != 1 || evs[0].Kind != driver.TextComposition || evs[0].Text != "nihao" {
		t.Fatalf("preedit done events = %+v, want single TextComposition(nihao)", evs)
	}

	// Atomic delete_surrounding(2,0) + commit_string("你好") + done(2):
	// must clear composition, delete 2 runes ("lo"), and commit "你好" in order.
	wh.events = nil
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "delete_surrounding_text", uint32(2), uint32(0))
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "commit_string", "你好")
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "done", uint32(2))
	roundtripOrFail(t, b)

	evs = wh.snapshot()
	if len(evs) != 3 ||
		evs[0].Kind != driver.TextComposition || evs[0].Text != "" ||
		evs[1].Kind != driver.TextInput || !evs[1].Replace || evs[1].From != 3 || evs[1].To != 5 ||
		evs[2].Kind != driver.TextInput || evs[2].Text != "你好" {
		t.Fatalf("atomic delete+commit events = %+v", evs)
	}

	// Active preedit followed by leave must emit Canceled=true composition.
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "preedit_string", "abc", int32(0), int32(3))
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "done", uint32(3))
	roundtripOrFail(t, b)
	wh.events = nil
	_ = fc.sendEvent(tiID, &zwp.TextInputV3Interface, "leave", w.surface.ID())
	roundtripOrFail(t, b)

	evs = wh.snapshot()
	if len(evs) != 1 || evs[0].Kind != driver.TextComposition || !evs[0].Canceled {
		t.Fatalf("leave during preedit events = %+v, want Canceled TextComposition", evs)
	}
	fc.assertNoViolations(t)
}

// TestProtocolCompositorDisconnectExitsRunCleanly verifies that if the Wayland
// compositor crashes or drops the socket, Backend.Run exits promptly with a
// non-nil error instead of deadlocking.
func TestProtocolCompositorDisconnectExitsRunCleanly(t *testing.T) {
	fc := startFakeCompositor(t)
	readyCh := make(chan struct{})
	errCh := make(chan error, 1)

	go func() {
		b := New().(*Backend)
		ah := &spyAppHandler{onReady: func() { close(readyCh) }}
		if err := b.Init(ah, driver.AppOptions{Name: "DisconnectTest"}); err != nil {
			errCh <- err
			return
		}
		errCh <- b.Run()
	}()

	select {
	case <-readyCh:
	case err := <-errCh:
		t.Fatalf("Init/Run exited before Ready: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Backend Ready")
	}

	fc.disconnectClient()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected non-nil error from Run() after compositor disconnect")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Backend.Run() deadlocked after compositor disconnect")
	}
}

// TestProtocolPointerScrollAndButtonsOverWire drives wl_pointer enter, motion,
// button, finger-source axis + axis_stop + frame, and leave over the real wire.
func TestProtocolPointerScrollAndButtonsOverWire(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	wh := &stateWindowHandler{shouldClose: true}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "PointerWire", Width: 400, Height: 300, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	ptrID := fc.pointerID
	fc.mu.Unlock()
	if ptrID == 0 {
		t.Fatal("Backend did not bind wl_pointer")
	}

	_ = fc.sendEvent(ptrID, &core.PointerInterface, "enter", fc.nextSerial(), w.surface.ID(), 42.5, 84.25)
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "frame")
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "button", fc.nextSerial(), uint32(10), uint32(btnLeft), uint32(core.PointerButtonStatePressed))
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "frame")
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "axis_source", uint32(core.PointerAxisSourceFinger))
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "axis", uint32(12), uint32(core.PointerAxisVerticalScroll), 15.5)
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "frame")
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "axis_stop", uint32(14), uint32(core.PointerAxisVerticalScroll))
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "frame")
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "leave", fc.nextSerial(), w.surface.ID())
	_ = fc.sendEvent(ptrID, &core.PointerInterface, "frame")
	roundtripOrFail(t, b)

	var sawMove, sawDown, sawBegan, sawEnded, sawLeave bool
	for _, ev := range wh.snapshot() {
		switch ev.Kind {
		case driver.PointerMove:
			if ev.X == 42.5 && ev.Y == 84.25 {
				sawMove = true
			}
		case driver.PointerDown:
			if ev.Button == etchMouseLeft {
				sawDown = true
			}
		case driver.PointerScroll:
			if ev.Precise && ev.ScrollPhase == driver.ScrollPhaseBegan && ev.DY == 15.5 {
				sawBegan = true
			}
			if ev.Precise && ev.ScrollPhase == driver.ScrollPhaseEnded {
				sawEnded = true
			}
		case driver.PointerLeave:
			sawLeave = true
		}
	}
	if !sawMove || !sawDown || !sawBegan || !sawEnded || !sawLeave {
		t.Fatalf("missing wire pointer events: move=%v down=%v began=%v ended=%v leave=%v; got=%+v",
			sawMove, sawDown, sawBegan, sawEnded, sawLeave, wh.snapshot())
	}
	fc.assertNoViolations(t)
}

// TestProtocolKeyboardEnterKeysAndSeatCapabilityLoss verifies wl_keyboard.enter
// pressed-key sync, key delivery, and graceful focus/repeat clearing when
// wl_seat dynamically drops Pointer/Keyboard capabilities.
func TestProtocolKeyboardEnterKeysAndSeatCapabilityLoss(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	wh := &stateWindowHandler{shouldClose: true}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "SeatCaps", Width: 400, Height: 300, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	kbdID := fc.keyboardID
	seatID := fc.seatID
	fc.mu.Unlock()

	// Enter with LeftShift (42) already held.
	_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "enter", fc.nextSerial(), w.surface.ID(), []uint32{42})
	_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "key", fc.nextSerial(), uint32(10), uint32(30), uint32(core.KeyboardKeyStatePressed))
	roundtripOrFail(t, b)
	if b.heldModSides&(1<<0) == 0 {
		t.Fatalf("wl_keyboard.enter did not sync held LeftShift side bit: %b", b.heldModSides)
	}
	if !b.repeatActive || b.repeatKey != 30 {
		t.Fatalf("expected active key repeat for key 30, got (%v, %d)", b.repeatActive, b.repeatKey)
	}

	// Seat drops all capabilities -> focus and repeat must clear cleanly.
	_ = fc.sendEvent(seatID, &core.SeatInterface, "capabilities", uint32(0))
	roundtripOrFail(t, b)
	if b.keyboardFocus != nil || b.pointerFocus != nil || b.repeatActive {
		t.Fatalf("seat capability loss left stale state: kbd=%v ptr=%v repeat=%v",
			b.keyboardFocus, b.pointerFocus, b.repeatActive)
	}
	fc.assertNoViolations(t)
}

// TestProtocolPopupMenuSubmenuWireLifecycle exercises the real chrome_popup.go
// nested submenu flow over fakeCompositor: opening a popup menu, pressing Down
// then Right to open a nested submenu xdg_popup (topmost parenting!), pressing
// Enter to invoke the submenu item, and closing both popups in strict LIFO order.
func TestProtocolPopupMenuSubmenuWireLifecycle(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	var clickedID atomic.Int32
	wh := &menuClickHandler{
		stateWindowHandler: stateWindowHandler{shouldClose: true},
		onMenuClick:        func(id int) { clickedID.Store(int32(id)) },
	}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "MenuParent", Width: 600, Height: 400, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	roundtripOrFail(t, b)

	// Give parent a recent button serial so xdg_popup.grab uses a valid serial.
	b.lastPressSerial = fc.nextSerial()

	menu := &driver.Menu{
		Items: []*driver.MenuItem{
			{ID: 1, Type: driver.MenuItemNormal, Label: "First", Enabled: true, Visible: true},
			{
				ID: 2, Type: driver.MenuItemSubmenu, Label: "More", Enabled: true, Visible: true,
				Submenu: &driver.Menu{
					Items: []*driver.MenuItem{
						{ID: 42, Type: driver.MenuItemNormal, Label: "Nested Action", Enabled: true, Visible: true},
					},
				},
			},
		},
	}

	// Drive keyboard events from a helper goroutine once each popup is mapped on fc.
	go func() {
		// Wait for root popup surface to appear on popupStack.
		if !fc.waitFor(2*time.Second, func() bool { return len(fc.popupStack) >= 1 }) {
			return
		}
		fc.mu.Lock()
		kbdID := fc.keyboardID
		rootPop := fc.popupToXdg[fc.popupStack[0]]
		fc.mu.Unlock()
		if rootPop == nil {
			return
		}
		// Focus root popup keyboard and navigate: Down -> Down (to "More") -> Right (open submenu).
		_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "enter", fc.nextSerial(), rootPop.wlSurfID, []uint32(nil))
		_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "key", fc.nextSerial(), uint32(1), uint32(108), uint32(core.KeyboardKeyStatePressed)) // KEY_DOWN
		_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "key", fc.nextSerial(), uint32(2), uint32(108), uint32(core.KeyboardKeyStatePressed)) // KEY_DOWN
		_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "key", fc.nextSerial(), uint32(3), uint32(106), uint32(core.KeyboardKeyStatePressed)) // KEY_RIGHT

		// Wait for nested submenu popup (stack depth 2), then press Enter to trigger item 42.
		if !fc.waitFor(2*time.Second, func() bool { return len(fc.popupStack) >= 2 }) {
			// Fallback: press Escape so PopupMenu cannot hang on failure.
			_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "key", fc.nextSerial(), uint32(9), uint32(1), uint32(core.KeyboardKeyStatePressed))
			return
		}
		_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "key", fc.nextSerial(), uint32(4), uint32(28), uint32(core.KeyboardKeyStatePressed)) // KEY_ENTER
	}()

	b.PopupMenu(menu, w, &driver.Point{X: 80, Y: 60})
	roundtripOrFail(t, b)

	if got := clickedID.Load(); got != 42 {
		t.Fatalf("PopupMenu submenu clicked item = %d, want 42", got)
	}
	fc.mu.Lock()
	remStack := len(fc.popupStack)
	fc.mu.Unlock()
	if remStack != 0 {
		t.Fatalf("popupStack not empty after PopupMenu closed: len=%d", remStack)
	}
	fc.assertNoViolations(t)
}

type menuClickHandler struct {
	stateWindowHandler
	onMenuClick func(int)
}

func (h *menuClickHandler) MenuItemClicked(id int) {
	if h.onMenuClick != nil {
		h.onMenuClick(id)
	}
}

// TestProtocolLayerShellPanelFocusAndForeignExport exercises zwlr_layer_shell_v1
// panel creation/configure, keyboard-driven focus transitions (since layer
// surfaces have no xdg_toplevel Activated state), and zxdg_exporter_v2 handle export.
func TestProtocolLayerShellPanelFocusAndForeignExport(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	panelH := &stateWindowHandler{shouldClose: true}
	panelIface, err := b.NewWindow(&driver.WindowOptions{
		Width:   320,
		Height:  200,
		Panel:   true,
		Surface: true,
	}, panelH)
	if err != nil {
		t.Fatalf("NewWindow Panel: %v", err)
	}
	pw := panelIface.(*window)
	roundtripOrFail(t, b)

	if pw.layerSurface.IsZero() {
		t.Fatal("Panel window did not bind zwlr_layer_surface_v1")
	}

	fc.mu.Lock()
	kbdID := fc.keyboardID
	fc.mu.Unlock()

	_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "enter", fc.nextSerial(), pw.surface.ID(), []uint32(nil))
	roundtripOrFail(t, b)
	if !pw.IsFocused() || panelH.focused != 1 {
		t.Fatalf("layer panel keyboard enter: focused=%v cb=%d", pw.IsFocused(), panelH.focused)
	}

	_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "leave", fc.nextSerial(), pw.surface.ID())
	roundtripOrFail(t, b)
	if pw.IsFocused() || panelH.blurred != 1 {
		t.Fatalf("layer panel keyboard leave: focused=%v cb=%d", pw.IsFocused(), panelH.blurred)
	}

	// Foreign toplevel export via zxdg_exporter_v2.
	topH := &stateWindowHandler{shouldClose: true}
	topIface, err := b.NewWindow(&driver.WindowOptions{Title: "ExportTop", Width: 400, Height: 300, Surface: true}, topH)
	if err != nil {
		t.Fatalf("NewWindow toplevel: %v", err)
	}
	tw := topIface.(*window)
	topIface.Show()
	roundtripOrFail(t, b)

	var handle string
	var unexport func()
	tw.exportForeignHandle(func(h string, cleanup func()) {
		handle = h
		unexport = cleanup
	})
	roundtripOrFail(t, b)
	if handle == "" {
		t.Fatal("exportForeignHandle did not deliver fake handle")
	}
	if unexport != nil {
		unexport()
	}
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// TestProtocolMessageBoxModalWireConfirm exercises the pure-Go chrome_dialog.go
// modal messageBox over fakeCompositor: verifies xdg_toplevel creation, parent
// modal blocking, real XKB Return key confirmation, and clean destroy.
func TestProtocolMessageBoxModalWireConfirm(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	parentH := &stateWindowHandler{shouldClose: true}
	pIface, err := b.NewWindow(&driver.WindowOptions{Title: "DialogParent", Width: 600, Height: 400, Surface: true}, parentH)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	pIface.Show()
	roundtripOrFail(t, b)
	parentSurfID := pIface.(*window).surface.ID()

	go func() {
		// Wait until a second xdg_toplevel (the messageBox) appears on fc.
		var modalSurfID uint32
		ok := fc.waitFor(2*time.Second, func() bool {
			for surfID, xs := range fc.surfXdg {
				if surfID != parentSurfID && xs.toplevelID != 0 {
					modalSurfID = surfID
					return true
				}
			}
			return false
		})
		if !ok {
			return
		}
		fc.mu.Lock()
		kbdID := fc.keyboardID
		fc.mu.Unlock()
		// Focus modal surface and press Return (evdev 28) to confirm default button.
		_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "enter", fc.nextSerial(), modalSurfID, []uint32(nil))
		_ = fc.sendEvent(kbdID, &core.KeyboardInterface, "key", fc.nextSerial(), uint32(10), uint32(28), uint32(core.KeyboardKeyStatePressed))
	}()

	var gotRes driver.MessageBoxResult
	var gotErr error
	var gotCB bool
	b.Dialogs().ShowMessageBox(pIface, &driver.MessageBoxOptions{
		Title:   "Confirm",
		Message: "Proceed with test?",
		Buttons: []string{"OK", "Cancel"},
	}, func(res driver.MessageBoxResult, err error) {
		gotRes = res
		gotErr = err
		gotCB = true
	})
	roundtripOrFail(t, b)
	if !gotCB || gotErr != nil || gotRes.Response != 0 {
		t.Fatalf("ShowMessageBox = (cb=%v res=%+v err=%v), want button 0", gotCB, gotRes, gotErr)
	}
	fc.assertNoViolations(t)
}

type closeOrderWindowHandler struct {
	testWindowHandler
	onClosed func()
}

func (h *closeOrderWindowHandler) Closed() {
	h.closed = true
	if h.onClosed != nil {
		h.onClosed()
	}
}

// TestProtocolWindowClosedRunsBeforeWaylandSurfaceDestroy verifies that
// WindowHandler.Closed() runs while wl_surface is still alive so GPU renderers
// (e.g. Vulkan swapchain/surface) can tear down before wl_surface.destroy.
func TestProtocolWindowClosedRunsBeforeWaylandSurfaceDestroy(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	var w *window
	var surfAliveInClosed bool
	wh := &closeOrderWindowHandler{
		onClosed: func() {
			surfAliveInClosed = w != nil && !w.surface.IsZero()
		},
	}
	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "CloseOrder", Width: 320, Height: 240, Surface: true}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w = wIface.(*window)
	roundtripOrFail(t, b)

	w.Close()
	roundtripOrFail(t, b)

	if !wh.closed {
		t.Fatal("expected Closed() callback to fire")
	}
	if !surfAliveInClosed {
		t.Fatal("wl_surface was already destroyed before WindowHandler.Closed() ran")
	}
	if !w.surface.IsZero() {
		t.Fatal("expected wl_surface destroyed after Close() returns")
	}
	fc.assertNoViolations(t)
}
