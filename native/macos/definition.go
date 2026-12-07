package macos

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
)

// CanShowDefinition reports whether s supports macOS dictionary Look Up popovers.
func CanShowDefinition(s *engine.Surface) bool {
	return s != nil && s.CanShowDefinition()
}

// ShowDefinition displays the macOS Look Up popover for word at surface DIP coordinates (x, y).
func ShowDefinition(s *engine.Surface, word string, x, y float64, style text.Style) bool {
	return s != nil && s.ShowDefinition(word, x, y, style)
}
