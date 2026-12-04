// Package desktop provides OS-level desktop integrations for Etch apps:
// system tray icons, global shortcuts, desktop notifications, shell helpers,
// power and network monitoring, keychain secrets, login items, deep-link URL
// registration, recent documents, single-instance locking,
// Windows jump lists, and taskbar thumbnail toolbars.
package desktop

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
