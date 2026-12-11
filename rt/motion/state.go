package motion

import (
	"math"
	"time"
)

func sanitizeFloat32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

func sanitizeFloat64(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// SpringState is a pointer-free value-type RK4 spring stepper.
type SpringState struct {
	Value, Target, Velocity, PrevSpan float64
	Spec                              SpringSpec
	Active                            bool
}

// NewSpringState initializes a settled SpringState at initial with spec.
func NewSpringState(initial float64, spec SpringSpec) SpringState {
	v := sanitizeFloat64(initial)
	return SpringState{Value: v, Target: v, Spec: resolveSpringSpec(spec)}
}

// SetTarget retargets s to target using spec (or s.Spec if spec.Stiffness == 0 && !spec.Instant).
func (s *SpringState) SetTarget(target float64, spec SpringSpec) {
	target = sanitizeFloat64(target)
	if spec.Stiffness > 0 || spec.Instant || s.Spec.Stiffness <= 0 {
		s.Spec = resolveSpringSpec(spec)
	}
	if s.Spec.Instant {
		s.Value, s.Target, s.Velocity, s.Active = target, target, 0, false
		return
	}
	if s.Spec.InitialVelocity != 0 && !s.Active {
		s.Velocity = s.Spec.InitialVelocity
	}
	newSpan := target - s.Value
	switch s.Spec.RetargetMode {
	case RetargetResetVelocity:
		s.Velocity = 0
	case RetargetLateTurn:
		if s.Active && s.PrevSpan != 0 && newSpan*s.PrevSpan < 0 && math.Abs(newSpan)/math.Abs(s.PrevSpan) >= s.Spec.LateTurnRatio {
			s.Velocity = s.Spec.InitialVelocity
		}
	}
	if newSpan != 0 {
		s.PrevSpan = newSpan
	}
	s.Target = target
	if math.Abs(s.Value-target) <= s.Spec.SettleEps && math.Abs(s.Velocity) <= s.Spec.VelocityEps {
		s.Value, s.Velocity, s.Active = target, 0, false
		return
	}
	s.Active = true
}

// Snap immediately settles s at val with zero velocity.
func (s *SpringState) Snap(val float64) {
	v := sanitizeFloat64(val)
	s.Value, s.Target, s.Velocity, s.Active = v, v, 0, false
}

// Step advances s by dt seconds using the RK4 solver and reports whether Value changed.
func (s *SpringState) Step(dt float64, reducedMotion bool) bool {
	if !s.Active {
		return false
	}
	slot := springSlot{value: s.Value, target: s.Target, velocity: s.Velocity, spec: resolveSpringSpec(s.Spec), active: true}
	changed := slot.step(dt, reducedMotion)
	s.Value, s.Velocity, s.Active = slot.value, slot.velocity, slot.active
	return changed
}

// TweenState is a pointer-free value-type normalized easing/pulsing stepper.
type TweenState struct {
	From, To, Value, MaxFPS  float32
	Elapsed, Duration, Delay time.Duration
	Accum                    time.Duration
	Bezier                   [4]float32
	Repeat                   int
	CurveKind                CurveKind
	Cadence                  Cadence
	Reverse, Instant, Active bool
	Stepped                  bool
}

func (t *TweenState) spec() TweenSpec {
	return TweenSpec{Duration: t.Duration, Delay: t.Delay, Bezier: t.Bezier, Repeat: t.Repeat, MaxFPS: t.MaxFPS, CurveKind: t.CurveKind, Cadence: t.Cadence, Reverse: t.Reverse, Instant: t.Instant}
}

// Start begins a tween from->to with spec (pointer-free analytic curve).
func (t *TweenState) Start(from, to float32, spec TweenSpec) {
	t.From, t.To = sanitizeFloat32(from), sanitizeFloat32(to)
	t.Duration, t.Delay, t.Bezier = spec.Duration, spec.Delay, spec.Bezier
	t.Repeat, t.MaxFPS, t.CurveKind, t.Cadence = spec.Repeat, spec.MaxFPS, spec.CurveKind, spec.Cadence
	t.Reverse, t.Instant, t.Elapsed, t.Accum, t.Stepped = spec.Reverse, spec.Instant, 0, 0, false
	if spec.Instant || spec.Duration <= 0 {
		t.Value, t.Active = t.To, false
		return
	}
	spec.Curve = nil
	if spec.Delay > 0 {
		t.Value = t.From
	} else {
		t.Value = lerpF32(t.From, t.To, evalTweenCurve(spec, 0))
	}
	t.Active = true
}

// IsAmbientPaced reports whether t is actively running under an explicit ambient FPS cap.
func (t *TweenState) IsAmbientPaced() bool { return t.Active && t.spec().EffectiveFPS() > 0 }

// Step advances t by dt and reports whether Value changed.
func (t *TweenState) Step(dt time.Duration, reducedMotion bool) bool {
	if !t.Active {
		return false
	}
	prev := t.Value
	if reducedMotion || t.Instant || t.Duration <= 0 {
		t.Value, t.Active = t.To, false
		return t.Value != prev
	}
	if dt > 0 {
		t.Elapsed += dt
	}
	if t.Elapsed < t.Delay {
		return false
	}
	run, dur := t.Elapsed-t.Delay, t.Duration
	cycle, totalCycles, sp := int(run/dur), 1+max(t.Repeat, 0), t.spec()
	if t.Repeat >= 0 && cycle >= totalCycles {
		u := 1.0
		if t.Reverse && totalCycles%2 == 0 {
			u = 0.0
		}
		t.Value, t.Active = lerpF32(t.From, t.To, evalTweenCurve(sp, u)), false
		return t.Value != prev
	}
	if fps := sp.EffectiveFPS(); fps > 0 {
		period := time.Duration(float64(time.Second) / float64(fps))
		if t.Stepped {
			t.Accum += dt
			if t.Accum < period-500*time.Microsecond {
				return false
			}
			t.Accum = max(t.Accum-period, 0)
			if t.Accum >= period {
				t.Accum %= period
			}
		}
		t.Stepped = true
	}
	u := float64(run%dur) / float64(dur)
	if t.Reverse && cycle%2 == 1 {
		u = 1.0 - u
	}
	t.Value = lerpF32(t.From, t.To, evalTweenCurve(sp, u))
	return t.Value != prev
}

const curveLUTSize = 65

func sampleCurveLUT(fn func(float32) float32) [curveLUTSize]float32 {
	var lut [curveLUTSize]float32
	inv := float32(1) / float32(curveLUTSize-1)
	for i := range lut {
		lut[i] = sanitizeFloat32(fn(float32(i) * inv))
	}
	return lut
}

func evalCurveLUT(lut *[curveLUTSize]float32, u float64) float32 {
	if u <= 0 {
		return lut[0]
	}
	if u >= 1 {
		return lut[curveLUTSize-1]
	}
	pos := u * float64(curveLUTSize-1)
	if idx := int(pos); idx < curveLUTSize-1 {
		return lerpF32(lut[idx], lut[idx+1], float32(pos-float64(idx)))
	}
	return lut[curveLUTSize-1]
}

// TransitionState is a pointer-free value-type retargetable choreography stepper.
type TransitionState struct {
	From, Target, Value, PrevSpan            float32
	Elapsed, Dur, Delay                      time.Duration
	Bezier                                   [4]float32
	CurveLUT                                 [curveLUTSize]float32
	HasCurve, Instant, NoProportionalReverse bool
	Active, Initialized                      bool
}

func (tr *TransitionState) spec() TransitionSpec {
	return TransitionSpec{Duration: tr.Dur, Delay: tr.Delay, Bezier: tr.Bezier, Instant: tr.Instant, NoProportionalReverse: tr.NoProportionalReverse}
}

func (tr *TransitionState) setCurve(spec TransitionSpec) {
	tr.Bezier, tr.HasCurve = spec.Bezier, spec.Curve != nil
	if tr.HasCurve {
		tr.CurveLUT = sampleCurveLUT(spec.Curve)
	}
}

// SetTarget retargets tr to target with proportional reverse scaling when interrupted.
func (tr *TransitionState) SetTarget(target float32, spec TransitionSpec) {
	target, spec = sanitizeFloat32(target), sanitizeTransitionSpec(spec)
	if !tr.Initialized {
		tr.From, tr.Target, tr.Value, tr.Delay, tr.Instant, tr.NoProportionalReverse, tr.Initialized = target, target, target, spec.Delay, spec.Instant, spec.NoProportionalReverse, true
		tr.setCurve(spec)
		return
	}
	if tr.Target == target && tr.Active {
		return
	}
	if spec.Instant || spec.Duration <= 0 {
		tr.From, tr.Target, tr.Value, tr.Elapsed, tr.Dur, tr.Active = target, target, target, 0, 0, false
		tr.setCurve(spec)
		return
	}
	dur := reverseDuration(spec, tr.Active, tr.PrevSpan, tr.Value, target)
	tr.PrevSpan = target - tr.Value
	tr.From, tr.Target, tr.Elapsed, tr.Dur, tr.Delay, tr.Instant, tr.NoProportionalReverse = tr.Value, target, 0, dur, spec.Delay, spec.Instant, spec.NoProportionalReverse
	tr.setCurve(spec)
	tr.Active = math.Abs(float64(tr.PrevSpan)) > 1e-6
	if !tr.Active {
		tr.Value = target
	}
}

// Step advances tr by dt and reports whether Value changed.
func (tr *TransitionState) Step(dt time.Duration, reducedMotion bool) bool {
	if !tr.Active {
		return false
	}
	prev := tr.Value
	if reducedMotion || tr.Instant || tr.Dur <= 0 {
		tr.Value, tr.Active = tr.Target, false
		return tr.Value != prev
	}
	if dt > 0 {
		tr.Elapsed += dt
	}
	if tr.Elapsed < tr.Delay {
		return false
	}
	if run := tr.Elapsed - tr.Delay; run >= tr.Dur {
		tr.Value, tr.Active = tr.Target, false
	} else if u := float64(run) / float64(tr.Dur); tr.HasCurve {
		tr.Value = lerpF32(tr.From, tr.Target, evalCurveLUT(&tr.CurveLUT, u))
	} else {
		tr.Value = lerpF32(tr.From, tr.Target, evalTransitionCurve(tr.spec(), u))
	}
	return tr.Value != prev
}

func lerpF32(a, b, t float32) float32 { return a + (b-a)*t }
