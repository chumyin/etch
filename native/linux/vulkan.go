package linux

// VulkanContext holds Etch's shared Vulkan handles for native Vulkan/DMA-BUF interop.
type VulkanContext struct {
	Instance       uintptr
	PhysicalDevice uintptr
	Device         uintptr
	Queue          uintptr
	QueueFamily    uint32
}
