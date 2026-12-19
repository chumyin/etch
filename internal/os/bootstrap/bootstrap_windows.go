//go:build windows && (amd64 || arm64)

package bootstrap

import (
	"ekesti.dev/etch/internal/os/driver"
	win "ekesti.dev/etch/internal/os/windows"
)

// NewBackend constructs the native OS backend for this host.
func NewBackend() driver.Backend {
	if b := resolveBackendOverride(); b != nil {
		return b
	}
	return win.New()
}
