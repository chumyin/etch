package engine

import (
	"fmt"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func TestExplainInputZeroAllocWhenInactive(t *testing.T) {
	t.Setenv("ETCH_DEV", "")
	t.Setenv("ETCH_DEV_CTL", "")
	t.Setenv("ETCH_PROBE_ADDR", "")

	s := NewSurface(SurfaceOptions{
		Now:              func() time.Duration { return 0 },
		NoResidencyTimer: true,
		Callbacks: Callbacks{
			OnEvent: func(_ *Surface, _ input.SurfaceEvent) input.EventOutcome {
				return input.OutcomeHandled
			},
		},
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  320,
		InitialHeight: 200,
		InitialScale:  1,
	})
	if s.dev != nil {
		t.Fatal("expected Surface.dev == nil when dev/ctl inactive")
	}

	evPtr := input.SurfaceEvent{Kind: input.PointerMove, X: 20, Y: 20, Timestamp: time.Millisecond}
	evKey := input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter, Timestamp: 2 * time.Millisecond}
	allocs := testing.AllocsPerRun(20, func() {
		s.DispatchEvent(evPtr)
		s.DispatchEvent(evKey)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs on DispatchEvent when s.dev == nil, got %v", allocs)
	}
	if s.dev != nil {
		t.Fatal("expected Surface.dev to remain nil")
	}
	res := s.DevExplainInput(0)
	if len(res.Events) != 0 {
		t.Fatalf("expected 0 recorded events when inactive, got %d", len(res.Events))
	}
}

func TestExplainInputRingCaptureModalAndCtl(t *testing.T) {
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	rec := probe.NewRecorderMask(probe.MaskDefault)
	srv, err := ctl.StartEnv(rec)
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	now := time.Duration(0)
	s := NewSurface(SurfaceOptions{
		Now:              func() time.Duration { return now },
		NoResidencyTimer: true,
		Callbacks: Callbacks{
			OnEvent: func(_ *Surface, ev input.SurfaceEvent) input.EventOutcome {
				if ev.Kind == input.KeyPressed && ev.Key == input.KeyEnter {
					return input.OutcomeHandled
				}
				return input.OutcomeIgnored
			},
		},
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  320,
		InitialHeight: 200,
		InitialScale:  1,
	})
	if s.dev == nil || s.dev.inputRing == nil {
		t.Fatal("expected s.dev.inputRing allocated when ctl is active")
	}

	// Register parent (10, opaque) and child button (20, non-opaque pressable+focusable+capturable).
	s.Hit().Add(hit.Region{
		NodeID: 10,
		Bounds: geom.RectF{X: 0, Y: 0, W: 320, H: 200},
		Flags:  hit.FlagHoverable | hit.FlagOpaque,
	})
	s.Hit().Add(hit.Region{
		NodeID:     20,
		Bounds:     geom.RectF{X: 10, Y: 10, W: 80, H: 40},
		Flags:      hit.FlagHoverable | hit.FlagPressable | hit.FlagFocusable | hit.FlagCapturable,
		HasHandler: true,
	})
	s.StepFrame(input.SurfaceEvent{Timestamp: 0})

	// 1. PointerDown on child 20 -> captures 20, hits [20, 10].
	now = 10 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 25, Y: 25, Button: 0, Timestamp: now})

	// 2. PointerMove outside child while captured by 20.
	now = 20 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 250, Y: 150, Timestamp: now})

	// 3. PointerUp releases capture, still records CapturedBy == 20.
	now = 30 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 25, Y: 25, Button: 0, Timestamp: now})

	// 4. KeyPressed while node 20 is focused.
	now = 40 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEnter, Timestamp: now})

	// 5. Push a modal above layer 0/zOrder 0 so hits on node 20 (zOrder 0) are blocked.
	s.Router().PushModal(hit.ModalScope{ID: 99, Layer: 0, MinZOrder: 100}, s.Bindings(), s.Motion())
	now = 50 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 25, Y: 25, Button: 0, Timestamp: now})

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var explain ctl.ExplainInputResult
	if err := cl.DoJSON(ctl.CmdInput+" log", &explain); err != nil {
		t.Fatalf("input log: %v", err)
	}
	if len(explain.Events) != 5 {
		t.Fatalf("expected 5 recorded events, got %d: %+v", len(explain.Events), explain.Events)
	}

	ev0 := explain.Events[0]
	if ev0.Seq != 1 || ev0.Kind != "PointerDown" || ev0.TargetNodeID != 20 || ev0.CapturedBy != 20 {
		t.Fatalf("unexpected PointerDown record: %+v", ev0)
	}
	if len(ev0.HitStack) != 2 || ev0.HitStack[0] != 20 || ev0.HitStack[1] != 10 {
		t.Fatalf("unexpected HitStack for PointerDown: %+v", ev0.HitStack)
	}

	ev1 := explain.Events[1]
	if ev1.Kind != "PointerMove" || ev1.CapturedBy != 20 || ev1.TargetNodeID != 20 {
		t.Fatalf("unexpected captured PointerMove record: %+v", ev1)
	}

	ev2 := explain.Events[2]
	if ev2.Kind != "PointerUp" || ev2.CapturedBy != 20 {
		t.Fatalf("unexpected PointerUp record: %+v", ev2)
	}

	ev3 := explain.Events[3]
	if ev3.Kind != "KeyPressed" || ev3.Key != "Enter" || ev3.Outcome != "Handled" || ev3.TargetNodeID != 20 {
		t.Fatalf("unexpected KeyPressed record: %+v", ev3)
	}

	ev4 := explain.Events[4]
	if ev4.Kind != "PointerDown" || ev4.BlockedBy != "modal:99" {
		t.Fatalf("expected modal:99 blocker on blocked PointerDown, got %+v", ev4)
	}

	// Verify ring capacity 32 wraparound and optional limit arg.
	s.Router().PopModal(99)
	for i := range 35 {
		now += time.Millisecond
		s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: float64(15 + i), Y: 20, Timestamp: now})
	}
	var limited ctl.ExplainInputResult
	if err := cl.DoJSON(fmt.Sprintf("%s log --limit 5", ctl.CmdInput), &limited); err != nil {
		t.Fatalf("input log --limit 5: %v", err)
	}
	if len(limited.Events) != 5 {
		t.Fatalf("expected 5 events for limit=5, got %d", len(limited.Events))
	}
	if limited.Events[0].Seq != 36 || limited.Events[4].Seq != 40 {
		t.Fatalf("unexpected seq range for limit=5: %d..%d", limited.Events[0].Seq, limited.Events[4].Seq)
	}

	var full ctl.ExplainInputResult
	if err := cl.DoJSON(ctl.CmdInput+" log", &full); err != nil {
		t.Fatalf("input log full: %v", err)
	}
	if len(full.Events) != inputDiagCap {
		t.Fatalf("expected ring capacity %d, got %d", inputDiagCap, len(full.Events))
	}
	if full.Events[0].Seq != 9 || full.Events[31].Seq != 40 {
		t.Fatalf("unexpected wrapped seq range: %d..%d", full.Events[0].Seq, full.Events[31].Seq)
	}

	// Verify clear resets ring.
	var cleared ctl.ExplainInputResult
	if err := cl.DoJSON(ctl.CmdInput+" log clear", &cleared); err != nil {
		t.Fatalf("input log clear: %v", err)
	}
	if len(cleared.Events) != 0 {
		t.Fatalf("expected 0 events after clear, got %d", len(cleared.Events))
	}
}

func TestParseEnvOverrideArgs(t *testing.T) {
	t.Parallel()
	ov, err := parseEnvOverrideArgs([]string{"Dark", "true", "rtl", "false", "reduce-motion", "true", "scale", "2", "locale=fr-FR"})
	if err != nil {
		t.Fatalf("parseEnvOverrideArgs: %v", err)
	}
	if ov.Dark == nil || !*ov.Dark {
		t.Fatalf("Dark = %v, want true", ov.Dark)
	}
	if ov.RightToLeft == nil || *ov.RightToLeft {
		t.Fatalf("RightToLeft = %v, want false", ov.RightToLeft)
	}
	if ov.ReduceMotion == nil || !*ov.ReduceMotion {
		t.Fatalf("ReduceMotion = %v, want true", ov.ReduceMotion)
	}
	if ov.Scale == nil || *ov.Scale != 2 {
		t.Fatalf("Scale = %v, want 2", ov.Scale)
	}
	if ov.Locale == nil || *ov.Locale != "fr-FR" {
		t.Fatalf("Locale = %v, want fr-FR", ov.Locale)
	}
	if _, err := parseEnvOverrideArgs([]string{"dark", "notabool"}); err == nil {
		t.Fatal("expected error for invalid trailing bool token")
	}
}

func TestStandaloneCtlPixelCommand(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	rec := probe.NewRecorderMask(probe.MaskFrame)
	srv, err := ctl.StartEnv(rec)
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	rt := NewRuntime(RuntimeOptions{Probe: rec, Backend: "software"})
	defer rt.Close()

	s := NewSurface(SurfaceOptions{
		Runtime:          rt,
		Now:              func() time.Duration { return 10 * time.Millisecond },
		NoResidencyTimer: true,
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  160,
		InitialHeight: 120,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, RefreshPeriod: time.Second / 60},
	})
	s.Scene().Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	s.Scene().AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 20, 20, 80, 60, [4]float32{}, 0, scene.PackRGBA8(40, 180, 90, 255)),
	})
	s.Hit().Add(hit.Region{
		NodeID: 55,
		Bounds: geom.RectF{X: 20, Y: 20, W: 80, H: 60},
		Flags:  hit.FlagPressable,
	})
	s.StepFrame(input.SurfaceEvent{Timestamp: 10 * time.Millisecond, RefreshPeriod: time.Second / 60})

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	var res ctl.ExplainPixelResult
	if err := cl.DoJSON(ctl.CmdPixel+" 50 50", &res); err != nil {
		t.Fatalf("pixel 50 50: %v", err)
	}
	if res.RGBA != [4]uint8{40, 180, 90, 255} || res.Hex != "#28B45AFF" {
		t.Fatalf("pixel RGBA/Hex = %v %q, want [40 180 90 255] #28B45AFF", res.RGBA, res.Hex)
	}
	if len(res.Primitives) == 0 || res.Primitives[0].Kind != "rect" {
		t.Fatalf("expected rect primitive at (50,50), got %+v", res.Primitives)
	}
	if len(res.L2HitIDs) == 0 || res.L2HitIDs[0] != 55 {
		t.Fatalf("expected L2HitIDs=[55], got %v", res.L2HitIDs)
	}
}
