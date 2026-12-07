package ui

import (
	"reflect"
	"sync/atomic"
)

var nextContextID atomic.Uint32

// ContextKey identifies a typed top-down Context slot with a zero-allocation fallback.
type ContextKey[T any] struct {
	id       uint32
	fallback T
	eq       func(a, b any) bool
}

// NewContext allocates a unique typed ContextKey with default fallback value.
func NewContext[T any](fallback T) ContextKey[T] {
	var eq func(a, b any) bool
	if reflect.TypeFor[T]().Comparable() {
		eq = comparableContextEqual
	}
	return ContextKey[T]{
		id:       nextContextID.Add(1),
		fallback: fallback,
		eq:       eq,
	}
}

func comparableContextEqual(a, b any) bool {
	return a == b
}

func ptrContextEqual(a, b any) bool {
	return a == b
}

type contextEntry struct {
	keyID uint32
	val   any
	state any
	eq    func(a, b any) bool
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
	c.pushContextEntry(contextEntry{
		keyID: key.id,
		val:   val,
		eq:    key.eq,
	})
	defer c.popContextCount(1)
	body()
}

// ProvideState binds reactive state st for key during body execution. Updates to st
// wake only scopes that Read key without invalidating intermediate clean scopes.
func ProvideState[T any](c *Ctx, key ContextKey[T], st *State[T], body func()) {
	if body == nil {
		return
	}
	if c == nil || c.v == nil {
		body()
		return
	}
	c.pushContextEntry(contextEntry{
		keyID: key.id,
		state: st,
		eq:    ptrContextEqual,
	})
	defer c.popContextCount(1)
	body()
}

// Read returns the nearest ancestor Context value for key (subscribing if bound via
// ProvideState), or key's fallback.
func Read[T any](c *Ctx, key ContextKey[T]) T {
	if c == nil || c.v == nil {
		return key.fallback
	}
	c.recordContextRead(key.id)
	if entry, ok := c.lookupContextEntry(key.id); ok {
		if entry.state != nil {
			if st, ok := entry.state.(*State[T]); ok && st != nil {
				return st.Get(c)
			}
			return key.fallback
		}
		if typed, ok := entry.val.(T); ok {
			return typed
		}
	}
	return key.fallback
}
