package ui

import (
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/hit"
)

type hoverChannelBind struct {
	ch   rt.ChannelID
	spec SpringSpec
}

var groupHoverCtx = NewContext[rt.ChannelID](0)

func defaultHoverFloatSpring() SpringSpec {
	return SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}
}

func (v *View) bindHoverChannelNode(id NodeID, ch rt.ChannelID, spec SpringSpec) {
	if v == nil || id == 0 || !ch.Valid() {
		return
	}
	setNodeSparse(v, id, sparseHoverChannel, &v.hoverChannels, hoverChannelBind{ch: ch, spec: spec})
	v.hdr(id).HitFlags |= uint16(hit.FlagHoverable)
	v.markNodeDirty(id, nodeDirtySubtreeEmit)
}

func (c *Ctx) floatForChannel(ch rt.ChannelID) Float {
	if c == nil || c.v == nil || c.v.surf == nil || !ch.Valid() {
		return ConstFloat(0)
	}
	var cur float32
	if val, ok := c.v.surf.ChannelBank().Value(ch); ok {
		cur = val
	}
	return Float{
		val:    cur,
		handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, ch: ch, val: cur}),
	}
}

// Group wraps fn in a container whose pointer-hover chain drives ui.GroupHover(c)
// purely in L1 without rebuilding L2 when hovering the group or its descendants.
func Group(c *Ctx, fn func(*Ctx)) Handle {
	return GroupWith(c, defaultHoverFloatSpring(), fn)
}

// GroupWith is like Group, using a custom SpringSpec for the group hover float.
func GroupWith(c *Ctx, spec SpringSpec, fn func(*Ctx)) Handle {
	if !spec.Instant && spec.Stiffness <= 0 {
		spec = defaultHoverFloatSpring()
	}
	if c == nil || c.v == nil || c.v.surf == nil {
		h := Box(c)
		if fn != nil {
			h.Body(func() { fn(c) })
		}
		return h
	}
	h := Box(c)
	sl, _ := c.acquireMotionSlot(rt.ChanSpring, 0)
	if sl != nil && sl.ch.Valid() {
		c.v.bindHoverChannelNode(h.id, sl.ch, spec)
		if fn != nil {
			Provide(c, groupHoverCtx, sl.ch, func() {
				h.Body(func() { fn(c) })
			})
		}
		return h
	}
	if fn != nil {
		h.Body(func() { fn(c) })
	}
	return h
}

// GroupHover returns the enclosing Group's live L1 hover Float [0..1] (0 when unhovered, 1 when hovered).
func GroupHover(c *Ctx) Float {
	if c == nil {
		return ConstFloat(0)
	}
	ch := Read(c, groupHoverCtx)
	return c.floatForChannel(ch)
}

// HoverFloat attaches an L1 hover-driven Float [0..1] directly to h with zero L2 rebuilds on hover.
func (h Handle) HoverFloat(spec ...SpringSpec) Float {
	if h.id == 0 || h.c == nil || h.c.v == nil || h.c.v.surf == nil {
		return ConstFloat(0)
	}
	sp := defaultHoverFloatSpring()
	if len(spec) > 0 {
		sp = spec[0]
		if !sp.Instant && sp.Stiffness <= 0 {
			sp = defaultHoverFloatSpring()
		}
	}
	sl, _ := h.c.acquireMotionSlot(rt.ChanSpring, 0)
	if sl == nil || !sl.ch.Valid() {
		return ConstFloat(0)
	}
	h.c.v.bindHoverChannelNode(h.id, sl.ch, sp)
	return h.c.floatForChannel(sl.ch)
}
