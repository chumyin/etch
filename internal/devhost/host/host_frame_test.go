package host

import (
	"errors"
	"net"
	"sync"
	"testing"
	"time"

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

type spyFrameWaiterRenderer struct {
	mu         sync.Mutex
	ready      bool
	presentErr error
	wake       func()
	readyCalls int
}

func (s *spyFrameWaiterRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendD3D12, MaxTextureSize: 4096, MaxInFlight: 3}
}
func (s *spyFrameWaiterRenderer) Resize(int, int, float32) error { return nil }
func (s *spyFrameWaiterRenderer) BufferAge() uint32              { return 1 }
func (s *spyFrameWaiterRenderer) Render(*scene.GPUScene, *gpu.RDGPlan, gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, nil
}
func (s *spyFrameWaiterRenderer) Present() error                  { return s.presentErr }
func (s *spyFrameWaiterRenderer) SetResidency(gpu.ResidencyTier) {}
func (s *spyFrameWaiterRenderer) Destroy()                        {}
func (s *spyFrameWaiterRenderer) Ready(wake func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readyCalls++
	if s.ready {
		return true
	}
	s.wake = wake
	return false
}

func TestHostForwardSurfaceFrameRespectsFrameWaiterReadyAndBackpressure(t *testing.T) {
	h, err := New(Config{GPUPref: "software"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer h.Quit()

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := c2.Read(buf); err != nil {
				return
			}
		}
	}()
	cc := &clientConn{conn: c1, fw: proto.NewFrameWriter(c1)}
	h.clientMu.Lock()
	h.client = cc
	h.clientMu.Unlock()

	waiter := &spyFrameWaiterRenderer{ready: false}
	h.renderer = waiter

	// Paced frame while FrameWaiter is not ready must defer and capture wake callback.
	out := h.forwardSurfaceEventMode(1, driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Paced:         true,
		RefreshPeriod: 16 * time.Millisecond,
	}, false)
	if out != driver.OutcomeDeferred {
		t.Fatalf("expected OutcomeDeferred when FrameWaiter not ready, got %v", out)
	}
	if h.drawableDeferrals.Load() != 1 {
		t.Fatalf("expected drawableDeferrals=1, got %d", h.drawableDeferrals.Load())
	}
	waiter.mu.Lock()
	hasWake := waiter.wake != nil
	waiter.ready = true
	waiter.mu.Unlock()
	if !hasWake {
		t.Fatal("expected Ready() to receive wakeDrawableForPrimary callback")
	}

	// Once ready, paced frame forwards cleanly and sets the IPC in-flight guard.
	out = h.forwardSurfaceEventMode(1, driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Paced:         true,
		RefreshPeriod: 16 * time.Millisecond,
	}, false)
	if out != driver.OutcomeHandled {
		t.Fatalf("expected OutcomeHandled when FrameWaiter ready, got %v", out)
	}
	// Duplicate paced frame during IPC flight must defer without flooding Process B.
	out = h.forwardSurfaceEventMode(1, driver.SurfaceEvent{
		Kind:          driver.SurfaceFrame,
		Paced:         true,
		RefreshPeriod: 16 * time.Millisecond,
	}, false)
	if out != driver.OutcomeDeferred || !h.deferredFrameRetry.Load() {
		t.Fatalf("expected duplicate paced frame during IPC flight to defer with retry, got out=%v retry=%v", out, h.deferredFrameRetry.Load())
	}

	// Clearing forwarded timestamp and setting pendingFrames=1 must still defer.
	h.primaryFrameForwardedNS.Store(0)
	h.deferredFrameRetry.Store(false)
	h.pendingFrames.Store(1)
	out = h.forwardSurfaceEventMode(1, driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: false}, false)
	if out != driver.OutcomeDeferred || !h.deferredFrameRetry.Load() {
		t.Fatalf("expected OutcomeDeferred with retry when pendingFrames=1, got out=%v retry=%v", out, h.deferredFrameRetry.Load())
	}
	h.pendingFrames.Store(0)
}

func TestHostPresentFrameSkippedArmsWaiterWithoutRenderError(t *testing.T) {
	h, err := New(Config{GPUPref: "software"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer h.Quit()

	waiter := &spyFrameWaiterRenderer{ready: false, presentErr: gpu.ErrFrameSkipped}
	h.renderer = waiter
	h.lastW, h.lastH, h.lastScale = 128, 128, 1

	sc := &scene.GPUScene{LayoutWidth: 128, LayoutHeight: 128, Scale: 1}
	raw := proto.AppendETCHFRM2(nil, &proto.FramePacket{Scene: *sc})
	ack, ok := h.processStagedFrameOnMain(nil, proto.FrameReady{WinID: 1, FrameSeq: 7}, raw, 1234)
	if ok || !ack.Contended {
		t.Fatalf("expected Contended ack on ErrFrameSkipped, got ok=%v ack=%+v", ok, ack)
	}
	if h.renderErrors.Load() != 0 {
		t.Fatalf("expected renderErrors=0 on ErrFrameSkipped, got %d", h.renderErrors.Load())
	}
	if h.drawableDeferrals.Load() != 1 {
		t.Fatalf("expected drawableDeferrals=1 on ErrFrameSkipped, got %d", h.drawableDeferrals.Load())
	}
	waiter.mu.Lock()
	armed := waiter.wake != nil && waiter.readyCalls == 1
	waiter.mu.Unlock()
	if !armed {
		t.Fatal("expected ErrFrameSkipped on Present() to arm FrameWaiter.Ready(wake)")
	}
}
