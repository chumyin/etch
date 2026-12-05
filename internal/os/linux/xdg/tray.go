//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
	xdraw "golang.org/x/image/draw"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	sniWatcherDest  = "org.kde.StatusNotifierWatcher"
	sniWatcherPath  = dbus.ObjectPath("/StatusNotifierWatcher")
	sniWatcherIface = "org.kde.StatusNotifierWatcher"

	sniObjectPath = dbus.ObjectPath("/StatusNotifierItem")
	sniIface      = "org.kde.StatusNotifierItem"

	dbusMenuObjectPath = dbus.ObjectPath("/MenuBar")
	dbusMenuIface      = "com.canonical.dbusmenu"
)

var nextTraySeq atomic.Int64

type sniPixmap struct {
	Width  int32
	Height int32
	Pixels []byte
}

type sniToolTip struct {
	IconName    string
	IconPixmap  []sniPixmap
	Title       string
	Description string
}

type dbusMenuLayout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type dbusMenuGroupProp struct {
	ID    int32
	Props map[string]dbus.Variant
}

type dbusMenuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

func encodeSNIPixmap(pngData []byte, template, darkPanel bool) (sniPixmap, error) {
	if len(pngData) == 0 {
		return sniPixmap{}, fmt.Errorf("etch: empty tray icon")
	}
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return sniPixmap{}, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return sniPixmap{}, fmt.Errorf("etch: invalid tray icon dimensions")
	}
	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.Copy(rgba, image.Point{}, img, b, xdraw.Src, nil)

	pix := make([]byte, w*h*4)
	for y := range h {
		row := rgba.Pix[y*rgba.Stride:]
		for x := range w {
			si := x * 4
			di := (y*w + x) * 4
			r, g, bl, a := row[si], row[si+1], row[si+2], row[si+3]
			if template && darkPanel {
				r, g, bl = 255, 255, 255
			}
			// Network byte order ARGB32: [A, R, G, B].
			pix[di] = a
			pix[di+1] = r
			pix[di+2] = g
			pix[di+3] = bl
		}
	}
	return sniPixmap{Width: int32(w), Height: int32(h), Pixels: pix}, nil
}

// Tray implements driver.Tray over org.kde.StatusNotifierItem and
// com.canonical.dbusmenu.
type Tray struct {
	bus         *Bus
	portal      *Portal
	handler     driver.TrayHandler
	onMenuClick func(id int)
	dispatch    func(func())

	mu          sync.Mutex
	conn        *dbus.Conn
	serviceName string
	unsubWatch  func()
	destroyed   bool

	id          string
	title       string
	tooltip     string
	iconPNG     []byte
	template    bool
	pixmaps     []sniPixmap
	activatable bool
	dark        bool

	hasMenu        bool
	menuRev        uint32
	menuRTL        bool
	menuNodes      map[int32]*trayMenuNode
	menuItemToDBus map[int]int32
	menuNext       int32
}

type trayMenuNode struct {
	dbusID   int32
	itemID   int
	props    map[string]dbus.Variant
	children []int32
}

var _ driver.Tray = (*Tray)(nil)

// NewTray creates and registers a StatusNotifierItem tray icon. If id is empty,
// a stable default identifier is generated from bus.AppName() and a sequence number.
func NewTray(
	bus *Bus,
	portal *Portal,
	id string,
	handler driver.TrayHandler,
	onMenuClick func(id int),
	dispatch func(func()),
) (*Tray, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("etch: tray requires a D-Bus session: %w", err)
	}

	seq := nextTraySeq.Add(1)
	if id == "" {
		id = fmt.Sprintf("%s-%d", bus.AppName(), seq)
	}
	svcName := fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), seq)
	reply, err := conn.RequestName(svcName, dbus.NameFlagDoNotQueue)
	if err != nil || (reply != dbus.RequestNameReplyPrimaryOwner && reply != dbus.RequestNameReplyAlreadyOwner) {
		// Fall back to unique bus name if well-known name acquisition failed.
		if names := conn.Names(); len(names) > 0 {
			svcName = names[0]
		}
	}

	dark := true
	if portal != nil {
		if scheme, ok := portal.ColorScheme(); ok && scheme == 2 {
			dark = false
		}
	}

	t := &Tray{
		bus:         bus,
		portal:      portal,
		handler:     handler,
		onMenuClick: onMenuClick,
		dispatch:    dispatch,
		conn:        conn,
		serviceName: svcName,
		id:          id,
		dark:        dark,
		menuRev:     1,
	}
	t.rebuildMenuLocked(nil)

	if err := t.exportObjects(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	t.registerWithWatcher()

	// Re-register automatically whenever the panel / StatusNotifierWatcher restarts.
	t.unsubWatch, _ = bus.subscribeSession(signalFilter{
		Path:   "/org/freedesktop/DBus",
		Iface:  "org.freedesktop.DBus",
		Member: "NameOwnerChanged",
		Arg0:   sniWatcherDest,
	}, func(sig *dbus.Signal) {
		if len(sig.Body) < 3 {
			return
		}
		if newOwner, ok := sig.Body[2].(string); ok && newOwner != "" {
			go t.registerWithWatcher()
		}
	})

	return t, nil
}

// NotifyAppearanceChanged refreshes the tray's dark/light panel state (called
// when the Settings portal color-scheme changes).
func (t *Tray) NotifyAppearanceChanged(dark bool) {
	t.mu.Lock()
	if t.destroyed || t.dark == dark {
		t.mu.Unlock()
		return
	}
	t.dark = dark
	reencode := t.template && len(t.iconPNG) > 0
	pngCopy := append([]byte(nil), t.iconPNG...)
	t.mu.Unlock()

	if reencode {
		_ = t.SetImage(pngCopy, true)
	}
	if t.handler != nil {
		t.runMain(t.handler.AppearanceChanged)
	}
}

func (t *Tray) runMain(fn func()) {
	if fn == nil {
		return
	}
	if t.dispatch != nil {
		t.dispatch(fn)
	} else {
		fn()
	}
}

func (t *Tray) registerWithWatcher() {
	t.mu.Lock()
	if t.destroyed || t.conn == nil {
		t.mu.Unlock()
		return
	}
	conn := t.conn
	arg := t.serviceName
	if strings.HasPrefix(arg, ":") {
		arg = string(sniObjectPath)
	}
	t.mu.Unlock()

	_ = conn.Object(sniWatcherDest, sniWatcherPath).Call(
		sniWatcherIface+".RegisterStatusNotifierItem", 0, arg,
	).Err
}

func (t *Tray) exportObjects() error {
	if err := t.conn.ExportMethodTable(map[string]any{
		"Activate":          t.sniActivate,
		"SecondaryActivate": t.sniSecondaryActivate,
		"ContextMenu":       t.sniContextMenu,
		"Scroll":            t.sniScroll,
	}, sniObjectPath, sniIface); err != nil {
		return err
	}

	if err := t.conn.ExportMethodTable(map[string]any{
		"Get":    t.sniPropGet,
		"GetAll": t.sniPropGetAll,
		"Set":    t.propSetNoop,
	}, sniObjectPath, "org.freedesktop.DBus.Properties"); err != nil {
		return err
	}

	if err := t.conn.ExportMethodTable(map[string]any{
		"Introspect": func() (string, *dbus.Error) { return sniIntrospectXML, nil },
	}, sniObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	if err := t.conn.ExportMethodTable(map[string]any{
		"GetLayout":          t.menuGetLayout,
		"GetGroupProperties": t.menuGetGroupProperties,
		"GetProperty":        t.menuGetProperty,
		"Event":              t.menuEvent,
		"EventGroup":         t.menuEventGroup,
		"AboutToShow":        t.menuAboutToShow,
		"AboutToShowGroup":   t.menuAboutToShowGroup,
	}, dbusMenuObjectPath, dbusMenuIface); err != nil {
		return err
	}

	if err := t.conn.ExportMethodTable(map[string]any{
		"Get":    t.menuPropGet,
		"GetAll": t.menuPropGetAll,
		"Set":    t.propSetNoop,
	}, dbusMenuObjectPath, "org.freedesktop.DBus.Properties"); err != nil {
		return err
	}

	if err := t.conn.ExportMethodTable(map[string]any{
		"Introspect": func() (string, *dbus.Error) { return dbusMenuIntrospectXML, nil },
	}, dbusMenuObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	return nil
}

// --- driver.Tray implementation ---

// ID returns the tray's exported StatusNotifierItem Id.
func (t *Tray) ID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.id
}

func (t *Tray) SetID(id string) {
	if id == "" {
		return
	}
	t.mu.Lock()
	t.id = id
	t.mu.Unlock()
}

func (t *Tray) Dark() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dark
}

// Destroyed reports whether Destroy has been called on the tray.
func (t *Tray) Destroyed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.destroyed
}

func (t *Tray) SetImage(pngData []byte, template bool) error {
	t.mu.Lock()
	dark := t.dark
	t.mu.Unlock()

	pm, err := encodeSNIPixmap(pngData, template, dark)
	if err != nil {
		return err
	}
	t.mu.Lock()
	if t.destroyed {
		t.mu.Unlock()
		return nil
	}
	t.iconPNG = append([]byte(nil), pngData...)
	t.template = template
	t.pixmaps = []sniPixmap{pm}
	conn := t.conn
	t.mu.Unlock()

	if conn != nil {
		_ = conn.Emit(sniObjectPath, sniIface+".NewIcon")
	}
	return nil
}

func (t *Tray) SetTitle(title string) {
	t.mu.Lock()
	if t.destroyed {
		t.mu.Unlock()
		return
	}
	t.title = title
	noTip := t.tooltip == ""
	conn := t.conn
	t.mu.Unlock()

	if conn != nil {
		_ = conn.Emit(sniObjectPath, sniIface+".NewTitle")
		if noTip {
			_ = conn.Emit(sniObjectPath, sniIface+".NewToolTip")
		}
	}
}

func (*Tray) SetTitleMonospaced(bool) {}

func (t *Tray) SetToolTip(tip string) {
	t.mu.Lock()
	if t.destroyed {
		t.mu.Unlock()
		return
	}
	t.tooltip = tip
	conn := t.conn
	t.mu.Unlock()

	if conn != nil {
		_ = conn.Emit(sniObjectPath, sniIface+".NewToolTip")
	}
}

func (t *Tray) SetMenu(m *driver.Menu) {
	t.mu.Lock()
	if t.destroyed {
		t.mu.Unlock()
		return
	}
	prevHasMenu := t.hasMenu
	t.menuRev++
	rev := t.menuRev
	t.rebuildMenuLocked(m)
	hasMenu := t.hasMenu
	activatable := t.activatable
	conn := t.conn
	t.mu.Unlock()

	if conn != nil {
		_ = conn.Emit(dbusMenuObjectPath, dbusMenuIface+".LayoutUpdated", rev, int32(0))
		if hasMenu != prevHasMenu {
			menuPath := dbus.ObjectPath("/NO_DBUSMENU")
			if hasMenu {
				menuPath = dbusMenuObjectPath
			}
			_ = conn.Emit(sniObjectPath, "org.freedesktop.DBus.Properties.PropertiesChanged",
				sniIface,
				map[string]dbus.Variant{
					"Menu":       dbus.MakeVariant(menuPath),
					"ItemIsMenu": dbus.MakeVariant(!activatable && hasMenu),
				},
				[]string{},
			)
			_ = conn.Emit(sniObjectPath, sniIface+".NewTitle")
		}
	}
}

func (t *Tray) PopUpMenu(m *driver.Menu) {
	// StatusNotifierItem hosts open the exported DBusMenu on click; updating
	// the exported menu ensures the host sees the requested menu tree.
	t.SetMenu(m)
}

// UpdateItem updates any exported DBusMenu node matching item.ID in place and
// emits ItemsPropertiesUpdated so panels refresh live without rebuilding the
// entire menu.
func (t *Tray) UpdateItem(item *driver.MenuItem) {
	if item == nil || item.ID == 0 {
		return
	}
	t.mu.Lock()
	if t.destroyed {
		t.mu.Unlock()
		return
	}
	type removedProp struct {
		ID    int32
		Names []string
	}
	var updated []dbusMenuGroupProp
	var removed []removedProp
	for _, node := range t.menuNodes {
		if node.dbusID == 0 || node.itemID != item.ID {
			continue
		}
		var rem []string
		node.props["visible"] = dbus.MakeVariant(item.Visible)
		node.props["enabled"] = dbus.MakeVariant(item.Enabled)
		if item.Type != driver.MenuItemSeparator {
			node.props["label"] = dbus.MakeVariant(escapeDBusMenuLabel(item.Label))
			if item.Type == driver.MenuItemCheckbox || item.Type == driver.MenuItemRadio {
				node.props["toggle-state"] = dbus.MakeVariant(boolToToggleState(item.Checked))
			}
			if item.Icon != nil && len(item.Icon.PNG) > 0 {
				node.props["icon-data"] = dbus.MakeVariant(item.Icon.PNG)
			} else if _, had := node.props["icon-data"]; had {
				delete(node.props, "icon-data")
				rem = append(rem, "icon-data")
			}
			if parts := formatDBusMenuShortcut(item.Accelerator); len(parts) > 0 {
				node.props["shortcut"] = dbus.MakeVariant([][]string{parts})
			} else if _, had := node.props["shortcut"]; had {
				delete(node.props, "shortcut")
				rem = append(rem, "shortcut")
			}
		}
		updated = append(updated, dbusMenuGroupProp{
			ID:    node.dbusID,
			Props: filterMenuProps(node.props, nil),
		})
		if len(rem) > 0 {
			removed = append(removed, removedProp{ID: node.dbusID, Names: rem})
		}
	}
	conn := t.conn
	if len(updated) > 0 {
		t.menuRev++
	}
	t.mu.Unlock()

	if conn != nil && len(updated) > 0 {
		if removed == nil {
			removed = []removedProp{}
		}
		_ = conn.Emit(dbusMenuObjectPath, dbusMenuIface+".ItemsPropertiesUpdated", updated, removed)
	}
}

func (t *Tray) SetActivatable(on bool) {
	t.mu.Lock()
	if t.destroyed || t.activatable == on {
		t.mu.Unlock()
		return
	}
	t.activatable = on
	hasMenu := t.hasMenu
	conn := t.conn
	t.mu.Unlock()

	if conn != nil {
		_ = conn.Emit(sniObjectPath, "org.freedesktop.DBus.Properties.PropertiesChanged",
			sniIface,
			map[string]dbus.Variant{"ItemIsMenu": dbus.MakeVariant(!on && hasMenu)},
			[]string{},
		)
		// Plasma refreshes cached SNI properties when NewTitle is emitted.
		_ = conn.Emit(sniObjectPath, sniIface+".NewTitle")
	}
}

func (*Tray) Bounds() driver.Rect { return driver.Rect{} }

func (t *Tray) Destroy() {
	t.mu.Lock()
	if t.destroyed {
		t.mu.Unlock()
		return
	}
	t.destroyed = true
	conn := t.conn
	unsub := t.unsubWatch
	t.conn = nil
	t.unsubWatch = nil
	t.mu.Unlock()

	if unsub != nil {
		unsub()
	}
	if conn != nil {
		_ = conn.Close()
	}
}

// --- SNI D-Bus callbacks ---

func (t *Tray) sniActivate(x, y int32) *dbus.Error {
	if t.handler != nil {
		t.runMain(t.handler.Clicked)
	}
	return nil
}

func (t *Tray) sniSecondaryActivate(x, y int32) *dbus.Error {
	// SecondaryActivate is middle-click in SNI; do not conflate with RightClicked.
	return nil
}

func (t *Tray) sniContextMenu(x, y int32) *dbus.Error {
	if t.handler != nil {
		t.runMain(t.handler.RightClicked)
	}
	return nil
}

func (t *Tray) sniScroll(delta int32, orientation string) *dbus.Error {
	return nil
}

func (t *Tray) sniPropsLocked() map[string]dbus.Variant {
	pix := t.pixmaps
	if pix == nil {
		pix = []sniPixmap{}
	}
	emptyPix := []sniPixmap{}
	tipTitle := t.tooltip
	if tipTitle == "" {
		tipTitle = t.title
	}
	return map[string]dbus.Variant{
		"Category":            dbus.MakeVariant("ApplicationStatus"),
		"Id":                  dbus.MakeVariant(t.id),
		"Title":               dbus.MakeVariant(t.title),
		"Status":              dbus.MakeVariant("Active"),
		"WindowId":            dbus.MakeVariant(int32(0)),
		"IconName":            dbus.MakeVariant(""),
		"IconPixmap":          dbus.MakeVariant(pix),
		"OverlayIconName":     dbus.MakeVariant(""),
		"OverlayIconPixmap":   dbus.MakeVariant(emptyPix),
		"AttentionIconName":   dbus.MakeVariant(""),
		"AttentionIconPixmap": dbus.MakeVariant(emptyPix),
		"AttentionMovieName":  dbus.MakeVariant(""),
		"ToolTip":             dbus.MakeVariant(sniToolTip{IconPixmap: emptyPix, Title: tipTitle}),
		"ItemIsMenu":          dbus.MakeVariant(!t.activatable && t.hasMenu),
		"Menu":                dbus.MakeVariant(t.menuObjectPathLocked()),
	}
}

func (t *Tray) sniPropGet(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != "" && iface != sniIface {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown interface %q", iface))
	}
	t.mu.Lock()
	props := t.sniPropsLocked()
	t.mu.Unlock()
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property %q", prop))
	}
	return v, nil
}

func (t *Tray) sniPropGetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != "" && iface != sniIface {
		return map[string]dbus.Variant{}, nil
	}
	t.mu.Lock()
	props := t.sniPropsLocked()
	t.mu.Unlock()
	return props, nil
}

func (*Tray) propSetNoop(iface, prop string, val dbus.Variant) *dbus.Error {
	return dbus.MakeFailedError(fmt.Errorf("property %s.%s is read-only", iface, prop))
}

// --- com.canonical.dbusmenu implementation ---

func (t *Tray) menuObjectPathLocked() dbus.ObjectPath {
	if t.hasMenu {
		return dbusMenuObjectPath
	}
	return dbus.ObjectPath("/NO_DBUSMENU")
}

func (t *Tray) rebuildMenuLocked(m *driver.Menu) {
	prevByItem := t.menuItemToDBus
	t.menuNodes = map[int32]*trayMenuNode{}
	t.menuItemToDBus = map[int]int32{}
	t.menuRTL = m != nil && m.RightToLeft
	t.hasMenu = m != nil && len(m.Items) > 0

	root := &trayMenuNode{
		dbusID: 0,
		props: map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		},
	}
	t.menuNodes[0] = root
	if m == nil {
		return
	}
	used := map[int32]bool{}
	root.children = t.buildMenuChildrenLocked(m.Items, prevByItem, used)
}

func (t *Tray) buildMenuChildrenLocked(items []*driver.MenuItem, prevByItem map[int]int32, used map[int32]bool) []int32 {
	var ids []int32
	for _, it := range items {
		if it == nil {
			continue
		}
		var id int32
		if it.ID != 0 && prevByItem != nil {
			if prevID, ok := prevByItem[it.ID]; ok && prevID > 0 && !used[prevID] {
				id = prevID
			}
		}
		if id == 0 {
			t.menuNext++
			id = t.menuNext
		}
		used[id] = true
		if it.ID != 0 {
			if _, exists := t.menuItemToDBus[it.ID]; !exists {
				t.menuItemToDBus[it.ID] = id
			}
		}
		props := map[string]dbus.Variant{
			"visible": dbus.MakeVariant(it.Visible),
			"enabled": dbus.MakeVariant(it.Enabled),
		}
		switch it.Type {
		case driver.MenuItemSeparator:
			props["type"] = dbus.MakeVariant("separator")
		default:
			props["type"] = dbus.MakeVariant("standard")
			props["label"] = dbus.MakeVariant(escapeDBusMenuLabel(it.Label))
			switch it.Type {
			case driver.MenuItemCheckbox:
				props["toggle-type"] = dbus.MakeVariant("checkmark")
				props["toggle-state"] = dbus.MakeVariant(boolToToggleState(it.Checked))
			case driver.MenuItemRadio:
				props["toggle-type"] = dbus.MakeVariant("radio")
				props["toggle-state"] = dbus.MakeVariant(boolToToggleState(it.Checked))
			}
			if it.Icon != nil && len(it.Icon.PNG) > 0 {
				props["icon-data"] = dbus.MakeVariant(it.Icon.PNG)
			}
			if it.Accelerator != "" {
				if parts := formatDBusMenuShortcut(it.Accelerator); len(parts) > 0 {
					props["shortcut"] = dbus.MakeVariant([][]string{parts})
				}
			}
		}

		node := &trayMenuNode{
			dbusID: id,
			itemID: it.ID,
			props:  props,
		}
		if it.Submenu != nil && len(it.Submenu.Items) > 0 {
			props["children-display"] = dbus.MakeVariant("submenu")
			node.children = t.buildMenuChildrenLocked(it.Submenu.Items, prevByItem, used)
		}
		t.menuNodes[id] = node
		ids = append(ids, id)
	}
	return ids
}

func escapeDBusMenuLabel(s string) string {
	return strings.ReplaceAll(s, "_", "__")
}

func boolToToggleState(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func formatDBusMenuShortcut(acc string) []string {
	var parts []string
	for _, tok := range strings.Split(acc, "+") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "cmdorctrl", "commandorcontrol", "ctrl", "control":
			parts = append(parts, "Control")
		case "shift":
			parts = append(parts, "Shift")
		case "alt", "option":
			parts = append(parts, "Alt")
		case "super", "meta", "cmd", "command":
			parts = append(parts, "Super")
		default:
			parts = append(parts, tok)
		}
	}
	return parts
}

func filterMenuProps(props map[string]dbus.Variant, names []string) map[string]dbus.Variant {
	if len(names) == 0 {
		out := make(map[string]dbus.Variant, len(props))
		for k, v := range props {
			out[k] = v
		}
		return out
	}
	out := make(map[string]dbus.Variant, len(names))
	for _, n := range names {
		if v, ok := props[n]; ok {
			out[n] = v
		}
	}
	return out
}

func (t *Tray) buildLayoutLocked(id, depth int32, propertyNames []string) (dbusMenuLayout, bool) {
	node, ok := t.menuNodes[id]
	if !ok {
		return dbusMenuLayout{}, false
	}
	layout := dbusMenuLayout{
		ID:       node.dbusID,
		Props:    filterMenuProps(node.props, propertyNames),
		Children: []dbus.Variant{},
	}
	if depth != 0 {
		nextDepth := depth
		if depth > 0 {
			nextDepth = depth - 1
		}
		for _, cid := range node.children {
			if child, ok := t.buildLayoutLocked(cid, nextDepth, propertyNames); ok {
				layout.Children = append(layout.Children, dbus.MakeVariant(child))
			}
		}
	}
	return layout, true
}

func (t *Tray) menuGetLayout(parentID, recursionDepth int32, propertyNames []string) (uint32, dbusMenuLayout, *dbus.Error) {
	t.mu.Lock()
	rev := t.menuRev
	layout, ok := t.buildLayoutLocked(parentID, recursionDepth, propertyNames)
	t.mu.Unlock()
	if !ok {
		return rev, dbusMenuLayout{ID: parentID, Props: map[string]dbus.Variant{}, Children: []dbus.Variant{}}, nil
	}
	return rev, layout, nil
}

func (t *Tray) menuGetGroupProperties(ids []int32, propertyNames []string) ([]dbusMenuGroupProp, *dbus.Error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]dbusMenuGroupProp, 0, len(ids))
	for _, id := range ids {
		if node, ok := t.menuNodes[id]; ok {
			out = append(out, dbusMenuGroupProp{
				ID:    id,
				Props: filterMenuProps(node.props, propertyNames),
			})
		}
	}
	return out, nil
}

func (t *Tray) menuGetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	t.mu.Lock()
	node, ok := t.menuNodes[id]
	var v dbus.Variant
	if ok {
		v, ok = node.props[name]
	}
	t.mu.Unlock()
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown menu property %d.%s", id, name))
	}
	return v, nil
}

func (t *Tray) menuEvent(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	t.mu.Lock()
	node, ok := t.menuNodes[id]
	var itemID int
	enabled := true
	if ok {
		itemID = node.itemID
		if v, exists := node.props["enabled"]; exists {
			if en, isBool := toBool(v); isBool {
				enabled = en
			}
		}
	}
	t.mu.Unlock()
	if ok && enabled && itemID != 0 && t.onMenuClick != nil {
		t.runMain(func() { t.onMenuClick(itemID) })
	}
	return nil
}

func (t *Tray) menuEventGroup(events []dbusMenuEvent) ([]int32, *dbus.Error) {
	var missing []int32
	for _, ev := range events {
		t.mu.Lock()
		_, ok := t.menuNodes[ev.ID]
		t.mu.Unlock()
		if !ok {
			missing = append(missing, ev.ID)
			continue
		}
		_ = t.menuEvent(ev.ID, ev.EventID, ev.Data, ev.Timestamp)
	}
	return missing, nil
}

func (t *Tray) menuAboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

func (t *Tray) menuAboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

func (t *Tray) menuPropsLocked() map[string]dbus.Variant {
	dir := "ltr"
	if t.menuRTL {
		dir = "rtl"
	}
	return map[string]dbus.Variant{
		"Version":       dbus.MakeVariant(uint32(3)),
		"TextDirection": dbus.MakeVariant(dir),
		"Status":        dbus.MakeVariant("normal"),
		"IconThemePath": dbus.MakeVariant([]string{}),
	}
}

func (t *Tray) menuPropGet(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != "" && iface != dbusMenuIface {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown interface %q", iface))
	}
	t.mu.Lock()
	props := t.menuPropsLocked()
	t.mu.Unlock()
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property %q", prop))
	}
	return v, nil
}

func (t *Tray) menuPropGetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != "" && iface != dbusMenuIface {
		return map[string]dbus.Variant{}, nil
	}
	t.mu.Lock()
	props := t.menuPropsLocked()
	t.mu.Unlock()
	return props, nil
}

const sniIntrospectXML = `<node>
  <interface name="org.freedesktop.DBus.Introspectable">
    <method name="Introspect"><arg name="data" type="s" direction="out"/></method>
  </interface>
  <interface name="org.freedesktop.DBus.Properties">
    <method name="Get"><arg name="interface" type="s" direction="in"/><arg name="propname" type="s" direction="in"/><arg name="value" type="v" direction="out"/></method>
    <method name="GetAll"><arg name="interface" type="s" direction="in"/><arg name="props" type="a{sv}" direction="out"/></method>
    <method name="Set"><arg name="interface" type="s" direction="in"/><arg name="propname" type="s" direction="in"/><arg name="value" type="v" direction="in"/></method>
  </interface>
  <interface name="org.kde.StatusNotifierItem">
    <method name="Activate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
    <method name="SecondaryActivate"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
    <method name="ContextMenu"><arg name="x" type="i" direction="in"/><arg name="y" type="i" direction="in"/></method>
    <method name="Scroll"><arg name="delta" type="i" direction="in"/><arg name="orientation" type="s" direction="in"/></method>
    <signal name="NewTitle"/>
    <signal name="NewIcon"/>
    <signal name="NewToolTip"/>
    <signal name="NewStatus"><arg name="status" type="s"/></signal>
    <property name="Category" type="s" access="read"/>
    <property name="Id" type="s" access="read"/>
    <property name="Title" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="WindowId" type="i" access="read"/>
    <property name="IconName" type="s" access="read"/>
    <property name="IconPixmap" type="a(iiay)" access="read"/>
    <property name="OverlayIconName" type="s" access="read"/>
    <property name="OverlayIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionIconName" type="s" access="read"/>
    <property name="AttentionIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionMovieName" type="s" access="read"/>
    <property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
    <property name="ItemIsMenu" type="b" access="read"/>
    <property name="Menu" type="o" access="read"/>
  </interface>
</node>`

const dbusMenuIntrospectXML = `<node>
  <interface name="org.freedesktop.DBus.Introspectable">
    <method name="Introspect"><arg name="data" type="s" direction="out"/></method>
  </interface>
  <interface name="org.freedesktop.DBus.Properties">
    <method name="Get"><arg name="interface" type="s" direction="in"/><arg name="propname" type="s" direction="in"/><arg name="value" type="v" direction="out"/></method>
    <method name="GetAll"><arg name="interface" type="s" direction="in"/><arg name="props" type="a{sv}" direction="out"/></method>
    <method name="Set"><arg name="interface" type="s" direction="in"/><arg name="propname" type="s" direction="in"/><arg name="value" type="v" direction="in"/></method>
  </interface>
  <interface name="com.canonical.dbusmenu">
    <method name="GetLayout">
      <arg name="parentId" type="i" direction="in"/>
      <arg name="recursionDepth" type="i" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="revision" type="u" direction="out"/>
      <arg name="layout" type="(ia{sv}av)" direction="out"/>
    </method>
    <method name="GetGroupProperties">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="properties" type="a(ia{sv})" direction="out"/>
    </method>
    <method name="GetProperty">
      <arg name="id" type="i" direction="in"/>
      <arg name="name" type="s" direction="in"/>
      <arg name="value" type="v" direction="out"/>
    </method>
    <method name="Event">
      <arg name="id" type="i" direction="in"/>
      <arg name="eventId" type="s" direction="in"/>
      <arg name="data" type="v" direction="in"/>
      <arg name="timestamp" type="u" direction="in"/>
    </method>
    <method name="EventGroup">
      <arg name="events" type="a(isvu)" direction="in"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <method name="AboutToShow">
      <arg name="id" type="i" direction="in"/>
      <arg name="needUpdate" type="b" direction="out"/>
    </method>
    <method name="AboutToShowGroup">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="updatesNeeded" type="ai" direction="out"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <signal name="ItemsPropertiesUpdated">
      <arg name="updatedProps" type="a(ia{sv})"/>
      <arg name="removedProps" type="a(ias)"/>
    </signal>
    <signal name="LayoutUpdated">
      <arg name="revision" type="u"/>
      <arg name="parent" type="i"/>
    </signal>
    <property name="Version" type="u" access="read"/>
    <property name="TextDirection" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="IconThemePath" type="as" access="read"/>
  </interface>
</node>`
