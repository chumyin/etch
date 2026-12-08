package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
)

// NodeAnchor exposes a retained L1 surface and isolated layer bound to
// an L2 UI node's layout box, clip/scroll chain, z-order, and unmount lifecycle.
type NodeAnchor struct {
	Surface     *engine.Surface
	OnUnmount   func()
	Bounds      geom.RectF // Window-space resolved DIPs; Layer origin is (0, 0).
	VisibleRect geom.RectF // Clipped visible rectangle in layer-local DIPs.
	AtlasEpoch  uint64
	HitOwner    uint32
	Scale       float32
	Visible     bool
}

	fn              func(a *NodeAnchor)
	anchor          NodeAnchor
	lastBounds      geom.RectF
	lastVisibleRect geom.RectF
	lastAtlasEpoch  uint64
	node            NodeID
	lastScale       float32
	mounted         bool
	unmounted       bool
	lastVisible     bool
	dirty           bool
}

}

func (v *View) freeNodeAnchor(hk *nodeHook) {
	if hk == nil || hk.rtAnchorIdx == 0 {
		return
	}
	idx := hk.rtAnchorIdx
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
	if hitOwner != 0 && v.surf != nil && v.surf.Hit() != nil {
		v.surf.Hit().RemoveOwner(hitOwner)
	}
}

}

		}
	}
}

func (v *View) pruneDroppedDrawAndAnchor(id NodeID) {
	if v.liveDraws == 0 && v.liveRtAnchors == 0 {
		return
	}
	n := v.nodes.at(int(id))
		v.freeNodeAnchor(hk)
	}
}

// Anchor attaches a retained L1 anchor callback to this node.
//
// TODO(lavender-wave4): wire onto FrameSnapshot Anchors.
func (h Handle) Anchor(fn func(a *NodeAnchor)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	n := v.nodes.at(int(h.id))
	if fn == nil {
	return h
}

