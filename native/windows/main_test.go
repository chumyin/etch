package windows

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
