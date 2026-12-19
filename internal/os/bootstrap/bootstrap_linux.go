//go:build linux && !android && (amd64 || arm64)

package bootstrap

import (
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/linux"
)

// NewBackend constructs the native OS backend for this host.
func NewBackend() driver.Backend {
	if b := resolveBackendOverride(); b != nil {
		return b
	}
	return linux.New()
}
