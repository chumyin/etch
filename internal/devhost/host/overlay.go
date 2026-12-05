package host

import (
	"image"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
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
	if o.store != st ||
		o.devToolsOpen != devToolsOpen ||
		o.inWindowOpen != inWindowOpen ||
		o.inWindowCfg != cfg ||
		o.overrideActive != overrideActive ||
		o.scrubActive != scrubActive ||
		o.warnCount != warnCount ||
		o.jankCount != jankCount {
		o.store = st
		o.devToolsOpen = devToolsOpen
		o.inWindowOpen = inWindowOpen
		o.inWindowCfg = cfg
		o.overrideActive = overrideActive
		o.scrubActive = scrubActive
		o.warnCount = warnCount
		o.jankCount = jankCount
		o.forceStep = true
	}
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
		(o.inWindowOpen && (o.lastSnap.inWindowEdge != o.inWindowCfg.Edge ||
			o.lastSnap.inWindowW != o.inWindowCfg.Width ||
			o.lastSnap.inWindowH != o.inWindowCfg.Height)) ||
		o.lastSnap.overrideActive != o.overrideActive ||
		o.lastSnap.scrubActive != o.scrubActive ||
		o.lastSnap.warnCount != o.warnCount ||
		o.lastSnap.jankCount != o.jankCount ||
		o.lastSnap.pickerActive != pickerActive ||
		o.lastSnap.hoveredNodeID != hoveredNodeID ||
		o.lastSnap.selectedNodeID != selectedNodeID ||
		((o.inWindowOpen || inspectorActive) && o.lastSnap.storeRev != storeRev) ||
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
