package ui

import (
	"context"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	sysmenu "github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/sys/transfer"
)

// ViewOptions configures an L2 retained ui.View.
type ViewOptions struct {
	ReducedMotion *bool
	// RespectTextScale controls whether system accessibility TextScale multiplies
	// typography sizes during layout and rendering. Defaults to true when nil.
	RespectTextScale *bool
	// Context optionally supplies the parent context for all ui.Task goroutines
	// launched within this View. Defaults to context.Background() when nil.
	Context context.Context
	// DisableTasks suppresses spawning ui.Task goroutines (used by static
	// snapshot/parity renderers such as AuditParity).
	DisableTasks bool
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

	freeScopes                []ScopeID
	liveScopes                int
	liveTexts                 int
	gridTracks                []Track
	liveGrids                 int
	freeInteracts             []uint32
	accessNodes               []nodeAccess
	freeAccesses              []uint32
	dragSources               []DragSource
	freeDragSources           []uint32
	dropTargets               []DropTarget
	freeDropTargets           []uint32
	portalConfigs             []PortalOpts
	freePortalConfigs         []uint32
	textInputs                []TextInputOpts
	freeTextInputs            []uint32
	accessSync                *engine.AccessSync
	accessLiveGen             map[uint64]uint32
	accessWalkGen             uint32
	accessControlsBuf         []uint64
	accessDescribedBuf        []uint64
	accessErrMsgBuf           []uint64
	accessOrderBuf            [][]uint64
	onLayoutNodes             []NodeID
	scrollOffsetNodes         []NodeID
	layoutHoverCount          int
	layoutHoverNodes          []NodeID
	shortcutCaptureNodes      []NodeID
	dropTargetNodes           []NodeID
	eventPathBuf              []NodeID
	eventScratch              []InputEvent
	eventDepth                int
	hoverChain                []NodeID
	hoverChainDirty           bool
	nextHoverBuf              []NodeID
	prevHoverScratch          []NodeID
	pressedChain              []NodeID
	layoutHoverChain          []NodeID
	layoutHitScratch          []hit.Region
	lastPointerX              float32
	lastPointerY              float32
	hasPointerPos             bool
	suppressNextTextInput     bool
	imeActive                 bool
	imeNode                   NodeID
	imeLastPurpose            input.TextInputPurpose
	imeLastCaret              geom.RectF
	imeLastText               string
	imeLastStart              int
	imeLastEnd                int
	imeLastNoIM               bool
	imeLastClientGen          uint32
	imeLastCaretInWin         bool
	imeClientGen              uint32
	imeComp                   input.InputComposition
	imeAdapter                viewTextInputClient
	focusedNode               NodeID
	focusVisible              bool
	focusOrderScratch         []focusCandidate
	trapStack                 []focusTrapEntry
	portalStack               []portalEntry
	portalSeq                 uint32
	pendingFocus              pendingFocusReq
	dev                       *viewDevState
	pendingDrag               pendingDragReq
	activeDrag                activeDragSession
	dragSeq                   uint64
	dragEventScratch          DragEvent
	osDropTarget              NodeID
	dropFormatsDirty          bool
	dropFormatsScratch        []transfer.Format
	lastDropFormats           []transfer.Format
	negZParents               map[NodeID]uint32
	viewportScopes            []ScopeID
	scaleScopes               []ScopeID
	lastResizeVP              geom.RectF
	lastResizeScale           float32
	viewportResized           bool
	baseTime                  time.Time
	frameNow                  time.Duration
	frameReqMu                sync.Mutex
	inFramePass               bool
	nextFrameReq              bool
	frameReqScopes            []ScopeID
	drawReqKeys               []NodeKey
	asyncDrawReqKeys          []NodeKey
	drawReqRefs               []drawReqRef
	asyncDrawReqRefs          []drawReqRef
	scopeDrainBuf      []uint32
	scopeRunBuf        []ScopeID
	dirtyScopes        []ScopeID
	rebuiltScopes      []ScopeID
	dirtyBoundaries    []NodeID
	dirtyCommitNodes   []NodeID
	layoutChildScratch []layoutChildItem
	unmountHitBatch    bool
	unmountHitIDs      []NodeID
	unmountHitBits     []uint64
	layoutScratchHint  int

	subLayoutNodes      uint32
	subCommitNodes      uint32
	subTextShapesCold   uint32
	subTextShapeNS      int64
	layoutLineScratch   []wrapLineItem
	gridTrackScratch    []gridTrackState
	gridItemScratch     []gridItemState
	gridOccScratch      []uint64
	customChildScratch  []NodeID
	onLayoutScratch     []NodeID
	scrollOffsetScratch []NodeID
	layoutGen           uint32
	onLayoutGen         uint64
	lastLayoutW         float32
	lastLayoutH         float32
	lastCommitScale     float32
	lastTextScale       float32
	scopeLocalDirty     bool
	fullLayoutNeeded    bool
	dirtyCommitOverflow bool

	// Goroutine-safe coalesced leaf queues drained on the main thread in OnLayout / OnCommit.
	pendingMu        sync.Mutex
	txtDrainBuf      []uint64

	taskMu          sync.Mutex
	taskCtx         context.Context
	taskCancel      context.CancelFunc
	activeTaskCount int
	activeTasks     atomic.Int64
	taskIdleCh      chan struct{}
	taskNextID      uint64
	taskActiveRecs  map[uint64]*devTaskRecord
	taskHistory     []devTaskRecord
	taskStartedTot  uint64
	taskDoneTot     uint64
	taskCancelTot   uint64
	taskRestartTot  uint64
}

const maxDevTaskHistory = 64

type devTaskRecord struct {
	id           uint64
	scopeID      ScopeID
	nodeID       NodeID
	slotKey      uint64
	key          string
	keyType      string
	callsite     string
	startedAtNS  int64
	canceledAtNS int64
	endedAtNS    int64
	cancelReason string
	status       string
	restarts     uint32
	leakTimer    *time.Timer
}

type taskLaunchMeta struct {
	scopeID  ScopeID
	nodeID   NodeID
	slotKey  uint64
	key      string
	keyType  string
	callsite string
	restarts uint32
	tracked  bool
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


type textStyleCacheSlot struct {
	entry    textStyleEntry
	plainKey [2]uint64
	idx      uint32
	isPlain  bool
}

func packPlainTextStyleKey(s text.Style, o TextOpts) ([2]uint64, bool) {
	if (s.Family != "" && s.Family != "system-ui") ||
		s.Features != "" || s.Lang != "" || o.Ellipsis != "" || o.Spans != "" ||
		s.LetterSpacing != 0 || s.TabSize != 0 || o.Indent != 0 ||
		uint(s.Weight) > 1023 || uint(o.MaxLines) > 255 {
		return [2]uint64{}, false
	}
	k0 := uint64(math.Float32bits(s.Size)) | (uint64(math.Float32bits(s.LineHeight)) << 32)
	var flags uint64
	if s.Italic {
		flags |= 1 << 0
	}
	if o.NoWrap {
		flags |= 1 << 1
	}
	if o.NoBreakWords {
		flags |= 1 << 2
	}
	if o.Justify {
		flags |= 1 << 3
	}
	if o.Balance {
		flags |= 1 << 4
	}
	if o.Pretty {
		flags |= 1 << 5
	}
	if s.Family == "system-ui" {
		flags |= 1 << 6
	}
	k1 := uint64(uint16(s.Weight)) |
		(uint64(uint8(o.MaxLines)) << 16) |
		(uint64(uint8(o.Align)) << 24) |
		(uint64(uint8(o.Truncate)) << 32) |
		(flags << 40)
	return [2]uint64{k0, k1}, true
}

func (v *View) internTextStyle(s text.Style, o TextOpts) uint32 {
	if pk, ok := packPlainTextStyleKey(s, o); ok {
		if pk[0] == 0 && pk[1] == 0 {
			return 0
		}
		h := uint32(pk[0]) ^ uint32(pk[0]>>32)*0x9e3779b1 ^ uint32(pk[1])*0x85ebca77 ^ uint32(pk[1]>>32)*0xc2b2ae3d
		b := &v.textStyleCache[(h^(h>>6))&63]
		if b[0].idx != 0 && b[0].isPlain && b[0].plainKey == pk {
			return b[0].idx
		}
		if b[1].idx != 0 && b[1].isPlain && b[1].plainKey == pk {
			b[0], b[1] = b[1], b[0]
			return b[0].idx
		}
		if idx, found := v.plainTextStyleIndex[pk]; found {
			b[1] = b[0]
			b[0] = textStyleCacheSlot{plainKey: pk, idx: idx, isPlain: true}
			return idx
		}
		e := textStyleEntry{style: s, opts: o}
		idx := uint32(len(v.textStyles))
		v.textStyles = append(v.textStyles, e)
		if v.plainTextStyleIndex == nil {
			v.plainTextStyleIndex = make(map[[2]uint64]uint32, 32)
		}
		v.plainTextStyleIndex[pk] = idx
		b[1] = b[0]
		b[0] = textStyleCacheSlot{plainKey: pk, idx: idx, isPlain: true}
		return idx
	}
	e := textStyleEntry{style: s, opts: o}
	h := math.Float32bits(s.Size) ^ uint32(s.Weight)*0x9e3779b1 ^ uint32(len(s.Family))*0x85ebca77 ^
		uint32(o.MaxLines)*0xc2b2ae3d ^ uint32(len(o.Ellipsis))*0x27d4eb2f ^ uint32(o.Align)<<8
	if s.Italic {
		h ^= 0x10001
	}
	if o.NoWrap {
		h ^= 0x20002
	}
	b := &v.textStyleCache[(h^(h>>6))&63]
	if b[0].idx != 0 && !b[0].isPlain && b[0].entry == e {
		return b[0].idx
	}
	if b[1].idx != 0 && !b[1].isPlain && b[1].entry == e {
		b[0], b[1] = b[1], b[0]
		return b[0].idx
	}
	if idx, ok := v.textStyleIndex[e]; ok {
		b[1] = b[0]
		b[0] = textStyleCacheSlot{entry: e, idx: idx}
		return idx
	}
	idx := uint32(len(v.textStyles))
	v.textStyles = append(v.textStyles, e)
	if v.textStyleIndex == nil {
		v.textStyleIndex = make(map[textStyleEntry]uint32, 32)
	}
	v.textStyleIndex[e] = idx
	b[1] = b[0]
	b[0] = textStyleCacheSlot{entry: e, idx: idx}
	return idx
}

	if int(ct.styleIdx) < len(v.textStyles) {
		return v.textStyles[ct.styleIdx]
	}
	return textStyleEntry{}
}

	if ct.styleIdx == 0 {
		nextIdx := v.internTextStyle(s, TextOpts{})
		if nextIdx == 0 {
			return false
		}
		ct.styleIdx = nextIdx
		return true
	}
	cur := v.textStyleEntry(ct)
	if cur.style == s {
		return false
	}
	nextIdx := v.internTextStyle(s, cur.opts)
	if ct.styleIdx == nextIdx {
		return false
	}
	ct.styleIdx = nextIdx
	return true
}

	n.setTextTruncates(o.Truncate != TruncateNone)
	cur := v.textStyleEntry(ct)
	if cur.opts == o {
		return false
	}
	nextIdx := v.internTextStyle(cur.style, o)
	if ct.styleIdx == nextIdx {
		return false
	}
	ct.styleIdx = nextIdx
	return true
}


// Ctx is passed synchronously during UI scope execution. Main thread only.
type Ctx struct {
	v                 *View
	curScope          ScopeID
	curParent         NodeID
	forceRebuild      bool
	buildFrames       []buildFrame
	oldSibScratch     []NodeID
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

// NewView constructs a View bound to rt and root builder function. Callers can pass
// v.Surface() or v.Content() directly into etch.WindowOptions.Content.
func NewView(rt *engine.Runtime, root func(*Ctx), opts ViewOptions) *View {
	v, _ := BindSurface(root, opts, func(cb engine.Callbacks) (*engine.Runtime, *engine.Surface, error) {
		return rt, engine.NewSurface(engine.SurfaceOptions{
			Runtime:   rt,
			Callbacks: cb,
		}), nil
	})
	return v
}

// BindSurface constructs a View and delegates Surface creation (given v's L1 Callbacks)
// to makeSurf. Intended for test harnesses such as ui/uitest.
func BindSurface(root func(*Ctx), opts ViewOptions, makeSurf func(engine.Callbacks) (*engine.Runtime, *engine.Surface, error)) (*View, error) {
	v := newViewCore(nil, root, opts)
	rt, surf, err := makeSurf(v.surfaceCallbacks())
	if err != nil {
		return nil, err
	}
	v.rt = rt
	v.surf = surf
	v.lastTextScale = v.textScale()
	v.hitOwner = v.surf.AllocHitOwner()
	if r := v.surf.Router(); r != nil {
		r.SetPolicy(hit.RouterPolicy{NoAutoFocusClear: true})
	}
	}
	v.surf.MarkDirty(input.DirtyTree)
	v.ctx.v = v
	v.attachDev()
	return v, nil
}

func newViewCore(rt *engine.Runtime, root func(*Ctx), opts ViewOptions) *View {
	v := &View{
		rt:                 rt,
		rootFn:             root,
		opts:               opts,
		baseTime:           time.Now(),
		accessNodes:        make([]nodeAccess, 1, 4),
		dragSources:        make([]DragSource, 1, 2),
		dropTargets:        make([]DropTarget, 1, 2),
		portalConfigs:      make([]PortalOpts, 1, 2),
		textInputs:         make([]TextInputOpts, 1, 2),
		textStyles:         make([]textStyleEntry, 1, 16),
		textStyleIndex:     make(map[textStyleEntry]uint32, 16),
		layoutChildScratch: make([]layoutChildItem, 0, 64),
		lastTextScale:      1,
	}
	v.ctx.v = v
	return v
}

func (v *View) surfaceCallbacks() engine.Callbacks {
	return engine.Callbacks{
		OnEvent:      v.onEvent,
		OnAnimate:    v.onAnimate,
		OnEnvChanged: v.onEnvChanged,
		OnResize:     v.onResize,
		OnBuild:      v.onBuild,
		OnLayout:     v.onLayout,
		OnCommit:     v.onCommit,
		OnFit:        v.onFit,
		OnAccess:     v.onAccess,
		OnResidency:  v.onResidency,
		OnDetach:     v.onSurfaceDetach,
	}
}

func (v *View) notifyResizeScopes(s *engine.Surface, scopes *[]ScopeID, check func(*scopeSlot) bool) {
	if len(*scopes) == 0 {
		return
	}
	write := 0
	for _, scID := range *scopes {
		if scID == 0 || int(scID) >= v.scopes.len() {
			continue
		}
		ss := v.scopes.at(int(scID))
		if !ss.alive || !check(ss) {
			continue
		}
		(*scopes)[write] = scID
		write++
		s.MarkScopeDirty(uint32(scID))
	}
	*scopes = (*scopes)[:write]
}

func (v *View) onResize(s *engine.Surface) {
	if v == nil || v.detached.Load() || !v.builtOnce || s == nil {
		return
	}
	vp := s.DIPViewport()
	sc := s.Scale()
	vpChanged := vp != v.lastResizeVP
	scaleChanged := sc != v.lastResizeScale
	if !vpChanged && !scaleChanged {
		return
	}
	v.lastResizeVP = vp
	v.lastResizeScale = sc
	if vpChanged {
		v.notifyResizeScopes(s, &v.viewportScopes, func(ss *scopeSlot) bool { return ss.readsViewport })
	}
	if scaleChanged {
		v.notifyResizeScopes(s, &v.scaleScopes, func(ss *scopeSlot) bool { return ss.readsScale })
	}
}

func (v *View) onEnvChanged(s *engine.Surface, env input.Env, mask input.EnvMask) {
	if v == nil || v.detached.Load() {
		return
	}
	}
	if mask&input.EnvAccessibility != 0 && v.builtOnce {
		if !env.AccessibilityOn && v.accessSync != nil && s != nil {
			v.accessSync.Flush(s)
			v.accessSync = nil
			v.accessLiveGen = nil
		} else if env.AccessibilityOn {
			v.surf.MarkScopeDirty(1)
		}
	}
	if mask&input.EnvRightToLeft != 0 {
				ct.invalidate()
			}
		}
		if s != nil {
			s.MarkDirty(input.DirtyLayout | input.DirtyPaint)
			if v.builtOnce {
				s.MarkScopeDirty(1)
			}
		}
	}
	if v.builtOnce && mask&(input.EnvDark|input.EnvPreferences|input.EnvUIFont|input.EnvFontRendering|
		input.EnvLocale|input.EnvRegion|input.EnvRightToLeft|input.EnvFocused|input.EnvActive|input.EnvVibrancy|input.EnvWideGamut|input.EnvTitleBar) != 0 {
		v.surf.MarkScopeDirty(1)
	}
}

func (v *View) textScale() float32 {
	if v == nil || v.surf == nil {
		return 1
	}
	if v.opts.RespectTextScale != nil && !*v.opts.RespectTextScale {
		return 1
	}
	ts := v.surf.Env().Preferences.TextScale
	if ts <= 0 {
		return 1
	}
	if ts < 0.5 {
		ts = 0.5
	} else if ts > 3.0 {
		ts = 3.0
	}
	return float32(ts)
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

// ActiveTasks returns the number of ui.Task goroutines currently running on v.
func (v *View) ActiveTasks() int {
	if v == nil {
		return 0
	}
	return int(v.activeTasks.Load())
}

// WaitTasks blocks until all ui.Task goroutines launched on v have exited or ctx ends.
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

func (v *View) launchTask(fn func(context.Context)) context.CancelFunc {
	cancel, _ := v.launchTaskMeta(fn, taskLaunchMeta{})
	return cancel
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

	var taskID uint64
	if meta.tracked {
		v.taskNextID++
		taskID = v.taskNextID
		v.taskStartedTot++
		if meta.restarts > 0 {
			v.taskRestartTot++
		}
		if v.taskActiveRecs == nil {
			v.taskActiveRecs = make(map[uint64]*devTaskRecord, 8)
		}
		v.taskActiveRecs[taskID] = &devTaskRecord{
			id:          taskID,
			scopeID:     meta.scopeID,
			nodeID:      meta.nodeID,
			slotKey:     meta.slotKey,
			key:         meta.key,
			keyType:     meta.keyType,
			callsite:    meta.callsite,
			startedAtNS: time.Now().UnixNano(),
			status:      "running",
			restarts:    meta.restarts,
		}
	}
	v.taskMu.Unlock()

	go func() {
		defer func() {
			cancel()
			v.taskMu.Lock()
			if taskID != 0 {
				if rec := v.taskActiveRecs[taskID]; rec != nil {
					if rec.leakTimer != nil {
						rec.leakTimer.Stop()
						rec.leakTimer = nil
					}
					delete(v.taskActiveRecs, taskID)
					now := time.Now().UnixNano()
					rec.endedAtNS = now
					if rec.canceledAtNS == 0 && ctx.Err() != nil {
						rec.canceledAtNS = now
						rec.cancelReason = "parent_ctx"
						rec.status = "canceled"
						v.taskCancelTot++
					} else if rec.canceledAtNS != 0 {
						rec.status = "canceled"
						v.taskCancelTot++
					} else {
						rec.status = "done"
						v.taskDoneTot++
					}
					v.taskHistory = append(v.taskHistory, *rec)
					if len(v.taskHistory) > maxDevTaskHistory {
						copy(v.taskHistory, v.taskHistory[len(v.taskHistory)-maxDevTaskHistory:])
						v.taskHistory = v.taskHistory[:maxDevTaskHistory]
					}
				}
			}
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
	return cancel, taskID
}

func (v *View) armTaskLeakTimerLocked(rec *devTaskRecord) {
	if v == nil || v.dev == nil || rec == nil || rec.leakTimer != nil {
		return
	}
	devState := v.dev
	id := rec.id
	key := rec.key
	reason := rec.cancelReason
	nodeID := rec.nodeID
	scopeID := rec.scopeID
	callsite := rec.callsite
	rec.leakTimer = time.AfterFunc(devTaskLeakThreshold, func() {
		v.taskMu.Lock()
		stillAlive := false
		if active, ok := v.taskActiveRecs[id]; ok && active.endedAtNS == 0 {
			stillAlive = true
		}
		v.taskMu.Unlock()
		if stillAlive {
			emitDevWarningToState(devState, "task_leak", "warning",
				fmt.Sprintf("task:%d:%s", scopeID, key),
				fmt.Sprintf("ui.Task(key=%s) ignored cancel (%s) for >%s", key, reason, devTaskLeakThreshold),
				"select on <-ctx.Done() inside ui.Task so canceled background work exits promptly",
				nodeID, scopeID, callsite)
		}
	})
}

func (v *View) cancelTaskWithReason(taskID uint64, cancel context.CancelFunc, reason string) {
	if v != nil && taskID != 0 {
		v.taskMu.Lock()
		if rec := v.taskActiveRecs[taskID]; rec != nil && rec.canceledAtNS == 0 {
			rec.canceledAtNS = time.Now().UnixNano()
			rec.cancelReason = reason
			rec.status = "canceling"
			v.armTaskLeakTimerLocked(rec)
		}
		v.taskMu.Unlock()
	}
	if cancel != nil {
		cancel()
	}
}

func (v *View) onSurfaceDetach(_ *engine.Surface) {
	if v == nil || v.detached.Swap(true) {
		return
	}
	v.taskMu.Lock()
	if len(v.taskActiveRecs) > 0 {
		now := time.Now().UnixNano()
		for _, rec := range v.taskActiveRecs {
			if rec.canceledAtNS == 0 {
				rec.canceledAtNS = now
				rec.cancelReason = "detach"
				rec.status = "canceling"
				v.armTaskLeakTimerLocked(rec)
			}
		}
	}
	taskCancel := v.taskCancel
	v.taskCancel = nil
	v.taskMu.Unlock()
	if taskCancel != nil {
		taskCancel()
	}
	if v.rootNode != 0 {
		v.freeSubtree(v.rootNode)
		v.rootNode = 0
	}
	if v.scopes.len() > 1 && v.scopes.at(1).alive {
		v.freeScope(1)
	}
	if v.surf != nil && v.hitOwner != 0 {
		if idx := v.surf.Hit(); idx != nil {
			idx.RemoveOwner(v.hitOwner)
		}
	}
	v.hoverChain = v.hoverChain[:0]
	v.hoverChainDirty = false
	v.pressedChain = v.pressedChain[:0]
	v.layoutHoverChain = v.layoutHoverChain[:0]
	v.focusedNode = 0
	v.focusVisible = false
	v.trapStack = v.trapStack[:0]
	v.portalStack = v.portalStack[:0]
	v.cancelActiveDrag(false)
	v.clearTextInputState()
	v.surf.SetShortcutCapture(false)
	v.hitSubtreeBits = v.hitSubtreeBits[:0]
	v.unmountHitBatch = false
	v.unmountHitIDs = v.unmountHitIDs[:0]
	clear(v.unmountHitBits)
	v.detachDev()
}

// Env returns the latest environment snapshot from the bound surface.
func (c *Ctx) Env() input.Env {
	if c == nil || c.v == nil || c.v.surf == nil {
		return input.Env{}
	}
	return c.v.surf.Env()
}

// TextScale returns the effective accessibility text scale multiplier (default 1.0),
// respecting ViewOptions.RespectTextScale.
func (c *Ctx) TextScale() float32 {
	if c == nil || c.v == nil {
		return 1
	}
	return c.v.textScale()
}

// HighContrast reports whether the host environment prefers high-contrast UI.
func (c *Ctx) HighContrast() bool {
	return c.Env().Preferences.HighContrast
}

// Viewport returns the logical DIP viewport rect and subscribes the active
// build scope so resizing the surface rebuilds it automatically.
func (c *Ctx) Viewport() geom.RectF {
	if c == nil || c.v == nil || c.v.surf == nil {
		return geom.RectF{}
	}
	if c.curScope != 0 && int(c.curScope) < c.v.scopes.len() {
		ss := c.v.scopes.at(int(c.curScope))
		if ss.alive && !ss.readsViewport {
			ss.readsViewport = true
			c.v.viewportScopes = appendUniqueScopeID(c.v.viewportScopes, c.curScope)
		}
	}
	return c.v.surf.DIPViewport()
}

// Scale returns the active DPI scale factor and subscribes the active build
// scope so backing scale changes rebuild it automatically.
func (c *Ctx) Scale() float32 {
	if c == nil || c.v == nil || c.v.surf == nil {
		return 1
	}
	if c.curScope != 0 && int(c.curScope) < c.v.scopes.len() {
		ss := c.v.scopes.at(int(c.curScope))
		if ss.alive && !ss.readsScale {
			ss.readsScale = true
			c.v.scaleScopes = appendUniqueScopeID(c.v.scaleScopes, c.curScope)
		}
	}
	return c.v.surf.Scale()
}

// PopupMenu displays a native OS popup menu at surface-local DIP coordinates (x, y).
// Returns false when no native popup menu host is attached.
func (c *Ctx) PopupMenu(m *sysmenu.Menu, x, y float32) bool {
	if c == nil || c.v == nil || c.v.surf == nil {
		return false
	}
	return c.v.surf.PopupMenu(m, float64(x), float64(y))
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

// View returns the hosting *ui.View for c.
func (c *Ctx) View() *View {
	if c == nil {
		return nil
	}
	return c.v
}

// FrameNow returns the active frame's deterministic clock timestamp on v's Surface,
// tracking virtual time in uitest as well as monotonic vsync time in live views.
func (v *View) FrameNow() time.Time {
	if v == nil {
		return time.Time{}
	}
	base := v.baseTime
	if base.IsZero() {
		return time.Unix(0, 0).Add(v.frameNow)
	}
	return base.Add(v.frameNow)
}

// Now returns the active frame's deterministic clock timestamp for c.
func (c *Ctx) Now() time.Time {
	if c == nil || c.v == nil {
		return time.Time{}
	}
	return c.v.FrameNow()
}

func (v *View) enterFramePass() {
	v.frameReqMu.Lock()
	v.inFramePass = true
	v.frameReqMu.Unlock()
}

func (v *View) exitFramePass() {
	v.frameReqMu.Lock()
	v.inFramePass = false
	v.frameReqMu.Unlock()
}

// RequestFrame schedules another build/commit frame for the root scope on the next
// vsync without triggering a rebuild within the current commit pass.
func (v *View) RequestFrame() {
	if v == nil || v.detached.Load() {
		return
	}
	v.frameReqMu.Lock()
	if !v.inFramePass {
		v.frameReqMu.Unlock()
		if v.surf != nil {
			v.surf.MarkScopeDirty(1)
			v.surf.MarkDirty(input.DirtyTree)
		}
		return
	}
	v.nextFrameReq = true
	v.frameReqScopes = appendUniqueScopeID(v.frameReqScopes, 1)
	v.frameReqMu.Unlock()
}

// RequestFrame schedules another build/commit frame for the enclosing scope on the
// next vsync tick.
func (c *Ctx) RequestFrame() {
	if c == nil || c.v == nil || c.v.detached.Load() {
		return
	}
	sc := c.curScope
	if sc == 0 {
		sc = 1
	}
	v := c.v
	v.frameReqMu.Lock()
	if !v.inFramePass {
		v.frameReqMu.Unlock()
		if v.surf != nil {
			v.surf.MarkScopeDirty(uint32(sc))
			v.surf.MarkDirty(input.DirtyTree)
		}
		return
	}
	v.nextFrameReq = true
	v.frameReqScopes = appendUniqueScopeID(v.frameReqScopes, sc)
	v.frameReqMu.Unlock()
}

func packSlotGen(idx, gen uint32) uint64 {
	return (uint64(gen) << 32) | uint64(idx)
}

func unpackSlotGen(v uint64) (idx, gen uint32) {
	return uint32(v), uint32(v >> 32)
}

func (c *Ctx) consumeSlotKey(domain byte) NodeKey {
	if len(c.buildFrames) == 0 {
		return derivePathSlotKey(uint64(c.curScope), domain, 1, false)
	}
	fr := &c.buildFrames[len(c.buildFrames)-1]
	var ord uint32
	switch domain {
	case 1:
		fr.useOrd++
		ord = fr.useOrd
	case 2:
		fr.motionOrd++
		ord = fr.motionOrd
	default:
	}
	return derivePathSlotKey(fr.pathHash, domain, ord, fr.keyDepth > 0)
}

func deriveDuplicateSlotKey(base NodeKey, occurrence uint32) NodeKey {
	h := fnvMixU32(fnvMixByte(uint64(base), 0xD0), occurrence)
	h &^= uint64(1) << 63
	if h == 0 {
		h = 1
	}
	return NodeKey(h)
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

func (c *Ctx) pushContextEntry(e contextEntry) {
	c.ctxStack = append(c.ctxStack, e)
	if c.isBuiltinEnvKey(e.keyID) {
		c.syncEnvCache()
	}
}

func (c *Ctx) popContextCount(count int) {
	n := len(c.ctxStack)
	if count <= 0 || n == 0 {
		return
	}
	if count > n {
		count = n
	}
	needSync := false
	for i := n - count; i < n; i++ {
		if c.isBuiltinEnvKey(c.ctxStack[i].keyID) {
			needSync = true
		}
		c.ctxStack[i] = contextEntry{}
	}
	c.ctxStack = c.ctxStack[:n-count]
	if needSync {
		c.syncEnvCache()
	}
}

func (c *Ctx) lookupContextEntry(keyID uint32) (contextEntry, bool) {
	for i := len(c.ctxStack) - 1; i >= 0; i-- {
		if c.ctxStack[i].keyID == keyID {
			return c.ctxStack[i], true
		}
	}
	return contextEntry{}, false
}

func (c *Ctx) recordContextRead(keyID uint32) {
	if c == nil || c.v == nil || keyID == 0 || c.curScope == 0 || int(c.curScope) >= c.v.scopes.len() {
		return
	}
	ss := c.v.scopes.at(int(c.curScope))
	if !containsUint32(ss.ctxReads, keyID) {
		ss.ctxReads = append(ss.ctxReads, keyID)
	}
	for pid := ss.parent; pid != 0 && int(pid) < c.v.scopes.len(); {
		pss := c.v.scopes.at(int(pid))
		if !containsUint32(pss.ctxSubtreeReads, keyID) {
			pss.ctxSubtreeReads = append(pss.ctxSubtreeReads, keyID)
		}
		pid = pss.parent
	}
}

func containsUint32(s []uint32, x uint32) bool {
	for _, v := range s {
		if v == x {
			return true
		}
	}
	return false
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

func resolveMotionSlot(c *Ctx, ss *scopeSlot, nk NodeKey, kind motion.TrackKind, allowSamePassReuse bool, callerSkip int) (NodeKey, int) {
	idx := findMotionSlot(ss, nk, kind)
	if idx >= 0 && ss.motions[idx].used && !allowSamePassReuse {
		if c.v.dev != nil {
			c.v.emitDevWarning("duplicate_motion_key", "warning",
				fmt.Sprintf("sc=%d:p=%d:k=%d", c.curScope, c.curParent, nk),
				fmt.Sprintf("duplicate motion key under parent #%d in scope %d — disambiguated to prevent track aliasing", c.curParent, c.curScope),
				"use distinct keys or wrap repeated items in ui.Scope / keyed container Body",
				c.curParent, c.curScope, captureCallerLoc(callerSkip))
		}
		for occ := uint32(1); ; occ++ {
			cand := deriveDuplicateSlotKey(nk, occ)
			i := findMotionSlot(ss, cand, kind)
			if i < 0 || !ss.motions[i].used {
				return cand, i
			}
		}
	}
	return nk, idx
}

func (c *Ctx) acquireSpring(initial, target float32, spec motion.SpringSpec) *motionSlot {
	ss := c.v.scopes.at(int(c.curScope))
		restVal = to
	}
	if idx >= 0 {
		ms := &ss.motions[idx]
		ms.used = true
		if val, ok := mot.Value(ms.track); ok {
			ms.curVal = val
		}
		if !runActive {
			if ms.tweenActive || !almostEqual32(ms.curVal, restVal) || mot.IsActive(ms.track) {
				mot.StopTween(ms.track, restVal)
			}
			ms.tweenActive = false
			ms.tweenFrom = from
			ms.target = to
			ms.tweenDuration = spec.Duration
			ms.tweenDelay = spec.Delay
			ms.tweenRepeat = int32(spec.Repeat)
			ms.tweenMaxFPS = spec.MaxFPS
			ms.tweenReverse = spec.Reverse
			ms.tweenCurve = spec.CurveKind
			ms.tweenCadence = spec.Cadence
			ms.tweenBezier = spec.Bezier
			ms.tweenResetKey = resetKey
			ms.curVal = restVal
			return ms
		}
		needRestart := !ms.tweenActive ||
			ms.tweenResetKey != resetKey ||
			!almostEqual32(ms.tweenFrom, from) ||
			!almostEqual32(ms.target, to) ||
			ms.tweenDuration != spec.Duration ||
			ms.tweenDelay != spec.Delay ||
			ms.tweenRepeat != int32(spec.Repeat) ||
			ms.tweenMaxFPS != spec.MaxFPS ||
			ms.tweenReverse != spec.Reverse ||
			ms.tweenCurve != spec.CurveKind ||
			ms.tweenCadence != spec.Cadence ||
			ms.tweenBezier != spec.Bezier
		if needRestart {
			mot.RestartTween(ms.track, spec, from, to, nil)
			ms.tweenActive = true
			ms.tweenFrom = from
			ms.target = to
			ms.tweenDuration = spec.Duration
			ms.tweenDelay = spec.Delay
			ms.tweenRepeat = int32(spec.Repeat)
			ms.tweenMaxFPS = spec.MaxFPS
			ms.tweenReverse = spec.Reverse
			ms.tweenCurve = spec.CurveKind
			ms.tweenCadence = spec.Cadence
			ms.tweenBezier = spec.Bezier
			ms.tweenResetKey = resetKey
			if val, ok := mot.Value(ms.track); ok {
				ms.curVal = val
			} else {
				ms.curVal = from
			}
		}
		return ms
	}
	var trk motion.TrackID
	var cur float32
	if !runActive {
		stopSpec := spec
		stopSpec.Instant = true
		trk = mot.AddTween(stopSpec, restVal, restVal, nil)
		cur = restVal
	} else {
		trk = mot.AddTween(spec, from, to, nil)
		cur = from
		if val, ok := mot.Value(trk); ok {
			cur = val
		}
	}
	ms := appendMotionSlot(ss, nk, motion.TrackTween, trk, to, cur)
	ms.tweenActive = runActive
	ms.tweenFrom = from
	ms.tweenDuration = spec.Duration
	ms.tweenDelay = spec.Delay
	ms.tweenRepeat = int32(spec.Repeat)
	ms.tweenMaxFPS = spec.MaxFPS
	ms.tweenReverse = spec.Reverse
	ms.tweenCurve = spec.CurveKind
	ms.tweenCadence = spec.Cadence
	ms.tweenBezier = spec.Bezier
	ms.tweenResetKey = resetKey
	return ms
}

var _ = unsafe.Sizeof(Color{})
