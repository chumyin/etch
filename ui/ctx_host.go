package ui

import (
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
)

// Env returns the active OS input/environment state for this View's surface.
func (c *Ctx) Env() input.Env {
	if c != nil && c.v != nil && c.v.surf != nil {
		return c.v.surf.Env()
	}
	return input.Env{}
}

// Surface returns the L1 rt.Surface bound to c's View.
func (c *Ctx) Surface() *rt.Surface {
	if c != nil && c.v != nil {
		return c.v.surf
	}
	return nil
}

// TextSystem returns the shared text.System owned by c's View.
func (c *Ctx) TextSystem() *text.System {
	if c != nil && c.v != nil {
		return c.v.textSys
	}
	return nil
}

// Resources returns the L0 GPU resource registries bound to c's Surface.
func (c *Ctx) Resources() gpu.Resources {
	if c != nil && c.v != nil && c.v.surf != nil {
		return c.v.surf.Resources()
	}
	return gpu.Resources{}
}

// PopupMenu presents m as a native context menu at surface DIP coordinates (x, y).
func (c *Ctx) PopupMenu(m *menu.Menu, x, y float64) bool {
	if c == nil || c.v == nil || c.v.surf == nil || m == nil {
		return false
	}
	return m.PopupOnHost(c.v.surf.PopupMenuAt, x, y, c.v.Post)
}

// CanShowDefinition reports whether the underlying surface can present a
// native dictionary Look Up popover.
func (c *Ctx) CanShowDefinition() bool {
	return c != nil && c.v != nil && c.v.surf != nil && c.v.surf.CanShowDefinition()
}

// ShowDefinition presents the OS Look Up definition popover for word at
// surface DIP coordinates (x, y) styled with style.
func (c *Ctx) ShowDefinition(word string, x, y float64, style text.Style) bool {
	if c == nil || c.v == nil || c.v.surf == nil {
		return false
	}
	return c.v.surf.ShowDefinition(word, x, y, style.Family, float64(style.Size), style.Weight, style.Italic)
}
