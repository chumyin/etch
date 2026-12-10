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
	mu             sync.Mutex
	renders        atomic.Uint64
	presents       atomic.Uint64
	residency      gpu.ResidencyTier
	failNext       atomic.Bool
	skipNext       atomic.Bool
	bufferAge      uint32
	resizedCnt     int
	lastDirtyRects []geom.RectF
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
	if m.skipNext.Swap(false) {
		return gpu.FrameStats{}, gpu.ErrFrameSkipped
	}
	m.mu.Lock()
	m.lastDirtyRects = append(m.lastDirtyRects[:0], sc.DirtyRects...)
	m.mu.Unlock()
	m.renders.Add(1)
	return gpu.FrameStats{Draws: uint32(len(sc.Items))}, nil
}
func (m *mockRenderer) Present() error                   { m.presents.Add(1); return nil }
func (m *mockRenderer) SetResidency(t gpu.ResidencyTier) { m.mu.Lock(); m.residency = t; m.mu.Unlock() }
func (m *mockRenderer) Destroy()                         {}

type mockDriverSurface struct {
	driver.Surface
	requests     []input.FrameUrgency
	frameNows    int
	accessTrees  int
	accessDeltas int
}

func (m *mockDriverSurface) RequestFrame(u input.FrameUrgency) { m.requests = append(m.requests, u) }
func (m *mockDriverSurface) FrameNow()                         { m.frameNows++ }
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
		enc.AddHit(hit.Region{NodeID: 1, Gen: uint32(gen), Bounds: r, Flags: hit.FlagHoverable | hit.FlagPressable, ZOrder: 1, Cursor: input.CursorPointer})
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
	enc.AddHit(hit.Region{NodeID: 99, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChY: uint32(vpCh)})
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

func TestSurfaceAccessThrottleDuringMotionAndTrailingFlush(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	ms := &mockDriverSurface{}
	surf := NewSurface(mr, 800, 600, 1)
	surf.AttachConn(&content.Conn{Surface: ms})
	scCh := surf.CreateChannel(ChanScroll, 0)

	enc := NewEncoder()
	pushTree := func(gen uint64, label string) {
		var s FrameSnapshot
		enc.Begin(&s, gen, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
		enc.AddHit(hit.Region{NodeID: 2, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChY: uint32(scCh)})
		enc.AddAccessNode(input.AccessNode{ID: 1, Role: input.RoleButton, Label: label, Bounds: geom.RectF{W: 100, H: 40}})
		b := surf.AcquireCommit()
		CommitFromSnapshot(b, &s, 1)
		surf.PublishCommit(b)
	}

	dt := 16 * time.Millisecond
	now := 100 * time.Millisecond
	surf.HandleEvent(input.SurfaceEvent{Kind: input.AccessibilityOn}, now)
	pushTree(1, "v1")
	if rendered, err := surf.StepFrame(dt, now); err != nil || !rendered {
		t.Fatalf("initial frame: rendered=%v err=%v", rendered, err)
	}
	if ms.accessDeltas != 1 {
		t.Fatalf("expected initial AX flush, got %d", ms.accessDeltas)
	}

	// Simulate an active scroll gesture; AX changes within 100ms must throttle to 0 extra flushes.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: -10, Precise: true, ScrollPhase: input.ScrollPhaseChanged}, now)
	pushTree(2, "v2")
	if rendered, err := surf.StepFrame(dt, now+16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("scroll tick 1: rendered=%v err=%v", rendered, err)
	}
	pushTree(3, "v3")
	if rendered, err := surf.StepFrame(dt, now+32*time.Millisecond); err != nil || !rendered {
		t.Fatalf("scroll tick 2: rendered=%v err=%v", rendered, err)
	}
	if ms.accessDeltas != 1 {
		t.Fatalf("expected AX flushes throttled during <100ms active scroll, got %d", ms.accessDeltas)
	}

	// Crossing 100ms triggers one throttled AX flush.
	pushTree(4, "v4")
	if rendered, err := surf.StepFrame(dt, now+110*time.Millisecond); err != nil || !rendered {
		t.Fatalf("scroll tick 110ms: rendered=%v err=%v", rendered, err)
	}
	if ms.accessDeltas != 2 {
		t.Fatalf("expected AX flush at >=100ms, got %d", ms.accessDeltas)
	}

	// Push one more update within 100ms, then settle scroll/motion coast so trailing AX state flushes on idle.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerScroll, DY: 0, Precise: true, ScrollPhase: input.ScrollPhaseEnded}, now+120*time.Millisecond)
	pushTree(5, "v5")
	if rendered, err := surf.StepFrame(dt, now+126*time.Millisecond); err != nil || !rendered {
		t.Fatalf("scroll end tick: rendered=%v err=%v", rendered, err)
	}
	if ms.accessDeltas != 2 {
		t.Fatalf("expected scroll-end tick within 100ms to defer AX flush, got %d", ms.accessDeltas)
	}
	tCur := now + 250*time.Millisecond
	for range 60 {
		r, err := surf.StepFrame(dt, tCur)
		if err != nil {
			t.Fatalf("idle settle tick err=%v", err)
		}
		tCur += dt
		if !r {
			break
		}
	}
	if ms.accessDeltas != 3 {
		t.Fatalf("expected trailing settle/idle tick to flush deferred AX update, got %d", ms.accessDeltas)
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

type mockLiveRenderer struct {
	mockRenderer
	busy         atomic.Bool
	motionHints  []bool
	waiterWake   func()
}

func (m *mockLiveRenderer) SetMotionActive(a bool) {
	m.mu.Lock()
	m.motionHints = append(m.motionHints, a)
	m.mu.Unlock()
}

func (m *mockLiveRenderer) Ready(wake func()) bool {
	if !m.busy.Load() {
		return true
	}
	m.mu.Lock()
	m.waiterWake = wake
	m.mu.Unlock()
	return false
}

func TestSurfaceLiveContinuationMotionHintAndFrameWaiter(t *testing.T) {
	mr := &mockLiveRenderer{mockRenderer: mockRenderer{bufferAge: 1}}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	var postCount atomic.Int32
	conn := &content.Conn{
		Surface: ms,
		Post: func(fn func()) {
			postCount.Add(1)
			fn()
		},
	}
	surf.AttachConn(conn)

	enc := NewEncoder()
	var snap FrameSnapshot
	enc.Begin(&snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	ch := surf.CreateChannel(ChanTween, 0)
	b := surf.AcquireCommit()
	CommitFromSnapshot(b, &snap, 1)
	surf.PublishCommit(b)

	// Start a short 40ms tween and drive paced ticks; each active tick must request FramePaced.
	surf.AnimateChannel(ch, 100, AnimSpec{Kind: ChanTween, Tween: motion.TweenSpec{Duration: 40 * time.Millisecond}})
	dt := 8 * time.Millisecond
	now := 16 * time.Millisecond
	reqBefore := len(ms.requests)
	for range 4 {
		rendered, err := surf.StepFrame(dt, now)
		if err != nil || !rendered {
			t.Fatalf("anim StepFrame: rendered=%v err=%v", rendered, err)
		}
		now += dt
	}
	if len(ms.requests) <= reqBefore {
		t.Fatalf("expected StepFrame to continue requesting frames while animating, requests=%d", len(ms.requests))
	}
	hasPaced := false
	for _, u := range ms.requests[reqBefore:] {
		if u == input.FramePaced {
			hasPaced = true
			break
		}
	}
	if !hasPaced {
		t.Fatalf("expected FramePaced requests during active animation, got %v", ms.requests[reqBefore:])
	}

	// ReadyForPacedFrame must report false when busy and re-wake via Conn.Post when released.
	mr.busy.Store(true)
	if surf.ReadyForPacedFrame() {
		t.Fatal("expected ReadyForPacedFrame() == false when busy")
	}
	mr.mu.Lock()
	cb := mr.waiterWake
	mr.waiterWake = nil
	mr.mu.Unlock()
	if cb == nil {
		t.Fatal("expected Ready callback to be captured")
	}
	mr.busy.Store(false)
	postsBefore := postCount.Load()
	done := make(chan struct{})
	go func() {
		cb()
		close(done)
	}()
	<-done
	if postCount.Load() <= postsBefore {
		t.Fatalf("expected off-thread wake callback to marshal via Conn.Post")
	}
	if ms.frameNows == 0 {
		t.Fatalf("expected deferred drawable wake callback to invoke FrameNow(), got %d", ms.frameNows)
	}

	// Settle tween -> verify motion hint transitions true -> false and idle stops requesting frames.
	for range 30 {
		now += dt
		if r, _ := surf.StepFrame(dt, now); !r {
			break
		}
	}
	idleReqStart := len(ms.requests)
	for range 5 {
		now += dt
		if r, err := surf.StepFrame(dt, now); err != nil || r {
			t.Fatalf("expected idle skip, got r=%v err=%v", r, err)
		}
	}
	if len(ms.requests) != idleReqStart {
		t.Fatalf("expected 0 wake requests when idle, got %d", len(ms.requests)-idleReqStart)
	}
	mr.mu.Lock()
	hints := append([]bool(nil), mr.motionHints...)
	mr.mu.Unlock()
	if len(hints) < 2 || !hints[0] || hints[len(hints)-1] {
		t.Fatalf("expected motion hints true -> false across settle, got %v", hints)
	}
}

func TestSurfaceHandleEventKeyPressedTextInputOutcome(t *testing.T) {
	surf := NewSurface(&mockRenderer{bufferAge: 1}, 800, 600, 1)

	// When text input is inactive, typing keys are HandleEvent-consumed as OutcomeHandled.
	if got := surf.HandleEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyZ}, time.Millisecond); got != input.OutcomeHandled {
		t.Fatalf("inactive text input: KeyZ got %v, want %v", got, input.OutcomeHandled)
	}

	surf.SetTextInput(input.TextInputState{Active: true})

	// Printable keys must return OutcomeTextInput so the platform IME can emit TextInput.
	for _, k := range []input.Key{input.KeyZ, input.KeySpace, input.Key0, input.KeySlash, input.KeyUnknown} {
		if got := surf.HandleEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: k}, time.Millisecond); got != input.OutcomeTextInput {
			t.Fatalf("active text input: key %v got %v, want %v", k, got, input.OutcomeTextInput)
		}
	}

	// Non-typing keys and shortcut-modified keys must remain OutcomeHandled.
	for _, ev := range []input.SurfaceEvent{
		{Kind: input.KeyPressed, Key: input.KeyEnter},
		{Kind: input.KeyPressed, Key: input.KeyEscape},
		{Kind: input.KeyPressed, Key: input.KeyTab},
		{Kind: input.KeyPressed, Key: input.KeyLeft},
		{Kind: input.KeyPressed, Key: input.KeyZ, Mods: input.ModSuper},
		{Kind: input.KeyPressed, Key: input.KeyZ, Mods: input.ModCtrl},
	} {
		if got := surf.HandleEvent(ev, time.Millisecond); got != input.OutcomeHandled {
			t.Fatalf("active non-typing/shortcut %+v got %v, want %v", ev, got, input.OutcomeHandled)
		}
	}
}

func TestSurfacePublishCommitFIFOQueuePreservesAllDeltas(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)

	enc := NewEncoder()
	var initSnap FrameSnapshot
	enc.Begin(&initSnap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	b0 := surf.AcquireCommit()
	b0.Gen = 1
	b0.LayoutWidth, b0.LayoutHeight, b0.Scale = 800, 600, 1
	b0.FullReplace, b0.FullDamage = true, true
	for i := range 3 {
		sid := SegmentID(i + 1)
		mark := enc.MarkSegment()
		y := float64(i * 40)
		enc.FillRect(geom.RectF{X: 10, Y: y, W: 80, H: 20}, [4]float32{}, [4]float32{1, 0, 0, 1}, 0, scene.KindRect, 0)
		delta := b0.AcquireDelta(sid)
		enc.FinishSegment(mark, sid, 0, 0, false, delta)
		b0.Order = append(b0.Order, OrderEntry{ID: sid})
	}
	surf.PublishCommit(b0)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("initial StepFrame: rendered=%v err=%v", rendered, err)
	}

	// Publish 3 consecutive single-segment delta commits before a single StepFrame.
	for i := range 3 {
		var segSnap FrameSnapshot
		enc.BeginStandaloneSegment(&segSnap, 800, 600, 1, 0, scene.TransformGPU{}, scene.ClipNone, false, scene.ClipNode{}, false, [4]float32{})
		mark := enc.MarkSegment()
		y := float64(i * 40)
		enc.FillRect(geom.RectF{X: 10, Y: y, W: 80, H: 20}, [4]float32{}, [4]float32{0, float32(i+1) * 0.25, 1, 1}, 0, scene.KindRect, 0)
		nb, _ := ComputeRangeScreenBounds(&segSnap.Scene, int(mark.ItemStart), mark.LayerOpStart)
		b := surf.AcquireCommit()
		b.Gen = uint64(i + 2)
		b.LayoutWidth, b.LayoutHeight, b.Scale = 800, 600, 1
		b.HasExplicitDamage = true
		sid := SegmentID(i + 1)
		delta := b.AcquireDelta(sid)
		enc.FinishSegment(mark, sid, 0, 0, false, delta)
		delta.Dynamic = true
		delta.LocalDamage = append(delta.LocalDamage, nb)
		surf.PublishCommit(b)
	}

	if rendered, err := surf.StepFrame(8*time.Millisecond, 24*time.Millisecond); err != nil || !rendered {
		t.Fatalf("coalesced StepFrame: rendered=%v err=%v", rendered, err)
	}
	ws := surf.WorkScene()
	if len(ws.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(ws.Items))
	}
	for i := range 3 {
		wantG := float32(i+1) * 0.25
		if ws.Items[i].Color0[1] != wantG || ws.Items[i].Color0[2] != 1 {
			t.Fatalf("segment %d dropped or overwritten: got color %v, want G=%v B=1", i+1, ws.Items[i].Color0, wantG)
		}
	}
	if len(ws.DirtyItemRanges) != 3 {
		t.Fatalf("expected 3 preserved DirtyItemRanges across queued batches, got %d", len(ws.DirtyItemRanges))
	}
}

func TestSurfaceDirtyGridPreservedOnErrFrameSkipped(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)

	enc := NewEncoder()
	var s0 FrameSnapshot
	enc.Begin(&s0, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	b0 := surf.AcquireCommit()
	CommitFromSnapshot(b0, &s0, 1)
	surf.PublishCommit(b0)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("initial frame: rendered=%v err=%v", rendered, err)
	}

	// Mark a clean localized damage rect and force the first Render to return ErrFrameSkipped.
	surf.dirty.MarkRect(geom.RectF{X: 100, Y: 120, W: 60, H: 30})
	surf.dirtyRender = true
	mr.skipNext.Store(true)
	if _, err := surf.StepFrame(8*time.Millisecond, 24*time.Millisecond); err != gpu.ErrFrameSkipped {
		t.Fatalf("expected ErrFrameSkipped on skipped frame, got %v", err)
	}

	// Next frame must still carry the exact damage rect rather than dropping it.
	if rendered, err := surf.StepFrame(8*time.Millisecond, 32*time.Millisecond); err != nil || !rendered {
		t.Fatalf("recovery frame: rendered=%v err=%v", rendered, err)
	}
	mr.mu.Lock()
	rects := append([]geom.RectF(nil), mr.lastDirtyRects...)
	mr.mu.Unlock()
	if len(rects) == 0 || rects[0].X > 100 || rects[0].Y > 120 || rects[0].X+rects[0].W < 160 || rects[0].Y+rects[0].H < 150 {
		t.Fatalf("expected preserved dirty rect covering [100..160, 120..150] after ErrFrameSkipped, got %+v", rects)
	}
}

func TestPreciseScrollRequestsFramePaced(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	surf.AttachConn(&content.Conn{Surface: ms})

	enc := NewEncoder()
	var snap FrameSnapshot
	enc.Begin(&snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	ch := surf.CreateChannel(ChanScroll, 0)
	surf.ConfigureScroll(ch, motion.ScrollSpec{MaxOffset: 2000, ViewportSize: 600})
	enc.AddHit(hit.Region{NodeID: 1, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChY: uint32(ch)})
	b := surf.AcquireCommit()
	CommitFromSnapshot(b, &snap, 1)
	surf.PublishCommit(b)

	now := 16 * time.Millisecond
	if rendered, err := surf.StepFrame(8*time.Millisecond, now); err != nil || !rendered {
		t.Fatalf("initial StepFrame: rendered=%v err=%v", rendered, err)
	}

	reqBefore := len(ms.requests)
	now += 8 * time.Millisecond
	surf.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 400, Y: 300, DY: 24, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
	}, now)
	if len(ms.requests) <= reqBefore || ms.requests[len(ms.requests)-1] != input.FramePaced {
		t.Fatalf("expected precise PointerScroll to request FramePaced, got %v", ms.requests[reqBefore:])
	}
	if !surf.motionActive.Load() {
		t.Fatal("expected motionActive=true during active precise scroll gesture")
	}
	if rendered, err := surf.StepFrame(8*time.Millisecond, now); err != nil || !rendered {
		t.Fatalf("scroll StepFrame: rendered=%v err=%v", rendered, err)
	}
	if !surf.motionActive.Load() {
		t.Fatal("expected motionActive to remain true while within active scroll window")
	}

	// ScrollPhaseEnded clears active scroll gesture cleanly and requests no further frames once idle.
	now += 8 * time.Millisecond
	surf.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 400, Y: 300, Precise: true, ScrollPhase: input.ScrollPhaseEnded,
	}, now)
	if _, err := surf.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("end StepFrame: %v", err)
	}
	if surf.motionActive.Load() {
		t.Fatal("expected motionActive=false after ScrollPhaseEnded")
	}

	// Timeout past 80ms also clears motionActive when no ScrollPhaseEnded arrives.
	now += 8 * time.Millisecond
	surf.HandleEvent(input.SurfaceEvent{
		Kind: input.PointerScroll, X: 400, Y: 300, DY: 16, Precise: true, ScrollPhase: input.ScrollPhaseChanged,
	}, now)
	if _, err := surf.StepFrame(8*time.Millisecond, now); err != nil {
		t.Fatalf("re-scroll StepFrame: %v", err)
	}
	reqIdleBefore := len(ms.requests)
	now += 100 * time.Millisecond
	if rendered, err := surf.StepFrame(8*time.Millisecond, now); err != nil || rendered {
		t.Fatalf("post-timeout idle StepFrame: rendered=%v err=%v", rendered, err)
	}
	if surf.motionActive.Load() {
		t.Fatal("expected motionActive=false after scroll timeout")
	}
	if len(ms.requests) != reqIdleBefore {
		t.Fatalf("expected 0 frame requests on idle post-timeout tick, got %v", ms.requests[reqIdleBefore:])
	}
}

func TestConfigureScrollNoOpDoesNotRender(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	surf.AttachConn(&content.Conn{Surface: ms})

	enc := NewEncoder()
	var snap FrameSnapshot
	enc.Begin(&snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	ch := surf.CreateChannel(ChanScroll, 0)
	surf.ConfigureScroll(ch, motion.ScrollSpec{MaxOffset: 1000, ViewportSize: 600})
	b := surf.AcquireCommit()
	CommitFromSnapshot(b, &snap, 1)
	surf.PublishCommit(b)

	now := 16 * time.Millisecond
	if rendered, err := surf.StepFrame(8*time.Millisecond, now); err != nil || !rendered {
		t.Fatalf("initial StepFrame: rendered=%v err=%v", rendered, err)
	}

	reqBefore := len(ms.requests)
	skipsBefore := surf.IdleSkips
	_ = surf.CreateChannel(ChanTween, 0)
	surf.ConfigureScroll(ch, motion.ScrollSpec{MaxOffset: 1200, ViewportSize: 600})
	if len(ms.requests) != reqBefore {
		t.Fatalf("expected CreateChannel + no-op ConfigureScroll to issue 0 RequestFrame wakes, got %v", ms.requests[reqBefore:])
	}
	now += 8 * time.Millisecond
	if rendered, err := surf.StepFrame(8*time.Millisecond, now); err != nil || rendered {
		t.Fatalf("expected no-op ConfigureScroll + CreateChannel not to render, got rendered=%v err=%v", rendered, err)
	}
	if surf.IdleSkips != skipsBefore+1 {
		t.Fatalf("expected IdleSkips=%d, got %d", skipsBefore+1, surf.IdleSkips)
	}
}

func TestChanScrollAnimatePreservesScrollKindAndConfigureWheel(t *testing.T) {
	bank := NewChannelBank()
	ch := bank.Create(ChanScroll, 0)
	bank.ConfigureScroll(ch, motion.ScrollSpec{MaxOffset: 1000, ViewportSize: 400})

	if !bank.Animate(ch, 500, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 320, Damping: 32, Mass: 1}}) {
		t.Fatal("expected Animate on ChanScroll to return true")
	}
	if !bank.StepAll(0, false) {
		t.Fatal("expected StepAll(0) to keep active ChanScroll animation alive")
	}
	bank.StepAll(100*time.Millisecond, false)
	if v, ok := bank.Value(ch); !ok || v <= 0 {
		t.Fatalf("expected ChanScroll Animate to advance offset, got %v (ok=%v)", v, ok)
	}
	bank.StepAll(2*time.Second, false)
	if !bank.ConfigureScroll(ch, motion.ScrollSpec{MaxOffset: 10, ViewportSize: 400}) {
		t.Fatal("expected ConfigureScroll after Animate on ChanScroll to clamp active offset (s.kind preserved)")
	}
	if !bank.ApplyWheel(ch, 20, true, input.ScrollPhaseChanged) {
		t.Fatal("expected ApplyWheel after Animate on ChanScroll to succeed (s.kind preserved)")
	}
}

func TestDiscreteWakeUrgencyAndPureHoverSkipsAccessBoundsSync(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	surf.AttachConn(&content.Conn{Surface: ms})
	surf.SetEnv(input.Env{Scale: 1, AccessibilityOn: true}, input.EnvAll)

	enc := NewEncoder()
	var snap FrameSnapshot
	enc.Begin(&snap, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true)
	xf := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, false)
	chMove := surf.CreateChannel(ChanTween, 0)
	chHover := surf.CreateChannel(ChanConst, 0)
	enc.BindChannel(ChannelBind{
		NodeID: 42, TargetKind: TargetTransform2D, Channel: chMove,
		AxisX: 1, TargetSlot: uint32(xf),
		Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24},
	})
	paramID := enc.AllocParam(scene.ParamEntry{Color: [4]float32{0.2, 0.2, 0.2, 1}})
	item := enc.FillRect(geom.RectF{X: 10, Y: 20, W: 80, H: 24}, [4]float32{}, [4]float32{0.2, 0.2, 0.2, 1}, paramID, scene.KindRect, scene.BucketUnified)
	enc.BindChannel(ChannelBind{
		NodeID: 42, TargetKind: TargetParamColor, Channel: chHover,
		ItemSlot: item.Slot, BaseParamID: paramID, TargetSlot: uint32(paramID),
		FromColor: [4]float32{0.2, 0.2, 0.2, 1}, ToColor: [4]float32{0.9, 0.1, 0.1, 1},
		Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24},
	})
	enc.AddHit(hit.Region{NodeID: 42, Gen: 1, XFIdx: xf, Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24}, Flags: hit.FlagHoverable})
	enc.AddAccessNode(input.AccessNode{ID: 42, Role: input.RoleButton, Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24}})
	enc.PopTransform()

	b := surf.AcquireCommit()
	CommitFromSnapshot(b, &snap, 1)
	surf.PublishCommit(b)

	now := 100 * time.Millisecond
	if rendered, err := surf.StepFrame(8*time.Millisecond, now); err != nil || !rendered {
		t.Fatalf("initial StepFrame: rendered=%v err=%v", rendered, err)
	}
	if got, ok := surf.ProjectNodeRect(42, 1, geom.RectF{W: 80, H: 24}); !ok || got.X != 10 {
		t.Fatalf("initial ProjectNodeRect = (%+v, ok=%v), want X=10", got, ok)
	}

	// (a) Discrete commit wake 2ms after previous frame (no active motion/scroll) stays FrameImmediate.
	now += 2 * time.Millisecond
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 25, RefreshPeriod: time.Second / 120}, now)
	reqBefore := len(ms.requests)
	b2 := surf.AcquireCommit()
	CommitFromSnapshot(b2, &snap, 2)
	surf.PublishCommit(b2)
	if len(ms.requests) <= reqBefore || ms.requests[len(ms.requests)-1] != input.FrameImmediate {
		t.Fatalf("discrete commit wake urgency = %v, want FrameImmediate", ms.requests[reqBefore:])
	}

	// (b) Pure hover color mutation leaves accessBoundsDirty false.
	surf.accessBoundsDirty = false
	surf.SetChannel(chHover, 1)
	surf.StepFrame(8*time.Millisecond, now+8*time.Millisecond)
	if surf.accessBoundsDirty {
		t.Fatal("expected pure hover color mutation not to mark accessBoundsDirty")
	}

	// While active scroll/motion keeps discrete wakes FramePaced.
	surf.pacerMu.Lock()
	surf.pacer.SetMotionActive(true)
	surf.pacerMu.Unlock()
	reqBefore = len(ms.requests)
	b3 := surf.AcquireCommit()
	CommitFromSnapshot(b3, &snap, 3)
	surf.PublishCommit(b3)
	if len(ms.requests) <= reqBefore || ms.requests[len(ms.requests)-1] != input.FramePaced {
		t.Fatalf("commit wake during active motion = %v, want FramePaced", ms.requests[reqBefore:])
	}
	surf.pacerMu.Lock()
	surf.pacer.SetMotionActive(false)
	surf.pacerMu.Unlock()

	// Transform channel mutation marks accessBoundsDirty and updates ProjectNodeRect & AccessTree.
	surf.SetChannel(chMove, 25)
	if rendered, err := surf.StepFrame(8*time.Millisecond, now+120*time.Millisecond); err != nil || !rendered {
		t.Fatalf("transform StepFrame: rendered=%v err=%v", rendered, err)
	}
	if got, ok := surf.ProjectNodeRect(42, 1, geom.RectF{W: 80, H: 24}); !ok || got.X != 35 {
		t.Fatalf("moved ProjectNodeRect = (%+v, ok=%v), want X=35", got, ok)
	}
	tree := surf.AccessTree()
	if tree == nil || len(tree.Nodes) == 0 || tree.Nodes[0].Bounds.X != 35 {
		t.Fatalf("AccessTree after transform = %+v, want Bounds.X=35", tree)
	}
}
