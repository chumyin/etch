//go:build linux && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"unsafe"

	"github.com/ekesti/etch/internal/platform"
)

func createPlatformSurface(d *Device, nat platform.SurfaceNative) (vkSurfaceKHR, error) {
	if !d.hasWaylandWSI || d.ip.createWaylandSurfaceKHR == 0 {
		return 0, fmt.Errorf("vulkan: VK_KHR_wayland_surface extension unavailable")
	}
	if nat.WaylandDisplay == 0 || nat.WaylandSurface == 0 {
		return 0, fmt.Errorf("vulkan: SurfaceNative missing WaylandDisplay/WaylandSurface handles")
	}
	ci := vkWaylandSurfaceCreateInfoKHR{
		SType:   vkStructureTypeWaylandSurfaceCreateInfoKHR,
		Display: nat.WaylandDisplay,
		Surface: nat.WaylandSurface,
	}
	var cs callScratch
	var surf vkSurfaceKHR
	if res := cs.call4(d.ip.createWaylandSurfaceKHR, d.inst, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&surf))); res != vkSuccess || surf == 0 {
		return 0, vkErr("vkCreateWaylandSurfaceKHR", res)
	}
	return surf, nil
}
