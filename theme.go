package etch

import (
	"fmt"
	"image/color"
	"log"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/internal/platform"
)

// ThemeSource selects the appearance of the app.
type ThemeSource string

// Theme sources.
const (
	ThemeSystem ThemeSource = "system"
	ThemeLight  ThemeSource = "light"
	ThemeDark   ThemeSource = "dark"
)

// ThemePreferences are the accent color and accessibility settings of the
// desktop, which an app and its UI follow.
type ThemePreferences struct {
	Accent             color.NRGBA
	ReduceMotion       bool
	ReduceTransparency bool
	HighContrast       bool
	TextScale          float64
}

// ThemeModule reads and overrides the light/dark appearance.
type ThemeModule struct {
	mu        sync.Mutex
	source    ThemeSource
	onUpdated listeners[func()]

	dark  atomic.Int32 // 0 unset, 1 light, 2 dark
	prefs atomic.Pointer[ThemePreferences]
}

// Theme tracks and overrides the system appearance.
var Theme = &ThemeModule{}

// IsDark reports whether the app currently uses a dark appearance.
func (t *ThemeModule) IsDark() bool {
	needsApp("Theme.IsDark")
	if v := t.dark.Load(); v != 0 {
		return v == 2
	}
	return onMainValue(t.readDark)
}

func (t *ThemeModule) readDark() bool {
	if v := t.dark.Load(); v != 0 {
		return v == 2
	}
	dark := backend().Theme().IsDark()
	if dark {
		t.dark.Store(2)
	} else {
		t.dark.Store(1)
	}
	return dark
}

// Preferences returns the accent color and accessibility settings of the
// desktop, all read at once.
func (t *ThemeModule) Preferences() ThemePreferences {
	needsApp("Theme.Preferences")
	if p := t.prefs.Load(); p != nil {
		return *p
	}
	return onMainValue(t.readPreferences)
}

func (t *ThemeModule) readPreferences() ThemePreferences {
	if p := t.prefs.Load(); p != nil {
		return *p
	}
	return t.cachePreferences(backend().Theme().Preferences())
}

func (t *ThemeModule) cachePreferences(raw platform.Preferences) ThemePreferences {
	p := themePreferences(raw)
	t.prefs.Store(&p)
	return p
}

func (t *ThemeModule) invalidate() {
	t.dark.Store(0)
	t.prefs.Store(nil)
}

func themePreferences(p platform.Preferences) ThemePreferences {
	prefs := ThemePreferences{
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
func (t *ThemeModule) Source() ThemeSource {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.source == "" {
		return ThemeSystem
	}
	return t.source
}

// SetSource forces a light or dark appearance, or follows the system.
func (t *ThemeModule) SetSource(s ThemeSource) {
	if s == "" {
		s = ThemeSystem
	}
	t.mu.Lock()
	t.source = s
	t.mu.Unlock()
	onMain(func() {
		if !App.initialized.Load() {
			return
		}
		t.invalidate()
		t.apply()
		updateBackgrounds()
		contentThemeChanged()
	})
}

func (t *ThemeModule) apply() {
	t.mu.Lock()
	s := t.source
	t.mu.Unlock()
	if s != "" {
		backend().Theme().SetSource(string(s))
	}
}

// SetGTKCSS styles the chrome widgets GTK draws for the app on Linux.
func (t *ThemeModule) SetGTKCSS(css string) error {
	if _, ok := backend().(platform.StyleBackend); !ok {
		return nil
	}
	if !App.initialized.Load() && isMainThread() {
		pendingGTKCSS = func() {
			if err := setGTKCSS(css); err != nil {
				log.Print(err)
			}
		}
		return nil
	}
	return onMainValue(func() error { return setGTKCSS(css) })
}

var pendingGTKCSS func()

func setGTKCSS(css string) error {
	if err := backend().(platform.StyleBackend).SetStyleSheet(css); err != nil {
		return fmt.Errorf("etch: Theme.SetGTKCSS: %w", err)
	}
	return nil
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
func (t *ThemeModule) WindowButtons() WindowButtons {
	needsApp("Theme.WindowButtons")
	if wb, ok := backend().(platform.WindowButtonsBackend); ok {
		return onMainValue(func() WindowButtons {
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
func (t *ThemeModule) OnUpdated(fn func()) (off func()) { return t.onUpdated.add(fn, false) }

func (t *ThemeModule) changed() {
	fire(&t.onUpdated)
}
