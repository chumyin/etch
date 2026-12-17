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
// wake only scopes that Get key without invalidating intermediate clean scopes.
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

// ProvideView binds val for key at the View level so all scopes in c's View and any
// child Flyout Views opened from it inherit val without wrapping a callback body.
// Updating val marks dirty only scopes that read key.
func ProvideView[T any](c *Ctx, key ContextKey[T], val T) {
	if c == nil || c.v == nil {
		return
	}
	c.v.setViewContextEntry(contextEntry{
		keyID: key.id,
		val:   val,
		eq:    key.eq,
	})
}

// Get returns the nearest ancestor Context value for k (subscribing if bound via
// ProvideState), falling back to View-level ProvideView (including parent Flyout host Views),
// or k's fallback.
func (k ContextKey[T]) Get(c *Ctx) T {
	if c == nil || c.v == nil {
		return k.fallback
	}
	c.recordContextRead(k.id)
	if entry, ok := c.lookupContextEntry(k.id); ok {
		if entry.state != nil {
			if st, ok := entry.state.(*State[T]); ok && st != nil {
				return st.Get(c)
			}
			return k.fallback
		}
		if typed, ok := entry.val.(T); ok {
			return typed
		}
	}
	for pv := c.v; pv != nil; pv = pv.parentView {
		if entry, ok := lookupContextInSlice(pv.viewCtx, k.id); ok {
			if entry.state != nil {
				if st, ok := entry.state.(*State[T]); ok && st != nil {
					return st.Get(c)
				}
	return k.fallback
			}
			if typed, ok := entry.val.(T); ok {
				return typed
			}
		}
	}
	return k.fallback
}

func (v *View) setViewContextEntry(e contextEntry) {
	if v == nil || v.detached.Load() {
		return
	}
	for i := len(v.viewCtx) - 1; i >= 0; i-- {
		if v.viewCtx[i].keyID == e.keyID {
			same := e.eq != nil && e.eq(v.viewCtx[i].val, e.val) && v.viewCtx[i].state == e.state
			v.viewCtx[i] = e
			if !same {
				v.notifyViewContextReaders(e.keyID)
			}
			return
		}
	}
	v.viewCtx = append(v.viewCtx, e)
	v.notifyViewContextReaders(e.keyID)
}

func (v *View) notifyViewContextReaders(keyID uint32) {
	if v == nil || v.detached.Load() {
		return
	}
	marked := false
	for i := 1; i < len(v.scopes); i++ {
		ss := &v.scopes[i]
		if ss.alive && slices.Contains(ss.ctxReads, keyID) {
			v.markScopeDirtyFlag(scopeID(i))
			marked = true
		}
	}
	if marked {
		v.markBuildDirty()
	}
	for _, cv := range v.childViews {
		if cv != nil && !cv.detached.Load() {
			if _, shadowed := lookupContextInSlice(cv.viewCtx, keyID); !shadowed {
				cv.notifyViewContextReaders(keyID)
			}
		}
	}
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
