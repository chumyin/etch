package theme

import (
	"image/color"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/testutil"
)

func TestThemeSourceAndUpdated(t *testing.T) {
	t.Cleanup(func() { Theme.SetSource(System) })
	var themed atomic.Int32
	off := Theme.OnUpdated(func() { themed.Add(1) })
	defer off()
	Theme.SetSource(Dark)
	if !Theme.IsDark() || Theme.Source() != Dark || themed.Load() != 1 {
		t.Errorf("SetSource(Dark): isDark=%v source=%q updates=%d", Theme.IsDark(), Theme.Source(), themed.Load())
	}
}

func TestInvalidBackgroundColor(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("expected panic for invalid color")
		}
	}()
	etch.NewWindow(etch.WindowOptions{BackgroundColor: "nope"})
}

func TestBackgroundFollowsTheme(t *testing.T) {
	light, dark := driver.Color{R: 0xf6, G: 0xf7, B: 0xf9, A: 255}, driver.Color{R: 0x0f, G: 0x11, B: 0x15, A: 255}
	w, fw := testWindow(t, etch.WindowOptions{BackgroundColor: "light-dark(#f6f7f9, rgb(15, 17, 21))"})
	if c := fw.Opts.BackgroundColor; c == nil || *c != light {
		t.Errorf("initial background: %v", c)
	}
	Theme.SetSource(Dark)
	defer Theme.SetSource(System)
	if fw.Background != dark {
		t.Errorf("dark background: %v", fw.Background)
	}
	_, dfw := testWindow(t, etch.WindowOptions{BackgroundColor: "light-dark(#f6f7f9, #0f1115)"})
	if c := dfw.Opts.BackgroundColor; c == nil || *c != dark {
		t.Errorf("background of a window created in dark mode: %v", c)
	}
	_, tfw := testWindow(t, etch.WindowOptions{Transparent: true, BackgroundColor: "light-dark(#f6f7f9, #0f1115)"})
	if err := w.SetBackgroundColor("light-dark(#fff, #000)"); err != nil || fw.Background != (driver.Color{A: 255}) {
		t.Errorf("SetBackgroundColor: %v, %v", fw.Background, err)
	}
	Theme.SetSource(Light)
	if fw.Background != (driver.Color{R: 255, G: 255, B: 255, A: 255}) {
		t.Errorf("light background: %v", fw.Background)
	}
	if tfw.Background != (driver.Color{}) {
		t.Errorf("a theme change gave a transparent window a background: %v", tfw.Background)
	}
	if err := w.SetBackgroundColor("light-dark(#fff)"); err == nil {
		t.Error("SetBackgroundColor accepted an invalid color")
	}
}

func TestThemePreferences(t *testing.T) {
	// A desktop that reports no custom accent or accessibility overrides uses default TextScale 1.
	host.OnMain(func() { fb.SetPreferences(driver.Preferences{}) })
	defer host.OnMain(func() { fb.SetPreferences(driver.Preferences{}) })
	if p := Theme.Preferences(); p != (Preferences{TextScale: 1}) {
		t.Errorf("Preferences without a desktop = %+v, want TextScale 1", p)
	}

	host.OnMain(func() {
		fb.SetPreferences(driver.Preferences{
			Accent:             driver.Color{R: 255, G: 128, B: 0, A: 255},
			ReduceMotion:       true,
			ReduceTransparency: true,
			HighContrast:       true,
			TextScale:          1.25,
		})
	})
	want := Preferences{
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
	done := make(chan Preferences, 1)
	go func() { done <- Theme.Preferences() }()
	if p := testutil.For(t, "Theme.Preferences from another goroutine", done); p != want {
		t.Errorf("Preferences from another goroutine = %+v, want %+v", p, want)
	}
}

// TestThemeWindowButtons checks that Theme.WindowButtons reports the backend's
// button layout (or empty under a tiling window manager) and falls back cleanly.
func TestThemeWindowButtons(t *testing.T) {
	defer host.OnMain(func() { fb.StartButtons, fb.EndButtons = nil, nil })
	host.OnMain(func() { fb.StartButtons, fb.EndButtons = []string{"close"}, []string{"minimize", "maximize"} })
	b := Theme.WindowButtons()
	if !slices.Equal(b.Start, []string{"close"}) || !slices.Equal(b.End, []string{"minimize", "maximize"}) {
		t.Errorf("WindowButtons = %+v, want the backend's layout", b)
	}
	if b.Empty() || !b.Has("close") || !b.Has("maximize") {
		t.Errorf("Empty, Has of %+v", b)
	}
	host.OnMain(func() { fb.StartButtons, fb.EndButtons = nil, nil })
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
	host.OnMain(func() { fb.SetPreferences(driver.Preferences{Accent: driver.Color{R: 1, G: 2, B: 3, A: 255}}) })
	defer host.OnMain(func() { fb.SetPreferences(driver.Preferences{}) })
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

	host.OnMain(func() { fb.SetPreferences(driver.Preferences{Accent: driver.Color{G: 9, A: 255}, TextScale: 2}) })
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
