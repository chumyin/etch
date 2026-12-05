//go:build darwin

package host

import (
	"testing"

	"github.com/ekesti/etch/internal/gpu/metal"
)

func TestLiveHostGlyphAtlasReloadParityMetal(t *testing.T) {
	dev, err := metal.NewDevice()
	if err != nil {
		t.Skipf("metal device unavailable: %v", err)
	}
	defer dev.Close()

	mtl, err := metal.NewOffscreenRenderer(dev, 128, 128, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer mtl.Destroy()

	runGlyphReloadParityCheck(t, mtl)
}

func TestLiveHostOverlayOverEarlyZMetal(t *testing.T) {
	dev, err := metal.NewDevice()
	if err != nil {
		t.Skipf("metal device unavailable: %v", err)
	}
	defer dev.Close()

	mtl, err := metal.NewOffscreenRenderer(dev, 640, 320, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer mtl.Destroy()

	runOverlayOverEarlyZSceneCheck(t, mtl)
}
