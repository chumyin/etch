package ui

import (
	"context"
	"fmt"
)

type taskSlot[K comparable] struct {
	v        *View
	key      K
	cancel   context.CancelFunc
	taskID   uint64
	restarts uint32
	started  bool
}

func newTaskSlot[K comparable]() *taskSlot[K] {
	return &taskSlot[K]{}
}

func (t *taskSlot[K]) Dispose() {
	if t.cancel != nil {
		reason := "unmount"
		if t.v != nil && t.v.detached.Load() {
			reason = "detach"
		}
		t.v.cancelTaskWithReason(t.taskID, t.cancel, reason)
		t.cancel = nil
	}
	t.taskID = 0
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
		return
	}
	slot := Use(c, newTaskSlot[K])
	if slot.started && slot.key == key {
		return
	}
	if slot.started {
		slot.restarts++
	}
	if slot.cancel != nil {
		slot.v.cancelTaskWithReason(slot.taskID, slot.cancel, "key_changed")
	}
	var meta taskLaunchMeta
	if c.v.dev != nil {
		var nodeID NodeID
		var slotKey uint64
		if int(c.curScope) < len(c.v.scopes) {
			nodeID = c.v.scopes[c.curScope].node
			slotKey = uint64(c.v.scopes[c.curScope].key)
		}
		meta = taskLaunchMeta{
			scopeID:  c.curScope,
			nodeID:   nodeID,
			slotKey:  slotKey,
			key:      fmt.Sprint(key),
			keyType:  fmt.Sprintf("%T", key),
			restarts: slot.restarts,
			callsite: captureCallerLoc(2),
			tracked:  true,
		}
	}
	slot.v = c.v
	slot.key = key
	slot.started = true
	slot.cancel, slot.taskID = c.v.launchTaskMeta(fn, meta)
}

// ActiveTasks returns the number of currently running ui.Task goroutines.
func (v *View) ActiveTasks() int { return int(v.activeTasks.Load()) }

// WaitTasks blocks until all ui.Task goroutines exit or ctx ends.
func (v *View) WaitTasks(ctx context.Context) error {
	if v == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		v.taskMu.Lock()
		if v.activeTaskCount == 0 {
			v.taskMu.Unlock()
			return nil
		}
		ch := v.taskIdleCh
		if ch == nil {
			ch = make(chan struct{})
			v.taskIdleCh = ch
		}
		v.taskMu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (v *View) launchTaskMeta(fn func(context.Context), meta taskLaunchMeta) (context.CancelFunc, uint64) {
	if v == nil || fn == nil {
		return nil, 0
	}
	v.taskMu.Lock()
	if v.detached.Load() || v.opts.DisableTasks {
		v.taskMu.Unlock()
		return nil, 0
	}
	if v.taskCtx == nil {
		base := v.opts.Context
		if base == nil {
			base = context.Background()
		}
		v.taskCtx, v.taskCancel = context.WithCancel(base)
	}
	ctx, cancel := context.WithCancel(v.taskCtx)
	v.activeTaskCount++
	v.activeTasks.Store(int64(v.activeTaskCount))
	v.taskNextID++
	id := v.taskNextID
	v.taskMu.Unlock()
	if v.dev != nil && meta.tracked {
		v.recordTaskStart(id, meta)
	}
	go func() {
		defer func() {
			cancel()
			if v.dev != nil {
				v.recordTaskEnd(id, "completed")
			}
			v.taskMu.Lock()
			v.activeTaskCount--
			v.activeTasks.Store(int64(v.activeTaskCount))
			if v.activeTaskCount == 0 && v.taskIdleCh != nil {
				close(v.taskIdleCh)
				v.taskIdleCh = nil
			}
			v.taskMu.Unlock()
		}()
		fn(ctx)
	}()
	return cancel, id
}

func (v *View) cancelTaskWithReason(id uint64, cancel context.CancelFunc, reason string) {
	if cancel != nil {
		cancel()
	}
	if v != nil && v.dev != nil {
		v.recordTaskEnd(id, reason)
	}
}
