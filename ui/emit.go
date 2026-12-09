package ui

import (
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/hit"
)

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
func (v *View) paddedNodeScreenRect(id NodeID, w, h float32) geom.RectF {
	if id == 0 || w <= 0 || h <= 0 {
		return geom.RectF{}
	}
	box, vis := v.box(id), v.vis(id)
	x, y := float64(box.AbsX), float64(box.AbsY)
	if tr := v.transforms[id]; vis.HasTransform && tr != nil {
		if tr.hasMat4 || tr.hasRot || tr.hasScale || tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0 {
			v.pendingFullDamage = true
		}
		x, y = x+float64(tr.tx), y+float64(tr.ty)
	}
	pad := math.Ceil(float64(max(vis.BlurRadius, vis.BackdropBlur) * 2))
	if vis.HasShadow {
		for _, sh := range v.shadows[id] {
			if sh.active() {
				pad = max(pad, math.Ceil(float64(max(sh.Spread, 0)+max(sh.Blur, 0)*2.5))+max(math.Abs(float64(sh.OffsetX)), math.Abs(float64(sh.OffsetY))))
			}
		}
	}
	return geom.RectF{X: x - pad, Y: y - pad, W: float64(w) + 2*pad, H: float64(h) + 2*pad}
}
func (v *View) recordNodeScreenDamage(id NodeID, w, h float32) { v.recordEmitDamage(v.paddedNodeScreenRect(id, w, h)) }

// emitSnapshot serializes View's laid-out 5-table retained UI tree into a
// pointer-free FrameSnapshot via rt.Encoder and publishes it lock-free to L1.
func (v *View) emitSnapshot() {
	if v == nil || v.surf == nil || v.rootNode == 0 || int(v.rootNode) >= v.nodeLen() {
		return
	}
	snap := v.surf.AcquireSnapshot()
	v.snapGen++
	vp := v.surf.DIPViewport()
	w, h, scale := float32(vp.W), float32(vp.H), v.surf.Scale()
	if scale <= 0 {
		scale = 1
	}
	var clearCol [4]float32
	opaque := false
	if v.vis(v.rootNode).HasBg {
		clearCol = v.vis(v.rootNode).BgRGBA
		opaque = clearCol[3] >= 0.999
	}
	v.enc.Begin(snap, v.snapGen, w, h, scale, clearCol, opaque)
	v.svgItemSlots = v.svgItemSlots[:0]
	v.childScopeCounter = 0
	accessOn := v.surf.AccessibilityOn()
	if accessOn && v.focusedNode != 0 {
		v.enc.SetAccessFocus(uint64(v.focusedNode))
	}

	snap.HasExplicitDamage = true
	if !v.hasEmittedOnce || v.pendingFullDamage || vp != v.lastEmitVP || scale != v.lastEmitScale || clearCol != v.lastEmitClear || accessOn != v.lastEmitAccess {
		snap.FullDamage = true
	} else if len(v.pendingEmitDamage) > 0 {
		snap.DamageRects = append(snap.DamageRects, v.pendingEmitDamage...)
	}
	v.pendingEmitDamage = v.pendingEmitDamage[:0]
	v.pendingFullDamage = false

	vpRect := geom.RectF{W: float64(w), H: float64(h)}
	v.emitSubtreeZ(v.rootNode, snap, 0, true, vpRect)

	// Emit floating portal nodes after normal content flow.
	v.syncPortalStack()
	for _, pe := range v.portalStack {
		if pe.node != 0 && int(pe.node) < v.nodeLen() && v.hdr(pe.node).isAlive() {
			v.emitSubtreeZ(pe.node, snap, pe.zOrder, true, vpRect)
		}
	}

	v.mergeSVGCurveTable(snap)
	if v.textSys != nil {
		snap.Resources.MaskAtlas = v.textSys.MaskAtlas
		snap.Resources.ShapeAtlas = v.textSys.ShapeAtlas
		snap.Resources.ColorAtlas = v.textSys.ColorAtlas
		if p := v.textSys.Pool(); p != nil {
			snap.Resources.AtlasLocker = p.RLocker()
		}
	}
	v.hasEmittedOnce = true
	v.lastEmitVP = vp
	v.lastEmitScale = scale
	v.lastEmitClear = clearCol
	v.lastEmitAccess = accessOn
	v.surf.Publish(snap)
}

func (v *View) mergeSVGCurveTable(snap *rt.FrameSnapshot) {
	if v.svgCurveTbl == nil || len(v.svgCurveTbl.Shapes()) <= 1 {
		return
	}
	sc := &snap.Scene
	if len(sc.CurveShapes) == 0 {
		sc.CurveShapes = append(sc.CurveShapes, v.svgCurveTbl.Shapes()...)
		sc.CurveSegs = append(sc.CurveSegs, v.svgCurveTbl.Segs()...)
		sc.CurveBands = append(sc.CurveBands, v.svgCurveTbl.Bands()...)
		sc.CurveIndices = append(sc.CurveIndices, v.svgCurveTbl.Indices()...)
		return
	}
	shapeOff := uint16(len(sc.CurveShapes) - 1)
	segOff := uint32(len(sc.CurveSegs))
	bandOff := uint32(len(sc.CurveBands))
	idxOff := uint32(len(sc.CurveIndices))
	for _, sh := range v.svgCurveTbl.Shapes()[1:] {
		sh.SegStart += segOff
		sh.HBandStart += bandOff
		sh.VBandStart += bandOff
		sc.CurveShapes = append(sc.CurveShapes, sh)
	}
	sc.CurveSegs = append(sc.CurveSegs, v.svgCurveTbl.Segs()...)
	for _, b := range v.svgCurveTbl.Bands() {
		b.Start += idxOff
		sc.CurveBands = append(sc.CurveBands, b)
	}
	sc.CurveIndices = append(sc.CurveIndices, v.svgCurveTbl.Indices()...)
	for _, slot := range v.svgItemSlots {
		if int(slot) < len(sc.Items) && shapeOff > 0 {
			curID := math.Float32bits(sc.Items[slot].Param[0])
			sc.Items[slot].Param[0] = math.Float32frombits(curID + uint32(shapeOff))
		}
	}
}

func rectIntersectClip(a, b geom.RectF) geom.RectF {
	x0, y0 := max(a.X, b.X), max(a.Y, b.Y)
	x1, y1 := min(a.X+a.W, b.X+b.W), min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{X: x0, Y: y0}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func (v *View) emitChildrenZ(id NodeID, snap *rt.FrameSnapshot, effZ int32, hasClip bool, clip geom.RectF) bool {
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
			if v.emitSubtreeZ(ch, snap, effZ, hasClip, clip) {
				childSkipped = true
			}
		}
		return childSkipped
	}
	for ch := first; ch != 0; ch = v.hdr(ch).NextSibling {
		if v.hdr(ch).Flags&nodeFlagPortal == 0 && v.emitSubtreeZ(ch, snap, effZ, hasClip, clip) {
			childSkipped = true
		}
	}
	return childSkipped
}

func (v *View) emitSubtreeZ(id NodeID, snap *rt.FrameSnapshot, minZ int32, hasClip bool, clip geom.RectF) (skipped bool) {
	if id == 0 || int(id) >= v.nodeLen() {
		return false
	}
	hdr := v.hdr(id)
	if !hdr.isAlive() || hdr.Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0 {
		if hdr.isAlive() && hdr.Kind == nodeScope && hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) {
			if ss := &v.scopes[hdr.OwnedScope]; ss.chunk != nil && ss.chunk.HasBounds {
				if !snap.FullDamage {
					snap.DamageRects = append(snap.DamageRects, ss.chunk.Bounds)
				}
				ss.chunk.HasBounds, ss.chunk.Valid = false, false
			}
		}
		return false
	}
	if hdr.Flags&nodeFlagDeferredLayout != 0 {
		return true
	}
	effZ := max(hdr.ZOrder, minZ)
	box, st, vis := v.box(id), v.sty(id), v.vis(id)
	rect := geom.RectF{X: float64(box.AbsX), Y: float64(box.AbsY), W: float64(box.Rect[2]), H: float64(box.Rect[3])}

	if hdr.Kind == nodeScope && hdr.OwnedScope >= 2 && int(hdr.OwnedScope) < len(v.scopes) && hdr.Flags&(nodeFlagPortal|nodeFlagAnchor) == 0 && !st.HasScroll && !vis.HasTransform && !vis.HasFLIP && !vis.HasBg && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush && !vis.HasOpacity && !vis.Isolate && vis.Mask == MaskNone && vis.BlurRadius <= 0 && vis.BackdropBlur <= 0 && !vis.HasColorFilter && !vis.HasExport && hdr.ClipMode == ClipNone && v.nodeInteractIf(id) == nil && hdr.HitFlags == 0 {
		v.childScopeCounter++
		ss := &v.scopes[hdr.OwnedScope]
		accessOn, devOn := v.surf.AccessibilityOn(), v.dev != nil && v.dev.enabled
		if hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) == 0 && v.enc.CanSpliceChunk(ss.chunk, box.AbsX, box.AbsY, effZ, hasClip, clip, accessOn, devOn) {
			v.enc.SpliceChunk(ss.chunk)
			return ss.chunk.Skipped
		}
		scopeDirty := hdr.Dirty&(nodeDirtySubtreeEmit|nodeDirtyEmitSelf) != 0 || ss.chunk == nil || !ss.chunk.HasBounds || ss.chunk.AbsX != box.AbsX || ss.chunk.AbsY != box.AbsY
		if scopeDirty && ss.chunk != nil && ss.chunk.HasBounds && !snap.FullDamage {
			snap.DamageRects = append(snap.DamageRects, ss.chunk.Bounds)
		}
		startScopes, svgStart, mark := v.childScopeCounter, len(v.svgItemSlots), v.enc.MarkChunk()
		childSkipped := v.emitChildrenZ(id, snap, effZ, hasClip, clip)
		if v.childScopeCounter == startScopes {
			if ss.chunk == nil {
				ss.chunk = &rt.SceneChunk{}
			}
			v.enc.CaptureChunk(ss.chunk, mark, box.AbsX, box.AbsY, effZ, hasClip, clip, childSkipped, accessOn, devOn, len(v.svgItemSlots) == svgStart)
			if scopeDirty && ss.chunk.HasBounds && !snap.FullDamage {
				snap.DamageRects = append(snap.DamageRects, ss.chunk.Bounds)
			}
		} else if ss.chunk != nil {
			ss.chunk.Valid, ss.chunk.HasBounds = false, false
		}
		hdr.Flags |= nodeFlagEmitted
		hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf
		return childSkipped
	}
	if hdr.Kind == nodeScope && hdr.OwnedScope >= 2 {
		v.childScopeCounter++
	}
	if !snap.FullDamage && hdr.Dirty&nodeDirtyEmitSelf != 0 && hdr.Kind != nodeScope {
		if dr := v.paddedNodeScreenRect(id, box.Rect[2], box.Rect[3]); dr.W > 0 && dr.H > 0 {
			snap.DamageRects = append(snap.DamageRects, dr)
		}
	}
	hdr.Flags |= nodeFlagEmitted
	hdr.Dirty &^= nodeDirtySubtreeEmit | nodeDirtyEmitSelf

	// 1. Optional Transform (static 2D/3D, animated Float channels, or FLIP).
	pushedXF := false
	var xfIdx uint16
	tr := v.transforms[id]
	var opCh rt.ChannelID
	opVal, hasOpCh := float32(1), false
	if tr != nil && tr.chOpacity.handle != 0 {
		if ch, val, ok := v.resolveFloatChannel(tr.chOpacity, &v.ctx); ok {
			opCh, opVal, hasOpCh = ch, val, true
		}
	}
	hasXF := tr != nil && (tr.hasMat4 || tr.tx != 0 || tr.ty != 0 || tr.hasScale || tr.hasRot || tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0)
	childHasClip, childClip := hasClip, clip
	if hasXF || vis.HasFLIP {
		childHasClip = false
	} else if hasClip && !vis.HasExport && !st.HasScroll && hdr.Flags&(nodeFlagFloat|nodeFlagPortal|nodeFlagAnchor|nodeFlagViewport) == 0 && (!v.surf.AccessibilityOn() || hdr.Flags&nodeFlagAccess == 0) && box.Rect[2] > 0 && box.Rect[3] > 0 {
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
		if tr != nil && tr.hasMat4 {
			xfIdx = v.enc.PushTransformMat4(tr.mat4, false)
		} else {
			t2, baseT2 := scene.Transform2D{1, 0, 0, 1, 0, 0}, scene.Transform2D{1, 0, 0, 1, 0, 0}
			if tr != nil {
				sx, sy := tr.sx, tr.sy
				if sx == 0 && !tr.hasScale {
					sx = 1
				}
				if sy == 0 && !tr.hasScale {
					sy = 1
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
				if tr.hasOrigin && (tr.hasScale || tr.hasRot) {
					ox, oy := box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
					t2[4] += ox - (t2[0]*ox + t2[2]*oy)
					t2[5] += oy - (t2[1]*ox + t2[3]*oy)
				}
			}
			xfIdx = v.enc.PushTransform2D(t2, false)
			if tr != nil {
				v.bindTransformChannels(id, xfIdx, baseT2, box, rect, tr)
			}
			if vis.HasFLIP {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, TargetSlot: uint32(xfIdx), BaseTransform: t2, FLIPKey: vis.FLIPKey, Bounds: rect})
			}
		}
	}

	// 2. Optional Layer Isolation / Blend / Mask / Effect / Backdrop / Export.
	if vis.BackdropBlur > 0 {
		v.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpBackdrop, BlurRadius: vis.BackdropBlur, EffectPad: uint16(math.Ceil(float64(vis.BackdropBlur * 2))), Bounds: rect})
		v.enc.PopLayer()
	}
	leafOp := hasOpCh && !vis.Isolate && hdr.FirstChild == 0 && !vis.HasBorder && !vis.HasShadow && !vis.HasBrush && hdr.Kind != nodeText && v.draws[id] == nil && v.images[id] == nil && v.svgs[id] == nil && vis.HasBg && vis.Mask == MaskNone && vis.BlurRadius <= 0 && !vis.HasColorFilter && !vis.HasExport
	pushedLayer := vis.Isolate || (!leafOp && ((vis.HasOpacity && vis.Opacity < 0.999) || hasOpCh)) || vis.Mask != MaskNone || vis.BlurRadius > 0 || vis.HasColorFilter || vis.HasExport
	if pushedLayer {
		kind := scene.LayerOpPush
		if vis.HasExport {
			kind = scene.LayerOpExport
		} else if vis.Mask != MaskNone {
			kind = scene.LayerOpMaskBegin
		}
		op := scene.LayerOp{
			Kind: kind, Blend: vis.Blend, Mask: vis.Mask, ExportOnly: vis.ExportOnly, ExportID: vis.ExportID,
			EffectPad: uint16(math.Ceil(float64(vis.BlurRadius * 2))), Opacity: vis.Opacity, BlurRadius: vis.BlurRadius, ColorFilter: vis.ColorFilter, Bounds: rect,
		}
		if !vis.HasOpacity {
			op.Opacity = 1
		}
		v.enc.PushLayer(op)
		if hasOpCh && !leafOp && kind != scene.LayerOpExport {
			if opIdx := v.enc.LastLayerOpIdx(); opIdx >= 0 {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetLayerOpacity, Channel: opCh, TargetSlot: uint32(opIdx), Bounds: rect, NodeID: uint64(id)})
			}
		}
	}

	// 3. Optional Clip (explicit ClipMode or Scroll container viewport clip).
	pushedClip := false
	if hdr.ClipMode != ClipNone || st.HasScroll {
		pushedClip = true
		var clipFlags uint32
		radii := vis.Radii
		if hdr.ClipMode == ClipRect || (hdr.ClipMode == ClipNone && st.HasScroll) {
			radii = [4]float32{}
		} else {
			if hdr.CornerStyle == CornerContinuous {
				clipFlags |= uint32(scene.ClipFlagSquircle)
			} else if hdr.CornerStyle == CornerBevel {
				clipFlags |= uint32(scene.ClipFlagBevel)
			}
			if radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
				clipFlags |= uint32(scene.ClipFlagUniform)
			}
		}
		v.enc.PushClipRect([4]float32{box.AbsX, box.AbsY, box.Rect[2], box.Rect[3]}, radii, clipFlags)
	}

	// 4. Shadows, Fill, Brush, Border, Custom Draw, SVG/Image, Text.
	if vis.HasShadow {
		maxRad := max(max(vis.Radii[0], vis.Radii[1]), max(vis.Radii[2], vis.Radii[3]))
		for _, sh := range v.shadows[id] {
			if !sh.active() {
				continue
			}
			var flags scene.ItemFlags
			if sh.Inset {
				flags |= scene.FlagInsetShadow
			}
			pad := float32(math.Ceil(float64(max(sh.Spread, 0) + max(sh.Blur, 0)*2.5)))
			sx, sy := float32(rect.X)+sh.OffsetX, float32(rect.Y)+sh.OffsetY
			v.enc.EmitItem(scene.KindShadow, 0, 0, scene.PackXFFlags(v.enc.CurrentTransform(), flags),
				[4]float32{sx, sy, float32(rect.W), float32(rect.H)},
				sh.Color.Premul(), [4]float32{sh.Blur, sh.Spread, maxRad, 0}, 0,
				[4]float32{sx - pad, sy - pad, sx + float32(rect.W) + pad, sy + float32(rect.H) + pad},
				scene.BucketUnified)
		}
	}

	var borderW float32
	var borderCol [4]float32
	if vis.HasBorder {
		if b, ok := v.borders[id]; ok && b.active() {
			borderW = max(b.Width, max(b.Sides[0], max(b.Sides[1], max(b.Sides[2], b.Sides[3]))))
			borderCol = b.Color.Premul()
		}
	}

	var bgItem rt.ItemHandle
	if vis.HasBrush {
		if br, ok := v.brushes[id]; ok && br.Active() {
			bgItem = v.emitBrushRect(snap, rect, vis.Radii, br)
		}
		if borderW > 0 && rect.W > 0 && rect.H > 0 {
			v.enc.FillRectBorder(rect, vis.Radii, [4]float32{}, borderW, borderCol, 0, scene.KindRect, scene.BucketUnified)
		}
	} else if (vis.HasBg || borderW > 0) && rect.W > 0 && rect.H > 0 {
		col := vis.BgRGBA
		if !vis.HasBg {
			col = [4]float32{}
		}
		initCol := col
		if leafOp {
			a := clamp01(opVal)
			initCol = [4]float32{col[0] * a, col[1] * a, col[2] * a, col[3] * a}
		}
		bgItem = v.enc.FillRectBorder(rect, vis.Radii, initCol, borderW, borderCol, 0, scene.KindRect, scene.BucketUnified)
		if bgItem.Gen != 0 {
			if v.dev != nil && v.dev.enabled {
				for uint32(len(snap.DevItemToNode)) <= bgItem.Slot {
					snap.DevItemToNode = append(snap.DevItemToNode, 0)
				}
				snap.DevItemToNode[bgItem.Slot] = uint64(id)
			}
			if leafOp {
				v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: opCh, ItemSlot: bgItem.Slot, ToColor: col, Bounds: rect})
			} else if cb, ok := v.colorBinds[id]; ok && cb.bg.handle != 0 {
				if ch, fromC, toC, okCh := v.resolveColorChannel(cb.bg, &v.ctx); okCh {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetParamColor, Channel: ch, ItemSlot: bgItem.Slot, FromColor: fromC, ToColor: toC, Bounds: rect})
				}
			}
		}
	}

	in := v.nodeInteractIf(id)
	if in != nil && in.hasHover && bgItem.Gen != 0 {
		hoverCol := vis.BgRGBA
		if in.hover.Style.mask&styleBg != 0 {
			hoverCol = in.hover.Style.bg.Premul()
		}
		v.enc.BindTransientHover(bgItem, uint64(id), hdr.Gen, 0, vis.BgRGBA, hoverCol, rect, float32(in.hover.Spring.Stiffness), float32(in.hover.Spring.Damping))
	}

	if hdr.Kind == nodeText {
		if v.emitTextNode(id, snap, box, vis, childHasClip, childClip) {
			skipped = true
		}
	}
	if fn := v.draws[id]; fn != nil {
		fn(v.enc, rect)
	}
	if im := v.images[id]; im != nil {
		v.emitImageNode(id, rect, im)
	}
	if sv := v.svgs[id]; sv != nil {
		v.emitSVGNode(snap, rect, sv)
	}

	// 5. Spatial Hit, Scroll, Anchor, Viewport & Lazy Accessibility.
	var scrollChX, scrollChY rt.ChannelID
	var scrollOX, scrollOY, scrollOverscan float32
	pushedScrollXF := false
	hitFlags := hit.NodeFlags(hdr.HitFlags)
	if in != nil && in.hasInput && in.input.OnScroll != nil {
		hitFlags |= hit.FlagScrollHandler
	}
	if st.HasScroll {
		if sn := v.scrolls[id]; sn != nil {
			scrollChX, scrollChY = ensureScrollChannels(v, id, sn)
			v.enc.AddScrollHit(uint64(id), hdr.Gen, rect, scrollChX, scrollChY, hitFlags, effZ, in != nil)
			if scrollChX.Valid() || scrollChY.Valid() {
				pushedScrollXF = true
				sxf := v.enc.PushTransform2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, true)
				if scrollChY.Valid() {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, Channel: scrollChY, TargetSlot: uint32(sxf), BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0}, AxisY: -1, Bounds: rect})
				}
				if scrollChX.Valid() {
					v.enc.BindChannel(rt.ChannelBind{TargetKind: rt.TargetTransform2D, Channel: scrollChX, TargetSlot: uint32(sxf), BaseTransform: scene.Transform2D{1, 0, 0, 1, 0, 0}, AxisX: -1, Bounds: rect})
				}
			}
			scrollOX, scrollOY = v.scrollOffsetForLayout(id)
			if !snap.FullDamage && v.hasEmittedOnce && (scrollOX != sn.lastEmitScrollX || scrollOY != sn.lastEmitScrollY) {
				snap.DamageRects = append(snap.DamageRects, rect)
			}
			sn.lastEmitScrollX, sn.lastEmitScrollY = scrollOX, scrollOY
			if childHasClip && rect.W > 0 && rect.H > 0 {
				base := rectIntersectClip(childClip, rect)
				axes := sn.opts.Axes
				if axes == ScrollNone {
					axes = ScrollVertical
				}
				var ovX, ovY float64
				if axes&ScrollHorizontal != 0 {
					ovX = max(rect.W, 512)
				}
				if axes&ScrollVertical != 0 {
					ovY = max(rect.H, 512)
				}
				scrollOverscan = float32(max(ovX, ovY))
				childClip = geom.RectF{X: base.X + float64(scrollOX) - ovX, Y: base.Y + float64(scrollOY) - ovY, W: base.W + 2*ovX, H: base.H + 2*ovY}
			}
		}
	} else if hdr.ClipMode != ClipNone && childHasClip && rect.W > 0 && rect.H > 0 {
		childClip = rectIntersectClip(childClip, rect)
	}
	if !st.HasScroll && (hitFlags != 0 || in != nil) {
		hasHandler := in != nil && (in.hasInput || in.onClick != nil || in.onPointerDown != nil || in.onHover != nil || in.onKeyDown != nil || in.onFocus != nil || in.onBlur != nil || in.focusable)
		v.enc.AddHit(uint64(id), hdr.Gen, rect, hitFlags, effZ, hdr.Cursor, hasHandler)
	}

	if hdr.Flags&nodeFlagAnchor != 0 {
		v.enc.AddAnchor(uint64(id), rect, effZ, true)
	}
	if hdr.Flags&nodeFlagViewport != 0 {
		if vpNode := v.viewports[id]; vpNode != nil {
			v.enc.AddViewport(rt.ViewportWindow{ViewportID: vpNode.vpID, ScrollChannelX: scrollChX, ScrollChannelY: scrollChY, ViewportW: box.Rect[2], ViewportH: box.Rect[3], OverscanPx: vpNode.opts.Overscan, ContentW: box.ContentW, ContentH: vpNode.totalH})
		}
	}
	if v.surf.AccessibilityOn() && hdr.Flags&nodeFlagAccess != 0 {
		if an, ok := v.buildAccessNode(id); ok {
			v.enc.AddAccessNode(an)
		}
	}

	// 6. Emit children (preserving ZOrder / negZ ordering cleanly).
	childSkipped := v.emitChildrenZ(id, snap, effZ, childHasClip, childClip)
	if st.HasScroll {
		if childSkipped && hdr.Flags&nodeFlagViewport == 0 && (scrollChX.Valid() || scrollChY.Valid()) && scrollOverscan > 0 {
			v.enc.AddViewport(rt.ViewportWindow{
				ViewportID: (1 << 63) | uint64(id), ScrollChannelX: scrollChX, ScrollChannelY: scrollChY,
				ViewportW: box.Rect[2], ViewportH: box.Rect[3], OverscanPx: scrollOverscan,
				OriginX: scrollOX, OriginY: scrollOY, ContentW: box.ContentW, ContentH: box.ContentH,
			})
		}
	} else if childSkipped {
		skipped = true
	}

	if pushedScrollXF {
		v.enc.PopTransform()
	}
	if pushedClip {
		v.enc.PopClip()
	}
	if pushedLayer {
		v.enc.PopLayer()
	}
	if pushedXF {
		v.enc.PopTransform()
	}
	return skipped
}

func (v *View) bindTransformChannels(id NodeID, xfIdx uint16, base scene.Transform2D, box *LayoutBox, rect geom.RectF, tr *transformNodeState) {
	chX, _, okX := v.resolveFloatChannel(tr.chX, &v.ctx)
	chY, _, okY := v.resolveFloatChannel(tr.chY, &v.ctx)
	scExpr := tr.chSX
	if scExpr.handle == 0 {
		scExpr = tr.chSY
	}
	chSc, _, okSc := v.resolveFloatChannel(scExpr, &v.ctx)
	chRot, _, okRot := v.resolveFloatChannel(tr.chRot, &v.ctx)
	if !okX && !okY && !okSc && !okRot {
		return
	}
	cb := rt.ChannelBind{
		TargetKind: rt.TargetTransform2D, Channel: chX, ChannelY: chY, ChannelScale: chSc, ChannelRot: chRot,
		TargetSlot: uint32(xfIdx), BaseTransform: base, AxisX: 1, AxisY: 1,
		HasScale: okSc || tr.hasScale, HasRot: okRot || tr.hasRot, HasOrigin: tr.hasOrigin,
		ScaleSpan: 1, SnapText: okSc, Bounds: rect, NodeID: uint64(id),
	}
	if tr.hasOrigin {
		cb.OriginX, cb.OriginY = box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
	}
	v.enc.BindChannel(cb)
}

func (v *View) emitBrushRect(snap *rt.FrameSnapshot, rect geom.RectF, radii [4]float32, br Brush) rt.ItemHandle {
	stopStart := uint32(len(snap.Scene.GradStops))
	stopCount := uint32(br.StopCount())
	for i := range int(stopCount) {
		st := br.StopAt(i)
		snap.Scene.GradStops = append(snap.Scene.GradStops, scene.GradientStopGPU{Color: st.Color.Premul(), Offset: st.Offset})
	}
	var c0, c1 [4]float32
	var t0, t1 float32
	if stopCount > 0 {
		s0 := br.StopAt(0)
		c0, t0 = s0.Color.Premul(), s0.Offset
	}
	if stopCount > 1 {
		s1 := br.StopAt(int(stopCount - 1))
		c1, t1 = s1.Color.Premul(), s1.Offset
	}
	spreadAndInterp := uint32(br.Spread)
	var bKind scene.BrushKind = scene.BrushLinearGradient
	var fl scene.ItemFlags = scene.FlagRadii4Packed | scene.FlagGradMultiStop
	if br.Kind == BrushRadial {
		bKind = scene.BrushRadialGradient
		fl |= scene.FlagGradRadial
	} else if br.Kind == BrushConic {
		bKind = scene.BrushConicGradient
		fl |= scene.FlagGradConic
	}
	if br.Space == MixOklab {
		spreadAndInterp |= scene.BrushFlagInterpOKLab
		fl |= scene.FlagGradOklab
	} else {
		spreadAndInterp |= scene.BrushFlagInterpLinear
	}
	bIdx := uint32(len(snap.Scene.Brushes))
	snap.Scene.Brushes = append(snap.Scene.Brushes, scene.BrushGPU{
		Kind: bKind, Flags: scene.PackMultiStopBrushFlags(spreadAndInterp, uint16(stopStart), uint8(stopCount)),
		P0: br.P0, P1: br.P1, Color0: c0, Color1: c1, Stops: [2]float32{t0, t1},
	})
	return v.enc.EmitItem(scene.KindGradient, 0, uint8(bIdx&0xff), scene.PackXFFlags(v.enc.CurrentTransform(), fl),
		[4]float32{float32(rect.X), float32(rect.Y), float32(rect.W), float32(rect.H)},
		c0, radii, float32(bIdx), [4]float32{float32(rect.X), float32(rect.Y), float32(rect.X + rect.W), float32(rect.Y + rect.H)}, scene.BucketUnified)
}

func (v *View) emitTextNode(id NodeID, snap *rt.FrameSnapshot, box *LayoutBox, vis *VisualFacet, hasClip bool, clip geom.RectF) bool {
	tx := v.nodeText(id)
	if tx == nil {
		return false
	}
	col := vis.FgRGBA
	if !vis.HasFg {
		col = [4]float32{1, 1, 1, 1}
	}
	if tx.src != nil && tx.doc == nil && v.textSys != nil && len(tx.spans) == 0 && tx.opts.MaxLines == 0 {
		v.ensureDocLayout(tx, box.Rect[2], v.effectiveDir(id) == DirRTL)
	}
	if tx.doc != nil {
		return v.emitDocTextLayout(snap, tx.doc, box.AbsX, box.AbsY, col, hasClip, clip)
	}
	if tx.str == "" {
		return false
	}
	if tx.layout == nil && v.textSys != nil {
		tx.layout = v.textSys.LayoutFrom(nil, text.Params{Text: tx.str, Style: tx.style, Width: box.Rect[2], Align: tx.opts.Align})
	}
	return v.emitShapedTextLayout(snap, tx.layout, box.AbsX, box.AbsY, col, hasClip, clip)
}

func textShadeForColor(col [4]float32) text.Shade {
	unpremul := max(col[3], 1e-3)
	return text.ShadeOf(
		uint8(min(max(col[0]/unpremul*255+0.5, 0), 255)),
		uint8(min(max(col[1]/unpremul*255+0.5, 0), 255)),
		uint8(min(max(col[2]/unpremul*255+0.5, 0), 255)),
	)
}

func (v *View) appendLineGlyphsLocked(buf []scene.GlyphPosInput, line *text.Line, ox, oy, lineBaseY, scale float32, shade text.Shade, lineSeq uint32) []scene.GlyphPosInput {
	for gi := range line.Glyphs {
		g := line.Glyphs[gi]
		if g.Object || g.Font == nil {
			continue
		}
		penX := (ox + g.X) * scale
		img := v.textSys.GlyphLocked(g.Font, g.ID, scale, penX, shade, false)
		if !img.OK || img.W == 0 || img.H == 0 {
			continue
		}
		ak := img.AtlasKind()
		pa := v.textSys.MaskAtlas
		if ak == scene.AtlasColor {
			pa = v.textSys.ColorAtlas
		} else if ak == scene.AtlasShape {
			pa = v.textSys.ShapeAtlas
		}
		pw, ph := float32(1), float32(1)
		if pa != nil {
			if pg := pa.Page(atlas.PageID(img.Page)); pg != nil && pg.W > 0 && pg.H > 0 {
				pw, ph = float32(pg.W), float32(pg.H)
			}
		}
		metric := scene.GlyphMetric{
			U0: float32(img.X) / pw, V0: float32(img.Y) / ph,
			DU: float32(img.W) / pw, DV: float32(img.H) / ph,
			W: float32(img.W) / scale, H: float32(img.H) / scale,
			Page: uint32(img.Page), AtlasKind: uint32(ak),
		}
		mIdx := v.enc.ResolveGlyphMetric(metric)
		flags := uint16(scene.FlagSnapText)
		if img.Colored {
			flags |= uint16(scene.FlagColorEmoji)
		}
		penY := (oy + lineBaseY + line.GlyphY(g)) * scale
		localX := (float32(math.Floor(float64(penX)))+img.Left)/scale - ox
		localY := (float32(math.Floor(float64(penY+0.5)))+img.Top)/scale - oy
		buf = append(buf, scene.GlyphPosInput{X: localX, Y: localY, MetricIdx: mIdx, Flags: flags, LineIdx: lineSeq})
	}
	return buf
}

func (v *View) emitDocTextLayout(snap *rt.FrameSnapshot, dl *text.DocLayout, ox, oy float32, col [4]float32, hasClip bool, clip geom.RectF) (skipped bool) {
	if dl == nil || v.textSys == nil {
		return false
	}
	totalH := dl.TotalHeight()
	y0, y1 := float32(0), totalH
	if hasClip {
		y0 = max(float32(clip.Y)-oy-4, 0)
		y1 = min(float32(clip.Y+clip.H)-oy+4, totalH)
		if y0 > 0 || y1 < totalH {
			skipped = true
		}
		if y1 <= y0 {
			return skipped
		}
	}
	// Ensure visible window is shaped before acquiring textSys.Lock().
	dl.EnsureWindow(y0, y1)
	scale, shade := max(snap.Scene.Scale, 1), textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	var lineSeq uint32
	v.textSys.Lock()
	dl.ForEachVisibleLine(y0, y1, func(_ int, _ int, paraY float32, line *text.Line) bool {
		buf = v.appendLineGlyphsLocked(buf, line, ox, oy, paraY, scale, shade, lineSeq)
		lineSeq++
		return true
	})
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
	return skipped
}

func (v *View) emitShapedTextLayout(snap *rt.FrameSnapshot, layout *text.Layout, ox, oy float32, col [4]float32, hasClip bool, clip geom.RectF) (skipped bool) {
	if layout == nil || v.textSys == nil || len(layout.Lines) == 0 {
		return false
	}
	l0, l1 := 0, len(layout.Lines)
	if hasClip {
		topCut, botCut := float32(clip.Y)-oy, float32(clip.Y+clip.H)-oy
		for l0 < l1 && layout.Lines[l0].Y+layout.Lines[l0].Height+4 < topCut {
			l0++
		}
		for l1 > l0 && layout.Lines[l1-1].Y-4 > botCut {
			l1--
		}
		if l0 > 0 || l1 < len(layout.Lines) {
			skipped = true
		}
		if l0 >= l1 {
			return skipped
		}
	}
	scale, shade := max(snap.Scene.Scale, 1), textShadeForColor(col)
	buf := v.glyphInputScratch[:0]
	v.textSys.Lock()
	for li := l0; li < l1; li++ {
		buf = v.appendLineGlyphsLocked(buf, &layout.Lines[li], ox, oy, 0, scale, shade, uint32(li))
	}
	v.textSys.Unlock()
	v.glyphInputScratch = buf
	if len(buf) > 0 {
		v.enc.EmitGlyphRun(buf, ox, oy, col, 0, scene.BucketUnified)
	}
	return skipped
}
