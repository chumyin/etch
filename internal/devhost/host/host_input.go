package host

import (
	"runtime"

	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/input"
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

// handleHostSurfaceEvent intercepts global DevTools shortcuts, active HostPicker events,
// and interactive Overlay UI (Pill 2.0, Error Card, In-Window Drawer) before forwarding
// remaining canvas events cleanly to Process B.
func (h *Host) handleHostSurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if h == nil {
		return driver.OutcomeIgnored
	}
	if isDevToolsToggleShortcut(ev) && h.mount != nil {
		h.mount.Toggle()
		return driver.OutcomeHandled
	}
	if isInspectorToggleShortcut(ev) && h.picker != nil &&
		((h.mount != nil && h.mount.IsOpen()) || h.picker.Active()) {
		h.picker.SetActive(!h.picker.Active())
		return driver.OutcomeHandled
	}
	if h.picker != nil && h.picker.HandleEvent(ev) {
		return driver.OutcomeHandled
	}
	if h.overlay != nil && h.overlay.RouteEvent(ev) {
		return driver.OutcomeHandled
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
