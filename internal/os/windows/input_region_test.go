//go:build windows && (amd64 || arm64)

package windows

import "github.com/ekesti/etch/internal/os/driver"

// The core reaches a window's input region through the interface alone.
var _ driver.InputRegionWindow = (*window)(nil)
