//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	atspiBusDest       = "org.a11y.Bus"
	atspiBusPath       = dbus.ObjectPath("/org/a11y/bus")
	atspiBusIface      = "org.a11y.Bus"
	atspiStatusIface   = "org.a11y.Status"
	atspiRegistryDest  = "org.a11y.atspi.Registry"
	atspiRegistryRoot  = dbus.ObjectPath("/org/a11y/atspi/accessible/root")
	atspiSocketIface   = "org.a11y.atspi.Socket"
	atspiAppIface      = "org.a11y.atspi.Application"
	atspiAccessIface   = "org.a11y.atspi.Accessible"
	atspiCompIface     = "org.a11y.atspi.Component"
	atspiActionIface   = "org.a11y.atspi.Action"
	atspiTextIface     = "org.a11y.atspi.Text"
	atspiValueIface    = "org.a11y.atspi.Value"
	atspiEventObjIface = "org.a11y.atspi.Event.Object"

	atspiAppRootPath = dbus.ObjectPath("/org/a11y/atspi/accessible/root")
	atspiPrefix      = "/org/a11y/atspi/accessible/etch"
)

// atspiRef matches AT-SPI2 object reference wire signature (so).
type atspiRef struct {
	BusName string
	Path    dbus.ObjectPath
}

// atspiActionDesc matches AT-SPI2 Action.GetActions item (sss).
type atspiActionDesc struct {
	Name        string
	Description string
	KeyBinding  string
}

// atspiRect matches AT-SPI2 Component.GetExtents return struct (iiii).
type atspiRect struct {
	X, Y, W, H int32
}

// atspiWindow holds the current accessibility tree for one top-level window.
type atspiWindow struct {
	id         uint64
	title      string
	tree       *driver.AccessTree
	byID       map[uint64]int
	childrenOf map[uint64][]uint64 // 0 = window root's direct children
	onAction   func(ev driver.SurfaceEvent)
}

// ATSPI implements a pure-Go AT-SPI2 D-Bus accessibility bridge without ATK or
// GTK. It connects lazily when org.a11y.Status reports assistive technology is
// enabled.
type ATSPI struct {
	bus      *Bus
	dispatch func(func())

	mu          sync.RWMutex
	enabled     bool
	conn        *dbus.Conn
	busName     string
	registryRef atspiRef
	windows     map[uint64]*atspiWindow
	winOrder    []uint64
	onEnabled   func(bool)
	unsubStatus func()
}

// NewATSPI creates an AT-SPI2 bridge backed by bus. onEnabled is called on the
// main thread whenever desktop assistive technology toggles on or off.
func NewATSPI(bus *Bus, dispatch func(func()), onEnabled func(bool)) *ATSPI {
	return &ATSPI{
		bus:       bus,
		dispatch:  dispatch,
		windows:   map[uint64]*atspiWindow{},
		onEnabled: onEnabled,
	}
}

// Watch checks org.a11y.Status.IsEnabled and subscribes to changes on the
// session bus.
func (a *ATSPI) Watch() {
	conn, err := a.bus.Session()
	if err != nil {
		return
	}
	if v, err := conn.Object(atspiBusDest, atspiBusPath).GetProperty(atspiStatusIface + ".IsEnabled"); err == nil {
		if on, ok := toBool(v); ok && on {
			a.setEnabled(true)
		}
	}
	a.unsubStatus, _ = a.bus.subscribeSession(signalFilter{
		Path:   atspiBusPath,
		Iface:  "org.freedesktop.DBus.Properties",
		Member: "PropertiesChanged",
		Arg0:   atspiStatusIface,
	}, func(sig *dbus.Signal) {
		if len(sig.Body) < 2 {
			return
		}
		changed, ok := sig.Body[1].(map[string]dbus.Variant)
		if !ok {
			return
		}
		if v, ok := changed["IsEnabled"]; ok {
			if on, ok := toBool(v); ok {
				a.setEnabled(on)
			}
		}
	})
}

// Enabled reports whether desktop accessibility is currently active.
func (a *ATSPI) Enabled() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.enabled
}

func (a *ATSPI) setEnabled(on bool) {
	a.mu.Lock()
	if a.enabled == on {
		a.mu.Unlock()
		return
	}
	a.enabled = on
	a.mu.Unlock()

	if on {
		_ = a.connect()
	}
	if a.onEnabled != nil {
		a.onEnabled(on)
	}
}

func (a *ATSPI) connect() error {
	a.mu.Lock()
	if a.conn != nil {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	sess, err := a.bus.Session()
	if err != nil {
		return err
	}
	var addr string
	if err := sess.Object(atspiBusDest, atspiBusPath).Call(atspiBusIface+".GetAddress", 0).Store(&addr); err != nil {
		return fmt.Errorf("atspi: GetAddress failed: %w", err)
	}
	if addr == "" {
		return fmt.Errorf("atspi: empty accessibility bus address")
	}
	conn, err := dbus.Dial(addr)
	if err != nil {
		return err
	}
	// Export all AT-SPI2 objects/subtrees before Auth starts godbus's inWorker
	// so defaultHandler's subtree interface maps are never mutated concurrently.
	if err := a.exportRoot(conn); err != nil {
		_ = conn.Close()
		return err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return err
	}

	busName := ""
	if names := conn.Names(); len(names) > 0 {
		busName = names[0]
	}

	a.mu.Lock()
	if a.conn != nil {
		a.mu.Unlock()
		_ = conn.Close()
		return nil
	}
	a.conn = conn
	a.busName = busName
	a.mu.Unlock()

	// Embed our application root in the desktop AT-SPI2 registry.
	var regRef atspiRef
	if err := conn.Object(atspiRegistryDest, atspiRegistryRoot).Call(
		atspiSocketIface+".Embed", 0, atspiRef{BusName: busName, Path: atspiAppRootPath},
	).Store(&regRef); err == nil {
		a.mu.Lock()
		a.registryRef = regRef
		a.mu.Unlock()
	}
	return nil
}

// Close shuts down the AT-SPI2 connection and subscriptions.
func (a *ATSPI) Close() {
	a.mu.Lock()
	conn := a.conn
	unsub := a.unsubStatus
	a.conn = nil
	a.unsubStatus = nil
	a.windows = map[uint64]*atspiWindow{}
	a.winOrder = nil
	a.mu.Unlock()

	if unsub != nil {
		unsub()
	}
	if conn != nil {
		_ = conn.Close()
	}
}

// RegisterWindow registers a window with the AT-SPI2 bridge.
func (a *ATSPI) RegisterWindow(winID uint64, title string, onAction func(driver.SurfaceEvent)) {
	a.mu.Lock()
	added := false
	if _, exists := a.windows[winID]; !exists {
		a.windows[winID] = &atspiWindow{
			id:         winID,
			title:      title,
			byID:       map[uint64]int{},
			childrenOf: map[uint64][]uint64{},
			onAction:   onAction,
		}
		a.winOrder = append(a.winOrder, winID)
		added = true
	}
	conn := a.conn
	busName := a.busName
	idx := len(a.winOrder) - 1
	a.mu.Unlock()

	if added && conn != nil {
		a.emitObjectEvent(conn, atspiAppRootPath, "ChildrenChanged", "add", int32(idx), 0,
			dbus.MakeVariant(atspiRef{BusName: busName, Path: a.windowPath(winID)}))
	}
}

// UnregisterWindow removes a window from the AT-SPI2 bridge.
func (a *ATSPI) UnregisterWindow(winID uint64) {
	a.mu.Lock()
	delete(a.windows, winID)
	idx := slices.Index(a.winOrder, winID)
	if idx >= 0 {
		a.winOrder = slices.Delete(a.winOrder, idx, idx+1)
	}
	conn := a.conn
	busName := a.busName
	a.mu.Unlock()

	if conn != nil && idx >= 0 {
		a.emitObjectEvent(conn, atspiAppRootPath, "ChildrenChanged", "remove", int32(idx), 0,
			dbus.MakeVariant(atspiRef{BusName: busName, Path: a.windowPath(winID)}))
	}
}

// UpdateTree replaces a window's full accessibility tree and emits focus /
// announcement events.
func (a *ATSPI) UpdateTree(winID uint64, title string, tree *driver.AccessTree) {
	a.mu.Lock()
	w := a.windows[winID]
	if w == nil {
		a.mu.Unlock()
		return
	}
	prevFocus := uint64(0)
	var prevTextVal string
	var prevSelEnd int
	var hadPrevText bool
	if w.tree != nil {
		prevFocus = w.tree.Focus
		if prevFocus != 0 {
			if idx, ok := w.byID[prevFocus]; ok && idx >= 0 && idx < len(w.tree.Nodes) {
				n := &w.tree.Nodes[idx]
				if n.Role == driver.RoleTextField || n.Role == driver.RoleText {
					hadPrevText = true
					prevTextVal = n.Value
					prevSelEnd = n.SelEnd
				}
			}
		}
	}
	w.title = title
	w.tree = tree
	w.rebuildIndex()
	var newTextVal string
	var newSelEnd int
	var hasNewText bool
	if tree != nil && tree.Focus != 0 && tree.Focus == prevFocus && hadPrevText {
		if idx, ok := w.byID[tree.Focus]; ok && idx >= 0 && idx < len(tree.Nodes) {
			n := &tree.Nodes[idx]
			if n.Role == driver.RoleTextField || n.Role == driver.RoleText {
				hasNewText = true
				newTextVal = n.Value
				newSelEnd = n.SelEnd
			}
		}
	}
	conn := a.conn
	a.mu.Unlock()

	if conn == nil || tree == nil {
		return
	}
	if tree.Focus != prevFocus {
		if prevFocus != 0 {
			a.emitObjectEvent(conn, a.nodePath(winID, prevFocus), "StateChanged", "focused", 0, 0, dbus.MakeVariant(int32(0)))
		}
		if tree.Focus != 0 {
			a.emitObjectEvent(conn, a.nodePath(winID, tree.Focus), "StateChanged", "focused", 1, 0, dbus.MakeVariant(int32(0)))
		}
	} else if hasNewText {
		p := a.nodePath(winID, tree.Focus)
		if prevTextVal != newTextVal {
			start, delText, delLen, insText, insLen := diffTextRunes(prevTextVal, newTextVal)
			if delLen > 0 {
				a.emitObjectEvent(conn, p, "TextChanged", "delete", int32(start), int32(delLen), dbus.MakeVariant(delText))
			}
			if insLen > 0 {
				a.emitObjectEvent(conn, p, "TextChanged", "insert", int32(start), int32(insLen), dbus.MakeVariant(insText))
			}
		}
		if prevSelEnd != newSelEnd {
			a.emitObjectEvent(conn, p, "TextCaretMoved", "", int32(newSelEnd), 0, dbus.MakeVariant(int32(0)))
		}
	}
	for _, msg := range tree.Announcements {
		// ATSPI_LIVE_POLITE = 1; announcement string goes in any_data per AT-SPI2 spec.
		a.emitObjectEvent(conn, a.windowPath(winID), "Announcement", "", 1, 0, dbus.MakeVariant(msg))
	}
	for _, msg := range tree.Alerts {
		// ATSPI_LIVE_ASSERTIVE = 2; announcement string goes in any_data per AT-SPI2 spec.
		a.emitObjectEvent(conn, a.windowPath(winID), "Announcement", "", 2, 0, dbus.MakeVariant(msg))
	}
}

// ApplyDelta applies an incremental AccessDelta to a window's tree.
func (a *ATSPI) ApplyDelta(winID uint64, title string, delta *driver.AccessDelta) {
	if delta == nil {
		return
	}
	a.mu.RLock()
	w := a.windows[winID]
	var prev *driver.AccessTree
	if w != nil {
		prev = w.tree
	}
	a.mu.RUnlock()
	if w == nil {
		return
	}
	next := delta.Apply(prev)
	a.UpdateTree(winID, title, next)
}

func parentIDOf(tree *driver.AccessTree, n *driver.AccessNode) uint64 {
	if n.ParentID != 0 {
		return n.ParentID
	}
	if tree != nil && n.Parent >= 0 && n.Parent < len(tree.Nodes) {
		return tree.Nodes[n.Parent].ID
	}
	return 0
}

func (w *atspiWindow) rebuildIndex() {
	w.byID = map[uint64]int{}
	w.childrenOf = map[uint64][]uint64{}
	if w.tree == nil {
		return
	}
	for i := range w.tree.Nodes {
		n := &w.tree.Nodes[i]
		w.byID[n.ID] = i
	}
	for i := range w.tree.Nodes {
		n := &w.tree.Nodes[i]
		pid := parentIDOf(w.tree, n)
		if pid != 0 {
			if _, ok := w.byID[pid]; !ok {
				pid = 0
			}
		}
		w.childrenOf[pid] = append(w.childrenOf[pid], n.ID)
	}
}

func (a *ATSPI) windowPath(winID uint64) dbus.ObjectPath {
	return dbus.ObjectPath(fmt.Sprintf("%s/w%d", atspiPrefix, winID))
}

func (a *ATSPI) nodePath(winID, nodeID uint64) dbus.ObjectPath {
	return dbus.ObjectPath(fmt.Sprintf("%s/w%d/n%d", atspiPrefix, winID, nodeID))
}

func parseATSPIPath(p dbus.ObjectPath) (winID, nodeID uint64, isRoot, ok bool) {
	if p == atspiAppRootPath {
		return 0, 0, true, true
	}
	rest, found := strings.CutPrefix(string(p), atspiPrefix+"/w")
	if !found {
		return 0, 0, false, false
	}
	wStr, nStr, hasNode := strings.Cut(rest, "/n")
	wid, err := strconv.ParseUint(wStr, 10, 64)
	if err != nil {
		return 0, 0, false, false
	}
	if !hasNode {
		return wid, 0, false, true
	}
	nid, err := strconv.ParseUint(nStr, 10, 64)
	if err != nil {
		return 0, 0, false, false
	}
	return wid, nid, false, true
}

func diffTextRunes(oldStr, newStr string) (start int, delText string, delLen int, insText string, insLen int) {
	oldR, newR := []rune(oldStr), []rune(newStr)
	minLen := min(len(oldR), len(newR))
	prefix := 0
	for prefix < minLen && oldR[prefix] == newR[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < minLen-prefix && oldR[len(oldR)-1-suffix] == newR[len(newR)-1-suffix] {
		suffix++
	}
	del := oldR[prefix : len(oldR)-suffix]
	ins := newR[prefix : len(newR)-suffix]
	return prefix, string(del), len(del), string(ins), len(ins)
}

func (a *ATSPI) emitObjectEvent(conn *dbus.Conn, path dbus.ObjectPath, member, detail string, d1, d2 int32, anyData dbus.Variant) {
	_ = conn.Emit(path, atspiEventObjIface+"."+member, detail, d1, d2, anyData, map[string]dbus.Variant{})
}

func (a *ATSPI) nullRef() atspiRef {
	return atspiRef{BusName: a.busName, Path: "/org/a11y/atspi/null"}
}

func (a *ATSPI) exportRoot(conn *dbus.Conn) error {
	// Export Application root at /org/a11y/atspi/accessible/root.
	if err := conn.ExportMethodTable(map[string]any{
		"GetRole":              func() (uint32, *dbus.Error) { return atspiRoleApplication, nil },
		"GetRoleName":          func() (string, *dbus.Error) { return "application", nil },
		"GetLocalizedRoleName": func() (string, *dbus.Error) { return "application", nil },
		"GetState":             func() ([]uint32, *dbus.Error) { return []uint32{0, 0}, nil },
		"GetAttributes":        func() (map[string]string, *dbus.Error) { return map[string]string{}, nil },
		"GetIndexInParent":     func() (int32, *dbus.Error) { return -1, nil },
		"GetChildAtIndex":      a.rootGetChildAtIndex,
		"GetChildren":          a.rootGetChildren,
		"GetInterfaces":        func() ([]string, *dbus.Error) { return []string{atspiAccessIface, atspiAppIface}, nil },
	}, atspiAppRootPath, atspiAccessIface); err != nil {
		return err
	}
	if err := conn.ExportMethodTable(map[string]any{
		"Get":    a.rootPropGet,
		"GetAll": a.rootPropGetAll,
	}, atspiAppRootPath, "org.freedesktop.DBus.Properties"); err != nil {
		return err
	}

	// Export dynamic subtree handler for all windows and nodes under /org/a11y/atspi/accessible/etch.
	node := &atspiSubtree{a: a}
	for _, exp := range []struct {
		iface   string
		methods map[string]string
	}{
		{atspiAccessIface, map[string]string{
			"GetRole": "GetRole", "GetRoleName": "GetRoleName", "GetLocalizedRoleName": "GetLocalizedRoleName",
			"GetState": "GetState", "GetAttributes": "GetAttributes", "GetIndexInParent": "GetIndexInParent",
			"GetChildAtIndex": "GetChildAtIndex", "GetChildren": "GetChildren", "GetInterfaces": "GetInterfaces",
		}},
		{"org.freedesktop.DBus.Properties", map[string]string{
			"PropGet": "Get", "PropGetAll": "GetAll", "PropSet": "Set",
		}},
		{atspiCompIface, map[string]string{
			"GetExtents": "GetExtents", "GetPosition": "GetPosition", "GetSize": "GetSize",
			"GrabFocus": "GrabFocus", "ScrollTo": "ScrollTo",
		}},
		{atspiActionIface, map[string]string{
			"DoAction": "DoAction", "GetActionName": "GetName", "GetActionDescription": "GetDescription",
			"GetKeyBinding": "GetKeyBinding", "GetActions": "GetActions",
		}},
		{atspiTextIface, map[string]string{
			"GetText": "GetText", "GetCharacterCount": "GetCharacterCount",
			"GetCaretOffset": "GetCaretOffset", "SetCaretOffset": "SetCaretOffset",
		}},
	} {
		if err := conn.ExportSubtreeWithMap(node, exp.methods, dbus.ObjectPath(atspiPrefix), exp.iface); err != nil {
			return err
		}
	}
	return nil
}

func (a *ATSPI) rootGetChildAtIndex(idx int32) (atspiRef, *dbus.Error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if idx < 0 || int(idx) >= len(a.winOrder) {
		return a.nullRef(), nil
	}
	return atspiRef{BusName: a.busName, Path: a.windowPath(a.winOrder[idx])}, nil
}

func (a *ATSPI) rootGetChildren() ([]atspiRef, *dbus.Error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]atspiRef, len(a.winOrder))
	for i, wid := range a.winOrder {
		out[i] = atspiRef{BusName: a.busName, Path: a.windowPath(wid)}
	}
	return out, nil
}

func (a *ATSPI) rootProps(iface string) map[string]dbus.Variant {
	a.mu.RLock()
	defer a.mu.RUnlock()
	parent := a.registryRef
	if parent.Path == "" {
		parent = atspiRef{BusName: atspiRegistryDest, Path: atspiRegistryRoot}
	}
	props := map[string]dbus.Variant{}
	if iface == "" || iface == atspiAccessIface {
		props["Name"] = dbus.MakeVariant(a.bus.AppName())
		props["Description"] = dbus.MakeVariant("")
		props["Parent"] = dbus.MakeVariant(parent)
		props["ChildCount"] = dbus.MakeVariant(int32(len(a.winOrder)))
	}
	if iface == "" || iface == atspiAppIface {
		props["ToolkitName"] = dbus.MakeVariant("Etch")
		props["Version"] = dbus.MakeVariant("1.0")
		props["AtspiVersion"] = dbus.MakeVariant("2.1")
		props["Id"] = dbus.MakeVariant(int32(0))
	}
	return props
}

func (a *ATSPI) rootPropGet(iface, prop string) (dbus.Variant, *dbus.Error) {
	v, ok := a.rootProps(iface)[prop]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property %s.%s", iface, prop))
	}
	return v, nil
}

func (a *ATSPI) rootPropGetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	return a.rootProps(iface), nil
}

// atspiSubtree serves dynamic window/node D-Bus calls under atspiPrefix.
type atspiSubtree struct{ a *ATSPI }

func (s *atspiSubtree) lookup(msg dbus.Message) (*atspiWindow, *driver.AccessNode, uint64, bool) {
	path, _ := msg.Headers[dbus.FieldPath].Value().(dbus.ObjectPath)
	wid, nid, _, ok := parseATSPIPath(path)
	if !ok {
		return nil, nil, 0, false
	}
	w := s.a.windows[wid]
	if w == nil {
		return nil, nil, 0, false
	}
	if nid == 0 {
		return w, nil, wid, true
	}
	if w.tree == nil {
		return nil, nil, 0, false
	}
	idx, found := w.byID[nid]
	if !found || idx < 0 || idx >= len(w.tree.Nodes) {
		return nil, nil, 0, false
	}
	return w, &w.tree.Nodes[idx], wid, true
}

func (s *atspiSubtree) GetRole(msg dbus.Message) (uint32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	if !ok {
		return atspiRoleInvalid, nil
	}
	if n == nil {
		return atspiRoleFrame, nil
	}
	return atspiRole(n.Role, n.States), nil
}

func (s *atspiSubtree) GetRoleName(msg dbus.Message) (string, *dbus.Error) {
	r, _ := s.GetRole(msg)
	return atspiRoleName(r), nil
}

func (s *atspiSubtree) GetLocalizedRoleName(msg dbus.Message) (string, *dbus.Error) {
	return s.GetRoleName(msg)
}

func (s *atspiSubtree) GetState(msg dbus.Message) ([]uint32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, _, ok := s.lookup(msg)
	if !ok {
		return []uint32{0, 0}, nil
	}
	if n == nil {
		return atspiStatesBitset(driver.RoleGroup, 0, false, true, driver.PopupNone, driver.AutoCompleteNone), nil
	}
	focused := w.tree != nil && w.tree.Focus == n.ID
	return atspiStatesBitset(n.Role, n.States, focused, false, n.HasPopup, n.AutoComplete), nil
}

func (s *atspiSubtree) GetAttributes(msg dbus.Message) (map[string]string, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	attrs := map[string]string{}
	if !ok || n == nil {
		return attrs, nil
	}
	if n.RoleDescription != "" {
		attrs["roledescription"] = n.RoleDescription
	}
	if n.Placeholder != "" {
		attrs["placeholder-text"] = n.Placeholder
	}
	if n.Level > 0 {
		attrs["level"] = strconv.Itoa(n.Level)
	}
	if n.PosInSet > 0 {
		attrs["posinset"] = strconv.Itoa(n.PosInSet)
	}
	if n.SetSize > 0 {
		attrs["setsize"] = strconv.Itoa(n.SetSize)
	}
	if hp := atspiPopupNames[n.HasPopup]; hp != "" {
		attrs["haspopup"] = hp
	}
	if cur := atspiCurrentNames[n.Current]; cur != "" {
		attrs["current"] = cur
	}
	if ac := atspiAutoCompleteNames[n.AutoComplete]; ac != "" {
		attrs["autocomplete"] = ac
	}
	if n.States&driver.AccessInvalid != 0 {
		attrs["invalid"] = "true"
	}
	switch {
	case n.States&driver.AccessSortAscending != 0:
		attrs["sort"] = "ascending"
	case n.States&driver.AccessSortDescending != 0:
		attrs["sort"] = "descending"
	case n.States&driver.AccessSortOther != 0:
		attrs["sort"] = "other"
	}
	if xr := atspiXMLRoles[n.Role]; xr != "" {
		attrs["xml-roles"] = xr
	}
	if live, atomic := n.Role.Live(); live != "" {
		attrs["live"] = live
		if atomic {
			attrs["atomic"] = "true"
		}
	}
	return attrs, nil
}

var (
	atspiPopupNames = map[driver.AccessPopup]string{
		driver.PopupMenu: "menu", driver.PopupListBox: "listbox",
		driver.PopupTree: "tree", driver.PopupGrid: "grid", driver.PopupDialog: "dialog",
	}
	atspiCurrentNames = map[driver.AccessCurrent]string{
		driver.CurrentItem: "true", driver.CurrentPage: "page", driver.CurrentStep: "step",
		driver.CurrentLocation: "location", driver.CurrentDate: "date", driver.CurrentTime: "time",
	}
	atspiAutoCompleteNames = map[driver.AccessAutoComplete]string{
		driver.AutoCompleteInline: "inline", driver.AutoCompleteList: "list", driver.AutoCompleteBoth: "both",
	}
	atspiXMLRoles = map[driver.AccessRole]string{
		driver.RoleNavigation: "navigation", driver.RoleRegion: "region", driver.RoleSearch: "search",
		driver.RoleMain: "main", driver.RoleBanner: "banner", driver.RoleContentInfo: "contentinfo",
		driver.RoleComplementary: "complementary", driver.RoleForm: "form", driver.RoleGrid: "grid",
		driver.RoleTreeGrid: "treegrid", driver.RoleTabPanel: "tabpanel", driver.RoleLog: "log",
		driver.RoleTimer: "timer", driver.RoleAlert: "alert", driver.RoleStatus: "status",
	}
)

func (s *atspiSubtree) GetIndexInParent(msg dbus.Message) (int32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, wid, ok := s.lookup(msg)
	if !ok {
		return -1, nil
	}
	if n == nil {
		return int32(slices.Index(s.a.winOrder, wid)), nil
	}
	return int32(slices.Index(w.childrenOf[parentIDOf(w.tree, n)], n.ID)), nil
}

func (s *atspiSubtree) GetChildAtIndex(msg dbus.Message, idx int32) (atspiRef, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, wid, ok := s.lookup(msg)
	if !ok || idx < 0 {
		return s.a.nullRef(), nil
	}
	pid := uint64(0)
	if n != nil {
		pid = n.ID
	}
	kids := w.childrenOf[pid]
	if int(idx) >= len(kids) {
		return s.a.nullRef(), nil
	}
	return atspiRef{BusName: s.a.busName, Path: s.a.nodePath(wid, kids[idx])}, nil
}

func (s *atspiSubtree) GetChildren(msg dbus.Message) ([]atspiRef, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, wid, ok := s.lookup(msg)
	if !ok {
		return []atspiRef{}, nil
	}
	pid := uint64(0)
	if n != nil {
		pid = n.ID
	}
	kids := w.childrenOf[pid]
	out := make([]atspiRef, len(kids))
	for i, cid := range kids {
		out[i] = atspiRef{BusName: s.a.busName, Path: s.a.nodePath(wid, cid)}
	}
	return out, nil
}

func (s *atspiSubtree) GetInterfaces(msg dbus.Message) ([]string, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	if !ok {
		return []string{}, nil
	}
	ifaces := []string{atspiAccessIface, atspiCompIface}
	if n == nil {
		return ifaces, nil
	}
	ifaces = append(ifaces, atspiActionIface)
	if n.Role == driver.RoleTextField || n.Role == driver.RoleText {
		ifaces = append(ifaces, atspiTextIface)
	}
	if n.Role.Ranged() {
		ifaces = append(ifaces, atspiValueIface)
	}
	return ifaces, nil
}

func (s *atspiSubtree) PropGet(msg dbus.Message, iface, prop string) (dbus.Variant, *dbus.Error) {
	all, _ := s.PropGetAll(msg, iface)
	v, ok := all[prop]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property %s.%s", iface, prop))
	}
	return v, nil
}

func (s *atspiSubtree) PropSet(msg dbus.Message, iface, prop string, val dbus.Variant) *dbus.Error {
	if iface == atspiValueIface && prop == "CurrentValue" {
		if f, ok := toFloat64(val); ok {
			s.a.mu.RLock()
			_, n, _, found := s.lookup(msg)
			var (
				now     float64
				actions driver.AccessActions
			)
			if found && n != nil {
				now = n.Now
				actions = n.Actions
			}
			s.a.mu.RUnlock()
			if found && n != nil {
				switch {
				case actions&driver.ActionSetValue != 0:
					s.dispatchActionText(msg, driver.AccessSetValue, strconv.FormatFloat(f, 'f', -1, 64))
					return nil
				case f > now && actions&driver.ActionIncrement != 0:
					s.dispatchAction(msg, driver.AccessIncrement)
					return nil
				case f < now && actions&driver.ActionDecrement != 0:
					s.dispatchAction(msg, driver.AccessDecrement)
					return nil
				}
			}
		}
	}
	return dbus.MakeFailedError(fmt.Errorf("property %s.%s is read-only", iface, prop))
}

func (s *atspiSubtree) PropGetAll(msg dbus.Message, iface string) (map[string]dbus.Variant, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, wid, ok := s.lookup(msg)
	if !ok {
		return map[string]dbus.Variant{}, nil
	}
	if n == nil {
		if iface != "" && iface != atspiAccessIface {
			return map[string]dbus.Variant{}, nil
		}
		return map[string]dbus.Variant{
			"Name":         dbus.MakeVariant(w.title),
			"Description":  dbus.MakeVariant(""),
			"Parent":       dbus.MakeVariant(atspiRef{BusName: s.a.busName, Path: atspiAppRootPath}),
			"ChildCount":   dbus.MakeVariant(int32(len(w.childrenOf[0]))),
			"AccessibleId": dbus.MakeVariant(fmt.Sprintf("window-%d", wid)),
		}, nil
	}
	parentPath := s.a.windowPath(wid)
	if pid := parentIDOf(w.tree, n); pid != 0 {
		if _, ok := w.byID[pid]; ok {
			parentPath = s.a.nodePath(wid, pid)
		}
	}
	props := map[string]dbus.Variant{}
	if iface == "" || iface == atspiAccessIface {
		props["Name"] = dbus.MakeVariant(n.Label)
		props["Description"] = dbus.MakeVariant(n.Description)
		props["Parent"] = dbus.MakeVariant(atspiRef{BusName: s.a.busName, Path: parentPath})
		props["ChildCount"] = dbus.MakeVariant(int32(len(w.childrenOf[n.ID])))
		props["AccessibleId"] = dbus.MakeVariant(n.TestID)
	}
	if iface == "" || iface == atspiActionIface {
		props["NActions"] = dbus.MakeVariant(int32(1))
	}
	if iface == "" || iface == atspiTextIface {
		props["CharacterCount"] = dbus.MakeVariant(int32(utf8.RuneCountInString(n.Value)))
		props["CaretOffset"] = dbus.MakeVariant(int32(n.SelEnd))
	}
	if iface == "" || iface == atspiValueIface {
		props["CurrentValue"] = dbus.MakeVariant(n.Now)
		props["MinimumValue"] = dbus.MakeVariant(n.Min)
		props["MaximumValue"] = dbus.MakeVariant(n.Max)
		props["MinimumIncrement"] = dbus.MakeVariant(n.Step)
	}
	return props, nil
}

func (s *atspiSubtree) GetExtents(msg dbus.Message, coordType uint32) (atspiRect, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	if !ok || n == nil {
		return atspiRect{}, nil
	}
	return atspiRect{X: int32(n.Bounds.X), Y: int32(n.Bounds.Y), W: int32(n.Bounds.W), H: int32(n.Bounds.H)}, nil
}

func (s *atspiSubtree) GetPosition(msg dbus.Message, coordType uint32) (int32, int32, *dbus.Error) {
	ext, _ := s.GetExtents(msg, coordType)
	return ext.X, ext.Y, nil
}

func (s *atspiSubtree) GetSize(msg dbus.Message) (int32, int32, *dbus.Error) {
	ext, _ := s.GetExtents(msg, 0)
	return ext.W, ext.H, nil
}

func (s *atspiSubtree) dispatchAction(msg dbus.Message, act driver.AccessActionKind) bool {
	return s.dispatchActionText(msg, act, "")
}

func (s *atspiSubtree) dispatchActionText(msg dbus.Message, act driver.AccessActionKind, text string) bool {
	s.a.mu.RLock()
	w, n, _, ok := s.lookup(msg)
	var fn func(driver.SurfaceEvent)
	var id uint64
	if ok && w != nil && n != nil {
		fn = w.onAction
		id = n.ID
	}
	s.a.mu.RUnlock()
	if fn == nil || id == 0 {
		return false
	}
	ev := driver.SurfaceEvent{Kind: driver.AccessAction, ID: id, Action: act, Text: text}
	if s.a.dispatch != nil {
		s.a.dispatch(func() { fn(ev) })
	} else {
		fn(ev)
	}
	return true
}

func (s *atspiSubtree) GrabFocus(msg dbus.Message) (bool, *dbus.Error) {
	return s.dispatchAction(msg, driver.AccessFocus), nil
}

func (s *atspiSubtree) ScrollTo(msg dbus.Message, scrollType uint32) (bool, *dbus.Error) {
	return s.dispatchAction(msg, driver.AccessScrollIntoView), nil
}

func (s *atspiSubtree) DoAction(msg dbus.Message, index int32) (bool, *dbus.Error) {
	if index != 0 {
		return false, nil
	}
	return s.dispatchAction(msg, driver.AccessPress), nil
}

func (*atspiSubtree) GetActionName(msg dbus.Message, index int32) (string, *dbus.Error) {
	if index == 0 {
		return "click", nil
	}
	return "", nil
}

func (*atspiSubtree) GetActionDescription(msg dbus.Message, index int32) (string, *dbus.Error) {
	return "", nil
}

func (s *atspiSubtree) GetKeyBinding(msg dbus.Message, index int32) (string, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	if ok && n != nil && index == 0 {
		return n.KeyShortcuts, nil
	}
	return "", nil
}

func (s *atspiSubtree) GetActions(msg dbus.Message) ([]atspiActionDesc, *dbus.Error) {
	kb, _ := s.GetKeyBinding(msg, 0)
	return []atspiActionDesc{{Name: "click", KeyBinding: kb}}, nil
}

func (s *atspiSubtree) GetText(msg dbus.Message, start, end int32) (string, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	if !ok || n == nil {
		return "", nil
	}
	runes := []rune(n.Value)
	if start < 0 {
		start = 0
	}
	if end < 0 || int(end) > len(runes) {
		end = int32(len(runes))
	}
	if start >= end || int(start) >= len(runes) {
		return "", nil
	}
	return string(runes[start:end]), nil
}

func (s *atspiSubtree) GetCharacterCount(msg dbus.Message) (int32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	if !ok || n == nil {
		return 0, nil
	}
	return int32(utf8.RuneCountInString(n.Value)), nil
}

func (s *atspiSubtree) GetCaretOffset(msg dbus.Message) (int32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookup(msg)
	if !ok || n == nil {
		return 0, nil
	}
	return int32(n.SelEnd), nil
}
func (*atspiSubtree) SetCaretOffset(msg dbus.Message, off int32) (bool, *dbus.Error) {
	return false, nil
}

// Standard AT-SPI2 role numbers (verified directly against atspi-constants.h).
const (
	atspiRoleInvalid          = 0
	atspiRoleAlert            = 2
	atspiRoleCheckBox         = 7
	atspiRoleCheckMenuItem    = 8
	atspiRoleComboBox         = 11
	atspiRoleDialog           = 16
	atspiRoleFrame            = 23
	atspiRoleImage            = 27
	atspiRoleLabel            = 29
	atspiRoleList             = 31
	atspiRoleListItem         = 32
	atspiRoleMenu             = 33
	atspiRoleMenuBar          = 34
	atspiRoleMenuItem         = 35
	atspiRoleTab              = 37
	atspiRoleTabList          = 38
	atspiRolePanel            = 39
	atspiRolePasswordText     = 40
	atspiRolePopupMenu        = 41
	atspiRoleProgressBar      = 42
	atspiRolePushButton       = 43
	atspiRoleRadioButton      = 44
	atspiRoleRadioMenuItem    = 45
	atspiRoleScrollPane       = 49
	atspiRoleSeparator        = 50
	atspiRoleSlider           = 51
	atspiRoleSpinButton       = 52
	atspiRoleSplitPane        = 53
	atspiRoleStatusBar        = 54
	atspiRoleTable            = 55
	atspiRoleTableCell        = 56
	atspiRoleColumnHeader     = 57
	atspiRoleRowHeader        = 58
	atspiRoleText             = 61
	atspiRoleToggleButton     = 62
	atspiRoleToolBar          = 63
	atspiRoleToolTip          = 64
	atspiRoleTree             = 65
	atspiRoleTreeTable        = 66
	atspiRoleApplication      = 75
	atspiRoleHeading          = 83
	atspiRoleForm             = 87
	atspiRoleLink             = 88
	atspiRoleTableRow         = 90
	atspiRoleTreeItem         = 91
	atspiRoleLevelBar         = 103
	atspiRoleArticle          = 109
	atspiRoleLandmark         = 110
	atspiRoleLog              = 111
	atspiRoleTimer            = 115
	atspiRoleContentDeletion  = 125
	atspiRoleContentInsertion = 126
	atspiRoleSwitch           = 130
)

func atspiRole(r driver.AccessRole, st driver.AccessStates) uint32 {
	switch r {
	case driver.RoleText:
		return atspiRoleLabel
	case driver.RoleButton, driver.RoleMenuButton, driver.RolePopUpButton, driver.RoleDisclosure, driver.RoleColorWell:
		return atspiRolePushButton
	case driver.RoleToggleButton:
		return atspiRoleToggleButton
	case driver.RoleLink:
		return atspiRoleLink
	case driver.RoleCheckBox:
		return atspiRoleCheckBox
	case driver.RoleRadio:
		return atspiRoleRadioButton
	case driver.RoleSwitch:
		return atspiRoleSwitch
	case driver.RoleSlider:
		return atspiRoleSlider
	case driver.RoleProgress:
		return atspiRoleProgressBar
	case driver.RoleMeter:
		return atspiRoleLevelBar
	case driver.RoleStepper:
		return atspiRoleSpinButton
	case driver.RoleTextField:
		if st&driver.AccessPassword != 0 {
			return atspiRolePasswordText
		}
		return atspiRoleText
	case driver.RoleImage:
		return atspiRoleImage
	case driver.RoleList:
		return atspiRoleList
	case driver.RoleListItem:
		return atspiRoleListItem
	case driver.RoleScroll, driver.RoleTabPanel:
		return atspiRoleScrollPane
	case driver.RoleDialog, driver.RoleAlertDialog:
		return atspiRoleDialog
	case driver.RolePopup:
		return atspiRolePopupMenu
	case driver.RoleTooltip:
		return atspiRoleToolTip
	case driver.RoleTabList:
		return atspiRoleTabList
	case driver.RoleTab:
		return atspiRoleTab
	case driver.RoleSplitter:
		return atspiRoleSplitPane
	case driver.RoleSeparator:
		return atspiRoleSeparator
	case driver.RoleStatus:
		return atspiRoleStatusBar
	case driver.RoleTable, driver.RoleGrid:
		return atspiRoleTable
	case driver.RoleTreeGrid:
		return atspiRoleTreeTable
	case driver.RoleRow:
		return atspiRoleTableRow
	case driver.RoleCell:
		return atspiRoleTableCell
	case driver.RoleColumnHeader:
		return atspiRoleColumnHeader
	case driver.RoleRowHeader:
		return atspiRoleRowHeader
	case driver.RoleTree:
		return atspiRoleTree
	case driver.RoleTreeItem:
		return atspiRoleTreeItem
	case driver.RoleToolbar:
		return atspiRoleToolBar
	case driver.RoleComboBox:
		return atspiRoleComboBox
	case driver.RoleMenu:
		return atspiRoleMenu
	case driver.RoleMenuBar:
		return atspiRoleMenuBar
	case driver.RoleMenuItem:
		return atspiRoleMenuItem
	case driver.RoleMenuItemCheckBox:
		return atspiRoleCheckMenuItem
	case driver.RoleMenuItemRadio:
		return atspiRoleRadioMenuItem
	case driver.RoleHeading:
		return atspiRoleHeading
	case driver.RoleForm:
		return atspiRoleForm
	case driver.RoleArticle:
		return atspiRoleArticle
	case driver.RoleNavigation, driver.RoleRegion, driver.RoleSearch, driver.RoleMain,
		driver.RoleBanner, driver.RoleContentInfo, driver.RoleComplementary:
		return atspiRoleLandmark
	case driver.RoleLog:
		return atspiRoleLog
	case driver.RoleTimer:
		return atspiRoleTimer
	case driver.RoleDeletion:
		return atspiRoleContentDeletion
	case driver.RoleInsertion:
		return atspiRoleContentInsertion
	case driver.RoleAlert:
		return atspiRoleAlert
	default:
		return atspiRolePanel
	}
}

var atspiRoleNames = map[uint32]string{
	atspiRoleApplication: "application", atspiRoleFrame: "frame",
	atspiRolePushButton: "push button", atspiRoleToggleButton: "toggle button",
	atspiRoleCheckBox: "check box", atspiRoleCheckMenuItem: "check menu item",
	atspiRoleRadioButton: "radio button", atspiRoleRadioMenuItem: "radio menu item",
	atspiRoleSwitch: "switch", atspiRoleText: "text", atspiRolePasswordText: "password text",
	atspiRoleLabel: "label", atspiRoleLink: "link", atspiRoleImage: "image",
	atspiRoleSlider: "slider", atspiRoleSpinButton: "spin button",
	atspiRoleProgressBar: "progress bar", atspiRoleLevelBar: "level bar",
	atspiRoleComboBox: "combo box", atspiRoleList: "list", atspiRoleListItem: "list item",
	atspiRoleScrollPane: "scroll pane", atspiRoleSeparator: "separator",
	atspiRoleSplitPane: "split pane", atspiRoleStatusBar: "status bar",
	atspiRoleTabList: "page tab list", atspiRoleTab: "page tab",
	atspiRoleTable: "table", atspiRoleTreeTable: "tree table",
	atspiRoleTableRow: "table row", atspiRoleTableCell: "table cell",
	atspiRoleColumnHeader: "column header", atspiRoleRowHeader: "row header",
	atspiRoleTree: "tree", atspiRoleTreeItem: "tree item",
	atspiRoleMenuBar: "menu bar", atspiRoleMenu: "menu",
	atspiRolePopupMenu: "popup menu", atspiRoleMenuItem: "menu item",
	atspiRoleToolBar: "tool bar", atspiRoleToolTip: "tool tip",
	atspiRoleHeading: "heading", atspiRoleForm: "form", atspiRoleArticle: "article",
	atspiRoleLandmark: "landmark", atspiRoleLog: "log", atspiRoleTimer: "timer",
	atspiRoleContentDeletion: "content deletion", atspiRoleContentInsertion: "content insertion",
	atspiRoleDialog: "dialog", atspiRoleAlert: "alert",
}

func atspiRoleName(role uint32) string {
	if name, ok := atspiRoleNames[role]; ok {
		return name
	}
	return "panel"
}

func atspiStatesBitset(
	role driver.AccessRole,
	st driver.AccessStates,
	focused, isFrame bool,
	hasPopup driver.AccessPopup,
	autoComplete driver.AccessAutoComplete,
) []uint32 {
	var bits [2]uint32
	set := func(state uint) {
		if state < 64 {
			bits[state/32] |= 1 << (state % 32)
		}
	}
	// Standard AT-SPI2 state enum values (verified directly against atspi-constants.h).
	const (
		stateActive                 = 1
		stateBusy                   = 3
		stateChecked                = 4
		stateEditable               = 7
		stateEnabled                = 8
		stateExpandable             = 9
		stateExpanded               = 10
		stateFocusable              = 11
		stateFocused                = 12
		stateHorizontal             = 14
		stateMultiLine              = 17
		stateMultiselectable        = 18
		stateSelectable             = 22
		stateSelected               = 23
		stateSensitive              = 24
		stateShowing                = 25
		stateSingleLine             = 26
		stateVertical               = 29
		stateVisible                = 30
		stateIndeterminate          = 32
		stateInvalidEntry           = 36
		stateSupportsAutocompletion = 37
		stateCheckable              = 41
		stateHasPopup               = 42
		stateReadOnly               = 43
	)

	if st&driver.AccessDisabled == 0 {
		set(stateEnabled)
		set(stateSensitive)
	}
	if st&driver.AccessOffscreen == 0 {
		set(stateVisible)
		set(stateShowing)
	}
	if isFrame {
		set(stateActive)
		return bits[:]
	}
	switch role {
	case driver.RoleCheckBox, driver.RoleRadio, driver.RoleSwitch,
		driver.RoleMenuItemCheckBox, driver.RoleMenuItemRadio, driver.RoleToggleButton:
		set(stateCheckable)
	}
	if st&driver.AccessFocusable != 0 {
		set(stateFocusable)
	}
	if focused {
		set(stateFocused)
	}
	if st&driver.AccessChecked != 0 {
		set(stateChecked)
	}
	if st&driver.AccessMixed != 0 {
		set(stateIndeterminate)
	}
	if st&driver.AccessSelectable != 0 {
		set(stateSelectable)
	}
	if st&driver.AccessSelected != 0 {
		set(stateSelected)
	}
	if st&driver.AccessMultiselectable != 0 {
		set(stateMultiselectable)
	}
	if st&driver.AccessExpandable != 0 {
		set(stateExpandable)
	}
	if st&driver.AccessExpanded != 0 {
		set(stateExpanded)
	}
	if st&driver.AccessMultiline != 0 {
		set(stateMultiLine)
	} else if role == driver.RoleTextField {
		set(stateSingleLine)
	}
	if st&driver.AccessReadOnly != 0 {
		set(stateReadOnly)
	} else if role == driver.RoleTextField && st&driver.AccessDisabled == 0 {
		set(stateEditable)
	}
	if st&driver.AccessInvalid != 0 {
		set(stateInvalidEntry)
	}
	if hasPopup != driver.PopupNone {
		set(stateHasPopup)
	}
	if autoComplete != driver.AutoCompleteNone {
		set(stateSupportsAutocompletion)
	}
	if st&driver.AccessVertical != 0 {
		set(stateVertical)
	}
	if st&driver.AccessHorizontal != 0 {
		set(stateHorizontal)
	}
	if st&driver.AccessBusy != 0 {
		set(stateBusy)
	}
	return bits[:]
}
