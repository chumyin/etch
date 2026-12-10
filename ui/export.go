package ui

import "github.com/ekesti/etch/gfx/scene"

// ExportLayer marks this subtree as a persistent zero-copy GPU export target
// readable by downstream samplers or offscreen hosts via ExportPassReader.
func (h Handle) ExportLayer(id uint16, exportOnly bool) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || id == 0 {
		return h
	}
	vis := h.c.v.vis(h.id)
	vis.ExportID = id
	vis.ExportOnly = exportOnly
	vis.HasExport = true
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// MaskLayer attaches a hardware alpha/luminance mask pass to this node's layer.
func (h Handle) MaskLayer(mode scene.MaskMode) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	vis := h.c.v.vis(h.id)
	vis.Mask = mode
	vis.Isolate = vis.Isolate || mode != scene.MaskNone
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
	vis.BlurRadius = max(blurRadius, 0)
	vis.ColorFilter = cf
	vis.HasColorFilter = cf != ([4]float32{})
	vis.Isolate = true
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// BackdropBlur samples and blurs content strictly behind this node using coalesced RDG ROI passes.
func (h Handle) BackdropBlur(radius float32) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	vis := h.c.v.vis(h.id)
	vis.BackdropBlur = max(radius, 0)
	h.c.v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// FLIP binds a stable L1 layout-transition identity so L1 ChannelBank smoothly
// interpolates position shifts across FrameSnapshot publishes without L2 rebuilds.
// When spec is provided, its SpringSpec controls transition physics (or Instant: true suppresses it).
func (h Handle) FLIP(key uint64, spec ...SpringSpec) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil || key == 0 {
		return h
	}
	v := h.c.v
	vis := v.vis(h.id)
	vis.FLIPKey = key
	vis.HasFLIP = true
	if len(spec) > 0 {
		setNodeSparse(v, h.id, sparseFLIPSpec, &v.flipSpecs, spec[0])
		vis.HasFLIPSpec = true
	} else {
		if v.hdr(h.id).SparseMask&sparseFLIPSpec != 0 {
			delSparse(v.flipSpecs, h.id)
			v.hdr(h.id).SparseMask &^= sparseFLIPSpec
		}
		vis.HasFLIPSpec = false
	}
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}

// Interactive configures zero-idle-cost L1 Transient Hover Leasing on h.
// Idle items allocate zero GPU ParamIDs and zero L1 Channel slots until hovered/pressed.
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
	v.hdr(h.id).Flags |= nodeFlagInteractive
	v.hdr(h.id).HitFlags |= 1 // hit.FlagHoverable
	v.markNodeDirty(h.id, nodeDirtySubtreeEmit)
	return h
}
