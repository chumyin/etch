package motion

import (
	"math"
	"time"
)

// TransitionSpec configures a shared master-clock Transition track used to
// coordinate lockstep UI enter/exit, layout morphs, and multi-property choreography.
type TransitionSpec struct {
	Duration time.Duration
	Delay    time.Duration
	// Bezier holds cubic-bezier control points [x1, y1, x2, y2]. Zero selects Linear.
	Bezier [4]float32
	// Curve optionally overrides Bezier with any arbitrary normalized curve f(u in [0..1]).
	Curve func(float32) float32
	// Instant snaps immediately to target on start/retarget.
	Instant bool
	// NoProportionalReverse disables automatic duration scaling when reversing
	// mid-flight (by default, interrupting a 25% completed transition reverses
	// over 25% of Duration so UI interrupts never feel sluggish).
	NoProportionalReverse bool
}

// DefaultTransitionSpec provides a crisp 180ms desktop UI choreography curve.
var DefaultTransitionSpec = TransitionSpec{
	Duration: 180 * time.Millisecond,
	Bezier:   EaseStandard,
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
	bz := spec.Bezier
	if bz == ([4]float32{}) {
		return float32(u)
	}
	return float32(solveCubicBezier(float64(bz[0]), float64(bz[1]), float64(bz[2]), float64(bz[3]), u))
}

func sanitizeTransitionSpec(spec TransitionSpec) TransitionSpec {
	if spec.Duration < 0 {
		spec.Duration = 0
	}
	if spec.Delay < 0 {
		spec.Delay = 0
	}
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
	newDelta := newTarget - cur
	// Scale only when interrupting in the opposite direction of prevSpan.
	if (newDelta > 0 && prevSpan < 0) || (newDelta < 0 && prevSpan > 0) {
		frac := math.Abs(float64(newDelta) / float64(prevSpan))
		if frac > 0 && frac < 0.999 {
			scaled := time.Duration(float64(dur) * frac)
			if scaled < time.Millisecond {
				scaled = time.Millisecond
			}
			return scaled
		}
	}
	return dur
}
