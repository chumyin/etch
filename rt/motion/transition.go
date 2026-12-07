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

type transitionSlot struct {
	onSettle  func()
	observer  func()
	spec      TransitionSpec
	elapsed   time.Duration
	effective time.Duration
	from      float32
	to        float32
	value     float32
	gen       uint16
	alive     bool
	active    bool
	started   bool
}

// AddTransition allocates a master-clock Transition track initialized at initial
// and animating smoothly toward target.
func (m *Manager) AddTransition(spec TransitionSpec, initial, target float32, onSettle func()) TrackID {
	if m == nil {
		return TrackID{}
	}
	initial = sanitizeFloat32(initial)
	target = sanitizeFloat32(target)
	spec = sanitizeTransitionSpec(spec)

	var slotIdx uint32
	if n := len(m.freeTransitions); n > 0 {
		slotIdx = m.freeTransitions[n-1]
		m.freeTransitions = m.freeTransitions[:n-1]
	} else {
		slotIdx = uint32(len(m.transitions))
		m.transitions = append(m.transitions, transitionSlot{})
	}
	tr := &m.transitions[slotIdx]
	gen := tr.gen + 1
	if gen == 0 {
		gen = 1
	}
	id := TrackID{Kind: TrackTransition, Gen: gen, Slot: slotIdx}
	eff := spec.Duration
	active := !spec.Instant && !m.reducedMotion && initial != target && (eff > 0 || spec.Delay > 0)
	if !active {
		val := target
		if onSettle != nil {
			m.pending = append(m.pending, settleTask{track: id, fn: onSettle})
		}
		*tr = transitionSlot{
			alive:     true,
			active:    false,
			gen:       gen,
			spec:      spec,
			started:   true,
			effective: eff,
			from:      val,
			to:        val,
			value:     val,
		}
		m.snapSeq++
		m.mutateSeq++
		return id
	}

	*tr = transitionSlot{
		alive:     true,
		active:    true,
		gen:       gen,
		spec:      spec,
		effective: eff,
		from:      initial,
		to:        target,
		value:     initial,
		onSettle:  onSettle,
	}
	m.activeCount++
	m.mutateSeq++
	return id
}

// RetargetTransition smoothly redirects an existing Transition track from its
// current value toward newTarget without jumping, optionally scaling duration
// proportionally when interrupting an active transition in reverse.
func (m *Manager) RetargetTransition(id TrackID, spec TransitionSpec, newTarget float32, onSettle func()) bool {
	if m == nil || id.Kind != TrackTransition || int(id.Slot) >= len(m.transitions) {
		return false
	}
	tr := &m.transitions[id.Slot]
	if !tr.alive || tr.gen != id.Gen {
		return false
	}
	wasActive := tr.active
	prevSpan := tr.to - tr.from
	spec = sanitizeTransitionSpec(spec)
	newTarget = sanitizeFloat32(newTarget)
	tr.spec = spec
	tr.from = tr.value
	tr.to = newTarget
	tr.elapsed = 0
	tr.started = false
	tr.effective = reverseDuration(spec, wasActive, prevSpan, tr.from, newTarget)
	if onSettle != nil {
		tr.onSettle = onSettle
	}

	if spec.Instant || m.reducedMotion || tr.from == newTarget || (tr.effective == 0 && spec.Delay == 0) {
		if tr.value != newTarget {
			m.snapSeq++
		}
		tr.value = newTarget
		tr.active = false
		tr.started = true
		if wasActive {
			m.activeCount--
		}
		if tr.onSettle != nil {
			fn := tr.onSettle
			tr.onSettle = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn})
		}
		if tr.observer != nil {
			fn := tr.observer
			tr.observer = nil
			m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
		}
	} else {
		tr.active = true
		if !wasActive {
			m.activeCount++
		}
	}
	m.mutateSeq++
	return true
}

// ReleaseTransition frees a transition track slot cleanly.
func (m *Manager) ReleaseTransition(id TrackID) bool {
	if m == nil || id.Kind != TrackTransition || id.Slot == 0 || int(id.Slot) >= len(m.transitions) {
		return false
	}
	tr := &m.transitions[id.Slot]
	if !tr.alive || tr.gen != id.Gen {
		return false
	}
	if tr.active {
		m.activeCount--
	}
	m.cancelPendingSettle(id)
	m.mutateSeq++
	gen := tr.gen
	*tr = transitionSlot{gen: gen}
	m.freeTransitions = append(m.freeTransitions, id.Slot)
	return true
}

func (tr *transitionSlot) step(dt time.Duration, reducedMotion bool) bool {
	if reducedMotion {
		changed := tr.value != tr.to
		tr.value = tr.to
		tr.active = false
		return changed
	}
	if !tr.started {
		tr.started = true
	} else if dt > 0 {
		tr.elapsed += dt
	}
	if tr.elapsed < tr.spec.Delay {
		return false
	}
	runElapsed := tr.elapsed - tr.spec.Delay
	dur := tr.effective
	if dur <= 0 {
		changed := tr.value != tr.to
		tr.value = tr.to
		tr.active = false
		return changed
	}
	u := float64(runElapsed) / float64(dur)
	if u >= 1 {
		u = 1
		tr.active = false
	}
	eased := evalTransitionCurve(tr.spec, u)
	nextVal := tr.from + (tr.to-tr.from)*eased
	changed := nextVal != tr.value
	tr.value = nextVal
	return changed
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
