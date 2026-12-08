//go:build windows

package gpu

import (
	"fmt"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/d3d11"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
)

func prewarmPlatform(string) {}

func openPlatform(host driver.RenderHost, mode string) (gpu.Renderer, error) {
	switch mode {
	case "d3d11":
		r, err := d3d11.NewRenderer(nil, host)
		if err != nil {
			return nil, fmt.Errorf("gpu/backend: d3d11 init failed: %w", err)
		}
		return r, nil
	case "auto":
		if r, err := d3d11.NewRenderer(nil, host); err == nil {
			return r, nil
		}
		return openSoftware(host), nil
	default:
		return nil, fmt.Errorf("gpu/backend: backend %q is not supported on windows", mode)
	}
}

func openPlatformOffscreen(mode string, width, height int, scale float32) (gpu.Renderer, error) {
	switch mode {
	case "d3d11":
		r, err := d3d11.NewOffscreenRenderer(nil, width, height, scale)
		if err != nil {
			return nil, fmt.Errorf("gpu/backend: d3d11 offscreen init failed: %w", err)
		}
		return r, nil
	case "auto":
		if r, err := d3d11.NewOffscreenRenderer(nil, width, height, scale); err == nil {
			return r, nil
		}
		return software.NewRenderer(width, height, scale), nil
	default:
		return nil, fmt.Errorf("gpu/backend: backend %q is not supported on windows", mode)
	}
}
