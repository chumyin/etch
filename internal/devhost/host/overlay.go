package host

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/driver"
	kitoverlay "github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type OverlayMode uint8

const (
	OverlayHidden OverlayMode = iota
	OverlayBuilding
	OverlaySynced
	OverlayError
)

const (
	syncedDisplayTTL = 1200 * time.Millisecond
	diffDisplayTTL   = 900 * time.Millisecond
	copiedBadgeTTL   = 1500 * time.Millisecond
)

// Overlay renders Process A's live-reload status pill, interactive compile/crash
// error card, and cross-reload diff boxes using an isolated L2 ui.View + L3 kit
// controls on a headless rt/engine.Surface, captured into a FramePlan for gpu.OverlayRenderer.
type Overlay struct {
	mu       sync.Mutex
	nowFn    func() time.Time
	baseTime time.Time
	mode     OverlayMode
	title    string
	detail   string
	started  time.Time
	buildDur time.Duration

	diffEnabled    bool
	diffRects      []image.Rectangle
	diffStarted    time.Time
	alwaysShowPill bool
	forceStep      bool

	copiedUntil time.Time
	onCopy      func(string)
	onDismiss   func()

	store            *devtools.Store
	appLayers        []scene.LayerGPU
	renderLayers     []scene.LayerGPU
	devToolsOpen     bool
	inWindowOpen     bool
	inWindowCfg      ctl.MountConfig
	overrideActive   bool
	scrubActive      bool
	warnCount        int
	jankCount        int
	onToggleDevTools func()
	onTogglePicker   func()
	onOpenOverride   func()
	onOpenWarn       func()
	onExitScrub      func()

	prevOverlayRectPx image.Rectangle
	lastMode          OverlayMode
	lastActive        bool
	closed            bool

	// Lazily constructed UI engine state (nil until first active BuildPlan).
	// Owned by the host main/render caller outside o.mu.
	rt           *engine.Runtime
	surf         *engine.Surface
	view         *ui.View
	capR         *overlayCaptureRenderer
	errScroll    *ui.ScrollState
	dockState    *ui.State[kitoverlay.DockState]
	uiW, uiH     float64
	uiScale      float32
	lastErrKey   string
	snap         overlayRenderSnap
	lastSnap     overlayRenderSnap
	hasLastSnap  bool
	copyFeedback bool
}

type overlayRenderSnap struct {
	mode           OverlayMode
	alwaysShowPill bool
	title          string
	detail         string
	elapsed        time.Duration
	buildDur       time.Duration
	alpha          float32
	copied         bool
	diffActive     bool
	diffAlpha      float32
	diffRects      []image.Rectangle
	vpW, vpH       float32

	pickerActive   bool
	devToolsOpen   bool
	inWindowOpen   bool
	inWindowEdge   string
	inWindowW      int
	inWindowH      int
	hoveredNodeID     uint64
	selectedNodeID    uint64
	storeRev          uint64
	pinnedFlexRev     uint64
	pinnedFlexCount   int
	showAuditOverlay  bool
	pinnedLiveUnion   geom.RectF
	liveTargetBounds  geom.RectF
	liveTargetVisible geom.RectF
	liveTargetClip    geom.RectF
	hasLiveTargetClip bool
	overrideActive    bool
	scrubActive    bool
	warnCount      int
	jankCount      int
}

func overlaySnapEqual(a, b overlayRenderSnap) bool {
	return a.mode == b.mode &&
		a.alwaysShowPill == b.alwaysShowPill &&
		a.title == b.title &&
		a.detail == b.detail &&
		a.elapsed == b.elapsed &&
		a.buildDur == b.buildDur &&
		a.alpha == b.alpha &&
		a.copied == b.copied &&
		a.diffActive == b.diffActive &&
		a.diffAlpha == b.diffAlpha &&
		a.vpW == b.vpW &&
		a.vpH == b.vpH &&
		a.pickerActive == b.pickerActive &&
		a.devToolsOpen == b.devToolsOpen &&
		a.inWindowOpen == b.inWindowOpen &&
		a.inWindowEdge == b.inWindowEdge &&
		a.inWindowW == b.inWindowW &&
		a.inWindowH == b.inWindowH &&
		a.hoveredNodeID == b.hoveredNodeID &&
		a.selectedNodeID == b.selectedNodeID &&
		a.storeRev == b.storeRev &&
		a.pinnedFlexRev == b.pinnedFlexRev &&
		a.pinnedFlexCount == b.pinnedFlexCount &&
		a.showAuditOverlay == b.showAuditOverlay &&
		a.pinnedLiveUnion == b.pinnedLiveUnion &&
		a.liveTargetBounds == b.liveTargetBounds &&
		a.liveTargetVisible == b.liveTargetVisible &&
		a.liveTargetClip == b.liveTargetClip &&
		a.hasLiveTargetClip == b.hasLiveTargetClip &&
		a.overrideActive == b.overrideActive &&
		a.scrubActive == b.scrubActive &&
		a.warnCount == b.warnCount &&
		a.jankCount == b.jankCount &&
		slices.Equal(a.diffRects, b.diffRects)
}

// NewOverlay initializes lightweight overlay state; the underlying L2/L3 UI runtime
// is constructed lazily on first active BuildPlan to avoid steady-state overhead.
func NewOverlay(nowFn func() time.Time) *Overlay {
	if nowFn == nil {
		nowFn = time.Now
	}
	base := nowFn()
	return &Overlay{
		nowFn:    nowFn,
		baseTime: base,
	}
}

// SetCallbacks wires optional host actions for the interactive error overlay.
func (o *Overlay) SetCallbacks(onCopy func(string), onDismiss func()) {
	o.mu.Lock()
	o.onCopy = onCopy
	o.onDismiss = onDismiss
	o.mu.Unlock()
}

// SetDevToolsHooks wires host callbacks invoked by Pill 2.0 segments.
func (o *Overlay) SetDevToolsHooks(onToggleDevTools, onTogglePicker, onOpenOverride, onOpenWarn func()) {
	o.mu.Lock()
	o.onToggleDevTools = onToggleDevTools
	o.onTogglePicker = onTogglePicker
	o.onOpenOverride = onOpenOverride
	o.onOpenWarn = onOpenWarn
	o.mu.Unlock()
}

// SetExitScrubHook wires the callback invoked when clicking the on-canvas Scrub exit banner.
func (o *Overlay) SetExitScrubHook(fn func()) {
	o.mu.Lock()
	o.onExitScrub = fn
	o.mu.Unlock()
}

// SetAppLayers stores a read-only view of the latest compiled app FramePlan.Layers
// owned by the host main thread so live scroll offsets stay synchronized at 120FPS.
func (o *Overlay) SetAppLayers(layers []scene.LayerGPU) {
	o.mu.Lock()
	o.appLayers = layers
	o.mu.Unlock()
}

// SetDevToolsState updates the overlay's snapshot of DevTools store, mount drawer,
// picker, override, and warning/jank badges, requesting a step on next BuildPlan.
func (o *Overlay) SetDevToolsState(st *devtools.Store, devToolsOpen, inWindowOpen bool, cfg ctl.MountConfig, overrideActive, scrubActive bool, warnCount, jankCount int) {
	o.mu.Lock()
	o.store = st
	o.devToolsOpen = devToolsOpen
	o.inWindowOpen = inWindowOpen
	o.inWindowCfg = cfg
	o.overrideActive = overrideActive
	o.scrubActive = scrubActive
	o.warnCount = warnCount
	o.jankCount = jankCount
	o.forceStep = true
	o.mu.Unlock()
}

// Close releases the lazily initialized L2 View, L1 Surface, and font atlas Runtime.
func (o *Overlay) Close() {
	o.mu.Lock()
	o.closed = true
	view := o.view
	surf := o.surf
	rt := o.rt
	o.view = nil
	o.surf = nil
	o.rt = nil
	o.capR = nil
	o.errScroll = nil
	o.mu.Unlock()

	if view != nil {
		view.Detach()
	}
	if surf != nil {
		surf.Detach()
	}
	if rt != nil {
		rt.Close()
	}
}

func (o *Overlay) SetHidden() {
	o.mu.Lock()
	o.mode = OverlayHidden
	o.title = ""
	o.detail = ""
	o.copiedUntil = time.Time{}
	o.mu.Unlock()
}

func (o *Overlay) SetBuilding(reason string) {
	o.mu.Lock()
	if o.mode != OverlayBuilding || o.detail != reason {
		if o.mode != OverlayBuilding {
			o.started = o.nowFn()
		}
		o.mode = OverlayBuilding
		o.title = "Rebuilding"
		o.detail = strings.TrimSpace(reason)
		o.copiedUntil = time.Time{}
	}
	o.mu.Unlock()
}

func (o *Overlay) SetSynced(dur time.Duration) {
	o.mu.Lock()
	o.mode = OverlaySynced
	o.title = "Reloaded"
	o.detail = ""
	o.buildDur = dur
	o.started = o.nowFn()
	o.copiedUntil = time.Time{}
	o.mu.Unlock()
}

func (o *Overlay) SetError(title, details string) {
	o.mu.Lock()
	o.mode = OverlayError
	if title == "" {
		title = "Compile Error"
	}
	o.title = title
	o.detail = strings.TrimSpace(details)
	o.started = o.nowFn()
	o.copiedUntil = time.Time{}
	o.mu.Unlock()
}

func (o *Overlay) Mode() OverlayMode {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.mode
}

// SetDiffEnabled toggles cross-reload changed-area highlight boxes.
func (o *Overlay) SetDiffEnabled(enabled bool) {
	o.mu.Lock()
	o.diffEnabled = enabled
	if !enabled {
		o.diffRects = nil
	}
	o.mu.Unlock()
}

// DiffEnabled reports whether cross-reload changed-area highlighting is active.
func (o *Overlay) DiffEnabled() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.diffEnabled
}

// SetDiffRects replaces the fading reload-diff boxes with rects in viewport DIPs.
func (o *Overlay) SetDiffRects(rects []image.Rectangle) {
	o.mu.Lock()
	if o.diffEnabled && len(rects) > 0 {
		o.diffRects = append(o.diffRects[:0], rects...)
		o.diffStarted = o.nowFn()
	} else {
		o.diffRects = nil
	}
	o.mu.Unlock()
}

// SetAlwaysShowPill enables or disables keeping the compact reload indicator
// pill visible at all times when no transient build/error state is active.
func (o *Overlay) SetAlwaysShowPill(enabled bool) {
	o.mu.Lock()
	o.alwaysShowPill = enabled
	o.forceStep = true
	o.mu.Unlock()
}

// AlwaysShowPill reports whether the persistent idle reload pill is enabled.
func (o *Overlay) AlwaysShowPill() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.alwaysShowPill
}

// DockState returns the current edge dock anchor of the status pill.
func (o *Overlay) DockState() kitoverlay.DockState {
	o.mu.Lock()
	ds := o.dockState
	o.mu.Unlock()
	if ds == nil {
		return kitoverlay.DockState{Edge: kitoverlay.DockBottom, Offset: 0.5}
	}
	return ds.Peek()
}

// IsCapturingPointer reports whether an overlay widget (such as a dragged pill)
// currently holds pointer capture.
func (o *Overlay) IsCapturingPointer() bool {
	o.mu.Lock()
	surf := o.surf
	o.mu.Unlock()
	return surf != nil && surf.Router() != nil && surf.Router().Captured() != 0
}

// ContainsPoint reports whether viewport coordinates (x, y) in DIPs hit an
// opaque interactive region of the overlay (such as the pill, drawer, or error card).
func (o *Overlay) ContainsPoint(x, y float64) bool {
	o.mu.Lock()
	surf := o.surf
	capR := o.capR
	w := o.uiW
	h := o.uiH
	o.mu.Unlock()
	if surf == nil || capR == nil || capR.plan == nil || w <= 0 || h <= 0 {
		return false
	}
	_, ok := surf.Hit().HitTest(capR.plan, geom.RectF{X: 0, Y: 0, W: w, H: h}, float32(x), float32(y))
	return ok
}

// ContainsChromePoint reports whether (x, y) hits an interactive overlay chrome
// widget (pill, in-window DevTools drawer, or error card), excluding the full-viewport
// picker capture canvas.
func (o *Overlay) ContainsChromePoint(x, y float64) bool {
	o.mu.Lock()
	surf := o.surf
	capR := o.capR
	w := o.uiW
	h := o.uiH
	o.mu.Unlock()
	if surf == nil || capR == nil || capR.plan == nil || w <= 0 || h <= 0 {
		return false
	}
	reg, ok := surf.Hit().HitTest(capR.plan, geom.RectF{X: 0, Y: 0, W: w, H: h}, float32(x), float32(y))
	if !ok {
		return false
	}
	if reg.Cursor == input.CursorCrosshair && !reg.HasHandler {
		return false
	}
	return true
}

// HasFocus reports whether an overlay widget (such as an input in the in-window drawer)
// currently holds keyboard focus.
func (o *Overlay) HasFocus() bool {
	o.mu.Lock()
	surf := o.surf
	o.mu.Unlock()
	return surf != nil && surf.Router() != nil && surf.Router().Focused() != 0
}

// ClearFocus clears keyboard focus inside the overlay surface when clicking back into the app.
func (o *Overlay) ClearFocus() {
	o.mu.Lock()
	surf := o.surf
	o.mu.Unlock()
	if surf != nil && surf.Router() != nil && surf.Router().Focused() != 0 {
		surf.Router().SetFocus(0, 0, surf.Bindings(), surf.Motion())
		o.mu.Lock()
		o.forceStep = true
		o.mu.Unlock()
	}
}

// IsActive reports whether any overlay pill, inspector, drawer, error card, or diff flash needs compositing.
func (o *Overlay) IsActive(now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.alwaysShowPill || o.mode != OverlayHidden || o.inWindowOpen {
		return true
	}
	if o.store != nil {
		if o.store.PickerActive.Peek() ||
			o.store.PinnedFlexCount() > 0 ||
			(o.store.ShowAuditOverlay != nil && o.store.ShowAuditOverlay.Peek()) {
			return true
		}
		if o.devToolsOpen && o.store.HoveredNodeID.Peek() != 0 {
			return true
		}
	}
	return o.diffEnabled && len(o.diffRects) > 0 && now.Sub(o.diffStarted) < diffDisplayTTL
}

// NeedsRender reports whether the overlay needs a fresh step or repaint at now.
// Unlike IsActive, it returns false when a persistent idle pill is stationary.
func (o *Overlay) NeedsRender(now time.Time) bool {
	o.mu.Lock()
	need, st, layers, uiW, uiH, hoveredID, prevSnap := o.needsRenderLocked(now)
	o.mu.Unlock()
	if need || st == nil || (hoveredID == 0 && prevSnap.pinnedFlexCount == 0) {
		return need
	}
	if hoveredID != 0 {
		if g, ok := resolveInspectorTargetGeometry(st, layers, uiW, uiH, hoveredID); ok {
			if prevSnap.liveTargetBounds != g.bounds ||
				prevSnap.liveTargetVisible != g.visible ||
				prevSnap.liveTargetClip != g.clip ||
				prevSnap.hasLiveTargetClip != g.hasClip {
				return true
			}
		}
	}
	if prevSnap.pinnedFlexCount > 0 {
		if computePinnedFlexLiveUnion(st, layers, uiW, uiH) != prevSnap.pinnedLiveUnion {
			return true
		}
	}
	return false
}

func (o *Overlay) needsRenderLocked(now time.Time) (need bool, st *devtools.Store, layers []scene.LayerGPU, uiW, uiH float32, hoveredNodeID uint64, prevSnap overlayRenderSnap) {
	if o.closed {
		return false, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}
	if o.forceStep {
		return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}
	if o.mode == OverlayBuilding || o.mode == OverlaySynced {
		return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}
	if len(o.diffRects) > 0 {
		return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}

	var pickerActive, showAuditOverlay bool
	var selectedNodeID, storeRev, pinnedFlexRev uint64
	var pinnedFlexCount int
	if o.store != nil {
		pickerActive = o.store.PickerActive.Peek()
		hoveredNodeID = o.store.HoveredNodeID.Peek()
		selectedNodeID = o.store.SelectedNodeID.Peek()
		storeRev = o.store.Rev.Peek()
		pinnedFlexCount = o.store.PinnedFlexCount()
		if o.store.PinnedFlexRev != nil {
			pinnedFlexRev = o.store.PinnedFlexRev.Peek()
		}
		if o.store.ShowAuditOverlay != nil {
			showAuditOverlay = o.store.ShowAuditOverlay.Peek()
		}
	}
	inspectorActive := pickerActive || showAuditOverlay || pinnedFlexCount > 0 || (o.devToolsOpen && hoveredNodeID != 0)
	active := o.mode != OverlayHidden || o.alwaysShowPill || o.inWindowOpen || inspectorActive
	if !active {
		return false, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}

	if o.capR == nil || o.capR.plan == nil {
		return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}
	if o.surf != nil {
		if mot := o.surf.Motion(); mot != nil && (mot.ActiveCount() > 0 || mot.PendingSettleCount() > 0) {
			return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
		}
		if bnd := o.surf.Bindings(); bnd != nil && bnd.Scopes.Count() > 0 {
			return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
		}
	}
	if !o.hasLastSnap {
		return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}
	if o.lastSnap.mode != o.mode ||
		o.lastSnap.alwaysShowPill != o.alwaysShowPill ||
		o.lastSnap.title != o.title ||
		o.lastSnap.detail != o.detail ||
		o.lastSnap.devToolsOpen != o.devToolsOpen ||
		o.lastSnap.inWindowOpen != o.inWindowOpen ||
		o.lastSnap.inWindowEdge != o.inWindowCfg.Edge ||
		o.lastSnap.inWindowW != o.inWindowCfg.Width ||
		o.lastSnap.inWindowH != o.inWindowCfg.Height ||
		o.lastSnap.overrideActive != o.overrideActive ||
		o.lastSnap.scrubActive != o.scrubActive ||
		o.lastSnap.warnCount != o.warnCount ||
		o.lastSnap.jankCount != o.jankCount ||
		o.lastSnap.pickerActive != pickerActive ||
		o.lastSnap.hoveredNodeID != hoveredNodeID ||
		o.lastSnap.selectedNodeID != selectedNodeID ||
		o.lastSnap.storeRev != storeRev ||
		o.lastSnap.pinnedFlexRev != pinnedFlexRev ||
		o.lastSnap.pinnedFlexCount != pinnedFlexCount ||
		o.lastSnap.showAuditOverlay != showAuditOverlay {
		return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}
	if o.mode == OverlayError && (o.lastSnap.copied || (!o.copiedUntil.IsZero() && now.Before(o.copiedUntil))) {
		return true, nil, nil, 0, 0, 0, overlayRenderSnap{}
	}
	if inspectorActive && (hoveredNodeID != 0 || pinnedFlexCount > 0) && o.store != nil {
		return false, o.store, o.appLayers, float32(o.uiW), float32(o.uiH), hoveredNodeID, o.lastSnap
	}
	return false, nil, nil, 0, 0, 0, overlayRenderSnap{}
}

// ResetPrevRect clears cached previous overlay damage tracking (e.g., on Tier 2 window recreate).
func (o *Overlay) ResetPrevRect() {
	o.mu.Lock()
	o.prevOverlayRectPx = image.Rectangle{}
	o.lastMode = OverlayHidden
	o.lastActive = false
	o.mu.Unlock()
}

func (o *Overlay) hasPrevRect() bool {
	o.mu.Lock()
	hasPrev := !o.prevOverlayRectPx.Empty()
	o.mu.Unlock()
	return hasPrev
}

func (o *Overlay) triggerCopy() {
	o.mu.Lock()
	title := o.title
	detail := o.detail
	cb := o.onCopy
	if !o.copiedUntil.IsZero() && o.nowFn().Before(o.copiedUntil) {
		// Still valid, refresh badge timer below.
	}
	o.copiedUntil = o.nowFn().Add(copiedBadgeTTL)
	o.mu.Unlock()

	if cb != nil {
		payload := title
		if detail != "" {
			if payload != "" {
				payload += "\n\n" + detail
			} else {
				payload = detail
			}
		}
		cb(payload)
	}
}

func (o *Overlay) triggerDismiss() {
	o.mu.Lock()
	cb := o.onDismiss
	o.mu.Unlock()
	if cb != nil {
		cb()
		return
	}
	o.SetHidden()
}

func (o *Overlay) triggerToggleDevTools() {
	o.mu.Lock()
	cb := o.onToggleDevTools
	o.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (o *Overlay) triggerTogglePicker() {
	o.mu.Lock()
	cb := o.onTogglePicker
	st := o.store
	o.mu.Unlock()
	if cb != nil {
		cb()
		return
	}
	if st != nil {
		st.TogglePicker()
	}
}

func (o *Overlay) triggerOpenOverride() {
	o.mu.Lock()
	cb := o.onOpenOverride
	o.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (o *Overlay) triggerOpenWarn() {
	o.mu.Lock()
	cb := o.onOpenWarn
	o.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (o *Overlay) triggerExitScrub() {
	o.mu.Lock()
	cb := o.onExitScrub
	o.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// HandleEvent routes OS surface input into the L2/L3 overlay UI when OverlayError,
// an interactive pill, picker canvas, or in-window DevTools drawer is active.
func (o *Overlay) HandleEvent(ev driver.SurfaceEvent) (outcome driver.EventOutcome, needRepaint bool) {
	o.mu.Lock()
	mode := o.mode
	always := o.alwaysShowPill
	inWin := o.inWindowOpen
	devOpen := o.devToolsOpen
	st := o.store
	surf := o.surf
	o.mu.Unlock()

	pickerOn := st != nil && st.PickerActive.Peek()
	if surf == nil || (mode != OverlayError && !always && mode != OverlayBuilding && mode != OverlaySynced && !inWin && !pickerOn && !devOpen) {
		return driver.OutcomeIgnored, false
	}

	outcome = surf.DispatchEvent(ev)
	switch ev.Kind {
	case driver.PointerDown, driver.PointerUp, driver.PointerCancel, driver.PointerScroll, driver.PointerLeave:
		needRepaint = true
	case driver.PointerMove:
		capturing := surf.Router() != nil && surf.Router().Captured() != 0
		pendingScopes := surf.Bindings() != nil && surf.Bindings().Scopes.Count() > 0
		needRepaint = outcome == driver.OutcomeHandled || capturing || pendingScopes
	case driver.KeyPressed:
		needRepaint = outcome == driver.OutcomeHandled
	}
	if needRepaint {
		o.mu.Lock()
		o.forceStep = true
		o.mu.Unlock()
	}
	return outcome, needRepaint
}

func (o *Overlay) nowDur() time.Duration {
	if o.nowFn == nil {
		return 0
	}
	d := o.nowFn().Sub(o.baseTime)
	if d < 0 {
		return 0
	}
	return d
}

func (o *Overlay) ensureUI(vpW, vpH float64, scale float32) bool {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return false
	}
	if o.surf != nil && o.view != nil && o.capR != nil {
		o.mu.Unlock()
		return true
	}
	o.mu.Unlock()

	capR := &overlayCaptureRenderer{}
	rt := engine.NewRuntime(engine.RuntimeOptions{
		AtlasPool: text.AtlasPoolOptions{
			MaxMaskPages: 1,
			MaxPageSize:  512,
		},
	})
	var surf *engine.Surface
	v, err := ui.BindSurface(o.renderRoot, ui.ViewOptions{}, func(cb engine.Callbacks) (*engine.Runtime, *engine.Surface, error) {
		surf = engine.NewSurface(engine.SurfaceOptions{
			Runtime:          rt,
			Callbacks:        cb,
			Renderer:         capR,
			NoResidencyTimer: true,
			Now:              o.nowDur,
		})
		return rt, surf, nil
	})
	if err != nil || surf == nil {
		if surf != nil {
			surf.Detach()
		}
		rt.Close()
		return false
	}
	surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  vpW,
		InitialHeight: vpH,
		InitialScale:  scale,
		Post:          func(fn func()) { fn() },
	})

	errScroll := ui.NewScrollState()
	dockState := ui.NewState(kitoverlay.DockState{Edge: kitoverlay.DockBottom, Offset: 0.5})
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		v.Detach()
		surf.Detach()
		rt.Close()
		return false
	}
	if o.surf != nil && o.view != nil && o.capR != nil {
		o.mu.Unlock()
		v.Detach()
		surf.Detach()
		rt.Close()
		return true
	}
	o.rt = rt
	o.surf = surf
	o.view = v
	o.capR = capR
	o.errScroll = errScroll
	o.dockState = dockState
	o.uiW = vpW
	o.uiH = vpH
	o.uiScale = scale
	o.mu.Unlock()
	return true
}

// BuildPlan builds an isolated secondary FramePlan and Resources for
// gpu.OverlayRenderer without mutating the app's FramePlan or atlas state.
// prevRectPx returns the prior overlay's pixel bounds so the caller can repair
// underlying app pixels before compositing or clearing it.
func (o *Overlay) BuildPlan(dst *scene.FramePlan, viewport image.Rectangle, scale float32, now time.Time) (res gpu.Resources, prevRectPx image.Rectangle, active bool, animateMore bool) {
	if scale <= 0 {
		scale = 1
	}
	if viewport.Empty() {
		viewport = image.Rect(0, 0, defaultWidth, defaultHeight)
	}

	o.mu.Lock()
	mode := o.mode
	alwaysShowPill := o.alwaysShowPill
	title := o.title
	detail := o.detail
	started := o.started
	buildDur := o.buildDur
	copiedUntil := o.copiedUntil
	prevRectPx = o.prevOverlayRectPx
	forceStep := o.forceStep
	o.forceStep = false
	st := o.store
	appLayers := o.appLayers
	devToolsOpen := o.devToolsOpen
	inWindowOpen := o.inWindowOpen
	inWindowCfg := o.inWindowCfg
	overrideActive := o.overrideActive
	scrubActive := o.scrubActive
	warnCount := o.warnCount
	jankCount := o.jankCount

	var pickerActive, showAuditOverlay bool
	var hoveredNodeID, selectedNodeID, storeRev, pinnedFlexRev uint64
	var pinnedFlexCount int
	if st != nil {
		pickerActive = st.PickerActive.Peek()
		hoveredNodeID = st.HoveredNodeID.Peek()
		selectedNodeID = st.SelectedNodeID.Peek()
		storeRev = st.Rev.Peek()
		pinnedFlexCount = st.PinnedFlexCount()
		if st.PinnedFlexRev != nil {
			pinnedFlexRev = st.PinnedFlexRev.Peek()
		}
		if st.ShowAuditOverlay != nil {
			showAuditOverlay = st.ShowAuditOverlay.Peek()
		}
	}

	if mode == OverlaySynced && now.Sub(started) >= syncedDisplayTTL {
		o.mode = OverlayHidden
		mode = OverlayHidden
	}
	diffActive := false
	var diffRects []image.Rectangle
	var diffElapsed time.Duration
	if o.diffEnabled && len(o.diffRects) > 0 {
		diffElapsed = now.Sub(o.diffStarted)
		if diffElapsed < diffDisplayTTL {
			diffActive = true
			diffRects = append(diffRects, o.diffRects...)
		} else {
			o.diffRects = nil
		}
	}
	inspectorActive := pickerActive || showAuditOverlay || pinnedFlexCount > 0 || (devToolsOpen && hoveredNodeID != 0)
	active = mode != OverlayHidden || diffActive || alwaysShowPill || inWindowOpen || inspectorActive
	o.lastMode = mode
	o.lastActive = active
	if !active {
		o.prevOverlayRectPx = image.Rectangle{}
		o.hasLastSnap = false
		o.mu.Unlock()
		return gpu.Resources{}, prevRectPx, false, false
	}
	o.mu.Unlock()

	if dst == nil {
		return gpu.Resources{}, prevRectPx, false, false
	}

	vpW := float32(viewport.Dx()) / scale
	vpH := float32(viewport.Dy()) / scale

	snap := overlayRenderSnap{
		mode:           mode,
		alwaysShowPill: alwaysShowPill,
		title:          title,
		detail:         detail,
		buildDur:       buildDur,
		diffActive:     diffActive,
		diffRects:      diffRects,
		vpW:            vpW,
		vpH:            vpH,
		pickerActive:   pickerActive,
		devToolsOpen:   devToolsOpen,
		inWindowOpen:   inWindowOpen,
		inWindowEdge:   inWindowCfg.Edge,
		inWindowW:      inWindowCfg.Width,
		inWindowH:      inWindowCfg.Height,
		hoveredNodeID:    hoveredNodeID,
		selectedNodeID:   selectedNodeID,
		storeRev:         storeRev,
		pinnedFlexRev:    pinnedFlexRev,
		pinnedFlexCount:  pinnedFlexCount,
		showAuditOverlay: showAuditOverlay,
		overrideActive:   overrideActive,
		scrubActive:      scrubActive,
		warnCount:        warnCount,
		jankCount:        jankCount,
	}
	if inspectorActive && hoveredNodeID != 0 && st != nil {
		if g, ok := resolveInspectorTargetGeometry(st, appLayers, vpW, vpH, hoveredNodeID); ok {
			snap.liveTargetBounds = g.bounds
			snap.liveTargetVisible = g.visible
			snap.liveTargetClip = g.clip
			snap.hasLiveTargetClip = g.hasClip
		}
	}
	if pinnedFlexCount > 0 && st != nil {
		snap.pinnedLiveUnion = computePinnedFlexLiveUnion(st, appLayers, vpW, vpH)
	}

	if diffActive {
		rem := float32(1) - float32(max(diffElapsed, 0))/float32(diffDisplayTTL)
		if rem < 0 {
			rem = 0
		}
		snap.diffAlpha = rem * rem
		animateMore = true
	}

	switch mode {
	case OverlayHidden:
		snap.alpha = 1
	case OverlayBuilding:
		snap.elapsed = max(now.Sub(started), 0)
		snap.alpha = 1
		animateMore = true
	case OverlaySynced:
		snap.elapsed = max(now.Sub(started), 0)
		if alwaysShowPill {
			snap.alpha = 1
		} else {
			prog := float32(snap.elapsed) / float32(syncedDisplayTTL)
			alpha := float32(1)
			if prog > 0.55 {
				fade := (prog - 0.55) / 0.45
				alpha = 1 - fade*fade
			}
			if alpha < 0 {
				alpha = 0
			}
			snap.alpha = alpha
		}
		if buildDur > 0 {
			snap.detail = formatMS(buildDur)
		}
		if snap.elapsed < syncedDisplayTTL {
			animateMore = true
		}
	case OverlayError:
		snap.alpha = 1
		if !copiedUntil.IsZero() && now.Before(copiedUntil) {
			snap.copied = true
			animateMore = true
		}
	}

	if !o.ensureUI(float64(vpW), float64(vpH), scale) {
		return gpu.Resources{}, prevRectPx, false, false
	}
	resized := o.uiW != float64(vpW) || o.uiH != float64(vpH) || o.uiScale != scale
	if resized {
		o.surf.Resize(float64(vpW), float64(vpH), scale)
		o.uiW = float64(vpW)
		o.uiH = float64(vpH)
		o.uiScale = scale
	}

	if mode == OverlayError {
		errKey := title + "\x00" + detail
		if o.lastErrKey != errKey {
			o.lastErrKey = errKey
			if o.errScroll != nil {
				o.errScroll.ScrollTo(0, 0)
			}
		}
	} else {
		o.lastErrKey = ""
	}

	snapChanged := !o.hasLastSnap || !overlaySnapEqual(o.lastSnap, snap)
	if snapChanged {
		o.snap = snap
		o.lastSnap = snap
		o.hasLastSnap = true
		o.surf.MarkScopeDirty(1)
		o.surf.MarkDirty(input.DirtyTree | input.DirtyLayout | input.DirtyPaint)
	}
	hasActiveMotion := o.surf.Motion() != nil && (o.surf.Motion().ActiveCount() > 0 || o.surf.Motion().PendingSettleCount() > 0)
	hasPendingScopes := o.surf.Bindings() != nil && o.surf.Bindings().Scopes.Count() > 0
	if o.capR.plan == nil || snapChanged || resized || hasActiveMotion || hasPendingScopes || forceStep {
		o.renderLayers = appLayers
		o.surf.StepFrame(input.SurfaceEvent{
			Kind:      input.SurfaceFrame,
			Timestamp: o.nowDur(),
			Paced:     false,
		})
	}
	if mot := o.surf.Motion(); mot != nil && (mot.ActiveCount() > 0 || mot.PendingSettleCount() > 0) {
		animateMore = true
	}
	if bnd := o.surf.Bindings(); bnd != nil && bnd.Scopes.Count() > 0 {
		animateMore = true
	}

	if o.capR == nil || o.capR.plan == nil {
		return gpu.Resources{}, prevRectPx, false, false
	}

	copyCapturedFramePlan(dst, o.capR.plan, viewport, scale)

	curRectPx := computeTightOverlayBoundsPx(dst, viewport, scale)
	o.mu.Lock()
	o.prevOverlayRectPx = curRectPx
	o.mu.Unlock()

	if !curRectPx.Empty() {
		dst.FullDamage = false
		dst.DamageRects = append(dst.DamageRects[:0], curRectPx)
		dst.DamageUnion = curRectPx
	} else {
		dst.FullDamage = true
		dst.DamageRects = append(dst.DamageRects[:0], viewport)
		dst.DamageUnion = viewport
	}

	return o.capR.res, prevRectPx, true, animateMore
}

type overlayCaptureRenderer struct {
	plan *scene.FramePlan
	res  gpu.Resources
}

var (
	_ gpu.Renderer    = (*overlayCaptureRenderer)(nil)
	_ gpu.FrameWaiter = (*overlayCaptureRenderer)(nil)
)

func (r *overlayCaptureRenderer) Caps() gpu.Caps {
	return gpu.Caps{
		Backend:        gpu.BackendSoftware,
		PartialDamage:  true,
		MaxTextureSize: 4096,
		MaxInFlight:    1,
	}
}

func (r *overlayCaptureRenderer) BufferAge() int                  { return 0 }
func (r *overlayCaptureRenderer) Present() error                  { return nil }
func (r *overlayCaptureRenderer) Resize(_, _ int, _ float32) error { return nil }
func (r *overlayCaptureRenderer) SetResidency(gpu.ResidencyTier)  {}
func (r *overlayCaptureRenderer) Destroy()                        {}
func (r *overlayCaptureRenderer) Ready(func()) bool               { return true }

func (r *overlayCaptureRenderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	r.plan = plan
	r.res = res
	return gpu.FrameStats{}, nil
}

func copyCapturedFramePlan(dst, src *scene.FramePlan, viewport image.Rectangle, scale float32) {
	dst.Viewport = viewport
	dst.Scale = scale
	dst.BufferAge = 0
	dst.LayersVersion = src.LayersVersion
	dst.LayersResolveSeq = src.LayersResolveSeq
	dst.LayerOrderSeq = src.LayerOrderSeq
	dst.Flags = src.Flags

	dst.Primitives = append(dst.Primitives[:0], src.Primitives...)
	dst.Layers = append(dst.Layers[:0], src.Layers...)
	dst.LayerPaintRank = append(dst.LayerPaintRank[:0], src.LayerPaintRank...)
	dst.Clips = append(dst.Clips[:0], src.Clips...)
	dst.Params = append(dst.Params[:0], src.Params...)
	dst.Brushes = append(dst.Brushes[:0], src.Brushes...)
	dst.GradientStops = append(dst.GradientStops[:0], src.GradientStops...)
	dst.CurveShapes = append(dst.CurveShapes[:0], src.CurveShapes...)
	dst.CurveSegs = append(dst.CurveSegs[:0], src.CurveSegs...)
	dst.CurveBands = append(dst.CurveBands[:0], src.CurveBands...)
	dst.CurveIndices = append(dst.CurveIndices[:0], src.CurveIndices...)
	dst.Batches = append(dst.Batches[:0], src.Batches...)
	dst.BatchBounds = append(dst.BatchBounds[:0], src.BatchBounds...)
	dst.EarlyZBatches = dst.EarlyZBatches[:0]
	dst.EarlyZBatchBounds = dst.EarlyZBatchBounds[:0]
	dst.EarlyZOrders = dst.EarlyZOrders[:0]
	dst.EarlyZTotalPrims = 0
	dst.IndirectGroups = dst.IndirectGroups[:0]
	dst.PrimIndices = dst.PrimIndices[:0]
	dst.PrimDepths = dst.PrimDepths[:0]
	dst.Transforms3D = append(dst.Transforms3D[:0], src.Transforms3D...)
	dst.Passes = append(dst.Passes[:0], src.Passes...)
	dst.PassOps = append(dst.PassOps[:0], src.PassOps...)
	dst.CachedLayers = dst.CachedLayers[:0]
	dst.CompositorLayers = dst.CompositorLayers[:0]

	nPrims := uint32(len(dst.Primitives))
	if nPrims > 0 {
		dst.SlabDirty = append(dst.SlabDirty[:0], scene.SlabRange{Start: 0, Count: nPrims})
		dst.SlabReallocated = true
	} else {
		dst.SlabDirty = dst.SlabDirty[:0]
		dst.SlabReallocated = false
	}
	if len(dst.Layers) > 0 {
		dst.LayerDirty = append(dst.LayerDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dst.Layers))})
		dst.LayersDirty = true
	} else {
		dst.LayerDirty = dst.LayerDirty[:0]
		dst.LayersDirty = false
	}
	if len(dst.Params) > 0 {
		dst.ParamDirty = append(dst.ParamDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dst.Params))})
	} else {
		dst.ParamDirty = dst.ParamDirty[:0]
	}
	if len(dst.Brushes) > 0 {
		dst.BrushDirty = append(dst.BrushDirty[:0], scene.ParamRange{Start: 0, Count: uint32(len(dst.Brushes))})
	} else {
		dst.BrushDirty = dst.BrushDirty[:0]
	}
	dst.ClipsDirty = len(dst.Clips) > 0
	dst.StopsDirty = len(dst.GradientStops) > 0
	dst.CurvesDirty = len(dst.CurveShapes) > 0
	dst.Transforms3DDirty = len(dst.Transforms3D) > 0
	dst.IndirectDirty = false
	dst.Stats = src.Stats
	dst.Stats.LivePrimitives = int(nPrims)
	dst.Stats.DirtyPrimitives = int(nPrims)
	dst.Stats.BatchCount = len(dst.Batches)
}

func computeTightOverlayBoundsPx(plan *scene.FramePlan, viewport image.Rectangle, scale float32) image.Rectangle {
	var dipBounds geom.RectF
	has := false
	for i := range plan.Primitives {
		p := &plan.Primitives[i]
		if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
			continue
		}
		lb := p.LocalBounds()
		if lb.W <= 0 || lb.H <= 0 {
			continue
		}
		wb := lb
		if int(p.LayerID) < len(plan.Layers) {
			l := plan.Layers[p.LayerID]
			if !l.Visible() {
				continue
			}
			wb = scene.TransformRect(l.Transform, lb)
			if l.ClipTier() != scene.ClipNone {
				cr := geom.RectF{
					X: float64(l.ClipBounds[0]),
					Y: float64(l.ClipBounds[1]),
					W: float64(l.ClipBounds[2]),
					H: float64(l.ClipBounds[3]),
				}
				wb = intersectRectF(wb, cr)
				if wb.W <= 0 || wb.H <= 0 {
					continue
				}
			}
		}
		if !has {
			dipBounds = wb
			has = true
		} else {
			dipBounds = unionRectF(dipBounds, wb)
		}
	}
	if !has {
		return image.Rectangle{}
	}
	return image.Rect(
		int(math.Floor(dipBounds.X*float64(scale))),
		int(math.Floor(dipBounds.Y*float64(scale))),
		int(math.Ceil((dipBounds.X+dipBounds.W)*float64(scale))),
		int(math.Ceil((dipBounds.Y+dipBounds.H)*float64(scale))),
	).Intersect(viewport)
}

func intersectRectF(a, b geom.RectF) geom.RectF {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return geom.RectF{}
	}
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func unionRectF(a, b geom.RectF) geom.RectF {
	x0 := min(a.X, b.X)
	y0 := min(a.Y, b.Y)
	x1 := max(a.X+a.W, b.X+b.W)
	y1 := max(a.Y+a.H, b.Y+b.H)
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func buildStandbyBackdropPlan(dst *scene.FramePlan, viewport image.Rectangle, scale float32) {
	if scale <= 0 {
		scale = 1
	}
	if viewport.Empty() {
		viewport = image.Rect(0, 0, defaultWidth, defaultHeight)
	}
	vpW := float32(viewport.Dx()) / scale
	vpH := float32(viewport.Dy()) / scale

	dst.Viewport = viewport
	dst.Scale = scale
	dst.BufferAge = 0
	dst.Flags = 0
	dst.Primitives = append(dst.Primitives[:0],
		scene.InlineRectPrimitive(0, 0, 0, vpW, vpH, [4]float32{}, 0, premulRGBA(15, 18, 26, 255)),
	)
	dst.Layers = append(dst.Layers[:0], scene.LayerGPU{
		Transform:  scene.IdentityTransform(),
		ClipBounds: [4]float32{0, 0, vpW, vpH},
		Opacity:    1,
		Flags:      scene.LayerGPUFlagVisible,
	})
	dst.LayerPaintRank = append(dst.LayerPaintRank[:0], 0)
	dst.Clips = dst.Clips[:0]
	dst.Params = append(dst.Params[:0], scene.ParamEntry{})
	dst.Brushes = dst.Brushes[:0]
	dst.GradientStops = dst.GradientStops[:0]
	dst.CurveShapes = dst.CurveShapes[:0]
	dst.CurveSegs = dst.CurveSegs[:0]
	dst.CurveBands = dst.CurveBands[:0]
	dst.CurveIndices = dst.CurveIndices[:0]
	dst.Transforms3D = dst.Transforms3D[:0]
	dst.Batches = append(dst.Batches[:0], scene.DrawBatch{
		Range:  scene.SlabRange{Start: 0, Count: 1},
		Shader: scene.ShaderSDF,
	})
	dst.BatchBounds = append(dst.BatchBounds[:0], geom.RectF{X: 0, Y: 0, W: float64(vpW), H: float64(vpH)})
	dst.SlabDirty = append(dst.SlabDirty[:0], scene.SlabRange{Start: 0, Count: 1})
	dst.LayerDirty = append(dst.LayerDirty[:0], scene.ParamRange{Start: 0, Count: 1})
	dst.LayersDirty = true
	dst.SlabReallocated = true
	dst.FullDamage = true
	dst.DamageRects = append(dst.DamageRects[:0], viewport)
	dst.DamageUnion = viewport
	dst.LayersVersion++
	dst.LayersResolveSeq++
	dst.LayerOrderSeq++
}

func unionNonEmpty(a, b image.Rectangle) image.Rectangle {
	if a.Empty() {
		return b
	}
	if b.Empty() {
		return a
	}
	return a.Union(b)
}

func premulRGBA(r, g, b, a uint8) uint32 {
	if a == 255 {
		return scene.PackRGBA8(r, g, b, 255)
	}
	if a == 0 {
		return 0
	}
	pr := uint8((uint16(r)*uint16(a) + 127) / 255)
	pg := uint8((uint16(g)*uint16(a) + 127) / 255)
	pb := uint8((uint16(b)*uint16(a) + 127) / 255)
	return scene.PackRGBA8(pr, pg, pb, a)
}

func formatMS(d time.Duration) string {
	if d < time.Millisecond {
		return fmt.Sprintf("%dµs", d.Microseconds())
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}
