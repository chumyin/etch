// Package theme reads and overrides the system light/dark appearance,
// desktop accessibility preferences, and window control button layout.
package theme

import (
	"image/color"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// Source selects the appearance of the app.
type Source string

// Theme sources.
const (
	System Source = "system"
	Light  Source = "light"
	Dark   Source = "dark"
)

// Preferences are the accent color and accessibility settings of the
// desktop, which an app and its UI follow.
type Preferences struct {
	Accent             color.NRGBA
	ReduceMotion       bool
	ReduceTransparency bool
	HighContrast       bool
	TextScale          float64
}

// Module reads and overrides the light/dark appearance.
type Module struct {
	mu        sync.Mutex
	source    Source
	onUpdated host.Listeners[func()]

	dark  atomic.Int32 // 0 unset, 1 light, 2 dark
	prefs atomic.Pointer[Preferences]
}

// Theme tracks and overrides the system appearance.
var Theme = &Module{}

func init() {
	host.ThemeInvalidate = Theme.invalidate
	host.ThemeApply = Theme.apply
	host.ThemeChanged = Theme.changed
	host.ThemeReadDark = Theme.readDark
	host.ThemeCachePreferences = func(raw driver.Preferences) { Theme.cachePreferences(raw) }
}

// IsDark reports whether the app currently uses a dark appearance.
func (t *Module) IsDark() bool {
	host.NeedsApp("Theme.IsDark")
	if v := t.dark.Load(); v != 0 {
		return v == 2
	}
	return host.OnMainValue(t.readDark)
}

func (t *Module) readDark() bool {
	if v := t.dark.Load(); v != 0 {
		return v == 2
	}
	dark := host.Backend().Theme().IsDark()
	if dark {
		t.dark.Store(2)
	} else {
		t.dark.Store(1)
	}
	return dark
}

// Preferences returns the accent color and accessibility settings of the
// desktop, all read at once.
func (t *Module) Preferences() Preferences {
	host.NeedsApp("Theme.Preferences")
	if p := t.prefs.Load(); p != nil {
		return *p
	}
	return host.OnMainValue(t.readPreferences)
}

func (t *Module) readPreferences() Preferences {
	if p := t.prefs.Load(); p != nil {
		return *p
	}
	return t.cachePreferences(host.Backend().Theme().Preferences())
}

func (t *Module) cachePreferences(raw driver.Preferences) Preferences {
	p := toPreferences(raw)
	t.prefs.Store(&p)
	return p
}

func (t *Module) invalidate() {
	t.dark.Store(0)
	t.prefs.Store(nil)
}

func toPreferences(p driver.Preferences) Preferences {
	prefs := Preferences{
		Accent:             color.NRGBA{R: p.Accent.R, G: p.Accent.G, B: p.Accent.B, A: p.Accent.A},
		ReduceMotion:       p.ReduceMotion,
		ReduceTransparency: p.ReduceTransparency,
		HighContrast:       p.HighContrast,
		TextScale:          p.TextScale,
	}
	if prefs.TextScale <= 0 {
		prefs.TextScale = 1
	}
	return prefs
}

// Source returns the appearance override.
func (t *Module) Source() Source {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.source == "" {
		return System
	}
	return t.source
}

// SetSource forces a light or dark appearance, or follows the system.
func (t *Module) SetSource(s Source) {
	if s == "" {
		s = System
	}
	t.mu.Lock()
	t.source = s
	t.mu.Unlock()
	host.OnMain(func() {
		if host.Initialized == nil || !host.Initialized() {
			return
		}
		t.invalidate()
		t.apply()
		if host.UpdateBackgrounds != nil {
			host.UpdateBackgrounds()
		}
		if host.ContentThemeChanged != nil {
			host.ContentThemeChanged()
		}
	})
}

func (t *Module) apply() {
	t.mu.Lock()
	s := t.source
	t.mu.Unlock()
	if s != "" {
		host.Backend().Theme().SetSource(string(s))
	}
}

// WindowButtons are the window controls the desktop puts in title bars.
type WindowButtons struct {
	Start, End []string
}

// Has reports whether the desktop puts button ("minimize", "maximize", or
// "close") in title bars.
func (b WindowButtons) Has(button string) bool {
	return slices.Contains(b.Start, button) || slices.Contains(b.End, button)
}

// Empty reports whether the desktop puts no buttons in title bars.
func (b WindowButtons) Empty() bool { return len(b.Start) == 0 && len(b.End) == 0 }

// WindowButtons returns the window controls the desktop's title bars have.
func (t *Module) WindowButtons() WindowButtons {
	host.NeedsApp("Theme.WindowButtons")
	if wb, ok := host.Backend().(driver.WindowButtonsBackend); ok {
		return host.OnMainValue(func() WindowButtons {
			start, end := wb.WindowButtons()
			return WindowButtons{Start: start, End: end}
		})
	}
	return defaultWindowButtons(runtime.GOOS)
}

func defaultWindowButtons(goos string) WindowButtons {
	if goos == "darwin" {
		return WindowButtons{Start: []string{"close", "minimize", "maximize"}}
	}
	return WindowButtons{End: []string{"minimize", "maximize", "close"}}
}

// OnUpdated is called when the effective appearance or desktop preferences
// change.
func (t *Module) OnUpdated(fn func()) (off func()) { return t.onUpdated.Add(fn, false) }

func (t *Module) changed() {
	host.Fire(&t.onUpdated)
}
