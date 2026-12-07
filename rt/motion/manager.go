// Package motion implements L1's deterministic, zero-allocation animation and
// scroll physics engine driven strictly by monotonic TargetPresent timestamps.
package motion

import (
	"math"
	"time"
)

// TrackKind identifies a built-in motion track type.
type TrackKind uint8

const (
	TrackNone TrackKind = iota
	TrackSpring
	TrackTween
	TrackScroll
	TrackTransition
)

// TrackID is a compact, interface-free handle referencing any Spring, Tween,
// or Scroll track owned by a Manager.
type TrackID struct {
	Kind TrackKind
	Gen  uint16
	Slot uint32
}

// IsValid reports whether id references a track slot.
func (id TrackID) IsValid() bool { return id.Kind != TrackNone && id.Slot != 0 }

// StepperID identifies a registered Tier-3 direct L1 Stepper callback.
type StepperID struct {
	Gen  uint16
	Slot uint32
}

// settleTask buffers one-shot settle callbacks so Step never invokes user code
// while iterating internal track slices.
type settleTask struct {
	track    TrackID
	fn       func()
	observer bool
}

type stepperSlot struct {
	alive bool
	gen   uint16
	fn    func(dt, now time.Duration) bool
}

// Manager owns dense pools of Spring, Tween, Scroll, and Stepper tracks and
// advances all active tracks synchronously in zero steady-state allocations.
type Manager struct {
	springs         []springSlot
	freeSprings     []uint32
	tweens          []tweenSlot
	freeTweens      []uint32
	scrolls         []scrollSlot
	freeScrolls     []uint32
	transitions     []transitionSlot
	freeTransitions []uint32
	steppers        []stepperSlot
	freeSteppers    []uint32

	hasTime       bool
	wasIdle       bool
	lastNow       time.Duration
	reducedMotion bool
	pending       []settleTask
	inStep        bool
	stepGen       uint64
	activeCount   int
	mutateSeq     uint64
	snapSeq       uint64
}

// NewManager allocates a motion Manager ready for dense track creation.
func NewManager() *Manager {
	return &Manager{
		springs:     make([]springSlot, 1, 16),
		tweens:      make([]tweenSlot, 1, 16),
		scrolls:     make([]scrollSlot, 1, 8),
		transitions: make([]transitionSlot, 1, 16),
		steppers:    make([]stepperSlot, 1, 8),
		pending:     make([]settleTask, 0, 16),
		mutateSeq:   1,
		snapSeq:     1,
	}
}

// MutateSeq returns a monotonic counter bumped whenever a track or stepper is added, modified, or released.
func (m *Manager) MutateSeq() uint64 {
	if m == nil {
		return 0
	}
	return m.mutateSeq
}

// SnapSeq returns a monotonic counter bumped when a track snaps directly to a value.
func (m *Manager) SnapSeq() uint64 {
	if m == nil {
		return 0
	}
	return m.snapSeq
}

// Reset releases all retained tracks, steppers, and pending callbacks cleanly.
func (m *Manager) Reset() {
	if m == nil {
		return
	}
	clear(m.springs[1:])
	m.springs = m.springs[:1]
	m.freeSprings = m.freeSprings[:0]
	clear(m.tweens[1:])
	m.tweens = m.tweens[:1]
	m.freeTweens = m.freeTweens[:0]
	clear(m.scrolls[1:])
	m.scrolls = m.scrolls[:1]
	m.freeScrolls = m.freeScrolls[:0]
	clear(m.transitions[1:])
	m.transitions = m.transitions[:1]
	m.freeTransitions = m.freeTransitions[:0]
	clear(m.steppers[1:])
	m.steppers = m.steppers[:1]
	m.freeSteppers = m.freeSteppers[:0]
	clear(m.pending)
	m.pending = m.pending[:0]
	m.hasTime = false
	m.lastNow = 0
	m.activeCount = 0
	m.mutateSeq++
	m.snapSeq++
}

// ActiveCount reports how many tracks or steppers are currently animating in O(1).
func (m *Manager) ActiveCount() int {
	if m == nil {
		return 0
	}
	return m.activeCount
}

// SetReducedMotion configures Manager's baseline reduced-motion preference (combined with
// Step's reducedMotion parameter so AddSpring/AddTween can also snap immediately at creation).
func (m *Manager) SetReducedMotion(on bool) {
	if m != nil {
		m.reducedMotion = on
	}
}

// ReducedMotion reports whether Manager currently has reduced-motion enabled.
func (m *Manager) ReducedMotion() bool {
	return m != nil && m.reducedMotion
}

// PendingSettleCount reports how many deferred OnSettle callbacks await delivery.
func (m *Manager) PendingSettleCount() int {
	if m == nil {
		return 0
	}
	return len(m.pending)
}

func (m *Manager) recountActive() int {
	if m == nil {
		return 0
	}
	n := 0
	for i := 1; i < len(m.springs); i++ {
		if m.springs[i].alive && m.springs[i].active {
			n++
		}
	}
	for i := 1; i < len(m.tweens); i++ {
		if m.tweens[i].alive && m.tweens[i].active {
			n++
		}
	}
	for i := 1; i < len(m.scrolls); i++ {
		if m.scrolls[i].alive && m.scrolls[i].active {
			n++
		}
	}
	for i := 1; i < len(m.transitions); i++ {
		if m.transitions[i].alive && m.transitions[i].active {
			n++
		}
	}
	for i := 1; i < len(m.steppers); i++ {
		if m.steppers[i].alive {
			n++
		}
	}
	return n
}

// Value reads the current scalar value of any TrackID (or 0 if released/invalid).
func (m *Manager) Value(id TrackID) (float32, bool) {
	if m == nil {
		return 0, false
	}
	switch id.Kind {
	case TrackSpring:
		if int(id.Slot) < len(m.springs) {
			s := &m.springs[id.Slot]
			if s.alive && s.gen == id.Gen {
				return float32(s.value), true
			}
		}
	case TrackTween:
		if int(id.Slot) < len(m.tweens) {
			tw := &m.tweens[id.Slot]
			if tw.alive && tw.gen == id.Gen {
				return tw.value, true
			}
		}
	case TrackScroll:
		if int(id.Slot) < len(m.scrolls) {
			sc := &m.scrolls[id.Slot]
			if sc.alive && sc.gen == id.Gen {
				return float32(sc.offset), true
			}
		}
	case TrackTransition:
		if int(id.Slot) < len(m.transitions) {
			tr := &m.transitions[id.Slot]
			if tr.alive && tr.gen == id.Gen {
				return tr.value, true
			}
		}
	}
	return 0, false
}

// Target reads the current target scalar value of any live TrackID.
func (m *Manager) Target(id TrackID) (float32, bool) {
	if m == nil {
		return 0, false
	}
	switch id.Kind {
	case TrackSpring:
		if int(id.Slot) < len(m.springs) {
			s := &m.springs[id.Slot]
			if s.alive && s.gen == id.Gen {
				return float32(s.target), true
			}
		}
	case TrackTween:
		if int(id.Slot) < len(m.tweens) {
			tw := &m.tweens[id.Slot]
			if tw.alive && tw.gen == id.Gen {
				return tw.to, true
			}
		}
	case TrackScroll:
		if int(id.Slot) < len(m.scrolls) {
			sc := &m.scrolls[id.Slot]
			if sc.alive && sc.gen == id.Gen {
				if sc.hasSnap {
					return float32(sc.target), true
				}
				return float32(sc.offset), true
			}
		}
	case TrackTransition:
		if int(id.Slot) < len(m.transitions) {
			tr := &m.transitions[id.Slot]
			if tr.alive && tr.gen == id.Gen {
				return tr.to, true
			}
		}
	}
	return 0, false
}

// Snap immediately sets any live TrackID to val with zero velocity and marks it settled.
func (m *Manager) Snap(id TrackID, val float32) bool {
	if m == nil {
		return false
	}
	switch id.Kind {
	case TrackSpring:
		return m.SetSpringValue(id, val)
	case TrackTween:
		if int(id.Slot) >= len(m.tweens) {
			return false
		}
		tw := &m.tweens[id.Slot]
		if !tw.alive || tw.gen != id.Gen {
			return false
		}
		if tw.active {
			m.activeCount--
		}
		v := sanitizeFloat32(val)
		tw.from, tw.to, tw.value, tw.elapsed, tw.active, tw.started, tw.onSettle, tw.observer = v, v, v, 0, false, true, nil, nil
		m.mutateSeq++
		m.snapSeq++
		return true
	case TrackScroll:
		return m.SetScrollOffset(id, val)
	case TrackTransition:
		if int(id.Slot) >= len(m.transitions) {
			return false
		}
		tr := &m.transitions[id.Slot]
		if !tr.alive || tr.gen != id.Gen {
			return false
		}
		if tr.active {
			m.activeCount--
		}
		v := sanitizeFloat32(val)
		tr.from, tr.to, tr.value, tr.elapsed, tr.active, tr.started, tr.onSettle, tr.observer = v, v, v, 0, false, true, nil, nil
		m.mutateSeq++
		m.snapSeq++
		return true
	}
	return false
}

// IsActive reports whether id is alive and currently animating.
func (m *Manager) IsActive(id TrackID) bool {
	if m == nil {
		return false
	}
	switch id.Kind {
	case TrackSpring:
		if int(id.Slot) < len(m.springs) {
			s := &m.springs[id.Slot]
			return s.alive && s.gen == id.Gen && s.active
		}
	case TrackTween:
		if int(id.Slot) < len(m.tweens) {
			tw := &m.tweens[id.Slot]
			return tw.alive && tw.gen == id.Gen && tw.active
		}
	case TrackScroll:
		if int(id.Slot) < len(m.scrolls) {
			sc := &m.scrolls[id.Slot]
			return sc.alive && sc.gen == id.Gen && sc.active
		}
	case TrackTransition:
		if int(id.Slot) < len(m.transitions) {
			tr := &m.transitions[id.Slot]
			return tr.alive && tr.gen == id.Gen && tr.active
		}
	}
	return false
}

func (m *Manager) cancelPendingSettle(id TrackID) {
	for i := range m.pending {
		if m.pending[i].track == id && !m.pending[i].observer {
			m.pending[i].fn = nil
			m.pending[i].track = TrackID{}
		}
	}
}

func (m *Manager) cancelPendingObserver(id TrackID) {
	for i := range m.pending {
		if m.pending[i].track == id && m.pending[i].observer {
			m.pending[i].fn = nil
			m.pending[i].track = TrackID{}
		}
	}
}

// SetOnSettle attaches a one-shot completion callback to any live TrackID.
// If the track is already settled (inactive), fn is scheduled immediately into
// Manager's pending settle queue so callers (such as ui.Presence) never miss completion.
// Passing nil clears any pending/active callback on id.
func (m *Manager) SetOnSettle(id TrackID, fn func()) bool {
	if m == nil {
		return false
	}
	switch id.Kind {
	case TrackSpring:
		if int(id.Slot) < len(m.springs) {
			s := &m.springs[id.Slot]
			if s.alive && s.gen == id.Gen {
				if fn == nil {
					s.onSettle = nil
					m.cancelPendingSettle(id)
					return true
				}
				if !s.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn})
					return true
				}
				s.onSettle = fn
				return true
			}
		}
	case TrackTween:
		if int(id.Slot) < len(m.tweens) {
			tw := &m.tweens[id.Slot]
			if tw.alive && tw.gen == id.Gen {
				if fn == nil {
					tw.onSettle = nil
					m.cancelPendingSettle(id)
					return true
				}
				if !tw.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn})
					return true
				}
				tw.onSettle = fn
				return true
			}
		}
	case TrackScroll:
		if int(id.Slot) < len(m.scrolls) {
			sc := &m.scrolls[id.Slot]
			if sc.alive && sc.gen == id.Gen {
				if fn == nil {
					sc.onSettle = nil
					m.cancelPendingSettle(id)
					return true
				}
				if !sc.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn})
					return true
				}
				sc.onSettle = fn
				return true
			}
		}
	case TrackTransition:
		if int(id.Slot) < len(m.transitions) {
			tr := &m.transitions[id.Slot]
			if tr.alive && tr.gen == id.Gen {
				if fn == nil {
					tr.onSettle = nil
					m.cancelPendingSettle(id)
					return true
				}
				if !tr.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn})
					return true
				}
				tr.onSettle = fn
				return true
			}
		}
	}
	return false
}

// SetObserverOnSettle attaches a secondary one-shot completion observer to any
// live TrackID without overwriting its primary owner onSettle lifecycle callback
// (such as ui.Presence's enter/exit unmount hook). Passing nil clears the observer.
func (m *Manager) SetObserverOnSettle(id TrackID, fn func()) bool {
	if m == nil {
		return false
	}
	switch id.Kind {
	case TrackSpring:
		if int(id.Slot) < len(m.springs) {
			s := &m.springs[id.Slot]
			if s.alive && s.gen == id.Gen {
				if fn == nil {
					s.observer = nil
					m.cancelPendingObserver(id)
					return true
				}
				if !s.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
					return true
				}
				s.observer = fn
				return true
			}
		}
	case TrackTween:
		if int(id.Slot) < len(m.tweens) {
			tw := &m.tweens[id.Slot]
			if tw.alive && tw.gen == id.Gen {
				if fn == nil {
					tw.observer = nil
					m.cancelPendingObserver(id)
					return true
				}
				if !tw.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
					return true
				}
				tw.observer = fn
				return true
			}
		}
	case TrackScroll:
		if int(id.Slot) < len(m.scrolls) {
			sc := &m.scrolls[id.Slot]
			if sc.alive && sc.gen == id.Gen {
				if fn == nil {
					sc.observer = nil
					m.cancelPendingObserver(id)
					return true
				}
				if !sc.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
					return true
				}
				sc.observer = fn
				return true
			}
		}
	case TrackTransition:
		if int(id.Slot) < len(m.transitions) {
			tr := &m.transitions[id.Slot]
			if tr.alive && tr.gen == id.Gen {
				if fn == nil {
					tr.observer = nil
					m.cancelPendingObserver(id)
					return true
				}
				if !tr.active {
					m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
					return true
				}
				tr.observer = fn
				return true
			}
		}
	}
	return false
}

// Release frees any TrackID back to Manager's pool cleanly.
func (m *Manager) Release(id TrackID) {
	if m == nil {
		return
	}
	switch id.Kind {
	case TrackSpring:
		m.ReleaseSpring(id)
	case TrackTween:
		m.ReleaseTween(id)
	case TrackScroll:
		m.ReleaseScroll(id)
	case TrackTransition:
		m.ReleaseTransition(id)
	}
}

// AddStepper registers a Tier-3 direct L1 motion stepper called every active
// frame until it returns false or is removed via RemoveStepper.
func (m *Manager) AddStepper(fn func(dt, now time.Duration) bool) StepperID {
	if m == nil || fn == nil {
		return StepperID{}
	}
	var slotIdx uint32
	if n := len(m.freeSteppers); n > 0 {
		slotIdx = m.freeSteppers[n-1]
		m.freeSteppers = m.freeSteppers[:n-1]
	} else {
		slotIdx = uint32(len(m.steppers))
		m.steppers = append(m.steppers, stepperSlot{})
	}
	slot := &m.steppers[slotIdx]
	gen := slot.gen + 1
	if gen == 0 {
		gen = 1
	}
	*slot = stepperSlot{alive: true, gen: gen, fn: fn}
	m.activeCount++
	m.mutateSeq++
	return StepperID{Gen: gen, Slot: slotIdx}
}

// RemoveStepper unregisters id safely (even from inside a Stepper callback).
func (m *Manager) RemoveStepper(id StepperID) bool {
	if m == nil || id.Slot == 0 || int(id.Slot) >= len(m.steppers) {
		return false
	}
	s := &m.steppers[id.Slot]
	if !s.alive || s.gen != id.Gen {
		return false
	}
	s.alive = false
	s.fn = nil
	m.activeCount--
	m.mutateSeq++
	m.freeSteppers = append(m.freeSteppers, id.Slot)
	return true
}

// Step advances every active spring, tween, scroll track, and stepper to monotonic
// timestamp now. Returns remaining active track count and whether any value changed.
// Deferred OnSettle callbacks execute after all tracks update so callbacks may safely
// mutate or free tracks.
func (m *Manager) Step(now time.Duration, reducedMotion bool) (active int, changed bool) {
	if m == nil {
		return 0, false
	}
	if m.inStep {
		return m.ActiveCount(), false
	}
	rm := reducedMotion || m.reducedMotion
	if m.activeCount == 0 && len(m.pending) == 0 {
		m.wasIdle = true
		return 0, false
	}
	m.inStep = true
	var dt, rawDT time.Duration
	const maxFrameDT = 50 * time.Millisecond
	if !m.hasTime {
		m.hasTime = true
		m.lastNow = now
	} else if now > m.lastNow {
		dt = now - m.lastNow
		rawDT = dt
		m.lastNow = now
		if m.wasIdle && dt > 2*maxFrameDT {
			// Resuming after an idle period: anchor frame 1 at dt=0 instead of jumping by maxFrameDT.
			dt = 0
			rawDT = 0
		}
	} else {
		dt = 0
		rawDT = 0
	}
	m.wasIdle = false
	// Cap huge pauses (e.g. debugger halt or laptop sleep) at 50ms so springs/scrolls stay stable.
	if dt > maxFrameDT {
		dt = maxFrameDT
	}
	dtSec := dt.Seconds()

	m.stepGen++
	anySettled := false

	for i := 1; i < len(m.springs); i++ {
		s := &m.springs[i]
		if !s.alive || !s.active {
			continue
		}
		if s.step(dtSec, rm) {
			changed = true
		}
		if !s.active {
			m.activeCount--
			anySettled = true
			id := TrackID{Kind: TrackSpring, Gen: s.gen, Slot: uint32(i)}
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
	}

	for i := 1; i < len(m.tweens); i++ {
		tw := &m.tweens[i]
		if !tw.alive || !tw.active {
			continue
		}
		if tw.step(dt, rawDT, rm) {
			changed = true
		}
		if !tw.active {
			m.activeCount--
			anySettled = true
			id := TrackID{Kind: TrackTween, Gen: tw.gen, Slot: uint32(i)}
			if tw.onSettle != nil {
				fn := tw.onSettle
				tw.onSettle = nil
				m.pending = append(m.pending, settleTask{track: id, fn: fn})
			}
			if tw.observer != nil {
				fn := tw.observer
				tw.observer = nil
				m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
			}
		}
	}

	for i := 1; i < len(m.scrolls); i++ {
		sc := &m.scrolls[i]
		if !sc.alive || !sc.active {
			continue
		}
		if sc.step(dtSec, rm) {
			changed = true
		}
		if !sc.active {
			m.activeCount--
			anySettled = true
			id := TrackID{Kind: TrackScroll, Gen: sc.gen, Slot: uint32(i)}
			if sc.onSettle != nil {
				fn := sc.onSettle
				sc.onSettle = nil
				m.pending = append(m.pending, settleTask{track: id, fn: fn})
			}
			if sc.observer != nil {
				fn := sc.observer
				sc.observer = nil
				m.pending = append(m.pending, settleTask{track: id, fn: fn, observer: true})
			}
		}
	}

	for i := 1; i < len(m.transitions); i++ {
		tr := &m.transitions[i]
		if !tr.alive || !tr.active {
			continue
		}
		if tr.step(dt, rm) {
			changed = true
		}
		if !tr.active {
			m.activeCount--
			anySettled = true
			id := TrackID{Kind: TrackTransition, Gen: tr.gen, Slot: uint32(i)}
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
		}
	}

	if anySettled {
		m.snapSeq++
		m.mutateSeq++
	}

	// Evaluate Tier-3 steppers (limit loop to initial len to keep newly added steppers next frame).
	limit := len(m.steppers)
	for i := 1; i < limit; i++ {
		st := &m.steppers[i]
		if !st.alive || st.fn == nil {
			continue
		}
		gen := st.gen
		fn := st.fn
		keep := fn(dt, now)
		changed = true
		st = &m.steppers[i]
		if st.alive && st.gen == gen {
			if !keep {
				st.alive = false
				st.fn = nil
				m.activeCount--
				m.freeSteppers = append(m.freeSteppers, uint32(i))
			}
		}
	}

	// Execute one-shot settle callbacks safely outside track iteration.
	if len(m.pending) > 0 {
		for i := 0; i < len(m.pending); i++ {
			if fn := m.pending[i].fn; fn != nil {
				m.pending[i].fn = nil
				fn()
			}
		}
		m.pending = m.pending[:0]
	}
	active = m.activeCount
	m.wasIdle = active == 0

	m.inStep = false
	return active, changed
}

func sanitizeFloat32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

func sanitizeFloat64(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}
