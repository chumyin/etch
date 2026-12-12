//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"github.com/ekesti/etch/internal/gpu/vulkan"
	"github.com/ekesti/etch/internal/os/driver"
)

// VulkanHandles returns Etch's shared VkInstance, VkPhysicalDevice, VkDevice,
// graphics VkQueue, and queue family index for native Vulkan/DMA-BUF interop.
func VulkanHandles() (VulkanContext, bool) {
	dev, err := vulkan.SharedDevice()
	if err != nil || dev == nil {
		return VulkanContext{}, false
	}
	return VulkanContext{
		Instance:       dev.VkInstance(),
		PhysicalDevice: dev.VkPhysicalDevice(),
		Device:         dev.VkDevice(),
		Queue:          dev.VkQueue(),
		QueueFamily:    dev.QueueFamilyIndex(),
	}, true
}

// WithVulkanQueue runs fn while holding Etch's shared VkQueue mutex around
// external queue submissions.
func WithVulkanQueue(fn func()) error {
	if fn == nil {
		return nil
	}
	dev, err := vulkan.SharedDevice()
	if err != nil {
		return err
	}
	if dev == nil {
		return driver.ErrUnsupported
	}
	dev.LockQueue()
	defer dev.UnlockQueue()
	fn()
	return nil
}

// SupportsDMABuf reports whether Vulkan external_memory_fd and external_memory_dma_buf
// extensions are enabled on Etch's shared VkDevice.
func SupportsDMABuf() bool {
	dev, err := vulkan.SharedDevice()
	if err != nil || dev == nil {
		return false
	}
	return dev.SupportsDMABuf()
}
