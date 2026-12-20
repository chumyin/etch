package host

import (
	"runtime"

	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/input"
)

func isDevToolsToggleShortcut(ev driver.SurfaceEvent) bool {
	if ev.Kind != input.KeyPressed {
		return false
	}
	return devtools.IsDevToolsToggleKey(runtime.GOOS, ev.Key, ev.Mods)
}

func isInspectorToggleShortcut(ev driver.SurfaceEvent) bool {
	if ev.Kind != input.KeyPressed {
		return false
	}
	return devtools.IsInspectorToggleKey(runtime.GOOS, ev.Key, ev.Mods)
}

// interceptHostSurfaceEvent runs Process A's local event stack (global DevTools
// shortcuts, active HostPicker, and interactive Overlay UI) on the main thread,
// returning (outcome, true) when handled locally instead of forwarding to Process B.
func (h *Host) interceptHostSurfaceEvent(ev driver.SurfaceEvent) (driver.EventOutcome, bool) {
	if h == nil {
		return driver.OutcomeIgnored, false
	}
	if isDevToolsToggleShortcut(ev) && h.mount != nil {
		h.mount.Toggle()
		return driver.OutcomeHandled, true
	}
	if isInspectorToggleShortcut(ev) && h.picker != nil &&
		((h.mount != nil && h.mount.IsOpen()) || h.picker.Active()) {
		h.picker.SetActive(!h.picker.Active())
		return driver.OutcomeHandled, true
	}
	if h.picker != nil {
		if out, ok := h.picker.HandleEvent(ev); ok {
			return out, true
		}
	}
	if h.overlay != nil {
		if out, ok := h.overlay.RouteEvent(ev); ok {
			return out, true
		}
	}
	return driver.OutcomeIgnored, false
}

// handleHostSurfaceEvent intercepts host-owned events before forwarding remaining
// canvas events cleanly to Process B.
func (h *Host) handleHostSurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if out, ok := h.interceptHostSurfaceEvent(ev); ok {
		return out
	}
	return h.forwardSurfaceEvent(1, ev)
}

func (h *Host) copyToClipboard(txt string) {
	if h == nil || txt == "" || h.cfg.Backend == nil {
		return
	}
	if cb := h.cfg.Backend.Clipboard(); cb != nil {
		cb.WriteText(txt)
	}
}
