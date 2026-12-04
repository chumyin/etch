package windows

import "github.com/ekesti/etch"

// Vibrancy is a Windows 11 system backdrop material drawn behind a
// transparent window (see etch.WindowOptions.Vibrancy).
type Vibrancy = string

// Windows 11 system backdrops.
const (
	// VibrancyNone removes any backdrop material.
	VibrancyNone Vibrancy = ""
	// VibrancyMica tints the window with the desktop wallpaper.
	VibrancyMica Vibrancy = "mica"
	// VibrancyAcrylic blurs what is behind the window.
	VibrancyAcrylic Vibrancy = "acrylic"
	// VibrancyTabbed is Mica for windows with tabs in the title bar.
	VibrancyTabbed Vibrancy = "tabbed"
)

// SetBackdrop sets the Windows 11 backdrop material behind w's content;
// VibrancyNone ("") removes it. On Windows, it changes the material of a
// window created with one, and shows none in other windows.
func SetBackdrop(w *etch.Window, v Vibrancy) {
	if w != nil {
		w.SetVibrancy(v)
	}
}
