// Package backend selects and initializes the optimal L0.4 GPU Renderer for
// the host platform (Metal on macOS, Vulkan on Linux/macOS, D3D11 on Windows)
// with transparent fallback to software.Renderer when hardware surfaces or
// drivers are unavailable or ETCH_GPU disables GPU acceleration.
package backend

import (
	"math"
	"os"
	"strings"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
)

// Open returns the best available gpu.Renderer for host, honoring ETCH_GPU
// ("auto", "software"/"0", "metal", "vulkan", "d3d11"). Failures initializing
// a hardware backend fall back cleanly to software.Renderer.
func Open(host platform.RenderHost) (gpu.Renderer, error) {
	return OpenWithPreference(host, os.Getenv("ETCH_GPU"))
}

// OpenWithPreference selects a gpu.Renderer for host given an explicit backend
// preference string, falling back to software.Renderer when unavailable.
func OpenWithPreference(host platform.RenderHost, pref string) (gpu.Renderer, error) {
	mode := normalizePreference(pref)
	if mode == "software" || host == nil {
		return openSoftware(host), nil
	}
	return openPlatform(host, mode)
}

// OpenOffscreen creates an offscreen gpu.Renderer (supporting ReadbackRenderer)
// for the requested preference ("auto", "software", "metal", "vulkan", "d3d11"),
// falling back to software.Renderer cleanly when unavailable.
func OpenOffscreen(pref string, width, height int, scale float32) (gpu.Renderer, error) {
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale <= 0 {
		scale = 1
	}
	mode := normalizePreference(pref)
	if mode == "software" {
		return software.NewRenderer(width, height, scale), nil
	}
	return openPlatformOffscreen(mode, width, height, scale)
}

func normalizePreference(pref string) string {
	switch strings.ToLower(strings.TrimSpace(pref)) {
	case "0", "false", "off", "no", "none", "sw", "cpu", "software":
		return "software"
	case "mtl", "metal":
		return "metal"
	case "vk", "vulkan":
		return "vulkan"
	case "dx11", "d3d11", "direct3d":
		return "d3d11"
	default:
		return "auto"
	}
}

func hostPhysicalSize(host platform.RenderHost) (w, h int, scale float32) {
	if host == nil {
		return 1, 1, 1
	}
	dw, dh, ds := host.Size()
	if ds <= 0 {
		ds = 1
	}
	return max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1), float32(ds)
}

func openSoftware(host platform.RenderHost) gpu.Renderer {
	w, h, scale := hostPhysicalSize(host)
	return software.NewRenderer(w, h, scale)
}
