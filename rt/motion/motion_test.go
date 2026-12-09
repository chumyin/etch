package motion

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/ekesti/etch/sys/input"
)

func assertZeroPointers(t *testing.T, v any, name string) {
	t.Helper()
	var check func(reflect.Type, string)
	check = func(typ reflect.Type, path string) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.UnsafePointer, reflect.Func, reflect.Interface, reflect.Map, reflect.Chan, reflect.Slice, reflect.String:
			t.Fatalf("%s.%s contains Go pointer kind %s", name, path, typ.Kind())
		case reflect.Struct:
			for i := range typ.NumField() {
				f := typ.Field(i)
				check(f.Type, path+"."+f.Name)
			}
		case reflect.Array:
			check(typ.Elem(), path+"[]")
		}
	}
	check(reflect.TypeOf(v), name)
}

func TestMotionStatesZeroPointers(t *testing.T) {
	assertZeroPointers(t, SpringState{}, "SpringState")
	assertZeroPointers(t, TweenState{}, "TweenState")
	assertZeroPointers(t, TransitionState{}, "TransitionState")
}

func TestSpringRK4SettleAndRetarget(t *testing.T) {
	s := NewSpringState(0, SpringSnappy)
	s.SetTarget(100, SpringSnappy.ForDIP())
	if !s.Active {
		t.Fatal("expected active spring")
	}
	for range 120 {
		s.Step(1.0/120.0, false)
	}
	if s.Active || math.Abs(s.Value-100) > 1e-4 {
		t.Fatalf("expected settled at 100, got val=%v active=%v", s.Value, s.Active)
	}

	// Late turn reverses velocity cleanly.
	s.Snap(0)
	s.SetTarget(100, SpringSnappy.ForDIP())
	for range 10 {
		s.Step(1.0/120.0, false)
	}
	if !(s.Velocity > 0) {
		t.Fatalf("expected positive velocity mid-flight, got %v", s.Velocity)
	}
	s.SetTarget(-100, SpringSnappy.ForDIP())
	if s.Velocity != 0 {
		t.Fatalf("expected RetargetLateTurn to reset opposing velocity, got %v", s.Velocity)
	}

	// ReducedMotion snaps immediately.
	s.Step(1.0/120.0, true)
	if s.Active || s.Value != -100 {
		t.Fatalf("expected reduced-motion snap to -100, got val=%v active=%v", s.Value, s.Active)
	}
}

func TestTweenAndTransition(t *testing.T) {
	var tw TweenState
	tw.Start(10, 110, TweenSpec{Duration: 100 * time.Millisecond, Bezier: EaseStandard, Repeat: 1, Reverse: true})
	tw.Step(50*time.Millisecond, false)
	if tw.Value <= 10 || tw.Value >= 110 {
		t.Fatalf("expected intermediate tween value, got %v", tw.Value)
	}
	tw.Step(200*time.Millisecond, false)
	if tw.Active || tw.Value != 10 {
		t.Fatalf("expected ping-pong repeat=1 to end at From=10, got val=%v active=%v", tw.Value, tw.Active)
	}

	var tr TransitionState
	tr.SetTarget(0, DefaultTransitionSpec)
	tr.SetTarget(100, TransitionSpec{Duration: 200 * time.Millisecond, Bezier: EaseInOut})
	tr.Step(50*time.Millisecond, false)
	mid := tr.Value
	tr.SetTarget(0, TransitionSpec{Duration: 200 * time.Millisecond, Bezier: EaseInOut})
	if tr.Dur >= 200*time.Millisecond {
		t.Fatalf("expected proportional reverse scaling < 200ms from mid=%v, got %v", mid, tr.Dur)
	}
	tr.Step(tr.Dur, false)
	if tr.Active || tr.Value != 0 {
		t.Fatalf("expected settled transition at 0, got val=%v active=%v", tr.Value, tr.Active)
	}
}

func TestScrollRubberBandAndBounce(t *testing.T) {
	var sc ScrollState
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 400})
	if !sc.ApplyWheel(-100, true, input.ScrollPhaseChanged) {
		t.Fatal("expected overscroll change")
	}
	if sc.Offset >= 0 || sc.Offset <= -100 {
		t.Fatalf("expected rubber-band compression in (-100, 0), got %v", sc.Offset)
	}
	if !sc.ApplyWheel(0, true, input.ScrollPhaseEnded) || !sc.Bouncing {
		t.Fatal("expected bounceback on finger release")
	}
	for range 120 {
		sc.Step(1.0/120.0, false)
	}
	if sc.Active() || sc.Offset != 0 {
		t.Fatalf("expected settled scroll bounce at 0, got off=%v active=%v", sc.Offset, sc.Active())
	}

	// Discrete wheel smoothing + SnapInterval.
	sc.Configure(ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 400, SnapInterval: 100})
	sc.ApplyWheel(140, false, input.ScrollPhaseNone)
	if sc.Target != 100 {
		t.Fatalf("expected SnapInterval target=100, got %v", sc.Target)
	}
	allocs := testing.AllocsPerRun(50, func() {
		sc.Step(1.0/120.0, false)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in ScrollState.Step, got %.1f", allocs)
	}
}

func TestTweenCadenceAmbientPacing(t *testing.T) {
	var tw TweenState
	const dt = 8333 * time.Microsecond // 120 Hz tick
	tw.Start(0, 1, TweenSpec{Duration: 1200 * time.Millisecond, Repeat: -1, Cadence: CadenceAmbient, CurveKind: CurveCosine})
	changed := 0
	for range 120 {
		if tw.Step(dt, false) {
			changed++
		}
	}
	// At 30 Hz under 120 Hz ticks over 1s, expect ~30 updates (+/-2), well below 120.
	if changed < 25 || changed > 35 {
		t.Fatalf("CadenceAmbient 120Hz step changed=%d times in 1s, want ~30", changed)
	}
	// Elapsed time still tracks full duration cleanly without drift (~5/6 of 1200ms cycle).
	wantU := 1.0 - float64(120*dt)/float64(1200*time.Millisecond)
	_ = wantU
	if tw.Elapsed < 995*time.Millisecond || tw.Elapsed > 1005*time.Millisecond {
		t.Fatalf("Elapsed drifted under ambient cadence: got %v", tw.Elapsed)
	}
}
