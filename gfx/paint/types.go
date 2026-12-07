// Package paint provides Tier-0 portable push/pop vector drawing primitives,
// a stateless zero-allocation Painter, and a headless vector Recorder for PDF
// and print capture without depending on runtime engine or UI packages.
package paint

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

// Color represents a straight-alpha sRGB color with float32 channels in [0, 1].
type Color struct {
	R, G, B, A float32
}

// RGBA constructs a straight-alpha float32 Color.
func RGBA(r, g, b, a float32) Color {
	return Color{R: r, G: g, B: b, A: a}
}

// RGB constructs an opaque straight-alpha float32 Color.
func RGB(r, g, b float32) Color {
	return Color{R: r, G: g, B: b, A: 1}
}

// RGBA8 constructs a straight-alpha Color from 8-bit channels.
func RGBA8(r, g, b, a uint8) Color {
	const inv255 = 1.0 / 255.0
	return Color{
		R: float32(r) * inv255,
		G: float32(g) * inv255,
		B: float32(b) * inv255,
		A: float32(a) * inv255,
	}
}

// Hex constructs an opaque Color from 0xRRGGBB.
func Hex(rgb uint32) Color {
	return RGBA8(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb), 255)
}

// HexA constructs a Color from 0xRRGGBBAA.
func HexA(rgba uint32) Color {
	return RGBA8(uint8(rgba>>24), uint8(rgba>>16), uint8(rgba>>8), uint8(rgba))
}

// White and Transparent are common convenience colors.
var (
	White       = RGB(1, 1, 1)
	Black       = RGB(0, 0, 0)
	Transparent = RGBA(0, 0, 0, 0)
)

// WithAlpha returns c with alpha replaced by a clamped to [0, 1].
func (c Color) WithAlpha(a float32) Color {
	c.A = clamp01(a)
	return c
}

// MulAlpha returns c with alpha scaled by factor clamped to [0, 1].
func (c Color) MulAlpha(factor float32) Color {
	f := clamp01(factor)
	if f == 1 {
		return c
	}
	c.A = clamp01(c.A) * f
	return c
}

// PremulArray returns premultiplied RGBA float32 channels clamped to [0, 1].
func (c Color) PremulArray() [4]float32 {
	a := clamp01(c.A)
	return [4]float32{
		clamp01(c.R) * a,
		clamp01(c.G) * a,
		clamp01(c.B) * a,
		a,
	}
}

// PremulRGBA8 packs c as premultiplied RGBA8 compatible with scene.PackRGBA8.
func (c Color) PremulRGBA8() uint32 {
	p := c.PremulArray()
	return scene.PackRGBA8(
		uint8(p[0]*255+0.5),
		uint8(p[1]*255+0.5),
		uint8(p[2]*255+0.5),
		uint8(p[3]*255+0.5),
	)
}

// PtF is a 2D DIP coordinate point.
type PtF struct {
	X, Y float32
}

// Mat2D stores a 2D affine matrix [a, b, c, d, tx, ty] matching scene.Transform2D,
// mapping (x, y) -> (a*x + c*y + tx, b*x + d*y + ty).
type Mat2D = scene.Transform2D

// Identity2D returns the identity 2D affine transform.
func Identity2D() Mat2D { return scene.IdentityTransform() }

// Translate2D returns a translation matrix by (tx, ty).
func Translate2D(tx, ty float32) Mat2D { return scene.TranslateTransform(tx, ty) }

// Scale2D returns a scaling matrix by (sx, sy).
func Scale2D(sx, sy float32) Mat2D { return Mat2D{sx, 0, 0, sy, 0, 0} }

// Rotate2D returns a clockwise-in-Y-down rotation matrix by rad radians.
func Rotate2D(rad float32) Mat2D {
	if rad == 0 {
		return Identity2D()
	}
	s, c := math.Sincos(float64(rad))
	sf, cf := float32(s), float32(c)
	return Mat2D{cf, sf, -sf, cf, 0, 0}
}

// MulMat2D composes parent * child.
func MulMat2D(parent, child Mat2D) Mat2D {
	return scene.MulTransform(parent, child)
}

// ApplyMat2D transforms (x, y) by m.
func ApplyMat2D(m Mat2D, x, y float32) (float32, float32) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// IsIdentityMat2D reports whether m equals the identity matrix.
func IsIdentityMat2D(m Mat2D) bool {
	return m == Mat2D{1, 0, 0, 1, 0, 0}
}

// IsTranslationMat2D reports whether m represents a pure translation (zero scale/rotation/skew).
func IsTranslationMat2D(m Mat2D) bool {
	return m[0] == 1 && m[1] == 0 && m[2] == 0 && m[3] == 1
}

// IsAxisAlignedMat2D reports whether m preserves axis-aligned rectangles with non-negative scale.
func IsAxisAlignedMat2D(m Mat2D) bool {
	return scene.IsAxisAligned(m)
}

// TransformRectF computes the tight axis-aligned bounding box of r under m.
func TransformRectF(m Mat2D, r geom.RectF) geom.RectF {
	return scene.TransformRect(m, r)
}

// ClipState records an active clip region resolved into sink coordinates.
type ClipState struct {
	HasClip bool
	Rect    geom.RectF
	Radii   [4]float32
}

// DrawState captures resolved Painter stack state (transform, clip, cumulative opacity)
// passed to Sink implementations with zero allocations.
type DrawState struct {
	Transform    Mat2D
	Clip         ClipState
	Opacity      float32
	SubpixelText bool
}

// SaveMark captures the current Painter stack depths for O(1) zero-alloc Restore.
type SaveMark struct {
	clip     uint16
	xf       uint16
	op       uint16
	subpixel uint16
}

// Radii constructs uniform per-corner radii [r, r, r, r].
func Radii(r float32) [4]float32 {
	return [4]float32{r, r, r, r}
}

// BorderStyle configures a rectangle or rounded-box border stroke.
type BorderStyle struct {
	Width    float32
	Color    Color
	Radii    [4]float32
	SubStyle scene.BorderSubStyle
}

// ShadowStyle configures an analytic drop or inner box shadow.
type ShadowStyle struct {
	Blur    float32
	Spread  float32
	OffsetX float32
	OffsetY float32
	Radii   [4]float32
	Color   Color
	Inset   bool
}

func clamp01(v float32) float32 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func intersectRectF(a, b geom.RectF) geom.RectF {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}
