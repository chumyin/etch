// Package pacing tells whether frames of native UI wait for the display.
//
// They do unless ETCH_UNCAPPED asks otherwise: a frame that follows another
// draws at the display's next refresh (CADisplayLink, GTK frame clock, or
// DXGI swap chain), while uncapped mode starts the next frame as soon as
// the previous one presents.
package pacing

import "github.com/ekesti/etch/internal/platform"

// Uncapped reports whether ETCH_UNCAPPED enabled uncapped frame presentation
// at process startup.
var Uncapped = platform.PacingUncapped

// Setting reports whether v, ETCH_UNCAPPED's value, asks for uncapped frames:
// 1 (or true, on, yes) enables it; "", 0 (false, off, no) disables it.
// Unknown values log a warning and keep frames paced.
func Setting(v string) bool {
	return platform.ParsePacingSetting(v)
}
