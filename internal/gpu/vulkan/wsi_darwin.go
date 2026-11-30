//go:build darwin && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"unsafe"

	"github.com/ekesti/etch/internal/platform"
)

func createPlatformSurface(d *Device, nat platform.SurfaceNative) (vkSurfaceKHR, error) {
	if !d.hasMetalWSI || d.ip.createMetalSurfaceEXT == 0 {
		return 0, fmt.Errorf("vulkan: VK_EXT_metal_surface extension unavailable")
	}
	if nat.MetalLayer == 0 {
		return 0, fmt.Errorf("vulkan: SurfaceNative missing MetalLayer handle")
	}
	ci := vkMetalSurfaceCreateInfoEXT{
		SType:  vkStructureTypeMetalSurfaceCreateInfoEXT,
		PLayer: nat.MetalLayer,
	}
	var cs callScratch
	var surf vkSurfaceKHR
	if res := cs.call4(d.ip.createMetalSurfaceEXT, d.inst, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&surf))); res != vkSuccess || surf == 0 {
		return 0, vkErr("vkCreateMetalSurfaceEXT", res)
	}
	return surf, nil
}
