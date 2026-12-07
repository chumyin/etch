package ui

import (
	"sync"
	"time"

	"github.com/ekesti/etch/rt/engine"
)

type scheduledTimerSlot struct {
	mu       sync.Mutex
	surf     *engine.Surface
	id       engine.TimerID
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
	surf := s.surf
	id := s.id
	s.id = 0
	s.surf = nil
	s.fn = nil
	s.mu.Unlock()
	if surf != nil && id != 0 {
		surf.CancelTimer(id)
	}
}

func (s *scheduledTimerSlot) sync(surf *engine.Surface, delay, repeat time.Duration, oneShot bool, fn func(), nameFn func() string) {
	var oldSurf *engine.Surface
	var oldID engine.TimerID
	var needAdd bool
	var gen uint64

	s.mu.Lock()
	s.disposed = false
	s.fn = fn
	if oneShot && s.fired && s.delay == delay && s.surf == surf {
		s.mu.Unlock()
		return
	}
	if s.id == 0 || s.surf != surf || s.delay != delay || s.interval != repeat || (oneShot && s.fired) {
		oldSurf = s.surf
		oldID = s.id
		s.id = 0
		s.gen++
		gen = s.gen
		s.surf = surf
		s.delay = delay
		s.interval = repeat
		s.fired = false
		needAdd = surf != nil
	}
	s.mu.Unlock()

	if oldSurf != nil && oldID != 0 {
		oldSurf.CancelTimer(oldID)
	}
	if !needAdd {
		return
	}
	var timerName string
	if nameFn != nil {
		timerName = nameFn()
	}
	id := surf.AddNamedTimer(timerName, delay, repeat, func() {
		s.mu.Lock()
		if s.disposed || s.gen != gen || (oneShot && s.fired) {
			s.mu.Unlock()
			return
		}
		if oneShot {
			s.fired = true
			s.id = 0
		}
		cb := s.fn
		s.mu.Unlock()
		if cb != nil {
			cb()
		}
	})
	if id == 0 {
		return
	}
	s.mu.Lock()
	if s.disposed || s.gen != gen {
		s.mu.Unlock()
		surf.CancelTimer(id)
		return
	}
	s.id = id
	s.mu.Unlock()
}

// Every invokes onTick repeatedly on the surface's timer clock every
// interval while active is true. Turning active false immediately unmounts the
// underlying scope and cancels the timer so idle timers cause zero frame wakeups.
func Every(c *Ctx, active bool, interval time.Duration, onTick func()) {
	if c == nil || !active || interval <= 0 || onTick == nil {
		if c != nil {
			c.hasNextKey = false
		}
		return
	}
	Scope(c, func(c *Ctx) {
		slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{} })
		var surf *engine.Surface
		if c.v != nil {
			surf = c.v.surf
		}
		slot.sync(surf, interval, interval, false, onTick, func() string {
			return timerNameForCtx(c, "ui.Every")
		})
	})
}

func timerNameForCtx(c *Ctx, base string) string {
	if c != nil && c.v != nil && c.v.dev != nil && c.v.dev.callsitesEnabled.Load() {
		if loc := captureCallerLoc(3); loc != "" {
			return base + "@" + loc
		}
	}
	return base
}

// After invokes onDone once on the surface's timer clock after delay
// elapses while active remains true. Turning active false before delay elapses
// cancels the pending timer; re-enabling active rearms the timer from the beginning.
func After(c *Ctx, active bool, delay time.Duration, onDone func()) {
	if c == nil || !active || onDone == nil {
		if c != nil {
			c.hasNextKey = false
		}
		return
	}
	if delay < 0 {
		delay = 0
	}
	Scope(c, func(c *Ctx) {
		slot := Use(c, func() *scheduledTimerSlot { return &scheduledTimerSlot{} })
		var surf *engine.Surface
		if c.v != nil {
			surf = c.v.surf
		}
		slot.sync(surf, delay, 0, true, onDone, func() string {
			return timerNameForCtx(c, "ui.After")
		})
	})
}
