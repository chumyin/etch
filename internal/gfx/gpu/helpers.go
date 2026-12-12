package gpu

import (
	"math"

	"github.com/ekesti/etch/internal/gfx/scene"
)

// TransformScale returns the column-axis scale magnitudes (sx, sy) and minimum isotropic scale
// derived from a 2D affine matrix.
func TransformScale(t scene.Transform2D) (sx, sy, rScale float32) {
	sx = float32(math.Hypot(float64(t[0]), float64(t[1])))
	sy = float32(math.Hypot(float64(t[2]), float64(t[3])))
	return sx, sy, min(sx, sy)
}
