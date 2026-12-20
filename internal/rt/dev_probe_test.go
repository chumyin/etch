package rt

import (
	"runtime"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/gpu/software"
	"ekesti.dev/etch/internal/rt/hit"
	"ekesti.dev/etch/motion"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/internal/os/input"
)

func TestSurfaceDevBundlesAndZeroAllocWhenProbeDisabled(t *testing.T) {
	rec := probe.Default()
	prevMask := rec.Mask()
	rec.SetMask(probe.MaskOff)
	defer rec.SetMask(prevMask)

	sr := software.NewRenderer(320, 200, 1)
	defer sr.Destroy()
	surf := NewSurface(sr, 320, 200, 1)
	defer surf.DetachDev()

	ch := surf.CreateChannel(ChanSpring, 0)
	testCommitSurface(surf, 1, 1, 320, 200, 1, [4]float32{0.05, 0.05, 0.05, 1}, true, func(enc *Encoder) {
		r := geom.RectF{X: 20, Y: 20, W: 120, H: 60}
		item := enc.FillRect(r, [4]float32{}, [4]float32{0.2, 0.6, 0.9, 1}, 0, scene.KindRect, 0)
		enc.AddHit(hit.Region{NodeID: 42, Gen: 1, Bounds: r, Flags: hit.FlagHoverable | hit.FlagPressable, Cursor: input.CursorPointer})
		enc.BindChannel(ChannelBind{
			TargetKind: TargetParamColor,
			EventMask:  EventHover,
			Channel:    ch,
			ItemSlot:   item.Slot,
			FromColor:  [4]float32{0.2, 0.6, 0.9, 1},
			ToColor:    [4]float32{0.9, 0.6, 0.2, 1},
		})
		enc.TagDevItem(item.Slot, 42)
	})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame failed: rendered=%v err=%v", rendered, err)
	}

	// Verify 0 allocs/op on idle StepFrame and HandleEvent when probe is disabled.
	allocStep := testing.AllocsPerRun(50, func() {
		_, _ = surf.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	})
	if allocStep != 0 {
		t.Fatalf("disabled-probe idle StepFrame allocs = %v, want 0", allocStep)
	}
	ev := input.SurfaceEvent{Kind: input.PointerMove, X: 40, Y: 40, Timestamp: 40 * time.Millisecond}
	allocEvt := testing.AllocsPerRun(50, func() {
		_ = surf.HandleEvent(ev, 40*time.Millisecond)
	})
	if allocEvt != 0 {
		t.Fatalf("disabled-probe HandleEvent allocs = %v, want 0", allocEvt)
	}

	// Enable probe, trigger motion, and verify DevL1Bundle, DevXrayBundle, and DevExplainPixel.
	rec.SetMask(probe.MaskAll)
	surf.AnimateChannel(ch, 1, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 300, Damping: 30}})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 48*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame with probe enabled failed: rendered=%v err=%v", rendered, err)
	}
	_ = surf.HandleEvent(ev, 64*time.Millisecond)

	l1 := surf.DevL1Bundle()
	if l1.Surface.Viewport[0] != 320 || l1.Surface.Viewport[1] != 200 || !l1.Probe.Enabled {
		t.Fatalf("unexpected L1Bundle surface/probe: %+v", l1)
	}
	if len(l1.Channels) == 0 || l1.SceneStore == nil || l1.SceneStore.Segments == 0 {
		t.Fatalf("expected channels and SceneStore stats in L1Bundle: %+v", l1)
	}
	if l1.Hit.RegionCount != 1 {
		t.Fatalf("expected Hit.RegionCount=1, got %d", l1.Hit.RegionCount)
	}

	xb := surf.DevXrayBundle()
	if xb.Backend != "software" || len(xb.Passes) == 0 || xb.Telemetry.ItemCount == 0 {
		t.Fatalf("unexpected XrayBundle: %+v", xb)
	}

	px := surf.DevExplainPixel(40, 40)
	if len(px.Primitives) == 0 || px.Primitives[0].NodeID != 42 || px.RGBA[3] == 0 {
		t.Fatalf("unexpected ExplainPixel at (40,40): %+v", px)
	}

	// Verify live ctl server round-trip.
	t.Setenv("ETCH_PROBE_ADDR", "127.0.0.1:0")
	srv, err := ctl.StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("ctl.StartEnv: srv=%v err=%v", srv, err)
	}
	defer func() { _ = ctl.CloseActive() }()
	surf.AttachDevControl()
	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer func() { _ = cl.Close() }()

	var gotL1 ctl.L1Bundle
	if err := cl.DoJSON(ctl.CmdL1, &gotL1); err != nil {
		t.Fatalf("ctl l1: %v", err)
	}
	if gotL1.SceneStore == nil || gotL1.SceneStore.Segments == 0 {
		t.Fatalf("ctl l1 missing SceneStore stats: %+v", gotL1)
	}
	var gotXray ctl.XrayBundle
	if err := cl.DoJSON(ctl.CmdXray, &gotXray); err != nil {
		t.Fatalf("ctl xray: %v", err)
	}
	if gotXray.Backend != "software" || len(gotXray.Passes) == 0 {
		t.Fatalf("ctl xray missing backend/passes: %+v", gotXray)
	}
	var gotPx ctl.ExplainPixelResult
	if err := cl.DoJSON("pixel 40 40", &gotPx); err != nil {
		t.Fatalf("ctl pixel: %v", err)
	}
	if len(gotPx.Primitives) == 0 || gotPx.Primitives[0].NodeID != 42 {
		t.Fatalf("ctl pixel missing hit: %+v", gotPx)
	}
}

func TestSurfaceMotionClockControls(t *testing.T) {
	sr := software.NewRenderer(320, 200, 1)
	defer sr.Destroy()
	surf := NewSurface(sr, 320, 200, 1)
	defer surf.DetachDev()

	ch := surf.CreateChannel(ChanSpring, 0)
	readChan := func() float32 {
		v, _ := surf.ChannelBank().Value(ch)
		return v
	}
	testCommitSurface(surf, 1, 1, 320, 200, 1, [4]float32{0.05, 0.05, 0.05, 1}, true, func(enc *Encoder) {
		enc.FillRect(geom.RectF{X: 10, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, 0)
	})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("initial StepFrame failed: rendered=%v err=%v", rendered, err)
	}

	// Trigger a spring animation and pause motion clock immediately.
	surf.AnimateChannel(ch, 1.0, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 220, Damping: 22}})
	surf.SetMotionPaused(true)
	paused, scale := surf.MotionClockState()
	if !paused || scale != 1.0 {
		t.Fatalf("MotionClockState after pause = (%v, %v), want (true, 1.0)", paused, scale)
	}

	// Normal StepFrame while paused drains the queued Animate command on the first frame
	// without advancing the channel; a subsequent clean StepFrame skips rendering (no idle VSync spin).
	valBefore := readChan()
	if _, err := surf.StepFrame(16*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("paused cmd-drain StepFrame err: %v", err)
	}
	if got := readChan(); got != valBefore {
		t.Fatalf("channel advanced while paused on cmd-drain frame: got=%v want=%v", got, valBefore)
	}
	if rendered, err := surf.StepFrame(16*time.Millisecond, 40*time.Millisecond); err != nil {
		t.Fatalf("paused StepFrame err: %v", err)
	} else if rendered {
		t.Fatal("expected paused StepFrame with clean scene to skip render (no idle VSync spin)")
	}
	if got := readChan(); got != valBefore {
		t.Fatalf("channel advanced while paused: got=%v want=%v", got, valBefore)
	}

	// StepMotion advances exactly one discrete tick even while paused.
	surf.StepMotion(16 * time.Millisecond)
	if rendered, err := surf.StepFrame(16*time.Millisecond, 48*time.Millisecond); !rendered || err != nil {
		t.Fatalf("stepped StepFrame failed: rendered=%v err=%v", rendered, err)
	}
	valAfterStep := readChan()
	if valAfterStep <= valBefore {
		t.Fatalf("expected channel to advance on StepMotion: before=%v after=%v", valBefore, valAfterStep)
	}

	// Following StepFrame without another StepMotion stays frozen at valAfterStep.
	if rendered, err := surf.StepFrame(16*time.Millisecond, 64*time.Millisecond); err != nil || rendered {
		t.Fatalf("post-step paused StepFrame = (%v, %v), want (false, nil)", rendered, err)
	}
	if got := readChan(); got != valAfterStep {
		t.Fatalf("channel drifted after single step: got=%v want=%v", got, valAfterStep)
	}

	// Test slow-motion scale and ctl round-trip (`motion pause`, `motion scale`, `motion step`, `motion resume`, `motion reset`).
	surf.SetMotionScale(0.25)
	surf.SetMotionPaused(false)
	paused, scale = surf.MotionClockState()
	if paused || scale != 0.25 {
		t.Fatalf("MotionClockState after scale = (%v, %v), want (false, 0.25)", paused, scale)
	}
	if _, err := surf.StepFrame(16*time.Millisecond, 80*time.Millisecond); err != nil {
		t.Fatalf("scaled StepFrame err: %v", err)
	}
	if got := readChan(); got <= valAfterStep {
		t.Fatalf("expected channel to advance under 0.25x scale: prev=%v got=%v", valAfterStep, got)
	}

	surf.ResetMotionClock()
	paused, scale = surf.MotionClockState()
	if paused || scale != 1.0 {
		t.Fatalf("MotionClockState after reset = (%v, %v), want (false, 1.0)", paused, scale)
	}

	// Verify ctl `motion` subcommands mutate Surface motion clock state.
	rec := probe.Default()
	t.Setenv("ETCH_PROBE_ADDR", "127.0.0.1:0")
	srv, err := ctl.StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("ctl.StartEnv: srv=%v err=%v", srv, err)
	}
	defer func() { _ = ctl.CloseActive() }()
	surf.AttachDevControl()

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer func() { _ = cl.Close() }()

	if _, err := cl.Command("motion pause"); err != nil {
		t.Fatalf("ctl motion pause: %v", err)
	}
	if _, err := cl.Command("motion scale 0.1"); err != nil {
		t.Fatalf("ctl motion scale 0.1: %v", err)
	}
	if paused, scale = surf.MotionClockState(); !paused || scale != 0.1 {
		t.Fatalf("after ctl pause+scale: (%v, %v), want (true, 0.1)", paused, scale)
	}
	if _, err := cl.Command("motion step 16ms"); err != nil {
		t.Fatalf("ctl motion step: %v", err)
	}
	if _, err := surf.StepFrame(16*time.Millisecond, 96*time.Millisecond); err != nil {
		t.Fatalf("StepFrame after ctl motion step: %v", err)
	}
	if _, err := cl.Command("motion reset"); err != nil {
		t.Fatalf("ctl motion reset: %v", err)
	}
	if paused, scale = surf.MotionClockState(); paused || scale != 1.0 {
		t.Fatalf("after ctl reset: (%v, %v), want (false, 1.0)", paused, scale)
	}
}

func TestSurfaceCtlEnvAndMotion(t *testing.T) {
	sr := software.NewRenderer(320, 200, 1)
	defer sr.Destroy()
	surf := NewSurface(sr, 320, 200, 1)
	defer surf.DetachDev()

	surf.SetEnv(input.Env{Locale: "en", Scale: 1}, input.EnvLocale|input.EnvScale)

	rec := probe.Default()
	t.Setenv("ETCH_PROBE_ADDR", "127.0.0.1:0")
	srv, err := ctl.StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("ctl.StartEnv: srv=%v err=%v", srv, err)
	}
	defer func() { _ = ctl.CloseActive() }()
	surf.AttachDevControl()

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer func() { _ = cl.Close() }()

	var env devEnvView
	if err := cl.DoJSON("env get", &env); err != nil {
		t.Fatalf("env get: %v", err)
	}
	if env.Locale != "en" || env.Scale != 1 || env.Dark || env.ReduceMotion {
		t.Fatalf("unexpected initial env: %+v", env)
	}

	if err := cl.DoJSON("env set dark on", &env); err != nil {
		t.Fatalf("env set dark on: %v", err)
	}
	if err := cl.DoJSON("env reduced-motion on", &env); err != nil {
		t.Fatalf("env reduced-motion on: %v", err)
	}
	if err := cl.DoJSON("env locale ja-JP", &env); err != nil {
		t.Fatalf("env locale ja-JP: %v", err)
	}
	if err := cl.DoJSON("env scale=2", &env); err != nil {
		t.Fatalf("env scale=2: %v", err)
	}
	if !env.Dark || !env.ReduceMotion || env.Locale != "ja-JP" || env.Scale != 2 {
		t.Fatalf("unexpected mutated env: %+v", env)
	}

	if err := cl.DoJSON("env reduce-motion off", &env); err != nil {
		t.Fatalf("env reduce-motion off: %v", err)
	}
	if env.ReduceMotion {
		t.Fatalf("expected reduce-motion off to clear ReduceMotion, got %+v", env)
	}

	if err := cl.DoJSON("env reset", &env); err != nil {
		t.Fatalf("env reset: %v", err)
	}
	if env.Dark || env.ReduceMotion || env.Locale != "en" || env.Scale != 1 {
		t.Fatalf("expected env reset to restore base env, got %+v", env)
	}

	var mot devMotionState
	if err := cl.DoJSON("motion pause scale 0.25", &mot); err != nil {
		t.Fatalf("motion pause scale 0.25: %v", err)
	}
	if !mot.Paused || mot.TimeScale != 0.25 {
		t.Fatalf("unexpected motion state: %+v", mot)
	}
	if err := cl.DoJSON("motion reset", &mot); err != nil {
		t.Fatalf("motion reset: %v", err)
	}
	if mot.Paused || mot.TimeScale != 1.0 {
		t.Fatalf("expected motion reset to restore (false, 1.0), got %+v", mot)
	}
}

type noReadbackGPURenderer struct{}

func (noReadbackGPURenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendMetal, MaxTextureSize: 4096, MaxInFlight: 3}
}
func (noReadbackGPURenderer) Resize(int, int, float32) error { return nil }
func (noReadbackGPURenderer) BufferAge() uint32              { return 0 }
func (noReadbackGPURenderer) Render(*scene.GPUScene, *gpu.RDGPlan, gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, nil
}
func (noReadbackGPURenderer) Present() error                        { return nil }
func (noReadbackGPURenderer) SetResidency(gpu.ResidencyTier)        {}
func (noReadbackGPURenderer) Destroy()                              {}
func (noReadbackGPURenderer) Readback([]byte) (int, int, int, bool) { return 0, 0, 0, false }

var _ gpu.ReadbackRenderer = noReadbackGPURenderer{}

func TestSurfaceCtlPixelFallsBackWhenReadbackReturnsFalse(t *testing.T) {
	surf := NewSurface(noReadbackGPURenderer{}, 160, 120, 1)
	defer surf.DetachDev()

	testCommitSurface(surf, 1, 1, 160, 120, 1, [4]float32{0.05, 0.05, 0.05, 1}, true, func(enc *Encoder) {
		r := geom.RectF{X: 20, Y: 20, W: 80, H: 60}
		item := enc.FillRect(r, [4]float32{}, [4]float32{0.2, 0.6, 0.9, 1}, 0, scene.KindRect, 0)
		enc.TagDevItem(item.Slot, 99)
	})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame failed: rendered=%v err=%v", rendered, err)
	}

	if _, sampled := surf.devExplainPixel(40, 40); sampled {
		t.Fatal("expected devExplainPixel sampled=false when Readback returns ok=false")
	}

	rec := probe.Default()
	t.Setenv("ETCH_PROBE_ADDR", "127.0.0.1:0")
	srv, err := ctl.StartEnv(rec)
	if err != nil || srv == nil {
		t.Fatalf("ctl.StartEnv: srv=%v err=%v", srv, err)
	}
	defer func() { _ = ctl.CloseActive() }()
	surf.AttachDevControl()

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer func() { _ = cl.Close() }()

	var gotPx ctl.ExplainPixelResult
	if err := cl.DoJSON("pixel 40 40", &gotPx); err != nil {
		t.Fatalf("ctl pixel: %v", err)
	}
	if gotPx.RGBA == [4]uint8{} || gotPx.RGBA[3] != 255 || gotPx.Hex == "#00000000" {
		t.Fatalf("expected software fallback pixel color, got rgba=%v hex=%q", gotPx.RGBA, gotPx.Hex)
	}
	if len(gotPx.Primitives) == 0 || gotPx.Primitives[0].NodeID != 99 {
		t.Fatalf("expected primitive hit node 99, got %+v", gotPx.Primitives)
	}
}

type clockTickRenderer struct{ gpu.Renderer }

func (r clockTickRenderer) Render(sc *scene.GPUScene, plan *gpu.RDGPlan, res gpu.Resources) (gpu.FrameStats, error) {
	st, err := r.Renderer.Render(sc, plan, res)
	for t0 := time.Now(); time.Since(t0) <= time.Nanosecond; {
		runtime.Gosched()
	}
	return st, err
}

func TestSurfaceStepFrameTagsOverlayActiveWithoutSpuriousWakeOrJank(t *testing.T) {
	rec := probe.Default()
	prevMask := rec.Mask()
	prevOverlay := rec.Overlay()
	prevBudget := rec.JankBudget()
	rec.Reset()
	rec.SetMask(probe.MaskAll)
	rec.SetJankBudget(time.Nanosecond)
	defer func() {
		rec.SetOverlay(prevOverlay)
		rec.SetJankBudget(prevBudget)
		rec.SetMask(prevMask)
	}()

	sr := software.NewRenderer(200, 120, 1)
	defer sr.Destroy()
	surf := NewSurface(clockTickRenderer{sr}, 200, 120, 1)
	defer surf.DetachDev()

	rec.SetOverlay(probe.OverlayLayout)
	testCommitSurface(surf, 1, 1, 200, 120, 1, [4]float32{0.1, 0.1, 0.1, 1}, true, func(enc *Encoder) {
		enc.FillRect(geom.RectF{X: 10, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, 0)
	})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame with overlay active failed: rendered=%v err=%v", rendered, err)
	}
	// Clean idle frame must still skip rendering even while overlay is active.
	if rendered, err := surf.StepFrame(16*time.Millisecond, 32*time.Millisecond); rendered || err != nil {
		t.Fatalf("expected idle StepFrame with overlay active to skip render, got rendered=%v err=%v", rendered, err)
	}

	frames := rec.Recent(nil)
	if len(frames) == 0 {
		t.Fatal("expected recorded frame in probe ring")
	}
	last := frames[len(frames)-1]
	if last.Flags&probe.FrameFlagOverlayActive == 0 {
		t.Fatalf("expected FrameFlagOverlayActive on rendered frame, flags=%v", last.Flags)
	}
	if last.Flags&probe.FrameFlagJank != 0 || rec.JankCount() != 0 {
		t.Fatalf("overlay-active frame should not record jank: flags=%v jankCount=%d", last.Flags, rec.JankCount())
	}

	// Turning overlay off removes FrameFlagOverlayActive on subsequent frames.
	rec.SetOverlay(probe.OverlayOff)
	testCommitSurface(surf, 1, 2, 200, 120, 1, [4]float32{0.2, 0.2, 0.2, 1}, true, func(enc *Encoder) {
		enc.FillRect(geom.RectF{X: 10, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{0.5, 0.8, 1, 1}, 0, scene.KindRect, 0)
	})
	if rendered, err := surf.StepFrame(16*time.Millisecond, 48*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame with overlay off failed: rendered=%v err=%v", rendered, err)
	}
	frames = rec.Recent(nil)
	last = frames[len(frames)-1]
	if last.Flags&probe.FrameFlagOverlayActive != 0 {
		t.Fatalf("expected FrameFlagOverlayActive cleared when overlay off, flags=%v", last.Flags)
	}
	if last.Flags&probe.FrameFlagJank == 0 || rec.JankCount() == 0 {
		t.Fatalf("expected jank recorded after overlay turned off with 1ns budget: flags=%v jankCount=%d", last.Flags, rec.JankCount())
	}
}
