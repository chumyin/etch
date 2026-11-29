package etch

import (
	"encoding/json/v2"
	"fmt"
	"image/color"
	"log"
	"runtime"
	"slices"
	"sync"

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

	prefs   ThemePreferences
	prefsOK bool
}

// Theme tracks and overrides the system appearance.
var Theme = &ThemeModule{}

// IsDark reports whether the app currently uses a dark appearance.
func (t *ThemeModule) IsDark() bool {
	needsApp("Theme.IsDark")
	return onMainValue(func() bool { return backend().Theme().IsDark() })
}

// Preferences returns the accent color and accessibility settings of the
// desktop, all read at once.
func (t *ThemeModule) Preferences() ThemePreferences {
	needsApp("Theme.Preferences")
	prefs := onMainValue(t.preferences)
	if prefs.TextScale <= 0 {
		prefs.TextScale = 1
	}
	return prefs
}

func (t *ThemeModule) preferences() ThemePreferences {
	if !t.prefsOK {
		t.prefs = themePreferences(backend().Theme().Preferences())
		t.prefsOK = true
	}
	return t.prefs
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

type themePreferencesJSON struct {
	Accent             *string `json:"accent"`
	ReduceMotion       bool    `json:"reduceMotion"`
	ReduceTransparency bool    `json:"reduceTransparency"`
	HighContrast       bool    `json:"highContrast"`
	TextScale          float64 `json:"textScale"`
}

// MarshalJSON encodes the preferences with Accent as "#rrggbb"
// ("#rrggbbaa" when not opaque), or null where the desktop has none.
func (p ThemePreferences) MarshalJSON() ([]byte, error) {
	v := themePreferencesJSON{
		ReduceMotion:       p.ReduceMotion,
		ReduceTransparency: p.ReduceTransparency,
		HighContrast:       p.HighContrast,
		TextScale:          p.TextScale,
	}
	if c := p.Accent; c.A != 0 {
		s := fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
		if c.A != 255 {
			s += fmt.Sprintf("%02x", c.A)
		}
		v.Accent = &s
	}
	return json.Marshal(v)
}

// UnmarshalJSON decodes what MarshalJSON encodes.
func (p *ThemePreferences) UnmarshalJSON(b []byte) error {
	var v themePreferencesJSON
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*p = ThemePreferences{
		ReduceMotion:       v.ReduceMotion,
		ReduceTransparency: v.ReduceTransparency,
		HighContrast:       v.HighContrast,
		TextScale:          v.TextScale,
	}
	if v.Accent != nil {
		c, err := parseColor(*v.Accent)
		if err != nil {
			return err
		}
		p.Accent = color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A}
	}
	return nil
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
		if !App.initialized {
			return
		}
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
	if isMainThread() && !App.initialized {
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
	t.prefs, t.prefsOK = ThemePreferences{}, false
	fire(&t.onUpdated)
}
