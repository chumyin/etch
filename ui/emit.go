package ui

import (
	"math"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/gfx/textbridge"
	"ekesti.dev/etch/internal/rt"
)

func (v *View) allocSegID() rt.SegmentID {
	v.nextSegID++
	if v.nextSegID == 0 {
		v.nextSegID = 1
	}
	return v.nextSegID
}

func (v *View) recordEmitDamage(r geom.RectF) {
	if v != nil && v.hasEmittedOnce && r.W > 0 && r.H > 0 {
		v.pendingEmitDamage = append(v.pendingEmitDamage, r)
	}
}

func (v *View) propagateEmitDirtyUp(id NodeID) {
	for p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		if pn := v.hdr(p); !pn.isAlive() || pn.Dirty&nodeDirtySubtreeEmit != 0 {
			break
		} else {
			pn.Dirty |= nodeDirtySubtreeEmit
		}
	}
}

func (v *View) clearEmitDirtyUpIfClean(id NodeID) {
	for p := v.hdr(id).Parent; p != 0 && int(p) < v.nodeLen(); p = v.hdr(p).Parent {
		pn := v.hdr(p)
		if pn.Dirty&nodeDirtySubtreeEmit == 0 {
			break
		}
		if pn.Dirty&nodeDirtyEmitSelf != 0 {
			break
		}
		anyDirty := false
		for ch := pn.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
			if v.hdr(ch).Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 {
				anyDirty = true
				break
			}
		}
		if anyDirty {
			break
		}
		pn.Dirty &^= nodeDirtySubtreeEmit
	}
}

func (v *View) clearSubtreeEmitDirty(id NodeID) {
	if id == 0 || int(id) >= v.nodeLen() {
		return
	}
	h := v.hdr(id)
	h.Flags |= nodeFlagEmitted
	h.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
	for ch := h.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		v.clearSubtreeEmitDirty(ch)
	}
}

func (v *View) resolvedTextResources() gpu.Resources {
	var res gpu.Resources
	if v.surf != nil {
		res = v.surf.ResolvedResources()
	}
	if v.textSys != nil {
		res.MaskAtlas, res.ShapeAtlas, res.ColorAtlas, res.AtlasLocker = textbridge.Atlases(v.textSys)
	}
	return res
}

type emitWalkState struct {
	txn               *rt.SceneTxn
	scale             float32
	repackEpoch       uint64
	accessOn          bool
	devOn             bool
	inExiting         bool
	inPassThrough     bool
	inPlaceOnly       bool
	chromeIdx         int
	dynamicXFDepth    int
	dynamicScaleDepth int
	animSegDepth      int
	curScrollID       NodeID
	curScrollBaseClip geom.RectF
}

func (v *View) ensureCurveTable() *scene.CurveTable {
	if v.svgCurveTbl == nil {
		v.svgCurveTbl = scene.NewCurveTable()
	}
	return v.svgCurveTbl
}

func (v *View) ensureChromeSegID(idx int) rt.SegmentID {
	for len(v.chromeSegIDs) <= idx {
		v.chromeSegIDs = append(v.chromeSegIDs, v.allocSegID())
	}
	return v.chromeSegIDs[idx]
}

func (v *View) flushChrome(w *emitWalkState, force bool) {
	if w.inPlaceOnly {
		return
	}
	if !force && !v.enc.SegmentHasContent() {
		return
	}
	segID := v.ensureChromeSegID(w.chromeIdx)
	w.chromeIdx++
	baseXF, baseClip := v.enc.OpenSegmentBase()
	v.enc.CommitSegment(segID, 0, 0, w.devOn, false, nil)
	w.txn.Order = append(w.txn.Order, rt.OrderEntry{
		ID:       segID,
		BaseXF:   baseXF,
		BaseClip: baseClip,
	})
}

func (v *View) resetDirtyTrackingLists() {
	for _, id := range v.dirtySegNodes {
		if id != 0 && int(id) < v.nodeLen() {
			v.hdr(id).Flags &^= nodeFlagDirtySeg
		}
	}
	v.dirtySegNodes = v.dirtySegNodes[:0]
	v.deletedSegIDs = v.deletedSegIDs[:0]
	v.orderEmitDirty = false
	v.nonLeafEmitDirty = false
}

func (v *View) syncCurveTableToTxn(txn *rt.SceneTxn) {
	if v.svgCurveTbl == nil {
		return
	}
	shapes := v.svgCurveTbl.Shapes()
	curveVer := v.svgCurveTbl.Version()
	if len(shapes) <= 1 && v.lastSentCurveVer == 0 {
		return
	}
	txn.CurveTableEpoch = curveVer
	if txn.FullReplace || curveVer != v.lastSentCurveVer {
		txn.HasCurveTable = true
		if len(shapes) > 1 {
			txn.CurveShapes = append(txn.CurveShapes, shapes...)
			txn.CurveSegs = append(txn.CurveSegs, v.svgCurveTbl.Segs()...)
			txn.CurveBands = append(txn.CurveBands, v.svgCurveTbl.Bands()...)
			txn.CurveIndices = append(txn.CurveIndices, v.svgCurveTbl.Indices()...)
		}
		v.lastSentCurveVer = curveVer
	}
}

func (v *View) compactCurveTableAfterCommit() bool {
	if v.svgCurveTbl == nil || !v.svgCurveTbl.NeedsCompactCheck() {
		return false
	}
	ws := v.surf.WorkScene()
	_, compacted := v.svgCurveTbl.CompactMarked(func(mark []bool) {
		for i := range ws.Items {
			it := ws.Items[i]
			if k, _, _ := scene.UnpackItemKind(it.Kind); k == scene.KindCurve {
				if id := int(math.Float32bits(it.Param[0])); id > 0 && id < len(mark) {
					mark[id] = true
				}
			}
		}
	})
	_ = v.svgCurveTbl.DrainDirty()
	return compacted
}

func resolveFgRGBA(vis *visualFacet) [4]float32 {
	if vis.HasFg {
		return vis.FgRGBA
	}
	return [4]float32{1, 1, 1, 1}
}

// emitSnapshot encodes View's retained UI tree directly into L1's SceneStore via a single
// unified SceneTxn + Encoder model. When only retained leaf/scope segments are dirty and
// frame order/shared transforms are unchanged, emitSceneWalk seeds directly at the dirty
// retained nodes in O(dirty); otherwise it walks from the root reusing clean segments in O(1).
func (v *View) emitSnapshot() {
	if v == nil || v.surf == nil || v.rootNode == 0 || int(v.rootNode) >= v.nodeLen() {
		return
	}
	vp := v.surf.DIPViewport()
	w, h, scale := float32(vp.W), float32(vp.H), v.surf.Scale()
	if scale <= 0 {
		scale = 1
	}
	var clearCol [4]float32
	opaque := false
	if !v.surf.Env().ShowsMaterial && v.vis(v.rootNode).HasBg {
		clearCol = v.vis(v.rootNode).BgRGBA
		opaque = clearCol[3] >= 0.999
	}
	accessOn := v.surf.AccessibilityOn()
	devOn := v.devEmitItemNodesActive()
	if v.dev != nil && v.dev.hasOverrides.Load() {
		v.applyDevOverridesBeforeLayout()
	}

	var repackEpoch uint64
	atlasRepacked := false
	if v.textSys != nil {
		textbridge.BeginFrame(v.textSys)
		repackEpoch = textbridge.RepackEpoch(v.textSys)
		if v.hasEmittedOnce && repackEpoch != v.lastAtlasRepackEpoch {
			v.invalidateRetainedSegmentsForAtlasRepack()
			v.lastAtlasRepackEpoch = repackEpoch
			v.nonLeafEmitDirty = true
			atlasRepacked = true
		}
	}

	fullDamage := !v.hasEmittedOnce || v.pendingFullDamage || atlasRepacked || vp != v.lastEmitVP || scale != v.lastEmitScale || clearCol != v.lastEmitClear || accessOn != v.lastEmitAccess
	inPlaceOnly := !fullDamage && !v.orderEmitDirty && !v.nonLeafEmitDirty &&
		len(v.deletedSegIDs) == 0 && len(v.dirtySegNodes) > 0 &&
		v.canEmitRetainedSeedsInPlace(scale, accessOn, devOn)

	// Unified bounded-retry emit loop handles both O(dirty) in-place updates and ordered tree
	// walks (plus automatic fallback if a dirty segment escapes retained leaf constraints,
	// triggers a mid-frame glyph/shape atlas repack, or triggers CurveTable compaction).
	curveCompacted := false
	for attempt := 0; attempt < 4; attempt++ {
		txn := v.surf.BeginScene()
		v.snapGen++
		txn.Gen = v.snapGen
		txn.LayoutWidth = w
		txn.LayoutHeight = h
		txn.Scale = scale
		txn.ClearColor = clearCol
		txn.Opaque = opaque
		txn.HasExplicitDamage = true
		txn.FullDamage = fullDamage
		txn.FullReplace = !inPlaceOnly && (!v.hasEmittedOnce || atlasRepacked || curveCompacted)
		txn.HasFocusState = true
		txn.FocusedNode = uint64(v.focusedNode)
		if v.focusedNode != 0 && v.nodeAlive(v.focusedNode) {
			txn.FocusedGen = v.hdr(v.focusedNode).Gen
		}
		txn.FocusVisible = v.focusVisible
		if !inPlaceOnly {
			txn.HasAccessFocus = accessOn
			if accessOn {
				txn.AccessFocus = uint64(v.focusedNode)
			}
			if len(v.deletedSegIDs) > 0 {
				txn.Deletes = append(txn.Deletes, v.deletedSegIDs...)
			}
		}
		if !fullDamage && len(v.pendingEmitDamage) > 0 {
			txn.DamageRects = append(txn.DamageRects, v.pendingEmitDamage...)
		}

		v.enc.BeginScene(txn, !inPlaceOnly)
		v.enc.SetCurveTable(v.ensureCurveTable())
		v.svgEmitCount = 0
		v.childScopeCounter = 0

		ws := emitWalkState{
			txn:         txn,
			scale:       scale,
			repackEpoch: repackEpoch,
			accessOn:    accessOn,
			devOn:       devOn,
			inPlaceOnly: inPlaceOnly,
		}

		var ok bool
		if inPlaceOnly {
			ok = v.emitDirtyRetainedSeeds(&ws)
		} else {
			vpRect := geom.RectF{W: float64(w), H: float64(h)}
			v.emitSubtreeZ(v.rootNode, &ws, 0, true, vpRect)

			// Emit floating portal nodes after normal content flow.
			v.syncPortalStack()
			for _, pe := range v.portalStack {
				if pe.node != 0 && int(pe.node) < v.nodeLen() && v.hdr(pe.node).isAlive() {
					v.emitSubtreeZ(pe.node, &ws, pe.zOrder, true, vpRect)
				}
			}

			v.flushChrome(&ws, len(txn.Order) == 0 && txn.StagedCount() == 0)
			if ws.chromeIdx < len(v.chromeSegIDs) {
				for _, id := range v.chromeSegIDs[ws.chromeIdx:] {
					txn.Deletes = append(txn.Deletes, id)
				}
				v.chromeSegIDs = v.chromeSegIDs[:ws.chromeIdx]
			}
			ok = true
		}

		atlasFull := v.textSys != nil && textbridge.Full(v.textSys)
		if !ok || (atlasFull && attempt < 2) {
			v.enc.EndScene()
			v.surf.AbortScene(txn)
			if atlasFull {
				textbridge.MakeRoom(v.textSys)
				v.invalidateRetainedSegmentsForAtlasRepack()
				repackEpoch = textbridge.RepackEpoch(v.textSys)
				v.lastAtlasRepackEpoch = repackEpoch
				fullDamage = true
				atlasRepacked = true
				v.nonLeafEmitDirty = true
			}
			if inPlaceOnly {
				inPlaceOnly = false
				if v.pendingFullDamage {
					fullDamage = true
				}
			}
			continue
		}

		v.enc.EndScene()
		v.syncCurveTableToTxn(txn)
		txn.Resources = v.resolvedTextResources()

		if inPlaceOnly {
			for _, id := range v.dirtySegNodes {
				if v.hdr(id).Kind == nodeScope {
					v.clearSubtreeEmitDirty(id)
				} else {
					v.hdr(id).Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
				}
			}
			for _, id := range v.dirtySegNodes {
				v.clearEmitDirtyUpIfClean(id)
			}
		} else {
			v.hasEmittedOnce = true
			v.lastEmitVP = vp
			v.lastEmitScale = scale
			v.lastEmitClear = clearCol
			v.lastEmitAccess = accessOn
		}

		v.pendingEmitDamage = v.pendingEmitDamage[:0]
		v.pendingFullDamage = false
		v.resetDirtyTrackingLists()
		v.surf.CommitScene(txn)
		if !curveCompacted && v.compactCurveTableAfterCommit() {
			curveCompacted = true
			inPlaceOnly = false
			fullDamage = true
			v.invalidateAllRetainedSegments()
			continue
		}
		if v.textSys != nil {
			textbridge.EndFrame(v.textSys)
			v.lastAtlasRepackEpoch = textbridge.RepackEpoch(v.textSys)
		}
		return
	}
}
