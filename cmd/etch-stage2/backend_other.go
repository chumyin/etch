//go:build !darwin && !(linux && !android && (amd64 || arm64)) && !windows

package main

import (
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/stub"
)

func newNativeBackend() driver.Backend { return stub.New() }
