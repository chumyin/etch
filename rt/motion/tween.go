package motion

import (
	"math"
	"time"
)

// Cadence selects a track's target refresh pacing.
type Cadence uint8

const (
	// CadenceDefault runs at the surface's native display refresh rate.
	CadenceDefault Cadence = iota
	// CadenceAmbient paces low-urgency ambient animations (carets, spinners, pulses, shimmers) at AmbientFPS (30 Hz).
	CadenceAmbient
)

// AmbientFPS is the default frame rate for CadenceAmbient tracks.
const AmbientFPS float32 = 30

// CurveKind selects an analytic easing waveform when TweenSpec.Curve is nil.
type CurveKind uint8

const (
	// CurveBezier evaluates Bezier (or Linear when Bezier is zero).
	CurveBezier CurveKind = iota
	// CurveCosine evaluates 0.5 - 0.5*cos(2*pi*u): starts at 0 (from), reaches 1 (to) at u=0.5, returns to 0 at u=1.
	CurveCosine
)

// TweenSpec configures a parameterized time-based easing or pulsing track.
type TweenSpec struct {
	Duration time.Duration
	Delay    time.Duration
	// Bezier holds CSS/UI cubic-bezier control points [x1, y1, x2, y2]. Zero selects Linear.
	Bezier [4]float32
	// Curve optionally overrides Bezier with any arbitrary normalized curve f(t in [0..1]).
	Curve     func(float32) float32
	Repeat    int       // 0 = once, -1 = infinite loop, N > 0 = repeat N additional cycles
	Reverse   bool      // ping-pong back and forth across cycles
	Instant   bool      // snap immediately to target on start/retarget (e.g. reduced-motion override)
	Cadence   Cadence   // target pacing cadence (default = native display refresh; ambient = 30 Hz)
	MaxFPS    float32   // > 0 caps target FPS for pacing (e.g. 30); 0 uses Cadence
	CurveKind CurveKind // analytic curve selection when Curve is nil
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

var (
	// EaseStandard is a responsive desktop UI easing curve [0.2, 0.0, 0.0, 1.0].
	EaseStandard = [4]float32{0.2, 0.0, 0.0, 1.0}
	// EaseInOut is a symmetric ease-in-out curve [0.42, 0.0, 0.58, 1.0].
	EaseInOut = [4]float32{0.42, 0.0, 0.58, 1.0}
	// EaseOutCubic eases smoothly into the final target [0.33, 1.0, 0.68, 1.0].
	EaseOutCubic = [4]float32{0.33, 1.0, 0.68, 1.0}
)


func evalTweenCurve(spec TweenSpec, u float64) float32 {
	if u <= 0 {
		u = 0
	} else if u >= 1 {
		u = 1
	}
	if spec.Curve != nil {
		return sanitizeFloat32(spec.Curve(float32(u)))
	}
	if spec.CurveKind == CurveCosine {
		return float32(0.5 - 0.5*math.Cos(2*math.Pi*u))
	}
	bz := spec.Bezier
	if bz == ([4]float32{}) {
		return float32(u)
	}
	return float32(solveCubicBezier(float64(bz[0]), float64(bz[1]), float64(bz[2]), float64(bz[3]), u))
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
	x1 = sanitizeFloat64(x1)
	y1 = sanitizeFloat64(y1)
	x2 = sanitizeFloat64(x2)
	y2 = sanitizeFloat64(y2)
	if !(x1 >= 0) {
		x1 = 0
	} else if x1 > 1 {
		x1 = 1
	}
	if !(x2 >= 0) {
		x2 = 0
	} else if x2 > 1 {
		x2 = 1
	}

	sampleX := func(t float64) float64 {
		it := 1 - t
		return 3*it*it*t*x1 + 3*it*t*t*x2 + t*t*t
	}
	sampleDX := func(t float64) float64 {
		it := 1 - t
		return 3*it*it*x1 + 6*it*t*(x2-x1) + 3*t*t*(1-x2)
	}
	sampleY := func(t float64) float64 {
		it := 1 - t
		return 3*it*it*t*y1 + 3*it*t*t*y2 + t*t*t
	}

	lo, hi := 0.0, 1.0
	t := x
	for range 8 {
		err := sampleX(t) - x
		if math.Abs(err) < 1e-6 {
			return sampleY(t)
		}
		if err < 0 {
			lo = t
		} else {
			hi = t
		}
		dx := sampleDX(t)
		if math.Abs(dx) > 1e-5 {
			nt := t - err/dx
			if nt > lo && nt < hi {
				t = nt
				continue
			}
		}
		t = 0.5 * (lo + hi)
	}
	return sampleY(t)
}
