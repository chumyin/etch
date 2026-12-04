// Package shell provides OS-level desktop integrations for Etch apps
// (github.com/ekesti/etch/sys/shell): system tray icons, global shortcuts,
// desktop notifications, shell helpers, power and network monitoring, keychain
// secrets, login items, deep-link URL registration, recent documents, and
// single-instance locking.
package shell

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

func init() {
	host.PowerEvent = Power.event
	host.NetworkChanged = func(s driver.NetworkStatus) { Network.changed(networkStatus(s)) }
	host.HotkeyPressed = GlobalShortcut.pressed
	host.HotkeyBound = GlobalShortcut.bound
	host.NotificationClicked = notificationClicked
	host.HandlesScheme = handlesRegisteredScheme
	host.RecentMenuEntries = recentMenuEntries
}
