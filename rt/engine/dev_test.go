package engine

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func TestSurfaceDevZeroOverheadWhenInactive(t *testing.T) {
	s := NewSurface(SurfaceOptions{
		Now:              func() time.Duration { return 0 },
		NoResidencyTimer: true,
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  320,
		InitialHeight: 200,
		InitialScale:  1,
	})
	if s.dev != nil {
		t.Fatal("expected Surface.dev == nil when dev mode / ctl is inactive")
	}
	s.StepFrame(input.SurfaceEvent{Timestamp: 16 * time.Millisecond})
	if s.dev != nil {
		t.Fatal("expected Surface.dev to stay nil after normal StepFrame")
	}
}

func TestSurfaceDevMotionScalePauseStepAndEnvOverrides(t *testing.T) {
	now := time.Duration(0)
	s := NewSurface(SurfaceOptions{
		Now:              func() time.Duration { return now },
		NoResidencyTimer: true,
	})
	defer s.Detach()

	var envHistory []input.Env
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  320,
		InitialHeight: 200,
		InitialScale:  1,
		InitialEnv: input.Env{
			Scale:  1,
			Locale: "en-US",
		},
	})
	s.cb.OnEnvChanged = func(_ *Surface, env input.Env, _ input.EnvMask) {
		envHistory = append(envHistory, env)
	}

	// Mount a tween track to observe scaled / paused progression (staying under maxFrameDT=50ms per step).
	tid := s.Motion().AddTween(motion.TweenSpec{Duration: 100 * time.Millisecond}, 0, 100, nil)
	s.SetMotionTimeScale(0.5)
	s.StepFrame(input.SurfaceEvent{Timestamp: 0})
	now = 40 * time.Millisecond
	s.StepFrame(input.SurfaceEvent{Timestamp: now})
	valHalf, _ := s.Motion().Value(tid)
	if valHalf <= 0 || valHalf >= 35 {
		t.Fatalf("at 0.5x over 40ms expected ~20, got %.2f", valHalf)
	}

	// Pause, advance real clock, and confirm track freezes until StepMotion.
	s.SetMotionPaused(true)
	now = 120 * time.Millisecond
	s.StepFrame(input.SurfaceEvent{Timestamp: now})
	valPaused, _ := s.Motion().Value(tid)
	if valPaused != valHalf {
		t.Fatalf("paused motion moved: %.2f -> %.2f", valHalf, valPaused)
	}

	s.StepMotion(25 * time.Millisecond)
	s.StepFrame(input.SurfaceEvent{Timestamp: now})
	valStepped, _ := s.Motion().Value(tid)
	if valStepped <= valPaused {
		t.Fatalf("StepMotion did not advance motion: %.2f -> %.2f", valPaused, valStepped)
	}

	// Env overrides & ClearEnvOverrides.
	dark := true
	rtl := true
	reduce := true
	s.SetEnvOverride(EnvOverride{Dark: &dark, RightToLeft: &rtl, ReduceMotion: &reduce})
	if !s.env.Dark || !s.env.RightToLeft || !s.env.Preferences.ReduceMotion {
		t.Fatalf("env overrides did not apply: %+v", s.env)
	}
	if len(envHistory) == 0 {
		t.Fatal("expected OnEnvChanged notification on SetEnvOverride")
	}
	s.ClearEnvOverrides()
	if s.env.Dark || s.env.RightToLeft || s.env.Preferences.ReduceMotion {
		t.Fatalf("ClearEnvOverrides did not restore raw env: %+v", s.env)
	}
}

func TestSurfaceDevTraceAndDebugRectsOverlay(t *testing.T) {
	now := time.Duration(0)
	var seenEvents int
	s := NewSurface(SurfaceOptions{
		Now:              func() time.Duration { return now },
		NoResidencyTimer: true,
		Callbacks: Callbacks{
			OnEvent: func(_ *Surface, ev input.SurfaceEvent) input.EventOutcome {
				if ev.Kind == input.PointerDown {
					seenEvents++
				}
				return input.OutcomeHandled
			},
		},
	})
	defer s.Detach()
	s.AttachTarget(SurfaceTarget{
		InitialWidth:  200,
		InitialHeight: 120,
		InitialScale:  1,
	})

	s.StartTrace()
	now = 10 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 25, Y: 30, Timestamp: now})
	now = 30 * time.Millisecond
	s.DispatchEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 25, Y: 30, Timestamp: now})
	tr := s.StopTrace()
	if len(tr) != 2 || tr[0].OffsetNS != 0 || tr[1].OffsetNS != 20*1e6 {
		t.Fatalf("unexpected trace capture: %+v", tr)
	}

	s.ReplayTrace(tr)
	if seenEvents != 2 {
		t.Fatalf("expected 2 PointerDown events after ReplayTrace, got %d", seenEvents)
	}

	// Verify DebugRects render even when global overlay is OverlayOff, and clean up when cleared.
	s.SetDebugRects([]DebugRect{{Rect: geom.RectF{X: 10, Y: 10, W: 40, H: 20}}})
	s.StepFrame(input.SurfaceEvent{Timestamp: 40 * time.Millisecond})
	if !s.overlay.active() || s.overlay.primCount() == 0 {
		t.Fatal("expected probe overlay chunk active for DebugRects")
	}

	s.SetDebugRects(nil)
	s.StepFrame(input.SurfaceEvent{Timestamp: 56 * time.Millisecond})
	if s.overlay.active() {
		t.Fatal("expected probe overlay chunk freed after clearing DebugRects")
	}

	// Verify ctl auto-registration when StartEnv is active.
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	rec := probe.NewRecorderMask(probe.MaskDefault)
	srv, err := ctl.StartEnv(rec)
	if err != nil {
		t.Fatalf("StartEnv failed: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	s2 := NewSurface(SurfaceOptions{NoResidencyTimer: true})
	s2.AttachTarget(SurfaceTarget{InitialWidth: 160, InitialHeight: 100, InitialScale: 1})
	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer cl.Close()
	if resp, err := cl.Command("env set dark rtl"); err != nil || !resp.OK || !s2.env.Dark || !s2.env.RightToLeft {
		t.Fatalf("ctl env set failed: err=%v resp=%+v env=%+v", err, resp, s2.env)
	}
	if resp, err := cl.Command("motion scale 0.25"); err != nil || !resp.OK {
		t.Fatalf("ctl motion scale failed: err=%v resp=%+v", err, resp)
	}
	if st := s2.MotionClockState(); st.TimeScale != 0.25 {
		t.Fatalf("expected TimeScale=0.25 via ctl, got %+v", st)
	}
	s2.Detach()
}
