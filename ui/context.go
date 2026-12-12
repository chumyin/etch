package ui

import (
	"reflect"
	"slices"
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
	t := reflect.TypeFor[T]()
	if isStrictlyComparable(t) {
		eq = comparableContextEqual
	} else if t != nil && t.Comparable() {
		eq = safeDynamicContextEqual
	}
	return ContextKey[T]{
		id:       nextContextID.Add(1),
		fallback: fallback,
		eq:       eq,
	}
}

func isStrictlyComparable(t reflect.Type) bool {
	if t == nil || !t.Comparable() {
		return false
	}
	switch t.Kind() {
	case reflect.Interface:
		return false
	case reflect.Array:
		return isStrictlyComparable(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if !isStrictlyComparable(t.Field(i).Type) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

func comparableContextEqual(a, b any) bool {
	return a == b
}

func safeDynamicContextEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	ta := reflect.TypeOf(a)
	if ta != reflect.TypeOf(b) || !isStrictlyComparable(ta) {
		return false
	}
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

// Get returns the nearest ancestor Context value for k (subscribing if bound via
// ProvideState), or k's fallback. Equivalent to Read(c, k).
func (k ContextKey[T]) Get(c *Ctx) T { return Read(c, k) }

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

func (c *Ctx) pushContextEntry(e contextEntry) {
	c.ctxStack = append(c.ctxStack, e)
	if c.isBuiltinEnvKey(e.keyID) {
		c.syncEnvCache()
	}
}

func (c *Ctx) popContextCount(n int) {
	if n <= 0 || len(c.ctxStack) == 0 {
		return
	}
	cut := max(len(c.ctxStack)-n, 0)
	hasEnv := false
	for i := cut; i < len(c.ctxStack); i++ {
		if c.isBuiltinEnvKey(c.ctxStack[i].keyID) {
			hasEnv = true
		}
		c.ctxStack[i] = contextEntry{}
	}
	c.ctxStack = c.ctxStack[:cut]
	if hasEnv {
		c.syncEnvCache()
	}
}

func (c *Ctx) lookupContextEntry(keyID uint32) (contextEntry, bool) {
	return lookupContextInSlice(c.ctxStack, keyID)
}

func (c *Ctx) recordContextRead(keyID uint32) {
	if c == nil || c.v == nil || c.curScope == 0 || int(c.curScope) >= len(c.v.scopes) {
		return
	}
	ss := &c.v.scopes[c.curScope]
	for _, id := range ss.ctxReads {
		if id == keyID {
			return
		}
	}
	ss.ctxReads = append(ss.ctxReads, keyID)
	propagateContextSubtreeRead(c.v, c.curScope, keyID)
}

func propagateContextSubtreeRead(v *View, from scopeID, keyID uint32) {
	if v == nil || from == 0 || int(from) >= len(v.scopes) {
		return
	}
	for p := v.scopes[from].parent; p != 0 && int(p) < len(v.scopes); p = v.scopes[p].parent {
		ps := &v.scopes[p]
		if slices.Contains(ps.ctxSubtreeReads, keyID) {
			break
		}
		ps.ctxSubtreeReads = append(ps.ctxSubtreeReads, keyID)
	}
}
