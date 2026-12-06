package shell

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

func hasCapability(cap driver.Capability) bool {
	return host.OnMainValue(func() bool {
		if cb, ok := host.Backend().(driver.CapabilityBackend); ok {
			return cb.Capabilities()&cap != 0
		}
		return true
	})
}

// TraySupported reports whether system tray icons are supported in this session.
func TraySupported() bool {
	host.NeedsApp("shell.TraySupported")
	return hasCapability(driver.CapTray)
}

// GlobalShortcutsSupported reports whether system-wide global hotkeys can be registered.
func GlobalShortcutsSupported() bool {
	host.NeedsApp("shell.GlobalShortcutsSupported")
	return hasCapability(driver.CapGlobalShortcut)
}

// SecretsSupported reports whether the OS credential/keyring store is available.
func SecretsSupported() bool {
	host.NeedsApp("shell.SecretsSupported")
	return hasCapability(driver.CapSecrets)
}

// LoginItemSupported reports whether launching at user login is supported.
func LoginItemSupported() bool {
	host.NeedsApp("shell.LoginItemSupported")
	return hasCapability(driver.CapLoginItem)
}

// PreviewItemSupported reports whether Quick Look / file preview panels are supported.
func PreviewItemSupported() bool {
	host.NeedsApp("shell.PreviewItemSupported")
	return hasCapability(driver.CapPreviewItem)
}

// TrashSupported reports whether moving items to the system trash is supported.
func TrashSupported() bool {
	host.NeedsApp("shell.TrashSupported")
	return hasCapability(driver.CapTrash)
}

// JumpListSupported reports whether taskbar/dock jump lists are supported.
func JumpListSupported() bool {
	host.NeedsApp("shell.JumpListSupported")
	return hasCapability(driver.CapJumpList)
}

// RecentDocumentsSupported reports whether recording recent documents in the OS shell is supported.
func RecentDocumentsSupported() bool {
	host.NeedsApp("shell.RecentDocumentsSupported")
	return hasCapability(driver.CapRecentDocuments)
}
