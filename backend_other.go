//go:build !(darwin && !ios) && !(linux && !android && (amd64 || arm64)) && !(windows && (amd64 || arm64)) && !js && !ios && !android

package etch

import (
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/unsupported"
)

func newBackend() platform.Backend { return unsupported.New() }
