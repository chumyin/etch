//go:build windows

package backend

import (
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/d3d11"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
)

func openPlatform(host platform.RenderHost, mode string) (gpu.Renderer, error) {
	switch mode {
	case "metal", "vulkan":
		return openSoftware(host), nil
	default: // "auto" or "d3d11"
		if r, err := d3d11.NewRenderer(nil, host); err == nil {
			return r, nil
		}
		return openSoftware(host), nil
	}
}

func openPlatformOffscreen(mode string, width, height int, scale float32) (gpu.Renderer, error) {
	switch mode {
	case "metal", "vulkan":
		return software.NewRenderer(width, height, scale), nil
	default: // "auto" or "d3d11"
		if r, err := d3d11.NewOffscreenRenderer(nil, width, height, scale); err == nil {
			return r, nil
		}
		return software.NewRenderer(width, height, scale), nil
	}
}
