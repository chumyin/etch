package ui

import (
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/canvas"
)

func (v *View) syncTextNode(id NodeID, layer scene.LayerID, ox, oy float32, sctx commitScrollCtx) {
	n := v.nodes.at(int(id))
	if n.coldText == 0 {
		return
	}
	var insets Edge
	if n.coldLayout != 0 || n.coldPaint != 0 {
		insets = v.nodeContentInsets(id, v.effectiveDir(id) == DirRTL)
		ox += insets.Left
		oy += insets.Top
	}
	sc := v.commitScale()
	ox = snapEdgeDIP(ox, sc)
	oy = snapEdgeDIP(oy, sc)
	ct := v.coldTexts.at(int(n.coldText))
	ex := v.coldTextExtraOf(ct)
	scrollRelX := sctx.relX + n.rect[0] + insets.Left
	scrollRelY := sctx.relY + n.rect[1] + insets.Top
	scrollW := n.rect[2]
	scrollH := n.rect[3]
	if ex != nil {
		ex.scrollAnc = sctx.scrollNode
		ex.scrollRelX = scrollRelX
		ex.scrollRelY = scrollRelY
		ex.scrollW = scrollW
		ex.scrollH = scrollH
		ex.scrollInvalid = sctx.invalid
	}
	fgParam, fgLit, _ := v.materializeColorSlot(&ct.colorRes, ct.color, n.dirty&nodeDirtyBuild != 0)
	if csp, cse := v.nodeStatePaint(id); csp != nil {
		if !csp.hasTrans && cse != nil && cse.look != 0 {
			v.freeColdStateLookBindings(cse)
		}
		if csp.hasTrans && cse != nil && cse.look != 0 && cspHasMask(csp, stateMaskFg) {
			if p := v.syncAnimatedStateColor(&cse.fgParam, &cse.fgBind, ct.color.Premul(), csp.fgRGBA, csp.masks, stateMaskFg, cse.look); p != 0 {
				fgParam = p
				fgLit = 0
			}
		} else {
			if cse != nil && cse.fgBind != 0 {
				v.syncAnimatedStateColor(&cse.fgParam, &cse.fgBind, [4]float32{}, [4]uint32{}, [4]uint8{}, 0, 0)
			}
			if stFg, okFg := resolveInstantStateFg(csp); okFg {
				fgLit = stFg
				fgParam = 0
			}
		}
	}
	rectW := max(n.rect[2]-insets.Left-insets.Right, 0)
	maxW := ct.lastMaxW
	if maxW <= 0 || (n.sizeKind(0) != SizeAuto && n.sizeKind(0) != SizeHug) ||
		(ct.hasMeas && rectW < maxW && (rectW < ct.lastMeasW-1e-3 || ct.lastMeasAvailW < maxW-1e-3)) {
		maxW = rectW
	}
	if rectW <= 0 && ct.hasMeas && ct.lastMeasW > 0 && v.textStyleEntry(ct).opts.Truncate != TruncateNone {
		maxW = 1e-3
	}
	winActive := ex != nil && ex.winActive
	var spans []canvas.TextColorSpan
	var bgSpans []canvas.TextBgSpan
	var decs []canvas.TextDecorationSpan
	if ex != nil {
		spans = ex.spans
		bgSpans = ex.bgSpans
		decs = ex.decs
	}
	var src *text.Source
	if ex != nil {
		src = ex.src
	}
	outlineCurves := sctx.hasZoomOrRotate && src == nil && len(ct.str) <= 2048
	if sctx.scrollNode != 0 && !sctx.invalid && !winActive &&
		(ct.block == nil || !ct.block.HasActiveOverlay()) &&
		v.isScrollRectOffscreen(sctx.scrollNode, scrollRelX, scrollRelY, scrollW, scrollH, sctx.vpW, sctx.vpH) {
		ex = v.allocColdTextExtra(ct)
		ex.scrollAnc = sctx.scrollNode
		ex.scrollRelX = scrollRelX
		ex.scrollRelY = scrollRelY
		ex.scrollW = scrollW
		ex.scrollH = scrollH
		ex.scrollInvalid = sctx.invalid
		if ct.block != nil {
			ct.block.SetLayer(layer)
			ct.block.SetZOrder(n.zOrder)
			ct.block.SetOrigin(ox, oy)
			ct.block.SetOutlineCurves(outlineCurves)
			if fgParam != 0 {
				ct.block.SetColor(fgParam, 0)
			} else {
				ct.block.SetColor(0, fgLit)
			}
			ct.lastFgParam = fgParam
			ct.lastInlineRGBA = fgLit
			ct.block.SetColorSpans(ex.spans)
			ct.block.SetBgSpans(ex.bgSpans)
			ct.block.SetDecorations(ex.decs)
			params := v.textParamsForCommit(id, ct, maxW)
			if src != nil {
				if ct.block.Source() != src {
					ct.block.SetSource(src)
				}
				if ct.lastMaxW != maxW || ct.block.Params() != params {
					v.subTextShapesCold++
					ct.lastMaxW = maxW
					var tShape time.Time
					if v.surf != nil && v.surf.ProbeEnabled() {
						tShape = time.Now()
					}
					ct.block.SetParams(params)
					if !tShape.IsZero() {
						v.subTextShapeNS += time.Since(tShape).Nanoseconds()
					}
				}
				if ct.dirty {
					ct.block.NotifySourceEdit()
				}
			} else {
				if ct.block.Source() != nil {
					ct.block.SetSource(nil)
				}
				if ct.dirty || ct.lastMaxW != maxW || ct.block.Params() != params || (!ct.block.HasContent() && ct.str != "") {
					v.subTextShapesCold++
					ct.lastMaxW = maxW
					var tShape time.Time
					if v.surf != nil && v.surf.ProbeEnabled() {
						tShape = time.Now()
					}
					ct.block.SetParams(params)
					if !tShape.IsZero() {
						v.subTextShapeNS += time.Since(tShape).Nanoseconds()
					}
				}
			}
			ct.dirty = false
			ct.block.ClearChunks()
		} else {
			ex.deferredLayer = layer
			ex.deferredOX = ox
			ex.deferredOY = oy
			ex.deferredOutline = outlineCurves
			ct.lastFgParam = fgParam
			ct.lastInlineRGBA = fgLit
			ct.lastMaxW = maxW
			ct.dirty = false
		}
		ex.deferredSync = true
		v.addDeferredText(n.coldText)
		return
	}
	if ct.block == nil {
		v.materializeTextBlock(id, ct, layer, n.zOrder, ox, oy, maxW, fgParam, fgLit, outlineCurves)
	} else {
		ct.block.SetLayer(layer)
		ct.block.SetZOrder(n.zOrder)
		ct.block.SetOrigin(ox, oy)
		ct.block.SetOutlineCurves(outlineCurves)
		if fgParam != 0 {
			ct.block.SetColor(fgParam, 0)
		} else {
			ct.block.SetColor(0, fgLit)
		}
		ct.lastFgParam = fgParam
		ct.lastInlineRGBA = fgLit
		ct.block.SetColorSpans(spans)
		ct.block.SetBgSpans(bgSpans)
		ct.block.SetDecorations(decs)
		params := v.textParamsForCommit(id, ct, maxW)
		if src != nil {
			if ct.block.Source() != src {
				ct.block.SetSource(src)
			}
			if ct.lastMaxW != maxW || ct.block.Params() != params {
				v.subTextShapesCold++
				ct.lastMaxW = maxW
				var tShape time.Time
				if v.surf != nil && v.surf.ProbeEnabled() {
					tShape = time.Now()
				}
				ct.block.SetParams(params)
				if !tShape.IsZero() {
					v.subTextShapeNS += time.Since(tShape).Nanoseconds()
				}
			}
			if ct.dirty {
				ct.block.NotifySourceEdit()
			}
		} else {
			if ct.block.Source() != nil {
				ct.block.SetSource(nil)
			}
			if ct.dirty || ct.lastMaxW != maxW || ct.block.Params() != params || (!ct.block.HasContent() && ct.str != "") {
				v.subTextShapesCold++
				ct.lastMaxW = maxW
				var tShape time.Time
				if v.surf != nil && v.surf.ProbeEnabled() {
					tShape = time.Now()
				}
				ct.block.SetParams(params)
				if !tShape.IsZero() {
					v.subTextShapeNS += time.Since(tShape).Nanoseconds()
				}
			}
		}
		ct.dirty = false
	}
	if ex != nil && (ex.deferredIdx != 0 || ex.deferredSync) {
		ex.deferredSync = false
		v.removeDeferredText(n.coldText)
	}
	v.updateTextVisibleWindowAt(n.coldText, ct, sctx.scrollNode, scrollRelX, scrollRelY, scrollW, scrollH, sctx.invalid, false)
	if ex != nil {
		if ex.hasSel {
			ct.block.SetSelParam(ex.selParam)
			ct.block.SetSelection(int(ex.selStart), int(ex.selEnd), int(ex.selEnd), false)
			ex.selApplied = true
		} else if ex.selApplied {
			ct.block.SetSelection(0, 0, 0, false)
			ex.selApplied = false
		}
	}
	ct.block.Sync()
}

func (v *View) textParamsForCommit(id NodeID, ct *coldText, maxW float32) text.Params {
	return v.textParamsFor(id, ct, maxW)
}

func (v *View) materializeTextBlock(id NodeID, ct *coldText, layer scene.LayerID, zOrder int32, ox, oy, maxW float32, fgParam scene.ParamID, fgLit uint32, outlineCurves bool) {
	params := v.textParamsForCommit(id, ct, maxW)
	ex := v.coldTextExtraOf(ct)
	var src *text.Source
	if ex != nil {
		src = ex.src
	}
	spec := canvas.TextBlockSpec{
		Layer:         layer,
		ZOrder:        zOrder,
		OriginX:       ox,
		OriginY:       oy,
		FgParam:       fgParam,
		InlineRGBA:    fgLit,
		Params:        params,
		Source:        src,
		JoinedRuns:    true,
		OutlineCurves: outlineCurves,
	}
	if fgParam != 0 {
		spec.InlineRGBA = 0
	}
	v.subTextShapesCold++
	var tShape time.Time
	if v.surf != nil && v.surf.ProbeEnabled() {
		tShape = time.Now()
	}
	if nPool := len(v.textBlockPool); nPool > 0 {
		tb := v.textBlockPool[nPool-1]
		v.textBlockPool[nPool-1] = nil
		v.textBlockPool = v.textBlockPool[:nPool-1]
		tb.Reinit(v.surf, spec)
		ct.block = tb
	} else {
		ct.block = canvas.NewTextBlock(v.surf, spec)
	}
	if !tShape.IsZero() {
		v.subTextShapeNS += time.Since(tShape).Nanoseconds()
	}
	if ex != nil {
		if len(ex.spans) > 0 {
			ct.block.SetColorSpans(ex.spans)
		}
		if len(ex.bgSpans) > 0 {
			ct.block.SetBgSpans(ex.bgSpans)
		}
		if len(ex.decs) > 0 {
			ct.block.SetDecorations(ex.decs)
		}
		if ex.hasSel {
			ct.block.SetSelParam(ex.selParam)
			ct.block.SetSelection(int(ex.selStart), int(ex.selEnd), int(ex.selEnd), false)
			ex.selApplied = true
		}
	}
	ct.lastFgParam = fgParam
	ct.lastInlineRGBA = fgLit
	ct.lastMaxW = maxW
	ct.dirty = false
}

func (v *View) nodeInvalidatesScrollWindow(n *hotNode) bool {
	if n.coldLayer != 0 {
		cl := v.coldLayers.at(int(n.coldLayer))
		if cl.has3D ||
			cl.tx.handle != 0 || cl.tx.val != 0 ||
			cl.ty.handle != 0 || cl.ty.val != 0 ||
			cl.sx.handle != 0 || !almostEqual32(cl.sx.val, 1) ||
			cl.sy.handle != 0 || !almostEqual32(cl.sy.val, 1) ||
			cl.rot.handle != 0 || cl.rot.val != 0 {
			return true
		}
	}
	if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).stickyIdx != 0 &&
		v.coldStickies[v.coldLayouts.at(int(n.coldLayout)).stickyIdx].flags&stickyActive != 0 {
		return true
	}
	return false
}

func (v *View) resolveScrollCtxForContainer(id NodeID) commitScrollCtx {
	var (
		scrollNode NodeID
		vpW        float32
		vpH        float32
		relX       float32
		relY       float32
		invalid    bool
		zoomRot    bool
	)
	cur := id
	for cur != 0 && int(cur) < v.nodes.len() {
		n := v.nodes.at(int(cur))
		if !zoomRot && v.nodeHasZoomOrRotate(n) {
			zoomRot = true
		}
		if v.isPortalNode(cur) {
			break
		}
		if scrollNode == 0 {
			if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).scrollIdx != 0 {
				scrollNode = cur
				vpW = n.rect[2]
				vpH = n.rect[3]
			} else {
				if v.nodeInvalidatesScrollWindow(n) {
					invalid = true
				}
				relX += n.rect[0]
				relY += n.rect[1]
			}
		}
		cur = n.parent
	}
	return commitScrollCtx{
		scrollNode:      scrollNode,
		vpW:             vpW,
		vpH:             vpH,
		relX:            relX,
		relY:            relY,
		invalid:         invalid,
		hasZoomOrRotate: zoomRot,
	}
}

func (v *View) floatExceedsScale(f Float, threshold float32) bool {
	if f.handle == 0 {
		return f.val > threshold
	}
	if fe, ok := v.ctx.floatExprAt(f.handle); ok {
		switch fe.kind {
		case floatExprLerp:
			return max(fe.a, fe.b) > threshold
		case floatExprState:
			return fe.state != nil && fe.state.Peek() > threshold
		case floatExprTrack:
			if v.surf != nil && v.surf.Motion() != nil {
				val, okV := v.surf.Motion().Value(fe.track)
				tgt, okT := v.surf.Motion().Target(fe.track)
				if (okV && val > threshold) || (okT && tgt > threshold) {
					return true
				}
			}
			return fe.val > threshold
		}
	}
	return f.val > threshold
}

func (v *View) floatNonZero(f Float) bool {
	if f.handle == 0 {
		return f.val != 0
	}
	if fe, ok := v.ctx.floatExprAt(f.handle); ok {
		switch fe.kind {
		case floatExprLerp:
			return fe.a != 0 || fe.b != 0
		case floatExprState:
			return fe.state != nil && fe.state.Peek() != 0
		case floatExprTrack:
			if v.surf != nil && v.surf.Motion() != nil {
				val, okV := v.surf.Motion().Value(fe.track)
				tgt, okT := v.surf.Motion().Target(fe.track)
				if (okV && val != 0) || (okT && tgt != 0) {
					return true
				}
			}
			return fe.val != 0
		}
	}
	return f.val != 0
}

func (v *View) nodeHasZoomOrRotate(n *hotNode) bool {
	if n == nil || n.coldLayer == 0 {
		return false
	}
	cl := v.coldLayers.at(int(n.coldLayer))
	if cl.has3D || v.floatNonZero(cl.rot) {
		return true
	}
	return v.floatExceedsScale(cl.sx, 1.05) || v.floatExceedsScale(cl.sy, 1.05)
}

func (v *View) addWindowedText(idx uint32) {
	if idx == 0 || int(idx) >= v.coldTexts.len() {
		return
	}
	ex := v.allocColdTextExtra(v.coldTexts.at(int(idx)))
	if ex.inWindowList {
		return
	}
	ex.inWindowList = true
	v.windowedTexts = append(v.windowedTexts, idx)
}

const scrollDeferOverscan = float32(256)

func (v *View) isScrollRectOffscreen(scrollNode NodeID, relX, relY, w, h, vpW, vpH float32) bool {
	if scrollNode == 0 || int(scrollNode) >= v.nodes.len() {
		return false
	}
	sn := v.nodes.at(int(scrollNode))
	if sn.coldLayout == 0 {
		return false
	}
	scIdx := v.coldLayouts.at(int(sn.coldLayout)).scrollIdx
	if scIdx == 0 {
		return false
	}
	axes := v.coldScrolls[scIdx].axes
	sx, sy := v.nodeScrollOffset(scrollNode)
	if axes&ScrollVertical != 0 && vpH > 0 {
		if relY+h < sy-scrollDeferOverscan || relY > sy+vpH+scrollDeferOverscan {
			return true
		}
	}
	if axes&ScrollHorizontal != 0 && vpW > 0 {
		if relX+w < sx-scrollDeferOverscan || relX > sx+vpW+scrollDeferOverscan {
			return true
		}
	}
	return false
}

func (v *View) addDeferredText(idx uint32) {
	if idx == 0 || int(idx) >= v.coldTexts.len() {
		return
	}
	ct := v.coldTexts.at(int(idx))
	ex := v.allocColdTextExtra(ct)
	if sn := ex.scrollAnc; sn != 0 && int(sn) < v.nodes.len() && v.nodes.at(int(sn)).coldLayout != 0 {
		if scIdx := v.coldLayouts.at(int(v.nodes.at(int(sn)).coldLayout)).scrollIdx; scIdx != 0 {
			v.coldScrolls[scIdx].deferredSyncPosValid = false
		}
	}
	if ex.deferredIdx != 0 {
		return
	}
	v.deferredTexts = append(v.deferredTexts, idx)
	ex.deferredIdx = uint32(len(v.deferredTexts))
}

func (v *View) removeDeferredTextAt(i int) {
	idx := v.deferredTexts[i]
	last := len(v.deferredTexts) - 1
	if i != last {
		moved := v.deferredTexts[last]
		v.deferredTexts[i] = moved
		if int(moved) < v.coldTexts.len() {
			if mex := v.coldTextExtraOf(v.coldTexts.at(int(moved))); mex != nil {
				mex.deferredIdx = uint32(i + 1)
			}
		}
	}
	v.deferredTexts = v.deferredTexts[:last]
	if int(idx) < v.coldTexts.len() {
		if ex := v.coldTextExtraOf(v.coldTexts.at(int(idx))); ex != nil {
			ex.deferredIdx = 0
		}
	}
}

func (v *View) removeDeferredText(idx uint32) {
	if idx == 0 || int(idx) >= v.coldTexts.len() {
		return
	}
	ex := v.coldTextExtraOf(v.coldTexts.at(int(idx)))
	if ex == nil {
		return
	}
	pos := int(ex.deferredIdx) - 1
	if pos < 0 || pos >= len(v.deferredTexts) || v.deferredTexts[pos] != idx {
		return
	}
	v.removeDeferredTextAt(pos)
}

func (v *View) syncDeferredTexts() {
	var moved [8]NodeID
	var movedSX [8]float32
	var movedSY [8]float32
	movedCount := 0
	var lastAnc NodeID
	var lastSX, lastSY float32
	var lastStatic bool

	for i := 0; i < len(v.deferredTexts); {
		idx := v.deferredTexts[i]
		if int(idx) >= v.coldTexts.len() {
			v.removeDeferredTextAt(i)
			continue
		}
		ct := v.coldTexts.at(int(idx))
		ex := v.coldTextExtraOf(ct)
		if ct.node == 0 || int(ct.node) >= v.nodes.len() || !v.nodes.at(int(ct.node)).isAlive() || v.nodes.at(int(ct.node)).coldText != idx || ex == nil || !ex.deferredSync {
			if ex != nil {
				ex.deferredSync = false
			}
			v.removeDeferredTextAt(i)
			continue
		}
		anc := ex.scrollAnc
		if anc == lastAnc && lastStatic {
			i++
			continue
		}
		aliveAnc := anc != 0 && int(anc) < v.nodes.len() && v.nodes.at(int(anc)).isAlive() && v.nodes.at(int(anc)).coldLayout != 0 && v.coldLayouts.at(int(v.nodes.at(int(anc)).coldLayout)).scrollIdx != 0
		if !aliveAnc || ex.scrollInvalid {
			ex.deferredSync = false
			v.removeDeferredTextAt(i)
			v.ensureDeferredTextSynced(idx, ct)
			continue
		}
		scIdx := v.coldLayouts.at(int(v.nodes.at(int(anc)).coldLayout)).scrollIdx
		cs := &v.coldScrolls[scIdx]
		var sx, sy float32
		if anc == lastAnc {
			sx, sy = lastSX, lastSY
		} else {
			sx, sy = v.nodeScrollOffset(anc)
			lastAnc = anc
			lastSX, lastSY = sx, sy
			lastStatic = cs.deferredSyncPosValid && sx == cs.deferredSyncSX && sy == cs.deferredSyncSY
			if lastStatic {
				i++
				continue
			}
			recorded := false
			for m := range movedCount {
				if moved[m] == anc {
					recorded = true
					break
				}
			}
			if !recorded && movedCount < len(moved) {
				moved[movedCount] = anc
				movedSX[movedCount] = sx
				movedSY[movedCount] = sy
				movedCount++
			}
		}
		vpW, vpH := v.nodes.at(int(anc)).rect[2], v.nodes.at(int(anc)).rect[3]
		off := (cs.axes&ScrollVertical != 0 && vpH > 0 && (ex.scrollRelY+ex.scrollH < sy-scrollDeferOverscan || ex.scrollRelY > sy+vpH+scrollDeferOverscan)) ||
			(cs.axes&ScrollHorizontal != 0 && vpW > 0 && (ex.scrollRelX+ex.scrollW < sx-scrollDeferOverscan || ex.scrollRelX > sx+vpW+scrollDeferOverscan))
		if off {
			i++
			continue
		}
		ex.deferredSync = false
		v.removeDeferredTextAt(i)
		v.ensureDeferredTextSynced(idx, ct)
	}
	for m := range movedCount {
		anc := moved[m]
		if int(anc) < v.nodes.len() && v.nodes.at(int(anc)).coldLayout != 0 {
			if scIdx := v.coldLayouts.at(int(v.nodes.at(int(anc)).coldLayout)).scrollIdx; scIdx != 0 {
				v.coldScrolls[scIdx].deferredSyncSX = movedSX[m]
				v.coldScrolls[scIdx].deferredSyncSY = movedSY[m]
				v.coldScrolls[scIdx].deferredSyncPosValid = true
			}
		}
	}
}

func (v *View) ensureDeferredTextSynced(idx uint32, ct *coldText) {
	ex := v.coldTextExtraOf(ct)
	if ct.block == nil {
		if ex == nil {
			return
		}
		v.materializeTextBlock(ct.node, ct, ex.deferredLayer, v.nodes.at(int(ct.node)).zOrder, ex.deferredOX, ex.deferredOY, ct.lastMaxW, ct.lastFgParam, ct.lastInlineRGBA, ex.deferredOutline)
	} else {
		var spans []canvas.TextColorSpan
		var bgSpans []canvas.TextBgSpan
		var decs []canvas.TextDecorationSpan
		if ex != nil {
			spans = ex.spans
			bgSpans = ex.bgSpans
			decs = ex.decs
		}
		ct.block.SetColorSpans(spans)
		ct.block.SetBgSpans(bgSpans)
		ct.block.SetDecorations(decs)
		if ct.dirty {
			ct.block.SetParams(v.textParamsForCommit(ct.node, ct, ct.lastMaxW))
			ct.dirty = false
		}
	}
	v.updateTextVisibleWindow(idx, ct, false)
	ct.block.Sync()
}

func (v *View) removeWindowedText(idx uint32) {
	if idx == 0 || int(idx) >= v.coldTexts.len() {
		return
	}
	ex := v.coldTextExtraOf(v.coldTexts.at(int(idx)))
	if ex == nil || !ex.inWindowList {
		return
	}
	ex.inWindowList = false
	for i, w := range v.windowedTexts {
		if w == idx {
			last := len(v.windowedTexts) - 1
			v.windowedTexts[i] = v.windowedTexts[last]
			v.windowedTexts = v.windowedTexts[:last]
			return
		}
	}
}

func (v *View) syncWindowedTexts(syncBlock bool) {
	for i := 0; i < len(v.windowedTexts); {
		idx := v.windowedTexts[i]
		if int(idx) >= v.coldTexts.len() {
			last := len(v.windowedTexts) - 1
			v.windowedTexts[i] = v.windowedTexts[last]
			v.windowedTexts = v.windowedTexts[:last]
			continue
		}
		ct := v.coldTexts.at(int(idx))
		ex := v.coldTextExtraOf(ct)
		if ct.node == 0 || int(ct.node) >= v.nodes.len() || !v.nodes.at(int(ct.node)).isAlive() || v.nodes.at(int(ct.node)).coldText != idx || ct.block == nil || ex == nil {
			if ex != nil {
				ex.winActive = false
				ex.inWindowList = false
			}
			last := len(v.windowedTexts) - 1
			v.windowedTexts[i] = v.windowedTexts[last]
			v.windowedTexts = v.windowedTexts[:last]
			continue
		}
		v.updateTextVisibleWindow(idx, ct, syncBlock)
		if len(v.windowedTexts) <= i || v.windowedTexts[i] != idx {
			continue
		}
		i++
	}
}

func (v *View) updateTextVisibleWindow(idx uint32, ct *coldText, syncBlock bool) {
	ex := v.coldTextExtraOf(ct)
	if ex == nil {
		return
	}
	v.updateTextVisibleWindowAt(idx, ct, ex.scrollAnc, ex.scrollRelX, ex.scrollRelY, ex.scrollW, ex.scrollH, ex.scrollInvalid, syncBlock)
}

func (v *View) updateTextVisibleWindowAt(idx uint32, ct *coldText, scrollAnc NodeID, scrollRelX, scrollRelY, scrollW, scrollH float32, scrollInvalid, syncBlock bool) {
	if ct == nil || ct.block == nil {
		return
	}
	disable := func() {
		ex := v.coldTextExtraOf(ct)
		if ex == nil {
			return
		}
		if ex.winActive {
			ex.winActive = false
			ct.block.SetVisibleWindow(0, 0)
			if syncBlock {
				ct.block.Sync()
			}
		}
		if ex.inWindowList {
			v.removeWindowedText(idx)
		}
	}
	if scrollAnc == 0 || scrollInvalid || int(scrollAnc) >= v.nodes.len() || !v.nodes.at(int(scrollAnc)).isAlive() {
		disable()
		return
	}
	vpH := v.nodes.at(int(scrollAnc)).rect[3]
	if vpH <= 0 {
		disable()
		return
	}
	if !ct.block.HasContent() {
		disable()
		return
	}
	_, blockH := ct.block.CachedSize()
	if blockH <= 0 {
		disable()
		return
	}
	overscan := min(max(vpH*0.20, 96), 192)
	if blockH <= vpH+2*overscan {
		disable()
		return
	}

	ex := v.allocColdTextExtra(ct)
	ex.scrollAnc = scrollAnc
	ex.scrollRelX = scrollRelX
	ex.scrollRelY = scrollRelY
	ex.scrollW = scrollW
	ex.scrollH = scrollH
	ex.scrollInvalid = scrollInvalid
	v.addWindowedText(idx)
	_, sy := v.nodeScrollOffset(scrollAnc)
	visY0 := sy - scrollRelY
	visY1 := visY0 + vpH
	hyst := overscan * 0.25
	needUpdate := !ex.winActive ||
		(visY0 < ex.winY0+hyst && ex.winY0 > 0) ||
		(visY1 > ex.winY1-hyst && ex.winY1 < blockH) ||
		ex.winY1 > blockH+overscan
	if !needUpdate {
		return
	}

	wantY0 := max(visY0-overscan, 0)
	wantY1 := min(visY1+overscan, blockH)
	if wantY1 <= wantY0 {
		wantY1 = wantY0 + 1
	}
	ex.winY0 = wantY0
	ex.winY1 = wantY1
	ex.winActive = true
	ct.block.SetVisibleWindow(wantY0, wantY1)
	if syncBlock {
		ct.block.Sync()
	}
}
