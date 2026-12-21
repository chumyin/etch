package macos

import (
	"os"
	"os/exec"
	"testing"

	"ekesti.dev/etch"
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/host"
	"ekesti.dev/etch/sys/menu"
)

func TestActivationPolicyAndDockHideShow(t *testing.T) {
	defer SetActivationPolicy(Regular)

	if got := CurrentActivationPolicy(); got != Regular {
		t.Fatalf("initial CurrentActivationPolicy() = %q, want %q", got, Regular)
	}

	Dock.Hide()
	if got := CurrentActivationPolicy(); got != Accessory {
		t.Errorf("after Dock.Hide(), CurrentActivationPolicy() = %q, want %q", got, Accessory)
	}

	Dock.Show()
	if got := CurrentActivationPolicy(); got != Regular {
		t.Errorf("after Dock.Show(), CurrentActivationPolicy() = %q, want %q", got, Regular)
	}

	SetActivationPolicy(Prohibited)
	if got := CurrentActivationPolicy(); got != Prohibited {
		t.Errorf("after SetActivationPolicy(Prohibited), got %q, want %q", got, Prohibited)
	}

	SetActivationPolicy("")
	if got := CurrentActivationPolicy(); got != Regular {
		t.Errorf("after SetActivationPolicy(\"\"), got %q, want %q", got, Regular)
	}
}

func TestDockMenuAndActions(t *testing.T) {
	defer Dock.SetMenu(nil)

	m := menu.NewMenu([]*menu.MenuItem{
		{Label: "New Window"},
		{Label: "Preferences"},
	})
	Dock.SetMenu(m)
	if got := Dock.Menu(); got != m {
		t.Fatalf("Dock.Menu() = %v, want %v", got, m)
	}
	snap := host.OnMainValue(func() *driver.Menu { return fb.DockMenu })
	if snap == nil || len(snap.Items) != 2 || snap.Items[0].Label != "New Window" || snap.Items[1].Label != "Preferences" {
		t.Fatalf("fb.DockMenu = %+v, want 2 items", snap)
	}

	Dock.SetMenu(nil)
	if got := Dock.Menu(); got != nil {
		t.Errorf("after SetMenu(nil), Dock.Menu() = %v, want nil", got)
	}
	if snap := host.OnMainValue(func() *driver.Menu { return fb.DockMenu }); snap != nil {
		t.Errorf("after SetMenu(nil), fb.DockMenu = %+v, want nil", snap)
	}

	// Exercise remaining Dock methods against mock.Backend.
	id := Dock.Bounce(true)
	Dock.CancelBounce(id)
	if err := Dock.SetIcon(nil); err != nil {
		t.Errorf("Dock.SetIcon(nil): %v", err)
	}
}

func TestDockBeforeRun(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "ETCH_TEST_MACOS_PRERUN=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pre-run helper failed: %v\n%s", err, out)
	}
}

func TestVibrancy(t *testing.T) {
	want := map[Vibrancy]string{
		VibrancyNone:         "",
		VibrancyWindow:       "window",
		VibrancyContent:      "content",
		VibrancySidebar:      "sidebar",
		VibrancyHeader:       "header",
		VibrancyTitlebar:     "titlebar",
		VibrancyUnderWindow:  "under-window",
		VibrancyUnderPage:    "under-page",
		VibrancyMenu:         "menu",
		VibrancyPopover:      "popover",
		VibrancyHUD:          "hud",
		VibrancySheet:        "sheet",
		VibrancyTooltip:      "tooltip",
		VibrancySelection:    "selection",
		VibrancyFullScreenUI: "fullscreen-ui",
		VibrancyGlass:        "glass",
		VibrancyGlassClear:   "glass-clear",
	}
	for got, expected := range want {
		if string(got) != expected {
			t.Errorf("constant %q != %q", got, expected)
		}
	}

	w, fw := testWindow(t, etch.WindowOptions{Transparent: true, Vibrancy: VibrancyGlass})
	w.SetVibrancy(VibrancySidebar)
	w.SetVibrancy(VibrancyGlassClear)
	w.SetVibrancy(VibrancyNone)

	SetWindowActiveAppearance(w, true)
	if !fw.ActiveAppearance() {
		t.Error("SetWindowActiveAppearance(w, true) did not reach the backend")
	}
	SetWindowActiveAppearance(w, false)
	if fw.ActiveAppearance() {
		t.Error("SetWindowActiveAppearance(w, false) did not reach the backend")
	}

	if err := w.SetVibrancyTint("#204060"); err != nil {
		t.Errorf("SetVibrancyTint valid color: %v", err)
	}
	if err := w.SetVibrancyTint(""); err != nil {
		t.Errorf("SetVibrancyTint empty: %v", err)
	}
	if err := w.SetVibrancyTint("not a color"); err == nil {
		t.Error("SetVibrancyTint invalid color succeeded")
	}

	// Interactive & GlassOptions helpers.
	w.SetVibrancyInteractive(true)
	w.SetVibrancyInteractive(false)
	if err := SetWindowGlass(w, GlassOptions{Clear: true, Interactive: true, Tint: "#204060"}); err != nil {
		t.Errorf("SetWindowGlass valid: %v", err)
	}
	if err := SetWindowGlass(w, GlassOptions{Tint: "not a color"}); err == nil {
		t.Error("SetWindowGlass invalid tint succeeded")
	}
	if err := SetWindowGlass(nil, GlassOptions{Clear: true, Interactive: true}); err != nil {
		t.Errorf("SetWindowGlass(nil): %v", err)
	}
	_ = GlassSupported()
}
