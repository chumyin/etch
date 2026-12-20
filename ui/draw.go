package ui

import (
	"ekesti.dev/etch/gfx/geom"
)

type drawNodeState struct {
	fn      func(*Canvas, geom.RectF)
	overFn  func(*Canvas, geom.RectF)
	seg     retainedSeg
	segRect [4]float32
}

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
			if ds.seg.segID != 0 && v.hasEmittedOnce {
				v.deletedSegIDs = append(v.deletedSegIDs, ds.seg.segID)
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

func (v *View) requestDrawRef(id NodeID, gen uint32) {
	v.enqueuePendingDraw(pendingDraw{id: id, gen: gen})
}
