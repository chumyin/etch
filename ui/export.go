package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/rt"
)

// ExportLayer marks this subtree as a persistent zero-copy GPU export target
// readable by downstream samplers or offscreen hosts via ExportPassReader.
func (h Handle) ExportLayer(id uint16, exportOnly bool) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || id == 0 {
		return h
	}
	vis := h.c.v.vis(h.id)
	vis.ExportID, vis.ExportOnly, vis.HasExport = id, exportOnly, true
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// MaskLayer attaches a hardware alpha/luminance mask pass to this node's layer.
func (h Handle) MaskLayer(mode scene.MaskMode) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	vis := h.c.v.vis(h.id)
	vis.Mask, vis.Isolate = mode, vis.Isolate || mode != scene.MaskNone
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// LayerEffect applies combined GPU Gaussian blur and color filter `[sat, contrast, brightness, gray]`
// onto an isolated layer without spilling scratch memory beyond EffectPad ROI.
func (h Handle) LayerEffect(blurRadius float32, cf [4]float32) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	vis := h.c.v.vis(h.id)
	vis.BlurRadius, vis.ColorFilter, vis.HasColorFilter, vis.Isolate = max(blurRadius, 0), cf, cf != ([4]float32{}), true
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// BackdropBlur samples and blurs content strictly behind this node using coalesced RDG ROI passes.
func (h Handle) BackdropBlur(radius float32) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	h.c.v.vis(h.id).BackdropBlur = max(radius, 0)
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// LayoutTransitionOpts configures declarative L1 FLIP position and/or size transitions on a Handle.
// When Key is zero, the node's own ui.Key identity is used; when both Position and Size are false, Position defaults to true.
type LayoutTransitionOpts struct {
	Key            uint64
	Position, Size bool
	Spring         SpringSpec
}

// LayoutTransition binds a stable L1 layout-transition so L1 ChannelBank smoothly
// interpolates position and/or size (background, border, clip rect) shifts across commits without L2 rebuilds.
func (h Handle) LayoutTransition(opts LayoutTransitionOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	key := opts.Key
	if key == 0 {
		key = uint64(h.c.v.hdr(h.id).Key)
	}
	if key == 0 {
		return h
	}
	flags := uint8(0)
	if opts.Position || !opts.Size {
		flags |= rt.FLIPFlagPosition
	}
	if opts.Size {
		flags |= rt.FLIPFlagSize
	}
	return h.setFLIP(key, flags, opts.Spring != (SpringSpec{}), opts.Spring)
}

// FLIP binds a stable L1 layout-transition identity so L1 ChannelBank smoothly
// interpolates position shifts across FrameSnapshot publishes without L2 rebuilds.
func (h Handle) FLIP(key uint64, spec ...SpringSpec) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || key == 0 {
		return h
	}
	var sp SpringSpec
	if len(spec) > 0 {
		sp = spec[0]
	}
	return h.setFLIP(key, rt.FLIPFlagPosition, len(spec) > 0, sp)
}

func (h Handle) setFLIP(key uint64, flags uint8, hasSpec bool, sp SpringSpec) Handle {
	v, vis := h.c.v, h.c.v.vis(h.id)
	vis.FLIPKey, vis.FLIPFlags, vis.HasFLIP, vis.HasFLIPSpec = key, flags, true, hasSpec
	if hasSpec {
		setNodeSparse(v, h.id, sparseFLIPSpec, &v.flipSpecs, sp)
	} else if v.hdr(h.id).SparseMask&sparseFLIPSpec != 0 {
		delSparse(v.flipSpecs, h.id)
		v.hdr(h.id).SparseMask &^= sparseFLIPSpec
	}
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// Interactive configures zero-idle-cost L1 Transient Hover Leasing on h.
func (h Handle) Interactive(spec Style, spring ...SpringSpec) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	var sp SpringSpec
	if len(spring) > 0 {
		sp = spring[0]
	}
	v := h.c.v
	in := v.ensureInteract(h.id)
	in.hover, in.hasHover = HoverSpec{Style: spec, Spring: sp}, true
	v.hdr(h.id).HitFlags |= 1 // hit.FlagHoverable
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}
