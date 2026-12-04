//go:build linux && !android && (amd64 || arm64)

package linux

import "github.com/ekesti/etch/internal/os/driver"

// The core reaches a window's input region through the interface alone.
var _ driver.InputRegionWindow = (*window)(nil)
