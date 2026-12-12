package macos

import (
	"fmt"
	"os"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/sys/menu"
)

var fb *mock.Backend

func TestMain(m *testing.M) {
	fb = mock.New()
	host.SetTestBackend(fb)
	host.SetStopGrace(0)
	etch.App.SetName("EtchTest")
	etch.App.OnWindowAllClosed(func() {})
	if os.Getenv("ETCH_TEST_MACOS_PRERUN") == "1" {
		SetActivationPolicy(Accessory)
		Dock.SetMenu(menu.NewMenu([]*menu.MenuItem{{Label: "New Window"}}))
		etch.App.WhenReady(func() {
			if fb.DockMenu == nil || len(fb.DockMenu.Items) != 1 || fb.DockMenu.Items[0].Label != "New Window" {
				fmt.Fprintf(os.Stderr, "DockMenu = %+v, want New Window item\n", fb.DockMenu)
				os.Exit(1)
			}
			if CurrentActivationPolicy() != Accessory {
				fmt.Fprintf(os.Stderr, "ActivationPolicy = %q, want %q\n", CurrentActivationPolicy(), Accessory)
				os.Exit(1)
			}
			etch.App.Quit()
		})
		if err := etch.App.Run(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	etch.App.WhenReady(func() {
		go func() { os.Exit(m.Run()) }()
	})
	if err := etch.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func testWindow(t *testing.T, opts etch.WindowOptions) (*etch.Window, *mock.Window) {
	t.Helper()
	w, err := etch.NewWindow(opts)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	t.Cleanup(w.Destroy)
	wins := fb.Windows()
	return w, wins[len(wins)-1]
}
