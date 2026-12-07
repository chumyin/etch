package engine

import (
	"slices"
	"time"

	"github.com/ekesti/etch/rt/probe/ctl"
)

// TimerID uniquely identifies a scheduled deadline callback registered on a Surface.
type TimerID uint64

type schedTimer struct {
	id       TimerID
	name     string
	deadline time.Duration
	repeat   time.Duration
	fn       func()
}

type surfaceTimers struct {
	list     []schedTimer
	nextID   uint64
	timer    *time.Timer
	deadline time.Duration
	gen      uint64
	active   bool
}

func (st *surfaceTimers) stopLocked() {
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	st.gen++
	st.active = false
	st.list = nil
}

// AddTimer schedules fn to run on the host main loop after delay (and every
// repeat thereafter when repeat > 0) using the Surface's clock. Safe from any goroutine.
func (s *Surface) AddTimer(delay, repeat time.Duration, fn func()) TimerID {
	return s.AddNamedTimer("", delay, repeat, fn)
}

// AddNamedTimer schedules fn like AddTimer and associates name for DevTools
// timer and idle wake-source attribution. Safe from any goroutine.
func (s *Surface) AddNamedTimer(name string, delay, repeat time.Duration, fn func()) TimerID {
	if s == nil || fn == nil || s.detached.Load() || s.timerStopped.Load() {
		return 0
	}
	if delay < 0 {
		delay = 0
	}
	if repeat < 0 {
		repeat = 0
	}
	s.timerMu.Lock()
	if s.detached.Load() || s.timerStopped.Load() {
		s.timerMu.Unlock()
		return 0
	}
	s.timers.nextID++
	id := TimerID(s.timers.nextID)
	deadline := s.nowFn() + delay
	s.timers.list = append(s.timers.list, schedTimer{
		id:       id,
		name:     name,
		deadline: deadline,
		repeat:   repeat,
		fn:       fn,
	})
	s.rescheduleSchedTimerLocked()
	s.timerMu.Unlock()
	return id
}

// CancelTimer cancels a scheduled timer registered via AddTimer. Safe from any goroutine.
func (s *Surface) CancelTimer(id TimerID) {
	if s == nil || id == 0 {
		return
	}
	s.timerMu.Lock()
	for i := range s.timers.list {
		if s.timers.list[i].id == id {
			s.timers.list = slices.Delete(s.timers.list, i, i+1)
			s.rescheduleSchedTimerLocked()
			break
		}
	}
	s.timerMu.Unlock()
}

// ActiveTimerCount reports how many scheduled timers are currently armed on s.
func (s *Surface) ActiveTimerCount() int {
	if s == nil {
		return 0
	}
	s.timerMu.Lock()
	n := len(s.timers.list)
	s.timerMu.Unlock()
	return n
}

// SnapshotTimers returns a non-destructive snapshot of currently armed timers on s.
func (s *Surface) SnapshotTimers() []ctl.L1TimerInfo {
	if s == nil {
		return nil
	}
	now := s.nowFn()
	s.timerMu.Lock()
	if len(s.timers.list) == 0 {
		s.timerMu.Unlock()
		return nil
	}
	out := make([]ctl.L1TimerInfo, len(s.timers.list))
	for i, t := range s.timers.list {
		var repMS float64
		if t.repeat > 0 {
			repMS = float64(t.repeat) / float64(time.Millisecond)
		}
		out[i] = ctl.L1TimerInfo{
			ID:         uint64(t.id),
			Name:       t.name,
			RepeatMS:   repMS,
			NextFireMS: float64(t.deadline-now) / float64(time.Millisecond),
		}
	}
	s.timerMu.Unlock()
	return out
}

type dueTimer struct {
	name string
	fn   func()
}

// EvalTimers runs any scheduled timers whose deadline has been reached according to s.nowFn().
func (s *Surface) EvalTimers() bool {
	if s == nil || s.detached.Load() || s.timerStopped.Load() {
		return false
	}
	now := s.nowFn()
	var due []dueTimer

	s.timerMu.Lock()
	if s.detached.Load() || s.timerStopped.Load() {
		s.timerMu.Unlock()
		return false
	}
	kept := s.timers.list[:0]
	for i := range s.timers.list {
		t := s.timers.list[i]
		if t.deadline <= now {
			due = append(due, dueTimer{name: t.name, fn: t.fn})
			if t.repeat > 0 {
				next := t.deadline + t.repeat
				if next <= now {
					next = now + t.repeat
				}
				t.deadline = next
				kept = append(kept, t)
			}
		} else {
			kept = append(kept, t)
		}
	}
	clear(s.timers.list[len(kept):])
	s.timers.list = kept
	s.rescheduleSchedTimerLocked()
	s.timerMu.Unlock()

	for _, d := range due {
		if d.fn == nil {
			continue
		}
		src := "timer"
		if d.name != "" {
			src = "timer:" + d.name
		}
		s.setEvalTimerSource(src)
		d.fn()
		s.setEvalTimerSource("")
	}
	return len(due) > 0
}

func (s *Surface) onSchedTimer(gen uint64) {
	if s.timerStopped.Load() || s.detached.Load() {
		return
	}
	s.timerMu.Lock()
	if s.timerStopped.Load() || !s.timers.active || gen != s.timers.gen {
		s.timerMu.Unlock()
		return
	}
	s.timers.active = false
	s.timerMu.Unlock()
	if post := s.postFn(); post != nil {
		post(s.evalTimersFn)
	}
}

func (s *Surface) rescheduleSchedTimerLocked() {
	if s.noResTimer || s.timerStopped.Load() || s.detached.Load() {
		return
	}
	st := &s.timers
	if len(st.list) == 0 {
		if st.active && st.timer != nil {
			if !st.timer.Stop() {
				st.gen++
				st.timer = nil
			}
			st.active = false
		}
		return
	}
	minDeadline := st.list[0].deadline
	for i := 1; i < len(st.list); i++ {
		if st.list[i].deadline < minDeadline {
			minDeadline = st.list[i].deadline
		}
	}
	if st.active && st.timer != nil && minDeadline == st.deadline {
		return
	}
	if st.active && st.timer != nil {
		if !st.timer.Stop() {
			st.gen++
			st.timer = nil
		}
	}
	st.deadline = minDeadline
	st.active = true
	wait := max(minDeadline-s.nowFn(), 0)
	if st.timer == nil {
		gen := st.gen
		st.timer = time.AfterFunc(wait, func() { s.onSchedTimer(gen) })
	} else {
		st.timer.Reset(wait)
	}
}
