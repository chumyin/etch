//go:build windows

package main

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/windows"
)

func newNativeBackend() driver.Backend { return windows.New() }
