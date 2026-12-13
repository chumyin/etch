package rt

import (
	"errors"
	"fmt"
	"math"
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
	"github.com/ekesti/etch/internal/rt/pacing"
)

type presentFailRenderer struct {
	mockRenderer
	renderErr  error
	presentErr error
}

func (r *presentFailRenderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	r.mu.Lock()
	if r.renderErr != nil {
		err := r.renderErr
		r.renderErr = nil
		r.mu.Unlock()
		return gpu.FrameStats{}, err
	}
	r.mu.Unlock()
	return r.mockRenderer.Render(sc, plan, res)
}

func (r *presentFailRenderer) Present() error {
	r.mu.Lock()
	if r.presentErr != nil {
		err := r.presentErr
		r.presentErr = nil
		r.mu.Unlock()
		return err
	}
	r.mu.Unlock()
	return r.mockRenderer.Present()
}

func TestSurfaceErrDeviceLostMatchesGPUAndPresentRecovery(t *testing.T) {
	if !errors.Is(gpu.ErrDeviceLost, ErrDeviceLost) {
		t.Fatalf("expected rt.ErrDeviceLost to match gpu.ErrDeviceLost")
	}
	if !errors.Is(fmt.Errorf("wrapped: %w", gpu.ErrDeviceLost), ErrDeviceLost) {
		t.Fatalf("expected wrapped gpu.ErrDeviceLost to match rt.ErrDeviceLost")
	}

	mr := &presentFailRenderer{mockRenderer: mockRenderer{bufferAge: 1}}
	surf := NewSurface(mr, 400, 300, 1)
	defer surf.Destroy()

	testCommitSurface(surf, 1, 1, 400, 300, 1, [4]float32{0, 0, 0, 1}, true, func(enc *Encoder) {
		enc.FillRect(geom.RectF{X: 10, Y: 10, W: 50, H: 50}, [4]float32{}, [4]float32{1, 0, 0, 1}, 0, scene.KindRect, 0)
	})

	// 1. Render returning gpu.ErrDeviceLost triggers recovery and succeeds on retry.
	mr.renderErr = gpu.ErrDeviceLost
	rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	if err != nil || !rendered {
		t.Fatalf("expected recovery after Render gpu.ErrDeviceLost, got rendered=%v err=%v", rendered, err)
	}
	if surf.DeviceLostCount != 1 {
		t.Fatalf("DeviceLostCount = %d, want 1", surf.DeviceLostCount)
	}

	// 2. Present returning gpu.ErrDeviceLost triggers recovery (re-render + re-present) and succeeds.
	surf.dirtyRender = true
	mr.presentErr = gpu.ErrDeviceLost
	rendered, err = surf.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	if err != nil || !rendered {
		t.Fatalf("expected recovery after Present gpu.ErrDeviceLost, got rendered=%v err=%v", rendered, err)
	}
	if surf.DeviceLostCount != 2 {
		t.Fatalf("DeviceLostCount = %d, want 2", surf.DeviceLostCount)
	}

	// 3. Present returning a non-device-lost error propagates error instead of being silently discarded.
	surf.dirtyRender = true
	wantErr := errors.New("swapchain present failed")
	mr.presentErr = wantErr
	rendered, err = surf.StepFrame(16*time.Millisecond, 48*time.Millisecond)
	if !errors.Is(err, wantErr) || rendered {
		t.Fatalf("expected Present error %v (rendered=false), got rendered=%v err=%v", wantErr, rendered, err)
	}
}

type residencyRecorder struct {
	mockRenderer
	ch    chan gpu.ResidencyTier
	calls atomic.Int32
}

func (r *residencyRecorder) SetResidency(tier gpu.ResidencyTier) {
	r.mockRenderer.SetResidency(tier)
	r.calls.Add(1)
	select {
	case r.ch <- tier:
	default:
	}
}

func waitForResidencyTier(t *testing.T, ch <-chan gpu.ResidencyTier, want gpu.ResidencyTier, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case got := <-ch:
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for residency tier %v", want)
		}
	}
}

func TestSurfaceResidencyTimerHiddenAndIdleTransitions(t *testing.T) {
	rec := &residencyRecorder{ch: make(chan gpu.ResidencyTier, 16)}
	surf := NewSurface(rec, 400, 300, 1)
	defer surf.Destroy()

	surf.SetResidencyConfig(pacing.ResidencyConfig{
		HiddenDelay: 35 * time.Millisecond,
		Tier1ADelay: 45 * time.Millisecond,
		Tier1BDelay: 90 * time.Millisecond,
	})

	// 1. SurfaceHidden arms the grace-period timer; should NOT flip immediately,
	//    then MUST transition to ResidencyHidden automatically with zero StepFrame calls.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceHidden}, 100*time.Millisecond)
	rec.mu.Lock()
	immediate := rec.residency
	rec.mu.Unlock()
	if immediate == gpu.ResidencyHidden {
		t.Fatal("SurfaceHidden transitioned immediately without waiting for grace period")
	}
	waitForResidencyTier(t, rec.ch, gpu.ResidencyHidden, 500*time.Millisecond)

	// 2. SurfaceShown transitions back to Active immediately, then idle timer
	//    drives Active -> Tier1A -> Tier1B automatically and stops (zero spin).
	surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceShown}, 200*time.Millisecond)
	waitForResidencyTier(t, rec.ch, gpu.ResidencyActive, 200*time.Millisecond)
	waitForResidencyTier(t, rec.ch, gpu.ResidencyTier1A, 500*time.Millisecond)
	waitForResidencyTier(t, rec.ch, gpu.ResidencyTier1B, 500*time.Millisecond)

	callsAtSettled := rec.calls.Load()
	time.Sleep(80 * time.Millisecond)
	if got := rec.calls.Load(); got != callsAtSettled {
		t.Fatalf("expected zero residency wakeups once settled in Tier1B, calls grew %d -> %d", callsAtSettled, got)
	}

	// 3. SurfaceLowMemory transitions immediately to ResidencyLowMemory.
	surf.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceLowMemory}, 500*time.Millisecond)
	waitForResidencyTier(t, rec.ch, gpu.ResidencyLowMemory, 200*time.Millisecond)
}

func TestSurfaceResidencyTimerCanceledOnDestroyAndPostedViaConn(t *testing.T) {
	// Part A: Destroy cancels pending hidden timer cleanly.
	rec1 := &residencyRecorder{ch: make(chan gpu.ResidencyTier, 8)}
	s1 := NewSurface(rec1, 200, 200, 1)
	s1.SetResidencyConfig(pacing.ResidencyConfig{HiddenDelay: 40 * time.Millisecond})
	s1.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceHidden}, 0)
	s1.Destroy()
	time.Sleep(90 * time.Millisecond)
	if rec1.calls.Load() != 0 {
		t.Fatalf("expected canceled timer after Destroy, got %d SetResidency calls", rec1.calls.Load())
	}

	// Part B: When attached to content.Conn with Post, timer dispatches through Conn.Post.
	rec2 := &residencyRecorder{ch: make(chan gpu.ResidencyTier, 8)}
	s2 := NewSurface(rec2, 200, 200, 1)
	defer s2.Destroy()
	var postMu sync.Mutex
	var posted int
	postCh := make(chan func(), 4)
	s2.AttachConn(&content.Conn{
		Post: func(fn func()) {
			postMu.Lock()
			posted++
			postMu.Unlock()
			postCh <- fn
		},
	})
	s2.SetResidencyConfig(pacing.ResidencyConfig{HiddenDelay: 30 * time.Millisecond})
	s2.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceHidden}, 0)
	select {
	case fn := <-postCh:
		fn()
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for residency timer to dispatch via Conn.Post")
	}
	waitForResidencyTier(t, rec2.ch, gpu.ResidencyHidden, 200*time.Millisecond)
	postMu.Lock()
	gotPosted := posted
	postMu.Unlock()
	if gotPosted == 0 {
		t.Fatal("expected Conn.Post to be called by residency timer")
	}
}

func TestEncoderAndStoreUint16WraparoundGuards(t *testing.T) {
	t.Run("encoder_boundaries", func(t *testing.T) {
		var st SceneStore
		var txnBuf SceneTxn
		txn := st.BeginTxn(&txnBuf)
		txn.LayoutWidth, txn.LayoutHeight, txn.Scale = 800, 600, 1
		enc := NewEncoder()
		enc.BeginScene(txn, true)
		defer enc.EndScene()

		// Pre-fill Brushes, Params, CustomBindings, GlyphMetrics, and Transforms right up to 65535.
		enc.seg.BrushStart = 1
		enc.seg.Brushes = make([]scene.BrushGPU, math.MaxUint16-1)
		if got := enc.AppendBrush(scene.BrushGPU{}); got != math.MaxUint16 {
			t.Fatalf("last valid AppendBrush = %d, want %d", got, math.MaxUint16)
		}
		if got := enc.AppendBrush(scene.BrushGPU{}); got != 0 {
			t.Fatalf("overflow AppendBrush = %d, want 0 sentinel", got)
		}
		if len(enc.seg.Brushes) != math.MaxUint16 {
			t.Fatalf("len(Brushes) = %d, want %d", len(enc.seg.Brushes), math.MaxUint16)
		}

		enc.seg.ParamStart = 1
		enc.seg.Params = make([]scene.ParamEntry, math.MaxUint16-1)
		if got := enc.AllocParam(scene.ParamEntry{}); got != math.MaxUint16 {
			t.Fatalf("last valid AllocParam = %d, want %d", got, math.MaxUint16)
		}
		if got := enc.AllocParam(scene.ParamEntry{}); got != 0 {
			t.Fatalf("overflow AllocParam = %d, want 0 sentinel", got)
		}
		if len(enc.seg.Params) != math.MaxUint16 {
			t.Fatalf("len(Params) = %d, want %d", len(enc.seg.Params), math.MaxUint16)
		}

		enc.seg.CustomBindStart = 1
		enc.seg.CustomBindings = make([]scene.CustomTexBinding, math.MaxUint16-1)
		if got := enc.AllocCustomBinding(scene.CustomTexBinding{}); got != math.MaxUint16 {
			t.Fatalf("last valid AllocCustomBinding = %d, want %d", got, math.MaxUint16)
		}
		if got := enc.AllocCustomBinding(scene.CustomTexBinding{}); got != 0 {
			t.Fatalf("overflow AllocCustomBinding = %d, want 0 sentinel", got)
		}
		if len(enc.seg.CustomBindings) != math.MaxUint16 {
			t.Fatalf("len(CustomBindings) = %d, want %d", len(enc.seg.CustomBindings), math.MaxUint16)
		}

		enc.seg.GlyphMetrics = make([]scene.GlyphMetric, math.MaxUint16-1)
		if got := enc.ResolveGlyphMetric(scene.GlyphMetric{W: 1}); got != math.MaxUint16-1 {
			t.Fatalf("last valid ResolveGlyphMetric = %d, want %d", got, math.MaxUint16-1)
		}
		if got := enc.ResolveGlyphMetric(scene.GlyphMetric{W: 2}); got != math.MaxUint16 {
			t.Fatalf("overflow ResolveGlyphMetric = %d, want %d", got, math.MaxUint16)
		}

		// Transforms: len == 65535 -> push reaches index 65535 (len 65536).
		// Next push must NOT wrap to 0 and must keep PopTransform balanced.
		txn.Transforms = make([]scene.TransformGPU, math.MaxUint16)
		txn.TransformNodes = make([]TransformNode, math.MaxUint16)
		lastXF := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 10, 20}, false)
		if lastXF != math.MaxUint16 {
			t.Fatalf("last valid PushTransform2D = %d, want %d", lastXF, math.MaxUint16)
		}
		overXF := enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 30, 40}, false)
		if overXF == 0 || overXF != math.MaxUint16 {
			t.Fatalf("overflow PushTransform2D = %d, want clamped parent %d (never 0)", overXF, math.MaxUint16)
		}
		if len(txn.Transforms) != math.MaxUint16+1 {
			t.Fatalf("len(Transforms) = %d, want %d", len(txn.Transforms), math.MaxUint16+1)
		}
		enc.PopTransform()
		if enc.CurrentTransform() != math.MaxUint16 {
			t.Fatalf("after popping overflow transform, curTransform = %d, want %d", enc.CurrentTransform(), math.MaxUint16)
		}
		enc.PopTransform()
		if enc.CurrentTransform() != 0 {
			t.Fatalf("after popping both transforms, curTransform = %d, want 0", enc.CurrentTransform())
		}
	})

	t.Run("materialize_full_transforms_and_cross_segment_rebase", func(t *testing.T) {
		var st SceneStore
		var txnBuf SceneTxn
		var work scene.GPUScene
		var meta SceneMeta
		var dirty DirtyGrid
		dirty.Resize(800, 600)

		txn := st.BeginTxn(&txnBuf)
		txn.Gen = 1
		txn.LayoutWidth, txn.LayoutHeight, txn.Scale = 800, 600, 1
		enc := NewEncoder()
		enc.BeginScene(txn, true)
		txn.Transforms = make([]scene.TransformGPU, math.MaxUint16+1) // len = 65536!
		txn.TransformNodes = make([]TransformNode, math.MaxUint16+1)
		idXF := scene.TransformGPUFrom2D(scene.IdentityTransform(), 1, false)
		txn.Transforms[0] = idXF
		txn.Transforms[math.MaxUint16] = scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 42, 0}, 1, false)
		enc.curTransform = math.MaxUint16
		enc.ResetOpenSegmentBase()

		// Segment 1 fills Params, Brushes, CustomBindings up to 65535.
		enc.seg.ParamStart = 1
		enc.seg.Params = make([]scene.ParamEntry, math.MaxUint16)
		enc.seg.BrushStart = 1
		enc.seg.Brushes = make([]scene.BrushGPU, math.MaxUint16)
		enc.seg.CustomBindStart = 1
		enc.seg.CustomBindings = make([]scene.CustomTexBinding, math.MaxUint16)
		enc.FillRect(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, [4]float32{}, [4]float32{1, 1, 1, 1}, 1, scene.KindRect, 0)
		enc.CommitSegment(1, 0, 0, false, false, nil)

		// Segment 2 adds one more Param, Brush, and CustomBinding — rebasing past 65535 must clamp to 0 sentinel.
		p2 := enc.AllocParam(scene.ParamEntry{Color: [4]float32{0, 1, 0, 1}})
		b2 := enc.AppendBrush(scene.BrushGPU{})
		c2 := enc.AllocCustomBinding(scene.CustomTexBinding{Tex: [gpu.MaxCustomTextures]uint16{7}})
		enc.FillRect(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, [4]float32{}, [4]float32{1, 1, 1, 1}, p2, scene.KindRect, 0)
		enc.FillRect(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, [4]float32{}, [4]float32{1, 1, 1, 1}, b2, scene.KindGradient, 0)
		enc.EmitItem(scene.KindCustom, 0, 0, scene.PackXFFlags(math.MaxUint16, 0), [4]float32{0, 0, 10, 10}, [4]float32{1, 1, 1, 1}, [4]float32{}, 0, [4]float32{0, 0, 10, 10}, scene.PackCustomRef(3, c2))
		enc.CommitSegment(2, 0, 0, false, false, nil)
		enc.EndScene()

		txn.Order = []OrderEntry{
			{ID: 1, BaseXF: math.MaxUint16, BaseClip: scene.ClipNone},
			{ID: 2, BaseXF: math.MaxUint16, BaseClip: scene.ClipNone},
		}
		st.ApplyTxn(txn, &work, &meta, nil, nil, &dirty, false)

		if len(work.Items) != 4 {
			t.Fatalf("len(work.Items) = %d, want 4", len(work.Items))
		}
		// Verify globalBaseXF=65535 was NOT wiped to 0 when len(work.Transforms)==65536!
		xf0, _ := scene.UnpackXFFlags(work.Items[0].XFFlags)
		if xf0 != math.MaxUint16 {
			t.Fatalf("item[0] XF = %d, want %d (len(Transforms)=%d)", xf0, math.MaxUint16, len(work.Transforms))
		}
		// Segment 2's rebased Param, Brush, and CustomBinding must be 0 sentinel (not wrapped to 1).
		_, pidRect, _ := scene.UnpackItemKind(work.Items[1].Kind)
		if pidRect != 0 {
			t.Fatalf("overflow rebased rect ParamID = %d, want 0 sentinel", pidRect)
		}
		_, pidGrad, _ := scene.UnpackItemKind(work.Items[2].Kind)
		if pidGrad != 0 {
			t.Fatalf("overflow rebased gradient BrushID = %d, want 0 sentinel", pidGrad)
		}
		matID, bindID := scene.UnpackCustomRef(work.Bounds[3].PSOBucket)
		if matID != 3 || bindID != 0 {
			t.Fatalf("overflow rebased custom ref = (mat=%d, bind=%d), want (3, 0)", matID, bindID)
		}
	})
}

type mockIdleTimerSurface struct {
	driver.Surface
	mu           sync.Mutex
	scheduled    int
	canceled     int
	lastDelay    time.Duration
	pendingFn    func()
	hostTiers    []driver.ResidencyTier
}

func (m *mockIdleTimerSurface) ScheduleIdleTimer(delay time.Duration, fn func()) {
	m.mu.Lock()
	m.scheduled++
	m.lastDelay = delay
	m.pendingFn = fn
	m.mu.Unlock()
}

func (m *mockIdleTimerSurface) CancelIdleTimer() {
	m.mu.Lock()
	m.canceled++
	m.pendingFn = nil
	m.mu.Unlock()
}

func (m *mockIdleTimerSurface) SetResidency(tier driver.ResidencyTier) {
	m.mu.Lock()
	m.hostTiers = append(m.hostTiers, tier)
	m.mu.Unlock()
}

func TestSurfaceResidencyUsesIdleTimerHost(t *testing.T) {
	rec := &residencyRecorder{ch: make(chan gpu.ResidencyTier, 8)}
	host := &mockIdleTimerSurface{}
	s := NewSurface(rec, 400, 300, 1)
	s.AttachConn(&content.Conn{Surface: host})
	s.SetResidencyConfig(pacing.ResidencyConfig{
		HiddenDelay: 30 * time.Millisecond,
		Tier1ADelay: 40 * time.Millisecond,
		Tier1BDelay: 80 * time.Millisecond,
	})

	s.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceHidden}, 0)

	s.residencyMu.Lock()
	goTimer := s.residencyTimer
	s.residencyMu.Unlock()
	if goTimer != nil {
		t.Fatal("expected IdleTimerHost to avoid arming Go time.AfterFunc")
	}
	host.mu.Lock()
	sched1, fn := host.scheduled, host.pendingFn
	host.mu.Unlock()
	if sched1 != 1 || fn == nil {
		t.Fatalf("expected 1 host idle timer schedule, got scheduled=%d fn=%v", sched1, fn != nil)
	}

	time.Sleep(35 * time.Millisecond)
	fn()
	waitForResidencyTier(t, rec.ch, gpu.ResidencyHidden, 200*time.Millisecond)

	host.mu.Lock()
	gotTiers := append([]driver.ResidencyTier(nil), host.hostTiers...)
	host.mu.Unlock()
	if len(gotTiers) == 0 || gotTiers[len(gotTiers)-1] != driver.ResidencyHidden {
		t.Fatalf("expected RenderHost.SetResidency(Hidden), got %v", gotTiers)
	}

	s.HandleEvent(input.SurfaceEvent{Kind: input.SurfaceShown}, 50*time.Millisecond)
	s.Destroy()
	host.mu.Lock()
	canceled := host.canceled
	host.mu.Unlock()
	if canceled == 0 {
		t.Fatal("expected Destroy to call CancelIdleTimer on IdleTimerHost")
	}
}
