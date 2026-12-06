package engine

import (
	"slices"
	"time"
)

// TimerID uniquely identifies a scheduled deadline callback registered on a Surface.
type TimerID uint64

type schedTimer struct {
	id       TimerID
	deadline time.Duration
	repeat   time.Duration
	fn       func()
}

// AddTimer schedules fn to run on the host main loop after delay (and every
// repeat thereafter when repeat > 0) using the Surface's clock. Safe from any goroutine.
func (s *Surface) AddTimer(delay, repeat time.Duration, fn func()) TimerID {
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
	s.nextTimerID++
	id := TimerID(s.nextTimerID)
	deadline := s.nowFn() + delay
	s.schedTimers = append(s.schedTimers, schedTimer{
		id:       id,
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
	for i := range s.schedTimers {
		if s.schedTimers[i].id == id {
			s.schedTimers = slices.Delete(s.schedTimers, i, i+1)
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
	n := len(s.schedTimers)
	s.timerMu.Unlock()
	return n
}

// EvalTimers runs any scheduled timers whose deadline has been reached according to s.nowFn().
func (s *Surface) EvalTimers() bool {
	if s == nil || s.detached.Load() || s.timerStopped.Load() {
		return false
	}
	now := s.nowFn()
	var due []func()

	s.timerMu.Lock()
	if s.detached.Load() || s.timerStopped.Load() {
		s.timerMu.Unlock()
		return false
	}
	kept := s.schedTimers[:0]
	for i := range s.schedTimers {
		t := s.schedTimers[i]
		if t.deadline <= now {
			due = append(due, t.fn)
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
	clear(s.schedTimers[len(kept):])
	s.schedTimers = kept
	s.rescheduleSchedTimerLocked()
	s.timerMu.Unlock()

	for _, fn := range due {
		if fn != nil {
			fn()
		}
	}
	return len(due) > 0
}

func (s *Surface) onSchedTimer(gen uint64) {
	if s.timerStopped.Load() || s.detached.Load() {
		return
	}
	s.timerMu.Lock()
	if s.timerStopped.Load() || !s.schedTimerActive || gen != s.schedTimerGen {
		s.timerMu.Unlock()
		return
	}
	s.schedTimerActive = false
	s.timerMu.Unlock()
	if post := s.postFn(); post != nil {
		post(s.evalTimersFn)
	}
}

func (s *Surface) rescheduleSchedTimerLocked() {
	if s.noResTimer || s.timerStopped.Load() || s.detached.Load() {
		return
	}
	if len(s.schedTimers) == 0 {
		if s.schedTimerActive && s.schedTimer != nil {
			if !s.schedTimer.Stop() {
				s.schedTimerGen++
				s.schedTimer = nil
			}
			s.schedTimerActive = false
		}
		return
	}
	minDeadline := s.schedTimers[0].deadline
	for i := 1; i < len(s.schedTimers); i++ {
		if s.schedTimers[i].deadline < minDeadline {
			minDeadline = s.schedTimers[i].deadline
		}
	}
	if s.schedTimerActive && s.schedTimer != nil && minDeadline == s.schedDeadline {
		return
	}
	if s.schedTimerActive && s.schedTimer != nil {
		if !s.schedTimer.Stop() {
			s.schedTimerGen++
			s.schedTimer = nil
		}
	}
	s.schedDeadline = minDeadline
	s.schedTimerActive = true
	wait := max(minDeadline-s.nowFn(), 0)
	if s.schedTimer == nil {
		gen := s.schedTimerGen
		s.schedTimer = time.AfterFunc(wait, func() { s.onSchedTimer(gen) })
	} else {
		s.schedTimer.Reset(wait)
	}
}
