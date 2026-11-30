package etch

import (
	"errors"
	"image/color"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/testwait"
)

func TestThemeSourceAndUpdated(t *testing.T) {
	t.Cleanup(func() { Theme.SetSource(ThemeSystem) })
	var themed atomic.Int32
	off := Theme.OnUpdated(func() { themed.Add(1) })
	defer off()
	Theme.SetSource(ThemeDark)
	if !Theme.IsDark() || Theme.Source() != ThemeDark || themed.Load() != 1 {
		t.Errorf("SetSource(ThemeDark): isDark=%v source=%q updates=%d", Theme.IsDark(), Theme.Source(), themed.Load())
	}
}

func TestInvalidBackgroundColor(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected panic for invalid color")
		}
	}()
	NewWindow(WindowOptions{BackgroundColor: "nope"})
}

func TestBackgroundFollowsTheme(t *testing.T) {
	light, dark := platform.Color{R: 0xf6, G: 0xf7, B: 0xf9, A: 255}, platform.Color{R: 0x0f, G: 0x11, B: 0x15, A: 255}
	w, fw := testWindow(t, WindowOptions{BackgroundColor: "light-dark(#f6f7f9, rgb(15, 17, 21))"})
	if c := fw.Opts.BackgroundColor; c == nil || *c != light {
		t.Errorf("initial background: %v", c)
	}
	Theme.SetSource(ThemeDark)
	defer Theme.SetSource(ThemeSystem)
	if fw.Background != dark {
		t.Errorf("dark background: %v", fw.Background)
	}
	_, dfw := testWindow(t, WindowOptions{BackgroundColor: "light-dark(#f6f7f9, #0f1115)"})
	if c := dfw.Opts.BackgroundColor; c == nil || *c != dark {
		t.Errorf("background of a window created in dark mode: %v", c)
	}
	_, tfw := testWindow(t, WindowOptions{Transparent: true, BackgroundColor: "light-dark(#f6f7f9, #0f1115)"})
	if err := w.SetBackgroundColor("light-dark(#fff, #000)"); err != nil || fw.Background != (platform.Color{A: 255}) {
		t.Errorf("SetBackgroundColor: %v, %v", fw.Background, err)
	}
	Theme.SetSource(ThemeLight)
	if fw.Background != (platform.Color{R: 255, G: 255, B: 255, A: 255}) {
		t.Errorf("light background: %v", fw.Background)
	}
	if tfw.Background != (platform.Color{}) {
		t.Errorf("a theme change gave a transparent window a background: %v", tfw.Background)
	}
	if err := w.SetBackgroundColor("light-dark(#fff)"); err == nil {
		t.Error("SetBackgroundColor accepted an invalid color")
	}
}

func TestThemePreferences(t *testing.T) {
	// A desktop that reports no custom accent or accessibility overrides uses default TextScale 1.
	onMain(func() { fb.SetPreferences(platform.Preferences{}) })
	defer onMain(func() { fb.SetPreferences(platform.Preferences{}) })
	if p := Theme.Preferences(); p != (ThemePreferences{TextScale: 1}) {
		t.Errorf("Preferences without a desktop = %+v, want TextScale 1", p)
	}

	onMain(func() {
		fb.SetPreferences(platform.Preferences{
			Accent:             platform.Color{R: 255, G: 128, B: 0, A: 255},
			ReduceMotion:       true,
			ReduceTransparency: true,
			HighContrast:       true,
			TextScale:          1.25,
		})
	})
	want := ThemePreferences{
		Accent:             color.NRGBA{R: 255, G: 128, B: 0, A: 255},
		ReduceMotion:       true,
		ReduceTransparency: true,
		HighContrast:       true,
		TextScale:          1.25,
	}
	if p := Theme.Preferences(); p != want {
		t.Errorf("Preferences = %+v, want %+v", p, want)
	}

	// Safe from any goroutine.
	done := make(chan ThemePreferences, 1)
	go func() { done <- Theme.Preferences() }()
	if p := testwait.For(t, "Theme.Preferences from another goroutine", done); p != want {
		t.Errorf("Preferences from another goroutine = %+v, want %+v", p, want)
	}
}

// TestThemeGTKCSS verifies that Theme.SetGTKCSS forwards stylesheets to the
// backend from any goroutine, replaces prior sheets on success, and leaves the
// previous sheet intact when loading fails.
func TestThemeGTKCSS(t *testing.T) {
	defer onMain(func() { fb.StyleSheet, fb.StyleSheetError = "", nil })
	sheet := func() string {
		return onMainValue(func() string { return fb.StyleSheet })
	}
	for _, css := range []string{"headerbar { min-height: 46px; }", "button.titlebutton { min-width: 24px; }"} {
		if err := Theme.SetGTKCSS(css); err != nil {
			t.Fatal(err)
		}
		if got := sheet(); got != css {
			t.Errorf("sheet = %q, want %q", got, css)
		}
	}

	parse := errors.New("<data>:1:29: not a number")
	onMain(func() { fb.StyleSheetError = parse })
	err := Theme.SetGTKCSS("button.titlebutton { min-width: nonsense; }")
	if !errors.Is(err, parse) || err.Error() != "etch: Theme.SetGTKCSS: <data>:1:29: not a number" {
		t.Errorf("SetGTKCSS of a sheet that does not load = %v, want the backend's error", err)
	}
	if got := sheet(); got != "button.titlebutton { min-width: 24px; }" {
		t.Errorf("sheet after one that does not load = %q, want the one before", got)
	}
}

// TestThemeWindowButtons checks that Theme.WindowButtons reports the backend's
// button layout (or empty under a tiling window manager) and falls back cleanly.
func TestThemeWindowButtons(t *testing.T) {
	defer onMain(func() { fb.StartButtons, fb.EndButtons = nil, nil })
	onMain(func() { fb.StartButtons, fb.EndButtons = []string{"close"}, []string{"minimize", "maximize"} })
	b := Theme.WindowButtons()
	if !slices.Equal(b.Start, []string{"close"}) || !slices.Equal(b.End, []string{"minimize", "maximize"}) {
		t.Errorf("WindowButtons = %+v, want the backend's layout", b)
	}
	if b.Empty() || !b.Has("close") || !b.Has("maximize") {
		t.Errorf("Empty, Has of %+v", b)
	}
	onMain(func() { fb.StartButtons, fb.EndButtons = nil, nil })
	if b := Theme.WindowButtons(); !b.Empty() || b.Has("close") {
		t.Errorf("WindowButtons with none = %+v, want empty", b)
	}
	if b := defaultWindowButtons("windows"); !slices.Equal(b.End, []string{"minimize", "maximize", "close"}) || len(b.Start) != 0 {
		t.Errorf("defaultWindowButtons(windows) = %+v", b)
	}
	if b := defaultWindowButtons("darwin"); !slices.Equal(b.Start, []string{"close", "minimize", "maximize"}) {
		t.Errorf("defaultWindowButtons(darwin) = %+v", b)
	}
}

// TestThemePreferencesAreReadOnce checks that the desktop is queried once per
// preference change and cached until the backend invalidates it.
func TestThemePreferencesAreReadOnce(t *testing.T) {
	onMain(func() { fb.SetPreferences(platform.Preferences{Accent: platform.Color{R: 1, G: 2, B: 3, A: 255}}) })
	defer onMain(func() { fb.SetPreferences(platform.Preferences{}) })
	var changed atomic.Int32
	off := Theme.OnUpdated(func() { changed.Add(1) })
	defer off()

	if p := Theme.Preferences(); p.Accent.R != 1 {
		t.Fatalf("Preferences = %+v", p)
	}
	before := fb.PreferenceReads()
	for range 3 {
		if p := Theme.Preferences(); p.Accent.R != 1 {
			t.Fatalf("Preferences = %+v", p)
		}
	}
	if n := fb.PreferenceReads() - before; n != 0 {
		t.Errorf("Preferences read the desktop %d more times, want 0", n)
	}

	onMain(func() { fb.SetPreferences(platform.Preferences{Accent: platform.Color{G: 9, A: 255}, TextScale: 2}) })
	if p := Theme.Preferences(); p.Accent.G != 9 || p.TextScale != 2 {
		t.Errorf("Preferences after a change = %+v", p)
	}
	if n := changed.Load(); n != 1 {
		t.Errorf("OnUpdated fired %d times, want 1", n)
	}
	before = fb.PreferenceReads()
	_ = Theme.Preferences()
	if n := fb.PreferenceReads() - before; n != 0 {
		t.Errorf("Preferences read the desktop %d times after a change, want 0", n)
	}
}

func TestParseColor(t *testing.T) {
	rgba := func(r, g, b, a uint8) platform.Color { return platform.Color{R: r, G: g, B: b, A: a} }
	tests := map[string]platform.Color{
		"#fff":                  rgba(255, 255, 255, 255),
		"#11223344":             rgba(0x11, 0x22, 0x33, 0x44),
		"#1e1e1e":               rgba(0x1e, 0x1e, 0x1e, 255),
		"rgb(10, 20, 30)":       rgba(10, 20, 30, 255),
		"rgba(10,20,30,0.5)":    rgba(10, 20, 30, 128),
		"rgb(100% 0% 0% / 50%)": rgba(255, 0, 0, 128),
		"transparent":           {},
	}
	for in, want := range tests {
		got, err := parseColor(in)
		if err != nil || got != want {
			t.Errorf("parseColor(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "#12", "red", "rgb(1,2)", "#zzzzzz"} {
		if _, err := parseColor(bad); err == nil {
			t.Errorf("parseColor(%q) should fail", bad)
		}
	}
}

func TestParseBackground(t *testing.T) {
	white, black := platform.Color{R: 255, G: 255, B: 255, A: 255}, platform.Color{A: 255}
	tests := map[string]background{
		"#fff":                                 {white, white},
		"light-dark(#fff, #000)":               {white, black},
		" Light-Dark( #FFF,rgb(0, 0, 0) ) ":    {white, black},
		"light-dark(rgb(255 255 255), #000f)":  {white, black},
		"light-dark(transparent, transparent)": {},
	}
	for in, want := range tests {
		if got, err := parseBackground(in); err != nil || got != want {
			t.Errorf("parseBackground(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "light-dark(#fff)", "light-dark(#fff, #000", "light-dark(#fff, #000, #111)", "light-dark(#fff, red)", "light-dark()"} {
		if _, err := parseBackground(bad); err == nil {
			t.Errorf("parseBackground(%q) should fail", bad)
		}
	}
}
