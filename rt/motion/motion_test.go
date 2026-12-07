package motion

import (
	"github.com/ekesti/etch/sys/input"
	"math"
	"testing"
	"time"
)

func TestSpringPhysicsRetargetAndSettle(t *testing.T) {
	t.Parallel()
	m := NewManager()
	settled := false
	id := m.AddSpring(SpringSnappy, 0, 100, func() { settled = true })
	if !m.IsActive(id) {
		t.Fatal("expected new spring to be active")
	}

	now := time.Duration(0)
	for range 20 {
		now += 8 * time.Millisecond
		m.Step(now, false)
	}
	vMid, ok := m.Value(id)
	if !ok || vMid <= 10 || vMid >= 100 {
		t.Fatalf("unexpected midpoint value %v (ok=%v)", vMid, ok)
	}
	if vel, ok := m.SpringVelocity(id); !ok || vel <= 0 {
		t.Fatalf("expected positive spring velocity mid-flight, got vel=%v ok=%v", vel, ok)
	}

	// Late-turn reversal back toward 0 preserves stability and triggers OnSettle only once complete.
	if !m.SetSpringTarget(id, 0, nil, nil) {
		t.Fatal("SetSpringTarget returned false")
	}
	for range 200 {
		now += 8 * time.Millisecond
		act, _ := m.Step(now, false)
		if act == 0 {
			break
		}
	}
	if vel, ok := m.SpringVelocity(id); !ok || vel != 0 {
		t.Fatalf("expected settled spring velocity == 0, got vel=%v ok=%v", vel, ok)
	}
	if _, ok := m.SpringVelocity(TrackID{Kind: TrackSpring, Slot: 9999}); ok {
		t.Fatal("expected SpringVelocity on invalid TrackID to return false")
	}
	vEnd, _ := m.Value(id)
	if math.Abs(float64(vEnd)) > 0.01 {
		t.Fatalf("spring failed to settle at 0, got %v", vEnd)
	}
	if !settled {
		t.Fatal("expected OnSettle callback to fire once settled")
	}

	// Re-entrancy test: OnSettle creating/modifying another spring inside Step.
	var chained TrackID
	first := m.AddSpring(SpringSnappy, 0, 1, func() {
		chained = m.AddSpring(SpringGentle, 0, 50, nil)
	})
	act, _ := m.Step(now+8*time.Millisecond, true) // ReducedMotion snaps first immediately
	if !m.IsActive(chained) || act != 1 {
		t.Fatalf("re-entrant OnSettle chain failed: active=%d chainedActive=%v", act, m.IsActive(chained))
	}
	_ = first
}

func TestTweenBezierDelayReverseAndReducedMotion(t *testing.T) {
	t.Parallel()
	m := NewManager()
	done := false
	tw := m.AddTween(TweenSpec{
		Duration: 100 * time.Millisecond,
		Delay:    20 * time.Millisecond,
		Bezier:   EaseStandard,
		Repeat:   1,
		Reverse:  true,
	}, 10, 110, func() { done = true })

	now := time.Duration(0)
	m.Step(now, false)
	now += 10 * time.Millisecond
	m.Step(now, false)
	if v, _ := m.Value(tw); v != 10 {
		t.Fatalf("during delay value=%v, want 10", v)
	}

	now += 60 * time.Millisecond // elapsed=70ms (50ms into cycle 0)
	m.Step(now, false)
	if v, _ := m.Value(tw); v <= 10 || v >= 110 {
		t.Fatalf("mid-forward value=%v", v)
	}

	// Finish cycle 0 + reverse cycle 1 -> back at 10.
	for range 20 {
		now += 20 * time.Millisecond
		m.Step(now, false)
	}
	if v, _ := m.Value(tw); math.Abs(float64(v-10)) > 0.01 || !done || m.IsActive(tw) {
		t.Fatalf("expected reverse repeat settle at 10, got v=%v done=%v active=%v", v, done, m.IsActive(tw))
	}

	// ReducedMotion snaps non-reverse tween immediately.
	tw2 := m.AddTween(TweenSpec{Duration: time.Second, Bezier: EaseOutCubic}, 0, 200, nil)
	m.Step(now+16*time.Millisecond, true)
	if v, _ := m.Value(tw2); v != 200 || m.IsActive(tw2) {
		t.Fatalf("ReducedMotion tween v=%v active=%v, want 200/false", v, m.IsActive(tw2))
	}
}

func TestScrollPhysicsRubberBandMomentumAndSnapPoints(t *testing.T) {
	t.Parallel()
	m := NewManager()
	sc := m.AddScroll(ScrollSpec{
		MinOffset:    0,
		MaxOffset:    500,
		ViewportSize: 200,
		SnapInterval: 100,
	}, 0)

	// Pull past MinOffset=0 -> rubber band dampens overscroll.
	m.ApplyScroll(sc, -100, input.ScrollPhaseBegan, true, 0.016, nil)
	vPull, _ := m.Value(sc)
	if vPull >= 0 || vPull <= -100 {
		t.Fatalf("rubber band should dampen -100 pull within (-100, 0), got %v", vPull)
	}

	// End drag -> spring returns smoothly to 0.
	m.ApplyScroll(sc, 0, input.ScrollPhaseEnded, true, 0.016, nil)
	now := time.Duration(0)
	for range 120 {
		now += 16 * time.Millisecond
		m.Step(now, false)
	}
	if vEnd, _ := m.Value(sc); math.Abs(float64(vEnd)) > 0.25 {
		t.Fatalf("expected rubber band return to 0, got %v", vEnd)
	}

	// Flick forward inside bounds -> lands on a multiple of SnapInterval=100.
	m.ApplyScroll(sc, 24, input.ScrollPhaseBegan, true, 0.016, nil)
	m.ApplyScroll(sc, 24, input.ScrollPhaseChanged, true, 0.016, nil)
	m.ApplyScroll(sc, 20, input.ScrollPhaseEnded, true, 0.016, nil)
	for range 240 {
		now += 16 * time.Millisecond
		act, _ := m.Step(now, false)
		if act == 0 {
			break
		}
	}
	vSnap, _ := m.Value(sc)
	mod := math.Mod(float64(vSnap), 100)
	if mod > 0.5 && math.Abs(100-mod) > 0.5 {
		t.Fatalf("expected snap onto multiple of 100, got %v", vSnap)
	}
}

func TestTier3StepperAndInvalidInputs(t *testing.T) {
	t.Parallel()
	m := NewManager()
	ticks := 0
	var sid StepperID
	sid = m.AddStepper(func(dt, now time.Duration) bool {
		ticks++
		return ticks < 3
	})
	if sid.Slot == 0 {
		t.Fatal("expected valid stepper slot")
	}
	now := time.Duration(0)
	for range 5 {
		now += 16 * time.Millisecond
		m.Step(now, false)
	}
	if ticks != 3 || m.ActiveCount() != 0 {
		t.Fatalf("ticks=%d active=%d, want 3 and 0", ticks, m.ActiveCount())
	}

	// NaN values sanitize safely without infecting physics.
	nan := float32(math.NaN())
	sp := m.AddSpring(SpringSpec{}, nan, nan, nil)
	m.Step(now+16*time.Millisecond, false)
	if v, _ := m.Value(sp); math.IsNaN(float64(v)) {
		t.Fatalf("NaN leaked into spring value: %v", v)
	}
}

func TestMotionAuditHardening(t *testing.T) {
	t.Parallel()
	m := NewManager()
	now := time.Duration(0)

	// 1. High stiffness / light mass spring stays stable (no RK4 blowup / Inf / NaN).
	stiff := m.AddSpring(SpringSpec{Stiffness: 500000, Damping: 1000, Mass: 0.001}, 0, 100, nil)
	for range 40 {
		now += 16 * time.Millisecond
		m.Step(now, false)
	}
	vStiff, _ := m.Value(stiff)
	if math.IsNaN(float64(vStiff)) || math.IsInf(float64(vStiff), 0) || math.Abs(float64(vStiff-100)) > 1 {
		t.Fatalf("stiff RK4 spring blew up: v=%v active=%v", vStiff, m.IsActive(stiff))
	}

	// 2. Rubber-band dragging past bounds stays strictly monotonic.
	sc := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 300, ViewportSize: 200}, 0)
	prev := float32(0)
	for range 15 {
		m.ApplyScroll(sc, -30, input.ScrollPhaseChanged, true, 0.016, nil)
		cur, _ := m.Value(sc)
		if cur >= prev {
			t.Fatalf("rubber band moved backward: prev=%v cur=%v", prev, cur)
		}
		prev = cur
	}

	// 3. Shrinking scroll bounds mid-snap settles without oscillating forever.
	m.SetScrollOffset(sc, 250)
	m.ApplyScroll(sc, 40, input.ScrollPhaseChanged, true, 0.016, nil)
	m.ApplyScroll(sc, 40, input.ScrollPhaseEnded, true, 0.016, nil)
	m.SetScrollBounds(sc, 0, 260, 200)
	for range 200 {
		now += 16 * time.Millisecond
		if act, _ := m.Step(now, false); act == 0 {
			break
		}
	}
	if m.IsActive(sc) {
		t.Fatal("scroll track stayed oscillating after SetScrollBounds shrink")
	}

	// 4. Re-entrant AddStepper / RemoveStepper during Step does not corrupt slots.
	var s1 StepperID
	s2Ticks := 0
	s1 = m.AddStepper(func(dt, _ time.Duration) bool {
		m.RemoveStepper(s1)
		_ = m.AddStepper(func(dt, _ time.Duration) bool {
			s2Ticks++
			return false
		})
		return false
	})
	act, _ := m.Step(now+16*time.Millisecond, false)
	if act < 1 {
		t.Fatalf("expected s2 still active after re-entrant swap, act=%d", act)
	}
	m.Step(now+32*time.Millisecond, false)
	if s2Ticks != 1 {
		t.Fatalf("expected re-entrant s2 to execute once, got %d", s2Ticks)
	}

	// 5. Repeat == math.MaxInt & NaN bezier never overflow or emit NaN.
	nan := float32(math.NaN())
	twInf := m.AddTween(TweenSpec{
		Duration: 100 * time.Millisecond,
		Repeat:   math.MaxInt,
		Bezier:   [4]float32{nan, 0.2, nan, 1},
	}, 0, 50, nil)
	m.Step(now+80*time.Millisecond, false)
	vTw, _ := m.Value(twInf)
	if !m.IsActive(twInf) || math.IsNaN(float64(vTw)) {
		t.Fatalf("max Repeat tween overflowed or NaN: active=%v v=%v", m.IsActive(twInf), vTw)
	}
}

func TestMotionActiveCountInvariant(t *testing.T) {
	t.Parallel()
	m := NewManager()
	check := func(ctx string) {
		t.Helper()
		if got, want := m.ActiveCount(), m.recountActive(); got != want {
			t.Fatalf("%s: ActiveCount()=%d != recountActive()=%d", ctx, got, want)
		}
	}
	check("empty")

	// Springs: immediate settle, active, retarget, snap, release.
	sIdle := m.AddSpring(SpringSnappy, 10, 10, nil)
	check("AddSpring idle")
	sAct := m.AddSpring(SpringSnappy, 0, 100, nil)
	check("AddSpring active")
	m.SetSpringTarget(sIdle, 50, nil, nil)
	check("SetSpringTarget wake")
	m.SetSpringValue(sIdle, 25)
	check("SetSpringValue snap")
	m.SetSpringTarget(sAct, 0, nil, nil) // immediate settle if at 0 with 0 vel
	check("SetSpringTarget settle immediately")
	m.SetSpringTarget(sAct, 100, nil, nil)
	check("SetSpringTarget reactivate")

	// Tweens: immediate settle, delayed, retarget to 0, release.
	twZero := m.AddTween(TweenSpec{}, 0, 10, nil)
	check("AddTween zero")
	twAct := m.AddTween(TweenSpec{Duration: 40 * time.Millisecond}, 0, 100, nil)
	check("AddTween active")
	m.RetargetTween(twZero, TweenSpec{Duration: 40 * time.Millisecond}, 50, nil)
	check("RetargetTween wake")
	m.RetargetTween(twZero, TweenSpec{}, 50, nil)
	check("RetargetTween immediate settle")

	// Scrolls: bounds, phases, coast, snap, release.
	sc := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 100}, 0)
	check("AddScroll")
	m.SetScrollBounds(sc, 0, 400, 100)
	check("SetScrollBounds idle")
	m.ApplyScroll(sc, -10, input.ScrollPhaseBegan, true, 0.008, nil)
	check("ApplyScroll began")
	m.ApplyScroll(sc, -5, input.ScrollPhaseChanged, true, 0.008, nil)
	check("ApplyScroll changed")
	m.SetScrollBounds(sc, 0, 300, 100)
	check("SetScrollBounds active")
	m.ApplyScroll(sc, 0, input.ScrollPhaseEnded, true, 0.008, nil)
	check("ApplyScroll ended overscroll bounce")
	m.SetScrollOffset(sc, 0)
	check("SetScrollOffset snap")
	m.ApplyScroll(sc, 50, input.ScrollPhaseNone, false, 0.016, nil)
	check("ApplyScroll discrete")

	// Steppers: self-remove + return false.
	var selfID StepperID
	selfID = m.AddStepper(func(_, _ time.Duration) bool {
		m.RemoveStepper(selfID)
		return true
	})
	check("AddStepper self-remove")
	m.AddStepper(func(_, _ time.Duration) bool { return false })
	check("AddStepper one-shot")
	keepID := m.AddStepper(func(_, _ time.Duration) bool { return true })
	check("AddStepper persistent")

	// Step through settling & OnSettle re-entrancy.
	sChain := m.AddSpring(SpringSnappy, 0, 10, func() {
		m.AddSpring(SpringGentle, 0, 20, nil)
	})
	_ = sChain
	check("AddSpring chain")

	now := time.Duration(0)
	for i := range 250 {
		now += 8 * time.Millisecond
		act, _ := m.Step(now, false)
		check("after Step")
		if i == 5 {
			m.RemoveStepper(keepID)
			check("after RemoveStepper")
		}
		if act == 0 {
			break
		}
	}
	if m.ActiveCount() != 0 {
		t.Fatalf("expected all finite tracks settled, got ActiveCount=%d", m.ActiveCount())
	}

	m.Release(sAct)
	m.Release(twAct)
	m.Release(sc)
	check("after Release")
	m.AddSpring(SpringSnappy, 0, 100, nil)
	m.Reset()
	check("after Reset")
}

func TestMotionReduceMotionSnapSeqPendingSettleAndAnimateScrollTo(t *testing.T) {
	t.Parallel()
	m := NewManager()
	settledSp := false
	sp := m.AddSpring(SpringSnappy, 10, 10, func() { settledSp = true })
	if m.PendingSettleCount() != 1 {
		t.Fatalf("expected PendingSettleCount()=1 for immediate-settle spring, got %d", m.PendingSettleCount())
	}
	snap0 := m.SnapSeq()
	m.Step(time.Millisecond, false)
	if !settledSp || m.PendingSettleCount() != 0 {
		t.Fatalf("expected Step to drain immediate-settle callback, settled=%v pending=%d", settledSp, m.PendingSettleCount())
	}

	// Retarget settled spring and step under reducedMotion: snapSeq must increment even though Step settled in 1 step.
	m.SetSpringTarget(sp, 80, nil, nil)
	snapBefore := m.SnapSeq()
	act, chg := m.Step(20*time.Millisecond, true)
	if act != 0 || !chg {
		t.Fatalf("expected reducedMotion single-step settle: act=%d chg=%v", act, chg)
	}
	if m.SnapSeq() <= snapBefore {
		t.Fatalf("expected SnapSeq increment on Step settle: %d -> %d (snap0=%d)", snapBefore, m.SnapSeq(), snap0)
	}

	// AnimateScrollTo smooth scroll + ReduceMotion snap + onSettle callback.
	sc := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400}, 0)
	var scSettled bool
	if !m.AnimateScrollTo(sc, 320, func() { scSettled = true }) {
		t.Fatal("AnimateScrollTo returned false")
	}
	m.Step(40*time.Millisecond, false)
	v, _ := m.Value(sc)
	if v <= 0 || v >= 320 {
		t.Fatalf("expected smooth scroll progress between 0 and 320, got %v", v)
	}
	m.Step(60*time.Millisecond, true)
	v, _ = m.Value(sc)
	if v != 320 || !scSettled {
		t.Fatalf("expected reducedMotion AnimateScrollTo snap to 320 and settle callback, v=%v settled=%v", v, scSettled)
	}

	// Calling AnimateScrollTo when already at target schedules immediate onSettle in PendingSettleCount().
	var atTarget bool
	m.AnimateScrollTo(sc, 320, func() { atTarget = true })
	if m.PendingSettleCount() != 1 {
		t.Fatalf("expected PendingSettleCount=1 at target, got %d", m.PendingSettleCount())
	}
	m.Step(80*time.Millisecond, false)
	if !atTarget {
		t.Fatal("expected immediate-at-target onSettle to fire on next Step")
	}
}

func BenchmarkMotion100Springs(b *testing.B) {
	m := NewManager()
	ids := make([]TrackID, 100)
	for i := range ids {
		ids[i] = m.AddSpring(SpringSnappy, 0, float32(100+i), nil)
	}
	now := time.Duration(0)
	b.ReportAllocs()
	for b.Loop() {
		now += 8 * time.Millisecond
		act, _ := m.Step(now, false)
		if act == 0 {
			for i, id := range ids {
				m.SetSpringValue(id, 0)
				m.SetSpringTarget(id, float32(100+i), nil, nil)
			}
		}
	}
}

func BenchmarkMotionScrollCoast(b *testing.B) {
	m := NewManager()
	sc := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 100000, ViewportSize: 800}, 0)
	m.ApplyScroll(sc, 100, input.ScrollPhaseNone, false, 0.016, nil)
	now := time.Duration(0)
	b.ReportAllocs()
	for b.Loop() {
		now += 8 * time.Millisecond
		act, _ := m.Step(now, false)
		if act == 0 {
			m.SetScrollOffset(sc, 0)
			m.ApplyScroll(sc, 100, input.ScrollPhaseNone, false, 0.016, nil)
		}
	}
}

func TestPostIdleJumpSnapTargetReducedMotionInstantAndForDIP(t *testing.T) {
	t.Parallel()
	m := NewManager()

	// Advance clock during an initial track until idle.
	s1 := m.AddSpring(SpringCritical, 0, 10, nil)
	now := 10 * time.Millisecond
	m.Step(now, false)
	for m.IsActive(s1) {
		now += 16 * time.Millisecond
		m.Step(now, false)
	}
	if m.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount=0 after settle, got %d", m.ActiveCount())
	}

	// Simulate long idle pause (5 seconds) before starting a new spring and tween.
	now += 5 * time.Second
	s2 := m.AddSpring(SpringCritical.ForDIP(), 0, 100, nil)
	tw := m.AddTween(TweenSpec{Duration: 100 * time.Millisecond}, 0, 100, nil)
	m.Step(now, false)
	if v, _ := m.Value(s2); v != 0 {
		t.Fatalf("post-idle spring jumped on frame 1: got %v, want 0", v)
	}
	if v, _ := m.Value(tw); v != 0 {
		t.Fatalf("post-idle tween jumped on frame 1: got %v, want 0", v)
	}

	// Target & Snap across track types.
	if targ, ok := m.Target(s2); !ok || targ != 100 {
		t.Fatalf("Target(spring) = (%v, %v), want (100, true)", targ, ok)
	}
	if targ, ok := m.Target(tw); !ok || targ != 100 {
		t.Fatalf("Target(tween) = (%v, %v), want (100, true)", targ, ok)
	}
	if !m.Snap(tw, 42) || m.IsActive(tw) {
		t.Fatalf("Snap(tween) failed")
	}
	if v, _ := m.Value(tw); v != 42 {
		t.Fatalf("Value after Snap(tween) = %v, want 42", v)
	}

	// Instant & Manager.SetReducedMotion.
	sInst := m.AddSpring(SpringSpec{Stiffness: 300, Damping: 20, Mass: 1, Instant: true}, 0, 75, nil)
	if v, _ := m.Value(sInst); v != 75 || m.IsActive(sInst) {
		t.Fatalf("Instant spring v=%v active=%v", v, m.IsActive(sInst))
	}
	m.SetReducedMotion(true)
	if !m.ReducedMotion() {
		t.Fatal("ReducedMotion() should be true")
	}
	twRM := m.AddTween(TweenSpec{Duration: time.Second}, 0, 99, nil)
	if v, _ := m.Value(twRM); v != 99 || m.IsActive(twRM) {
		t.Fatalf("ReducedMotion tween v=%v active=%v", v, m.IsActive(twRM))
	}
}

func TestTransitionMasterClockRetargetProportionalAndSetOnSettle(t *testing.T) {
	t.Parallel()
	m := NewManager()
	settled := 0
	spec := TransitionSpec{
		Duration: 200 * time.Millisecond,
		Bezier:   EaseStandard,
	}
	id := m.AddTransition(spec, 0, 1, func() { settled++ })
	if id.Kind != TrackTransition || !m.IsActive(id) {
		t.Fatalf("expected active TrackTransition, got %+v active=%v", id, m.IsActive(id))
	}
	now := time.Duration(0)
	m.Step(now, false)
	for range 5 {
		now += 10 * time.Millisecond // 50ms of 200ms -> partial forward progress
		m.Step(now, false)
	}
	midVal, _ := m.Value(id)
	if midVal <= 0.1 || midVal >= 0.99 {
		t.Fatalf("unexpected midpoint value %v", midVal)
	}

	// Interrupt mid-flight and reverse back to 0: proportional duration <= ~midVal * 200ms.
	revSettled := 0
	if !m.RetargetTransition(id, spec, 0, func() { revSettled++ }) {
		t.Fatal("RetargetTransition failed")
	}
	if settled != 0 {
		t.Fatalf("expected interrupted forward callback not to fire, got settled=%d", settled)
	}
	m.Step(now, false) // anchor frame
	steps := 0
	for m.IsActive(id) && steps < 40 {
		now += 10 * time.Millisecond
		m.Step(now, false)
		steps++
	}
	vEnd, _ := m.Value(id)
	if vEnd != 0 || m.IsActive(id) || revSettled != 1 {
		t.Fatalf("reverse settle failed: vEnd=%v active=%v revSettled=%d", vEnd, m.IsActive(id), revSettled)
	}
	// Proportional duration: at midVal (~0.5..0.7), should finish noticeably faster than full 200ms (20 steps).
	if steps >= 20 {
		t.Fatalf("expected proportional reverse duration < 200ms (20 steps), took %d steps", steps)
	}

	// SetOnSettle on already-settled track schedules callback cleanly into next Step.
	lateCalled := 0
	if !m.SetOnSettle(id, func() { lateCalled++ }) {
		t.Fatal("SetOnSettle on live settled transition returned false")
	}
	if m.PendingSettleCount() != 1 {
		t.Fatalf("expected PendingSettleCount=1, got %d", m.PendingSettleCount())
	}
	m.Step(now+10*time.Millisecond, false)
	if lateCalled != 1 {
		t.Fatalf("expected late SetOnSettle callback to fire on Step, got %d", lateCalled)
	}

	// Instant & ReducedMotion snap.
	instDone := 0
	inst := m.AddTransition(TransitionSpec{Duration: time.Second, Instant: true}, 0, 1, func() { instDone++ })
	if v, _ := m.Value(inst); v != 1 || m.IsActive(inst) {
		t.Fatalf("Instant transition did not snap: v=%v active=%v", v, m.IsActive(inst))
	}
	m.Step(now+20*time.Millisecond, false)
	if instDone != 1 {
		t.Fatalf("expected Instant transition OnSettle to fire, got %d", instDone)
	}
	if !m.ReleaseTransition(id) || !m.ReleaseTransition(inst) {
		t.Fatal("ReleaseTransition failed")
	}

	// Verify initial AddTransition [0.2 -> 0.6] uses full Duration (not shrunk to 40%),
	// proportional reverse works on [0 -> 100], RetargetTransition(..., nil) preserves SetOnSettle,
	// and SetOnSettle(id, nil) cancels a queued pending callback.
	trFwd := m.AddTransition(TransitionSpec{Duration: 100 * time.Millisecond}, 0.2, 0.6, nil)
	now += 10 * time.Millisecond
	m.Step(now, false)
	now += 50 * time.Millisecond
	m.Step(now, false) // 50ms into 100ms -> ~0.4 (must still be active, NOT finished at 40ms!)
	if !m.IsActive(trFwd) {
		t.Fatal("initial AddTransition(0.2->0.6) shrunk duration unexpectedly")
	}
	if !m.ReleaseTransition(trFwd) {
		t.Fatal("ReleaseTransition(trFwd) failed")
	}

	preserved := 0
	trRange := m.AddTransition(TransitionSpec{Duration: 200 * time.Millisecond}, 0, 100, nil)
	m.SetOnSettle(trRange, func() { preserved++ })
	now += 10 * time.Millisecond
	m.Step(now, false)
	now += 50 * time.Millisecond // 25% of 0->100 -> value=25
	m.Step(now, false)
	// Reverse to 0 with nil onSettle -> preserves SetOnSettle callback AND reverses in ~50ms!
	if !m.RetargetTransition(trRange, TransitionSpec{Duration: 200 * time.Millisecond}, 0, nil) {
		t.Fatal("RetargetTransition failed")
	}
	now += 10 * time.Millisecond
	m.Step(now, false)
	stepsRev := 0
	for m.IsActive(trRange) && stepsRev < 20 {
		now += 10 * time.Millisecond
		m.Step(now, false)
		stepsRev++
	}
	if preserved != 1 || stepsRev >= 10 {
		t.Fatalf("proportional reverse [0->100] / preserved SetOnSettle failed: preserved=%d stepsRev=%d", preserved, stepsRev)
	}

	cancelled := 0
	m.SetOnSettle(trRange, func() { cancelled++ })
	m.SetOnSettle(trRange, nil) // cancel queued task before Step
	m.Step(now+10*time.Millisecond, false)
	if cancelled != 0 {
		t.Fatalf("expected SetOnSettle(id, nil) to cancel queued pending callback, got %d", cancelled)
	}
	m.ReleaseTransition(trRange)
}

func BenchmarkMotionTransitionStepZeroAlloc(b *testing.B) {
	m := NewManager()
	spec := TransitionSpec{Duration: time.Hour, Bezier: EaseStandard}
	id := m.AddTransition(spec, 0, 1, nil)
	now := time.Duration(0)
	m.Step(now, false)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		now += 8 * time.Millisecond
		act, _ := m.Step(now, false)
		if act == 0 {
			m.RetargetTransition(id, spec, 1-float32(i&1), nil)
		}
	}
}

func TestScrollOSMomentumNoDoubleIntegrationAndNaturalDeceleration(t *testing.T) {
	t.Parallel()
	m := NewManager()
	sc := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 5000, ViewportSize: 400}, 0)

	// 1. Direct finger drag ending inside bounds must NOT trigger phantom decay scroll on Step,
	// nor double-integrate OS-driven Momentum=true deltas.
	m.ApplyScrollMomentum(sc, 100, input.ScrollPhaseBegan, true, false, 0.016, nil)
	m.ApplyScrollMomentum(sc, 80, input.ScrollPhaseChanged, true, false, 0.016, nil)
	m.ApplyScrollMomentum(sc, 20, input.ScrollPhaseEnded, true, false, 0.016, nil)
	beforeMom, _ := m.Value(sc)
	if beforeMom != 200 {
		t.Fatalf("expected 1:1 finger total 200, got %.2f", beforeMom)
	}
	actPre, chgPre := m.Step(16*time.Millisecond, false)
	afterPre, _ := m.Value(sc)
	if actPre != 0 || chgPre || afterPre != beforeMom {
		t.Fatalf("expected zero phantom decay scroll after finger end: act=%d chg=%v off=%.2f -> %.2f", actPre, chgPre, beforeMom, afterPre)
	}

	m.ApplyScrollMomentum(sc, 30, input.ScrollPhaseBegan, true, true, 0.016, nil)
	afterMom1, _ := m.Value(sc)
	if math.Abs(float64(afterMom1-(beforeMom+30))) > 0.01 {
		t.Fatalf("expected 1:1 OS momentum delta +30, got %.2f -> %.2f", beforeMom, afterMom1)
	}
	act, chg := m.Step(32*time.Millisecond, false)
	afterStep, _ := m.Value(sc)
	if act != 0 || chg || math.Abs(float64(afterStep-afterMom1)) > 0.001 {
		t.Fatalf("Step double-integrated OS momentum: act=%d chg=%v off=%.2f -> %.2f", act, chg, afterMom1, afterStep)
	}

	m.ApplyScrollMomentum(sc, 15, input.ScrollPhaseChanged, true, true, 0.016, nil)
	m.Step(48*time.Millisecond, false)
	afterMom2, _ := m.Value(sc)
	if math.Abs(float64(afterMom2-(afterMom1+15))) > 0.01 {
		t.Fatalf("expected 1:1 OS momentum delta +15 without drift, got %.2f -> %.2f", afterMom1, afterMom2)
	}

	// Ending OS momentum settles cleanly at 0 residual velocity.
	m.ApplyScrollMomentum(sc, 0, input.ScrollPhaseEnded, true, true, 0.016, nil)
	act, chg = m.Step(64*time.Millisecond, false)
	if act != 0 || chg {
		t.Fatalf("expected immediate idle settle on OS momentum end, act=%d chg=%v", act, chg)
	}

	// 2. Unphased precise delta moves 1:1 with zero trailing decay scroll.
	scU := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 5000, ViewportSize: 400}, 10)
	m.ApplyScrollMomentum(scU, 40, input.ScrollPhaseNone, true, false, 0.016, nil)
	vU, _ := m.Value(scU)
	actU, chgU := m.Step(80*time.Millisecond, false)
	vUAfter, _ := m.Value(scU)
	if vU != 50 || actU != 0 || chgU || vUAfter != 50 {
		t.Fatalf("expected unphased precise delta to settle 1:1 at 50 without drift, v=%.2f act=%d chg=%v after=%.2f", vU, actU, chgU, vUAfter)
	}

	// 3. Discrete wheel notch converges smoothly to exact 1.0x target (40 DIP) without overshoot or tail drift.
	scW := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 5000, ViewportSize: 400}, 0)
	m.ApplyScrollMomentum(scW, 40, input.ScrollPhaseNone, false, false, 0.016, nil)
	now := 80 * time.Millisecond
	steps := 0
	var at300ms float32
	for steps < 45 {
		now += 16 * time.Millisecond
		steps++
		act, _ = m.Step(now, false)
		if steps == 19 { // ~304ms
			at300ms, _ = m.Value(scW)
		}
		if act == 0 {
			break
		}
	}
	settledW, _ := m.Value(scW)
	if math.Abs(float64(settledW-40)) > 0.01 {
		t.Fatalf("expected exact 1.0x discrete wheel distance (40.0), got %.4f in %d steps", settledW, steps)
	}
	if at300ms < 37.0 {
		t.Fatalf("expected >=92.5%% of discrete wheel coast within ~300ms: at300ms=%.2f settled=%.2f", at300ms, settledW)
	}
	if steps >= 35 {
		t.Fatalf("expected discrete wheel convergence within < 35 frames, took %d", steps)
	}
}

func TestScrollOverscrollBoundedAndLongDistanceMomentumBounce(t *testing.T) {
	t.Parallel()
	m := NewManager()
	sc := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 600}, 1000)

	// 1. Extreme direct overscroll drag past boundary must stay bounded (< 30% of viewport = 180px)
	// and never push content out of the window.
	prev := float32(1000)
	for range 20 {
		m.ApplyScrollMomentum(sc, 500, input.ScrollPhaseChanged, true, false, 0.016, nil)
		cur, _ := m.Value(sc)
		if cur <= prev {
			t.Fatalf("expected monotonic overscroll drag beyond %.2f, got %.2f", prev, cur)
		}
		if cur-1000 >= 180 {
			t.Fatalf("overscroll drag escaped 30%% viewport limit (180px): offset=%.2f (over=%.2f)", cur, cur-1000)
		}
		prev = cur
	}
	if !m.HasActiveScrollGesture() {
		t.Fatal("expected HasActiveScrollGesture=true during finger drag")
	}
	m.ApplyScrollMomentum(sc, 0, input.ScrollPhaseEnded, true, false, 0.016, nil)
	if m.HasActiveScrollGesture() {
		t.Fatal("expected HasActiveScrollGesture=false after finger ScrollPhaseEnded")
	}
	now := time.Duration(0)
	for range 120 {
		now += 16 * time.Millisecond
		if act, _ := m.Step(now, false); act == 0 {
			break
		}
	}
	if endOff, _ := m.Value(sc); math.Abs(float64(endOff-1000)) > 0.25 {
		t.Fatalf("expected rubber band bounce return to 1000, got %.2f", endOff)
	}

	// 2. Long-distance momentum crossing boundary from afar must cap overshoot (<= 48px),
	// immediately arm the return spring, and ignore remaining outward OS momentum deltas.
	scFar := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 600}, 500)
	m.ApplyScrollMomentum(scFar, 200, input.ScrollPhaseBegan, true, false, 0.016, nil)
	if !m.HasActiveScrollGesture() || m.ActiveCount() != 0 {
		t.Fatalf("expected in-bounds finger drag HasActiveScrollGesture=true ActiveCount=0, got gesture=%v act=%d", m.HasActiveScrollGesture(), m.ActiveCount())
	}
	m.ApplyScrollMomentum(scFar, 0, input.ScrollPhaseEnded, true, false, 0.016, nil)
	if m.HasActiveScrollGesture() {
		t.Fatal("expected HasActiveScrollGesture=false after in-bounds finger Ended")
	}

	// OS momentum in bounds: keeps gesture active for pacing, ActiveCount remains 0.
	m.ApplyScrollMomentum(scFar, 150, input.ScrollPhaseBegan, true, true, 0.016, nil)
	if !m.HasActiveScrollGesture() || m.ActiveCount() != 0 {
		t.Fatalf("expected in-bounds OS momentum HasActiveScrollGesture=true ActiveCount=0, got gesture=%v act=%d", m.HasActiveScrollGesture(), m.ActiveCount())
	}

	// Strong OS momentum crosses maxO=1000 by +400 -> damped cap <= 48px and immediate bounce spring!
	m.ApplyScrollMomentum(scFar, 400, input.ScrollPhaseChanged, true, true, 0.016, nil)
	hitOff, _ := m.Value(scFar)
	if hitOff <= 1000 || hitOff-1000 > 48 {
		t.Fatalf("expected bounded boundary impact overshoot within (0, 48], got %.2f (over=%.2f)", hitOff, hitOff-1000)
	}
	if !m.IsActive(scFar) {
		t.Fatal("expected boundary impact from OS momentum to immediately engage bounce spring")
	}

	// Subsequent outward momentum deltas must not push further past boundary while returning.
	m.ApplyScrollMomentum(scFar, 300, input.ScrollPhaseChanged, true, true, 0.016, nil)
	afterOutward, _ := m.Value(scFar)
	if afterOutward > hitOff {
		t.Fatalf("outward OS momentum tail pushed past capped impact bounce: %.2f -> %.2f", hitOff, afterOutward)
	}

	for range 120 {
		now += 16 * time.Millisecond
		if act, _ := m.Step(now, false); act == 0 {
			break
		}
	}
	if settled, _ := m.Value(scFar); math.Abs(float64(settled-1000)) > 0.25 {
		t.Fatalf("expected long-distance momentum bounce to settle at 1000, got %.2f", settled)
	}
}

func TestScrollOSMomentumBoundarySingleBounceNoRepeatShake(t *testing.T) {
	t.Parallel()
	m := NewManager()

	// 1. Long-distance flick crossing maxO followed by 65 frames (~1040ms) of decaying outward
	// Momentum=true events produces strictly 1 out-of-bounds excursion and 0 repeat shakes.
	scMax := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 600}, 920)
	now := time.Duration(0)
	excursions := 0
	inOOB := false
	settledOnce := false
	for frame := range 65 {
		now += 16 * time.Millisecond
		delta := float32(110 * math.Pow(0.92, float64(frame)))
		phase := input.ScrollPhaseChanged
		if frame == 0 {
			phase = input.ScrollPhaseBegan
		}
		m.ApplyScrollMomentum(scMax, delta, phase, true, true, 0.016, nil)
		act, _ := m.Step(now, false)
		off, _ := m.Value(scMax)
		oob := off > 1000.01
		if oob && !inOOB {
			excursions++
			inOOB = true
		} else if !oob {
			inOOB = false
		}
		if settledOnce {
			if off != 1000 || act != 0 || m.IsActive(scMax) {
				t.Fatalf("frame %d: repeat shake after settling at maxO: off=%.4f act=%d trackActive=%v", frame, off, act, m.IsActive(scMax))
			}
		} else if excursions == 1 && !m.IsActive(scMax) && off == 1000 {
			settledOnce = true
		}
	}
	if excursions != 1 || !settledOnce {
		off, _ := m.Value(scMax)
		t.Fatalf("expected strictly 1 excursion and early settle before momentum stream ended: excursions=%d settled=%v off=%.4f", excursions, settledOnce, off)
	}
	m.ApplyScrollMomentum(scMax, 0, input.ScrollPhaseEnded, true, true, 0.016, nil)

	// 2. Same single-excursion invariant at minO (top boundary) with negative OS momentum.
	scMin := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 600}, 80)
	excursions = 0
	inOOB = false
	settledOnce = false
	for frame := range 65 {
		now += 16 * time.Millisecond
		delta := float32(-110 * math.Pow(0.92, float64(frame)))
		phase := input.ScrollPhaseChanged
		if frame == 0 {
			phase = input.ScrollPhaseBegan
		}
		m.ApplyScrollMomentum(scMin, delta, phase, true, true, 0.016, nil)
		act, _ := m.Step(now, false)
		off, _ := m.Value(scMin)
		oob := off < -0.01
		if oob && !inOOB {
			excursions++
			inOOB = true
		} else if !oob {
			inOOB = false
		}
		if settledOnce {
			if off != 0 || act != 0 || m.IsActive(scMin) {
				t.Fatalf("frame %d: repeat shake after settling at minO: off=%.4f act=%d trackActive=%v", frame, off, act, m.IsActive(scMin))
			}
		} else if excursions == 1 && !m.IsActive(scMin) && off == 0 {
			settledOnce = true
		}
	}
	if excursions != 1 || !settledOnce {
		off, _ := m.Value(scMin)
		t.Fatalf("expected strictly 1 excursion at minO and early settle: excursions=%d settled=%v off=%.4f", excursions, settledOnce, off)
	}
	m.ApplyScrollMomentum(scMin, 0, input.ScrollPhaseEnded, true, true, 0.016, nil)

	// 3. Finger overscroll release followed by 65 frames of outward OS momentum settles once with 0 secondary shakes.
	scFinger := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 600}, 990)
	m.ApplyScrollMomentum(scFinger, 100, input.ScrollPhaseBegan, true, false, 0.016, nil)
	m.ApplyScrollMomentum(scFinger, 0, input.ScrollPhaseEnded, true, false, 0.016, nil)
	if !m.IsActive(scFinger) {
		t.Fatal("expected finger overscroll release to arm bounce spring")
	}
	settledOnce = false
	for frame := range 65 {
		now += 16 * time.Millisecond
		delta := float32(60 * math.Pow(0.92, float64(frame)))
		phase := input.ScrollPhaseChanged
		if frame == 0 {
			phase = input.ScrollPhaseBegan
		}
		m.ApplyScrollMomentum(scFinger, delta, phase, true, true, 0.016, nil)
		act, _ := m.Step(now, false)
		off, _ := m.Value(scFinger)
		if settledOnce {
			if off != 1000 || act != 0 || m.IsActive(scFinger) {
				t.Fatalf("frame %d: secondary shake after finger overscroll settled: off=%.4f act=%d trackActive=%v", frame, off, act, m.IsActive(scFinger))
			}
		} else if !m.IsActive(scFinger) && off == 1000 {
			settledOnce = true
		}
	}
	if !settledOnce {
		t.Fatal("expected finger overscroll bounce to settle at 1000 during momentum tail")
	}

	// 4. Momentum ScrollPhaseEnded arriving mid-bounce must not stall/zero the active bounce return spring.
	scMid := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 600}, 950)
	m.ApplyScrollMomentum(scMid, 150, input.ScrollPhaseBegan, true, true, 0.016, nil)
	now += 16 * time.Millisecond
	m.Step(now, false)
	mid1, _ := m.Value(scMid)
	m.ApplyScrollMomentum(scMid, 0, input.ScrollPhaseEnded, true, true, 0.016, nil)
	if !m.IsActive(scMid) {
		t.Fatal("expected active bounce spring to remain active when OS momentum ends mid-bounce")
	}
	now += 16 * time.Millisecond
	m.Step(now, false)
	mid2, _ := m.Value(scMid)
	if mid2 >= mid1 {
		t.Fatalf("expected bounce spring to continue returning smoothly after Momentum Ended mid-bounce: %.2f -> %.2f", mid1, mid2)
	}
	for range 80 {
		now += 16 * time.Millisecond
		if act, _ := m.Step(now, false); act == 0 {
			break
		}
	}
	if settledMid, _ := m.Value(scMid); math.Abs(float64(settledMid-1000)) > 0.25 {
		t.Fatalf("expected mid-bounce momentum end to settle at 1000, got %.2f", settledMid)
	}

	// 5. Fresh finger gesture after blocked momentum clears the latch and tracks normally (inward or outward).
	m.ApplyScrollMomentum(scMax, 0, input.ScrollPhaseEnded, true, true, 0.016, nil)
	// Also test starting a new finger gesture directly even without an explicit Momentum Ended event.
	scReuse := m.AddScroll(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 600}, 980)
	m.ApplyScrollMomentum(scReuse, 80, input.ScrollPhaseBegan, true, true, 0.016, nil)
	for range 80 {
		now += 16 * time.Millisecond
		if act, _ := m.Step(now, false); act == 0 {
			break
		}
	}
	m.ApplyScrollMomentum(scReuse, -120, input.ScrollPhaseBegan, true, false, 0.016, nil)
	if vReuse, _ := m.Value(scReuse); vReuse != 880 {
		t.Fatalf("expected fresh finger gesture to clear latch and track 1:1 to 880, got %.2f", vReuse)
	}
	m.ApplyScrollMomentum(scReuse, 0, input.ScrollPhaseEnded, true, false, 0.016, nil)
}

func TestAmbientTweenCosinePacingAndRestart(t *testing.T) {
	t.Parallel()
	m := NewManager()
	spec := TweenSpec{
		Duration:  1200 * time.Millisecond,
		Delay:     450 * time.Millisecond,
		Repeat:    -1,
		Cadence:   CadenceAmbient,
		CurveKind: CurveCosine,
	}
	tw := m.AddTween(spec, 1, 0, nil)
	if !m.IsActive(tw) {
		t.Fatal("expected ambient cosine tween active")
	}
	h := m.PacingHint()
	if h.FullRate || !h.AmbientOnly || h.TargetFPS != 0 || h.WaitDelay != 450*time.Millisecond {
		t.Fatalf("initial PacingHint = %+v, want WaitDelay=450ms AmbientOnly=true", h)
	}

	now := time.Duration(0)
	m.Step(now, false)
	now += 450 * time.Millisecond
	m.Step(now, false)
	h = m.PacingHint()
	if h.FullRate || !h.AmbientOnly || h.TargetFPS != float64(AmbientFPS) || h.WaitDelay != 0 {
		t.Fatalf("post-delay PacingHint = %+v, want TargetFPS=30 AmbientOnly=true", h)
	}
	if v, _ := m.Value(tw); math.Abs(float64(v-1)) > 1e-4 {
		t.Fatalf("at start of cosine cycle value = %v, want 1", v)
	}

	now += 600 * time.Millisecond
	m.Step(now, false)
	if v, _ := m.Value(tw); math.Abs(float64(v)) > 1e-4 {
		t.Fatalf("at half cosine period value = %v, want 0", v)
	}

	// Mixing a full-rate spring switches PacingHint to FullRate.
	sp := m.AddSpring(SpringSnappy, 0, 100, nil)
	if hMix := m.PacingHint(); !hMix.FullRate {
		t.Fatalf("mixed spring+ambient PacingHint = %+v, want FullRate=true", hMix)
	}
	m.ReleaseSpring(sp)
	if hAfter := m.PacingHint(); hAfter.FullRate || hAfter.TargetFPS != float64(AmbientFPS) {
		t.Fatalf("after releasing spring PacingHint = %+v, want TargetFPS=30", hAfter)
	}

	// InspectTween exposes live playback metadata.
	info, ok := m.InspectTween(tw)
	if !ok || !info.Active || info.InDelay || info.HasCustomCurve || info.From != 1 || info.To != 0 {
		t.Fatalf("InspectTween = %+v ok=%v", info, ok)
	}

	// RestartTween resets elapsed cleanly back into Delay.
	if !m.RestartTween(tw, spec, 1, 0, nil) {
		t.Fatal("RestartTween returned false")
	}
	if v, _ := m.Value(tw); v != 1 {
		t.Fatalf("after RestartTween value = %v, want 1", v)
	}
	if hRestart := m.PacingHint(); hRestart.WaitDelay != 450*time.Millisecond {
		t.Fatalf("after RestartTween PacingHint = %+v, want WaitDelay=450ms", hRestart)
	}

	// Reduced motion settles infinite cosine pulse at rest value (From = 1).
	m.Step(now+33*time.Millisecond, true)
	if m.IsActive(tw) {
		t.Fatal("expected reduced motion to deactivate infinite pulse")
	}
	if v, _ := m.Value(tw); v != 1 {
		t.Fatalf("reduced motion pulse value = %v, want 1", v)
	}

	// StopTween snaps & deactivates cleanly.
	m.RestartTween(tw, spec, 1, 0, nil)
	if !m.StopTween(tw, 0.5) || m.IsActive(tw) {
		t.Fatal("expected StopTween to deactivate")
	}
	if v, _ := m.Value(tw); v != 0.5 {
		t.Fatalf("StopTween value = %v, want 0.5", v)
	}
}

func TestTweenImmediateSettleObserverAndIndependentCancel(t *testing.T) {
	t.Parallel()
	m := NewManager()

	// 1. RetargetTween immediate settle fires both onSettle and observer independently.
	tw1 := m.AddTween(TweenSpec{Duration: 200 * time.Millisecond}, 0, 1, nil)
	var owner1, obs1 int
	m.SetOnSettle(tw1, func() { owner1++ })
	m.SetObserverOnSettle(tw1, func() { obs1++ })
	m.RetargetTween(tw1, TweenSpec{Instant: true}, 0.5, nil)
	m.Step(16*time.Millisecond, false)
	if owner1 != 1 || obs1 != 1 {
		t.Fatalf("RetargetTween immediate settle: owner1=%d obs1=%d, want 1, 1", owner1, obs1)
	}

	// 2. RestartTween immediate settle fires both onSettle and observer independently.
	tw2 := m.AddTween(TweenSpec{Duration: 200 * time.Millisecond}, 0, 1, nil)
	var owner2, obs2 int
	m.SetObserverOnSettle(tw2, func() { obs2++ })
	m.RestartTween(tw2, TweenSpec{Instant: true}, 0, 1, func() { owner2++ })
	m.Step(32*time.Millisecond, false)
	if owner2 != 1 || obs2 != 1 {
		t.Fatalf("RestartTween immediate settle: owner2=%d obs2=%d, want 1, 1", owner2, obs2)
	}

	// 3. Clearing primary onSettle does NOT cancel pending observer, and clearing observer does NOT cancel primary.
	tw3 := m.AddTween(TweenSpec{Instant: true}, 1, 1, nil)
	var owner3, obs3 int
	m.SetOnSettle(tw3, func() { owner3++ })
	m.SetObserverOnSettle(tw3, func() { obs3++ })
	m.SetOnSettle(tw3, nil)
	m.Step(48*time.Millisecond, false)
	if owner3 != 0 || obs3 != 1 {
		t.Fatalf("SetOnSettle(nil) affected observer: owner3=%d obs3=%d, want 0, 1", owner3, obs3)
	}

	tw4 := m.AddTween(TweenSpec{Instant: true}, 1, 1, nil)
	var owner4, obs4 int
	m.SetOnSettle(tw4, func() { owner4++ })
	m.SetObserverOnSettle(tw4, func() { obs4++ })
	m.SetObserverOnSettle(tw4, nil)
	m.Step(64*time.Millisecond, false)
	if owner4 != 1 || obs4 != 0 {
		t.Fatalf("SetObserverOnSettle(nil) affected owner: owner4=%d obs4=%d, want 1, 0", owner4, obs4)
	}
}
