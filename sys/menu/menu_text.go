package menu

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/os/l10n"
)

// The labels menu items take from their role (MenuItem.Role) are Etch's
// own strings: they say the language the app shows (host.LocaleCurrent), and an
// item whose label is its role's says the new language's when it changes.

// menuMessages returns Etch's own strings, which the labels of roles are,
// in the language the app shows; in English before the app initializes.
func menuMessages() l10n.Messages { return l10n.In(appLanguage()) }

// appLanguage returns the language the app shows, or "" before initialization.
func appLanguage() string {
	if host.LocaleCurrent != nil && host.Initialized != nil && host.Initialized() {
		return host.LocaleCurrent()
	}
	return ""
}

// relabelMenus gives the items whose label is their role's the role's
// label now, as the language the app shows changed, and pushes item updates
// for menus outside the app/window bars (such as tray and dock menus).
func relabelMenus() {
	menuMu.Lock()
	var changed []*driver.MenuItem
	for _, wp := range menuItems.byID {
		it := wp.Value()
		if it == nil || it.Role == "" || it.roleLabel == "" || it.Label != it.roleLabel {
			continue
		}
		if label, _ := roleDefaults(it.Role); label != it.Label {
			it.Label, it.roleLabel = label, label
			changed = append(changed, it.snapshotLocked())
		}
	}
	menuMu.Unlock()
	if len(changed) == 0 || host.IsReady == nil || !host.IsReady() {
		return
	}
	host.PostMain(func() {
		for _, it := range changed {
			host.Backend().UpdateMenuItem(it)
		}
	})
}
