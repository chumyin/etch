package ui

import (
	"cmp"
	"math"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/motion"
)

type Float struct {
	val    float32
	handle uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Float{})-8]

func ConstFloat(v float32) Float { return Float{val: v} }
func (f Float) Value() float32   { return f.val }

// Active reports whether f is backed by an actively animating L1 channel.
func (f Float) Active(c *Ctx) bool {
	if f.handle == 0 || c == nil || c.v == nil || c.v.surf == nil {
		return false
	}
	ch, _, ok := c.v.resolveFloatChannel(f, c)
	return ok && c.v.surf.ChannelBank().IsActive(ch)
}

type floatExprKind uint8

const (
	floatExprConst floatExprKind = iota
	floatExprState
	floatExprChannel
	floatExprExpr
	floatExprScrollX
	floatExprScrollProgressX
	floatExprScrollY
	floatExprScrollProgressY
)

type floatExpr struct {
	kind             floatExprKind
	bounded          bool
	state            *State[float32]
	ch               rt.ChannelID
	scroll           *ScrollState
	exprOp           rt.ExprOp
	argA, argB, argT uint32
	valA, valB, val  float32
	lo, hi           float32
}

func (c *Ctx) acquireMotionSlot(kind rt.ChannelKind, initial float32) (*motionSlot, bool) {
	if c == nil || c.v == nil || c.curScope == 0 || int(c.curScope) >= len(c.v.scopes) {
		return nil, false
	}
	v, ss := c.v, &c.v.scopes[c.curScope]
	nk := derivePathSlotKey(uint64(c.curScope), 0x02, uint32(ss.motionCursor+1), false)
	if n := len(c.buildFrames); n > 0 {
		fr := &c.buildFrames[n-1]
		fr.motionOrd++
		nk = derivePathSlotKey(fr.pathHash, 0x02, fr.motionOrd, fr.keyDepth > 0)
	}
	idx := -1
	if cur := ss.motionCursor; cur < len(ss.motions) && ss.motions[cur].key == nk && !ss.motions[cur].used {
		idx = cur
	} else if m, ok := ss.motionIndex[nk]; ok && m < len(ss.motions) && ss.motions[m].key == nk && !ss.motions[m].used {
		idx = m
	} else {
		for i := range ss.motions {
			if ss.motions[i].key == nk && !ss.motions[i].used {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		for dupOrd := uint32(1); slices.IndexFunc(ss.motions, func(m motionSlot) bool { return m.key == nk && m.used }) >= 0; dupOrd++ {
			nk = derivePathSlotKey(uint64(nk), 0x03, dupOrd, true)
			if j := slices.IndexFunc(ss.motions, func(m motionSlot) bool { return m.key == nk && !m.used }); j >= 0 {
				idx = j
				break
			}
		}
	}
	isNew := idx < 0
	if isNew {
		idx = len(ss.motions)
		ss.motions = append(ss.motions, motionSlot{key: nk, kind: kind, curVal: initial})
		if ss.motionIndex != nil {
			ss.motionIndex[nk] = idx
		} else if len(ss.motions) > 8 {
			ss.motionIndex = make(map[NodeKey]int, len(ss.motions))
			for i := range ss.motions {
				ss.motionIndex[ss.motions[i].key] = i
			}
		}
	}
	ss.motionCursor = idx + 1
	sl := &ss.motions[idx]
	sl.used = true
	if !sl.ch.Valid() {
		if v.surf != nil {
			sl.ch = v.surf.CreateChannel(kind, initial)
		}
		sl.kind, sl.curVal, isNew = kind, initial, true
	} else if v.surf != nil {
		if val, ok := v.surf.ChannelBank().Value(sl.ch); ok {
			sl.curVal = val
		}
	}
	return sl, isNew
}

func notifyFloatChannelLeaf(v *View, target uint64, val float32) {
	if v != nil && v.surf != nil && !v.detached.Load() {
		v.surf.SetChannel(rt.ChannelID(target), val)
	}
}

func StateFloat(c *Ctx, st *State[float32]) Float {
	if st == nil {
		return Float{}
	}
	val := st.Peek()
	if c == nil || c.v == nil {
		return Float{val: val}
	}
	var ch rt.ChannelID
	if sl, _ := c.acquireMotionSlot(rt.ChanConst, val); sl != nil && sl.ch.Valid() {
		ch = sl.ch
		if sl.leafState != st {
			if sl.leafState != nil {
				sl.leafState.detachLeaf(c.v, uint64(ch))
			}
			sl.leafState = st
			st.attachLeaf(c.v, uint64(ch), notifyFloatChannelLeaf)
		}
		if !almostEqual32(sl.curVal, val) {
			c.v.surf.SetChannel(ch, val)
			sl.curVal = val
		}
	}
	return Float{val: val, handle: c.allocFloatExpr(floatExpr{kind: floatExprState, state: st, ch: ch, val: val})}
}

func transitionSpecChanged(a, b TransitionSpec) bool {
	return a.Duration != b.Duration ||
		a.Delay != b.Delay ||
		a.Bezier != b.Bezier ||
		a.Instant != b.Instant ||
		a.NoProportionalReverse != b.NoProportionalReverse ||
		(a.Curve == nil) != (b.Curve == nil)
}

func animateMotionFloat(c *Ctx, kind rt.ChannelKind, initial, target float32, instant bool, spec rt.AnimSpec, drivesScope bool) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: target}
	}
	if instant {
		initial = target
	}
	sl, isNew := c.acquireMotionSlot(kind, initial)
	if sl == nil {
		return Float{val: target}
	}
	sl.drivesScope = sl.drivesScope || drivesScope
	specChanged := !isNew && ((kind == rt.ChanSpring && sl.springSpec != spec.Spring) || (kind == rt.ChanTransition && transitionSpecChanged(sl.transSpec, spec.Transition)))
	if instant {
		if !almostEqual32(sl.curVal, target) || !almostEqual32(sl.target, target) || specChanged {
			c.v.surf.SetChannel(sl.ch, target)
		}
		sl.curVal, sl.snapped = target, true
	} else if (isNew && !almostEqual32(initial, target)) || (!isNew && (!almostEqual32(sl.target, target) || sl.snapped || specChanged)) {
		c.v.surf.AnimateChannel(sl.ch, target, spec)
		sl.snapped = false
	}
	sl.target = target
	sl.springSpec = spec.Spring
	sl.transSpec = spec.Transition
	active := !instant && c.v.surf.ChannelBank().IsActive(sl.ch)
	if isNew || (!active && almostEqual32(sl.curVal, target)) {
		sl.minBound, sl.maxBound = min(initial, sl.curVal, target), max(initial, sl.curVal, target)
	} else {
		sl.minBound, sl.maxBound = min(sl.minBound, sl.curVal, target), max(sl.maxBound, sl.curVal, target)
	}
	lo, hi := sl.minBound, sl.maxBound
	bounded := true
	if kind == rt.ChanSpring && spec.Spring.Stiffness > 0 && spec.Spring.Damping*spec.Spring.Damping < 4*spec.Spring.Stiffness*max(spec.Spring.Mass, 1) {
		pad := 0.08 * (hi - lo)
		lo, hi = lo-pad, hi+pad
	} else if kind == rt.ChanTransition {
		if spec.Transition.Curve != nil {
			bounded = false
		} else if bz := spec.Transition.Bezier; bz != ([4]float32{}) && (bz[1] < 0 || bz[1] > 1 || bz[3] < 0 || bz[3] > 1) {
			minY, maxY := cubicBezierYBounds(bz[1], bz[3])
			span := hi - lo
			lo, hi = lo+minY*span, hi+(maxY-1)*span
		}
	}
	if drivesScope {
		if active || (!instant && !almostEqual32(sl.curVal, target)) {
			c.v.registerDrivenChan(sl.ch, c.curScope, sl.curVal)
			c.v.surf.RequestWake()
		} else {
			c.v.unregisterDrivenChan(sl.ch)
		}
	}
	return Float{val: sl.curVal, handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, bounded: bounded, ch: sl.ch, val: sl.curVal, lo: lo, hi: hi})}
}

func cubicBezierYBounds(y1, y2 float32) (minY, maxY float32) {
	minY, maxY = 0, 1
	eval := func(u float64) {
		if u > 0 && u < 1 {
			omu := 1 - u
			y := float32(3*omu*omu*u*float64(y1) + 3*omu*u*u*float64(y2) + u*u*u)
			minY, maxY = min(minY, y), max(maxY, y)
		}
	}
	a := float64(3*y1 - 3*y2 + 1)
	b := float64(2 * (y2 - 2*y1))
	c := float64(y1)
	if math.Abs(a) < 1e-7 {
		if math.Abs(b) > 1e-7 {
			eval(-c / b)
		}
	} else if disc := b*b - 4*a*c; disc >= 0 {
		sq := math.Sqrt(disc)
		eval((-b - sq) / (2 * a))
		eval((-b + sq) / (2 * a))
	}
	return minY, maxY
}

// Spring returns an L1 GPU-driven Float that springs toward target with spec.
// On first mount, it starts at from[0] if provided, otherwise at target.
func Spring(c *Ctx, target float32, spec SpringSpec, from ...float32) Float {
	initial := target
	if len(from) > 0 {
		initial = from[0]
	}
	return animateMotionFloat(c, rt.ChanSpring, initial, target, spec.Instant, rt.AnimSpec{Kind: rt.ChanSpring, Spring: spec}, false)
}

// Transition returns an L1 GPU-driven Float that interpolates toward target with spec.
// On first mount, it starts at from[0] if provided, otherwise at target.
func Transition(c *Ctx, target float32, spec TransitionSpec, from ...float32) Float {
	initial := target
	if len(from) > 0 {
		initial = from[0]
	}
	return animateMotionFloat(c, rt.ChanTransition, initial, target, spec.Instant, rt.AnimSpec{Kind: rt.ChanTransition, Transition: spec}, false)
}

// AnimateFloat returns a scope-rebuilding spring-animated float32 toward target with spec.
// On first mount, it starts at from[0] if provided, otherwise at target.
func AnimateFloat(c *Ctx, target float32, spec SpringSpec, from ...float32) float32 {
	initial := target
	if len(from) > 0 {
		initial = from[0]
	}
	return animateMotionFloat(c, rt.ChanSpring, initial, target, spec.Instant, rt.AnimSpec{Kind: rt.ChanSpring, Spring: spec}, true).val
}

func Tween(c *Ctx, active bool, from, to float32, spec motion.TweenSpec, resetKey uint64) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: from}
	}
	sl, isNew := c.acquireMotionSlot(rt.ChanTween, from)
	if sl == nil {
		return Float{val: from}
	}
	if !active || spec.Instant {
		rest := from
		if active && spec.Instant {
			rest = to
		}
		if isNew || !almostEqual32(sl.curVal, rest) || !almostEqual32(sl.target, rest) {
			c.v.surf.SetChannel(sl.ch, rest)
			sl.curVal = rest
		}
		sl.target, sl.tweenReset, sl.tweenDur, sl.tweenDelay, sl.tweenBezier = rest, resetKey, spec.Duration, spec.Delay, spec.Bezier
	} else if isNew || sl.tweenReset != resetKey || sl.tweenDur != spec.Duration || sl.tweenDelay != spec.Delay || sl.tweenBezier != spec.Bezier || !almostEqual32(sl.target, to) {
		sl.target, sl.tweenReset, sl.tweenDur, sl.tweenDelay, sl.tweenBezier, sl.curVal = to, resetKey, spec.Duration, spec.Delay, spec.Bezier, from
		c.v.surf.SetChannel(sl.ch, from)
		c.v.surf.AnimateChannel(sl.ch, to, rt.AnimSpec{Kind: rt.ChanTween, Tween: spec})
	}
	return Float{val: sl.curVal, handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, bounded: true, ch: sl.ch, val: sl.curVal, lo: min(from, to), hi: max(from, to)})}
}

type PulseOpts struct {
	From, To      float32
	Period, Delay time.Duration
	Cadence       motion.Cadence
	MaxFPS        float32
	Active        bool
	ResetKey      uint64
}

func Pulse(c *Ctx, opts PulseOpts) Float {
	if opts.From == 0 && opts.To == 0 {
		opts.From = 1
	}
	if opts.Cadence == 0 && opts.MaxFPS == 0 {
		opts.Cadence = motion.CadenceAmbient
	}
	return Tween(c, opts.Active, opts.From, opts.To, motion.TweenSpec{Duration: cmp.Or(max(opts.Period, 0), 1200*time.Millisecond), Delay: opts.Delay, Repeat: -1, Cadence: opts.Cadence, MaxFPS: opts.MaxFPS, CurveKind: motion.CurveCosine}, opts.ResetKey)
}

type SpringState struct {
	mu              sync.Mutex
	surf            *rt.Surface
	ch              rt.ChannelID
	spec            SpringSpec
	target, current float32
	owned           bool
}

func NewSpringState(initial float32, spec SpringSpec) *SpringState {
	return &SpringState{spec: spec, target: initial, current: initial}
}
func UseSpringState(c *Ctx, initial float32, spec SpringSpec) *SpringState {
	if c == nil || c.v == nil {
		return NewSpringState(initial, spec)
	}
	st := Use(c, func() *SpringState { return NewSpringState(initial, spec) })
	st.attachSurface(c.v.surf, &spec)
	return st
}
func (s *SpringState) attachSurface(surf *rt.Surface, newSpec *SpringSpec) (rt.ChannelID, float32) {
	if s == nil || surf == nil {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if newSpec != nil {
		s.spec = *newSpec
	}
	if !(s.surf == surf && s.ch.Valid()) {
		if s.owned && s.surf != nil && s.surf != surf && s.ch.Valid() {
			s.surf.ReleaseChannel(s.ch)
		}
		s.surf, s.ch, s.owned = surf, surf.CreateChannel(rt.ChanSpring, s.current), true
		if !almostEqual32(s.current, s.target) && s.ch.Valid() {
			surf.AnimateChannel(s.ch, s.target, rt.AnimSpec{Kind: rt.ChanSpring, Spring: s.spec})
		}
	}
	cur := s.current
	if s.ch.Valid() {
		if v, ok := surf.ChannelBank().Value(s.ch); ok {
			cur = v
		}
	}
	return s.ch, cur
}
func (s *SpringState) Dispose() {
	if s != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.owned && s.surf != nil && s.ch.Valid() {
			s.surf.ReleaseChannel(s.ch)
		}
		s.surf, s.ch, s.owned = nil, 0, false
	}
}
func (s *SpringState) Value() float32 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.surf != nil && s.ch.Valid() {
		if v, ok := s.surf.ChannelBank().Value(s.ch); ok {
			return v
		}
	}
	return s.current
}
func (s *SpringState) Target() float32 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target
}
func (s *SpringState) applyTarget(target float32, snap bool, opts []SpringSpec) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(opts) > 0 {
		s.spec = opts[0]
	}
	s.target = target
	if snap {
		s.current = target
	}
	if s.surf != nil && s.ch.Valid() {
		if snap || s.spec.Instant {
			s.surf.SetChannel(s.ch, target)
		} else {
			s.surf.AnimateChannel(s.ch, target, rt.AnimSpec{Kind: rt.ChanSpring, Spring: s.spec})
		}
	}
}
func (s *SpringState) Set(v float32) { s.applyTarget(v, true, nil) }
func (s *SpringState) AnimateTo(target float32, opts ...SpringSpec) {
	s.applyTarget(target, false, opts)
}
func (s *SpringState) Float(c *Ctx) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: s.Value()}
	}
	ch, cur := s.attachSurface(c.v.surf, nil)
	if !ch.Valid() {
		return Float{val: cur}
	}
	return Float{val: cur, handle: c.allocFloatExpr(floatExpr{kind: floatExprChannel, ch: ch, val: cur})}
}

type settleObserver struct {
	v      *View
	ch     rt.ChannelID
	target float32
	armed  bool
	fired  bool
	fn     func()
}

func (o *settleObserver) Dispose() {
	if o == nil || o.v == nil || !o.ch.Valid() {
		return
	}
	o.v.clearSettleCallback(o.ch)
	if o.v.surf != nil {
		if _, hasScope := o.v.settleScopes[o.ch]; !hasScope {
			o.v.surf.SetChannelNotifySettle(o.ch, false)
		}
	}
	o.ch = 0
}

func OnSettle(c *Ctx, f Float, fn func()) {
	if c == nil || c.v == nil || c.v.surf == nil || fn == nil {
		return
	}
	ch, curVal, ok := c.v.resolveFloatChannel(f, c)
	if !ok || !ch.Valid() {
		return
	}
	target := curVal
	if sc := c.curScope; int(sc) < len(c.v.scopes) {
		if i := slices.IndexFunc(c.v.scopes[sc].motions, func(m motionSlot) bool { return m.ch == ch }); i >= 0 {
			target = c.v.scopes[sc].motions[i].target
		}
	}
	obs := Use(c, func() *settleObserver { return &settleObserver{v: c.v, ch: ch, target: target} })
	if obs.ch != ch {
		obs.Dispose()
		obs.v, obs.ch, obs.target, obs.armed, obs.fired = c.v, ch, target, false, false
	} else if !almostEqual32(obs.target, target) {
		obs.target = target
		obs.armed, obs.fired = false, false
	}
	obs.fn = fn
	if obs.fired {
		return
	}
	bank := c.v.surf.ChannelBank()
	if val, valid := bank.Value(ch); valid && !bank.IsActive(ch) && almostEqual32(val, obs.target) {
		obs.fired = true
		c.v.clearSettleCallback(ch)
		fn()
		return
	}
	if !obs.armed {
		obs.armed = true
		c.v.registerSettleCallback(ch, c.curScope, func() {
			if obs.fired || obs.ch != ch {
				return
			}
			obs.fired = true
			if obs.fn != nil {
				obs.fn()
			}
		})
		c.v.surf.SetChannelNotifySettle(ch, true)
	}
}

func makeExprFloat(c *Ctx, op rt.ExprOp, argA, argB, argT Float, valA, valB, cur float32) Float {
	if c == nil || c.v == nil || c.v.surf == nil || (argA.handle == 0 && argB.handle == 0 && argT.handle == 0) {
		return Float{val: cur}
	}
	res := func(f Float, fb float32) (rt.ChannelID, float32) {
		if ch, v, ok := c.v.resolveFloatChannel(f, c); ok {
			return ch, v
		}
		return 0, fb
	}
	chA, va := res(argA, valA)
	chB, vb := res(argB, valB)
	chT, _ := res(argT, 0)
	sl, _ := c.acquireMotionSlot(rt.ChanExpr, cur)
	if (!chA.Valid() && !chB.Valid() && !chT.Valid()) || sl == nil || !sl.ch.Valid() {
		return Float{val: cur}
	}
	c.v.surf.SetExpr(sl.ch, op, chA, chB, chT, va, vb)
	sl.curVal = cur
	lo, hi, bounded := evalExprBounds(c, op, argA, argB, argT, va, vb)
	return Float{val: cur, handle: c.allocFloatExpr(floatExpr{kind: floatExprExpr, bounded: bounded, ch: sl.ch, exprOp: op, argA: argA.handle, argB: argB.handle, argT: argT.handle, valA: va, valB: vb, val: cur, lo: lo, hi: hi})}
}

func evalExprBounds(c *Ctx, op rt.ExprOp, argA, argB, argT Float, va, vb float32) (lo, hi float32, ok bool) {
	opBounds := func(f Float, fb float32) (float32, float32, bool) {
		if f.handle == 0 {
			return fb, fb, true
		}
		fe, found := c.floatExprAt(f.handle)
		if !found || !fe.bounded {
			return 0, 0, false
		}
		return fe.lo, fe.hi, true
	}
	loA, hiA, okA := opBounds(argA, va)
	loB, hiB, okB := opBounds(argB, vb)
	loT, hiT, okT := opBounds(argT, 0)
	switch op {
	case rt.ExprSmoothstep:
		lo, hi, ok = 0, 1, true
	case rt.ExprClamp:
		if !okA || !okB {
			return 0, 0, false
		}
		lo, hi, ok = min(loA, loB), max(hiA, hiB), true
		if okT {
			lo, hi = min(max(loT, lo), hi), min(max(hiT, lo), hi)
		}
	case rt.ExprLerp:
		if !okA || !okB || !okT {
			return 0, 0, false
		}
		v0, v1 := loA+(loB-loA)*loT, loA+(loB-loA)*hiT
		v2, v3 := hiA+(hiB-hiA)*loT, hiA+(hiB-hiA)*hiT
		v4, v5 := loA+(hiB-loA)*loT, loA+(hiB-loA)*hiT
		v6, v7 := hiA+(loB-hiA)*loT, hiA+(loB-hiA)*hiT
		lo = min(v0, v1, v2, v3, v4, v5, v6, v7)
		hi = max(v0, v1, v2, v3, v4, v5, v6, v7)
		ok = true
	case rt.ExprAdd:
		if !okA || !okB {
			return 0, 0, false
		}
		lo, hi, ok = loA+loB, hiA+hiB, true
	case rt.ExprMul:
		if !okA || !okB {
			return 0, 0, false
		}
		p0, p1, p2, p3 := loA*loB, loA*hiB, hiA*loB, hiA*hiB
		lo, hi, ok = min(p0, p1, p2, p3), max(p0, p1, p2, p3), true
	case rt.ExprDiv:
		if !okA || !okB || (loB <= 0 && hiB >= 0) {
			return 0, 0, false
		}
		q0, q1, q2, q3 := loA/loB, loA/hiB, hiA/loB, hiA/hiB
		lo, hi, ok = min(q0, q1, q2, q3), max(q0, q1, q2, q3), true
	}
	if !ok || math.IsNaN(float64(lo)) || math.IsNaN(float64(hi)) || math.IsInf(float64(lo), 0) || math.IsInf(float64(hi), 0) {
		return 0, 0, false
	}
	return lo, hi, true
}

func Lerp(c *Ctx, a, b float32, t Float) Float {
	return makeExprFloat(c, rt.ExprLerp, Float{}, Float{}, t, a, b, a+(b-a)*t.val)
}
func Clamp(c *Ctx, f Float, lo, hi float32) Float { return f.Clamp(c, lo, hi) }
func (f Float) Clamp(c *Ctx, lo, hi float32) Float {
	if lo > hi {
		lo, hi = hi, lo
	}
	return makeExprFloat(c, rt.ExprClamp, Float{}, Float{}, f, lo, hi, min(max(f.val, lo), hi))
}
func Smoothstep(c *Ctx, edge0, edge1 float32, f Float) Float { return f.Smoothstep(c, edge0, edge1) }
func (f Float) Smoothstep(c *Ctx, edge0, edge1 float32) Float {
	var u float32
	if edge1 != edge0 {
		u = clamp01((f.val - edge0) / (edge1 - edge0))
	}
	return makeExprFloat(c, rt.ExprSmoothstep, Float{}, Float{}, f, edge0, edge1, u*u*(3-2*u))
}
func (f Float) Mul(c *Ctx, k float32) Float {
	return makeExprFloat(c, rt.ExprMul, f, Float{}, Float{}, f.val, k, f.val*k)
}
func Mul(c *Ctx, a, b Float) Float {
	return makeExprFloat(c, rt.ExprMul, a, b, Float{}, a.val, b.val, a.val*b.val)
}
func (f Float) Div(c *Ctx, d float32) Float {
	var cur float32
	if d != 0 {
		cur = f.val / d
	}
	return makeExprFloat(c, rt.ExprDiv, f, Float{}, Float{}, f.val, d, cur)
}
func Div(c *Ctx, a, b Float) Float {
	var cur float32
	if b.val != 0 {
		cur = a.val / b.val
	}
	return makeExprFloat(c, rt.ExprDiv, a, b, Float{}, a.val, b.val, cur)
}
func Recip(c *Ctx, f Float) Float {
	var cur float32
	if f.val != 0 {
		cur = 1 / f.val
	}
	return makeExprFloat(c, rt.ExprDiv, Float{val: 1}, f, Float{}, 1, f.val, cur)
}
func (f Float) Add(c *Ctx, d float32) Float {
	return makeExprFloat(c, rt.ExprAdd, f, Float{}, Float{}, f.val, d, f.val+d)
}
func Add(c *Ctx, a, b Float) Float {
	return makeExprFloat(c, rt.ExprAdd, a, b, Float{}, a.val, b.val, a.val+b.val)
}
func (f Float) Remap(c *Ctx, inMin, inMax, outMin, outMax float32) Float {
	if inMax == inMin {
		return Float{val: outMin}
	}
	return f.Add(c, -inMin).Mul(c, (outMax-outMin)/(inMax-inMin)).Add(c, outMin)
}

func (v *View) resolveFloatChannel(f Float, ctx *Ctx) (rt.ChannelID, float32, bool) {
	if f.handle == 0 || ctx == nil || v == nil || v.surf == nil {
		return 0, f.val, false
	}
	fe, ok := ctx.floatExprAt(f.handle)
	if !ok {
		return 0, f.val, false
	}
	ch := fe.ch
	if fe.scroll != nil && (fe.kind == floatExprScrollX || fe.kind == floatExprScrollY) {
		fe.scroll.ensureChannels(v, false)
		ch = fe.scroll.ch[int(fe.kind-floatExprScrollX)/2]
	} else if fe.scroll != nil && (fe.kind == floatExprScrollProgressX || fe.kind == floatExprScrollProgressY) {
		fe.scroll.ensureChannels(v, true)
		ch = fe.scroll.progCh[int(fe.kind-floatExprScrollProgressX)/2]
	}
	return ch, fe.val, ch.Valid()
}

func (v *View) resolveColorChannel(col Color, ctx *Ctx) (rt.ChannelID, [4]float32, [4]float32, bool) {
	chHandle := col.exprHandle()
	if chHandle == 0 || ctx == nil || v == nil || v.surf == nil {
		p := col.Premul()
		return 0, p, p, false
	}
	ce, ok := ctx.colorExprAt(chHandle)
	if !ok {
		p := col.Premul()
		return 0, p, p, false
	}
	switch ce.kind {
	case colorExprMix:
		if ch, _, okCh := v.resolveFloatChannel(ce.mixFloat, ctx); okCh {
			return ch, ce.baseLit, ce.mixLit, true
		}
	case colorExprScaleAlpha:
		if ch, _, okCh := v.resolveFloatChannel(ce.alphaFloat, ctx); okCh {
			return ch, [4]float32{}, ce.baseLit, true
		}
	case colorExprWithAlpha:
		if ch, _, okCh := v.resolveFloatChannel(ce.alphaFloat, ctx); okCh {
			var fullAlpha [4]float32
			if ce.baseLit[3] > 0 {
				if ce.baseLit[3] == 1 {
					fullAlpha = ce.baseLit
				} else {
					inv := 1 / ce.baseLit[3]
					fullAlpha = [4]float32{ce.baseLit[0] * inv, ce.baseLit[1] * inv, ce.baseLit[2] * inv, 1}
				}
			}
			return ch, [4]float32{}, fullAlpha, true
		}
	}
	return 0, ce.baseLit, ce.baseLit, false
}
