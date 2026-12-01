package pacing

import (
	"testing"
	"time"

	"github.com/ekesti/etch/internal/platform"
)

func TestPacerColdWakeAndContinuousMotion(t *testing.T) {
	const refresh = time.Second / 120 // 8.333ms
	p := NewPacer(Config{RefreshPeriod: refresh})

	// First request out of idle is always FrameImmediate (zero VSync wait).
	now := 100 * time.Millisecond
	if got := p.Request(now); got != platform.FrameImmediate {
		t.Fatalf("first Request = %v, want FrameImmediate", got)
	}
	p.BeginFrame(now, refresh)
	p.EndFrame(now + 1200*time.Microsecond)

	// Frame #2 arriving within one refresh engages display pacing.
	now += refresh
	if got := p.Request(now); got != platform.FramePaced {
		t.Fatalf("frame #2 Request = %v, want FramePaced", got)
	}
	p.BeginFrame(now, refresh)
	p.EndFrame(now + 1400*time.Microsecond)

	// After an idle gap >= 2*refresh, next input wakes immediately again.
	now += 3 * refresh
	if got := p.Request(now); got != platform.FrameImmediate {
		t.Fatalf("post-idle Request = %v, want FrameImmediate", got)
	}
	p.BeginFrame(now, refresh)
	if p.ColdWakes() != 2 || p.Frames() != 3 {
		t.Fatalf("ColdWakes=%d Frames=%d, want 2 and 3", p.ColdWakes(), p.Frames())
	}
}

func TestPacerRollingP95AndJITStart(t *testing.T) {
	const refresh = time.Second / 120 // ~8.333ms
	p := NewPacer(Config{RefreshPeriod: refresh, SafetyMargin: time.Millisecond})

	// Feed 30 fast frames (1ms) and 2 slow frames (4ms, 5ms): p95 should reflect 4ms.
	for i := range 30 {
		p.RecordCost(time.Millisecond + time.Duration(i%3)*100*time.Microsecond)
	}
	p.RecordCost(4 * time.Millisecond)
	p.RecordCost(5 * time.Millisecond)

	p95 := p.P95()
	if p95 != 4*time.Millisecond {
		t.Fatalf("P95 = %v, want 4ms", p95)
	}
	// Budget = 4ms + 1ms margin = 5ms (< 85% of 8.33ms = 7.08ms).
	if got := p.JITBudget(); got != 5*time.Millisecond {
		t.Fatalf("JITBudget = %v, want 5ms", got)
	}
	now := 100 * time.Millisecond
	target := now + refresh // 108.333ms
	start := p.JITStart(now, target)
	if want := target - 5*time.Millisecond; start != want {
		t.Fatalf("JITStart = %v, want %v", start, want)
	}

	// Huge outlier gets clamped to 85% of refresh period.
	for range 10 {
		p.RecordCost(20 * time.Millisecond)
	}
	if got, maxB := p.JITBudget(), refresh*85/100; got != maxB {
		t.Fatalf("clamped JITBudget = %v, want %v", got, maxB)
	}

	// Zero-alloc steady-state verification.
	allocs := testing.AllocsPerRun(200, func() {
		_ = p.Request(now)
		p.BeginFrame(now, refresh)
		p.EndFrame(now + 2*time.Millisecond)
		_ = p.JITStart(now, target)
	})
	if allocs != 0 {
		t.Fatalf("Pacer hot path allocs = %.1f, want 0", allocs)
	}
}

func TestResidencyTierTransitions(t *testing.T) {
	r := NewResidency(ResidencyConfig{
		Tier1ADelay: 2500 * time.Millisecond,
		Tier1BDelay: 20 * time.Second,
		HiddenDelay: 500 * time.Millisecond,
	})
	t0 := time.Second
	tier, next, changed := r.MarkActive(t0)
	if tier != platform.ResidencyActive || changed || next != 2500*time.Millisecond {
		t.Fatalf("initial MarkActive = (%v, %v, %v)", tier, next, changed)
	}

	// At +2.5s -> Tier1A, next check in 17.5s.
	tier, next, changed = r.Eval(t0 + 2500*time.Millisecond)
	if tier != platform.ResidencyTier1A || !changed || next != 17500*time.Millisecond {
		t.Fatalf("Tier1A Eval = (%v, %v, %v)", tier, next, changed)
	}

	// At +20s -> Tier1B, nextCheck == 0 (zero idle timers!).
	tier, next, changed = r.Eval(t0 + 20*time.Second)
	if tier != platform.ResidencyTier1B || !changed || next != 0 {
		t.Fatalf("Tier1B Eval = (%v, %v, %v)", tier, next, changed)
	}

	// Activity wakes cleanly back to Active.
	tier, next, changed = r.MarkActive(t0 + 25*time.Second)
	if tier != platform.ResidencyActive || !changed || next != 2500*time.Millisecond {
		t.Fatalf("wake MarkActive = (%v, %v, %v)", tier, next, changed)
	}

	// Occlusion transitions after 500ms grace, then settles with nextCheck == 0.
	tHide := t0 + 26*time.Second
	tier, next, _ = r.SetHidden(true, tHide)
	if tier != platform.ResidencyActive || next != 500*time.Millisecond {
		t.Fatalf("SetHidden(true) immediate = (%v, %v)", tier, next)
	}
	tier, next, changed = r.Eval(tHide + 500*time.Millisecond)
	if tier != platform.ResidencyHidden || !changed || next != 0 {
		t.Fatalf("SetHidden(true) after grace = (%v, %v, %v)", tier, next, changed)
	}

	// LowMemory overrides immediately with nextCheck == 0, and stays sticky across MarkActive.
	tier, next, changed = r.SetLowMemory(true, tHide+time.Second)
	if tier != platform.ResidencyLowMemory || !changed || next != 0 {
		t.Fatalf("SetLowMemory = (%v, %v, %v)", tier, next, changed)
	}
	tier, _, changed = r.MarkActive(tHide + 2*time.Second)
	if tier != platform.ResidencyLowMemory || changed {
		t.Fatalf("MarkActive cleared lowMemory prematurely: (%v, %v)", tier, changed)
	}
	tier, next, changed = r.SetLowMemory(false, tHide+2*time.Second)
	if tier != platform.ResidencyHidden || !changed || next != 0 {
		t.Fatalf("SetLowMemory(false) while hidden = (%v, %v, %v)", tier, next, changed)
	}

	// Unfocused visible window reaches Tier1A faster via UnfocusedTier1ADelay.
	r.SetHidden(false, tHide+3*time.Second)
	r.SetFocused(false, tHide+3*time.Second)
	tier, dl, _ := r.NextDeadline(tHide + 3*time.Second)
	if tier != platform.ResidencyActive || dl != tHide+3*time.Second+1250*time.Millisecond {
		t.Fatalf("unfocused active NextDeadline = (%v, %v), want Active and +1.25s", tier, dl)
	}
	tier, _, changed = r.Eval(tHide + 3*time.Second + 1250*time.Millisecond)
	if tier != platform.ResidencyTier1A || !changed {
		t.Fatalf("unfocused after 1.25s = (%v, %v), want Tier1A/true", tier, changed)
	}
}

func TestPacerMotionActiveAndSampleTimeMonotonicity(t *testing.T) {
	const refresh = time.Second / 120
	p := NewPacer(Config{RefreshPeriod: refresh})
	t0 := 100 * time.Millisecond
	p.BeginFrame(t0, refresh)
	p.SetMotionActive(true)

	// Even past coldGap (e.g., 30fps spring / frame hitch), active motion stays paced.
	if got := p.Request(t0 + 4*refresh); got != platform.FramePaced {
		t.Fatalf("Request during active motion after hitch = %v, want FramePaced", got)
	}
	p.SetMotionActive(false)
	if got := p.Request(t0 + 4*refresh); got != platform.FrameImmediate {
		t.Fatalf("Request after motion stopped = %v, want FrameImmediate", got)
	}

	// SampleTime never regresses when TargetPresent leads input Timestamp.
	s1 := p.SampleTime(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Timestamp: 100 * time.Millisecond, TargetPresent: 116 * time.Millisecond})
	s2 := p.SampleTime(platform.SurfaceEvent{Kind: platform.PointerMove, Timestamp: 112 * time.Millisecond})
	if s1 != 116*time.Millisecond || s2 != 116*time.Millisecond {
		t.Fatalf("SampleTime = (%v, %v), want both 116ms (monotonic clamp)", s1, s2)
	}

	// EventTime never clamps input events to previous frame's future TargetPresent,
	// and never calls nowFn when Timestamp is populated.
	clockCalls := 0
	et := EventTime(platform.SurfaceEvent{Kind: platform.PointerMove, Timestamp: 102 * time.Millisecond}, func() time.Duration {
		clockCalls++
		return 999 * time.Millisecond
	})
	if et != 102*time.Millisecond || clockCalls != 0 {
		t.Fatalf("EventTime = (%v, calls=%d), want (102ms, calls=0)", et, clockCalls)
	}
	etFallback := EventTime(platform.SurfaceEvent{Kind: platform.PointerMove}, func() time.Duration {
		clockCalls++
		return 105 * time.Millisecond
	})
	if etFallback != 105*time.Millisecond || clockCalls != 1 {
		t.Fatalf("EventTime fallback = (%v, calls=%d), want (105ms, calls=1)", etFallback, clockCalls)
	}
}
