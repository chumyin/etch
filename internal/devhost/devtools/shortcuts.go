package devtools

import (
	"runtime"
	"strings"

	"github.com/ekesti/etch/sys/input"
)

// PlatformPrimaryModLabel returns the human-readable primary modifier key name for goos.
func PlatformPrimaryModLabel(goos string) string {
	if goos == "darwin" {
		return "Cmd"
	}
	return "Ctrl"
}

// PrimaryMod returns the platform primary modifier bit (Cmd on darwin, Ctrl elsewhere).
func PrimaryMod() input.Modifiers { return input.ModPrimary }

// PlatformAltModLabel returns the human-readable secondary/alt modifier key name for goos.
func PlatformAltModLabel(goos string) string {
	if goos == "darwin" {
		return "Opt"
	}
	return "Alt"
}

// DevToolsToggleShortcutLabel returns the primary chord that toggles DevTools for goos.
func DevToolsToggleShortcutLabel(goos string) string {
	if goos == "darwin" {
		return "Cmd+Opt+I"
	}
	return "Ctrl+Shift+I"
}

// DevToolsToggleKeyShortcuts returns the ARIA KeyShortcuts string for toggling DevTools on goos.
func DevToolsToggleKeyShortcuts(goos string) string {
	return DevToolsToggleShortcutLabel(goos) + " F12"
}

// CopyShortcutLabel returns the platform copy shortcut label for goos.
func CopyShortcutLabel(goos string) string {
	return PlatformPrimaryModLabel(goos) + "+C"
}

// InspectorShortcutLabel returns the platform element inspector toggle shortcut label for goos.
func InspectorShortcutLabel(goos string) string {
	return PlatformPrimaryModLabel(goos) + "+Shift+C"
}

// RefreshShortcutKeyShortcuts returns the ARIA KeyShortcuts string for refreshing DevTools on goos.
func RefreshShortcutKeyShortcuts(goos string) string {
	return PlatformPrimaryModLabel(goos) + "+R F5"
}

// IsDevToolsToggleKey reports whether (key, mods) is the DevTools toggle shortcut on goos.
// F12 (unmodified) toggles DevTools on all platforms; additionally Cmd+Opt+I is used on
// macOS and Ctrl+Shift+I on Windows/Linux.
func IsDevToolsToggleKey(goos string, key input.Key, mods input.Modifiers) bool {
	if key == input.KeyF12 {
		return mods&(input.ModCtrl|input.ModAlt|input.ModSuper|input.ModShift) == 0
	}
	if key != input.KeyI {
		return false
	}
	if goos == "darwin" {
		const need = input.ModSuper | input.ModAlt
		return mods&need == need && mods&(input.ModCtrl|input.ModShift) == 0
	}
	const need = input.ModCtrl | input.ModShift
	return mods&need == need && mods&(input.ModAlt|input.ModSuper) == 0
}

// IsInspectorToggleKey reports whether (key, mods) is the element inspector toggle shortcut on goos.
func IsInspectorToggleKey(goos string, key input.Key, mods input.Modifiers) bool {
	if key != input.KeyC {
		return false
	}
	if goos == "darwin" {
		const need = input.ModSuper | input.ModShift
		return mods&need == need && mods&(input.ModCtrl|input.ModAlt) == 0
	}
	const need = input.ModCtrl | input.ModShift
	return mods&need == need && mods&(input.ModAlt|input.ModSuper) == 0
}

// FormatBackendDisplayName formats an internal backend identifier for DevTools display.
func FormatBackendDisplayName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "", "auto":
		return "Auto"
	case "metal":
		return "Metal"
	case "d3d12":
		return "D3D12"
	case "vulkan", "vk":
		return "Vulkan"
	case "software", "sw":
		return "Software"
	default:
		return trimmed
	}
}

func currentGOOS() string { return runtime.GOOS }
