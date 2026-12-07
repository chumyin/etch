package motion

import (
	"github.com/ekesti/etch/sys/input"
	"math"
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

type scrollSlot struct {
	alive              bool
	active             bool
	dragging           bool
	bouncing           bool
	wheelActive        bool
	osMomentum         bool
	momentumBlockedDir int8
	gen                uint16
	spec               ScrollSpec
	offset             float64
	velocity           float64
	target             float64
	hasSnap            bool
	onSettle           func()
	observer           func()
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
			sc.wheelActive = false
			sc.active = true
		} else if sc.wheelActive {
			sc.active = true
		}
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
// into scroll track id.
func (m *Manager) ApplyScroll(id TrackID, delta float32, phase input.ScrollPhase, precise bool, dtSec float64, onSettle func()) bool {
	return m.ApplyScrollMomentum(id, delta, phase, precise, false, dtSec, onSettle)
}

// ApplyScrollMomentum feeds a trackpad/wheel scroll event into scroll track id,
// applying exact 1:1 deltas for direct/OS-momentum events without synthetic momentum
// coasting, and exponential target smoothing without overshoot for discrete wheel notches.
func (m *Manager) ApplyScrollMomentum(id TrackID, delta float32, phase input.ScrollPhase, precise, momentum bool, dtSec float64, onSettle func()) bool {
	_ = dtSec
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
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)

	if !precise && phase == input.ScrollPhaseNone {
		// Discrete wheel notch: smoothly converge to exact base+d (1.0x distance, zero overshoot).
		base := min(max(sc.offset, minO), maxO)
		if sc.wheelActive {
			base = min(max(sc.target, minO), maxO)
		}
		nextTarget := min(max(base+d, minO), maxO)
		sc.hasSnap = false
		if snap, ok := sc.nearestSnap(nextTarget); ok {
			nextTarget = snap
			sc.hasSnap = true
		}
		if !sc.inBounds(sc.offset) {
			sc.offset = min(max(sc.offset, minO), maxO)
		}
		sc.dragging = false
		sc.bouncing = false
		sc.osMomentum = false
		sc.momentumBlockedDir = 0
		sc.velocity = 0
		sc.target = nextTarget
		if math.Abs(sc.target-sc.offset) <= 0.25 {
			sc.offset = sc.target
			sc.wheelActive = false
			sc.active = false
			if sc.onSettle != nil {
				sc.onSettle = nil
			}
		} else {
			sc.wheelActive = true
			sc.active = true
		}
	} else {
		dim := float64(sc.spec.ViewportSize)
		pushesOutward := (sc.offset < minO && d < 0) || (sc.offset > maxO && d > 0)
		switch phase {
		case input.ScrollPhaseMayBegin:
			sc.dragging = true
			sc.osMomentum = false
			sc.wheelActive = false
			sc.momentumBlockedDir = 0
			sc.velocity = 0
			sc.hasSnap = false
			if sc.inBounds(sc.offset) {
				sc.bouncing = false
				sc.active = false
			}
		case input.ScrollPhaseBegan, input.ScrollPhaseChanged:
			if momentum {
				if (sc.momentumBlockedDir > 0 && d >= 0) || (sc.momentumBlockedDir < 0 && d <= 0) {
					// Boundary already hit in this OS momentum gesture; ignore remaining outward/zero tail events
					// even after the return spring settles back into bounds.
					break
				}
				if sc.bouncing && !sc.inBounds(sc.offset) && (d == 0 || pushesOutward) {
					// Preserve active bounds bounce instead of fighting it with OS momentum tails.
					if sc.offset < minO {
						sc.momentumBlockedDir = -1
					} else {
						sc.momentumBlockedDir = 1
					}
					break
				}
				sc.momentumBlockedDir = 0
				rawNext := sc.offset + d
				if rawNext < minO || rawNext > maxO {
					// OS momentum hit or crossed a boundary from afar: absorb with heavily damped bump and bounce immediately.
					impactLimit := min(dim*0.12, 48.0)
					if dim > 0 && impactLimit < 16.0 {
						impactLimit = 16.0
					}
					if rawNext < minO {
						bump := rubberBandOverscroll((minO-rawNext)*0.35, impactLimit)
						sc.offset = minO - bump
						sc.target = minO
						sc.momentumBlockedDir = -1
					} else {
						bump := rubberBandOverscroll((rawNext-maxO)*0.35, impactLimit)
						sc.offset = maxO + bump
						sc.target = maxO
						sc.momentumBlockedDir = 1
					}
					sc.osMomentum = false
					sc.dragging = false
					sc.wheelActive = false
					sc.velocity = 0
					sc.bouncing = true
					sc.hasSnap = true
					sc.active = true
					break
				}
				sc.offset = rawNext
				sc.osMomentum = true
				sc.dragging = false
				sc.bouncing = false
				sc.wheelActive = false
				sc.velocity = 0
				sc.hasSnap = false
				sc.active = false
				break
			}
			sc.dragging = true
			sc.osMomentum = false
			sc.bouncing = false
			sc.wheelActive = false
			sc.momentumBlockedDir = 0
			sc.velocity = 0
			sc.hasSnap = false
			sc.applyDirectDelta(d)
			sc.active = false
		case input.ScrollPhaseEnded:
			sc.dragging = false
			sc.osMomentum = false
			if momentum {
				sc.momentumBlockedDir = 0
				if !sc.bouncing {
					sc.wheelActive = false
					sc.velocity = 0
					sc.armBounceOrSnap()
				}
			} else {
				sc.wheelActive = false
				sc.velocity = 0
				if d != 0 {
					sc.applyDirectDelta(d)
				}
				if sc.offset < minO {
					sc.momentumBlockedDir = -1
				} else if sc.offset > maxO {
					sc.momentumBlockedDir = 1
				} else {
					sc.momentumBlockedDir = 0
				}
				sc.armBounceOrSnap()
			}
		case input.ScrollPhaseCancelled:
			sc.dragging = false
			sc.osMomentum = false
			sc.momentumBlockedDir = 0
			if !momentum || !sc.bouncing {
				sc.wheelActive = false
				sc.velocity = 0
				sc.armBounceOrSnap()
			}
		default:
			// Unphased precise delta: 1:1 displacement only (bounce/snap if out-of-bounds or on snap points).
			sc.dragging = false
			sc.osMomentum = false
			sc.wheelActive = false
			sc.momentumBlockedDir = 0
			sc.velocity = 0
			sc.bouncing = false
			sc.applyDirectDelta(d)
			sc.armBounceOrSnap()
		}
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
		sc.dragging, sc.bouncing, sc.wheelActive, sc.osMomentum, sc.hasSnap, sc.active, sc.onSettle = false, false, false, false, false, false, nil
		sc.momentumBlockedDir = 0
		if onSettle != nil {
			m.pending = append(m.pending, settleTask{fn: onSettle})
		}
		m.snapSeq++
		m.mutateSeq++
		return true
	}
	wasActive := sc.active
	sc.target = targ
	sc.wheelActive = false
	sc.osMomentum = false
	sc.dragging = false
	sc.bouncing = true
	sc.hasSnap = true
	sc.active = true
	sc.momentumBlockedDir = 0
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
	sc.offset, sc.target, sc.velocity, sc.dragging, sc.bouncing, sc.wheelActive, sc.osMomentum, sc.hasSnap, sc.active, sc.onSettle = off, off, 0, false, false, false, false, false, false, nil
	sc.momentumBlockedDir = 0
	m.mutateSeq++
	m.snapSeq++
	return true
}

// HasActiveScrollGesture reports whether any scroll track is actively tracking
// a finger drag or OS-driven momentum coast (for high-refresh frame pacing without
// inflating ActiveCount).
func (m *Manager) HasActiveScrollGesture() bool {
	if m == nil {
		return false
	}
	for i := 1; i < len(m.scrolls); i++ {
		sc := &m.scrolls[i]
		if sc.alive && (sc.dragging || sc.osMomentum) {
			return true
		}
	}
	return false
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

func (sc *scrollSlot) applyDirectDelta(d float64) {
	if d == 0 {
		return
	}
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
	limit := overscrollLimit(float64(sc.spec.ViewportSize))
	// Un-apply prior rubber-band compression before adding d so dragging deeper into
	// overscroll remains strictly monotonic while never exceeding limit.
	rawOff := sc.offset
	if sc.offset < minO {
		rawOff = minO - unRubberBandOverscroll(minO-sc.offset, limit)
	} else if sc.offset > maxO {
		rawOff = maxO + unRubberBandOverscroll(sc.offset-maxO, limit)
	}
	next := rawOff + d
	if next < minO {
		next = minO - rubberBandOverscroll(minO-next, limit)
	} else if next > maxO {
		next = maxO + rubberBandOverscroll(next-maxO, limit)
	}
	sc.offset = next
}

func (sc *scrollSlot) armBounceOrSnap() {
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
	sc.wheelActive = false
	sc.velocity = 0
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
	if snap, ok := sc.nearestSnap(sc.offset); ok && math.Abs(snap-sc.offset) > 0.25 {
		sc.target = snap
		sc.bouncing = true
		sc.hasSnap = true
		sc.active = true
		return
	}
	sc.bouncing = false
	sc.hasSnap = false
	sc.active = false
	if sc.onSettle != nil {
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
		// While finger is down in 1:1 tracking, ApplyScrollMomentum drives offset directly.
		return false
	}
	minO, maxO := float64(sc.spec.MinOffset), float64(sc.spec.MaxOffset)
	if reducedMotion {
		prev := sc.offset
		targ := min(max(sc.offset, minO), maxO)
		if sc.wheelActive || sc.hasSnap {
			targ = min(max(sc.target, minO), maxO)
		}
		sc.offset = targ
		sc.velocity = 0
		sc.wheelActive = false
		sc.bouncing = false
		sc.active = false
		return sc.offset != prev
	}
	if dt <= 0 {
		return false
	}

	prev := sc.offset
	if sc.wheelActive {
		// Exponential target convergence without overshoot for discrete wheel notches.
		alpha := 1 - math.Exp(-sc.spec.Friction*dt)
		sc.offset += (sc.target - sc.offset) * alpha
		if math.Abs(sc.target-sc.offset) <= 0.25 {
			sc.offset = sc.target
			sc.wheelActive = false
			sc.active = false
		}
		return sc.offset != prev
	}

	if sc.bouncing || sc.offset < minO || sc.offset > maxO || sc.hasSnap {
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
			sc.hasSnap = false
		}
		return sc.offset != prev
	}

	sc.velocity = 0
	sc.active = false
	return false
}
