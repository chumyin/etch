//go:build !(darwin && !ios) && !(linux && !android && (amd64 || arm64)) && !(windows && (amd64 || arm64))

package bootstrap

import (
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/stub"
)

// NewBackend constructs the native OS backend for this host.
func NewBackend() driver.Backend {
	if b := resolveBackendOverride(); b != nil {
		return b
	}
	return stub.New()
}
