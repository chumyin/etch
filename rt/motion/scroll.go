package motion

import (
	"github.com/ekesti/etch/sys/input"
	"math"
)

// ScrollSpec configures 1:1 tracking, rubber-band bounce, momentum coasting,
// and optional snap points for one axis of a scrollable container.
type ScrollSpec struct {
	MinOffset       float32
	MaxOffset       float32
	ViewportSize    float32
	Friction        float64 // exponential momentum decay rate (per second, default 7.5)
	BounceStiffness float64 // overscroll return spring stiffness (default 280)
	BounceDamping   float64 // overscroll return spring damping (default 34)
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
		s.Friction = 7.5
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

type scrollSlot struct {
	alive      bool
	active     bool
	dragging   bool
	bouncing   bool
	osMomentum bool
	gen        uint16
	spec       ScrollSpec
	offset     float64
	velocity   float64
	target     float64
	hasSnap    bool
	onSettle   func()
}

// AddScroll creates a single-axis scroll physics track initialized at initialOffset.
func (m *Manager) AddScroll(spec ScrollSpec, initialOffset float32) TrackID {
	if m == nil {
		return TrackID{}
	}
	spec = resolveScrollSpec(spec)
	off := min(max(sanitizeFloat64(float64(initialOffset)), float64(spec.MinOffset)), float64(spec.MaxOffset))

	var slotIdx uint32
	if n := len(m.freeScrolls); n > 0 {
		slotIdx = m.freeScrolls[n-1]
		m.freeScrolls = m.freeScrolls[:n-1]
	} else {
		slotIdx = uint32(len(m.scrolls))
		m.scrolls = append(m.scrolls, scrollSlot{})
	}
	sc := &m.scrolls[slotIdx]
	gen := sc.gen + 1
	if gen == 0 {
		gen = 1
	}
	*sc = scrollSlot{
		alive:  true,
		gen:    gen,
		spec:   spec,
		offset: off,
		target: off,
	}
	m.mutateSeq++
	m.snapSeq++
	return TrackID{Kind: TrackScroll, Gen: gen, Slot: slotIdx}
}

// SetScrollBounds updates min/max offsets and clamps settled offset cleanly.
func (m *Manager) SetScrollBounds(id TrackID, minOff, maxOff, viewportSize float32) bool {
	if m == nil || id.Kind != TrackScroll || int(id.Slot) >= len(m.scrolls) {
		return false
	}
	sc := &m.scrolls[id.Slot]
	if !sc.alive || sc.gen != id.Gen {
		return false
	}
	wasActive := sc.active
	sc.spec.MinOffset = sanitizeFloat32(minOff)
	sc.spec.MaxOffset = sanitizeFloat32(maxOff)
	if sc.spec.MaxOffset < sc.spec.MinOffset {
		sc.spec.MaxOffset = sc.spec.MinOffset
	}
	vp := sanitizeFloat32(viewportSize)
	if vp > 0 {
		sc.spec.ViewportSize = vp
	}
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
	sc.target = min(max(sc.target, minO), maxO)
	if sc.hasSnap {
		if snap, ok := sc.nearestSnap(sc.target); ok {
			sc.target = snap
		}
	}
	if !sc.dragging && !sc.active {
		clamped := min(max(sc.offset, minO), maxO)
		if clamped != sc.offset {
			m.snapSeq++
		}
		sc.offset = clamped
		sc.target = clamped
	} else {
		if sc.offset < minO || sc.offset > maxO {
			sc.bouncing = true
		}
		sc.active = true
	}
	if sc.osMomentum && !sc.bouncing && sc.inBounds(sc.offset) {
		sc.active = false
	}
	if sc.active != wasActive {
		if sc.active {
			m.activeCount++
		} else {
			m.activeCount--
		}
	}
	m.mutateSeq++
	return true
}

// ApplyScroll feeds a trackpad ScrollPhase delta or discrete wheel impulse (in DIPs)
// into scroll track id. dtSec is used to estimate release velocity during 1:1 tracking.
func (m *Manager) ApplyScroll(id TrackID, delta float32, phase input.ScrollPhase, precise bool, dtSec float64, onSettle func()) bool {
	return m.ApplyScrollMomentum(id, delta, phase, precise, false, dtSec, onSettle)
}

// ApplyScrollMomentum feeds a trackpad/wheel scroll event into scroll track id,
// distinguishing OS-generated momentum tail events (momentum == true) from direct
// finger tracking so active bounds springs are not cancelled or stalled during
// overscroll reversals.
func (m *Manager) ApplyScrollMomentum(id TrackID, delta float32, phase input.ScrollPhase, precise, momentum bool, dtSec float64, onSettle func()) bool {
	if m == nil || id.Kind != TrackScroll || int(id.Slot) >= len(m.scrolls) {
		return false
	}
	sc := &m.scrolls[id.Slot]
	if !sc.alive || sc.gen != id.Gen {
		return false
	}
	wasActive := sc.active
	prevOff := sc.offset
	if onSettle != nil {
		sc.onSettle = onSettle
	}
	d := sanitizeFloat64(float64(delta))

	if !precise && phase == input.ScrollPhaseNone {
		// Discrete wheel notch: launch momentum coast immediately (respecting snap points).
		sc.osMomentum = false
		sc.dragging = false
		sc.bouncing = false
		sc.velocity += d * sc.spec.Friction * 1.1
		if sc.velocity > 9000 {
			sc.velocity = 9000
		} else if sc.velocity < -9000 {
			sc.velocity = -9000
		}
		if !sc.inBounds(sc.offset) {
			sc.offset = min(max(sc.offset, float64(sc.spec.MinOffset)), float64(sc.spec.MaxOffset))
		}
		sc.armCoastOrBounce()
	} else {
		minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
		pushesOutward := (sc.offset < minO && d < 0) || (sc.offset > maxO && d > 0)
		switch phase {
		case input.ScrollPhaseMayBegin:
			sc.osMomentum = false
			sc.dragging = true
			if sc.inBounds(sc.offset) {
				sc.bouncing = false
			}
			sc.velocity = 0
			sc.hasSnap = false
		case input.ScrollPhaseBegan:
			if momentum {
				sc.osMomentum = true
				if !(sc.bouncing && !sc.inBounds(sc.offset) && (d == 0 || pushesOutward)) {
					sc.dragging = false
					sc.bouncing = false
					sc.velocity = 0
					sc.hasSnap = false
					sc.applyDirectDelta(d, dtSec)
				}
			} else {
				sc.osMomentum = false
				sc.dragging = true
				sc.bouncing = false
				sc.velocity = 0
				sc.hasSnap = false
				sc.applyDirectDelta(d, dtSec)
			}
		case input.ScrollPhaseChanged:
			if momentum {
				sc.osMomentum = true
			} else {
				sc.osMomentum = false
			}
			if momentum && sc.bouncing && !sc.inBounds(sc.offset) && (d == 0 || pushesOutward) {
				// Preserve active bounds bounce instead of fighting it with OS momentum tails.
				break
			}
			sc.dragging = !momentum
			sc.bouncing = false
			sc.hasSnap = false
			sc.applyDirectDelta(d, dtSec)
		case input.ScrollPhaseEnded:
			sc.dragging = false
			sc.bouncing = false
			if momentum {
				sc.osMomentum = false
				sc.velocity = 0
			} else {
				sc.osMomentum = false
				if d == 0 && (dtSec <= 0 || dtSec > 0.05) {
					sc.velocity = 0
				} else {
					sc.applyDirectDelta(d, dtSec)
				}
			}
			sc.armCoastOrBounce()
		case input.ScrollPhaseCancelled:
			sc.osMomentum = false
			sc.dragging = false
			sc.bouncing = false
			sc.velocity = 0
			sc.armCoastOrBounce()
		default:
			sc.osMomentum = false
			sc.dragging = false
			sc.bouncing = false
			sc.applyDirectDelta(d, dtSec)
			sc.armCoastOrBounce()
		}
	}
	if sc.osMomentum && !sc.bouncing && sc.inBounds(sc.offset) {
		sc.active = false
	}
	if sc.active != wasActive {
		if sc.active {
			m.activeCount++
		} else {
			m.activeCount--
		}
	}
	if !sc.active && sc.offset != prevOff {
		m.snapSeq++
	}
	m.mutateSeq++
	return true
}

// AnimateScrollTo smoothly springs scroll track id to clamped target offset,
// invoking optional onSettle when reached (or snapping immediately when already
// within settle epsilon or under ReducedMotion on Step).
func (m *Manager) AnimateScrollTo(id TrackID, target float32, onSettle func()) bool {
	if m == nil || id.Kind != TrackScroll || int(id.Slot) >= len(m.scrolls) {
		return false
	}
	sc := &m.scrolls[id.Slot]
	if !sc.alive || sc.gen != id.Gen {
		return false
	}
	targ := min(max(sanitizeFloat64(float64(target)), float64(sc.spec.MinOffset)), float64(sc.spec.MaxOffset))
	if math.Abs(sc.offset-targ) <= 0.1 && math.Abs(sc.velocity) <= 0.5 {
		if sc.active {
			m.activeCount--
		}
		sc.offset, sc.target, sc.velocity = targ, targ, 0
		sc.dragging, sc.bouncing, sc.hasSnap, sc.active, sc.onSettle = false, false, false, false, nil
		if onSettle != nil {
			m.pending = append(m.pending, settleTask{fn: onSettle})
		}
		m.snapSeq++
		m.mutateSeq++
		return true
	}
	wasActive := sc.active
	sc.target = targ
	sc.osMomentum = false
	sc.dragging = false
	sc.bouncing = true
	sc.hasSnap = true
	sc.active = true
	if onSettle != nil {
		sc.onSettle = onSettle
	}
	if !wasActive {
		m.activeCount++
	}
	m.mutateSeq++
	return true
}

// SetScrollOffset snaps id directly to offset with zero velocity.
func (m *Manager) SetScrollOffset(id TrackID, offset float32) bool {
	if m == nil || id.Kind != TrackScroll || int(id.Slot) >= len(m.scrolls) {
		return false
	}
	sc := &m.scrolls[id.Slot]
	if !sc.alive || sc.gen != id.Gen {
		return false
	}
	if sc.active {
		m.activeCount--
	}
	off := min(max(sanitizeFloat64(float64(offset)), float64(sc.spec.MinOffset)), float64(sc.spec.MaxOffset))
	sc.offset, sc.target, sc.velocity, sc.dragging, sc.bouncing, sc.osMomentum, sc.hasSnap, sc.active, sc.onSettle = off, off, 0, false, false, false, false, false, nil
	m.mutateSeq++
	m.snapSeq++
	return true
}

// ReleaseScroll frees scroll track id.
func (m *Manager) ReleaseScroll(id TrackID) bool {
	if m == nil || id.Kind != TrackScroll || id.Slot == 0 || int(id.Slot) >= len(m.scrolls) {
		return false
	}
	sc := &m.scrolls[id.Slot]
	if !sc.alive || sc.gen != id.Gen {
		return false
	}
	if sc.active {
		m.activeCount--
	}
	m.mutateSeq++
	gen := sc.gen
	*sc = scrollSlot{gen: gen}
	m.freeScrolls = append(m.freeScrolls, id.Slot)
	return true
}

func (sc *scrollSlot) inBounds(off float64) bool {
	return off >= float64(sc.spec.MinOffset) && off <= float64(sc.spec.MaxOffset)
}

func (sc *scrollSlot) applyDirectDelta(d, dtSec float64) {
	if d == 0 {
		return
	}
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
	dim := float64(sc.spec.ViewportSize)
	// Un-apply prior rubber-band compression before adding d so dragging deeper into
	// overscroll remains strictly monotonic.
	rawOff := sc.offset
	if sc.offset < minO {
		overCurr := minO - sc.offset
		if denom := dim - 0.55*overCurr; denom > 1 {
			rawOff = minO - (overCurr*dim)/denom
		} else {
			rawOff = minO - dim*10
		}
	} else if sc.offset > maxO {
		overCurr := sc.offset - maxO
		if denom := dim - 0.55*overCurr; denom > 1 {
			rawOff = maxO + (overCurr*dim)/denom
		} else {
			rawOff = maxO + dim*10
		}
	}
	next := rawOff + d
	if next < minO {
		over := minO - next
		next = minO - (over*dim)/(dim+over*0.55)
	} else if next > maxO {
		over := next - maxO
		next = maxO + (over*dim)/(dim+over*0.55)
	}
	applied := next - sc.offset
	sc.offset = next
	if dtSec > 0.001 && dtSec <= 0.1 {
		inst := applied / dtSec
		sc.velocity = sc.velocity*0.4 + inst*0.6
	}
	sc.active = true
}

func (sc *scrollSlot) armCoastOrBounce() {
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
	if sc.offset < minO {
		sc.target = minO
		sc.bouncing = true
		sc.hasSnap = true
		sc.active = true
		return
	}
	if sc.offset > maxO {
		sc.target = maxO
		sc.bouncing = true
		sc.hasSnap = true
		sc.active = true
		return
	}
	projected := sc.offset + sc.velocity/sc.spec.Friction
	projected = min(max(projected, minO), maxO)
	if snap, ok := sc.nearestSnap(projected); ok {
		sc.target = snap
		sc.hasSnap = true
	} else {
		sc.hasSnap = false
	}
	sc.active = math.Abs(sc.velocity) > 0.5 || (sc.hasSnap && math.Abs(sc.target-sc.offset) > 0.25)
	if !sc.active && sc.hasSnap {
		sc.offset = sc.target
	}
	if !sc.active && sc.onSettle != nil {
		// Nothing to animate; preserve existing non-active settle semantics without leaking stale fn.
		sc.onSettle = nil
	}
}

func (sc *scrollSlot) nearestSnap(pos float64) (float64, bool) {
	if len(sc.spec.SnapPoints) > 0 {
		found := false
		best := 0.0
		bestD := math.Inf(1)
		for _, p := range sc.spec.SnapPoints {
			pf := float64(p)
			if math.IsNaN(pf) || math.IsInf(pf, 0) {
				continue
			}
			if d := math.Abs(pos - pf); !found || d < bestD {
				best, bestD, found = pf, d, true
			}
		}
		if found {
			return min(max(best, float64(sc.spec.MinOffset)), float64(sc.spec.MaxOffset)), true
		}
	}
	if sc.spec.SnapInterval > 0 {
		step := float64(sc.spec.SnapInterval)
		snapped := math.Round((pos-float64(sc.spec.MinOffset))/step)*step + float64(sc.spec.MinOffset)
		return min(max(snapped, float64(sc.spec.MinOffset)), float64(sc.spec.MaxOffset)), true
	}
	return pos, false
}

func (sc *scrollSlot) step(dt float64, reducedMotion bool) bool {
	if sc.dragging {
		// While finger is down in 1:1 tracking, ApplyScroll drives offset directly.
		return false
	}
	if sc.osMomentum && !sc.bouncing && sc.inBounds(sc.offset) {
		return false
	}
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
	if reducedMotion {
		prev := sc.offset
		targ := min(max(sc.offset, minO), maxO)
		if sc.hasSnap {
			targ = sc.target
		}
		sc.offset = targ
		sc.velocity = 0
		sc.active = false
		return sc.offset != prev
	}
	if dt <= 0 {
		return false
	}

	prev := sc.offset
	if sc.bouncing || sc.offset < minO || sc.offset > maxO || (sc.hasSnap && math.Abs(sc.velocity) < 40) {
		targ := min(max(sc.target, minO), maxO)
		if sc.offset < minO && (!sc.hasSnap || targ < minO) {
			targ = minO
			sc.bouncing = true
		} else if sc.offset > maxO && (!sc.hasSnap || targ > maxO) {
			targ = maxO
			sc.bouncing = true
		}
		sp := springSlot{
			spec: SpringSpec{
				Stiffness:   sc.spec.BounceStiffness,
				Damping:     sc.spec.BounceDamping,
				Mass:        1,
				SettleEps:   0.1,
				VelocityEps: 0.5,
			},
			value:    sc.offset,
			velocity: sc.velocity,
			target:   targ,
			active:   true,
		}
		sp.step(dt, false)
		sc.offset = sp.value
		sc.velocity = sp.velocity
		sc.active = sp.active
		if !sc.active {
			sc.bouncing = false
		}
		return sc.offset != prev
	}

	// Momentum exponential decay in-bounds.
	decay := math.Exp(-sc.spec.Friction * dt)
	vNew := sc.velocity * decay
	dx := (sc.velocity - vNew) / sc.spec.Friction
	sc.offset += dx
	sc.velocity = vNew

	// Clamp softly if momentum hits bounds (trigger overscroll spring).
	if sc.offset < minO {
		sc.target = minO
		sc.bouncing = true
		sc.hasSnap = true
		sc.velocity *= 0.35
	} else if sc.offset > maxO {
		sc.target = maxO
		sc.bouncing = true
		sc.hasSnap = true
		sc.velocity *= 0.35
	} else if math.Abs(sc.velocity) <= 0.5 {
		sc.velocity = 0
		if sc.hasSnap && math.Abs(sc.target-sc.offset) > 0.1 {
			return sc.offset != prev
		}
		sc.active = false
	}
	return sc.offset != prev
}
