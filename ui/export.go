package ui

import (
	"ekesti.dev/etch/internal/rt"
)

// exportLayer marks this subtree as a persistent zero-copy GPU export target
// readable by internal offscreen hosts via ExportPassReader.
func (h Node) exportLayer(id uint16, exportOnly bool) Node {
	if h.id == 0 || h.c == nil || h.c.v == nil || id == 0 {
		return h
	}
	vis := h.c.v.vis(h.id)
	vis.ExportID, vis.ExportOnly, vis.HasExport = id, exportOnly, true
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// AnimProp is a bitmask selecting which visual, transform, or FLIP properties
// participate in implicit L1 animation via Anim.Props. The zero value defaults
// to AnimVisual (all visual and transform properties).
type AnimProp uint16

const (
	AnimPos       AnimProp = AnimProp(rt.AnimFlagPos)
	AnimSize      AnimProp = AnimProp(rt.AnimFlagSize)
	AnimBg        AnimProp = AnimProp(rt.AnimFlagBg)
	AnimFg        AnimProp = AnimProp(rt.AnimFlagFg)
	AnimBorder    AnimProp = AnimProp(rt.AnimFlagBorder)
	AnimOpacity   AnimProp = AnimProp(rt.AnimFlagOpacity)
	AnimRadius    AnimProp = AnimProp(rt.AnimFlagRadius)
	AnimTranslate AnimProp = AnimProp(rt.AnimFlagTX | rt.AnimFlagTY)
	AnimScale     AnimProp = AnimProp(rt.AnimFlagSX | rt.AnimFlagSY)
	AnimRotate    AnimProp = AnimProp(rt.AnimFlagRot)

	AnimColors    AnimProp = AnimBg | AnimFg | AnimBorder
	AnimTransform AnimProp = AnimTranslate | AnimScale | AnimRotate
	AnimVisual    AnimProp = AnimProp(rt.AnimFlagsVisual)
	AnimAll       AnimProp = AnimProp(rt.AnimFlagsAll)
)

// Anim configures SwiftUI-style implicit L1 property animation on a Handle.
// On commit, L1 diffs previous vs current committed properties selected by Props
// (defaulting to AnimVisual: Bg, Fg, Border, Opacity, Radius, Translate, Scale,
// Rotate) plus optional FLIP Layout/Size changes, leasing zero-pointer GPU springs
// or transitions with 0 idle channels.
type Anim struct {
	Spring     SpringSpec
	Transition *TransitionSpec
	Key        uint64   // optional explicit identity; defaults to node's NodeKey
	Props      AnimProp // properties to animate; zero defaults to AnimVisual
	Layout     bool     // animate position (FLIP)
	Size       bool     // animate size (FLIP)
}

// Animate enables implicit L1 property animation on h for the properties selected
// by a.Props (defaulting to AnimVisual when zero) and, when a.Layout or a.Size is
// set, 2D FLIP layout transitions.
func (h Node) Animate(a Anim) Node {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	key := a.Key
	if key == 0 {
		key = uint64(v.hdr(h.id).Key)
	}
	if key == 0 {
		return h
	}
	flags := rt.AnimFlags(a.Props) & rt.AnimFlagsAll
	if flags == 0 {
		flags = rt.AnimFlagsVisual
	}
	if a.Layout {
		flags |= rt.AnimFlagPos
	}
	if a.Size {
		flags |= rt.AnimFlagSize
	}
	spec := animNodeSpec{
		key:    key,
		flags:  flags,
		spring: a.Spring,
	}
	if a.Transition != nil {
		spec.useTransition = true
		spec.transition = rt.AnimTransitionFromMotion(*a.Transition)
		if a.Transition.Instant {
			spec.flags |= rt.AnimFlagInstant
		}
	} else if a.Spring.Instant {
		spec.flags |= rt.AnimFlagInstant
	}
	setNodeSparse(v, h.id, sparseAnim, &v.anims, spec)
	v.vis(h.id).HasAnim = true
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// Interactive configures zero-idle-cost L1 transient interactive leasing
// (Hover, Press, and FocusVisible states) on h.
func (h Node) Interactive(spec Interactive) Node {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	v := h.c.v
	in := v.ensureInteract(h.id)
	in.interactive, in.hasInteractive = spec, true
	v.hdr(h.id).HitFlags |= 1 // hit.FlagHoverable
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}
