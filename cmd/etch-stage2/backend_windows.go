//go:build windows

package main

import (
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/windows"
)

func newNativeBackend() platform.Backend { return windows.New() }
