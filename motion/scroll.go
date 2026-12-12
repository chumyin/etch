package motion

import (
	"math"
	"time"

	"github.com/ekesti/etch/sys/input"
)

// ScrollSpec configures 1:1 tracking, rubber-band bounce, discrete wheel smoothing,
// and optional snap points for one axis of a scrollable container.
type ScrollSpec struct {
	MinOffset, MaxOffset, ViewportSize float32
	Friction                           float64 // discrete wheel approach rate (1/s, default 18.0)
	BounceStiffness, BounceDamping     float64 // overscroll/snap return spring (default 280/34)
	BounceMass                         float64 // return spring mass (default 1)
	BounceSettleEps, BounceVelEps      float64 // DIP settle tolerances (default 0.25/1.0)
	OverscrollResist, OverscrollLimit  float64 // rubber-band coeff (default 0.55) & max DIPs (0 = auto)
	SnapInterval                       float32
	SnapPoints                         []float32
}

const (
	defaultWheelFriction = 18.0
	rubberBandCoeff      = 0.55
	maxReleaseSpeed      = float32(1200)
	gestureRunGap        = 100 * time.Millisecond
)

func posOr(v, fb float64) float64 {
	if v = sanitizeFloat64(v); v > 0 {
		return v
	}
	return fb
}

func resolveScrollSpec(s ScrollSpec) ScrollSpec {
	s.MinOffset, s.MaxOffset = sanitizeFloat32(s.MinOffset), sanitizeFloat32(s.MaxOffset)
	s.MaxOffset = max(s.MaxOffset, s.MinOffset)
	if s.ViewportSize = sanitizeFloat32(s.ViewportSize); !(s.ViewportSize > 0) {
		s.ViewportSize = 400
	}
	s.Friction = posOr(s.Friction, defaultWheelFriction)
	s.BounceStiffness = posOr(s.BounceStiffness, 280)
	s.BounceDamping = posOr(s.BounceDamping, 34)
	if s.BounceMass = sanitizeFloat64(s.BounceMass); !(s.BounceMass > 0.001) {
		s.BounceMass = 1
	}
	s.BounceSettleEps = posOr(s.BounceSettleEps, 0.25)
	s.BounceVelEps = posOr(s.BounceVelEps, 1.0)
	s.OverscrollResist = posOr(s.OverscrollResist, rubberBandCoeff)
	s.OverscrollLimit = posOr(s.OverscrollLimit, 0)
	if s.SnapInterval = sanitizeFloat32(s.SnapInterval); !(s.SnapInterval > 0) {
		s.SnapInterval = 0
	}
	return s
}

func resolveScrollSpring(spec SpringSpec) SpringSpec {
	spec.SettleEps = posOr(spec.SettleEps, 0.25)
	spec.VelocityEps = posOr(spec.VelocityEps, 1.0)
	return resolveSpringSpec(spec)
}

func overscrollLimit(dim float64) float64 {
	if !(dim > 0) {
		return 32
	}
	return max(min(dim*0.30, 180.0), 32.0)
}

func rubberBandOverscroll(over, limit, resist float64) float64 {
	if !(over > 0) || !(limit > 0) {
		return 0
	}
	x := over * resist
	return (x * limit) / (limit + x)
}

func unRubberBandOverscroll(compressed, limit, resist float64) float64 {
	if !(compressed > 0) || !(limit > 0) {
		return 0
	}
	if rem := limit - compressed; rem > 1e-6 {
		return (compressed * limit) / (resist * rem)
	}
	return limit * 1e6
}

// ScrollState is a 1-axis scroll tracker with rubber-band overscroll, momentum edge capture,
// discrete wheel smoothing, and snap-point/programmatic spring animations.
type ScrollState struct {
	Offset, Target, Velocity float32
	Spec                     ScrollSpec
	WheelSmoothing, Bouncing bool
	Flinging                 bool // retired (dev telemetry compat); never keeps Active() alive
	coasting, hasAnimSpring  bool
	animSpring               SpringSpec
	gestVel                  float32
	lastEventTime            time.Duration
	hasEventTime             bool
}

func (s *ScrollState) overscrollLim() float64 {
	if s.Spec.OverscrollLimit > 0 {
		return s.Spec.OverscrollLimit
	}
	return overscrollLimit(float64(s.Spec.ViewportSize))
}

func (s *ScrollState) bounceSpringSpec() SpringSpec {
	return resolveSpringSpec(SpringSpec{
		Stiffness: s.Spec.BounceStiffness, Damping: s.Spec.BounceDamping, Mass: s.Spec.BounceMass,
		SettleEps: s.Spec.BounceSettleEps, VelocityEps: s.Spec.BounceVelEps,
	})
}

func (s *ScrollState) activeSpringSpec() SpringSpec {
	if s.hasAnimSpring {
		return s.animSpring
	}
	return s.bounceSpringSpec()
}

// Configure updates scroll bounds and physics spec without clearing offset (clamps if idle).
func (s *ScrollState) Configure(spec ScrollSpec) {
	s.Spec = resolveScrollSpec(spec)
	if !s.Bouncing && !s.WheelSmoothing {
		s.Offset = clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset)
		s.Target = s.Offset
	} else if s.Bouncing {
		s.Target = clampF32(s.Target, s.Spec.MinOffset, s.Spec.MaxOffset)
		sp := s.activeSpringSpec()
		if math.Abs(float64(s.Target-s.Offset)) <= sp.SettleEps && math.Abs(float64(s.Velocity)) <= sp.VelocityEps {
			s.Offset, s.Velocity, s.Bouncing, s.hasAnimSpring = s.Target, 0, false, false
		}
	}
}

// AnimateTo smoothly springs Offset toward clamped target using the container's default spring.
func (s *ScrollState) AnimateTo(target float32) bool { return s.AnimateToSpec(target, SpringSpec{}) }

// AnimateToSpec smoothly springs Offset toward clamped target honoring spec when Stiffness > 0 or Instant.
func (s *ScrollState) AnimateToSpec(target float32, spec SpringSpec) bool {
	s.Spec = resolveScrollSpec(s.Spec)
	prev := s.Offset
	s.Target = clampF32(sanitizeFloat32(target), s.Spec.MinOffset, s.Spec.MaxOffset)
	s.WheelSmoothing, s.Flinging, s.coasting = false, false, false
	if spec.Instant {
		s.Offset, s.Velocity, s.Bouncing, s.hasAnimSpring = s.Target, 0, false, false
		return s.Offset != prev
	}
	sp := s.bounceSpringSpec()
	if spec.Stiffness > 0 {
		sp = resolveScrollSpring(spec)
		s.animSpring, s.hasAnimSpring = sp, true
	} else {
		s.hasAnimSpring = false
	}
	if sp.InitialVelocity != 0 && !s.Bouncing {
		s.Velocity = float32(sp.InitialVelocity)
	}
	if math.Abs(float64(s.Target-s.Offset)) > sp.SettleEps || math.Abs(float64(s.Velocity)) > sp.VelocityEps {
		s.Bouncing = true
		return true
	}
	s.Offset, s.Velocity, s.Bouncing, s.hasAnimSpring = s.Target, 0, false, false
	return s.Offset != prev
}

// ApplyWheel applies a scroll wheel/trackpad delta (in DIPs) at input phase, returning true if changed.
func (s *ScrollState) ApplyWheel(delta float32, precise bool, phase input.ScrollPhase) bool {
	return s.ApplyWheelEvent(delta, precise, phase, input.ScrollPhaseNone, 0)
}

func (s *ScrollState) observeVelocity(dVal float32, now time.Duration) {
	if dVal == 0 || now <= 0 {
		return
	}
	const frameSpan = float32(1.0 / 60.0)
	if !s.hasEventTime {
		s.gestVel, s.lastEventTime, s.hasEventTime = dVal/frameSpan, now, true
		return
	}
	gap := now - s.lastEventTime
	if gap <= 0 || gap > gestureRunGap || dVal*s.gestVel < 0 {
		s.gestVel = dVal / frameSpan
	} else {
		s.gestVel += (float32(float64(dVal)/max(gap.Seconds(), 1.0/120.0)) - s.gestVel) * 0.5
	}
	s.lastEventTime = now
}

func (s *ScrollState) applyMomentum(delta float32, momentum input.ScrollPhase, now time.Duration, prev float32, resist float64) bool {
	s.WheelSmoothing, s.Flinging = false, false
	if momentum == input.ScrollPhaseEnded || momentum == input.ScrollPhaseCancelled {
		s.coasting = false
		if s.Offset < s.Spec.MinOffset || s.Offset > s.Spec.MaxOffset {
			if !s.Bouncing {
				s.startBounce()
			}
		} else if !s.Bouncing && (len(s.Spec.SnapPoints) > 0 || s.Spec.SnapInterval > 0) {
			s.snapToNearest()
		}
		return s.Bouncing || s.Offset != prev
	}
	if delta == 0 {
		return s.Bouncing
	}
	if s.Offset < s.Spec.MinOffset || s.Offset > s.Spec.MaxOffset {
		if (s.Offset < s.Spec.MinOffset && delta < 0) || (s.Offset > s.Spec.MaxOffset && delta > 0) {
			if !s.coasting {
				s.coasting = true
				if !s.Bouncing {
					s.startBounce()
				}
			}
			return s.Bouncing
		}
		if s.Velocity*(s.Offset-clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset)) > 0 {
			s.Velocity = 0
		}
		if !s.Bouncing {
			s.startBounce()
		}
		return s.Bouncing
	}
	s.observeVelocity(delta, now)
	next := s.Offset + delta
	if next < s.Spec.MinOffset || next > s.Spec.MaxOffset {
		if !s.coasting {
			edge := clampF32(next, s.Spec.MinOffset, s.Spec.MaxOffset)
			s.coasting, s.Offset, s.Target = true, edge, edge
			vel := s.gestVel
			if vel == 0 || vel*delta <= 0 {
				vel = delta * 60
			}
			s.Velocity = clampF32(vel*float32(resist), -maxReleaseSpeed, maxReleaseSpeed)
			s.startBounce()
		}
		return s.Bouncing || s.Offset != prev
	}
	s.coasting, s.Bouncing, s.hasAnimSpring = false, false, false
	s.Offset, s.Target = next, next
	return s.Offset != prev
}

// ApplyWheelEvent applies a scroll event with full macOS gesture phase, momentum phase, and monotonic timestamp.
func (s *ScrollState) ApplyWheelEvent(delta float32, precise bool, phase, momentum input.ScrollPhase, now time.Duration) bool {
	delta = sanitizeFloat32(delta)
	s.Spec = resolveScrollSpec(s.Spec)
	prev, lim, resist := s.Offset, s.overscrollLim(), s.Spec.OverscrollResist
	if momentum != input.ScrollPhaseNone {
		return s.applyMomentum(delta, momentum, now, prev, resist)
	}
	if precise {
		s.coasting, s.Flinging = false, false
		if phase == input.ScrollPhaseBegan {
			s.Bouncing, s.WheelSmoothing, s.hasAnimSpring = false, false, false
			s.Velocity, s.gestVel, s.hasEventTime, s.lastEventTime = 0, 0, now > 0, now
		}
		if phase == input.ScrollPhaseEnded || phase == input.ScrollPhaseCancelled {
			if s.Offset < s.Spec.MinOffset || s.Offset > s.Spec.MaxOffset {
				vel := s.gestVel
				if now > 0 && s.hasEventTime && now-s.lastEventTime > gestureRunGap {
					vel = 0
				}
				s.Velocity = clampF32(vel, -maxReleaseSpeed, maxReleaseSpeed)
				s.startBounce()
			} else if len(s.Spec.SnapPoints) > 0 || s.Spec.SnapInterval > 0 {
				s.Velocity = 0
				s.snapToNearest()
			}
			s.gestVel, s.hasEventTime = 0, false
			return s.Bouncing || s.Offset != prev
		}
		if delta == 0 {
			return false
		}
		if s.Bouncing || s.WheelSmoothing {
			s.Velocity, s.gestVel, s.hasEventTime = 0, 0, false
		}
		s.Bouncing, s.WheelSmoothing, s.hasAnimSpring = false, false, false
		raw := s.unrubberOffset(lim, resist) + float64(delta)
		if raw < float64(s.Spec.MinOffset) {
			s.Offset = float32(float64(s.Spec.MinOffset) - rubberBandOverscroll(float64(s.Spec.MinOffset)-raw, lim, resist))
		} else if raw > float64(s.Spec.MaxOffset) {
			s.Offset = float32(float64(s.Spec.MaxOffset) + rubberBandOverscroll(raw-float64(s.Spec.MaxOffset), lim, resist))
		} else {
			s.Offset = float32(raw)
		}
		s.observeVelocity(s.Offset-prev, now)
		s.Target = clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset)
		return s.Offset != prev
	}
	s.Bouncing, s.Flinging, s.coasting, s.hasAnimSpring = false, false, false, false
	if delta == 0 {
		return s.WheelSmoothing
	}
	base := s.Offset
	if s.WheelSmoothing {
		if (s.Target-s.Offset)*delta >= 0 {
			base = s.Target
		} else {
			s.Velocity = 0
		}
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

// Active reports whether scroll wheel smoothing or bounce/programmatic spring is running.
func (s *ScrollState) Active() bool { return s.Bouncing || s.WheelSmoothing }

// Step advances scroll smoothing and bounceback by dt seconds, returning true if Offset changed.
func (s *ScrollState) Step(dt float64, reducedMotion bool) bool {
	if !s.Active() || dt <= 0 {
		return false
	}
	prev := s.Offset
	s.Spec = resolveScrollSpec(s.Spec)
	if reducedMotion {
		s.Offset = clampF32(s.Target, s.Spec.MinOffset, s.Spec.MaxOffset)
		s.Velocity, s.Bouncing, s.Flinging, s.WheelSmoothing, s.hasAnimSpring = 0, false, false, false, false
		return s.Offset != prev
	}
	if s.WheelSmoothing {
		s.Offset += float32(1.0-math.Exp(-s.Spec.Friction*dt)) * (s.Target - s.Offset)
		if math.Abs(float64(s.Target-s.Offset)) <= 0.25 {
			s.Offset, s.WheelSmoothing = s.Target, false
		}
	}
	if s.Bouncing {
		slot := springSlot{value: float64(s.Offset), target: float64(s.Target), velocity: float64(s.Velocity), spec: s.activeSpringSpec(), active: true}
		slot.step(dt, false)
		s.Offset, s.Velocity, s.Bouncing = float32(slot.value), float32(slot.velocity), slot.active
		if !s.Bouncing {
			s.hasAnimSpring = false
		} else if lim := float32(s.overscrollLim()); s.Offset < s.Spec.MinOffset-lim {
			s.Offset, s.Velocity = s.Spec.MinOffset-lim, max(s.Velocity, 0)
		} else if s.Offset > s.Spec.MaxOffset+lim {
			s.Offset, s.Velocity = s.Spec.MaxOffset+lim, min(s.Velocity, 0)
		}
	}
	return s.Offset != prev
}

func (s *ScrollState) unrubberOffset(lim, resist float64) float64 {
	if s.Offset < s.Spec.MinOffset {
		return float64(s.Spec.MinOffset) - unRubberBandOverscroll(float64(s.Spec.MinOffset-s.Offset), lim, resist)
	}
	if s.Offset > s.Spec.MaxOffset {
		return float64(s.Spec.MaxOffset) + unRubberBandOverscroll(float64(s.Offset-s.Spec.MaxOffset), lim, resist)
	}
	return float64(s.Offset)
}

func (s *ScrollState) startBounce() {
	s.startBounceTo(clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset))
}

func (s *ScrollState) snapToNearest() {
	s.startBounceTo(s.nearestSnap(clampF32(s.Offset, s.Spec.MinOffset, s.Spec.MaxOffset)))
}

func (s *ScrollState) startBounceTo(target float32) {
	s.hasAnimSpring, s.Target = false, target
	sp := s.bounceSpringSpec()
	s.Bouncing = math.Abs(float64(s.Target-s.Offset)) > sp.SettleEps || math.Abs(float64(s.Velocity)) > sp.VelocityEps
	if !s.Bouncing {
		s.Offset, s.Velocity = s.Target, 0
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
