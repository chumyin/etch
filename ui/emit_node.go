package ui

import (
	"math"
	"slices"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/rt/hit"
)

func (v *View) flipParentAndRelRect(id NodeID, rect geom.RectF) (uint64, geom.RectF) {
	p := v.hdr(id).Parent
	for p != 0 && int(p) < v.nodeLen() {
		ph := v.hdr(p)
		if !ph.isAlive() {
			break
		}
		if v.vis(p).HasFLIP || v.sty(p).HasScroll || ph.Flags&nodeFlagPortal != 0 || ph.Kind == nodeScope || p == v.rootNode {
			pb := v.box(p)
			return uint64(p), geom.RectF{
				X: rect.X - float64(pb.AbsX),
				Y: rect.Y - float64(pb.AbsY),
				W: rect.W,
				H: rect.H,
			}
		}
		p = ph.Parent
	}
	return 0, rect
}

func rectIntersectClip(a, b geom.RectF) geom.RectF {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.W, b.X+b.W), min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{X: x0, Y: y0}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func (v *View) emitChildrenZ(id NodeID, ws *emitWalkState, effZ int32, hasClip bool, clip geom.RectF) bool {
	first := v.hdr(id).FirstChild
	if first == 0 {
		return false
	}
	childSkipped := false
	if _, hasNegZ := v.negZParents[id]; hasNegZ {
		var kids []NodeID
		for ch := first; ch != 0; ch = v.hdr(ch).NextSibling {
			if v.hdr(ch).Flags&nodeFlagPortal == 0 {
				kids = append(kids, ch)
			}
		}
		slices.SortStableFunc(kids, func(a, b NodeID) int { return int(v.hdr(a).ZOrder - v.hdr(b).ZOrder) })
		for _, ch := range kids {
			if v.emitSubtreeZ(ch, ws, effZ, hasClip, clip) {
				childSkipped = true
			}
		}
		return childSkipped
	}
	for ch := first; ch != 0; {
		hdr := v.hdr(ch)
		nxt := hdr.NextSibling
		if hdr.Flags&nodeFlagPortal == 0 {
			if hdr.Flags&nodeFlagDeferredLayout != 0 {
				childSkipped = true
			} else if v.emitSubtreeZ(ch, ws, effZ, hasClip, clip) {
				childSkipped = true
			}
		}
		ch = nxt
	}
	return childSkipped
}

func (v *View) emitSubtreeZ(id NodeID, ws *emitWalkState, minZ int32, hasClip bool, clip geom.RectF) (skipped bool) {
	if id == 0 || int(id) >= v.nodeLen() {
		return false
	}
	hdr := v.hdr(id)
	if !hdr.isAlive() || hdr.Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0 {
		if hdr.isAlive() {
			v.invalidateNodeRetainedSeg(id, ws)
		}
		return false
	}
	if hdr.Flags&nodeFlagDeferredLayout != 0 {
		return true
	}
	effZ := max(hdr.ZOrder, minZ)
	prevExiting := ws.inExiting
	exiting := prevExiting || hdr.Flags&nodeFlagExiting != 0
	prevPassThrough := ws.inPassThrough
	passThrough := prevPassThrough || hdr.Flags&nodeFlagPassThroughSubtree != 0
	noHit := exiting || passThrough
	box, st, vis := v.box(id), v.sty(id), v.vis(id)
	rect := geom.RectF{X: float64(box.AbsX), Y: float64(box.AbsY), W: float64(box.Rect[2]), H: float64(box.Rect[3])}

	ws.inPassThrough = passThrough
	handledLeaf, skLeaf := v.tryEmitRetainedLeaf(id, ws, hdr, box, st, vis, effZ, exiting, hasClip, clip)
	ws.inPassThrough = prevPassThrough
	if handledLeaf {
		return skLeaf
	}
	hdr.Flags |= nodeFlagEmitted
	hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf

	// 1. Optional Sticky L1 Transform Clamp + Transform (static 2D/3D, animated Float channels, or FLIP).
	pushedStickyXF := false
	if hdr.SparseMask&sparseSticky != 0 {
		if stickyOpts, okSticky := v.stickies[id]; okSticky {
			scrollID, hasX, offX, minDX, maxDX, hasY, offY, minDY, maxDY := v.resolveStickyClamp(id, stickyOpts)
			if scrollID != 0 && (hasX || hasY) {
				if sNode := v.scrolls[scrollID]; sNode != nil {
					sChX, sChY := ensureScrollChannels(v, scrollID, sNode)
					if (hasX && sChX.Valid()) || (hasY && sChY.Valid()) {
						pushedStickyXF = true
						parXFIdx := v.enc.CurrentTransform()
						sOX, sOY := v.scrollOffsetForLayout(scrollID)
						var initDX, initDY, fX, fY float32
						if hasX {
							initDX = min(max(sOX+offX, minDX), maxDX)
							fX = 1
						}
						if hasY {
							initDY = min(max(sOY+offY, minDY), maxDY)
							fY = 1
						}
						stickyT2 := scene.Transform2D{1, 0, 0, 1, initDX, initDY}
						sxfIdx := v.enc.PushLocalTransform2D(stickyT2, false)
						v.enc.PushDynamicScope(true, false)
						ws.dynamicXFDepth++
						v.enc.BindChannel(rt.ChannelBind{
							TargetKind:    rt.TargetTransform2D,
							HasSticky:     true,
							Channel:       sChX,
							ChannelY:      sChY,
							TargetSlot:    uint32(sxfIdx),
							ParentXF:      parXFIdx,
							BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0},
							FromScalar:    [4]float32{offX, minDX, maxDX, fX},
							ToScalar:      [4]float32{offY, minDY, maxDY, fY},
							Bounds:        rect,
							NodeID:        uint64(id),
						})
					}
				}
			}
		}
	}
	pushedXF := false
	pushedXF2 := false
	pushedDynamicXF := false
	pushedDynamicScale := false
	var xfIdx uint16
	var tr *transformNodeState
	if vis.HasTransform {
		tr = v.transforms[id]
	}
	var opCh rt.ChannelID
	opVal, hasOpCh := float32(1), false
	if tr != nil && tr.chOpacity.handle != 0 {
		if ch, val, ok := v.resolveFloatChannel(tr.chOpacity, &v.ctx); ok {
			opCh, opVal, hasOpCh = ch, val, true
		}
	}
	hasXF := tr != nil && (tr.hasMat4 || tr.tx != 0 || tr.ty != 0 || tr.hasScale || tr.hasRot || tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0)
	childHasClip, childClip := hasClip, clip
	if hasXF || vis.HasFLIP || pushedStickyXF {
		childHasClip = false
	} else if hasClip && !vis.HasExport && !st.HasScroll && hdr.Flags&(nodeFlagFloat|nodeFlagPortal|nodeFlagAnchor) == 0 && (!ws.accessOn || hdr.Flags&nodeFlagAccess == 0) && box.Rect[2] > 0 && box.Rect[3] > 0 {
		pw, ph := float64(max(box.Rect[2], box.ContentW)), float64(max(box.Rect[3], box.ContentH))
		pad := 8.0
		if vis.HasShadow {
			pad = 64.0
		}
		if rect.X+pw+pad <= clip.X || rect.X-pad >= clip.X+clip.W || rect.Y+ph+pad <= clip.Y || rect.Y-pad >= clip.Y+clip.H {
			return true
		}
	}
	if hasXF || vis.HasFLIP {
		pushedXF = true
		dmgRect := v.expandVisualDamageBounds(id, vis, rect)
		parXFIdx := v.enc.CurrentTransform()
		if tr != nil && tr.hasMat4 {
			m4 := tr.mat4
			if tr.hasOrigin {
				ox, oy := box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
				m4 = conjugateMat4Origin(m4, ox, oy)
			}
			xfIdx = v.enc.PushLocalTransformMat4(m4, false)
			ws.dynamicScaleDepth++
			pushedDynamicScale = true
			has2DOps := vis.HasFLIP || tr.tx != 0 || tr.ty != 0 || tr.hasScale || tr.hasRot ||
				tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0
			if has2DOps {
				if ws.dynamicXFDepth > 0 && parXFIdx != 0 {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform3D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, Bounds: dmgRect, NodeID: uint64(id)})
				}
				parXFIdx = xfIdx
				pushedXF2 = true
				t2, baseT2 := buildLocalTransform2D(tr, box)
				xf2 := v.enc.PushLocalTransform2D(t2, false)
				boundCh, boundScaleRot := v.bindTransformChannels(id, xf2, parXFIdx, baseT2, box, dmgRect, tr)
				_ = boundScaleRot
				if vis.HasFLIP {
					v.bindFLIPChannel(id, xf2, parXFIdx, t2, vis, dmgRect)
				} else if !boundCh && parXFIdx != 0 && ws.dynamicXFDepth > 0 {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xf2), ParentXF: parXFIdx, BaseTransform: t2, Bounds: dmgRect})
				}
				if boundCh || vis.HasFLIP {
					pushedDynamicXF = true
					ws.dynamicXFDepth++
					v.enc.PushDynamicScope(true, false)
				}
			} else if ws.dynamicXFDepth > 0 && parXFIdx != 0 {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform3D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, Bounds: dmgRect, NodeID: uint64(id)})
			}
		} else {
			t2, baseT2 := buildLocalTransform2D(tr, box)
			xfIdx = v.enc.PushLocalTransform2D(t2, false)
			boundCh, boundScaleRot := false, false
			if tr != nil {
				boundCh, boundScaleRot = v.bindTransformChannels(id, xfIdx, parXFIdx, baseT2, box, dmgRect, tr)
			}
			if boundScaleRot {
				pushedDynamicScale = true
				ws.dynamicScaleDepth++
			}
			if vis.HasFLIP {
				v.bindFLIPChannel(id, xfIdx, parXFIdx, t2, vis, dmgRect)
			} else if !boundCh && parXFIdx != 0 && ws.dynamicXFDepth > 0 {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, BaseTransform: t2, Bounds: dmgRect})
			}
			if boundCh || vis.HasFLIP {
				pushedDynamicXF = true
				ws.dynamicXFDepth++
				v.enc.PushDynamicScope(true, false)
			}
		}
	}

	// 2. Optional Layer Isolation / Blend / Mask / Effect / Filters / Backdrop / Export.
	in := v.nodeInteractIf(id)
	var fBlur, bdExtraBlur, bdProgStart float32
	var bdProgDir [2]float32
	var fCF, bdCF [4]float32
	var fHasCF, bdHasCF bool
	if hdr.SparseMask&sparseFilter != 0 {
		if flt, ok := v.filters[id]; ok {
			if len(flt.filters) > 0 {
				fBlur, _, _, fCF, fHasCF = resolveFilterChain(flt.filters)
			}
			if len(flt.backdrop) > 0 {
				bdExtraBlur, bdProgDir, bdProgStart, bdCF, bdHasCF = resolveFilterChain(flt.backdrop)
			}
		}
	}
	effBlur := fBlur
	effCF, hasEffCF := composeColorFilters(vis.ColorFilter, fCF, vis.HasColorFilter, fHasCF)
	mat, hasMat, matBlur, matCF, matHasCF, matTint, matHasTint := v.resolveMaterialEffects(id, hdr)
	effBackdropBlur := combineBlur(bdExtraBlur, matBlur)
	if matHasCF {
		bdCF, bdHasCF = composeColorFilters(bdCF, matCF, bdHasCF, true)
	}
	backdropActive := (effBackdropBlur > 0 || bdHasCF) && rect.W > 0 && rect.H > 0
	hoverOpacity := !noHit && in != nil && in.hasHover && in.hover.Style.mask&styleOpacity != 0
	leafSolidBorder := false
	if hasOpCh && vis.HasBorder {
		if b, ok := v.borders[id]; ok && b.active() && !b.Brush.Active() && (b.Position == BorderInside || b.Position == BorderOverlay) {
			sides := borderSidesOrUniform(b)
			leafSolidBorder = sides[0] == sides[1] && sides[1] == sides[2] && sides[2] == sides[3]
		}
	}
	leafOp := hasOpCh && (tr == nil || tr.chBorderOp.handle == 0) && !vis.Isolate && vis.Blend == BlendNormal && hdr.FirstChild == 0 && (!vis.HasBorder || leafSolidBorder) && !vis.HasShadow && !vis.HasBrush && !hasMat &&
		hdr.Kind != nodeText && v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil &&
		(vis.HasBg || leafSolidBorder) && effBlur <= 0 && !hasEffCF && !vis.HasExport && !backdropActive && !hoverOpacity
	pushedExport := vis.HasExport
	pushedEffectLayer := vis.Isolate || (!leafOp && ((vis.HasOpacity && vis.Opacity < 0.999) || hasOpCh || hoverOpacity)) || effBlur > 0 || hasEffCF
	anyOuterLayer := pushedExport || pushedEffectLayer

	if backdropActive {
		backdropBounds := rect
		curXF := v.enc.CurrentTransform()
		if curXF != 0 {
			if xf, okXF := v.enc.TransformAt(curXF); okXF {
				if pr, okP := scene.ProjectRectH(xf, rect); okP {
					backdropBounds = pr
				}
			}
		}
		v.enc.PushLayer(scene.LayerOp{
			Kind:          scene.LayerOpBackdrop,
			BlurRadius:    effBackdropBlur,
			EffectPad:     uint16(math.Ceil(float64(effBackdropBlur * 2))),
			ProgDir:       bdProgDir,
			ProgStartFrac: bdProgStart,
			Bounds:        backdropBounds,
		})
		if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 && curXF != 0 {
			v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
		}
		if anyOuterLayer {
			v.enc.PopLayer()
		}
	}
	projectLayerBounds := func() (geom.RectF, uint16) {
		lb := rect
		curXF := v.enc.CurrentTransform()
		if curXF != 0 && rect.W > 0 && rect.H > 0 {
			if xf, okXF := v.enc.TransformAt(curXF); okXF {
				if pr, okP := scene.ProjectRectH(xf, rect); okP {
					lb = pr
				}
			}
		}
		return lb, curXF
	}
	if pushedExport {
		layerBounds, _ := projectLayerBounds()
		v.enc.PushLayer(scene.LayerOp{
			Kind: scene.LayerOpExport, ExportOnly: vis.ExportOnly, ExportID: vis.ExportID, Opacity: 1, Bounds: layerBounds,
		})
	}
	if pushedEffectLayer {
		layerBounds, curXF := projectLayerBounds()
		initOpacity := vis.Opacity
		if hasOpCh {
			initOpacity = clamp01(opVal)
		} else if !vis.HasOpacity {
			initOpacity = 1
		}
		op := scene.LayerOp{
			Kind: scene.LayerOpPush, Blend: scene.BlendMode(vis.Blend),
			EffectPad: uint16(math.Ceil(float64(effBlur * 2))), Opacity: initOpacity, BlurRadius: effBlur, ColorFilter: effCF, Bounds: layerBounds,
		}
		v.enc.PushLayer(op)
		if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 {
			if curXF != 0 && rect.W > 0 && rect.H > 0 {
				v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
			}
			if hasOpCh && !leafOp {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetLayerOpacity, Channel: opCh, TargetSlot: uint32(opIdx), Bounds: layerBounds, NodeID: uint64(id)})
			} else if hoverOpacity {
				v.enc.BindChannel(makeHoverBind(rt.ChannelBind{
					TargetKind: rt.TargetLayerOpacity, TargetSlot: uint32(opIdx),
					NodeID: uint64(id), NodeGen: hdr.Gen,
					FromScalar: [4]float32{initOpacity}, ToScalar: [4]float32{clamp01(in.hover.Style.opacity)},
					Bounds: layerBounds,
				}, in.hover))
			}
		}
	}
	if backdropActive {
		extra0, rFl := rt.PackRadii4(vis.Radii)
		fl := rFl | cornerStyleFlags(hdr.CornerStyle)
		rx, ry, rw, rh := float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)
		if bdHasCF {
			bdBounds, curXF := projectLayerBounds()
			v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 1, ColorFilter: bdCF, Bounds: bdBounds})
			if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 && curXF != 0 {
				v.enc.AddLayerGeo(uint32(opIdx), curXF, rect)
			}
		}
		v.enc.EmitItem(scene.KindBackdrop, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), fl),
			[4]float32{rx, ry, rw, rh}, [4]float32{}, [4]float32{effBackdropBlur, bdProgDir[0], bdProgDir[1], bdProgStart}, extra0,
			[4]float32{rx, ry, rx + rw, ry + rh}, scene.BucketUnified)
		if bdHasCF {
			v.enc.PopLayer()
		}
		if !anyOuterLayer {
			v.enc.PopLayer()
		}
	}

	itemStartNode := v.enc.ItemCount()
	// 3. Node own outer chrome (outer drop shadows, Material, Fill, Brush, Border, Hover).
	v.emitBoxShadows(id, hdr, vis, rect, false)
	if hasMat {
		if mat.Kind == MaterialKindShader {
			v.emitMaterialShader(id, hdr, vis, rect, mat, ws.devOn)
		} else if matHasTint && matTint[3] > 0 && rect.W > 0 && rect.H > 0 {
			mtItem := v.enc.FillRectBorderFlags(rect, vis.Radii, matTint, 0, [4]float32{}, 0, scene.KindRect, cornerStyleFlags(hdr.CornerStyle), scene.BucketUnified)
			if ws.devOn && mtItem.Gen != 0 {
				v.enc.TagDevItem(mtItem.Slot, uint64(id))
			}
		}
	}
	var hoverBorder *Border
	if !noHit && in != nil && in.hasHover && in.hover.Style.mask&styleBorder != 0 {
		hoverBorder = &in.hover.Style.border
	}
	bgItem, borderItem := v.emitBoxSurface(id, hdr, vis, rect, leafOp, opVal, hoverBorder, ws.devOn)
	if bgItem.Gen != 0 && !vis.HasBrush && (vis.HasBg || vis.HasBorder) {
		col := vis.BgRGBA
		if !vis.HasBg {
			col = [4]float32{}
		}
		if leafOp {
			if vis.HasBg {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: opCh, ItemSlot: bgItem.Slot, ToColor: col, Bounds: rect})
			}
			if leafSolidBorder && borderItem.Gen != 0 {
				if b, ok := v.borders[id]; ok && b.active() {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetBorderColor, Channel: opCh, ItemSlot: borderItem.Slot, ToColor: b.Color.Premul(), Bounds: rect})
				}
			}
		} else if cb, ok := v.colorBinds[id]; ok && cb.bg.exprHandle() != 0 {
			if ch, fromC, toC, okCh := v.resolveColorChannel(cb.bg, &v.ctx); okCh {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: ch, ItemSlot: bgItem.Slot, FromColor: fromC, ToColor: toC, Bounds: rect})
			}
		}
	}

	if !noHit && in != nil && in.hasHover {
		if in.hover.Style.mask&styleBg != 0 && !vis.HasBrush && rect.W > 0 && rect.H > 0 {
			if bgItem.Gen == 0 {
				bgItem = v.enc.FillRectBorderFlags(rect, vis.Radii, [4]float32{}, 0, [4]float32{}, 0, scene.KindRect, cornerStyleFlags(hdr.CornerStyle), scene.BucketUnified)
				if ws.devOn && bgItem.Gen != 0 {
					v.enc.TagDevItem(bgItem.Slot, uint64(id))
				}
			}
			if bgItem.Gen != 0 {
				baseBg := [4]float32{}
				if vis.HasBg {
					baseBg = vis.BgRGBA
				}
				v.enc.BindChannel(makeHoverBind(rt.ChannelBind{TargetKind: rt.TargetParamColor, ItemSlot: bgItem.Slot, NodeID: uint64(id), NodeGen: hdr.Gen, FromColor: baseBg, ToColor: in.hover.Style.bg.Premul(), Bounds: rect}, in.hover))
			}
		}
		if hoverBorder != nil && borderItem.Gen != 0 {
			baseBorderCol := [4]float32{}
			if vis.HasBorder {
				if b, ok := v.borders[id]; ok && b.active() {
					baseBorderCol = b.Color.Premul()
				}
			}
			v.enc.BindChannel(makeHoverBind(rt.ChannelBind{TargetKind: rt.TargetBorderColor, ItemSlot: borderItem.Slot, NodeID: uint64(id), NodeGen: hdr.Gen, FromColor: baseBorderCol, ToColor: hoverBorder.Color.Premul(), Bounds: rect}, in.hover))
		}
	}
	bindBorderDynChannels := func(bItem rt.ItemHandle) {
		if exiting || bItem.Gen == 0 {
			return
		}
		if tr != nil {
			if tr.chRadius.handle != 0 && bItem.Slot != bgItem.Slot {
				if rCh, _, okR := v.resolveFloatChannel(tr.chRadius, &v.ctx); okR {
					dmg := v.expandVisualDamageBounds(id, vis, rect)
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetItemRadius, Channel: rCh, ItemSlot: bItem.Slot, NodeID: uint64(id), NodeGen: hdr.Gen, Bounds: dmg})
				}
			}
			if tr.chBorderW.handle != 0 {
				if bwCh, _, okBW := v.resolveFloatChannel(tr.chBorderW, &v.ctx); okBW {
					dmg := v.expandVisualDamageBounds(id, vis, rect)
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetBorderWidth, Channel: bwCh, ItemSlot: bItem.Slot, NodeID: uint64(id), NodeGen: hdr.Gen, Bounds: dmg})
				}
			}
			if tr.chBorderOp.handle != 0 && vis.HasBorder {
				if bopCh, _, okBO := v.resolveFloatChannel(tr.chBorderOp, &v.ctx); okBO {
					if b, ok := v.borders[id]; ok && b.active() {
						dmg := v.expandVisualDamageBounds(id, vis, rect)
						v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetBorderColor, Channel: bopCh, ItemSlot: bItem.Slot, NodeID: uint64(id), NodeGen: hdr.Gen, ToColor: b.Color.Premul(), Bounds: dmg})
					}
				}
			}
		}
	}
	if !exiting && tr != nil && tr.chRadius.handle != 0 && bgItem.Gen != 0 {
		if rCh, _, okR := v.resolveFloatChannel(tr.chRadius, &v.ctx); okR {
			dmg := v.expandVisualDamageBounds(id, vis, rect)
			v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetItemRadius, Channel: rCh, ItemSlot: bgItem.Slot, NodeID: uint64(id), NodeGen: hdr.Gen, Bounds: dmg})
		}
	}
	bindBorderDynChannels(borderItem)
	flipSize := !exiting && vis.HasFLIP && vis.FLIPFlags&rt.FLIPFlagSize != 0
	var chW, chH rt.ChannelID
	var okW, okH bool
	if !exiting && tr != nil && (tr.chW.handle != 0 || tr.chH.handle != 0) {
		chW, _, okW = v.resolveFloatChannel(tr.chW, &v.ctx)
		chH, _, okH = v.resolveFloatChannel(tr.chH, &v.ctx)
	}
	bindSizeFor := func(it rt.ItemHandle) {
		si := v.enc.ItemAt(it.Slot)
		if it.Gen == 0 || si == nil {
			return
		}
		cb := rt.ChannelBind{TargetKind: rt.TargetRectSize, NodeID: uint64(id), NodeGen: hdr.Gen, ItemSlot: it.Slot, Bounds: v.expandVisualDamageBounds(id, vis, rect)}
		if okW || okH {
			cb.Channel, cb.ChannelY = chW, chH
			cb.FromScalar = [4]float32{si.Geom[2] - float32(rect.W), si.Geom[3] - float32(rect.H)}
		} else {
			cb.FLIPKey, cb.FromScalar = vis.FLIPKey, [4]float32{si.Geom[2], si.Geom[3]}
		}
		v.enc.BindChannel(cb)
	}
	if !exiting && (okW || okH || flipSize) {
		bindSizeFor(bgItem)
		if borderItem.Gen != 0 && borderItem.Slot != bgItem.Slot {
			bindSizeFor(borderItem)
		}
	}

	// Register spatial Hit / Scroll regions BEFORE pushing this node's own border-inset
	// clip or scroll content transform so border pixels and HitSlop work cleanly.
	hitFlags := hit.NodeFlags(hdr.HitFlags)
	if hdr.ZOrder != 0 || minZ != 0 {
		hitFlags |= hit.FlagExplicitZ
	}
	if in != nil && in.hasInput && in.input.OnScroll != nil {
		hitFlags |= hit.FlagScrollHandler
	}
	var scrollChX, scrollChY rt.ChannelID
	var scrollNode *scrollNodeState
	if st.HasScroll {
		if scrollNode = v.scrolls[id]; scrollNode != nil {
			scrollChX, scrollChY = ensureScrollChannels(v, id, scrollNode)
			if !noHit {
				v.enc.AddHit(hit.Region{
					NodeID: uint64(id), Gen: hdr.Gen, Bounds: rect, Radii: vis.Radii, HitSlop: box.HitSlop,
					Cursor: hdr.Cursor, Flags: hitFlags | hit.FlagScrollable, ZOrder: effZ,
					ScrollChX: uint32(scrollChX), ScrollChY: uint32(scrollChY), HasHandler: in != nil,
				})
			}
		}
	} else if !noHit && (hitFlags != 0 || in != nil) {
		hasHandler := hdr.HitFlags&uint16(hit.FlagFocusable) != 0 || (in != nil && (in.hasInput || in.onClick != nil || in.onPointerDown != nil || in.onHover != nil || in.onKeyDown != nil || in.onFocus != nil || in.onBlur != nil))
		v.enc.AddHit(hit.Region{
			NodeID: uint64(id), Gen: hdr.Gen, Bounds: rect, Radii: vis.Radii, HitSlop: box.HitSlop,
			Cursor: hdr.Cursor, Flags: hitFlags, ZOrder: effZ, HasHandler: hasHandler,
		})
	}

	// 4. Optional Clip (explicit ClipMode or Scroll container viewport clip), inset shadows, Custom Draw, SVG/Image, Text.
	pushedClip := false
	pushedDynamicClip := false
	if hdr.ClipMode != ClipNone || st.HasScroll {
		pushedClip = true
		var clipFlags uint32
		radii := vis.Radii
		cx, cy, cw, ch := box.AbsX, box.AbsY, box.Rect[2], box.Rect[3]
		var bt, br, bb, bl float32
		if vis.HasBorder {
			if b, ok := v.borders[id]; ok && b.active() {
				if inward := borderInwardFactor(b.Position); inward > 0 {
					if b.Sides != ([4]float32{}) {
						bt, br, bb, bl = max(b.Sides[0], 0)*inward, max(b.Sides[1], 0)*inward, max(b.Sides[2], 0)*inward, max(b.Sides[3], 0)*inward
					} else if b.Width > 0 {
						wIn := b.Width * inward
						bt, br, bb, bl = wIn, wIn, wIn, wIn
					}
					cx, cy, cw, ch = cx+bl, cy+bt, max(cw-bl-br, 0), max(ch-bt-bb, 0)
				}
			}
		}
		var clipRadCh rt.ChannelID
		hasClipRadCh := false
		if hdr.ClipMode == ClipRect || (hdr.ClipMode == ClipNone && st.HasScroll) {
			radii = [4]float32{}
		} else {
			if !exiting && tr != nil && tr.chRadius.handle != 0 {
				clipRadCh, _, hasClipRadCh = v.resolveFloatChannel(tr.chRadius, &v.ctx)
			}
			if bl > 0 || bt > 0 || br > 0 || bb > 0 {
				radii = [4]float32{max(radii[0]-max(bl, bt), 0), max(radii[1]-max(br, bt), 0), max(radii[2]-max(br, bb), 0), max(radii[3]-max(bl, bb), 0)}
			}
			if hdr.CornerStyle == CornerContinuous {
				clipFlags |= uint32(scene.ClipFlagSquircle)
			} else if hdr.CornerStyle == CornerBevel {
				clipFlags |= uint32(scene.ClipFlagBevel)
			}
			if radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
				clipFlags |= uint32(scene.ClipFlagUniform)
			}
		}
		if flipSize || hasClipRadCh {
			pushedDynamicClip = true
			v.enc.PushDynamicScope(false, true)
		}
		clipIdx := v.enc.PushClipRect([4]float32{cx, cy, cw, ch}, radii, clipFlags)
		if flipSize && clipIdx >= 0 {
			v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetClipSize, TargetSlot: uint32(clipIdx), ParentXF: v.enc.CurrentTransform(), FLIPKey: vis.FLIPKey, FromScalar: [4]float32{cw, ch}, Bounds: rect})
		}
		if hasClipRadCh && clipIdx >= 0 {
			inset := max(max(bl, bt), max(br, bb))
			v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetClipRadius, Channel: clipRadCh, TargetSlot: uint32(clipIdx), ParentXF: v.enc.CurrentTransform(), FromScalar: [4]float32{inset}, Bounds: rect})
		}
	}

	v.emitBoxShadows(id, hdr, vis, rect, true)

	textItemStart, textItemEnd := uint32(0), uint32(0)
	if hdr.Kind == nodeText {
		if ws.devOn {
			v.enc.TagDevItemRange(itemStartNode, uint64(id))
			itemStartNode = v.enc.ItemCount()
		}
		var txtSkipped bool
		textItemStart, textItemEnd, txtSkipped = v.emitTextNode(id, ws, box, st, vis, childHasClip, childClip)
		if ws.devOn && v.enc.ItemCount() < itemStartNode {
			itemStartNode = 0
		}
		if txtSkipped {
			skipped = true
		}
		if textItemEnd > textItemStart {
			if cb, ok := v.colorBinds[id]; ok && cb.fg.exprHandle() != 0 {
				if ch, fromC, toC, okCh := v.resolveColorChannel(cb.fg, &v.ctx); okCh {
					for slot := textItemStart; slot < textItemEnd; slot++ {
						v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: ch, ItemSlot: slot, FromColor: fromC, ToColor: toC, Bounds: rect})
					}
				}
			}
			if !noHit && in != nil && in.hasHover && in.hover.Style.mask&styleFg != 0 {
				baseFg := resolveFgRGBA(vis)
				hoverFg := in.hover.Style.fg.Premul()
				for slot := textItemStart; slot < textItemEnd; slot++ {
					v.enc.BindChannel(makeHoverBind(rt.ChannelBind{
						TargetKind: rt.TargetParamColor, ItemSlot: slot,
						NodeID: uint64(id), NodeGen: hdr.Gen,
						FromColor: baseFg, ToColor: hoverFg, Bounds: rect,
					}, in.hover))
				}
			}
		}
	}
	ds := v.draws[id]
	if ds != nil && ds.fn != nil {
		ds.fn(v.prepareCanvas(), rect)
	}
	if im := v.images[id]; im != nil {
		v.emitImageNode(id, rect, im)
	}
	if sv := v.svgs[id]; sv != nil {
		svgStart, svgEnd := v.emitSVGNode(rect, sv)
		if svgEnd > svgStart && sv.opts.Tint.exprHandle() != 0 {
			if ch, fromC, toC, okCh := v.resolveColorChannel(sv.opts.Tint, &v.ctx); okCh {
				for slot := svgStart; slot < svgEnd; slot++ {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: ch, ItemSlot: slot, FromColor: fromC, ToColor: toC, Bounds: rect})
				}
			}
		}
	}
	if ws.devOn {
		v.enc.TagDevItemRange(itemStartNode, uint64(id))
	}

	// 5. Scroll content transform, DropTarget, HoverChannel, Anchor, Viewport & Lazy Accessibility.
	prevScrollID, prevScrollBaseClip := ws.curScrollID, ws.curScrollBaseClip
	var scrollOX, scrollOY, scrollOverscan float32
	pushedScrollXF := false
	if st.HasScroll && scrollNode != nil {
		sn := scrollNode
		if scrollChX.Valid() || scrollChY.Valid() {
			pushedScrollXF = true
			parXFIdx := v.enc.CurrentTransform()
			baseScroll := scene.Transform2D{1, 0, 0, 1, 0, 0}
			sxf := v.enc.PushLocalTransform2D(baseScroll, true)
			v.enc.PushDynamicScope(true, false)
			var axX, axY float32
			if scrollChX.Valid() {
				axX = -1
			}
			if scrollChY.Valid() {
				axY = -1
			}
			v.enc.BindChannel(rt.ChannelBind{
				TargetKind:    rt.TargetTransform2D,
				Channel:       scrollChX,
				ChannelY:      scrollChY,
				TargetSlot:    uint32(sxf),
				ParentXF:      parXFIdx,
				BaseTransform: baseScroll,
				AxisX:         axX,
				AxisY:         axY,
				Bounds:        rect,
			})
			ws.dynamicXFDepth++
		}
		scrollOX, scrollOY = v.scrollOffsetForLayout(id)
		// When scroll is driven by an L1 transform channel, L1 ChannelBank already records
		// exact scroll-container damage when the channel mutates; only mark explicit damage
		// here when no L1 scroll transform was bound.
		if !pushedScrollXF && !ws.txn.FullDamage && v.hasEmittedOnce && (scrollOX != sn.lastEmitScrollX || scrollOY != sn.lastEmitScrollY) {
			ws.txn.DamageRects = append(ws.txn.DamageRects, rect)
		}
		sn.lastEmitScrollX, sn.lastEmitScrollY = scrollOX, scrollOY
		scrollBase := rect
		if childHasClip && rect.W > 0 && rect.H > 0 {
			scrollBase = rectIntersectClip(childClip, rect)
		}
		ws.curScrollID = id
		ws.curScrollBaseClip = scrollBase
		if childHasClip && rect.W > 0 && rect.H > 0 {
			axes := sn.opts.Axes
			if axes == ScrollNone {
				axes = ScrollVertical
			}
			var ovX, ovY float64
			if axes&ScrollHorizontal != 0 {
				ovX = max(rect.W*2, 1024)
			}
			if axes&ScrollVertical != 0 {
				ovY = max(rect.H*2, 1024)
			}
			scrollOverscan = float32(max(ovX, ovY))
			if len(sn.forWindows) > 0 {
				for _, win := range sn.forWindows {
					if win != nil && win.effOverscan > 0 {
						if win.horizontal && float64(win.effOverscan) > ovX {
							ovX = float64(win.effOverscan)
						} else if !win.horizontal && float64(win.effOverscan) > ovY {
							ovY = float64(win.effOverscan)
						}
					}
				}
			}
			childClip = geom.RectF{X: scrollBase.X + float64(scrollOX) - ovX, Y: scrollBase.Y + float64(scrollOY) - ovY, W: scrollBase.W + 2*ovX, H: scrollBase.H + 2*ovY}
		}
	} else if hdr.ClipMode != ClipNone && childHasClip && rect.W > 0 && rect.H > 0 {
		childClip = rectIntersectClip(childClip, rect)
	}
	if !noHit && hdr.SparseMask&sparseDropTarget != 0 {
		if dt, ok := v.dropTargets[id]; ok {
			v.enc.AddDropTarget(uint64(id), hdr.Gen, dt.AcceptFormats)
		}
	}
	if !noHit && hdr.SparseMask&sparseHoverChannel != 0 {
		if hc, ok := v.hoverChannels[id]; ok && hc.ch.Valid() {
			var stiff, damp, mass float32
			if !hc.spec.Instant {
				stiff = float32(hc.spec.Stiffness)
				damp = float32(hc.spec.Damping)
				mass = float32(hc.spec.Mass)
				if stiff <= 0 {
					stiff, damp, mass = 380, 32, 1
				}
			}
			v.enc.BindChannel(rt.ChannelBind{
				TargetKind: rt.TargetHoverChannel, NodeID: uint64(id), NodeGen: hdr.Gen, Channel: hc.ch,
				SpringStiffness: stiff, SpringDamping: damp, SpringMass: mass,
				SpringSettleEps: float32(hc.spec.SettleEps), SpringVelocityEps: float32(hc.spec.VelocityEps),
				Bounds: rect,
			})
		}
	}

	if hdr.Flags&nodeFlagAnchor != 0 {
		v.enc.AddAnchor(uint64(id), rect, effZ, true)
	}
	if ws.accessOn && hdr.Flags&nodeFlagAccess != 0 {
		bounds := rect
		if curXF := v.enc.CurrentTransform(); curXF != 0 {
			if xf, okXF := v.enc.TransformAt(curXF); okXF {
				if pr, okP := scene.ProjectRectH(xf, rect); okP {
					bounds = pr
				}
			}
		}
		if an, ok := v.buildAccessNode(id, rect, bounds, true); ok {
			v.enc.AddAccessNodeAt(an, rect)
		}
	}

	// 6. Emit children (preserving ZOrder / negZ ordering cleanly).
	ws.inExiting = exiting
	ws.inPassThrough = passThrough
	childSkipped := v.emitChildrenZ(id, ws, effZ, childHasClip, childClip)
	ws.inExiting = prevExiting
	ws.inPassThrough = prevPassThrough
	ws.curScrollID, ws.curScrollBaseClip = prevScrollID, prevScrollBaseClip
	if st.HasScroll {
		hasForWin := scrollNode != nil && len(scrollNode.forWindows) > 0
		if (childSkipped || hasForWin) && (scrollChX.Valid() || scrollChY.Valid()) {
			ov := scrollOverscan
			trig := scrollPrefetchTrigger(ov)
			if hasForWin {
				winOv := float32(0)
				winTrig := float32(0)
				for _, win := range scrollNode.forWindows {
					if win == nil {
						continue
					}
					wOv, wTrig := win.effOverscan, win.triggerPx
					if wOv <= 0 {
						vpM, _ := axisSplit(win.horizontal, box.Rect[2], box.Rect[3])
						wOv, wTrig, _ = forWindowPrefetchPolicy(win.overscan, vpM)
					}
					if winOv == 0 || wOv < winOv {
						winOv, winTrig = wOv, wTrig
					}
				}
				if winOv > 0 {
					ov, trig = winOv, winTrig
				}
			}
			if ov > 0 {
				v.enc.AddViewport(rt.ViewportWindow{
					ViewportID: scrollViewportID(id), ScrollChannelX: scrollChX, ScrollChannelY: scrollChY,
					ViewportW: box.Rect[2], ViewportH: box.Rect[3], OverscanPx: ov,
					TriggerThresholdPx: trig,
					OriginX:            scrollOX, OriginY: scrollOY, ContentW: box.ContentW, ContentH: box.ContentH,
				})
			}
		}
	} else if childSkipped {
		skipped = true
	}

	if pushedScrollXF {
		ws.dynamicXFDepth--
		v.enc.PopDynamicScope(true, false)
		v.enc.PopTransform()
	}
	if ds != nil && ds.overFn != nil {
		overStart := v.enc.ItemCount()
		ds.overFn(v.prepareCanvas(), rect)
		if ws.devOn {
			v.enc.TagDevItemRange(overStart, uint64(id))
		}
	}
	if pushedClip {
		if pushedDynamicClip {
			v.enc.PopDynamicScope(false, true)
		}
		v.enc.PopClip()
	}
	if ovBorder := v.emitBoxOverlayBorder(id, hdr, vis, rect, hoverBorder, ws.devOn); ovBorder.Gen != 0 {
		if !noHit && in != nil && in.hasHover && hoverBorder != nil {
			baseBorderCol := [4]float32{}
			if vis.HasBorder {
				if b, ok := v.borders[id]; ok && b.active() {
					baseBorderCol = b.Color.Premul()
				}
			}
			v.enc.BindChannel(makeHoverBind(rt.ChannelBind{TargetKind: rt.TargetBorderColor, ItemSlot: ovBorder.Slot, NodeID: uint64(id), NodeGen: hdr.Gen, FromColor: baseBorderCol, ToColor: hoverBorder.Color.Premul(), Bounds: rect}, in.hover))
		}
		bindBorderDynChannels(ovBorder)
		if !exiting && (okW || okH || flipSize) {
			bindSizeFor(ovBorder)
		}
	}
	if pushedEffectLayer {
		v.enc.PopLayer()
	}
	if pushedExport {
		v.enc.PopLayer()
	}
	if pushedXF {
		if pushedDynamicXF {
			ws.dynamicXFDepth--
			v.enc.PopDynamicScope(true, false)
		}
		if pushedDynamicScale && ws.dynamicScaleDepth > 0 {
			ws.dynamicScaleDepth--
		}
		if pushedXF2 {
			v.enc.PopTransform()
		}
		v.enc.PopTransform()
	}
	if pushedStickyXF {
		ws.dynamicXFDepth--
		v.enc.PopDynamicScope(true, false)
		v.enc.PopTransform()
	}
	return skipped
}

func mulMat4(a, b [16]float32) [16]float32 {
	var out [16]float32
	for col := range 4 {
		for row := range 4 {
			out[col*4+row] = a[0*4+row]*b[col*4+0] +
				a[1*4+row]*b[col*4+1] +
				a[2*4+row]*b[col*4+2] +
				a[3*4+row]*b[col*4+3]
		}
	}
	return out
}

func conjugateMat4Origin(m [16]float32, ox, oy float32) [16]float32 {
	tPos := [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, ox, oy, 0, 1}
	tNeg := [16]float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -ox, -oy, 0, 1}
	return mulMat4(tPos, mulMat4(m, tNeg))
}

func transformOriginXY(tr *transformNodeState, box *layoutBox) (float32, float32) {
	if tr.hasOrigin {
		return box.AbsX + box.Rect[2]*tr.ox, box.AbsY + box.Rect[3]*tr.oy
	}
	return box.AbsX + box.Rect[2]*0.5, box.AbsY + box.Rect[3]*0.5
}

func buildLocalTransform2D(tr *transformNodeState, box *layoutBox) (t2, baseT2 scene.Transform2D) {
	t2, baseT2 = scene.Transform2D{1, 0, 0, 1, 0, 0}, scene.Transform2D{1, 0, 0, 1, 0, 0}
	if tr == nil {
		return t2, baseT2
	}
	sx, sy := tr.sx, tr.sy
	if !tr.hasScale {
		sx, sy = 1, 1
	}
	c, s := float32(1), float32(0)
	if tr.hasRot && tr.rot != 0 {
		c, s = float32(math.Cos(float64(tr.rot))), float32(math.Sin(float64(tr.rot)))
	}
	t2 = scene.Transform2D{c * sx, s * sx, -s * sy, c * sy, tr.tx, tr.ty}
	baseT2 = t2
	if tr.chX.handle != 0 {
		baseT2[4] = 0
	}
	if tr.chY.handle != 0 {
		baseT2[5] = 0
	}
	if tr.hasScale || tr.hasRot {
		ox, oy := transformOriginXY(tr, box)
		t2[4] += ox - (t2[0]*ox + t2[2]*oy)
		t2[5] += oy - (t2[1]*ox + t2[3]*oy)
	}
	return t2, baseT2
}

func (v *View) bindFLIPChannel(id NodeID, xfIdx, parXFIdx uint16, t2 scene.Transform2D, vis *visualFacet, rect geom.RectF) {
	flipParentKey, flipRelRect := v.flipParentAndRelRect(id, rect)
	cb := rt.ChannelBind{
		TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xfIdx), ParentXF: parXFIdx, BaseTransform: t2,
		FLIPKey: vis.FLIPKey, FLIPFlags: vis.FLIPFlags, FLIPParentKey: flipParentKey, FLIPRelRect: flipRelRect,
		HasFLIPSpec: vis.HasFLIPSpec, Bounds: rect,
	}
	if vis.HasFLIPSpec {
		sp := v.flipSpecs[id]
		cb.SpringStiffness, cb.SpringDamping, cb.SpringMass = float32(sp.Stiffness), float32(sp.Damping), float32(sp.Mass)
		cb.SpringSettleEps, cb.SpringVelocityEps, cb.FLIPInstant = float32(sp.SettleEps), float32(sp.VelocityEps), sp.Instant
	}
	v.enc.BindChannel(cb)
}

func packHoverSpring(sp SpringSpec) (stiff, damp, mass, sEps, vEps float32) {
	if sp.Instant || sp.Stiffness <= 0 {
		return 0, 0, 0, 0, 0
	}
	stiff, damp, mass = float32(sp.Stiffness), float32(sp.Damping), float32(sp.Mass)
	if damp <= 0 {
		damp = 34
	}
	if mass <= 0 {
		mass = 1
	}
	return stiff, damp, mass, float32(sp.SettleEps), float32(sp.VelocityEps)
}

func makeHoverBind(cb rt.ChannelBind, h hoverSpec) rt.ChannelBind {
	cb.EventMask, cb.SuppressHover = rt.EventHover, h.Style.mask&styleSuppressHover != 0
	cb.SpringStiffness, cb.SpringDamping, cb.SpringMass, cb.SpringSettleEps, cb.SpringVelocityEps = packHoverSpring(h.Spring)
	if h.Style.hasOutSpring {
		cb.HasOutSpring = true
		cb.OutSpringStiffness, cb.OutSpringDamping, cb.OutSpringMass, cb.OutSpringSettleEps, cb.OutSpringVelEps = packHoverSpring(h.Style.outSpring)
		cb.OutSpringInstant = cb.OutSpringStiffness <= 0
	}
	return cb
}

func (v *View) bindTransformChannels(id NodeID, xfIdx, parentXF uint16, base scene.Transform2D, box *layoutBox, rect geom.RectF, tr *transformNodeState) (bound, boundScaleOrRot bool) {
	chX, _, okX := v.resolveFloatChannel(tr.chX, &v.ctx)
	chY, _, okY := v.resolveFloatChannel(tr.chY, &v.ctx)
	chSX, _, okSX := v.resolveFloatChannel(tr.chSX, &v.ctx)
	chSY, _, okSY := v.resolveFloatChannel(tr.chSY, &v.ctx)
	chRot, _, okRot := v.resolveFloatChannel(tr.chRot, &v.ctx)
	if !okX && !okY && !okSX && !okSY && !okRot {
		return false, false
	}
	var axX, axY float32
	if okX {
		axX = 1
	}
	if okY {
		axY = 1
	}
	hasScale, hasRot := okSX || okSY || tr.hasScale, okRot || tr.hasRot
	cb := rt.ChannelBind{
		TargetKind: rt.TargetTransform2D, Channel: chX, ChannelY: chY, ChannelScale: chSX, ChannelScaleY: chSY, ChannelRot: chRot,
		TargetSlot: uint32(xfIdx), ParentXF: parentXF, BaseTransform: base, AxisX: axX, AxisY: axY,
		HasScale: hasScale, IndependentScale: okSX != okSY || tr.chSX != tr.chSY,
		HasRot: hasRot, HasOrigin: tr.hasOrigin || hasScale || hasRot,
		ScaleSpan: 1, Bounds: rect, NodeID: uint64(id),
	}
	if cb.HasOrigin {
		cb.OriginX, cb.OriginY = transformOriginXY(tr, box)
	}
	v.enc.BindChannel(cb)
	needsVectorScale := okRot || (okSX && v.scaleFloatExceedsUnit(tr.chSX)) || (okSY && v.scaleFloatExceedsUnit(tr.chSY))
	return true, needsVectorScale
}

// scaleFloatExceedsUnit reports whether a dynamically bound scale channel may
// exceed unit scale (>1.05x) or flip sign. Bounded downscale expressions
// (e.g. 0.38..1.0 scene transitions or 0.8..1.0 popover reveals) stay crisp on
// native surfScale bitmap glyphs without paying per-pixel Slug curve cost.
func (v *View) scaleFloatExceedsUnit(f Float) bool {
	if f.handle == 0 {
		return f.val < 0 || f.val > 1.05
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	return !ok || !fe.bounded || fe.lo < 0 || fe.hi > 1.05
}
