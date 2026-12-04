//go:build linux && !android && (amd64 || arm64)

package main

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/linux"
)

func newNativeBackend() driver.Backend { return linux.New() }
