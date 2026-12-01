package scene

import (
	"math"
	"structs"

	"github.com/ekesti/etch/internal/platform"
)

const nearWMin = float32(1e-3)

// Transform3DGPU is the compact 128-byte GPU/CPU uniform block for a sparse
// 3D-transformed layer. Column-major M maps local (x, y, 0, 1) DIPs into
// projective clip space; InvH holds the row-major 3x3 inverse of the planar
// z=0 homography H = [[M0, M4, M12], [M1, M5, M13], [M3, M7, M15]] packed as
// three float4 rows (xyz, padded with 0 in w).
type Transform3DGPU struct {
	_    structs.HostLayout
	M    [16]float32 // 64 B: column-major 4x4 projective DIP matrix
	InvH [12]float32 // 48 B: row-major 3x4 inverse planar homography
	Meta [4]float32  // 16 B: [0]=det(H), [1]=invValid (1 or 0), [2..3]=0
}

// IdentityMat4 returns the 4x4 column-major identity matrix.
func IdentityMat4() [16]float32 {
	return [16]float32{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

// FromTransform2D lifts an affine 2D transform into a 4x4 column-major matrix.
func FromTransform2D(t Transform2D) [16]float32 {
	return [16]float32{
		t[0], t[1], 0, 0,
		t[2], t[3], 0, 0,
		0, 0, 1, 0,
		t[4], t[5], 0, 1,
	}
}

// Translate3DMat4 returns a 3D translation matrix in DIPs.
func Translate3DMat4(tx, ty, tz float32) [16]float32 {
	return [16]float32{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		tx, ty, tz, 1,
	}
}

// Scale3DMat4 returns a 3D scale matrix.
func Scale3DMat4(sx, sy, sz float32) [16]float32 {
	return [16]float32{
		sx, 0, 0, 0,
		0, sy, 0, 0,
		0, 0, sz, 0,
		0, 0, 0, 1,
	}
}

// PerspectiveMat4 returns a CSS-compatible perspective projection matrix with
// viewer distance d in DIPs (w' = 1 - z/d; d <= 0 returns identity).
func PerspectiveMat4(d float32) [16]float32 {
	if d <= 0 {
		return IdentityMat4()
	}
	return [16]float32{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, -1.0 / d,
		0, 0, 0, 1,
	}
}

// RotateXMat4 returns a 4x4 rotation matrix around the X axis (radians).
func RotateXMat4(rad float32) [16]float32 {
	c := float32(math.Cos(float64(rad)))
	s := float32(math.Sin(float64(rad)))
	return [16]float32{
		1, 0, 0, 0,
		0, c, s, 0,
		0, -s, c, 0,
		0, 0, 0, 1,
	}
}

// RotateYMat4 returns a 4x4 rotation matrix around the Y axis (radians).
func RotateYMat4(rad float32) [16]float32 {
	c := float32(math.Cos(float64(rad)))
	s := float32(math.Sin(float64(rad)))
	return [16]float32{
		c, 0, -s, 0,
		0, 1, 0, 0,
		s, 0, c, 0,
		0, 0, 0, 1,
	}
}

// RotateZMat4 returns a 4x4 rotation matrix around the Z axis (radians).
func RotateZMat4(rad float32) [16]float32 {
	c := float32(math.Cos(float64(rad)))
	s := float32(math.Sin(float64(rad)))
	return [16]float32{
		c, s, 0, 0,
		-s, c, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

// MulMat4 returns column-major product a * b.
func MulMat4(a, b [16]float32) [16]float32 {
	var out [16]float32
	for col := range 4 {
		c := col * 4
		b0, b1, b2, b3 := b[c+0], b[c+1], b[c+2], b[c+3]
		out[c+0] = a[0]*b0 + a[4]*b1 + a[8]*b2 + a[12]*b3
		out[c+1] = a[1]*b0 + a[5]*b1 + a[9]*b2 + a[13]*b3
		out[c+2] = a[2]*b0 + a[6]*b1 + a[10]*b2 + a[14]*b3
		out[c+3] = a[3]*b0 + a[7]*b1 + a[11]*b2 + a[15]*b3
	}
	return out
}

// BuildTransform3DGPU builds M, planar z=0 inverse homography InvH, and Meta
// (detH and invValid) from a column-major 4x4 DIP matrix.
func BuildTransform3DGPU(m [16]float32) Transform3DGPU {
	h00, h01, h02 := m[0], m[4], m[12]
	h10, h11, h12 := m[1], m[5], m[13]
	h20, h21, h22 := m[3], m[7], m[15]

	c00 := h11*h22 - h12*h21
	c01 := h12*h20 - h10*h22
	c02 := h10*h21 - h11*h20

	det := h00*c00 + h01*c01 + h02*c02
	out := Transform3DGPU{
		M:    m,
		Meta: [4]float32{det, 0, 0, 0},
	}
	if math.Abs(float64(det)) <= 1e-12 {
		return out
	}
	invDet := 1.0 / det
	c10 := h02*h21 - h01*h22
	c11 := h00*h22 - h02*h20
	c12 := h01*h20 - h00*h21
	c20 := h01*h12 - h02*h11
	c21 := h02*h10 - h00*h12
	c22 := h00*h11 - h01*h10

	out.InvH = [12]float32{
		c00 * invDet, c10 * invDet, c20 * invDet, 0,
		c01 * invDet, c11 * invDet, c21 * invDet, 0,
		c02 * invDet, c12 * invDet, c22 * invDet, 0,
	}
	out.Meta[1] = 1
	return out
}

// ProjectPoint projects local DIP (x, y, 0, 1) through column-major m, returning
// perspective-divided DIP coordinates (px, py) and clip w when w > nearWMin.
func ProjectPoint(m [16]float32, x, y float32) (px, py, w float32, ok bool) {
	cx := m[0]*x + m[4]*y + m[12]
	cy := m[1]*x + m[5]*y + m[13]
	w = m[3]*x + m[7]*y + m[15]
	if w <= nearWMin {
		return 0, 0, w, false
	}
	invW := 1.0 / w
	return cx * invW, cy * invW, w, true
}

// ProjectRect projects a local DIP rectangle through m, clipping the quad
// polygon against the near plane w >= nearWMin to produce conservative world
// DIP bounds without blowups across w = 0.
func ProjectRect(m [16]float32, r platform.RectF) (platform.RectF, bool) {
	if r.W <= 0 || r.H <= 0 {
		return platform.RectF{}, false
	}
	x0, y0 := float32(r.X), float32(r.Y)
	x1, y1 := float32(r.X+r.W), float32(r.Y+r.H)

	var inPoly [4][3]float32 // [cx, cy, w]
	corners := [4][2]float32{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}
	for i, c := range corners {
		inPoly[i] = [3]float32{
			m[0]*c[0] + m[4]*c[1] + m[12],
			m[1]*c[0] + m[5]*c[1] + m[13],
			m[3]*c[0] + m[7]*c[1] + m[15],
		}
	}

	var outPoly [8][3]float32
	outN := 0
	prev := inPoly[3]
	prevIn := prev[2] >= nearWMin
	for i := range 4 {
		cur := inPoly[i]
		curIn := cur[2] >= nearWMin
		if curIn != prevIn {
			t := (nearWMin - prev[2]) / (cur[2] - prev[2])
			outPoly[outN] = [3]float32{
				prev[0] + t*(cur[0]-prev[0]),
				prev[1] + t*(cur[1]-prev[1]),
				nearWMin,
			}
			outN++
		}
		if curIn {
			outPoly[outN] = cur
			outN++
		}
		prev = cur
		prevIn = curIn
	}
	if outN < 3 {
		return platform.RectF{}, false
	}

	minX := float32(math.Inf(1))
	minY := float32(math.Inf(1))
	maxX := float32(math.Inf(-1))
	maxY := float32(math.Inf(-1))
	for i := range outN {
		v := outPoly[i]
		invW := 1.0 / v[2]
		px := v[0] * invW
		py := v[1] * invW
		if px < minX {
			minX = px
		}
		if py < minY {
			minY = py
		}
		if px > maxX {
			maxX = px
		}
		if py > maxY {
			maxY = py
		}
	}
	if maxX <= minX || maxY <= minY {
		return platform.RectF{}, false
	}
	return platform.RectF{X: float64(minX), Y: float64(minY), W: float64(maxX - minX), H: float64(maxY - minY)}, true
}

// UnprojectPoint maps world DIP (wx, wy) back to layer-local DIP (lx, ly)
// via t.InvH, rejecting singular matrices and points behind nearWMin.
func UnprojectPoint(t Transform3DGPU, wx, wy float32) (lx, ly float32, ok bool) {
	if t.Meta[1] == 0 {
		return 0, 0, false
	}
	hx := t.InvH[0]*wx + t.InvH[1]*wy + t.InvH[2]
	hy := t.InvH[4]*wx + t.InvH[5]*wy + t.InvH[6]
	hw := t.InvH[8]*wx + t.InvH[9]*wy + t.InvH[10]
	if hw <= 1e-9 {
		return 0, 0, false
	}
	invHW := 1.0 / hw
	lx = hx * invHW
	ly = hy * invHW
	w := t.M[3]*lx + t.M[7]*ly + t.M[15]
	if w <= nearWMin {
		return 0, 0, false
	}
	return lx, ly, true
}
