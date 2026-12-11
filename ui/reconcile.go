package ui

import (
	"fmt"
	"math"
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
	return maskNodeKey(fnvMixU32(fnvMixByte(uint64(nk), 0x7f), occ), uint64(nk)&(uint64(1)<<63) == 0)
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

func acquireTypedUseSlot[V any](c *Ctx, kindName string) (*scopeSlot, NodeKey, *useSlot, V, bool) {
	ss, nk, matchIdx := acquireUseSlot(c, 4)
	if matchIdx >= 0 {
		u := &ss.uses[matchIdx]
		u.used = true
		if typed, ok := u.val.(V); ok {
			return ss, nk, u, typed, true
		}
		if c.v.dev != nil {
			var zero V
			c.v.emitDevWarning("hook_type_mismatch", "warning",
				fmt.Sprintf("sc=%d:k=%d", c.curScope, nk),
				fmt.Sprintf("%s slot replaced %T with %T in scope %d", kindName, u.val, zero, c.curScope),
				"conditional Use/UseState/Task shifted positional slot — guard with ui.Key(...)",
				c.v.scopes[c.curScope].node, c.curScope, captureCallerLoc(3))
		}
		if u.dispose != nil {
			u.dispose()
		}
		var zero V
		return ss, nk, u, zero, false
	}
	var zero V
	return ss, nk, nil, zero, false
}

// UseState pins a reactive *State[T] initialized with initial to the active build position.
// Steady-state rebuilds incur zero heap allocations.
func UseState[T any](c *Ctx, initial T) *State[T] {
	if c == nil || c.v == nil || c.curScope == 0 {
		return NewState(initial)
	}
	ss, nk, slot, existing, ok := acquireTypedUseSlot[*State[T]](c, "UseState")
	if ok {
		return existing
	}
	val := NewState(initial)
	if slot != nil {
		slot.val, slot.dispose = val, nil
	} else {
		appendUseSlot(ss, nk, val, nil)
	}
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
		return callUseInit(nil, init)
	}
	ss, nk, slot, existing, ok := acquireTypedUseSlot[T](c, "Use")
	if ok {
		return existing
	}
	val := callUseInit(c.v, init)
	disp := extractDisposer(val)
	if slot != nil {
		slot.val, slot.dispose = val, disp
	} else {
		appendUseSlot(ss, nk, val, disp)
	}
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

func maskNodeKey(h uint64, keyed bool) NodeKey {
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

func derivePathKey(pathHash uint64, kind uint8, ord uint32, keyed bool) NodeKey {
	return maskNodeKey(fnvMixU32(fnvMixByte(pathHash, kind), ord), keyed)
}

func derivePathSlotKey(pathHash uint64, domain uint8, ord uint32, keyed bool) NodeKey {
	return derivePathKey(pathHash, 0x80|domain, ord, keyed)
}

func derivePathComparableKey[K comparable](pathHash uint64, key K) NodeKey {
	return maskNodeKey(mixComparableHash(pathHash, key), true)
}

const sparseVisualCheckMask = sparseBrush | sparseShadow | sparseFilter | sparseTransform

func fnvMixF32(h uint64, v float32) uint64 {
	if v == 0 {
		return fnvMixU32(h, 0)
	}
	return fnvMixU32(h, math.Float32bits(v))
}

func fnvMixColor(h uint64, c Color) uint64 {
	h = fnvMixF32(fnvMixF32(fnvMixF32(fnvMixF32(h, c.R), c.G), c.B), c.A)
	return fnvMixU32(h, c.handle)
}

func fnvMixFloat(h uint64, f Float) uint64 {
	return fnvMixU32(fnvMixF32(h, f.val), f.handle)
}

func hashBrush(h uint64, b Brush) uint64 {
	h = fnvMixByte(fnvMixByte(fnvMixByte(fnvMixByte(h, byte(b.Kind)), byte(b.Spread)), byte(b.Space)), b.stopCount)
	h = fnvMixF32(fnvMixF32(fnvMixF32(fnvMixF32(h, b.P0[0]), b.P0[1]), b.P1[0]), b.P1[1])
	for i := range int(b.stopCount) {
		st := b.StopAt(i)
		h = fnvMixColor(fnvMixF32(h, st.Offset), st.Color)
	}
	return h
}

func hashBorder(b Border) uint64 {
	h := fnvMixF32(fnvOffset64, b.Width)
	for i := range 4 {
		h = fnvMixF32(h, b.Sides[i])
	}
	h = fnvMixColor(h, b.Color)
	h = hashBrush(h, b.Brush)
	h = fnvMixByte(fnvMixByte(h, byte(b.Style)), byte(b.Position))
	return fnvMixF32(fnvMixF32(fnvMixF32(h, b.DashPeriod), b.DashLen), b.DashPhase)
}

func (v *View) hashSparseVisuals(id NodeID, mask uint32) uint64 {
	h := fnvOffset64
	if mask&sparseBrush != 0 {
		h = hashBrush(fnvMixByte(h, 1), v.brushes[id])
	}
	if mask&sparseShadow != 0 {
		sh := v.shadows[id]
		h = fnvMixU32(fnvMixByte(h, 2), uint32(len(sh)))
		for i := range sh {
			s := sh[i]
			h = fnvMixF32(fnvMixF32(fnvMixF32(fnvMixF32(fnvMixColor(h, s.Color), s.Blur), s.Spread), s.OffsetX), s.OffsetY)
			if s.Inset {
				h = fnvMixByte(h, 1)
			} else {
				h = fnvMixByte(h, 0)
			}
		}
	}
	if mask&sparseFilter != 0 {
		f := v.filters[id]
		h = fnvMixU32(fnvMixByte(h, 3), uint32(len(f.filters)))
		for _, fl := range f.filters {
			h = fnvMixF32(fnvMixByte(h, byte(fl.Kind)), fl.Value)
		}
		h = fnvMixU32(fnvMixByte(h, 4), uint32(len(f.backdrop)))
		for _, fl := range f.backdrop {
			h = fnvMixF32(fnvMixByte(h, byte(fl.Kind)), fl.Value)
		}
	}
	if mask&sparseTransform != 0 {
		if tr := v.transforms[id]; tr != nil {
			h = fnvMixF32(fnvMixF32(fnvMixF32(fnvMixF32(fnvMixF32(fnvMixF32(fnvMixF32(fnvMixByte(h, 5), tr.tx), tr.ty), tr.sx), tr.sy), tr.rot), tr.ox), tr.oy)
			var flags byte
			if tr.hasScale {
				flags |= 1
			}
			if tr.hasRot {
				flags |= 2
			}
			if tr.hasOrigin {
				flags |= 4
			}
			if tr.hasMat4 {
				flags |= 8
			}
			h = fnvMixByte(h, flags)
			if tr.hasMat4 {
				for i := range 16 {
					h = fnvMixF32(h, tr.mat4[i])
				}
			}
			h = fnvMixFloat(fnvMixFloat(fnvMixFloat(fnvMixFloat(fnvMixFloat(fnvMixFloat(fnvMixFloat(fnvMixFloat(h, tr.chX), tr.chY), tr.chSX), tr.chSY), tr.chRot), tr.chW), tr.chH), tr.chOpacity)
		}
	}
	return h
}

type reusedVisCheck struct {
	id               NodeID
	vis              VisualFacet
	sty              LayoutStyle
	colorBind        colorBindNode
	clip             ClipMode
	corner           CornerStyle
	dir              Dir
	zorder           int32
	visFlags         uint32
	layoutFlags      uint32
	prevSparse       uint32
	hitFlags         uint16
	hadInteract      bool
	hadImage         bool
	hadSVG           bool
	hadDraw          bool
	sparseVisHash    uint64
	sparseBorderHash uint64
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
				if ds.seg.segID != 0 && v.hasEmittedOnce {
					v.deletedSegIDs = append(v.deletedSegIDs, ds.seg.segID)
					v.orderEmitDirty = true
				}
				delSparse(v.draws, rc.id)
				rn.SparseMask &^= sparseDraw
			}
		}
		curVis := v.vis(rc.id)
		curSty := v.sty(rc.id)
		curSparse := rn.SparseMask &^ sparseNegZParent
		if staleMask := rc.prevSparse &^ curSparse; staleMask != 0 {
			v.clearSparseBits(rc.id, staleMask)
			if v.hasEmittedOnce {
				if staleMask&(sparseBorder|sparseGrid|sparseCustom|sparseScroll|sparseViewport|sparsePortal|sparseAnchor) != 0 {
					v.markNodeDirty(rc.id, nodeDirtyLayout)
				}
				v.markNodeDirty(rc.id, nodeDirtySubtreeEmit)
			}
		}
		if rc.layoutFlags&nodeFlagAnchor != 0 && rn.Flags&nodeFlagAnchor == 0 {
			v.detachNodeAnchor(rc.id)
		}
		if !v.hasEmittedOnce {
			continue
		}
		var curCB colorBindNode
		if curSparse&sparseColorBind != 0 {
			curCB = v.colorBinds[rc.id]
		}
		curFlags := rn.Flags & (nodeFlagCollapsed | nodeFlagHidden | nodeFlagFloat | nodeFlagPortal | nodeFlagAnchor)
		curLayoutFlags := rn.Flags & (nodeFlagCollapsed | nodeFlagFloat | nodeFlagExplicitPos | nodeFlagPortal | nodeFlagAnchor)
		curInteract := rn.InteractIdx != 0
		borderChanged := curVis.HasBorder != rc.vis.HasBorder ||
			(curSparse&sparseBorder != 0 && rc.prevSparse&sparseBorder != 0 && hashBorder(v.borders[rc.id]) != rc.sparseBorderHash)
		if *curSty != rc.sty || rn.Dir != rc.dir || curLayoutFlags != rc.layoutFlags || borderChanged {
			v.markNodeDirty(rc.id, nodeDirtyLayout)
		}
		sparseVisChanged := (curSparse^rc.prevSparse)&sparseVisualCheckMask != 0 ||
			(curSparse&sparseVisualCheckMask != 0 && v.hashSparseVisuals(rc.id, curSparse) != rc.sparseVisHash)
		if *curVis != rc.vis || curCB != rc.colorBind || borderChanged || sparseVisChanged ||
			rn.ClipMode != rc.clip || rn.CornerStyle != rc.corner || rn.ZOrder != rc.zorder || curFlags != rc.visFlags ||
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
		key = maskNodeKey(fnvMixU64(fr.pathHash, uint64(key)), true)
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
			prevSparse := n.SparseMask &^ sparseNegZParent
			var prevCB colorBindNode
			if prevSparse&sparseColorBind != 0 {
				prevCB = v.colorBinds[id]
			}
			hadImage := prevSparse&sparseImage != 0
			hadSVG := prevSparse&sparseSVG != 0
			hadDraw := prevSparse&sparseDraw != 0
			if v.hasEmittedOnce || prevSparse != 0 || n.InteractIdx != 0 || prevFlags&nodeFlagAnchor != 0 {
				var visHash, brdHash uint64
				if v.hasEmittedOnce {
					if prevSparse&sparseVisualCheckMask != 0 {
						visHash = v.hashSparseVisuals(id, prevSparse)
					}
					if prevSparse&sparseBorder != 0 {
						brdHash = hashBorder(v.borders[id])
					}
				}
				c.reusedChecks = append(c.reusedChecks, reusedVisCheck{
					id:               id,
					vis:              *v.vis(id),
					sty:              *v.sty(id),
					colorBind:        prevCB,
					clip:             n.ClipMode,
					corner:           n.CornerStyle,
					dir:              n.Dir,
					zorder:           n.ZOrder,
					visFlags:         prevFlags & (nodeFlagCollapsed | nodeFlagHidden | nodeFlagFloat | nodeFlagPortal | nodeFlagAnchor),
					layoutFlags:      prevFlags & (nodeFlagCollapsed | nodeFlagFloat | nodeFlagExplicitPos | nodeFlagPortal | nodeFlagAnchor),
					prevSparse:       prevSparse,
					hitFlags:         n.HitFlags,
					hadInteract:      n.InteractIdx != 0,
					hadImage:         hadImage,
					hadSVG:           hadSVG,
					hadDraw:          hadDraw,
					sparseVisHash:    visHash,
					sparseBorderHash: brdHash,
				})
			}
			if v.hasEmittedOnce {
				n.Flags |= nodeFlagReusedBuild
			}
			n.Flags &= nodeFlagsPersistent
			n.HitFlags, n.ZOrder, n.ClipMode, n.CornerStyle, n.Cursor, n.Dir = 0, 0, ClipNone, CornerCircular, 0, DirAuto
			*v.vis(id) = VisualFacet{Opacity: 1}
			*v.sty(id) = LayoutStyle{}
			v.box(id).HasHitSlop = false
			if n.InteractIdx != 0 {
				v.resetInteractForReuse(id)
			}
			v.resetSparseForReuse(id, prevSparse)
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
