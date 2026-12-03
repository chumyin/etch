package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
)

func (v *View) syncTextNode(id NodeID, layer scene.LayerID, ox, oy float32, sctx commitScrollCtx) {
	n := &v.nodes[id]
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
	ct := &v.coldTexts[n.coldText]
	ct.scrollAnc = sctx.scrollNode
	ct.scrollRelY = sctx.relY + n.rect[1] + insets.Top
	ct.scrollInvalid = sctx.invalid
	fgParam, fgLit, _ := v.materializeColorSlot(&ct.colorRes, ct.color, n.dirty&nodeDirtyBuild != 0)
	maxW := ct.lastMaxW
	if maxW <= 0 {
		maxW = max(n.rect[2]-insets.Left-insets.Right, 0)
	}
	outlineCurves := sctx.hasZoomOrRotate && ct.src == nil && len(ct.str) <= 2048
	if ct.block == nil {
		params := v.textParamsFor(id, ct, maxW)
		var srcPtr *text.Source
		var srcVer uint64
		if ct.src != nil && ct.src.Source != nil {
			srcPtr = ct.src.Source
			srcVer = ct.src.Version()
		}
		spec := engine.TextBlockSpec{
			Layer:         layer,
			ZOrder:        n.zOrder,
			OriginX:       ox,
			OriginY:       oy,
			FgParam:       fgParam,
			InlineRGBA:    fgLit,
			Params:        params,
			Source:        srcPtr,
			JoinedRuns:    true,
			OutlineCurves: outlineCurves,
		}
		if fgParam != 0 {
			spec.InlineRGBA = 0
		}
		ct.block = engine.NewTextBlock(v.surf, spec)
		ct.lastFgParam = fgParam
		ct.lastInlineRGBA = fgLit
		ct.lastMaxW = maxW
		ct.lastParams = params
		ct.lastSrcVer = srcVer
		ct.dirty = false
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
		v.syncColdTextBlockSource(ct)
		params := v.textParamsFor(id, ct, maxW)
		if ct.dirty || ct.lastMaxW != maxW || ct.block.Params() != params || (ct.src == nil && !ct.block.HasContent() && ct.str != "") {
			ct.lastMaxW = maxW
			ct.lastParams = params
			ct.block.SetParams(params)
			ct.dirty = false
		} else if ct.dirty {
			ct.dirty = false
		}
	}
	v.updateTextVisibleWindow(n.coldText, ct, false)
	ct.block.Sync()
}

func (v *View) nodeInvalidatesScrollWindow(n *hotNode) bool {
	if n.coldLayer != 0 {
		cl := &v.coldLayers[n.coldLayer]
		if cl.has3D ||
			cl.tx.handle != 0 || cl.tx.val != 0 ||
			cl.ty.handle != 0 || cl.ty.val != 0 ||
			cl.sx.handle != 0 || !almostEqual32(cl.sx.val, 1) ||
			cl.sy.handle != 0 || !almostEqual32(cl.sy.val, 1) ||
			cl.rot.handle != 0 || cl.rot.val != 0 {
			return true
		}
	}
	if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].stickyIdx != 0 &&
		v.coldStickies[v.coldLayouts[n.coldLayout].stickyIdx].flags&stickyActive != 0 {
		return true
	}
	return false
}

func (v *View) resolveScrollCtxForContainer(id NodeID) commitScrollCtx {
	var (
		scrollNode NodeID
		vpH        float32
		relY       float32
		invalid    bool
		zoomRot    bool
	)
	cur := id
	for cur != 0 && int(cur) < len(v.nodes) {
		n := &v.nodes[cur]
		if !zoomRot && v.nodeHasZoomOrRotate(n) {
			zoomRot = true
		}
		if v.isPortalNode(cur) {
			break
		}
		if scrollNode == 0 {
			if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 && v.coldLayouts[n.coldLayout].scrollIdx != 0 {
				scrollNode = cur
				vpH = n.rect[3]
			} else {
				if v.nodeInvalidatesScrollWindow(n) {
					invalid = true
				}
				relY += n.rect[1]
			}
		}
		cur = n.parent
	}
	return commitScrollCtx{
		scrollNode:      scrollNode,
		vpH:             vpH,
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
	cl := &v.coldLayers[n.coldLayer]
	if cl.has3D || v.floatNonZero(cl.rot) {
		return true
	}
	return v.floatExceedsScale(cl.sx, 1.05) || v.floatExceedsScale(cl.sy, 1.05)
}

func (v *View) addWindowedText(idx uint32) {
	if idx == 0 || int(idx) >= len(v.coldTexts) || v.coldTexts[idx].inWindowList {
		return
	}
	v.coldTexts[idx].inWindowList = true
	v.windowedTexts = append(v.windowedTexts, idx)
}

func (v *View) removeWindowedText(idx uint32) {
	if idx == 0 || int(idx) >= len(v.coldTexts) || !v.coldTexts[idx].inWindowList {
		return
	}
	v.coldTexts[idx].inWindowList = false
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
		if int(idx) >= len(v.coldTexts) {
			last := len(v.windowedTexts) - 1
			v.windowedTexts[i] = v.windowedTexts[last]
			v.windowedTexts = v.windowedTexts[:last]
			continue
		}
		ct := &v.coldTexts[idx]
		if ct.node == 0 || int(ct.node) >= len(v.nodes) || !v.nodes[ct.node].isAlive() || v.nodes[ct.node].coldText != idx || ct.block == nil {
			ct.winActive = false
			ct.inWindowList = false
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
	if ct == nil || ct.block == nil {
		return
	}
	disable := func() {
		if ct.winActive {
			ct.winActive = false
			ct.block.SetVisibleWindow(0, 0)
			if syncBlock {
				ct.block.Sync()
			}
		}
		if ct.inWindowList {
			v.removeWindowedText(idx)
		}
	}
	if ct.scrollAnc == 0 || ct.scrollInvalid || int(ct.scrollAnc) >= len(v.nodes) || !v.nodes[ct.scrollAnc].isAlive() {
		disable()
		return
	}
	vpH := v.nodes[ct.scrollAnc].rect[3]
	if vpH <= 0 {
		disable()
		return
	}
	if !ct.block.HasContent() {
		disable()
		return
	}
	_, blockH := ct.block.Size()
	if blockH <= 0 {
		disable()
		return
	}
	overscan := max(vpH*0.5, 256)
	if blockH <= vpH+2*overscan {
		disable()
		return
	}

	v.addWindowedText(idx)
	_, sy := v.nodeScrollOffset(ct.scrollAnc)
	visY0 := sy - ct.scrollRelY
	visY1 := visY0 + vpH
	hyst := overscan * 0.25
	needUpdate := !ct.winActive ||
		(visY0 < ct.winY0+hyst && ct.winY0 > 0) ||
		(visY1 > ct.winY1-hyst && ct.winY1 < blockH) ||
		ct.winY1 > blockH+overscan
	if !needUpdate {
		return
	}

	wantY0 := max(visY0-overscan, 0)
	wantY1 := min(visY1+overscan, blockH)
	if wantY1 <= wantY0 {
		wantY1 = wantY0 + 1
	}
	ct.winY0 = wantY0
	ct.winY1 = wantY1
	ct.winActive = true
	ct.block.SetVisibleWindow(wantY0, wantY1)
	if syncBlock {
		ct.block.Sync()
	}
}
