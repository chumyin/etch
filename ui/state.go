package ui

import (
	"math"
	"reflect"
	"sync"
	"unsafe"
)

type stateScopeSub struct {
	view  *View
	scope ScopeID
}

type stateLeafSub[T any] struct {
	view   *View
	target uint64
	fn     func(v *View, target uint64, val T)
}

// State holds a single typed reactive value shared cleanly across UI scopes and
// worker goroutines. Set, Update, and Touch are goroutine-safe and coalesce
// main-thread wakes; Get subscribes the active UI scope during main-thread build.
type State[T any] struct {
	mu        sync.RWMutex
	val       T
	gen       uint64
	scopeSubs []stateScopeSub
	leafSubs  []stateLeafSub[T]
}

// NewState constructs a reactive State initialized to initial.
func NewState[T any](initial T) *State[T] {
	return &State[T]{val: initial}
}

// Get returns the current value and subscribes the active scope in c so future
// writes rebuild only dependent scopes. Main-thread build only.
func (s *State[T]) Get(c *Ctx) T {
	if s == nil {
		var zero T
		return zero
	}
	s.mu.RLock()
	v := s.val
	s.mu.RUnlock()
	if c != nil && c.v != nil && c.curScope != 0 {
		ptr := uintptr(unsafe.Pointer(s))
		if !c.v.touchScopeSub(c.curScope, ptr) {
			s.attachScope(c.v, c.curScope, ptr)
		}
	}
	return v
}

// Peek returns the latest value without subscribing any UI scope. Safe from any goroutine.
func (s *State[T]) Peek() T {
	if s == nil {
		var zero T
		return zero
	}
	s.mu.RLock()
	v := s.val
	s.mu.RUnlock()
	return v
}

// Set replaces s's value and notifies subscribed scopes and direct GPU leaves
// when the stored value changed. Safe from any goroutine.
func (s *State[T]) Set(v T) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if stateValueEqual(&s.val, &v) {
		s.mu.Unlock()
		return
	}
	s.val = v
	s.gen++
	s.notifyLocked(v)
}

func stateValueEqual[T any](a, b *T) bool {
	switch ap := any(a).(type) {
	case *bool:
		return *ap == *any(b).(*bool)
	case *int:
		return *ap == *any(b).(*int)
	case *int8:
		return *ap == *any(b).(*int8)
	case *int16:
		return *ap == *any(b).(*int16)
	case *int32:
		return *ap == *any(b).(*int32)
	case *int64:
		return *ap == *any(b).(*int64)
	case *uint:
		return *ap == *any(b).(*uint)
	case *uint8:
		return *ap == *any(b).(*uint8)
	case *uint16:
		return *ap == *any(b).(*uint16)
	case *uint32:
		return *ap == *any(b).(*uint32)
	case *uint64:
		return *ap == *any(b).(*uint64)
	case *uintptr:
		return *ap == *any(b).(*uintptr)
	case *float32:
		bp := any(b).(*float32)
		return math.Float32bits(*ap) == math.Float32bits(*bp)
	case *float64:
		bp := any(b).(*float64)
		return math.Float64bits(*ap) == math.Float64bits(*bp)
	case *string:
		return *ap == *any(b).(*string)
	case *Color:
		bp := any(b).(*Color)
		return ap.handle == bp.handle &&
			math.Float32bits(ap.R) == math.Float32bits(bp.R) &&
			math.Float32bits(ap.G) == math.Float32bits(bp.G) &&
			math.Float32bits(ap.B) == math.Float32bits(bp.B) &&
			math.Float32bits(ap.A) == math.Float32bits(bp.A)
	case *NodeKey:
		return *ap == *any(b).(*NodeKey)
	case *NodeID:
		return *ap == *any(b).(*NodeID)
	case *ScopeID:
		return *ap == *any(b).(*ScopeID)
	default:
		if rt := reflect.TypeOf(*a); rt != nil && rt.Comparable() {
			return any(*a) == any(*b)
		}
		return false
	}
}

// Update mutates s's value in place under lock and notifies subscribers.
// Safe from any goroutine.
func (s *State[T]) Update(fn func(*T)) {
	if s == nil || fn == nil {
		return
	}
	s.mu.Lock()
	fn(&s.val)
	s.gen++
	v := s.val
	s.notifyLocked(v)
}

// Touch bumps s's generation and wakes subscribed scopes/leaves after external
// in-place domain-model mutations without requiring any UI lock wrapper around the model.
// Safe from any goroutine.
func (s *State[T]) Touch() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.gen++
	v := s.val
	s.notifyLocked(v)
}

// notifyLocked releases s.mu and dispatches coalesced wakeups to all subscribers
// using stack-allocated scratch when fan-out is <= 8.
func (s *State[T]) notifyLocked(v T) {
	var scopeStack [8]stateScopeSub
	var scopes []stateScopeSub
	if len(s.scopeSubs) <= len(scopeStack) {
		n := copy(scopeStack[:], s.scopeSubs)
		scopes = scopeStack[:n]
	} else {
		scopes = make([]stateScopeSub, len(s.scopeSubs))
		copy(scopes, s.scopeSubs)
	}

	var leafStack [8]stateLeafSub[T]
	var leaves []stateLeafSub[T]
	if len(s.leafSubs) <= len(leafStack) {
		n := copy(leafStack[:], s.leafSubs)
		leaves = leafStack[:n]
	} else {
		leaves = make([]stateLeafSub[T], len(s.leafSubs))
		copy(leaves, s.leafSubs)
	}
	s.mu.Unlock()

	for _, sub := range scopes {
		sub.view.enqueueDirtyScopeWithTrigger(sub.scope, "State.Set")
	}
	for _, sub := range leaves {
		sub.fn(sub.view, sub.target, v)
	}
}

func (s *State[T]) attachScope(v *View, scope ScopeID, ptr uintptr) {
	if v == nil || scope == 0 {
		return
	}
	s.mu.Lock()
	already := false
	for _, existing := range s.scopeSubs {
		if existing.view == v && existing.scope == scope {
			already = true
			break
		}
	}
	if !already {
		s.scopeSubs = append(s.scopeSubs, stateScopeSub{view: v, scope: scope})
	}
	s.mu.Unlock()
	v.registerScopeUnsub(scope, ptr, func(view *View, sc ScopeID) {
		s.detachScope(view, sc)
	})
}

func (s *State[T]) detachScope(v *View, scope ScopeID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < len(s.scopeSubs); i++ {
		if s.scopeSubs[i].view == v && s.scopeSubs[i].scope == scope {
			last := len(s.scopeSubs) - 1
			s.scopeSubs[i] = s.scopeSubs[last]
			s.scopeSubs[last] = stateScopeSub{}
			s.scopeSubs = s.scopeSubs[:last]
			return
		}
	}
}

func (s *State[T]) attachLeaf(v *View, target uint64, fn func(*View, uint64, T)) {
	s.mu.Lock()
	for i := range s.leafSubs {
		if s.leafSubs[i].view == v && s.leafSubs[i].target == target {
			s.leafSubs[i].fn = fn
			s.mu.Unlock()
			return
		}
	}
	s.leafSubs = append(s.leafSubs, stateLeafSub[T]{view: v, target: target, fn: fn})
	s.mu.Unlock()
}

func (s *State[T]) detachLeaf(v *View, target uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < len(s.leafSubs); i++ {
		if s.leafSubs[i].view == v && s.leafSubs[i].target == target {
			last := len(s.leafSubs) - 1
			s.leafSubs[i] = s.leafSubs[last]
			s.leafSubs[last] = stateLeafSub[T]{}
			s.leafSubs = s.leafSubs[:last]
			return
		}
	}
}

func packLeafTarget(id NodeID, gen uint32) uint64 {
	return (uint64(gen) << 32) | uint64(uint32(id))
}

func unpackLeafTarget(target uint64) (NodeID, uint32) {
	return NodeID(uint32(target)), uint32(target >> 32)
}

func notifyColorBgLeaf(v *View, target uint64, val Color) {
	if v == nil {
		return
	}
	id, gen := unpackLeafTarget(target)
	v.enqueueColorLeaf(id, gen, true, val)
}

func notifyColorFgLeaf(v *View, target uint64, val Color) {
	if v == nil {
		return
	}
	id, gen := unpackLeafTarget(target)
	v.enqueueColorLeaf(id, gen, false, val)
}

func notifyScalarLeaf(v *View, target uint64, val float32) {
	if v == nil {
		return
	}
	v.enqueueScalarLeaf(target, val)
}

func notifyTextLeaf(v *View, target uint64, val string) {
	if v == nil {
		return
	}
	id, gen := unpackLeafTarget(target)
	v.enqueueTextLeaf(id, gen, val)
}
