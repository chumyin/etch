//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/linux/xdg"
)

type errWayland string

func (e errWayland) Error() string { return "wayland: " + string(e) }

type wlOutputInfo struct {
	nameID    uint32
	proxy     uintptr
	xdgOutput uintptr
	label     string
	x, y      int
	width     int
	height    int
	logX      int
	logY      int
	logW      int
	logH      int
	hasLog    bool
	scale     int32
	refreshHz float64
}

// Backend is a 100% GTK-free native Wayland + D-Bus/XDG driver.Backend.
type Backend struct {
	wl      *wlLib
	display uintptr
	reg     uintptr
	loop    *eventLoop
	xkb     *xkbState

	// Bound Wayland globals.
	compositor         uintptr
	subcompositor      uintptr
	shm                uintptr
	xdgWmBase          uintptr
	decorationMgr      uintptr
	fractionalScaleMgr uintptr
	viewporter         uintptr
	cursorShapeMgr     uintptr
	activation         uintptr
	exporterV2         uintptr
	textInputMgr       uintptr
	xdgOutputMgr       uintptr
	dataDeviceMgr      uintptr
	layerShell         uintptr
	dataControlMgr     uintptr
	dataControlDev     uintptr
	seat               uintptr
	seatCaps           uint32
	pointer            uintptr
	cursorShapeDev     uintptr
	keyboard           uintptr
	touch              uintptr
	textInput          uintptr
	dataDevice         uintptr

	// Tracking state.
	h                    driver.AppHandler
	appName              string
	appID                string
	windows              map[uintptr]*window
	chromeSurfaces       map[uintptr]chromeSurface
	outputs              map[uintptr]*wlOutputInfo
	pointerFocus         *window
	chromePointer        chromeSurface
	keyboardFocus        *window
	chromeKeyboard       chromeSurface
	textInputFocus       *window
	touchTargets         map[int32]*window
	pointerX             float64
	pointerY             float64
	pointerButtons       uint8
	mods                 driver.Modifiers
	lastEnterSerial      uint32
	lastButtonSerial     uint32
	lastInputSerial      uint32
	axisFrame            pointerAxisFrame
	clicks               clickTracker
	repeatDelay          time.Duration
	repeatRate           int
	repeatKey            uint32
	repeatActive         bool
	imePending           imePending
	textInputSerial      uint32
	popupRepositionToken uint32
	pendingToken         string

	// Theme & launcher state.
	themeSource string
	badge       string
	progress    float64
	showingProg bool

	// D-Bus / XDG periphery (zero GTK/GLib/AppIndicator/libsecret).
	bus       *xdg.Bus
	portal    *xdg.Portal
	notify    *xdg.Notifications
	power     *xdg.Power
	network   *xdg.Network
	secrets   *xdg.Secrets
	atspi     *xdg.ATSPI
	clip      *wlClipboard
	nextWinID uint64
	traysMu   sync.Mutex
	trays     []*xdg.Tray
}

var (
	_ driver.Backend              = (*Backend)(nil)
	_ driver.WindowButtonsBackend = (*Backend)(nil)
)

// New returns a new GTK-free native Wayland backend.
func New() driver.Backend {
	return &Backend{
		windows:        map[uintptr]*window{},
		chromeSurfaces: map[uintptr]chromeSurface{},
		outputs:        map[uintptr]*wlOutputInfo{},
		touchTargets:   map[int32]*window{},
		secrets:        xdg.NewSecrets(),
	}
}

func (*Backend) Name() string { return "linux/wayland" }

func (b *Backend) Init(h driver.AppHandler, opts driver.AppOptions) error {
	runtime.LockOSThread()

	wl, err := loadWayland()
	if err != nil {
		return err
	}
	b.wl = wl
	b.h = h
	b.appName = opts.Name
	if b.appName == "" {
		b.appName = "Etch"
	}
	b.appID = xdg.DesktopEntryID()

	disp := wl.displayConnect(nil)
	if disp == 0 {
		return errWayland("wl_display_connect failed (is WAYLAND_DISPLAY set?)")
	}
	b.display = disp

	if xkb, err := newXKBState(); err == nil {
		b.xkb = xkb
	}

	b.clip = newClipboard(b)

	wlfd := int(wl.displayGetFd(disp))
	loop, err := newEventLoop(wlfd,
		func() {
			if b.h != nil {
				b.h.Dispatch()
			}
		},
		b.onKeyRepeatTick,
		b.onFrameTimerTick,
	)
	if err != nil {
		wl.displayDisconnect(disp)
		return err
	}
	b.loop = loop

	// Initialize pure-Go D-Bus/XDG periphery, marshaling callbacks onto the
	// Wayland epoll main thread.
	b.bus = xdg.NewBus(func(fn func()) { b.loop.post(fn) })
	b.bus.SetAppName(b.appName)
	b.portal = xdg.NewPortal(b.bus)
	b.portal.SetHotkeyCallbacks(
		func(id int, token string) {
			b.WithActivationToken(token, func() {
				if b.h != nil {
					b.h.HotkeyPressed(id)
				}
			})
		},
		func(id int, trigger string) {
			if b.h != nil {
				b.h.HotkeyBound(id, trigger)
			}
		},
	)
	b.portal.WatchSettings(func(ns, key string, _ dbus.Variant) {
		if ns != xdg.AppearanceSettingsNS && ns != xdg.GnomeInterfaceSettingsNS && ns != xdg.GnomeWMSettingsNS {
			return
		}
		if ns == xdg.AppearanceSettingsNS && key == "color-scheme" {
			dark := true
			if scheme, ok := b.portal.ColorScheme(); ok && scheme == 2 {
				dark = false
			}
			b.traysMu.Lock()
			trays := append([]*xdg.Tray(nil), b.trays...)
			b.traysMu.Unlock()
			for _, tr := range trays {
				tr.NotifyAppearanceChanged(dark)
			}
		}
		for _, w := range b.windows {
			if w.controls != nil && !w.closed {
				w.controls.render()
			}
		}
		if b.h != nil {
			b.h.ThemeChanged()
		}
	})
	b.notify = xdg.NewNotifications(b.bus, func(id string) {
		if b.h != nil {
			b.h.NotificationClicked(id)
		}
	})
	b.power = xdg.NewPower(b.bus, b.portal, func(ev string) {
		if b.h != nil {
			b.h.PowerEvent(ev)
		}
	})
	b.network = xdg.NewNetwork(b.bus, func(st driver.NetworkStatus) {
		if b.h != nil {
			b.h.NetworkChanged(st)
		}
	})
	b.atspi = xdg.NewATSPI(b.bus, func(fn func()) { b.loop.post(fn) }, func(on bool) {
		kind := driver.AccessibilityOff
		if on {
			kind = driver.AccessibilityOn
		}
		for _, w := range b.windows {
			if !w.closed && w.h != nil {
				w.h.SurfaceEvent(driver.SurfaceEvent{Kind: kind})
			}
		}
	})
	b.atspi.Watch()

	// Bind Wayland registry globals via two roundtrips (first binds globals,
	// second collects initial seat capabilities and output geometry).
	b.reg = wl.marshal(disp, 1 /* WL_DISPLAY_GET_REGISTRY */, wl.ifaceRegistry, 1, 0, 0)
	wl.listen(b.reg, b.handleRegistryEvent)
	wl.displayRoundtrip(disp)
	wl.displayRoundtrip(disp)

	if b.compositor == 0 || b.xdgWmBase == 0 {
		b.cleanup()
		return errWayland("compositor missing required wl_compositor or xdg_wm_base")
	}

	return nil
}

func (b *Backend) handleRegistryEvent(opcode uint32, args []uint64) {
	if opcode != 0 || len(args) < 3 { // wl_registry.global
		return
	}
	name := argU32(args[0])
	iface := goString(argPtr(args[1]))
	ver := argU32(args[2])
	wl := b.wl

	switch iface {
	case "wl_compositor":
		b.compositor = wl.bindGlobal(b.reg, name, iface, wl.ifaceCompositor, min(ver, 6))
	case "wl_subcompositor":
		b.subcompositor = wl.bindGlobal(b.reg, name, iface, wl.ifaceSubcompositor, 1)
	case "wl_shm":
		b.shm = wl.bindGlobal(b.reg, name, iface, wl.ifaceShm, 1)
	case "xdg_wm_base":
		b.xdgWmBase = wl.bindGlobal(b.reg, name, iface, wl.ifaceXdgWmBase, min(ver, 6))
		wl.listen(b.xdgWmBase, func(op uint32, a []uint64) {
			if op == 0 && len(a) > 0 { // ping(serial)
				wl.marshal(b.xdgWmBase, 3 /* pong */, 0, wl.proxyGetVersion(b.xdgWmBase), 0, a[0])
				wl.displayFlush(b.display)
			}
		})
	case "zxdg_decoration_manager_v1":
		b.decorationMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceXdgDecorationManager, 1)
	case "wp_fractional_scale_manager_v1":
		b.fractionalScaleMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceFractionalScaleMgr, 1)
	case "wp_viewporter":
		b.viewporter = wl.bindGlobal(b.reg, name, iface, wl.ifaceViewporter, 1)
	case "wp_cursor_shape_manager_v1":
		b.cursorShapeMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceCursorShapeManager, 1)
	case "xdg_activation_v1":
		b.activation = wl.bindGlobal(b.reg, name, iface, wl.ifaceXdgActivation, 1)
	case "zxdg_exporter_v2":
		b.exporterV2 = wl.bindGlobal(b.reg, name, iface, wl.ifaceXdgExporterV2, 1)
	case "zwp_text_input_manager_v3":
		b.textInputMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceTextInputManagerV3, 1)
		if b.seat != 0 && b.textInput == 0 {
			b.initTextInput()
		}
	case "zxdg_output_manager_v1":
		b.xdgOutputMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceXdgOutputManager, min(ver, 3))
		for _, out := range b.outputs {
			b.attachXdgOutput(out)
		}
	case "wl_data_device_manager":
		b.dataDeviceMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceDataDeviceManager, min(ver, 3))
		if b.seat != 0 && b.dataDevice == 0 {
			b.initDataDevice()
		}
	case "zwlr_layer_shell_v1":
		b.layerShell = wl.bindGlobal(b.reg, name, iface, wl.ifaceLayerShell, min(ver, 4))
	case "zwlr_data_control_manager_v1":
		b.dataControlMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceDataControlManager, min(ver, 2))
		if b.seat != 0 && b.dataControlDev == 0 {
			b.initDataControl()
		}
	case "wl_seat":
		if b.seat == 0 {
			seat := wl.bindGlobal(b.reg, name, iface, wl.ifaceSeat, min(ver, 8))
			b.bindSeat(seat)
		}
	case "wl_output":
		out := wl.bindGlobal(b.reg, name, iface, wl.ifaceOutput, min(ver, 4))
		info := &wlOutputInfo{nameID: name, proxy: out, scale: 1}
		b.outputs[out] = info
		wl.listen(out, func(op uint32, a []uint64) {
			switch op {
			case 0: // geometry
				if len(a) >= 8 {
					info.x = int(argI32(a[0]))
					info.y = int(argI32(a[1]))
					if model := goString(argPtr(a[7])); model != "" && info.label == "" {
						info.label = model
					}
				}
			case 1: // mode(flags, width, height, refresh)
				if len(a) >= 4 && argU32(a[0])&1 != 0 { // WL_OUTPUT_MODE_CURRENT
					info.width = int(argI32(a[1]))
					info.height = int(argI32(a[2]))
					info.refreshHz = float64(argI32(a[3])) / 1000.0
				}
			case 2: // done
				if b.h != nil {
					b.h.DisplaysChanged()
				}
			case 3: // scale(factor)
				if len(a) > 0 && argI32(a[0]) > 0 {
					info.scale = argI32(a[0])
				}
			case 4: // name
				if len(a) > 0 && info.label == "" {
					info.label = goString(argPtr(a[0]))
				}
			case 5: // description
				if len(a) > 0 {
					if d := goString(argPtr(a[0])); d != "" {
						info.label = d
					}
				}
			}
		})
		b.attachXdgOutput(info)
	}
}

func (b *Backend) attachXdgOutput(info *wlOutputInfo) {
	if b.xdgOutputMgr == 0 || info == nil || info.xdgOutput != 0 {
		return
	}
	wl := b.wl
	xo := wl.marshal(b.xdgOutputMgr, 1 /* get_xdg_output */, wl.ifaceXdgOutput, wl.proxyGetVersion(b.xdgOutputMgr), 0,
		0, uint64(info.proxy),
	)
	info.xdgOutput = xo
	wl.listen(xo, func(op uint32, a []uint64) {
		switch op {
		case 0: // logical_position
			if len(a) >= 2 {
				info.logX = int(argI32(a[0]))
				info.logY = int(argI32(a[1]))
				info.hasLog = true
			}
		case 1: // logical_size
			if len(a) >= 2 {
				info.logW = int(argI32(a[0]))
				info.logH = int(argI32(a[1]))
				info.hasLog = true
			}
		case 4: // description
			if len(a) > 0 {
				if d := goString(argPtr(a[0])); d != "" {
					info.label = d
				}
			}
		}
	})
}

func (b *Backend) onFrameTimerTick() {
	for _, w := range b.windows {
		if w.frameRequested {
			w.deliverFrame()
		}
	}
}

func (b *Backend) Run() error {
	if b.h != nil {
		b.h.Ready()
	}
	for !b.loop.quit.Load() {
		if err := b.loop.step(b.wl, b.display); err != nil {
			b.cleanup()
			return err
		}
	}
	b.cleanup()
	return nil
}

func (b *Backend) Quit() {
	if b.loop != nil {
		b.loop.quit.Store(true)
		b.loop.wake()
	}
}

func (b *Backend) cleanup() {
	for _, w := range b.windows {
		w.Close()
	}
	b.traysMu.Lock()
	trays := b.trays
	b.trays = nil
	b.traysMu.Unlock()
	for _, tr := range trays {
		tr.Destroy()
	}
	if b.clip != nil {
		b.clip.Close()
	}
	if b.atspi != nil {
		b.atspi.Close()
	}
	if b.bus != nil {
		b.bus.Close()
	}
	if b.xkb != nil {
		b.xkb.destroy()
		b.xkb = nil
	}
	if b.loop != nil {
		b.loop.close()
	}
	if b.display != 0 && b.wl != nil {
		b.wl.displayDisconnect(b.display)
		b.display = 0
	}
}

func (b *Backend) IsMainThread() bool {
	if b.loop != nil {
		return unix.Gettid() == b.loop.mainTID
	}
	return unix.Gettid() == unix.Getpid()
}

func (b *Backend) Signal() {
	if b.loop != nil {
		b.loop.signal()
	}
}

func (b *Backend) Step() {
	if b.loop != nil && b.display != 0 {
		_ = b.loop.step(b.wl, b.display)
	}
}

func (b *Backend) Wake() {
	if b.loop != nil {
		b.loop.wake()
	}
}

func (b *Backend) NewWindow(opts *driver.WindowOptions, h driver.WindowHandler) (driver.Window, error) {
	return b.newWindow(opts, h)
}

func (*Backend) SetApplicationMenu(*driver.Menu) {}
func (b *Backend) PopupMenu(m *driver.Menu, w driver.Window, pos *driver.Point) {
	b.showPopupMenu(m, w, pos)
}
func (b *Backend) UpdateMenuItem(item *driver.MenuItem) {
	if item == nil {
		return
	}
	b.traysMu.Lock()
	trays := append([]*xdg.Tray(nil), b.trays...)
	b.traysMu.Unlock()
	for _, tr := range trays {
		tr.UpdateItem(item)
	}
}

func (b *Backend) App() driver.AppController                 { return appController{b} }
func (b *Backend) Dialogs() driver.Dialogs                   { return dialogs{b} }
func (b *Backend) Clipboard() driver.Clipboard               { return b.clip }
func (b *Backend) Shell() driver.Shell                       { return shell{b} }
func (b *Backend) Screen() driver.Screen                     { return screen{b} }
func (b *Backend) Theme() driver.Theme                       { return theme{b} }
func (b *Backend) Power() driver.Power                       { return b.power }
func (b *Backend) Network() driver.Network                   { return b.network }
func (b *Backend) Secrets() driver.Secrets                   { return b.secrets }
func (*Backend) Applications() ([]driver.Application, error) { return xdg.Applications() }

func (b *Backend) NewTray(id string, h driver.TrayHandler) (driver.Tray, error) {
	tr, err := xdg.NewTray(b.bus, b.portal, h, func(itemID int) {
		if b.h != nil {
			b.h.MenuItemClicked(itemID)
		}
	}, func(fn func()) {
		if b.loop != nil {
			b.loop.post(fn)
		} else {
			fn()
		}
	})
	if err != nil {
		return nil, err
	}
	if id != "" {
		tr.SetID(id)
	}
	b.traysMu.Lock()
	b.trays = append(b.trays, tr)
	b.traysMu.Unlock()
	return tr, nil
}

func (b *Backend) RegisterHotkey(id int, acc, description string) error {
	return b.portal.RegisterHotkey(id, acc, description)
}

func (b *Backend) UnregisterHotkey(id int) {
	b.portal.UnregisterHotkey(id)
}

func (b *Backend) NotificationsSupported() bool { return b.notify.Supported() }
func (b *Backend) ShowNotification(n *driver.Notification, done func(error)) {
	done(b.notify.Show(n))
}
func (b *Backend) RemoveNotification(id string) { b.notify.Remove(id) }
func (b *Backend) RemoveAllNotifications()      { b.notify.RemoveAll() }

// WindowButtons implements driver.WindowButtonsBackend.
func (b *Backend) WindowButtons() (leading, trailing []string) {
	start, end := b.portal.ButtonLayout()
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(s, ",")
	}
	return split(start), split(end)
}

func (b *Backend) doubleClick() driver.DoubleClick {
	if b.portal != nil {
		return b.portal.DoubleClick()
	}
	return driver.DoubleClick{Time: 400 * time.Millisecond, DX: 5, DY: 5}
}

func (b *Backend) activateWithPendingToken(w *window) {
	if b.pendingToken == "" || b.activation == 0 || w == nil || w.surface == 0 {
		return
	}
	tok := b.pendingToken
	b.pendingToken = ""
	cs := cstring(tok)
	b.wl.marshal(b.activation, 2 /* activate */, 0, 1, 0,
		uint64(uintptr(unsafe.Pointer(&cs[0]))),
		uint64(w.surface),
	)
	runtime.KeepAlive(cs)
	b.wl.displayFlush(b.display)
}

func (b *Backend) WithActivationToken(token string, fn func()) {
	prev := b.pendingToken
	b.pendingToken = token
	defer func() { b.pendingToken = prev }()
	fn()
}

func (b *Backend) setProgress(state string, value float64) {
	b.showingProg = state != "" && state != "none"
	if value < 0 {
		value = 0
	} else if value > 1 {
		value = 1
	}
	b.progress = value
	xdg.UpdateLauncherEntry(b.bus, b.progress, b.showingProg, b.badge)
}

// --- AppController ---

type appController struct{ b *Backend }

func (appController) SetActivationPolicy(string) {}
func (a appController) Activate() {
	for _, w := range a.b.windows {
		if w.visible && !w.closed {
			w.Focus()
			return
		}
	}
}
func (appController) AllowForeground() {}
func (a appController) WithActivationToken(token string, fn func()) {
	a.b.WithActivationToken(token, fn)
}
func (a appController) Hide() {
	for _, w := range a.b.windows {
		w.Hide()
	}
}
func (a appController) Unhide() {
	for _, w := range a.b.windows {
		w.Show()
	}
}
func (a appController) IsHidden() bool {
	for _, w := range a.b.windows {
		if w.visible && !w.closed {
			return false
		}
	}
	return true
}
func (a appController) IsActive() bool {
	for _, w := range a.b.windows {
		if w.focused && !w.closed {
			return true
		}
	}
	return false
}
func (a appController) SetBadge(label string) {
	a.b.badge = label
	xdg.UpdateLauncherEntry(a.b.bus, a.b.progress, a.b.showingProg, a.b.badge)
}
func (a appController) Badge() string                         { return a.b.badge }
func (appController) Bounce(bool) int                         { return 0 }
func (appController) CancelBounce(int)                        {}
func (appController) SetDockIcon([]byte) error                { return nil }
func (appController) SetDockMenu(*driver.Menu)                {}
func (appController) ShowAboutPanel(driver.AboutPanelOptions) {}
func (appController) RegisterURLScheme(scheme, id, name string) error {
	return xdg.RegisterURLScheme(scheme, id, name)
}
func (appController) UnregisterURLScheme(scheme, id, name string) error {
	return xdg.UnregisterURLScheme(scheme, id, name)
}
func (appController) IsURLSchemeRegistered(scheme, id, name string) bool {
	return xdg.IsURLSchemeRegistered(scheme, id)
}
func (appController) SetOpenAtLogin(open bool, id, name, arg string) error {
	return setAutostart(open, id, name, arg)
}
func (appController) OpenAtLogin(id, name, arg string) bool { return hasAutostart(id) }
func (appController) OpenedAtLogin() bool                   { return false }
func (appController) Package() (driver.PackageInfo, bool)   { return driver.PackageInfo{}, false }
func (appController) AddRecentDocument(string) error        { return nil }
func (appController) ClearRecentDocuments() error           { return nil }
func (appController) SetJumpList(driver.JumpList) error     { return nil }

func autostartPath(id string) string {
	if id == "" {
		id = strings.TrimSuffix(xdg.DesktopEntryID(), ".desktop")
	}
	return filepath.Join(xdg.XDGDir("XDG_CONFIG_HOME", ".config"), "autostart", id+".desktop")
}

func setAutostart(open bool, id, name, arg string) error {
	p := autostartPath(id)
	if !open {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	execLine := fmt.Sprintf("%q", exe)
	if arg != "" {
		execLine += " " + arg
	}
	if name == "" {
		name = filepath.Base(exe)
	}
	body := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nExec=%s\nX-GNOME-Autostart-enabled=true\n", name, execLine)
	return os.WriteFile(p, []byte(body), 0o644)
}

func hasAutostart(id string) bool {
	_, err := os.Stat(autostartPath(id))
	return err == nil
}

// --- Dialogs (Portal FileChooser) ---

type dialogs struct{ b *Backend }

func (d dialogs) ShowOpenDialog(parent driver.Window, opts *driver.OpenDialogOptions, cb func([]string, error)) {
	pw, _ := parent.(*window)
	pw.exportForeignHandle(func(parentID string, unexport func()) {
		d.b.portal.ShowOpenDialog(parentID, opts, func(paths []string, err error) {
			if unexport != nil {
				unexport()
			}
			cb(paths, err)
		})
	})
}

func (d dialogs) ShowSaveDialog(parent driver.Window, opts *driver.SaveDialogOptions, cb func(string, error)) {
	pw, _ := parent.(*window)
	pw.exportForeignHandle(func(parentID string, unexport func()) {
		d.b.portal.ShowSaveDialog(parentID, opts, func(path string, err error) {
			if unexport != nil {
				unexport()
			}
			cb(path, err)
		})
	})
}

func (d dialogs) ShowMessageBox(parent driver.Window, opts *driver.MessageBoxOptions, cb func(driver.MessageBoxResult, error)) {
	d.b.showMessageBox(parent, opts, cb)
}

// --- Shell ---

type shell struct{ b *Backend }

func (s shell) OpenExternal(url string) error                   { return xdg.OpenExternal(s.b.bus, url) }
func (s shell) OpenPath(path string) error                      { return xdg.OpenPath(s.b.bus, path) }
func (s shell) ShowItemInFolder(path string)                    { xdg.ShowItemInFolder(s.b.bus, path, s.b.pendingToken) }
func (shell) TrashItem(path string) error                       { return xdg.TrashItem(path) }
func (shell) TrashItemResult(path string) (string, error)       { return xdg.TrashItemResult(path) }
func (shell) PreviewItem(string) error                          { return driver.ErrUnsupported }
func (shell) Beep()                                             {}
func (shell) FileIcon(path string, size int) ([]byte, error)    { return xdg.FileIcon(path, size) }
func (shell) TypeIcon(ext string, size int) ([]byte, error)     { return xdg.TypeIcon(ext, size) }
func (s shell) OpenApplication(path string) error               { return xdg.OpenApplication(path, s.b.pendingToken) }
func (shell) DefaultApp(url string) (driver.Application, error) { return xdg.DefaultApp(url) }

// --- Screen ---

type screen struct{ b *Backend }

func (s screen) Displays() []driver.Display {
	list := make([]*wlOutputInfo, 0, len(s.b.outputs))
	for _, o := range s.b.outputs {
		list = append(list, o)
	}
	// Deterministic order: origin (0,0) first, then left-to-right, top-to-bottom, nameID.
	slices.SortFunc(list, func(a, b *wlOutputInfo) int {
		ax, ay := a.x, a.y
		if a.hasLog {
			ax, ay = a.logX, a.logY
		}
		bx, by := b.x, b.y
		if b.hasLog {
			bx, by = b.logX, b.logY
		}
		aOrigin := ax == 0 && ay == 0
		bOrigin := bx == 0 && by == 0
		if aOrigin != bOrigin {
			if aOrigin {
				return -1
			}
			return 1
		}
		if ax != bx {
			return ax - bx
		}
		if ay != by {
			return ay - by
		}
		if a.nameID < b.nameID {
			return -1
		}
		if a.nameID > b.nameID {
			return 1
		}
		return 0
	})
	out := make([]driver.Display, 0, len(list))
	for i, o := range list {
		x, y, w, h := o.x, o.y, o.width, o.height
		if o.hasLog && o.logW > 0 && o.logH > 0 {
			x, y, w, h = o.logX, o.logY, o.logW, o.logH
		} else if o.scale > 1 {
			w /= int(o.scale)
			h /= int(o.scale)
		}
		sc := float64(max(o.scale, 1))
		if o.hasLog && o.logW > 0 && o.width > 0 {
			sc = float64(o.width) / float64(o.logW)
		}
		rect := driver.Rect{X: x, Y: y, Width: w, Height: h}
		out = append(out, driver.Display{
			ID:          int64(o.nameID),
			Label:       o.label,
			Bounds:      rect,
			WorkArea:    rect,
			ScaleFactor: sc,
			Primary:     i == 0,
		})
	}
	return out
}

func (s screen) CursorPoint() driver.Point {
	return driver.Point{X: int(s.b.pointerX), Y: int(s.b.pointerY)}
}

// --- Theme ---

type theme struct{ b *Backend }

func (t theme) IsDark() bool {
	switch t.b.themeSource {
	case "light":
		return false
	case "dark":
		return true
	}
	if scheme, ok := t.b.portal.ColorScheme(); ok && scheme != 0 {
		return scheme == 1
	}
	return false
}

func (t theme) SetSource(source string) {
	t.b.themeSource = source
	if t.b.h != nil {
		t.b.h.ThemeChanged()
	}
}

func (t theme) UIFont() string                      { return t.b.portal.UIFont() }
func (t theme) FontRendering() driver.FontRendering { return t.b.portal.FontRendering() }

func (t theme) Preferences() driver.Preferences {
	p := t.b.portal.Preferences()
	if t.b.seatCaps&wlSeatCapPointer != 0 {
		p.Pointer = driver.PointerFine
		p.AnyPointer = driver.PointerFine
	} else if t.b.seatCaps&wlSeatCapTouch != 0 {
		p.Pointer = driver.PointerCoarse
		p.AnyPointer = driver.PointerCoarse
		p.NoHover = true
		p.NoAnyHover = true
	}
	return p
}
