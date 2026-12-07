package macos

// Vibrancy is a translucent material that blurs what is behind a window,
// shown behind a transparent page (see etch.WindowOptions.Vibrancy).
type Vibrancy = string

// Materials for window areas.
const (
	VibrancyNone        Vibrancy = ""
	VibrancyWindow      Vibrancy = "window"
	VibrancyContent     Vibrancy = "content"
	VibrancySidebar     Vibrancy = "sidebar"
	VibrancyHeader      Vibrancy = "header"
	VibrancyTitlebar    Vibrancy = "titlebar"
	VibrancyUnderWindow Vibrancy = "under-window"
	VibrancyUnderPage   Vibrancy = "under-page"
)

// Materials for transient UI.
const (
	VibrancyMenu         Vibrancy = "menu"
	VibrancyPopover      Vibrancy = "popover"
	VibrancyHUD          Vibrancy = "hud"
	VibrancySheet        Vibrancy = "sheet"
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
	VibrancyGlass Vibrancy = "glass"
	// VibrancyGlassClear is the clear glass, barely frosted: over photos
	// and video, where what is on it brings its own contrast.
	VibrancyGlassClear Vibrancy = "glass-clear"
)
