package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/canvas"
)

type viewDrawScratch struct {
	painter paint.Painter
	sink    canvas.CanvasSink
}

type nodeDraw struct {
	drawFn          func(p *paint.Painter, bounds geom.RectF)
	overFn          func(p *paint.Painter, bounds geom.RectF)
	canvas          *canvas.Canvas
	lastRepackEpoch uint64
	node            NodeID
	lastDrawZ       int32
	lastOverZ       int32
	lastOX          float32
	lastOY          float32
	lastW           float32
	lastH           float32
	lastScale       float32
	lastLayer       scene.LayerID
	dirty           bool
}

func (v *View) allocNodeDraw(id NodeID, hk *nodeHook) *nodeDraw {
	if hk.drawIdx != 0 {
		nd := &v.drawNodes[hk.drawIdx]
		nd.node = id
		return nd
	}
	var idx uint32
	if c := len(v.freeDraws); c > 0 {
		idx = v.freeDraws[c-1]
		v.freeDraws = v.freeDraws[:c-1]
	} else {
		idx = uint32(len(v.drawNodes))
		v.drawNodes = append(v.drawNodes, nodeDraw{})
	}
	v.drawNodes[idx] = nodeDraw{node: id, dirty: true}
	hk.drawIdx = idx
	v.liveDraws++
	return &v.drawNodes[idx]
}

func (v *View) freeNodeDraw(hk *nodeHook) {
	if hk == nil || hk.drawIdx == 0 {
		return
	}
	idx := hk.drawIdx
	nd := &v.drawNodes[idx]
	canvas := nd.canvas
	*nd = nodeDraw{}
	v.freeDraws = append(v.freeDraws, idx)
	hk.drawIdx = 0
	if v.liveDraws > 0 {
		v.liveDraws--
	}
	if canvas != nil {
		canvas.Free()
	}
}

func (v *View) nodeHasDraw(n *hotNode) bool {
	if v.liveDraws == 0 || n == nil || n.coldLayout == 0 {
		return false
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 || v.nodeHooks[hkIdx].drawIdx == 0 {
		return false
	}
	nd := &v.drawNodes[v.nodeHooks[hkIdx].drawIdx]
	return nd.drawFn != nil || nd.overFn != nil
}

func (v *View) atlasRepackEpoch() uint64 {
	if v.rt != nil && v.rt.AtlasPool != nil {
		return v.rt.AtlasPool.RepackEpoch()
	}
	return 0
}

func (v *View) invalidateDrawNodes() {
	if v.liveDraws == 0 {
		return
	}
	for i := 1; i < len(v.drawNodes); i++ {
		nd := &v.drawNodes[i]
		if nd.node != 0 && (nd.drawFn != nil || nd.overFn != nil) {
			nd.dirty = true
			v.markNodeDirty(nd.node, nodeDirtyCommit)
		}
	}
}

// Draw attaches an immediate vector/primitive draw callback painted inside this
// node's background/children layer order using node-local DIP coordinates (0, 0, W, H).
func (h Handle) Draw(fn func(p *paint.Painter, bounds geom.RectF)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if fn == nil {
		if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].hookIdx != 0 {
			hk := &v.nodeHooks[v.coldLayouts[n.coldLayout].hookIdx]
			if hk.drawIdx != 0 {
				nd := &v.drawNodes[hk.drawIdx]
				nd.drawFn = nil
				nd.dirty = true
				if nd.overFn == nil {
					v.freeNodeDraw(hk)
				}
				v.markNodeDirty(h.id, nodeDirtyCommit)
			}
		}
		return h
	}
	hk := v.allocNodeHook(h.id, v.allocColdLayout(n))
	nd := v.allocNodeDraw(h.id, hk)
	nd.drawFn = fn
	nd.dirty = true
	v.markNodeDirty(h.id, nodeDirtyCommit)
	return h
}

// DrawOver attaches an immediate overlay draw callback painted above this node's
// children (e.g. selection highlights, focus rings, drop guides, or gizmos).
func (h Handle) DrawOver(fn func(p *paint.Painter, bounds geom.RectF)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if fn == nil {
		if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].hookIdx != 0 {
			hk := &v.nodeHooks[v.coldLayouts[n.coldLayout].hookIdx]
			if hk.drawIdx != 0 {
				nd := &v.drawNodes[hk.drawIdx]
				nd.overFn = nil
				nd.dirty = true
				if nd.drawFn == nil {
					v.freeNodeDraw(hk)
				}
				v.markNodeDirty(h.id, nodeDirtyCommit)
			}
		}
		return h
	}
	hk := v.allocNodeHook(h.id, v.allocColdLayout(n))
	nd := v.allocNodeDraw(h.id, hk)
	nd.overFn = fn
	nd.dirty = true
	v.markNodeDirty(h.id, nodeDirtyCommit)
	return h
}

func (v *View) syncNodeDrawBase(id NodeID, effLayer scene.LayerID, ox, oy, w, h float32, drawZ, overZ int32) bool {
	n := &v.nodes[id]
	if v.liveDraws == 0 || n.coldLayout == 0 {
		return false
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 {
		return false
	}
	hk := &v.nodeHooks[hkIdx]
	if hk.drawIdx == 0 {
		return false
	}
	nd := &v.drawNodes[hk.drawIdx]
	if nd.drawFn == nil && nd.overFn == nil {
		v.freeNodeDraw(hk)
		return false
	}
	curScale := v.commitScale()
	repackEpoch := v.atlasRepackEpoch()
	v.lastDrawRepackEpoch = repackEpoch
	if nd.canvas == nil {
		nd.canvas = canvas.NewCanvas(v.surf, effLayer, drawZ)
		nd.dirty = true
	}
	if !nd.dirty && n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) == 0 &&
		nd.lastLayer == effLayer && nd.lastDrawZ == drawZ && nd.lastOverZ == overZ &&
		nd.lastOX == ox && nd.lastOY == oy && nd.lastW == w && nd.lastH == h &&
		nd.lastScale == curScale && nd.lastRepackEpoch == repackEpoch {
		return false
	}

	nd.canvas.SetLayer(effLayer, drawZ, overZ)
	nd.lastLayer = effLayer
	nd.lastDrawZ = drawZ
	nd.lastOverZ = overZ
	nd.lastOX = ox
	nd.lastOY = oy
	nd.lastW = w
	nd.lastH = h
	nd.lastScale = curScale
	nd.lastRepackEpoch = repackEpoch
	nd.dirty = false

	ds := v.drawScratch
	if ds == nil {
		ds = &viewDrawScratch{}
		v.drawScratch = ds
	}
	bounds := geom.RectF{X: 0, Y: 0, W: float64(w), H: float64(h)}
	hasSize := w > 0 && h > 0

	if nd.drawFn != nil && hasSize {
		ds.sink.Reset(nd.canvas, false)
		ds.painter.Reset(&ds.sink)
		if ox != 0 || oy != 0 {
			ds.painter.SetOrigin(ox, oy)
		}
		nd.drawFn(&ds.painter, bounds)
		nd.canvas.CommitBase()
	} else {
		nd.canvas.ResetPrimitives()
		nd.canvas.CommitBase()
	}
	return true
}

func (v *View) syncNodeDrawOver(id NodeID, ox, oy, w, h float32) {
	n := &v.nodes[id]
	if v.liveDraws == 0 || n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 {
		return
	}
	hk := &v.nodeHooks[hkIdx]
	if hk.drawIdx == 0 {
		return
	}
	nd := &v.drawNodes[hk.drawIdx]
	if nd.canvas == nil {
		return
	}
	ds := v.drawScratch
	if ds == nil {
		ds = &viewDrawScratch{}
		v.drawScratch = ds
	}
	bounds := geom.RectF{X: 0, Y: 0, W: float64(w), H: float64(h)}
	hasSize := w > 0 && h > 0

	if nd.overFn != nil && hasSize {
		ds.sink.Reset(nd.canvas, true)
		ds.painter.Reset(&ds.sink)
		if ox != 0 || oy != 0 {
			ds.painter.SetOrigin(ox, oy)
		}
		nd.overFn(&ds.painter, bounds)
		nd.canvas.CommitOver()
	} else {
		nd.canvas.ResetPrimitives()
		nd.canvas.CommitOver()
	}
}

func (v *View) clearNodeDrawOnHide(id NodeID) {
	if v.liveDraws == 0 {
		return
	}
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 {
		return
	}
	drawIdx := v.nodeHooks[hkIdx].drawIdx
	if drawIdx == 0 {
		return
	}
	nd := &v.drawNodes[drawIdx]
	if nd.canvas != nil {
		nd.canvas.Clear()
	}
	nd.dirty = true
}
