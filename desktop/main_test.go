//go:build !js

package desktop

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/fake"
	"github.com/ekesti/etch/internal/host"
)

var fb *fake.Backend

func TestMain(m *testing.M) {
	if os.Getenv("ETCH_TEST_SECOND_INSTANCE") == "1" {
		helper := fake.New()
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
	fb = fake.New()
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

func testWindow(t *testing.T, opts etch.WindowOptions) (*etch.Window, *fake.Window) {
	t.Helper()
	w := etch.NewWindow(opts)
	t.Cleanup(w.Destroy)
	wins := fb.Windows()
	return w, wins[len(wins)-1]
}
