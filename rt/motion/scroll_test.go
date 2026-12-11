package motion

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
)

func TestScrollDirectOverscrollLiftVelocity(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})

	sc.ApplyWheelEvent(0, true, input.ScrollPhaseBegan, input.ScrollPhaseNone, 10*time.Millisecond)
	sc.ApplyWheelEvent(-25, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 26*time.Millisecond)
	sc.ApplyWheelEvent(-25, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 42*time.Millisecond)
	sc.ApplyWheelEvent(-25, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 58*time.Millisecond)
	pulled := sc.Offset
	if pulled >= 0 {
		t.Fatalf("expected negative overscroll offset, got %v", pulled)
	}

	if !sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 66*time.Millisecond) {
		t.Fatal("expected bounceback to activate on finger lift")
	}
	if !sc.Bouncing || sc.Velocity >= -50 {
		t.Fatalf("expected bounce with negative release velocity, got bouncing=%v vel=%v", sc.Bouncing, sc.Velocity)
	}
	for range 120 {
		sc.Step(1.0/120.0, false)
	}
	if sc.Active() || sc.Offset != 0 {
		t.Fatalf("expected settled at 0, got off=%v active=%v", sc.Offset, sc.Active())
	}
}

func TestScrollMomentumBoundaryCaptureNoInfiniteStretch(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	sc.Offset = 30
	sc.Target = 30

	// Momentum approaches boundary and crosses 0.
	sc.ApplyWheelEvent(-15, true, input.ScrollPhaseNone, input.ScrollPhaseChanged, 16*time.Millisecond)
	sc.ApplyWheelEvent(-40, true, input.ScrollPhaseNone, input.ScrollPhaseChanged, 32*time.Millisecond)
	if !sc.Bouncing {
		t.Fatal("expected boundary hit during momentum to launch bounce-back")
	}
	if sc.Velocity >= 0 {
		t.Fatalf("expected negative arrival velocity on MinOffset impact, got %v", sc.Velocity)
	}

	// Step and continue feeding outward OS momentum ticks: rubber band must NOT keep stretching indefinitely.
	var minOff float32
	for i := range 60 {
		sc.Step(1.0/120.0, false)
		if sc.Offset < minOff {
			minOff = sc.Offset
		}
		sc.ApplyWheelEvent(-35, true, input.ScrollPhaseNone, input.ScrollPhaseChanged, time.Duration(48+i*8)*time.Millisecond)
	}
	if minOff >= 0 {
		t.Fatalf("expected visible elastic overshoot past 0 on momentum hit, got minOff=%v", minOff)
	}
	lim := float32(sc.overscrollLim())
	if -minOff > lim {
		t.Fatalf("overshoot %v exceeded limit %v", -minOff, lim)
	}
	// Bounce should already be recovering/settled despite continued momentum events.
	for range 120 {
		sc.Step(1.0/120.0, false)
	}
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseNone, input.ScrollPhaseEnded, 2*time.Second)
	if sc.Active() || sc.Offset != 0 {
		t.Fatalf("expected bounce-back settled at 0, got off=%v active=%v", sc.Offset, sc.Active())
	}
}

func TestScrollMomentumAlreadyOverscrolledDoesNotStretch(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	sc.ApplyWheelEvent(-40, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 16*time.Millisecond)
	pulled := sc.Offset
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 24*time.Millisecond)

	// Outward momentum right after finger lift must not stretch further past pulled.
	for i := range 20 {
		sc.ApplyWheelEvent(-50, true, input.ScrollPhaseNone, input.ScrollPhaseChanged, time.Duration(32+i*8)*time.Millisecond)
	}
	if sc.Offset < pulled-0.01 {
		t.Fatalf("outward momentum stretched overscroll from %v to %v", pulled, sc.Offset)
	}
}

func TestScrollRapidRegrabCancelsBounceAndClearsVelocity(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	sc.ApplyWheelEvent(-60, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 16*time.Millisecond)
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 24*time.Millisecond)
	sc.Step(1.0/60.0, false)
	if !sc.Bouncing || sc.Velocity == 0 {
		t.Fatalf("expected active bounce with non-zero velocity, got bouncing=%v vel=%v", sc.Bouncing, sc.Velocity)
	}
	// Rapid re-grab begins new direct gesture.
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseBegan, input.ScrollPhaseNone, 40*time.Millisecond)
	if sc.Bouncing || sc.Velocity != 0 {
		t.Fatalf("expected re-grab to cancel bounce & zero velocity, got bouncing=%v vel=%v", sc.Bouncing, sc.Velocity)
	}
	// Even without Began, direct delta during bounce cancels bounce & zeroes stale velocity.
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 48*time.Millisecond)
	sc.Step(1.0/60.0, false)
	sc.ApplyWheelEvent(5, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 64*time.Millisecond)
	if sc.Bouncing || sc.Velocity != 0 {
		t.Fatalf("expected direct delta re-grab to cancel bounce & zero velocity, got bouncing=%v vel=%v", sc.Bouncing, sc.Velocity)
	}
}

func TestScrollRetiredFlingingNeverSpinsActive(t *testing.T) {
	var sc ScrollState
	sc.Flinging = true
	if sc.Active() {
		t.Fatal("retired Flinging flag must never keep ScrollState.Active() spinning")
	}
}

func TestScrollDiscreteWheelReversalAndImmediateOnset(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400})

	if !sc.ApplyWheelEvent(100, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 16*time.Millisecond) {
		t.Fatal("expected discrete wheel to activate smoothing")
	}
	// Immediate onset: first 16.67ms frame moves briskly (>20 DIP of 100 DIP notch).
	sc.Step(1.0/60.0, false)
	afterFirst := sc.Offset
	if afterFirst < 20 || afterFirst >= 100 {
		t.Fatalf("expected crisp immediate-onset first frame in [20, 100), got %v", afterFirst)
	}

	// Reverse wheel mid-flight: must cancel remaining positive travel instead of adding to stale Target=100.
	sc.ApplyWheelEvent(-40, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 32*time.Millisecond)
	if sc.Target >= afterFirst {
		t.Fatalf("expected reversal target < current offset %v, got target=%v", afterFirst, sc.Target)
	}
	wantTarget := max(afterFirst-40, 0)
	if math.Abs(float64(sc.Target-wantTarget)) > 0.01 {
		t.Fatalf("reversal target = %v, want %v", sc.Target, wantTarget)
	}
}

func TestScrollAnimateToSpecHonorsSpring(t *testing.T) {
	var fast, slow ScrollState
	spec := ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400}
	fast.Configure(spec)
	slow.Configure(spec)

	fast.AnimateToSpec(400, SpringSpec{Stiffness: 600, Damping: 48, Mass: 1})
	slow.AnimateToSpec(400, SpringSpec{Stiffness: 80, Damping: 18, Mass: 1})
	for range 12 {
		fast.Step(1.0/120.0, false)
		slow.Step(1.0/120.0, false)
	}
	if !(fast.Offset > slow.Offset+80) {
		t.Fatalf("expected stiff spring to lead gentle spring significantly, got fast=%v slow=%v", fast.Offset, slow.Offset)
	}

	// Instant spec snaps immediately.
	slow.AnimateToSpec(250, SpringSpec{Instant: true})
	if slow.Active() || slow.Offset != 250 {
		t.Fatalf("expected Instant AnimateToSpec to snap to 250, got off=%v active=%v", slow.Offset, slow.Active())
	}
}
