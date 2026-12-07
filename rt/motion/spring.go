package motion

import "math"

// RetargetMode controls behavior when SetSpringTarget retargets an active spring.
type RetargetMode uint8

const (
	// RetargetPreserveVelocity continues seamlessly from current position & velocity.
	RetargetPreserveVelocity RetargetMode = iota
	// RetargetLateTurn restarts with its impulse when target flips direction late
	// past LateTurnRatio (matching Neverland's late-turn feel).
	RetargetLateTurn
	// RetargetResetVelocity zeroes velocity when changing target.
	RetargetResetVelocity
)

// SpringSpec configures a parameterized spring track (no core-locked presets).
type SpringSpec struct {
	Stiffness       float64
	Damping         float64
	Mass            float64
	InitialVelocity float64
	RetargetMode    RetargetMode
	// LateTurnRatio is the fraction of prior span above which an opposing
	// retarget triggers late-turn impulse preservation/restart (default 0.65).
	LateTurnRatio float64
	SettleEps     float64
	VelocityEps   float64
	Instant       bool // snap immediately to target on start/retarget
}

// ForDIP returns a copy tuned for DIP coordinate/translation springs instead of unit [0..1] channels.
func (s SpringSpec) ForDIP() SpringSpec {
	s.SettleEps = 0.25
	s.VelocityEps = 1.0
	return s
}

var (
	// SpringSnappy is a crisp UI interaction spring spec.
	SpringSnappy = SpringSpec{Stiffness: 420, Damping: 36, Mass: 1, RetargetMode: RetargetLateTurn, LateTurnRatio: 0.65, SettleEps: 0.001, VelocityEps: 0.001}
	// SpringGentle is a softer panel/card movement spring spec.
	SpringGentle = SpringSpec{Stiffness: 220, Damping: 28, Mass: 1, RetargetMode: RetargetPreserveVelocity, SettleEps: 0.001, VelocityEps: 0.001}
	// SpringBouncy adds intentional overshoot before settling.
	SpringBouncy = SpringSpec{Stiffness: 340, Damping: 18, Mass: 1, RetargetMode: RetargetPreserveVelocity, SettleEps: 0.001, VelocityEps: 0.001}
	// SpringCritical is a critically damped spring (Damping = 2*sqrt(Stiffness*Mass)) with zero overshoot.
	SpringCritical = SpringSpec{Stiffness: 400, Damping: 40, Mass: 1, RetargetMode: RetargetPreserveVelocity, SettleEps: 0.001, VelocityEps: 0.001}
)

func resolveSpringSpec(s SpringSpec) SpringSpec {
	s.Stiffness = sanitizeFloat64(s.Stiffness)
	s.Damping = sanitizeFloat64(s.Damping)
	s.Mass = sanitizeFloat64(s.Mass)
	s.InitialVelocity = sanitizeFloat64(s.InitialVelocity)
	s.LateTurnRatio = sanitizeFloat64(s.LateTurnRatio)
	s.SettleEps = sanitizeFloat64(s.SettleEps)
	s.VelocityEps = sanitizeFloat64(s.VelocityEps)

	if s.Stiffness <= 0 {
		s.Stiffness = 300
	}
	if s.Damping < 0 {
		s.Damping = 0
	}
	if s.Mass <= 0.001 {
		s.Mass = 1
	}
	if s.LateTurnRatio <= 0 || s.LateTurnRatio >= 1 {
		s.LateTurnRatio = 0.65
	}
	if s.SettleEps <= 0 {
		s.SettleEps = 0.0005
	}
	if s.VelocityEps <= 0 {
		s.VelocityEps = 0.001
	}
	return s
}

type springSlot struct {
	alive    bool
	active   bool
	gen      uint16
	spec     SpringSpec
	value    float64
	velocity float64
	start    float64
	target   float64
	onSettle func()
	observer func()
}

// AddSpring allocates a spring initialized at initial with target and returns its TrackID.
func (m *Manager) AddSpring(spec SpringSpec, initial, target float32, onSettle func()) TrackID {
	if m == nil {
		return TrackID{}
	}
	spec = resolveSpringSpec(spec)
	initF := sanitizeFloat64(float64(initial))
	targF := sanitizeFloat64(float64(target))

	var slotIdx uint32
	if n := len(m.freeSprings); n > 0 {
		slotIdx = m.freeSprings[n-1]
		m.freeSprings = m.freeSprings[:n-1]
	} else {
		slotIdx = uint32(len(m.springs))
		m.springs = append(m.springs, springSlot{})
	}
	s := &m.springs[slotIdx]
	gen := s.gen + 1
	if gen == 0 {
		gen = 1
	}
	active := !spec.Instant && !m.reducedMotion && (math.Abs(targF-initF) > spec.SettleEps || math.Abs(spec.InitialVelocity) > spec.VelocityEps)
	*s = springSlot{
		alive:    true,
		active:   active,
		gen:      gen,
		spec:     spec,
		value:    initF,
		velocity: spec.InitialVelocity,
		start:    initF,
		target:   targF,
		onSettle: onSettle,
	}
	if active {
		m.activeCount++
	} else {
		s.value = targF
		s.velocity = 0
		m.snapSeq++
		if onSettle != nil {
			s.onSettle = nil
			m.pending = append(m.pending, settleTask{fn: onSettle})
		}
	}
	m.mutateSeq++
	return TrackID{Kind: TrackSpring, Gen: gen, Slot: slotIdx}
}

// SetSpringTarget retargets an existing spring track cleanly.
func (m *Manager) SetSpringTarget(id TrackID, target float32, spec *SpringSpec, onSettle func()) bool {
	if m == nil || id.Kind != TrackSpring || int(id.Slot) >= len(m.springs) {
		return false
	}
	s := &m.springs[id.Slot]
	if !s.alive || s.gen != id.Gen {
		return false
	}
	if spec != nil {
		s.spec = resolveSpringSpec(*spec)
	}
	targF := sanitizeFloat64(float64(target))
	oldTarget := s.target
	if targF == oldTarget && !s.active {
		if onSettle != nil {
			s.onSettle = nil
			m.pending = append(m.pending, settleTask{fn: onSettle})
		}
		return true
	}

	switch s.spec.RetargetMode {
	case RetargetResetVelocity:
		s.velocity = 0
		s.start = s.value
	case RetargetLateTurn:
		prevSpan := oldTarget - s.start
		newSpan := targF - s.value
		if prevSpan != 0 && newSpan != 0 && (prevSpan > 0) != (newSpan > 0) {
			progress := math.Abs(s.value-s.start) / math.Abs(prevSpan)
			s.start = s.value
			if progress >= s.spec.LateTurnRatio && (s.velocity > 0) != (newSpan > 0) {
				// Late reversal past threshold: restart cleanly toward the new target
				// rather than fighting stale forward momentum.
				s.velocity = 0
			}
		} else {
			s.start = s.value
		}
	default:
		s.start = s.value
	}

	s.target = targF
	if onSettle != nil {
		s.onSettle = onSettle
	}
	wasActive := s.active
	s.active = !s.spec.Instant && !m.reducedMotion && (math.Abs(s.target-s.value) > s.spec.SettleEps || math.Abs(s.velocity) > s.spec.VelocityEps)
	if s.active != wasActive {
		if s.active {
			m.activeCount++
		} else {
			m.activeCount--
		}
	}
	m.mutateSeq++
	if !s.active {
		if s.value != s.target {
			m.snapSeq++
		}
		s.value = s.target
		s.velocity = 0
		if s.onSettle != nil {
			fn := s.onSettle
			s.onSettle = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn})
		}
		if s.observer != nil {
			fn := s.observer
			s.observer = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
		}
	}
	return true
}

// SetSpringVelocity updates the velocity of an existing spring track without
// resetting its target or start position, waking it if outside rest tolerances.
func (m *Manager) SetSpringVelocity(id TrackID, velocity float32) bool {
	if m == nil || id.Kind != TrackSpring || int(id.Slot) >= len(m.springs) {
		return false
	}
	s := &m.springs[id.Slot]
	if !s.alive || s.gen != id.Gen {
		return false
	}
	vel := sanitizeFloat64(float64(velocity))
	if vel == s.velocity {
		return true
	}
	s.velocity = vel
	wasActive := s.active
	s.active = !s.spec.Instant && !m.reducedMotion && (math.Abs(s.target-s.value) > s.spec.SettleEps || math.Abs(s.velocity) > s.spec.VelocityEps)
	if s.active != wasActive {
		if s.active {
			m.activeCount++
		} else {
			m.activeCount--
		}
	}
	m.mutateSeq++
	if !s.active {
		if s.value != s.target {
			m.snapSeq++
		}
		s.value = s.target
		s.velocity = 0
		if s.onSettle != nil {
			fn := s.onSettle
			s.onSettle = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn})
		}
		if s.observer != nil {
			fn := s.observer
			s.observer = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
		}
	}
	return true
}

// SetSpringValue snaps a spring immediately to value with zero velocity.
func (m *Manager) SetSpringValue(id TrackID, value float32) bool {
	if m == nil || id.Kind != TrackSpring || int(id.Slot) >= len(m.springs) {
		return false
	}
	s := &m.springs[id.Slot]
	if !s.alive || s.gen != id.Gen {
		return false
	}
	if s.active {
		m.activeCount--
	}
	v := sanitizeFloat64(float64(value))
	s.value, s.start, s.target, s.velocity, s.active, s.onSettle, s.observer = v, v, v, 0, false, nil, nil
	m.mutateSeq++
	m.snapSeq++
	return true
}

// SpringVelocity returns the current instantaneous velocity (units/sec) of spring track id.
func (m *Manager) SpringVelocity(id TrackID) (float32, bool) {
	if m == nil || id.Kind != TrackSpring || int(id.Slot) >= len(m.springs) {
		return 0, false
	}
	s := &m.springs[id.Slot]
	if !s.alive || s.gen != id.Gen {
		return 0, false
	}
	return float32(s.velocity), true
}

// ReleaseSpring returns slot id to Manager's pool.
func (m *Manager) ReleaseSpring(id TrackID) bool {
	if m == nil || id.Kind != TrackSpring || id.Slot == 0 || int(id.Slot) >= len(m.springs) {
		return false
	}
	s := &m.springs[id.Slot]
	if !s.alive || s.gen != id.Gen {
		return false
	}
	if s.active {
		m.activeCount--
	}
	m.mutateSeq++
	gen := s.gen
	*s = springSlot{gen: gen}
	m.freeSprings = append(m.freeSprings, id.Slot)
	return true
}

func (s *springSlot) step(dt float64, reducedMotion bool) bool {
	if reducedMotion {
		changed := s.value != s.target
		s.value = s.target
		s.velocity = 0
		s.active = false
		return changed
	}
	if dt <= 0 {
		return false
	}
	prev := s.value
	invM := 1.0 / s.spec.Mass
	k := s.spec.Stiffness
	c := s.spec.Damping
	targ := s.target

	// Adaptive substepping keeps RK4 well inside its stability region even for very
	// stiff or light-mass springs without losing frame-rate independence.
	const maxStep = 1.0 / 240.0
	needStep := maxStep
	if omega := math.Sqrt(k * invM); omega > 0 {
		if lim := 1.8 / omega; lim < needStep {
			needStep = lim
		}
	}
	if dampRate := c * invM; dampRate > 0 {
		if lim := 1.8 / dampRate; lim < needStep {
			needStep = lim
		}
	}
	steps := int(math.Ceil(dt / needStep))
	if steps < 1 {
		steps = 1
	} else if steps > 256 {
		steps = 256
	}
	h := dt / float64(steps)

	x := s.value
	v := s.velocity
	for range steps {
		k1x := v
		k1v := (-k*(x-targ) - c*v) * invM

		x2 := x + 0.5*h*k1x
		v2 := v + 0.5*h*k1v
		k2x := v2
		k2v := (-k*(x2-targ) - c*v2) * invM

		x3 := x + 0.5*h*k2x
		v3 := v + 0.5*h*k2v
		k3x := v3
		k3v := (-k*(x3-targ) - c*v3) * invM

		x4 := x + h*k3x
		v4 := v + h*k3v
		k4x := v4
		k4v := (-k*(x4-targ) - c*v4) * invM

		x += (h / 6.0) * (k1x + 2*k2x + 2*k3x + k4x)
		v += (h / 6.0) * (k1v + 2*k2v + 2*k3v + k4v)
	}

	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(v) || math.IsInf(v, 0) ||
		(math.Abs(x-targ) <= s.spec.SettleEps && math.Abs(v) <= s.spec.VelocityEps) {
		s.value = targ
		s.velocity = 0
		s.active = false
	} else {
		s.value = x
		s.velocity = v
	}
	return s.value != prev
}
