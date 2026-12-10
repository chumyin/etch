package ui

import (
	"fmt"

	"github.com/ekesti/etch/rt/probe/ctl"
)

func (v *View) buildDirty() {
	if v == nil || v.detached.Load() || v.rootFn == nil {
		return
	}
	ctl.EnterDevParamBuild()
	defer ctl.ExitDevParamBuild()
	v.enterFramePass()
	defer v.exitFramePass()
	v.frameSeq++
	v.rebuiltScopes = v.rebuiltScopes[:0]

	// Drain L2 scope dirty notifications pushed from background State[T].Set() calls.
	v.drainAsyncDirtyScopes()

	if !v.builtOnce.Load() || v.rootNode == 0 || int(v.rootNode) >= v.nodeLen() || !v.hdr(v.rootNode).isAlive() {
		v.ctx.colorScratch = v.ctx.colorScratch[:0]
		v.ctx.floatScratch = v.ctx.floatScratch[:0]
		if v.rootNode == 0 {
			v.rootNode = v.allocNode(1, derivePathComparableKey(fnvOffset64, "root"), nodeScope)
		}
		for len(v.scopes) <= 1 {
			v.scopes = append(v.scopes, scopeSlot{})
		}
		v.scopes[1] = scopeSlot{
			alive: true,
			dirty: true,
			depth: 0,
			node:  v.rootNode,
			fn:    v.rootFn,
			key:   v.hdr(v.rootNode).Key,
		}
		v.liveScopes = max(v.liveScopes, 1)
		v.hdr(v.rootNode).OwnedScope = 1
		v.dirtyScopes = v.dirtyScopes[:0]
		v.runScopeBuild(&v.ctx, 1, false)
		v.builtOnce.Store(true)
		v.syncPortalStack()
		if v.surf != nil {
			v.lastResizeVP = v.surf.DIPViewport()
			v.lastResizeScale = v.surf.Scale()
		}
		return
	}

	forceAll := v.dev != nil && v.dev.forceFullRebuild.Swap(false)
	if forceAll || v.scopes[1].dirty {
		v.runScopeBuild(&v.ctx, 1, forceAll)
	}

	// Rebuild remaining dirty descendant scopes in parent-first depth order.
	for len(v.dirtyScopes) > 0 {
		v.scopeRunBuf = v.scopeRunBuf[:0]
		for _, scID := range v.dirtyScopes {
			if scID < 2 || int(scID) >= len(v.scopes) {
				continue
			}
			ss := &v.scopes[scID]
			if ss.alive && ss.dirty && ss.hasBuilder() && ss.node != 0 {
				v.scopeRunBuf = append(v.scopeRunBuf, scID)
			}
		}
		v.dirtyScopes = v.dirtyScopes[:0]
		if len(v.scopeRunBuf) == 0 {
			break
		}
		for i := 1; i < len(v.scopeRunBuf); i++ {
			cur := v.scopeRunBuf[i]
			curD := v.scopes[cur].depth
			j := i - 1
			for j >= 0 && v.scopes[v.scopeRunBuf[j]].depth > curD {
				v.scopeRunBuf[j+1] = v.scopeRunBuf[j]
				j--
			}
			v.scopeRunBuf[j+1] = cur
		}
		for _, scID := range v.scopeRunBuf {
			ss := &v.scopes[scID]
			if !ss.alive || !ss.dirty || !ss.hasBuilder() || ss.node == 0 {
				continue
			}
			baseDepth := len(v.ctx.ctxStack)
			v.ctx.ctxStack = append(v.ctx.ctxStack, ss.inheritedCtx...)
			if len(ss.inheritedCtx) > 0 {
				v.ctx.syncEnvCache()
			}
			v.runScopeBuild(&v.ctx, scID, false)
			clear(v.ctx.ctxStack[baseDepth:])
			v.ctx.ctxStack = v.ctx.ctxStack[:baseDepth]
			if len(ss.inheritedCtx) > 0 {
				v.ctx.syncEnvCache()
			}
		}
	}
	v.syncPortalStack()
}

func (v *View) runScopeBuild(c *Ctx, scID ScopeID, force bool) {
	ss := &v.scopes[scID]
	ss.dirty = false
	ss.forDeferred = false
	if ss.node != 0 {
		v.hdr(ss.node).Flags &^= nodeFlagDeferredLayout
	}
	ss.readsViewport = false
	ss.readsScale = false
	ss.ctxReads = ss.ctxReads[:0]
	ss.ctxSubtreeReads = ss.ctxSubtreeReads[:0]
	ss.useCursor = 0
	ss.motionCursor = 0
	ss.colorScratch = ss.colorScratch[:0]
	ss.floatScratch = ss.floatScratch[:0]

	prevUnsubs := len(ss.unsubs)
	prevUses := len(ss.uses)
	prevMots := len(ss.motions)
	for i := range ss.unsubs {
		ss.unsubs[i].used = false
	}
	for i := range ss.uses {
		ss.uses[i].used = false
	}
	for i := range ss.motions {
		ss.motions[i].used = false
		ss.motions[i].snapped = false
	}

	prevScope := c.curScope
	prevForce := c.forceRebuild
	prevInScope := v.inScopeBuild
	c.curScope = scID
	c.forceRebuild = force
	v.inScopeBuild = true
	if scID >= 2 {
		v.rebuiltScopes = append(v.rebuiltScopes, scID)
	} else {
		v.nonScopeLayoutDirty = true
	}

	v.pushParent(c, ss.node)
	if v.dev != nil {
		ctl.EnterDevParamBuild()
		ss.callBuilder(c)
		ctl.ExitDevParamBuild()
	} else {
		ss.callBuilder(c)
	}
	v.popParent(c)

	v.inScopeBuild = prevInScope
	c.curScope = prevScope
	c.forceRebuild = prevForce

	ss = &v.scopes[scID]
	if len(ss.unsubs) > 0 || prevUnsubs > 0 {
		out := ss.unsubs[:0]
		for i := range ss.unsubs {
			if ss.unsubs[i].used {
				out = append(out, ss.unsubs[i])
			} else if ss.unsubs[i].unsub != nil {
				ss.unsubs[i].unsub(v, scID)
			}
		}
		if len(out) < len(ss.unsubs) {
			clear(ss.unsubs[len(out):])
		}
		ss.unsubs = out
	}

	if len(ss.uses) > 0 || prevUses > 0 {
		out := ss.uses[:0]
		for i := range ss.uses {
			if ss.uses[i].used {
				out = append(out, ss.uses[i])
			} else if ss.uses[i].dispose != nil {
				ss.uses[i].dispose()
			}
		}
		if len(out) < len(ss.uses) {
			clear(ss.uses[len(out):])
			if ss.useIndex != nil {
				clear(ss.useIndex)
				if len(out) > 8 {
					for i := range out {
						ss.useIndex[out[i].key] = i
					}
				} else {
					ss.useIndex = nil
				}
			}
		}
		ss.uses = out
	}

	if len(ss.motions) > 0 || prevMots > 0 {
		out := ss.motions[:0]
		for i := range ss.motions {
			if ss.motions[i].used {
				out = append(out, ss.motions[i])
			} else if ss.motions[i].ch.Valid() {
				v.clearSettleScope(ss.motions[i].ch)
				v.unregisterDrivenChan(ss.motions[i].ch)
				v.clearSettleCallback(ss.motions[i].ch)
				if v.surf != nil {
					v.surf.ReleaseChannel(ss.motions[i].ch)
				}
			}
		}
		if len(out) < len(ss.motions) {
			clear(ss.motions[len(out):])
			if ss.motionIndex != nil {
				clear(ss.motionIndex)
				if len(out) > 8 {
					for i := range out {
						ss.motionIndex[out[i].key] = i
					}
				} else {
					ss.motionIndex = nil
				}
			}
		}
		ss.motions = out
	}

	if v.dev != nil {
		if !v.dev.ctlAttached.Load() && ctl.Active() != nil {
			v.attachDevControl()
		}
		v.devRecordScopeRebuild(scID)
	}
}

func (v *View) layoutPass() {
	if v == nil || v.detached.Load() {
		return
	}
	v.applyDevOverridesBeforeLayout()
	v.flushTextLeaves()
	v.layoutAll()
	for pass := 0; pass < 3; pass++ {
		v.onLayoutGen++
		if len(v.onLayoutNodes) == 0 || !v.dispatchOnLayoutHooks() {
			break
		}
		if !v.rebuildDirtyScopesInPlace() {
			break
		}
		v.flushTextLeaves()
		v.layoutAll()
		if pass == 2 && v.dev != nil {
			v.onLayoutGen++
			if v.dispatchOnLayoutHooks() {
				v.emitDevWarning("layout_cycle", "warning",
					fmt.Sprintf("frame_cycle:%d", v.rootNode),
					"OnLayout state mutation exceeded 3 relayout passes in one frame",
					"avoid calling State.Set inside OnLayout without guarding unchanged bounds",
					v.rootNode, 0, "")
			}
		}
	}
	v.viewportResized = false
}

func (v *View) drainAsyncDirtyScopes() {
	v.dirtyMu.Lock()
	if len(v.asyncDirtyScopes) > 0 {
		for _, scID := range v.asyncDirtyScopes {
			v.markScopeDirtyFlag(scID)
		}
		v.asyncDirtyScopes = v.asyncDirtyScopes[:0]
	}
	v.dirtyMu.Unlock()
}

func (v *View) takeScopeDirty(scID ScopeID) bool {
	if int(scID) < len(v.scopes) && v.scopes[scID].dirty {
		return true
	}
	return false
}

func (v *View) hasAsyncDirtyScopes() bool {
	v.dirtyMu.Lock()
	has := len(v.asyncDirtyScopes) > 0
	v.dirtyMu.Unlock()
	return has
}

func (v *View) enqueueDirtyScope(scope ScopeID) {
	if v == nil || v.detached.Load() || scope == 0 {
		return
	}
	v.dirtyMu.Lock()
	v.asyncDirtyScopes = append(v.asyncDirtyScopes, scope)
	v.dirtyMu.Unlock()
	v.needsBuild.Store(true)
	v.wakeL2()
	if v.surf != nil && !v.asyncL2.Load() {
		v.surf.RequestWake()
	}
}

func (v *View) enqueueDirtyScopeWithTrigger(scope ScopeID, trigger string) {
	if v == nil || v.detached.Load() || scope == 0 {
		return
	}
	if v.dev != nil && trigger != "" {
		v.devSetScopeTrigger(scope, trigger)
	}
	v.enqueueDirtyScope(scope)
}

func (v *View) touchScopeSub(scope ScopeID, ptr uintptr) bool {
	if int(scope) >= len(v.scopes) || !v.scopes[scope].alive {
		return false
	}
	subs := v.scopes[scope].unsubs
	for i := range subs {
		if subs[i].ptr == ptr {
			subs[i].used = true
			return true
		}
	}
	return false
}

func (v *View) registerScopeUnsub(scope ScopeID, ptr uintptr, fn func(*View, ScopeID)) {
	if int(scope) < len(v.scopes) && v.scopes[scope].alive {
		v.scopes[scope].unsubs = append(v.scopes[scope].unsubs, scopeSubSlot{
			ptr:   ptr,
			unsub: fn,
			used:  true,
		})
	}
}
