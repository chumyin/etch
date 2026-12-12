package macos

import "github.com/ekesti/etch"

// Vibrancy is a translucent material that blurs what is behind a window,
// shown behind a transparent window or flyout (see etch.WindowOptions.Vibrancy).
type Vibrancy = etch.Vibrancy

// Materials for window areas.
const (
	VibrancyNone        Vibrancy = etch.VibrancyNone
	VibrancyWindow      Vibrancy = etch.VibrancyWindow
	VibrancyContent     Vibrancy = etch.VibrancyContent
	VibrancySidebar     Vibrancy = etch.VibrancySidebar
	VibrancyHeader      Vibrancy = etch.VibrancyHeader
	VibrancyTitlebar    Vibrancy = etch.VibrancyTitlebar
	VibrancyUnderWindow Vibrancy = "under-window"
	VibrancyUnderPage   Vibrancy = "under-page"
)

// Materials for transient UI.
const (
	VibrancyMenu         Vibrancy = etch.VibrancyMenu
	VibrancyPopover      Vibrancy = etch.VibrancyPopover
	VibrancyHUD          Vibrancy = etch.VibrancyHUD
	VibrancySheet        Vibrancy = etch.VibrancySheet
	VibrancyTooltip      Vibrancy = "tooltip"
	VibrancySelection    Vibrancy = "selection"
	VibrancyFullScreenUI Vibrancy = "fullscreen-ui"
)

// Liquid Glass, as macOS 26 draws it (NSGlassEffectView): what is behind
// the window shows through it, frosted and bent along its edges, under a
// lit rim, as through the Dock.
const (
	// VibrancyGlass is the regular glass, frosted so that what is on it
	// reads over anything: bars, panels, launchers.
	VibrancyGlass Vibrancy = etch.VibrancyGlass
	// VibrancyGlassClear is the clear glass, barely frosted: over photos
	// and video, where what is on it brings its own contrast.
	VibrancyGlassClear Vibrancy = etch.VibrancyGlassClear
)
