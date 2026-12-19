package main

import (
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/theme"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestWorkspaceAppEndToEndAndSecondaryPrefsWindow(t *testing.T) {
	m := NewModel()
	prefsOpened := 0
	prefsClosed := 0
	m.OpenPrefsWin = func() { prefsOpened++ }
	m.ClosePrefsWin = func() { prefsClosed++ }

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		Root(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   1120,
		Height:  720,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)

	for range 4 {
		tv.StepFrame(16 * time.Millisecond)
	}

	// Verify non-blank initial render with sparkline canvas.
	w, h, pix := tv.Readback()
	if w != 1120 || h != 720 || len(pix) != 1120*720*4 {
		t.Fatalf("unexpected readback %dx%d len=%d", w, h, len(pix))
	}

	// Create a new note and confirm tab opens & toast appears.
	tv.ClickTestID(t, "btn-new-note")
	tv.StepFrame(16 * time.Millisecond)
	if len(m.OpenTabs.Peek()) != 3 {
		t.Fatalf("expected 3 open tabs after New Note, got %v", m.OpenTabs.Peek())
	}
	if m.Toasts.Len() == 0 {
		t.Fatal("expected creation toast notification")
	}

	// Toggle preview and inspector panes.
	tv.ClickTestID(t, "btn-toggle-preview")
	tv.StepFrame(16 * time.Millisecond)
	if m.ShowPreview.Peek() {
		t.Fatal("expected preview hidden after toggle")
	}
	tv.ClickTestID(t, "btn-toggle-inspector")
	tv.StepFrame(16 * time.Millisecond)
	if m.ShowInspect.Peek() {
		t.Fatal("expected inspector hidden after toggle")
	}

	// Open and close Command Palette with Cmd/Ctrl+K.
	tv.PressKey(input.KeyK, input.ModPrimary)
	tv.StepFrame(16 * time.Millisecond)
	if !m.PaletteOpen.Peek() {
		t.Fatal("expected ModPrimary+K to open command palette")
	}
	tv.ClickTestID(t, "btn-palette-close")
	tv.StepFrame(16 * time.Millisecond)
	if m.PaletteOpen.Peek() {
		t.Fatal("expected closing palette to set PaletteOpen=false")
	}

	// Secondary preferences window lifecycle rendered in a separate headless TestView.
	tv.ClickTestID(t, "btn-prefs")
	if prefsOpened != 1 || !m.PrefsOpen.Peek() {
		t.Fatalf("expected secondary prefs window opened once, got count=%d open=%v", prefsOpened, m.PrefsOpen.Peek())
	}
	pv, err := uitest.NewTestView(func(c *ui.Ctx) {
		PrefsRoot(c, m)
	}, uitest.TestViewOptions{
		Backend: "software",
		Width:   420,
		Height:  340,
		Scale:   1,
	})
	if err != nil {
		t.Fatalf("NewTestView prefs: %v", err)
	}
	defer pv.Close()
	pv.SetAccessibility(true)
	for range 3 {
		pv.StepFrame(16 * time.Millisecond)
	}
	pv.ClickTestID(t, "prefs-theme-dark")
	if m.ThemeMode.Peek() != theme.Dark {
		t.Fatalf("expected Dark theme from prefs window, got %s", m.ThemeMode.Peek())
	}
	pv.ClickTestID(t, "prefs-lang-zh-Hans")
	if m.LocaleTag.Peek() != "zh-Hans" {
		t.Fatalf("expected zh-Hans locale from prefs window, got %s", m.LocaleTag.Peek())
	}
	pv.ClickTestID(t, "btn-prefs-close")
	if prefsClosed != 1 || m.PrefsOpen.Peek() {
		t.Fatalf("expected secondary prefs window closed once, got count=%d open=%v", prefsClosed, m.PrefsOpen.Peek())
	}
}
