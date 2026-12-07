package ui

import (
	"fmt"
	"reflect"

	"github.com/ekesti/etch/rt/probe/ctl"
)

// Scope isolates reactive rebuilds at the current position in parent's child list.
// When clean and ancestor Context[T] entries are unchanged, fn is skipped completely.
func Scope(c *Ctx, fn func(*Ctx)) {
	ScopeWhen(c, false, fn)
}

// ScopeWhen behaves like Scope, but forces fn to rebuild synchronously in the
// current frame when dirty is true even if no reactive subscription fired beforehand.
func ScopeWhen(c *Ctx, dirty bool, fn func(*Ctx)) {
	if fn == nil {
		return
	}
	if c == nil || c.v == nil {
		fn(c)
		return
	}
	nk := c.consumeNextKey()
	scopeWithNodeKey(c, nk, dirty, fn)
}

func scopeWithNodeKey(c *Ctx, nk NodeKey, dirty bool, fn func(*Ctx)) {
	if fn == nil {
		return
	}
	if c == nil || c.v == nil {
		fn(c)
		return
	}
	// Never leak a staged c.Key(...) from an enclosing scope into nested fn builds.
	c.hasNextKey = false
	v := c.v
	parentNode := c.curParent
	id, _ := v.reconcileChild(parentNode, nk, nodeScope)
	n := &v.nodes[id]

	scID := n.ownedScope
	var ss *scopeSlot
	isNew := false
	if scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		scID = v.allocScope()
		n.ownedScope = scID
		ss = &v.scopes[scID]
		ss.alive = true
		ss.dirty = true
		ss.node = id
		ss.parent = c.curScope
		if int(c.curScope) < len(v.scopes) {
			ss.depth = v.scopes[c.curScope].depth + 1
		}
		ss.key = nk
		isNew = true
	} else {
		ss = &v.scopes[scID]
	}
	if v.dev != nil && v.dev.callsitesEnabled.Load() && !v.hasNodeCallsite(id) {
		v.captureNodeCallsite(id)
	}
	ss.fn = fn
	ss.forRun = nil
	ss.forBox = nil

	// Check if any Context[T] read by this scope (or its descendants) changed.
	if !isNew {
		if contextsChangedForScope(ss, c.ctxStack) {
			ss.dirty = true
		}
		if len(ss.inheritedCtx) > 0 || len(c.ctxStack) > 0 {
			ss.inheritedCtx = append(ss.inheritedCtx[:0], c.ctxStack...)
		}
	} else if len(c.ctxStack) > 0 {
		ss.inheritedCtx = append(ss.inheritedCtx[:0], c.ctxStack...)
	}

	if !isNew && !ss.dirty && !dirty && v.surf != nil && v.surf.TakeScopeDirty(uint32(scID)) {
		ss.dirty = true
	}

	if !isNew && !ss.dirty && !dirty && !c.forceRebuild {
		// Clean child scope: preserve its entire retained subtree without executing fn.
		return
	}

	v.runScopeBuild(c, scID, false)
}

func findUseSlot(ss *scopeSlot, nk NodeKey) int {
	if cur := ss.useCursor; cur < len(ss.uses) && ss.uses[cur].key == nk {
		ss.useCursor = cur + 1
		return cur
	}
	if ss.useIndex != nil {
		if idx, ok := ss.useIndex[nk]; ok && idx < len(ss.uses) && ss.uses[idx].key == nk {
			ss.useCursor = idx + 1
			return idx
		}
		return -1
	}
	for i := range ss.uses {
		if ss.uses[i].key == nk {
			ss.useCursor = i + 1
			return i
		}
	}
	return -1
}

func appendUseSlot(ss *scopeSlot, nk NodeKey, val any, dispose func()) {
	newIdx := len(ss.uses)
	ss.uses = append(ss.uses, useSlot{
		key:     nk,
		val:     val,
		used:    true,
		dispose: dispose,
	})
	ss.useCursor = newIdx + 1
	if ss.useIndex != nil {
		ss.useIndex[nk] = newIdx
	} else if len(ss.uses) > 8 {
		ss.useIndex = make(map[NodeKey]int, len(ss.uses))
		for i := range ss.uses {
			ss.useIndex[ss.uses[i].key] = i
		}
	}
}

func acquireUseSlot(c *Ctx, callerSkip int) (*scopeSlot, NodeKey, int) {
	ss := &c.v.scopes[c.curScope]
	nk := c.consumeSlotKey(&ss.usePosOrd, 1)
	matchIdx := findUseSlot(ss, nk)
	if matchIdx >= 0 && ss.uses[matchIdx].used {
		if c.v.dev != nil {
			c.v.emitDevWarning("duplicate_use_key", "warning",
				fmt.Sprintf("sc=%d:p=%d:k=%d", c.curScope, c.curParent, nk),
				fmt.Sprintf("duplicate ui.Use key under parent #%d in scope %d — disambiguated to prevent state aliasing", c.curParent, c.curScope),
				"use distinct ui.Key(...) keys or wrap repeated items in ui.For / ui.Scope",
				c.curParent, c.curScope, captureCallerLoc(callerSkip))
		}
		for occ := uint32(1); ; occ++ {
			cand := deriveDuplicateSlotKey(nk, occ)
			idx := findUseSlot(ss, cand)
			if idx < 0 || !ss.uses[idx].used {
				nk = cand
				matchIdx = idx
				break
			}
		}
	}
	return ss, nk, matchIdx
}

// UseState pins a reactive *State[T] initialized with initial to the active build position.
// Steady-state rebuilds incur zero heap allocations.
func UseState[T any](c *Ctx, initial T) *State[T] {
	if c == nil || c.v == nil || c.curScope == 0 {
		if c != nil {
			c.hasNextKey = false
		}
		return NewState(initial)
	}
	ss, nk, matchIdx := acquireUseSlot(c, 3)
	if matchIdx >= 0 {
		u := &ss.uses[matchIdx]
		u.used = true
		if typed, ok := u.val.(*State[T]); ok {
			return typed
		}
		if c.v.dev != nil {
			var zero *State[T]
			c.v.emitDevWarning("hook_type_mismatch", "warning",
				fmt.Sprintf("sc=%d:k=%d", c.curScope, nk),
				fmt.Sprintf("UseState slot replaced %T with %T in scope %d", u.val, zero, c.curScope),
				"conditional Use/UseState/Task shifted positional slot — guard with ui.Key(...)",
				c.v.scopes[c.curScope].node, c.curScope, captureCallerLoc(2))
		}
		if u.dispose != nil {
			u.dispose()
		}
		val := NewState(initial)
		u.val = val
		u.dispose = nil
		return val
	}
	val := NewState(initial)
	appendUseSlot(ss, nk, val, nil)
	return val
}

// Key scopes all child nodes, ui.Use/ui.UseState/ui.UseRef slots, animations,
// and ui.Presence calls within fn under key k relative to the active parent path.
func Key[K comparable](c *Ctx, k K, fn func()) {
	if fn == nil {
		return
	}
	if c == nil || c.v == nil || len(c.buildFrames) == 0 {
		fn()
		return
	}
	idx := len(c.buildFrames) - 1
	fr := &c.buildFrames[idx]
	prevHash := fr.pathHash
	prevDepth := fr.keyDepth
	prevKeyOrd := fr.keyOrd
	prevUseOrd := fr.useOrd
	prevMotionOrd := fr.motionOrd
	prevPresOrd := fr.presOrd

	fr.pathHash = mixComparableHash(prevHash, k)
	fr.keyDepth = prevDepth + 1
	fr.keyOrd = 0
	fr.useOrd = 0
	fr.motionOrd = 0
	fr.presOrd = 0

	fn()

	fr = &c.buildFrames[idx]
	fr.pathHash = prevHash
	fr.keyDepth = prevDepth
	fr.keyOrd = prevKeyOrd
	fr.useOrd = prevUseOrd
	fr.motionOrd = prevMotionOrd
	fr.presOrd = prevPresOrd
}

// Use pins a stateful value created by init across rebuilds of the active scope
// (keyed positionally or by an enclosing ui.Key), and deterministically
// invokes Dispose() or Close() if T implements either when the slot or scope unmounts.
func Use[T any](c *Ctx, init func() T) T {
	if c == nil || c.v == nil || c.curScope == 0 {
		if c != nil {
			c.hasNextKey = false
		}
		if init != nil {
			return init()
		}
		var zero T
		return zero
	}
	ss, nk, matchIdx := acquireUseSlot(c, 3)
	if matchIdx >= 0 {
		u := &ss.uses[matchIdx]
		u.used = true
		if typed, ok := u.val.(T); ok {
			return typed
		}
		if c.v.dev != nil {
			var zero T
			c.v.emitDevWarning("hook_type_mismatch", "warning",
				fmt.Sprintf("sc=%d:k=%d", c.curScope, nk),
				fmt.Sprintf("Use slot replaced %T with %T in scope %d", u.val, zero, c.curScope),
				"conditional Use/State/Task shifted positional slot — guard with ui.Key(...)",
				c.v.scopes[c.curScope].node, c.curScope, captureCallerLoc(2))
		}
		if u.dispose != nil {
			u.dispose()
		}
		val := callUseInit(c.v, init)
		u.val = val
		u.dispose = extractDisposer(val)
		return val
	}
	val := callUseInit(c.v, init)
	appendUseSlot(ss, nk, val, extractDisposer(val))
	return val
}

func callUseInit[T any](v *View, init func() T) T {
	if init == nil {
		var zero T
		return zero
	}
	if v != nil && v.dev != nil {
		prev := ctl.SuspendDevParamBuild()
		val := init()
		ctl.RestoreDevParamBuild(prev)
		return val
	}
	return init()
}

func extractDisposer(v any) func() {
	if d, ok := v.(interface{ Dispose() }); ok {
		return d.Dispose
	}
	if cl, ok := v.(interface{ Close() error }); ok {
		return func() { _ = cl.Close() }
	}
	return nil
}

func lookupContextInSlice(entries []contextEntry, keyID uint32) (contextEntry, bool) {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].keyID == keyID {
			return entries[i], true
		}
	}
	return contextEntry{}, false
}

func contextEntryEqual(a, b contextEntry) bool {
	if a.state != nil || b.state != nil {
		return a.state == b.state
	}
	if a.val == nil && b.val == nil {
		return true
	}
	if a.val == nil || b.val == nil {
		return false
	}
	if a.eq != nil {
		return a.eq(a.val, b.val)
	}
	return false
}

func contextKeyChanged(prev, cur []contextEntry, keyID uint32) bool {
	pe, pok := lookupContextInSlice(prev, keyID)
	ce, cok := lookupContextInSlice(cur, keyID)
	if pok != cok {
		return true
	}
	if !pok {
		return false
	}
	return !contextEntryEqual(pe, ce)
}

func contextsChangedForScope(ss *scopeSlot, cur []contextEntry) bool {
	if len(ss.ctxReads) == 0 && len(ss.ctxSubtreeReads) == 0 {
		return false
	}
	for _, keyID := range ss.ctxReads {
		if contextKeyChanged(ss.inheritedCtx, cur, keyID) {
			return true
		}
	}
	for _, keyID := range ss.ctxSubtreeReads {
		if contextKeyChanged(ss.inheritedCtx, cur, keyID) {
			return true
		}
	}
	return false
}

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func fnvMixByte(h uint64, b byte) uint64 {
	return (h ^ uint64(b)) * fnvPrime64
}

func fnvMixU32(h uint64, v uint32) uint64 {
	h = (h ^ uint64(byte(v))) * fnvPrime64
	h = (h ^ uint64(byte(v>>8))) * fnvPrime64
	h = (h ^ uint64(byte(v>>16))) * fnvPrime64
	h = (h ^ uint64(byte(v>>24))) * fnvPrime64
	return h
}

func fnvMixU64(h, v uint64) uint64 {
	for i := range 8 {
		h = (h ^ uint64(byte(v>>(8*i)))) * fnvPrime64
	}
	return h
}

func fnvMixStr(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * fnvPrime64
	}
	return h
}

func deriveIntKey(scope ScopeID, k int) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	h = fnvMixByte(h, 2)
	h = fnvMixU64(h, uint64(k))
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func deriveStrKey(scope ScopeID, k string) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	h = fnvMixByte(h, 1)
	h = fnvMixStr(h, k)
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func deriveU64Key(scope ScopeID, k uint64) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	h = fnvMixByte(h, 3)
	h = fnvMixU64(h, k)
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func deriveOrdinalKey(scopeBase uint64, ordinal uint32) NodeKey {
	h := fnvMixU32(scopeBase, ordinal)
	sum := h | (uint64(ordinal) & 0x1)
	if sum == 0 {
		sum = 1
	}
	return NodeKey(sum)
}

func deriveNodeKey(scope ScopeID, salt any, ordinal uint32) NodeKey {
	h := fnvMixU32(fnvOffset64, uint32(scope))
	if salt == nil {
		h = fnvMixByte(h, 0)
		h = fnvMixU32(h, ordinal)
		sum := h | (uint64(ordinal) & 0x1)
		if sum == 0 {
			sum = 1
		}
		return NodeKey(sum)
	}
	switch k := salt.(type) {
	case NodeKey:
		h = fnvMixByte(h, 4)
		h = fnvMixU64(h, uint64(k))
	case string:
		h = fnvMixByte(h, 1)
		h = fnvMixStr(h, k)
	case int:
		h = fnvMixByte(h, 2)
		h = fnvMixU64(h, uint64(k))
	case int64:
		h = fnvMixByte(h, 5)
		h = fnvMixU64(h, uint64(k))
	case int32:
		h = fnvMixByte(h, 6)
		h = fnvMixU32(h, uint32(k))
	case int16:
		h = fnvMixByte(h, 7)
		h = fnvMixU32(h, uint32(uint16(k)))
	case int8:
		h = fnvMixByte(h, 8)
		h = fnvMixByte(h, byte(k))
	case uint:
		h = fnvMixByte(h, 9)
		h = fnvMixU64(h, uint64(k))
	case uint64:
		h = fnvMixByte(h, 3)
		h = fnvMixU64(h, k)
	case uint32:
		h = fnvMixByte(h, 10)
		h = fnvMixU32(h, k)
	case uint16:
		h = fnvMixByte(h, 11)
		h = fnvMixU32(h, uint32(k))
	case uint8:
		h = fnvMixByte(h, 12)
		h = fnvMixByte(h, k)
	case uintptr:
		h = fnvMixByte(h, 13)
		h = fnvMixU64(h, uint64(k))
	case bool:
		h = fnvMixByte(h, 14)
		if k {
			h = fnvMixByte(h, 1)
		} else {
			h = fnvMixByte(h, 0)
		}
	default:
		rt := reflect.TypeOf(salt)
		if rt != nil {
			h = fnvMixByte(h, 15)
			h = fnvMixStr(h, rt.PkgPath())
			h = fnvMixStr(h, rt.Name())
			if rt.Kind() == reflect.Pointer {
				h = fnvMixU64(h, uint64(reflect.ValueOf(salt).Pointer()))
				if h == 0 {
					h = 1
				}
				return NodeKey(h)
			}
		}
		if st, ok := salt.(interface{ String() string }); ok {
			h = fnvMixStr(h, st.String())
		} else {
			h = fnvMixStr(h, fmt.Sprint(salt))
		}
	}
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func mixComparableHash[K comparable](base uint64, key K) uint64 {
	if base == 0 {
		base = fnvOffset64
	}
	switch p := any(&key).(type) {
	case *int:
		return fnvMixU64(fnvMixByte(base, 2), uint64(*p))
	case *string:
		return fnvMixStr(fnvMixByte(base, 1), *p)
	case *uint64:
		return fnvMixU64(fnvMixByte(base, 3), *p)
	case *int64:
		return fnvMixU64(fnvMixByte(base, 5), uint64(*p))
	case *uint32:
		return fnvMixU32(fnvMixByte(base, 10), *p)
	case *int32:
		return fnvMixU32(fnvMixByte(base, 6), uint32(*p))
	case *uint:
		return fnvMixU64(fnvMixByte(base, 9), uint64(*p))
	case *uintptr:
		return fnvMixU64(fnvMixByte(base, 13), uint64(*p))
	case *NodeKey:
		return fnvMixU64(fnvMixByte(base, 4), uint64(*p))
	default:
		return uint64(deriveNodeKey(ScopeID(base), key, 0))
	}
}

func derivePathKey(pathHash uint64, kind uint8, ord uint32, keyed bool) NodeKey {
	h := fnvMixU32(fnvMixByte(pathHash, kind), ord)
	if keyed {
		h &^= uint64(1) << 63
		if h == 0 {
			h = 1
		}
	} else {
		h |= uint64(1) << 63
	}
	return NodeKey(h)
}

func derivePathSlotKey(pathHash uint64, domain uint8, ord uint32, keyed bool) NodeKey {
	h := fnvMixU32(fnvMixByte(pathHash, 0x80|domain), ord)
	if keyed {
		h &^= uint64(1) << 63
		if h == 0 {
			h = 1
		}
	} else {
		h |= uint64(1) << 63
	}
	return NodeKey(h)
}

func derivePathComparableKey[K comparable](pathHash uint64, key K) NodeKey {
	h := mixComparableHash(pathHash, key)
	h &^= uint64(1) << 63
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

type buildFrame struct {
	parent               NodeID
	oldStart             int
	oldCursor            int
	oldEnd               int
	newLast              NodeID
	ordinal              uint32
	pathHash             uint64
	keyDepth             int
	keyOrd               uint32
	useOrd               uint32
	motionOrd            uint32
	presOrd              uint32
	listChanged          bool
	reordered            bool
	hasPendingChildPrune bool
	oldKeyCache          map[NodeKey]int
	seenKeys             map[NodeKey]NodeID
}

func (v *View) pushParent(c *Ctx, parent NodeID) {
	v.nodes[parent].dirty &^= nodeDirtyPendingChildren
	oldStart := len(c.oldSibScratch)
	for cur := v.nodes[parent].firstChild; cur != 0; {
		nxt := v.nodes[cur].nextSibling
		v.nodes[cur].nextSibling = 0
		c.oldSibScratch = append(c.oldSibScratch, cur)
		cur = nxt
	}
	v.nodes[parent].firstChild = 0
	ph := uint64(v.nodes[parent].key)
	if ph == 0 {
		ph = fnvMixU32(fnvOffset64, uint32(c.curScope))
	}
	c.buildFrames = append(c.buildFrames, buildFrame{
		parent:    parent,
		oldStart:  oldStart,
		oldCursor: oldStart,
		oldEnd:    len(c.oldSibScratch),
		pathHash:  ph,
	})
	c.curParent = parent
}

func (v *View) popParent(c *Ctx) {
	nFrames := len(c.buildFrames)
	if nFrames == 0 {
		return
	}
	fr := &c.buildFrames[nFrames-1]
	if hint := int(fr.ordinal) + nFrames*4; hint > v.layoutScratchHint {
		v.layoutScratchHint = hint
	}
	removed := false
	hasOldPrune := false
	for i := fr.oldStart; i < fr.oldEnd; i++ {
		if c.oldSibScratch[i] != 0 {
			hasOldPrune = true
			break
		}
	}
	if hasOldPrune || fr.hasPendingChildPrune {
		batch := v.beginUnmountHitBatch()
		var l1 bool
		hasSurf := v.surf != nil
		if hasSurf {
			l1 = v.surf.LockL1()
		}
		for i := fr.oldStart; i < fr.oldEnd; i++ {
			if id := c.oldSibScratch[i]; id != 0 {
				removed = true
				v.freeSubtreeRec(id)
			}
		}
		if fr.hasPendingChildPrune {
			for ch := v.nodes[fr.parent].firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
				if v.nodes[ch].dirty&nodeDirtyPendingChildren == 0 {
					continue
				}
				v.nodes[ch].dirty &^= nodeDirtyPendingChildren
				for g := v.nodes[ch].firstChild; g != 0; {
					nxt := v.nodes[g].nextSibling
					v.nodes[g].nextSibling = 0
					v.freeSubtreeRec(g)
					g = nxt
				}
				v.nodes[ch].firstChild = 0
				v.markNodeDirty(ch, nodeDirtyLayout|nodeDirtyCommit)
				removed = true
			}
		}
		if batch {
			v.flushUnmountHitBatch()
		}
		if hasSurf {
			v.surf.UnlockL1(l1)
		}
	}
	if fr.reordered {
		v.paintOrderDirty = true
		if v.hasHitSubtree(fr.parent) {
			v.hitOrderDirty = true
		}
	}
	if removed || fr.listChanged {
		v.markNodeDirty(fr.parent, nodeDirtyLayout|nodeDirtyCommit)
	}
	if fr.oldKeyCache != nil {
		clear(fr.oldKeyCache)
		if len(c.keyCachePool) < 8 {
			c.keyCachePool = append(c.keyCachePool, fr.oldKeyCache)
		}
	}
	if fr.seenKeys != nil {
		clear(fr.seenKeys)
		if v.dev != nil && len(v.dev.seenKeyPool) < 8 {
			v.dev.seenKeyPool = append(v.dev.seenKeyPool, fr.seenKeys)
		}
	}
	if fr.oldEnd > fr.oldStart {
		clear(c.oldSibScratch[fr.oldStart:fr.oldEnd])
	}
	c.oldSibScratch = c.oldSibScratch[:fr.oldStart]
	clear(c.buildFrames[nFrames-1 : nFrames])
	c.buildFrames = c.buildFrames[:nFrames-1]
	if nFrames >= 2 {
		c.curParent = c.buildFrames[nFrames-2].parent
	} else {
		c.curParent = 0
	}
}

func (v *View) reconcileChild(parent NodeID, key NodeKey, kind nodeKind) (NodeID, bool) {
	if parent == 0 || len(v.ctx.buildFrames) == 0 {
		return 0, false
	}
	c := &v.ctx
	fr := &c.buildFrames[len(c.buildFrames)-1]
	var explicit bool
	if key != 0 {
		explicit = true
		h := fnvMixU64(fr.pathHash, uint64(key))
		h &^= uint64(1) << 63
		if h == 0 {
			h = 1
		}
		key = NodeKey(h)
	} else if fr.keyDepth > 0 {
		explicit = true
		fr.keyOrd++
		key = derivePathKey(fr.pathHash, 0x01, fr.keyOrd, true)
	} else {
		explicit = false
		fr.ordinal++
		key = derivePathKey(fr.pathHash, 0x00, fr.ordinal, false)
	}

	for fr.oldCursor < fr.oldEnd && c.oldSibScratch[fr.oldCursor] == 0 {
		fr.oldCursor++
	}

	var reused NodeID
	if fr.oldCursor < fr.oldEnd {
		cur := c.oldSibScratch[fr.oldCursor]
		curExplicit := v.nodes[cur].flags&nodeFlagExplicitKey != 0
		if v.nodes[cur].key == key && v.nodes[cur].kind == kind && curExplicit == explicit {
			reused = cur
			c.oldSibScratch[fr.oldCursor] = 0
			fr.oldCursor++
			if explicit && fr.oldKeyCache != nil {
				delete(fr.oldKeyCache, key)
			}
		} else if explicit || curExplicit {
			reused = v.findAndRemoveOldChild(c, fr, key, kind, explicit)
			fr.listChanged = true
			if reused != 0 {
				fr.reordered = true
			}
		}
	}

	var id NodeID
	wasReused := reused != 0
	if wasReused {
		id = reused
		n := &v.nodes[id]
		if kind != nodeScope && v.dev != nil && v.dev.callsitesEnabled.Load() && !v.hasNodeCallsite(id) {
			v.captureNodeCallsite(id)
		}
		n.nextSibling = 0
		n.scope = c.curScope
		if explicit && v.hasDuplicateExplicitKey && v.keyToNode[key] != id {
			v.ensureNodeKeyIndexed(id)
		}
		if kind != nodeScope {
			n.dirty |= nodeDirtyBuild | nodeDirtyCommit
			if n.firstChild != 0 {
				n.dirty |= nodeDirtyPendingChildren
				fr.hasPendingChildPrune = true
			}
		}
	} else {
		id = v.allocNode(c.curScope, key, kind)
		v.nodes[id].parent = parent
		if explicit {
			v.nodes[id].flags |= nodeFlagExplicitKey
			if v.keyToNode != nil {
				if prev := v.keyToNode[key]; prev != 0 && prev != id {
					v.hasDuplicateExplicitKey = true
				}
			}
			v.ensureNodeKeyIndexed(id)
		}
		fr.listChanged = true
	}

	pNode := &v.nodes[parent]
	if fr.newLast == 0 {
		pNode.firstChild = id
	} else {
		v.nodes[fr.newLast].nextSibling = id
	}
	fr.newLast = id
	if v.dev != nil && explicit {
		if fr.seenKeys == nil {
			if np := len(v.dev.seenKeyPool); np > 0 {
				fr.seenKeys = v.dev.seenKeyPool[np-1]
				v.dev.seenKeyPool = v.dev.seenKeyPool[:np-1]
			} else {
				fr.seenKeys = make(map[NodeKey]NodeID, 8)
			}
		}
		if prevID, dup := fr.seenKeys[key]; dup {
			v.emitDevWarning("duplicate_key", "warning",
				fmt.Sprintf("p=%d:k=%d", parent, key),
				fmt.Sprintf("duplicate sibling key %d under parent #%d (collides with #%d)", key, parent, prevID),
				"use distinct keys in ui.For / ui.Key",
				id, c.curScope, captureCallerLoc(3))
		} else {
			fr.seenKeys[key] = id
		}
	}
	return id, wasReused
}

func (v *View) findAndRemoveOldChild(c *Ctx, fr *buildFrame, key NodeKey, kind nodeKind, explicit bool) NodeID {
	if fr.oldCursor >= fr.oldEnd {
		return 0
	}
	matchIdx := -1
	scanLimit := min(fr.oldCursor+4, fr.oldEnd)
	for i := fr.oldCursor; i < scanLimit; i++ {
		if id := c.oldSibScratch[i]; id != 0 && v.nodes[id].key == key && (v.nodes[id].flags&nodeFlagExplicitKey != 0) == explicit {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 && fr.oldKeyCache == nil && fr.oldEnd-fr.oldCursor > 4 {
		var m map[NodeKey]int
		if np := len(c.keyCachePool); np > 0 {
			m = c.keyCachePool[np-1]
			c.keyCachePool[np-1] = nil
			c.keyCachePool = c.keyCachePool[:np-1]
		} else {
			m = make(map[NodeKey]int, fr.oldEnd-fr.oldCursor)
		}
		for i := fr.oldCursor; i < fr.oldEnd; i++ {
			if id := c.oldSibScratch[i]; id != 0 {
				if _, exists := m[v.nodes[id].key]; !exists {
					m[v.nodes[id].key] = i
				}
			}
		}
		fr.oldKeyCache = m
	}
	if matchIdx < 0 && fr.oldKeyCache != nil {
		if idx, ok := fr.oldKeyCache[key]; ok {
			matchIdx = idx
		}
	}
	if matchIdx < 0 {
		return 0
	}
	cand := c.oldSibScratch[matchIdx]
	c.oldSibScratch[matchIdx] = 0
	if fr.oldKeyCache != nil {
		delete(fr.oldKeyCache, key)
	}
	if cand == 0 || !v.nodes[cand].isAlive() || v.nodes[cand].kind != kind || (v.nodes[cand].flags&nodeFlagExplicitKey != 0) != explicit {
		if cand != 0 {
			v.freeSubtree(cand)
		}
		return 0
	}
	return cand
}
