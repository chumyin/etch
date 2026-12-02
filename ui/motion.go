package ui

import (
	"unsafe"

	"github.com/ekesti/etch/rt/motion"
)

// Float is an 8 B pointer-free scalar value holding either a literal float32
// (handle == 0) or a build-scratch handle to a reactive State[float32], Spring,
// Tween, or Lerp expression.
type Float struct {
	val    float32
	handle uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Float{})-8]

// Const returns a literal constant Float.
func Const(v float32) Float { return Float{val: v} }

// F is a concise alias for Const.
func F(v float32) Float { return Float{val: v} }

// Value returns the scalar's latest known value at build time.
func (f Float) Value() float32 { return f.val }

type floatExprKind uint8

const (
	floatExprConst floatExprKind = iota
	floatExprState
	floatExprTrack
	floatExprLerp
)

type floatExpr struct {
	kind  floatExprKind
	state *State[float32]
	track motion.TrackID
	a, b  float32
	tKind floatExprKind
	tSt   *State[float32]
	tTrk  motion.TrackID
	val   float32
}

// StateFloat binds st directly into L1 ScalarID / LayerBinding / ColorBinding
// channels so updating st drives GPU frames with zero rebuilds.
func StateFloat(c *Ctx, st *State[float32]) Float {
	if st == nil {
		return Float{}
	}
	v := st.Peek()
	if c == nil {
		return Float{val: v}
	}
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprState,
		state: st,
		val:   v,
	})
	return Float{val: v, handle: id}
}

// Spring creates or retargets a key-pinned motion.Spring track seeded at initial target.
func Spring(c *Ctx, key any, target float32, spec motion.SpringSpec) Float {
	return SpringFrom(c, key, target, target, spec)
}

// SpringFrom creates a key-pinned motion.Spring track starting at initial and animating to target.
func SpringFrom(c *Ctx, key any, initial, target float32, spec motion.SpringSpec) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: target}
	}
	slot := c.acquireSpring(key, initial, target, spec)
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprTrack,
		track: slot.track,
		val:   slot.curVal,
	})
	return Float{val: slot.curVal, handle: id}
}

// Tween creates or retargets a key-pinned motion.Tween track animating from -> to.
func Tween(c *Ctx, key any, from, to float32, spec motion.TweenSpec) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: to}
	}
	slot := c.acquireTween(key, from, to, spec)
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprTrack,
		track: slot.track,
		val:   slot.curVal,
	})
	return Float{val: slot.curVal, handle: id}
}

// Transition creates or smoothly retargets a key-pinned master-clock
// motion.Transition track seeded at initial target.
func Transition(c *Ctx, key any, target float32, spec motion.TransitionSpec) Float {
	return TransitionFrom(c, key, target, target, spec)
}

// TransitionFrom creates or smoothly retargets a key-pinned master-clock
// motion.Transition track starting at initial and animating toward target.
func TransitionFrom(c *Ctx, key any, initial, target float32, spec motion.TransitionSpec) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: target}
	}
	slot := c.acquireTransition(key, initial, target, spec)
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprTrack,
		track: slot.track,
		val:   slot.curVal,
	})
	return Float{val: slot.curVal, handle: id}
}

// OnSettle attaches a one-shot callback invoked on the main thread when the
// underlying motion.TrackID of f settles (if f is already settled, fires on the
// next Motion.Step tick). No-op for constant or StateFloat values.
func OnSettle(c *Ctx, f Float, fn func()) {
	if c == nil || c.v == nil || c.v.surf == nil || fn == nil || f.handle == 0 {
		return
	}
	mot := c.v.surf.Motion()
	if mot == nil {
		return
	}
	if trk, ok := c.resolveTrackID(f); ok && trk.IsValid() {
		mot.SetOnSettle(trk, fn)
	}
}

func (c *Ctx) resolveTrackID(f Float) (motion.TrackID, bool) {
	if c == nil || f.handle == 0 {
		return motion.TrackID{}, false
	}
	fe, ok := c.floatExprAt(f.handle)
	if !ok {
		return motion.TrackID{}, false
	}
	switch fe.kind {
	case floatExprTrack:
		return fe.track, fe.track.IsValid()
	case floatExprLerp:
		return fe.tTrk, fe.tKind == floatExprTrack && fe.tTrk.IsValid()
	default:
		return motion.TrackID{}, false
	}
}

// Lerp linearly interpolates a -> b by normalized reactive t (mapped via rt/binding.LinkSpec
// on GPU bindings, or constant-folded immediately when t is constant).
func Lerp(c *Ctx, a, b float32, t Float) Float {
	cur := a + (b-a)*t.val
	if t.handle == 0 || c == nil {
		return Float{val: cur}
	}
	te, ok := c.floatExprAt(t.handle)
	if !ok {
		return Float{val: cur}
	}
	switch te.kind {
	case floatExprState:
		id := c.allocFloatExpr(floatExpr{
			kind:  floatExprLerp,
			a:     a,
			b:     b,
			tKind: floatExprState,
			tSt:   te.state,
			val:   cur,
		})
		return Float{val: cur, handle: id}
	case floatExprTrack:
		id := c.allocFloatExpr(floatExpr{
			kind:  floatExprLerp,
			a:     a,
			b:     b,
			tKind: floatExprTrack,
			tTrk:  te.track,
			val:   cur,
		})
		return Float{val: cur, handle: id}
	case floatExprLerp:
		// Fold affine composition: a + (b-a)*(te.a + (te.b-te.a)*u)
		id := c.allocFloatExpr(floatExpr{
			kind:  floatExprLerp,
			a:     a + (b-a)*te.a,
			b:     a + (b-a)*te.b,
			tKind: te.tKind,
			tSt:   te.tSt,
			tTrk:  te.tTrk,
			val:   cur,
		})
		return Float{val: cur, handle: id}
	default:
		return Float{val: cur}
	}
}
