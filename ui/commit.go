package ui

import (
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

// commitSubtree walks a container/scope subtree, updating layers, static sibling
// ChunkID packing runs, and TextBlocks with zero allocations on steady updates.
func (v *View) commitSubtree(id NodeID, parentLayer scene.LayerID, ox, oy float32) {
	n := &v.nodes[id]
	cx := ox + n.rect[0]
	cy := oy + n.rect[1]

	// Ensure own layer if needed (or free obsolete layer if node no longer needs one).
	needsLayer := v.nodeNeedsLayer(n)
	sc := v.surf.Scene()
	var effLayer scene.LayerID
	var childOX, childOY float32

	if needsLayer {
		v.syncNodeLayer(id, parentLayer, cx, cy)
		effLayer = n.layer
		childOX, childOY = 0, 0
	} else {
		if n.layer != 0 {
			sc.Layers().Free(n.layer)
			n.layer = 0
		}
		if n.coldLayer != 0 {
			v.freeColdLayerBindingsOnly(&v.coldLayers[n.coldLayer])
		}
		effLayer = parentLayer
		childOX, childOY = cx, cy
	}

	// Emit this node's own outer shadow into parentLayer if node clips itself, then
	// pack unlayered consecutive siblings into shared ChunkID runs!
	// When parent has children, walk children packing static sibling runs.
	if n.firstChild == 0 {
		// Leaf node: if layered or standalone self chunk wasn't packed by parent, handle if root.
		if needsLayer || id == v.rootNode {
			v.primBuf = v.primBuf[:0]
			v.appendNodePrimitives(id, effLayer, childOX, childOY)
			v.syncSingleChunk(id, effLayer, n.zOrder)
		}
		if n.kind == nodeText {
			v.syncTextNode(id, effLayer, childOX, childOY)
		}
		n.dirty = 0
		return
	}

	// If this node has own primitives AND own layer, emit self primitives first in effLayer at (0,0).
	if needsLayer {
		v.primBuf = v.primBuf[:0]
		v.appendNodePrimitives(id, effLayer, 0, 0)
		v.syncSingleChunk(id, effLayer, n.zOrder-1)
	} else if id == v.rootNode && n.flags&nodeFlagHasBg != 0 {
		v.primBuf = v.primBuf[:0]
		v.appendNodePrimitives(id, effLayer, cx, cy)
		v.syncSingleChunk(id, effLayer, n.zOrder-1)
	}

	// Pack unlayered non-text siblings inside effLayer sharing scope into contiguous ChunkIDs.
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
			// Start new run if none active or scope differs.
			if runHead == 0 || cn.scope != runScope {
				flushRun()
				runHead = ch
				runScope = cn.scope
				runZ = cn.zOrder
			} else if cn.chunk != 0 {
				// Child became continuation of runHead; free its stale chunk cleanly.
				sc.FreeChunk(cn.chunk)
				cn.chunk = 0
			}
			v.appendNodePrimitives(ch, effLayer, childOX+cn.rect[0], childOY+cn.rect[1])
			cn.dirty = 0
		} else {
			flushRun()
			// Non-leaf or layered or text child handles its own subtree/chunk cleanly.
			if !chNeedsLayer && cn.kind != nodeText && cn.firstChild != 0 {
				// If container itself paints background/border/shadow without layer:
				if cn.hasVisualPaint() {
					v.primBuf = v.primBuf[:0]
					v.appendNodePrimitives(ch, effLayer, childOX+cn.rect[0], childOY+cn.rect[1])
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
			if runHead == 0 || cn.scope != runScope {
				flushRun()
				runHead = ch
				runScope = cn.scope
				runZ = cn.zOrder
			} else if cn.chunk != 0 {
				sc.FreeChunk(cn.chunk)
				cn.chunk = 0
			}
			v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1])
			cn.dirty = 0
		} else {
			flushRun()
			if !chNeedsLayer && cn.kind != nodeText && cn.firstChild != 0 {
				if cn.hasVisualPaint() {
					v.primBuf = v.primBuf[:0]
					v.appendNodePrimitives(ch, effLayer, ox+cn.rect[0], oy+cn.rect[1])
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

func (v *View) appendNodePrimitives(id NodeID, layer scene.LayerID, x, y float32) {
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

	// 1. Outer shadow (drawn before fill).
	if cp != nil && cp.shadow.Blur > 0 && !cp.shadow.Inset {
		sp, spRGBA, okLit := v.materializeColor(&cp.shadowRes, cp.shadow.Color, wasBuilt)
		if !okLit && sp == 0 {
			sp, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Color: cp.shadow.Color.Premul()})
			cp.shadowRes.param = sp
		} else if okLit && sp == 0 && spRGBA != 0 {
			sp, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Color: cp.shadow.Color.Premul()})
			cp.shadowRes.param = sp
		}
		if sp != 0 {
			v.primBuf = append(v.primBuf, scene.ShadowPrimitive(
				layer,
				x+cp.shadow.OffsetX, y+cp.shadow.OffsetY, w, h,
				cp.radii, cp.shadow.Blur, cp.shadow.Spread, sp,
			))
		}
	} else if cp != nil && cp.shadowRes.param != 0 {
		v.freeColorRes(&cp.shadowRes)
	}

	// 2. Background + Border.
	hasBg := n.flags&nodeFlagHasBg != 0 && (n.bgRGBA != 0 || (cp != nil && cp.bg.handle != 0))
	hasBorder := cp != nil && cp.border.active()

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
				fillParam, fillLitRGBA, _ = v.materializeColor(&cp.bgRes, cp.bg, wasBuilt)
			} else {
				fillLitRGBA = n.bgRGBA
				if wasBuilt && cp != nil && (cp.bgRes.param != 0 || cp.bgRes.bind != 0) {
					v.freeColorRes(&cp.bgRes)
				} else if !wasBuilt && cp != nil && cp.bgRes.param != 0 {
					fillParam = cp.bgRes.param
				}
			}
		} else if cp != nil && (cp.bgRes.param != 0 || cp.bgRes.bind != 0) {
			v.freeColorRes(&cp.bgRes)
		}

		var borderParam scene.ParamID
		if hasBorder {
			bp, _, okLit := v.materializeColor(&cp.borderRes, cp.border.Color, wasBuilt)
			if bp == 0 && okLit {
				bp, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Color: cp.border.Color.Premul()})
				cp.borderRes.param = bp
			}
			borderParam = bp
		} else if cp != nil && (cp.borderRes.param != 0 || cp.borderRes.bind != 0) {
			v.freeColorRes(&cp.borderRes)
		}

		if hasBorder && cp.border.Sides != [4]float32{} {
			if fillParam == 0 && hasBg {
				fillParam, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Color: cp.bg.Premul()})
				cp.bgRes.param = fillParam
			}
			var flags scene.PrimitiveFlags
			if squircle {
				flags |= scene.PrimFlagSquircle
			}
			v.primBuf = append(v.primBuf, scene.PerSideBorderRectPrimitive(
				layer, x, y, w, h, radii, cp.border.Sides, fillParam, borderParam, flags,
			))
		} else if hasBorder && cp.border.Style != 0 {
			if fillParam == 0 && hasBg {
				fillParam, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Color: cp.bg.Premul()})
				cp.bgRes.param = fillParam
			}
			var flags scene.PrimitiveFlags
			if squircle {
				flags |= scene.PrimFlagSquircle
			}
			v.primBuf = append(v.primBuf, scene.StyledBorderRectPrimitive(
				layer, x, y, w, h, radii, cp.border.Style,
				cp.border.Width, cp.border.DashPeriod, cp.border.DashLen, cp.border.DashPhase,
				fillParam, borderParam, flags,
			))
		} else if squircle {
			if fillParam == 0 && hasBg {
				fillParam, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Color: cp.bg.Premul()})
				cp.bgRes.param = fillParam
			}
			var bw float32
			if hasBorder {
				bw = cp.border.Width
			}
			v.primBuf = append(v.primBuf, scene.SquircleRectPrimitive(
				layer, x, y, w, h, radii, bw, fillParam, borderParam,
			))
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
		sp, _, okLit := v.materializeColor(&cp.shadowRes, cp.shadow.Color, wasBuilt)
		if sp == 0 && okLit {
			sp, _ = v.surf.Scene().Params().Alloc(scene.ParamEntry{Color: cp.shadow.Color.Premul()})
			cp.shadowRes.param = sp
		}
		if sp != 0 {
			v.primBuf = append(v.primBuf, scene.InsetShadowPrimitive(
				layer, x, y, w, h, cp.radii,
				cp.shadow.Blur, cp.shadow.Spread, cp.shadow.OffsetX, cp.shadow.OffsetY,
				sp, 0,
			))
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

// materializeColor realizes reactive Color into a retained ParamID + binding.ColorBindingID
// when col.handle != 0, reusing existing bindings whenever structural signature matches.
// When allowBuild is false (subtree did not rebuild this frame), any previously materialized
// ParamID is returned untouched without reading build-ephemeral colorScratch.
func (v *View) materializeColor(res *colorBindingRes, col Color, allowBuild bool) (param scene.ParamID, literalRGBA uint32, isLiteral bool) {
	if col.handle == 0 {
		if allowBuild && (res.param != 0 || res.bind != 0 || res.ownTok != 0 || res.baseSt != nil || res.mixSt != nil || res.scSt != nil) {
			v.freeColorRes(res)
		} else if !allowBuild && res.param != 0 {
			return res.param, 0, true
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

	switch expr.kind {
	case colorExprState:
		if expr.baseState == nil {
			return 0, col.PackRGBA8(), true
		}
		if res.param != 0 && res.baseSt == expr.baseState && res.mixSt == nil && res.scSt == nil && res.ownTok == 0 {
			return res.param, 0, false
		}
		v.freeColorRes(res)
		tok := v.acquireStateColorToken(expr.baseState)
		p, okAlloc := sc.Params().Alloc(scene.ParamEntry{Color: expr.baseState.Peek().Premul()})
		if !okAlloc {
			v.releaseStateColorToken(expr.baseState)
			return 0, col.PackRGBA8(), true
		}
		bind := tbl.AddColorBinding(binding.ColorBindingSpec{
			Target: p,
			Base:   tok,
		})
		*res = colorBindingRes{
			param:  p,
			bind:   bind,
			baseSt: expr.baseState,
			sig:    colorSig{active: true, baseTok: tok},
		}
		return p, 0, false

	case colorExprMix:
		var scSt *State[float32]
		var trk motion.TrackID
		var isConstScalar bool
		if fe, ok := v.ctx.floatExprAt(expr.floatExpr.handle); ok {
			switch fe.kind {
			case floatExprState:
				scSt = fe.state
			case floatExprTrack:
				trk = fe.track
			}
		} else {
			isConstScalar = true
		}
		if res.param != 0 && res.baseSt == expr.baseState && res.mixSt == expr.mixState &&
			res.scSt == scSt && res.sig.space == expr.space && res.sig.opMotion == trk &&
			expr.baseState != nil && expr.mixState != nil {
			if isConstScalar && res.scalar != 0 {
				tbl.SetScalar(res.scalar, expr.floatExpr.val)
			}
			return res.param, 0, false
		}
		v.freeColorRes(res)
		var baseTok, mixTok binding.TokenID
		var ownBaseTok, ownMixTok binding.TokenID
		if expr.baseState != nil {
			baseTok = v.acquireStateColorToken(expr.baseState)
		} else {
			ownBaseTok = tbl.AddColorToken(expr.baseLit)
			baseTok = ownBaseTok
		}
		if expr.mixState != nil {
			mixTok = v.acquireStateColorToken(expr.mixState)
		} else {
			ownMixTok = tbl.AddColorToken(expr.mixLit)
			mixTok = ownMixTok
		}
		var scID binding.ScalarID
		if scSt != nil {
			scID = v.acquireStateScalar(scSt)
		} else if trk.IsValid() {
			scID = tbl.AddScalarTrack(trk, expr.floatExpr.val)
		} else {
			scID = tbl.AddScalar(expr.floatExpr.val)
		}
		p, okAlloc := sc.Params().Alloc(scene.ParamEntry{Color: col.Premul()})
		if !okAlloc {
			if expr.baseState != nil {
				v.releaseStateColorToken(expr.baseState)
			} else if ownBaseTok != 0 {
				tbl.FreeToken(ownBaseTok)
			}
			if expr.mixState != nil {
				v.releaseStateColorToken(expr.mixState)
			} else if ownMixTok != 0 {
				tbl.FreeToken(ownMixTok)
			}
			if scSt != nil {
				v.releaseStateScalar(scSt)
			} else if scID != 0 {
				tbl.FreeScalar(nil, scID)
			}
			return 0, col.PackRGBA8(), true
		}
		bind := tbl.AddColorBinding(binding.ColorBindingSpec{
			Target:    p,
			Base:      baseTok,
			MixTarget: mixTok,
			Mix:       expr.space,
			MixScalar: scID,
		})
		*res = colorBindingRes{
			param:  p,
			bind:   bind,
			ownTok: ownBaseTok,
			mixTok: ownMixTok,
			baseSt: expr.baseState,
			mixSt:  expr.mixState,
			scalar: scID,
			scSt:   scSt,
			sig: colorSig{
				active:   true,
				baseTok:  baseTok,
				mixTok:   mixTok,
				space:    expr.space,
				scalar:   scID,
				opMotion: trk,
			},
		}
		return p, 0, false

	case colorExprAlpha:
		var opSt *State[float32]
		var opTrack motion.TrackID
		if fe, ok := v.ctx.floatExprAt(expr.floatExpr.handle); ok {
			switch fe.kind {
			case floatExprState:
				opSt = fe.state
			case floatExprTrack:
				opTrack = fe.track
			}
		}
		if res.param != 0 && res.baseSt == expr.alphaState && res.scSt == opSt && res.sig.opMotion == opTrack && expr.alphaState != nil {
			return res.param, 0, false
		}
		v.freeColorRes(res)
		var baseTok, ownTok binding.TokenID
		if expr.alphaState != nil {
			baseTok = v.acquireStateColorToken(expr.alphaState)
		} else {
			ownTok = tbl.AddColorToken(expr.baseLit)
			baseTok = ownTok
		}
		var opScalar binding.ScalarID
		if opSt != nil {
			opScalar = v.acquireStateScalar(opSt)
		}
		p, okAlloc := sc.Params().Alloc(scene.ParamEntry{Color: col.Premul()})
		if !okAlloc {
			if expr.alphaState != nil {
				v.releaseStateColorToken(expr.alphaState)
			} else if ownTok != 0 {
				tbl.FreeToken(ownTok)
			}
			if opSt != nil {
				v.releaseStateScalar(opSt)
			}
			return 0, col.PackRGBA8(), true
		}
		bind := tbl.AddColorBinding(binding.ColorBindingSpec{
			Target:        p,
			Base:          baseTok,
			OpacityScalar: opScalar,
			OpacityMotion: opTrack,
		})
		*res = colorBindingRes{
			param:  p,
			bind:   bind,
			ownTok: ownTok,
			baseSt: expr.alphaState,
			scalar: opScalar,
			scSt:   opSt,
			sig: colorSig{
				active:   true,
				baseTok:  baseTok,
				opScalar: opScalar,
				opMotion: opTrack,
			},
		}
		return p, 0, false
	}

	return 0, col.PackRGBA8(), true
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

	desc := scene.LayerDesc{
		Parent:     parentLayer,
		Flags:      flags,
		ZOrder:     n.zOrder,
		Opacity:    n.opacity,
		Transform:  scene.TranslateTransform(x, y),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: float64(n.rect[2]), H: float64(n.rect[3])},
		ClipRadii:  radii,
	}
	if cl != nil {
		desc.Blend = cl.blend
	}
	if n.coldPaint != 0 && !v.coldPaints[n.coldPaint].blur.Backdrop {
		desc.BlurRadius = v.coldPaints[n.coldPaint].blur.Radius
	}

	if n.layer == 0 {
		n.layer, _ = sc.Layers().Alloc(desc)
	} else {
		sc.Layers().Set(n.layer, desc)
	}
	if cl != nil && cl.has3D {
		sc.Layers().SetTransform3D(n.layer, cl.m3d)
	}

	if tbl == nil || cl == nil || !v.coldLayerHasBindings(cl) {
		if cl != nil && cl.layerBind != 0 {
			v.freeColdLayerBindingsOnly(cl)
		}
		return
	}

	if n.dirty&nodeDirtyBuild == 0 && cl.layerBind != 0 {
		tbl.SetLayerBase(cl.layerBind, x, y, cl.sx.val, cl.sy.val, cl.rot.val, n.opacity)
		tbl.SetLayerClip(cl.layerBind, cl.clip != ClipNone, flags, desc.ClipBounds, radii, 0)
		return
	}

	spec := binding.LayerBindingSpec{
		Target:        n.layer,
		BaseX:         x,
		BaseY:         y,
		BaseScaleX:    cl.sx.val,
		BaseScaleY:    cl.sy.val,
		BaseRot:       cl.rot.val,
		BaseOpacity:   n.opacity,
		HasClip:       cl.clip != ClipNone,
		ClipFlags:     flags,
		BaseClip:      desc.ClipBounds,
		BaseClipRadii: radii,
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
		tbl.SetLayerBase(cl.layerBind, x, y, cl.sx.val, cl.sy.val, cl.rot.val, n.opacity)
		tbl.SetLayerClip(cl.layerBind, cl.clip != ClipNone, flags, desc.ClipBounds, radii, 0)
		return
	}

	v.freeColdLayerBindingsOnly(cl)
	cl.lastSig = sig
	cl.layerBind = tbl.AddLayerBinding(spec)
	// Attach Tier-2 Links for StateFloat or Lerp expressions.
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerDX, cl.tx)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerDY, cl.ty)
	v.attachFloatLink(cl, cl.layerBind, binding.LinkLayerScale, cl.sx)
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
	fgParam, fgLit, isLit := v.materializeColor(&ct.colorRes, ct.color, n.dirty&nodeDirtyBuild != 0)
	needRecreate := ct.block == nil || ct.lastFgParam != fgParam || (fgParam == 0 && ct.lastInlineRGBA != fgLit)
	if needRecreate {
		if ct.block != nil {
			ct.block.Free()
		}
		spec := engine.TextBlockSpec{
			Layer:   layer,
			ZOrder:  n.zOrder,
			OriginX: ox,
			OriginY: oy,
			FgParam: fgParam,
			Params: text.Params{
				Text:  ct.str,
				Style: ct.style,
				Width: n.rect[2],
			},
			JoinedRuns: true,
		}
		if isLit && fgParam == 0 {
			spec.InlineRGBA = fgLit
		}
		ct.block = engine.NewTextBlock(v.surf, spec)
		ct.lastFgParam = fgParam
		ct.lastInlineRGBA = fgLit
		ct.dirty = true
	} else {
		ct.block.SetLayer(layer)
		ct.block.SetZOrder(n.zOrder)
		ct.block.SetOrigin(ox, oy)
		if fgParam != 0 && ct.color.handle == 0 {
			ct.block.SetForeground(ct.color.Premul())
		}
		ct.block.SetText(ct.str)
		ct.block.SetParams(text.Params{
			Text:  ct.str,
			Style: ct.style,
			Width: n.rect[2],
		})
	}
	ct.block.Sync()
	ct.dirty = false
}
