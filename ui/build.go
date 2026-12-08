package ui

import (
	"fmt"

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
	v.rebuiltScopes = v.rebuiltScopes[:0]
	v.scopeLocalDirty = false

	// Drain dirty scopes from both State[T] goroutine writes and L1 Watch* bindings.
	if v.surf != nil {
		v.scopeDrainBuf = v.surf.DrainDirtyScopes(v.scopeDrainBuf)
		for _, rawID := range v.scopeDrainBuf {
			v.markScopeDirtyFlag(ScopeID(rawID))
		}
	}

	if !v.builtOnce || v.rootNode == 0 || !v.nodes.at(int(v.rootNode)).isAlive() {
		if v.rootNode == 0 {
			v.rootNode = v.allocNode(1, derivePathComparableKey(fnvOffset64, "root"), nodeScope)
		}
		*v.scopes.at(1) = scopeSlot{
			alive: true,
			dirty: true,
			depth: 0,
			node:  v.rootNode,
			fn:    v.rootFn,
			key:   v.nodes.at(int(v.rootNode)).key,
		}
		v.liveScopes = max(v.liveScopes, 1)
		v.nodes.at(int(v.rootNode)).ownedScope = 1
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
	if forceAll || v.scopes.at(1).dirty {
		v.runScopeBuild(&v.ctx, 1, forceAll)
	}

	// Collect still-dirty descendant scopes from v.dirtyScopes and sort by depth ascending so parent
	// scopes always rebuild before descendants even after ScopeID recycling.
	for len(v.dirtyScopes) > 0 {
		v.scopeRunBuf = v.scopeRunBuf[:0]
		for _, scID := range v.dirtyScopes {
			if scID < 2 || int(scID) >= v.scopes.len() {
				continue
			}
			ss := v.scopes.at(int(scID))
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
			curD := v.scopes.at(int(cur)).depth
			j := i - 1
			for j >= 0 && v.scopes.at(int(v.scopeRunBuf[j])).depth > curD {
				v.scopeRunBuf[j+1] = v.scopeRunBuf[j]
				j--
			}
			v.scopeRunBuf[j+1] = cur
		}

		for _, scID := range v.scopeRunBuf {
			ss := v.scopes.at(int(scID))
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
	ss := v.scopes.at(int(scID))
	ss.dirty = false
	ss.readsViewport = false
	ss.readsScale = false
	ss.ctxReads = ss.ctxReads[:0]
	ss.ctxSubtreeReads = ss.ctxSubtreeReads[:0]
	ss.useCursor = 0
	ss.motionCursor = 0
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
		}
	}

	prevScope := c.curScope
	prevForce := c.forceRebuild
	c.curScope = scID
	c.forceRebuild = force

	v.pushParent(c, ss.node)
	if v.dev != nil {
		ctl.EnterDevParamBuild()
		ss.callBuilder(c)
		ctl.ExitDevParamBuild()
	} else {
		ss.callBuilder(c)
	}
	v.popParent(c)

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
							releasedAny = true
						}
						mot.Release(ss.motions[i].track)
					}
				}
			}
			if releasedAny {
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

		}
	}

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
	if int(scope) >= v.scopes.len() || !v.scopes.at(int(scope)).alive {
		return false
	}
	subs := v.scopes.at(int(scope)).unsubs
	for i := range subs {
		if subs[i].ptr == ptr {
			subs[i].used = true
			return true
		}
	}
	return false
}

func (v *View) registerScopeUnsub(scope ScopeID, ptr uintptr, fn func(*View, ScopeID)) {
	if int(scope) < v.scopes.len() && v.scopes.at(int(scope)).alive {
		v.scopes.at(int(scope)).unsubs = append(v.scopes.at(int(scope)).unsubs, scopeSubSlot{
			ptr:   ptr,
			unsub: fn,
			used:  true,
		})
	}
}

