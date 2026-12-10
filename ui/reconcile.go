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

// Boundary isolates reactive rebuilds (State.Get inside fn wakes only this subtree)
// while still re-running fn whenever the enclosing parent rebuilds with fresh props.
// Shorthand for ScopeWhen(c, true, fn).
func Boundary(c *Ctx, fn func(*Ctx)) {
	ScopeWhen(c, true, fn)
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
	scopeWithNodeKey(c, 0, dirty, fn)
}

func scopeWithNodeKey(c *Ctx, nk NodeKey, dirty bool, fn func(*Ctx)) Handle {
	if fn == nil {
		return Handle{}
	}
	if c == nil || c.v == nil {
		fn(c)
		return Handle{}
	}
	v := c.v
	parentNode := c.curParent
	id, _ := v.reconcileChild(parentNode, nk, nodeScope)
	n := v.hdr(id)

	scID := n.OwnedScope
	var ss *scopeSlot
	isNew := false
	if scID == 0 || int(scID) >= len(v.scopes) || !v.scopes[scID].alive {
		scID = v.allocScope()
		v.hdr(id).OwnedScope = scID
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

	if !isNew && !ss.dirty && !dirty && v.takeScopeDirty(scID) {
		ss.dirty = true
	}

	if !isNew && !ss.dirty && !dirty && !c.forceRebuild {
		// Clean child scope: preserve its entire retained subtree without executing fn,
		// while re-bubbling its recorded context dependencies to enclosing scopes.
		if len(ss.ctxReads) > 0 || len(ss.ctxSubtreeReads) > 0 {
			for _, kid := range ss.ctxReads {
				c.recordContextRead(kid)
			}
			for _, kid := range ss.ctxSubtreeReads {
				propagateContextSubtreeRead(c.v, c.curScope, kid)
			}
		}
		return Handle{c: c, id: id}
	}

	v.runScopeBuild(c, scID, false)
	return Handle{c: c, id: id}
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

func (c *Ctx) consumeSlotKey(domain uint8) NodeKey {
	if c == nil || len(c.buildFrames) == 0 {
		return NodeKey(uint64(1) << 63)
	}
	fr := &c.buildFrames[len(c.buildFrames)-1]
	var ord uint32
	if domain == 2 {
		fr.motionOrd++
		ord = fr.motionOrd
	} else {
		fr.useOrd++
		ord = fr.useOrd
	}
	return derivePathSlotKey(fr.pathHash, domain, ord, fr.keyDepth > 0)
}

func deriveDuplicateSlotKey(nk NodeKey, occ uint32) NodeKey {
	h := fnvMixU32(fnvMixByte(uint64(nk), 0x7f), occ)
	h = (h &^ (uint64(1) << 63)) | (uint64(nk) & (uint64(1) << 63))
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
}

func acquireUseSlot(c *Ctx, callerSkip int) (*scopeSlot, NodeKey, int) {
	ss := &c.v.scopes[c.curScope]
	nk := c.consumeSlotKey(1)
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

	fr.pathHash = mixComparableHash(prevHash, k)
	fr.keyDepth = prevDepth + 1
	fr.keyOrd = 0
	fr.useOrd = 0
	fr.motionOrd = 0

	fn()

	fr = &c.buildFrames[idx]
	fr.pathHash = prevHash
	fr.keyDepth = prevDepth
	fr.keyOrd = prevKeyOrd
	fr.useOrd = prevUseOrd
	fr.motionOrd = prevMotionOrd
}

// Use pins a stateful value created by init across rebuilds of the active scope
// (keyed positionally or by an enclosing ui.Key), and deterministically
// invokes Dispose() or Close() if T implements either when the slot or scope unmounts.
func Use[T any](c *Ctx, init func() T) T {
	if c == nil || c.v == nil || c.curScope == 0 {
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

func mixAnyHash(h uint64, key any) uint64 {
	rt := reflect.TypeOf(key)
	if rt != nil {
		h = fnvMixByte(h, 15)
		h = fnvMixStr(h, rt.PkgPath())
		h = fnvMixStr(h, rt.Name())
		if rt.Kind() == reflect.Pointer {
			return fnvMixU64(h, uint64(reflect.ValueOf(key).Pointer()))
		}
	}
	if st, ok := key.(interface{ String() string }); ok {
		return fnvMixStr(h, st.String())
	}
	return fnvMixStr(h, fmt.Sprint(key))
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
	case *int16:
		return fnvMixU32(fnvMixByte(base, 7), uint32(uint16(*p)))
	case *int8:
		return fnvMixByte(fnvMixByte(base, 8), byte(*p))
	case *uint:
		return fnvMixU64(fnvMixByte(base, 9), uint64(*p))
	case *uint16:
		return fnvMixU32(fnvMixByte(base, 11), uint32(*p))
	case *uint8:
		return fnvMixByte(fnvMixByte(base, 12), *p)
	case *uintptr:
		return fnvMixU64(fnvMixByte(base, 13), uint64(*p))
	case *bool:
		if *p {
			return fnvMixByte(fnvMixByte(base, 14), 1)
		}
		return fnvMixByte(fnvMixByte(base, 14), 0)
	case *NodeKey:
		return fnvMixU64(fnvMixByte(base, 4), uint64(*p))
	default:
		return mixAnyHash(base, key)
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

type reusedVisCheck struct {
	id            NodeID
	vis           VisualFacet
	sty           LayoutStyle
	clip          ClipMode
	corner        CornerStyle
	dir           Dir
	zorder        int32
	visFlags      uint32
	layoutFlags   uint32
	hitFlags      uint16
	hadInteract   bool
	hadImage      bool
	hadSVG        bool
	hadDraw       bool
}

type buildFrame struct {
	parent               NodeID
	oldStart             int
	oldCursor            int
	oldEnd               int
	reusedCheckStart     int
	newLast              NodeID
	ordinal              uint32
	pathHash             uint64
	keyDepth             int
	keyOrd               uint32
	useOrd               uint32
	motionOrd            uint32
	listChanged          bool
	reordered            bool
	hasPendingChildPrune bool
	oldKeyCache          map[NodeKey]int
	seenKeys             map[NodeKey]NodeID
}

func (v *View) pushParent(c *Ctx, parent NodeID) {
	v.hdr(parent).Dirty &^= nodeDirtyPendingChildren
	oldStart := len(c.oldSibScratch)
	for cur := v.hdr(parent).FirstChild; cur != 0; {
		nxt := v.hdr(cur).NextSibling
		v.hdr(cur).NextSibling = 0
		c.oldSibScratch = append(c.oldSibScratch, cur)
		cur = nxt
	}
	v.hdr(parent).FirstChild = 0
	ph := uint64(v.hdr(parent).Key)
	if ph == 0 {
		ph = fnvMixU32(fnvOffset64, uint32(c.curScope))
	}
	c.buildFrames = append(c.buildFrames, buildFrame{
		parent:           parent,
		oldStart:         oldStart,
		oldCursor:        oldStart,
		oldEnd:           len(c.oldSibScratch),
		reusedCheckStart: len(c.reusedChecks),
		pathHash:         ph,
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
	hasOldPrune := false
	for i := fr.oldStart; i < fr.oldEnd; i++ {
		if c.oldSibScratch[i] != 0 {
			hasOldPrune = true
			break
		}
	}
	if hasOldPrune || fr.hasPendingChildPrune {
		for i := fr.oldStart; i < fr.oldEnd; i++ {
			if id := c.oldSibScratch[i]; id != 0 {
				v.freeSubtreeRec(id)
			}
		}
		if fr.hasPendingChildPrune {
			for ch := v.hdr(fr.parent).FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
				if v.hdr(ch).Dirty&nodeDirtyPendingChildren == 0 {
					continue
				}
				v.hdr(ch).Dirty &^= nodeDirtyPendingChildren
				for g := v.hdr(ch).FirstChild; g != 0; {
					nxt := v.hdr(g).NextSibling
					v.hdr(g).NextSibling = 0
					v.freeSubtreeRec(g)
					g = nxt
				}
				v.hdr(ch).FirstChild = 0
			}
		}
	}
	if fr.reordered || fr.listChanged || hasOldPrune {
		v.hitOrderDirty = true
		v.focusOrderDirty = true
		v.orderEmitDirty = true
		v.markNodeDirty(fr.parent, nodeDirtyLayout)
	}
	for i := fr.reusedCheckStart; i < len(c.reusedChecks); i++ {
		rc := c.reusedChecks[i]
		rn := v.hdr(rc.id)
		rn.Flags &^= nodeFlagReusedBuild
		if rn.InteractIdx != 0 && v.interactSlot(rn.InteractIdx).isEmpty() {
			v.freeInteract(rc.id)
		}
		if rn.SparseMask&sparseDraw != 0 {
			if ds := v.draws[rc.id]; ds != nil && ds.fn == nil && ds.overFn == nil {
				if ds.segID != 0 && v.hasEmittedOnce {
					v.deletedSegIDs = append(v.deletedSegIDs, ds.segID)
					v.orderEmitDirty = true
				}
				delSparse(v.draws, rc.id)
				rn.SparseMask &^= sparseDraw
			}
		}
		curVis := v.vis(rc.id)
		if !curVis.HasTransform && rn.SparseMask&sparseTransform != 0 {
			delSparse(v.transforms, rc.id)
			rn.SparseMask &^= sparseTransform
		}
		curSty := v.sty(rc.id)
		if rc.sty.HasCustom && !curSty.HasCustom {
			delSparse(v.customs, rc.id)
			rn.SparseMask &^= sparseCustom
		}
		if rc.sty.HasScroll && !curSty.HasScroll {
			v.releaseScrollNodeChannels(rc.id)
			delSparse(v.scrolls, rc.id)
			rn.SparseMask &^= sparseScroll
		}
		if rc.sty.HasOnLayout && !curSty.HasOnLayout {
			delSparse(v.onLayouts, rc.id)
			rn.SparseMask &^= sparseOnLayout
		}
		if rc.layoutFlags&nodeFlagPortal != 0 && rn.Flags&nodeFlagPortal == 0 {
			delSparse(v.portals, rc.id)
			rn.SparseMask &^= sparsePortal
		}
		if rc.layoutFlags&nodeFlagAnchor != 0 && rn.Flags&nodeFlagAnchor == 0 {
			delSparse(v.anchors, rc.id)
			rn.SparseMask &^= sparseAnchor
		}
		if !curVis.HasFLIPSpec && rn.SparseMask&sparseFLIPSpec != 0 {
			delSparse(v.flipSpecs, rc.id)
			rn.SparseMask &^= sparseFLIPSpec
		}
		if !v.hasEmittedOnce {
			continue
		}
		curFlags := rn.Flags & (nodeFlagCollapsed | nodeFlagHidden | nodeFlagFloat | nodeFlagPortal | nodeFlagAnchor)
		curLayoutFlags := rn.Flags & (nodeFlagCollapsed | nodeFlagFloat | nodeFlagExplicitPos | nodeFlagPortal | nodeFlagAnchor)
		curInteract := rn.InteractIdx != 0
		if *curSty != rc.sty || rn.Dir != rc.dir || curLayoutFlags != rc.layoutFlags {
			v.markNodeDirty(rc.id, nodeDirtyLayout)
		}
		if *curVis != rc.vis || rn.ClipMode != rc.clip || rn.CornerStyle != rc.corner || rn.ZOrder != rc.zorder || curFlags != rc.visFlags ||
			curInteract != rc.hadInteract || rn.HitFlags != rc.hitFlags ||
			rc.hadImage != (rn.SparseMask&sparseImage != 0) || rc.hadSVG != (rn.SparseMask&sparseSVG != 0) || rc.hadDraw != (rn.SparseMask&sparseDraw != 0) {
			v.markNodeDirty(rc.id, nodeDirtySubtreeEmit)
		}
		if curInteract != rc.hadInteract || rn.HitFlags != rc.hitFlags || rn.ZOrder != rc.zorder || curFlags != rc.visFlags {
			v.hitOrderDirty = true
			v.focusOrderDirty = true
		}
		if curFlags != rc.visFlags || rn.ZOrder != rc.zorder {
			v.orderEmitDirty = true
		}
	}
	c.reusedChecks = c.reusedChecks[:fr.reusedCheckStart]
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
		curExplicit := v.hdr(cur).Flags&nodeFlagExplicitKey != 0
		if v.hdr(cur).Key == key && v.hdr(cur).Kind == kind && curExplicit == explicit {
			reused = cur
			c.oldSibScratch[fr.oldCursor] = 0
			fr.oldCursor++
		} else if explicit || curExplicit {
			reused = v.findAndRemoveOldChild(c, fr, key, kind, explicit)
			fr.listChanged = true
			if reused != 0 {
				fr.reordered = true
			}
		} else if !explicit && !curExplicit && ((fr.newLast == 0 && fr.oldEnd-fr.oldStart == 1) || v.hdr(cur).Key == key) {
			c.oldSibScratch[fr.oldCursor] = 0
			fr.oldCursor++
			v.freeSubtree(cur)
			fr.listChanged = true
		}
	}

	var id NodeID
	wasReused := reused != 0
	if wasReused {
		id = reused
		n := v.hdr(id)
		if kind != nodeScope {
			prevFlags := n.Flags
			if n.ZOrder < 0 && n.Parent != 0 {
				v.adjustNegZParent(n.Parent, false)
			}
			hadImage := n.SparseMask&sparseImage != 0
			hadSVG := n.SparseMask&sparseSVG != 0
			hadDraw := n.SparseMask&sparseDraw != 0
			hadDropTarget := n.SparseMask&sparseDropTarget != 0
			if v.hasEmittedOnce || n.SparseMask != 0 || n.InteractIdx != 0 {
				c.reusedChecks = append(c.reusedChecks, reusedVisCheck{
					id:            id,
					vis:           *v.vis(id),
					sty:           *v.sty(id),
					clip:          n.ClipMode,
					corner:        n.CornerStyle,
					dir:           n.Dir,
					zorder:        n.ZOrder,
					visFlags:      prevFlags & (nodeFlagCollapsed | nodeFlagHidden | nodeFlagFloat | nodeFlagPortal | nodeFlagAnchor),
					layoutFlags:   prevFlags & (nodeFlagCollapsed | nodeFlagFloat | nodeFlagExplicitPos | nodeFlagPortal | nodeFlagAnchor),
					hitFlags:      n.HitFlags,
					hadInteract:   n.InteractIdx != 0,
					hadImage:      hadImage,
					hadSVG:        hadSVG,
					hadDraw:       hadDraw,
				})
			}
			if v.hasEmittedOnce {
				n.Flags |= nodeFlagReusedBuild
			}
			n.Flags &^= nodeFlagCollapsed | nodeFlagHidden | nodeFlagDisabled | nodeFlagFloat |
				nodeFlagExplicitPos | nodeFlagPortal | nodeFlagAnchor | nodeFlagInteractive |
				nodeFlagAccess | nodeFlagTextInput | nodeFlagFocusTrap | nodeFlagHasBg | nodeFlagExiting
			n.HitFlags, n.ZOrder, n.ClipMode, n.CornerStyle, n.Cursor, n.Dir = 0, 0, ClipNone, CornerCircular, 0, DirAuto
			*v.vis(id) = VisualFacet{Opacity: 1}
			*v.sty(id) = LayoutStyle{}
			v.box(id).HasHitSlop = false
			if n.InteractIdx != 0 {
				v.resetInteractForReuse(id)
			}
			if n.SparseMask != 0 {
				if n.SparseMask&sparseTransform != 0 {
					if tr := v.transforms[id]; tr != nil {
						*tr = transformNodeState{sx: 1, sy: 1}
					}
				}
				if n.SparseMask&sparseDraw != 0 {
					if ds := v.draws[id]; ds != nil {
						ds.fn, ds.overFn = nil, nil
					}
				}
				if n.SparseMask&sparseFilter != 0 {
					if f, ok := v.filters[id]; ok {
						f.filters, f.backdrop = f.filters[:0], f.backdrop[:0]
						v.filters[id] = f
					}
				}
				if n.SparseMask&sparseColorBind != 0 {
					delSparse(v.colorBinds, id)
					n.SparseMask &^= sparseColorBind
				}
				if n.SparseMask&sparseHoverChannel != 0 {
					delSparse(v.hoverChannels, id)
					n.SparseMask &^= sparseHoverChannel
				}
				if hadImage {
					delSparse(v.images, id)
					n.SparseMask &^= sparseImage
				}
				if hadSVG {
					delSparse(v.svgs, id)
					n.SparseMask &^= sparseSVG
				}
				if n.SparseMask&sparseDragSource != 0 {
					delSparse(v.dragSources, id)
					n.SparseMask &^= sparseDragSource
				}
				if hadDropTarget {
					delSparse(v.dropTargets, id)
					n.SparseMask &^= sparseDropTarget
				}
			}
			if v.dev != nil && v.dev.callsitesEnabled.Load() && !v.hasNodeCallsite(id) {
				v.captureNodeCallsite(id)
			}
		}
		n.NextSibling = 0
		n.Scope = c.curScope
		if kind != nodeScope && n.FirstChild != 0 {
			n.Dirty |= nodeDirtyPendingChildren
			fr.hasPendingChildPrune = true
		}
	} else {
		id = v.allocNode(c.curScope, key, kind)
		v.hdr(id).Parent = parent
		v.hoverChainDirty = true
		if explicit {
			v.hdr(id).Flags |= nodeFlagExplicitKey
		}
		fr.listChanged = true
	}

	if fr.newLast == 0 {
		v.hdr(parent).FirstChild = id
	} else {
		v.hdr(fr.newLast).NextSibling = id
	}
	fr.newLast = id
	if c.exitingDepth > 0 {
		v.hdr(id).Flags |= nodeFlagExiting
	}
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
	if fr.oldKeyCache != nil {
		if idx, ok := fr.oldKeyCache[key]; ok && c.oldSibScratch[idx] != 0 {
			matchIdx = idx
		}
	} else {
		scanLimit := min(fr.oldCursor+4, fr.oldEnd)
		for i := fr.oldCursor; i < scanLimit; i++ {
			if id := c.oldSibScratch[i]; id != 0 && v.hdr(id).Key == key && (v.hdr(id).Flags&nodeFlagExplicitKey != 0) == explicit {
				matchIdx = i
				break
			}
		}
		if matchIdx < 0 && fr.oldEnd-fr.oldCursor > 4 {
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
					if _, exists := m[v.hdr(id).Key]; !exists {
						m[v.hdr(id).Key] = i
					}
				}
			}
			fr.oldKeyCache = m
			if idx, ok := m[key]; ok && c.oldSibScratch[idx] != 0 {
				matchIdx = idx
			}
		}
	}
	if matchIdx < 0 {
		return 0
	}
	cand := c.oldSibScratch[matchIdx]
	c.oldSibScratch[matchIdx] = 0
	if cand == 0 || !v.hdr(cand).isAlive() || v.hdr(cand).Kind != kind || (v.hdr(cand).Flags&nodeFlagExplicitKey != 0) != explicit {
		if cand != 0 {
			v.freeSubtree(cand)
		}
		return 0
	}
	return cand
}
