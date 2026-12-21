package ui

import (
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/rt/hit"
)

type hoverChannelBind struct {
	ch   rt.ChannelID
	spec SpringSpec
}

func defaultHoverFloatSpring() SpringSpec {
	return SpringSpec{Stiffness: 380, Damping: 32, Mass: 1}
}

func (v *Root) bindHoverChannelNode(id NodeID, ch rt.ChannelID, spec SpringSpec) {
	if v == nil || id == 0 || !ch.Valid() {
		return
	}
	setNodeSparse(v, id, sparseHoverChannel, &v.hoverChannels, hoverChannelBind{ch: ch, spec: spec})
	v.hdr(id).HitFlags |= uint16(hit.FlagHoverable)
	v.markNodeDirty(id, nodeDirtySubtreeEmit)
}

func (c *Ctx) floatForChannel(ch rt.ChannelID) Channel {
	if c == nil || c.v == nil || c.v.surf == nil || !ch.Valid() {
		return ConstChannel(0)
	}
	var cur float32
	if val, ok := c.v.surf.ChannelBank().Value(ch); ok {
		cur = val
	}
	return Channel{
		val:    cur,
		handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, ch: ch, val: cur}),
		ch:     ch,
	}
}

// HoverChannel attaches an L1 hover-driven Channel [0..1] directly to h with zero L2 rebuilds on hover.
func (h Node) HoverChannel(spec ...SpringSpec) Channel {
	if h.id == 0 || h.c == nil || h.c.v == nil || h.c.v.surf == nil {
		return ConstChannel(0)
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
		return ConstChannel(0)
	}
	h.c.v.bindHoverChannelNode(h.id, sl.ch, sp)
	return h.c.floatForChannel(sl.ch)
}
