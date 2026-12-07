//go:build darwin && !vulkan

package gpu

import (
	"fmt"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/os/driver"
)

func openDarwinVulkan(_ driver.RenderHost) (gpu.Renderer, error) {
	return nil, fmt.Errorf("gpu/backend: vulkan on darwin requires -tags vulkan: %w", driver.ErrUnsupported)
}

func openDarwinVulkanOffscreen(_, _ int, _ float32) (gpu.Renderer, error) {
	return nil, fmt.Errorf("gpu/backend: vulkan on darwin requires -tags vulkan: %w", driver.ErrUnsupported)
}
