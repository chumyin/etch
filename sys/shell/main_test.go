package shell

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/os/mock"
)

var fb *mock.Backend

func TestMain(m *testing.M) {
	if os.Getenv("ETCH_TEST_SECOND_INSTANCE") == "1" {
		helper := mock.New()
		host.SetTestBackend(helper)
		host.SetPackageMeta("", "", os.Getenv("ETCH_TEST_IDENTIFIER"), "", "")
		etch.App.SetName(cmp.Or(os.Getenv("ETCH_TEST_INSTANCE_NAME"), "EtchTest"))
		singleInstanceTestHelper(helper)
		os.Exit(0)
	}
	if os.Getenv("ETCH_TEST_INSTANCE_CHILD") == "1" {
		fmt.Println("child started")
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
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
