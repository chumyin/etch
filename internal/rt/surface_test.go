package rt

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt/hit"
	"github.com/ekesti/etch/internal/rt/pacing"
	"github.com/ekesti/etch/motion"
)

type mockRenderer struct {
	mu             sync.Mutex
	renders        atomic.Uint64
	presents       atomic.Uint64
	residency      gpu.ResidencyTier
	failNext       atomic.Bool
	skipNext       atomic.Bool
	errNext        error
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
	if m.errNext != nil {
		err := m.errNext
		m.errNext = nil
		m.mu.Unlock()
		return gpu.FrameStats{}, err
	}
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
	mu             sync.Mutex
	requests       []input.FrameUrgency
	frameNows      int
	accessTrees    int
	accessDeltas   int
	residencyCalls int
	lastResidency  driver.ResidencyTier
}

func (m *mockDriverSurface) RequestFrame(u input.FrameUrgency) { m.requests = append(m.requests, u) }
func (m *mockDriverSurface) FrameNow()                         { m.frameNows++ }
func (m *mockDriverSurface) UpdateAccessibility(t *driver.AccessTree) {
	m.accessTrees++
}
func (m *mockDriverSurface) ApplyAccessibilityDelta(d *driver.AccessDelta) {
	m.accessDeltas++
}
func (m *mockDriverSurface) SetResidency(tier driver.ResidencyTier) {
	m.mu.Lock()
	m.residencyCalls++
	m.lastResidency = tier
	m.mu.Unlock()
}

func TestChaos120HzAndConcurrentChannels(t *testing.T) {
	mr := &mockRenderer{bufferAge: 2}
	surf := NewSurface(mr, 1280, 800, 2)

	ch := surf.CreateChannel(ChanSpring, 0)
	surf.AnimateChannel(ch, 100, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 120, Damping: 12, Mass: 1}})

	commitGen := func(gen uint64) {
		testCommitSurface(surf, 1, gen, 1280, 800, 2, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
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
		})
	}

	commitGen(1)

	// Launch concurrent goroutine allocating/mutating/releasing channels while L1 steps at 120Hz.
	chanDone := make(chan struct{})
	go func() {
		defer close(chanDone)
		for i := range 12 {
			tmpCh := surf.CreateChannel(ChanConst, float32(i))
			surf.SetChannel(tmpCh, float32(i+1))
			time.Sleep(4 * time.Millisecond)
			surf.ReleaseChannel(tmpCh)
		}
	}()

	now := time.Millisecond * 16
	dt := time.Millisecond * 8
	for i := range 16 {
		if i%3 == 1 {
			commitGen(uint64(i + 2))
		}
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
		if !rendered {
			t.Fatalf("expected active 120Hz StepFrame[%d] to render", i)
		}
		_ = surf.DrainEvents(nil)
		time.Sleep(4 * time.Millisecond)
		now += dt
	}
	<-chanDone

	if surf.DeviceLostCount < 1 {
		t.Fatalf("expected ErrDeviceLost recovery increment, got %d", surf.DeviceLostCount)
	}
	if surf.FramesRendered < 10 {
		t.Fatalf("expected continuous L1 rendering, got FramesRendered=%d", surf.FramesRendered)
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
	defer surf.Destroy()

	vpCh := surf.CreateChannel(ChanScroll, 0)
	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 50, 75}, false)
		enc.AddAnchor(77, geom.RectF{X: 10, Y: 20, W: 100, H: 30}, 1, true)
		enc.PopTransform()
		enc.AddAccessNode(input.AccessNode{ID: 1, Role: input.RoleButton, Label: "OK"})
		enc.AddCompositorLayer(scene.CompositorLayer{ID: 1, Rect: geom.RectF{W: 100, H: 100}})
		enc.AddDriverOverlay(scene.DriverOverlayLayer{ID: 2, Rect: geom.RectF{W: 50, H: 50}})
		enc.AddHit(hit.Region{NodeID: 99, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChY: uint32(vpCh)})
		enc.AddViewport(ViewportWindow{ViewportID: 9, ScrollChannelY: vpCh, ViewportW: 800, ViewportH: 600})
	})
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

	// Settle -> verify 0 idle wakeups.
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
	defer surf.Destroy()
	scCh := surf.CreateChannel(ChanScroll, 0)

	pushTree := func(gen uint64, label string) {
		testCommitSurface(surf, 1, gen, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
			enc.AddHit(hit.Region{NodeID: 2, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChY: uint32(scCh)})
			enc.AddAccessNode(input.AccessNode{ID: 1, Role: input.RoleButton, Label: label, Bounds: geom.RectF{W: 100, H: 40}})
		})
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

func TestSurfaceFirstFrameHoldAndResizePresent(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	var readyCount int
	surf.AttachConn(&content.Conn{Surface: &mockDriverSurface{}, Ready: func() { readyCount++ }})
	defer surf.Destroy()

	pub := func(gen uint64, w, h float32) {
		testCommitSurface(surf, 1, gen, w, h, 1, [4]float32{0, 0, 0, 1}, true, nil)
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

	// Subsequent resize presents synchronously without an async grace hold.
	surf.Resize(1000, 700, 1)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 32*time.Millisecond); err != nil || !rendered {
		t.Fatalf("expected synchronous resize present: rendered=%v err=%v", rendered, err)
	}
}

type mockLiveRenderer struct {
	mockRenderer
	busy        atomic.Bool
	motionHints []bool
	waiterWake  func()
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
	defer surf.Destroy()

	ch := surf.CreateChannel(ChanTween, 0)
	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, nil)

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

func TestSurfaceSequentialCommitsAccumulateAllDeltas(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)

	enc := NewEncoder()
	t0 := surf.BeginScene()
	t0.Gen = 1
	t0.LayoutWidth, t0.LayoutHeight, t0.Scale = 800, 600, 1
	t0.FullReplace, t0.FullDamage = true, true
	enc.BeginScene(t0, true)
	for i := range 3 {
		sid := SegmentID(i + 1)
		y := float64(i * 40)
		enc.FillRect(geom.RectF{X: 10, Y: y, W: 80, H: 20}, [4]float32{}, [4]float32{1, 0, 0, 1}, 0, scene.KindRect, 0)
		enc.CommitSegment(sid, 0, 0, false, false, nil)
		t0.Order = append(t0.Order, OrderEntry{ID: sid, BaseClip: scene.ClipNone})
	}
	enc.EndScene()
	surf.CommitScene(t0)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("initial StepFrame: rendered=%v err=%v", rendered, err)
	}

	// Commit 3 consecutive single-segment updates directly to store before a single StepFrame.
	for i := range 3 {
		txn := surf.BeginScene()
		txn.Gen = uint64(i + 2)
		txn.LayoutWidth, txn.LayoutHeight, txn.Scale = 800, 600, 1
		txn.HasExplicitDamage = true
		enc.BeginScene(txn, false)
		enc.SetSegmentContext(0, scene.ClipNone, false, [4]float32{}, false)
		y := float64(i * 40)
		enc.FillRect(geom.RectF{X: 10, Y: y, W: 80, H: 20}, [4]float32{}, [4]float32{0, float32(i+1) * 0.25, 1, 1}, 0, scene.KindRect, 0)
		nb, _ := enc.OpenSegmentScreenBounds()
		sid := SegmentID(i + 1)
		enc.CommitSegment(sid, 0, 0, false, true, []geom.RectF{nb})
		enc.EndScene()
		surf.CommitScene(txn)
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
		t.Fatalf("expected 3 preserved DirtyItemRanges across accumulated commits, got %d", len(ws.DirtyItemRanges))
	}
}

func TestSurfaceDirtyGridPreservedOnErrFrameSkipped(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)

	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, nil)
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
	defer surf.Destroy()

	ch := surf.CreateChannel(ChanScroll, 0)
	surf.ConfigureScroll(ch, motion.ScrollSpec{MaxOffset: 2000, ViewportSize: 600})
	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.AddHit(hit.Region{NodeID: 1, Gen: 1, Bounds: geom.RectF{W: 800, H: 600}, ScrollChY: uint32(ch)})
	})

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
	defer surf.Destroy()

	ch := surf.CreateChannel(ChanScroll, 0)
	surf.ConfigureScroll(ch, motion.ScrollSpec{MaxOffset: 1000, ViewportSize: 600})
	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, nil)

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
	defer surf.Destroy()
	surf.SetEnv(input.Env{Scale: 1, AccessibilityOn: true}, input.EnvAll)

	chMove := surf.CreateChannel(ChanTween, 0)
	chHover := surf.CreateChannel(ChanConst, 0)
	commit := func(segID SegmentID) {
		testCommitSurface(surf, segID, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
			xf := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, false)
			enc.BindChannel(ChannelBind{
				NodeID: 42, TargetKind: TargetTransform2D, Channel: chMove,
				AxisX: 1, TargetSlot: uint32(xf),
				Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24},
			})
			paramID := enc.AllocParam(scene.ParamEntry{Color: [4]float32{0.2, 0.2, 0.2, 1}})
			item := enc.FillRect(geom.RectF{X: 10, Y: 20, W: 80, H: 24}, [4]float32{}, [4]float32{0.2, 0.2, 0.2, 1}, paramID, scene.KindRect, scene.BucketUnified)
			enc.BindChannel(ChannelBind{
				NodeID: 42, TargetKind: TargetParamColor, Channel: chHover,
				ItemSlot: item.Slot, TargetSlot: uint32(paramID),
				FromColor: [4]float32{0.2, 0.2, 0.2, 1}, ToColor: [4]float32{0.9, 0.1, 0.1, 1},
				Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24},
			})
			enc.AddHit(hit.Region{NodeID: 42, Gen: 1, XFIdx: xf, Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24}, Flags: hit.FlagHoverable})
			enc.AddAccessNode(input.AccessNode{ID: 42, Role: input.RoleButton, Bounds: geom.RectF{X: 10, Y: 20, W: 80, H: 24}})
			enc.PopTransform()
		})
	}
	commit(1)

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
	commit(2)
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
	commit(3)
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

func TestSurfaceFLIPResizeCancelsInSyncL2(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	commitFLIP := func(gen uint64, w, h, x float32) uint16 {
		var xf uint16
		testCommitSurface(surf, 1, gen, w, h, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
			xf = enc.PushLocalTransform2D(scene.Transform2D{1, 0, 0, 1, x, 20}, false)
			enc.BindChannel(ChannelBind{
				TargetKind:    TargetTransform2D,
				TargetSlot:    uint32(xf),
				BaseTransform: scene.Transform2D{1, 0, 0, 1, x, 20},
				FLIPKey:       99,
				Bounds:        geom.RectF{X: float64(x), Y: 20, W: 80, H: 30},
			})
			enc.PopTransform()
		})
		return xf
	}

	commitFLIP(1, 800, 600, 10)
	if _, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("frame 1: %v", err)
	}

	// Same layout size -> FLIP spawns and pulls X back from 210 toward 10.
	xf2 := commitFLIP(2, 800, 600, 210)
	if len(surf.bank.flips) != 1 {
		t.Fatalf("expected 1 active FLIP on same-size move, got %d", len(surf.bank.flips))
	}
	if _, err := surf.StepFrame(8*time.Millisecond, 24*time.Millisecond); err != nil {
		t.Fatalf("frame 2: %v", err)
	}
	if tx := surf.WorkScene().Transforms[xf2].H[0][3]; tx >= 200 {
		t.Fatalf("expected active FLIP offset pulling tx < 200, got %v", tx)
	}

	// Resize layout to 1000x700 -> active FLIP must be cancelled and no new FLIP spawned
	// even though activeSnap.Scene is empty in SyncL2!
	surf.Resize(1000, 700, 1)
	xf3 := commitFLIP(3, 1000, 700, 320)
	if len(surf.bank.flips) != 0 {
		t.Fatalf("expected 0 active FLIPs after layout resize, got %d", len(surf.bank.flips))
	}
	if _, err := surf.StepFrame(8*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("frame 3: %v", err)
	}
	if tx := surf.WorkScene().Transforms[xf3].H[0][3]; tx != 320 {
		t.Fatalf("expected exact post-resize tx=320 with no FLIP offset, got %v", tx)
	}
}

func TestSurfaceRefreshHoverPass2PreservesPass1PatchesAndUnionsDamage(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)

	chColor := surf.CreateChannel(ChanConst, 0)
	chMove := surf.CreateChannel(ChanConst, 0)

	var item0, item1 ItemHandle
	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		// Item 0: color-bound rect at (10, 10, 40, 20) — mutated during pass 1.
		r0 := geom.RectF{X: 10, Y: 10, W: 40, H: 20}
		base0 := [4]float32{0.1, 0.1, 0.1, 1}
		target0 := [4]float32{0.9, 0.2, 0.2, 1}
		item0 = enc.FillRect(r0, [4]float32{}, base0, 0, scene.KindRect, scene.BucketUnified)
		enc.BindChannel(ChannelBind{
			TargetKind: TargetParamColor,
			Channel:    chColor,
			ItemSlot:   item0.Slot,
			FromColor:  base0,
			ToColor:    target0,
			Bounds:     r0,
		})

		// Item 1: under moving transform xfMove, initially at (200, 200, 60, 30),
		// with instant transient hover that emits a PatchRec during pass 2.
		xfMove := enc.PushLocalTransform2D(scene.IdentityTransform(), false)
		r1 := geom.RectF{X: 200, Y: 200, W: 60, H: 30}
		base1 := [4]float32{0.2, 0.2, 0.2, 1}
		hover1 := [4]float32{0.2, 0.8, 0.3, 1}
		item1 = enc.FillRect(r1, [4]float32{}, base1, 0, scene.KindRect, scene.BucketUnified)
		enc.BindChannel(ChannelBind{
			TargetKind:    TargetTransform2D,
			Channel:       chMove,
			TargetSlot:    uint32(xfMove),
			BaseTransform: scene.IdentityTransform(),
			AxisX:         1,
			Bounds:        r1,
		})
		enc.BindTransientHover(item1, 200, 1, 0, base1, hover1, r1, 0, 0)
		enc.AddHit(hit.Region{NodeID: 200, Gen: 1, XFIdx: xfMove, Bounds: r1, Flags: hit.FlagHoverable})
		enc.PopTransform()
	})
	if rendered, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("initial frame: rendered=%v err=%v", rendered, err)
	}

	// Place pointer at (280, 215): outside Item 1 initially (X in 200..260).
	surf.HandleEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 280, Y: 215}, 20*time.Millisecond)
	_, _ = surf.StepFrame(8*time.Millisecond, 24*time.Millisecond)

	// Simultaneously mutate Item 0's color (pass 1 patch) and slide Item 1 +50px right under the pointer (pass 2 hover patch).
	surf.SetChannel(chColor, 1)
	surf.SetChannel(chMove, 50)
	if rendered, err := surf.StepFrame(8*time.Millisecond, 32*time.Millisecond); err != nil || !rendered {
		t.Fatalf("dual-pass frame: rendered=%v err=%v", rendered, err)
	}

	var sawSlot0, sawSlot1 bool
	for _, p := range surf.WorkScene().Patches {
		if p.Slot == item0.Slot {
			sawSlot0 = true
		}
		if p.Slot == item1.Slot {
			sawSlot1 = true
		}
	}
	if !sawSlot0 || !sawSlot1 {
		t.Fatalf("expected workScene.Patches to retain both pass-1 (slot %d) and pass-2 (slot %d) patches, got %+v",
			item0.Slot, item1.Slot, surf.WorkScene().Patches)
	}
	mr.mu.Lock()
	rects := append([]geom.RectF(nil), mr.lastDirtyRects...)
	mr.mu.Unlock()
	covers := func(x, y float64) bool {
		for _, r := range rects {
			if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
				return true
			}
		}
		return false
	}
	if !covers(20, 15) || !covers(280, 215) {
		t.Fatalf("expected unioned damage covering both pass-1 (20,15) and pass-2 (280,215), got %+v", rects)
	}
}

func TestSurfaceNoticesDrainWithoutUnboundedLeak(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	surf.AttachConn(&content.Conn{Surface: ms})
	defer surf.Destroy()

	commitOnce := func(gen uint64) {
		testCommitSurface(surf, 1, gen, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
			enc.AddAccessNode(input.AccessNode{ID: 1, Role: input.RoleButton, Label: "OK"})
		})
	}

	// 1. With conn attached and AT off, notices are drained on StepFrame rather than leaking.
	commitOnce(1)
	for range 20 {
		surf.Announce("polite")
		surf.Alert("urgent")
	}
	if _, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame AT-off: %v", err)
	}
	if ann, alt := surf.TakeNotices(); len(ann) != 0 || len(alt) != 0 {
		t.Fatalf("expected production AT-off flush to drain notices without leak, got ann=%d alt=%d", len(ann), len(alt))
	}

	// 2. With AT on, notices emitted before Commit survive rebuildAccess and flush to AT.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.AccessibilityOn}, 24*time.Millisecond)
	surf.Announce("saved")
	surf.Alert("error")
	commitOnce(2)
	if _, err := surf.StepFrame(8*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("StepFrame AT-on: %v", err)
	}
	if ms.accessDeltas == 0 {
		t.Fatalf("expected AT delta flush")
	}
	if ann, alt := surf.TakeNotices(); len(ann) != 0 || len(alt) != 0 {
		t.Fatalf("expected AT-on flush to drain notices, got ann=%v alt=%v", ann, alt)
	}

	// 3. Headless Surface (no conn, uitest mode) preserves notices across Commit until TakeNotices drains them.
	headless := NewSurface(nil, 400, 300, 1)
	headless.Announce("hello")
	headless.Alert("warn")
	testCommitSurface(headless, 1, 1, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.AddAccessNode(input.AccessNode{ID: 1, Role: input.RoleButton, Label: "OK"})
	})
	_, _ = headless.StepFrame(8*time.Millisecond, 16*time.Millisecond)
	ann, alt := headless.TakeNotices()
	if len(ann) != 1 || ann[0] != "hello" || len(alt) != 1 || alt[0] != "warn" {
		t.Fatalf("headless TakeNotices = (%v, %v), want ([hello], [warn])", ann, alt)
	}
	if ann2, alt2 := headless.TakeNotices(); len(ann2) != 0 || len(alt2) != 0 {
		t.Fatalf("second TakeNotices must be empty, got (%v, %v)", ann2, alt2)
	}
}

func TestSurfaceErrFrameSkippedAndRenderErrorAccounting(t *testing.T) {
	mr := &mockRenderer{bufferAge: 1}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	var compositorCalls, overlayCalls int
	surf.AttachConn(&content.Conn{
		Surface:        ms,
		SyncCompositor: func([]scene.CompositorLayer) bool { compositorCalls++; return true },
		SyncOverlays:   func([]scene.DriverOverlayLayer) bool { overlayCalls++; return true },
	})
	defer surf.Destroy()

	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.AddCompositorLayer(scene.CompositorLayer{ID: 1, Rect: geom.RectF{W: 100, H: 100}})
		enc.AddDriverOverlay(scene.DriverOverlayLayer{ID: 2, Rect: geom.RectF{W: 50, H: 50}})
	})

	if rendered, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("initial frame: rendered=%v err=%v", rendered, err)
	}
	if surf.FramesRendered != 1 || compositorCalls != 1 || overlayCalls != 1 {
		t.Fatalf("initial counts: frames=%d comp=%d ovl=%d", surf.FramesRendered, compositorCalls, overlayCalls)
	}

	// ErrFrameSkipped must return rendered=false, not increment FramesRendered, and not run syncPlatformAndViewports.
	surf.dirtyRender = true
	mr.skipNext.Store(true)
	reqBefore := len(ms.requests)
	rendered, err := surf.StepFrame(8*time.Millisecond, 24*time.Millisecond)
	if rendered || !errors.Is(err, gpu.ErrFrameSkipped) {
		t.Fatalf("skipped frame: got rendered=%v err=%v, want false, ErrFrameSkipped", rendered, err)
	}
	if surf.FramesRendered != 1 || compositorCalls != 1 || overlayCalls != 1 {
		t.Fatalf("skipped frame misaccounted: frames=%d comp=%d ovl=%d", surf.FramesRendered, compositorCalls, overlayCalls)
	}
	if len(ms.requests) <= reqBefore {
		t.Fatalf("expected ErrFrameSkipped to schedule retry wakeup")
	}

	// Generic render error must also return rendered=false without incrementing FramesRendered or syncing platform.
	boom := errors.New("render boom")
	mr.mu.Lock()
	mr.errNext = boom
	mr.mu.Unlock()
	rendered, err = surf.StepFrame(8*time.Millisecond, 32*time.Millisecond)
	if rendered || !errors.Is(err, boom) {
		t.Fatalf("error frame: got rendered=%v err=%v, want false, %v", rendered, err, boom)
	}
	if surf.FramesRendered != 1 || compositorCalls != 1 || overlayCalls != 1 {
		t.Fatalf("error frame misaccounted: frames=%d comp=%d ovl=%d", surf.FramesRendered, compositorCalls, overlayCalls)
	}
}

func TestSurfaceFirstScrollEventOutOfIdleRequestsFramePaced(t *testing.T) {
	mr := &mockLiveRenderer{mockRenderer: mockRenderer{bufferAge: 1}}
	surf := NewSurface(mr, 800, 600, 1)
	ms := &mockDriverSurface{}
	surf.AttachConn(&content.Conn{Surface: ms, Post: func(fn func()) { fn() }})
	defer surf.Destroy()
	testCommitSurface(surf, 1, 1, 800, 600, 1, [4]float32{0, 0, 0, 1}, true, nil)

	// Render initial frame at t=16ms, then sit idle well past the cold-idle gap.
	if rendered, err := surf.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil || !rendered {
		t.Fatalf("initial frame: rendered=%v err=%v", rendered, err)
	}
	reqBefore := len(ms.requests)
	mr.mu.Lock()
	mr.motionHints = nil
	mr.mu.Unlock()

	coldNow := 10 * time.Second
	surf.noteScrollFrame(coldNow, input.ScrollPhaseBegan)
	if len(ms.requests) != reqBefore+1 {
		t.Fatalf("expected 1 frame request on first scroll event, got %d", len(ms.requests)-reqBefore)
	}
	if got := ms.requests[reqBefore]; got != input.FramePaced {
		t.Fatalf("first scroll event out of idle urgency = %v, want FramePaced", got)
	}
	mr.mu.Lock()
	hints := append([]bool(nil), mr.motionHints...)
	mr.mu.Unlock()
	if len(hints) == 0 || !hints[0] {
		t.Fatalf("expected SetMotionActive(true) before Request on first scroll event, got %v", hints)
	}
}

type blockingResidencyRenderer struct {
	mockRenderer
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingResidencyRenderer) SetResidency(t gpu.ResidencyTier) {
	b.once.Do(func() {
		close(b.entered)
		<-b.release
	})
	b.mockRenderer.SetResidency(t)
}

func TestSurfaceResidencyTimerDoesNotCallRenderHostOffThread(t *testing.T) {
	mr := &residencyRecorder{ch: make(chan gpu.ResidencyTier, 8)}
	ms := &mockDriverSurface{}
	surf := NewSurface(mr, 400, 300, 1)
	surf.AttachConn(&content.Conn{Surface: ms})
	defer surf.Destroy()

	surf.SetResidencyConfig(pacing.ResidencyConfig{HiddenDelay: 20 * time.Millisecond})
	surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceHidden}, 0)
	waitForResidencyTier(t, mr.ch, gpu.ResidencyHidden, 500*time.Millisecond)

	ms.mu.Lock()
	hostCalls := ms.residencyCalls
	ms.mu.Unlock()
	if hostCalls != 0 {
		t.Fatalf("expected timer with conn.Post==nil not to call RenderHost.SetResidency off-thread, got %d calls", hostCalls)
	}
}

func TestSurfaceDestroyWaitsForInFlightApplyResidencyTier(t *testing.T) {
	mr := &blockingResidencyRenderer{
		mockRenderer: mockRenderer{bufferAge: 1},
		entered:      make(chan struct{}),
		release:      make(chan struct{}),
	}
	ms := &mockDriverSurface{}
	surf := NewSurface(mr, 400, 300, 1)
	surf.AttachConn(&content.Conn{Surface: ms})

	applyDone := make(chan struct{})
	go func() {
		surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceLowMemory}, 0)
		close(applyDone)
	}()
	<-mr.entered

	destroyDone := make(chan struct{})
	go func() {
		surf.Destroy()
		close(destroyDone)
	}()
	select {
	case <-destroyDone:
		t.Fatal("Surface.Destroy returned while applyResidencyTier was still in flight")
	case <-time.After(20 * time.Millisecond):
	}

	close(mr.release)
	<-applyDone
	<-destroyDone

	ms.mu.Lock()
	calls, last := ms.residencyCalls, ms.lastResidency
	ms.mu.Unlock()
	if calls != 1 || last != driver.ResidencyLowMemory {
		t.Fatalf("expected host SetResidency(LowMemory) to complete before Destroy returned, got calls=%d last=%v", calls, last)
	}
}
