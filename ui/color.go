package ui

import (
	"math"
	"strconv"
	"strings"
	"unsafe"

	"github.com/ekesti/etch/internal/gfx/scene"
)

// Color is a pointer-free 20 B color value carrying premultiplied RGBA channels
// for literals (handle == 0) or a build-scratch recipe index for reactive/mixed colors.
type Color struct {
	R, G, B, A float32
	handle     uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Color{})-20]

// Transparent is a zero-alpha literal Color.
var Transparent Color

func RGBA(r, g, b, a float32) Color {
	a = clamp01(a)
	return Color{R: clamp01(r) * a, G: clamp01(g) * a, B: clamp01(b) * a, A: a}
}
func PremulRGBA(r, g, b, a float32) Color {
	return Color{R: clamp01(r), G: clamp01(g), B: clamp01(b), A: clamp01(a)}
}
func Hex(rgb uint32) Color {
	return Color{R: float32((rgb>>16)&0xff) / 255, G: float32((rgb>>8)&0xff) / 255, B: float32(rgb&0xff) / 255, A: 1}
}
func HexA(rgba uint32) Color {
	return RGBA(float32((rgba>>24)&0xff)/255, float32((rgba>>16)&0xff)/255, float32((rgba>>8)&0xff)/255, float32(rgba&0xff)/255)
}
func ParseHexColor(s string) (Color, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	switch len(s) {
	case 3:
		if v, err := strconv.ParseUint(s, 16, 16); err == nil {
			return Hex(uint32((((v>>8)&0xf)*17)<<16 | (((v>>4)&0xf)*17)<<8 | ((v & 0xf) * 17))), true
		}
	case 6:
		if v, err := strconv.ParseUint(s, 16, 32); err == nil {
			return Hex(uint32(v)), true
		}
	case 8:
		if v, err := strconv.ParseUint(s, 16, 32); err == nil {
			return HexA(uint32(v)), true
		}
	}
	return Color{}, false
}
func (c Color) Premul() [4]float32 { return [4]float32{c.R, c.G, c.B, c.A} }
func (c Color) WithAlpha(a float32) Color {
	if a = clamp01(a); a <= 0 || c.A <= 0 {
		return Color{}
	}
	if c.A == 1 {
		return Color{R: c.R * a, G: c.G * a, B: c.B * a, A: a}
	}
	s := a / c.A
	return Color{R: clamp01(c.R * s), G: clamp01(c.G * s), B: clamp01(c.B * s), A: a}
}
func (c Color) ScaleAlpha(factor float32) Color {
	if f := clamp01(factor); f <= 0 || c.A <= 0 {
		return Color{}
	} else if f == 1 {
		return Color{R: c.R, G: c.G, B: c.B, A: c.A}
	} else {
		return Color{R: c.R * f, G: c.G * f, B: c.B * f, A: c.A * f}
	}
}
func (c Color) PackRGBA8() uint32 {
	if c.A <= 0 && c.R <= 0 && c.G <= 0 && c.B <= 0 {
		return 0
	}
	return scene.PackRGBA8(uint8(math.Round(float64(clamp01(c.R)*255))), uint8(math.Round(float64(clamp01(c.G)*255))), uint8(math.Round(float64(clamp01(c.B)*255))), uint8(math.Round(float64(clamp01(c.A)*255))))
}
func (c Color) Mix(other Color, t float32) Color {
	m := mixColorSpace(c.Premul(), other.Premul(), clamp01(t), MixSRGB)
	return Color{R: m[0], G: m[1], B: m[2], A: m[3]}
}

type colorExprKind uint8

const (
	colorExprState colorExprKind = iota + 1
	colorExprMix
	colorExprAlpha
)

type colorExpr struct {
	kind       colorExprKind
	space      MixSpace
	baseLit    [4]float32
	baseState  *State[Color]
	mixLit     [4]float32
	mixState   *State[Color]
	mixFloat   Float
	alphaFloat Float
}

func StateColor(c *Ctx, st *State[Color]) Color {
	val := st.Peek()
	if c == nil || st == nil {
		return val
	}
	id := c.allocColorExpr(colorExpr{
		kind:       colorExprState,
		baseState:  st,
		baseLit:    val.Premul(),
		alphaFloat: Float{val: 1},
	})
	return Color{R: val.R, G: val.G, B: val.B, A: val.A, handle: id}
}

func Mix(c *Ctx, a, b Color, t Float, spaceOpt ...MixSpace) Color {
	space := MixOklab
	if len(spaceOpt) > 0 {
		space = spaceOpt[0]
	}
	m := mixColorSpace(a.Premul(), b.Premul(), clamp01(t.val), space)
	if a.handle == 0 && b.handle == 0 && t.handle == 0 || c == nil {
		return Color{R: m[0], G: m[1], B: m[2], A: m[3]}
	}
	expr := colorExpr{
		kind:       colorExprMix,
		space:      space,
		baseLit:    a.Premul(),
		mixLit:     b.Premul(),
		mixFloat:   t,
		alphaFloat: Float{val: 1},
	}
	if a.handle != 0 {
		if ae, ok := c.colorExprAt(a.handle); ok && ae.kind == colorExprState {
			expr.baseState = ae.baseState
			expr.baseLit = ae.baseState.Peek().Premul()
		}
	}
	if b.handle != 0 {
		if be, ok := c.colorExprAt(b.handle); ok && be.kind == colorExprState {
			expr.mixState = be.baseState
			expr.mixLit = be.baseState.Peek().Premul()
		}
	}
	id := c.allocColorExpr(expr)
	return Color{R: m[0], G: m[1], B: m[2], A: m[3], handle: id}
}

func WithAlpha(c *Ctx, col Color, alpha Float) Color {
	return alphaColorExpr(c, col, alpha, col.WithAlpha(alpha.val))
}

func ScaleAlpha(c *Ctx, col Color, alpha Float) Color {
	return alphaColorExpr(c, col, alpha, col.ScaleAlpha(alpha.val))
}

func alphaColorExpr(c *Ctx, col Color, alpha Float, out Color) Color {
	if c == nil || (col.handle == 0 && alpha.handle == 0) {
		return out
	}
	expr := colorExpr{kind: colorExprAlpha, baseLit: col.Premul(), alphaFloat: alpha}
	if col.handle != 0 {
		if ce, ok := c.colorExprAt(col.handle); ok && ce.kind == colorExprState {
			expr.baseState = ce.baseState
			expr.baseLit = ce.baseState.Peek().Premul()
		}
	}
	out.handle = c.allocColorExpr(expr)
	return out
}

func mixColorSpace(a, b [4]float32, t float32, sp MixSpace) [4]float32 {
	if sp == MixOklab {
		return scene.OklabPremulLerp(a, b, t)
	}
	return [4]float32{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t, a[2] + (b[2]-a[2])*t, a[3] + (b[3]-a[3])*t}
}
func clamp01(v float32) float32 { return min(max(v, 0), 1) }
