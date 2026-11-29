// Package pacing tells whether frames of native UI wait for the display.
//
// They do unless ETCH_UNCAPPED asks otherwise: a frame that follows another
// draws at the display's next refresh (CADisplayLink, GTK frame clock, or
// DXGI swap chain), while uncapped mode starts the next frame as soon as
// the previous one presents.
package pacing

import (
	"log"
	"os"
	"strings"
)

// Uncapped reports whether ETCH_UNCAPPED enabled uncapped frame presentation
// at process startup.
var Uncapped = Setting(os.Getenv("ETCH_UNCAPPED"))

// Setting reports whether v, ETCH_UNCAPPED's value, asks for uncapped frames:
// 1 (or true, on, yes) enables it; "", 0 (false, off, no) disables it.
// Unknown values log a warning and keep frames paced.
func Setting(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return true
	}
	log.Printf("etch: ETCH_UNCAPPED=%q is neither 1 nor 0: frames stay paced by the display", v)
	return false
}
