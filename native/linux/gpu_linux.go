//go:build linux && !android && (amd64 || arm64)

package linux

import "github.com/ekesti/etch/internal/gpu/vulkan"

// VulkanHandles returns Etch's shared VkInstance, VkPhysicalDevice, VkDevice,
// graphics VkQueue, and queue family index for native Vulkan/DMA-BUF interop.
func VulkanHandles() (instance, physicalDevice, device, queue uintptr, queueFamily uint32, ok bool) {
	dev, err := vulkan.SharedDevice()
	if err != nil || dev == nil {
		return 0, 0, 0, 0, 0, false
	}
	return dev.VkInstance(), dev.VkPhysicalDevice(), dev.VkDevice(), dev.VkQueue(), dev.QueueFamilyIndex(), true
}

// LockVulkanQueue acquires Etch's VkQueue mutex around external queue submits.
func LockVulkanQueue() {
	if dev, err := vulkan.SharedDevice(); err == nil && dev != nil {
		dev.LockQueue()
	}
}

// UnlockVulkanQueue releases Etch's VkQueue mutex after external queue submits.
func UnlockVulkanQueue() {
	if dev, err := vulkan.SharedDevice(); err == nil && dev != nil {
		dev.UnlockQueue()
	}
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
