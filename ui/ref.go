package ui

import (
	"fmt"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
)

// Ref is an opaque, scope-safe handle bound to a single retained UI node via
// Handle.Ref. Unlike string or integer NodeKeys, Refs cannot collide across
// siblings or cards, require zero map lookups for Focus/AnchorTo/ScrollIntoView,
// and become invalid deterministically when the target node unmounts.
type Ref struct {
	v           *View
	id          NodeID
	gen         uint32
	lastBindSeq uint64
}

// NewRef allocates an unbound Ref. Prefer UseRef(c) inside View builders so the
// Ref is retained automatically across rebuilds.
func NewRef() *Ref {
	return &Ref{}
}

// UseRef pins a Ref to the active build position via Use.
func UseRef(c *Ctx) *Ref {
	r := Use(c, NewRef)
	if r != nil && r.v == nil && c != nil {
		r.v = c.v
	}
	return r
}

func (r *Ref) nodeID() NodeID {
	if r == nil || r.v == nil || r.v.detached.Load() || r.id == 0 {
		return 0
	}
	v := r.v
	if int(r.id) >= len(v.nodes) || !v.nodes[r.id].isAlive() {
		return 0
	}
	if int(r.id) >= len(v.nodeGen) || v.nodeGen[r.id] != r.gen {
		return 0
	}
	return r.id
}

// Ref binds this node handle to r for imperative focus, anchoring, scrolling,
// draw requests, and layout bounds queries. Binding the same Ref to multiple live
// nodes in one build pass emits a duplicate_ref warning in dev/uitest builds.
func (h Handle) Ref(r *Ref) Handle {
	if h.id == 0 || r == nil || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	if r.v == v && r.lastBindSeq == v.frameSeq && r.id != h.id && v.dev != nil {
		v.emitDevWarning("duplicate_ref", "warning",
			fmt.Sprintf("ref=%p:p=%d:id=%d", r, h.c.curParent, h.id),
			fmt.Sprintf("ui.Ref bound to multiple nodes in the same build pass (#%d and #%d)", r.id, h.id),
			"use a distinct ui.UseRef(c) / ui.NewRef() per target node",
			h.id, h.c.curScope, captureCallerLoc(2))
	}
	r.v = v
	r.id = h.id
	if int(h.id) < len(v.nodeGen) {
		r.gen = v.nodeGen[h.id]
	}
	r.lastBindSeq = v.frameSeq
	return h
}

// Key returns the hierarchical NodeKey of the currently bound node (0 if unmounted).
func (r *Ref) Key() NodeKey {
	id := r.nodeID()
	if id == 0 {
		return 0
	}
	r.v.ensureNodeKeyIndexed(id)
	return r.v.nodes[id].key
}

// Focus moves keyboard focus to the node bound to r. Calling Focus during build
// queues a same-frame post-layout focus transition even if h.Ref(r) runs later
// in the same pass.
func (r *Ref) Focus(opts ...FocusOpts) {
	if r == nil || r.v == nil || r.v.detached.Load() {
		return
	}
	v := r.v
	var o FocusOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if len(v.ctx.buildFrames) > 0 {
		v.pendingFocus = pendingFocusReq{ref: r, opts: o, pending: true}
		if v.surf != nil {
			v.surf.MarkDirty(input.DirtyLayout)
		}
		return
	}
	id := r.nodeID()
	if id == 0 || !v.isNodeFocusable(id) {
		return
	}
	v.setFocusedNode(id, o, !o.Quiet)
}

// Blur clears focus if the node bound to r currently holds keyboard focus.
func (r *Ref) Blur() {
	id := r.nodeID()
	if id == 0 {
		return
	}
	if r.v.focusedNode == id {
		r.v.Blur()
	}
}

// IsFocused reports whether the node bound to r currently holds keyboard focus.
func (r *Ref) IsFocused() bool {
	id := r.nodeID()
	return id != 0 && r.v.focusedNode == id && r.v.isNodeFocusable(id)
}

// IsFocusVisible reports whether the node bound to r should display keyboard focus rings.
func (r *Ref) IsFocusVisible() bool {
	return r.IsFocused() && r.v.focusVisible
}

// FocusWithin reports whether the currently focused node is r's node or a descendant.
func (r *Ref) FocusWithin() bool {
	id := r.nodeID()
	if id == 0 || r.v.focusedNode == 0 || !r.v.isNodeFocusable(r.v.focusedNode) {
		return false
	}
	return r.v.isDescendantOrEqual(r.v.focusedNode, id)
}

// ScrollIntoView reveals the node bound to r through ancestor Scroll containers.
func (r *Ref) ScrollIntoView(opts ScrollIntoOpts) {
	if r == nil || r.v == nil || r.v.detached.Load() {
		return
	}
	v := r.v
	if len(v.ctx.buildFrames) > 0 {
		v.pendingScrolls = append(v.pendingScrolls, pendingScrollIntoReq{ref: r, opts: opts})
		if v.surf != nil {
			v.surf.MarkDirty(input.DirtyLayout)
		}
		return
	}
	if id := r.nodeID(); id != 0 {
		v.execScrollIntoViewID(id, opts)
	}
}

// RequestDraw schedules a zero-rebuild commit of the node's Draw/DrawOver hook.
func (r *Ref) RequestDraw() {
	if r == nil || r.v == nil || r.v.detached.Load() {
		return
	}
	if k := r.Key(); k != 0 {
		r.v.RequestDraw(k)
	}
}

// Bounds returns the resolved bounds and visible rect of the bound node in surface DIPs.
func (r *Ref) Bounds() (geom.RectF, bool) {
	id := r.nodeID()
	if id == 0 {
		return geom.RectF{}, false
	}
	b, _ := r.v.nodeBoundsAndVisible(id)
	return b, true
}
