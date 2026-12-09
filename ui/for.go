package ui

type forBoxClearer interface {
	clearItem()
}

type forItemBox[T any] struct {
	item T
}

func (b *forItemBox[T]) clearItem() {
	var zero T
	b.item = zero
}

func (v *View) canLazyForParent(parentNode NodeID) bool {
	if v == nil || parentNode == 0 || int(parentNode) >= v.nodeLen() {
		return false
	}
	if (v.surf != nil && v.surf.AccessibilityOn()) || (v.dev != nil && v.dev.enabled) {
		return false
	}
	ph, pst := v.hdr(parentNode), v.sty(parentNode)
	if ph.Kind != nodeCol || ph.Flags&(nodeFlagPortal|nodeFlagFloat) != 0 || v.vis(parentNode).HasTransform ||
		pst.MainAlign != AlignStart || (pst.CrossAlign != AlignStart && pst.CrossAlign != AlignStretch) {
		return false
	}
	for p := parentNode; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		ah, ast := v.hdr(p), v.sty(p)
		if ah.Flags&(nodeFlagPortal|nodeFlagFloat) != 0 || v.vis(p).HasTransform {
			return false
		}
		if ast.HasScroll {
			sn := v.scrolls[p]
			if sn == nil {
				return false
			}
			axes := sn.opts.Axes
			return axes == ScrollNone || axes&ScrollVertical != 0
		}
	}
	return false
}

func (v *View) probeUniformForItem(scopeNode NodeID) (h float32, cross Size, ok bool) {
	if !v.unwrapDeferTarget(scopeNode) {
		return 0, Size{}, false
	}
	mainAxis := v.effectiveAxis(scopeNode, 1)
	if mainAxis.Kind != SizeFixed || mainAxis.Val <= 0 {
		return 0, Size{}, false
	}
	crossAxis := v.effectiveAxis(scopeNode, 0)
	switch crossAxis.Kind {
	case SizeFill, SizeFixed, SizePercent, SizeAuto:
		return mainAxis.Val, crossAxis, true
	default:
		return 0, Size{}, false
	}
}

func (v *View) realizeDeferredForScope(scID ScopeID) {
	if v == nil || scID == 0 || int(scID) >= len(v.scopes) {
		return
	}
	ss := &v.scopes[scID]
	if !ss.alive || !ss.forDeferred || !ss.hasBuilder() || ss.node == 0 {
		return
	}
	ss.forDeferred = false
	id := ss.node
	hasCtx := len(ss.inheritedCtx) > 0
	baseDepth := len(v.ctx.ctxStack)
	if hasCtx {
		v.ctx.ctxStack = append(v.ctx.ctxStack, ss.inheritedCtx...)
		v.ctx.syncEnvCache()
	}
	v.runScopeBuild(&v.ctx, scID, false)
	if hasCtx {
		clear(v.ctx.ctxStack[baseDepth:])
		v.ctx.ctxStack = v.ctx.ctxStack[:baseDepth]
		v.ctx.syncEnvCache()
	}
	hdr := v.hdr(id)
	hdr.Flags &^= nodeFlagDeferredLayout
	hdr.Dirty |= nodeDirtyLayout | nodeDirtySubtreeLayout | nodeDirtyEmitSelf | nodeDirtySubtreeEmit
	v.propagateEmitDirtyUp(id)
	v.orderEmitDirty = true
}

// For renders each item in items inside its own keyed retained Scope, preserving
// clean item subtrees across reorders, insertions, and filtering without re-executing
// render. Per-item reactive updates should flow through State[T] or Context[T].
func For[T any, K comparable](c *Ctx, items []T, keyFn func(T) K, render func(*Ctx, T)) {
	if c == nil || c.v == nil || keyFn == nil || render == nil {
		return
	}
	v := c.v
	parentNode := c.curParent
	parentScope := c.curScope
	ctxStack := c.ctxStack
	force := c.forceRebuild
	var forRun func(*Ctx, any)
	getForRun := func() func(*Ctx, any) {
		if forRun == nil {
			forRun = func(c *Ctx, box any) {
				render(c, box.(*forItemBox[T]).item)
			}
		}
		return forRun
	}
	var boxSlab []forItemBox[T]
	allocBox := func(rem int, item T) *forItemBox[T] {
		if parentScope != 0 && int(parentScope) < len(v.scopes) {
			if pFree := v.scopes[parentScope].forBoxFree; len(pFree) > 0 {
				last := len(pFree) - 1
				raw := pFree[last]
				pFree[last] = nil
				v.scopes[parentScope].forBoxFree = pFree[:last]
				if b, ok := raw.(*forItemBox[T]); ok {
					b.item = item
					return b
				}
			}
		}
		if len(boxSlab) == 0 {
			n := min(rem, 256)
			if n < 1 {
				n = 1
			}
			boxSlab = make([]forItemBox[T], n)
		}
		b := &boxSlab[0]
		boxSlab = boxSlab[1:]
		b.item = item
		return b
	}

	var pathHash uint64
	if len(c.buildFrames) > 0 {
		pathHash = c.buildFrames[len(c.buildFrames)-1].pathHash
	}
	if pathHash == 0 {
		pathHash = uint64(parentScope)
	}
	lazyEligible := len(items) >= 32 && v.canLazyForParent(parentNode)
	var lazyReady bool
	var lazyH float32
	var lazyCross Size
	if len(items) >= 32 {
		estPerItem := 4
		if lazyEligible {
			estPerItem = 1
		}
		v.reserveNodesAndScopes(len(items), estPerItem)
	}
	for i := range items {
		item := items[i]
		nk := derivePathComparableKey(pathHash, keyFn(item))
		id, _ := v.reconcileChild(parentNode, nk, nodeScope)
		n := v.hdr(id)

		scID := n.OwnedScope
		if scID != 0 && int(scID) < len(v.scopes) && v.scopes[scID].alive {
			ss := &v.scopes[scID]
			box, ok := ss.forBox.(*forItemBox[T])
			if !ok {
				box = allocBox(len(items)-i, item)
				ss.forBox = box
				ss.forRun = nil
				ss.fn = nil
			} else {
				box.item = item
			}
			if ss.forDeferred {
				ss.forRun = getForRun()
				ss.fn = nil
				ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
				if i > 0 && lazyReady {
					ss.forDeferH = lazyH
					ss.forDeferCross = lazyCross
					ss.dirty = true
					v.hdr(id).Flags |= nodeFlagDeferredLayout
					continue
				}
				ss.forDeferred = false
				ss.dirty = true
				v.hdr(id).Flags &^= nodeFlagDeferredLayout
				v.runScopeBuild(c, scID, false)
				if i == 0 && lazyEligible {
					lazyH, lazyCross, lazyReady = v.probeUniformForItem(id)
				}
				continue
			}
			if !ss.dirty && !force && !contextsChangedForScope(ss, ctxStack) {
				if len(ss.inheritedCtx) > 0 || len(ctxStack) > 0 {
					ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
				}
				if i == 0 && lazyEligible && !lazyReady {
					lazyH, lazyCross, lazyReady = v.probeUniformForItem(id)
				}
				continue
			}
			ss.forRun = getForRun()
			ss.fn = nil
			if contextsChangedForScope(ss, ctxStack) {
				ss.dirty = true
			}
			ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
			v.runScopeBuild(c, scID, false)
			if i == 0 && lazyEligible {
				lazyH, lazyCross, lazyReady = v.probeUniformForItem(id)
			}
			continue
		}

		scID = v.allocScope()
		v.hdr(id).OwnedScope = scID
		ss := &v.scopes[scID]
		ss.alive = true
		ss.dirty = true
		ss.node = id
		ss.parent = parentScope
		if int(parentScope) < len(v.scopes) {
			ss.depth = v.scopes[parentScope].depth + 1
		}
		ss.key = nk
		if len(ctxStack) > 0 {
			ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
		}
		box := allocBox(len(items)-i, item)
		ss.forBox = box
		ss.forRun = getForRun()
		ss.fn = nil
		if i > 0 && lazyReady {
			ss.forDeferred = true
			ss.forDeferH = lazyH
			ss.forDeferCross = lazyCross
			v.hdr(id).Flags |= nodeFlagDeferredLayout
			continue
		}
		v.runScopeBuild(c, scID, false)
		if i == 0 && lazyEligible {
			lazyH, lazyCross, lazyReady = v.probeUniformForItem(id)
		}
	}
}
