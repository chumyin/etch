package rt

import (
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/d3d12"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/gpu/vulkan"
	"github.com/ekesti/etch/internal/os/driver"
)

func init() {
	if runtime.GOOS == "windows" && os.Getenv("ETCH_NO_GPU_PREWARM") != "1" {
		// Asynchronously prewarm the shared D3D12 device and SM 5.1 pipelines without blocking window show.
		d3d12.PrewarmSharedDevice()
	}
}

func canRecreateHostRenderer(surf driver.Surface) bool {
	if surf == nil {
		return false
	}
	if _, ok := any(surf).(interface{ NewGPURenderer() gpu.Renderer }); ok {
		return true
	}
	_, ok := any(surf).(driver.RenderHost)
	return ok
}

func attachDefaultHostRenderer(surf driver.Surface) gpu.Renderer {
	if surf == nil {
		return nil
	}
	if p, ok := any(surf).(interface{ NewGPURenderer() gpu.Renderer }); ok {
		return p.NewGPURenderer()
	}
	if rh, ok := any(surf).(driver.RenderHost); ok {
		var errs []string
		switch runtime.GOOS {
		case "darwin":
			if r, err := metal.NewHostRenderer(rh); err == nil {
				return r
			} else if err != nil {
				errs = append(errs, "metal: "+err.Error())
			}
			if r, err := vulkan.NewHostRenderer(rh); err == nil {
				return r
			} else if err != nil {
				errs = append(errs, "vulkan: "+err.Error())
			}
		case "linux":
			if r, err := vulkan.NewHostRenderer(rh); err == nil {
				return r
			} else if err != nil {
				errs = append(errs, "vulkan: "+err.Error())
			}
		case "windows":
			if r, err := d3d12.NewHostRenderer(rh); err == nil {
				return r
			} else if err != nil {
				errs = append(errs, "d3d12: "+err.Error())
			}
		}
		if len(errs) > 0 && hasNativeRenderHandle(rh.Native()) {
			log.Printf("etch: GPU host renderer unavailable (%s); falling back to software renderer", strings.Join(errs, "; "))
		}
		return newSoftwareHostRenderer(rh)
	}
	return nil
}

func hasNativeRenderHandle(n driver.SurfaceNative) bool {
	return n.HWND != 0 || n.View != 0 || n.Layer != 0 || n.MetalLayer != 0 || n.WaylandSurface != 0 || n.X11Window != 0 || n.Widget != 0
}

// NewOffscreenRenderer constructs an offscreen Lavender gpu.Renderer for tests
// and ui/offscreen without exposing internal/gpu/* types across tier boundaries.
func NewOffscreenRenderer(backend string, w, h int, scale float32) (gpu.Renderer, error) {
	switch backend {
	case "", "software", "sw":
		return software.NewRenderer(w, h, scale), nil
	case "metal":
		return metal.NewOffscreenRenderer(w, h, scale)
	case "vulkan", "vk":
		return vulkan.NewOffscreenRenderer(w, h, scale)
	case "d3d12":
		return d3d12.NewOffscreenRenderer(w, h, scale)
	case "gpu", "auto":
		if r, err := metal.NewOffscreenRenderer(w, h, scale); err == nil {
			return r, nil
		}
		if r, err := vulkan.NewOffscreenRenderer(w, h, scale); err == nil {
			return r, nil
		}
		if r, err := d3d12.NewOffscreenRenderer(w, h, scale); err == nil {
			return r, nil
		}
		if backend == "auto" {
			return software.NewRenderer(w, h, scale), nil
		}
		return nil, fmt.Errorf("rt: no GPU offscreen backend available")
	default:
		return nil, fmt.Errorf("rt: unsupported offscreen backend %q", backend)
	}
}
