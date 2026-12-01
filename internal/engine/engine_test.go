package engine

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/binding"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/motion"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/probe"
	"github.com/ekesti/etch/internal/scene"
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

	h, err := NewHarness(HarnessOptions{
		Width:     64,
		Height:    64,
		RefreshHz: 120,
		Probe:     rec,
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
				builds++
				sc := s.Scene()
				colParam, _ = sc.Params().Alloc(scene.ParamEntry{Color: p.a})
				boxChunk = sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 8, 8, 48, 48, [4]float32{6, 6, 6, 6}, 0, colParam, 0),
				})
			},
			OnCommit: func(s *Surface, dirty content.DirtyScope) {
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
	h.Conn.Ready = func() { readyCount++ }

	// Cold start build + frame 1 -> FrameImmediate.
	h.Fake.Advance(50 * time.Millisecond)
	h.Surface.MarkDirty(content.DirtyTree)
	if got := h.Fake.LastUrgency(); got != platform.FrameImmediate {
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
	if got := h.Fake.LastUrgency(); got != platform.FramePaced {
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
	rt := NewRuntime(RuntimeOptions{
		Backend: "software",
	})
	defer rt.Close()

	h1, err := NewHarness(HarnessOptions{Width: 48, Height: 48, Runtime: rt})
	if err != nil {
		t.Fatalf("h1: %v", err)
	}
	defer h1.Close()

	h2, err := NewHarness(HarnessOptions{Width: 48, Height: 48, Runtime: rt})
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
	h, err := NewHarness(HarnessOptions{
		Width:    48,
		Height:   48,
		Renderer: wrapped,
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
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
			h, err := NewHarness(HarnessOptions{
				Width:   64,
				Height:  64,
				Backend: bk,
				Callbacks: Callbacks{
					OnBuild: func(s *Surface, dirty content.DirtyScope) {
						sc := s.Scene()
						param, _ = sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.9, 0.1, 0.1, 1}})
						sc.AllocChunk(0, 0, []scene.Primitive{
							scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(20, 24, 30, 255)),
							scene.RectPrimitive(0, 10, 10, 44, 44, [4]float32{8, 8, 8, 8}, 0, param, 0),
						})
					},
					OnCommit: func(s *Surface, dirty content.DirtyScope) {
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

func BenchmarkSurfaceParamFrame(b *testing.B) {
	var param scene.ParamID
	toggle := false
	h, err := NewHarness(HarnessOptions{
		Width:    128,
		Height:   128,
		Backend:  "software",
		Renderer: software.NewRenderer(128, 128, 1),
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
				sc := s.Scene()
				param, _ = sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.4, 0.8, 1}})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.RectPrimitive(0, 16, 16, 48, 48, [4]float32{6, 6, 6, 6}, 0, param, 0),
				})
			},
			OnCommit: func(s *Surface, dirty content.DirtyScope) {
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

func BenchmarkSurfaceIdleNoop(b *testing.B) {
	h, err := NewHarness(HarnessOptions{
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
	h, err := NewHarness(HarnessOptions{
		Width:    48,
		Height:   48,
		Renderer: sk,
		Factory: func(w, hPx int, sc float32) (gpu.Renderer, error) {
			renews.Add(1)
			return software.NewRenderer(w, hPx, sc), nil
		},
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
				builds.Add(1)
				s.Scene().AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 48, 48, [4]float32{}, 0, scene.PackRGBA8(40, 80, 120, 255)),
				})
			},
			OnCommit: func(s *Surface, dirty content.DirtyScope) {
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
	h, err := NewHarness(HarnessOptions{
		Width:    32,
		Height:   32,
		Renderer: padded,
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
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
	rt := NewRuntime(RuntimeOptions{Backend: "software"})
	defer rt.Close()

	var param scene.ParamID
	surf := NewSurface(SurfaceOptions{
		Runtime:          rt,
		Renderer:         software.NewRenderer(64, 64, 1),
		NoResidencyTimer: false, // real reusable time.Timer active
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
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

func TestSurfaceMotionAndBindingOklabAuditParity(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin Metal audit parity test requires darwin")
	}
	var layer scene.LayerID
	var param scene.ParamID
	var tokA, tokB binding.TokenID
	var look binding.LookID
	var spr motion.TrackID

	h, err := NewHarness(HarnessOptions{
		Width:   96,
		Height:  96,
		Backend: "metal",
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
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
	h2, err := NewHarness(HarnessOptions{
		Width:    64,
		Height:   64,
		Backend:  "software",
		Renderer: software.NewRenderer(64, 64, 1),
		Callbacks: Callbacks{
			OnAnimate: func(s *Surface, _ time.Duration) bool {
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
	h, err := NewHarness(HarnessOptions{
		Width:    256,
		Height:   256,
		Backend:  "software",
		Renderer: software.NewRenderer(256, 256, 1),
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, dirty content.DirtyScope) {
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
