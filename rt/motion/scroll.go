package motion

import (
	"math"

	"github.com/ekesti/etch/sys/input"
)

// ScrollSpec configures 1:1 tracking, rubber-band bounce, discrete wheel smoothing,
// and optional snap points for one axis of a scrollable container.
type ScrollSpec struct {
	MinOffset       float32
	MaxOffset       float32
	ViewportSize    float32
	Friction        float64 // exponential target-approach rate for discrete wheel (per second, default 12.0)
	BounceStiffness float64 // overscroll/snap return spring stiffness (default 280)
	BounceDamping   float64 // overscroll/snap return spring damping (default 34)
	SnapInterval    float32
	SnapPoints      []float32
}

func resolveScrollSpec(s ScrollSpec) ScrollSpec {
	s.MinOffset = sanitizeFloat32(s.MinOffset)
	s.MaxOffset = sanitizeFloat32(s.MaxOffset)
	if s.MaxOffset < s.MinOffset {
		s.MaxOffset = s.MinOffset
	}
	s.ViewportSize = sanitizeFloat32(s.ViewportSize)
	if !(s.ViewportSize > 0) {
		s.ViewportSize = 400
	}
	s.Friction = sanitizeFloat64(s.Friction)
	if !(s.Friction > 0) {
		s.Friction = 12.0
	}
	s.BounceStiffness = sanitizeFloat64(s.BounceStiffness)
	if !(s.BounceStiffness > 0) {
		s.BounceStiffness = 280
	}
	s.BounceDamping = sanitizeFloat64(s.BounceDamping)
	if !(s.BounceDamping > 0) {
		s.BounceDamping = 34
	}
	s.SnapInterval = sanitizeFloat32(s.SnapInterval)
	if !(s.SnapInterval > 0) {
		s.SnapInterval = 0
	}
	return s
}

const rubberBandCoeff = 0.55

func overscrollLimit(dim float64) float64 {
	if !(dim > 0) {
		return 32
	}
	limit := min(dim*0.30, 180.0)
	if limit < 32.0 {
		limit = 32.0
	}
	return limit
}

func rubberBandOverscroll(over, limit float64) float64 {
	if !(over > 0) || !(limit > 0) {
		return 0
	}
	x := over * rubberBandCoeff
	return (x * limit) / (limit + x)
}

func unRubberBandOverscroll(compressed, limit float64) float64 {
	if !(compressed > 0) || !(limit > 0) {
		return 0
	}
	rem := limit - compressed
	if rem <= 1e-6 {
		return limit * 1e6
	}
	return (compressed * limit) / (rubberBandCoeff * rem)
}

// ScrollState is a pointer-free value-type 1-axis scroll tracker with rubber-band
// overscroll, discrete wheel smoothing, fling inertia, and snap-point bounceback.
type ScrollState struct {
	Offset         float32
	Target         float32
	Velocity       float32
	Spec           ScrollSpec
	WheelSmoothing bool
	Bouncing       bool
	Flinging       bool
}

// Configure updates scroll bounds and physics spec without clearing offset (clamps if not bouncing).
func (s *ScrollState) Configure(spec ScrollSpec) {
	s.Spec = resolveScrollSpec(spec)
	if !s.Bouncing && !s.Flinging && !s.WheelSmoothing {
		s.Offset = clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset)
		s.Target = s.Offset
	} else if s.Bouncing {
		s.Target = clampF32(s.Target, s.Spec.MinOffset, s.Spec.MaxOffset)
		if math.Abs(float64(s.Target-s.Offset)) <= 0.25 {
			s.Offset, s.Velocity, s.Bouncing = s.Target, 0, false
		}
	}
}

// AnimateTo smoothly springs Offset toward clamped target while preserving scroll state.
func (s *ScrollState) AnimateTo(target float32) bool {
	s.Spec = resolveScrollSpec(s.Spec)
	prev := s.Offset
	s.Target = clampF32(sanitizeFloat32(target), s.Spec.MinOffset, s.Spec.MaxOffset)
	s.WheelSmoothing, s.Flinging = false, false
	if math.Abs(float64(s.Target-s.Offset)) > 0.25 {
		s.Bouncing = true
		return true
	}
	s.Offset, s.Velocity, s.Bouncing = s.Target, 0, false
	return s.Offset != prev
}

// ApplyWheel applies a scroll wheel/trackpad delta (in DIPs) at input phase, returning true if changed.
func (s *ScrollState) ApplyWheel(delta float32, precise bool, phase input.ScrollPhase) bool {
	delta = sanitizeFloat32(delta)
	s.Spec = resolveScrollSpec(s.Spec)
	prev := s.Offset
	lim := overscrollLimit(float64(s.Spec.ViewportSize))
	if precise {
		if phase == input.ScrollPhaseEnded || phase == input.ScrollPhaseCancelled {
			if s.Offset < s.Spec.MinOffset || s.Offset > s.Spec.MaxOffset {
				s.startBounce()
			} else if len(s.Spec.SnapPoints) > 0 || s.Spec.SnapInterval > 0 {
				s.snapToNearest()
			}
			return s.Bouncing || s.Offset != prev
		}
		if delta == 0 {
			return false
		}
		s.Bouncing, s.Flinging, s.WheelSmoothing = false, false, false
		raw := s.unrubberOffset(lim) + float64(delta)
		if raw < float64(s.Spec.MinOffset) {
			s.Offset = float32(float64(s.Spec.MinOffset) - rubberBandOverscroll(float64(s.Spec.MinOffset)-raw, lim))
		} else if raw > float64(s.Spec.MaxOffset) {
			s.Offset = float32(float64(s.Spec.MaxOffset) + rubberBandOverscroll(raw-float64(s.Spec.MaxOffset), lim))
		} else {
			s.Offset = float32(raw)
		}
		s.Target = clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset)
		return s.Offset != prev
	}
	// Discrete wheel: smooth toward clamped target.
	s.Bouncing, s.Flinging = false, false
	base := s.Offset
	if s.WheelSmoothing {
		base = s.Target
	}
	s.Target = clampF32(base+delta, s.Spec.MinOffset, s.Spec.MaxOffset)
	if len(s.Spec.SnapPoints) > 0 || s.Spec.SnapInterval > 0 {
		s.Target = s.nearestSnap(s.Target)
	}
	s.WheelSmoothing = math.Abs(float64(s.Target-s.Offset)) > 0.1
	if !s.WheelSmoothing {
		s.Offset = s.Target
	}
	return s.WheelSmoothing || s.Offset != prev
}

// Active reports whether scroll inertia, wheel smoothing, or bounceback is running.
func (s *ScrollState) Active() bool { return s.Bouncing || s.Flinging || s.WheelSmoothing }

// Step advances scroll smoothing and bounceback by dt seconds, returning true if Offset changed.
func (s *ScrollState) Step(dt float64, reducedMotion bool) bool {
	if !s.Active() || dt <= 0 {
		return false
	}
	prev := s.Offset
	s.Spec = resolveScrollSpec(s.Spec)
	if reducedMotion {
		s.Offset = clampF32(s.Target, s.Spec.MinOffset, s.Spec.MaxOffset)
		s.Velocity, s.Bouncing, s.Flinging, s.WheelSmoothing = 0, false, false, false
		return s.Offset != prev
	}
	if s.WheelSmoothing {
		alpha := 1.0 - math.Exp(-s.Spec.Friction*dt)
		s.Offset += float32(alpha) * (s.Target - s.Offset)
		if math.Abs(float64(s.Target-s.Offset)) <= 0.25 {
			s.Offset, s.WheelSmoothing = s.Target, false
		}
	}
	if s.Bouncing {
		slot := springSlot{
			value:    float64(s.Offset),
			target:   float64(s.Target),
			velocity: float64(s.Velocity),
			spec:     resolveSpringSpec(SpringSpec{Stiffness: s.Spec.BounceStiffness, Damping: s.Spec.BounceDamping, Mass: 1, SettleEps: 0.25, VelocityEps: 1.0}),
			active:   true,
		}
		slot.step(dt, false)
		s.Offset, s.Velocity, s.Bouncing = float32(slot.value), float32(slot.velocity), slot.active
	}
	return s.Offset != prev
}

func (s *ScrollState) unrubberOffset(lim float64) float64 {
	if s.Offset < s.Spec.MinOffset {
		return float64(s.Spec.MinOffset) - unRubberBandOverscroll(float64(s.Spec.MinOffset-s.Offset), lim)
	}
	if s.Offset > s.Spec.MaxOffset {
		return float64(s.Spec.MaxOffset) + unRubberBandOverscroll(float64(s.Offset-s.Spec.MaxOffset), lim)
	}
	return float64(s.Offset)
}

func (s *ScrollState) startBounce() {
	s.Target = clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset)
	s.Bouncing = math.Abs(float64(s.Target-s.Offset)) > 0.25
	if !s.Bouncing {
		s.Offset = s.Target
	}
}

func (s *ScrollState) snapToNearest() {
	s.Target = s.nearestSnap(clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset))
	s.Bouncing = math.Abs(float64(s.Target-s.Offset)) > 0.25
	if !s.Bouncing {
		s.Offset = s.Target
	}
}

func (s *ScrollState) nearestSnap(pos float32) float32 {
	best, bestDist := pos, float32(math.MaxFloat32)
	if len(s.Spec.SnapPoints) > 0 {
		for _, pt := range s.Spec.SnapPoints {
			pt = clampF32(pt, s.Spec.MinOffset, s.Spec.MaxOffset)
			if d := float32(math.Abs(float64(pt - pos))); d < bestDist {
				best, bestDist = pt, d
			}
		}
		return best
	}
	if s.Spec.SnapInterval > 0 {
		k := float32(math.Round(float64(pos-s.Spec.MinOffset) / float64(s.Spec.SnapInterval)))
		return clampF32(s.Spec.MinOffset+k*s.Spec.SnapInterval, s.Spec.MinOffset, s.Spec.MaxOffset)
	}
	return pos
}

func clampF32(v, lo, hi float32) float32 { return min(max(v, lo), hi) }
