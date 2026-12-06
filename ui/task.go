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
		if c != nil {
			c.hasNextKey = false
		}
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
