package rt

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

type mockRenderer struct {
	mu         sync.Mutex
	renders    atomic.Uint64
	presents   atomic.Uint64
	residency  gpu.ResidencyTier
	failNext   atomic.Bool
	bufferAge  uint32
	resizedCnt int
}

func (m *mockRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendMetal, UnifiedMemory: true, PartialDamage: true, MaxMemorylessDepth: 4}
}
func (m *mockRenderer) Resize(w, h int, scale float32) error {
	m.mu.Lock()
	m.resizedCnt++
	m.mu.Unlock()
	return nil
}
func (m *mockRenderer) BufferAge() uint32 { return m.bufferAge }
func (m *mockRenderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	if m.failNext.Swap(false) {
		return gpu.FrameStats{}, ErrDeviceLost
	}
	m.renders.Add(1)
	return gpu.FrameStats{Draws: uint32(len(sc.Items))}, nil
}
func (m *mockRenderer) Present() error                   { m.presents.Add(1); return nil }
func (m *mockRenderer) SetResidency(t gpu.ResidencyTier) { m.mu.Lock(); m.residency = t; m.mu.Unlock() }
func (m *mockRenderer) Destroy()                         {}

type mockDriverSurface struct {
	driver.Surface
	requests     []input.FrameUrgency
	accessTrees  int
	accessDeltas int
}

func (m *mockDriverSurface) RequestFrame(u input.FrameUrgency) { m.requests = append(m.requests, u) }
func (m *mockDriverSurface) UpdateAccessibility(t *driver.AccessTree) {
	m.accessTrees++
}
func (m *mockDriverSurface) ApplyAccessibilityDelta(d *driver.AccessDelta) {
	m.accessDeltas++
}

func TestChaos120HzAndStallIsolation(t *testing.T) {
	mr := &mockRenderer{bufferAge: 2}
	surf := NewSurface(mr, 1280, 800, 2)

	// Lock-free recycled snapshots via AcquireSnapshot/Publish ensure L2 never mutates an in-flight buffer.
	enc := NewEncoder()
	ch := surf.CreateChannel(ChanSpring, 0)
	surf.AnimateChannel(ch, 100, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 120, Damping: 12, Mass: 1}})

	buildSnap := func(gen uint64) *CommitBatch {
		s := &FrameSnapshot{}
		enc.Begin(s, gen, 1280, 800, 2, [4]float32{0, 0, 0, 1}, true)
		xf := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 10, 10}, false)
		r := geom.RectF{X: 10, Y: 10, W: 200, H: 40}
		item := enc.FillRect(r, [4]float32{4, 4, 4, 4}, [4]float32{0.2, 0.4, 0.8, 1}, 0, scene.KindRect, 0)
		enc.BindChannel(ChannelBind{
			TargetKind:    TargetTransform2D,
			Channel:       ch,
			TargetSlot:    uint32(xf),
			BaseTransform: scene.Transform2D{1, 0, 0, 1, 10, 10},
			AxisX:         1.5,
			Bounds:        r,
		})
		enc.BindTransientHover(item, 1, uint32(gen), 0, [4]float32{0.2, 0.4, 0.8, 1}, [4]float32{0.9, 0.2, 0.3, 1}, r, 380, 34)
		enc.AddHit(1, uint32(gen), r, hit.FlagHoverable|hit.FlagPressable, 1, input.CursorPointer, false)
		b := surf.AcquireCommit()
		CommitFromSnapshot(b, s, 1)
		return b
	}

	surf.PublishCommit(buildSnap(1))

	// Launch L2 goroutine that stalls 30ms mid-publish while allocating/releasing channels concurrently.
	l2Done := make(chan struct{})
	stallActive := atomic.Bool{}
	rendersDuringStall := atomic.Uint64{}
	go func() {
		defer close(l2Done)
		for i := range 6 {
			batch := buildSnap(uint64(i + 2))
			tmpCh := surf.CreateChannel(ChanConst, float32(i))
			surf.SetChannel(tmpCh, float32(i+1))
			surf.PublishCommit(batch)
			if i == 2 {
				stallActive.Store(true)
				time.Sleep(35 * time.Millisecond)
				stallActive.Store(false)
			} else {
				time.Sleep(8 * time.Millisecond)
			}
			surf.ReleaseChannel(tmpCh)
		}
	}()

	// L1 runs steady ~120Hz cadence; must never block when L2 stalls.
	now := time.Millisecond * 16
	dt := time.Millisecond * 8
	for i := range 16 {
		if i == 5 {
			mr.failNext.Store(true) // inject ErrDeviceLost mid-flight
		}
		if i%2 == 0 {
			surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 25, Y: 25}, now)
		} else {
			surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 400, Y: 400}, now)
		}
		// Sustain spring excitation across entire 16-frame chaos window.
		surf.AnimateChannel(ch, float32(100+i*15), AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 120, Damping: 12, Mass: 1}})
		rendered, err := surf.StepFrame(dt, now)
		if err != nil {
			t.Fatalf("StepFrame[%d] err: %v", i, err)
		}
		if rendered && stallActive.Load() {
			rendersDuringStall.Add(1)
		}
		_ = surf.DrainEvents(nil)
		time.Sleep(8 * time.Millisecond)
		now += dt
	}
	<-l2Done

	if surf.DeviceLostCount < 1 {
		t.Fatalf("expected ErrDeviceLost recovery increment, got %d", surf.DeviceLostCount)
	}
	if surf.FramesRendered < 10 {
		t.Fatalf("expected continuous L1 rendering, got FramesRendered=%d", surf.FramesRendered)
	}
	if rendersDuringStall.Load() < 2 {
		t.Fatalf("expected L1 to continue rendering freely during 35ms L2 stall, got %d renders", rendersDuringStall.Load())
	}
}

func TestSurfaceAccessSyncCompositorAnchorsAndIdleZeroWakeups(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}

	var compositorCalls, overlayCalls int
	var readyCalled bool
	conn := &content.Conn{
		Surface:        ms,
		Ready:          func() { readyCalled = true },
		SyncCompositor: func(l []scene.CompositorLayer) bool { compositorCalls++; return true },
		SyncOverlays:   func(l []scene.DriverOverlayLayer) bool { overlayCalls++; return true },
	}
	surf.AttachConn(conn)

	enc := NewEncoder()
	snap := &FrameSnapshot{}
	enc.Begin(snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 50, 75}, false)
	enc.AddAnchor(77, geom.RectF{X: 10, Y: 20, W: 100, H: 30}, 1, true)
	enc.PopTransform()
	enc.AddAccessNode(input.AccessNode{ID: 1, Role: input.RoleButton, Label: "OK"})
	enc.AddCompositorLayer(scene.CompositorLayer{ID: 1, Rect: geom.RectF{W: 100, H: 100}})
	enc.AddDriverOverlay(scene.DriverOverlayLayer{ID: 2, Rect: geom.RectF{W: 50, H: 50}})
	vpCh := surf.CreateChannel(ChanScroll, 0)
	enc.AddViewport(ViewportWindow{ViewportID: 9, ScrollChannelY: vpCh, ViewportW: 800, ViewportH: 600})

	b := surf.AcquireCommit()
	CommitFromSnapshot(b, snap, 1)
	surf.PublishCommit(b)
	dt := time.Millisecond * 8
	now := time.Millisecond * 16

	// Accessibility off -> AccessSync stays 0-op on initial render.
	rendered, err := surf.StepFrame(dt, now)
	if err != nil || !rendered || !readyCalled {
		t.Fatalf("first StepFrame failed: rendered=%v err=%v ready=%v", rendered, err, readyCalled)
	}
	if ms.accessDeltas != 0 || compositorCalls != 1 || overlayCalls != 1 {
		t.Fatalf("unexpected sync counts: accessDeltas=%d compositor=%d overlay=%d", ms.accessDeltas, compositorCalls, overlayCalls)
	}
	if rect, ok := surf.ResolveAnchor(77); !ok || rect.X != 60 || rect.Y != 95 {
		t.Fatalf("ResolveAnchor(77) = %+v (ok=%v), want X=60 Y=95", rect, ok)
	}

	// Enable accessibility -> next dirty render flushes incremental AccessDelta.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.AccessibilityOn}, now)
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: -40, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, now)
	rendered, err = surf.StepFrame(dt, now+dt)
	if err != nil || !rendered {
		t.Fatalf("scroll StepFrame failed: rendered=%v err=%v", rendered, err)
	}
	if ms.accessDeltas == 0 {
		t.Fatalf("expected AccessibilityOn to flush delta")
	}
	needs := surf.DrainViewportNeeds(nil)
	if len(needs) == 0 || needs[0].ViewportID != 9 {
		t.Fatalf("expected ViewportNeed emit on scroll, got %+v", needs)
	}

	// Settle -> verify 0 idle wakeups (Studio4).
	for range 120 {
		r, _ := surf.StepFrame(dt, now)
		now += dt
		if !r {
			break
		}
	}
	surf.IdleSkips = 0
	for range 60 {
		r, err := surf.StepFrame(dt, now)
		now += dt
		if err != nil || r {
			t.Fatalf("expected 0 idle renders, got r=%v err=%v", r, err)
		}
	}
	if surf.IdleSkips != 60 {
		t.Fatalf("expected 60 IdleSkips, got %d", surf.IdleSkips)
	}
}

func TestSurfaceFirstFrameHoldAndResizeGrace(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	var readyCount int
	surf.AttachConn(&content.Conn{Surface: &mockDriverSurface{}, Ready: func() { readyCount++ }})

	enc := NewEncoder()
	pub := func(gen uint64, w, h float32) {
		var s FrameSnapshot
		enc.Begin(&s, gen, w, h, 1, [4]float32{0, 0, 0, 1}, true)
		b := surf.AcquireCommit()
		CommitFromSnapshot(b, &s, 1)
		surf.PublishCommit(b)
	}

	// Mismatched initial snapshot must hold Ready/Present.
	pub(1, 400, 300)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil || rendered || readyCount != 0 {
		t.Fatalf("expected initial mismatch hold: rendered=%v err=%v ready=%d", rendered, err, readyCount)
	}
	// Matching initial snapshot releases Present + Ready.
	pub(2, 800, 600)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 24*time.Millisecond); err != nil || !rendered || readyCount != 1 {
		t.Fatalf("expected matching first present: rendered=%v err=%v ready=%d", rendered, err, readyCount)
	}

	// Resize holds up to ~3ms grace window, then presents cleanly after expiry.
	surf.Resize(1000, 700, 1)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 32*time.Millisecond); err != nil || rendered {
		t.Fatalf("expected resize grace skip before 3ms: rendered=%v err=%v", rendered, err)
	}
	time.Sleep(4 * time.Millisecond)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 40*time.Millisecond); err != nil || !rendered {
		t.Fatalf("expected gutter present after grace expiry: rendered=%v err=%v", rendered, err)
	}
}
