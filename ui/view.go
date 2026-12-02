package ui

import (
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/transfer"
)

// ViewOptions configures an L2 retained ui.View.
type ViewOptions struct {
	ReducedMotion *bool
}

// View hosts one retained UI tree (arena, scopes, State subscriptions, Context stacks)
// attached to an L1 rt/engine.Surface without importing internal/* packages.
type View struct {
	rt        *engine.Runtime
	surf      *engine.Surface
	rootFn    func(*Ctx)
	opts      ViewOptions
	ctx       Ctx
	rootNode  NodeID
	builtOnce bool
	detached  atomic.Bool

	nodes       []hotNode
	freeNodes   []NodeID
	liveNodes   int
	scopes      []scopeSlot
	freeScopes  []ScopeID
	liveScopes  int
	coldLayouts      []coldLayout
	freeLayouts      []uint32
	coldLayoutExtras []coldLayoutExtra
	freeLayoutExtras []uint32
	coldGrids        []coldGrid
	freeGrids        []uint32
	gridTracks       []Track
	liveGrids        int
	coldAnchors      []coldAnchor
	freeAnchors      []uint32
	liveAnchors      int
	coldScrolls      []coldScroll
	freeScrolls      []uint32
	pendingScrolls   []pendingScrollIntoReq
	coldStickies     []coldSticky
	freeStickies     []uint32
	nodeHooks             []nodeHook
	freeHooks             []uint32
	drawNodes             []nodeDraw
	freeDraws             []uint32
	liveDraws             int
	rtAnchors             []nodeSurfaceAnchor
	freeRtAnchors         []uint32
	liveRtAnchors         int
	drawScratch           *viewDrawScratch
	lastDrawRepackEpoch   uint64
	interacts             []nodeInteract
	freeInteracts         []uint32
	accessNodes           []nodeAccess
	freeAccesses          []uint32
	dragSources           []DragSource
	freeDragSources       []uint32
	dropTargets           []DropTarget
	freeDropTargets       []uint32
	portalConfigs         []PortalOpts
	freePortalConfigs     []uint32
	textInputs            []TextInputOpts
	freeTextInputs        []uint32
	accessSync            *engine.AccessSync
	accessLiveGen         map[uint64]uint32
	accessWalkGen         uint32
	accessControlsBuf     []uint64
	accessDescribedBuf    []uint64
	accessErrMsgBuf       []uint64
	accessOrderBuf        [][]uint64
	onLayoutNodes         []NodeID
	layoutHoverCount      int
	layoutHoverNodes      []NodeID
	shortcutCaptureNodes  []NodeID
	dropTargetNodes       []NodeID
	hitOwner              uint32
	hitRegionOrder        uint32
	hitOrderDirty         bool
	hitOrderFullDFS       bool
	hitSubtreeBits        []uint64
	capturedNode          NodeID
	eventPathBuf          []NodeID
	eventScratch          []InputEvent
	eventDepth            int
	hoverChain            []NodeID
	nextHoverBuf          []NodeID
	prevHoverScratch      []NodeID
	layoutHoverChain      []NodeID
	layoutHitScratch      []hit.Region
	lastPointerX          float32
	lastPointerY          float32
	hasPointerPos         bool
	lastScrollTS          time.Duration
	suppressNextTextInput bool
	imeActive             bool
	imeNode               NodeID
	imeLastPurpose        geom.TextInputPurpose
	imeLastCaret          geom.RectF
	imeLastText           string
	imeLastStart          int
	imeLastEnd            int
	imeLastNoIM           bool
	imeLastClientGen      uint32
	imeLastCaretInWin     bool
	imeClientGen          uint32
	imeComp               geom.InputComposition
	imeAdapter            viewTextInputClient
	focusedNode           NodeID
	focusVisible          bool
	focusOrderScratch     []focusCandidate
	trapStack             []focusTrapEntry
	portalStack           []portalEntry
	portalSeq             uint32
	exitingPresenceCount  int
	pendingFocus          pendingFocusReq
	pendingDrag           pendingDragReq
	activeDrag            activeDragSession
	dragSeq               uint64
	dragEventScratch      DragEvent
	osDropTarget          NodeID
	dropFormatsDirty      bool
	dropFormatsScratch    []transfer.Format
	lastDropFormats       []transfer.Format
	keyToNode             map[NodeKey]NodeID
	coldPaints       []coldPaint
	freePaints       []uint32
	coldBorders      []coldBorder
	freeBorders      []uint32
	coldShadows      []coldShadow
	freeShadows      []uint32
	coldBlurs        []coldBlur
	freeBlurs        []uint32
	coldLayers       []coldLayer
	freeLayers       []uint32
	coldLayerLinks   []coldLayerLinks
	freeLayerLinks   []uint32
	coldTransforms3D []coldTransform3D
	freeTransforms3D []uint32
	coldTexts        []coldText
	freeTexts        []uint32
	windowedTexts    []uint32
	colorBinds       []colorBindingRes
	freeColorBinds   []uint32

	chunkMemos map[NodeID]chunkCommitMemo

	tokenMap      map[*State[Color]]uint32
	sharedTokens  []sharedTokenSlot
	freeTokens    []uint32
	scalarMap     map[*State[float32]]uint32
	sharedScalars []sharedScalarSlot
	freeScalars   []uint32

	primBuf []scene.Primitive

	scopeDrainBuf      []uint32
	scopeRunBuf        []ScopeID
	rebuiltScopes      []ScopeID
	dirtyBoundaries    []NodeID
	layoutChildScratch []layoutChildItem
	layoutScratchHint  int
	layoutLineScratch  []wrapLineItem
	gridTrackScratch   []gridTrackState
	gridItemScratch    []gridItemState
	gridOccScratch     []uint64
	customChildScratch []NodeID
	onLayoutScratch    []NodeID
	layoutGen          uint32
	lastLayoutW        float32
	lastLayoutH        float32
	lastCommitScale    float32
	scopeLocalDirty    bool
	fullLayoutNeeded   bool

	// Goroutine-safe coalesced leaf queues drained on the main thread in OnLayout / OnCommit.
	pendingMu        sync.Mutex
	pendingTokIDs    []uint64
	pendingTokQueued []bool
	tokDrainBuf      []uint64
	pendingScIDs     []uint64
	pendingScQueued  []bool
	scDrainBuf       []uint64
	pendingTxtSlots  []uint64
	pendingTxtQueued []bool
	txtDrainBuf      []uint64
}

type layoutChildItem struct {
	id       NodeID
	baseline float32
	mainMin  float32
	mainMax  float32
	mainSize float32
	crossMin float32
	crossMax float32
	crossSz  float32
	flexW    float32
	shrinkW  float32
	x, y     float32
	frozen   bool
}

type wrapLineItem struct {
	start     int
	end       int
	mainUsed  float32
	crossSize float32
	maxBase   float32
}

type chunkCommitMemo struct {
	layer  scene.LayerID
	zOrder int32
	ox     float32
	oy     float32
	first  NodeID
	last   NodeID
	count  uint32
}

// Ctx is passed synchronously during UI scope execution. Main thread only.
type Ctx struct {
	v             *View
	curScope      ScopeID
	curParent     NodeID
	nextKey       NodeKey
	hasNextKey    bool
	forceRebuild  bool
	buildFrames   []buildFrame
	oldSibScratch []NodeID
	ctxStack      []contextEntry
	colorScratch  []colorExpr
	floatScratch  []floatExpr
}

// NewView constructs a View bound to rt and root builder function. Callers can pass
// v.Surface() or v.Content() directly into etch.WindowOptions.Content.
func NewView(rt *engine.Runtime, root func(*Ctx), opts ViewOptions) *View {
	v := newViewCore(rt, root, opts)
	v.surf = engine.NewSurface(engine.SurfaceOptions{
		Runtime:   rt,
		Callbacks: v.surfaceCallbacks(),
	})
	v.hitOwner = v.surf.AllocHitOwner()
	if r := v.surf.Router(); r != nil {
		r.SetPolicy(hit.RouterPolicy{NoAutoFocusClear: true})
	}
	if opts.ReducedMotion != nil && v.surf.Motion() != nil {
		v.surf.Motion().SetReducedMotion(*opts.ReducedMotion)
	}
	v.surf.MarkDirty(geom.DirtyTree)
	v.ctx.v = v
	return v
}

func newViewCore(rt *engine.Runtime, root func(*Ctx), opts ViewOptions) *View {
	v := &View{
		rt:            rt,
		rootFn:        root,
		opts:          opts,
		nodes:         make([]hotNode, 1, 64),
		scopes:        make([]scopeSlot, 2, 16),
		coldLayouts:      make([]coldLayout, 1, 16),
		coldLayoutExtras: make([]coldLayoutExtra, 1, 8),
		coldGrids:        make([]coldGrid, 1, 4),
		coldAnchors:      make([]coldAnchor, 1, 4),
		coldScrolls:      make([]coldScroll, 1, 4),
		coldStickies:       make([]coldSticky, 1, 4),
		nodeHooks:          make([]nodeHook, 1, 4),
		drawNodes:          make([]nodeDraw, 1),
		rtAnchors:          make([]nodeSurfaceAnchor, 1),
		interacts:          make([]nodeInteract, 1, 8),
		accessNodes:        make([]nodeAccess, 1, 4),
		dragSources:        make([]DragSource, 1, 2),
		dropTargets:        make([]DropTarget, 1, 2),
		portalConfigs:      make([]PortalOpts, 1, 2),
		textInputs:         make([]TextInputOpts, 1, 2),
		coldPaints:         make([]coldPaint, 1, 16),
		coldBorders:      make([]coldBorder, 1, 8),
		coldShadows:      make([]coldShadow, 1, 8),
		coldBlurs:        make([]coldBlur, 1, 4),
		coldLayers:       make([]coldLayer, 1, 16),
		coldLayerLinks:   make([]coldLayerLinks, 1, 8),
		coldTransforms3D: make([]coldTransform3D, 1, 4),
		coldTexts:        make([]coldText, 1, 16),
		colorBinds:       make([]colorBindingRes, 1, 16),
		chunkMemos:       make(map[NodeID]chunkCommitMemo, 16),
		tokenMap:      make(map[*State[Color]]uint32, 8),
		sharedTokens:  make([]sharedTokenSlot, 1, 8),
		scalarMap:     make(map[*State[float32]]uint32, 8),
		sharedScalars: make([]sharedScalarSlot, 1, 8),
		primBuf:            make([]scene.Primitive, 0, 64),
		layoutChildScratch: make([]layoutChildItem, 0, 64),
	}
	v.pendingTokQueued = make([]bool, 1, 8)
	v.pendingScQueued = make([]bool, 1, 8)
	v.pendingTxtQueued = make([]bool, 1, 8)
	v.ctx.v = v
	return v
}

func (v *View) surfaceCallbacks() engine.Callbacks {
	return engine.Callbacks{
		OnEvent:      v.onEvent,
		OnAnimate:    v.onAnimate,
		OnEnvChanged: v.onEnvChanged,
		OnBuild:      v.onBuild,
		OnLayout:     v.onLayout,
		OnCommit:     v.onCommit,
		OnFit:        v.onFit,
		OnAccess:     v.onAccess,
		OnDetach:     v.onSurfaceDetach,
	}
}

func (v *View) onEnvChanged(s *engine.Surface, env geom.Env, mask geom.EnvMask) {
	if v == nil || v.detached.Load() {
		return
	}
	if v.opts.ReducedMotion != nil && s != nil && s.Motion() != nil {
		s.Motion().SetReducedMotion(*v.opts.ReducedMotion)
	}
	if mask&geom.EnvAccessibility != 0 && !env.AccessibilityOn && v.accessSync != nil && s != nil {
		v.accessSync.Flush(s)
	}
	if mask&geom.EnvRightToLeft != 0 {
		v.fullLayoutNeeded = true
	}
	if v.builtOnce && mask&(geom.EnvDark|geom.EnvPreferences|geom.EnvUIFont|geom.EnvFontRendering|
		geom.EnvLocale|geom.EnvRegion|geom.EnvRightToLeft|geom.EnvActive|geom.EnvVibrancy|geom.EnvWideGamut) != 0 {
		v.surf.MarkScopeDirty(1)
	}
}

// Surface returns the underlying rt/engine.Surface owned by v.
func (v *View) Surface() *engine.Surface { return v.surf }

// Content returns v as an etch.Content for etch.NewWindow / etch.NewFlyout.
func (v *View) Content() etch.Content { return v.surf }

// Detach unmounts the retained UI tree deterministically and detaches the surface.
func (v *View) Detach() {
	if v == nil || v.detached.Load() {
		return
	}
	if v.surf != nil {
		v.surf.Detach()
	} else {
		v.onSurfaceDetach(nil)
	}
}

func (v *View) onSurfaceDetach(_ *engine.Surface) {
	if v == nil || v.detached.Swap(true) {
		return
	}
	if v.rootNode != 0 {
		v.freeSubtree(v.rootNode)
		v.rootNode = 0
	}
	if len(v.scopes) > 1 && v.scopes[1].alive {
		v.freeScope(1)
	}
	if v.surf != nil && v.hitOwner != 0 {
		if idx := v.surf.Hit(); idx != nil {
			idx.RemoveOwner(v.hitOwner)
		}
	}
	v.hoverChain = v.hoverChain[:0]
	v.layoutHoverChain = v.layoutHoverChain[:0]
	v.focusedNode = 0
	v.focusVisible = false
	v.trapStack = v.trapStack[:0]
	v.portalStack = v.portalStack[:0]
	v.cancelActiveDrag(false)
	v.clearTextInputState()
	v.surf.SetShortcutCapture(false)
	v.hitSubtreeBits = v.hitSubtreeBits[:0]
	v.onLayoutNodes = v.onLayoutNodes[:0]
	v.layoutHoverNodes = v.layoutHoverNodes[:0]
	v.layoutHoverCount = 0
	v.shortcutCaptureNodes = v.shortcutCaptureNodes[:0]
	v.dropTargetNodes = v.dropTargetNodes[:0]
	v.windowedTexts = v.windowedTexts[:0]
	v.hitRegionOrder = 0
	v.hitOrderDirty = false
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

func packSlotGen(idx, gen uint32) uint64 {
	return (uint64(gen) << 32) | uint64(idx)
}

func unpackSlotGen(v uint64) (idx, gen uint32) {
	return uint32(v), uint32(v >> 32)
}

// Key stages an explicit reconciliation key k for the next node created on c.
func (c *Ctx) Key(k any) *Ctx {
	if c == nil {
		return nil
	}
	c.nextKey = c.KeyID(k)
	c.hasNextKey = true
	return c
}

// KeyInt stages a zero-allocation integer reconciliation key for the next node created on c.
func (c *Ctx) KeyInt(k int) *Ctx {
	if c == nil {
		return nil
	}
	c.nextKey = c.KeyIntID(k)
	c.hasNextKey = true
	return c
}

// KeyStr stages a zero-allocation string reconciliation key for the next node created on c.
func (c *Ctx) KeyStr(k string) *Ctx {
	if c == nil {
		return nil
	}
	c.nextKey = c.KeyStrID(k)
	c.hasNextKey = true
	return c
}

// KeyU64 stages a zero-allocation uint64 reconciliation key for the next node created on c.
func (c *Ctx) KeyU64(k uint64) *Ctx {
	if c == nil {
		return nil
	}
	sc := ScopeID(1)
	if c.curScope != 0 {
		sc = c.curScope
	}
	c.nextKey = deriveU64Key(sc, k)
	c.hasNextKey = true
	return c
}

func (c *Ctx) consumeNextKey() NodeKey {
	if !c.hasNextKey {
		return 0
	}
	k := c.nextKey
	c.nextKey = 0
	c.hasNextKey = false
	return k
}

// KeyID derives a stable NodeKey scoped under the active ScopeID (for Focus / ScrollIntoView).
func (c *Ctx) KeyID(k any) NodeKey {
	sc := ScopeID(1)
	if c != nil && c.curScope != 0 {
		sc = c.curScope
	}
	return deriveNodeKey(sc, k, 0)
}

// KeyIntID derives a zero-allocation integer NodeKey scoped under the active ScopeID.
func (c *Ctx) KeyIntID(k int) NodeKey {
	sc := ScopeID(1)
	if c != nil && c.curScope != 0 {
		sc = c.curScope
	}
	return deriveIntKey(sc, k)
}

// KeyStrID derives a zero-allocation string NodeKey scoped under the active ScopeID.
func (c *Ctx) KeyStrID(k string) NodeKey {
	sc := ScopeID(1)
	if c != nil && c.curScope != 0 {
		sc = c.curScope
	}
	return deriveStrKey(sc, k)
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
	if n := len(c.ctxStack); n > 0 {
		c.ctxStack[n-1] = contextEntry{}
		c.ctxStack = c.ctxStack[:n-1]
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

func findMotionSlot(ss *scopeSlot, nk NodeKey, kind motion.TrackKind) int {
	if cur := ss.motionCursor; cur < len(ss.motions) && ss.motions[cur].kind == kind && ss.motions[cur].key == nk {
		ss.motionCursor = cur + 1
		return cur
	}
	if ss.motionIndex != nil {
		if idx, ok := ss.motionIndex[nk]; ok && idx < len(ss.motions) && ss.motions[idx].kind == kind && ss.motions[idx].key == nk {
			ss.motionCursor = idx + 1
			return idx
		}
		return -1
	}
	for i := range ss.motions {
		if ss.motions[i].kind == kind && ss.motions[i].key == nk {
			ss.motionCursor = i + 1
			return i
		}
	}
	return -1
}

func appendMotionSlot(ss *scopeSlot, nk NodeKey, kind motion.TrackKind, trk motion.TrackID, target, cur float32) *motionSlot {
	newIdx := len(ss.motions)
	ss.motions = append(ss.motions, motionSlot{
		key:    nk,
		kind:   kind,
		track:  trk,
		target: target,
		curVal: cur,
		used:   true,
	})
	ss.motionCursor = newIdx + 1
	if ss.motionIndex != nil {
		ss.motionIndex[nk] = newIdx
	} else if len(ss.motions) > 8 {
		ss.motionIndex = make(map[NodeKey]int, len(ss.motions)*2)
		for i := range ss.motions {
			ss.motionIndex[ss.motions[i].key] = i
		}
	}
	return &ss.motions[newIdx]
}

func (c *Ctx) acquireSpring(key any, initial, target float32, spec motion.SpringSpec) *motionSlot {
	nk := c.KeyID(key)
	ss := &c.v.scopes[c.curScope]
	mot := c.v.surf.Motion()
	if idx := findMotionSlot(ss, nk, motion.TrackSpring); idx >= 0 {
		ms := &ss.motions[idx]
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
	trk := mot.AddSpring(spec, initial, target, nil)
	cur := initial
	if val, ok := mot.Value(trk); ok {
		cur = val
	}
	return appendMotionSlot(ss, nk, motion.TrackSpring, trk, target, cur)
}

func (c *Ctx) acquireTween(key any, from, to float32, spec motion.TweenSpec) *motionSlot {
	nk := c.KeyID(key)
	ss := &c.v.scopes[c.curScope]
	mot := c.v.surf.Motion()
	if idx := findMotionSlot(ss, nk, motion.TrackTween); idx >= 0 {
		ms := &ss.motions[idx]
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
	trk := mot.AddTween(spec, from, to, nil)
	cur := from
	if val, ok := mot.Value(trk); ok {
		cur = val
	}
	return appendMotionSlot(ss, nk, motion.TrackTween, trk, to, cur)
}

func (c *Ctx) acquireTransition(key any, initial, target float32, spec motion.TransitionSpec) *motionSlot {
	nk := c.KeyID(key)
	ss := &c.v.scopes[c.curScope]
	mot := c.v.surf.Motion()
	if idx := findMotionSlot(ss, nk, motion.TrackTransition); idx >= 0 {
		ms := &ss.motions[idx]
		ms.used = true
		if val, ok := mot.Value(ms.track); ok {
			ms.curVal = val
		}
		if !almostEqual32(ms.target, target) {
			ms.target = target
			mot.RetargetTransition(ms.track, spec, target, nil)
		}
		return ms
	}
	trk := mot.AddTransition(spec, initial, target, nil)
	cur := initial
	if val, ok := mot.Value(trk); ok {
		cur = val
	}
	return appendMotionSlot(ss, nk, motion.TrackTransition, trk, target, cur)
}

func (v *View) onBuild(s *engine.Surface, dirty geom.DirtyScope) {
	if v == nil || v.detached.Load() || v.rootFn == nil {
		return
	}
	clear(v.ctx.colorScratch)
	clear(v.ctx.floatScratch)
	v.ctx.colorScratch = v.ctx.colorScratch[:0]
	v.ctx.floatScratch = v.ctx.floatScratch[:0]
	v.ctx.hasNextKey = false
	v.rebuiltScopes = v.rebuiltScopes[:0]
	v.scopeLocalDirty = false
	v.fullLayoutNeeded = false

	// Drain dirty scopes from both State[T] goroutine writes and L1 Watch* bindings.
	if v.surf != nil {
		v.scopeDrainBuf = v.surf.DrainDirtyScopes(v.scopeDrainBuf)
		for _, rawID := range v.scopeDrainBuf {
			scID := ScopeID(rawID)
			if int(scID) < len(v.scopes) && v.scopes[scID].alive {
				v.scopes[scID].dirty = true
			}
		}
	}

	if !v.builtOnce || v.rootNode == 0 || !v.nodes[v.rootNode].isAlive() {
		if v.rootNode == 0 {
			v.rootNode = v.allocNode(1, deriveNodeKey(1, "root", 1), nodeScope)
		}
		v.scopes[1] = scopeSlot{
			alive: true,
			dirty: true,
			depth: 0,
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

	if v.scopes[1].dirty {
		v.runScopeBuild(&v.ctx, 1, false)
	}

	// Collect still-dirty descendant scopes and sort by depth ascending so parent
	// scopes always rebuild before descendants even after ScopeID recycling.
	v.scopeRunBuf = v.scopeRunBuf[:0]
	for scID := ScopeID(2); int(scID) < len(v.scopes); scID++ {
		ss := &v.scopes[scID]
		if ss.alive && ss.dirty && ss.fn != nil && ss.node != 0 {
			v.scopeRunBuf = append(v.scopeRunBuf, scID)
		}
	}
	for i := 1; i < len(v.scopeRunBuf); i++ {
		cur := v.scopeRunBuf[i]
		curD := v.scopes[cur].depth
		j := i - 1
		for j >= 0 && v.scopes[v.scopeRunBuf[j]].depth > curD {
			v.scopeRunBuf[j+1] = v.scopeRunBuf[j]
			j--
		}
		v.scopeRunBuf[j+1] = cur
	}

	for _, scID := range v.scopeRunBuf {
		ss := &v.scopes[scID]
		if !ss.alive || !ss.dirty || ss.fn == nil || ss.node == 0 {
			continue
		}
		baseDepth := len(v.ctx.ctxStack)
		v.ctx.ctxStack = append(v.ctx.ctxStack, ss.inheritedCtx...)
		v.runScopeBuild(&v.ctx, scID, false)
		clear(v.ctx.ctxStack[baseDepth:])
		v.ctx.ctxStack = v.ctx.ctxStack[:baseDepth]
	}
}

func (v *View) runScopeBuild(c *Ctx, scID ScopeID, force bool) {
	ss := &v.scopes[scID]
	ss.dirty = false
	ss.useCursor = 0
	ss.motionCursor = 0
	ss.presenceCursor = 0
	prevUnsubs := len(ss.unsubs)
	prevUses := len(ss.uses)
	prevMots := len(ss.motions)
	prevPres := len(ss.presences)
	for i := range ss.unsubs {
		ss.unsubs[i].used = false
	}
	for i := range ss.uses {
		ss.uses[i].used = false
	}
	for i := range ss.motions {
		ss.motions[i].used = false
	}
	for i := range ss.presences {
		ss.presences[i].used = false
	}

	prevScope := c.curScope
	prevForce := c.forceRebuild
	c.curScope = scID
	c.forceRebuild = force

	v.pushParent(c, ss.node)
	ss.fn(c)
	c.hasNextKey = false
	v.popParent(c)

	c.curScope = prevScope
	c.forceRebuild = prevForce

	// Trim conditional State[T].Get subscriptions that were not read in this build.
	outUnsubs := ss.unsubs[:0]
	for i := range ss.unsubs {
		if ss.unsubs[i].used {
			outUnsubs = append(outUnsubs, ss.unsubs[i])
		} else if ss.unsubs[i].unsub != nil {
			ss.unsubs[i].unsub(v, scID)
		}
	}
	if len(outUnsubs) < prevUnsubs {
		clear(ss.unsubs[len(outUnsubs):prevUnsubs])
	}
	ss.unsubs = outUnsubs

	// Deterministically dispose unused Use[T] slots in this scope.
	outUses := ss.uses[:0]
	for i := range ss.uses {
		if ss.uses[i].used {
			outUses = append(outUses, ss.uses[i])
		} else if ss.uses[i].dispose != nil {
			ss.uses[i].dispose()
		}
	}
	if len(outUses) < prevUses {
		clear(ss.uses[len(outUses):prevUses])
		if ss.useIndex != nil {
			clear(ss.useIndex)
			if len(outUses) > 8 {
				for i := range outUses {
					ss.useIndex[outUses[i].key] = i
				}
			} else {
				ss.useIndex = nil
			}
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
	if len(outMots) < prevMots {
		clear(ss.motions[len(outMots):prevMots])
		if ss.motionIndex != nil {
			clear(ss.motionIndex)
			if len(outMots) > 8 {
				for i := range outMots {
					ss.motionIndex[outMots[i].key] = i
				}
			} else {
				ss.motionIndex = nil
			}
		}
	}
	ss.motions = outMots

	// Release unused Presence slots pinned to this scope.
	outPres := ss.presences[:0]
	for i := range ss.presences {
		if ss.presences[i].used {
			outPres = append(outPres, ss.presences[i])
		} else {
			if ss.presences[i].childScope != 0 {
				v.setScopeExitingPresence(ss.presences[i].childScope, false)
			}
			if mot != nil && ss.presences[i].track.IsValid() {
				mot.Release(ss.presences[i].track)
			}
		}
	}
	if len(outPres) < prevPres {
		clear(ss.presences[len(outPres):prevPres])
		if ss.presenceIndex != nil {
			clear(ss.presenceIndex)
			if len(outPres) > 8 {
				for i := range outPres {
					ss.presenceIndex[outPres[i].key] = i
				}
			} else {
				ss.presenceIndex = nil
			}
		}
	}
	ss.presences = outPres

	v.markNodeDirty(ss.node, nodeDirtyBuild|nodeDirtyLayout|nodeDirtyCommit)
	if scID == 1 {
		v.fullLayoutNeeded = true
	} else {
		v.rebuiltScopes = append(v.rebuiltScopes, scID)
		v.scopeLocalDirty = true
	}
	v.surf.NoteScopeRebuilt(uint32(scID), probe.ReasonDirtyScope)
}

func (v *View) onLayout(s *engine.Surface, dirty geom.DirtyScope) {
	if v == nil || v.detached.Load() {
		return
	}
	v.flushTextLeaves()
	v.layoutAll()
	if len(v.onLayoutNodes) > 0 && v.dispatchOnLayoutHooks() {
		if v.rebuildDirtyScopesInPlace() {
			v.flushTextLeaves()
			v.layoutAll()
		}
	}
}

func (v *View) enqueueDirtyScope(scope ScopeID) {
	if v == nil || v.detached.Load() || v.surf == nil || scope == 0 {
		return
	}
	v.surf.MarkScopeDirty(uint32(scope))
}

func (v *View) touchScopeSub(scope ScopeID, ptr uintptr) bool {
	if int(scope) >= len(v.scopes) || !v.scopes[scope].alive {
		return false
	}
	subs := v.scopes[scope].unsubs
	for i := range subs {
		if subs[i].ptr == ptr {
			subs[i].used = true
			return true
		}
	}
	return false
}

func (v *View) registerScopeUnsub(scope ScopeID, ptr uintptr, fn func(*View, ScopeID)) {
	if int(scope) < len(v.scopes) && v.scopes[scope].alive {
		v.scopes[scope].unsubs = append(v.scopes[scope].unsubs, scopeSubSlot{
			ptr:   ptr,
			unsub: fn,
			used:  true,
		})
	}
}

func (v *View) acquireStateColorSlot(st *State[Color]) (uint32, binding.TokenID, scene.ParamID) {
	if st == nil || v.surf == nil || v.surf.Bindings() == nil {
		return 0, 0, 0
	}
	if idx, ok := v.tokenMap[st]; ok && int(idx) < len(v.sharedTokens) && v.sharedTokens[idx].alive {
		sl := &v.sharedTokens[idx]
		sl.refs++
		return idx, sl.token, sl.param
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
		v.pendingMu.Unlock()
	}
	slot := &v.sharedTokens[idx]
	gen := slot.gen + 1
	if gen == 0 {
		gen = 1
	}
	premul := st.Peek().Premul()
	tok := v.surf.Bindings().AddColorToken(premul)
	var p scene.ParamID
	var bind binding.ColorBindingID
	if sc := v.surf.Scene(); sc != nil {
		if allocP, ok := sc.Params().Alloc(scene.ParamEntry{Color: premul}); ok {
			p = allocP
			bind = v.surf.Bindings().AddColorBinding(binding.ColorBindingSpec{
				Target: p,
				Base:   tok,
			})
		}
	}
	slot.alive = true
	slot.gen = gen
	slot.refs = 1
	slot.state = st
	slot.token = tok
	slot.param = p
	slot.bind = bind
	st.attachLeaf(v, packSlotGen(idx, gen), notifyColorLeaf)
	v.tokenMap[st] = idx
	return idx, tok, p
}

func (v *View) releaseStateColorSlot(idx uint32) {
	if idx == 0 || int(idx) >= len(v.sharedTokens) || !v.sharedTokens[idx].alive {
		return
	}
	slot := &v.sharedTokens[idx]
	slot.refs--
	if slot.refs > 0 {
		return
	}
	if slot.state != nil {
		slot.state.detachLeaf(v, packSlotGen(idx, slot.gen))
	}
	if v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			if slot.bind != 0 {
				tbl.FreeColorBinding(slot.bind)
			}
			if slot.token != 0 {
				tbl.FreeToken(slot.token)
			}
		}
		if sc := v.surf.Scene(); sc != nil && slot.param != 0 {
			sc.Params().Free(slot.param)
		}
	}
	if slot.state != nil {
		delete(v.tokenMap, slot.state)
	}
	gen := slot.gen
	*slot = sharedTokenSlot{gen: gen}
	v.freeTokens = append(v.freeTokens, idx)
}

func (v *View) releaseStateColorToken(st *State[Color]) {
	if st == nil {
		return
	}
	if idx, ok := v.tokenMap[st]; ok {
		v.releaseStateColorSlot(idx)
	}
}

func (v *View) acquireStateScalarSlot(st *State[float32]) (uint32, binding.ScalarID) {
	if st == nil || v.surf == nil || v.surf.Bindings() == nil {
		return 0, 0
	}
	if idx, ok := v.scalarMap[st]; ok && int(idx) < len(v.sharedScalars) && v.sharedScalars[idx].alive {
		v.sharedScalars[idx].refs++
		return idx, v.sharedScalars[idx].scalar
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
		v.pendingMu.Unlock()
	}
	slot := &v.sharedScalars[idx]
	gen := slot.gen + 1
	if gen == 0 {
		gen = 1
	}
	scID := v.surf.Bindings().AddScalar(st.Peek())
	slot.alive = true
	slot.gen = gen
	slot.refs = 1
	slot.state = st
	slot.scalar = scID
	st.attachLeaf(v, packSlotGen(idx, gen), notifyScalarLeaf)
	v.scalarMap[st] = idx
	return idx, scID
}

func (v *View) releaseStateScalarSlot(idx uint32) {
	if idx == 0 || int(idx) >= len(v.sharedScalars) || !v.sharedScalars[idx].alive {
		return
	}
	slot := &v.sharedScalars[idx]
	slot.refs--
	if slot.refs > 0 {
		return
	}
	if slot.state != nil {
		slot.state.detachLeaf(v, packSlotGen(idx, slot.gen))
	}
	if v.surf != nil && v.surf.Bindings() != nil && slot.scalar != 0 {
		v.surf.Bindings().FreeScalar(nil, slot.scalar)
	}
	if slot.state != nil {
		delete(v.scalarMap, slot.state)
	}
	gen := slot.gen
	*slot = sharedScalarSlot{gen: gen}
	v.freeScalars = append(v.freeScalars, idx)
}

func (v *View) releaseStateScalar(st *State[float32]) {
	if st == nil {
		return
	}
	if idx, ok := v.scalarMap[st]; ok {
		v.releaseStateScalarSlot(idx)
	}
}

func (v *View) enqueueColorToken(target uint64) {
	if v == nil || v.detached.Load() || v.surf == nil {
		return
	}
	idx := uint32(target)
	v.pendingMu.Lock()
	if int(idx) < len(v.pendingTokQueued) && !v.pendingTokQueued[idx] {
		v.pendingTokQueued[idx] = true
		v.pendingTokIDs = append(v.pendingTokIDs, target)
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(geom.DirtyParam)
}

func (v *View) enqueueScalar(target uint64) {
	if v == nil || v.detached.Load() || v.surf == nil {
		return
	}
	idx := uint32(target)
	v.pendingMu.Lock()
	if int(idx) < len(v.pendingScQueued) && !v.pendingScQueued[idx] {
		v.pendingScQueued[idx] = true
		v.pendingScIDs = append(v.pendingScIDs, target)
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(geom.DirtyParam | geom.DirtyMotion)
}

func (v *View) enqueueText(target uint64) {
	if v == nil || v.detached.Load() || v.surf == nil || target == 0 {
		return
	}
	idx := uint32(target)
	v.pendingMu.Lock()
	if int(idx) < len(v.pendingTxtQueued) && !v.pendingTxtQueued[idx] {
		v.pendingTxtQueued[idx] = true
		v.pendingTxtSlots = append(v.pendingTxtSlots, target)
	}
	v.pendingMu.Unlock()
	v.surf.MarkDirty(geom.DirtyLayout | geom.DirtyPaint)
}

// TestViewOptions configures an isolated virtual-clock L2 test/benchmark harness.
type TestViewOptions struct {
	Width         int
	Height        int
	Scale         float64
	RefreshHz     float64
	Backend       string
	Runtime       *engine.Runtime
	Probe         *probe.Recorder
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
		Probe:     opts.Probe,
		Callbacks: v.surfaceCallbacks(),
	})
	if err != nil {
		return nil, err
	}
	v.rt = h.Runtime
	v.surf = h.Surface
	v.hitOwner = v.surf.AllocHitOwner()
	if r := v.surf.Router(); r != nil {
		r.SetPolicy(hit.RouterPolicy{NoAutoFocusClear: true})
	}
	if opts.ReducedMotion != nil && v.surf.Motion() != nil {
		v.surf.Motion().SetReducedMotion(*opts.ReducedMotion)
	}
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
func (tv *TestView) SetEnv(env geom.Env, mask geom.EnvMask) {
	tv.Harness.Surface.SetEnv(env, mask)
}
func (tv *TestView) Settle(maxFrames int) int {
	if maxFrames <= 0 {
		maxFrames = 180
	}
	frames := 0
	for frames < maxFrames {
		tv.StepFrame(16 * time.Millisecond)
		frames++
		mot := tv.Harness.Surface.Motion()
		tbl := tv.Harness.Surface.Bindings()
		pendingScopes := tbl != nil && tbl.Scopes.Count() > 0
		if mot.ActiveCount() == 0 && mot.PendingSettleCount() == 0 && !pendingScopes {
			break
		}
	}
	return frames
}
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
