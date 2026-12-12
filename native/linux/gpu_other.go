//go:build !linux || android || (!amd64 && !arm64)

package linux

import "github.com/ekesti/etch/internal/os/driver"

// VulkanHandles returns false on non-Linux platforms.
func VulkanHandles() (VulkanContext, bool) {
	return VulkanContext{}, false
}

// WithVulkanQueue returns etch.ErrUnsupported on non-Linux platforms.
func WithVulkanQueue(fn func()) error {
	return driver.ErrUnsupported
}

// SupportsDMABuf returns false on non-Linux platforms.
func SupportsDMABuf() bool { return false }
