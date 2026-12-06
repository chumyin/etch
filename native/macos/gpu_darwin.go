//go:build darwin

package macos

import "github.com/ekesti/etch/internal/gpu/metal"

// MetalDevice returns Etch's shared id<MTLDevice> pointer for zero-copy native
// Metal encoding, or 0 if Metal is unavailable.
func MetalDevice() uintptr {
	dev, err := metal.SharedDevice()
	if err != nil || dev == nil {
		return 0
	}
	return dev.MTLDevice()
}

// MetalCommandQueue returns Etch's shared id<MTLCommandQueue> pointer, or 0 if unavailable.
func MetalCommandQueue() uintptr {
	dev, err := metal.SharedDevice()
	if err != nil || dev == nil {
		return 0
	}
	return dev.MTLCommandQueue()
}

// CreateIOSurfaceBGRA allocates a shared BGRA8 IOSurfaceRef for cross-API or
// cross-process zero-copy Metal exchange. Caller releases it via ReleaseIOSurface.
func CreateIOSurfaceBGRA(width, height int) uintptr {
	return metal.CreateBGRAIOSurface(width, height)
}

// CreateIOSurfaceRGBA allocates a shared RGBA8 IOSurfaceRef for zero-copy Metal exchange.
func CreateIOSurfaceRGBA(width, height int) uintptr {
	return metal.CreateRGBAIOSurface(width, height)
}

// ReleaseIOSurface decrements the retain count of a CoreFoundation IOSurfaceRef.
func ReleaseIOSurface(surface uintptr) {
	if surface != 0 {
		metal.ReleaseIOSurface(surface)
	}
}

// IOSurfaceInUse reports whether CoreFoundation/Metal currently holds an active
// use reference on surface (for example, while an offscreen texture is bound).
func IOSurfaceInUse(surface uintptr) bool {
	if surface == 0 {
		return false
	}
	return metal.IOSurfaceInUse(surface)
}
