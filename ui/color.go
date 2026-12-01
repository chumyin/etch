package ui

import (
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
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

// RGBA constructs a literal premultiplied Color from straight [0..1] RGBA channels.
func RGBA(r, g, b, a float32) Color {
	a = clamp01(a)
	return Color{
		R: clamp01(r) * a,
		G: clamp01(g) * a,
		B: clamp01(b) * a,
		A: a,
	}
}

// PremulRGBA constructs a literal Color from already-premultiplied RGBA channels.
func PremulRGBA(r, g, b, a float32) Color {
	return Color{R: clamp01(r), G: clamp01(g), B: clamp01(b), A: clamp01(a)}
}

// Hex constructs an opaque Color from 0xRRGGBB.
func Hex(rgb uint32) Color {
	r := float32((rgb>>16)&0xff) / 255.0
	g := float32((rgb>>8)&0xff) / 255.0
	b := float32(rgb&0xff) / 255.0
	return Color{R: r, G: g, B: b, A: 1}
}

// HexA constructs a Color from 0xRRGGBBAA (straight alpha).
func HexA(rgba uint32) Color {
	r := float32((rgba>>24)&0xff) / 255.0
	g := float32((rgba>>16)&0xff) / 255.0
	b := float32((rgba>>8)&0xff) / 255.0
	a := float32(rgba&0xff) / 255.0
	return RGBA(r, g, b, a)
}

// Premul returns premultiplied RGBA [4]float32 channels.
func (c Color) Premul() [4]float32 { return [4]float32{c.R, c.G, c.B, c.A} }

// PackRGBA8 encodes premultiplied RGBA channels into scene.PackRGBA byte order.
func (c Color) PackRGBA8() uint32 {
	if c.A <= 0 && c.R <= 0 && c.G <= 0 && c.B <= 0 {
		return 0
	}
	return scene.PackRGBA8(
		uint8(math.Round(float64(clamp01(c.R)*255))),
		uint8(math.Round(float64(clamp01(c.G)*255))),
		uint8(math.Round(float64(clamp01(c.B)*255))),
		uint8(math.Round(float64(clamp01(c.A)*255))),
	)
}

type colorExprKind uint8

const (
	colorExprState colorExprKind = iota + 1
	colorExprMix
	colorExprAlpha
)

type colorExpr struct {
	kind       colorExprKind
	space      binding.MixSpace
	baseLit    [4]float32
	baseState  *State[Color]
	mixLit     [4]float32
	mixState   *State[Color]
	floatExpr  Float // mix weight t or alpha multiplier
	alphaState *State[Color]
}

// StateColor returns a GPU-bound reactive Color linked to st with zero rebuilds on change.
func StateColor(c *Ctx, st *State[Color]) Color {
	val := st.Peek()
	if c == nil || st == nil {
		return val
	}
	id := c.allocColorExpr(colorExpr{
		kind:      colorExprState,
		baseState: st,
		baseLit:   val.Premul(),
	})
	return Color{R: val.R, G: val.G, B: val.B, A: val.A, handle: id}
}

// Mix blends a -> b in perceptual Oklab by t, constant-folding when inputs are literals.
func Mix(c *Ctx, a, b Color, t Float) Color {
	return MixSpace(c, binding.MixOklab, a, b, t)
}

// MixSpace blends a -> b in space by t, constant-folding when inputs are literals.
func MixSpace(c *Ctx, space binding.MixSpace, a, b Color, t Float) Color {
	if a.handle == 0 && b.handle == 0 && t.handle == 0 {
		m := binding.MixPremul(space, a.Premul(), b.Premul(), clamp01(t.val))
		return Color{R: m[0], G: m[1], B: m[2], A: m[3]}
	}
	if c == nil {
		m := binding.MixPremul(space, a.Premul(), b.Premul(), clamp01(t.val))
		return Color{R: m[0], G: m[1], B: m[2], A: m[3]}
	}
	expr := colorExpr{
		kind:      colorExprMix,
		space:     space,
		baseLit:   a.Premul(),
		mixLit:    b.Premul(),
		floatExpr: t,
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
	cur := binding.MixPremul(space, expr.baseLit, expr.mixLit, clamp01(t.val))
	id := c.allocColorExpr(expr)
	return Color{R: cur[0], G: cur[1], B: cur[2], A: cur[3], handle: id}
}

// Alpha scales base's premultiplied channels by a, constant-folding when inputs are literals.
func Alpha(c *Ctx, base Color, a Float) Color {
	if base.handle == 0 && a.handle == 0 {
		s := clamp01(a.val)
		return Color{R: base.R * s, G: base.G * s, B: base.B * s, A: base.A * s}
	}
	if c == nil {
		s := clamp01(a.val)
		return Color{R: base.R * s, G: base.G * s, B: base.B * s, A: base.A * s}
	}
	expr := colorExpr{
		kind:      colorExprAlpha,
		baseLit:   base.Premul(),
		floatExpr: a,
	}
	if base.handle != 0 {
		if be, ok := c.colorExprAt(base.handle); ok && be.kind == colorExprState {
			expr.alphaState = be.baseState
			expr.baseLit = be.baseState.Peek().Premul()
		}
	}
	s := clamp01(a.val)
	id := c.allocColorExpr(expr)
	return Color{R: expr.baseLit[0] * s, G: expr.baseLit[1] * s, B: expr.baseLit[2] * s, A: expr.baseLit[3] * s, handle: id}
}

// colorSig captures structural identity of a reactive Color binding so steady
// scope rebuilds reuse existing ParamID + ColorBindingID without re-allocating.
type colorSig struct {
	active   bool
	baseTok  binding.TokenID
	mixTok   binding.TokenID
	space    binding.MixSpace
	scalar   binding.ScalarID
	opScalar binding.ScalarID
	opMotion motion.TrackID
}

// colorBindingRes owns materialized L0 ParamID and L1 ColorBinding/Token resources for one color slot.
type colorBindingRes struct {
	param  scene.ParamID
	bind   binding.ColorBindingID
	ownTok binding.TokenID
	mixTok binding.TokenID
	baseSt *State[Color]
	mixSt  *State[Color]
	scalar binding.ScalarID
	scSt   *State[float32]
	sig    colorSig
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
