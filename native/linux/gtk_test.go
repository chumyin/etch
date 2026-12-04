package linux

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/ekesti/etch/internal/os/host"
)

// TestSetGTKCSS verifies that SetGTKCSS forwards stylesheets to the backend
// from any goroutine, replaces prior sheets on success, and leaves the
// previous sheet intact when loading fails.
func TestSetGTKCSS(t *testing.T) {
	defer host.OnMain(func() { fb.StyleSheet, fb.StyleSheetError = "", nil })
	sheet := func() string {
		return host.OnMainValue(func() string { return fb.StyleSheet })
	}

	for _, css := range []string{
		"headerbar { min-height: 46px; }",
		"button.titlebutton { min-width: 24px; }",
	} {
		if err := SetGTKCSS(css); err != nil {
			t.Fatal(err)
		}
		if got := sheet(); got != css {
			t.Errorf("sheet = %q, want %q", got, css)
		}
	}

	// Safe from another goroutine.
	done := make(chan error, 1)
	go func() {
		done <- SetGTKCSS("headerbar { padding: 4px; }")
	}()
	if err := <-done; err != nil {
		t.Fatalf("SetGTKCSS from goroutine: %v", err)
	}
	if got := sheet(); got != "headerbar { padding: 4px; }" {
		t.Errorf("sheet after goroutine call = %q", got)
	}

	// Errors preserve the previous sheet.
	parseErr := errors.New("<data>:1:29: not a number")
	host.OnMain(func() { fb.StyleSheetError = parseErr })
	err := SetGTKCSS("button.titlebutton { min-width: nonsense; }")
	if !errors.Is(err, parseErr) || err.Error() != "etch: SetGTKCSS: <data>:1:29: not a number" {
		t.Errorf("SetGTKCSS error = %v, want wrapped %v", err, parseErr)
	}
	if got := sheet(); got != "headerbar { padding: 4px; }" {
		t.Errorf("sheet after error = %q, want previous sheet", got)
	}
}

func TestSetGTKCSSBeforeRun(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "ETCH_TEST_GTK_PRERUN=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pre-run helper failed: %v\n%s", err, out)
	}
}
