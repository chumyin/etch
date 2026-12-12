package geom

import "math"

// Transform2D stores a 2D affine matrix [a, b, c, d, tx, ty] mapping
// (x, y) -> (a*x + c*y + tx, b*x + d*y + ty).
type Transform2D [6]float32

// Identity returns the identity 2D affine matrix.
func Identity() Transform2D {
	return Transform2D{1, 0, 0, 1, 0, 0}
}

// Translate returns a pure translation matrix.
func Translate(tx, ty float32) Transform2D {
	return Transform2D{1, 0, 0, 1, tx, ty}
}

// Scale returns a pure scaling matrix.
func Scale(sx, sy float32) Transform2D {
	return Transform2D{sx, 0, 0, sy, 0, 0}
}

// Rotate returns a 2D rotation matrix for rad radians.
func Rotate(rad float32) Transform2D {
	s, c := math.Sincos(float64(rad))
	cs, sn := float32(c), float32(s)
	return Transform2D{cs, sn, -sn, cs, 0, 0}
}

// Mul multiplies t * other.
func (t Transform2D) Mul(other Transform2D) Transform2D {
	return Transform2D{
		t[0]*other[0] + t[2]*other[1],
		t[1]*other[0] + t[3]*other[1],
		t[0]*other[2] + t[2]*other[3],
		t[1]*other[2] + t[3]*other[3],
		t[0]*other[4] + t[2]*other[5] + t[4],
		t[1]*other[4] + t[3]*other[5] + t[5],
	}
}

// Invert computes the exact inverse of t, returning false when t is singular.
func (t Transform2D) Invert() (Transform2D, bool) {
	det := float64(t[0])*float64(t[3]) - float64(t[1])*float64(t[2])
	if !(math.Abs(det) >= 1e-12) || math.IsInf(det, 0) {
		return Transform2D{}, false
	}
	invDet := 1.0 / det
	a := float64(t[3]) * invDet
	b := -float64(t[1]) * invDet
	c := -float64(t[2]) * invDet
	d := float64(t[0]) * invDet
	tx := -(a*float64(t[4]) + c*float64(t[5]))
	ty := -(b*float64(t[4]) + d*float64(t[5]))
	return Transform2D{float32(a), float32(b), float32(c), float32(d), float32(tx), float32(ty)}, true
}

// Apply transforms (x, y) by t.
func (t Transform2D) Apply(x, y float32) (float32, float32) {
	return t[0]*x + t[2]*y + t[4], t[1]*x + t[3]*y + t[5]
}

// IsAxisAligned reports whether t has no rotation or skew (b == 0 && c == 0)
// and non-negative axis scales (a >= 0 && d >= 0).
func (t Transform2D) IsAxisAligned() bool {
	return t[1] == 0 && t[2] == 0 && t[0] >= 0 && t[3] >= 0
}

// IsUnitTranslation reports whether t has unit scale and no rotation/skew
// (within 1e-4).
func (t Transform2D) IsUnitTranslation() bool {
	return math.Abs(float64(t[0]-1)) <= 1e-4 &&
		math.Abs(float64(t[1])) <= 1e-4 &&
		math.Abs(float64(t[2])) <= 1e-4 &&
		math.Abs(float64(t[3]-1)) <= 1e-4
}

// TransformRect computes the tight axis-aligned bounding box of r under t.
func (t Transform2D) TransformRect(r RectF) RectF {
	if r.W <= 0 || r.H <= 0 {
		return RectF{}
	}
	if t.IsAxisAligned() {
		return RectF{
			X: r.X*float64(t[0]) + float64(t[4]),
			Y: r.Y*float64(t[3]) + float64(t[5]),
			W: r.W * float64(t[0]),
			H: r.H * float64(t[3]),
		}
	}
	x0, y0 := r.X, r.Y
	x1, y1 := r.X+r.W, r.Y+r.H
	pts := [4][2]float64{
		{float64(t[0])*x0 + float64(t[2])*y0 + float64(t[4]), float64(t[1])*x0 + float64(t[3])*y0 + float64(t[5])},
		{float64(t[0])*x1 + float64(t[2])*y0 + float64(t[4]), float64(t[1])*x1 + float64(t[3])*y0 + float64(t[5])},
		{float64(t[0])*x1 + float64(t[2])*y1 + float64(t[4]), float64(t[1])*x1 + float64(t[3])*y1 + float64(t[5])},
		{float64(t[0])*x0 + float64(t[2])*y1 + float64(t[4]), float64(t[1])*x0 + float64(t[3])*y1 + float64(t[5])},
	}
	minX, maxX := pts[0][0], pts[0][0]
	minY, maxY := pts[0][1], pts[0][1]
	for i := 1; i < 4; i++ {
		minX = min(minX, pts[i][0])
		maxX = max(maxX, pts[i][0])
		minY = min(minY, pts[i][1])
		maxY = max(maxY, pts[i][1])
	}
	return RectF{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}
