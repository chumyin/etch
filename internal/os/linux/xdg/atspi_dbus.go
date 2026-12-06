//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"fmt"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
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

func sameNameMethods(names ...string) map[string]string {
	m := make(map[string]string, len(names))
	for _, n := range names {
		m[n] = n
	}
	return m
}

func dbusPropLookup(iface, prop string, props map[string]dbus.Variant) (dbus.Variant, *dbus.Error) {
	v, ok := props[prop]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property %s.%s", iface, prop))
	}
	return v, nil
}

func (a *ATSPI) nullRef() atspiRef {
	return atspiRef{BusName: a.busName, Path: "/org/a11y/atspi/null"}
}

func (a *ATSPI) exportRoot(conn *dbus.Conn) error {
	// Export Application root at /org/a11y/atspi/accessible/root.
	rootExports := []struct {
		iface   string
		methods map[string]any
	}{
		{atspiAccessIface, map[string]any{
			"GetRole":              func() (uint32, *dbus.Error) { return atspiRoleApplication, nil },
			"GetRoleName":          func() (string, *dbus.Error) { return "application", nil },
			"GetLocalizedRoleName": func() (string, *dbus.Error) { return "application", nil },
			"GetState":             func() ([]uint32, *dbus.Error) { return []uint32{0, 0}, nil },
			"GetAttributes":        func() (map[string]string, *dbus.Error) { return map[string]string{}, nil },
			"GetIndexInParent":     func() (int32, *dbus.Error) { return -1, nil },
			"GetChildAtIndex":      a.rootGetChildAtIndex,
			"GetChildren":          a.rootGetChildren,
			"GetInterfaces":        func() ([]string, *dbus.Error) { return []string{atspiAccessIface, atspiAppIface}, nil },
		}},
		{dbusPropsIface, map[string]any{
			"Get": func(iface, prop string) (dbus.Variant, *dbus.Error) {
				return dbusPropLookup(iface, prop, a.rootProps(iface))
			},
			"GetAll": func(iface string) (map[string]dbus.Variant, *dbus.Error) { return a.rootProps(iface), nil },
		}},
	}
	for _, exp := range rootExports {
		if err := conn.ExportMethodTable(exp.methods, atspiAppRootPath, exp.iface); err != nil {
			return err
		}
	}

	// Export dynamic subtree handler for all windows and nodes under atspiPrefix.
	node := &atspiSubtree{a: a}
	subtreeExports := []struct {
		iface   string
		methods map[string]string
	}{
		{atspiAccessIface, sameNameMethods(
			"GetRole", "GetRoleName", "GetLocalizedRoleName",
			"GetState", "GetAttributes", "GetIndexInParent",
			"GetChildAtIndex", "GetChildren", "GetInterfaces",
		)},
		{dbusPropsIface, map[string]string{
			"PropGet": "Get", "PropGetAll": "GetAll", "PropSet": "Set",
		}},
		{atspiCompIface, sameNameMethods(
			"GetExtents", "GetPosition", "GetSize", "GrabFocus", "ScrollTo",
		)},
		{atspiActionIface, map[string]string{
			"DoAction":             "DoAction",
			"GetActionName":        "GetName",
			"GetActionDescription": "GetDescription",
			"GetKeyBinding":        "GetKeyBinding",
			"GetActions":           "GetActions",
		}},
		{atspiTextIface, sameNameMethods(
			"GetText", "GetCharacterCount", "GetCaretOffset", "SetCaretOffset",
		)},
	}
	for _, exp := range subtreeExports {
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

// atspiSubtree serves dynamic window/node D-Bus calls under atspiPrefix.
type atspiSubtree struct{ a *ATSPI }

func (s *atspiSubtree) lookupLocked(msg dbus.Message) (*atspiWindow, *driver.AccessNode, uint64, bool) {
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
	n := w.node(nid)
	if n == nil {
		return nil, nil, 0, false
	}
	return w, n, wid, true
}

func (s *atspiSubtree) GetRole(msg dbus.Message) (uint32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookupLocked(msg)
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
	w, n, _, ok := s.lookupLocked(msg)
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
	_, n, _, ok := s.lookupLocked(msg)
	if !ok || n == nil {
		return map[string]string{}, nil
	}
	return atspiNodeAttributes(n), nil
}

func (s *atspiSubtree) GetIndexInParent(msg dbus.Message) (int32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, wid, ok := s.lookupLocked(msg)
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
	w, n, wid, ok := s.lookupLocked(msg)
	if !ok || idx < 0 {
		return s.a.nullRef(), nil
	}
	kids := w.childIDs(n)
	if int(idx) >= len(kids) {
		return s.a.nullRef(), nil
	}
	return atspiRef{BusName: s.a.busName, Path: s.a.nodePath(wid, kids[idx])}, nil
}

func (s *atspiSubtree) GetChildren(msg dbus.Message) ([]atspiRef, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, wid, ok := s.lookupLocked(msg)
	if !ok {
		return []atspiRef{}, nil
	}
	kids := w.childIDs(n)
	out := make([]atspiRef, len(kids))
	for i, cid := range kids {
		out[i] = atspiRef{BusName: s.a.busName, Path: s.a.nodePath(wid, cid)}
	}
	return out, nil
}

func (s *atspiSubtree) GetInterfaces(msg dbus.Message) ([]string, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookupLocked(msg)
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
	return dbusPropLookup(iface, prop, all)
}

func (s *atspiSubtree) PropSet(msg dbus.Message, iface, prop string, val dbus.Variant) *dbus.Error {
	if iface != atspiValueIface || prop != "CurrentValue" {
		return dbus.MakeFailedError(fmt.Errorf("property %s.%s is read-only", iface, prop))
	}
	f, ok := toFloat64(val)
	if !ok {
		return dbus.MakeFailedError(fmt.Errorf("property %s.%s is read-only", iface, prop))
	}

	s.a.mu.RLock()
	w, n, _, found := s.lookupLocked(msg)
	var (
		fn      func(driver.SurfaceEvent)
		id      uint64
		now     float64
		actions driver.AccessActions
	)
	if found && n != nil {
		fn, id, now, actions = w.onAction, n.ID, n.Now, n.Actions
	}
	s.a.mu.RUnlock()

	if found && n != nil {
		switch {
		case actions&driver.ActionSetValue != 0:
			s.a.dispatchAction(fn, id, driver.AccessSetValue, strconv.FormatFloat(f, 'f', -1, 64))
			return nil
		case f > now && actions&driver.ActionIncrement != 0:
			s.a.dispatchAction(fn, id, driver.AccessIncrement, "")
			return nil
		case f < now && actions&driver.ActionDecrement != 0:
			s.a.dispatchAction(fn, id, driver.AccessDecrement, "")
			return nil
		}
	}
	return dbus.MakeFailedError(fmt.Errorf("property %s.%s is read-only", iface, prop))
}

func (s *atspiSubtree) PropGetAll(msg dbus.Message, iface string) (map[string]dbus.Variant, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	w, n, wid, ok := s.lookupLocked(msg)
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
			"ChildCount":   dbus.MakeVariant(int32(len(w.childIDs(nil)))),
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
		props["ChildCount"] = dbus.MakeVariant(int32(len(w.childIDs(n))))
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
	_, n, _, ok := s.lookupLocked(msg)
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

func (s *atspiSubtree) dispatchNodeAction(msg dbus.Message, act driver.AccessActionKind) bool {
	s.a.mu.RLock()
	w, n, _, ok := s.lookupLocked(msg)
	var (
		fn func(driver.SurfaceEvent)
		id uint64
	)
	if ok && n != nil {
		fn, id = w.onAction, n.ID
	}
	s.a.mu.RUnlock()
	return s.a.dispatchAction(fn, id, act, "")
}

func (s *atspiSubtree) GrabFocus(msg dbus.Message) (bool, *dbus.Error) {
	return s.dispatchNodeAction(msg, driver.AccessFocus), nil
}

func (s *atspiSubtree) ScrollTo(msg dbus.Message, scrollType uint32) (bool, *dbus.Error) {
	return s.dispatchNodeAction(msg, driver.AccessScrollIntoView), nil
}

func (s *atspiSubtree) DoAction(msg dbus.Message, index int32) (bool, *dbus.Error) {
	if index != 0 {
		return false, nil
	}
	return s.dispatchNodeAction(msg, driver.AccessPress), nil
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
	_, n, _, ok := s.lookupLocked(msg)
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
	_, n, _, ok := s.lookupLocked(msg)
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
	_, n, _, ok := s.lookupLocked(msg)
	if !ok || n == nil {
		return 0, nil
	}
	return int32(utf8.RuneCountInString(n.Value)), nil
}

func (s *atspiSubtree) GetCaretOffset(msg dbus.Message) (int32, *dbus.Error) {
	s.a.mu.RLock()
	defer s.a.mu.RUnlock()
	_, n, _, ok := s.lookupLocked(msg)
	if !ok || n == nil {
		return 0, nil
	}
	return int32(n.SelEnd), nil
}

func (*atspiSubtree) SetCaretOffset(msg dbus.Message, off int32) (bool, *dbus.Error) {
	return false, nil
}
