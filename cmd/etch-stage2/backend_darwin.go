//go:build darwin

package main

import (
	"github.com/ekesti/etch/internal/darwin"
	"github.com/ekesti/etch/internal/platform"
)

func newNativeBackend() platform.Backend { return darwin.New() }
