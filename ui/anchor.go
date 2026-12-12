package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/rt"
)

type NodeAnchor struct {
	surface             *rt.Surface
	OnUnmount           func()
	Bounds, VisibleRect geom.RectF
	AtlasEpoch          uint64
	HitOwner            uint32
	Scale               float32
	Visible             bool
}

type nodeAnchorEntry struct {
	fn     func(a *NodeAnchor)
	anchor NodeAnchor
}

func (h Handle) Anchor(fn func(a *NodeAnchor)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	if fn == nil {
		v.detachNodeAnchor(h.id)
		return h
	}
	if v.nodeAnchors == nil {
		v.nodeAnchors = make(map[NodeID]*nodeAnchorEntry, 4)
	}
	ent := v.nodeAnchors[h.id]
	if ent == nil {
		ent = &nodeAnchorEntry{}
		v.nodeAnchors[h.id] = ent
	}
	ent.fn, ent.anchor.surface = fn, v.surf
	v.hdr(h.id).Flags |= nodeFlagAnchor
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

func (v *View) detachNodeAnchor(id NodeID) {
	if v == nil || id == 0 || len(v.nodeAnchors) == 0 {
		return
	}
	ent := v.nodeAnchors[id]
	if ent == nil {
		return
	}
	delete(v.nodeAnchors, id)
	if ent.anchor.OnUnmount != nil {
		ent.anchor.OnUnmount()
	}
}

func (v *View) clearAllNodeAnchors() {
	if v == nil || len(v.nodeAnchors) == 0 {
		return
	}
	for id, ent := range v.nodeAnchors {
		delete(v.nodeAnchors, id)
		if ent != nil && ent.anchor.OnUnmount != nil {
			ent.anchor.OnUnmount()
		}
	}
}

func (v *View) syncNodeAnchors() {
	if v == nil || len(v.nodeAnchors) == 0 {
		return
	}
	var toRun []*nodeAnchorEntry
	for id, ent := range v.nodeAnchors {
		if !v.nodeAlive(id) {
			delete(v.nodeAnchors, id)
			if ent != nil && ent.anchor.OnUnmount != nil {
				ent.anchor.OnUnmount()
			}
			continue
		}
		b, vis := v.nodeBoundsAndVisible(id)
		if v.surf != nil {
			if r, ok := v.surf.ResolveAnchor(uint64(id)); ok {
				b = r
			}
			ent.anchor.Scale = v.surf.Scale()
		}
		ent.anchor.surface, ent.anchor.Bounds, ent.anchor.VisibleRect = v.surf, b, vis
		ent.anchor.Visible = v.isNodeVisibleInTree(id) && vis.W > 0 && vis.H > 0
		if ent.fn != nil {
			toRun = append(toRun, ent)
		}
	}
	for _, ent := range toRun {
		ent.fn(&ent.anchor)
	}
}
