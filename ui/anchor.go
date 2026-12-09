package ui

import (
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt"
)

type NodeAnchor struct {
	Surface             *rt.Surface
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

var (
	nodeAnchorMu  sync.Mutex
	nodeAnchorMap = map[*View]map[NodeID]*nodeAnchorEntry{}
)

func (h Handle) Anchor(fn func(a *NodeAnchor)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	nodeAnchorMu.Lock()
	defer nodeAnchorMu.Unlock()
	m := nodeAnchorMap[v]
	if fn == nil {
		if ent := m[h.id]; ent != nil {
			if ent.anchor.OnUnmount != nil {
				ent.anchor.OnUnmount()
			}
			delete(m, h.id)
		}
		return h
	}
	if m == nil {
		m = make(map[NodeID]*nodeAnchorEntry, 4)
		nodeAnchorMap[v] = m
	}
	ent := m[h.id]
	if ent == nil {
		ent = &nodeAnchorEntry{}
		m[h.id] = ent
	}
	ent.fn, ent.anchor.Surface = fn, v.surf
	v.hdr(h.id).Flags |= nodeFlagAnchor
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

func (v *View) syncNodeAnchors() {
	if v == nil {
		return
	}
	nodeAnchorMu.Lock()
	m := nodeAnchorMap[v]
	var toRun []*nodeAnchorEntry
	for id, ent := range m {
		if !v.nodeAlive(id) {
			if ent.anchor.OnUnmount != nil {
				ent.anchor.OnUnmount()
			}
			delete(m, id)
			continue
		}
		b, vis := v.nodeBoundsAndVisible(id)
		if v.surf != nil {
			if !v.asyncL2.Load() {
				if r, ok := v.surf.ResolveAnchor(uint64(id)); ok {
					b = r
				}
			}
			ent.anchor.Scale = v.surf.Scale()
		}
		ent.anchor.Surface, ent.anchor.Bounds, ent.anchor.VisibleRect = v.surf, b, vis
		ent.anchor.Visible = v.isNodeVisibleInTree(id) && vis.W > 0 && vis.H > 0
		if ent.fn != nil {
			toRun = append(toRun, ent)
		}
	}
	nodeAnchorMu.Unlock()
	for _, ent := range toRun {
		ent.fn(&ent.anchor)
	}
}
