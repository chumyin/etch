package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/sys/input"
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
	overLayer       scene.LayerID
	lastOverLayer   scene.LayerID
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
	overLayer := nd.overLayer
	*nd = nodeDraw{}
	v.freeDraws = append(v.freeDraws, idx)
	hk.drawIdx = 0
	if v.liveDraws > 0 {
		v.liveDraws--
	}
	if overLayer != 0 && v.surf != nil {
		if sc := v.surf.Scene(); sc != nil {
			sc.Layers().Free(overLayer)
		}
	}
	if canvas != nil {
		canvas.Free()
	}
}

func (v *View) nodeHasDraw(n *hotNode) bool {
	if v.liveDraws == 0 || n == nil || n.coldLayout == 0 {
		return false
	}
	hkIdx := v.coldLayouts.at(int(n.coldLayout)).hookIdx
	if hkIdx == 0 || v.nodeHooks.at(int(hkIdx)).drawIdx == 0 {
		return false
	}
	nd := &v.drawNodes[v.nodeHooks.at(int(hkIdx)).drawIdx]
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
	n := v.nodes.at(int(h.id))
	if fn == nil {
		if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).hookIdx != 0 {
			hk := v.nodeHooks.at(int(v.coldLayouts.at(int(n.coldLayout)).hookIdx))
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
	n := v.nodes.at(int(h.id))
	if fn == nil {
		if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).hookIdx != 0 {
			hk := v.nodeHooks.at(int(v.coldLayouts.at(int(n.coldLayout)).hookIdx))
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

func (v *View) syncNodeDraw(id NodeID, effLayer scene.LayerID, ox, oy, w, h float32, drawZ, overZ int32) {
	n := v.nodes.at(int(id))
	if v.liveDraws == 0 || n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts.at(int(n.coldLayout)).hookIdx
	if hkIdx == 0 {
		return
	}
	hk := v.nodeHooks.at(int(hkIdx))
	if hk.drawIdx == 0 {
		return
	}
	nd := &v.drawNodes[hk.drawIdx]
	if nd.drawFn == nil && nd.overFn == nil {
		v.freeNodeDraw(hk)
		return
	}
	curScale := v.commitScale()
	repackEpoch := v.atlasRepackEpoch()
	v.lastDrawRepackEpoch = repackEpoch
	if nd.canvas == nil {
		nd.canvas = canvas.NewCanvas(v.surf, effLayer, drawZ)
		nd.dirty = true
	}
	wantOverLayer := nd.overFn != nil && n.firstChild != 0 && effLayer != 0
	if sc := v.surf.Scene(); sc != nil {
		if wantOverLayer {
			overDesc := scene.LayerDesc{
				Parent:    effLayer,
				Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
				ZOrder:    math.MaxInt32,
				Opacity:   1,
				Transform: scene.IdentityTransform(),
			}
			if nd.overLayer == 0 {
				nd.overLayer, _ = sc.Layers().Alloc(overDesc)
				v.paintOrderDirty = true
			} else if nd.lastLayer != effLayer {
				sc.Layers().Set(nd.overLayer, overDesc)
				v.paintOrderDirty = true
			}
		} else if nd.overLayer != 0 {
			sc.Layers().Free(nd.overLayer)
			nd.overLayer = 0
			v.paintOrderDirty = true
		}
	}
	if !nd.dirty && n.dirty&(nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit) == 0 &&
		nd.lastLayer == effLayer && nd.lastOverLayer == nd.overLayer &&
		nd.lastDrawZ == drawZ && nd.lastOverZ == overZ &&
		nd.lastOX == ox && nd.lastOY == oy && nd.lastW == w && nd.lastH == h &&
		nd.lastScale == curScale && nd.lastRepackEpoch == repackEpoch {
		return
	}

	nd.canvas.SetLayer(effLayer, drawZ, overZ)
	nd.canvas.SetOverLayer(nd.overLayer)
	nd.lastLayer = effLayer
	nd.lastOverLayer = nd.overLayer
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
	n := v.nodes.at(int(id))
	if n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts.at(int(n.coldLayout)).hookIdx
	if hkIdx == 0 {
		return
	}
	drawIdx := v.nodeHooks.at(int(hkIdx)).drawIdx
	if drawIdx == 0 {
		return
	}
	nd := &v.drawNodes[drawIdx]
	if nd.overLayer != 0 && v.surf != nil {
		if sc := v.surf.Scene(); sc != nil {
			sc.Layers().Free(nd.overLayer)
		}
		nd.overLayer = 0
		nd.lastOverLayer = 0
		v.paintOrderDirty = true
	}
	if nd.canvas != nil {
		nd.canvas.SetOverLayer(0)
		nd.canvas.Clear()
	}
	nd.dirty = true
}

// RequestDraw schedules a zero-rebuild commit of key's Draw/DrawOver node on the next frame.
// Safe to call both during a frame pass and from background goroutines.
func (v *View) RequestDraw(key NodeKey) {
	if v == nil || v.detached.Load() || key == 0 {
		return
	}
	v.frameReqMu.Lock()
	inPass := v.inFramePass
	dst := &v.asyncDrawReqKeys
	if inPass {
		dst = &v.drawReqKeys
	}
	dup := false
	for _, existing := range *dst {
		if existing == key {
			dup = true
			break
		}
	}
	if !dup {
		*dst = append(*dst, key)
	}
	v.frameReqMu.Unlock()
	if !inPass && v.surf != nil {
		v.surf.MarkDirty(input.DirtyPaint)
	}
}

type drawReqRef struct {
	id  NodeID
	gen uint32
}

func (v *View) requestDrawRef(id NodeID, gen uint32) {
	if v == nil || v.detached.Load() || id == 0 {
		return
	}
	req := drawReqRef{id: id, gen: gen}
	v.frameReqMu.Lock()
	inPass := v.inFramePass
	dst := &v.asyncDrawReqRefs
	if inPass {
		dst = &v.drawReqRefs
	}
	dup := false
	for _, existing := range *dst {
		if existing == req {
			dup = true
			break
		}
	}
	if !dup {
		*dst = append(*dst, req)
	}
	v.frameReqMu.Unlock()
	if !inPass && v.surf != nil {
		v.surf.MarkDirty(input.DirtyPaint)
	}
}

func (v *View) markNodeDrawDirty(id NodeID, nextFrame bool) {
	if v == nil || id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() {
		return
	}
	n := v.nodes.at(int(id))
	if n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts.at(int(n.coldLayout)).hookIdx
	if hkIdx == 0 || v.nodeHooks.at(int(hkIdx)).drawIdx == 0 {
		return
	}
	v.drawNodes[v.nodeHooks.at(int(hkIdx)).drawIdx].dirty = true
	v.markNodeDirty(id, nodeDirtyCommit)
	if v.surf != nil {
		if nextFrame {
			v.surf.RequestNextFrame(input.DirtyPaint)
		} else {
			v.surf.MarkDirty(input.DirtyPaint)
		}
	}
}

func (v *View) markRefDrawDirty(req drawReqRef, nextFrame bool) {
	if v == nil || req.id == 0 || int(req.id) >= v.nodes.len() || !v.nodes.at(int(req.id)).isAlive() {
		return
	}
	if int(req.id) >= v.nodeGen.len() || *v.nodeGen.at(int(req.id)) != req.gen {
		return
	}
	v.markNodeDrawDirty(req.id, nextFrame)
}

func (v *View) markKeyDrawDirty(key NodeKey, nextFrame bool) {
	id := v.resolveNodeKey(key)
	if id == 0 {
		return
	}
	v.markNodeDrawDirty(id, nextFrame)
}
