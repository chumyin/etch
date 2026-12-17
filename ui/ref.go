package ui

import (
	"fmt"
	"sync/atomic"

	"github.com/ekesti/etch/gfx/geom"
)

// Ref is an opaque, scope-safe handle bound to a single retained UI node via
// Handle.Ref. Unlike string or integer NodeKeys, Refs cannot collide across
// siblings or cards, require zero map lookups for Focus/AnchorTo/ScrollIntoView/RequestDraw,
// and become invalid deterministically when the target node unmounts.
type Ref struct {
	v           atomic.Pointer[View]
	bound       atomic.Uint64 // (uint64(gen) << 32) | uint64(id)
	lastBindSeq uint64
}

func packRefBound(id NodeID, gen uint32) uint64 {
	return (uint64(gen) << 32) | uint64(id)
}

func unpackRefBound(b uint64) (NodeID, uint32) {
	return NodeID(uint32(b)), uint32(b >> 32)
}

// NewRef allocates an unbound Ref. Prefer UseRef(c) inside View builders so the
// Ref is retained automatically across rebuilds.
func NewRef() *Ref {
	return &Ref{}
}

// UseRef pins a Ref to the active build position via Use.
func UseRef(c *Ctx) *Ref {
	r := Use(c, NewRef)
	if r != nil && r.v.Load() == nil && c != nil && c.v != nil {
		r.v.Store(c.v)
	}
	return r
}

func (r *Ref) nodeID() NodeID {
	if r == nil {
		return 0
	}
	v := r.v.Load()
	if v == nil || v.detached.Load() {
		return 0
	}
	id, gen := unpackRefBound(r.bound.Load())
	if id == 0 {
		return 0
	}
	if int(id) >= v.nodeLen() || !v.hdr(id).isAlive() || v.hdr(id).Gen != gen {
		return 0
	}
	return id
}

// Ref binds this node handle to r for imperative focus, anchoring, scrolling,
// draw requests, and layout bounds queries. Binding the same Ref to multiple live
// nodes in one build pass emits a duplicate_ref warning in dev/uitest builds.
func (h Handle) Ref(r *Ref) Handle {
	if h.id == 0 || r == nil || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	prevID, _ := unpackRefBound(r.bound.Load())
	if r.v.Load() == v && r.lastBindSeq == v.frameSeq && prevID != h.id && v.dev != nil {
		v.emitDevWarning("duplicate_ref", "warning",
			fmt.Sprintf("ref=%p:p=%d:id=%d", r, h.c.curParent, h.id),
			fmt.Sprintf("ui.Ref bound to multiple nodes in the same build pass (#%d and #%d)", prevID, h.id),
			"use a distinct ui.UseRef(c) / ui.NewRef() per target node",
			h.id, h.c.curScope, captureCallerLoc(2))
	}
	r.v.Store(v)
	var gen uint32
	if int(h.id) < v.nodeLen() {
		gen = v.hdr(h.id).Gen
	}
	r.bound.Store(packRefBound(h.id, gen))
	r.lastBindSeq = v.frameSeq
	return h
}

// Key returns the hierarchical NodeKey of the currently bound node (0 if unmounted).
func (r *Ref) Key() NodeKey {
	id := r.nodeID()
	if id == 0 {
		return 0
	}
	v := r.v.Load()
	return v.hdr(id).Key
}

// Focus moves keyboard focus to the node bound to r. Calling Focus during build
// queues a same-frame post-layout focus transition even if h.Ref(r) runs later
// in the same pass.
func (r *Ref) Focus(opts ...FocusOpts) {
	if r == nil {
		return
	}
	v := r.v.Load()
	if v == nil || v.detached.Load() {
		return
	}
	var o FocusOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if len(v.ctx.buildFrames) > 0 {
		v.pendingFocus = pendingFocusReq{ref: r, opts: o, pending: true}
		v.markLayoutDirty()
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
	v := r.v.Load()
	if v.focusedNode == id {
		v.Blur()
	}
}

// IsFocused reports whether the node bound to r currently holds keyboard focus.
func (r *Ref) IsFocused() bool {
	if r != nil {
		if v := r.v.Load(); v != nil {
			v.recordFocusRead()
		}
	}
	id := r.nodeID()
	if id == 0 {
		return false
	}
	v := r.v.Load()
	return v.focusedNode == id && v.isNodeFocusable(id)
}

// IsFocusVisible reports whether the node bound to r should display keyboard focus rings.
func (r *Ref) IsFocusVisible() bool {
	if !r.IsFocused() {
		return false
	}
	return r.v.Load().focusVisible
}

// FocusWithin reports whether the currently focused node is r's node, a descendant,
// or inside a Portal anchored to r's subtree.
func (r *Ref) FocusWithin() bool {
	if r != nil {
		if v := r.v.Load(); v != nil {
			v.recordFocusRead()
		}
	}
	id := r.nodeID()
	if id == 0 {
		return false
	}
	v := r.v.Load()
	if v.focusedNode == 0 || !v.isNodeFocusable(v.focusedNode) {
		return false
	}
	return v.isLogicalDescendantOrEqual(v.focusedNode, id)
}

// ScrollIntoView reveals the node bound to r through ancestor Scroll containers.
// When opts is omitted, defaults to ScrollIntoOpts{}.
func (r *Ref) ScrollIntoView(opts ...ScrollIntoOpts) {
	if r == nil {
		return
	}
	v := r.v.Load()
	if v == nil || v.detached.Load() {
		return
	}
	var o ScrollIntoOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if len(v.ctx.buildFrames) > 0 {
		v.pendingScrolls = append(v.pendingScrolls, pendingScrollIntoReq{ref: r, opts: o})
		v.markLayoutDirty()
		return
	}
	if id := r.nodeID(); id != 0 {
		v.execScrollIntoViewID(id, o)
	}
}

// RequestDraw schedules a zero-rebuild commit of the node's Draw/DrawOver hook.
// Safe to call both during a frame pass and from background goroutines without
// touching the UI tree or key index.
func (r *Ref) RequestDraw() {
	if r == nil {
		return
	}
	v := r.v.Load()
	if v == nil || v.detached.Load() {
		return
	}
	id, gen := unpackRefBound(r.bound.Load())
	if id == 0 {
		return
	}
	v.requestDrawRef(id, gen)
}

// Bounds returns the resolved bounds of the bound node in surface DIPs,
// along with whether the ref is currently mounted.
func (r *Ref) Bounds() (geom.RectF, bool) {
	id := r.nodeID()
	if id == 0 {
		return geom.RectF{}, false
	}
	v := r.v.Load()
	v.realizeDeferredAncestors(id)
	b, _ := v.nodeBoundsAndVisible(id)
	return b, true
}
