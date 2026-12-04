package ui

import (
	"math"
	"unsafe"

	"github.com/ekesti/etch/gfx/paint"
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

// FromPaint converts a straight-alpha Tier-0 paint.Color into a premultiplied ui.Color.
func FromPaint(c paint.Color) Color {
	return RGBA(c.R, c.G, c.B, c.A)
}

// Paint converts premultiplied ui.Color into straight-alpha paint.Color for .Draw/.DrawOver.
func (c Color) Paint() paint.Color {
	a := clamp01(c.A)
	if a <= 0 {
		return paint.Color{}
	}
	if a >= 1 {
		return paint.RGBA(clamp01(c.R), clamp01(c.G), clamp01(c.B), 1)
	}
	invA := 1.0 / a
	return paint.RGBA(clamp01(c.R*invA), clamp01(c.G*invA), clamp01(c.B*invA), a)
}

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

// WithAlpha returns a literal premultiplied Color with the same straight RGB and
// alpha replaced by a clamped to [0..1].
func (c Color) WithAlpha(a float32) Color {
	a = clamp01(a)
	if a <= 0 || c.A <= 0 {
		return Color{}
	}
	if c.A == 1 {
		return Color{R: c.R * a, G: c.G * a, B: c.B * a, A: a}
	}
	scale := a / c.A
	return Color{
		R: clamp01(c.R * scale),
		G: clamp01(c.G * scale),
		B: clamp01(c.B * scale),
		A: a,
	}
}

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
	colorExprMixAlpha
)

type colorExpr struct {
	kind       colorExprKind
	space      binding.MixSpace
	baseLit    [4]float32
	baseState  *State[Color]
	mixLit     [4]float32
	mixState   *State[Color]
	mixFloat   Float // mix weight t
	alphaFloat Float // alpha scale a
	hasAlpha   bool
}

// StateColor returns a GPU-bound reactive Color linked to st with zero rebuilds on change.
func StateColor(c *Ctx, st *State[Color]) Color {
	val := st.Peek()
	if c == nil || st == nil {
		return val
	}
	id := c.allocColorExpr(colorExpr{
		kind:       colorExprState,
		baseState:  st,
		baseLit:    val.Premul(),
		alphaFloat: Const(1),
	})
	return Color{R: val.R, G: val.G, B: val.B, A: val.A, handle: id}
}

// Mix blends a -> b in perceptual Oklab by t, constant-folding when inputs are literals.
func Mix(c *Ctx, a, b Color, t Float) Color {
	return MixIn(c, binding.MixOklab, a, b, t)
}

// MixIn blends a -> b in space by t, constant-folding when inputs are literals.
func MixIn(c *Ctx, space binding.MixSpace, a, b Color, t Float) Color {
	if a.handle == 0 && b.handle == 0 && t.handle == 0 {
		m := binding.MixPremul(space, a.Premul(), b.Premul(), clamp01(t.val))
		return Color{R: m[0], G: m[1], B: m[2], A: m[3]}
	}
	if c == nil {
		m := binding.MixPremul(space, a.Premul(), b.Premul(), clamp01(t.val))
		return Color{R: m[0], G: m[1], B: m[2], A: m[3]}
	}
	expr := colorExpr{
		kind:       colorExprMix,
		space:      space,
		baseLit:    a.Premul(),
		mixLit:     b.Premul(),
		mixFloat:   t,
		alphaFloat: Const(1),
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
	// If t is a constant-endpoint Lerp, fold its endpoint range [lo..hi] into baseLit/mixLit
	// so linear/Oklab mix tracks the single underlying scalar/motion cleanly.
	if t.handle != 0 && expr.baseState == nil && expr.mixState == nil {
		if fe, ok := c.floatExprAt(t.handle); ok && fe.kind == floatExprLerp {
			lo, hi := clamp01(fe.a), clamp01(fe.b)
			expr.baseLit = binding.MixPremul(space, expr.baseLit, expr.mixLit, lo)
			expr.mixLit = binding.MixPremul(space, a.Premul(), b.Premul(), hi)
			switch fe.tKind {
			case floatExprState:
				if fe.tSt != nil {
					nid := c.allocFloatExpr(floatExpr{kind: floatExprState, state: fe.tSt, val: fe.tSt.Peek()})
					expr.mixFloat = Float{val: fe.tSt.Peek(), handle: nid}
				}
			case floatExprTrack:
				nid := c.allocFloatExpr(floatExpr{kind: floatExprTrack, track: fe.tTrk, val: t.val})
				expr.mixFloat = Float{val: t.val, handle: nid}
			}
		}
	}
	cur := binding.MixPremul(space, expr.baseLit, expr.mixLit, clamp01(t.val))
	if t.handle != 0 && expr.baseState == nil && expr.mixState == nil {
		if fe, ok := c.floatExprAt(t.handle); ok && fe.kind == floatExprLerp {
			cur = binding.MixPremul(space, a.Premul(), b.Premul(), clamp01(t.val))
		}
	}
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
		kind:       colorExprAlpha,
		baseLit:    base.Premul(),
		mixFloat:   Const(0),
		alphaFloat: a,
		hasAlpha:   true,
	}
	baseCur := expr.baseLit
	if base.handle != 0 {
		if be, ok := c.colorExprAt(base.handle); ok {
			switch be.kind {
			case colorExprState:
				expr.baseState = be.baseState
				expr.baseLit = be.baseState.Peek().Premul()
				baseCur = expr.baseLit
			case colorExprMix:
				expr.kind = colorExprMixAlpha
				expr.space = be.space
				expr.baseState = be.baseState
				expr.baseLit = be.baseLit
				expr.mixState = be.mixState
				expr.mixLit = be.mixLit
				expr.mixFloat = be.mixFloat
				baseCur = binding.MixPremul(be.space, be.baseLit, be.mixLit, clamp01(be.mixFloat.val))
			case colorExprAlpha:
				if !be.hasAlpha || be.alphaFloat.handle == 0 {
					scalePrev := clamp01(be.alphaFloat.val)
					expr.baseState = be.baseState
					expr.baseLit = be.baseLit
					if be.baseState == nil {
						expr.baseLit = [4]float32{be.baseLit[0] * scalePrev, be.baseLit[1] * scalePrev, be.baseLit[2] * scalePrev, be.baseLit[3] * scalePrev}
					} else if a.handle == 0 {
						expr.alphaFloat = Const(clamp01(a.val) * scalePrev)
					}
					baseCur = expr.baseLit
				} else if a.handle == 0 {
					expr.baseState = be.baseState
					expr.baseLit = be.baseLit
					expr.alphaFloat = be.alphaFloat
					// Constant factor applied cleanly into Lerp if needed; keep reactivity of inner Float.
					s := clamp01(a.val)
					expr.baseLit = [4]float32{be.baseLit[0] * s, be.baseLit[1] * s, be.baseLit[2] * s, be.baseLit[3] * s}
					baseCur = expr.baseLit
				}
			}
		}
	}
	s := clamp01(a.val)
	id := c.allocColorExpr(expr)
	return Color{R: baseCur[0] * s, G: baseCur[1] * s, B: baseCur[2] * s, A: baseCur[3] * s, handle: id}
}

// colorSig captures structural identity of a reactive Color binding so steady
// scope rebuilds reuse existing ParamID + ColorBindingID without re-allocating.
type colorSig struct {
	kind     colorExprKind
	baseTok  binding.TokenID
	mixTok   binding.TokenID
	litHash  uint64
	exprHash uint64
	space    binding.MixSpace
	scalar   binding.ScalarID
	opScalar binding.ScalarID
	opMotion motion.TrackID
	mixMot   motion.TrackID
	hasMix   bool
	linkKind floatExprKind
	linkA    float32
	linkB    float32
}

func hashColorPair(a, b [4]float32) uint64 {
	h := fnvOffset64
	for i := range 4 {
		h = fnvMixU32(h, math.Float32bits(a[i]))
	}
	for i := range 4 {
		h = fnvMixU32(h, math.Float32bits(b[i]))
	}
	return h
}

// colorBindingRes owns materialized L0 ParamID and L1 ColorBinding/Token resources
// for one reactive/interned color slot (0 GC pointers; State refs stored via slot indices).
type colorBindingRes struct {
	param            scene.ParamID
	isSharedParam    bool
	isInterned       bool
	bind             binding.ColorBindingID
	link             binding.LinkID
	ownTok           binding.TokenID
	mixTok           binding.TokenID
	baseTokSlot      uint32
	mixTokSlot       uint32
	scalar           binding.ScalarID
	scSlot           uint32
	opSc             binding.ScalarID
	opSlot           uint32
	exprs            [8]binding.ExprID
	extraScalarSlots [4]uint32
	exprCount        uint8
	extraScalarCount uint8
	sig              colorSig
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
