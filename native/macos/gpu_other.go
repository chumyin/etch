//go:build !darwin

package macos

// MetalDevice returns 0 on non-macOS platforms.
func MetalDevice() uintptr { return 0 }

// MetalCommandQueue returns 0 on non-macOS platforms.
func MetalCommandQueue() uintptr { return 0 }

// CreateIOSurfaceBGRA returns 0 on non-macOS platforms.
func CreateIOSurfaceBGRA(_, _ int) uintptr { return 0 }

// CreateIOSurfaceRGBA returns 0 on non-macOS platforms.
func CreateIOSurfaceRGBA(_, _ int) uintptr { return 0 }

// ReleaseIOSurface is a no-op on non-macOS platforms.
func ReleaseIOSurface(_ uintptr) {}

// IOSurfaceInUse returns false on non-macOS platforms.
func IOSurfaceInUse(_ uintptr) bool { return false }
