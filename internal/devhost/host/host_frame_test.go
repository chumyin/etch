package host

import (
	"errors"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/proto"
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

type failingDeviceLostRenderer struct {
	resizeErr  error
	renderErr  error
	presentErr error
	destroyed  bool
}

func (f *failingDeviceLostRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendD3D12, MaxTextureSize: 4096, MaxInFlight: 3}
}
func (f *failingDeviceLostRenderer) Resize(int, int, float32) error { return f.resizeErr }
func (f *failingDeviceLostRenderer) BufferAge() uint32              { return 1 }
func (f *failingDeviceLostRenderer) Render(*scene.GPUScene, *gpu.RDGPlan, gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, f.renderErr
}
func (f *failingDeviceLostRenderer) Present() error                  { return f.presentErr }
func (f *failingDeviceLostRenderer) SetResidency(gpu.ResidencyTier) {}
func (f *failingDeviceLostRenderer) Destroy()                        { f.destroyed = true }

func TestHostDeviceLostRecoveryAcrossResizeRenderPresent(t *testing.T) {
	cases := []struct {
		name      string
		fail      func() *failingDeviceLostRenderer
		lastW     int
		lastH     int
		lastScale float32
	}{
		{
			name:      "resize",
			fail:      func() *failingDeviceLostRenderer { return &failingDeviceLostRenderer{resizeErr: gpu.ErrDeviceLost} },
			lastW:     64,
			lastH:     64,
			lastScale: 1,
		},
		{
			name:      "render",
			fail:      func() *failingDeviceLostRenderer { return &failingDeviceLostRenderer{renderErr: gpu.ErrDeviceLost} },
			lastW:     128,
			lastH:     128,
			lastScale: 1,
		},
		{
			name:      "present",
			fail:      func() *failingDeviceLostRenderer { return &failingDeviceLostRenderer{presentErr: gpu.ErrDeviceLost} },
			lastW:     128,
			lastH:     128,
			lastScale: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, err := New(Config{GPUPref: "software"})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			defer h.Quit()

			dead := tc.fail()
			h.renderer = dead
			h.lastW, h.lastH, h.lastScale = tc.lastW, tc.lastH, tc.lastScale

			sc := &scene.GPUScene{
				LayoutWidth:  128,
				LayoutHeight: 128,
				Scale:        1,
				ClearColor:   [4]float32{0.1, 0.2, 0.3, 1},
			}
			raw := proto.AppendETCHFRM2(nil, &proto.FramePacket{Scene: *sc})
			ack, ok := h.processStagedFrameOnMain(nil, proto.FrameReady{WinID: 1, FrameSeq: 1}, raw, 0)
			if ok || !ack.Contended || ack.BufferAge != 0 {
				t.Fatalf("expected contended ack with BufferAge=0 on %s device lost, got ok=%v ack=%+v", tc.name, ok, ack)
			}
			if !dead.destroyed {
				t.Fatalf("expected lost renderer to be destroyed on %s device lost", tc.name)
			}
			if h.renderer == nil || h.renderer == dead {
				t.Fatalf("expected fresh replacement renderer after %s device lost", tc.name)
			}

			// Subsequent resubmitted frame must succeed on the recreated renderer.
			ack2, ok2 := h.processStagedFrameOnMain(nil, proto.FrameReady{WinID: 1, FrameSeq: 2}, raw, 0)
			if !ok2 || ack2.Contended {
				t.Fatalf("expected resubmitted frame to succeed after %s recovery, got ok=%v ack=%+v", tc.name, ok2, ack2)
			}
		})
	}
}

func TestHostRenderSceneOnMainReturnsDeviceLostError(t *testing.T) {
	h, err := New(Config{GPUPref: "software"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer h.Quit()

	dead := &failingDeviceLostRenderer{presentErr: gpu.ErrDeviceLost}
	h.renderer = dead
	h.lastW, h.lastH, h.lastScale = 64, 64, 1
	sc := &scene.GPUScene{LayoutWidth: 64, LayoutHeight: 64, Scale: 1}
	_, _, _, _, nextAge, rerr := h.renderSceneOnMain(sc, uint8(scene.CullCPU))
	if !errors.Is(rerr, gpu.ErrDeviceLost) || nextAge != 0 || !dead.destroyed || h.renderer == dead {
		t.Fatalf("unexpected device-lost recovery result: err=%v nextAge=%d destroyed=%v same=%v", rerr, nextAge, dead.destroyed, h.renderer == dead)
	}
}
