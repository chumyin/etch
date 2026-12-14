package ui

import (
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/sys/menu"
)

// EnvPreferences holds desktop accessibility and motion preferences exposed on Env.
type EnvPreferences struct {
	ReduceMotion       bool
	ReduceTransparency bool
	HighContrast       bool
	TextScale          float64
}

// TitleBar describes the window titlebar and traffic-light/control insets in DIPs.
type TitleBar struct{ Height, Left, Right, Bottom int }

// Env captures the active reactive window and desktop environment state for a View.
type Env struct {
	Dark              bool
	Preferences       EnvPreferences
	Locale            string
	RightToLeft       bool
	UIFont            string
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
	TitleBar          TitleBar
}

// Env returns the active OS input/environment state for this View's surface
// and subscribes the active child scope to environment changes.
func (c *Ctx) Env() Env {
	if c != nil && c.v != nil && c.v.surf != nil {
		c.subscribeAllEnv()
		e := c.v.surf.Env()
		return Env{
			Dark: e.Dark,
			Preferences: EnvPreferences{
				ReduceMotion:       e.Preferences.ReduceMotion,
				ReduceTransparency: e.Preferences.ReduceTransparency,
				HighContrast:       e.Preferences.HighContrast,
				TextScale:          e.Preferences.TextScale,
			},
			Locale:            e.Locale,
			RightToLeft:       e.RightToLeft,
			UIFont:            e.UIFont,
			Active:            e.Active,
			Focused:           e.Focused,
			Occluded:          e.Occluded,
			AccessibilityOn:   e.AccessibilityOn,
			HideWindowButtons: e.HideWindowButtons,
			WideGamut:         e.WideGamut,
			Scale:             e.Scale,
			RefreshPeriod:     e.RefreshPeriod,
			ContentCorners:    e.ContentCorners,
			ShowsMaterial:     e.ShowsMaterial,
			TitleBar:          TitleBar{Height: e.TitleBar.Height, Left: e.TitleBar.Left, Right: e.TitleBar.Right, Bottom: e.TitleBar.Bottom},
		}
	}
	return Env{}
}

// TextSystem returns the shared text.System owned by c's View.
func (c *Ctx) TextSystem() *text.System {
	if c != nil && c.v != nil {
		return c.v.textSys
	}
	return nil
}

// PopupMenu presents m as a native context menu at surface DIP coordinates (x, y).
func (c *Ctx) PopupMenu(m *menu.Menu, x, y float64) bool {
	if c == nil || c.v == nil || c.v.surf == nil || m == nil || host.PopupMenuForSurface == nil {
		return false
	}
	return host.PopupMenuForSurface(c.v.surf.HostSurface(), m, x, y, c.v.Post)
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
