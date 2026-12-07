package ui

import (
	"sync"
	"time"
	"unsafe"

	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
)

// Float is an 8 B pointer-free scalar value holding either a literal float32
// (handle == 0) or a build-scratch handle to a reactive State[float32], Spring,
// Transition, ScrollState offset/progress, or L1 expression DAG combinator.
type Float struct {
	val    float32
	handle uint32
}

var _ = [1]struct{}{}[unsafe.Sizeof(Float{})-8]

// ConstFloat creates a constant literal Float with zero allocations and no *Ctx.
func ConstFloat(v float32) Float { return Float{val: v} }

// Value returns the scalar's latest known value at build time.
func (f Float) Value() float32 { return f.val }

type floatExprKind uint8

const (
	floatExprConst floatExprKind = iota
	floatExprState
	floatExprTrack
	floatExprLerp
	floatExprScrollX
	floatExprScrollProgressX
	floatExprScrollY
	floatExprScrollProgressY
	floatExprLook
	floatExprOp
)

type floatExpr struct {
	kind           floatExprKind
	state          *State[float32]
	track          motion.TrackID
	scroll         *ScrollState
	look           binding.LookID
	lookCh         binding.LookChannel
	a, b           float32
	tKind          floatExprKind
	tSt            *State[float32]
	tTrk           motion.TrackID
	op             binding.ExprOp
	argA           uint32
	argB           uint32
	argC           uint32
	c0, c1, c2, c3 float32
	val            float32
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

// Spring creates or retargets a motion.Spring track seeded at initial target.
func Spring(c *Ctx, target float32, spec SpringSpec) Float {
	return SpringFrom(c, target, target, spec)
}

// SpringFrom creates a motion.Spring track starting at initial and animating to target.
func SpringFrom(c *Ctx, initial, target float32, spec SpringSpec) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: target}
	}
	slot := c.acquireSpring(initial, target, spec)
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprTrack,
		track: slot.track,
		val:   slot.curVal,
	})
	return Float{val: slot.curVal, handle: id}
}

// SpringState is an imperative reactive spring handle that can be driven
// outside Go rebuilds (for example from OnPan gesture callbacks) while staying
// bound directly to L1 Float expressions.
type SpringState struct {
	mu      sync.Mutex
	surf    *engine.Surface
	track   motion.TrackID
	spec    SpringSpec
	target  float32
	current float32
	owned   bool
}

// NewSpringState creates a detached SpringState seeded at initial.
func NewSpringState(initial float32, spec SpringSpec) *SpringState {
	return &SpringState{
		spec:    spec,
		target:  initial,
		current: initial,
	}
}

// UseSpringState returns a scope-persistent SpringState disposed automatically
// when the owning scope unmounts (via its Dispose method on ui.Use).
func UseSpringState(c *Ctx, initial float32, spec SpringSpec) *SpringState {
	if c == nil || c.v == nil {
		return NewSpringState(initial, spec)
	}
	st := Use(c, func() *SpringState {
		return NewSpringState(initial, spec)
	})
	st.mu.Lock()
	st.spec = spec
	st.mu.Unlock()
	if st.surf == nil && c.v.surf != nil {
		st.attachSurface(c.v.surf)
	}
	return st
}

func (s *SpringState) attachSurface(surf *engine.Surface) {
	if s == nil || surf == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.surf == surf && s.track != (motion.TrackID{}) {
		return
	}
	mot := surf.Motion()
	if mot == nil {
		s.surf = surf
		return
	}
	l1 := surf.LockL1()
	defer surf.UnlockL1(l1)
	if s.track != (motion.TrackID{}) && s.owned && s.surf != nil && s.surf != surf {
		if oldMot := s.surf.Motion(); oldMot != nil {
			oldMot.Release(s.track)
		}
	}
	s.surf = surf
	spec := s.spec
	spec.InitialVelocity = 0
	s.track = mot.AddSpring(spec, s.current, s.target, nil)
	s.owned = true
	if !almostEqual32(s.current, s.target) {
		surf.MarkDirty(input.DirtyMotion)
	}
}

// Dispose releases the underlying motion track if still bound.
func (s *SpringState) Dispose() {
	if s == nil {
		return
	}
	s.mu.Lock()
	surf := s.surf
	trk := s.track
	owned := s.owned
	s.track = motion.TrackID{}
	s.owned = false
	s.surf = nil
	s.mu.Unlock()
	if surf != nil && trk != (motion.TrackID{}) && owned {
		if mot := surf.Motion(); mot != nil {
			l1 := surf.LockL1()
			mot.Release(trk)
			surf.UnlockL1(l1)
		}
	}
}

// Value returns the spring's current value (snapped or live from L1).
func (s *SpringState) Value() float32 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	surf := s.surf
	trk := s.track
	cur := s.current
	s.mu.Unlock()
	if surf != nil && trk != (motion.TrackID{}) {
		if mot := surf.Motion(); mot != nil {
			if v, ok := mot.Value(trk); ok {
				return v
			}
		}
	}
	return cur
}

// Target returns the latest target assigned to s.
func (s *SpringState) Target() float32 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target
}

// Set immediately snaps the spring to v with zero velocity and wakes motion.
func (s *SpringState) Set(v float32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.current = v
	s.target = v
	surf := s.surf
	trk := s.track
	s.mu.Unlock()
	if surf != nil && trk != (motion.TrackID{}) {
		if mot := surf.Motion(); mot != nil {
			l1 := surf.LockL1()
			mot.SetSpringValue(trk, v)
			surf.UnlockL1(l1)
			surf.MarkDirty(input.DirtyMotion)
		}
	}
}

// AnimateTo updates the spring target (and optional spec/InitialVelocity) without
// triggering a Go tree rebuild.
func (s *SpringState) AnimateTo(target float32, opts ...SpringSpec) {
	if s == nil {
		return
	}
	s.mu.Lock()
	spec := s.spec
	if len(opts) > 0 {
		spec = opts[0]
		s.spec = spec
	}
	s.target = target
	surf := s.surf
	trk := s.track
	if surf == nil || trk == (motion.TrackID{}) {
		s.mu.Unlock()
		return
	}
	mot := surf.Motion()
	s.mu.Unlock()
	if mot == nil {
		return
	}
	l1 := surf.LockL1()
	if val, ok := mot.Value(trk); ok {
		s.mu.Lock()
		s.current = val
		s.mu.Unlock()
	}
	if spec.InitialVelocity != 0 {
		mot.SetSpringVelocity(trk, float32(spec.InitialVelocity))
	}
	mot.SetSpringTarget(trk, target, &spec, nil)
	surf.UnlockL1(l1)
	surf.MarkDirty(input.DirtyMotion)
}

// Float binds s to the current build context and returns a reactive Float handle
// that drives styles, transforms, or opacity at L1 rates with zero Go rebuilds.
func (s *SpringState) Float(c *Ctx) Float {
	if s == nil {
		return Float{}
	}
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: s.Value()}
	}
	s.attachSurface(c.v.surf)
	s.mu.Lock()
	trk := s.track
	cur := s.current
	s.mu.Unlock()
	if mot := c.v.surf.Motion(); mot != nil && trk != (motion.TrackID{}) {
		if v, ok := mot.Value(trk); ok {
			cur = v
		}
	}
	if trk == (motion.TrackID{}) {
		return Float{val: cur}
	}
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprTrack,
		track: trk,
		val:   cur,
	})
	return Float{val: cur, handle: id}
}

// AnimateFloat smoothly drives a reactive Go-side float32 across target changes using a
// persistent spring slot in the current scope, automatically scheduling layout/paint updates
// until settled (zero active frames and zero rebuilds at rest). Set spec.Instant = true to snap.
func AnimateFloat(c *Ctx, target float32, spec SpringSpec) float32 {
	if c == nil || c.v == nil || c.v.surf == nil {
		return target
	}
	return c.acquireScopeSpring(target, target, spec.Instant, spec)
}

// AnimateFloatFrom creates a scope-bound spring seeded at initial when first mounted
// and animates smoothly to target.
func AnimateFloatFrom(c *Ctx, initial, target float32, spec SpringSpec) float32 {
	if c == nil || c.v == nil || c.v.surf == nil {
		return target
	}
	return c.acquireScopeSpring(initial, target, spec.Instant, spec)
}

// Transition creates or smoothly retargets a master-clock motion.Transition track seeded at initial target.
func Transition(c *Ctx, target float32, spec TransitionSpec) Float {
	return TransitionFrom(c, target, target, spec)
}

// TransitionFrom creates or smoothly retargets a master-clock motion.Transition track starting at initial and animating toward target.
func TransitionFrom(c *Ctx, initial, target float32, spec TransitionSpec) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: target}
	}
	slot := c.acquireTransition(initial, target, spec)
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprTrack,
		track: slot.track,
		val:   slot.curVal,
	})
	return Float{val: slot.curVal, handle: id}
}

// Tween creates or updates a declarative L1 motion.Tween track bound into Float
// expressions. When active is false (or ReduceMotion is enabled), the track stops at
// its resting value with zero background wakeups. Changing resetKey restarts the tween.
func Tween(c *Ctx, active bool, from, to float32, spec motion.TweenSpec, resetKey uint64) Float {
	if c == nil || c.v == nil || c.v.surf == nil {
		return Float{val: from}
	}
	slot := c.acquireTween(active, from, to, spec, resetKey)
	id := c.allocFloatExpr(floatExpr{
		kind:  floatExprTrack,
		track: slot.track,
		val:   slot.curVal,
	})
	return Float{val: slot.curVal, handle: id}
}

// PulseOpts configures a declarative looping cosine pulse track for ambient UI
// animations such as breathing carets, status pulse dots, and shimmers.
type PulseOpts struct {
	From     float32        // resting start value (defaults to 1 when both From and To are 0)
	To       float32        // peak/trough target value (defaults to 0)
	Period   time.Duration  // full cosine cycle period (defaults to 1200ms)
	Delay    time.Duration  // optional hold duration at From before pulsing begins
	Cadence  motion.Cadence // defaults to motion.CadenceAmbient (30 Hz) when MaxFPS == 0
	MaxFPS   float32        // > 0 overrides Cadence target FPS
	Active   bool           // false rests at From with zero wakeups
	ResetKey uint64         // change to restart Delay and phase cleanly
}

// Pulse returns a declarative L1 cosine-oscillating Float suitable for BindOpacity,
// BindScale, BindTranslate, or BindRotate.
func Pulse(c *Ctx, opts PulseOpts) Float {
	from, to := opts.From, opts.To
	if from == 0 && to == 0 {
		from = 1
	}
	period := opts.Period
	if period <= 0 {
		period = 1200 * time.Millisecond
	}
	cadence := opts.Cadence
	if cadence == 0 && opts.MaxFPS == 0 {
		cadence = motion.CadenceAmbient
	}
	return Tween(c, opts.Active, from, to, motion.TweenSpec{
		Duration:  period,
		Delay:     opts.Delay,
		Repeat:    -1,
		Cadence:   cadence,
		MaxFPS:    opts.MaxFPS,
		CurveKind: motion.CurveCosine,
	}, opts.ResetKey)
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
		l1 := c.v.surf.LockL1()
		mot.SetObserverOnSettle(trk, fn)
		c.v.surf.UnlockL1(l1)
	}
}

func (c *Ctx) resolveTrackID(f Float) (motion.TrackID, bool) {
	return c.resolveTrackIDHandle(f.handle, 0)
}

func (c *Ctx) resolveTrackIDHandle(handle uint32, depth int) (motion.TrackID, bool) {
	if c == nil || handle == 0 || depth > 16 {
		return motion.TrackID{}, false
	}
	fe, ok := c.floatExprAt(handle)
	if !ok {
		return motion.TrackID{}, false
	}
	switch fe.kind {
	case floatExprTrack:
		return fe.track, fe.track.IsValid()
	case floatExprLerp:
		return fe.tTrk, fe.tKind == floatExprTrack && fe.tTrk.IsValid()
	case floatExprOp:
		if trk, ok := c.resolveTrackIDHandle(fe.argA, depth+1); ok {
			return trk, true
		}
		if trk, ok := c.resolveTrackIDHandle(fe.argB, depth+1); ok {
			return trk, true
		}
		if trk, ok := c.resolveTrackIDHandle(fe.argC, depth+1); ok {
			return trk, true
		}
		return motion.TrackID{}, false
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
	case floatExprScrollX, floatExprScrollProgressX, floatExprScrollY, floatExprScrollProgressY, floatExprLook, floatExprOp:
		id := c.allocFloatExpr(floatExpr{
			kind: floatExprOp,
			op:   binding.ExprLerp,
			argC: t.handle,
			c0:   a,
			c1:   b,
			val:  cur,
		})
		return Float{val: cur, handle: id}
	default:
		return Float{val: cur}
	}
}

// Remap linearly maps f from [inMin..inMax] to [outMin..outMax], constant-folding
// when f is constant or building an L1 rt/binding.ExprRemap node when reactive.
func (f Float) Remap(c *Ctx, inMin, inMax, outMin, outMax float32) Float {
	cur := outMin
	if span := inMax - inMin; span != 0 {
		cur = outMin + (outMax-outMin)*((f.val-inMin)/span)
	}
	if f.handle == 0 || c == nil {
		return Float{val: cur}
	}
	id := c.allocFloatExpr(floatExpr{
		kind: floatExprOp,
		op:   binding.ExprRemap,
		argA: f.handle,
		c0:   inMin,
		c1:   inMax,
		c2:   outMin,
		c3:   outMax,
		val:  cur,
	})
	return Float{val: cur, handle: id}
}

// Clamp constrains f to [lo..hi] (swapping bounds if lo > hi), constant-folding
// when f is constant or building an L1 rt/binding.ExprClamp node when reactive.
func (f Float) Clamp(c *Ctx, lo, hi float32) Float {
	if lo > hi {
		lo, hi = hi, lo
	}
	cur := f.val
	if !(cur >= lo) {
		cur = lo
	} else if cur > hi {
		cur = hi
	}
	if f.handle == 0 || c == nil {
		return Float{val: cur}
	}
	id := c.allocFloatExpr(floatExpr{
		kind: floatExprOp,
		op:   binding.ExprClamp,
		argA: f.handle,
		c0:   lo,
		c1:   hi,
		val:  cur,
	})
	return Float{val: cur, handle: id}
}

// Mul multiplies f by k, constant-folding when f is constant or building an
// L1 rt/binding.ExprMul node when reactive.
func (f Float) Mul(c *Ctx, k float32) Float {
	cur := f.val * k
	if f.handle == 0 || c == nil {
		return Float{val: cur}
	}
	id := c.allocFloatExpr(floatExpr{
		kind: floatExprOp,
		op:   binding.ExprMul,
		argA: f.handle,
		c0:   k,
		val:  cur,
	})
	return Float{val: cur, handle: id}
}

// Add offsets f by d, constant-folding when f is constant or building an
// L1 rt/binding.ExprAdd node when reactive.
func (f Float) Add(c *Ctx, d float32) Float {
	cur := f.val + d
	if f.handle == 0 || c == nil {
		return Float{val: cur}
	}
	id := c.allocFloatExpr(floatExpr{
		kind: floatExprOp,
		op:   binding.ExprAdd,
		argA: f.handle,
		c0:   d,
		val:  cur,
	})
	return Float{val: cur, handle: id}
}
