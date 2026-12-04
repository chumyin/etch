//go:build darwin && !ios

package bootstrap

import (
	"github.com/ekesti/etch/internal/os/darwin"
	"github.com/ekesti/etch/internal/os/driver"
)

// NewBackend constructs the native OS backend for this host.
func NewBackend() driver.Backend {
	if b := resolveBackendOverride(); b != nil {
		return b
	}
	return darwin.New()
}
