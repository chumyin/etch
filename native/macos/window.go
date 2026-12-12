package macos

import (
	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/host"
)

// SetWindowActiveAppearance keeps w drawn as active (the key window of the
// foreground app) while it is not active on macOS: its controls and material
// keep their active look, as clear Liquid Glass (VibrancyGlassClear) stays
// clear in a panel floating over another app.
//
// WARNING: This uses AppKit's private SPI (_setForceMainAppearance:), which
// future macOS releases may drop and which is not permitted in Mac App Store
// submissions. Other platforms ignore it.
func SetWindowActiveAppearance(w *etch.Window, active bool) {
	if w == nil || host.SetWindowActiveAppearance == nil {
		return
	}
	host.SetWindowActiveAppearance(w, active)
}
