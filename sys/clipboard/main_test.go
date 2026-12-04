package clipboard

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
