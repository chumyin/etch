//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

// TestOverlayWindow makes a layer surface of a frameless window above
// others and out of the taskbar, and of no window with a frame, a parent or
// a role of its own.
func TestOverlayWindow(t *testing.T) {
	overlay := func() driver.WindowOptions {
		return driver.WindowOptions{AlwaysOnTop: true, SkipTaskbar: true, Frameless: true}
	}
	if o := overlay(); !overlayWindow(&o) {
		t.Error("a frameless always-on-top window out of the taskbar is no overlay")
	}
	for name, change := range map[string]func(*driver.WindowOptions){
		"not on top":     func(o *driver.WindowOptions) { o.AlwaysOnTop = false },
		"in the taskbar": func(o *driver.WindowOptions) { o.SkipTaskbar = false },
		"with a frame":   func(o *driver.WindowOptions) { o.Frameless = false },
		"a panel":        func(o *driver.WindowOptions) { o.Panel = true },
		"a flyout":       func(o *driver.WindowOptions) { o.Flyout = &driver.Flyout{} },
		"a child":        func(o *driver.WindowOptions) { o.Parent = &window{} },
	} {
		o := overlay()
		change(&o)
		if overlayWindow(&o) {
			t.Errorf("%s: an overlay", name)
		}
	}
}
