package scene

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
)

// OverlayCandidate holds resolved world geometry and visual attributes for an
// unoccluded leaf layer eligible for OS compositor overlay lowering.
type OverlayCandidate struct {
	LayerID       LayerID
	Rect          geom.RectF // world rect in surface DIPs
	CornerRadius  float32    // DIPs
	Color         [4]float32 // premultiplied sRGB RGBA (without parent/layer dynamic opacity)
	ParentOpacity float32    // inherited ancestor opacity (excluding target's own Opacity track)
	HasClip       bool
	ClipRect      geom.RectF // world clip rect in surface DIPs
	ClipRadius    float32
	ZOrder        int32
}

// SetLayerSuppressed temporarily hides id from GPU Scene compilation without mutating
// UI-owned LayerDesc.Flags (used when id is lowered into an OS compositor overlay).
func (s *Scene) SetLayerSuppressed(id LayerID, suppressed bool) bool {
	if s == nil || id == 0 {
		return false
	}
	if !suppressed && int(id) >= len(s.suppressedLayers) {
		return false
	}
	if int(id) >= len(s.suppressedLayers) {
		grown := make([]bool, int(id)+1)
		copy(grown, s.suppressedLayers)
		s.suppressedLayers = grown
	}
	if s.suppressedLayers[id] == suppressed {
		return false
	}
	s.suppressedLayers[id] = suppressed
	s.suppressedSeq++
	return true
}

// ClearSuppressedLayers restores all suppressed layers to GPU compilation.
func (s *Scene) ClearSuppressedLayers() bool {
	if s == nil || len(s.suppressedLayers) == 0 {
		return false
	}
	changed := false
	for i, sup := range s.suppressedLayers {
		if sup {
			s.suppressedLayers[i] = false
			changed = true
		}
	}
	if changed {
		s.suppressedSeq++
	}
	return changed
}

// InspectOverlayCandidate verifies whether id is an unoccluded, rect/rrect-clipped
// solid leaf layer eligible for OS compositor lowering, and resolves its geometry/color.
// pad expands the candidate's current world bounds for occlusion testing (covering motion).
func (s *Scene) InspectOverlayCandidate(id LayerID, pad geom.RectF, candidateSet map[LayerID]bool) (OverlayCandidate, bool) {
	if s == nil || !s.hasCompiled || id == 0 || int(id) >= len(s.layers.slots) || int(id) >= len(s.resolvedLayers) {
		return OverlayCandidate{}, false
	}
	if int(id) < len(s.suppressedLayers) && s.suppressedLayers[id] {
		return OverlayCandidate{}, false
	}
	slot := &s.layers.slots[id]
	if !slot.alive {
		return OverlayCandidate{}, false
	}
	desc := slot.desc
	if desc.Flags&(LayerIsolate|LayerExportTexture|LayerExportOnly|LayerClipA8Mask|LayerClipSquircle|LayerClipBevel) != 0 {
		return OverlayCandidate{}, false
	}
	if desc.Blend != BlendNormal || desc.MaskMode != MaskNone || desc.BlurRadius > 0 || desc.BlurParam != 0 || desc.HasColorFilter || desc.EffectMaterial != 0 {
		return OverlayCandidate{}, false
	}
	gpu := s.resolvedLayers[id]
	if !gpu.Visible() || gpu.IsTransform3D() || gpu.Isolated() {
		return OverlayCandidate{}, false
	}

	// Must have axis-aligned world transform (no skew/rotation).
	wt := gpu.Transform
	if math.Abs(float64(wt[1])) > 1e-4 || math.Abs(float64(wt[2])) > 1e-4 || wt[0] <= 0 || wt[3] <= 0 {
		return OverlayCandidate{}, false
	}

	// Leaf check: reject if any child layer is visible.
	if int(id) < len(s.firstChild) {
		for ch := s.firstChild[id]; ch != -1; ch = s.nextSibling[ch] {
			if ch > 0 && ch < int32(len(s.resolvedLayers)) && s.resolvedLayers[ch].Visible() {
				return OverlayCandidate{}, false
			}
		}
	}

	// Also reject if any ancestor uses complex effects/3D/A8 mask.
	if s.hasPasses && int(id) < len(s.layerPassMeta) {
		// Inside a non-root pass (mask/blur/isolate), skip OS overlay promotion for exact compositing parity.
		if pID := s.layerParent[id]; int(pID) < len(s.layerNearestPass) && s.layerNearestPass[pID] != 0 {
			return OverlayCandidate{}, false
		}
	}

	// Must contain exactly 1 live primitive which is a solid PrimRect without borders or gradients.
	if int(id) >= len(s.slab.layerChunks) {
		return OverlayCandidate{}, false
	}
	chunks := s.slab.layerChunks[id]
	var prim Primitive
	found := false
	for _, cid := range chunks {
		if int(cid) >= len(s.slab.slots) {
			continue
		}
		cs := &s.slab.slots[cid]
		if !cs.isAlive() || cs.count == 0 {
			continue
		}
		if found || cs.count != 1 {
			return OverlayCandidate{}, false
		}
		prim = s.slab.prims[cs.start]
		found = true
	}
	if !found || prim.Kind != PrimRect {
		return OverlayCandidate{}, false
	}
	if prim.Flags&(PrimFlagGradient|PrimFlagPerSideBorder|PrimFlagBorderGradient|PrimFlagSquircle|PrimFlagBevel) != 0 || prim.Extra[0] != 0 {
		return OverlayCandidate{}, false
	}
	// Require uniform corner radius (or 0).
	r0 := prim.UVOrRadii[0]
	if r0 < 0 || prim.UVOrRadii[1] != r0 || prim.UVOrRadii[2] != r0 || prim.UVOrRadii[3] != r0 {
		return OverlayCandidate{}, false
	}

	var col [4]float32
	if prim.Flags&PrimFlagInlineColor != 0 {
		col = unpackPremulRGBA8(prim.InlineColor)
	} else if prim.ParamID != 0 {
		if pe, ok := s.params.Get(prim.ParamID); ok {
			col = pe.Color
		}
	}
	if col[3] <= 0 {
		return OverlayCandidate{}, false
	}

	localRect := geom.RectF{
		X: float64(prim.Bounds[0]),
		Y: float64(prim.Bounds[1]),
		W: float64(prim.Bounds[2]),
		H: float64(prim.Bounds[3]),
	}
	if localRect.W <= 0 || localRect.H <= 0 {
		return OverlayCandidate{}, false
	}
	worldRect := TransformRect(wt, localRect)
	if gpu.SnapText() {
		sc := float64(s.prevScale)
		if sc <= 0 {
			sc = 1
		}
		ox, oy := gpu.OriginPx(float32(sc))
		worldRect.X = float64(ox)/sc + localRect.X*float64(wt[0])
		worldRect.Y = float64(oy)/sc + localRect.Y*float64(wt[3])
	}

	// Parent opacity is resolved on ancestor layer.
	parentOp := float32(1)
	if pID := s.layerParent[id]; int(pID) < len(s.resolvedLayers) {
		parentOp = s.resolvedLayers[pID].Opacity
	}
	if parentOp <= 0 {
		return OverlayCandidate{}, false
	}

	// Resolve clip constraints (must be None, single Rect, or single uniform RoundedRect).
	hasClip, clipRect, clipRadius, clipOK := s.resolveOverlayClip(gpu)
	if !clipOK {
		return OverlayCandidate{}, false
	}

	// Exact occlusion test against all later visible layers (excluding sibling overlay candidates).
	occRect := geom.RectF{
		X: worldRect.X + pad.X,
		Y: worldRect.Y + pad.Y,
		W: worldRect.W + pad.W,
		H: worldRect.H + pad.H,
	}
	if hasClip {
		occRect = intersectRectF(occRect, clipRect)
	}
	myRank := s.layerPaintRank[id]
	for _, other := range s.layerOrder {
		if other == id || s.layerPaintRank[other] <= myRank {
			continue
		}
		if candidateSet[other] {
			continue
		}
		if int(other) >= len(s.resolvedLayers) || !s.resolvedLayers[other].Visible() || s.resolvedLayers[other].Opacity <= 0 {
			continue
		}
		if s.layerPrimsIntersectRect(other, occRect) {
			return OverlayCandidate{}, false
		}
	}

	return OverlayCandidate{
		LayerID:       id,
		Rect:          worldRect,
		CornerRadius:  r0 * wt[0],
		Color:         col,
		ParentOpacity: parentOp,
		HasClip:       hasClip,
		ClipRect:      clipRect,
		ClipRadius:    clipRadius,
		ZOrder:        desc.ZOrder,
	}, true
}

func (s *Scene) resolveOverlayClip(gpu LayerGPU) (hasClip bool, clipRect geom.RectF, clipRadius float32, ok bool) {
	if !gpu.HasClipChain() {
		switch gpu.ClipTier() {
		case ClipNone:
			return false, geom.RectF{}, 0, true
		case ClipScissor:
			return true, arrToRect(gpu.ClipBounds), 0, true
		case ClipRoundedSDF:
			if gpu.Flags&(LayerGPUFlagSquircleClip|LayerGPUFlagBevelClip) != 0 {
				return false, geom.RectF{}, 0, false
			}
			r := gpu.ClipRadii[0]
			if r < 0 || gpu.ClipRadii[1] != r || gpu.ClipRadii[2] != r || gpu.ClipRadii[3] != r {
				return false, geom.RectF{}, 0, false
			}
			return true, arrToRect(gpu.ClipBounds), r, true
		default:
			return false, geom.RectF{}, 0, false
		}
	}

	roundedUsed := false
	first := true
	idx := gpu.ClipAux
	for steps := 0; idx != ClipNodeNone && int(idx) < len(s.clips) && steps < 32; steps++ {
		cn := s.clips[idx]
		idx = cn.ParentIndex
		if math.Abs(float64(cn.InvXform[1])) > 1e-4 || math.Abs(float64(cn.InvXform[2])) > 1e-4 ||
			cn.InvXform[0] <= 0 || cn.InvXform[3] <= 0 {
			return false, geom.RectF{}, 0, false
		}
		wr := geom.RectF{
			X: (float64(cn.Bounds[0]) - float64(cn.InvXform[4])) / float64(cn.InvXform[0]),
			Y: (float64(cn.Bounds[1]) - float64(cn.InvXform[5])) / float64(cn.InvXform[3]),
			W: float64(cn.Bounds[2]) / float64(cn.InvXform[0]),
			H: float64(cn.Bounds[3]) / float64(cn.InvXform[3]),
		}
		switch ClipTier(cn.Tier) {
		case ClipScissor:
		case ClipRoundedSDF:
			if roundedUsed || cn.Flags&(ClipNodeFlagSquircle|ClipNodeFlagBevel) != 0 {
				return false, geom.RectF{}, 0, false
			}
			r := cn.Radii[0]
			if r < 0 || cn.Radii[1] != r || cn.Radii[2] != r || cn.Radii[3] != r {
				return false, geom.RectF{}, 0, false
			}
			clipRadius = r / cn.InvXform[0]
			roundedUsed = true
		default:
			return false, geom.RectF{}, 0, false
		}
		if first {
			clipRect = wr
			first = false
		} else {
			clipRect = intersectRectF(clipRect, wr)
		}
		hasClip = true
	}
	return hasClip, clipRect, clipRadius, true
}

func (s *Scene) layerPrimsIntersectRect(id LayerID, target geom.RectF) bool {
	if int(id) >= len(s.slab.layerChunks) || target.W <= 0 || target.H <= 0 {
		return false
	}
	lg := s.resolvedLayers[id]
	if lg.IsTransform3D() {
		return true // conservative for 3D overlays above candidate
	}
	tx0, ty0, tx1, ty1 := target.X, target.Y, target.X+target.W, target.Y+target.H
	for _, cid := range s.slab.layerChunks[id] {
		if int(cid) >= len(s.slab.slots) {
			continue
		}
		cs := &s.slab.slots[cid]
		if !cs.isAlive() || cs.count == 0 {
			continue
		}
		// Coarse chunk check first.
		cb := TransformRect(lg.Transform, cs.localBounds)
		if cb.W > 0 && cb.H > 0 && (cb.X >= tx1 || cb.X+cb.W <= tx0 || cb.Y >= ty1 || cb.Y+cb.H <= ty0) {
			continue
		}
		end := cs.start + cs.count
		for i := cs.start; i < end; i++ {
			pr := &s.slab.prims[i]
			pb := geom.RectF{
				X: float64(pr.Bounds[0]),
				Y: float64(pr.Bounds[1]),
				W: float64(pr.Bounds[2]),
				H: float64(pr.Bounds[3]),
			}
			if pb.W <= 0 || pb.H <= 0 {
				continue
			}
			wb := TransformRect(lg.Transform, pb)
			if wb.X < tx1 && wb.X+wb.W > tx0 && wb.Y < ty1 && wb.Y+wb.H > ty0 {
				return true
			}
		}
	}
	return false
}

func unpackPremulRGBA8(packed uint32) [4]float32 {
	const inv = 1.0 / 255.0
	return [4]float32{
		float32(packed&0xFF) * inv,
		float32((packed>>8)&0xFF) * inv,
		float32((packed>>16)&0xFF) * inv,
		float32((packed>>24)&0xFF) * inv,
	}
}
