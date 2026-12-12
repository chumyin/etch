package macos

import (
	"sync"

	_ "github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/sys/menu"
)

// ActivationPolicy controls how a macOS application appears in the Dock and
// app switcher.
type ActivationPolicy string

// Activation policies.
const (
	// Regular is an ordinary app with a Dock icon and menu bar.
	Regular ActivationPolicy = "regular"
	// Accessory hides the Dock icon; windows can still be shown. Typical for
	// menu bar (tray) apps.
	Accessory ActivationPolicy = "accessory"
	// Prohibited hides the app entirely.
	Prohibited ActivationPolicy = "prohibited"
)

// CurrentActivationPolicy returns how the app appears in the Dock: Regular
// unless SetActivationPolicy changed it.
func CurrentActivationPolicy() ActivationPolicy {
	if p := host.ActivationPolicy(); p != "" {
		return ActivationPolicy(p)
	}
	return Regular
}

// SetActivationPolicy changes how the app appears in the Dock.
func SetActivationPolicy(p ActivationPolicy) {
	host.SetActivationPolicy(string(p))
}

// DockController controls the application's Dock icon on macOS.
// Its methods do nothing on other platforms.
type DockController struct {
	mu   sync.Mutex
	menu *menu.Menu
}

// Dock controls the application's Dock icon on macOS.
var Dock = &DockController{}

func init() {
	host.DockMenuSnapshot = func() *driver.Menu {
		m := Dock.Menu()
		if m == nil || host.MenuSnapshot == nil {
			return nil
		}
		return host.MenuSnapshot(m)
	}
}

// SetMenu sets the menu the Dock icon shows above the standard items, e.g.
// to open a new window; nil removes it. It may be called before etch.App.Run.
func (d *DockController) SetMenu(m *menu.Menu) {
	d.mu.Lock()
	d.menu = m // its items must stay reachable for clicks
	d.mu.Unlock()
	if host.Initialized == nil || !host.Initialized() || host.OnMain == nil {
		// App.Run installs it via host.DockMenuSnapshot once initialized.
		return
	}
	host.OnMain(func() {
		if host.Initialized != nil && host.Initialized() {
			// The menu set last: calls may reach the main thread in
			// another order.
			var snap *driver.Menu
			if cur := d.Menu(); cur != nil && host.MenuSnapshot != nil {
				snap = host.MenuSnapshot(cur)
			}
			host.Backend().App().SetDockMenu(snap)
		}
	})
}

// Menu returns the menu set with SetMenu.
func (d *DockController) Menu() *menu.Menu {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.menu
}

// Bounce bounces the Dock icon to request attention and returns an id for
// CancelBounce. Critical bounces continue until the app is activated.
func (d *DockController) Bounce(critical bool) int {
	host.NeedsApp("Dock.Bounce")
	return host.OnMainValue(func() int { return host.Backend().App().Bounce(critical) })
}

// CancelBounce stops a bounce started with Bounce.
func (d *DockController) CancelBounce(id int) {
	host.NeedsApp("Dock.CancelBounce")
	host.OnMain(func() { host.Backend().App().CancelBounce(id) })
}

// SetIcon replaces the Dock icon with a PNG image, which it keeps while
// the activation policy changes; nil restores the app's own icon.
func (d *DockController) SetIcon(png []byte) error {
	host.NeedsApp("Dock.SetIcon")
	return host.OnMainValue(func() error { return host.Backend().App().SetDockIcon(png) })
}

// Hide removes the Dock icon (accessory activation policy).
func (d *DockController) Hide() { SetActivationPolicy(Accessory) }

// Show restores the Dock icon (regular activation policy).
func (d *DockController) Show() { SetActivationPolicy(Regular) }
