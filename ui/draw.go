package ui

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
)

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
	if hkIdx == 0 || v.nodeHooks.at(int(hkIdx)).drawIdx == 0 {
		return
	}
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
