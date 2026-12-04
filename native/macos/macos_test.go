package macos

import (
	"os"
	"os/exec"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/sys/menu"
)

func TestActivationPolicyAndDockHideShow(t *testing.T) {
	defer SetActivationPolicy(Regular)

	if got := GetActivationPolicy(); got != Regular {
		t.Fatalf("initial GetActivationPolicy() = %q, want %q", got, Regular)
	}

	Dock.Hide()
	if got := GetActivationPolicy(); got != Accessory {
		t.Errorf("after Dock.Hide(), GetActivationPolicy() = %q, want %q", got, Accessory)
	}

	Dock.Show()
	if got := GetActivationPolicy(); got != Regular {
		t.Errorf("after Dock.Show(), GetActivationPolicy() = %q, want %q", got, Regular)
	}

	SetActivationPolicy(Prohibited)
	if got := GetActivationPolicy(); got != Prohibited {
		t.Errorf("after SetActivationPolicy(Prohibited), got %q, want %q", got, Prohibited)
	}

	SetActivationPolicy("")
	if got := GetActivationPolicy(); got != Regular {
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
	Dock.SetBadge("3")
	_ = Dock.Badge()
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
		if got != expected {
			t.Errorf("constant %q != %q", got, expected)
		}
	}

	SetVibrancy(nil, VibrancySidebar) // must not panic
	if err := SetVibrancyTint(nil, "#204060"); err == nil {
		t.Error("SetVibrancyTint(nil, ...) succeeded, want error")
	}

	w, _ := testWindow(t, etch.WindowOptions{Transparent: true, Vibrancy: VibrancyGlass})
	SetVibrancy(w, VibrancySidebar)
	SetVibrancy(w, VibrancyGlassClear)
	SetVibrancy(w, VibrancyNone)

	if err := SetVibrancyTint(w, "#204060"); err != nil {
		t.Errorf("SetVibrancyTint valid color: %v", err)
	}
	if err := SetVibrancyTint(w, ""); err != nil {
		t.Errorf("SetVibrancyTint empty: %v", err)
	}
	if err := SetVibrancyTint(w, "not a color"); err == nil {
		t.Error("SetVibrancyTint invalid color succeeded")
	}
}
