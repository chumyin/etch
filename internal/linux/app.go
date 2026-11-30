//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/internal/platform"
)

// Backend is the Linux (GTK 3) implementation of platform.Backend.
type Backend struct {
	h       platform.AppHandler
	name    string
	running bool

	windows map[int]*window
	// flyouts are the flyouts that show on Wayland, in the order they
	// showed: each popup's parent is the one before or a toplevel.
	flyouts []*window
	nextID  int
	// frames are the window manager's frames seen last around a decorated
	// window in its normal state that the user cannot resize and one they
	// can, which windows that have not shown yet expect (see
	// window.frameExtents).
	frames [2]extents

	appMenu       *platform.Menu
	signaled      atomic.Bool
	postMu        sync.Mutex
	posts         []func()
	quitLoops     []ptr
	popups        []ptr // context menus being shown
	modals        []modal
	trays         map[int]*tray
	nextTray      int
	grabs         map[int]grab    // global shortcuts on X11
	portal        portalShortcuts // global shortcuts elsewhere
	portalDialogs []*portalDialog
	// Whether global shortcuts go through the portal under XWayland, once
	// asked (shortcutsThroughPortal).
	portalAsked, portalOnX11 bool
	themeHooks               bool

	// signalable is set once Init has bound GLib and made the callbacks.
	// A Signal before then, from a goroutine posting while the app starts,
	// leaves the queue to the Signal Init sends as it is set.
	signalable atomic.Bool
	// onX11 reports an X11 display, where windows have positions, and
	// wmName names its window manager.
	onX11  bool
	wmName func(screen ptr) ptr
	// x11ID returns a GdkWindow's X11 window (gdk_x11_window_get_xid).
	x11ID func(window ptr) ptr
	// compositorDecorates reports a tiling Wayland compositor that
	// decorates windows itself, and wants no buttons of GTK's (titlebar.go).
	compositorDecorates bool
	// announceCSD tells a Wayland compositor that a window decorates
	// itself, so that it draws no title bar (gdk_wayland_window_announce_csd).
	announceCSD func(window ptr)
	// waylandSurface returns a GdkWindow's wl_surface on Wayland
	// (gdk_wayland_window_get_wl_surface; see damageGLPaint).
	waylandSurface func(window ptr) ptr
	hidden         bool
	// waylandExportHandle and waylandUnexportHandle export a GdkWindow's
	// xdg-foreign handle on Wayland for desktop portal parent_window IDs.
	waylandExportHandle   func(window, cb, data, destroy ptr) bool
	waylandUnexportHandle func(window ptr)

	// What the launcher entry shows (Window.SetProgressBar, badges).
	launcher struct {
		badge    string
		progress float64
		showing  bool // progress
	}
}

var theBackend *Backend

// New creates the Linux backend. Libraries are loaded by Init so that
// programs still start (and report a clear error) on machines without GTK.
func New() *Backend {
	return &Backend{
		windows: map[int]*window{},
		trays:   map[int]*tray{},
	}
}

func (b *Backend) Name() string { return "linux" }

// windowManager reports an X11 window manager, which places windows once
// they show; Wayland compositors do not tell where windows are.
func (b *Backend) windowManager(win ptr) bool {
	return b.onX11 && goStr(b.wmName(gtkWidgetGetScreen(win))) != "unknown"
}

// IsMainThread reports whether the caller runs on the thread the process
// started with, whose thread id is the process id. Package etch locks the
// main goroutine to it, so this holds before Init too.
func (b *Backend) IsMainThread() bool {
	return syscall.Gettid() == syscall.Getpid()
}

func (b *Backend) Init(h platform.AppHandler, opts platform.AppOptions) error {
	b.h = h
	b.name = opts.Name
	theBackend = b
	if err := load(); err != nil {
		return err
	}
	// The program is its executable, by whichever name started it, as a
	// link in /usr/bin of another name (linux.command): GTK names the class
	// of the windows and the app id after the program, which the desktop
	// entry names too (StartupWMClass), and WebKitGTK the directories of
	// the pages' data. An app that named the program itself before Run
	// (g_set_prgname), as one does to give its windows the reverse-DNS ID
	// of its desktop entry, keeps its name: GLib leaves the name unset until
	// gtk_init_check takes argv[0], so a name here is the app's own.
	if exe, err := os.Executable(); err == nil && gGetPrgname() == 0 {
		gSetPrgname(cs(filepath.Base(exe)))
	}
	if !gtkInitCheck(0, 0) {
		return errors.New("etch: cannot open display (is DISPLAY or WAYLAND_DISPLAY set?)")
	}
	// Before any page loads, so that the first already has the desktop's
	// prefers-color-scheme; Run then applies a source the app set.
	followSystemScheme(gtkSettingsGetDefault())
	var x11Type func() uintptr
	b.onX11 = bind(libGDK, &x11Type, "gdk_x11_display_get_type") && gTypeCheckInstanceIsA(gdkDisplayGetDefault(), x11Type()) &&
		bind(libGDK, &b.wmName, "gdk_x11_screen_get_window_manager_name")
	if b.onX11 {
		bind(libGDK, &b.x11ID, "gdk_x11_window_get_xid")
	}
	// GTK has the compositor's default decoration mode once the display is
	// open, and decides with it which windows it decorates.
	var waylandType func() uintptr
	var prefersSSD func(display ptr) bool
	var offers func(display ptr, global *byte) bool
	onWayland := bind(libGDK, &waylandType, "gdk_wayland_display_get_type") &&
		gTypeCheckInstanceIsA(gdkDisplayGetDefault(), waylandType())
	// KWin prefers them too, but it draws title bars, with buttons where
	// KDE's layout puts GTK's. It alone offers its title bars' palette.
	b.compositorDecorates = onWayland &&
		bind(libGDK, &prefersSSD, "gdk_wayland_display_prefers_ssd") && prefersSSD(gdkDisplayGetDefault()) &&
		!(bind(libGDK, &offers, "gdk_wayland_display_query_registry") &&
			offers(gdkDisplayGetDefault(), cs("org_kde_kwin_server_decoration_palette_manager")))
	if onWayland {
		bind(libGDK, &b.announceCSD, "gdk_wayland_window_announce_csd")
		bind(libGDK, &b.waylandSurface, "gdk_wayland_window_get_wl_surface")
		bind(libGDK, &b.waylandExportHandle, "gdk_wayland_window_export_handle")
		bind(libGDK, &b.waylandUnexportHandle, "gdk_wayland_window_unexport_handle")
	}
	initCallbacks()
	// Something may have posted while GLib was loading: dispatch it.
	b.signalable.Store(true)
	b.Signal()
	return nil
}

func (b *Backend) Run() error {
	b.running = true
	gIdleAddFull(0, readyCallback, 0, 0)
	gtkMain()
	b.running = false
	return nil
}

func (b *Backend) Quit() {
	// Dialogs and popups run nested main loops, which gtk_main_quit does
	// not end: dismiss them so gtk_main can return. Close any open portal
	// file dialogs as well so callers awaiting their result unblock.
	for len(b.portalDialogs) > 0 {
		b.portalDialogs[0].abort()
	}
	for _, m := range b.modals {
		if m.native {
			gtkNativeDialogHide(m.dialog)
		} else {
			gtkWidgetHide(m.dialog)
		}
	}
	for _, l := range b.quitLoops {
		gMainLoopQuit(l)
	}
	if b.running {
		gtkMainQuit()
	}
}

// modal is a dialog running its own main loop.
type modal struct {
	dialog ptr
	native bool // a GtkNativeDialog, else a GtkDialog
}

// runDialog runs a GtkDialog (native false) or a GtkNativeDialog until it
// is answered, or dismissed by Quit.
func (b *Backend) runDialog(d ptr, native bool) int32 {
	b.modals = append(b.modals, modal{d, native})
	defer func() { b.modals = b.modals[:len(b.modals)-1] }()
	if native {
		return gtkNativeDialogRun(d)
	}
	return gtkDialogRun(d)
}

func (b *Backend) Signal() {
	// Before Init is done, GLib may be bound and dispatchCallback still
	// unmade: g_idle_add_full rejects a nil function, and signaled would
	// stay set with nothing to clear it, so that no post ran again.
	if !b.signalable.Load() || !b.signaled.CompareAndSwap(false, true) {
		return
	}
	gIdleAddFull(0, dispatchCallback, 0, 0)
}

func (b *Backend) post(fn func()) {
	b.postMu.Lock()
	b.posts = append(b.posts, fn)
	b.postMu.Unlock()
	b.Signal()
}

func (b *Backend) drainPosts() {
	b.postMu.Lock()
	posts := b.posts
	b.posts = nil
	b.postMu.Unlock()
	for _, fn := range posts {
		fn()
	}
	clear(posts)
	if cap(posts) <= 64 {
		b.postMu.Lock()
		if b.posts == nil {
			b.posts = posts[:0]
		}
		b.postMu.Unlock()
	}
}

func (b *Backend) Step() { gMainContextIteration(0, true) }

func (b *Backend) Wake() {
	if gMainContextWakeup != nil {
		gMainContextWakeup(0)
	}
}

func (b *Backend) App() platform.AppController { return appController{b} }
func (b *Backend) Dialogs() platform.Dialogs   { return dialogs{b} }
func (b *Backend) Clipboard() platform.Clipboard {
	return clipboard{}
}
func (b *Backend) Shell() platform.Shell     { return shell{} }
func (b *Backend) Screen() platform.Screen   { return screen{} }
func (b *Backend) Theme() platform.Theme     { return theme{b} }
func (b *Backend) Power() platform.Power     { return power{b} }
func (b *Backend) Secrets() platform.Secrets { return secrets{} }

// Callbacks are created once; purego callbacks are never freed.
var (
	callbacksOnce    sync.Once
	readyCallback    ptr
	dispatchCallback ptr
)

func initCallbacks() {
	callbacksOnce.Do(func() {
		readyCallback = purego.NewCallback(func(data ptr) int32 {
			theBackend.h.Ready()
			return 0 // G_SOURCE_REMOVE
		})
		dispatchCallback = purego.NewCallback(func(data ptr) int32 {
			theBackend.signaled.Store(false)
			theBackend.drainPosts()
			theBackend.h.Dispatch()
			return 0
		})
		initWindowCallbacks()
		initFlyoutCallbacks()
		initSurfaceCallbacks()
		initMenuCallbacks()
		initSystemCallbacks()
		initClipboardCallbacks()
	})
}

type appController struct{ b *Backend }

func (a appController) SetActivationPolicy(string) {}

func (a appController) AllowForeground() {}

func (a appController) WithActivationToken(token string, fn func()) { withActivationToken(token, fn) }

func (a appController) Activate() {
	for _, w := range a.b.windows {
		if gtkWidgetGetVisible(w.win) {
			gtkWindowPresent(w.win)
			return
		}
	}
}

func (a appController) Hide() {
	a.b.hidden = true
	for _, w := range a.b.windows {
		if !w.closed && w.IsVisible() {
			w.appHid = true
			w.Hide()
		}
	}
}

func (a appController) Unhide() {
	a.b.hidden = false
	for _, w := range a.b.windows {
		if !w.closed && w.appHid {
			w.willShow()
			gtkWidgetShow(w.win)
		}
	}
}

func (a appController) IsHidden() bool { return a.b.hidden }

// IsActive reports whether a window of the app has the keyboard.
func (a appController) IsActive() bool {
	for _, w := range a.b.windows {
		if !w.closed && gtkWindowIsActive(w.win) {
			return true
		}
	}
	return false
}

func (a appController) SetBadge(label string) {
	a.b.launcher.badge = label
	a.b.updateLauncherEntry()
}

func (a appController) Badge() string { return a.b.launcher.badge }

func (a appController) Bounce(critical bool) int {
	for _, w := range a.b.windows {
		gtkWindowSetUrgencyHint(w.win, true)
	}
	return 1
}

func (a appController) CancelBounce(int) {
	for _, w := range a.b.windows {
		gtkWindowSetUrgencyHint(w.win, false)
	}
}

// SetDockMenu does nothing: there is no Dock.
func (a appController) SetDockMenu(*platform.Menu) {}

func (a appController) SetDockIcon(png []byte) error {
	pix, err := pixbufFromPNG(png)
	if err != nil {
		return err
	}
	defer gObjectUnref(pix)
	gtkWindowSetDefaultIcon(pix)
	return nil
}

func (a appController) ShowAboutPanel(o platform.AboutPanelOptions) {
	d := gtkAboutDialogNew()
	gtkAboutDialogSetProgramName(d, cs(o.ApplicationName))
	version := o.ApplicationVersion
	if o.Version != "" {
		version += " (" + o.Version + ")"
	}
	gtkAboutDialogSetVersion(d, optCS(version))
	gtkAboutDialogSetCopyright(d, optCS(o.Copyright))
	gtkAboutDialogSetComments(d, optCS(o.Credits))
	a.b.runDialog(d, false)
	gtkWidgetDestroy(d)
}

func (a appController) Package() (platform.PackageInfo, bool) { return platform.PackageInfo{}, false }

func (a appController) AddRecentDocument(path string) error {
	uri := fileURI(path)
	if uri == "" {
		return fmt.Errorf("etch: cannot record %q as a recent document", path)
	}
	// GTK records the item asynchronously, under the application name, so
	// a failure to write the list is not reported here.
	if !gtkRecentManagerAddItem(gtkRecentManagerGetDefault(), cs(uri)) {
		return fmt.Errorf("etch: the recent files list refused %q", path)
	}
	return nil
}

// ClearRecentDocuments removes the items of the shared list that this
// application registered, including those of earlier runs, and leaves the
// other applications' items alone.
func (a appController) ClearRecentDocuments() error {
	m := gtkRecentManagerGetDefault()
	name := gGetApplicationName()
	if name == 0 {
		return nil
	}
	var uris []string
	list := gtkRecentManagerGetItems(m)
	for node := list; node != 0; node = field[ptr](node, 8) {
		info := field[ptr](node, 0)
		if gtkRecentInfoHasApplication(info, name) {
			uris = append(uris, goStr(gtkRecentInfoGetURI(info)))
		}
		gtkRecentInfoUnref(info)
	}
	gListFree(list)
	for _, uri := range uris {
		gtkRecentManagerRemoveItem(m, cs(uri), 0)
	}
	return nil
}

func (appController) SetJumpList(platform.JumpList) error { return nil }
