// Package backend selects and initializes the optimal L0.4 GPU Renderer for
// the host platform (Metal on macOS, Vulkan on Linux/macOS, D3D11 on Windows)
// with transparent fallback to software.Renderer when hardware surfaces or
// drivers are unavailable or ETCH_GPU disables GPU acceleration.
package gpu

import (
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
)

// Prewarm warms the default platform hardware backend asynchronously when
// permitted by ETCH_GPU so device/shader setup overlaps with app boot.
func Prewarm() {
	mode, ok := normalizePreference(os.Getenv("ETCH_GPU"))
	if !ok || mode == "software" {
		return
	}
	prewarmPlatform(mode)
}

// Open returns the best available gpu.Renderer for host, honoring ETCH_GPU
// ("auto", "software"/"0", "metal", "vulkan", "d3d11"). When preference is
// empty or "auto", hardware init failures fall back cleanly to software.Renderer.
func Open(host driver.RenderHost) (gpu.Renderer, error) {
	return OpenWithPreference(host, os.Getenv("ETCH_GPU"))
}

// OpenWithPreference selects a gpu.Renderer for host given a backend preference
// string. Auto falls back to software on failure; explicit hardware or unknown
// preferences return an error when unavailable or failing to initialize.
func OpenWithPreference(host driver.RenderHost, pref string) (gpu.Renderer, error) {
	mode, ok := normalizePreference(pref)
	if !ok {
		return nil, fmt.Errorf("gpu/backend: unknown backend preference %q", pref)
	}
	if rp, ok := host.(driver.RendererProvider); ok {
		return rp.OpenRenderer(mode)
	}
	if mode == "software" || (mode == "auto" && host == nil) {
		return openSoftware(host), nil
	}
	return openPlatform(host, mode)
}

// OpenOffscreen creates an offscreen gpu.Renderer (supporting ReadbackRenderer)
// for the requested preference ("auto", "software", "metal", "vulkan", "d3d11").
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
	mode, ok := normalizePreference(pref)
	if !ok {
		return nil, fmt.Errorf("gpu/backend: unknown backend preference %q", pref)
	}
	if mode == "software" {
		return software.NewRenderer(width, height, scale), nil
	}
	return openPlatformOffscreen(mode, width, height, scale)
}

func normalizePreference(pref string) (mode string, valid bool) {
	switch strings.ToLower(strings.TrimSpace(pref)) {
	case "", "auto":
		return "auto", true
	case "0", "false", "off", "no", "none", "sw", "cpu", "software":
		return "software", true
	case "mtl", "metal":
		return "metal", true
	case "vk", "vulkan":
		return "vulkan", true
	case "dx11", "d3d11", "direct3d":
		return "d3d11", true
	default:
		return "", false
	}
}

func hostPhysicalSize(host driver.RenderHost) (w, h int, scale float32) {
	if host == nil {
		return 1, 1, 1
	}
	dw, dh, ds := host.Size()
	if ds <= 0 {
		ds = 1
	}
	return max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1), float32(ds)
}

func openSoftware(host driver.RenderHost) gpu.Renderer {
	if host != nil {
		return software.NewHostRenderer(host)
	}
	w, h, scale := hostPhysicalSize(host)
	return software.NewRenderer(w, h, scale)
}
