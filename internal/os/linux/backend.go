//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"cmp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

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
	connector string
	label     string
	x, y      int
	width     int
	height    int
	transform int32
	logX      int
	logY      int
	logW      int
	logH      int
	hasLog    bool
	scale     int32
	refreshHz float64
}

// Backend is the native Wayland + D-Bus/XDG driver.Backend for Linux.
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
	dataControlExt     bool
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
	touchPts             touchPoints
	pointerX             float64
	pointerY             float64
	pointerButtons       uint8
	swallowedButtons     uint8
	mods                 driver.Modifiers
	heldModSides         uint8
	lastEnterSerial      uint32
	lastButtonSerial     uint32
	lastPressSerial      uint32
	lastInputSerial      uint32
	axisFrame            pointerAxisFrame
	repeatDelay          time.Duration
	repeatRate           int
	repeatKey            uint32
	repeatActive         bool
	imePending           imePending
	imeComposing         bool
	textInputEnabled     bool
	imeInDone            bool
	imeSyncDeferred      bool
	hasChromeTouch       bool
	chromeTouchSlot      int32
	chromeTouchSurf      chromeSurface
	chromeTouchX         float64
	chromeTouchY         float64
	popupRepositionToken uint32
	pendingToken         string
	appHidden            bool
	activePopup          *popupMenu
	activeModal          *messageBox
	loopErr              error

	// Theme & launcher state.
	themeSource string
	badge       string
	progress    float64
	showingProg bool

	// D-Bus / XDG periphery.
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
	traySeq   int
	trays     []*xdg.Tray
}

var (
	_ driver.Backend              = (*Backend)(nil)
	_ driver.WindowButtonsBackend = (*Backend)(nil)
)

// New returns a new native Wayland backend.
func New() driver.Backend {
	return &Backend{
		windows:        map[uintptr]*window{},
		chromeSurfaces: map[uintptr]chromeSurface{},
		outputs:        map[uintptr]*wlOutputInfo{},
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
		if (ns == xdg.AppearanceSettingsNS || ns == xdg.GnomeInterfaceSettingsNS) && key == "color-scheme" {
			dark := true
			if scheme, ok := b.portal.ColorScheme(); ok && scheme == 2 {
				dark = false
			}
			for _, tr := range b.liveTrays() {
				tr.NotifyAppearanceChanged(dark)
			}
		}
		for _, w := range b.windows {
			if w.closed {
				continue
			}
			if w.controls != nil {
				if ns == xdg.GnomeWMSettingsNS && key == "button-layout" {
					w.controls.reloadLayout()
					if w.h != nil {
						w.h.TitleBarChanged()
					}
				} else {
					w.controls.render()
				}
			}
			if w.csdBar != nil {
				if ns == xdg.GnomeWMSettingsNS && key == "button-layout" {
					w.csdBar.reloadLayout()
				} else {
					w.csdBar.render()
				}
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

	// Bind Wayland registry globals via roundtrips: first binds globals,
	// second collects seat capabilities / output geometry and requests keyboard,
	// third (when a keyboard exists) receives the initial XKB keymap and repeat_info.
	b.reg = wl.create(disp, 1 /* WL_DISPLAY_GET_REGISTRY */, wl.ifaceRegistry)
	wl.listen(b.reg, b.handleRegistryEvent)
	for range 2 {
		if wl.displayRoundtrip(disp) < 0 {
			errCode := wl.displayGetError(disp)
			b.cleanup()
			return errWayland("initial wl_display_roundtrip failed (error " + strconv.Itoa(int(errCode)) + ")")
		}
	}
	if b.keyboard != 0 && wl.displayRoundtrip(disp) < 0 {
		errCode := wl.displayGetError(disp)
		b.cleanup()
		return errWayland("keyboard wl_display_roundtrip failed (error " + strconv.Itoa(int(errCode)) + ")")
	}

	if b.compositor == 0 || b.xdgWmBase == 0 {
		b.cleanup()
		return errWayland("compositor missing required wl_compositor or xdg_wm_base")
	}

	return nil
}

func (b *Backend) handleRegistryEvent(opcode uint32, args []uint64) {
	if opcode == 1 && len(args) >= 1 { // wl_registry.global_remove
		b.removeOutput(argU32(args[0]))
		return
	}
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
				wl.call(b.xdgWmBase, 3 /* pong */, a[0])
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
		if b.pointer != 0 && b.cursorShapeDev == 0 {
			b.cursorShapeDev = wl.create(b.cursorShapeMgr, 1 /* get_pointer */, wl.ifaceCursorShapeDevice, uint64(b.pointer))
		}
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
	case "ext_data_control_manager_v1":
		if b.dataControlMgr == 0 {
			b.dataControlMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceExtDataControlManager, 1)
			b.dataControlExt = true
			if b.seat != 0 && b.dataControlDev == 0 {
				b.initDataControl()
			}
		}
	case "zwlr_data_control_manager_v1":
		if b.dataControlMgr == 0 {
			b.dataControlMgr = wl.bindGlobal(b.reg, name, iface, wl.ifaceDataControlManager, min(ver, 2))
			b.dataControlExt = false
			if b.seat != 0 && b.dataControlDev == 0 {
				b.initDataControl()
			}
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
			case 0: // geometry(x, y, phys_w, phys_h, subpixel, make, model, transform)
				if len(a) >= 8 {
					info.x = int(argI32(a[0]))
					info.y = int(argI32(a[1]))
					if model := goString(argPtr(a[6])); model != "" && info.label == "" {
						info.label = model
					}
					info.transform = argI32(a[7])
				}
			case 1: // mode(flags, width, height, refresh)
				if len(a) >= 4 && argU32(a[0])&1 != 0 { // WL_OUTPUT_MODE_CURRENT
					info.width = int(argI32(a[1]))
					info.height = int(argI32(a[2]))
					info.refreshHz = float64(argI32(a[3])) / 1000.0
				}
			case 2: // done
				for _, w := range b.windows {
					if !w.closed && w.fractionalScale == 0 && w.outputs[out] {
						w.syncOutputScale()
					}
				}
				if b.h != nil {
					b.h.DisplaysChanged()
				}
			case 3: // scale(factor)
				if len(a) > 0 && argI32(a[0]) > 0 {
					info.scale = argI32(a[0])
				}
			case 4: // name
				if len(a) > 0 {
					if name := goString(argPtr(a[0])); name != "" {
						info.connector = name
						if info.label == "" {
							info.label = name
						}
					}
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

func (b *Backend) removeOutput(name uint32) {
	for proxy, info := range b.outputs {
		if info.nameID != name {
			continue
		}
		delete(b.outputs, proxy)
		for _, w := range b.windows {
			if w.outputs[proxy] {
				delete(w.outputs, proxy)
				if w.fractionalScale == 0 {
					w.syncOutputScale()
				}
			}
		}
		b.wl.marshalDestroy(info.xdgOutput, 0 /* destroy */)
		b.wl.releaseV3(proxy, 0 /* release */)
		if b.h != nil {
			b.h.DisplaysChanged()
		}
		return
	}
}

func (b *Backend) attachXdgOutput(info *wlOutputInfo) {
	if b.xdgOutputMgr == 0 || info == nil || info.xdgOutput != 0 {
		return
	}
	xo := b.wl.create(b.xdgOutputMgr, 1 /* get_xdg_output */, b.wl.ifaceXdgOutput, uint64(info.proxy))
	info.xdgOutput = xo
	b.wl.listen(xo, func(op uint32, a []uint64) {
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
		case 3: // name
			if len(a) > 0 {
				if name := goString(argPtr(a[0])); name != "" {
					if info.connector == "" {
						info.connector = name
					}
					if info.label == "" {
						info.label = name
					}
				}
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
	var due []*window
	for _, w := range b.windows {
		if !w.closed && w.frameRequested && w.frameImmediate {
			due = append(due, w)
		}
	}
	for _, w := range due {
		if !w.closed && w.frameRequested && w.frameImmediate {
			w.deliverFrame(false)
		}
	}
}

func (b *Backend) stepLoop() error {
	if b.loopErr != nil {
		return b.loopErr
	}
	if b.loop == nil || b.display == 0 {
		return nil
	}
	if err := b.loop.step(b.wl, b.display); err != nil {
		b.loopErr = err
		return err
	}
	return nil
}

func (b *Backend) grabSerial() uint32 {
	if b.lastPressSerial != 0 {
		return b.lastPressSerial
	}
	return b.lastInputSerial
}

func (b *Backend) Run() error {
	if b.h != nil {
		b.h.Ready()
	}
	for !b.loop.quit.Load() && b.loopErr == nil {
		if err := b.stepLoop(); err != nil {
			b.cleanup()
			return err
		}
	}
	err := b.loopErr
	b.cleanup()
	return err
}

func (b *Backend) Quit() {
	if b.loop != nil {
		b.loop.quit.Store(true)
		b.loop.wake()
	}
}

func (b *Backend) cleanup() {
	b.abortActivePopup()
	// Close child popups before their parent toplevel/layer surfaces so
	// compositors never raise xdg_wm_base::not_the_topmost_popup or
	// defunct_surfaces errors.
	var popups, others []*window
	for _, w := range b.windows {
		if w.xdgPopup != 0 {
			popups = append(popups, w)
		} else {
			others = append(others, w)
		}
	}
	for _, w := range popups {
		w.Close()
	}
	for _, w := range others {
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
	if b.portal != nil {
		b.portal.Close()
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
		// Unregister all remaining global/seat/output listeners from wlHandlers
		// before libwayland frees their proxies on disconnect.
		for proxy, info := range b.outputs {
			b.wl.unlisten(info.xdgOutput)
			b.wl.unlisten(proxy)
		}
		clear(b.outputs)
		for _, p := range []uintptr{
			b.reg, b.xdgWmBase, b.seat, b.pointer, b.keyboard, b.touch,
			b.textInput, b.dataDevice, b.dataControlDev,
		} {
			b.wl.unlisten(p)
		}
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
	_ = b.stepLoop()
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
func (b *Backend) pruneTraysLocked() {
	b.trays = slices.DeleteFunc(b.trays, func(tr *xdg.Tray) bool {
		return tr == nil || tr.Destroyed()
	})
}

func (b *Backend) liveTrays() []*xdg.Tray {
	b.traysMu.Lock()
	b.pruneTraysLocked()
	trays := append([]*xdg.Tray(nil), b.trays...)
	b.traysMu.Unlock()
	return trays
}

func (b *Backend) UpdateMenuItem(item *driver.MenuItem) {
	if item == nil {
		return
	}
	for _, tr := range b.liveTrays() {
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

// trayName builds a stable, collision-free StatusNotifierItem Id from the
// caller-supplied id, program name, and tray sequence number.
func (b *Backend) trayName(id, prog string, seq int) string {
	if prog == "" {
		prog = "etch"
	}
	base := prog + "-" + id
	if id == "" {
		base = prog + "-" + strconv.Itoa(seq)
	}
	used := func(name string) bool {
		for _, tr := range b.trays {
			if tr != nil && !tr.Destroyed() && tr.ID() == name {
				return true
			}
		}
		return false
	}
	if !used(base) {
		return base
	}
	for n := 2; ; n++ {
		cand := base + "-" + strconv.Itoa(n)
		if !used(cand) {
			return cand
		}
	}
}

func (b *Backend) NewTray(id string, h driver.TrayHandler) (driver.Tray, error) {
	b.traysMu.Lock()
	b.pruneTraysLocked()
	b.traySeq++
	name := b.trayName(id, b.appName, b.traySeq)
	b.traysMu.Unlock()

	tr, err := xdg.NewTray(b.bus, b.portal, name, h, func(itemID int) {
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
	err := b.notify.Show(n)
	if done != nil {
		done(err)
	}
}
func (b *Backend) RemoveNotification(id string) { b.notify.Remove(id) }
func (b *Backend) RemoveAllNotifications()      { b.notify.RemoveAll() }

// WindowButtons implements driver.WindowButtonsBackend.
func (b *Backend) WindowButtons() (leading, trailing []string) {
	if isTilingDesktop() {
		return nil, nil
	}
	start, end := b.portal.ButtonLayout()
	return parseButtonTokens(start, false), parseButtonTokens(end, false)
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
	b.wl.marshalStr(b.activation, 2 /* activate */, tok, uint64(w.surface))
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
	if state == "indeterminate" {
		value = 1
	} else {
		value = min(max(value, 0), 1)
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
	a.b.appHidden = true
	for _, w := range a.b.windows {
		if !w.closed && w.visible {
			w.appHid = true
			w.Hide()
		}
	}
}
func (a appController) Unhide() {
	a.b.appHidden = false
	for _, w := range a.b.windows {
		if !w.closed && w.appHid {
			w.appHid = false
			w.Show()
		}
	}
}
func (a appController) IsHidden() bool { return a.b.appHidden }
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
	return xdg.SetOpenAtLogin(open, id, name, arg)
}
func (appController) OpenAtLogin(id, name, arg string) bool { return xdg.OpenAtLogin(id) }
func (appController) OpenedAtLogin() bool                   { return false }
func (appController) Package() (driver.PackageInfo, bool)   { return driver.PackageInfo{}, false }
func (appController) AddRecentDocument(string) error        { return nil }
func (appController) ClearRecentDocuments() error           { return nil }
func (appController) SetJumpList(driver.JumpList) error     { return nil }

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

func (s shell) OpenExternal(url string) error {
	return xdg.OpenExternal(s.b.bus, url, s.b.pendingToken)
}
func (s shell) OpenPath(path string) error                      { return xdg.OpenPath(s.b.bus, path, s.b.pendingToken) }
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
		return cmp.Or(
			cmp.Compare(ax, bx),
			cmp.Compare(ay, by),
			cmp.Compare(a.nameID, b.nameID),
		)
	})
	out := make([]driver.Display, 0, len(list))
	for i, o := range list {
		rot := outputRotationDegrees(o.transform)
		physW, physH := o.width, o.height
		if rot == 90 || rot == 270 {
			physW, physH = physH, physW
		}
		x, y, w, h := o.x, o.y, physW, physH
		if o.hasLog && o.logW > 0 && o.logH > 0 {
			x, y, w, h = o.logX, o.logY, o.logW, o.logH
		} else if o.scale > 1 {
			w /= int(o.scale)
			h /= int(o.scale)
		}
		sc := float64(max(o.scale, 1))
		if o.hasLog && o.logW > 0 && physW > 0 {
			sc = float64(physW) / float64(o.logW)
		}
		rect := driver.Rect{X: x, Y: y, Width: w, Height: h}
		out = append(out, driver.Display{
			ID:          int64(o.nameID),
			Label:       o.label,
			Bounds:      rect,
			WorkArea:    rect,
			ScaleFactor: sc,
			Rotation:    rot,
			Internal:    isInternalConnector(o.connector),
			Primary:     i == 0,
		})
	}
	return out
}

func outputRotationDegrees(transform int32) int {
	switch transform {
	case 1, 5: // 90, flipped_90
		return 90
	case 2, 6: // 180, flipped_180
		return 180
	case 3, 7: // 270, flipped_270
		return 270
	default:
		return 0
	}
}

func isInternalConnector(name string) bool {
	upper := strings.ToUpper(name)
	return strings.HasPrefix(upper, "EDP") || strings.HasPrefix(upper, "LVDS") || strings.HasPrefix(upper, "DSI")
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
	for _, w := range t.b.windows {
		if !w.closed {
			w.renderChrome()
		}
	}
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
