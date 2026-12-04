package linux

import (
	"fmt"
	"log"

	_ "github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// SetGTKCSS styles the chrome widgets GTK draws for the app on Linux.
// Calling it before etch.App.Run defers application until the backend is
// initialized. On platforms whose backend does not implement
// driver.StyleBackend, it is a no-op and returns nil.
func SetGTKCSS(css string) error {
	if _, ok := host.Backend().(driver.StyleBackend); !ok {
		return nil
	}
	if !host.Initialized() && host.IsMainThread() {
		host.SetPendingGTKCSS(func() {
			if err := setGTKCSS(css); err != nil {
				log.Print(err)
			}
		})
		return nil
	}
	return host.OnMainValue(func() error { return setGTKCSS(css) })
}

func setGTKCSS(css string) error {
	sb, ok := host.Backend().(driver.StyleBackend)
	if !ok {
		return nil
	}
	if err := sb.SetStyleSheet(css); err != nil {
		return fmt.Errorf("etch: SetGTKCSS: %w", err)
	}
	return nil
}
