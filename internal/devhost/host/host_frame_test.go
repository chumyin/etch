package host

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

type spyBufferAgeRenderer struct {
	bufAge         uint32
	lastDirtyRects []geom.RectF
	renders        int
}

func (s *spyBufferAgeRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendSoftware, PartialDamage: true, MaxTextureSize: 4096, MaxInFlight: 2}
}
func (s *spyBufferAgeRenderer) Resize(w, h int, scale float32) error { return nil }
func (s *spyBufferAgeRenderer) BufferAge() uint32                    { return s.bufAge }
func (s *spyBufferAgeRenderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	s.renders++
	s.lastDirtyRects = append(s.lastDirtyRects[:0], sc.DirtyRects...)
	return gpu.FrameStats{}, nil
}
func (s *spyBufferAgeRenderer) Present() error                     { return nil }
func (s *spyBufferAgeRenderer) SetResidency(driver.ResidencyTier) {}
func (s *spyBufferAgeRenderer) Destroy()                           {}

func TestHostBufferAgeGuardClearsUnderResolvedDirtyRects(t *testing.T) {
	spy := &spyBufferAgeRenderer{bufAge: 3}
	h, err := New(Config{GPUPref: "software"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.renderer = spy
	h.lastW, h.lastH, h.lastScale = 128, 128, 1

	origDirty := []geom.RectF{{X: 10, Y: 10, W: 24, H: 24}}
	sc := &scene.GPUScene{
		LayoutWidth:  128,
		LayoutHeight: 128,
		Scale:        1,
		DirtyRects:   origDirty,
	}

	// Process B resolved DirtyRects against BufferAge=1, but live swapchain drawable has age=3.
	h.curPkt.Telemetry.BufferAge = 1
	if _, _, _, bufAge, _, err := h.renderSceneOnMain(sc, uint8(scene.CullCPU)); err != nil || bufAge != 3 {
		t.Fatalf("renderSceneOnMain mismatch: err=%v bufAge=%d", err, bufAge)
	}
	if len(spy.lastDirtyRects) != 0 {
		t.Fatalf("expected BufferAge guard to clear DirtyRects when clientAge(1) < bufAge(3), got %+v", spy.lastDirtyRects)
	}
	if len(sc.DirtyRects) != 1 || sc.DirtyRects[0] != origDirty[0] {
		t.Fatalf("expected original sc.DirtyRects to remain unmutated, got %+v", sc.DirtyRects)
	}

	// When Process B resolved DirtyRects against age >= actual bufAge, partial DirtyRects are preserved.
	spy.bufAge = 2
	h.curPkt.Telemetry.BufferAge = 2
	if _, _, _, bufAge, _, err := h.renderSceneOnMain(sc, uint8(scene.CullCPU)); err != nil || bufAge != 2 {
		t.Fatalf("renderSceneOnMain preserved mismatch: err=%v bufAge=%d", err, bufAge)
	}
	if len(spy.lastDirtyRects) != 1 || spy.lastDirtyRects[0] != origDirty[0] {
		t.Fatalf("expected DirtyRects preserved when clientAge(2) >= bufAge(2), got %+v", spy.lastDirtyRects)
	}
}
