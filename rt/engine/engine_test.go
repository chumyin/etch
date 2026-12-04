package engine_test

import (
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/transfer"
)

func TestSurfaceScopedDirtyAndPacingLifecycle(t *testing.T) {
	rec := probe.NewRecorder(true)
	var builds, commits, readyCount int
	var p colorPair = colorPair{
		a: [4]float32{0.8, 0.2, 0.2, 1},
		b: [4]float32{0.2, 0.7, 0.9, 1},
	}

	var boxChunk scene.ChunkID
	var colParam scene.ParamID
	useSecond := false

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:     64,
		Height:    64,
		RefreshHz: 120,
		Probe:     rec,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				builds++
				sc := s.Scene()
				colParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: p.a})
				boxChunk = sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 8, 8, 48, 48, [4]float32{6, 6, 6, 6}, 0, colParam, 0),
				})
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				commits++
				if dirty&content.DirtyParam != 0 && colParam != 0 {
					c := p.a
					if useSecond {
						c = p.b
					}
					s.Scene().Params().Set(colParam, scene.ParamEntry{Color: c})
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()
	h.SetReady(func() { readyCount++ })

	// Cold start build + frame 1 -> FrameImmediate.
	h.Advance(50 * time.Millisecond)
	h.Surface.MarkDirty(content.DirtyTree)
	if got := h.LastUrgency(); got != platform.FrameImmediate {
		t.Fatalf("cold wake urgency = %v, want FrameImmediate", got)
	}
	if !h.StepFrame(0) {
		t.Fatal("first frame did not execute")
	}
	if builds != 1 || commits != 1 || readyCount != 1 || boxChunk == 0 {
		t.Fatalf("unexpected frame 1 counts: builds=%d commits=%d ready=%d", builds, commits, readyCount)
	}

	// Parameter-only change on continuous frame 2 -> FramePaced, skips OnBuild.
	useSecond = true
	h.Surface.MarkDirty(content.DirtyParam)
	if got := h.LastUrgency(); got != platform.FramePaced {
		t.Fatalf("continuous frame #2 urgency = %v, want FramePaced", got)
	}
	if !h.StepFrame(time.Second / 120) {
		t.Fatal("param frame did not execute")
	}
	if builds != 1 || commits != 2 || readyCount != 1 {
		t.Fatalf("DirtyParam should skip OnBuild and not re-fire Ready: builds=%d commits=%d ready=%d", builds, commits, readyCount)
	}

	// Incremental-vs-full Audit Parity check.
	h.AssertAuditParity(t, func(sc *scene.Scene) {
		pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: p.b})
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.RectPrimitive(0, 8, 8, 48, 48, [4]float32{6, 6, 6, 6}, 0, pid, 0),
		})
	}, 1)

	sum := rec.Summary()
	if sum.TotalFrames != 2 || sum.RootRebuilds != 1 {
		t.Fatalf("unexpected probe summary: %+v", sum)
	}
}

type colorPair struct {
	a, b [4]float32
}

func TestSurfaceResidencyAndRuntimeMemoryWarningFanout(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{
		Backend: "software",
	})
	defer rt.Close()

	h1, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 48, Height: 48, Runtime: rt})
	if err != nil {
		t.Fatalf("h1: %v", err)
	}
	defer h1.Close()

	h2, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 48, Height: 48, Runtime: rt})
	if err != nil {
		t.Fatalf("h2: %v", err)
	}
	defer h2.Close()

	if got := rt.Surfaces(); got != 2 {
		t.Fatalf("Surfaces() = %d, want 2", got)
	}

	h1.Surface.MarkDirty(content.DirtyTree)
	h1.StepFrame(0)
	h2.Surface.MarkDirty(content.DirtyTree)
	h2.StepFrame(0)

	// Advance past Tier1A (2.5s) and Tier1B (20s).
	h1.Advance(3 * time.Second)
	if got := h1.Surface.Residency().Tier(); got != platform.ResidencyTier1A {
		t.Fatalf("at 3s tier = %v, want Tier1A", got)
	}
	h1.Advance(20 * time.Second)
	if got := h1.Surface.Residency().Tier(); got != platform.ResidencyTier1B {
		t.Fatalf("at 23s tier = %v, want Tier1B", got)
	}

	// Hidden event + grace period -> ResidencyHidden.
	h1.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceHidden})
	h1.Advance(600 * time.Millisecond)
	if got := h1.Surface.Residency().Tier(); got != platform.ResidencyHidden {
		t.Fatalf("hidden tier = %v, want ResidencyHidden", got)
	}

	// Runtime.MemoryWarning fans out to every live Surface.
	rt.MemoryWarning()
	if got := h1.Surface.Residency().Tier(); got != platform.ResidencyLowMemory {
		t.Fatalf("h1 tier after MemoryWarning = %v, want LowMemory", got)
	}
	if got := h2.Surface.Residency().Tier(); got != platform.ResidencyLowMemory {
		t.Fatalf("h2 tier after MemoryWarning = %v, want LowMemory", got)
	}
}

type failingOnceRenderer struct {
	gpu.Renderer
	failRender atomic.Bool
}

func (f *failingOnceRenderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	if f.failRender.Swap(false) {
		return gpu.FrameStats{}, gpu.ErrDeviceLost
	}
	return f.Renderer.Render(plan, res)
}

func TestSurfaceDeviceLostAutoRecovery(t *testing.T) {
	baseR := software.NewRenderer(48, 48, 1)
	wrapped := &failingOnceRenderer{Renderer: baseR}
	wrapped.failRender.Store(true)

	var recoveries atomic.Int32
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    48,
		Height:   48,
		Renderer: wrapped,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				s.Scene().AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 4, 4, 24, 24, [4]float32{}, 0, scene.PackRGBA8(120, 200, 90, 255)),
				})
			},
		},
		Factory: func(w, hPx int, sc float32) (gpu.Renderer, error) {
			recoveries.Add(1)
			return software.NewRenderer(w, hPx, sc), nil
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	if !h.StepFrame(0) {
		t.Fatal("StepFrame did not run")
	}
	if recoveries.Load() != 1 {
		t.Fatalf("recoveries = %d, want 1", recoveries.Load())
	}
	h.AssertAuditParity(t, func(sc *scene.Scene) {
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 4, 4, 24, 24, [4]float32{}, 0, scene.PackRGBA8(120, 200, 90, 255)),
		})
	}, 0)
}

func TestSurfaceMetalAndVulkanAuditParity(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin Metal + Vulkan harness test requires darwin")
	}
	for _, bk := range []string{"metal", "vulkan"} {
		t.Run(bk, func(t *testing.T) {
			var param scene.ParamID
			step := 0
			h, err := enginetest.NewHarness(enginetest.HarnessOptions{
				Width:   64,
				Height:  64,
				Backend: bk,
				Callbacks: engine.Callbacks{
					OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
						sc := s.Scene()
						param, _ = sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.9, 0.1, 0.1, 1}})
						sc.AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(20, 24, 30, 255)),
							scene.RectPrimitive(0, 10, 10, 44, 44, [4]float32{8, 8, 8, 8}, 0, param, 0),
						})
					},
					OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
						if dirty&content.DirtyParam != 0 && step > 0 {
							s.Scene().Params().Set(param, scene.ParamEntry{Color: [4]float32{0.1, 0.8, 0.35, 1}})
						}
					},
				},
			})
			if err != nil {
				t.Fatalf("NewHarness(%q): %v", bk, err)
			}
			defer h.Close()

			h.Surface.MarkDirty(content.DirtyTree)
			h.StepFrame(0)

			step = 1
			h.Surface.MarkDirty(content.DirtyParam)
			h.StepFrame(16 * time.Millisecond)

			h.AssertAuditParity(t, func(sc *scene.Scene) {
				pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.8, 0.35, 1}})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(20, 24, 30, 255)),
					scene.RectPrimitive(0, 10, 10, 44, 44, [4]float32{8, 8, 8, 8}, 0, pid, 0),
				})
			}, 1)
		})
	}
}

func benchmarkSurfaceParamFrame(b *testing.B, rec *probe.Recorder) {
	b.Helper()
	var param scene.ParamID
	toggle := false
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    128,
		Height:   128,
		Probe:    rec,
		Backend:  "software",
		Renderer: software.NewRenderer(128, 128, 1),
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				param, _ = sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.4, 0.8, 1}})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 16, 16, 48, 48, [4]float32{6, 6, 6, 6}, 0, param, 0),
				})
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyParam != 0 {
					toggle = !toggle
					if toggle {
						s.Scene().Params().Set(param, scene.ParamEntry{Color: [4]float32{0.8, 0.3, 0.2, 1}})
					} else {
						s.Scene().Params().Set(param, scene.ParamEntry{Color: [4]float32{0.2, 0.4, 0.8, 1}})
					}
				}
			},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	b.ReportAllocs()
	for b.Loop() {
		h.Surface.MarkDirty(content.DirtyParam)
		h.StepFrame(8 * time.Millisecond)
	}
}

func BenchmarkSurfaceParamFrame(b *testing.B) {
	benchmarkSurfaceParamFrame(b, probe.NewRecorder(false))
}

func BenchmarkSurfaceParamFrameMaskFrameOnly(b *testing.B) {
	benchmarkSurfaceParamFrame(b, probe.NewRecorderMask(probe.MaskFrame))
}

func BenchmarkSurfaceParamFrameProbeEnabled(b *testing.B) {
	benchmarkSurfaceParamFrame(b, probe.NewRecorder(true))
}

func BenchmarkSurfaceIdleNoop(b *testing.B) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   128,
		Height:  128,
		Backend: "software",
	})
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	b.ReportAllocs()
	for b.Loop() {
		h.StepFrame(8 * time.Millisecond)
	}
}

type skipOnceRenderer struct {
	gpu.Renderer
	skip atomic.Bool
}

func (s *skipOnceRenderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	if s.skip.Swap(false) {
		return gpu.FrameStats{}, gpu.ErrFrameSkipped
	}
	return s.Renderer.Render(plan, res)
}

type paddedReadbackRenderer struct {
	gpu.Renderer
	w, h, stride int
}

func (p *paddedReadbackRenderer) Readback(dst []byte) (int, int, int, bool) {
	need := p.stride * p.h
	if len(dst) < need {
		return p.stride, p.w, p.h, false
	}
	for y := range p.h {
		for x := range p.w {
			off := y*p.stride + x*4
			dst[off+0] = 10
			dst[off+1] = 20
			dst[off+2] = 30
			dst[off+3] = 255
		}
	}
	return p.stride, p.w, p.h, true
}

func TestSurfaceSkippedFramePreservesDirtyAndSurfaceRenew(t *testing.T) {
	base := software.NewRenderer(48, 48, 1)
	sk := &skipOnceRenderer{Renderer: base}
	sk.skip.Store(true)

	var builds, commits, renews atomic.Int32
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    48,
		Height:   48,
		Renderer: sk,
		Factory: func(w, hPx int, sc float32) (gpu.Renderer, error) {
			renews.Add(1)
			return software.NewRenderer(w, hPx, sc), nil
		},
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				builds.Add(1)
				s.Scene().AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 48, 48, [4]float32{}, 0, scene.PackRGBA8(40, 80, 120, 255)),
				})
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				commits.Add(1)
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0) // skipped: should preserve DirtyTree + request retry
	if builds.Load() != 1 || commits.Load() != 1 {
		t.Fatalf("skipped initial frame build=%d commit=%d", builds.Load(), commits.Load())
	}
	// Retry runs cleanly with restored DirtyTree.
	if !h.StepFrame(16 * time.Millisecond) {
		t.Fatal("skipped frame did not schedule retry frame")
	}
	if builds.Load() != 2 || commits.Load() != 2 {
		t.Fatalf("restored frame did not rebuild/recommit: build=%d commit=%d", builds.Load(), commits.Load())
	}

	// SurfaceRenew recreates renderer via factory.
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceRenew})
	if renews.Load() != 1 {
		t.Fatalf("renews = %d, want 1", renews.Load())
	}
}

func TestSurfaceConcurrentMarkDirtyAndPaddedCapture(t *testing.T) {
	// Test Capture stride handling + SnapshotPlan non-destruction.
	padded := &paddedReadbackRenderer{
		Renderer: software.NewRenderer(32, 32, 1),
		w:        32,
		h:        32,
		stride:   256, // > 32*4
	}
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    32,
		Height:   32,
		Renderer: padded,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				s.Scene().AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 32, 32, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	cw, ch, pix := h.Surface.Capture()
	if cw != 32 || ch != 32 || len(pix) != 32*32*4 || pix[0] != 10 || pix[1] != 20 || pix[2] != 30 {
		t.Fatalf("padded Capture failed: w=%d h=%d len=%d first=%v", cw, ch, len(pix), pix[:4])
	}

	// Concurrent off-thread MarkDirty under -race + Runtime.Close detach test.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			h.Surface.MarkDirty(content.DirtyParam)
		}
	}()
	for range 20 {
		h.StepFrame(time.Millisecond)
	}
	<-done
}

func TestSurfaceResidencyTimerZeroAllocAndDetach(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	var param scene.ParamID
	surf := engine.NewSurface(engine.SurfaceOptions{
		Runtime:          rt,
		Renderer:         software.NewRenderer(64, 64, 1),
		NoResidencyTimer: false, // real reusable time.Timer active
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				param, _ = s.Scene().Params().Alloc(scene.ParamEntry{Color: [4]float32{0.5, 0.5, 0.5, 1}})
				s.Scene().AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 4, 4, 32, 32, [4]float32{}, 0, param, 0),
				})
			},
		},
	})
	conn := &content.Conn{
		Env:        content.Env{Scale: 1, Active: true, Focused: true, RefreshPeriod: time.Second / 60},
		Post:       func(fn func()) { fn() },
		Invalidate: func() { surf.MarkDirty(content.DirtyTree) },
	}
	surf.AttachContent(conn)
	surf.MarkDirty(content.DirtyTree)
	conn.Event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Timestamp: 10 * time.Millisecond})

	// Driving steady frames with real residency timer active must remain 0 allocs/op.
	allocs := testing.AllocsPerRun(50, func() {
		surf.MarkDirty(content.DirtyParam)
		conn.Event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Timestamp: 26 * time.Millisecond})
	})
	if allocs > 0 {
		t.Fatalf("steady frame with active residency timer allocated %v allocs/op, want 0", allocs)
	}
	surf.Detach()
	if rt.Surfaces() != 0 {
		t.Fatalf("Surfaces() after Detach = %d, want 0", rt.Surfaces())
	}
}

func TestSurfaceResidencyTimerStaleFireRace(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	var postCalls atomic.Int32
	var nowNS atomic.Int64
	nowNS.Store(int64(time.Second))

	surf := engine.NewSurface(engine.SurfaceOptions{
		Runtime:  rt,
		Renderer: software.NewRenderer(32, 32, 1),
		Now:      func() time.Duration { return time.Duration(nowNS.Load()) },
	})
	defer surf.Detach()

	surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  32,
		InitialHeight: 32,
		InitialScale:  1,
		Post: func(fn func()) {
			postCalls.Add(1)
			fn()
		},
	})

	// Schedule a timer at gen0, then simulate an already-fired callback from gen0
	// arriving after scheduleResidencyTimer cancelled or superseded it.
	engine.SurfaceScheduleResidencyTimerForTest(surf, 5*time.Second)
	staleGen, _ := engine.SurfaceResidencyTimerStateForTest(surf)

	// Supersede by cancelling (nextCheck <= 0) when timer is already stopped/cancelled,
	// or bumping generation as happens when Stop() returns false.
	curGen := engine.SurfaceBumpResidencyTimerGenForTest(surf)

	// Stale callback must not clear timerActive or post EvalResidency.
	engine.SurfaceOnResidencyTimerForTest(surf, staleGen)
	if postCalls.Load() != 0 {
		t.Fatalf("stale timer generation posted %d times, want 0", postCalls.Load())
	}
	_, active := engine.SurfaceResidencyTimerStateForTest(surf)
	if !active {
		t.Fatal("stale timer callback cleared timerActive for newer generation")
	}

	// Current generation callback fires cleanly and posts EvalResidency.
	engine.SurfaceOnResidencyTimerForTest(surf, curGen)
	if postCalls.Load() != 1 {
		t.Fatalf("current timer generation posted %d times, want 1", postCalls.Load())
	}

	// Exercise real concurrent timer expiry + rescheduling + cancellation under -race.
	for i := range 20 {
		nowNS.Add(int64(200 * time.Millisecond))
		engine.SurfaceScheduleResidencyTimerForTest(surf, time.Millisecond)
		if i%2 == 0 {
			nowNS.Add(int64(200 * time.Millisecond))
			engine.SurfaceScheduleResidencyTimerForTest(surf, 500*time.Millisecond)
		} else {
			engine.SurfaceScheduleResidencyTimerForTest(surf, 0)
		}
	}
}

func TestSurfaceAttachClosedRuntimeCleansConnAndDetachIsIdempotent(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	rt.Close()

	var detachCalls int
	surf := engine.NewSurface(engine.SurfaceOptions{
		Runtime:          rt,
		NoResidencyTimer: true,
		Callbacks: engine.Callbacks{
			OnFit:    func(*engine.Surface) bool { return true },
			OnDetach: func(*engine.Surface) { detachCalls++ },
		},
	})
	conn := &content.Conn{Env: content.Env{Scale: 1}}
	surf.AttachContent(conn)

	if conn.Changed != nil || conn.Event != nil || conn.EnvChanged != nil || conn.Capture != nil || conn.Detach != nil || conn.Fit != nil {
		t.Fatal("AttachContent against closed Runtime left dangling conn callbacks")
	}
	if engine.SurfaceHasConnForTest(surf) {
		t.Fatal("AttachContent against closed Runtime left conn attached")
	}
	if detachCalls != 1 {
		t.Fatalf("expected OnDetach once on failed AttachContent, got %d", detachCalls)
	}
	surf.Detach()
	if detachCalls != 1 {
		t.Fatalf("expected Detach to be idempotent, got %d calls", detachCalls)
	}

	// Nil Surface guards must be safe across lifecycle/frame/residency entrypoints.
	var nilSurf *engine.Surface
	nilSurf.AttachContent(&content.Conn{})
	nilSurf.AttachTarget(engine.SurfaceTarget{})
	nilSurf.DispatchEvent(geom.SurfaceEvent{Kind: geom.PointerMove})
	nilSurf.StepFrame(geom.SurfaceEvent{})
	nilSurf.SetEnv(geom.Env{}, 0)
	nilSurf.RequestFrame(probe.WakeExplicit)
	nilSurf.EvalResidency()
	nilSurf.MemoryWarning()
	nilSurf.ClearMemoryWarning()
	if w, h, px := nilSurf.Capture(); w != 0 || h != 0 || px != nil {
		t.Fatalf("nil Surface.Capture() = (%d,%d,%v), want (0,0,nil)", w, h, px)
	}
	nilSurf.Detach()

	// Detaching inside SyncCompositor must abort renderFrame before OnReady / OnAccess.
	rt2 := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt2.Close()
	var readyCalled, accessCalled bool
	var s2 *engine.Surface
	s2 = engine.NewSurface(engine.SurfaceOptions{
		Runtime:          rt2,
		Renderer:         software.NewRenderer(32, 32, 1),
		NoResidencyTimer: true,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty geom.DirtyScope) {
				lid, _ := s.Scene().Layers().Alloc(scene.LayerDesc{
					Parent:  0,
					Flags:   scene.LayerVisible | scene.LayerPromoted,
					Opacity: 1,
				})
				s.Scene().AllocChunk(lid, 0, []scene.Primitive{
					scene.InlineRectPrimitive(lid, 0, 0, 16, 16, [4]float32{}, 0, scene.PackRGBA8(255, 0, 0, 255)),
				})
			},
			OnAccess: func(*engine.Surface) { accessCalled = true },
		},
	})
	s2.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  32,
		InitialHeight: 32,
		InitialScale:  1,
		InitialEnv:    geom.Env{Scale: 1, AccessibilityOn: true},
		OnReady:       func() { readyCalled = true },
		SyncCompositor: func([]geom.CompositorLayer) bool {
			s2.Detach()
			return true
		},
	})
	s2.MarkDirty(geom.DirtyTree | geom.DirtyAccess)
	s2.StepFrame(geom.SurfaceEvent{Timestamp: 16 * time.Millisecond})
	if readyCalled || accessCalled {
		t.Fatalf("expected OnReady/OnAccess skipped after Detach in SyncCompositor (ready=%v access=%v)", readyCalled, accessCalled)
	}
}

func TestSurfaceMotionAndBindingOklabAuditParity(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin Metal audit parity test requires darwin")
	}
	var layer scene.LayerID
	var param scene.ParamID
	var tokA, tokB binding.TokenID
	var look binding.LookID
	var spr motion.TrackID

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   96,
		Height:  96,
		Backend: "metal",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				tbl := s.Bindings()
				mot := s.Motion()
				tokA = tbl.AddColorToken(binding.PremulRGBA(0.8, 0.2, 0.2, 1))
				tokB = tbl.AddColorToken(binding.PremulRGBA(0.2, 0.65, 0.9, 1))
				look = tbl.AddLook(binding.DefaultLookSpec)
				param, _ = sc.Params().Alloc(scene.ParamEntry{})
				tbl.AddColorBinding(binding.ColorBindingSpec{
					Target: param,
					Base:   tokA,
					Hover:  tokB,
					Look:   look,
					Mix:    binding.MixOklab,
				})
				layer, _ = sc.Layers().Alloc(scene.LayerDesc{
					Parent:    0,
					Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
					Opacity:   1,
					Transform: scene.IdentityTransform(),
				})
				spr = mot.AddSpring(motion.SpringSnappy, 0, 24, nil)
				tbl.AddLayerBinding(binding.LayerBindingSpec{
					Target:      layer,
					BaseX:       12,
					BaseY:       16,
					BaseOpacity: 1,
					TranslateX:  spr,
					Look:        look,
					PressScale:  0.95,
				})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 96, 96, [4]float32{}, 0, scene.PackRGBA8(16, 20, 26, 255)),
				})
				sc.AllocChunk(layer, 0, []scene.Primitive{
					scene.RectPrimitive(layer, 0, 0, 32, 32, [4]float32{6, 6, 6, 6}, 0, param, 0),
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	h.Surface.Bindings().SetLookFlag(h.Surface.Motion(), look, binding.LookHovered, true)
	h.Surface.MarkDirty(content.DirtyMotion)

	// Step motion & bindings to completion -> settles cleanly with 0 pending frames.
	for range 120 {
		if !h.StepFrame(8 * time.Millisecond) {
			break
		}
	}
	if h.Surface.Motion().ActiveCount() != 0 {
		t.Fatalf("expected all motion tracks to settle, active=%d", h.Surface.Motion().ActiveCount())
	}

	h.AssertAuditParity(t, func(sc *scene.Scene) {
		p, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.65, 0.9, 1)})
		l, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
			Opacity:   1,
			Transform: scene.TranslateTransform(36, 16), // BaseX(12)+spr(24), BaseY(16)
		})
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 96, 96, [4]float32{}, 0, scene.PackRGBA8(16, 20, 26, 255)),
		})
		sc.AllocChunk(l, 0, []scene.Primitive{
			scene.RectPrimitive(l, 0, 0, 32, 32, [4]float32{6, 6, 6, 6}, 0, p, 0),
		})
	}, 1)

	// Marking dirty inside OnAnimate / OnSettle drains into the same frame without
	// scheduling a spurious extra frame once nothing remains active.
	markCount := 0
	h2, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    64,
		Height:   64,
		Backend:  "software",
		Renderer: software.NewRenderer(64, 64, 1),
		Callbacks: engine.Callbacks{
			OnAnimate: func(s *engine.Surface, _ time.Duration) bool {
				markCount++
				if markCount == 1 {
					s.MarkDirty(content.DirtyPaint)
				}
				return false
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h2.Close()
	h2.Surface.MarkDirty(content.DirtyTree)
	if !h2.StepFrame(8 * time.Millisecond) {
		t.Fatal("expected initial frame to fire")
	}
	if h2.StepFrame(8 * time.Millisecond) {
		t.Fatal("expected MarkDirty inside OnAnimate during frame to drain without scheduling an extra frame")
	}
}

func BenchmarkSurface100SpringsFrame(b *testing.B) {
	var tracks [100]motion.TrackID
	var looks [100]binding.LookID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    256,
		Height:   256,
		Backend:  "software",
		Renderer: software.NewRenderer(256, 256, 1),
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				tbl := s.Bindings()
				mot := s.Motion()
				tokA := tbl.AddColorToken(binding.PremulRGBA(0.2, 0.3, 0.4, 1))
				tokB := tbl.AddColorToken(binding.PremulRGBA(0.4, 0.7, 0.95, 1))
				for i := range 100 {
					looks[i] = tbl.AddLook(binding.DefaultLookSpec)
					pid, _ := sc.Params().Alloc(scene.ParamEntry{})
					tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tokA, Hover: tokB, Look: looks[i], Mix: binding.MixOklab})
					lid, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
					tracks[i] = mot.AddSpring(motion.SpringSnappy, 0, 40, nil)
					tbl.AddLayerBinding(binding.LayerBindingSpec{
						Target:      lid,
						BaseX:       float32((i % 10) * 20),
						BaseY:       float32((i / 10) * 20),
						BaseOpacity: 1,
						TranslateX:  tracks[i],
						Look:        looks[i],
					})
					sc.AllocChunk(lid, 0, []scene.Primitive{
						scene.RectPrimitive(lid, 0, 0, 16, 16, [4]float32{2, 2, 2, 2}, 0, pid, 0),
					})
					tbl.SetLookFlag(mot, looks[i], binding.LookHovered, true)
				}
			},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)

	b.ReportAllocs()
	for b.Loop() {
		if !h.StepFrame(8 * time.Millisecond) {
			mot := h.Surface.Motion()
			tbl := h.Surface.Bindings()
			for i := range 100 {
				mot.SetSpringValue(tracks[i], 0)
				mot.SetSpringTarget(tracks[i], 40, nil, nil)
				tbl.SetLookFlag(mot, looks[i], binding.LookHovered, false)
				tbl.SetLookFlag(mot, looks[i], binding.LookHovered, true)
			}
			h.Surface.MarkDirty(content.DirtyMotion)
		}
	}
}

func TestProbeMemoryAndPhaseSplitTelemetry(t *testing.T) {
	recOff := probe.NewRecorder(false)
	hOff, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:   64,
		Height:  64,
		Probe:   recOff,
		Backend: "software",
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				s.NoteScopeRebuilt(1, probe.ReasonRootFallback)
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness(off): %v", err)
	}
	hOff.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 12, Y: 12})
	hOff.Surface.MarkDirty(content.DirtyTree)
	hOff.StepFrame(0)
	hOff.Close()
	if recOff.Frames() != 0 || recOff.Summary().TotalFrames != 0 || len(recOff.RecentAttributions(nil)) != 0 {
		t.Fatalf("disabled probe recorded unexpected telemetry: frames=%d attrs=%d", recOff.Frames(), len(recOff.RecentAttributions(nil)))
	}

	rec := probe.NewRecorder(true)
	var builds, layouts, commits int
	var tok binding.TokenID
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    128,
		Height:   128,
		Probe:    rec,
		Backend:  "software",
		Renderer: software.NewRenderer(128, 128, 1),
		Callbacks: engine.Callbacks{
			OnEvent: func(s *engine.Surface, ev platform.SurfaceEvent) platform.EventOutcome {
				if ev.Kind == platform.PointerMove {
					return platform.OutcomeHandled
				}
				return platform.OutcomeIgnored
			},
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				builds++
				sc := s.Scene()
				tbl := s.Bindings()
				if dirty&content.DirtyTree != 0 && tok == 0 {
					tok = tbl.AddColorToken(binding.PremulRGBA(0.2, 0.5, 0.9, 1))
					tbl.WatchToken(tok, 7)
					pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.5, 0.9, 1}})
					sc.AllocChunk(0, 0, []scene.Primitive{
						scene.RectPrimitive(0, 8, 8, 64, 64, [4]float32{4, 4, 4, 4}, 0, pid, 0),
					})
				}
				s.NoteScopeRebuilt(7, probe.ReasonDirtyScope)
			},
			OnLayout: func(s *engine.Surface, dirty content.DirtyScope) {
				layouts++
			},
			OnCommit: func(s *engine.Surface, dirty content.DirtyScope) {
				commits++
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness(on): %v", err)
	}
	defer h.Close()

	pix := make([]byte, 32*32*4)
	imgH, ok := h.Runtime.Images.AllocHandle(32, 32, 32*4, gpu.FormatRGBA8Premul, pix)
	if !ok || imgH.ID == 0 {
		t.Fatal("AllocHandle failed")
	}

	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 24, Y: 24})
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(8 * time.Millisecond)

	recs := rec.Recent(nil)
	if len(recs) == 0 {
		t.Fatal("expected recorded frame in enabled probe")
	}
	f := recs[len(recs)-1]
	if f.Frame == 0 || f.RebuiltScopes != 1 || builds != 1 || layouts != 1 || commits != 1 {
		t.Fatalf("frame=%d rebuiltScopes=%d builds=%d layouts=%d commits=%d",
			f.Frame, f.RebuiltScopes, builds, layouts, commits)
	}
	attrs := rec.RecentAttributions(nil)
	if len(attrs) != 1 || attrs[0].ScopeID != 7 || attrs[0].Reason != probe.ReasonDirtyScope {
		t.Fatalf("unexpected attributions: %+v", attrs)
	}
	wantMask := h.Runtime.AtlasPool.Mask.BackingBytes()
	wantShape := h.Runtime.AtlasPool.Shape.BackingBytes()
	wantColor := h.Runtime.AtlasPool.Color.BackingBytes()
	wantImg := h.Runtime.Images.UsedBytes()
	if f.AtlasMaskBytes != wantMask || f.AtlasShapeBytes != wantShape || f.AtlasColorBytes != wantColor || f.ImageCacheBytes != wantImg {
		t.Fatalf("memory stats mismatch: got (%d,%d,%d,%d) want (%d,%d,%d,%d)",
			f.AtlasMaskBytes, f.AtlasShapeBytes, f.AtlasColorBytes, f.ImageCacheBytes,
			wantMask, wantShape, wantColor, wantImg)
	}
	if wantMask == 0 || wantShape == 0 || wantColor != 0 || wantImg != 32*32*4 {
		t.Fatalf("expected mask/shape/img populated and lazy color=0, got mask=%d shape=%d color=%d img=%d",
			wantMask, wantShape, wantColor, wantImg)
	}

	// Verify DirtyLayout skips OnBuild when OnLayout is provided, updates memory after RemoveHandle,
	// and credits automatic ScopeSet drain count when NoteScopeRebuilt is omitted.
	var drainBuf []uint32
	rec2 := probe.NewRecorder(true)
	var builds2, layouts2 int
	h2, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    96,
		Height:   96,
		Probe:    rec2,
		Backend:  "software",
		Renderer: software.NewRenderer(96, 96, 1),
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				builds2++
				sc := s.Scene()
				pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.3, 0.7, 0.4, 1}})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 4, 4, 40, 40, [4]float32{}, 0, pid, 0),
				})
			},
			OnLayout: func(s *engine.Surface, dirty content.DirtyScope) {
				layouts2++
				drainBuf = s.Bindings().Scopes.Drain(drainBuf[:0])
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness(h2): %v", err)
	}
	defer h2.Close()

	h2.Surface.MarkDirty(content.DirtyTree)
	h2.StepFrame(0)
	rec2.Reset()

	h2.Surface.Bindings().Scopes.Mark(11)
	h2.Surface.Bindings().Scopes.Mark(22)
	h2.Surface.MarkDirty(content.DirtyLayout)
	h2.StepFrame(8 * time.Millisecond)

	recs2 := rec2.Recent(nil)
	if len(recs2) != 1 || builds2 != 1 || layouts2 != 2 || recs2[0].RebuiltScopes != 2 || recs2[0].Phases[probe.PhaseBuild] != 0 {
		t.Fatalf("layout-only probe mismatch: recs=%+v builds2=%d layouts2=%d", recs2, builds2, layouts2)
	}

	if _, ok := h.Runtime.AtlasPool.Color.Alloc(8, 8, 1); !ok {
		t.Fatal("Color.Alloc failed")
	}
	h.Runtime.Images.RemoveHandle(imgH)
	rec.Reset()
	h.Surface.MarkDirty(content.DirtyParam)
	h.StepFrame(16 * time.Millisecond)
	recsAfterImg := rec.Recent(nil)
	if len(recsAfterImg) != 1 || recsAfterImg[0].ImageCacheBytes != 0 || recsAfterImg[0].AtlasColorBytes == 0 {
		t.Fatalf("expected ImageCacheBytes=0 and AtlasColorBytes>0 after Color.Alloc+RemoveHandle, got %+v", recsAfterImg)
	}
}

func TestProbeIncrementAJankInputMemorySpansAndIsolation(t *testing.T) {
	rec := probe.NewRecorder(false)
	probe.SetGlobalMask(probe.MaskOff)
	var tok binding.TokenID
	var look binding.LookID
	var spanTag = probe.RegisterSpanTag("engine.test.custom")

	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    160,
		Height:   120,
		Probe:    rec,
		Backend:  "software",
		Renderer: software.NewRenderer(160, 120, 1),
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				tbl := s.Bindings()
				tok = tbl.AddColorToken(binding.PremulRGBA(0.2, 0.5, 0.9, 1))
				look = tbl.AddLook(binding.DefaultLookSpec)
				pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.5, 0.9, 1}})

				// Layer 1: Scissor clip; Layer 2: RoundedSDF clip + interactive hit region.
				lScissor, _ := sc.Layers().Alloc(scene.LayerDesc{
					Parent:     0,
					Flags:      scene.LayerVisible | scene.LayerClipRect,
					Opacity:    1,
					ClipBounds: platform.RectF{X: 0, Y: 0, W: 140, H: 100},
				})
				lRounded, _ := sc.Layers().Alloc(scene.LayerDesc{
					Parent:     lScissor,
					Flags:      scene.LayerVisible | scene.LayerClipRounded,
					Opacity:    1,
					ClipBounds: platform.RectF{X: 10, Y: 10, W: 80, H: 60},
					ClipRadii:  [4]float32{8, 8, 8, 8},
				})
				sc.AllocChunk(lScissor, 0, []scene.Primitive{
					scene.InlineRectPrimitive(lScissor, 0, 0, 140, 100, [4]float32{}, 0, scene.PackRGBA8(16, 20, 26, 255)),
				})
				sc.AllocChunk(lRounded, 1, []scene.Primitive{
					scene.RectPrimitive(lRounded, 10, 10, 80, 60, [4]float32{8, 8, 8, 8}, 0, pid, 0),
				})
				tbl.AddColorBinding(binding.ColorBindingSpec{Target: pid, Base: tok, Look: look, Mix: binding.MixOklab})

				s.Hit().Reset()
				s.Hit().Add(hit.Region{
					NodeID: 101,
					Layer:  lRounded,
					Look:   look,
					Bounds: platform.RectF{X: 10, Y: 10, W: 80, H: 60},
					Flags:  hit.FlagHoverable | hit.FlagPressable,
					ZOrder: 5,
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	// Step initial frame with Probe completely off: zero ring storage allocated.
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	if rec.HasStorage() {
		t.Fatal("disabled Probe allocated storage during frame")
	}

	// Enable full mask live + cold-resume after SurfaceResize must NOT pollute jankRing.
	rec.SetMask(probe.MaskAll)
	rec.SetJankBudget(1 * time.Nanosecond)
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceResize})
	h.StepFrame(8 * time.Millisecond)
	recs := rec.Recent(nil)
	if len(recs) == 0 || recs[len(recs)-1].Flags&probe.FrameFlagColdResume == 0 {
		t.Fatalf("expected FrameFlagColdResume after resize: %+v", recs)
	}
	if rec.JankCount() != 0 {
		t.Fatalf("resize cold-resume frame entered jankRing: count=%d", rec.JankCount())
	}

	// Steady frame exceeding tiny 1ns budget captures sticky jank, then survives >300 normal frames.
	h.Surface.MarkDirty(content.DirtyParam)
	h.StepFrame(16 * time.Millisecond)
	if rec.JankCount() != 1 {
		t.Fatalf("expected 1 sticky jank frame, got %d", rec.JankCount())
	}
	rec.SetJankBudget(time.Second)
	for i := range 300 {
		h.Surface.MarkDirty(content.DirtyParam)
		h.StepFrame(time.Duration(24+i*8) * time.Millisecond)
	}
	janks := rec.RecentJank(nil, 0)
	if len(janks) != 1 || janks[0].Flags&probe.FrameFlagJank == 0 {
		t.Fatalf("sticky jank outlier missing after 300 frames: %+v", janks)
	}

	// Verify GPU clip-tier counts and OverlayActive instance isolation.
	lastSteady := rec.Recent(nil)
	last := lastSteady[len(lastSteady)-1]
	if last.Flags&probe.FrameFlagColdResume != 0 || last.Flags&probe.FrameFlagOverlayActive != 0 {
		t.Fatalf("unexpected flags on steady frame: %v", last.Flags)
	}
	if last.ClipTiers[0] != 1 || last.ClipTiers[1] != 1 {
		t.Fatalf("expected [Scissor=1 RoundedSDF=1], got %+v", last.ClipTiers)
	}
	liveAppPrims := uint32(h.Surface.Scene().Slab().LivePrims())

	rec.SetOverlay(probe.OverlayAll)
	h.Surface.MarkDirty(content.DirtyParam)
	h.StepFrame(4000 * time.Millisecond)
	withOv := rec.Recent(nil)
	ovFrame := withOv[len(withOv)-1]
	if ovFrame.Flags&probe.FrameFlagOverlayActive == 0 {
		t.Fatal("expected FrameFlagOverlayActive when OverlayAll set")
	}
	if ovFrame.Instances > liveAppPrims {
		t.Fatalf("overlay leaked into Instances metric: got %d, liveAppPrims=%d", ovFrame.Instances, liveAppPrims)
	}
	rec.SetOverlay(probe.OverlayOff)

	// Verify MaskInput zero-alloc pointer/hit-test capture + Reset.
	allocs := testing.AllocsPerRun(50, func() {
		h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 30, Y: 30})
	})
	if allocs > 0 {
		t.Fatalf("MaskInput pointer dispatch allocated %v allocs/op, want 0", allocs)
	}
	inputs := rec.RecentInputs(nil, 0)
	if len(inputs) == 0 {
		t.Fatal("expected InputRecords in MaskInput ring")
	}
	inLast := inputs[len(inputs)-1]
	if inLast.Flags&probe.InputFlagHasHit == 0 || inLast.HitNodeID != 101 || inLast.ZOrder != 5 {
		t.Fatalf("unexpected hit input record: %+v", inLast)
	}

	// Verify MaskMemory cardinality & SnapshotMemory(true) Go heap stats.
	mems := rec.RecentMemory(nil, 0)
	if len(mems) == 0 {
		t.Fatal("expected MemSamples from MaskMemory")
	}
	mLast := mems[len(mems)-1]
	if mLast.LiveChunks != 2 || mLast.LivePrims != 2 || mLast.LiveLayers != 3 || mLast.LiveParams != 1 || mLast.LiveBindings != 1 || mLast.HitRegions != 1 {
		t.Fatalf("unexpected scene/binding/hit cardinality: %+v", mLast)
	}
	snap := h.Surface.SnapshotMemory(true)
	if !snap.HasGoMemStats || snap.HeapAlloc == 0 || snap.LiveChunks != 2 {
		t.Fatalf("unexpected SnapshotMemory(true): %+v", snap)
	}

	// Verify MaskSpans + Reset + Release.
	rec.RecordSpan(spanTag, ovFrame.Frame, 500*time.Microsecond)
	if st := rec.SpanStats(nil); len(st) != 1 || st[0].Tag != spanTag || st[0].MaxNS != 500*time.Microsecond {
		t.Fatalf("unexpected SpanStats: %+v", st)
	}
	rec.Release()
	if rec.HasStorage() || rec.Frames() != 0 {
		t.Fatalf("Release failed: hasStorage=%v frames=%d", rec.HasStorage(), rec.Frames())
	}
}

func TestProbeA2TimelineMemCadenceAndRuntimeSnapshot(t *testing.T) {
	rec := probe.NewRecorderMask(probe.MaskAll)
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:    96,
		Height:   96,
		Probe:    rec,
		Backend:  "software",
		Renderer: software.NewRenderer(96, 96, 1),
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree == 0 {
					return
				}
				sc := s.Scene()
				pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.3, 0.4, 0.8, 1}})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 8, 8, 40, 40, [4]float32{}, 0, pid, 0),
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	// Step 100 rapid 8ms frames (800ms < 1s) with unchanged metrics: memRing must record ~1 sample, not 100.
	for range 100 {
		h.Surface.MarkDirty(content.DirtyParam)
		h.StepFrame(8 * time.Millisecond)
	}
	if mems := rec.RecentMemory(nil, 0); len(mems) != 1 {
		t.Fatalf("expected 1 MemSample over 800ms unchanged window, got %d", len(mems))
	}

	// Step past 1s boundary -> records 2nd periodic sample + 2nd timeline bucket.
	h.Surface.MarkDirty(content.DirtyParam)
	h.StepFrame(500 * time.Millisecond)
	if mems := rec.RecentMemory(nil, 0); len(mems) != 2 {
		t.Fatalf("expected 2 MemSamples after >=1s boundary, got %d", len(mems))
	}
	if buckets := rec.RecentBuckets(nil, -1); len(buckets) < 2 {
		t.Fatalf("expected >=2 1s timeline buckets, got %d: %+v", len(buckets), buckets)
	}

	// Concurrent Runtime.SnapshotMemory must be race-safe alongside active frame stepping.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			snap := h.Runtime.SnapshotMemory(true)
			if !snap.HasGoMemStats || snap.HeapAlloc == 0 {
				t.Errorf("invalid SnapshotMemory: %+v", snap)
			}
		}
	}()
	for range 20 {
		h.Surface.MarkDirty(content.DirtyParam)
		h.StepFrame(8 * time.Millisecond)
	}
	<-done
}

func TestSurfaceDirtyMaskSingleSourceAndColdResumeDedup(t *testing.T) {
	var syncCalls int
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  200,
		Height: 160,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				sc := s.Scene()
				promo, _ := sc.Layers().Alloc(scene.LayerDesc{
					Parent:             0,
					Flags:              scene.LayerVisible | scene.LayerPromoted,
					Opacity:            1,
					Transform:          scene.IdentityTransform(),
					CompositorKind:     platform.CompositorVibrancy,
					CompositorMaterial: 1,
					CompositorBounds:   platform.RectF{X: 10, Y: 10, W: 80, H: 60},
				})
				sc.AllocChunk(promo, 0, []scene.Primitive{
					scene.InlineRectPrimitive(promo, 10, 10, 80, 60, [4]float32{}, 0, scene.PackRGBA8(40, 80, 120, 255)),
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.SetSyncCompositor(func(layers []platform.CompositorLayer) bool {
		syncCalls += len(layers)
		return false
	})
	h.Runtime.Probe.SetMask(probe.MaskFrame)

	// Narrow DirtyParam via Conn.Changed must NOT escalate to DirtyTree.
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(0)
	if syncCalls == 0 {
		t.Fatal("expected SyncCompositor to receive promoted layer")
	}

	h.MarkConnDirty(content.DirtyParam)
	h.NotifyConnChanged()
	if got := h.ConnDirty(); got != content.DirtyParam {
		t.Fatalf("expected single dirty mask DirtyParam, got %v", got)
	}
	h.StepFrame(8 * time.Millisecond)
	recs := h.Runtime.Probe.Recent(nil)
	if last := recs[len(recs)-1]; last.RootRebuild {
		t.Fatalf("expected DirtyParam frame not to trigger RootRebuild: %+v", last)
	}

	// Simulate content.go dispatchSurfaceEvent: EnvChanged(EnvOccluded:false) followed by SurfaceShown.
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceHidden})
	h.Advance(6 * time.Second)
	if h.Surface.ResidencyTier() != platform.ResidencyHidden {
		t.Fatalf("expected ResidencyHidden, got %v", h.Surface.ResidencyTier())
	}
	h.PushEnv(content.EnvOccluded, func(e *geom.Env) {
		e.Occluded = false
	})
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceShown})
	h.StepFrame(8 * time.Millisecond)
	recs = h.Runtime.Probe.Recent(nil)
	last := recs[len(recs)-1]
	if h.Surface.ResidencyTier() != platform.ResidencyActive {
		t.Fatalf("expected ResidencyActive after SurfaceShown, got %v", h.Surface.ResidencyTier())
	}
	if last.Flags&probe.FrameFlagColdResume == 0 || !last.FullDamage {
		t.Fatalf("expected cold-resume + FullDamage after Hidden->Shown via EnvChanged+SurfaceShown, got %+v", last)
	}
}

func TestSurfaceEventClockIsolatedFromFutureTargetPresent(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 160, Height: 120})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Runtime.Probe.SetMask(probe.MaskFrame | probe.MaskInput)
	h.Surface.MarkDirty(content.DirtyTree)

	// Dispatch a SurfaceFrame with TargetPresent 16ms ahead of wall clock.
	h.SendEvent(platform.SurfaceEvent{
		Kind:          platform.SurfaceFrame,
		Timestamp:     100 * time.Millisecond,
		TargetPresent: 116 * time.Millisecond,
		RefreshPeriod: 16 * time.Millisecond,
	})
	// Subsequent input at 103ms must record 103ms, NOT clamped forward to 116ms.
	h.SendEvent(platform.SurfaceEvent{
		Kind:      platform.PointerMove,
		Timestamp: 103 * time.Millisecond,
		X:         10,
		Y:         10,
	})
	inputs := h.Runtime.Probe.RecentInputs(nil, 0)
	if len(inputs) == 0 || inputs[len(inputs)-1].Timestamp != 103*time.Millisecond {
		t.Fatalf("expected InputRecord.Timestamp=103ms (not clamped to 116ms), got %+v", inputs)
	}
}

func TestSurfaceHoverLeaveReachesL2AndPendingSettleDrains(t *testing.T) {
	var events []platform.SurfaceEvent
	var immediateSettled bool
	var h *enginetest.Harness
	var err error
	h, err = enginetest.NewHarness(enginetest.HarnessOptions{
		Width: 200, Height: 200,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				s.Hit().Reset()
				s.Hit().Add(hit.Region{
					NodeID:     1,
					Bounds:     platform.RectF{X: 10, Y: 10, W: 80, H: 40},
					Flags:      hit.FlagHoverable | hit.FlagOpaque,
					HasHandler: true,
				})
				// Immediate-settle spring queues OnSettle into motion pending list.
				s.Motion().AddSpring(motion.SpringSnappy, 50, 50, func() { immediateSettled = true })
			},
			OnEvent: func(s *engine.Surface, ev platform.SurfaceEvent) platform.EventOutcome {
				if ev.Kind == platform.PointerMove || ev.Kind == platform.PointerLeave {
					events = append(events, ev)
				}
				return platform.OutcomeIgnored
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(8 * time.Millisecond)
	if !h.StepFrame(16 * time.Millisecond) {
		t.Fatal("expected Surface to keep a follow-up frame queued while PendingSettleCount > 0")
	}
	if !immediateSettled {
		t.Fatal("expected immediate-settle callback to drain on next frame")
	}

	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 30, Y: 30})
	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 150, Y: 150})
	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 30, Y: 30})
	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerLeave})
	if len(events) != 4 {
		t.Fatalf("expected all 4 enter/leave/leave-window events at L2 OnEvent, got %d (%+v)", len(events), events)
	}
}

func TestSurfaceDrivesTextLifecycleAndEnvSync(t *testing.T) {
	var tb *engine.TextBlock
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width: 240, Height: 120,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				if tb == nil {
					tb = engine.NewTextBlock(s, engine.TextBlockSpec{
						Layer:      0,
						InlineRGBA: 0xFFFFFFFF,
						Params:     text.Params{Text: "Hello", Style: text.Style{Size: 16}},
					})
				}
			},
			OnCommit: func(s *engine.Surface, _ content.DirtyScope) {
				if tb != nil {
					tb.Sync()
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(8 * time.Millisecond)

	// Changing runtime text language bumps System.Generation(), which TextBlock.Sync() must detect.
	prevChunkPrims := len(h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID()))
	if prevChunkPrims == 0 {
		t.Fatal("expected TextBlock primitives on initial frame")
	}
	h.PushEnv(content.EnvLocale, func(e *geom.Env) {
		e.Locale = "ja"
	})
	h.StepFrame(16 * time.Millisecond)
	if h.Runtime.Text.Language() != "ja" {
		t.Fatalf("expected Runtime.Text.Language() == \"ja\" after EnvLocale, got %q", h.Runtime.Text.Language())
	}

	// Changing font rendering syncs without error and marks DirtyLayout.
	h.PushEnv(content.EnvFontRendering, func(e *geom.Env) {
		e.FontRendering = platform.FontRendering{Antialias: "gray", Hinting: "slight", Subpixels: "rgb"}
	})
	h.StepFrame(24 * time.Millisecond)

	// Runtime residency trims text shaping/memory cleanly.
	h.Runtime.SetResidency(platform.ResidencyHidden)
	h.Runtime.SetResidency(platform.ResidencyLowMemory)
}

func TestSurfaceInFrameMarkDirtyNoDoubleFrameReadyBlankConnRaceAndHooks(t *testing.T) {
	// 1. In-frame MarkDirty during OnBuild/OnLayout/OnCommit must NOT queue a redundant second frame,
	//    and OnLayout!=nil with dirty==0 must NOT fire Ready() prematurely on a blank frame.
	var builds, layouts, commits, readyCount, fitCalls, detachCalls int
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width: 160, Height: 120,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ content.DirtyScope) {
				builds++
				s.MarkDirty(content.DirtyLayout | content.DirtyParam)
			},
			OnLayout: func(s *engine.Surface, _ content.DirtyScope) {
				layouts++
				s.MarkDirty(content.DirtyPaint)
			},
			OnCommit: func(s *engine.Surface, _ content.DirtyScope) {
				commits++
				s.MarkDirty(content.DirtyPaint | content.DirtyParam)
			},
			OnFit: func(s *engine.Surface) bool {
				fitCalls++
				return true
			},
			OnDetach: func(s *engine.Surface) {
				detachCalls++
				// Runtime and Conn must still be intact inside OnDetach.
				if s.Runtime() == nil || !engine.SurfaceHasConnForTest(s) {
					t.Error("expected Runtime and Conn intact inside OnDetach")
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	h.SetReady(func() { readyCount++ })

	// Idle frame with dirty==0 and OnLayout!=nil must NOT fire Ready().
	h.SendEvent(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Timestamp: 4 * time.Millisecond})
	if readyCount != 0 || layouts != 0 {
		t.Fatalf("expected no Ready/Layout on blank dirty==0 frame, got ready=%d layouts=%d", readyCount, layouts)
	}

	// Single DirtyTree frame: OnBuild -> OnLayout -> OnCommit must fold in-frame dirty bits into 1 frame.
	h.Surface.MarkDirty(content.DirtyTree)
	h.StepFrame(8 * time.Millisecond)
	if builds != 1 || layouts != 1 || commits != 1 || readyCount != 1 {
		t.Fatalf("unexpected counts after 1 frame: builds=%d layouts=%d commits=%d ready=%d", builds, layouts, commits, readyCount)
	}
	if h.ConnDirty() != content.DirtyNone || h.StepFrame(16*time.Millisecond) {
		t.Fatalf("expected 0 pending dirty/follow-up frame after in-frame folding, dirty=%v", h.ConnDirty())
	}

	// OnFit callback wired to Conn.Fit.
	if !h.HasConnFit() || !h.CallConnFit() || fitCalls != 1 {
		t.Fatalf("expected Conn.Fit wired to OnFit, fitCalls=%d", fitCalls)
	}

	// 2. Visible active rendering clears one-shot ResidencyLowMemory latch.
	h.Surface.MemoryWarning()
	if h.Surface.ResidencyTier() != platform.ResidencyLowMemory {
		t.Fatalf("expected ResidencyLowMemory, got %v", h.Surface.ResidencyTier())
	}
	h.Surface.MarkDirty(content.DirtyParam)
	h.StepFrame(24 * time.Millisecond)
	if h.Surface.ResidencyTier() != platform.ResidencyActive {
		t.Fatalf("expected visible active render to clear ResidencyLowMemory latch, got %v", h.Surface.ResidencyTier())
	}

	// 3. Concurrent MarkDirty + Detach under -race fires OnDetach cleanly once.
	surf := h.Surface
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 100 {
			surf.MarkDirty(content.DirtyParam)
		}
	}()
	h.Close()
	wg.Wait()
	if detachCalls != 1 {
		t.Fatalf("expected OnDetach once, got %d", detachCalls)
	}
}

func TestAccessSyncOffDropsNotificationsRemoveCompactsAndUpsertClones(t *testing.T) {
	acc := engine.NewAccessSync()
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{
		Width:  200,
		Height: 120,
		Callbacks: engine.Callbacks{
			OnAccess: func(s *engine.Surface) {
				acc.Flush(s)
			},
		},
	})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	// 1. Notifications queued while AccessibilityOn() == false are dropped on Flush and Reset.
	acc.Announce("drop-while-off")
	acc.Alert("alert-while-off")
	if acc.Flush(h.Surface) {
		t.Fatal("expected Flush to return false while AccessibilityOff")
	}
	if announces, alerts := engine.AccessSyncPendingNotificationsForTest(acc); announces != 0 || alerts != 0 {
		t.Fatalf("expected announces/alerts cleared when AccessibilityOff, got %d %d", announces, alerts)
	}
	acc.Announce("drop-on-reset")
	acc.Alert("alert-on-reset")
	acc.Reset()
	if announces, alerts := engine.AccessSyncPendingNotificationsForTest(acc); announces != 0 || alerts != 0 {
		t.Fatalf("expected announces/alerts cleared on Reset, got %d %d", announces, alerts)
	}

	// 2. Remove churn compacts desiredOrder proactively.
	for i := uint64(1); i <= 40; i++ {
		acc.Upsert(platform.AccessNode{ID: i, Role: platform.RoleButton, Label: "btn"})
	}
	for i := uint64(1); i <= 38; i++ {
		acc.Remove(i)
	}
	if orderLen, desiredLen := engine.AccessSyncDesiredCountsForTest(acc); orderLen > desiredLen*2+16 {
		t.Fatalf("expected desiredOrder compacted on churn, len=%d desired=%d", orderLen, desiredLen)
	}

	// 3. Upsert clones slice fields so caller mutation cannot alias desired or corrupt diffs.
	controls := []uint64{10}
	described := []uint64{11}
	errMsgs := []uint64{12}
	runs := []platform.AccessTextRun{{Family: "Mono", Start: 0, End: 2}}
	boxes := []platform.AccessLineBox{{Line: 0, Count: 1, Bounds: platform.RectF{W: 20, H: 14}}}
	acc.Upsert(platform.AccessNode{
		ID:           99,
		Role:         platform.RoleTextField,
		Label:        "Field",
		Controls:     controls,
		DescribedBy:  described,
		ErrorMessage: errMsgs,
		TextRuns:     runs,
		LineBoxes:    boxes,
	})
	// Turn accessibility on and commit node 99.
	h.SendEvent(platform.SurfaceEvent{Kind: platform.AccessibilityOn})
	h.Surface.MarkDirty(content.DirtyAccess)
	h.StepFrame(8 * time.Millisecond)

	// Caller mutates all original slices BEFORE second Upsert.
	controls[0] = 777
	described[0] = 888
	errMsgs[0] = 999
	runs[0].Family = "Mutated"
	boxes[0].Line = 42

	acc.Upsert(platform.AccessNode{
		ID:           99,
		Role:         platform.RoleTextField,
		Label:        "Field",
		Controls:     controls,
		DescribedBy:  described,
		ErrorMessage: errMsgs,
		TextRuns:     runs,
		LineBoxes:    boxes,
	})
	_, genBefore := h.AccessTree()
	if !acc.Flush(h.Surface) {
		t.Fatal("expected Flush to detect update when caller mutated slices after prior Upsert")
	}
	treeAfter, genAfter := h.AccessTree()
	if genAfter <= genBefore || treeAfter == nil {
		t.Fatalf("expected updated access tree gen > %d, got %d", genBefore, genAfter)
	}
	var found *platform.AccessNode
	for i := range treeAfter.Nodes {
		if treeAfter.Nodes[i].ID == 99 {
			found = &treeAfter.Nodes[i]
			break
		}
	}
	if found == nil || len(found.Controls) != 1 || found.Controls[0] != 777 || found.TextRuns[0].Family != "Mutated" {
		t.Fatalf("expected updated cloned fields in committed AccessTree, got %+v", found)
	}
}

type testTextInputClient struct{}

func (*testTextInputClient) TextForRange(r platform.TextRange) (string, platform.TextRange) {
	return "", r
}
func (*testTextInputClient) Selection() platform.TextSelection { return platform.TextSelection{} }
func (*testTextInputClient) MarkedRange() (platform.TextRange, bool) {
	return platform.TextRange{}, false
}
func (*testTextInputClient) ReplaceText(*platform.TextRange, string)                       {}
func (*testTextInputClient) SetMarkedText(*platform.TextRange, string, platform.TextRange) {}
func (*testTextInputClient) UnmarkText()                                                   {}
func (*testTextInputClient) BoundsForRange(platform.TextRange) (platform.RectF, platform.TextRange, bool) {
	return platform.RectF{}, platform.TextRange{}, false
}
func (*testTextInputClient) IndexForPoint(float64, float64) (int, bool) { return 0, false }

func TestTextBlockOriginAffinityLazyChunksZOrderAndIMEOptions(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 320, Height: 200})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	fg, _ := h.Surface.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
	sel, _ := h.Surface.Scene().Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.5, 0.9, 0.4)})

	tb := engine.NewTextBlock(h.Surface, engine.TextBlockSpec{
		Layer:    0,
		ZOrder:   3,
		OriginX:  24,
		OriginY:  40,
		FgParam:  fg,
		SelParam: sel,
		Params: text.Params{
			Text:  "alpha beta gamma delta",
			Style: text.Style{Size: 16},
			Width: 95,
		},
	})
	defer tb.Free()

	// Static label: allocates only 1 chunk (selChunk == 0, caretChunk == 0) and offsets primitives by OriginX/OriginY.
	if !tb.Sync() {
		t.Fatal("expected initial Sync to emit glyph chunk")
	}
	if !tb.ChunkID().Valid() || engine.TextBlockSelChunkForTest(tb) != 0 || engine.TextBlockCaretChunkForTest(tb) != 0 {
		t.Fatalf("expected lazy overlays unallocated on static block, got chunk=%v sel=%v caret=%v", tb.ChunkID(), engine.TextBlockSelChunkForTest(tb), engine.TextBlockCaretChunkForTest(tb))
	}
	prims := append([]scene.Primitive(nil), h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())...)
	if len(prims) == 0 || prims[0].Bounds[0] < 20 || prims[0].Bounds[1] < 30 {
		t.Fatalf("expected OriginX=24 OriginY=40 reflected in primitives, got %+v", prims)
	}

	// SetOrigin shifts primitives cleanly.
	tb.SetOrigin(50, 70)
	if !tb.Sync() {
		t.Fatal("expected SetOrigin Sync to update primitives")
	}
	primsShifted := h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID())
	if len(primsShifted) == 0 || primsShifted[0].Bounds[0] <= prims[0].Bounds[0]+10 || primsShifted[0].Bounds[1] <= prims[0].Bounds[1]+10 {
		t.Fatalf("expected SetOrigin(50,70) to shift primitives, before=%+v after=%+v", prims[0], primsShifted[0])
	}

	// Find soft-wrap boundary where Upstream vs Downstream caret Y differs.
	l := tb.Layout()
	if l == nil || len(l.Lines) < 2 {
		t.Fatalf("expected wrapped multi-line layout, got %+v", l)
	}
	wrapBoundary := l.Lines[1].Start
	upX, upY, _ := l.CaretAt(text.CaretPosition{Index: wrapBoundary, Affinity: text.Upstream})
	dnX, dnY, _ := l.CaretAt(text.CaretPosition{Index: wrapBoundary, Affinity: text.Downstream})
	if upY == dnY && upX == dnX {
		t.Fatalf("expected distinct Upstream vs Downstream geometry at wrap boundary %d", wrapBoundary)
	}

	// Enable selection + caret: selChunk must order before chunk, and caretChunk after chunk.
	tb.SetSelection(0, 5, wrapBoundary, true)
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Upstream}, true)
	if !tb.Sync() {
		t.Fatal("expected overlay Sync to return true")
	}
	if !engine.TextBlockSelChunkForTest(tb).Valid() || !tb.ChunkID().Valid() || !engine.TextBlockCaretChunkForTest(tb).Valid() {
		t.Fatalf("expected sel, glyph, and caret chunks valid, got %v %v %v", engine.TextBlockSelChunkForTest(tb), tb.ChunkID(), engine.TextBlockCaretChunkForTest(tb))
	}
	caretUpPrims := h.Surface.Scene().Slab().ChunkPrimitives(engine.TextBlockCaretChunkForTest(tb))
	if len(caretUpPrims) != 1 || caretUpPrims[0].Bounds[1] != upY+70 {
		t.Fatalf("expected Upstream caret at Y=%v, got %+v", upY+70, caretUpPrims)
	}

	// Downstream affinity changes caret coordinates cleanly.
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Downstream}, true)
	tb.Sync()
	caretDnPrims := h.Surface.Scene().Slab().ChunkPrimitives(engine.TextBlockCaretChunkForTest(tb))
	if len(caretDnPrims) != 1 || caretDnPrims[0].Bounds[1] != dnY+70 {
		t.Fatalf("expected Downstream caret at Y=%v, got %+v", dnY+70, caretDnPrims)
	}

	// Verify compiled frame draw order preserves selChunk -> chunk -> caretChunk.
	framePlan := h.Surface.Scene().Compile(image.Rect(0, 0, 320, 200), 1, 0)
	selIdx, glyphIdx, caretIdx := -1, -1, -1
	pos := 0
	for _, b := range framePlan.Batches {
		for pi := int(b.Range.Start); pi < int(b.Range.Start+b.Range.Count); pi++ {
			pr := framePlan.Primitives[pi]
			switch {
			case pr.ParamID == sel && selIdx == -1:
				selIdx = pos
			case pr.ShaderClass() == scene.ShaderGlyphMask && glyphIdx == -1:
				glyphIdx = pos
			case pr.ParamID == fg && pr.Bounds[0] == caretDnPrims[0].Bounds[0] && pr.Bounds[1] == caretDnPrims[0].Bounds[1] && pr.Bounds[2] == caretDnPrims[0].Bounds[2]:
				caretIdx = pos
			}
			pos++
		}
	}
	if selIdx < 0 || glyphIdx <= selIdx || caretIdx <= glyphIdx {
		t.Fatalf("expected draw order sel < glyph < caret, got sel=%d glyph=%d caret=%d", selIdx, glyphIdx, caretIdx)
	}

	// Hiding caret must free caretChunk!
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Downstream}, false)
	tb.Sync()
	if engine.TextBlockCaretChunkForTest(tb) != 0 {
		t.Fatalf("expected hiding caret to free caretChunk, got %v", engine.TextBlockCaretChunkForTest(tb))
	}

	// Verify SyncIMEWithOptions forwards Client, NoInputMethod, OriginX/Y, and Caret affinity.
	client := &testTextInputClient{}
	tb.SetCaretPosition(text.CaretPosition{Index: wrapBoundary, Affinity: text.Upstream}, true)
	tb.SyncIMEWithOptions(10, 12, platform.TextPurposeMultiline, true, client, true)
	tis := h.TextInputState()
	if !tis.Active || tis.Purpose != platform.TextPurposeMultiline || tis.Client != client || !tis.NoInputMethod {
		t.Fatalf("expected Client/NoInputMethod/Purpose propagated in TextInputState, got %+v", tis)
	}
	if tis.Caret.X != 10+50+float64(upX) || tis.Caret.Y != 12+70+float64(upY) {
		t.Fatalf("expected SyncIMEWithOptions caret at (%v,%v), got %+v", 10+50+float64(upX), 12+70+float64(upY), tis.Caret)
	}

	// SetZOrder and SetLayer update chunks cleanly without panics or dangling state.
	tb.Sync()
	tb.SetZOrder(9)
	layer2, ok := h.Surface.Scene().Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1})
	if !ok {
		t.Fatal("failed to allocate layer2")
	}
	tb.SetLayer(layer2)
	if !tb.Sync() {
		t.Fatal("expected SetLayer Sync to re-encode primitives with new layer")
	}
	if primsLayer := h.Surface.Scene().Slab().ChunkPrimitives(tb.ChunkID()); len(primsLayer) == 0 || primsLayer[0].LayerID != layer2 {
		t.Fatalf("expected chunk primitives updated to layer %v, got %+v", layer2, primsLayer)
	}
}

type standaloneInputStub struct {
	cursor   platform.Cursor
	textIn   platform.TextInputState
	tree     *platform.AccessTree
	deltaCnt int
}

func (s *standaloneInputStub) SetCursor(c platform.Cursor)                { s.cursor = c }
func (s *standaloneInputStub) SetTextInput(t platform.TextInputState)     { s.textIn = t }
func (s *standaloneInputStub) UpdateAccessibility(t *platform.AccessTree) { s.tree = t }
func (s *standaloneInputStub) ApplyAccessibilityDelta(d *platform.AccessDelta) {
	s.tree = d.Apply(s.tree)
	s.deltaCnt++
}
func (s *standaloneInputStub) StartDataDrag(platform.DragRequest) {}
func (s *standaloneInputStub) CancelDataDrag()                    {}
func (s *standaloneInputStub) SetDropFormats([]transfer.Format)   {}
func (s *standaloneInputStub) Send(ev platform.SurfaceEvent) platform.EventOutcome {
	return platform.OutcomeIgnored
}
func (s *standaloneInputStub) Clock() time.Duration { return 0 }

func TestSurfaceTargetStandaloneWithoutConnOrWindow(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	acc := engine.NewAccessSync()
	inp := &standaloneInputStub{}
	var tb *engine.TextBlock
	readyCount := 0
	var lastEnv content.Env

	s := engine.NewSurface(engine.SurfaceOptions{
		Runtime:          rt,
		NoResidencyTimer: true,
		Callbacks: engine.Callbacks{
			OnBuild: func(surf *engine.Surface, dirty content.DirtyScope) {
				if dirty&content.DirtyTree != 0 && tb == nil {
					fg, _ := surf.Scene().Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
					tb = engine.NewTextBlock(surf, engine.TextBlockSpec{
						FgParam: fg,
						Params:  text.Params{Text: "Standalone", Style: text.Style{Size: 16}},
					})
					tb.SetSelection(0, 4, 4, true)
					acc.Upsert(platform.AccessNode{ID: 1, Role: platform.RoleTextField, Label: "Standalone", Value: "Standalone"})
				}
			},
			OnCommit: func(surf *engine.Surface, dirty content.DirtyScope) {
				if tb != nil {
					tb.Sync()
					tb.SyncIME(0, 0, platform.TextPurposeNormal, true)
				}
			},
			OnEnvChanged: func(_ *engine.Surface, env content.Env, _ content.EnvMask) {
				lastEnv = env
			},
			OnAccess: func(surf *engine.Surface) {
				acc.Flush(surf)
			},
		},
	})
	defer s.Detach()

	tgt := engine.SurfaceTarget{
		InitialWidth:  160,
		InitialHeight: 90,
		InitialScale:  1,
		InitialEnv:    content.Env{AccessibilityOn: true, Scale: 1},
		OnReady:       func() { readyCount++ },
	}
	engine.SetSurfaceTargetInputForTest(&tgt, inp)
	s.AttachTarget(tgt)
	if engine.SurfaceHasConnForTest(s) {
		t.Fatal("expected standalone SurfaceTarget not to synthesize content.Conn")
	}

	s.MarkDirty(content.DirtyTree | content.DirtyAccess)
	s.StepFrame(platform.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	if readyCount != 1 {
		t.Fatalf("expected OnReady called once on standalone SurfaceTarget, got %d", readyCount)
	}
	if !inp.textIn.Active || inp.textIn.Text != "Standalone" {
		t.Fatalf("expected IME routed through SurfaceTarget.Input, got %+v", inp.textIn)
	}
	if inp.deltaCnt == 0 || inp.tree == nil || len(inp.tree.Nodes) != 1 || inp.tree.Nodes[0].Label != "Standalone" {
		t.Fatalf("expected AccessSync routed through SurfaceTarget.Input, tree=%+v deltaCnt=%d", inp.tree, inp.deltaCnt)
	}

	// Standalone Resize, SetEnv, and Capture work without Host or Conn.
	s.Resize(200, 100, 2)
	if s.Viewport() != image.Rect(0, 0, 400, 200) || s.Scale() != 2 {
		t.Fatalf("unexpected Resize viewport=%v scale=%v", s.Viewport(), s.Scale())
	}
	s.SetEnv(content.Env{Dark: true, Scale: 2, AccessibilityOn: true}, content.EnvDark)
	if !s.Env().Dark || !lastEnv.Dark {
		t.Fatalf("expected standalone Env.Dark=true, got env=%+v last=%+v", s.Env(), lastEnv)
	}
	s.StepFrame(platform.SurfaceEvent{Timestamp: 16 * time.Millisecond})
	w, h, pix := s.Capture()
	if w != 400 || h != 200 || len(pix) != w*h*4 {
		t.Fatalf("expected standalone Capture 400x200, got %dx%d len=%d", w, h, len(pix))
	}
}

func TestTextBlockSpansDecorationsOrderAndZeroAlloc(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	s := engine.NewSurface(engine.SurfaceOptions{Runtime: rt, NoResidencyTimer: true})
	defer s.Detach()
	s.AttachTarget(engine.SurfaceTarget{InitialWidth: 320, InitialHeight: 160, InitialScale: 1})

	sc := s.Scene()
	fgParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.95, 0.95, 1)})
	spanParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.95, 0.25, 0.25, 1)})
	bgParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.2, 0.5, 0.9, 0.35)})
	selParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.15, 0.4, 0.85, 0.5)})
	caretParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(1, 1, 1, 1)})
	decoParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: binding.PremulRGBA(0.9, 0.8, 0.2, 1)})

	// JoinedRuns: true exercises color-span run breaking; second block with JoinedRuns: false exercises AppendLinePrimitivesSpanned.
	for _, joined := range []bool{true, false} {
		tb := engine.NewTextBlock(s, engine.TextBlockSpec{
			FgParam:    fgParam,
			SelParam:   selParam,
			CaretParam: caretParam,
			Params:     text.Params{Text: "Hello World\nSecond Line!", Style: text.Style{Size: 16}, Width: 280},
			Opaque:     joined,
			JoinedRuns: joined,
		})
		// Unsorted spans should be sorted cleanly without corrupting output.
		tb.SetFgSpans([]engine.TextColorSpan{
			{Start: 12, End: 18, InlineRGBA: scene.PackRGBA8(80, 220, 120, 255)},
			{Start: 6, End: 11, Param: spanParam},
		})
		tb.SetBgSpans([]engine.TextBgSpan{
			{Start: 12, End: 18, Param: bgParam, Radii: [4]float32{3, 3, 3, 3}, PadY: 1},
			{Start: 0, End: 5, InlineRGBA: scene.PackRGBA8(60, 60, 140, 200)},
		})
		tb.SetDecorations([]engine.TextDecorationSpan{
			{Start: 12, End: 18, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternWavy, Thick: 1.5, Period: 8}, Param: decoParam},
			{Start: 0, End: 5, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternDotted, Thick: 1.5}, Param: decoParam},
			{Start: 6, End: 11, Kind: text.Strikethrough, Style: text.LineStyle{Pattern: text.PatternDashed, Thick: 1.5}, Param: decoParam},
			{Start: 19, End: 23, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternDouble, Thick: 1}, Param: decoParam},
		})
		tb.SetSelection(2, 9, 9, true)
		tb.Sync()

		if !engine.TextBlockSelChunkForTest(tb).Valid() || !tb.ChunkID().Valid() || !engine.TextBlockCaretChunkForTest(tb).Valid() {
			t.Fatalf("joined=%v expected sel/glyph/caret chunks valid, got %d/%d/%d", joined, engine.TextBlockSelChunkForTest(tb), tb.ChunkID(), engine.TextBlockCaretChunkForTest(tb))
		}
		selPrims := sc.Slab().ChunkPrimitives(engine.TextBlockSelChunkForTest(tb))
		if len(selPrims) < 3 {
			t.Fatalf("joined=%v expected >= 3 overlay prims (2 bg + sel), got %d", joined, len(selPrims))
		}
		if selPrims[0].ParamID != 0 || (selPrims[0].Flags&scene.PrimFlagInlineColor) == 0 || selPrims[len(selPrims)-1].ParamID != selParam {
			t.Fatalf("joined=%v expected bg spans ordered before selection rect, got %+v", joined, selPrims)
		}

		glyphPrims := sc.Slab().ChunkPrimitives(tb.ChunkID())
		var sawDefaultFg, sawSpanParam, sawInlineSpan, sawDeco bool
		for _, p := range glyphPrims {
			if p.Kind == scene.PrimGlyph {
				if p.ParamID == fgParam {
					sawDefaultFg = true
				}
				if p.ParamID == spanParam {
					sawSpanParam = true
				}
				if p.ParamID == 0 && (p.Flags&scene.PrimFlagInlineColor) != 0 {
					sawInlineSpan = true
				}
			}
			if p.Kind == scene.PrimDecoration {
				sawDeco = true
			}
		}
		if !sawDefaultFg || !sawSpanParam || !sawInlineSpan || !sawDeco {
			t.Fatalf("joined=%v missing prim types: default=%v spanParam=%v inline=%v deco=%v", joined, sawDefaultFg, sawSpanParam, sawInlineSpan, sawDeco)
		}

		// Clearing bg+sel keeps selChunk alive cleanly and allocates 0 in steady Sync().
		tb.Sync()
		allocs := testing.AllocsPerRun(50, func() {
			tb.Sync()
		})
		if allocs != 0 {
			t.Fatalf("joined=%v expected 0 allocs/op on steady TextBlock.Sync(), got %v", joined, allocs)
		}
		tb.SetBgSpans(nil)
		tb.SetSelection(0, 0, 0, false)
		tb.Sync()
		if !engine.TextBlockSelChunkForTest(tb).Valid() {
			t.Fatalf("joined=%v expected empty selChunk kept alive cleanly", joined)
		}
		tb.Free()
	}

	// Render a frame with spans and verify pixels were produced.
	tb2 := engine.NewTextBlock(s, engine.TextBlockSpec{
		OriginX:    12,
		OriginY:    12,
		FgParam:    fgParam,
		SelParam:   selParam,
		CaretParam: caretParam,
		Params:     text.Params{Text: "Etch Spans", Style: text.Style{Size: 18}},
	})
	tb2.SetDecorations([]engine.TextDecorationSpan{{Start: 0, End: 10, Kind: text.Underline, Style: text.LineStyle{Pattern: text.PatternWavy, Thick: 1.5}, Param: decoParam}})
	tb2.Sync()
	defer tb2.Free()
	s.StepFrame(platform.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	_, _, px := s.Capture()
	nonZero := false
	for _, b := range px {
		if b != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("expected TextBlock spans + wavy underline to render non-zero pixels")
	}
}

func TestTextBlockSetColorNoRelayoutAndSurfaceMarkScopeDirty(t *testing.T) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	s := engine.NewSurface(engine.SurfaceOptions{Runtime: rt, NoResidencyTimer: true})
	defer s.Detach()
	s.AttachTarget(engine.SurfaceTarget{InitialWidth: 200, InitialHeight: 80, InitialScale: 1})

	tb := engine.NewTextBlock(s, engine.TextBlockSpec{
		InlineRGBA: scene.PackRGBA8(255, 0, 0, 255),
		Params:     text.Params{Text: "Hello Color", Style: text.Style{Size: 16}},
	})
	tb.Sync()
	defer tb.Free()
	origLayout := tb.Layout()

	// Switch to ParamID in place without re-shaping.
	pBlue, _ := s.Scene().Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 1, 1}})
	if !tb.SetColor(pBlue, 0) {
		t.Fatal("SetColor(pBlue) returned false")
	}
	if engine.TextBlockLayoutDirtyForTest(tb) {
		t.Fatal("SetColor should not dirty layout")
	}
	if !tb.Sync() {
		t.Fatal("expected Sync to update glyph chunk after SetColor")
	}
	if tb.Layout() != origLayout {
		t.Fatal("SetColor should preserve cached text.Layout pointer without reshaping")
	}
	prims := s.Scene().Slab().ChunkPrimitives(tb.ChunkID())
	if len(prims) == 0 || prims[0].ParamID != pBlue || prims[0].Flags&scene.PrimFlagInlineColor != 0 {
		t.Fatalf("unexpected primitives after SetColor(pBlue): %+v", prims)
	}

	// Concurrent MarkScopeDirty + L1 WatchToken merged & deduplicated in DrainDirtyScopes with 0 allocs.
	tok := s.Bindings().AddColorToken([4]float32{1, 1, 1, 1})
	s.Bindings().WatchToken(tok, 4)
	s.Bindings().SetTokenColor(tok, [4]float32{0.5, 0.5, 0.5, 1})

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.MarkScopeDirty(2)
		s.MarkScopeDirty(4)
		s.MarkScopeDirty(9)
	}()
	<-done

	var buf []uint32
	got := s.DrainDirtyScopes(buf)
	if len(got) != 3 || got[0] != 2 || got[1] != 4 || got[2] != 9 {
		t.Fatalf("DrainDirtyScopes = %v, want [2 4 9]", got)
	}
	allocs := testing.AllocsPerRun(50, func() {
		s.MarkScopeDirty(2)
		s.MarkScopeDirty(9)
		got = s.DrainDirtyScopes(got)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in MarkScopeDirty+DrainDirtyScopes, got %v", allocs)
	}
}

func TestSurfaceAndHarnessInteractionSeams(t *testing.T) {
	h, err := enginetest.NewHarness(enginetest.HarnessOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewHarness: %v", err)
	}
	defer h.Close()

	h.Surface.SetCursor(geom.CursorText)
	if got := h.Cursor(); got != geom.CursorText {
		t.Fatalf("Cursor = %v, want CursorText", got)
	}

	client := &testTextInputClient{}
	wantCaret := geom.RectF{X: 12, Y: 24, W: 2, H: 18}
	h.Surface.SetTextInput(geom.TextInputState{
		Active:  true,
		Purpose: geom.TextPurposeSearch,
		Caret:   wantCaret,
		Text:    "etch",
		Start:   1,
		End:     4,
		Client:  client,
	})
	gotIME := h.TextInputState()
	if !gotIME.Active || gotIME.Caret != wantCaret || gotIME.Client != client || gotIME.Purpose != geom.TextPurposeSearch {
		t.Fatalf("TextInputState mismatch: %+v", gotIME)
	}

	var doneRes transfer.Result
	h.Surface.StartDataDrag(geom.DragRequest{
		Data:       transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("drag")))),
		Operations: transfer.Copy | transfer.Move,
		X:          10,
		Y:          20,
		Done:       func(r transfer.Result) { doneRes = r },
	})
	if req := h.DataDrag(); req == nil || req.X != 10 {
		t.Fatalf("expected active DataDrag, got %+v", req)
	}
	h.FinishDataDrag(transfer.Result{Operation: transfer.Copy})
	if doneRes.Operation != transfer.Copy || h.DataDrag() != nil {
		t.Fatalf("FinishDataDrag mismatch: done=%+v drag=%+v", doneRes, h.DataDrag())
	}
	h.Surface.StartDataDrag(geom.DragRequest{Operations: transfer.Move})
	h.Surface.CancelDataDrag()
	if h.DataDrag() != nil {
		t.Fatalf("CancelDataDrag did not clear drag")
	}

	h.Surface.SetDropFormats([]transfer.Format{transfer.Text, transfer.FileList})

	h.SetAccessibility(true)
	if !h.Surface.AccessibilityOn() {
		t.Fatal("expected AccessibilityOn after SetAccessibility(true)")
	}
	acc := engine.NewAccessSync()
	acc.Upsert(geom.AccessNode{ID: 1, Role: geom.RoleButton, Label: "Run"})
	acc.Flush(h.Surface)
	tree, _ := h.AccessTree()
	if tree == nil || len(tree.Nodes) != 1 || tree.Nodes[0].Label != "Run" {
		t.Fatalf("unexpected AccessTree: %+v", tree)
	}
	h.SetAccessibility(false)
	if h.Surface.AccessibilityOn() {
		t.Fatal("expected !AccessibilityOn after SetAccessibility(false)")
	}

	var capEvents []bool
	s := engine.NewSurface(engine.SurfaceOptions{Runtime: h.Runtime, NoResidencyTimer: true})
	defer s.Detach()
	s.AttachTarget(engine.SurfaceTarget{
		InitialWidth:      100,
		InitialHeight:     100,
		InitialScale:      1,
		OnShortcutCapture: func(on bool) { capEvents = append(capEvents, on) },
	})
	s.SetShortcutCapture(true)
	s.SetShortcutCapture(true) // idempotent
	s.SetShortcutCapture(false)
	if s.ShortcutCapture() || len(capEvents) != 2 || !capEvents[0] || capEvents[1] {
		t.Fatalf("unexpected OnShortcutCapture sequence: active=%v events=%v", s.ShortcutCapture(), capEvents)
	}

	// AccessibilityOn() strictly reflects toggled AccessibilityOff even if InitialEnv started true.
	var envChanges int
	s2 := engine.NewSurface(engine.SurfaceOptions{
		Runtime:          h.Runtime,
		NoResidencyTimer: true,
		Callbacks: engine.Callbacks{
			OnEnvChanged: func(_ *engine.Surface, env geom.Env, mask geom.EnvMask) {
				if mask&geom.EnvAccessibility != 0 {
					envChanges++
				}
			},
		},
	})
	s2.AttachTarget(engine.SurfaceTarget{
		InitialWidth:      100,
		InitialHeight:     100,
		InitialScale:      1,
		InitialEnv:        geom.Env{AccessibilityOn: true, Scale: 1},
		OnShortcutCapture: func(on bool) { capEvents = append(capEvents, on) },
	})
	s2.SetShortcutCapture(true)
	engine.SurfaceApplyAccessibilityForTest(s2, false, 0, true)
	if s2.AccessibilityOn() || envChanges == 0 {
		t.Fatalf("expected AccessibilityOn=false after AccessibilityOff and OnEnvChanged notified (on=%v envChanges=%d)", s2.AccessibilityOn(), envChanges)
	}
	// Detach cleanly notifies OnShortcutCapture(false).
	capLenBefore := len(capEvents)
	s2.Detach()
	if len(capEvents) != capLenBefore+1 || capEvents[len(capEvents)-1] {
		t.Fatalf("Detach did not notify OnShortcutCapture(false): events=%v", capEvents)
	}

	// Harness DropFormats & ShortcutCapture + Surface.LastPointerPos + AccessSync no-op Upsert.
	h.Surface.SetDropFormats([]transfer.Format{transfer.Text})
	if fmts := h.DropFormats(); len(fmts) != 1 || fmts[0] != transfer.Text {
		t.Fatalf("Harness.DropFormats = %v, want [text/plain]", fmts)
	}
	h.Surface.SetShortcutCapture(true)
	if !h.ShortcutCapture() {
		t.Fatal("expected Harness.ShortcutCapture = true")
	}
	h.Surface.SetShortcutCapture(false)
	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerMove, X: 42, Y: 77})
	if px, py, okP := h.Surface.LastPointerPos(); !okP || px != 42 || py != 77 {
		t.Fatalf("LastPointerPos = (%v,%v,%v), want (42,77,true)", px, py, okP)
	}
	h.SendEvent(platform.SurfaceEvent{Kind: platform.PointerLeave})
	if _, _, okP := h.Surface.LastPointerPos(); okP {
		t.Fatal("expected LastPointerPos ok=false after PointerLeave")
	}
	syncTest := engine.NewAccessSync()
	an := geom.AccessNode{ID: 7, Role: geom.RoleButton, Label: "Save", Controls: []uint64{8}}
	syncTest.Upsert(an)
	engine.SetAccessSyncDirtyForTest(syncTest, false)
	if allocs := testing.AllocsPerRun(20, func() {
		syncTest.Upsert(an)
	}); allocs != 0 || engine.AccessSyncDirtyForTest(syncTest) {
		t.Fatalf("expected 0 allocs and dirty=false on identical AccessSync.Upsert, got allocs=%v dirty=%v", allocs, engine.AccessSyncDirtyForTest(syncTest))
	}
}
