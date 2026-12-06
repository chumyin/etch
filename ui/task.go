package ui

import "context"

type taskSlot[K comparable] struct {
	key     K
	cancel  context.CancelFunc
	started bool
}

func newTaskSlot[K comparable]() *taskSlot[K] {
	return &taskSlot[K]{}
}

func (t *taskSlot[K]) Dispose() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.started = false
}

// Task runs fn in a scope-bound goroutine tied to the active UI scope and key.
//
// Whenever the active scope builds with an unchanged key, Task returns immediately
// without spawning or restarting work. When key changes, Task cancels the previous
// task's context (non-blocking) and launches fn with a fresh context. When the scope
// or conditional branch unmounts, or when View.Detach runs, the task context is
// canceled deterministically without blocking the UI thread.
//
// Communication back to the UI flows through goroutine-safe primitives such as
// State[T].Set / State[T].Update / State[T].Touch; never retain *Ctx inside fn.
func Task[K comparable](c *Ctx, key K, fn func(ctx context.Context)) {
	if c == nil || c.v == nil || c.curScope == 0 || fn == nil {
		if c != nil {
			c.hasNextKey = false
		}
		return
	}
	slot := Use(c, newTaskSlot[K])
	if slot.started && slot.key == key {
		return
	}
	if slot.cancel != nil {
		slot.cancel()
	}
	slot.key = key
	slot.started = true
	slot.cancel = c.v.launchTask(fn)
}
