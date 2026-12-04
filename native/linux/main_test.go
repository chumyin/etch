package linux

import (
	"fmt"
	"os"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/os/mock"
)

var fb *mock.Backend

func TestMain(m *testing.M) {
	fb = mock.New()
	host.SetTestBackend(fb)
	host.SetStopGrace(0)
	etch.App.SetName("EtchTest")
	etch.App.OnWindowAllClosed(func() {})
	if os.Getenv("ETCH_TEST_GTK_PRERUN") == "1" {
		if err := SetGTKCSS("headerbar {}"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		etch.App.WhenReady(func() {
			if fb.StyleSheet != "headerbar {}" {
				fmt.Fprintf(os.Stderr, "StyleSheet = %q, want %q\n", fb.StyleSheet, "headerbar {}")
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
