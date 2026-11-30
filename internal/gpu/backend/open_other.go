//go:build !darwin && !windows && !(linux && !android && (amd64 || arm64))

package backend

import (
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
)

func openPlatform(host platform.RenderHost, _ string) (gpu.Renderer, error) {
	return openSoftware(host), nil
}

func openPlatformOffscreen(_ string, width, height int, scale float32) (gpu.Renderer, error) {
	return software.NewRenderer(width, height, scale), nil
}
