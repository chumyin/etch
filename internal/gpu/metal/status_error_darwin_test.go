//go:build darwin

package metal

import (
	"errors"
	"testing"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestCommandBufferStatusSelectorsAndDeviceLostPropagation(t *testing.T) {
	if selStatus == 0 || selError == 0 {
		t.Fatalf("expected Metal status/error selectors to be registered: status=%v error=%v", selStatus, selError)
	}
	r, err := NewOffscreenRenderer(16, 16, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	sc := testScene(16, 16, 1)
	plan := compileTestPlan(r, sc, scene.CullCPU, false)
	if _, err := r.Render(sc, plan, gpu.Resources{}); err != nil {
		t.Fatalf("initial Render failed: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("initial Present failed: %v", err)
	}
	if r.deviceLost.Load() {
		t.Fatal("deviceLost unexpectedly set after healthy offscreen frame")
	}

	// Simulate command buffer error setting deviceLost and verify all boundaries surface ErrDeviceLost / false.
	r.deviceLost.Store(true)
	if _, err := r.Render(sc, plan, gpu.Resources{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Render err=%v, want gpu.ErrDeviceLost", err)
	}
	if err := r.Present(); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Present err=%v, want gpu.ErrDeviceLost", err)
	}
	if err := r.Resize(32, 32, 1); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Resize err=%v, want gpu.ErrDeviceLost", err)
	}
	dst := make([]byte, 16*16*4)
	if _, _, _, ok := r.Readback(dst); ok {
		t.Fatal("expected Readback ok=false when deviceLost is set")
	}
}
