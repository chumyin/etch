package gpu

import (
	"math"

	"github.com/ekesti/etch/gfx/scene"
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

// MaxProgressiveLevels is the maximum downsample mip depth used by progressive
// BackdropBlur ROI mip pyramids (level 0 is sharp ROI, levels 1..4 are Dual-Kawase mips).
const MaxProgressiveLevels = 4

// progressiveStops holds the calibrated Dual-Kawase downsample sigma stops (px)
// for mip levels 0..5, matching eval_progressive_lod in GPU shaders.
var progressiveStops = [6]float32{0.0, 2.0, 4.5, 9.5, 19.5, 39.5}

// ProgressiveLevels returns the downsample mip count (1..MaxProgressiveLevels, or 0
// when radiusPx <= 0 or dimensions are empty) needed to cover radiusPx on w x h.
func ProgressiveLevels(radiusPx float32, w, h int) int {
	if radiusPx <= 0 || w < 1 || h < 1 {
		return 0
	}
	levels := MaxProgressiveLevels
	for lvl := 1; lvl <= MaxProgressiveLevels; lvl++ {
		if radiusPx <= progressiveStops[lvl] {
			levels = lvl
			break
		}
	}
	maxDim := max(w, h)
	maxValid := 0
	for (maxDim>>uint(maxValid+1)) >= 1 && maxValid < MaxProgressiveLevels {
		maxValid++
	}
	if maxValid < 1 {
		return 1
	}
	return min(levels, maxValid)
}

// EvalProgressiveLOD maps a target blur sigma blurPx into fractional mip LOD
// [0, maxLevel] using calibrated Dual-Kawase downsample stops.
func EvalProgressiveLOD(blurPx float32, maxLevel int) float32 {
	if maxLevel <= 0 || blurPx <= 0 {
		return 0
	}
	for lvl := 1; lvl < len(progressiveStops); lvl++ {
		hi := progressiveStops[lvl]
		if blurPx <= hi {
			lo := progressiveStops[lvl-1]
			lod := float32(lvl-1) + (blurPx-lo)/(hi-lo)
			return min(lod, float32(maxLevel))
		}
	}
	return float32(maxLevel)
}
