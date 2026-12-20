package motion

import (
	"math"
	"time"
)

// Cadence selects a track's target refresh pacing.
type Cadence uint8

const (
	CadenceDefault Cadence = iota
	CadenceAmbient         // paces ambient tracks at AmbientFPS (30 Hz)
)

const AmbientFPS float32 = 30

// CurveKind selects an analytic easing waveform when TweenSpec.Curve is nil.
type CurveKind uint8

const (
	CurveBezier CurveKind = iota
	CurveCosine           // 0.5 - 0.5*cos(2*pi*u)
	CurveStep             // discrete 2-state hold: 0 for u < 0.5, 1 for u >= 0.5
)

// TweenSpec configures a parameterized time-based easing or pulsing track.
type TweenSpec struct {
	Duration, Delay  time.Duration
	Bezier           [4]float32
	Curve            func(float32) float32
	Repeat           int
	Reverse, Instant bool
	Cadence          Cadence
	MaxFPS           float32
	CurveKind        CurveKind
}

// EffectiveFPS returns the requested FPS cap for s, or 0 for native display refresh.
func (s TweenSpec) EffectiveFPS() float32 {
	if s.MaxFPS > 0 {
		return s.MaxFPS
	}
	if s.Cadence == CadenceAmbient {
		return AmbientFPS
	}
	return 0
}

// EaseStandard returns the standard fast-out, slow-in desktop cubic-bezier control points.
func EaseStandard() [4]float32 { return [4]float32{0.2, 0.0, 0.0, 1.0} }

// EaseInOut returns a symmetric ease-in-out cubic-bezier curve.
func EaseInOut() [4]float32 { return [4]float32{0.42, 0.0, 0.58, 1.0} }

// EaseOutCubic returns a crisp ease-out cubic-bezier curve.
func EaseOutCubic() [4]float32 { return [4]float32{0.33, 1.0, 0.68, 1.0} }

func evalTweenCurve(spec TweenSpec, u float64) float32 {
	u = min(max(u, 0), 1)
	if spec.Curve != nil {
		return sanitizeFloat32(spec.Curve(float32(u)))
	}
	if spec.CurveKind == CurveCosine {
		return float32(0.5 - 0.5*math.Cos(2*math.Pi*u))
	}
	if spec.CurveKind == CurveStep {
		if u < 0.5 {
			return 0
		}
		return 1
	}
	if bz := spec.Bezier; bz != ([4]float32{}) {
		return float32(solveCubicBezier(float64(bz[0]), float64(bz[1]), float64(bz[2]), float64(bz[3]), u))
	}
	return float32(u)
}

func solveCubicBezier(x1, y1, x2, y2, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	if math.Abs(x1-y1) < 1e-6 && math.Abs(x2-y2) < 1e-6 {
		return x
	}
	x1, y1 = min(max(sanitizeFloat64(x1), 0), 1), sanitizeFloat64(y1)
	x2, y2 = min(max(sanitizeFloat64(x2), 0), 1), sanitizeFloat64(y2)
	sampleY := func(t float64) float64 { it := 1 - t; return 3*it*it*t*y1 + 3*it*t*t*y2 + t*t*t }
	lo, hi, t := 0.0, 1.0, x
	for range 8 {
		it := 1 - t
		err := (3*it*it*t*x1 + 3*it*t*t*x2 + t*t*t) - x
		if math.Abs(err) < 1e-6 {
			return sampleY(t)
		}
		if err < 0 {
			lo = t
		} else {
			hi = t
		}
		if dx := 3*it*it*x1 + 6*it*t*(x2-x1) + 3*t*t*(1-x2); math.Abs(dx) > 1e-5 {
			if nt := t - err/dx; nt > lo && nt < hi {
				t = nt
				continue
			}
		}
		t = 0.5 * (lo + hi)
	}
	return sampleY(t)
}
