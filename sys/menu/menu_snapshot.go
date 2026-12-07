package menu

import (
	"strings"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// menuColor parses a badge or swatch CSS color, returning nil for empty or invalid.
func menuColor(s string) *driver.Color {
	if s == "" || strings.TrimSpace(s) == "" {
		return nil
	}
	c, err := driver.ParseColor(s)
	if err != nil {
		return nil
	}
	return &c
}

// refreshMenus relabels role items, updates recent-document submenus, and
// re-installs menus in use.
func refreshMenus() {
	relabelMenus()
	syncRecentMenus()
	if host.IsReady == nil || !host.IsReady() {
		return
	}
	host.PostMain(func() {
		if m := AppMenu(); m != nil {
			host.Backend().SetApplicationMenu(m.snapshot())
		}
		for _, wh := range host.Windows() {
			if w, ok := wh.Win.(*etch.Window); ok && w != nil && wh.Native != nil {
				if wm := WindowMenu(w); wm != nil {
					wh.Native.SetMenu(wm.snapshot())
				}
			}
		}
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
		var click func(*MenuItem, *etch.Window)
		if cb != nil {
			click = func(*MenuItem, *etch.Window) { cb() }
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

func syncRecentMenus() {
	if host.IsReady == nil || !host.IsReady() {
		return
	}
	menus := []*Menu{AppMenu()}
	for _, wh := range host.Windows() {
		if w, ok := wh.Win.(*etch.Window); ok && w != nil {
			if wm := WindowMenu(w); wm != nil {
				menus = append(menus, wm)
			}
		}
	}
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
		})
	}
}

func (m *Menu) snapshot() *driver.Menu {
	if m == nil {
		return nil
	}
	menuMu.Lock()
	defer menuMu.Unlock()
	return m.snapshotLocked()
}

func (m *Menu) snapshotLocked() *driver.Menu {
	pm := &driver.Menu{Items: make([]*driver.MenuItem, 0, len(m.items))}
	for _, it := range m.items {
		pm.Items = append(pm.Items, it.snapshotLocked())
	}
	return pm
}

func (it *MenuItem) snapshotLocked() *driver.MenuItem {
	p := &driver.MenuItem{
		ID:             it.uid,
		Label:          it.Label,
		Subtitle:       it.Subtitle,
		Badge:          it.Badge,
		BadgeAlign:     driver.BadgeAlignment(it.BadgeAlign),
		BadgeShape:     driver.BadgeShape(it.BadgeShape),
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
		p.Type = driver.MenuItemSeparator
	case MenuItemSubmenu:
		p.Type = driver.MenuItemSubmenu
	case MenuItemCheckbox:
		p.Type = driver.MenuItemCheckbox
	case MenuItemRadio:
		p.Type = driver.MenuItemRadio
	}
	p.Swatch = menuColor(it.Swatch)
	if p.Swatch != nil && p.Icon == nil {
		p.Icon = driver.SwatchIcon(*p.Swatch)
	}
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
func snapshotPopupMenu(m *driver.Menu, chosen func(int)) *driver.Menu {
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

func clonePopupMenuLocked(m *driver.Menu, origIDs *[]int) *driver.Menu {
	if m == nil {
		return nil
	}
	out := *m
	out.Items = make([]*driver.MenuItem, len(m.Items))
	for i, it := range m.Items {
		cp := *it
		switch {
		case it.Type == driver.MenuItemSeparator:
		case it.Type == driver.MenuItemSubmenu || it.Submenu != nil:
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
