package input

import "time"

// TitleBar is the room the window controls take at the top of a window
// with a hidden title bar, in DIPs.
type TitleBar struct{ Height, Left, Right, Bottom int }

// Color is an 8-bit RGBA color.
type Color struct{ R, G, B, A uint8 }

// Region describes regional date/time/calendar formatting preferences.
type Region struct {
	Locale       string
	FirstWeekday time.Weekday
	HourCycle    int
}

// PointerAccuracy is how accurately a pointing device points.
type PointerAccuracy uint8

const (
	// PointerFine is a mouse's, a touchpad's or a pen's.
	PointerFine PointerAccuracy = iota
	// PointerCoarse is a finger's on a touch screen.
	PointerCoarse
	// PointerNone is that of no pointing device at all.
	PointerNone
)

// Preferences are settings of the desktop that the system's own controls
// follow, and native UI with them.
type Preferences struct {
	Accent             Color
	ReduceMotion       bool
	ReduceTransparency bool
	HighContrast       bool
	TextScale          float64
	Pointer            PointerAccuracy
	AnyPointer         PointerAccuracy
	NoHover            bool
	NoAnyHover         bool
}

// FontRendering is how the desktop's settings say to rasterize text.
type FontRendering struct {
	Antialias string
	Hinting   string
	Subpixels string
}

// NetworkStatus is the state of the computer's network connection.
type NetworkStatus struct {
	Online  bool
	Metered bool
}

// EnvMask identifies which fields of Env changed in an EnvChanged callback.
type EnvMask uint32

const (
	EnvDark EnvMask = 1 << iota
	EnvPreferences
	EnvLocale
	EnvRegion
	EnvRightToLeft
	EnvUIFont
	EnvFontRendering
	EnvTitleBar
	EnvActive
	EnvContentCorners
	EnvVibrancy
	EnvScale
	EnvWideGamut
	EnvRefreshPeriod
	EnvOccluded
	EnvFocused
	EnvAccessibility
	EnvWindowButtons

	EnvTheme = EnvDark | EnvPreferences | EnvUIFont | EnvFontRendering
	EnvIntl  = EnvLocale | EnvRegion | EnvRightToLeft
	EnvAll   = EnvTheme | EnvIntl | EnvTitleBar | EnvActive | EnvContentCorners | EnvVibrancy | EnvScale | EnvWideGamut | EnvRefreshPeriod | EnvOccluded | EnvFocused | EnvAccessibility | EnvWindowButtons
)

// DirtyScope classifies what changed in a surface's content so updates can
// coalesce before the next frame build or GPU commit.
type DirtyScope uint8

const (
	DirtyNone   DirtyScope = 0
	DirtyParam  DirtyScope = 1 << 0
	DirtyLayout DirtyScope = 1 << 1
	DirtyTree   DirtyScope = 1 << 2
	DirtyAccess DirtyScope = 1 << 3
	DirtyPaint  DirtyScope = 1 << 4
	DirtyMotion DirtyScope = 1 << 5
	DirtyAll               = DirtyParam | DirtyLayout | DirtyTree | DirtyAccess | DirtyPaint | DirtyMotion
)

// Env captures reactive window and desktop environment state pushed to content.
type Env struct {
	Dark              bool
	Preferences       Preferences
	Locale            string
	Region            Region
	RightToLeft       bool
	UIFont            string
	FontRendering     FontRendering
	TitleBar          TitleBar
	Active            bool
	Focused           bool
	Occluded          bool
	AccessibilityOn   bool
	HideWindowButtons bool
	WideGamut         bool
	Scale             float64
	RefreshPeriod     time.Duration
	ContentCorners    float64
	ShowsMaterial     bool
}
