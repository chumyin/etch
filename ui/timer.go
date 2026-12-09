package ui

import (
	"slices"
	"sync"
	"time"
)

type scheduledTimerSlot struct {
	mu       sync.Mutex
	view     *View
	timer    *time.Timer
	stopCh   chan struct{}
	gen      uint64
	delay    time.Duration
	interval time.Duration
	deadline time.Duration
	fn       func()
	oneShot  bool
	fired    bool
	disposed bool
}

func (s *scheduledTimerSlot) disarm() {
	s.mu.Lock()
	s.gen++
	v := s.view
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.stopCh != nil {
		close(s.stopCh)
		s.stopCh = nil
	}
	s.delay = 0
	s.interval = 0
	s.deadline = 0
	s.fired = false
	s.fn = nil
	s.mu.Unlock()
	if v != nil {
		v.unregisterTimer(s)
	}
}

func (s *scheduledTimerSlot) Dispose() {
	s.mu.Lock()
	s.disposed = true
	s.mu.Unlock()
	s.disarm()
}

func (s *scheduledTimerSlot) sync(active bool, v *View, delay, repeat time.Duration, oneShot bool, fn func()) {
	if !active || fn == nil || v == nil || v.detached.Load() {
		s.disarm()
		return
	}
	v.registerTimer(s)
	now := v.virtualNow()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.view = v
	s.disposed = false
	s.oneShot = oneShot
	s.fn = fn
	if oneShot && s.fired && s.delay == delay {
		return
	}
	needArm := s.delay != delay || s.interval != repeat || (oneShot && s.fired) || (s.deadline == 0 && s.timer == nil && s.stopCh == nil)
	if !needArm {
		return
	}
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
	s.deadline = now + delay
	s.fired = false

	// Live OS windows wake on wall-clock timers; headless/virtual Views advance deterministically in StepFrame.
	if v.surf != nil && !v.surf.HasConn() {
		return
	}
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

func (v *View) registerTimer(s *scheduledTimerSlot) {
	v.timersMu.Lock()
	if !slices.Contains(v.timers, s) {
		v.timers = append(v.timers, s)
	}
	v.timersMu.Unlock()
}

func (v *View) unregisterTimer(s *scheduledTimerSlot) {
	v.timersMu.Lock()
	if idx := slices.Index(v.timers, s); idx >= 0 {
		v.timers = slices.Delete(v.timers, idx, idx+1)
	}
	v.timersMu.Unlock()
}

func (v *View) virtualNow() time.Duration {
	v.timersMu.Lock()
	now := v.vNow
	v.timersMu.Unlock()
	return now
}

func (v *View) advanceTimers(now time.Duration) {
	v.timersMu.Lock()
	if now > v.vNow {
		v.vNow = now
	} else {
		now = v.vNow
	}
	list := append([]*scheduledTimerSlot(nil), v.timers...)
	v.timersMu.Unlock()

	for _, s := range list {
		var cbs []func()
		s.mu.Lock()
		if !s.disposed {
			if s.oneShot {
				if !s.fired && now >= s.deadline && s.fn != nil {
					s.fired = true
					cbs = append(cbs, s.fn)
				}
			} else if s.interval > 0 && s.fn != nil {
				for now >= s.deadline {
					s.deadline += s.interval
					cbs = append(cbs, s.fn)
				}
			}
		}
		s.mu.Unlock()
		for _, cb := range cbs {
			v.Post(cb)
		}
	}
}

// Every invokes onTick repeatedly via View.Post while active is true.
func Every(c *Ctx, active bool, interval time.Duration, onTick func()) {
	if c == nil {
		return
	}
	slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{} })
	if !active || interval <= 0 || onTick == nil {
		slot.disarm()
		return
	}
	slot.sync(true, c.v, interval, interval, false, onTick)
}

// After invokes onDone once after delay via View.Post while active is true.
func After(c *Ctx, active bool, delay time.Duration, onDone func()) {
	if c == nil {
		return
	}
	slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{} })
	if !active || onDone == nil {
		slot.disarm()
		return
	}
	if delay < 0 {
		delay = 0
	}
	slot.sync(true, c.v, delay, 0, true, onDone)
}
