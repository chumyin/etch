//go:build windows && (amd64 || arm64)

package etch

import (
	"github.com/ekesti/etch/internal/platform"
	win "github.com/ekesti/etch/internal/windows"
)

func newBackend() platform.Backend { return win.New() }

func linkMenuIcons() { win.LinkMenuIcons() }

func linkBadges() { win.LinkBadges() }
