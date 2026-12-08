package ui

import (
	"sync"
	"time"
)

type scheduledTimerSlot struct {
	mu       sync.Mutex
	timer    *time.Timer
	stopCh   chan struct{}
	gen      uint64
	delay    time.Duration
	interval time.Duration
	fn       func()
	fired    bool
	disposed bool
}

func (s *scheduledTimerSlot) Dispose() {
	s.mu.Lock()
	s.disposed = true
	s.gen++
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.stopCh != nil {
		close(s.stopCh)
		s.stopCh = nil
	}
	s.fn = nil
	s.mu.Unlock()
}

func (s *scheduledTimerSlot) sync(active bool, v *View, delay, repeat time.Duration, oneShot bool, fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !active || fn == nil || v == nil || v.detached.Load() {
		return
	}
	s.disposed = false
	s.fn = fn
	if oneShot && s.fired && s.delay == delay {
		return
	}
	if s.timer == nil && s.stopCh == nil || s.delay != delay || s.interval != repeat || (oneShot && s.fired) {
		if s.timer != nil {
			s.timer.Stop()
			s.timer = nil
		}
		if s.stopCh != nil {
			close(s.stopCh)
			s.stopCh = nil
		}
		s.gen++
		gen := s.gen
		s.delay = delay
		s.interval = repeat
		s.fired = false
		stopCh := make(chan struct{})
		s.stopCh = stopCh
		if oneShot {
			s.timer = time.AfterFunc(delay, func() {
				s.fire(v, gen, true)
			})
		} else {
			go func() {
				tk := time.NewTicker(repeat)
				defer tk.Stop()
				for {
					select {
					case <-stopCh:
						return
					case <-tk.C:
						if !s.fire(v, gen, false) {
							return
						}
					}
				}
			}()
		}
	}
}

func (s *scheduledTimerSlot) fire(v *View, gen uint64, oneShot bool) bool {
	s.mu.Lock()
	if s.disposed || s.gen != gen || (oneShot && s.fired) || v == nil || v.detached.Load() {
		s.mu.Unlock()
		return false
	}
	if oneShot {
		s.fired = true
		s.timer = nil
	}
	cb := s.fn
	s.mu.Unlock()
	if cb != nil {
		v.Post(cb)
	}
	return true
}

// Every invokes onTick repeatedly via View.Post while active is true.
func Every(c *Ctx, active bool, interval time.Duration, onTick func()) {
	if c == nil || !active || interval <= 0 || onTick == nil {
		return
	}
	Scope(c, func(c *Ctx) {
		slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{} })
		slot.sync(true, c.v, interval, interval, false, onTick)
	})
}

// After invokes onDone once after delay via View.Post while active is true.
func After(c *Ctx, active bool, delay time.Duration, onDone func()) {
	if c == nil || !active || onDone == nil {
		return
	}
	if delay < 0 {
		delay = 0
	}
	Scope(c, func(c *Ctx) {
		slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{} })
		slot.sync(true, c.v, delay, 0, true, onDone)
	})
}
