//go:build darwin

package backend

import (
	"fmt"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/gpu/vulkan"
	"github.com/ekesti/etch/internal/platform"
)

func openPlatform(host platform.RenderHost, mode string) (gpu.Renderer, error) {
	switch mode {
	case "metal":
		r, err := metal.NewRenderer(nil, host)
		if err != nil {
			return nil, fmt.Errorf("gpu/backend: metal init failed: %w", err)
		}
		return r, nil
	case "vulkan":
		r, err := vulkan.NewRenderer(nil, host)
		if err != nil {
			return nil, fmt.Errorf("gpu/backend: vulkan init failed: %w", err)
		}
		return r, nil
	case "auto":
		if r, err := metal.NewRenderer(nil, host); err == nil {
			return r, nil
		}
		return openSoftware(host), nil
	default:
		return nil, fmt.Errorf("gpu/backend: backend %q is not supported on darwin", mode)
	}
}

func openPlatformOffscreen(mode string, width, height int, scale float32) (gpu.Renderer, error) {
	switch mode {
	case "metal":
		r, err := metal.NewOffscreenRenderer(nil, width, height, scale)
		if err != nil {
			return nil, fmt.Errorf("gpu/backend: metal offscreen init failed: %w", err)
		}
		return r, nil
	case "vulkan":
		r, err := vulkan.NewOffscreenRenderer(nil, width, height, scale)
		if err != nil {
			return nil, fmt.Errorf("gpu/backend: vulkan offscreen init failed: %w", err)
		}
		return r, nil
	case "auto":
		if r, err := metal.NewOffscreenRenderer(nil, width, height, scale); err == nil {
			return r, nil
		}
		return software.NewRenderer(width, height, scale), nil
	default:
		return nil, fmt.Errorf("gpu/backend: backend %q is not supported on darwin", mode)
	}
}
