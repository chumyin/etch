package motion

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
)

func TestScrollDirectOverscrollLiftVelocity(t *testing.T) {
	const dt120 = time.Second / 120
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})

	sc.ApplyWheelEvent(0, true, input.ScrollPhaseBegan, input.ScrollPhaseNone, 10*time.Millisecond)
	sc.ApplyWheelEvent(-25, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 26*time.Millisecond)
	sc.ApplyWheelEvent(-25, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 42*time.Millisecond)
	sc.ApplyWheelEvent(-25, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 58*time.Millisecond)
	pulled := sc.Offset()
	if pulled >= 0 {
		t.Fatalf("expected negative overscroll offset, got %v", pulled)
	}

	if !sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 66*time.Millisecond) {
		t.Fatal("expected bounceback to activate on finger lift")
	}
	if !sc.Bouncing() || sc.Velocity() >= -50 {
		t.Fatalf("expected bounce with negative release velocity, got bouncing=%v vel=%v", sc.Bouncing(), sc.Velocity())
	}
	for range 120 {
		sc.Step(dt120, false)
	}
	if sc.Active() || sc.Offset() != 0 {
		t.Fatalf("expected settled at 0, got off=%v active=%v", sc.Offset(), sc.Active())
	}
}

func TestScrollMomentumBoundaryCaptureNoInfiniteStretch(t *testing.T) {
	const dt120 = time.Second / 120
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	sc.Snap(30)

	// Momentum approaches boundary and crosses 0.
	sc.ApplyWheelEvent(-15, true, input.ScrollPhaseNone, input.ScrollPhaseChanged, 16*time.Millisecond)
	sc.ApplyWheelEvent(-40, true, input.ScrollPhaseNone, input.ScrollPhaseChanged, 32*time.Millisecond)
	if !sc.Bouncing() {
		t.Fatal("expected boundary hit during momentum to launch bounce-back")
	}
	if sc.Velocity() >= 0 {
		t.Fatalf("expected negative arrival velocity on MinOffset impact, got %v", sc.Velocity())
	}

	// Step and continue feeding outward OS momentum ticks: rubber band must NOT keep stretching indefinitely.
	var minOff float32
	for i := range 60 {
		sc.Step(dt120, false)
		if sc.Offset() < minOff {
			minOff = sc.Offset()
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
		sc.Step(dt120, false)
	}
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseNone, input.ScrollPhaseEnded, 2*time.Second)
	if sc.Active() || sc.Offset() != 0 {
		t.Fatalf("expected bounce-back settled at 0, got off=%v active=%v", sc.Offset(), sc.Active())
	}
}

func TestScrollMomentumAlreadyOverscrolledDoesNotStretch(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	sc.ApplyWheelEvent(-40, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 16*time.Millisecond)
	pulled := sc.Offset()
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 24*time.Millisecond)

	// Outward momentum right after finger lift must not stretch further past pulled.
	for i := range 20 {
		sc.ApplyWheelEvent(-50, true, input.ScrollPhaseNone, input.ScrollPhaseChanged, time.Duration(32+i*8)*time.Millisecond)
	}
	if sc.Offset() < pulled-0.01 {
		t.Fatalf("outward momentum stretched overscroll from %v to %v", pulled, sc.Offset())
	}
}

func TestScrollRapidRegrabCancelsBounceAndClearsVelocity(t *testing.T) {
	const dt60 = time.Second / 60
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	sc.ApplyWheelEvent(-60, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 16*time.Millisecond)
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 24*time.Millisecond)
	sc.Step(dt60, false)
	if !sc.Bouncing() || sc.Velocity() == 0 {
		t.Fatalf("expected active bounce with non-zero velocity, got bouncing=%v vel=%v", sc.Bouncing(), sc.Velocity())
	}
	// Rapid re-grab begins new direct gesture.
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseBegan, input.ScrollPhaseNone, 40*time.Millisecond)
	if sc.Bouncing() || sc.Velocity() != 0 {
		t.Fatalf("expected re-grab to cancel bounce & zero velocity, got bouncing=%v vel=%v", sc.Bouncing(), sc.Velocity())
	}
	// Even without Began, direct delta during bounce cancels bounce & zeroes stale velocity.
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 48*time.Millisecond)
	sc.Step(dt60, false)
	sc.ApplyWheelEvent(5, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 64*time.Millisecond)
	if sc.Bouncing() || sc.Velocity() != 0 {
		t.Fatalf("expected direct delta re-grab to cancel bounce & zero velocity, got bouncing=%v vel=%v", sc.Bouncing(), sc.Velocity())
	}
}

func TestScrollDiscreteWheelReversalAndImmediateOnset(t *testing.T) {
	const dt60 = time.Second / 60
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400})

	if !sc.ApplyWheelEvent(100, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 16*time.Millisecond) {
		t.Fatal("expected discrete wheel to activate smoothing")
	}
	// Immediate onset matching Evil MyGo wheelSlow=100ms: first 16.67ms frame moves ~15.35 DIP of a 100 DIP notch.
	sc.Step(dt60, false)
	afterFirst := sc.Offset()
	wantFirst := float32(100 * (1 - math.Exp(-dt60.Seconds()/0.1)))
	if math.Abs(float64(afterFirst-wantFirst)) > 0.05 {
		t.Fatalf("first frame offset = %v, want ~%v (wheelSlow=100ms)", afterFirst, wantFirst)
	}

	// Reverse wheel mid-flight: must cancel remaining positive travel instead of adding to stale Target=100.
	sc.ApplyWheelEvent(-40, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 32*time.Millisecond)
	if sc.Target() >= afterFirst {
		t.Fatalf("expected reversal target < current offset %v, got target=%v", afterFirst, sc.Target())
	}
	wantTarget := max(afterFirst-40, 0)
	if math.Abs(float64(sc.Target()-wantTarget)) > 0.01 {
		t.Fatalf("reversal target = %v, want %v", sc.Target(), wantTarget)
	}
}

func TestScrollWheelSpringMatchesEvilMyGoCurveAndSettles(t *testing.T) {
	// Reference formula from evil-mygo/ui/wheel_spring.go (wheelSlow=100ms, wheelTake=25ms).
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400})
	if !sc.ApplyWheelEvent(100, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 0) {
		t.Fatal("expected discrete wheel to activate smoothing")
	}

	checkpoints := []struct {
		at   time.Duration
		want float64
	}{
		{16 * time.Millisecond, 100 * (1 - math.Exp(-0.016/0.1))},
		{50 * time.Millisecond, 100 * (1 - math.Exp(-0.050/0.1))},
		{100 * time.Millisecond, 100 * (1 - math.Exp(-0.100/0.1))},
		{200 * time.Millisecond, 100 * (1 - math.Exp(-0.200/0.1))},
	}
	var elapsed time.Duration
	for _, cp := range checkpoints {
		sc.Step(cp.at-elapsed, false)
		elapsed = cp.at
		if diff := math.Abs(float64(sc.Offset()) - cp.want); diff > 0.05 {
			t.Fatalf("at %v: offset=%.4f, want=%.4f (diff=%.4f)", cp.at, sc.Offset(), cp.want, diff)
		}
		if !sc.WheelSmoothing() {
			t.Fatalf("at %v: expected still smoothing", cp.at)
		}
	}

	// Step to settle (<= 0.25 DIP & <= 8 DIP/s).
	for range 120 {
		if !sc.Step(time.Second/120, false) {
			break
		}
	}
	if sc.WheelSmoothing() || sc.Active() || sc.Offset() != 100 || sc.Velocity() != 0 {
		t.Fatalf("expected settled at 100 with vel=0, got off=%v vel=%v active=%v", sc.Offset(), sc.Velocity(), sc.Active())
	}
}

func TestScrollWheelSpringVelocityContinuityAndBounceCarry(t *testing.T) {
	// Rapid same-direction notches preserve velocity continuity and accumulate target.
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400})
	sc.ApplyWheelEvent(100, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 0)
	sc.Step(16*time.Millisecond, false)
	midOff, midVel := sc.Offset(), sc.Velocity()
	if midVel <= 0 {
		t.Fatalf("expected positive velocity mid-glide, got %v", midVel)
	}
	sc.ApplyWheelEvent(100, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 16*time.Millisecond)
	if sc.Target() != 200 {
		t.Fatalf("expected accumulated target=200, got %v", sc.Target())
	}
	wantGlide := (200 - midOff) / 0.1
	if math.Abs(float64(sc.Velocity()-wantGlide)) > 0.5 {
		t.Fatalf("expected glide velocity ~%v after second notch, got %v", wantGlide, sc.Velocity())
	}

	// Wheel notch in same direction as active bounce carries velocity and decays via wheelTake (25ms) without overshoot.
	var bsc ScrollState
	bsc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400})
	bsc.Snap(-20)
	bsc.startBounce()
	bsc.velocity = 1200 // rebounding downward toward 0
	bsc.ApplyWheelEvent(40, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 0)
	if !bsc.WheelSmoothing() || bsc.Bouncing() {
		t.Fatalf("expected bounce to hand off into wheel smoothing, got wheel=%v bouncing=%v", bsc.WheelSmoothing(), bsc.Bouncing())
	}
	// Remaining is 40 (glide=400 < carried=1200, limit=40/0.025=1600), so carried velocity 1200 is kept!
	if math.Abs(float64(bsc.Velocity()-1200)) > 0.5 {
		t.Fatalf("expected carried bounce velocity 1200, got %v", bsc.Velocity())
	}
	// Compare first 16ms step against exact 2-time-constant formula.
	slow, quick := -1/0.1, -1/0.025
	x0, v0 := float64(-40), float64(1200)
	b := (v0 - slow*x0) / (quick - slow)
	a := x0 - b
	wantOff := float32(20 + a*math.Exp(slow*0.016) + b*math.Exp(quick*0.016))
	bsc.Step(16*time.Millisecond, false)
	if math.Abs(float64(bsc.Offset()-wantOff)) > 0.05 {
		t.Fatalf("bounce-carry 16ms offset = %v, want ~%v", bsc.Offset(), wantOff)
	}
	for range 120 {
		bsc.Step(time.Second/120, false)
		if bsc.Offset() > bsc.Target()+0.001 {
			t.Fatalf("wheel spring overshot target %v with offset %v", bsc.Target(), bsc.Offset())
		}
	}

	// Opposing wheel notch during bounce drops old bounce velocity and answers immediately.
	var rsc ScrollState
	rsc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400})
	rsc.Snap(100)
	rsc.AnimateTo(500)
	rsc.Step(16*time.Millisecond, false)
	posBefore := rsc.Offset()
	if rsc.Velocity() <= 0 {
		t.Fatalf("expected positive animation velocity before opposing notch, got %v", rsc.Velocity())
	}
	rsc.ApplyWheelEvent(-40, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 16*time.Millisecond)
	if rsc.Target() >= posBefore || rsc.Velocity() >= 0 {
		t.Fatalf("expected opposing notch to reverse immediately: pos=%v target=%v vel=%v", posBefore, rsc.Target(), rsc.Velocity())
	}

	// Zero-delta discrete event must not cancel an active bounce.
	var zsc ScrollState
	zsc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400})
	zsc.AnimateTo(300)
	if !zsc.ApplyWheelEvent(0, false, input.ScrollPhaseNone, input.ScrollPhaseNone, 0) || !zsc.Bouncing() {
		t.Fatalf("expected zero-delta discrete event to preserve active bounce, got bouncing=%v", zsc.Bouncing())
	}
}

func TestScrollPreciseCatchBouncePreservesGestureVelocityHandoff(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	sc.ApplyWheelEvent(-60, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 16*time.Millisecond)
	sc.ApplyWheelEvent(0, true, input.ScrollPhaseEnded, input.ScrollPhaseNone, 24*time.Millisecond)
	for range 30 {
		sc.Step(time.Second/60, false)
		if sc.Velocity() > 0 {
			break
		}
	}
	if !sc.Bouncing() || sc.Velocity() <= 0 {
		t.Fatalf("expected active positive bounce velocity, got bouncing=%v vel=%v", sc.Bouncing(), sc.Velocity())
	}
	priorVel := sc.Velocity()
	// Catch bounce mid-return moving in the same direction (without Began).
	offBefore := sc.Offset()
	sc.ApplyWheelEvent(2, true, input.ScrollPhaseChanged, input.ScrollPhaseNone, 50*time.Millisecond)
	if sc.Bouncing() || sc.Velocity() != 0 {
		t.Fatalf("expected direct touch catch to clear active bounce & spring velocity, got bouncing=%v vel=%v", sc.Bouncing(), sc.Velocity())
	}
	// gestVel should blend prior bounce velocity instead of cold-jumping to inst = dOff*60.
	inst := (sc.Offset() - offBefore) * 60
	wantGest := priorVel + (inst-priorVel)*0.5
	if math.Abs(float64(sc.gestVel-wantGest)) > 0.5 {
		t.Fatalf("gestVel = %v, want blended %v (prior=%v inst=%v)", sc.gestVel, wantGest, priorVel, inst)
	}
	if !sc.hasEventTime || sc.lastEventTime != 50*time.Millisecond {
		t.Fatalf("expected hasEventTime=true at 50ms, got %v %v", sc.hasEventTime, sc.lastEventTime)
	}
}

func TestScrollAnimateToSpecHonorsSpring(t *testing.T) {
	const dt120 = time.Second / 120
	var fast, slow ScrollState
	spec := ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400}
	fast.Configure(spec)
	slow.Configure(spec)

	fast.AnimateToSpec(400, SpringSpec{Stiffness: 600, Damping: 48, Mass: 1})
	slow.AnimateToSpec(400, SpringSpec{Stiffness: 80, Damping: 18, Mass: 1})
	for range 12 {
		fast.Step(dt120, false)
		slow.Step(dt120, false)
	}
	if !(fast.Offset() > slow.Offset()+80) {
		t.Fatalf("expected stiff spring to lead gentle spring significantly, got fast=%v slow=%v", fast.Offset(), slow.Offset())
	}

	// Instant spec snaps immediately.
	slow.AnimateToSpec(250, SpringSpec{Instant: true})
	if slow.Active() || slow.Offset() != 250 {
		t.Fatalf("expected Instant AnimateToSpec to snap to 250, got off=%v active=%v", slow.Offset(), slow.Active())
	}
}
