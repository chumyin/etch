package scene

import (
	"github.com/ekesti/etch/gfx/geom"
)

// DecorationPattern selects the analytic SDF stroke pattern for PrimDecoration.
type DecorationPattern uint16

const (
	DecoSolid DecorationPattern = iota
	DecoDotted
	DecoDashed
	DecoWavy
	DecoDouble
)

// AtlasKind identifies which paged atlas sheet a Primitive samples from.
type AtlasKind uint8

const (
	AtlasMask AtlasKind = iota
	AtlasShape
	AtlasColor
)

// ParamID indexes a ParamTable entry (0 means none / unset).
type ParamID uint16

// PackRGBA8 packs premultiplied 8-bit RGBA channels into a uint32.
func PackRGBA8(r, g, b, a uint8) uint32 {
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16 | uint32(a)<<24
}

// Transform2D stores a row-vector 2D affine matrix [a, b, c, d, tx, ty] mapping
// (x, y) -> (a*x + c*y + tx, b*x + d*y + ty).
type Transform2D = geom.Transform2D

// IdentityTransform returns the identity 2D affine matrix.
func IdentityTransform() Transform2D { return geom.Identity() }

// TranslateTransform returns a pure translation matrix.
func TranslateTransform(tx, ty float32) Transform2D { return geom.Translate(tx, ty) }

// MulTransform multiplies parent * child.
func MulTransform(parent, child Transform2D) Transform2D {
	return parent.Mul(child)
}

// IsAxisAligned reports whether t has no rotation or skew (b == 0 && c == 0)
// and non-negative axis scales (a >= 0 && d >= 0).
func IsAxisAligned(t Transform2D) bool {
	return t.IsAxisAligned()
}

// IsUnitTranslation reports whether t has unit scale and no rotation/skew
// (within 1e-4), meaning text pixel-snapping will not introduce per-glyph
// spacing jitter during scale or rotation motion.
func IsUnitTranslation(t Transform2D) bool {
	return t.IsUnitTranslation()
}

// InvertTransform computes the exact inverse of 2D affine matrix t, returning
// false when t is singular.
func InvertTransform(t Transform2D) (Transform2D, bool) {
	return t.Invert()
}

// TransformRect computes the tight axis-aligned bounding box of r under t.
func TransformRect(t Transform2D, r geom.RectF) geom.RectF {
	if r.W <= 0 || r.H <= 0 {
		return geom.RectF{}
	}
	if IsAxisAligned(t) {
		return geom.RectF{
			X: r.X*float64(t[0]) + float64(t[4]),
			Y: r.Y*float64(t[3]) + float64(t[5]),
			W: r.W * float64(t[0]),
			H: r.H * float64(t[3]),
		}
	}
	x0, y0 := r.X, r.Y
	x1, y1 := r.X+r.W, r.Y+r.H
	pts := [4][2]float64{
		transformPt(t, x0, y0),
		transformPt(t, x1, y0),
		transformPt(t, x1, y1),
		transformPt(t, x0, y1),
	}
	minX, maxX := pts[0][0], pts[0][0]
	minY, maxY := pts[0][1], pts[0][1]
	for i := 1; i < 4; i++ {
		minX = min(minX, pts[i][0])
		maxX = max(maxX, pts[i][0])
		minY = min(minY, pts[i][1])
		maxY = max(maxY, pts[i][1])
	}
	return geom.RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

func transformPt(t Transform2D, x, y float64) [2]float64 {
	return [2]float64{
		float64(t[0])*x + float64(t[2])*y + float64(t[4]),
		float64(t[1])*x + float64(t[3])*y + float64(t[5]),
	}
}
