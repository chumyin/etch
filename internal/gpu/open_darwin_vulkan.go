//go:build darwin && vulkan

package gpu

import (
	"fmt"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/vulkan"
	"github.com/ekesti/etch/internal/os/driver"
)

func openDarwinVulkan(host driver.RenderHost) (gpu.Renderer, error) {
	r, err := vulkan.NewRenderer(nil, host)
	if err != nil {
		return nil, fmt.Errorf("gpu/backend: vulkan init failed: %w", err)
	}
	return r, nil
}

func openDarwinVulkanOffscreen(width, height int, scale float32) (gpu.Renderer, error) {
	r, err := vulkan.NewOffscreenRenderer(nil, width, height, scale)
	if err != nil {
		return nil, fmt.Errorf("gpu/backend: vulkan offscreen init failed: %w", err)
	}
	return r, nil
}
