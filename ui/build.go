package ui

import (
	"fmt"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func (v *View) onBuild(s *engine.Surface, dirty input.DirtyScope) {
	if v == nil || v.detached.Load() || v.rootFn == nil {
		return
	}
	v.enterFramePass()
	defer v.exitFramePass()
	v.frameSeq++
	clear(v.ctx.colorScratch)
	clear(v.ctx.floatScratch)
	v.ctx.colorScratch = v.ctx.colorScratch[:0]
	v.ctx.floatScratch = v.ctx.floatScratch[:0]
	v.ctx.hasNextKey = false
	v.rebuiltScopes = v.rebuiltScopes[:0]
	v.scopeLocalDirty = false
	v.fullLayoutNeeded = false

	// Drain dirty scopes from both State[T] goroutine writes and L1 Watch* bindings.
	if v.surf != nil {
		v.scopeDrainBuf = v.surf.DrainDirtyScopes(v.scopeDrainBuf)
		for _, rawID := range v.scopeDrainBuf {
			v.markScopeDirtyFlag(ScopeID(rawID))
		}
	}

	if !v.builtOnce || v.rootNode == 0 || !v.nodes[v.rootNode].isAlive() {
		if v.rootNode == 0 {
			v.rootNode = v.allocNode(1, deriveNodeKey(1, "root", 1), nodeScope)
		}
		v.scopes[1] = scopeSlot{
			alive: true,
			dirty: true,
			depth: 0,
			node:  v.rootNode,
			fn:    v.rootFn,
			key:   v.nodes[v.rootNode].key,
		}
		v.liveScopes = max(v.liveScopes, 1)
		v.nodes[v.rootNode].ownedScope = 1
		v.dirtyScopes = v.dirtyScopes[:0]
		v.runScopeBuild(&v.ctx, 1, false)
		v.builtOnce = true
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

	// Collect still-dirty descendant scopes from v.dirtyScopes and sort by depth ascending so parent
	// scopes always rebuild before descendants even after ScopeID recycling.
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
}

func (v *View) runScopeBuild(c *Ctx, scID ScopeID, force bool) {
	ss := &v.scopes[scID]
	ss.dirty = false
	ss.readsViewport = false
	ss.readsScale = false
	ss.ctxReads = ss.ctxReads[:0]
	ss.ctxSubtreeReads = ss.ctxSubtreeReads[:0]
	ss.useCursor = 0
	ss.usePosOrd = 0
	ss.motionCursor = 0
	ss.motionPosOrd = 0
	ss.presenceCursor = 0
	ss.presencePosOrd = 0
	prevUnsubs := len(ss.unsubs)
	prevUses := len(ss.uses)
	prevMots := len(ss.motions)
	prevPres := len(ss.presences)
	if prevUnsubs|prevUses|prevMots|prevPres != 0 {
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
		for i := range ss.presences {
			ss.presences[i].used = false
		}
	}

	prevScope := c.curScope
	prevOrdBase := c.curScopeOrdBase
	prevForce := c.forceRebuild
	c.curScope = scID
	c.curScopeOrdBase = fnvMixByte(fnvMixU32(fnvOffset64, uint32(scID)), 0)
	c.forceRebuild = force

	v.pushParent(c, ss.node)
	if v.dev != nil {
		ctl.EnterDevParamBuild()
		ss.callBuilder(c)
		ctl.ExitDevParamBuild()
	} else {
		ss.callBuilder(c)
	}
	c.hasNextKey = false
	v.popParent(c)

	if prevUnsubs|prevUses|prevMots|prevPres != 0 || len(ss.unsubs)|len(ss.uses)|len(ss.motions)|len(ss.presences) != 0 {
		if len(ss.unsubs) > 0 || prevUnsubs > 0 {
			// Trim conditional State[T].Get subscriptions that were not read in this build.
			oldUnsubs := len(ss.unsubs)
			outUnsubs := ss.unsubs[:0]
			for i := range ss.unsubs {
				if ss.unsubs[i].used {
					outUnsubs = append(outUnsubs, ss.unsubs[i])
				} else if ss.unsubs[i].unsub != nil {
					ss.unsubs[i].unsub(v, scID)
				}
			}
			if len(outUnsubs) < oldUnsubs {
				clear(ss.unsubs[len(outUnsubs):oldUnsubs])
			}
			ss.unsubs = outUnsubs
		}

		if len(ss.uses) > 0 || prevUses > 0 {
			// Deterministically dispose unused Use[T] slots in this scope.
			oldUses := len(ss.uses)
			outUses := ss.uses[:0]
			for i := range ss.uses {
				if ss.uses[i].used {
					outUses = append(outUses, ss.uses[i])
				} else if ss.uses[i].dispose != nil {
					ss.uses[i].dispose()
				}
			}
			if len(outUses) < oldUses {
				clear(ss.uses[len(outUses):oldUses])
				if ss.useIndex != nil {
					clear(ss.useIndex)
					if len(outUses) > 8 {
						for i := range outUses {
							ss.useIndex[outUses[i].key] = i
						}
					} else {
						ss.useIndex = nil
					}
				}
			}
			ss.uses = outUses
		}

		if len(ss.motions) > 0 || prevMots > 0 {
			// Release unused motion tracks pinned to this scope.
			oldMots := len(ss.motions)
			outMots := ss.motions[:0]
			var releasedL1 bool
			var releasedAny bool
			for i := range ss.motions {
				if ss.motions[i].used {
					outMots = append(outMots, ss.motions[i])
				} else if ss.motions[i].track.IsValid() {
					if mot := v.surf.Motion(); mot != nil {
						if !releasedAny {
							releasedL1 = v.surf.LockL1()
							releasedAny = true
						}
						mot.Release(ss.motions[i].track)
					}
				}
			}
			if releasedAny {
				v.surf.UnlockL1(releasedL1)
			}
			if len(outMots) < oldMots {
				clear(ss.motions[len(outMots):oldMots])
				if ss.motionIndex != nil {
					clear(ss.motionIndex)
					if len(outMots) > 8 {
						for i := range outMots {
							ss.motionIndex[outMots[i].key] = i
						}
					} else {
						ss.motionIndex = nil
					}
				}
			}
			ss.motions = outMots
		}

		if len(ss.presences) > 0 || prevPres > 0 {
			// Release unused Presence slots pinned to this scope.
			oldPres := len(ss.presences)
			outPres := ss.presences[:0]
			var releasedPresL1 bool
			var releasedPresAny bool
			for i := range ss.presences {
				if ss.presences[i].used {
					outPres = append(outPres, ss.presences[i])
				} else {
					if ss.presences[i].childScope != 0 {
						v.setScopeExitingPresence(ss.presences[i].childScope, false)
					}
					if ss.presences[i].track.IsValid() {
						if mot := v.surf.Motion(); mot != nil {
							if !releasedPresAny {
								releasedPresL1 = v.surf.LockL1()
								releasedPresAny = true
							}
							mot.Release(ss.presences[i].track)
						}
					}
				}
			}
			if releasedPresAny {
				v.surf.UnlockL1(releasedPresL1)
			}
			if len(outPres) < oldPres {
				clear(ss.presences[len(outPres):oldPres])
				if ss.presenceIndex != nil {
					clear(ss.presenceIndex)
					if len(outPres) > 8 {
						for i := range outPres {
							ss.presenceIndex[outPres[i].key] = i
						}
					} else {
						ss.presenceIndex = nil
					}
				}
			}
			ss.presences = outPres
		}
	}

	v.markNodeDirty(ss.node, nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit)
	c.curScope = prevScope
	c.curScopeOrdBase = prevOrdBase
	c.forceRebuild = prevForce
	if scID == 1 {
		v.fullLayoutNeeded = true
	} else {
		v.rebuiltScopes = append(v.rebuiltScopes, scID)
		v.scopeLocalDirty = true
	}
	v.surf.NoteScopeRebuilt(uint32(scID), probe.ReasonDirtyScope)
	if v.dev != nil {
		v.devRecordScopeRebuild(scID)
	}
}

func (v *View) onLayout(s *engine.Surface, dirty input.DirtyScope) {
	if v == nil || v.detached.Load() {
		return
	}
	v.subLayoutNodes = 0
	v.subTextShapesCold = 0
	v.subTextShapeNS = 0
	v.enterFramePass()
	defer func() {
		if s != nil && s.ProbeEnabled() {
			s.AddLayoutSubCounters(v.subLayoutNodes, v.subTextShapesCold, v.subTextShapeNS)
		}
		v.exitFramePass()
	}()
	v.onLayoutGen++
	v.flushTextLeaves()
	v.layoutAll()
	for pass := 0; pass < 3; pass++ {
		if len(v.onLayoutNodes) == 0 || !v.dispatchOnLayoutHooks() {
			break
		}
		if !v.rebuildDirtyScopesInPlace() {
			break
		}
		v.flushTextLeaves()
		v.layoutAll()
		if pass == 2 && v.dev != nil && v.dispatchOnLayoutHooks() {
			v.emitDevWarning("layout_cycle", "warning",
				fmt.Sprintf("frame_cycle:%d", v.rootNode),
				"OnLayout state mutation exceeded 3 relayout passes in one frame",
				"avoid calling State.Set inside OnLayout without guarding unchanged bounds",
				v.rootNode, 0, "")
		}
	}
	if len(v.transitionNodes) > 0 || len(v.sharedPending) > 0 {
		v.syncLayoutTransitions()
	}
	v.viewportResized = false
	if v.dev != nil {
		v.applyDevPostLayout()
	}
}

func (v *View) enqueueDirtyScope(scope ScopeID) {
	if v == nil || v.detached.Load() || v.surf == nil || scope == 0 {
		return
	}
	v.surf.MarkScopeDirty(uint32(scope))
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

func (v *View) acquireStateColorSlot(st *State[Color]) (uint32, binding.TokenID, scene.ParamID) {
	if st == nil || v.surf == nil || v.surf.Bindings() == nil {
		return 0, 0, 0
	}
	if idx, ok := v.tokenMap[st]; ok && int(idx) < len(v.sharedTokens) && v.sharedTokens[idx].alive {
		sl := &v.sharedTokens[idx]
		sl.refs++
		return idx, sl.token, sl.param
	}
	var idx uint32
	if n := len(v.freeTokens); n > 0 {
		idx = v.freeTokens[n-1]
		v.freeTokens = v.freeTokens[:n-1]
	} else {
		idx = uint32(len(v.sharedTokens))
		v.sharedTokens = append(v.sharedTokens, sharedTokenSlot{})
		v.pendingMu.Lock()
		v.pendingTokQueued = append(v.pendingTokQueued, false)
		v.pendingMu.Unlock()
	}
	slot := &v.sharedTokens[idx]
	gen := slot.gen + 1
	if gen == 0 {
		gen = 1
	}
	premul := st.Peek().Premul()
	tok := v.surf.Bindings().AddColorToken(premul)
	var p scene.ParamID
	var bind binding.ColorBindingID
	if sc := v.surf.Scene(); sc != nil {
		if allocP, ok := sc.Params().Alloc(scene.ParamEntry{Color: premul}); ok {
			p = allocP
			bind = v.surf.Bindings().AddColorBinding(binding.ColorBindingSpec{
				Target: p,
				Base:   tok,
			})
		}
	}
	slot.alive = true
	slot.gen = gen
	slot.refs = 1
	slot.state = st
	slot.token = tok
	slot.param = p
	slot.bind = bind
	st.attachLeaf(v, packSlotGen(idx, gen), notifyColorLeaf)
	v.tokenMap[st] = idx
	return idx, tok, p
}

func (v *View) releaseStateColorSlot(idx uint32) {
	if idx == 0 || int(idx) >= len(v.sharedTokens) || !v.sharedTokens[idx].alive {
		return
	}
	slot := &v.sharedTokens[idx]
	slot.refs--
	if slot.refs > 0 {
		return
	}
	if slot.state != nil {
		slot.state.detachLeaf(v, packSlotGen(idx, slot.gen))
	}
	if v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			if slot.bind != 0 {
				tbl.FreeColorBinding(slot.bind)
			}
			if slot.token != 0 {
				tbl.FreeToken(slot.token)
			}
		}
		if sc := v.surf.Scene(); sc != nil && slot.param != 0 {
			sc.Params().Free(slot.param)
		}
	}
	if slot.state != nil {
		delete(v.tokenMap, slot.state)
	}
	gen := slot.gen
	*slot = sharedTokenSlot{gen: gen}
	v.freeTokens = append(v.freeTokens, idx)
}

func (v *View) releaseStateColorToken(st *State[Color]) {
	if st == nil {
		return
	}
	if idx, ok := v.tokenMap[st]; ok {
		v.releaseStateColorSlot(idx)
	}
}

func (v *View) acquireStateScalarSlot(st *State[float32]) (uint32, binding.ScalarID) {
	if st == nil || v.surf == nil || v.surf.Bindings() == nil {
		return 0, 0
	}
	if idx, ok := v.scalarMap[st]; ok && int(idx) < len(v.sharedScalars) && v.sharedScalars[idx].alive {
		v.sharedScalars[idx].refs++
		return idx, v.sharedScalars[idx].scalar
	}
	var idx uint32
	if n := len(v.freeScalars); n > 0 {
		idx = v.freeScalars[n-1]
		v.freeScalars = v.freeScalars[:n-1]
	} else {
		idx = uint32(len(v.sharedScalars))
		v.sharedScalars = append(v.sharedScalars, sharedScalarSlot{})
		v.pendingMu.Lock()
		v.pendingScQueued = append(v.pendingScQueued, false)
		v.pendingMu.Unlock()
	}
	slot := &v.sharedScalars[idx]
	gen := slot.gen + 1
	if gen == 0 {
		gen = 1
	}
	scID := v.surf.Bindings().AddScalar(st.Peek())
	slot.alive = true
	slot.gen = gen
	slot.refs = 1
	slot.state = st
	slot.scalar = scID
	st.attachLeaf(v, packSlotGen(idx, gen), notifyScalarLeaf)
	v.scalarMap[st] = idx
	return idx, scID
}

func (v *View) releaseStateScalarSlot(idx uint32) {
	if idx == 0 || int(idx) >= len(v.sharedScalars) || !v.sharedScalars[idx].alive {
		return
	}
	slot := &v.sharedScalars[idx]
	slot.refs--
	if slot.refs > 0 {
		return
	}
	if slot.state != nil {
		slot.state.detachLeaf(v, packSlotGen(idx, slot.gen))
	}
	if v.surf != nil && v.surf.Bindings() != nil && slot.scalar != 0 {
		v.surf.Bindings().FreeScalar(nil, slot.scalar)
	}
	if slot.state != nil {
		delete(v.scalarMap, slot.state)
	}
	gen := slot.gen
	*slot = sharedScalarSlot{gen: gen}
	v.freeScalars = append(v.freeScalars, idx)
}

func (v *View) releaseStateScalar(st *State[float32]) {
	if st == nil {
		return
	}
	if idx, ok := v.scalarMap[st]; ok {
		v.releaseStateScalarSlot(idx)
	}
}

func (v *View) enqueueColorToken(target uint64) {
	if v == nil || v.detached.Load() || v.surf == nil {
		return
	}
	idx := uint32(target)
	v.pendingMu.Lock()
	if int(idx) < len(v.pendingTokQueued) && !v.pendingTokQueued[idx] {
		v.pendingTokQueued[idx] = true
		v.pendingTokIDs = append(v.pendingTokIDs, target)
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(input.DirtyParam)
}

func (v *View) enqueueScalar(target uint64) {
	if v == nil || v.detached.Load() || v.surf == nil {
		return
	}
	idx := uint32(target)
	v.pendingMu.Lock()
	if int(idx) < len(v.pendingScQueued) && !v.pendingScQueued[idx] {
		v.pendingScQueued[idx] = true
		v.pendingScIDs = append(v.pendingScIDs, target)
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(input.DirtyParam | input.DirtyMotion)
}

func (v *View) enqueueText(target uint64) {
	if v == nil || v.detached.Load() || v.surf == nil || target == 0 {
		return
	}
	idx := uint32(target)
	v.pendingMu.Lock()
	if int(idx) < len(v.pendingTxtQueued) && !v.pendingTxtQueued[idx] {
		v.pendingTxtQueued[idx] = true
		v.pendingTxtSlots = append(v.pendingTxtSlots, target)
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(input.DirtyLayout | input.DirtyPaint)
}
