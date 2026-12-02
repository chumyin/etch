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
	Surface   *engine.Surface
	Layer     scene.LayerID
	HitOwner  uint32
	Bounds    geom.RectF // Window-space resolved DIPs; Layer origin is (0, 0).
	Visible   bool
	OnUnmount func()
}

type nodeSurfaceAnchor struct {
	node        NodeID
	fn          func(a *NodeAnchor)
	anchor      NodeAnchor
	mounted     bool
	unmounted   bool
	lastBounds  geom.RectF
	lastVisible bool
	lastLayer   scene.LayerID
	dirty       bool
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
	return &v.rtAnchors[idx]
}

func (v *View) freeNodeAnchor(hk *nodeHook) {
	if hk == nil || hk.rtAnchorIdx == 0 {
		return
	}
	idx := hk.rtAnchorIdx
	sa := &v.rtAnchors[idx]
	if sa.mounted && !sa.unmounted {
		sa.unmounted = true
		if sa.anchor.OnUnmount != nil {
			fn := sa.anchor.OnUnmount
			sa.anchor.OnUnmount = nil
			fn()
		}
	}
	if sa.anchor.HitOwner != 0 && v.surf != nil && v.surf.Hit() != nil {
		v.surf.Hit().RemoveOwner(sa.anchor.HitOwner)
	}
	*sa = nodeSurfaceAnchor{}
	v.freeRtAnchors = append(v.freeRtAnchors, idx)
	hk.rtAnchorIdx = 0
}

func (v *View) nodeHasAnchor(n *hotNode) bool {
	if n == nil || n.coldLayout == 0 {
		return false
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 || v.nodeHooks[hkIdx].rtAnchorIdx == 0 {
		return false
	}
	return v.rtAnchors[v.nodeHooks[hkIdx].rtAnchorIdx].fn != nil
}

func (v *View) pruneDroppedDrawAndAnchor(id NodeID) {
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 {
		return
	}
	hk := &v.nodeHooks[hkIdx]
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
// and z-order, invoking fn on mount and whenever Bounds, Visible, Layer, or the
// owning build changes. On unmount or View.Detach, OnUnmount fires once cleanly
// and retained hit regions / layer resources are freed automatically.
func (h Handle) Anchor(fn func(a *NodeAnchor)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	n := &v.nodes[h.id]
	if fn == nil {
		if n.coldLayout != 0 && v.coldLayouts[n.coldLayout].hookIdx != 0 {
			hk := &v.nodeHooks[v.coldLayouts[n.coldLayout].hookIdx]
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
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 {
		return
	}
	hk := &v.nodeHooks[hkIdx]
	if hk.rtAnchorIdx == 0 {
		return
	}
	sa := &v.rtAnchors[hk.rtAnchorIdx]
	if sa.fn == nil {
		v.freeNodeAnchor(hk)
		return
	}

	wx, wy := v.nodeWorldOrigin(id)
	bounds := geom.RectF{X: float64(wx), Y: float64(wy), W: float64(w), H: float64(h)}

	sa.anchor.Surface = v.surf
	sa.anchor.Layer = layer
	if sa.anchor.HitOwner == 0 && v.surf != nil {
		sa.anchor.HitOwner = v.surf.AllocHitOwner()
	}
	sa.anchor.Bounds = bounds
	sa.anchor.Visible = true

	if !sa.mounted || sa.dirty || sa.lastLayer != layer || sa.lastBounds != bounds || !sa.lastVisible {
		sa.mounted = true
		sa.unmounted = false
		sa.dirty = false
		sa.lastLayer = layer
		sa.lastBounds = bounds
		sa.lastVisible = true
		sa.fn(&sa.anchor)
	}
}

func (v *View) hideNodeAnchor(id NodeID) {
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 {
		return
	}
	idx := v.nodeHooks[hkIdx].rtAnchorIdx
	if idx == 0 {
		return
	}
	sa := &v.rtAnchors[idx]
	if sa.mounted && !sa.unmounted && sa.lastVisible && sa.fn != nil {
		sa.anchor.Visible = false
		sa.lastVisible = false
		sa.fn(&sa.anchor)
	}
}
