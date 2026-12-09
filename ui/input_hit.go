package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/sys/input"
)

func (v *View) hitTargetNode(reg hit.Region) NodeID { return v.resolveLiveNode(reg.NodeID, reg.Gen) }

func (v *View) liveFloatValue(f Float, fallback float32) float32 {
	if f.handle != 0 && v != nil && v.surf != nil {
		if ch, val, ok := v.resolveFloatChannel(f, &v.ctx); ok {
			if live, okLive := v.surf.ChannelBank().Value(ch); okLive {
				return live
			}
			return val
		}
		return f.val
	}
	return fallback
}

func (v *View) scrollOffsetForBounds(id NodeID) (sx, sy float32) {
	sx, sy = v.scrollOffsetForLayout(id)
	if sn := v.scrolls[id]; sn != nil && v.surf != nil {
		bank := v.surf.ChannelBank()
		if sn.chX.Valid() {
			if val, ok := bank.Value(sn.chX); ok {
				sx = val
			}
		}
		if sn.chY.Valid() {
			if val, ok := bank.Value(sn.chY); ok {
				sy = val
			}
		}
	}
	return sx, sy
}

func (v *View) nodeWindowBounds(id NodeID) geom.RectF {
	if !v.nodeAlive(id) {
		return geom.RectF{}
	}
	if !v.asyncL2.Load() && v.surf != nil && v.surf.HitIndex() != nil {
		if reg, ok := v.surf.HitIndex().Lookup(uint64(id), v.hdr(id).Gen); ok {
			if ws := v.surf.WorkScene(); ws != nil && int(reg.XFIdx) < len(ws.Transforms) {
				if pr, okP := scene.ProjectRectH(ws.Transforms[reg.XFIdx], reg.Bounds); okP {
					return pr
				}
			}
			return reg.Bounds
		}
	}
	if v.surf != nil {
		if r, ok := v.surf.ResolveAnchor(uint64(id)); ok {
			return r
		}
	}
	box := v.box(id)
	local := geom.RectF{X: float64(box.AbsX), Y: float64(box.AbsY), W: float64(box.Rect[2]), H: float64(box.Rect[3])}

	var chainBuf [32]NodeID
	chain := chainBuf[:0]
	for cur := id; cur != 0 && v.nodeAlive(cur); {
		chain = append(chain, cur)
		if v.hdr(cur).Flags&nodeFlagPortal != 0 {
			break
		}
		cur = v.hdr(cur).Parent
	}
	world2D := scene.Transform2D{1, 0, 0, 1, 0, 0}
	var world4x4 [16]float32
	use4x4, changed := false, false
	for i := len(chain) - 1; i >= 0; i-- {
		cur := chain[i]
		if tr := v.transforms[cur]; v.vis(cur).HasTransform && tr != nil {
			hasXF := tr.hasMat4 || tr.tx != 0 || tr.ty != 0 || tr.hasScale || tr.hasRot ||
				tr.chX.handle != 0 || tr.chY.handle != 0 || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0
			if hasXF {
				if tr.hasMat4 || use4x4 {
					if !use4x4 {
						world4x4 = scene.FromTransform2D(world2D)
						use4x4 = true
					}
					var childM [16]float32
					if tr.hasMat4 {
						childM = tr.mat4
					} else {
						childM = scene.FromTransform2D(v.nodeTransform2D(cur, tr))
					}
					world4x4 = mulMat4(world4x4, childM)
				} else {
					world2D = scene.MulTransform(world2D, v.nodeTransform2D(cur, tr))
				}
				changed = true
			}
		}
		if i > 0 && v.sty(cur).HasScroll {
			sx, sy := v.scrollOffsetForBounds(cur)
			if sx != 0 || sy != 0 {
				tScroll := scene.Transform2D{1, 0, 0, 1, -sx, -sy}
				if use4x4 {
					world4x4 = mulMat4(world4x4, scene.FromTransform2D(tScroll))
				} else {
					world2D = scene.MulTransform(world2D, tScroll)
				}
				changed = true
			}
		}
	}
	if !changed {
		return local
	}
	if !use4x4 {
		world4x4 = scene.FromTransform2D(world2D)
	}
	if pr, ok := scene.ProjectRect(world4x4, local); ok {
		return pr
	}
	return local
}

func (v *View) nodeTransform2D(id NodeID, tr *transformNodeState) scene.Transform2D {
	sx := v.liveFloatValue(tr.chSX, tr.sx)
	if !tr.hasScale && tr.chSX.handle == 0 && sx == 0 {
		sx = 1
	}
	sy := v.liveFloatValue(tr.chSY, tr.sy)
	if !tr.hasScale && tr.chSY.handle == 0 && sy == 0 {
		sy = 1
	}
	c, s := float32(1), float32(0)
	if rot := v.liveFloatValue(tr.chRot, tr.rot); (tr.hasRot || tr.chRot.handle != 0) && rot != 0 {
		c, s = float32(math.Cos(float64(rot))), float32(math.Sin(float64(rot)))
	}
	tx := v.liveFloatValue(tr.chX, tr.tx)
	ty := v.liveFloatValue(tr.chY, tr.ty)
	t2 := scene.Transform2D{c * sx, s * sx, -s * sy, c * sy, tx, ty}
	if tr.hasOrigin && (tr.hasScale || tr.hasRot || tr.chSX.handle != 0 || tr.chSY.handle != 0 || tr.chRot.handle != 0) {
		box := v.box(id)
		ox, oy := box.AbsX+box.Rect[2]*tr.ox, box.AbsY+box.Rect[3]*tr.oy
		t2[4] += ox - (t2[0]*ox + t2[2]*oy)
		t2[5] += oy - (t2[1]*ox + t2[3]*oy)
	}
	return t2
}

func (v *View) nodeLocalCoords(id NodeID, wx, wy float32) (float32, float32) {
	if !v.asyncL2.Load() && v.surf != nil && v.surf.HitIndex() != nil && v.surf.WorkScene() != nil {
		if lx, ly, ok := v.surf.HitIndex().WorldToLocal(uint64(id), float64(wx), float64(wy), v.surf.WorkScene().Transforms); ok {
			return float32(lx), float32(ly)
		}
	}
	ox, oy := v.nodeWorldOrigin(id)
	return wx - ox, wy - oy
}

func (v *View) fireHoverDiff(prev, next []NodeID, src HoverSource, ev input.SurfaceEvent, hitID NodeID) bool {
	ie, slot := v.borrowInputEvent()
	defer v.releaseInputEvent(slot)
	v.fillInputEventBase(ie, ev, hitID)
	ie.Phase, ie.HoverSource = PhaseTarget, src
	fire := func(id NodeID, entered bool) {
		in := v.nodeInteractIf(id)
		if in == nil {
			return
		}
		if src == HoverPointer && in.onHover != nil {
			in.onHover(entered)
		}
		var fn func(bool, *InputEvent)
		if in.hasInput {
			fn = in.input.OnPointerHover
			if src == HoverLayout {
				fn = in.input.OnLayoutHover
			}
		}
		if fn != nil {
			ie.currentID, ie.Current = id, nodeKeySafe(v, id)
			ie.LocalX, ie.LocalY = v.nodeLocalCoords(id, ie.WindowX, ie.WindowY)
			fn(entered, ie)
		}
	}
	for _, oldID := range prev {
		if !containsNodeID(next, oldID) {
			fire(oldID, false)
		}
	}
	for i := len(next) - 1; i >= 0; i-- {
		if !containsNodeID(prev, next[i]) {
			fire(next[i], true)
		}
	}
	return ie.handled
}

func (v *View) removeFromHoverChains(id NodeID, fireExit bool) {
	aux := v.inputAux(false)
	if fireExit {
		ev := input.SurfaceEvent{Kind: input.PointerLeave, X: float64(v.lastPointerX), Y: float64(v.lastPointerY)}
		if containsNodeID(v.hoverChain, id) {
			v.fireHoverDiff([]NodeID{id}, nil, HoverPointer, ev, id)
		}
		if aux != nil && containsNodeID(aux.layoutHoverChain, id) {
			v.fireHoverDiff([]NodeID{id}, nil, HoverLayout, ev, id)
		}
	}
	removeNodeIDFromSlice(&v.hoverChain, id)
	if aux != nil {
		removeNodeIDFromSlice(&aux.layoutHoverChain, id)
	}
	v.hoverChainDirty = true
}

func (v *View) updatePointerHover(hitID NodeID, ev input.SurfaceEvent) bool {
	if (hitID == 0 && len(v.hoverChain) == 0) || (!v.hoverChainDirty && len(v.hoverChain) > 0 && v.hoverChain[0] == hitID) {
		v.hoverChainDirty = false
		return false
	}
	v.hoverChainDirty = false
	var nextBuf, prevBuf [32]NodeID
	next := nextBuf[:0]
	for cur := hitID; cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
		next = append(next, cur)
	}
	prev := append(prevBuf[:0], v.hoverChain...)
	v.hoverChain = append(v.hoverChain[:0], next...)
	if aux := v.inputAux(false); aux != nil && len(aux.layoutHoverChain) > 0 {
		aux.layoutHoverChain = append(aux.layoutHoverChain[:0], next...)
	}
	return v.fireHoverDiff(prev, next, HoverPointer, ev, hitID)
}

func (v *View) refreshLayoutHover(wx, wy float32) {
	if !v.hasPointerPos || v.layoutHoverCount == 0 {
		return
	}
	var nextBuf, prevBuf [16]NodeID
	next, topModal := nextBuf[:0], v.topModalPortal()
	for i := 1; i < v.nodeLen(); i++ {
		id := NodeID(i)
		if !v.hdr(id).isAlive() || v.hdr(id).InteractIdx == 0 {
			continue
		}
		in := v.interactSlot(v.hdr(id).InteractIdx)
		if in.hasInput && in.input.OnLayoutHover != nil && (topModal == nil || v.isDescendantOrEqual(id, topModal.node)) {
			if b, vis := v.nodeBoundsAndVisible(id); vis.W > 0 && vis.H > 0 {
				if x0, y0 := float32(b.X+vis.X), float32(b.Y+vis.Y); wx >= x0 && wx < x0+float32(vis.W) && wy >= y0 && wy < y0+float32(vis.H) {
					next = append(next, id)
				}
			}
		}
	}
	aux := v.inputAux(len(next) > 0)
	if aux == nil || (len(next) == 0 && len(aux.layoutHoverChain) == 0) {
		return
	}
	prev := append(prevBuf[:0], aux.layoutHoverChain...)
	aux.layoutHoverChain = append(aux.layoutHoverChain[:0], next...)
	var topID NodeID
	if len(next) > 0 {
		topID = next[len(next)-1]
	}
	v.fireHoverDiff(prev, next, HoverLayout, input.SurfaceEvent{Kind: input.PointerMove, X: float64(wx), Y: float64(wy)}, topID)
}
