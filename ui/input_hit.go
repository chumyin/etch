package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

func (v *View) hasHitSubtree(id NodeID) bool {
	w := int(id >> 6)
	return w < len(v.hitSubtreeBits) && (v.hitSubtreeBits[w]&(uint64(1)<<(id&63))) != 0
}

func (v *View) markHitSubtree(id NodeID) {
	if id == 0 {
		return
	}
	if need := int(v.nodes.len()>>6) + 1; len(v.hitSubtreeBits) < need {
		if need <= cap(v.hitSubtreeBits) {
			oldLen := len(v.hitSubtreeBits)
			v.hitSubtreeBits = v.hitSubtreeBits[:need]
			clear(v.hitSubtreeBits[oldLen:])
		} else {
			newCap := max(cap(v.hitSubtreeBits)*2, need, 16)
			grown := make([]uint64, need, newCap)
			copy(grown, v.hitSubtreeBits)
			v.hitSubtreeBits = grown
		}
	}
	for cur := id; cur != 0 && int(cur) < v.nodes.len(); cur = v.nodes.at(int(cur)).parent {
		w := int(cur >> 6)
		mask := uint64(1) << (cur & 63)
		if v.hitSubtreeBits[w]&mask != 0 {
			break
		}
		v.hitSubtreeBits[w] |= mask
	}
}

func (v *View) clearHitSubtreeBit(id NodeID) {
	w := int(id >> 6)
	if w < len(v.hitSubtreeBits) {
		v.hitSubtreeBits[w] &^= uint64(1) << (id & 63)
	}
}

func (v *View) hasFollowingHitSibling(id NodeID) bool {
	for ch := v.nodes.at(int(id)).firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		if v.hasHitSubtree(ch) {
			return true
		}
	}
	for cur := id; cur != 0 && int(cur) < v.nodes.len(); cur = v.nodes.at(int(cur)).parent {
		for sib, steps := v.nodes.at(int(cur)).nextSibling, 0; sib != 0; sib = v.nodes.at(int(sib)).nextSibling {
			if v.hasHitSubtree(sib) {
				return true
			}
			steps++
			if steps >= 16 {
				return true
			}
		}
	}
	return false
}

func (v *View) removeNodeHitRegion(id NodeID) {
	if id == 0 || v.surf == nil {
		return
	}
	if v.capturedNode == id {
		v.capturedNode = 0
	}
	if v.unmountHitBatch {
		if v.surf.Hit() != nil {
			v.unmountHitIDs = append(v.unmountHitIDs, id)
		}
	} else if idx := v.surf.Hit(); idx != nil {
		idx.Remove(uint64(id))
	}
	if r := v.surf.Router(); r != nil {
		r.InvalidateNode(uint64(id), v.surf.Bindings(), v.surf.Motion())
	}
	if int(id) < v.nodes.len() && v.nodes.at(int(id)).coldLayout != 0 {
		cl := v.coldLayouts.at(int(v.nodes.at(int(id)).coldLayout))
		if cl.scrollIdx != 0 {
			v.coldScrolls[cl.scrollIdx].hitSynced = false
		}
		if cl.hookIdx != 0 {
			v.nodeHooks.at(int(cl.hookIdx)).hasHitRegion = false
		}
	}
}

func (v *View) beginUnmountHitBatch() bool {
	if v.unmountHitBatch {
		return false
	}
	v.unmountHitBatch = true
	v.unmountHitIDs = v.unmountHitIDs[:0]
	return true
}

func (v *View) flushUnmountHitBatch() {
	if !v.unmountHitBatch {
		return
	}
	v.unmountHitBatch = false
	n := len(v.unmountHitIDs)
	if n == 0 || v.surf == nil {
		v.unmountHitIDs = v.unmountHitIDs[:0]
		return
	}
	idx := v.surf.Hit()
	if idx != nil {
		if n <= 8 {
			for _, id := range v.unmountHitIDs {
				idx.Remove(uint64(id))
			}
		} else {
			var maxID NodeID
			for _, id := range v.unmountHitIDs {
				if id > maxID {
					maxID = id
				}
			}
			words := int(maxID>>6) + 1
			if cap(v.unmountHitBits) < words {
				newCap := max(cap(v.unmountHitBits)*2, words, 16)
				v.unmountHitBits = make([]uint64, words, newCap)
			} else {
				v.unmountHitBits = v.unmountHitBits[:words]
			}
			for _, id := range v.unmountHitIDs {
				v.unmountHitBits[id>>6] |= uint64(1) << (id & 63)
			}
			bits := v.unmountHitBits
			idx.RemoveWhere(func(nodeID uint64) bool {
				w := int(nodeID >> 6)
				return w < len(bits) && bits[w]&(uint64(1)<<(nodeID&63)) != 0
			})
			for _, id := range v.unmountHitIDs {
				v.unmountHitBits[id>>6] = 0
			}
		}
	}
	v.unmountHitIDs = v.unmountHitIDs[:0]
}

func (v *View) syncNodeHitRegion(id NodeID, layer scene.LayerID, lx, ly, w, h float32, regZ int32) {
	if v.surf == nil {
		return
	}
	n := v.nodes.at(int(id))
	if n.coldLayout == 0 {
		return
	}
	cl := v.coldLayouts.at(int(n.coldLayout))
	if cl.hookIdx == 0 && cl.scrollIdx == 0 {
		return
	}

	var in *nodeInteract
	var hk *nodeHook
	if cl.hookIdx != 0 {
		hk = v.nodeHooks.at(int(cl.hookIdx))
		if hk.interactIdx != 0 {
			in = v.interacts.at(int(hk.interactIdx))
		}
	}

	if in != nil && !in.isGroup && in.groupLook != 0 {
		if tbl := v.surf.Bindings(); tbl != nil {
			tbl.FreeLook(v.surf.Motion(), in.groupLook)
		}
		in.groupLook = 0
		in.groupFlags = 0
	}

	hasScroll := cl.scrollIdx != 0
	wantsHit := !v.isNodeInExitingPresence(id) && (hasScroll || (in != nil && in.wantsHitRegion()))
	if !wantsHit {
		if (hk != nil && hk.hasHitRegion) || (hasScroll && v.coldScrolls[cl.scrollIdx].hitSynced) {
			v.removeNodeHitRegion(id)
		}
		return
	}

	var flags hit.NodeFlags
	var slop [4]float32
	var cursor input.Cursor
	var customHit func(float32, float32) bool
	hasHandler := false

	if in != nil {
		if in.wantsPointerHandler() {
			hasHandler = true
		}
		if in.onHover != nil || in.input.OnPointerHover != nil || in.hasCursor || in.input.OnLayoutHover != nil || in.hasHoverStyle || in.isGroup {
			flags |= hit.FlagHoverable
		}
		if in.onClick != nil || in.hasSpanClick || in.input.OnClick != nil || in.input.OnPointerDown != nil || in.input.OnPointerUp != nil || in.input.OnPointerCancel != nil || in.hasPressStyle || in.isGroup {
			flags |= hit.FlagPressable
		}
		if in.input.OnCapture != nil || in.input.OnPointerDown != nil || in.input.OnPointerMove != nil {
			flags |= hit.FlagCapturable
		}
		if in.opaque {
			flags |= hit.FlagOpaque
		}
		if in.passThrough {
			flags |= hit.FlagPassThrough
		}
		if in.preserveFocus {
			flags |= hit.FlagPreserveFocus
		}
		if in.focusable && !in.focus.Disabled {
			flags |= hit.FlagFocusable
		}
		if in.hasDragSource {
			flags |= hit.FlagDraggable | hit.FlagCapturable | hit.FlagPressable
		}
		if in.hasDropTarget {
			flags |= hit.FlagDropTarget
		}
		if in.input.OnScroll != nil {
			flags |= hit.FlagScrollable | hit.FlagScrollHandler
		}
		if in.input.OnCapture != nil {
			flags |= hit.FlagScrollHandler
		}
		if in.dragWindow {
			flags |= hit.FlagDragWindow
		}
		if in.hasHitSlop {
			slop = [4]float32{in.hitSlop.Top, in.hitSlop.Right, in.hitSlop.Bottom, in.hitSlop.Left}
		}
		if in.hasCursor {
			cursor = in.cursor
		}
		if fn := in.input.CustomHit; fn != nil {
			if lx == 0 && ly == 0 {
				customHit = fn
			} else {
				ox, oy := lx, ly
				customHit = func(x, y float32) bool {
					return fn(x-ox, y-oy)
				}
			}
		}
	}

	var scrollX, scrollY motion.TrackID
	if hasScroll {
		cs := &v.coldScrolls[cl.scrollIdx]
		scrollX, scrollY = cs.trackX, cs.trackY
		flags |= hit.FlagScrollable
	}

	idx := v.surf.Hit()
	if idx == nil {
		return
	}
	alreadySynced := (hk != nil && hk.hasHitRegion) || (hasScroll && v.coldScrolls[cl.scrollIdx].hitSynced)

	var radii [4]float32
	if n.radius > 0 {
		radii = [4]float32{n.radius, n.radius, n.radius, n.radius}
	} else if n.coldPaint != 0 && v.coldPaints.at(int(n.coldPaint)).flags&paintFlagCorners != 0 {
		radii = v.coldPaints.at(int(n.coldPaint)).radii
	}

	reg := hit.Region{
		NodeID:     uint64(id),
		Layer:      layer,
		ScopeID:    uint32(n.scope),
		Owner:      v.hitOwner,
		ScrollX:    scrollX,
		ScrollY:    scrollY,
		Bounds:     geom.RectF{X: float64(lx), Y: float64(ly), W: float64(w), H: float64(h)},
		HitSlop:    slop,
		Radii:      radii,
		Cursor:     cursor,
		Flags:      flags,
		ZOrder:     regZ,
		HasHandler: hasHandler,
		CustomHit:  customHit,
	}

	if alreadySynced && idx.UpdateRegion(reg) {
		if hk != nil {
			hk.hasHitRegion = true
		}
		if hasScroll {
			v.coldScrolls[cl.scrollIdx].hitSynced = true
		}
		if r := v.surf.Router(); r != nil {
			nid := uint64(id)
			if r.Captured() == nid || (r.Captured() == 0 && r.Hovered() == nid) {
				if r.SyncCursor(cursor) {
					v.surf.SetCursor(cursor)
				}
			}
		}
		return
	}

	v.hitRegionOrder++
	reg.Order = v.hitRegionOrder
	idx.Add(reg)
	v.markHitSubtree(id)
	if !v.hitOrderFullDFS && !v.hitOrderDirty {
		if v.hitRegionOrder > (1<<30) || v.hasFollowingHitSibling(id) {
			v.hitOrderDirty = true
		}
	}
	if hk != nil {
		hk.hasHitRegion = true
	}
	if hasScroll {
		v.coldScrolls[cl.scrollIdx].hitSynced = true
	}
}

func (v *View) nodeWindowBounds(id NodeID) geom.RectF {
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return geom.RectF{}
	}
	n := v.nodes.at(int(id))
	w, h := float64(n.rect[2]), float64(n.rect[3])
	if v.surf != nil {
		if idx := v.surf.Hit(); idx != nil {
			if reg, ok := idx.Find(uint64(id)); ok {
				if plan := v.surf.Scene().LastPlan(); plan != nil && int(reg.Layer) < len(plan.Layers) {
					lg := plan.Layers[reg.Layer]
					if lg.IsTransform3D() {
						xi := int(lg.Transform[0])
						if xi >= 0 && xi < len(plan.Transforms3D) {
							m := plan.Transforms3D[xi].M
							px, py, _, okP := scene.ProjectPoint(m, float32(reg.Bounds.X), float32(reg.Bounds.Y))
							if okP {
								return geom.RectF{X: float64(px), Y: float64(py), W: reg.Bounds.W, H: reg.Bounds.H}
							}
						}
					} else {
						m := lg.Transform
						x0 := float64(m[0])*reg.Bounds.X + float64(m[2])*reg.Bounds.Y + float64(m[4])
						y0 := float64(m[1])*reg.Bounds.X + float64(m[3])*reg.Bounds.Y + float64(m[5])
						return geom.RectF{X: x0, Y: y0, W: reg.Bounds.W, H: reg.Bounds.H}
					}
				}
			}
		}
	}
	wx, wy := v.nodeWorldOrigin(id)
	return geom.RectF{X: float64(wx), Y: float64(wy), W: w, H: h}
}

func (v *View) nodeLocalCoords(id NodeID, wx, wy float32) (float32, float32) {
	if v.surf != nil {
		if idx := v.surf.Hit(); idx != nil {
			if lx, ly, ok := idx.WorldToLocal(uint64(id), v.surf.Scene().LastPlan(), v.surf.DIPViewport(), wx, wy); ok {
				return lx, ly
			}
		}
	}
	ox, oy := v.nodeWorldOrigin(id)
	return wx - ox, wy - oy
}

func filterOutNodeID(dst *[]NodeID, id NodeID) {
	out := (*dst)[:0]
	for _, x := range *dst {
		if x != id {
			out = append(out, x)
		}
	}
	*dst = out
}

func (v *View) removeFromHoverChains(id NodeID, fireExit bool) {
	if containsNodeID(v.hoverChain, id) {
		v.setNodeInteractiveFlag(id, binding.LookHovered, false)
	}
	if fireExit {
		if containsNodeID(v.hoverChain, id) {
			if in := v.nodeInteractIf(id); in != nil && (in.onHover != nil || in.input.OnPointerHover != nil) {
				if in.onHover != nil {
					in.onHover(false)
				}
				if in.input.OnPointerHover != nil {
					ie, slot := v.borrowInputEvent()
					*ie = InputEvent{
						Target:      nodeKeySafe(v, id),
						Current:     nodeKeySafe(v, id),
						Kind:        input.PointerLeave,
						Phase:       PhaseTarget,
						WindowX:     v.lastPointerX,
						WindowY:     v.lastPointerY,
						HoverSource: HoverPointer,
						v:           v,
						targetID:    id,
						currentID:   id,
					}
					in.input.OnPointerHover(false, ie)
					v.releaseInputEvent(slot)
				}
			}
		}
		if containsNodeID(v.layoutHoverChain, id) {
			if in := v.nodeInteractIf(id); in != nil && in.input.OnLayoutHover != nil {
				ie, slot := v.borrowInputEvent()
				*ie = InputEvent{
					Target:      nodeKeySafe(v, id),
					Current:     nodeKeySafe(v, id),
					Kind:        input.PointerLeave,
					Phase:       PhaseTarget,
					WindowX:     v.lastPointerX,
					WindowY:     v.lastPointerY,
					HoverSource: HoverLayout,
					v:           v,
					targetID:    id,
					currentID:   id,
				}
				in.input.OnLayoutHover(false, ie)
				v.releaseInputEvent(slot)
			}
		}
	}
	filterOutNodeID(&v.hoverChain, id)
	filterOutNodeID(&v.layoutHoverChain, id)
	v.hoverChainDirty = true
}

func (v *View) updatePointerHover(hitID NodeID, ev input.SurfaceEvent) (consumed bool) {
	if hitID == 0 && len(v.hoverChain) == 0 {
		v.hoverChainDirty = false
		return false
	}
	if !v.hoverChainDirty && len(v.hoverChain) > 0 && v.hoverChain[0] == hitID {
		return false
	}
	v.hoverChainDirty = false
	nextBase := len(v.nextHoverBuf)
	for cur := hitID; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		v.nextHoverBuf = append(v.nextHoverBuf, cur)
	}
	nextLen := len(v.nextHoverBuf) - nextBase

	prevBase := len(v.prevHoverScratch)
	v.prevHoverScratch = append(v.prevHoverScratch, v.hoverChain...)
	prevLen := len(v.prevHoverScratch) - prevBase

	v.hoverChain = append(v.hoverChain[:0], v.nextHoverBuf[nextBase:nextBase+nextLen]...)
	if v.layoutHoverCount > 0 {
		// Sync layoutHoverChain silently on pointer move so only subsequent layout/scroll shifts fire OnLayoutHover.
		v.layoutHoverChain = append(v.layoutHoverChain[:0], v.nextHoverBuf[nextBase:nextBase+nextLen]...)
	}

	ie, slot := v.borrowInputEvent()
	v.fillInputEventBase(ie, ev, hitID)
	ie.Phase = PhaseTarget
	ie.HoverSource = HoverPointer

	// Fire exits on ancestors no longer hovered (child-to-parent order).
	for i := 0; i < prevLen; i++ {
		oldID := v.prevHoverScratch[prevBase+i]
		next := v.nextHoverBuf[nextBase : nextBase+nextLen]
		if containsNodeID(next, oldID) {
			continue
		}
		v.setNodeInteractiveFlag(oldID, binding.LookHovered, false)
		if in := v.nodeInteractIf(oldID); in != nil && (in.input.OnPointerHover != nil || in.onHover != nil) {
			if in.onHover != nil {
				in.onHover(false)
			}
			if in.input.OnPointerHover != nil {
				ie.currentID = oldID
				ie.Current = v.nodes.at(int(oldID)).key
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(oldID, ie.WindowX, ie.WindowY)
				in.input.OnPointerHover(false, ie)
			}
		}
	}

	// Fire enters on newly hovered ancestors (parent-to-child order).
	for i := nextLen - 1; i >= 0; i-- {
		newID := v.nextHoverBuf[nextBase+i]
		prev := v.prevHoverScratch[prevBase : prevBase+prevLen]
		if containsNodeID(prev, newID) {
			continue
		}
		v.setNodeInteractiveFlag(newID, binding.LookHovered, true)
		if in := v.nodeInteractIf(newID); in != nil && (in.input.OnPointerHover != nil || in.onHover != nil) {
			if in.onHover != nil {
				in.onHover(true)
			}
			if in.input.OnPointerHover != nil {
				ie.currentID = newID
				ie.Current = v.nodes.at(int(newID)).key
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(newID, ie.WindowX, ie.WindowY)
				in.input.OnPointerHover(true, ie)
			}
		}
	}

	h := ie.handled
	v.releaseInputEvent(slot)
	v.nextHoverBuf = v.nextHoverBuf[:nextBase]
	v.prevHoverScratch = v.prevHoverScratch[:prevBase]
	return h
}

func (v *View) refreshLayoutHover(wx, wy float32) {
	if v.layoutHoverCount == 0 || !v.hasPointerPos || v.surf == nil {
		return
	}
	nextBase := len(v.nextHoverBuf)
	topModal := v.topModalPortal()
	for _, id := range v.layoutHoverNodes {
		if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
			continue
		}
		if topModal != nil && !v.isDescendantOrEqual(id, topModal.id) {
			continue
		}
		in := v.nodeInteractIf(id)
		if in == nil || !in.hasLayoutHover || in.passThrough || !v.isNodeVisibleInTree(id) || v.isNodeInExitingPresence(id) {
			continue
		}
		bounds, vis := v.nodeBoundsAndVisible(id)
		if vis.W <= 0 || vis.H <= 0 {
			continue
		}
		vx0 := float32(bounds.X + vis.X)
		vy0 := float32(bounds.Y + vis.Y)
		vx1 := vx0 + float32(vis.W)
		vy1 := vy0 + float32(vis.H)
		if wx >= vx0 && wx < vx1 && wy >= vy0 && wy < vy1 {
			v.nextHoverBuf = append(v.nextHoverBuf, id)
		}
	}
	nextLen := len(v.nextHoverBuf) - nextBase
	prevBase := len(v.prevHoverScratch)
	v.prevHoverScratch = append(v.prevHoverScratch, v.layoutHoverChain...)
	prevLen := len(v.prevHoverScratch) - prevBase

	var topID NodeID
	if nextLen > 0 {
		topID = v.nextHoverBuf[nextBase+nextLen-1]
	}
	v.layoutHoverChain = append(v.layoutHoverChain[:0], v.nextHoverBuf[nextBase:nextBase+nextLen]...)

	ie, slot := v.borrowInputEvent()
	*ie = InputEvent{
		Target:      nodeKeySafe(v, topID),
		Kind:        input.PointerMove,
		Phase:       PhaseTarget,
		WindowX:     wx,
		WindowY:     wy,
		HoverSource: HoverLayout,
		v:           v,
		targetID:    topID,
	}

	next := v.nextHoverBuf[nextBase : nextBase+nextLen]
	for i := 0; i < prevLen; i++ {
		oldID := v.prevHoverScratch[prevBase+i]
		if containsNodeID(next, oldID) {
			continue
		}
		if in := v.nodeInteractIf(oldID); in != nil && in.input.OnLayoutHover != nil {
			bounds, _ := v.nodeBoundsAndVisible(oldID)
			ie.currentID = oldID
			ie.Current = v.nodes.at(int(oldID)).key
			ie.LocalX = wx - float32(bounds.X)
			ie.LocalY = wy - float32(bounds.Y)
			in.input.OnLayoutHover(false, ie)
		}
	}
	prev := v.prevHoverScratch[prevBase : prevBase+prevLen]
	for i := 0; i < nextLen; i++ {
		newID := v.nextHoverBuf[nextBase+i]
		if containsNodeID(prev, newID) {
			continue
		}
		if in := v.nodeInteractIf(newID); in != nil && in.input.OnLayoutHover != nil {
			bounds, _ := v.nodeBoundsAndVisible(newID)
			ie.currentID = newID
			ie.Current = v.nodes.at(int(newID)).key
			ie.LocalX = wx - float32(bounds.X)
			ie.LocalY = wy - float32(bounds.Y)
			in.input.OnLayoutHover(true, ie)
		}
	}
	v.releaseInputEvent(slot)
	v.nextHoverBuf = v.nextHoverBuf[:nextBase]
	v.prevHoverScratch = v.prevHoverScratch[:prevBase]
}
