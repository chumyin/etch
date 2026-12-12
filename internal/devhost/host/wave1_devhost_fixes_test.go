package host

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/ekesti/etch/internal/devhost/client"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/sys/transfer"
)

type menuCountAppHandler struct {
	noopAppHandler
	mu     sync.Mutex
	clicks []int
	onPost func(func()) bool
	ch     chan int
}

func (h *menuCountAppHandler) MenuItemClicked(id int) {
	h.mu.Lock()
	h.clicks = append(h.clicks, id)
	h.mu.Unlock()
	if h.ch != nil {
		select {
		case h.ch <- id:
		default:
		}
	}
}

func (h *menuCountAppHandler) Post(fn func()) bool {
	if h.onPost != nil {
		return h.onPost(fn)
	}
	return false
}

func (h *menuCountAppHandler) snapshot() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]int(nil), h.clicks...)
}

type menuCountWinHandler struct {
	noopWinHandler
	mu     sync.Mutex
	clicks []int
	ch     chan int
}

func (h *menuCountWinHandler) MenuItemClicked(id int) {
	h.mu.Lock()
	h.clicks = append(h.clicks, id)
	h.mu.Unlock()
	if h.ch != nil {
		select {
		case h.ch <- id:
		default:
		}
	}
}

func (h *menuCountWinHandler) snapshot() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]int(nil), h.clicks...)
}

// TestWave1_O1_MenuClickSingleFire verifies that app and window menu clicks fire
// exactly once (regression test for duplicate MsgMenuClick + MsgAppEvent dispatch).
func TestWave1_O1_MenuClickSingleFire(t *testing.T) {
	t.Parallel()
	mb := mock.New()
	liveHost, err := New(Config{
		Backend: mb,
		Addr:    shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "MenuClickTest",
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

	appH := &menuCountAppHandler{ch: make(chan int, 8)}
	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(appH, driver.AppOptions{Name: "MenuChild"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	cliDone := make(chan error, 1)
	go func() { cliDone <- cli.Run() }()
	defer func() {
		cli.Quit()
		<-cliDone
	}()

	winH := &menuCountWinHandler{ch: make(chan int, 8)}
	if _, err := cli.NewWindow(&driver.WindowOptions{Title: "Main", Width: 320, Height: 200, Surface: true}, winH); err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}

	// App-level menu click must fire ONCE.
	liveHost.MenuItemClicked(42)
	select {
	case id := <-appH.ch:
		if id != 42 {
			t.Fatalf("app menu click id = %d, want 42", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for app MenuItemClicked")
	}
	time.Sleep(60 * time.Millisecond)
	if got := appH.snapshot(); len(got) != 1 || got[0] != 42 {
		t.Fatalf("app MenuItemClicked fired %d times (%v), want exactly once [42]", len(got), got)
	}

	// Window-level menu click must fire ONCE on the window handler and NOT on the app handler.
	mw := mb.Windows()[0]
	liveHost.runOnMainSafe(func() { mw.H.MenuItemClicked(77) })
	select {
	case id := <-winH.ch:
		if id != 77 {
			t.Fatalf("win menu click id = %d, want 77", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for window MenuItemClicked")
	}
	time.Sleep(60 * time.Millisecond)
	if got := winH.snapshot(); len(got) != 1 || got[0] != 77 {
		t.Fatalf("win MenuItemClicked fired %d times (%v), want exactly once [77]", len(got), got)
	}
	if got := appH.snapshot(); len(got) != 1 {
		t.Fatalf("window menu click unexpectedly incremented app MenuItemClicked: %v", got)
	}
}

// TestWave1_O2_MultiWindowAndPrimaryClose verifies that a single client can open
// multiple normal windows with distinct WinIDs, explicit Window.Close() on WinID 1
// closes the primary window cleanly while preserving other windows, and hot-reload
// handover still reuses WinID 1 for Process B #2 without aliasing its second window.
func TestWave1_O2_MultiWindowAndPrimaryClose(t *testing.T) {
	t.Parallel()
	mb := mock.New()
	liveHost, err := New(Config{
		Backend: mb,
		Addr:    shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "MultiWinTest",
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

	cli1 := client.NewBackend(liveHost.Addr())
	if err := cli1.Init(&noopAppHandler{}, driver.AppOptions{Name: "Multi1"}); err != nil {
		t.Fatalf("cli1.Init: %v", err)
	}
	cli1Done := make(chan error, 1)
	go func() { cli1Done <- cli1.Run() }()

	w1, err := cli1.NewWindow(&driver.WindowOptions{Title: "Doc1", Width: 400, Height: 300, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow #1: %v", err)
	}
	w2, err := cli1.NewWindow(&driver.WindowOptions{Title: "Doc2", Width: 420, Height: 320, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow #2: %v", err)
	}
	w3, err := cli1.NewWindow(&driver.WindowOptions{Title: "Doc3", Width: 440, Height: 340, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow #3: %v", err)
	}
	if w1.Handle() != 1 || w2.Handle() != 2 || w3.Handle() != 3 {
		t.Fatalf("expected distinct WinIDs (1,2,3), got (%d,%d,%d)", w1.Handle(), w2.Handle(), w3.Handle())
	}
	if got := len(mb.Windows()); got != 3 {
		t.Fatalf("host native window count = %d, want 3", got)
	}

	// Explicit w1.Close() outside hot-reload must actually close WinID 1 on host while keeping w2 & w3 alive.
	w1.Close()
	waitUntil(t, 2*time.Second, func() bool {
		ok, _ := runOnMainResult(liveHost, func() bool {
			return liveHost.wins[1] == nil && liveHost.wins[2] != nil && liveHost.wins[3] != nil && len(liveHost.wins) == 2
		})
		return ok
	}, "explicit WinID 1 close removes primary window without closing w2/w3")

	// Opening a new window after closing w1 cleanly claims WinID 1 again.
	w4, err := cli1.NewWindow(&driver.WindowOptions{Title: "Doc4", Width: 500, Height: 360, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow #4: %v", err)
	}
	if w4.Handle() != 1 {
		t.Fatalf("expected reopened primary WinID 1, got %d", w4.Handle())
	}

	// Simulate hot-reload transition: SetBuilding + w4.Close() + disconnect preserves WinID 1 for Process B #2,
	// while cleaning up transient secondary windows (w2, w3).
	liveHost.SetBuilding("code change")
	w4.Close()
	cli1.Quit()
	<-cli1Done
	waitUntil(t, 2*time.Second, func() bool {
		ok, _ := runOnMainResult(liveHost, func() bool {
			return liveHost.wins[1] != nil && len(liveHost.wins) == 1
		})
		return ok
	}, "hot-reload keeps persistent WinID 1 and cleans up secondary windows")

	cli2 := client.NewBackend(liveHost.Addr())
	if err := cli2.Init(&noopAppHandler{}, driver.AppOptions{Name: "Multi2"}); err != nil {
		t.Fatalf("cli2.Init: %v", err)
	}
	cli2Done := make(chan error, 1)
	go func() { cli2Done <- cli2.Run() }()
	defer func() {
		cli2.Quit()
		<-cli2Done
	}()

	winCountBefore := len(mb.Windows())
	r1, err := cli2.NewWindow(&driver.WindowOptions{Title: "Reloaded1", Width: 500, Height: 360, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli2 NewWindow #1: %v", err)
	}
	if r1.Handle() != 1 {
		t.Fatalf("cli2 first window should reuse WinID 1, got %d", r1.Handle())
	}
	if len(mb.Windows()) != winCountBefore {
		t.Fatalf("cli2 first window should reuse existing native window, count changed %d -> %d", winCountBefore, len(mb.Windows()))
	}

	// cli2's second window MUST allocate a fresh WinID > 1 and a new native window.
	r2, err := cli2.NewWindow(&driver.WindowOptions{Title: "Reloaded2", Width: 400, Height: 300, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli2 NewWindow #2: %v", err)
	}
	if r2.Handle() <= 1 {
		t.Fatalf("cli2 second window must allocate fresh WinID > 1, got %d", r2.Handle())
	}
	if len(mb.Windows()) != winCountBefore+1 {
		t.Fatalf("expected new native window for cli2 second window, count = %d want %d", len(mb.Windows()), winCountBefore+1)
	}
}

type onCloseRPCWinHandler struct {
	noopWinHandler
	cli        *client.Backend
	win        driver.Window
	clipGot    atomic.Value
	dialogResp atomic.Int32
	dropDone   atomic.Bool
}

func (h *onCloseRPCWinHandler) ShouldClose() bool {
	// 1. Synchronous HostRPC inside ShouldClose (would AB-BA deadlock if Host main thread doesn't pump).
	txt := h.cli.Clipboard().ReadText()
	h.clipGot.Store(txt)
	h.cli.Clipboard().WriteText("unsaved-checked")

	// 2. Async modal dialog RPC with nested client Step() inside ShouldClose.
	done := make(chan driver.MessageBoxResult, 1)
	h.cli.Dialogs().ShowMessageBox(h.win, &driver.MessageBoxOptions{
		Message: "Save changes?",
		Buttons: []string{"Save", "Cancel"},
	}, func(res driver.MessageBoxResult, _ error) {
		done <- res
	})
	for {
		select {
		case res := <-done:
			h.dialogResp.Store(int32(res.Response))
			// Cancel close (return false).
			return false
		default:
			h.cli.Step()
		}
	}
}

func (h *onCloseRPCWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if ev.Kind == driver.DataDrop {
		// HostRPC inside synchronous DataDrop callback.
		h.cli.Clipboard().WriteText("from-drop")
		if ev.Drag != nil {
			ev.Drag.Operation = transfer.Copy
		}
		h.dropDone.Store(true)
		return driver.OutcomeHandled
	}
	return driver.OutcomeHandled
}

// TestWave1_O3_NoABBADeadlockInShouldCloseAndDataDrop verifies that HostRPCs
// (including synchronous clipboard RPCs and async modal confirmation dialogs)
// called from Process B's ShouldClose and DataDrop handlers execute cleanly
// without AB-BA deadlock on Host's main thread and honor close cancellation.
func TestWave1_O3_NoABBADeadlockInShouldCloseAndDataDrop(t *testing.T) {
	t.Parallel()
	mb := mock.New()
	mb.Clipboard().WriteText("initial-clip")
	mb.OnMessageBox = func(opts *driver.MessageBoxOptions) driver.MessageBoxResult {
		// Simulate user clicking "Cancel" (index 1).
		return driver.MessageBoxResult{Response: 1}
	}

	liveHost, err := New(Config{
		Backend: mb,
		Addr:    shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "DeadlockTest",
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
	if err := cli.Init(&noopAppHandler{}, driver.AppOptions{Name: "DeadlockChild"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	cliDone := make(chan error, 1)
	go func() { cliDone <- cli.Run() }()
	defer func() {
		cli.Quit()
		<-cliDone
	}()

	wh := &onCloseRPCWinHandler{cli: cli}
	win, err := cli.NewWindow(&driver.WindowOptions{Title: "Editor", Width: 400, Height: 300, Surface: true}, wh)
	if err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}
	wh.win = win

	mw := mb.Windows()[0]

	// Invoke ShouldClose strictly ON Host's main thread (matching real AppKit/Win32/GTK).
	start := time.Now()
	allowClose, ok := runOnMainResult(liveHost, func() bool {
		return mw.H.ShouldClose()
	})
	elapsed := time.Since(start)
	if !ok {
		t.Fatal("runOnMainResult(ShouldClose) failed or timed out")
	}
	if allowClose {
		t.Fatalf("expected ShouldClose to return false (close canceled), got true (elapsed=%v)", elapsed)
	}
	if got, _ := wh.clipGot.Load().(string); got != "initial-clip" {
		t.Fatalf("clipboard read inside ShouldClose = %q, want initial-clip", got)
	}
	if mb.Clipboard().ReadText() != "unsaved-checked" {
		t.Fatalf("clipboard write inside ShouldClose did not reach host: got %q", mb.Clipboard().ReadText())
	}
	if wh.dialogResp.Load() != 1 {
		t.Fatalf("dialog response inside ShouldClose = %d, want 1", wh.dialogResp.Load())
	}

	// Invoke DataDrop strictly ON Host's main thread.
	drag := &driver.DataDragEvent{Data: transfer.TextData("dropped-item")}
	outcome, ok := runOnMainResult(liveHost, func() driver.EventOutcome {
		return mw.H.SurfaceEvent(driver.SurfaceEvent{
			Kind: driver.DataDrop,
			Drag: drag,
		})
	})
	if !ok {
		t.Fatal("runOnMainResult(DataDrop) failed or timed out")
	}
	if outcome != driver.OutcomeHandled || drag.Operation != transfer.Copy || !wh.dropDone.Load() {
		t.Fatalf("unexpected DataDrop result: outcome=%v op=%v dropDone=%v", outcome, drag.Operation, wh.dropDone.Load())
	}
	if mb.Clipboard().ReadText() != "from-drop" {
		t.Fatalf("clipboard write inside DataDrop did not reach host: got %q", mb.Clipboard().ReadText())
	}
}

type blockingPopupBackend struct {
	*mock.Backend
	entered   chan struct{}
	release   chan struct{}
	clickItem int
	host      *Host
}

func (b *blockingPopupBackend) PopupMenu(m *driver.Menu, w driver.Window, pos *driver.Point) {
	close(b.entered)
	<-b.release
	if b.clickItem != 0 && b.host != nil {
		b.host.MenuItemClicked(b.clickItem)
	}
}

// TestWave1_O4_BlockingPopupMenuKeepsMenuAliveUntilDismissed verifies that
// client.Backend.PopupMenu blocks until host dismissal AND dispatches the click
// callback BEFORE returning so runtime.KeepAlive(m) protects weak pointers.
func TestWave1_O4_BlockingPopupMenuKeepsMenuAliveUntilDismissed(t *testing.T) {
	t.Parallel()
	bb := &blockingPopupBackend{
		Backend:   mock.New(),
		entered:   make(chan struct{}),
		release:   make(chan struct{}),
		clickItem: 99,
	}
	liveHost, err := New(Config{
		Backend: bb,
		Addr:    shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "PopupBlockingTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	bb.host = liveHost
	hostErr := make(chan error, 1)
	go func() { hostErr <- liveHost.Run() }()
	defer func() {
		liveHost.Quit()
		<-hostErr
	}()
	<-liveHost.backendReady

	type menuSentinel struct{ tag string }
	var weakMenu weak.Pointer[menuSentinel]
	var aliveAtClick atomic.Bool
	var clickCount atomic.Int32

	cli := client.NewBackend(liveHost.Addr())
	// Check weak pointer liveness inside MenuItemClicked on client main thread.
	checkedAppH := &popupCheckAppHandler{
		onClick: func(id int) {
			if id == 99 {
				clickCount.Add(1)
				if weakMenu.Value() != nil {
					aliveAtClick.Store(true)
				}
			}
		},
	}
	if err := cli.Init(checkedAppH, driver.AppOptions{Name: "PopupChild"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	win, err := cli.NewWindow(&driver.WindowOptions{Title: "Main", Width: 300, Height: 200, Surface: true}, &noopWinHandler{})
	if err != nil {
		t.Fatalf("cli.NewWindow: %v", err)
	}

	// Run PopupMenu on the client's main thread (same goroutine as Init/Step) just like etch's host.OnMain.
	popupReturned := make(chan struct{})
	go func() {
		// Wait until Host actually enters blocking PopupMenu.
		<-bb.entered
		// PopupMenu MUST still be blocked while host menu is open.
		select {
		case <-popupReturned:
			t.Errorf("PopupMenu returned early before host dismissed menu")
			return
		case <-time.After(30 * time.Millisecond):
		}
		// Force GC while menu is open: sentinel must still be kept alive by blocked PopupMenu.
		runtime.GC()
		if weakMenu.Value() == nil {
			t.Errorf("menu sentinel was GC'd while PopupMenu was still open")
		}
		// Release host menu (which fires MenuItemClicked(99) then returns).
		close(bb.release)
	}()

	func() {
		sentinel := &menuSentinel{tag: "transient-popup"}
		weakMenu = weak.Make(sentinel)
		cli.PopupMenu(&driver.Menu{Items: []*driver.MenuItem{{ID: 99, Label: "Action"}}}, win, &driver.Point{X: 10, Y: 20})
		close(popupReturned)
		runtime.KeepAlive(sentinel)
	}()

	if clickCount.Load() != 1 {
		t.Fatalf("expected PopupMenu click dispatched before return (count=1), got %d", clickCount.Load())
	}
	if !aliveAtClick.Load() {
		t.Fatal("expected transient menu sentinel to still be alive (non-nil weak pointer) when click fired")
	}
	cli.Quit()
}

type popupCheckAppHandler struct {
	noopAppHandler
	onClick func(int)
}

func (h *popupCheckAppHandler) MenuItemClicked(id int) {
	if h.onClick != nil {
		h.onClick(id)
	}
}

type screenThemeSpyBackend struct {
	*mock.Backend
	mu       sync.Mutex
	cursorPt driver.Point
	uiFont   string
	fontRend driver.FontRendering
}

func (b *screenThemeSpyBackend) Screen() driver.Screen { return spyScreen{b} }
func (b *screenThemeSpyBackend) Theme() driver.Theme   { return spyTheme{b} }

type spyScreen struct{ b *screenThemeSpyBackend }

func (s spyScreen) Displays() []driver.Display { return s.b.Backend.Screen().Displays() }
func (s spyScreen) CursorPoint() driver.Point {
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	return s.b.cursorPt
}

type spyTheme struct{ b *screenThemeSpyBackend }

func (t spyTheme) IsDark() bool                  { return t.b.Backend.Theme().IsDark() }
func (t spyTheme) SetSource(src string)          { t.b.Backend.Theme().SetSource(src) }
func (t spyTheme) Preferences() driver.Preferences { return t.b.Backend.Theme().Preferences() }
func (t spyTheme) UIFont() string {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return t.b.uiFont
}
func (t spyTheme) FontRendering() driver.FontRendering {
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	return t.b.fontRend
}

type themeEventAppHandler struct {
	noopAppHandler
	changed chan struct{}
}

func (h *themeEventAppHandler) ThemeChanged() {
	select {
	case h.changed <- struct{}{}:
	default:
	}
}

// TestWave1_P1_CapabilitiesCursorThemeAndClipboardErrors verifies:
// - client.Backend implements driver.CapabilityBackend truthfully (unproxied caps == false)
// - Screen.CursorPoint proxies live from Host
// - Theme.UIFont and Theme.FontRendering sync via handshake and ThemeChanged
// - Clipboard.WriteData propagates transfer.Representation read errors instead of dropping formats
func TestWave1_P1_CapabilitiesCursorThemeAndClipboardErrors(t *testing.T) {
	t.Parallel()
	sb := &screenThemeSpyBackend{
		Backend:  mock.New(),
		cursorPt: driver.Point{X: 345, Y: 678},
		uiFont:   "Inter",
		fontRend: driver.FontRendering{Antialias: "rgba", Hinting: "slight", Subpixels: "rgb"},
	}
	// Host supports everything except PreviewItem; client must mask out unproxied caps too.
	sb.UnsupportedCaps = driver.CapPreviewItem

	liveHost, err := New(Config{
		Backend: sb,
		Addr:    shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "ParityTest",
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

	appH := &themeEventAppHandler{changed: make(chan struct{}, 4)}
	cli := client.NewBackend(liveHost.Addr())
	if err := cli.Init(appH, driver.AppOptions{Name: "ParityChild"}); err != nil {
		t.Fatalf("cli.Init: %v", err)
	}
	cliDone := make(chan error, 1)
	go func() { cliDone <- cli.Run() }()
	defer func() {
		cli.Quit()
		<-cliDone
	}()

	// 1. Truthful capability reporting.
	var capBackend driver.CapabilityBackend = cli
	caps := capBackend.Capabilities()
	unproxied := []struct {
		name string
		bit  driver.Capability
	}{
		{"Tray", driver.CapTray},
		{"GlobalShortcut", driver.CapGlobalShortcut},
		{"Secrets", driver.CapSecrets},
		{"ClipboardWatch", driver.CapClipboardWatch},
		{"JumpList", driver.CapJumpList},
	}
	for _, u := range unproxied {
		if caps&u.bit != 0 {
			t.Fatalf("expected unproxied capability %s to report false, got caps=%b", u.name, caps)
		}
	}
	if caps&driver.CapPreviewItem != 0 {
		t.Fatalf("expected host-unsupported CapPreviewItem to report false")
	}
	if caps&driver.CapTrash == 0 || caps&driver.CapLoginItem == 0 || caps&driver.CapRecentDocuments == 0 {
		t.Fatalf("expected host-supported proxied caps (Trash/LoginItem/RecentDocuments) true, got caps=%b", caps)
	}

	// 2. Screen.CursorPoint live RPC.
	if got := cli.Screen().CursorPoint(); got != (driver.Point{X: 345, Y: 678}) {
		t.Fatalf("CursorPoint = %+v, want {345 678}", got)
	}
	sb.mu.Lock()
	sb.cursorPt = driver.Point{X: 910, Y: 120}
	sb.mu.Unlock()
	if got := cli.Screen().CursorPoint(); got != (driver.Point{X: 910, Y: 120}) {
		t.Fatalf("updated CursorPoint = %+v, want {910 120}", got)
	}

	// 3. Theme.UIFont and Theme.FontRendering from handshake + live ThemeChanged update.
	if got := cli.Theme().UIFont(); got != "Inter" {
		t.Fatalf("UIFont = %q, want Inter", got)
	}
	wantFR := driver.FontRendering{Antialias: "rgba", Hinting: "slight", Subpixels: "rgb"}
	if got := cli.Theme().FontRendering(); got != wantFR {
		t.Fatalf("FontRendering = %+v, want %+v", got, wantFR)
	}
	sb.mu.Lock()
	sb.uiFont = "SF Pro"
	sb.fontRend = driver.FontRendering{Antialias: "gray", Hinting: "none", Subpixels: "none"}
	sb.mu.Unlock()
	liveHost.ThemeChanged()
	select {
	case <-appH.changed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ThemeChanged")
	}
	if got := cli.Theme().UIFont(); got != "SF Pro" {
		t.Fatalf("updated UIFont = %q, want SF Pro", got)
	}
	wantFR2 := driver.FontRendering{Antialias: "gray", Hinting: "none", Subpixels: "none"}
	if got := cli.Theme().FontRendering(); got != wantFR2 {
		t.Fatalf("updated FontRendering = %+v, want %+v", got, wantFR2)
	}

	// 4. Clipboard.WriteData propagates representation read errors instead of silently dropping formats.
	errBoom := errors.New("lazy clipboard format read failed")
	badItem := transfer.NewItem(
		transfer.Bytes(transfer.Text, []byte("ok")),
		transfer.Lazy(transfer.HTML, func() ([]byte, error) { return nil, errBoom }),
	)
	releasedCalled := false
	err = cli.Clipboard().WriteData(transfer.New(badItem), false, func() { releasedCalled = true })
	if !errors.Is(err, errBoom) {
		t.Fatalf("Clipboard.WriteData error = %v, want %v", err, errBoom)
	}
	if releasedCalled {
		t.Fatal("Clipboard.WriteData must not invoke released callback on read error")
	}
}
