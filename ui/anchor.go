package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/engine"
)

// NodeAnchor exposes a retained L1 surface and isolated scene.LayerID bound to
// an L2 UI node's layout box, clip/scroll chain, z-order, and unmount lifecycle.
// Callers may drive retained engine.Canvas SubChunks and ParamID spans directly
// at 0 B/op without UI rebuilds or widget-tree overhead.
type NodeAnchor struct {
	Surface     *engine.Surface
	OnUnmount   func()
	Bounds      geom.RectF // Window-space resolved DIPs; Layer origin is (0, 0).
	VisibleRect geom.RectF // Clipped visible rectangle in layer-local DIPs.
	AtlasEpoch  uint64
	HitOwner    uint32
	Scale       float32
	Layer       scene.LayerID
	Visible     bool
}

type nodeSurfaceAnchor struct {
	fn              func(a *NodeAnchor)
	anchor          NodeAnchor
	lastBounds      geom.RectF
	lastVisibleRect geom.RectF
	lastAtlasEpoch  uint64
	node            NodeID
	lastScale       float32
	lastLayer       scene.LayerID
	mounted         bool
	unmounted       bool
	lastVisible     bool
	dirty           bool
}

func (v *View) allocNodeAnchor(id NodeID, hk *nodeHook) *nodeSurfaceAnchor {
	if hk.rtAnchorIdx != 0 {
		sa := &v.rtAnchors[hk.rtAnchorIdx]
		sa.node = id
		return sa
	}
	var idx uint32
	if c := len(v.freeRtAnchors); c > 0 {
		idx = v.freeRtAnchors[c-1]
		v.freeRtAnchors = v.freeRtAnchors[:c-1]
	} else {
		idx = uint32(len(v.rtAnchors))
		v.rtAnchors = append(v.rtAnchors, nodeSurfaceAnchor{})
	}
	v.rtAnchors[idx] = nodeSurfaceAnchor{node: id, dirty: true}
	hk.rtAnchorIdx = idx
	v.liveRtAnchors++
	v.markDeferBlockerSubtree(id)
	return &v.rtAnchors[idx]
}

func (v *View) freeNodeAnchor(hk *nodeHook) {
	if hk == nil || hk.rtAnchorIdx == 0 {
		return
	}
	idx := hk.rtAnchorIdx
	sa := &v.rtAnchors[idx]
	var onUnmount func()
	if sa.mounted && !sa.unmounted {
		onUnmount = sa.anchor.OnUnmount
	}
	hitOwner := sa.anchor.HitOwner
	sa.unmounted = true
	sa.anchor.OnUnmount = nil
	hk.rtAnchorIdx = 0
	if v.liveRtAnchors > 0 {
		v.liveRtAnchors--
	}
	if onUnmount != nil {
		onUnmount()
	}
	if int(idx) < len(v.rtAnchors) {
		v.rtAnchors[idx] = nodeSurfaceAnchor{}
	}
	v.freeRtAnchors = append(v.freeRtAnchors, idx)
	if hitOwner != 0 && v.surf != nil && v.surf.Hit() != nil {
		v.surf.Hit().RemoveOwner(hitOwner)
	}
}

func (v *View) nodeHasAnchor(n *hotNode) bool {
	if v.liveRtAnchors == 0 || n == nil || n.coldLayout == 0 {
		return false
	}
	hkIdx := v.coldLayouts.at(int(n.coldLayout)).hookIdx
	if hkIdx == 0 || v.nodeHooks.at(int(hkIdx)).rtAnchorIdx == 0 {
		return false
	}
	return v.rtAnchors[v.nodeHooks.at(int(hkIdx)).rtAnchorIdx].fn != nil
}

func (v *View) invalidateAnchorNodes() {
	if v.liveRtAnchors == 0 {
		return
	}
	for i := 1; i < len(v.rtAnchors); i++ {
		sa := &v.rtAnchors[i]
		if sa.node != 0 && sa.fn != nil {
			sa.dirty = true
			v.markNodeDirty(sa.node, nodeDirtyCommit)
		}
	}
}

func (v *View) pruneDroppedDrawAndAnchor(id NodeID) {
	if v.liveDraws == 0 && v.liveRtAnchors == 0 {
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
	hk := v.nodeHooks.at(int(hkIdx))
	if hk.drawIdx != 0 {
		nd := &v.drawNodes[hk.drawIdx]
		if nd.drawFn == nil && nd.overFn == nil {
			v.freeNodeDraw(hk)
		}
	}
	if hk.rtAnchorIdx != 0 && v.rtAnchors[hk.rtAnchorIdx].fn == nil {
		v.freeNodeAnchor(hk)
	}
}

// Anchor attaches a retained L1 anchor callback to this node.
//
// L2 allocates an isolated scene.LayerID participating in layout, clipping, scroll,
// and z-order, invoking fn on mount and whenever Bounds, VisibleRect, Visible,
// Layer, or the owning build changes. On unmount or View.Detach, OnUnmount fires
// once cleanly and retained hit regions / layer resources are freed automatically.
func (h Handle) Anchor(fn func(a *NodeAnchor)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	n := v.nodes.at(int(h.id))
	if fn == nil {
		if n.coldLayout != 0 && v.coldLayouts.at(int(n.coldLayout)).hookIdx != 0 {
			hk := v.nodeHooks.at(int(v.coldLayouts.at(int(n.coldLayout)).hookIdx))
			if hk.rtAnchorIdx != 0 {
				v.freeNodeAnchor(hk)
				v.markNodeDirty(h.id, nodeDirtyCommit)
			}
		}
		return h
	}
	hk := v.allocNodeHook(h.id, v.allocColdLayout(n))
	sa := v.allocNodeAnchor(h.id, hk)
	sa.fn = fn
	sa.dirty = true
	v.markNodeDirty(h.id, nodeDirtyCommit)
	return h
}

func (v *View) syncNodeAnchor(id NodeID, layer scene.LayerID, w, h float32) {
	if v.liveRtAnchors == 0 {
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
	hk := v.nodeHooks.at(int(hkIdx))
	if hk.rtAnchorIdx == 0 {
		return
	}
	sa := &v.rtAnchors[hk.rtAnchorIdx]
	if sa.fn == nil {
		v.freeNodeAnchor(hk)
		return
	}

	bounds, visRect := v.nodeBoundsAndVisible(id)
	if bounds.W != float64(w) || bounds.H != float64(h) {
		bounds.W = float64(w)
		bounds.H = float64(h)
	}

	curScale := v.commitScale()
	repackEpoch := v.atlasRepackEpoch()
	v.lastAnchorRepackEpoch = repackEpoch

	sa.anchor.Surface = v.surf
	sa.anchor.Layer = layer
	if sa.anchor.HitOwner == 0 && v.surf != nil {
		sa.anchor.HitOwner = v.surf.AllocHitOwner()
	}
	sa.anchor.Bounds = bounds
	sa.anchor.VisibleRect = visRect
	sa.anchor.Scale = curScale
	sa.anchor.AtlasEpoch = repackEpoch
	sa.anchor.Visible = true

	if !sa.mounted || sa.dirty || sa.lastLayer != layer ||
		sa.lastBounds != bounds || sa.lastVisibleRect != visRect || !sa.lastVisible ||
		sa.lastScale != curScale || sa.lastAtlasEpoch != repackEpoch {
		sa.mounted = true
		sa.unmounted = false
		sa.dirty = false
		sa.lastLayer = layer
		sa.lastBounds = bounds
		sa.lastVisibleRect = visRect
		sa.lastScale = curScale
		sa.lastAtlasEpoch = repackEpoch
		sa.lastVisible = true
		sa.fn(&sa.anchor)
	}
}

func (v *View) refreshAnchorsOnMotion() {
	if v.liveRtAnchors == 0 {
		return
	}
	curScale := v.commitScale()
	repackEpoch := v.atlasRepackEpoch()
	v.lastAnchorRepackEpoch = repackEpoch
	for i := 1; i < len(v.rtAnchors); i++ {
		sa := &v.rtAnchors[i]
		if sa.node == 0 || !sa.mounted || sa.unmounted || !sa.lastVisible || sa.fn == nil {
			continue
		}
		if int(sa.node) >= v.nodes.len() || !v.nodes.at(int(sa.node)).isAlive() || !v.isNodeVisibleInTree(sa.node) {
			continue
		}
		bounds, visRect := v.nodeBoundsAndVisible(sa.node)
		if bounds == sa.lastBounds && visRect == sa.lastVisibleRect &&
			sa.lastScale == curScale && sa.lastAtlasEpoch == repackEpoch {
			continue
		}
		sa.anchor.Bounds = bounds
		sa.anchor.VisibleRect = visRect
		sa.anchor.Scale = curScale
		sa.anchor.AtlasEpoch = repackEpoch
		sa.lastBounds = bounds
		sa.lastVisibleRect = visRect
		sa.lastScale = curScale
		sa.lastAtlasEpoch = repackEpoch
		sa.fn(&sa.anchor)
	}
}

func (v *View) hideNodeAnchor(id NodeID) {
	if v.liveRtAnchors == 0 {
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
	idx := v.nodeHooks.at(int(hkIdx)).rtAnchorIdx
	if idx == 0 {
		return
	}
	sa := &v.rtAnchors[idx]
	if sa.mounted && !sa.unmounted && sa.lastVisible && sa.fn != nil {
		sa.anchor.Visible = false
		sa.anchor.VisibleRect = geom.RectF{}
		sa.lastVisible = false
		sa.lastVisibleRect = geom.RectF{}
		sa.fn(&sa.anchor)
	}
}
