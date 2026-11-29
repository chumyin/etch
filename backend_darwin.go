//go:build darwin && !ios

package etch

import (
	"github.com/ekesti/etch/internal/darwin"
	"github.com/ekesti/etch/internal/platform"
)

func newBackend() platform.Backend { return darwin.New() }

func linkMenuIcons() { darwin.LinkMenuIcons() }
