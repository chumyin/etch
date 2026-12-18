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
	Friction                           float64 // discrete wheel slow decay rate (1/s, default 10.0 = 1/100ms)
	BounceStiffness, BounceDamping     float64 // overscroll/snap return spring (default 280/34)
	BounceMass                         float64 // return spring mass (default 1)
	BounceSettleEps, BounceVelEps      float64 // DIP settle tolerances (default 0.25/1.0)
	OverscrollResist, OverscrollLimit  float64 // rubber-band coeff (default 0.55) & max DIPs (0 = auto)
	SnapInterval                       float32
	SnapPoints                         []float32
}

const (
	defaultWheelFriction = 10.0 // 1 / 100ms, matching Evil MyGo's wheelSlow
	wheelTakeRatio       = 0.25 // wheelTake / wheelSlow (25ms / 100ms)
	wheelSettleEps       = float32(0.25)
	wheelStillVel        = float32(8.0)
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
	offset, target, velocity float32
	spec                     ScrollSpec
	wheelSmoothing, bouncing bool
	coasting, hasAnimSpring  bool
	animSpring               SpringSpec
	gestVel                  float32
	lastEventTime            time.Duration
	hasEventTime             bool
}

// Value returns the current scroll offset in DIPs.
func (s *ScrollState) Value() float32 { return s.offset }

// Offset returns the current scroll offset in DIPs (alias of Value).
func (s *ScrollState) Offset() float32 { return s.offset }

// Target returns the current target scroll offset in DIPs.
func (s *ScrollState) Target() float32 { return s.target }

// Velocity returns the current scroll spring velocity in DIPs per second.
func (s *ScrollState) Velocity() float32 { return s.velocity }

// Spec returns the resolved ScrollSpec currently configured on s.
func (s *ScrollState) Spec() ScrollSpec { return s.spec }

// Bouncing reports whether s is currently running a bounce-back or programmatic spring.
func (s *ScrollState) Bouncing() bool { return s.bouncing }

// WheelSmoothing reports whether s is currently smoothing a discrete wheel step.
func (s *ScrollState) WheelSmoothing() bool { return s.wheelSmoothing }

// Snap immediately settles s at offset with zero velocity and stops active smoothing/bouncing.
func (s *ScrollState) Snap(offset float32) {
	v := sanitizeFloat32(offset)
	s.offset, s.target, s.velocity = v, v, 0
	s.wheelSmoothing, s.bouncing, s.coasting, s.hasAnimSpring = false, false, false, false
}

func (s *ScrollState) overscrollLim() float64 {
	if s.spec.OverscrollLimit > 0 {
		return s.spec.OverscrollLimit
	}
	return overscrollLimit(float64(s.spec.ViewportSize))
}

func (s *ScrollState) bounceSpringSpec() SpringSpec {
	return resolveSpringSpec(SpringSpec{
		Stiffness: s.spec.BounceStiffness, Damping: s.spec.BounceDamping, Mass: s.spec.BounceMass,
		SettleEps: s.spec.BounceSettleEps, VelocityEps: s.spec.BounceVelEps,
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
	s.spec = resolveScrollSpec(spec)
	if !s.bouncing && !s.wheelSmoothing {
		s.offset = clampF32(s.offset, s.spec.MinOffset, s.spec.MaxOffset)
		s.target = s.offset
	} else if s.bouncing {
		s.target = clampF32(s.target, s.spec.MinOffset, s.spec.MaxOffset)
		sp := s.activeSpringSpec()
		if math.Abs(float64(s.target-s.offset)) <= sp.SettleEps && math.Abs(float64(s.velocity)) <= sp.VelocityEps {
			s.offset, s.velocity, s.bouncing, s.hasAnimSpring = s.target, 0, false, false
		}
	}
}

// AnimateTo smoothly springs offset toward clamped target using the container's default spring.
func (s *ScrollState) AnimateTo(target float32) bool { return s.AnimateToSpec(target, SpringSpec{}) }

// AnimateToSpec smoothly springs offset toward clamped target honoring spec when Stiffness > 0 or Instant.
func (s *ScrollState) AnimateToSpec(target float32, spec SpringSpec) bool {
	s.spec = resolveScrollSpec(s.spec)
	prev := s.offset
	s.target = clampF32(sanitizeFloat32(target), s.spec.MinOffset, s.spec.MaxOffset)
	s.wheelSmoothing, s.coasting = false, false
	if spec.Instant {
		s.offset, s.velocity, s.bouncing, s.hasAnimSpring = s.target, 0, false, false
		return s.offset != prev
	}
	sp := s.bounceSpringSpec()
	if spec.Stiffness > 0 {
		sp = resolveScrollSpring(spec)
		s.animSpring, s.hasAnimSpring = sp, true
	} else {
		s.hasAnimSpring = false
	}
	if sp.InitialVelocity != 0 && !s.bouncing {
		s.velocity = float32(sp.InitialVelocity)
	}
	if math.Abs(float64(s.target-s.offset)) > sp.SettleEps || math.Abs(float64(s.velocity)) > sp.VelocityEps {
		s.bouncing = true
		return true
	}
	s.offset, s.velocity, s.bouncing, s.hasAnimSpring = s.target, 0, false, false
	return s.offset != prev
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
	s.wheelSmoothing = false
	if momentum == input.ScrollPhaseEnded || momentum == input.ScrollPhaseCancelled {
		s.coasting = false
		if s.offset < s.spec.MinOffset || s.offset > s.spec.MaxOffset {
			if !s.bouncing {
				s.startBounce()
			}
		} else if !s.bouncing && (len(s.spec.SnapPoints) > 0 || s.spec.SnapInterval > 0) {
			s.snapToNearest()
		}
		return s.bouncing || s.offset != prev
	}
	if delta == 0 {
		return s.bouncing
	}
	if s.offset < s.spec.MinOffset || s.offset > s.spec.MaxOffset {
		if (s.offset < s.spec.MinOffset && delta < 0) || (s.offset > s.spec.MaxOffset && delta > 0) {
			if !s.coasting {
				s.coasting = true
				if !s.bouncing {
					s.startBounce()
				}
			}
			return s.bouncing
		}
		if s.velocity*(s.offset-clampF32(s.offset, s.spec.MinOffset, s.spec.MaxOffset)) > 0 {
			s.velocity = 0
		}
		if !s.bouncing {
			s.startBounce()
		}
		return s.bouncing
	}
	s.observeVelocity(delta, now)
	next := s.offset + delta
	if next < s.spec.MinOffset || next > s.spec.MaxOffset {
		if !s.coasting {
			edge := clampF32(next, s.spec.MinOffset, s.spec.MaxOffset)
			s.coasting, s.offset, s.target = true, edge, edge
			vel := s.gestVel
			if vel == 0 || vel*delta <= 0 {
				vel = delta * 60
			}
			s.velocity = clampF32(vel*float32(resist), -maxReleaseSpeed, maxReleaseSpeed)
			s.startBounce()
		}
		return s.bouncing || s.offset != prev
	}
	s.coasting, s.bouncing, s.hasAnimSpring = false, false, false
	s.offset, s.target = next, next
	return s.offset != prev
}

// ApplyWheelEvent applies a scroll event with full macOS gesture phase, momentum phase, and monotonic timestamp.
func (s *ScrollState) ApplyWheelEvent(delta float32, precise bool, phase, momentum input.ScrollPhase, now time.Duration) bool {
	delta = sanitizeFloat32(delta)
	s.spec = resolveScrollSpec(s.spec)
	prev, lim, resist := s.offset, s.overscrollLim(), s.spec.OverscrollResist
	if momentum != input.ScrollPhaseNone {
		return s.applyMomentum(delta, momentum, now, prev, resist)
	}
	if precise {
		s.coasting = false
		if phase == input.ScrollPhaseBegan {
			s.bouncing, s.wheelSmoothing, s.hasAnimSpring = false, false, false
			s.velocity, s.gestVel, s.hasEventTime, s.lastEventTime = 0, 0, now > 0, now
		}
		if phase == input.ScrollPhaseEnded || phase == input.ScrollPhaseCancelled {
			if s.offset < s.spec.MinOffset || s.offset > s.spec.MaxOffset {
				vel := s.gestVel
				if now > 0 && s.hasEventTime && now-s.lastEventTime > gestureRunGap {
					vel = 0
				}
				s.velocity = clampF32(vel, -maxReleaseSpeed, maxReleaseSpeed)
				s.startBounce()
			} else if len(s.spec.SnapPoints) > 0 || s.spec.SnapInterval > 0 {
				s.velocity = 0
				s.snapToNearest()
			}
			s.gestVel, s.hasEventTime = 0, false
			return s.bouncing || s.offset != prev
		}
		if delta == 0 {
			return false
		}
		wasMoving := s.bouncing || s.wheelSmoothing
		priorVel := s.velocity
		s.bouncing, s.wheelSmoothing, s.hasAnimSpring = false, false, false
		s.velocity = 0
		raw := s.unrubberOffset(lim, resist) + float64(delta)
		if raw < float64(s.spec.MinOffset) {
			s.offset = float32(float64(s.spec.MinOffset) - rubberBandOverscroll(float64(s.spec.MinOffset)-raw, lim, resist))
		} else if raw > float64(s.spec.MaxOffset) {
			s.offset = float32(float64(s.spec.MaxOffset) + rubberBandOverscroll(raw-float64(s.spec.MaxOffset), lim, resist))
		} else {
			s.offset = float32(raw)
		}
		dOff := s.offset - prev
		if wasMoving && !s.hasEventTime && now > 0 && priorVel*dOff > 0 {
			const frameSpan = float32(1.0 / 60.0)
			s.gestVel = priorVel + (dOff/frameSpan-priorVel)*0.5
			s.lastEventTime = now
			s.hasEventTime = true
		} else {
			s.observeVelocity(dOff, now)
		}
		s.target = clampF32(s.offset, s.spec.MinOffset, s.spec.MaxOffset)
		return s.offset != prev
	}
	if delta == 0 {
		return s.Active()
	}
	wasBouncing := s.bouncing
	carryVel := float32(0)
	if wasBouncing {
		carryVel = s.velocity
	}
	s.bouncing, s.coasting, s.hasAnimSpring = false, false, false
	base := s.offset
	if s.wheelSmoothing {
		if (s.target-s.offset)*delta >= 0 {
			base = s.target
		} else {
			// Reversal: drop remaining travel and start fresh from current offset.
			s.velocity = 0
		}
	} else if wasBouncing && carryVel*delta > 0 {
		// Carry same-direction bounce velocity cleanly into the wheel glide.
		s.velocity = carryVel
	} else {
		s.velocity = 0
	}
	s.target = clampF32(base+delta, s.spec.MinOffset, s.spec.MaxOffset)
	if len(s.spec.SnapPoints) > 0 || s.spec.SnapInterval > 0 {
		s.target = s.nearestSnap(s.target)
	}
	remaining := s.target - s.offset
	if remaining == 0 {
		s.offset, s.velocity, s.wheelSmoothing = s.target, 0, false
		return s.offset != prev
	}
	slowSec, takeSec := s.wheelConstants()
	glide := remaining / slowSec
	if s.velocity*signF32(glide) < float32(math.Abs(float64(glide))) {
		s.velocity = glide
	}
	bound := float32(math.Abs(float64(remaining))) / takeSec
	s.velocity = clampF32(s.velocity, -bound, bound)
	s.wheelSmoothing = math.Abs(float64(remaining)) > float64(wheelSettleEps) || math.Abs(float64(s.velocity)) > float64(wheelStillVel)
	if !s.wheelSmoothing {
		s.offset, s.velocity = s.target, 0
	}
	return s.wheelSmoothing || s.offset != prev
}

// Active reports whether scroll wheel smoothing or bounce/programmatic spring is running.
func (s *ScrollState) Active() bool { return s.bouncing || s.wheelSmoothing }

// Step advances scroll smoothing and bounceback by dt, returning true if Offset changed.
func (s *ScrollState) Step(dt time.Duration, reducedMotion bool) bool {
	if !s.Active() || dt <= 0 {
		return false
	}
	dtSec := dt.Seconds()
	prev := s.offset
	s.spec = resolveScrollSpec(s.spec)
	if reducedMotion {
		s.offset = clampF32(s.target, s.spec.MinOffset, s.spec.MaxOffset)
		s.velocity, s.bouncing, s.wheelSmoothing, s.hasAnimSpring = 0, false, false, false
		return s.offset != prev
	}
	if s.wheelSmoothing {
		// Exact overdamped 2-time-constant discrete wheel spring (Evil MyGo WheelSpring):
		// slow decay holds the glide (default 100ms), quick decay absorbs excess carried velocity (default 25ms).
		slowSec, takeSec := s.wheelConstants()
		slow, quick := -1/float64(slowSec), -1/float64(takeSec)
		x, v := float64(s.offset-s.target), float64(s.velocity)
		b := (v - slow*x) / (quick - slow)
		a := x - b
		es, eq := math.Exp(slow*dtSec), math.Exp(quick*dtSec)
		s.offset = s.target + float32(a*es+b*eq)
		s.velocity = float32(slow*a*es + quick*b*eq)
		if math.Abs(float64(s.target-s.offset)) <= float64(wheelSettleEps) && math.Abs(float64(s.velocity)) <= float64(wheelStillVel) {
			s.offset, s.velocity, s.wheelSmoothing = s.target, 0, false
		}
	}
	if s.bouncing {
		slot := springSlot{value: float64(s.offset), target: float64(s.target), velocity: float64(s.velocity), spec: s.activeSpringSpec(), active: true}
		slot.step(dtSec, false)
		s.offset, s.velocity, s.bouncing = float32(slot.value), float32(slot.velocity), slot.active
		if !s.bouncing {
			s.hasAnimSpring = false
		} else if lim := float32(s.overscrollLim()); s.offset < s.spec.MinOffset-lim {
			s.offset, s.velocity = s.spec.MinOffset-lim, max(s.velocity, 0)
		} else if s.offset > s.spec.MaxOffset+lim {
			s.offset, s.velocity = s.spec.MaxOffset+lim, min(s.velocity, 0)
		}
	}
	return s.offset != prev
}

func (s *ScrollState) unrubberOffset(lim, resist float64) float64 {
	if s.offset < s.spec.MinOffset {
		return float64(s.spec.MinOffset) - unRubberBandOverscroll(float64(s.spec.MinOffset-s.offset), lim, resist)
	}
	if s.offset > s.spec.MaxOffset {
		return float64(s.spec.MaxOffset) + unRubberBandOverscroll(float64(s.offset-s.spec.MaxOffset), lim, resist)
	}
	return float64(s.offset)
}

func (s *ScrollState) startBounce() {
	s.startBounceTo(clampF32(s.offset, s.spec.MinOffset, s.spec.MaxOffset))
}

func (s *ScrollState) snapToNearest() {
	s.startBounceTo(s.nearestSnap(clampF32(s.offset, s.spec.MinOffset, s.spec.MaxOffset)))
}

func (s *ScrollState) startBounceTo(target float32) {
	s.hasAnimSpring, s.target = false, target
	sp := s.bounceSpringSpec()
	s.bouncing = math.Abs(float64(s.target-s.offset)) > sp.SettleEps || math.Abs(float64(s.velocity)) > sp.VelocityEps
	if !s.bouncing {
		s.offset, s.velocity = s.target, 0
	}
}

func (s *ScrollState) nearestSnap(pos float32) float32 {
	best, bestDist := pos, float32(math.MaxFloat32)
	if len(s.spec.SnapPoints) > 0 {
		for _, pt := range s.spec.SnapPoints {
			pt = clampF32(pt, s.spec.MinOffset, s.spec.MaxOffset)
			if d := float32(math.Abs(float64(pt - pos))); d < bestDist {
				best, bestDist = pt, d
			}
		}
		return best
	}
	if s.spec.SnapInterval > 0 {
		k := float32(math.Round(float64(pos-s.spec.MinOffset) / float64(s.spec.SnapInterval)))
		return clampF32(s.spec.MinOffset+k*s.spec.SnapInterval, s.spec.MinOffset, s.spec.MaxOffset)
	}
	return pos
}

func (s *ScrollState) wheelConstants() (slowSec, takeSec float32) {
	slowSec = float32(1.0 / s.spec.Friction)
	return slowSec, slowSec * wheelTakeRatio
}

func signF32(v float32) float32 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

func clampF32(v, lo, hi float32) float32 { return min(max(v, lo), hi) }
