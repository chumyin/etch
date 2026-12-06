//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"fmt"
	"maps"
	"strings"

	"github.com/godbus/dbus/v5"

	"github.com/ekesti/etch/internal/os/driver"
)

type dbusMenuLayout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type dbusMenuGroupProp struct {
	ID    int32
	Props map[string]dbus.Variant
}

type dbusMenuRemovedProp struct {
	ID    int32
	Names []string
}

type dbusMenuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

type trayMenuNode struct {
	dbusID   int32
	itemID   int
	props    map[string]dbus.Variant
	children []int32
}

func (t *Tray) menuObjectPathLocked() dbus.ObjectPath {
	if t.hasMenu {
		return dbusMenuObjectPath
	}
	return dbus.ObjectPath("/NO_DBUSMENU")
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
	var (
		updated []dbusMenuGroupProp
		removed []dbusMenuRemovedProp
	)
	for _, node := range t.menuNodes {
		if node.dbusID == 0 || node.itemID != item.ID {
			continue
		}
		next := menuItemProps(item, len(node.children) > 0)
		var rem []string
		for k := range node.props {
			if _, ok := next[k]; !ok {
				rem = append(rem, k)
			}
		}
		node.props = next
		updated = append(updated, dbusMenuGroupProp{
			ID:    node.dbusID,
			Props: maps.Clone(next),
		})
		if len(rem) > 0 {
			removed = append(removed, dbusMenuRemovedProp{ID: node.dbusID, Names: rem})
		}
	}
	conn := t.conn
	if len(updated) > 0 {
		t.menuRev++
	}
	t.mu.Unlock()

	if conn != nil && len(updated) > 0 {
		if removed == nil {
			removed = []dbusMenuRemovedProp{}
		}
		_ = conn.Emit(dbusMenuObjectPath, dbusMenuIface+".ItemsPropertiesUpdated", updated, removed)
	}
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

		hasChildren := it.Submenu != nil && len(it.Submenu.Items) > 0
		node := &trayMenuNode{
			dbusID: id,
			itemID: it.ID,
			props:  menuItemProps(it, hasChildren),
		}
		if hasChildren {
			node.children = t.buildMenuChildrenLocked(it.Submenu.Items, prevByItem, used)
		}
		t.menuNodes[id] = node
		ids = append(ids, id)
	}
	return ids
}

func menuItemProps(it *driver.MenuItem, hasChildren bool) map[string]dbus.Variant {
	props := map[string]dbus.Variant{
		"visible": dbus.MakeVariant(it.Visible),
		"enabled": dbus.MakeVariant(it.Enabled),
	}
	if it.Type == driver.MenuItemSeparator {
		props["type"] = dbus.MakeVariant("separator")
	} else {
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
	if hasChildren {
		props["children-display"] = dbus.MakeVariant("submenu")
	}
	return props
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
		return maps.Clone(props)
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

func (t *Tray) menuClickTargetLocked(id int32) (itemID int, exists bool) {
	node, ok := t.menuNodes[id]
	if !ok {
		return 0, false
	}
	if v, has := node.props["enabled"]; has {
		if en, isBool := toBool(v); isBool && !en {
			return 0, true
		}
	}
	return node.itemID, true
}

func (t *Tray) menuEvent(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	t.mu.Lock()
	itemID, _ := t.menuClickTargetLocked(id)
	t.mu.Unlock()
	if itemID != 0 && t.onMenuClick != nil {
		t.runMain(func() { t.onMenuClick(itemID) })
	}
	return nil
}

func (t *Tray) menuEventGroup(events []dbusMenuEvent) ([]int32, *dbus.Error) {
	missing := []int32{}
	var clicks []int
	t.mu.Lock()
	for _, ev := range events {
		itemID, exists := t.menuClickTargetLocked(ev.ID)
		if !exists {
			missing = append(missing, ev.ID)
			continue
		}
		if ev.EventID == "clicked" && itemID != 0 {
			clicks = append(clicks, itemID)
		}
	}
	t.mu.Unlock()

	if t.onMenuClick != nil {
		for _, id := range clicks {
			t.runMain(func() { t.onMenuClick(id) })
		}
	}
	return missing, nil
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

const dbusMenuIntrospectXML = "<node>\n" + dbusStandardIntrospectXML + `  <interface name="com.canonical.dbusmenu">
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
