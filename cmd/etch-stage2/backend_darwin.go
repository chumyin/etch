//go:build darwin

package main

import (
	"github.com/ekesti/etch/internal/os/darwin"
	"github.com/ekesti/etch/internal/os/driver"
)

func newNativeBackend() driver.Backend { return darwin.New() }
