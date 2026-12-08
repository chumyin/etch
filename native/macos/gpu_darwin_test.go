//go:build darwin

package macos

import (
	"image"
	"testing"

)

func TestMacOSGPUInteropZeroCopy(t *testing.T) {
	t.Parallel()
	if MetalDevice() == 0 || MetalCommandQueue() == 0 {
		t.Fatal("expected non-zero MetalDevice and MetalCommandQueue")
	}


	// Direct BGRA surface allocation/release smoke.
	extraSurf := CreateIOSurfaceBGRA(16, 16)
	if extraSurf == 0 {
		t.Fatal("CreateIOSurfaceBGRA failed")
	}
	_ = IOSurfaceInUse(extraSurf)
	ReleaseIOSurface(extraSurf)
}
