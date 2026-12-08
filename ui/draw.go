package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt"
)

func Draw(c *Ctx, fn func(*rt.Encoder, geom.RectF)) Handle { return Box(c).Draw(fn) }

func (h Handle) Draw(fn func(*rt.Encoder, geom.RectF)) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	if fn == nil {
		delete(v.draws, h.id)
		return h
	}
	if v.draws == nil {
		v.draws = make(map[NodeID]func(*rt.Encoder, geom.RectF), 8)
	}
	v.draws[h.id] = fn
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

func (v *View) RequestDraw(key NodeKey) {
	if v != nil && !v.detached.Load() && key != 0 {
		if id := v.resolveNodeKey(key); id != 0 {
			v.markNodeDirty(id, nodeDirtySubtreeEmit)
			v.markLayoutDirty()
		}
	}
}

func (v *View) requestDrawRef(id NodeID, gen uint32) {
	if v == nil || v.detached.Load() || !v.nodeAlive(id) || v.headers[id].Gen != gen {
		return
	}
	v.markNodeDirty(id, nodeDirtySubtreeEmit)
	v.markLayoutDirty()
}
