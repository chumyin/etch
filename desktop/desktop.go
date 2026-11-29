//go:build !js

// Package desktop provides OS-level desktop integrations for Etch apps:
// system tray icons, global shortcuts, desktop notifications, shell helpers,
// power and network monitoring, keychain secrets, login items, deep-link URL
// registration, recent documents, single-instance locking, clipboard watching,
// Windows jump lists, and taskbar thumbnail toolbars.
package desktop

import (
	"github.com/ekesti/etch/internal/host"
	"github.com/ekesti/etch/internal/platform"
)

func init() {
	host.PowerEvent = Power.event
	host.NetworkChanged = func(s platform.NetworkStatus) { Network.changed(networkStatus(s)) }
	host.HotkeyPressed = GlobalShortcut.pressed
	host.HotkeyBound = GlobalShortcut.bound
	host.NotificationClicked = notificationClicked
	host.HandlesScheme = handlesRegisteredScheme
	host.RecentMenuEntries = recentMenuEntries
	host.AfterClipboardOperations = clipboardChanges.afterOperation
}
