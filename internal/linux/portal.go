//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"fmt"
	"strconv"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/ekesti/etch/internal/platform"
)

// The XDG desktop portal offers what the desktop decides on: settings,
// inhibiting sleep, global shortcuts, file choosers. Methods that may
// involve the user return a request object at once and answer later with
// its Response signal, which cbPortalSignal routes by the object's path.

const (
	portalName = "org.freedesktop.portal.Desktop"
	portalPath = "/org/freedesktop/portal/desktop"
)

var (
	cbPortalSignal   ptr
	portalRegistered bool
	portalListening  bool
	portalRequests   = map[string]func(code uint32, results ptr){}
	portalTokens     int
	vardictType      ptr

	cbWaylandExported      ptr
	cbWaylandExportDestroy ptr
	waylandExportNext      ptr
	waylandExports         = map[ptr]func(handle string){}
)

func finishWaylandExport(id ptr, handle string) {
	if fn := waylandExports[id]; fn != nil {
		delete(waylandExports, id)
		fn(handle)
	}
}

// portalSignal handles the signals of the portal the backend subscribes
// to.
func portalSignal(conn, sender, path, iface, signal, params, data ptr) {
	switch goStr(signal) {
	case "Response":
		done := portalRequests[goStr(path)]
		if done == nil {
			return
		}
		delete(portalRequests, goStr(path))
		code := gVariantGetChildValue(params, 0)
		results := gVariantGetChildValue(params, 1)
		done(gVariantGetUint32(code), results)
		gVariantUnref(code)
		gVariantUnref(results)
	case "Activated":
		theBackend.shortcutActivated(params)
	case "ShortcutsChanged":
		if changed := theBackend.portal.changed; changed != nil {
			changed(params)
		}
	case "SettingChanged":
		// A preference, or the color scheme, changed.
		ns := gVariantGetChildValue(params, 0)
		name := goStr(gVariantGetString(ns, nil))
		gVariantUnref(ns)
		k := gVariantGetChildValue(params, 1)
		key := goStr(gVariantGetString(k, nil))
		gVariantUnref(k)
		if name != appearanceSettings && name != gnomeInterfaceSettings {
			return
		}
		if name == appearanceSettings && key == "color-scheme" && traysAppearanceChanged != nil {
			// The panels follow the desktop's scheme, whatever the app's.
			traysAppearanceChanged()
		}
		// GTK tells ThemeChanged itself when its setting changes.
		if name == appearanceSettings && key == "color-scheme" && followsSystem() && followSystemScheme(gtkSettingsGetDefault()) {
			return
		}
		theBackend.h.ThemeChanged()
	}
}

// The namespaces of the settings portal that preferences come from.
const (
	appearanceSettings     = "org.freedesktop.appearance"
	gnomeInterfaceSettings = "org.gnome.desktop.interface"
)

// watchPortalSettings follows the changes of the settings the desktop
// portal gives.
func watchPortalSettings() {
	if conn, err := bus(); err == nil {
		gDBusConnectionSignalSubscribe(conn, cs(portalName), cs("org.freedesktop.portal.Settings"), cs("SettingChanged"), cs(portalPath), nil, 0, cbPortalSignal, 0, 0)
	}
}

// portalSettings reads the settings of namespaces from the desktop portal,
// as a{sa{sv}}, which the caller unrefs.
func portalSettings(namespaces ...string) (ptr, bool) {
	names := make([]ptr, len(namespaces))
	for i, n := range namespaces {
		names[i] = gVariantNewString(cs(n))
	}
	typ := gVariantTypeNew(cs("s"))
	arr := gVariantNewArray(typ, unsafe.Pointer(&names[0]), uintptr(len(names)))
	gVariantTypeFree(typ) // the array has its own
	res, err := portalCall(portalPath, "org.freedesktop.portal.Settings", "ReadAll", tuple(arr), "(a{sa{sv}})")
	if err != nil {
		return 0, false
	}
	all := gVariantGetChildValue(res, 0)
	gVariantUnref(res)
	return all, true
}

// portalSetting returns the value of key in namespace of the settings
// portalSettings read, if it is of type typ, which the caller unrefs.
func portalSetting(all ptr, namespace, key, typ string) ptr {
	dict := gVariantTypeNew(cs("a{sv}"))
	ns := gVariantLookupValue(all, cs(namespace), dict)
	gVariantTypeFree(dict)
	if ns == 0 {
		return 0
	}
	defer gVariantUnref(ns)
	v := gVariantLookupValue(ns, cs(key), 0)
	if v == 0 {
		return 0
	}
	if goStr(gVariantGetTypeString(v)) != typ {
		gVariantUnref(v)
		return 0
	}
	return v
}

// portalCall calls a method of the portal, after registering the app with
// it, which must come first.
func portalCall(path, iface, method string, params ptr, replyType string) (ptr, error) {
	registerWithPortal()
	return dbusCall(portalName, path, iface, method, params, replyType)
}

// registerWithPortal tells the portal the app's ID, the name of its
// desktop entry: portals know it only for sandboxed apps and apps the
// desktop launched, and global shortcuts need it. The portal accepts it
// before any other call, when the desktop entry is installed.
func registerWithPortal() {
	if portalRegistered {
		return
	}
	portalRegistered = true
	id := strings.TrimSuffix(desktopEntryID(), ".desktop")
	params := tuple(gVariantNewString(cs(id)), vardict())
	if res, err := dbusCall(portalName, portalPath, "org.freedesktop.host.portal.Registry", "Register", params, ""); err == nil {
		gVariantUnref(res)
	}
}

// portalRequest calls a portal method whose last argument is a vardict of
// options, and which answers with a Response signal: done then gets the
// response code, 0 when the request succeeded, and the results, which it
// must not keep. It returns the request object path so the caller can
// close the request early.
func portalRequest(iface, method string, args []ptr, options []ptr, done func(code uint32, results ptr)) (string, error) {
	conn, err := bus()
	if err != nil {
		return "", err
	}
	if !portalListening {
		portalListening = true
		gDBusConnectionSignalSubscribe(conn, cs(portalName), cs("org.freedesktop.portal.Request"), cs("Response"), nil, nil, 0, cbPortalSignal, 0, 0)
	}
	portalTokens++
	token := "etch" + strconv.Itoa(portalTokens)
	sender := strings.ReplaceAll(strings.TrimPrefix(goStr(gDBusConnectionGetUniqueName(conn)), ":"), ".", "_")
	path := portalPath + "/request/" + sender + "/" + token
	portalRequests[path] = done
	options = append(options, vardictEntry("handle_token", gVariantNewString(cs(token))))
	res, err := portalCall(portalPath, iface, method, tuple(append(args, vardict(options...))...), "(o)")
	if err != nil {
		delete(portalRequests, path)
		return "", err
	}
	handle := gVariantGetChildValue(res, 0)
	p := goStr(gVariantGetString(handle, nil))
	if p != path {
		delete(portalRequests, path) // portals before 0.9 pick the path
		portalRequests[p] = done
	}
	gVariantUnref(handle)
	gVariantUnref(res)
	return p, nil
}

// portalCloseRequest cancels an open portal request, closing any dialog it
// shows, and drops its Response handler.
func portalCloseRequest(handle string) {
	if handle == "" {
		return
	}
	delete(portalRequests, handle)
	if res, err := portalCall(handle, "org.freedesktop.portal.Request", "Close", 0, ""); err == nil {
		gVariantUnref(res)
	}
}

// exportPortalParent resolves a portal parent_window identifier for pw:
// "x11:<hex-xid>" on X11/XWayland, or "wayland:<handle>" via xdg-foreign
// on Wayland. When unexport is non-nil, the caller invokes it once the
// portal dialog finishes.
func (b *Backend) exportPortalParent(pw platform.Window, ready func(parentID string, unexport func())) {
	w, ok := pw.(*window)
	if !ok || w == nil || w.closed || !gtkWidgetGetVisible(w.win) {
		ready("", nil)
		return
	}
	gw := gtkWidgetGetWindow(w.win)
	if gw == 0 {
		ready("", nil)
		return
	}
	if b.x11ID != nil {
		if xid := b.x11ID(gw); xid != 0 {
			ready(fmt.Sprintf("x11:%x", xid), nil)
			return
		}
		ready("", nil)
		return
	}
	if b.waylandExportHandle == nil || b.waylandUnexportHandle == nil || !gtkWidgetGetMapped(w.win) {
		ready("", nil)
		return
	}
	if cbWaylandExported == 0 {
		cbWaylandExported = purego.NewCallback(func(gw, handle, id ptr) { finishWaylandExport(id, goStr(handle)) })
		cbWaylandExportDestroy = purego.NewCallback(func(id ptr) { finishWaylandExport(id, "") })
	}
	waylandExportNext++
	id := waylandExportNext
	unexport := func() {
		if !w.closed && gtkWidgetGetMapped(w.win) && gtkWidgetGetWindow(w.win) == gw {
			b.waylandUnexportHandle(gw)
		}
	}
	waylandExports[id] = func(handle string) {
		if handle == "" {
			ready("", nil)
			return
		}
		ready("wayland:"+handle, unexport)
	}
	if !b.waylandExportHandle(gw, cbWaylandExported, id, cbWaylandExportDestroy) && waylandExports[id] != nil {
		delete(waylandExports, id)
		ready("", nil)
	}
}

// portalVersion returns the version of a portal interface, 0 when the
// desktop does not offer it.
func portalVersion(iface string) uint32 {
	res, err := portalCall(portalPath, "org.freedesktop.DBus.Properties", "Get",
		tuple(gVariantNewString(cs(iface)), gVariantNewString(cs("version"))), "(v)")
	if err != nil {
		return 0
	}
	defer gVariantUnref(res)
	v := gVariantGetChildValue(res, 0)
	inner := gVariantGetVariant(v)
	gVariantUnref(v)
	defer gVariantUnref(inner)
	if goStr(gVariantGetTypeString(inner)) != "u" {
		return 0
	}
	return gVariantGetUint32(inner)
}

// vardict builds an a{sv} from entries made by vardictEntry.
func vardict(entries ...ptr) ptr {
	if len(entries) == 0 {
		if vardictType == 0 {
			vardictType = gVariantTypeNew(cs("{sv}"))
		}
		return gVariantNewArray(vardictType, nil, 0)
	}
	return gVariantNewArray(0, unsafe.Pointer(&entries[0]), uintptr(len(entries)))
}

func vardictEntry(key string, v ptr) ptr {
	return gVariantNewDictEntry(gVariantNewString(cs(key)), gVariantNewVariant(v))
}

// vardictString returns the string (or object path) under key in an
// a{sv}, "" when there is none.
func vardictString(dict ptr, key string) string {
	v := gVariantLookupValue(dict, cs(key), 0)
	if v == 0 {
		return ""
	}
	defer gVariantUnref(v)
	if t := goStr(gVariantGetTypeString(v)); t != "s" && t != "o" {
		return ""
	}
	return goStr(gVariantGetString(v, nil))
}
