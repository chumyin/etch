//go:build !darwin && !windows && !(linux && !android && (amd64 || arm64))

package gpu

import (
	"fmt"
	"runtime"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
)

func prewarmPlatform(string) {}

func openPlatform(host driver.RenderHost, mode string) (gpu.Renderer, error) {
	if mode == "auto" {
		return openSoftware(host), nil
	}
	return nil, fmt.Errorf("gpu/backend: backend %q is not supported on %s", mode, runtime.GOOS)
}

func openPlatformOffscreen(mode string, width, height int, scale float32) (gpu.Renderer, error) {
	if mode == "auto" {
		return software.NewRenderer(width, height, scale), nil
	}
	return nil, fmt.Errorf("gpu/backend: backend %q is not supported on %s", mode, runtime.GOOS)
}
