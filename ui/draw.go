package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt"
)

type drawNodeState struct {
	fn           func(*Canvas, geom.RectF)
	overFn       func(*Canvas, geom.RectF)
	segID        rt.SegmentID
	segCtx       segEmitCtx
	segAbsX      float32
	segAbsY      float32
	segRect      [4]float32
	segLocalBnds geom.RectF
	segHasBnds   bool
	segValid     bool
	segDevOn     bool
}

// Draw creates an empty layout Box with a retained custom Canvas draw callback.
func Draw(c *Ctx, fn func(*Canvas, geom.RectF)) Handle { return Box(c).Draw(fn) }

func (v *View) ensureDrawState(id NodeID) *drawNodeState {
	if v.draws == nil {
		v.draws = make(map[NodeID]*drawNodeState)
	}
	ds := v.draws[id]
	if ds == nil {
		ds = &drawNodeState{}
		setNodeSparse(v, id, sparseDraw, &v.draws, ds)
	} else {
		v.hdr(id).SparseMask |= sparseDraw
	}
	return ds
}

func (v *View) setDrawCallback(id NodeID, over bool, fn func(*Canvas, geom.RectF)) {
	ds := v.draws[id]
	if fn == nil {
		if ds == nil {
			return
		}
		if over {
			ds.overFn = nil
		} else {
			ds.fn = nil
		}
		if ds.fn == nil && ds.overFn == nil {
			if ds.segID != 0 && v.hasEmittedOnce {
				v.deletedSegIDs = append(v.deletedSegIDs, ds.segID)
				v.orderEmitDirty = true
			}
			v.hdr(id).SparseMask &^= sparseDraw
			delete(v.draws, id)
		}
		v.markNodeDirty(id, nodeDirtySubtreeEmit)
		return
	}
	ds = v.ensureDrawState(id)
	if over {
		ds.overFn = fn
	} else {
		ds.fn = fn
	}
	v.markNodeDirty(id, nodeDirtySubtreeEmit)
}

// Draw attaches a custom GPU drawing callback rendered before h's children.
func (h Handle) Draw(fn func(*Canvas, geom.RectF)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	h.c.v.setDrawCallback(h.id, false, fn)
	return h
}

// DrawOver attaches a custom GPU overlay callback rendered after h's children (within h's clip/layer).
func (h Handle) DrawOver(fn func(*Canvas, geom.RectF)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	h.c.v.setDrawCallback(h.id, true, fn)
	return h
}

// RequestDraw marks the node identified by key as dirty for scene re-emission without forcing layout.
func (v *View) RequestDraw(key NodeKey) {
	if v != nil && !v.detached.Load() && key != 0 {
		if id := v.resolveNodeKey(key); id != 0 {
			v.markNodeDirty(id, nodeDirtySubtreeEmit)
			v.markEmitDirty()
		}
	}
}

func (v *View) requestDrawRef(id NodeID, gen uint32) {
	if v == nil || v.detached.Load() || id == 0 {
		return
	}
	v.leafMu.Lock()
	coalesced := false
	for i := range v.pendingDrawLeaves {
		p := &v.pendingDrawLeaves[i]
		if p.id == id && p.gen == gen {
			coalesced = true
			break
		}
	}
	if !coalesced {
		v.pendingDrawLeaves = append(v.pendingDrawLeaves, pendingDrawLeaf{id: id, gen: gen})
	}
	v.leafMu.Unlock()
	v.markEmitDirty()
}
