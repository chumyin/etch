package ui

import "sync/atomic"

var nextContextID atomic.Uint32

// ContextKey identifies a typed top-down Context[T] slot with a zero-allocation fallback.
type ContextKey[T any] struct {
	id       uint32
	fallback T
}

// NewContext allocates a unique typed ContextKey with default fallback value.
func NewContext[T any](fallback T) ContextKey[T] {
	return ContextKey[T]{
		id:       nextContextID.Add(1),
		fallback: fallback,
	}
}

type contextEntry struct {
	keyID uint32
	val   any
}

// Provide binds val for key during body execution and records the binding on the
// enclosing scope so partial child-scope rebuilds observe identical ancestor context.
func Provide[T any](c *Ctx, key ContextKey[T], val T, body func()) {
	if body == nil {
		return
	}
	if c == nil || c.v == nil {
		body()
		return
	}
	c.pushContext(key.id, val)
	defer c.popContext()
	body()
}

// Read returns the nearest ancestor Context value for key, or key's fallback.
func Read[T any](c *Ctx, key ContextKey[T]) T {
	if c == nil || c.v == nil {
		return key.fallback
	}
	if v, ok := c.lookupContext(key.id); ok {
		if typed, ok := v.(T); ok {
			return typed
		}
	}
	return key.fallback
}
