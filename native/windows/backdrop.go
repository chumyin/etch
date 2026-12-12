package windows

import "github.com/ekesti/etch"

// Vibrancy is a Windows 11 system backdrop material drawn behind a
// transparent window (see etch.WindowOptions.Vibrancy and Window.SetVibrancy).
type Vibrancy = etch.Vibrancy

// Windows 11 system backdrops.
const (
	// VibrancyNone removes any backdrop material.
	VibrancyNone Vibrancy = etch.VibrancyNone
	// VibrancyMica tints the window with the desktop wallpaper.
	VibrancyMica Vibrancy = "mica"
	// VibrancyAcrylic blurs what is behind the window.
	VibrancyAcrylic Vibrancy = "acrylic"
	// VibrancyTabbed is Mica for windows with tabs in the title bar.
	VibrancyTabbed Vibrancy = "tabbed"
)
