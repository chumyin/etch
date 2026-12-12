package motion

import (
	"math"
	"time"
)

// TransitionSpec configures a shared master-clock Transition track for UI choreography.
type TransitionSpec struct {
	Duration, Delay       time.Duration
	Bezier                [4]float32            // cubic-bezier [x1, y1, x2, y2]; zero selects Linear
	Curve                 func(float32) float32 // optional arbitrary normalized curve f(u in [0..1])
	Instant               bool
	NoProportionalReverse bool
}

// DefaultTransitionSpec returns a crisp 180ms desktop UI choreography curve.
func DefaultTransitionSpec() TransitionSpec {
	return TransitionSpec{Duration: 180 * time.Millisecond, Bezier: EaseStandard()}
}

func evalTransitionCurve(spec TransitionSpec, u float64) float32 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	if spec.Curve != nil {
		return sanitizeFloat32(spec.Curve(float32(u)))
	}
	if bz := spec.Bezier; bz != ([4]float32{}) {
		return float32(solveCubicBezier(float64(bz[0]), float64(bz[1]), float64(bz[2]), float64(bz[3]), u))
	}
	return float32(u)
}

func sanitizeTransitionSpec(spec TransitionSpec) TransitionSpec {
	spec.Duration, spec.Delay = max(spec.Duration, 0), max(spec.Delay, 0)
	for i := range 4 {
		spec.Bezier[i] = sanitizeFloat32(spec.Bezier[i])
	}
	return spec
}

func reverseDuration(spec TransitionSpec, wasActive bool, prevSpan, cur, newTarget float32) time.Duration {
	dur := spec.Duration
	if dur <= 0 || spec.NoProportionalReverse || !wasActive || prevSpan == 0 {
		return dur
	}
	if newDelta := newTarget - cur; newDelta*prevSpan < 0 {
		if frac := math.Abs(float64(newDelta) / float64(prevSpan)); frac > 0 && frac < 0.999 {
			return max(time.Duration(float64(dur)*frac), time.Millisecond)
		}
	}
	return dur
}
