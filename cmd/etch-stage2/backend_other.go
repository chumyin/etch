//go:build !darwin && !(linux && !android && (amd64 || arm64)) && !windows

package main

import (
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/unsupported"
)

func newNativeBackend() platform.Backend { return unsupported.New() }
