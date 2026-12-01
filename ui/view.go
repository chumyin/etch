package ui

import (
	"sync"
	"time"
	"unsafe"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
)

// ViewOptions configures an L2 retained ui.View.
type ViewOptions struct {
	SurfaceCallbacks func(dirty geom.DirtyScope)
	ReducedMotion    *bool
}

// View hosts one retained UI tree (arena, scopes, State subscriptions, Context stacks)
// attached to an L1 rt/engine.Surface without importing internal/* packages.
type View struct {
	rt         *engine.Runtime
	surf       *engine.Surface
	rootFn     func(*Ctx)
	opts       ViewOptions
	ctx        Ctx
	rootNode   NodeID
	builtOnce  bool
	detached   bool
	auditAfter func()

	nodes       []hotNode
	freeNodes   []NodeID
	liveNodes   int
	scopes      []scopeSlot
	freeScopes  []ScopeID
	liveScopes  int
	coldLayouts []coldLayout
	freeLayouts []uint32
	coldPaints  []coldPaint
	freePaints  []uint32
	coldLayers  []coldLayer
	freeLayers  []uint32
	coldTexts   []coldText
	freeTexts   []uint32

	tokenMap      map[*State[Color]]uint32
	sharedTokens  []sharedTokenSlot
	freeTokens    []uint32
	scalarMap     map[*State[float32]]uint32
	sharedScalars []sharedScalarSlot
	freeScalars   []uint32

	primBuf []scene.Primitive

	// Goroutine-safe coalesced pending queues drained on the main thread in OnBuild / OnCommit.
	pendingMu        sync.Mutex
	pendingScopes    []ScopeID
	pendingScopeSet  map[ScopeID]struct{}
	scopeDrainBuf    []ScopeID
	pendingTokIDs    []uint32
	pendingTokQueued []bool
	pendingTokVals   [][4]float32
	tokDrainBuf      []uint32
	pendingScIDs     []uint32
	pendingScQueued  []bool
	pendingScVals    []float32
	scDrainBuf       []uint32
	pendingTxtNodes  []NodeID
	txtDrainBuf      []NodeID
}

// Ctx is passed synchronously during UI scope execution. Main thread only.
type Ctx struct {
	v            *View
	curScope     ScopeID
	curParent    NodeID
	forceRebuild bool
	buildFrames  []buildFrame
	ctxStack     []contextEntry
	colorScratch []colorExpr
	floatScratch []floatExpr
}

// NewView constructs a View bound to rt and root builder function. Callers can pass
// v.Surface() or v.Content() directly into etch.WindowOptions.Content.
func NewView(rt *engine.Runtime, root func(*Ctx), opts ViewOptions) *View {
	v := newViewCore(rt, root, opts)
	v.surf = engine.NewSurface(engine.SurfaceOptions{
		Runtime:   rt,
		Callbacks: v.surfaceCallbacks(),
	})
	v.ctx.v = v
	return v
}

func newViewCore(rt *engine.Runtime, root func(*Ctx), opts ViewOptions) *View {
	v := &View{
		rt:              rt,
		rootFn:          root,
		opts:            opts,
		nodes:           make([]hotNode, 1, 64),
		scopes:          make([]scopeSlot, 2, 16),
		coldLayouts:     make([]coldLayout, 1, 16),
		coldPaints:      make([]coldPaint, 1, 16),
		coldLayers:      make([]coldLayer, 1, 16),
		coldTexts:       make([]coldText, 1, 16),
		tokenMap:        make(map[*State[Color]]uint32, 8),
		sharedTokens:    make([]sharedTokenSlot, 1, 8),
		scalarMap:       make(map[*State[float32]]uint32, 8),
		sharedScalars:   make([]sharedScalarSlot, 1, 8),
		primBuf:         make([]scene.Primitive, 0, 64),
		pendingScopeSet: make(map[ScopeID]struct{}, 8),
	}
	v.pendingTokQueued = make([]bool, 1, 8)
	v.pendingTokVals = make([][4]float32, 1, 8)
	v.pendingScQueued = make([]bool, 1, 8)
	v.pendingScVals = make([]float32, 1, 8)
	v.ctx.v = v
	return v
}

func (v *View) surfaceCallbacks() engine.Callbacks {
	return engine.Callbacks{
		OnBuild:  v.onBuild,
		OnLayout: v.onLayout,
		OnCommit: v.onCommit,
		OnDetach: v.onSurfaceDetach,
	}
}

// Surface returns the underlying rt/engine.Surface owned by v.
func (v *View) Surface() *engine.Surface { return v.surf }

// Content returns v as an etch.Content for etch.NewWindow / etch.NewFlyout.
func (v *View) Content() etch.Content { return v.surf }

// Detach unmounts the retained UI tree deterministically and detaches the surface.
func (v *View) Detach() {
	if v == nil || v.detached {
		return
	}
	if v.surf != nil {
		v.surf.Detach()
	} else {
		v.onSurfaceDetach(nil)
	}
}

func (v *View) onSurfaceDetach(_ *engine.Surface) {
	if v == nil || v.detached {
		return
	}
	v.detached = true
	if v.rootNode != 0 {
		v.freeSubtree(v.rootNode)
		v.rootNode = 0
	}
	if len(v.scopes) > 1 && v.scopes[1].alive {
		v.freeScope(1)
	}
}

// Env returns the latest environment snapshot from the bound surface.
func (c *Ctx) Env() geom.Env {
	if c == nil || c.v == nil || c.v.surf == nil {
		return geom.Env{}
	}
	return c.v.surf.Env()
}

// Viewport returns the logical DIP viewport rect.
func (c *Ctx) Viewport() geom.RectF {
	if c == nil || c.v == nil || c.v.surf == nil {
		return geom.RectF{}
	}
	return c.v.surf.DIPViewport()
}

// Scale returns the active DPI scale factor.
func (c *Ctx) Scale() float32 {
	if c == nil || c.v == nil || c.v.surf == nil {
		return 1
	}
	return c.v.surf.Scale()
}

// Runtime returns the parent engine.Runtime.
func (c *Ctx) Runtime() *engine.Runtime {
	if c == nil || c.v == nil {
		return nil
	}
	return c.v.rt
}

// Surface returns the backing engine.Surface.
func (c *Ctx) Surface() *engine.Surface {
	if c == nil || c.v == nil {
		return nil
	}
	return c.v.surf
}

// Key derives a stable NodeKey scoped under the active ScopeID.
func (c *Ctx) Key(k any) NodeKey {
	var sc ScopeID = 1
	if c != nil {
		sc = c.curScope
	}
	return deriveNodeKey(sc, k, 0)
}

func (c *Ctx) allocColorExpr(expr colorExpr) uint32 {
	c.colorScratch = append(c.colorScratch, expr)
	return uint32(len(c.colorScratch))
}

func (c *Ctx) colorExprAt(handle uint32) (colorExpr, bool) {
	if handle == 0 || int(handle) > len(c.colorScratch) {
		return colorExpr{}, false
	}
	return c.colorScratch[handle-1], true
}

func (c *Ctx) allocFloatExpr(expr floatExpr) uint32 {
	c.floatScratch = append(c.floatScratch, expr)
	return uint32(len(c.floatScratch))
}

func (c *Ctx) floatExprAt(handle uint32) (floatExpr, bool) {
	if handle == 0 || int(handle) > len(c.floatScratch) {
		return floatExpr{}, false
	}
	return c.floatScratch[handle-1], true
}

func (c *Ctx) pushContext(keyID uint32, val any) {
	c.ctxStack = append(c.ctxStack, contextEntry{keyID: keyID, val: val})
}

func (c *Ctx) popContext() {
	if len(c.ctxStack) > 0 {
		c.ctxStack = c.ctxStack[:len(c.ctxStack)-1]
	}
}

func (c *Ctx) lookupContext(keyID uint32) (any, bool) {
	for i := len(c.ctxStack) - 1; i >= 0; i-- {
		if c.ctxStack[i].keyID == keyID {
			return c.ctxStack[i].val, true
		}
	}
	return nil, false
}

func (c *Ctx) acquireSpring(key any, initial, target float32, spec motion.SpringSpec) *motionSlot {
	nk := c.Key(key)
	ss := &c.v.scopes[c.curScope]
	mot := c.v.surf.Motion()
	for i := range ss.motions {
		ms := &ss.motions[i]
		if !ms.isTw && ms.key == nk {
			ms.used = true
			if val, ok := mot.Value(ms.track); ok {
				ms.curVal = val
			}
			if !almostEqual32(ms.target, target) {
				ms.target = target
				mot.SetSpringTarget(ms.track, target, &spec, nil)
			}
			return ms
		}
	}
	trk := mot.AddSpring(spec, initial, target, nil)
	cur := initial
	if val, ok := mot.Value(trk); ok {
		cur = val
	}
	ss.motions = append(ss.motions, motionSlot{
		key:    nk,
		isTw:   false,
		track:  trk,
		target: target,
		curVal: cur,
		used:   true,
	})
	return &ss.motions[len(ss.motions)-1]
}

func (c *Ctx) acquireTween(key any, from, to float32, spec motion.TweenSpec) *motionSlot {
	nk := c.Key(key)
	ss := &c.v.scopes[c.curScope]
	mot := c.v.surf.Motion()
	for i := range ss.motions {
		ms := &ss.motions[i]
		if ms.isTw && ms.key == nk {
			ms.used = true
			if val, ok := mot.Value(ms.track); ok {
				ms.curVal = val
			}
			if !almostEqual32(ms.target, to) {
				ms.target = to
				mot.RetargetTween(ms.track, spec, to, nil)
			}
			return ms
		}
	}
	trk := mot.AddTween(spec, from, to, nil)
	cur := from
	if val, ok := mot.Value(trk); ok {
		cur = val
	}
	ss.motions = append(ss.motions, motionSlot{
		key:    nk,
		isTw:   true,
		track:  trk,
		target: to,
		curVal: cur,
		used:   true,
	})
	return &ss.motions[len(ss.motions)-1]
}

func (v *View) onBuild(s *engine.Surface, dirty geom.DirtyScope) {
	if v == nil || v.detached || v.rootFn == nil {
		return
	}
	v.ctx.colorScratch = v.ctx.colorScratch[:0]
	v.ctx.floatScratch = v.ctx.floatScratch[:0]

	// Drain pending dirty scopes queued by State[T].Set/Update/Touch.
	v.pendingMu.Lock()
	if len(v.pendingScopes) > 0 {
		v.scopeDrainBuf = append(v.scopeDrainBuf[:0], v.pendingScopes...)
		v.pendingScopes = v.pendingScopes[:0]
		clear(v.pendingScopeSet)
		for _, scID := range v.scopeDrainBuf {
			if int(scID) < len(v.scopes) && v.scopes[scID].alive {
				v.scopes[scID].dirty = true
			}
		}
	}
	v.pendingMu.Unlock()

	if !v.builtOnce || v.rootNode == 0 || !v.nodes[v.rootNode].alive {
		if v.rootNode == 0 {
			v.rootNode = v.allocNode(1, deriveNodeKey(1, "root", 1), nodeScope)
		}
		v.scopes[1] = scopeSlot{
			alive: true,
			dirty: true,
			node:  v.rootNode,
			fn:    v.rootFn,
			key:   v.nodes[v.rootNode].key,
		}
		v.liveScopes = max(v.liveScopes, 1)
		v.nodes[v.rootNode].ownedScope = 1
		v.runScopeBuild(&v.ctx, 1, false)
		v.builtOnce = true
		return
	}

	// If root scope itself was dirtied (e.g. root-level State.Get), run root build (skipping clean child Scopes).
	if v.scopes[1].dirty {
		v.runScopeBuild(&v.ctx, 1, false)
		return
	}

	// Incremental build of ONLY dirty child scopes in ascending ScopeID order.
	for scID := ScopeID(2); int(scID) < len(v.scopes); scID++ {
		ss := &v.scopes[scID]
		if !ss.alive || !ss.dirty || ss.fn == nil || ss.node == 0 {
			continue
		}
		// Push ancestor context snapshot for this scope so Read[T] observes parent values.
		baseDepth := len(v.ctx.ctxStack)
		v.ctx.ctxStack = append(v.ctx.ctxStack, ss.inheritedCtx...)
		v.runScopeBuild(&v.ctx, scID, false)
		v.ctx.ctxStack = v.ctx.ctxStack[:baseDepth]
	}
}

func (v *View) runScopeBuild(c *Ctx, scID ScopeID, force bool) {
	ss := &v.scopes[scID]
	ss.dirty = false
	for i := range ss.uses {
		ss.uses[i].used = false
	}
	for i := range ss.motions {
		ss.motions[i].used = false
	}

	prevScope := c.curScope
	prevForce := c.forceRebuild
	c.curScope = scID
	c.forceRebuild = force

	v.pushParent(c, ss.node)
	ss.fn(c)
	v.popParent(c)

	c.curScope = prevScope
	c.forceRebuild = prevForce

	// Deterministically dispose unused Use[T] slots in this scope.
	outUses := ss.uses[:0]
	for i := range ss.uses {
		if ss.uses[i].used {
			outUses = append(outUses, ss.uses[i])
		} else if ss.uses[i].dispose != nil {
			ss.uses[i].dispose()
		}
	}
	ss.uses = outUses

	// Release unused motion tracks pinned to this scope.
	mot := v.surf.Motion()
	outMots := ss.motions[:0]
	for i := range ss.motions {
		if ss.motions[i].used {
			outMots = append(outMots, ss.motions[i])
		} else if mot != nil && ss.motions[i].track.IsValid() {
			mot.Release(ss.motions[i].track)
		}
	}
	ss.motions = outMots

	v.nodes[ss.node].dirty |= nodeDirtyLayout | nodeDirtyCommit
	if v.rootNode != 0 {
		v.nodes[v.rootNode].dirty |= nodeDirtyCommit
	}
	v.surf.NoteScopeRebuilt(uint32(scID), probe.ReasonDirtyScope)
}

func (v *View) onLayout(s *engine.Surface, dirty geom.DirtyScope) {
	if v == nil || v.detached {
		return
	}
	v.layoutAll()
}

func (v *View) enqueueDirtyScope(scope ScopeID) {
	if v == nil || v.detached || v.surf == nil || scope == 0 {
		return
	}
	v.pendingMu.Lock()
	if _, ok := v.pendingScopeSet[scope]; !ok {
		v.pendingScopeSet[scope] = struct{}{}
		v.pendingScopes = append(v.pendingScopes, scope)
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(geom.DirtyTree)
}

func (v *View) registerScopeUnsub(scope ScopeID, fn func(*View, ScopeID)) {
	if int(scope) < len(v.scopes) && v.scopes[scope].alive {
		v.scopes[scope].unsubs = append(v.scopes[scope].unsubs, fn)
	}
}

func (v *View) acquireStateColorToken(st *State[Color]) binding.TokenID {
	if st == nil || v.surf == nil || v.surf.Bindings() == nil {
		return 0
	}
	if idx, ok := v.tokenMap[st]; ok && int(idx) < len(v.sharedTokens) && v.sharedTokens[idx].alive {
		v.sharedTokens[idx].refs++
		return v.sharedTokens[idx].token
	}
	var idx uint32
	if n := len(v.freeTokens); n > 0 {
		idx = v.freeTokens[n-1]
		v.freeTokens = v.freeTokens[:n-1]
	} else {
		idx = uint32(len(v.sharedTokens))
		v.sharedTokens = append(v.sharedTokens, sharedTokenSlot{})
		v.pendingMu.Lock()
		v.pendingTokQueued = append(v.pendingTokQueued, false)
		v.pendingTokVals = append(v.pendingTokVals, [4]float32{})
		v.pendingMu.Unlock()
	}
	tok := v.surf.Bindings().AddColorToken(st.Peek().Premul())
	slot := &v.sharedTokens[idx]
	slot.alive = true
	slot.refs = 1
	slot.state = st
	slot.token = tok
	slot.unsub = st.attachLeaf(v, idx, notifyColorLeaf)
	v.tokenMap[st] = idx
	return tok
}

func (v *View) releaseStateColorToken(st *State[Color]) {
	if st == nil {
		return
	}
	idx, ok := v.tokenMap[st]
	if !ok || int(idx) >= len(v.sharedTokens) || !v.sharedTokens[idx].alive {
		return
	}
	slot := &v.sharedTokens[idx]
	slot.refs--
	if slot.refs > 0 {
		return
	}
	if slot.unsub != nil {
		slot.unsub()
	}
	if v.surf != nil && v.surf.Bindings() != nil && slot.token != 0 {
		v.surf.Bindings().FreeToken(slot.token)
	}
	delete(v.tokenMap, st)
	*slot = sharedTokenSlot{}
	v.freeTokens = append(v.freeTokens, idx)
}

func (v *View) acquireStateScalar(st *State[float32]) binding.ScalarID {
	if st == nil || v.surf == nil || v.surf.Bindings() == nil {
		return 0
	}
	if idx, ok := v.scalarMap[st]; ok && int(idx) < len(v.sharedScalars) && v.sharedScalars[idx].alive {
		v.sharedScalars[idx].refs++
		return v.sharedScalars[idx].scalar
	}
	var idx uint32
	if n := len(v.freeScalars); n > 0 {
		idx = v.freeScalars[n-1]
		v.freeScalars = v.freeScalars[:n-1]
	} else {
		idx = uint32(len(v.sharedScalars))
		v.sharedScalars = append(v.sharedScalars, sharedScalarSlot{})
		v.pendingMu.Lock()
		v.pendingScQueued = append(v.pendingScQueued, false)
		v.pendingScVals = append(v.pendingScVals, 0)
		v.pendingMu.Unlock()
	}
	scID := v.surf.Bindings().AddScalar(st.Peek())
	slot := &v.sharedScalars[idx]
	slot.alive = true
	slot.refs = 1
	slot.state = st
	slot.scalar = scID
	slot.unsub = st.attachLeaf(v, idx, notifyScalarLeaf)
	v.scalarMap[st] = idx
	return scID
}

func (v *View) releaseStateScalar(st *State[float32]) {
	if st == nil {
		return
	}
	idx, ok := v.scalarMap[st]
	if !ok || int(idx) >= len(v.sharedScalars) || !v.sharedScalars[idx].alive {
		return
	}
	slot := &v.sharedScalars[idx]
	slot.refs--
	if slot.refs > 0 {
		return
	}
	if slot.unsub != nil {
		slot.unsub()
	}
	if v.surf != nil && v.surf.Bindings() != nil && slot.scalar != 0 {
		v.surf.Bindings().FreeScalar(nil, slot.scalar)
	}
	delete(v.scalarMap, st)
	*slot = sharedScalarSlot{}
	v.freeScalars = append(v.freeScalars, idx)
}

func (v *View) enqueueColorToken(tokSlot uint32, premul [4]float32) {
	if v == nil || v.detached || v.surf == nil {
		return
	}
	v.pendingMu.Lock()
	if int(tokSlot) < len(v.pendingTokQueued) {
		v.pendingTokVals[tokSlot] = premul
		if !v.pendingTokQueued[tokSlot] {
			v.pendingTokQueued[tokSlot] = true
			v.pendingTokIDs = append(v.pendingTokIDs, tokSlot)
		}
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(geom.DirtyParam)
}

func (v *View) enqueueScalar(scSlot uint32, val float32) {
	if v == nil || v.detached || v.surf == nil {
		return
	}
	v.pendingMu.Lock()
	if int(scSlot) < len(v.pendingScQueued) {
		v.pendingScVals[scSlot] = val
		if !v.pendingScQueued[scSlot] {
			v.pendingScQueued[scSlot] = true
			v.pendingScIDs = append(v.pendingScIDs, scSlot)
		}
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(geom.DirtyParam | geom.DirtyMotion)
}

func (v *View) enqueueText(id NodeID, _ string) {
	if v == nil || v.detached || v.surf == nil || id == 0 {
		return
	}
	v.pendingMu.Lock()
	if int(id) < len(v.nodes) && v.nodes[id].coldText != 0 {
		ct := &v.coldTexts[v.nodes[id].coldText]
		if !ct.queued {
			ct.queued = true
			v.pendingTxtNodes = append(v.pendingTxtNodes, id)
		}
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(geom.DirtyPaint)
}

// TestViewOptions configures an isolated virtual-clock L2 test/benchmark harness.
type TestViewOptions struct {
	Width         int
	Height        int
	Scale         float64
	RefreshHz     float64
	Backend       string
	Runtime       *engine.Runtime
	ReducedMotion *bool
}

// TestView pairs a ui.View with a deterministic virtual-clock rt/engine.Harness.
type TestView struct {
	View    *View
	Harness *engine.Harness
	backend string
	opts    TestViewOptions
}

// NewTestView constructs an isolated virtual-clock L2 TestView.
func NewTestView(root func(*Ctx), opts TestViewOptions) (*TestView, error) {
	v := newViewCore(opts.Runtime, root, ViewOptions{
		ReducedMotion: opts.ReducedMotion,
	})
	h, err := engine.NewHarness(engine.HarnessOptions{
		Width:     opts.Width,
		Height:    opts.Height,
		Scale:     opts.Scale,
		RefreshHz: opts.RefreshHz,
		Backend:   opts.Backend,
		Runtime:   opts.Runtime,
		Callbacks: v.surfaceCallbacks(),
	})
	if err != nil {
		return nil, err
	}
	v.rt = h.Runtime
	v.surf = h.Surface
	v.surf.MarkDirty(geom.DirtyTree)
	return &TestView{
		View:    v,
		Harness: h,
		backend: opts.Backend,
		opts:    opts,
	}, nil
}

func (tv *TestView) StepFrame(dt time.Duration) bool { return tv.Harness.StepFrame(dt) }
func (tv *TestView) Advance(dt time.Duration) time.Duration {
	return tv.Harness.Advance(dt)
}
func (tv *TestView) Resize(w, h int, scale float64) { tv.Harness.Resize(w, h, scale) }
func (tv *TestView) SendEvent(ev geom.SurfaceEvent) geom.EventOutcome {
	return tv.Harness.SendEvent(ev)
}
func (tv *TestView) Readback() (w, h int, rgba []byte) { return tv.Harness.Readback() }

func (tv *TestView) Close() {
	if tv == nil {
		return
	}
	if tv.View != nil {
		tv.View.Detach()
	}
	if tv.Harness != nil {
		tv.Harness.Close()
	}
}

// AuditParity renders a fresh full rebuild from scratch at current state and compares
// pixel output against tv's incremental state.
func (tv *TestView) AuditParity(maxDelta int) error {
	w, hPx, got := tv.Readback()
	if w <= 0 || hPx <= 0 || len(got) == 0 {
		return tv.View.AuditParity(maxDelta)
	}
	sc := float64(tv.View.surf.Scale())
	if sc <= 0 {
		sc = 1
	}
	dipW := max(int(float64(w)/sc+0.5), 1)
	dipH := max(int(float64(hPx)/sc+0.5), 1)
	fresh, err := NewTestView(tv.View.rootFn, TestViewOptions{
		Width:         dipW,
		Height:        dipH,
		Scale:         sc,
		RefreshHz:     tv.opts.RefreshHz,
		Backend:       tv.backend,
		ReducedMotion: tv.View.opts.ReducedMotion,
	})
	if err != nil {
		return err
	}
	defer fresh.Close()
	fresh.View.surf.SetEnv(tv.View.surf.Env(), geom.EnvAll)
	fresh.StepFrame(0)
	_, _, want := fresh.Readback()
	return engine.ComparePixels("ui-incremental-vs-full", got, want, w, hPx, maxDelta)
}

// AuditParity builds a fresh offscreen View from scratch with the same root, viewport,
// scale, and backend, and verifies pixel parity against v's incremental frame.
func (v *View) AuditParity(maxDelta int) error {
	if v == nil || v.surf == nil {
		return nil
	}
	w, hPx, got := v.surf.Capture()
	sc := float64(v.surf.Scale())
	if sc <= 0 {
		sc = 1
	}
	dipW := float64(max(w, 1)) / sc
	dipH := float64(max(hPx, 1)) / sc
	bk := ""
	if v.rt != nil {
		bk = v.rt.Backend
	}
	freshRT := engine.NewRuntime(engine.RuntimeOptions{Backend: bk})
	defer freshRT.Close()
	freshView := NewView(freshRT, v.rootFn, v.opts)
	defer freshView.Detach()
	freshView.surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  dipW,
		InitialHeight: dipH,
		InitialScale:  float32(sc),
		InitialEnv:    v.surf.Env(),
	})
	freshView.surf.MarkDirty(geom.DirtyTree)
	freshView.surf.StepFrame(geom.SurfaceEvent{Timestamp: 16 * time.Millisecond})
	_, _, want := freshView.surf.Capture()
	return engine.ComparePixels("ui-incremental-vs-full", got, want, w, hPx, maxDelta)
}

var _ = unsafe.Sizeof(Color{})
