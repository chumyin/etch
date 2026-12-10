package ui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/transfer"
)

// ViewOptions configures an L2 retained ui.View.
type ViewOptions struct {
	ReducedMotion    *bool
	RespectTextScale *bool
	Context          context.Context
	DisableTasks     bool
	DisableDevControl bool
	AsyncL2          bool
	SyncL2           bool
}

// View hosts L2's 5-table retained UI arena and publishes immutable FrameSnapshots
// lock-free into an L1 rt.Surface via rt.Encoder.
type View struct {
	surf    *rt.Surface
	enc     *rt.Encoder
	textSys *text.System
	rootFn  func(*Ctx)
	opts    ViewOptions
	ctx     Ctx

	// Tables 1–4: 256-slot paged parallel slabs (index 0 = sentinel).
	headers pagedTable[NodeHeader]
	styles  pagedTable[LayoutStyle]
	boxes   pagedTable[LayoutBox]
	visuals pagedTable[VisualFacet]
	caches  pagedTable[measureCacheSlot]

	// Table 5: 256-slot paged free-list pools for text/interact + sparse feature maps.
	textPool        pagedTable[textNodeState]
	textFree        []uint32
	interactPool    pagedTable[interactNodeState]
	interactFree    []uint32
	borders         map[NodeID]Border
	shadows          map[NodeID][]Shadow
	freeShadowSlices [][]Shadow
	brushes         map[NodeID]Brush
	transforms      map[NodeID]*transformNodeState
	colorBinds      map[NodeID]colorBindNode
	hoverChannels   map[NodeID]hoverChannelBind
	filters         map[NodeID]filterNodeState
	grids           map[NodeID]gridTracksState
	customs         map[NodeID]CustomLayout
	draws           map[NodeID]*drawNodeState
	drawCanvas      *Canvas
	images          map[NodeID]*imageNodeState
	svgs            map[NodeID]*svgNodeState
	scrolls         map[NodeID]*scrollNodeState
	stickies        map[NodeID]StickyOpts
	viewports       map[NodeID]*viewportNodeState
	accesses        map[NodeID]Access
	accessProviders map[NodeID]AccessProvider
	testIDs         map[NodeID]string
	accessRels      map[NodeID]accessRelNode
	portals         map[NodeID]PortalOpts
	anchors         map[NodeID]anchorNodeState
	textInputs      map[NodeID]TextInputOpts
	dragSources     map[NodeID]DragSource
	dropTargets     map[NodeID]DropTarget
	onLayouts       map[NodeID]func(geom.RectF, geom.RectF)
	flipSpecs       map[NodeID]SpringSpec

	rootNode            NodeID
	builtOnce           atomic.Bool
	inScopeBuild        bool
	nonScopeLayoutDirty bool
	hasFocusTraps       bool
	detached            atomic.Bool

	scopes     []scopeSlot
	freeScopes []ScopeID
	freeNodes  []NodeID
	liveNodes  int
	liveScopes int

	dirtyMu          sync.Mutex
	asyncDirtyScopes []ScopeID
	needsBuild       atomic.Bool
	needsLayout      atomic.Bool
	needsEmit        atomic.Bool
	frameNow         atomic.Int64

	dirtyScopes        []ScopeID
	rebuiltScopes      []ScopeID
	dirtyBoundaries    []NodeID
	scopeRunBuf        []ScopeID
	viewportScopes     []ScopeID
	scaleScopes        []ScopeID
	onLayoutNodes      []NodeID
	layoutChildScratch []layoutChildItem
	layoutLineScratch  []wrapLineItem
	gridTrackScratch   []gridTrackState
	gridItemScratch    []gridItemState
	gridOccScratch     []uint64
	customChildScratch []NodeID
	onLayoutScratch    []NodeID
	glyphInputScratch  []scene.GlyphPosInput
	layoutScratchHint  int

	lastResizeVP    geom.RectF
	lastResizeScale float32
	viewportResized bool
	lastTextScale   float32
	baseTime        time.Time
	frameSeq        uint64
	snapGen         uint64
	layoutGen       uint32
	onLayoutGen     uint64

	// Focus, pointer, hover, drag & IME runtime state.
	focusedNode           NodeID
	focusVisible          bool
	focusOrderScratch     []focusCandidate
	focusOrderCache       []focusCandidate
	focusOrderIdx         map[NodeID]int
	focusOrderTrap        NodeID
	focusOrderDirty       bool
	trapStack             []focusTrapEntry
	portalStack           []portalEntry
	pendingFocus          pendingFocusReq
	pendingScrolls        []pendingScrollIntoReq
	hoverChain            []NodeID
	hoverChainDirty       bool
	pressedChain          []NodeID
	lastPointerX          float32
	lastPointerY          float32
	hasPointerPos         bool
	suppressNextTextInput bool
	imeActive             bool
	imeNode               NodeID
	imeComp               input.InputComposition
	l1IME                 *l1TextInputClient
	imeAckedSeq           uint64
	negZParents           map[NodeID]uint32
	hitOrderDirty         bool
	shortcutCapCount          int
	lastShortcutCaptureActive bool
	layoutHoverCount          int
	inputAuxState        viewInputAux
	nodeAnchors          map[NodeID]*nodeAnchorEntry
	surfEventScratch     []rt.Event
	vpNeedScratch        []rt.ViewportNeed
	shortcutCaptureNodes []NodeID
	focusTrapNodes       []NodeID
	layoutHoverNodes     []NodeID
	dropTargetNodes      []NodeID
	osDropTarget          NodeID
	lastDropFormats       []transfer.Format
	eventScratch          []InputEvent
	eventDepth            int
	pendingDrag           pendingDragReq
	activeDrag            activeDragSession
	dragSeq               uint64
	portalSeq             uint32
	vNow                  time.Duration
	settleScopes    map[rt.ChannelID]settleScopeEntry
	settleCallbacks map[rt.ChannelID]settleCallbackEntry
	settleCBSeq     uint64
	timersMu        sync.Mutex
	timerHeap       []*scheduledTimerSlot
	osTimer         *time.Timer
	timerGen        uint64
	framePassDepth  int

	nextFrameMu     sync.Mutex
	nextFrameScopes []ScopeID
	nextFrameRoot   bool
	hasNextFrame    atomic.Bool

	drivenMu    sync.Mutex
	drivenChans []drivenChanEntry

	leafMu             sync.Mutex
	pendingTextLeaves  []pendingTextLeaf
	pendingColorLeaves []pendingColorLeaf
	pendingDrawLeaves  []pendingDrawLeaf
	flushTextScratch   []pendingTextLeaf
	flushColorScratch  []pendingColorLeaf
	flushDrawScratch   []pendingDrawLeaf
	nodeLeafUnsubs     map[NodeID][]nodeLeafUnsub

	// Async ui.Task supervisor.
	taskMu          sync.Mutex
	taskCtx         context.Context
	taskCancel      context.CancelFunc
	activeTasks     atomic.Int64
	activeTaskCount int
	taskNextID      uint64
	taskActiveRecs  map[uint64]*devTaskRecord
	taskIdleCh      chan struct{}

	// Post queue for headless/test Views without a connected OS window.
	postMu    sync.Mutex
	postQueue []func()

	l2LifecycleMu sync.Mutex
	asyncL2       atomic.Bool
	l2WakeCh      chan struct{}
	l2StopCh      chan struct{}
	l2DoneCh      chan struct{}
	lastFrameNS   atomic.Int64

	onLayoutMemos     map[NodeID]onLayoutMemo
	svgCurveTbl       *scene.CurveTable
	lastSentCurveVer  uint64
	svgItemSlots      []uint32
	pendingSegUpdates []pendingSegUpdate
	devParamUnsub     func()
	dev               *viewDevState

	hasEmittedOnce       bool
	lastEmitVP           geom.RectF
	lastEmitScale        float32
	lastEmitClear        [4]float32
	lastEmitAccess       bool
	lastAtlasRepackEpoch uint64
	glyphPathCache       map[glyphPathKey][]text.PathSeg
	glyphCurveCmds       []svg.PathCmd
	selRectScratch       []text.Rect
	pendingFullDamage    bool
	pendingEmitDamage []geom.RectF
	childScopeCounter uint64

	encSnap          rt.FrameSnapshot
	nextSegID        rt.SegmentID
	chromeSegIDs     []rt.SegmentID
	dirtySegNodes    []NodeID
	deletedSegIDs    []rt.SegmentID
	orderEmitDirty   bool
	nonLeafEmitDirty bool

	// Active clip window during vertical layout pass for J2 offscreen deferral.
	deferClipActive   bool
	deferWinTop       float32
	deferWinBot       float32
	deferScrollNode   NodeID
	hasDeferredScroll atomic.Bool
}

type glyphPathKey struct {
	font *text.Font
	id   uint32
}

type drivenChanEntry struct {
	ch      rt.ChannelID
	scope   ScopeID
	lastVal float32
}

type pendingTextLeaf struct {
	id  NodeID
	gen uint32
	val string
}

type pendingColorLeaf struct {
	id   NodeID
	gen  uint32
	isBg bool
	val  Color
}

type pendingDrawLeaf struct {
	id  NodeID
	gen uint32
}

type nodeLeafUnsub struct {
	key uint8 // 1=text, 2=bg, 3=fg
	fn  func(*View)
}

type settleCallbackEntry struct {
	seq   uint64
	scope ScopeID
	fn    func()
}

// Ctx is passed synchronously during UI scope execution.
type Ctx struct {
	v                 *View
	curScope          ScopeID
	curParent         NodeID
	forceRebuild      bool
	exitingDepth      int
	buildFrames       []buildFrame
	oldSibScratch     []NodeID
	reusedChecks      []reusedVisCheck
	keyCachePool      []map[NodeKey]int
	ctxStack          []contextEntry
	colorScratch      []colorExpr
	floatScratch      []floatExpr
	envDisabled       bool
	envDisabledState  *State[bool]
	hasEnvTextStyle   bool
	envTextStyle      TextStyle
	envTextStyleState *State[TextStyle]
	hasEnvFg          bool
	envFg             Color
	envFgState        *State[Color]
}

// NewView constructs a View bound to surf (creating a headless 800x600 Surface if nil).
func NewView(surf *rt.Surface, root func(*Ctx), opts ViewOptions) *View {
	if surf == nil {
		surf = rt.NewSurface(nil, 800, 600, 1)
	}
	v, _ := BindSurface(root, opts, func() (*rt.Surface, error) { return surf, nil })
	return v
}

// NewHeadlessView constructs a View bound to a headless GPU/software renderer.
func NewHeadlessView(r gpu.Renderer, w, h, scale float32, root func(*Ctx), opts ViewOptions) *View {
	return NewView(rt.NewSurface(r, w, h, scale), root, opts)
}

// BindSurface constructs a View around the rt.Surface produced by makeSurf.
func BindSurface(root func(*Ctx), opts ViewOptions, makeSurf func() (*rt.Surface, error)) (*View, error) {
	surf, err := makeSurf()
	if err != nil {
		return nil, err
	}
	if surf == nil {
		surf = rt.NewSurface(nil, 800, 600, 1)
	}
	v := &View{
		surf:          surf,
		enc:           rt.NewEncoder(),
		textSys:       text.New(),
		rootFn:        root,
		opts:          opts,
		baseTime:      time.Now(),
		scopes:        make([]scopeSlot, 2, 16),
		lastTextScale: 1,
	}
	v.headers.ensure(1)
	v.styles.ensure(1)
	v.boxes.ensure(1)
	v.visuals.ensure(1)
	v.caches.ensure(1)
	v.ctx.v = v
	v.lastTextScale = v.textScale()
	if r := v.surf.Router(); r != nil {
		r.SetPolicy(hit.RouterPolicy{NoAutoFocusClear: true})
	}
	v.surf.SetContentHooks(v.onAttach, v.onEnvChanged, v.DispatchEvent, v.Detach)
	v.needsBuild.Store(true)
	v.needsLayout.Store(true)
	v.devParamUnsub = ctl.OnDevParamChange(func() {
		v.Post(func() {
			if v.detached.Load() {
				return
			}
			for i := 1; i < len(v.scopes); i++ {
				if v.scopes[i].alive {
					v.markScopeDirtyFlag(ScopeID(i))
				}
			}
			v.markBuildDirty()
		})
	})
	v.attachDev()
	if opts.AsyncL2 && !opts.SyncL2 {
		v.RebuildFrame()
		v.startAsyncL2()
	}
	return v, nil
}

func (v *View) Surface() *rt.Surface  { return v.surf }
func (v *View) Content() etch.Content { return v.surf }
func (v *View) ActiveTasks() int      { return int(v.activeTasks.Load()) }

// Env returns the active OS input/environment state for this View's surface.
func (c *Ctx) Env() input.Env {
	if c != nil && c.v != nil && c.v.surf != nil {
		return c.v.surf.Env()
	}
	return input.Env{}
}

// Surface returns the L1 rt.Surface bound to c's View.
func (c *Ctx) Surface() *rt.Surface {
	if c != nil && c.v != nil {
		return c.v.surf
	}
	return nil
}

// TextSystem returns the shared text.System owned by c's View.
func (c *Ctx) TextSystem() *text.System {
	if c != nil && c.v != nil {
		return c.v.textSys
	}
	return nil
}

// Resources returns the L0 GPU resource registries bound to c's Surface.
func (c *Ctx) Resources() gpu.Resources {
	if c != nil && c.v != nil && c.v.surf != nil {
		return c.v.surf.Resources()
	}
	return gpu.Resources{}
}

// PopupMenu presents m as a native context menu at surface DIP coordinates (x, y).
func (c *Ctx) PopupMenu(m *menu.Menu, x, y float64) bool {
	if c == nil || c.v == nil || c.v.surf == nil || m == nil {
		return false
	}
	return m.PopupOnHost(c.v.surf.PopupMenuAt, x, y, c.v.Post)
}

// CanShowDefinition reports whether the underlying surface can present a
// native dictionary Look Up popover.
func (c *Ctx) CanShowDefinition() bool {
	return c != nil && c.v != nil && c.v.surf != nil && c.v.surf.CanShowDefinition()
}

// ShowDefinition presents the OS Look Up definition popover for word at
// surface DIP coordinates (x, y) styled with style.
func (c *Ctx) ShowDefinition(word string, x, y float64, style text.Style) bool {
	if c == nil || c.v == nil || c.v.surf == nil {
		return false
	}
	return c.v.surf.ShowDefinition(word, x, y, style.Family, float64(style.Size), style.Weight, style.Italic)
}

// Now returns the monotonic frame timestamp for v.
func (v *View) Now() time.Duration {
	if v == nil {
		return 0
	}
	v.timersMu.Lock()
	vn := v.vNow
	v.timersMu.Unlock()
	if ns := time.Duration(v.frameNow.Load()); ns > vn {
		vn = ns
	}
	if v.surf != nil && !v.surf.HasConn() {
		return vn
	}
	if wall := time.Since(v.baseTime); wall > vn {
		return wall
	}
	return vn
}

// Now returns the monotonic frame timestamp for c's View.
func (c *Ctx) Now() time.Duration {
	if c == nil {
		return 0
	}
	return c.v.Now()
}

// RequestFrame schedules v's root scope for the next VSync frame without spinning.
func (v *View) RequestFrame() {
	if v == nil || v.detached.Load() {
		return
	}
	v.nextFrameMu.Lock()
	v.nextFrameRoot = true
	v.hasNextFrame.Store(true)
	v.nextFrameMu.Unlock()
	if v.surf != nil {
		v.surf.RequestWake()
	}
}

// RequestFrame schedules the enclosing scope (or root) for the next VSync frame.
func (c *Ctx) RequestFrame() {
	if c == nil || c.v == nil || c.v.detached.Load() {
		return
	}
	if c.curScope == 0 {
		c.v.RequestFrame()
		return
	}
	v := c.v
	v.nextFrameMu.Lock()
	if !slices.Contains(v.nextFrameScopes, c.curScope) {
		v.nextFrameScopes = append(v.nextFrameScopes, c.curScope)
	}
	v.hasNextFrame.Store(true)
	v.nextFrameMu.Unlock()
	if v.surf != nil {
		v.surf.RequestWake()
	}
}

func (v *View) registerDrivenChan(ch rt.ChannelID, sc ScopeID, curVal float32) {
	if v == nil || !ch.Valid() || sc == 0 {
		return
	}
	v.drivenMu.Lock()
	for i := range v.drivenChans {
		if v.drivenChans[i].ch == ch && v.drivenChans[i].scope == sc {
			v.drivenChans[i].lastVal = curVal
			v.drivenMu.Unlock()
			return
		}
	}
	v.drivenChans = append(v.drivenChans, drivenChanEntry{ch: ch, scope: sc, lastVal: curVal})
	v.drivenMu.Unlock()
}

func (v *View) unregisterDrivenChan(ch rt.ChannelID) {
	if v == nil || !ch.Valid() {
		return
	}
	v.drivenMu.Lock()
	out := v.drivenChans[:0]
	for _, e := range v.drivenChans {
		if e.ch != ch {
			out = append(out, e)
		}
	}
	v.drivenChans = out
	v.drivenMu.Unlock()
}

func (v *View) promoteVSyncScopes() bool {
	if v == nil {
		return false
	}
	var promotedRoot bool
	var promotedScopes [16]ScopeID
	pSlice := promotedScopes[:0]

	if v.hasNextFrame.Swap(false) {
		v.nextFrameMu.Lock()
		if v.nextFrameRoot {
			promotedRoot = true
			v.nextFrameRoot = false
		}
		if len(v.nextFrameScopes) > 0 {
			pSlice = append(pSlice, v.nextFrameScopes...)
			v.nextFrameScopes = v.nextFrameScopes[:0]
		}
		v.nextFrameMu.Unlock()
	}

	if v.surf != nil && v.surf.ChannelBank() != nil {
		bank := v.surf.ChannelBank()
		v.drivenMu.Lock()
		out := v.drivenChans[:0]
		for _, e := range v.drivenChans {
			val, ok := bank.Value(e.ch)
			if !ok {
				continue
			}
			if !almostEqual32(val, e.lastVal) {
				e.lastVal = val
				if !slices.Contains(pSlice, e.scope) {
					pSlice = append(pSlice, e.scope)
				}
			}
			out = append(out, e)
		}
		v.drivenChans = out
		v.drivenMu.Unlock()
	}

	if !promotedRoot && len(pSlice) == 0 {
		return false
	}
	if promotedRoot && !slices.Contains(pSlice, ScopeID(1)) {
		pSlice = append(pSlice, ScopeID(1))
	}
	v.dirtyMu.Lock()
	v.asyncDirtyScopes = append(v.asyncDirtyScopes, pSlice...)
	v.dirtyMu.Unlock()
	v.needsBuild.Store(true)
	return true
}

// RebuildFrame drains pending Posts/scopes, rebuilds dirty scopes, solves layout,
// encodes a fresh FrameSnapshot, and publishes it wait-free to L1 rt.Surface.
func (v *View) RebuildFrame() {
	if v == nil || v.detached.Load() {
		return
	}
	v.enterFramePass()
	defer v.exitFramePass()
	v.drainPosts()
	v.drainAsyncDirtyScopes()
	needBuild := v.needsBuild.Swap(false)
	needEmit := v.needsEmit.Swap(false)
	didBuild := false
	if !v.builtOnce.Load() || needBuild || len(v.dirtyScopes) > 0 {
		v.buildDirty()
		didBuild = true
	}
	if didBuild || v.needsLayout.Load() || v.viewportResized || len(v.dirtyBoundaries) > 0 || len(v.rebuiltScopes) > 0 {
		v.layoutPass()
		v.reconcileFocusState()
		v.flushPendingFocus()
		v.resolvePendingFocusAndScroll()
		v.emitSnapshot()
		v.syncPostFrameLifecycle()
		return
	}
	if needEmit {
		v.reconcileFocusState()
		v.flushPendingFocus()
		v.resolvePendingFocusAndScroll()
		v.emitSnapshot()
		v.syncPostFrameLifecycle()
	}
}

func (v *View) syncPostFrameLifecycle() {
	if v == nil || v.detached.Load() {
		return
	}
	v.syncDropFormats()
	v.syncNodeAnchors()
	v.refreshLayoutHover(v.lastPointerX, v.lastPointerY)
	v.notifyScrollOffsets()
}

func (v *View) notifyScrollOffsets() {
	if len(v.scrolls) == 0 {
		return
	}
	type scrollCB struct {
		fn   func(float32, float32)
		x, y float32
	}
	var cbs [4]scrollCB
	toCall := cbs[:0]
	for id, sn := range v.scrolls {
		if sn == nil || sn.opts.OnOffset == nil || !v.nodeAlive(id) {
			continue
		}
		sx, sy := v.scrollOffsetForLayout(id)
		if !sn.notifiedOnce || sx != sn.lastNotifiedX || sy != sn.lastNotifiedY {
			sn.notifiedOnce = true
			sn.lastNotifiedX = sx
			sn.lastNotifiedY = sy
			toCall = append(toCall, scrollCB{fn: sn.opts.OnOffset, x: sx, y: sy})
		}
	}
	for _, cb := range toCall {
		cb.fn(cb.x, cb.y)
	}
}

func (v *View) onAttach() {
	if v == nil || v.detached.Load() {
		return
	}
	if v.asyncL2.Load() {
		v.armTimerScheduler()
		v.wakeL2()
		return
	}
	v.RebuildFrame()
	if v.surf != nil && v.surf.HasConn() && !v.opts.SyncL2 {
		v.startAsyncL2()
	}
	v.armTimerScheduler()
}

func (v *View) startAsyncL2() {
	if v == nil || v.detached.Load() {
		return
	}
	v.l2LifecycleMu.Lock()
	if v.detached.Load() || v.asyncL2.Load() {
		v.l2LifecycleMu.Unlock()
		return
	}
	wakeCh := make(chan struct{}, 1)
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	v.l2WakeCh = wakeCh
	v.l2StopCh = stopCh
	v.l2DoneCh = doneCh
	v.asyncL2.Store(true)
	go v.runAsyncL2(wakeCh, stopCh, doneCh)
	v.l2LifecycleMu.Unlock()
}

func (v *View) wakeL2() {
	if v == nil || !v.asyncL2.Load() {
		return
	}
	v.l2LifecycleMu.Lock()
	ch := v.l2WakeCh
	active := v.asyncL2.Load() && ch != nil
	v.l2LifecycleMu.Unlock()
	if !active {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (v *View) runAsyncL2(wakeCh <-chan struct{}, stopCh <-chan struct{}, doneCh chan struct{}) {
	defer close(doneCh)
	for {
		select {
		case <-stopCh:
			return
		case <-wakeCh:
		}
		if v.detached.Load() {
			return
		}
		v.drainSurfaceEvents()
		v.notifyViewportAndScaleScopes()
		v.drainPosts()
		if !v.builtOnce.Load() || v.needsBuild.Load() || v.needsLayout.Load() || v.needsEmit.Load() || v.hasAsyncDirtyScopes() {
			v.RebuildFrame()
		}
	}
}

// StepFrame drives one frame tick (L2 rebuild if dirty in sync mode + L1 compositor step).
func (v *View) StepFrame(dt, now time.Duration) (bool, error) {
	if v == nil || v.detached.Load() {
		return false, nil
	}
	v.timersMu.Lock()
	if now > v.vNow {
		v.vNow = now
	}
	v.timersMu.Unlock()
	if ns := now.Nanoseconds(); ns > v.frameNow.Load() {
		v.frameNow.Store(ns)
	}
	if v.asyncL2.Load() {
		if v.surf != nil && !v.surf.HasConn() {
			v.advanceTimers(now)
		}
		rendered, err := v.surf.StepFrame(dt, now)
		promoted := v.promoteVSyncScopes()
		if promoted || v.surf.HasPendingL2Signals() || v.needsBuild.Load() || v.needsLayout.Load() || v.needsEmit.Load() || v.hasAsyncDirtyScopes() {
			v.wakeL2()
		}
		return rendered, err
	}
	if v.surf != nil && !v.surf.HasConn() {
		v.advanceTimers(now)
	} else {
		v.advanceTimers(v.Now())
	}
	v.promoteVSyncScopes()
	v.notifyViewportAndScaleScopes()
	v.drainPosts()
	if !v.builtOnce.Load() || v.needsBuild.Load() || v.needsLayout.Load() || v.needsEmit.Load() || v.hasAsyncDirtyScopes() {
		v.RebuildFrame()
	}
	rendered, err := v.surf.StepFrame(dt, now)
	v.drainSurfaceEvents()
	return rendered, err
}

// DispatchEvent handles host input.SurfaceEvents cleanly (isolated L1 path when AsyncL2 is active).
func (v *View) DispatchEvent(ev input.SurfaceEvent) input.EventOutcome {
	if v == nil || v.detached.Load() {
		return input.OutcomeIgnored
	}
	now := v.Now()
	if ev.Kind == input.SurfaceFrame {
		if ev.Paced && v.surf != nil && !v.surf.ReadyForPacedFrame() {
			return input.OutcomeDeferred
		}
		if wall := time.Since(v.baseTime); wall > now && (v.surf == nil || v.surf.HasConn()) {
			now = wall
		}
		dt := 8333 * time.Microsecond
		if prev := v.lastFrameNS.Swap(now.Nanoseconds()); prev > 0 {
			dt = min(max(now-time.Duration(prev), time.Millisecond), 33*time.Millisecond)
		}
		if _, err := v.StepFrame(dt, now); ev.Paced && errors.Is(err, gpu.ErrFrameSkipped) {
			return input.OutcomeDeferred
		}
		return input.OutcomeHandled
	}
	out := v.surf.HandleEvent(ev, now)
	if v.asyncL2.Load() {
		v.wakeL2()
	} else {
		v.drainSurfaceEvents()
	}
	return out
}

func (v *View) drainSurfaceEvents() {
	if v.surf == nil {
		return
	}
	v.eventScratch = v.eventScratch[:0]
	v.surfEventScratch = v.surf.DrainEvents(v.surfEventScratch[:0])
	for _, e := range v.surfEventScratch {
		v.handleL1Event(e)
	}
	clear(v.surfEventScratch)
	v.surfEventScratch = v.surfEventScratch[:0]
	v.vpNeedScratch = v.surf.DrainViewportNeeds(v.vpNeedScratch[:0])
	for _, need := range v.vpNeedScratch {
		v.onViewportNeed(need)
	}
	v.vpNeedScratch = v.vpNeedScratch[:0]
}

func (v *View) markBuildDirty() {
	v.needsBuild.Store(true)
	v.wakeL2()
	if v.surf != nil && !v.asyncL2.Load() {
		v.surf.RequestWake()
	}
}

func (v *View) markLayoutDirty() {
	v.needsLayout.Store(true)
	v.wakeL2()
	if v.surf != nil && !v.asyncL2.Load() {
		v.surf.RequestWake()
	}
}

func (v *View) markEmitDirty() {
	v.needsEmit.Store(true)
	v.wakeL2()
	if v.surf != nil && !v.asyncL2.Load() {
		v.surf.RequestWake()
	}
}

// Post schedules fn onto the UI actor (AsyncL2 owner goroutine when enabled, else UI frame queue).
func (v *View) Post(fn func()) {
	if v == nil || fn == nil || v.detached.Load() {
		return
	}
	v.postMu.Lock()
	v.postQueue = append(v.postQueue, fn)
	v.postMu.Unlock()
	if v.asyncL2.Load() {
		v.wakeL2()
	} else if v.surf != nil {
		v.surf.RequestWake()
	}
}

func (v *View) drainPosts() {
	v.postMu.Lock()
	if len(v.postQueue) == 0 {
		v.postMu.Unlock()
		return
	}
	q := append(([]func())(nil), v.postQueue...)
	v.postQueue = v.postQueue[:0]
	v.postMu.Unlock()
	for _, fn := range q {
		fn()
	}
}

// Detach unmounts all scopes, cancels running ui.Tasks, and releases L1 channels.
func (v *View) Detach() {
	if v == nil || v.detached.Swap(true) {
		return
	}
	if v.devParamUnsub != nil {
		v.devParamUnsub()
		v.devParamUnsub = nil
	}
	v.stopTimers()
	v.taskMu.Lock()
	taskCancel := v.taskCancel
	v.taskCancel = nil
	v.taskMu.Unlock()
	if taskCancel != nil {
		taskCancel()
	}
	v.l2LifecycleMu.Lock()
	wasAsync := v.asyncL2.Swap(false)
	stopCh, doneCh := v.l2StopCh, v.l2DoneCh
	v.l2WakeCh, v.l2StopCh, v.l2DoneCh = nil, nil, nil
	v.l2LifecycleMu.Unlock()
	if wasAsync && stopCh != nil {
		close(stopCh)
		if doneCh != nil {
			<-doneCh
		}
	}
	if v.rootNode != 0 {
		v.freeSubtree(v.rootNode)
		v.rootNode = 0
	}
	v.clearAllNodeAnchors()
	v.inputAuxState = viewInputAux{}
	v.detachDev()
	clear(v.onLayoutMemos)
}

// WaitTasks blocks until all ui.Task goroutines exit or ctx ends.
func (v *View) WaitTasks(ctx context.Context) error {
	if v == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		v.taskMu.Lock()
		if v.activeTaskCount == 0 {
			v.taskMu.Unlock()
			return nil
		}
		ch := v.taskIdleCh
		if ch == nil {
			ch = make(chan struct{})
			v.taskIdleCh = ch
		}
		v.taskMu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (v *View) launchTaskMeta(fn func(context.Context), meta taskLaunchMeta) (context.CancelFunc, uint64) {
	if v == nil || fn == nil {
		return nil, 0
	}
	v.taskMu.Lock()
	if v.detached.Load() || v.opts.DisableTasks {
		v.taskMu.Unlock()
		return nil, 0
	}
	if v.taskCtx == nil {
		base := v.opts.Context
		if base == nil {
			base = context.Background()
		}
		v.taskCtx, v.taskCancel = context.WithCancel(base)
	}
	ctx, cancel := context.WithCancel(v.taskCtx)
	v.activeTaskCount++
	v.activeTasks.Store(int64(v.activeTaskCount))
	v.taskNextID++
	id := v.taskNextID
	v.taskMu.Unlock()
	if v.dev != nil && meta.tracked {
		v.recordTaskStart(id, meta)
	}
	go func() {
		defer func() {
			cancel()
			if v.dev != nil {
				v.recordTaskEnd(id, "completed")
			}
			v.taskMu.Lock()
			v.activeTaskCount--
			v.activeTasks.Store(int64(v.activeTaskCount))
			if v.activeTaskCount == 0 && v.taskIdleCh != nil {
				close(v.taskIdleCh)
				v.taskIdleCh = nil
			}
			v.taskMu.Unlock()
		}()
		fn(ctx)
	}()
	return cancel, id
}

func (v *View) cancelTaskWithReason(id uint64, cancel context.CancelFunc, reason string) {
	if cancel != nil {
		cancel()
	}
	if v != nil && v.dev != nil {
		v.recordTaskEnd(id, reason)
	}
}

func (v *View) onEnvChanged(env input.Env, mask input.EnvMask) {
	if v == nil || v.detached.Load() {
		return
	}
	if v.builtOnce.Load() && mask&(input.EnvDark|input.EnvPreferences|input.EnvUIFont|input.EnvRightToLeft|input.EnvAccessibility|input.EnvScale|input.EnvActive|input.EnvOccluded) != 0 {
		v.enqueueDirtyScope(1)
	}
}

func (v *View) textScale() float32 {
	if v == nil || v.surf == nil || (v.opts.RespectTextScale != nil && !*v.opts.RespectTextScale) {
		return 1
	}
	ts := v.surf.Env().Preferences.TextScale
	if ts <= 0 {
		return 1
	}
	return float32(min(max(ts, 0.5), 3.0))
}

func allocScopedExpr[T any](v *View, sc ScopeID, fallback *[]T, slotFn func(*scopeSlot) *[]T, e T) uint32 {
	if v != nil && sc > 0 && uint32(sc) < (1<<18) && int(sc) < len(v.scopes) {
		sl := slotFn(&v.scopes[sc])
		if len(*sl) < 0x3FFF {
			*sl = append(*sl, e)
			return (uint32(sc) << 14) | uint32(len(*sl))
		}
	}
	*fallback = append(*fallback, e)
	return uint32(len(*fallback))
}
func scopedExprAt[T any](v *View, fallback []T, slotFn func(*scopeSlot) *[]T, h uint32) (T, bool) {
	var zero T
	idx := int(h & 0x3FFF)
	if idx == 0 {
		return zero, false
	}
	if sc := ScopeID(h >> 14); sc != 0 {
		if v == nil || int(sc) >= len(v.scopes) {
			return zero, false
		}
		sl := *slotFn(&v.scopes[sc])
		if idx > len(sl) {
			return zero, false
		}
		return sl[idx-1], true
	}
	if idx > len(fallback) {
		return zero, false
	}
	return fallback[idx-1], true
}
func scopeColorBuf(ss *scopeSlot) *[]colorExpr { return &ss.colorScratch }
func scopeFloatBuf(ss *scopeSlot) *[]floatExpr { return &ss.floatScratch }
func (c *Ctx) allocColorExpr(e colorExpr) uint32 {
	return allocScopedExpr(c.v, c.curScope, &c.colorScratch, scopeColorBuf, e)
}
func (c *Ctx) colorExprAt(h uint32) (colorExpr, bool) {
	return scopedExprAt(c.v, c.colorScratch, scopeColorBuf, h)
}
func (c *Ctx) allocFloatExpr(e floatExpr) uint32 {
	return allocScopedExpr(c.v, c.curScope, &c.floatScratch, scopeFloatBuf, e)
}
func (c *Ctx) floatExprAt(h uint32) (floatExpr, bool) {
	return scopedExprAt(c.v, c.floatScratch, scopeFloatBuf, h)
}

func (v *View) enterFramePass() {
	v.framePassDepth++
	if v.framePassDepth == 1 {
		v.flushTextLeaves()
	}
}

func (v *View) exitFramePass() {
	if v.framePassDepth > 0 {
		v.framePassDepth--
	}
}
func (v *View) adjustNegZParent(parent NodeID, inc bool) {
	if v.negZParents == nil {
		v.negZParents = make(map[NodeID]uint32, 4)
	}
	if inc {
		v.hdr(parent).SparseMask |= sparseNegZParent
		v.negZParents[parent]++
	} else if c := v.negZParents[parent]; c <= 1 {
		v.hdr(parent).SparseMask &^= sparseNegZParent
		delete(v.negZParents, parent)
	} else {
		v.negZParents[parent] = c - 1
	}
}
func (v *View) resolvePendingFocusAndScroll() {
	if v.pendingFocus.pending && v.pendingFocus.ref != nil {
		if id := v.pendingFocus.ref.nodeID(); id != 0 && v.isNodeFocusable(id) {
			v.setFocusedNode(id, v.pendingFocus.opts, !v.pendingFocus.opts.Quiet)
		}
		v.pendingFocus.pending = false
	}
	for _, ps := range v.pendingScrolls {
		if ps.ref != nil {
			if id := ps.ref.nodeID(); id != 0 {
				v.execScrollIntoViewID(id, ps.opts)
			}
		}
	}
	v.pendingScrolls = v.pendingScrolls[:0]
}
func (v *View) rebuildDirtyScopesInPlace() bool {
	v.drainAsyncDirtyScopes()
	if len(v.dirtyScopes) == 0 && !v.needsBuild.Load() {
		return false
	}
	v.needsBuild.Store(false)
	v.buildDirty()
	return true
}
func (v *View) nodeBoundsAndVisible(id NodeID) (geom.RectF, geom.RectF) {
	if id == 0 || int(id) >= v.nodeLen() {
		return geom.RectF{}, geom.RectF{}
	}
	b := v.box(id)
	return geom.RectF{X: float64(b.AbsX), Y: float64(b.AbsY), W: float64(b.Rect[2]), H: float64(b.Rect[3])}, b.Visible
}
func (v *View) setNodeLeafUnsub(id NodeID, key uint8, fn func(*View)) {
	if v == nil || id == 0 {
		return
	}
	list := v.nodeLeafUnsubs[id]
	for i := range list {
		if list[i].key == key {
			if list[i].fn != nil {
				list[i].fn(v)
			}
			if fn == nil {
				list = append(list[:i], list[i+1:]...)
				if len(list) == 0 {
					delete(v.nodeLeafUnsubs, id)
				} else {
					v.nodeLeafUnsubs[id] = list
				}
			} else {
				list[i].fn = fn
			}
			return
		}
	}
	if fn == nil {
		return
	}
	if v.nodeLeafUnsubs == nil {
		v.nodeLeafUnsubs = make(map[NodeID][]nodeLeafUnsub, 16)
	}
	v.nodeLeafUnsubs[id] = append(list, nodeLeafUnsub{key: key, fn: fn})
}

func (v *View) registerSettleCallback(ch rt.ChannelID, sc ScopeID, fn func()) {
	if v == nil || !ch.Valid() || fn == nil {
		return
	}
	if v.settleCallbacks == nil {
		v.settleCallbacks = make(map[rt.ChannelID]settleCallbackEntry, 8)
	}
	v.settleCBSeq++
	v.settleCallbacks[ch] = settleCallbackEntry{seq: v.settleCBSeq, scope: sc, fn: fn}
}

func (v *View) clearSettleCallback(ch rt.ChannelID) {
	if v != nil && ch.Valid() && v.settleCallbacks != nil {
		delete(v.settleCallbacks, ch)
	}
}

func (v *View) triggerSettleCallback(ch rt.ChannelID) {
	if v == nil || !ch.Valid() || len(v.settleCallbacks) == 0 {
		return
	}
	ent, ok := v.settleCallbacks[ch]
	if !ok {
		return
	}
	delete(v.settleCallbacks, ch)
	if ent.fn != nil {
		ent.fn()
	}
}

func (v *View) releaseScrollNodeChannels(id NodeID) {
	if v == nil || id == 0 {
		return
	}
	sn := v.scrolls[id]
	if sn == nil || sn.state != nil {
		return
	}
	if v.surf != nil {
		if sn.chX.Valid() {
			v.surf.ReleaseChannel(sn.chX)
		}
		if sn.chY.Valid() {
			v.surf.ReleaseChannel(sn.chY)
		}
	}
	sn.chX, sn.chY = 0, 0
}

func (v *View) hasExitingAncestor(id NodeID) bool {
	for cur := id; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		if v.hdr(cur).Flags&nodeFlagExiting != 0 {
			return true
		}
	}
	return false
}

func (v *View) detachNodeLeaves(id NodeID) {
	if v == nil || id == 0 || len(v.nodeLeafUnsubs) == 0 {
		return
	}
	list := v.nodeLeafUnsubs[id]
	if len(list) == 0 {
		return
	}
	delete(v.nodeLeafUnsubs, id)
	for i := range list {
		if list[i].fn != nil {
			list[i].fn(v)
		}
	}
}

func (v *View) enqueueColorLeaf(id NodeID, gen uint32, isBg bool, val Color) {
	if v == nil || v.detached.Load() || id == 0 {
		return
	}
	v.leafMu.Lock()
	coalesced := false
	for i := range v.pendingColorLeaves {
		p := &v.pendingColorLeaves[i]
		if p.id == id && p.gen == gen && p.isBg == isBg {
			p.val = val
			coalesced = true
			break
		}
	}
	if !coalesced {
		v.pendingColorLeaves = append(v.pendingColorLeaves, pendingColorLeaf{id: id, gen: gen, isBg: isBg, val: val})
	}
	v.leafMu.Unlock()
	v.markEmitDirty()
}

func (v *View) enqueueScalarLeaf(_ uint64, _ float32) { v.markLayoutDirty() }

func (v *View) enqueueTextLeaf(id NodeID, gen uint32, val string) {
	if v == nil || v.detached.Load() || id == 0 {
		return
	}
	v.leafMu.Lock()
	coalesced := false
	for i := range v.pendingTextLeaves {
		p := &v.pendingTextLeaves[i]
		if p.id == id && p.gen == gen {
			p.val = val
			coalesced = true
			break
		}
	}
	if !coalesced {
		v.pendingTextLeaves = append(v.pendingTextLeaves, pendingTextLeaf{id: id, gen: gen, val: val})
	}
	v.leafMu.Unlock()
	v.markLayoutDirty()
}

func (v *View) flushTextLeaves() {
	if v == nil || v.detached.Load() {
		return
	}
	v.leafMu.Lock()
	v.flushTextScratch = append(v.flushTextScratch[:0], v.pendingTextLeaves...)
	clear(v.pendingTextLeaves)
	v.pendingTextLeaves = v.pendingTextLeaves[:0]
	v.flushColorScratch = append(v.flushColorScratch[:0], v.pendingColorLeaves...)
	v.pendingColorLeaves = v.pendingColorLeaves[:0]
	v.flushDrawScratch = append(v.flushDrawScratch[:0], v.pendingDrawLeaves...)
	v.pendingDrawLeaves = v.pendingDrawLeaves[:0]
	v.leafMu.Unlock()

	for _, t := range v.flushTextScratch {
		if v.resolveLiveNode(uint64(t.id), t.gen) != t.id {
			continue
		}
		if tx := v.nodeText(t.id); tx != nil {
			tx.str, tx.dirty = t.val, true
			v.markNodeDirty(t.id, nodeDirtyLayout)
			v.needsLayout.Store(true)
		}
	}
	for _, c := range v.flushColorScratch {
		if v.resolveLiveNode(uint64(c.id), c.gen) != c.id {
			continue
		}
		vis := v.vis(c.id)
		if c.isBg {
			vis.BgRGBA, vis.HasBg = c.val.Premul(), true
		} else {
			vis.FgRGBA, vis.HasFg = c.val.Premul(), true
		}
		v.markNodeDirty(c.id, nodeDirtySubtreeEmit)
	}
	for _, d := range v.flushDrawScratch {
		if v.resolveLiveNode(uint64(d.id), d.gen) != d.id {
			continue
		}
		v.markNodeDirty(d.id, nodeDirtySubtreeEmit)
	}
	clear(v.flushTextScratch)
	v.flushTextScratch = v.flushTextScratch[:0]
	v.flushColorScratch = v.flushColorScratch[:0]
	v.flushDrawScratch = v.flushDrawScratch[:0]
}
