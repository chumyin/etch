//go:build linux && !android && (amd64 || arm64)

package backend

import (
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/gpu/vulkan"
	"github.com/ekesti/etch/internal/platform"
)

func openPlatform(host platform.RenderHost, mode string) (gpu.Renderer, error) {
	switch mode {
	case "metal", "d3d11":
		return openSoftware(host), nil
	default: // "auto" or "vulkan"
		if r, err := vulkan.NewRenderer(nil, host); err == nil {
			return r, nil
		}
		return openSoftware(host), nil
	}
}

func openPlatformOffscreen(mode string, width, height int, scale float32) (gpu.Renderer, error) {
	switch mode {
	case "metal", "d3d11":
		return software.NewRenderer(width, height, scale), nil
	default: // "auto" or "vulkan"
		if r, err := vulkan.NewOffscreenRenderer(nil, width, height, scale); err == nil {
			return r, nil
		}
		return software.NewRenderer(width, height, scale), nil
	}
}
