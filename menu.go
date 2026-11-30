package etch

import (
	"bytes"
	"image/png"
	"runtime"
	"slices"
	"strings"
	"sync"
	"weak"

	"github.com/ekesti/etch/internal/host"
	"github.com/ekesti/etch/internal/platform"
)

// MenuItemType is the kind of a menu item.
type MenuItemType string

// Menu item kinds. The type is inferred when empty: items with a Submenu are
// submenus, everything else is a normal item.
const (
	MenuItemNormal    MenuItemType = "normal"
	MenuItemSeparator MenuItemType = "separator"
	MenuItemSubmenu   MenuItemType = "submenu"
	MenuItemCheckbox  MenuItemType = "checkbox"
	MenuItemRadio     MenuItemType = "radio"
)

// BadgeAlignment is where an item's badge sits in the column the badges of
// its menu share (macOS).
type BadgeAlignment string

const (
	BadgeAlignLeft   BadgeAlignment = "left"
	BadgeAlignCenter BadgeAlignment = "center"
	BadgeAlignRight  BadgeAlignment = "right" // the default
)

// BadgeShape is the background behind a badge.
type BadgeShape string

const (
	BadgeShapeSquare  BadgeShape = "square"
	BadgeShapeRounded BadgeShape = "rounded"
	BadgeShapePill    BadgeShape = "pill"
)

// menuColor parses a badge color, nil for empty or invalid.
func menuColor(s string) *platform.Color {
	if s == "" || strings.TrimSpace(s) == "" {
		return nil
	}
	c, err := parseColor(s)
	if err != nil {
		return nil
	}
	return &c
}

// MenuRole gives a menu item a predefined behavior, label and accelerator.
type MenuRole string

// Menu roles. Roles marked (macOS) are ignored elsewhere.
const (
	RoleUndo               MenuRole = "undo"
	RoleRedo               MenuRole = "redo"
	RoleCut                MenuRole = "cut"
	RoleCopy               MenuRole = "copy"
	RolePaste              MenuRole = "paste"
	RolePasteAndMatchStyle MenuRole = "pasteAndMatchStyle"
	RoleDelete             MenuRole = "delete"
	RoleSelectAll          MenuRole = "selectAll"
	RoleToggleFullScreen   MenuRole = "togglefullscreen"
	RoleMinimize           MenuRole = "minimize"
	RoleZoom               MenuRole = "zoom"
	RoleClose              MenuRole = "close"
	// Documents (NewDocuments): they act on the focused window's
	// document, and New and Open on the app's first kind of documents.
	RoleNew           MenuRole = "new"
	RoleOpen          MenuRole = "open"
	RoleOpenRecent    MenuRole = "openRecent" // submenu of the recent documents
	RoleSave          MenuRole = "save"
	RoleSaveAs        MenuRole = "saveAs"
	RoleDuplicate     MenuRole = "duplicate"
	RoleRename        MenuRole = "rename"
	RoleMoveTo        MenuRole = "moveTo"
	RoleRevert        MenuRole = "revert"
	RoleQuit          MenuRole = "quit"
	RoleAbout         MenuRole = "about"         // (macOS)
	RoleHide          MenuRole = "hide"          // (macOS)
	RoleHideOthers    MenuRole = "hideOthers"    // (macOS)
	RoleUnhide        MenuRole = "unhide"        // (macOS)
	RoleFront         MenuRole = "front"         // (macOS)
	RoleServices      MenuRole = "services"      // (macOS) submenu
	RoleStartSpeaking MenuRole = "startSpeaking" // (macOS)
	RoleStopSpeaking  MenuRole = "stopSpeaking"  // (macOS)
	RoleWindow        MenuRole = "window"        // submenu listing open windows (macOS)
	RoleHelp          MenuRole = "help"          // submenu with the search field (macOS)
	RoleAppMenu       MenuRole = "appMenu"       // default application menu
	RoleFileMenu      MenuRole = "fileMenu"      // default File menu
	RoleEditMenu      MenuRole = "editMenu"      // default Edit menu
	RoleViewMenu      MenuRole = "viewMenu"      // default View menu
	RoleWindowMenu    MenuRole = "windowMenu"    // default Window menu
	// The Format menu's roles format the selection of a rich text editor
	// of native UI (ui/richtext), or of an editable web page.
	RoleBold          MenuRole = "bold"
	RoleItalic        MenuRole = "italic"
	RoleUnderline     MenuRole = "underline"
	RoleStrikethrough MenuRole = "strikethrough"
	RoleAlignLeft     MenuRole = "alignLeft"
	RoleAlignCenter   MenuRole = "alignCenter"
	RoleAlignRight    MenuRole = "alignRight"
	RoleFormatMenu    MenuRole = "formatMenu" // default Format menu
)

// MenuItem is an entry of a Menu. Fill in the exported fields to build a
// menu template; after the item has been added to a menu, change its state
// with the Set methods so native menus update.
type MenuItem struct {
	// ID identifies the item for Menu.ItemByID.
	ID    string
	Label string
	Type  MenuItemType
	// Role gives the item a predefined behavior; Label and Accelerator
	// default to the role's.
	Role MenuRole
	// Accelerator is a keyboard shortcut such as "CmdOrCtrl+Shift+N".
	Accelerator string
	Disabled    bool
	Hidden      bool
	// Checked is the state of checkbox and radio items. It is toggled
	// before Click is called.
	Checked bool
	// KeepOpen keeps the menu open when the item is chosen (macOS): the
	// item's menu and the menu above it stay up, so choosing a node or
	// starting a test can show its state change without reopening the
	// menus. macOS draws such an item itself, with its label, badge and
	// check mark; items with a submenu, and menus elsewhere, are not
	// affected.
	KeepOpen bool
	ToolTip  string
	// Icon is an image shown beside the label (see NewMenuIcon), nil for
	// none.
	Icon *MenuIcon
	// Subtitle is a second, smaller line under the label: macOS 14 and
	// browsers show it so, and earlier macOS, Windows and Linux after the
	// label, as "Label — Subtitle".
	Subtitle string
	// Badge is text at the trailing edge of the item, such as a count or a
	// latency. macOS puts the badges of a menu in a column after its longest
	// label, aligned as BadgeAlign says, and draws them in a
	// monospaced-digit font; other platforms show the badge after the label
	// and subtitle.
	Badge string
	// BadgeAlign is where Badge sits in that column: BadgeAlignLeft,
	// BadgeAlignCenter, or BadgeAlignRight (the default).
	BadgeAlign BadgeAlignment
	// BadgeShape draws a background behind Badge: BadgeShapeSquare,
	// BadgeShapeRounded or BadgeShapePill. The zero value draws none.
	// macOS system-drawn items show a square background; KeepOpen items
	// round it as asked. Other platforms ignore it.
	BadgeShape BadgeShape
	// BadgeColor is the badge background, as a CSS color (see Window
	// BackgroundColor). Empty uses the system's subtle background.
	BadgeColor string
	// BadgeTextColor is the badge text color, as a CSS color, with or
	// without a background. Empty picks white or black for contrast with
	// BadgeColor, or the menu's color when there is none.
	BadgeTextColor string
	// Swatch is the color the item stands for in a Palette, as a CSS
	// color; empty for none.
	Swatch string
	// Palette shows Submenu as a row of its items' Swatch colors in place
	// of the item, where the menus draw one (macOS); elsewhere it is a
	// submenu as any other.
	Palette bool
	Submenu []*MenuItem
	// Click is called on the main thread when the item is chosen. On Linux
	// and Windows, win is the window whose menu bar or context menu was
	// chosen. Other menus use the focused window, which may be nil.
	Click func(item *MenuItem, win *Window)

	uid    int
	parent *Menu
	sub    *Menu
	// roleLabel is the label the item took from its role, which says it
	// in the language the app shows for as long as the app gives the item
	// no label of its own (relabelMenus).
	roleLabel string
}

// Menu is a list of menu items used as application menu, window menu,
// context menu or tray menu.
type Menu struct {
	items []*MenuItem
	// transient is set on the menu of a ContextMenuEvent, which shows
	// once as it is when the listeners return: changing it re-installs
	// no menus.
	transient bool
}

// Separator returns a separator item.
func Separator() *MenuItem { return &MenuItem{Type: MenuItemSeparator} }

// menuMu guards the state of all menus and items.
var menuMu sync.Mutex

var menuItems struct {
	next int
	byID map[int]weak.Pointer[MenuItem]
}

// NewMenu builds a menu from a template:
//
//	menu := etch.NewMenu([]*etch.MenuItem{
//		{Role: etch.RoleAppMenu},
//		{Label: "File", Submenu: []*etch.MenuItem{
//			{Label: "New Window", Accelerator: "CmdOrCtrl+N", Click: newWindow},
//			etch.Separator(),
//			{Role: etch.RoleClose},
//		}},
//		{Role: etch.RoleEditMenu},
//	})
func NewMenu(items []*MenuItem) *Menu {
	m := &Menu{}
	menuMu.Lock()
	for _, it := range items {
		m.items = append(m.items, prepareItem(it, m))
	}
	menuMu.Unlock()
	return m
}

// Items returns the items of the menu.
func (m *Menu) Items() []*MenuItem {
	menuMu.Lock()
	defer menuMu.Unlock()
	return append([]*MenuItem(nil), m.items...)
}

// Append adds items at the end of the menu.
func (m *Menu) Append(items ...*MenuItem) {
	menuMu.Lock()
	for _, it := range items {
		m.items = append(m.items, prepareItem(it, m))
	}
	menuMu.Unlock()
	m.refresh()
}

// Insert adds item at position pos.
func (m *Menu) Insert(pos int, item *MenuItem) {
	menuMu.Lock()
	pos = min(max(pos, 0), len(m.items))
	m.items = append(m.items[:pos], append([]*MenuItem{prepareItem(item, m)}, m.items[pos:]...)...)
	menuMu.Unlock()
	m.refresh()
}

// Remove removes the items with these IDs from the menu and its
// submenus, as the web view's items of a page's context menu
// (ContextMenuEvent):
//
//	e.Menu.Remove(etch.ContextMenuReload, etch.ContextMenuInspect)
func (m *Menu) Remove(ids ...string) {
	menuMu.Lock()
	m.remove(ids)
	menuMu.Unlock()
	m.refresh()
}

func (m *Menu) remove(ids []string) {
	m.items = slices.DeleteFunc(m.items, func(it *MenuItem) bool { return it.ID != "" && slices.Contains(ids, it.ID) })
	for _, it := range m.items {
		if it.sub != nil {
			it.sub.remove(ids)
		}
	}
}

// refresh re-installs the menus in use after m's items changed.
func (m *Menu) refresh() {
	if !m.transient {
		refreshMenus()
	}
}

// ItemByID finds an item by ID in the menu and its submenus.
func (m *Menu) ItemByID(id string) *MenuItem {
	menuMu.Lock()
	defer menuMu.Unlock()
	return m.itemByID(id)
}

func (m *Menu) itemByID(id string) *MenuItem {
	for _, it := range m.items {
		if it.ID == id {
			return it
		}
		if it.sub != nil {
			if found := it.sub.itemByID(id); found != nil {
				return found
			}
		}
	}
	return nil
}

// Popup shows the menu as a context menu at the mouse position over win.
// It returns once the menu is closed.
func (m *Menu) Popup(win *Window) {
	needsApp("Menu.Popup")
	m.popup(win, nil, false)
}

// PopupAt shows the menu as a context menu at a position relative to the
// top-left corner of win's page area.
func (m *Menu) PopupAt(win *Window, x, y int) {
	needsApp("Menu.PopupAt")
	m.popup(win, &platform.Point{X: x, Y: y}, false)
}

// popup shows the menu at pos, laid out right to left with rtl, as those of
// native UI laid out so.
func (m *Menu) popup(win *Window, pos *platform.Point, rtl bool) {
	snap := m.snapshot()
	snap.RightToLeft = rtl
	onMain(func() {
		var n platform.Window
		if win != nil {
			n = win.native
		}
		backend().PopupMenu(snap, n, pos)
	})
	runtime.KeepAlive(m)
}

// SetEnabled enables or disables the item.
func (it *MenuItem) SetEnabled(v bool) { it.update(func() { it.Disabled = !v }) }

// IsEnabled reports whether the item is enabled.
func (it *MenuItem) IsEnabled() bool { return !it.get(func() bool { return it.Disabled }) }

// SetVisible shows or hides the item.
func (it *MenuItem) SetVisible(v bool) { it.update(func() { it.Hidden = !v }) }

// IsVisible reports whether the item is visible.
func (it *MenuItem) IsVisible() bool { return !it.get(func() bool { return it.Hidden }) }

// SetChecked checks or unchecks a checkbox or radio item.
func (it *MenuItem) SetChecked(v bool) {
	it.update(func() {
		if v && it.Type == MenuItemRadio {
			it.uncheckRadioSiblings()
		}
		it.Checked = v
	})
}

// IsChecked reports whether a checkbox or radio item is checked.
func (it *MenuItem) IsChecked() bool { return it.get(func() bool { return it.Checked }) }

// SetLabel changes the label of the item.
func (it *MenuItem) SetLabel(label string) { it.update(func() { it.Label = label }) }

// SetBadge changes the badge of the item, empty to remove it.
func (it *MenuItem) SetBadge(badge string) { it.update(func() { it.Badge = badge }) }

// SetBadgeAlign changes where the badge sits in the menu's badge column:
// BadgeAlignLeft, BadgeAlignCenter or BadgeAlignRight (the default).
func (it *MenuItem) SetBadgeAlign(align BadgeAlignment) {
	it.update(func() { it.BadgeAlign = align })
}

// SetBadgeShape draws a background behind the badge: BadgeShapeSquare,
// BadgeShapeRounded, BadgeShapePill, or "" for none.
func (it *MenuItem) SetBadgeShape(shape BadgeShape) {
	it.update(func() { it.BadgeShape = shape })
}

// SetBadgeColor changes the badge background, as a CSS color; "" uses the
// system's subtle background.
func (it *MenuItem) SetBadgeColor(color string) {
	it.update(func() { it.BadgeColor = color })
}

// SetBadgeTextColor changes the badge text color, as a CSS color; "" picks
// white or black for contrast with BadgeColor.
func (it *MenuItem) SetBadgeTextColor(color string) {
	it.update(func() { it.BadgeTextColor = color })
}

// SetAccelerator changes the keyboard shortcut of the item.
func (it *MenuItem) SetAccelerator(acc string) { it.update(func() { it.Accelerator = acc }) }

// SetSubtitle changes the second line of the item; "" removes it.
func (it *MenuItem) SetSubtitle(subtitle string) { it.update(func() { it.Subtitle = subtitle }) }

// SetIcon replaces the image beside the label; nil removes it.
func (it *MenuItem) SetIcon(icon *MenuIcon) { it.update(func() { it.Icon = icon }) }

func (it *MenuItem) get(fn func() bool) bool {
	menuMu.Lock()
	defer menuMu.Unlock()
	return fn()
}

func (it *MenuItem) update(fn func()) {
	menuMu.Lock()
	fn()
	if it.uid == 0 {
		menuMu.Unlock()
		return
	}
	if it.Type != MenuItemRadio || it.parent == nil {
		snap := it.snapshotLocked()
		menuMu.Unlock()
		postMain(func() { backend().UpdateMenuItem(snap) })
		return
	}
	snaps := []*platform.MenuItem{it.snapshotLocked()}
	for _, s := range it.radioGroup() {
		if s != it {
			snaps = append(snaps, s.snapshotLocked())
		}
	}
	menuMu.Unlock()
	postMain(func() {
		for _, s := range snaps {
			backend().UpdateMenuItem(s)
		}
	})
}

// radioGroup returns the run of adjacent radio items containing it.
func (it *MenuItem) radioGroup() []*MenuItem {
	items := it.parent.items
	idx := -1
	for i, x := range items {
		if x == it {
			idx = i
			break
		}
	}
	if idx < 0 {
		return []*MenuItem{it}
	}
	start, end := idx, idx
	for start > 0 && items[start-1].Type == MenuItemRadio {
		start--
	}
	for end < len(items)-1 && items[end+1].Type == MenuItemRadio {
		end++
	}
	return items[start : end+1]
}

func (it *MenuItem) uncheckRadioSiblings() {
	if it.parent == nil {
		return
	}
	for _, s := range it.radioGroup() {
		s.Checked = false
	}
}

// prepareItem registers an item and expands its role. menuMu must be held.
func prepareItem(it *MenuItem, parent *Menu) *MenuItem {
	it.parent = parent
	if it.uid == 0 {
		if menuItems.byID == nil {
			menuItems.byID = map[int]weak.Pointer[MenuItem]{}
		}
		menuItems.next++
		it.uid = menuItems.next
		menuItems.byID[it.uid] = weak.Make(it)
		if len(menuItems.byID) > 256 && len(menuItems.byID)&255 == 0 {
			for id, wp := range menuItems.byID {
				if wp.Value() == nil {
					delete(menuItems.byID, id)
				}
			}
		}
	}
	if it.Role != "" {
		label, accel := roleDefaults(it.Role)
		if it.Label == "" {
			it.Label, it.roleLabel = label, label
		}
		if it.Accelerator == "" {
			it.Accelerator = accel
		}
		if it.Submenu == nil {
			it.Submenu = roleSubmenu(it.Role)
		}
		if runtime.GOOS != "darwin" && macOnlyRoles[it.Role] {
			it.Hidden = true
		}
	}
	if it.Type == "" {
		it.Type = MenuItemNormal
		if it.Submenu != nil {
			it.Type = MenuItemSubmenu
		}
	}
	if it.Submenu != nil {
		sub := &Menu{}
		for _, child := range it.Submenu {
			sub.items = append(sub.items, prepareItem(child, sub))
		}
		it.sub = sub
	}
	return it
}

// MenuIcon is an image a menu item shows beside its label, made once and
// given to any number of items (MenuItem.Icon, SetIcon).
type MenuIcon struct{ p *platform.MenuIcon }

// PlatformMenuIcon returns what the icon shows, for the items of package
// ui's menus (ui.MenuItem.Icon), nil for a nil icon.
func (m *MenuIcon) PlatformMenuIcon() *platform.MenuIcon {
	if m == nil {
		return nil
	}
	return m.p
}

// NewMenuIcon makes an icon for menu items of a PNG image, which it copies.
// The image is shown in its own colors, as a flag; with template, it is a
// black and transparent image shown in the color of the menu's text, white
// in a dark menu and on the highlight, as macOS tints template images
// (Linux shows it as it is). It returns an error for data that is not a
// PNG image.
//
// The image fits a box of 16 by 16 points, keeping its aspect: give it at
// least 32 by 32 pixels, for high-resolution displays. A checkbox or radio
// item shows its check as well. Etch decodes each image once, however many
// items show it and however often their menus open or are made again, and
// frees what it made of it once neither the app nor a menu holds the icon.
//
// macOS shows icons on every menu. The menu bars of Windows and Linux show
// none on their own items, only in their menus. Windows 10 draws an icon in
// the column of checks: a checked item shows its icon framed as checked.
// On Linux, a tray icon's menu shows icons where the panel does, as GNOME
// Shell's AppIndicator extension and KDE Plasma.
func NewMenuIcon(data []byte, template bool) (*MenuIcon, error) {
	if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	menuMu.Lock()
	defer menuMu.Unlock()
	return &MenuIcon{menuIcon(data, template)}, nil
}

// menuIcons are the images of menu items by their hash, so that icons of
// the same image share what the backend makes of it, which it makes once,
// even as an app makes its icons again. menuMu guards it.
var menuIcons map[uint64]weak.Pointer[platform.MenuIcon]

// menuIcon returns the icon of an image, shared with the items that show
// the same. menuMu must be held.
func menuIcon(data []byte, template bool) *platform.MenuIcon {
	h := uint64(14695981039346656037) // FNV-1a
	for _, c := range data {
		h = (h ^ uint64(c)) * 1099511628211
	}
	if template {
		h = ^h
	}
	if ic := menuIcons[h].Value(); ic != nil && ic.Template == template && bytes.Equal(ic.PNG, data) {
		return ic
	}
	if menuIcons == nil {
		menuIcons = map[uint64]weak.Pointer[platform.MenuIcon]{}
	}
	ic := &platform.MenuIcon{PNG: bytes.Clone(data), Template: template}
	menuIcons[h] = weak.Make(ic)
	if len(menuIcons) > 64 && len(menuIcons)&63 == 0 {
		for k, wp := range menuIcons {
			if wp.Value() == nil {
				delete(menuIcons, k)
			}
		}
	}
	return ic
}

func lookupMenuItem(uid int) *MenuItem {
	menuMu.Lock()
	defer menuMu.Unlock()
	return menuItems.byID[uid].Value()
}

// refreshMenus re-installs menus in use after their structure changed.
func refreshMenus() {
	if !App.IsReady() {
		return
	}
	postMain(func() {
		if m := App.Menu(); m != nil {
			backend().SetApplicationMenu(m.snapshot())
		}
		withWindowsSnapshot(func(list []*Window) {
			for _, w := range list {
				if w.menu != nil && w.native != nil {
					w.native.SetMenu(w.menu.snapshot())
				}
			}
		})
	})
}

func recentMenuItems() []*MenuItem {
	var items []*MenuItem
	if host.RecentMenuEntries == nil {
		return items
	}
	for _, entry := range host.RecentMenuEntries() {
		if entry.Label == "-" {
			items = append(items, Separator())
			continue
		}
		cb := entry.Click
		var click func(*MenuItem, *Window)
		if cb != nil {
			click = func(*MenuItem, *Window) { cb() }
		}
		items = append(items, &MenuItem{
			Label:    entry.Label,
			ToolTip:  entry.ToolTip,
			Disabled: entry.Disabled,
			Click:    click,
		})
	}
	return items
}

func updateRecentMenus() {
	if !App.IsReady() {
		return
	}
	changed := false
	menus := []*Menu{App.Menu()}
	withWindowsSnapshot(func(list []*Window) {
		for _, w := range list {
			menus = append(menus, w.menu)
		}
	})
	for _, m := range menus {
		walkMenu(m, func(it *MenuItem) {
			if it.Role != RoleOpenRecent {
				return
			}
			items := recentMenuItems()
			menuMu.Lock()
			sub := &Menu{}
			for _, child := range items {
				sub.items = append(sub.items, prepareItem(child, sub))
			}
			it.Submenu, it.sub = items, sub
			menuMu.Unlock()
			changed = true
		})
	}
	if changed {
		refreshMenus()
	}
}

func (m *Menu) snapshot() *platform.Menu {
	if m == nil {
		return nil
	}
	menuMu.Lock()
	defer menuMu.Unlock()
	return m.snapshotLocked()
}

func (m *Menu) snapshotLocked() *platform.Menu {
	pm := &platform.Menu{Items: make([]*platform.MenuItem, 0, len(m.items))}
	for _, it := range m.items {
		pm.Items = append(pm.Items, it.snapshotLocked())
	}
	return pm
}

func (it *MenuItem) snapshotLocked() *platform.MenuItem {
	p := &platform.MenuItem{
		ID:             it.uid,
		Label:          it.Label,
		Subtitle:       it.Subtitle,
		Badge:          it.Badge,
		BadgeAlign:     platform.BadgeAlignment(it.BadgeAlign),
		BadgeShape:     platform.BadgeShape(it.BadgeShape),
		BadgeColor:     menuColor(it.BadgeColor),
		BadgeTextColor: menuColor(it.BadgeTextColor),
		KeepOpen:       it.KeepOpen,
		Role:           string(it.Role),
		Accelerator:    it.Accelerator,
		Enabled:        !it.Disabled,
		Visible:        !it.Hidden,
		Checked:        it.Checked,
		ToolTip:        it.ToolTip,
	}
	if it.Icon != nil {
		p.Icon = it.Icon.p
	}
	switch it.Type {
	case MenuItemSeparator:
		p.Type = platform.MenuItemSeparator
	case MenuItemSubmenu:
		p.Type = platform.MenuItemSubmenu
	case MenuItemCheckbox:
		p.Type = platform.MenuItemCheckbox
	case MenuItemRadio:
		p.Type = platform.MenuItemRadio
	}
	p.Swatch = menuColor(it.Swatch)
	if it.sub != nil {
		p.Submenu = it.sub.snapshotLocked()
		p.Submenu.Palette = it.Palette
	}
	return p
}

type popupMenuEntry struct {
	start   int
	origIDs []int
	chosen  func(int)
}

var popupClicks struct {
	entries [16]popupMenuEntry
	head    int
}

// snapshotPopupMenu shallow-clones m with fresh unique item IDs mapped back to
// m's original item IDs for chosen when clicked.
func snapshotPopupMenu(m *platform.Menu, chosen func(int)) *platform.Menu {
	if m == nil {
		return nil
	}
	menuMu.Lock()
	defer menuMu.Unlock()
	start := menuItems.next + 1
	var origIDs []int
	snap := clonePopupMenuLocked(m, &origIDs)
	if len(origIDs) > 0 && chosen != nil {
		slot := popupClicks.head & (len(popupClicks.entries) - 1)
		popupClicks.entries[slot] = popupMenuEntry{start: start, origIDs: origIDs, chosen: chosen}
		popupClicks.head++
	}
	return snap
}

func clonePopupMenuLocked(m *platform.Menu, origIDs *[]int) *platform.Menu {
	if m == nil {
		return nil
	}
	out := *m
	out.Items = make([]*platform.MenuItem, len(m.Items))
	for i, it := range m.Items {
		cp := *it
		switch it.Type {
		case platform.MenuItemSeparator:
		case platform.MenuItemSubmenu:
			cp.Submenu = clonePopupMenuLocked(it.Submenu, origIDs)
		default:
			menuItems.next++
			cp.ID = menuItems.next
			*origIDs = append(*origIDs, it.ID)
		}
		out.Items[i] = &cp
	}
	return &out
}

func clickPopupItem(uid int) bool {
	menuMu.Lock()
	var fn func(int)
	var origID int
	found := false
	for i := range popupClicks.entries {
		e := &popupClicks.entries[i]
		if e.chosen != nil && uid >= e.start && uid < e.start+len(e.origIDs) {
			fn, origID, found = e.chosen, e.origIDs[uid-e.start], true
			break
		}
	}
	menuMu.Unlock()
	if found {
		fn(origID)
	}
	return found
}

// menuItemClicked runs on the main thread when the backend reports a click.
func menuItemClicked(uid int, win *Window) {
	it := lookupMenuItem(uid)
	if it == nil {
		clickPopupItem(uid)
		return
	}
	switch it.Type {
	case MenuItemCheckbox:
		it.SetChecked(!it.IsChecked())
	case MenuItemRadio:
		it.SetChecked(true)
	}
	performRole(it.Role, win)
	if it.Click != nil {
		it.Click(it, win)
	}
}

// performRole implements roles that backends report back to Go.
func performRole(role MenuRole, win *Window) {
	switch role {
	case RoleQuit:
		App.Quit()
		return
	case "", RoleNew, RoleOpen, RoleSave, RoleSaveAs, RoleDuplicate, RoleRename, RoleMoveTo, RoleRevert:
		return
	}
	if win == nil || win.native == nil {
		return
	}
	n := win.native
	switch role {
	case RoleToggleFullScreen:
		n.SetFullScreen(!n.IsFullScreen())
	case RoleMinimize:
		n.Minimize()
	case RoleZoom:
		if n.IsMaximized() {
			n.Unmaximize()
		} else {
			n.Maximize()
		}
	case RoleClose:
		win.close()
	case RoleUndo, RoleRedo, RoleCut, RoleCopy, RolePaste, RoleDelete, RoleSelectAll, RolePasteAndMatchStyle:
		win.contentCommand(editRoleCommand(role))
	case RoleBold, RoleItalic, RoleUnderline, RoleStrikethrough, RoleAlignLeft, RoleAlignCenter, RoleAlignRight:
		win.contentCommand(string(role))
	}
}

func editRoleCommand(role MenuRole) string {
	switch role {
	case RoleUndo:
		return "undo"
	case RoleRedo:
		return "redo"
	case RoleCut:
		return "cut"
	case RoleCopy:
		return "copy"
	case RolePaste:
		return "paste"
	case RoleDelete:
		return "delete"
	case RoleSelectAll:
		return "selectAll"
	case RolePasteAndMatchStyle:
		return "pasteAndMatchStyle"
	default:
		return ""
	}
}

var macOnlyRoles = map[MenuRole]bool{
	RoleAbout: true, RoleHide: true, RoleHideOthers: true, RoleUnhide: true, RoleFront: true,
	RoleServices: true, RoleStartSpeaking: true, RoleStopSpeaking: true, RoleAppMenu: true,
	RolePasteAndMatchStyle: true, RoleWindow: true, RoleHelp: true,
}

func roleDefaults(r MenuRole) (label, accel string) {
	mac := runtime.GOOS == "darwin"
	name := App.Name()
	tx := menuMessages()
	switch r {
	case RoleUndo:
		return tx.MenuUndo(), "CmdOrCtrl+Z"
	case RoleRedo:
		if runtime.GOOS == "windows" {
			return tx.MenuRedo(), "Ctrl+Y"
		}
		return tx.MenuRedo(), "Shift+CmdOrCtrl+Z"
	case RoleCut:
		return tx.MenuCut(), "CmdOrCtrl+X"
	case RoleCopy:
		return tx.MenuCopy(), "CmdOrCtrl+C"
	case RolePaste:
		return tx.MenuPaste(), "CmdOrCtrl+V"
	case RolePasteAndMatchStyle:
		return tx.MenuPasteAndMatchStyle(), "Shift+Alt+CmdOrCtrl+V"
	case RoleDelete:
		return tx.MenuDelete(), ""
	case RoleSelectAll:
		return tx.MenuSelectAll(), "CmdOrCtrl+A"
	case RoleToggleFullScreen:
		if mac {
			return tx.MenuToggleFullScreen(), "Ctrl+Cmd+F"
		}
		return tx.MenuToggleFullScreen(), "F11"
	case RoleMinimize:
		return tx.MenuMinimize(), "CmdOrCtrl+M"
	case RoleZoom:
		return tx.MenuZoom(), ""
	case RoleClose:
		return tx.MenuCloseWindow(), "CmdOrCtrl+W"
	case RoleNew:
		return tx.MenuNew(), "CmdOrCtrl+N"
	case RoleOpen:
		return tx.MenuOpen(), "CmdOrCtrl+O"
	case RoleOpenRecent:
		return tx.MenuOpenRecent(), ""
	case RoleSave:
		return tx.MenuSave(), "CmdOrCtrl+S"
	case RoleSaveAs:
		if mac {
			return tx.MenuSaveAs(), "Alt+Shift+Cmd+S"
		}
		return tx.MenuSaveAs(), "Ctrl+Shift+S"
	case RoleDuplicate:
		if mac {
			return tx.MenuDuplicate(), "Shift+Cmd+S"
		}
		return tx.MenuDuplicate(), ""
	case RoleRename:
		return tx.MenuRename(), ""
	case RoleMoveTo:
		return tx.MenuMoveTo(), ""
	case RoleRevert:
		if mac {
			return tx.MenuRevertToSaved(), ""
		}
		return tx.MenuRevert(), ""
	case RoleQuit:
		if mac {
			return tx.MenuQuitApp(name), "Cmd+Q"
		}
		if runtime.GOOS == "windows" {
			return tx.MenuExit(), ""
		}
		return tx.MenuQuit(), "Ctrl+Q"
	case RoleAbout:
		return tx.MenuAbout(name), ""
	case RoleHide:
		return tx.MenuHide(name), "Cmd+H"
	case RoleHideOthers:
		return tx.MenuHideOthers(), "Alt+Cmd+H"
	case RoleUnhide:
		return tx.MenuShowAll(), ""
	case RoleFront:
		return tx.MenuBringAllToFront(), ""
	case RoleServices:
		return tx.MenuServices(), ""
	case RoleStartSpeaking:
		return tx.MenuStartSpeaking(), ""
	case RoleStopSpeaking:
		return tx.MenuStopSpeaking(), ""
	case RoleWindow, RoleWindowMenu:
		return tx.MenuWindow(), ""
	case RoleHelp:
		return tx.MenuHelp(), ""
	case RoleAppMenu:
		return name, ""
	case RoleFileMenu:
		return tx.MenuFile(), ""
	case RoleEditMenu:
		return tx.MenuEdit(), ""
	case RoleViewMenu:
		return tx.MenuView(), ""
	case RoleFormatMenu:
		return tx.MenuFormat(), ""
	case RoleBold:
		return tx.MenuBold(), "CmdOrCtrl+B"
	case RoleItalic:
		return tx.MenuItalic(), "CmdOrCtrl+I"
	case RoleUnderline:
		return tx.MenuUnderline(), "CmdOrCtrl+U"
	case RoleStrikethrough:
		return tx.MenuStrikethrough(), "Shift+CmdOrCtrl+X"
	case RoleAlignLeft:
		if mac {
			return tx.MenuAlignLeft(), "Cmd+{"
		}
		return tx.MenuAlignLeft(), "Ctrl+L"
	case RoleAlignCenter:
		if mac {
			return tx.MenuCenter(), "Cmd+|"
		}
		return tx.MenuCenter(), "Ctrl+E"
	case RoleAlignRight:
		if mac {
			return tx.MenuAlignRight(), "Cmd+}"
		}
		return tx.MenuAlignRight(), "Ctrl+R"
	}
	return string(r), ""
}

// roleSubmenu returns the default items of submenu roles.
func roleSubmenu(r MenuRole) []*MenuItem {
	mac := runtime.GOOS == "darwin"
	switch r {
	case RoleAppMenu:
		return []*MenuItem{
			{Role: RoleAbout},
			Separator(),
			{Role: RoleServices},
			Separator(),
			{Role: RoleHide},
			{Role: RoleHideOthers},
			{Role: RoleUnhide},
			Separator(),
			{Role: RoleQuit},
		}
	case RoleFileMenu:
		if mac {
			return []*MenuItem{{Role: RoleClose}}
		}
		return []*MenuItem{{Role: RoleQuit}}
	case RoleOpenRecent:
		return recentMenuItems()
	case RoleEditMenu:
		items := []*MenuItem{
			{Role: RoleUndo},
			{Role: RoleRedo},
			Separator(),
			{Role: RoleCut},
			{Role: RoleCopy},
			{Role: RolePaste},
		}
		if mac {
			return append(items,
				&MenuItem{Role: RolePasteAndMatchStyle},
				&MenuItem{Role: RoleDelete},
				&MenuItem{Role: RoleSelectAll},
				Separator(),
				&MenuItem{Label: menuMessages().MenuSpeech(), Submenu: []*MenuItem{
					{Role: RoleStartSpeaking},
					{Role: RoleStopSpeaking},
				}},
			)
		}
		return append(items, &MenuItem{Role: RoleDelete}, Separator(), &MenuItem{Role: RoleSelectAll})
	case RoleFormatMenu:
		return []*MenuItem{
			{Role: RoleBold},
			{Role: RoleItalic},
			{Role: RoleUnderline},
			{Role: RoleStrikethrough},
			Separator(),
			{Role: RoleAlignLeft},
			{Role: RoleAlignCenter},
			{Role: RoleAlignRight},
		}
	case RoleViewMenu:
		return []*MenuItem{
			{Role: RoleToggleFullScreen},
		}
	case RoleWindowMenu:
		if mac {
			return []*MenuItem{
				{Role: RoleMinimize},
				{Role: RoleZoom},
				Separator(),
				{Role: RoleFront},
			}
		}
		return []*MenuItem{{Role: RoleMinimize}, {Role: RoleClose}}
	}
	return nil
}

// defaultMenu is installed when the app does not set one. Only macOS gets a
// default menu bar: it hosts the standard shortcuts (copy, paste, quit, ...).
func defaultMenu() *Menu {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return NewMenu([]*MenuItem{
		{Role: RoleAppMenu},
		{Role: RoleFileMenu},
		{Role: RoleEditMenu},
		{Role: RoleViewMenu},
		{Role: RoleWindowMenu},
	})
}

// walkMenu calls fn with every item of m and its submenus.
func walkMenu(m *Menu, fn func(*MenuItem)) {
	if m == nil {
		return
	}
	for _, it := range m.Items() {
		fn(it)
		menuMu.Lock()
		sub := it.sub
		menuMu.Unlock()
		walkMenu(sub, fn)
	}
}
