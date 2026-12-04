//go:build windows && (amd64 || arm64)

package bootstrap

import (
	"github.com/ekesti/etch/internal/os/driver"
	win "github.com/ekesti/etch/internal/os/windows"
)

// NewBackend constructs the native OS backend for this host.
func NewBackend() driver.Backend {
	if b := resolveBackendOverride(); b != nil {
		return b
	}
	return win.New()
}
