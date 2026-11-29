//go:build linux && !android && (amd64 || arm64)

package etch

import (
	"github.com/ekesti/etch/internal/linux"
	"github.com/ekesti/etch/internal/platform"
)

func newBackend() platform.Backend { return linux.New() }
