//go:build linux && !android && (amd64 || arm64)

package bootstrap

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/linux"
)

// NewBackend constructs the native OS backend for this host.
func NewBackend() driver.Backend { return linux.New() }
