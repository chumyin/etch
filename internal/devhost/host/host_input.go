package host

import (
	"runtime"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/input"
)

func isDevToolsToggleShortcut(ev driver.SurfaceEvent) bool {
	if ev.Kind != input.KeyPressed || ev.Key != input.KeyI {
		return false
	}
	if runtime.GOOS == "darwin" {
		const need = input.ModSuper | input.ModAlt
		return ev.Mods&need == need
	}
	const need = input.ModCtrl | input.ModShift
	return ev.Mods&need == need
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
