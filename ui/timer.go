package ui

import (
	"time"

	"github.com/ekesti/etch/rt/motion"
)

type timerClosureSlot struct {
	fn    func()
	fired bool
}

// Every invokes onTick repeatedly on the surface's virtual motion clock every
// interval while active is true. Turning active false immediately unmounts the
// underlying scope and releases its motion track so idle timers hold zero tracks
// and cause zero frame wakeups.
func Every(c *Ctx, active bool, interval time.Duration, onTick func()) {
	if c == nil || !active || interval <= 0 || onTick == nil {
		if c != nil {
			c.hasNextKey = false
		}
		return
	}
	Scope(c, func(c *Ctx) {
		tk := Use(c, func() *State[int] { return NewState(0) })
		cb := Use(c, func() *timerClosureSlot { return &timerClosureSlot{} })
		cb.fn = onTick
		cur := tk.Get(c)
		tr := Tween(c.KeyInt(cur&1), 0, 1, motion.TweenSpec{Duration: interval})
		OnSettle(c, tr, func() {
			tk.Set(cur + 1)
			if cb.fn != nil {
				cb.fn()
			}
		})
	})
}

// After invokes onDone once on the surface's virtual motion clock after delay
// elapses while active remains true. Turning active false before delay elapses
// cancels the pending timer and releases its motion track; re-enabling active
// rearms the timer from the beginning.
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
		cb := Use(c, func() *timerClosureSlot { return &timerClosureSlot{} })
		cb.fn = onDone
		if cb.fired {
			return
		}
		tr := Tween(c.KeyStr("after"), 0, 1, motion.TweenSpec{Duration: delay})
		OnSettle(c, tr, func() {
			if !cb.fired {
				cb.fired = true
				if cb.fn != nil {
					cb.fn()
				}
			}
		})
	})
}
