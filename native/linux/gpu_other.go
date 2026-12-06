//go:build !linux || android || (!amd64 && !arm64)

package linux

// VulkanHandles returns false on non-Linux platforms.
func VulkanHandles() (instance, physicalDevice, device, queue uintptr, queueFamily uint32, ok bool) {
	return 0, 0, 0, 0, 0, false
}

// LockVulkanQueue is a no-op on non-Linux platforms.
func LockVulkanQueue() {}

// UnlockVulkanQueue is a no-op on non-Linux platforms.
func UnlockVulkanQueue() {}

// SupportsDMABuf returns false on non-Linux platforms.
func SupportsDMABuf() bool { return false }
