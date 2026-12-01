//go:build linux && !android && (amd64 || arm64)

package main

import (
	"github.com/ekesti/etch/internal/linux"
	"github.com/ekesti/etch/internal/platform"
)

func newNativeBackend() platform.Backend { return linux.New() }
