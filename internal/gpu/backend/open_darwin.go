//go:build darwin

package backend

import (
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/gpu/vulkan"
	"github.com/ekesti/etch/internal/platform"
)

func openPlatform(host platform.RenderHost, mode string) (gpu.Renderer, error) {
	switch mode {
	case "vulkan":
		if r, err := vulkan.NewRenderer(nil, host); err == nil {
			return r, nil
		}
		return openSoftware(host), nil
	case "d3d11":
		return openSoftware(host), nil
	default: // "auto" or "metal"
		if r, err := metal.NewRenderer(nil, host); err == nil {
			return r, nil
		}
		return openSoftware(host), nil
	}
}

func openPlatformOffscreen(mode string, width, height int, scale float32) (gpu.Renderer, error) {
	switch mode {
	case "vulkan":
		if r, err := vulkan.NewOffscreenRenderer(nil, width, height, scale); err == nil {
			return r, nil
		}
		return software.NewRenderer(width, height, scale), nil
	case "d3d11":
		return software.NewRenderer(width, height, scale), nil
	default: // "auto" or "metal"
		if r, err := metal.NewOffscreenRenderer(nil, width, height, scale); err == nil {
			return r, nil
		}
		return software.NewRenderer(width, height, scale), nil
	}
}
