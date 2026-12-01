//go:build linux && !android && (amd64 || arm64)

package vulkan

import (
	"fmt"
	"unsafe"

	"github.com/ekesti/etch/internal/platform"
)

func createPlatformSurface(d *Device, nat platform.SurfaceNative) (vkSurfaceKHR, error) {
	var cs callScratch
	var surf vkSurfaceKHR
	if nat.WaylandDisplay != 0 && nat.WaylandSurface != 0 {
		if !d.hasWaylandWSI || d.ip.createWaylandSurfaceKHR == 0 {
			return 0, fmt.Errorf("vulkan: VK_KHR_wayland_surface extension unavailable")
		}
		ci := vkWaylandSurfaceCreateInfoKHR{
			SType:   vkStructureTypeWaylandSurfaceCreateInfoKHR,
			Display: nat.WaylandDisplay,
			Surface: nat.WaylandSurface,
		}
		if res := cs.call4(d.ip.createWaylandSurfaceKHR, d.inst, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&surf))); res != vkSuccess || surf == 0 {
			return 0, vkErr("vkCreateWaylandSurfaceKHR", res)
		}
		return surf, nil
	}
	if nat.X11Display != 0 && nat.X11Window != 0 {
		if !d.hasXlibWSI || d.ip.createXlibSurfaceKHR == 0 {
			return 0, fmt.Errorf("vulkan: VK_KHR_xlib_surface extension unavailable")
		}
		ci := vkXlibSurfaceCreateInfoKHR{
			SType:  vkStructureTypeXlibSurfaceCreateInfoKHR,
			Dpy:    nat.X11Display,
			Window: nat.X11Window,
		}
		if res := cs.call4(d.ip.createXlibSurfaceKHR, d.inst, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&surf))); res != vkSuccess || surf == 0 {
			return 0, vkErr("vkCreateXlibSurfaceKHR", res)
		}
		return surf, nil
	}
	return 0, fmt.Errorf("vulkan: SurfaceNative missing Wayland (Display/Surface) or X11 (Display/Window) handles")
}
