package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/motion"
)

func (v *View) onCommit(s *engine.Surface, dirty geom.DirtyScope) {
	if v == nil || v.detached.Load() || s == nil || s.Scene() == nil {
		return
	}
	// Flush direct State[Color] token and State[float32] scalar queues right before
	// binding.Table.Flush runs in engine.Surface.
	v.flushTokenAndScalarQueues()

	// If only GPU param/motion/paint updated cleanly without structural/layout changes, skip arena walk.
	if dirty&(geom.DirtyTree|geom.DirtyLayout) == 0 && v.rootNode != 0 && v.nodes[v.rootNode].dirty&nodeDirtyCommit == 0 {
		return
	}

	if v.rootNode == 0 || !v.nodes[v.rootNode].alive {
		return
	}
	v.commitSubtree(v.rootNode, 0, 0, 0)
}

func (v *View) flushTextLeaves() {
	v.pendingMu.Lock()
	nTxt := len(v.pendingTxtSlots)
	if nTxt > 0 {
		v.txtDrainBuf = append(v.txtDrainBuf[:0], v.pendingTxtSlots...)
		for _, target := range v.pendingTxtSlots {
			idx := uint32(target)
			if int(idx) < len(v.pendingTxtQueued) {
				v.pendingTxtQueued[idx] = false
			}
		}
		v.pendingTxtSlots = v.pendingTxtSlots[:0]
	}
	v.pendingMu.Unlock()

	if nTxt == 0 {
		return
	}
	for _, target := range v.txtDrainBuf {
		idx, gen := unpackSlotGen(target)
		if idx == 0 || int(idx) >= len(v.coldTexts) {
			continue
		}
		ct := &v.coldTexts[idx]
		if ct.gen != gen || ct.node == 0 || int(ct.node) >= len(v.nodes) {
			continue
		}
		n := &v.nodes[ct.node]
		if !n.alive || n.coldText != idx || ct.st == nil || ct.block == nil {
			continue
		}
		next := ct.st.Peek()
		if next == ct.str {
			continue
		}
		var oldW, oldH float32
		if l := ct.block.Layout(); l != nil {
			oldW, oldH = l.Width, l.Height
		}
		ct.str = next
		ct.block.SetText(next)
		ct.block.Sync()
		if l := ct.block.Layout(); l != nil && (l.Width != oldW || l.Height != oldH) {
			if n.size[0].Kind == SizeAuto || n.size[0].Kind == SizeHug || n.size[1].Kind == SizeAuto || n.size[1].Kind == SizeHug {
				n.dirty |= nodeDirtyLayout | nodeDirtyCommit
			}
		}
	}
}

func (v *View) flushTokenAndScalarQueues() {
	tbl := v.surf.Bindings()

	v.pendingMu.Lock()
	var nTok, nSc int
	if len(v.pendingTokIDs) > 0 {
		v.tokDrainBuf = append(v.tokDrainBuf[:0], v.pendingTokIDs...)
		for _, target := range v.pendingTokIDs {
			idx := uint32(target)
			if int(idx) < len(v.pendingTokQueued) {
				v.pendingTokQueued[idx] = false
			}
		}
		v.pendingTokIDs = v.pendingTokIDs[:0]
		nTok = len(v.tokDrainBuf)
	}
	if len(v.pendingScIDs) > 0 {
		v.scDrainBuf = append(v.scDrainBuf[:0], v.pendingScIDs...)
		for _, target := range v.pendingScIDs {
			idx := uint32(target)
			if int(idx) < len(v.pendingScQueued) {
				v.pendingScQueued[idx] = false
			}
		}
		v.pendingScIDs = v.pendingScIDs[:0]
		nSc = len(v.scDrainBuf)
	}
	v.pendingMu.Unlock()

	if tbl == nil {
		return
	}
	if nTok > 0 {
		for _, target := range v.tokDrainBuf {
			idx, gen := unpackSlotGen(target)
			if int(idx) < len(v.sharedTokens) {
				sl := &v.sharedTokens[idx]
				if sl.alive && sl.gen == gen && sl.state != nil {
					tbl.SetTokenColor(sl.token, sl.state.Peek().Premul())
				}
			}
		}
	}
	if nSc > 0 {
		for _, target := range v.scDrainBuf {
			idx, gen := unpackSlotGen(target)
			if int(idx) < len(v.sharedScalars) {
				sl := &v.sharedScalars[idx]
				if sl.alive && sl.gen == gen && sl.state != nil {
					tbl.SetScalar(sl.scalar, sl.state.Peek())
				}
			}
		}
	}
}

func (v *View) cleanupUnlayered(id NodeID) {
	n := &v.nodes[id]
	if n.layer != 0 {
		v.surf.Scene().Layers().Free(n.layer)
		n.layer = 0
	}
	if n.coldLayer != 0 {
		v.freeColdLayerBindingsOnly(&v.coldLayers[n.coldLayer])
	}
	if n.coldPaint != 0 && v.coldPaints[n.coldPaint].shadowChunk != 0 {
		v.surf.Scene().FreeChunk(v.coldPaints[n.coldPaint].shadowChunk)
		v.coldPaints[n.coldPaint].shadowChunk = 0
	}
}

func (v *View) syncExternalClippedShadow(id NodeID, parentLayer scene.LayerID, cx, cy float32, active bool) {
	n := &v.nodes[id]
	if n.coldPaint == 0 {
		return
	}
	cp := &v.coldPaints[n.coldPaint]
	sc := v.surf.Scene()
	if !active || n.rect[2] <= 0 || n.rect[3] <= 0 {
		if cp.shadowChunk != 0 {
			sc.FreeChunk(cp.shadowChunk)
			cp.shadowChunk = 0
		}
		return
	}
	v.primBuf = v.primBuf[:0]
	v.appendOuterShadowPrimitive(cp, parentLayer, cx, cy, n.rect[2], n.rect[3], n.dirty&nodeDirtyBuild != 0)
	if len(v.primBuf) == 0 {
		if cp.shadowChunk != 0 {
			sc.FreeChunk(cp.shadowChunk)
			cp.shadowChunk = 0
		}
		return
	}
	if cp.shadowChunk == 0 {
		cp.shadowChunk = sc.AllocChunk(parentLayer, n.zOrder, v.primBuf)
		return
	}
	sc.SetChunkLayer(cp.shadowChunk, parentLayer, n.zOrder)
	sc.UpdateChunk(cp.shadowChunk, v.primBuf)
}

func (v *View) minBgZForContainer(n *hotNode) int32 {
	bgZ := int32(-1)
	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		if z := v.nodes[ch].zOrder; z <= bgZ {
			bgZ = z - 1
		}
	}
	return bgZ
}

// commitSubtree walks a container/scope subtree, updating layers, static sibling
// ChunkID packing runs, and TextBlocks with zero allocations on steady updates.
func (v *View) commitSubtree(id NodeID, parentLayer scene.LayerID, ox, oy float32) {
	n := &v.nodes[id]
	cx := ox + n.rect[0]
	cy := oy + n.rect[1]

	needsLayer := v.nodeNeedsLayer(n)
	sc := v.surf.Scene()
	var effLayer scene.LayerID
	var childOX, childOY float32

	clippedOuterShadow := false
	if needsLayer {
		hasClip := n.coldLayer != 0 && v.coldLayers[n.coldLayer].clip != ClipNone
		hasOuterShadow := n.coldPaint != 0 && v.coldPaints[n.coldPaint].shadow.Blur > 0 && !v.coldPaints[n.coldPaint].shadow.Inset
		clippedOuterShadow = hasClip && hasOuterShadow
		if clippedOuterShadow {
			// Emit outer shadow into parentLayer BEFORE creating/placing child clip layer so it isn't clipped away.
			v.syncExternalClippedShadow(id, parentLayer, cx, cy, true)
		} else {
			v.syncExternalClippedShadow(id, parentLayer, cx, cy, false)
		}
		v.syncNodeLayer(id, parentLayer, cx, cy)
		effLayer = n.layer
		childOX, childOY = 0, 0
	} else {
		v.cleanupUnlayered(id)
		effLayer = parentLayer
		childOX, childOY = cx, cy
	}

	if n.firstChild == 0 {
		if needsLayer || id == v.rootNode || (n.kind == nodeText && n.hasVisualPaint()) {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitives(id, effLayer, childOX, childOY, clippedOuterShadow)
			z := n.zOrder
			if needsLayer {
				z = -1
			}
			v.syncSingleChunk(id, effLayer, z)
		}
		if n.kind == nodeText {
			v.syncTextNode(id, effLayer, childOX, childOY)
		}
		n.dirty = 0
		return
	}

	if needsLayer {
		v.primBuf = v.primBuf[:0]
		v.appendNodePrimitives(id, effLayer, 0, 0, clippedOuterShadow)
		v.syncSingleChunk(id, effLayer, v.minBgZForContainer(n))
	} else if id == v.rootNode && n.hasVisualPaint() {
		v.primBuf = v.primBuf[:0]
		v.appendNodePrimitives(id, effLayer, cx, cy, false)
		v.syncSingleChunk(id, effLayer, v.minBgZForContainer(n))
	}

	var runHead NodeID
	var runScope ScopeID
	var runZ int32
	v.primBuf = v.primBuf[:0]

	flushRun := func() {
		if runHead == 0 {
			return
		}
		if len(v.primBuf) > 0 {
			v.syncSingleChunk(runHead, effLayer, runZ)
		} else if v.nodes[runHead].chunk != 0 {
			sc.FreeChunk(v.nodes[runHead].chunk)
			v.nodes[runHead].chunk = 0
		}
		v.primBuf = v.primBuf[:0]
		runHead = 0
	}

	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		chNeedsLayer := v.nodeNeedsLayer(cn)
		isFlattenCandidate := !chNeedsLayer && cn.kind != nodeText && cn.firstChild == 0

		if isFlattenCandidate {
			v.cleanupUnlayered(ch)
			if runHead == 0 || cn.scope != runScope || cn.zOrder != runZ {
				flushRun()
				runHead = ch
				runScope = cn.scope
				runZ = cn.zOrder
			} else if cn.chunk != 0 {
				sc.FreeChunk(cn.chunk)
				cn.chunk = 0
			}
			v.appendNodePrimitives(ch, effLayer, childOX+cn.rect[0], childOY+cn.rect[1], false)
			cn.dirty = 0
		} else {
			flushRun()
			if !chNeedsLayer && cn.kind != nodeText && cn.firstChild != 0 {
				v.cleanupUnlayered(ch)
				if cn.hasVisualPaint() {
					v.primBuf = v.primBuf[:0]
					v.appendNodePrimitives(ch, effLayer, childOX+cn.rect[0], childOY+cn.rect[1], false)
					v.syncSingleChunk(ch, effLayer, cn.zOrder)
				} else if cn.chunk != 0 {
					sc.FreeChunk(cn.chunk)
					cn.chunk = 0
				}
				v.commitChildrenOnly(ch, effLayer, childOX+cn.rect[0], childOY+cn.rect[1])
				cn.dirty = 0
			} else {
				v.commitSubtree(ch, effLayer, childOX, childOY)
			}
		}
	}
	flushRun()
	n.dirty = 0
}

func (v *View) commitChildrenOnly(parent NodeID, effLayer scene.LayerID, ox, oy float32) {
	sc := v.surf.Scene()
	var runHead NodeID
	var runScope ScopeID
	var runZ int32
	v.primBuf = v.primBuf[:0]

	flushRun := func() {
		if runHead == 0 {
			return
		}
		if len(v.primBuf) > 0 {
			v.syncSingleChunk(runHead, effLayer, runZ)
		} else if v.nodes[runHead].chunk != 0 {
			sc.FreeChunk(v.nodes[runHead].chunk)
			v.nodes[runHead].chunk = 0
		}
		v.primBuf = v.primBuf[:0]
		runHead = 0
	}

	for ch := v.nodes[parent].firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		chNeedsLayer := v.nodeNeedsLayer(cn)
		if !chNeedsLayer && cn.kind != nodeText && cn.firstChild == 0 {
			v.cleanupUnlayered(ch)
			if runHead == 0 || cn.scope != runScope || cn.zOrder != runZ {
				flushRun()
				runHead = ch
				runScope = cn.scope
				runZ = cn.zOrder
			} else if cn.chunk != 0 {
				sc.FreeChunk(cn.chunk)
				cn.chunk = 0
			}
			v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], false)
			cn.dirty = 0
		} else {
			flushRun()
			if !chNeedsLayer && cn.kind != nodeText && cn.firstChild != 0 {
				v.cleanupUnlayered(ch)
				if cn.hasVisualPaint() {
					v.primBuf = v.primBuf[:0]
					v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1], false)
					v.syncSingleChunk(ch, effLayer, cn.zOrder)
				} else if cn.chunk != 0 {
					sc.FreeChunk(cn.chunk)
					cn.chunk = 0
				}
				v.commitChildrenOnly(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1])
				cn.dirty = 0
			} else {
				v.commitSubtree(ch, effLayer, ox, oy)
			}
		}
	}
	flushRun()
}

func (n *hotNode) hasVisualPaint() bool {
	return n.flags&nodeFlagHasBg != 0 || n.coldPaint != 0
}

func (v *View) nodeNeedsLayer(n *hotNode) bool {
	if n.opacity < 1 {
		return true
	}
	if n.coldLayer != 0 {
		cl := &v.coldLayers[n.coldLayer]
		if cl.clip != ClipNone || cl.isolate || cl.has3D ||
			cl.tx.handle != 0 || cl.tx.val != 0 ||
			cl.ty.handle != 0 || cl.ty.val != 0 ||
			cl.sx.handle != 0 || !almostEqual32(cl.sx.val, 1) ||
			cl.sy.handle != 0 || !almostEqual32(cl.sy.val, 1) ||
			cl.rot.handle != 0 || cl.rot.val != 0 ||
			cl.op.handle != 0 || !almostEqual32(cl.op.val, 1) {
			return true
		}
	}
	if n.coldPaint != 0 && v.coldPaints[n.coldPaint].blur.Radius > 0 && !v.coldPaints[n.coldPaint].blur.Backdrop {
		return true
	}
	return false
}

func (v *View) syncSingleChunk(owner NodeID, layer scene.LayerID, zOrder int32) {
	sc := v.surf.Scene()
	n := &v.nodes[owner]
	if len(v.primBuf) == 0 {
		if n.chunk != 0 {
			sc.FreeChunk(n.chunk)
			n.chunk = 0
		}
		return
	}
	if n.chunk == 0 {
		n.chunk = sc.AllocChunk(layer, zOrder, v.primBuf)
		return
	}
	sc.SetChunkLayer(n.chunk, layer, zOrder)
	sc.UpdateChunk(n.chunk, v.primBuf)
}

func colorResActive(res *colorBindingRes) bool {
	return res.param != 0 || res.bind != 0 || res.link != 0 || res.ownTok != 0 ||
		res.mixTok != 0 || res.baseSt != nil || res.mixSt != nil ||
		res.scSt != nil || res.opSt != nil || res.scalar != 0 || res.opSc != 0
}

func (v *View) materializeColorSlot(slot *uint32, col Color, allowBuild bool) (param scene.ParamID, literalRGBA uint32, isLiteral bool) {
	if col.handle == 0 {
		if *slot == 0 {
			return 0, col.PackRGBA8(), true
		}
		res := &v.colorBinds[*slot]
		if allowBuild && colorResActive(res) {
			v.freeColorBind(slot)
		} else if !allowBuild && res.param != 0 {
			return res.param, 0, !res.isInterned && !res.isSharedParam
		}
		return 0, col.PackRGBA8(), true
	}
	if !allowBuild {
		if *slot != 0 && v.colorBinds[*slot].param != 0 {
			return v.colorBinds[*slot].param, 0, false
		}
		return 0, col.PackRGBA8(), true
	}
	res := v.allocColorBind(slot)
	p, lit, isLit := v.materializeColor(res, col, true)
	if !colorResActive(res) {
		v.freeColorBind(slot)
	}
	return p, lit, isLit
}

func (v *View) appendOuterShadowPrimitive(cp *coldPaint, layer scene.LayerID, x, y, w, h float32, wasBuilt bool) {
	if cp == nil || !(cp.shadow.Blur > 0) || cp.shadow.Inset {
		return
	}
	sp, spRGBA, isLit := v.materializeColorSlot(&cp.shadowRes, cp.shadow.Color, wasBuilt)
	if !isLit && sp == 0 {
		spRGBA = cp.shadow.Color.PackRGBA8()
		isLit = true
	}
	if sp == 0 && spRGBA == 0 {
		return
	}
	pr := scene.ShadowPrimitive(
		layer,
		x+cp.shadow.OffsetX, y+cp.shadow.OffsetY, w, h,
		cp.radii, cp.shadow.Blur, cp.shadow.Spread, sp,
	)
	if sp == 0 {
		pr = pr.WithInlineColor(spRGBA)
	}
	v.primBuf = append(v.primBuf, pr)
}

func (v *View) appendNodePrimitives(id NodeID, layer scene.LayerID, x, y float32, skipOuterShadow bool) {
	n := &v.nodes[id]
	w, h := n.rect[2], n.rect[3]
	if w <= 0 || h <= 0 {
		return
	}
	if !n.hasVisualPaint() {
		return
	}
	var cp *coldPaint
	if n.coldPaint != 0 {
		cp = &v.coldPaints[n.coldPaint]
	}

	wasBuilt := n.dirty&nodeDirtyBuild != 0

	// Clean up shadow resources only when shadow is genuinely absent (NOT when shadow is Inset).
	if cp != nil && !(cp.shadow.Blur > 0) && cp.shadowRes != 0 {
		v.freeColorBind(&cp.shadowRes)
	}

	// 1. Outer shadow (drawn before fill, unless already placed outside clip layer).
	if !skipOuterShadow && cp != nil && cp.shadow.Blur > 0 && !cp.shadow.Inset {
		v.appendOuterShadowPrimitive(cp, layer, x, y, w, h, wasBuilt)
	}

	// 2. Background + Border.
	hasBg := n.flags&nodeFlagHasBg != 0 && (n.bgRGBA != 0 || (cp != nil && cp.bg.handle != 0))
	hasBorder := cp != nil && cp.border.active()

	if !hasBg && cp != nil && cp.bgRes != 0 {
		v.freeColorBind(&cp.bgRes)
	}
	if !hasBorder && cp != nil && cp.borderRes != 0 {
		v.freeColorBind(&cp.borderRes)
	}

	if hasBg || hasBorder {
		var radii [4]float32
		squircle := false
		if cp != nil {
			radii = cp.radii
			squircle = cp.squircle
		}

		var fillParam scene.ParamID
		var fillLitRGBA uint32
		if hasBg {
			if cp != nil && cp.bg.handle != 0 {
				fillParam, fillLitRGBA, _ = v.materializeColorSlot(&cp.bgRes, cp.bg, wasBuilt)
			} else {
				fillLitRGBA = n.bgRGBA
				if cp != nil && cp.bgRes != 0 {
					if wasBuilt {
						v.freeColorBind(&cp.bgRes)
					} else if v.colorBinds[cp.bgRes].param != 0 {
						fillParam = v.colorBinds[cp.bgRes].param
					}
				}
			}
		}

		var borderParam scene.ParamID
		if hasBorder {
			bp, _, okLit := v.materializeColorSlot(&cp.borderRes, cp.border.Color, wasBuilt)
			if bp == 0 && okLit {
				bp, _ = v.surf.Scene().Params().InternColor(cp.border.Color.Premul())
				if bp != 0 {
					res := v.allocColorBind(&cp.borderRes)
					res.param = bp
					res.isInterned = true
				}
			}
			borderParam = bp
		}

		if hasBorder && cp.border.Sides != [4]float32{} {
			var flags scene.PrimitiveFlags
			if squircle {
				flags |= scene.PrimFlagSquircle
			}
			pr := scene.PerSideBorderRectPrimitive(
				layer, x, y, w, h, radii, cp.border.Sides, fillParam, borderParam, flags,
			)
			if fillParam == 0 {
				pr = pr.WithInlineColor(fillLitRGBA)
			}
			v.primBuf = append(v.primBuf, pr)
		} else if hasBorder && cp.border.Style != 0 {
			var flags scene.PrimitiveFlags
			if squircle {
				flags |= scene.PrimFlagSquircle
			}
			pr := scene.StyledBorderRectPrimitive(
				layer, x, y, w, h, radii, cp.border.Style,
				cp.border.Width, cp.border.DashPeriod, cp.border.DashLen, cp.border.DashPhase,
				fillParam, borderParam, flags,
			)
			if fillParam == 0 {
				pr = pr.WithInlineColor(fillLitRGBA)
			}
			v.primBuf = append(v.primBuf, pr)
		} else if squircle {
			var bw float32
			if hasBorder {
				bw = cp.border.Width
			}
			if fillParam != 0 || borderParam != 0 || fillLitRGBA != 0 {
				pr := scene.SquircleRectPrimitive(
					layer, x, y, w, h, radii, bw, fillParam, borderParam,
				)
				if fillParam == 0 {
					pr = pr.WithInlineColor(fillLitRGBA)
				}
				v.primBuf = append(v.primBuf, pr)
			}
		} else if fillParam != 0 || borderParam != 0 {
			var bw float32
			if hasBorder {
				bw = cp.border.Width
			}
			if fillParam == 0 && fillLitRGBA != 0 {
				v.primBuf = append(v.primBuf, scene.InlineRectPrimitiveBorder(
					layer, x, y, w, h, radii, bw, fillLitRGBA, borderParam,
				))
			} else {
				v.primBuf = append(v.primBuf, scene.RectPrimitive(
					layer, x, y, w, h, radii, bw, fillParam, borderParam,
				))
			}
		} else if fillLitRGBA != 0 {
			v.primBuf = append(v.primBuf, scene.InlineRectPrimitive(
				layer, x, y, w, h, radii, 0, fillLitRGBA,
			))
		}
	}

	// 3. Inset shadow (drawn after fill).
	if cp != nil && cp.shadow.Blur > 0 && cp.shadow.Inset {
		sp, spRGBA, isLit := v.materializeColorSlot(&cp.shadowRes, cp.shadow.Color, wasBuilt)
		if !isLit && sp == 0 {
			spRGBA = cp.shadow.Color.PackRGBA8()
			isLit = true
		}
		if sp != 0 || spRGBA != 0 {
			pr := scene.InsetShadowPrimitive(
				layer, x, y, w, h, cp.radii,
				cp.shadow.Blur, cp.shadow.Spread, cp.shadow.OffsetX, cp.shadow.OffsetY,
				sp, 0,
			)
			if sp == 0 {
				pr = pr.WithInlineColor(spRGBA)
			}
			v.primBuf = append(v.primBuf, pr)
		}
	}

	// 4. Backdrop blur primitive.
	if cp != nil && cp.blur.Radius > 0 && cp.blur.Backdrop {
		if cp.blur.Progressive {
			v.primBuf = append(v.primBuf, scene.ProgressiveBackdropBlurPrimitive(
				layer, x, y, w, h, cp.radii, cp.blur.Radius, cp.blur.DirX, cp.blur.DirY, cp.blur.StartFrac, 0,
			))
		} else {
			v.primBuf = append(v.primBuf, scene.BackdropBlurPrimitive(
				layer, x, y, w, h, cp.radii, cp.blur.Radius,
			))
		}
	}
}

func (v *View) resolveFloatBinding(f Float) (st *State[float32], trk motion.TrackID, linkKind floatExprKind, linkA, linkB float32, okLink bool) {
	if f.handle == 0 {
		return nil, motion.TrackID{}, 0, 0, 0, false
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	if !ok {
		return nil, motion.TrackID{}, 0, 0, 0, false
	}
	switch fe.kind {
	case floatExprState:
		return fe.state, motion.TrackID{}, 0, 0, 0, false
	case floatExprTrack:
		return nil, fe.track, 0, 0, 0, false
	case floatExprLerp:
		return fe.tSt, fe.tTrk, fe.tKind, fe.a, fe.b, true
	}
	return nil, motion.TrackID{}, 0, 0, 0, false
}

// materializeColor realizes reactive Color into a retained ParamID + binding.ColorBindingID
// when col.handle != 0, reusing existing bindings whenever structural signature matches.
func (v *View) materializeColor(res *colorBindingRes, col Color, allowBuild bool) (param scene.ParamID, literalRGBA uint32, isLiteral bool) {
	if col.handle == 0 {
		if allowBuild && colorResActive(res) {
			v.freeColorRes(res)
		} else if !allowBuild && res.param != 0 {
			return res.param, 0, !res.isInterned && !res.isSharedParam
		}
		return 0, col.PackRGBA8(), true
	}
	if !allowBuild {
		if res.param != 0 {
			return res.param, 0, false
		}
		return 0, col.PackRGBA8(), true
	}
	expr, ok := v.ctx.colorExprAt(col.handle)
	if !ok {
		return 0, col.PackRGBA8(), true
	}

	sc := v.surf.Scene()
	tbl := v.surf.Bindings()

	if expr.kind == colorExprState {
		if expr.baseState == nil {
			return 0, col.PackRGBA8(), true
		}
		if res.param != 0 && res.isSharedParam && res.baseSt == expr.baseState && res.sig.kind == colorExprState {
			return res.param, 0, false
		}
		v.freeColorRes(res)
		_, p := v.acquireStateColorSlot(expr.baseState)
		if p == 0 {
			return 0, col.PackRGBA8(), true
		}
		*res = colorBindingRes{
			param:         p,
			baseSt:        expr.baseState,
			isSharedParam: true,
			sig:           colorSig{kind: colorExprState},
		}
		return p, 0, false
	}

	// Unified reactive Mix / Alpha / MixAlpha binding via ColorBindingSpec.
	hasMix := expr.kind == colorExprMix || expr.kind == colorExprMixAlpha
	mixSt, mixMot, _, _, _, _ := v.resolveFloatBinding(expr.mixFloat)
	opSt, opMot, opLinkKind, opLinkA, opLinkB, hasOpLink := v.resolveFloatBinding(expr.alphaFloat)

	mixVal := clamp01(expr.mixFloat.val)
	alphaVal := clamp01(expr.alphaFloat.val)
	wantAlphaScalar := expr.hasAlpha && !hasOpLink && opSt == nil && !opMot.IsValid() && alphaVal != 1
	litHash := hashColorPair(expr.baseLit, expr.mixLit)

	// Reuse existing ColorBindingID in place when expression shape matches!
	canReuseInPlace := res.param != 0 && !res.isSharedParam && !res.isInterned && res.bind != 0 &&
		res.sig.kind == expr.kind &&
		res.baseSt == expr.baseState &&
		res.mixSt == expr.mixState &&
		res.scSt == mixSt &&
		res.opSt == opSt &&
		res.sig.space == expr.space &&
		res.sig.hasMix == hasMix &&
		res.sig.mixMot == mixMot &&
		res.sig.opMotion == opMot &&
		res.sig.linkKind == opLinkKind &&
		res.sig.litHash == litHash &&
		(!hasOpLink || (res.sig.linkA == opLinkA && res.sig.linkB == opLinkB))

	if canReuseInPlace {
		if hasMix && mixSt == nil && !mixMot.IsValid() && res.scalar != 0 {
			tbl.SetScalar(res.scalar, mixVal)
		}
		if wantAlphaScalar && res.opSc != 0 {
			tbl.SetScalar(res.opSc, alphaVal)
		} else if !wantAlphaScalar && expr.hasAlpha && !hasOpLink && opSt == nil && !opMot.IsValid() && res.opSc != 0 {
			tbl.SetScalar(res.opSc, 1)
		}
		return res.param, 0, false
	}

	v.freeColorRes(res)

	var baseTok binding.TokenID
	if expr.baseState != nil {
		baseTok = v.acquireStateColorToken(expr.baseState)
	}
	var mixTok binding.TokenID
	if hasMix && expr.mixState != nil {
		mixTok = v.acquireStateColorToken(expr.mixState)
	}
	var mixScID, opScID binding.ScalarID
	var linkScSt *State[float32]
	if hasMix {
		if mixSt != nil {
			mixScID = v.acquireStateScalar(mixSt)
		} else if !mixMot.IsValid() {
			mixScID = tbl.AddScalar(mixVal)
		}
	}
	if opSt != nil && !hasOpLink {
		opScID = v.acquireStateScalar(opSt)
	} else if wantAlphaScalar {
		opScID = tbl.AddScalar(alphaVal)
	}

	p, okAlloc := sc.Params().Alloc(scene.ParamEntry{Color: col.Premul()})
	if !okAlloc {
		if expr.baseState != nil {
			v.releaseStateColorToken(expr.baseState)
		}
		if expr.mixState != nil {
			v.releaseStateColorToken(expr.mixState)
		}
		if mixSt != nil {
			v.releaseStateScalar(mixSt)
		} else if mixScID != 0 {
			tbl.FreeScalar(nil, mixScID)
		}
		if opSt != nil {
			v.releaseStateScalar(opSt)
		} else if opScID != 0 {
			tbl.FreeScalar(nil, opScID)
		}
		return 0, col.PackRGBA8(), true
	}

	spec := binding.ColorBindingSpec{
		Target:        p,
		Base:          baseTok,
		BaseColor:     expr.baseLit,
		MixTarget:     mixTok,
		MixColor:      expr.mixLit,
		HasMixColor:   hasMix && mixTok == 0,
		Mix:           expr.space,
		MixScalar:     mixScID,
		MixMotion:     mixMot,
		OpacityScalar: opScID,
		OpacityMotion: opMot,
	}
	bind := tbl.AddColorBinding(spec)

	var lk binding.LinkID
	if hasOpLink {
		ls := binding.LinkSpec{
			TargetKind: binding.LinkParamAlpha,
			ColorBind:  bind,
			InMin:      0,
			InMax:      1,
			OutMin:     opLinkA,
			OutMax:     opLinkB,
			Clamp:      true,
		}
		if opLinkKind == floatExprState && opSt != nil {
			ls.Scalar = v.acquireStateScalar(opSt)
			linkScSt = opSt
		} else if opLinkKind == floatExprTrack && opMot.IsValid() {
			ls.Motion = opMot
		}
		if ls.Scalar != 0 || ls.Motion.IsValid() {
			lk = tbl.AddLink(ls)
		}
	}

	*res = colorBindingRes{
		param:  p,
		bind:   bind,
		link:   lk,
		baseSt: expr.baseState,
		mixSt:  expr.mixState,
		scalar: mixScID,
		scSt:   mixSt,
		opSc:   opScID,
		opSt:   linkScSt,
		sig: colorSig{
			kind:     expr.kind,
			baseTok:  baseTok,
			mixTok:   mixTok,
			litHash:  litHash,
			space:    expr.space,
			scalar:   mixScID,
			opScalar: opScID,
			opMotion: opMot,
			mixMot:   mixMot,
			hasMix:   hasMix,
			linkKind: opLinkKind,
			linkA:    opLinkA,
			linkB:    opLinkB,
		},
	}
	if !hasOpLink && opSt != nil {
		res.opSt = opSt
	}
	return p, 0, false
}

func (v *View) syncNodeLayer(id NodeID, parentLayer scene.LayerID, x, y float32) {
	sc := v.surf.Scene()
	tbl := v.surf.Bindings()
	n := &v.nodes[id]

	flags := scene.LayerVisible | scene.LayerSnapOnSettle
	var radii [4]float32
	if n.coldPaint != 0 {
		cp := &v.coldPaints[n.coldPaint]
		radii = cp.radii
		if cp.squircle {
			flags |= scene.LayerClipSquircle
		}
	}
	var cl *coldLayer
	if n.coldLayer != 0 {
		cl = &v.coldLayers[n.coldLayer]
		switch cl.clip {
		case ClipRect:
			flags |= scene.LayerClipRect
		case ClipRounded:
			flags |= scene.LayerClipRounded
		case ClipSquircle:
			flags |= scene.LayerClipRounded | scene.LayerClipSquircle
		}
		if cl.isolate {
			flags |= scene.LayerIsolate
		}
	}

	txVal, tyVal := float32(0), float32(0)
	sxVal, syVal := float32(1), float32(1)
	rotVal := float32(0)
	if cl != nil {
		if cl.tx.handle == 0 {
			txVal = cl.tx.val
		}
		if cl.ty.handle == 0 {
			tyVal = cl.ty.val
		}
		if cl.sx.handle == 0 {
			sxVal = cl.sx.val
		}
		if cl.sy.handle == 0 {
			syVal = cl.sy.val
		}
		if cl.rot.handle == 0 {
			rotVal = cl.rot.val
		}
	}

	baseX := x + txVal
	baseY := y + tyVal
	baseOp := n.opacity
	if cl != nil && cl.op.handle != 0 {
		baseOp = 1
	}

	var tr scene.Transform2D
	if rotVal == 0 {
		tr = scene.Transform2D{sxVal, 0, 0, syVal, baseX, baseY}
	} else {
		sn, cs := math.Sincos(float64(rotVal))
		s32, c32 := float32(sn), float32(cs)
		tr = scene.Transform2D{c32 * sxVal, s32 * sxVal, -s32 * syVal, c32 * syVal, baseX, baseY}
	}
	descFlags := flags
	if tr == (scene.Transform2D{}) {
		descFlags |= scene.LayerExplicitTransform
	}

	desc := scene.LayerDesc{
		Parent:     parentLayer,
		Flags:      descFlags,
		ZOrder:     n.zOrder,
		Opacity:    baseOp,
		Transform:  tr,
		ClipBounds: geom.RectF{X: 0, Y: 0, W: float64(n.rect[2]), H: float64(n.rect[3])},
		ClipRadii:  radii,
	}
	if cl != nil {
		desc.Blend = cl.blend
	}
	if n.coldPaint != 0 && !v.coldPaints[n.coldPaint].blur.Backdrop {
		desc.BlurRadius = v.coldPaints[n.coldPaint].blur.Radius
	}

	hasBindings := tbl != nil && cl != nil && v.coldLayerHasBindings(cl)
	if n.layer == 0 {
		n.layer, _ = sc.Layers().Alloc(desc)
	} else if hasBindings && cl.layerBind != 0 {
		// Preserve live/settled LayerBinding Transform, Opacity, Clip, and LayerInMotion;
		// update only structural/non-binding layer attributes in place.
		if cur, ok := sc.Layers().Get(n.layer); ok {
			motionBit := cur.Flags & scene.LayerInMotion
			cur.Parent = parentLayer
			cur.ZOrder = n.zOrder
			cur.Blend = desc.Blend
			cur.BlurRadius = desc.BlurRadius
			cur.Flags = flags | motionBit
			if cur.Transform == (scene.Transform2D{}) {
				cur.Flags |= scene.LayerExplicitTransform
			}
			sc.Layers().Set(n.layer, cur)
		}
	} else {
		sc.Layers().Set(n.layer, desc)
	}

	if cl != nil && cl.has3D {
		sc.Layers().SetTransform3D(n.layer, cl.m3d)
	} else if n.layer != 0 {
		sc.Layers().ClearTransform3D(n.layer)
	}

	if !hasBindings {
		if cl != nil && cl.layerBind != 0 {
			v.freeColdLayerBindingsOnly(cl)
		}
		return
	}

	if n.dirty&nodeDirtyBuild == 0 && cl.layerBind != 0 {
		tbl.SetLayerBaseExact(cl.layerBind, baseX, baseY, sxVal, syVal, rotVal, baseOp)
		tbl.SetLayerClip(cl.layerBind, cl.clip != ClipNone, flags, desc.ClipBounds, radii, 0)
		return
	}

	spec := binding.LayerBindingSpec{
		Target:            n.layer,
		BaseX:             baseX,
		BaseY:             baseY,
		BaseScaleX:        sxVal,
		BaseScaleY:        syVal,
		ExplicitBaseScale: true,
		BaseRot:           rotVal,
		BaseOpacity:       baseOp,
		HasClip:           cl.clip != ClipNone,
		ClipFlags:         flags,
		BaseClip:          desc.ClipBounds,
		BaseClipRadii:     radii,
	}
	v.bindFloatAxis(cl.tx, &spec.TranslateX)
	v.bindFloatAxis(cl.ty, &spec.TranslateY)
	v.bindFloatAxis(cl.sx, &spec.ScaleX)
	v.bindFloatAxis(cl.sy, &spec.ScaleY)
	v.bindFloatAxis(cl.rot, &spec.Rotation)
	v.bindFloatAxis(cl.op, &spec.Opacity)

	hasLinks := v.floatUsesLink(cl.tx) || v.floatUsesLink(cl.ty) || v.floatUsesLink(cl.sx) || v.floatUsesLink(cl.sy) || v.floatUsesLink(cl.rot) || v.floatUsesLink(cl.op)
	sig := layerBindSig{
		tx: spec.TranslateX, ty: spec.TranslateY,
		sx: spec.ScaleX, sy: spec.ScaleY,
		rot: spec.Rotation, op: spec.Opacity,
		hasLinks: hasLinks,
	}
	if cl.layerBind != 0 && cl.lastSig == sig && !hasLinks {
		tbl.SetLayerBinding(cl.layerBind, spec)
		return
	}

	v.freeColdLayerBindingsOnly(cl)
	cl.lastSig = sig
	cl.layerBind = tbl.AddLayerBinding(spec)
	// Attach Tier-2 Links for StateFloat or Lerp expressions.
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerDX, cl.tx)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerDY, cl.ty)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerScaleX, cl.sx)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerScaleY, cl.sy)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerRot, cl.rot)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerOpacity, cl.op)
}

func (v *View) coldLayerHasBindings(cl *coldLayer) bool {
	return cl.tx.handle != 0 || cl.ty.handle != 0 || cl.sx.handle != 0 || cl.sy.handle != 0 || cl.rot.handle != 0 || cl.op.handle != 0
}

func (v *View) floatUsesLink(f Float) bool {
	if f.handle == 0 {
		return false
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	return ok && (fe.kind == floatExprState || fe.kind == floatExprLerp)
}

func (v *View) bindFloatAxis(f Float, outTrack *motion.TrackID) {
	if f.handle == 0 {
		return
	}
	if fe, ok := v.ctx.floatExprAt(f.handle); ok && fe.kind == floatExprTrack {
		*outTrack = fe.track
	}
}

func (v *View) attachFloatLink(cl *coldLayer, lb binding.LayerBindingID, kind binding.LinkTargetKind, f Float) {
	if f.handle == 0 || lb == 0 {
		return
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	if !ok {
		return
	}
	tbl := v.surf.Bindings()
	switch fe.kind {
	case floatExprState:
		if fe.state == nil {
			return
		}
		scID := v.acquireStateScalar(fe.state)
		cl.scalars = append(cl.scalars, scalarRefKey{state: fe.state})
		lk := tbl.AddLink(binding.LinkSpec{
			Scalar:     scID,
			TargetKind: kind,
			LayerBind:  lb,
			InMin:      0,
			InMax:      1,
			OutMin:     0,
			OutMax:     1,
		})
		cl.links = append(cl.links, lk)
	case floatExprLerp:
		ls := binding.LinkSpec{
			TargetKind: kind,
			LayerBind:  lb,
			InMin:      0,
			InMax:      1,
			OutMin:     fe.a,
			OutMax:     fe.b,
		}
		if fe.tKind == floatExprState && fe.tSt != nil {
			ls.Scalar = v.acquireStateScalar(fe.tSt)
			cl.scalars = append(cl.scalars, scalarRefKey{state: fe.tSt})
		} else if fe.tKind == floatExprTrack && fe.tTrk.IsValid() {
			ls.Motion = fe.tTrk
		} else {
			return
		}
		cl.links = append(cl.links, tbl.AddLink(ls))
	}
}

func (v *View) freeColdLayerBindingsOnly(cl *coldLayer) {
	if v.surf == nil {
		return
	}
	tbl := v.surf.Bindings()
	if tbl != nil {
		for _, lk := range cl.links {
			tbl.FreeLink(lk)
		}
		if cl.layerBind != 0 {
			tbl.FreeLayerBinding(cl.layerBind)
		}
		for _, sr := range cl.scalars {
			if sr.state != nil {
				v.releaseStateScalar(sr.state)
			}
		}
	}
	cl.links = cl.links[:0]
	cl.scalars = cl.scalars[:0]
	cl.layerBind = 0
	cl.lastSig = layerBindSig{}
}

func (v *View) syncTextNode(id NodeID, layer scene.LayerID, ox, oy float32) {
	n := &v.nodes[id]
	if n.coldText == 0 {
		return
	}
	ct := &v.coldTexts[n.coldText]
	fgParam, fgLit, _ := v.materializeColorSlot(&ct.colorRes, ct.color, n.dirty&nodeDirtyBuild != 0)
	maxW := ct.lastMaxW
	if maxW <= 0 {
		maxW = n.rect[2]
	}
	if ct.block == nil {
		spec := engine.TextBlockSpec{
			Layer:      layer,
			ZOrder:     n.zOrder,
			OriginX:    ox,
			OriginY:    oy,
			FgParam:    fgParam,
			InlineRGBA: fgLit,
			Params: text.Params{
				Text:  ct.str,
				Style: ct.style,
				Width: maxW,
			},
			JoinedRuns: true,
		}
		if fgParam != 0 {
			spec.InlineRGBA = 0
		}
		ct.block = engine.NewTextBlock(v.surf, spec)
		ct.lastFgParam = fgParam
		ct.lastInlineRGBA = fgLit
		ct.lastMaxW = maxW
		ct.dirty = false
	} else {
		ct.block.SetLayer(layer)
		ct.block.SetZOrder(n.zOrder)
		ct.block.SetOrigin(ox, oy)
		if fgParam != 0 {
			ct.block.SetColor(fgParam, 0)
		} else {
			ct.block.SetColor(0, fgLit)
		}
		ct.lastFgParam = fgParam
		ct.lastInlineRGBA = fgLit
		if ct.dirty || ct.block.Layout() == nil || ct.lastMaxW != maxW {
			ct.lastMaxW = maxW
			ct.block.SetParams(text.Params{
				Text:  ct.str,
				Style: ct.style,
				Width: maxW,
			})
			ct.dirty = false
		}
	}
	ct.block.Sync()
}
