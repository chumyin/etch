package gpu

import (
	"math"

	"github.com/ekesti/etch/internal/scene"
)

// ResolveClipMaskPage walks a LayerGPU's clip chain (or single clip tier) and returns
// its shape-atlas page ID when an A8 mask clip is present.
func ResolveClipMaskPage(layer scene.LayerGPU, clips []scene.ClipNodeGPU) (page uint16, hasMask bool) {
	if layer.HasClipChain() {
		idx := layer.ClipAux
		for step := 0; step < 8 && idx != scene.ClipNodeNone && int(idx) < len(clips); step++ {
			n := clips[idx]
			if scene.ClipTier(n.Tier) == scene.ClipA8Mask {
				return n.Aux, true
			}
			idx = n.ParentIndex
		}
		return 0, false
	}
	if layer.ClipTier() == scene.ClipA8Mask {
		return layer.ClipAux, true
	}
	return 0, false
}

// TransformScale returns the column-axis scale magnitudes (sx, sy) and minimum isotropic scale
// derived from a 2D affine matrix.
func TransformScale(t scene.Transform2D) (sx, sy, rScale float32) {
	sx = float32(math.Hypot(float64(t[0]), float64(t[1])))
	sy = float32(math.Hypot(float64(t[2]), float64(t[3])))
	return sx, sy, min(sx, sy)
}
