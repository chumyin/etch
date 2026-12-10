package host

import (
	"sync"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
	kitoverlay "github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/rt/hit"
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
	diffDisplayTTL   = 1800 * time.Millisecond
	copiedBadgeTTL   = 1500 * time.Millisecond
)

type overlayRenderSnap struct {
	mode           OverlayMode
	title          string
	detail         string
	elapsed        time.Duration
	alpha          float32
	copied         bool
	diffActive     bool
	diffEnabled    bool
	diffAlpha      float32
	diffBoxes      []DiffBox
	alwaysShowPill bool
	pickerActive   bool
	devToolsOpen   bool
	inWindowOpen   bool
	inWindowEdge   string
	inWindowW      int
	inWindowH      int
	overrideActive bool
	scrubActive    bool
	warnCount      int
	jankCount      int
	vpW            float32
	vpH            float32
	inspectorRev   uint64
}

func (a overlayRenderSnap) equal(b overlayRenderSnap) bool {
	if a.mode != b.mode || a.title != b.title || a.detail != b.detail ||
		a.elapsed != b.elapsed || a.alpha != b.alpha || a.copied != b.copied ||
		a.diffActive != b.diffActive || a.diffEnabled != b.diffEnabled || a.diffAlpha != b.diffAlpha ||
		a.alwaysShowPill != b.alwaysShowPill || a.pickerActive != b.pickerActive ||
		a.devToolsOpen != b.devToolsOpen || a.inWindowOpen != b.inWindowOpen ||
		a.inWindowEdge != b.inWindowEdge || a.inWindowW != b.inWindowW || a.inWindowH != b.inWindowH ||
		a.overrideActive != b.overrideActive || a.scrubActive != b.scrubActive ||
		a.warnCount != b.warnCount || a.jankCount != b.jankCount ||
		a.vpW != b.vpW || a.vpH != b.vpH || a.inspectorRev != b.inspectorRev ||
		len(a.diffBoxes) != len(b.diffBoxes) {
		return false
	}
	for i := range a.diffBoxes {
		if a.diffBoxes[i] != b.diffBoxes[i] {
			return false
		}
	}
	return true
}

// Overlay renders Process A's live-reload Pill 2.0, interactive compile/crash Error Card,
// reload Diff Boxes, Canvas Inspector, and In-Window DevTools drawer on an isolated headless
// Lavender ui.View backed by an offscreen GPU/software renderer.
type Overlay struct {
	mu       sync.Mutex
	nowFn    func() time.Time
	baseTime time.Time

	mode        OverlayMode
	title       string
	detail      string
	started     time.Time
	buildDur    time.Duration
	copiedUntil time.Time

	diffEnabled    bool
	diffBoxes      []DiffBox
	diffStarted    time.Time
	alwaysShowPill bool

	store          *devtools.Store
	devToolsOpen   bool
	inWindowOpen   bool
	inWindowCfg    ctl.MountConfig
	pickerActive   bool
	overrideActive bool
	scrubActive    bool
	warnCount      int
	jankCount      int

	onCopy           func(string)
	onDismiss        func()
	onToggleDevTools func()
	onTogglePicker   func()
	onToggleDiff     func()
	onOpenOverride   func()
	onOpenWarn       func()
	onExitScrub      func()
	onDirty          func()

	inRouteEvent   bool
	pendingActions []func()
	closed         bool

	offscreenR   gpu.Renderer
	offscreenIsM bool
	offW, offH   int
	offScale     float32
	view         *ui.View
	rev          *ui.State[uint64]
	errScroll    *ui.ScrollState
	dockState    *ui.State[kitoverlay.DockState]

	// renderMu guards the L2/L3 overlay runtime (offscreenR, view, renderSnap, renderStore).
	// Strict lock order: renderMu -> mu (never acquire renderMu while holding mu).
	renderMu    sync.Mutex
	renderSnap  overlayRenderSnap
	renderStore *devtools.Store
	lastSnap    overlayRenderSnap
	hasLastSnap bool
	lastStepAt  time.Time
}

// NewOverlay constructs an Overlay controller. Underlying UI/GPU resources allocate lazily
// on first Active frame so hidden release-like state has zero steady-state overhead.
func NewOverlay(nowFn func() time.Time) *Overlay {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Overlay{
		nowFn:     nowFn,
		baseTime:  nowFn(),
		dockState: ui.NewState(kitoverlay.DockState{Edge: kitoverlay.DockBottom, Offset: 0.5}),
		errScroll: ui.NewScrollState(),
		rev:       ui.NewState[uint64](1),
	}
}

func (o *Overlay) SetAlwaysShowPill(on bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.alwaysShowPill = on
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetDiffEnabled(on bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.diffEnabled = on
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetStore(st *devtools.Store) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.store = st
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetDevToolsOpen(open bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.devToolsOpen = open
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetInWindowDrawer(open bool, cfg ctl.MountConfig) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.inWindowOpen = open
	o.inWindowCfg = cfg
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetPickerActive(active bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.pickerActive = active
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetScrubActive(active bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.scrubActive = active
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetCallbacks(cbs OverlayCallbacks) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.onCopy = cbs.OnCopy
	o.onDismiss = cbs.OnDismiss
	o.onToggleDevTools = cbs.OnToggleDevTools
	o.onTogglePicker = cbs.OnTogglePicker
	o.onToggleDiff = cbs.OnToggleDiff
	o.onOpenOverride = cbs.OnOpenOverride
	o.onOpenWarn = cbs.OnOpenWarn
	o.onExitScrub = cbs.OnExitScrub
	o.onDirty = cbs.OnDirty
	o.mu.Unlock()
}

type OverlayCallbacks struct {
	OnCopy           func(string)
	OnDismiss        func()
	OnToggleDevTools func()
	OnTogglePicker   func()
	OnToggleDiff     func()
	OnOpenOverride   func()
	OnOpenWarn       func()
	OnExitScrub      func()
	OnDirty          func()
}

func (o *Overlay) SetBuilding(reason string) {
	if o == nil {
		return
	}
	now := o.nowFn()
	o.mu.Lock()
	if o.mode != OverlayBuilding {
		o.started = now
	}
	o.mode = OverlayBuilding
	o.title = "Building"
	o.detail = reason
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetSynced(dur time.Duration) {
	if o == nil {
		return
	}
	now := o.nowFn()
	o.mu.Lock()
	o.mode = OverlaySynced
	o.title = "Synced"
	o.detail = dur.Round(time.Millisecond).String()
	o.buildDur = dur
	o.started = now
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetError(title, detail string) {
	if o == nil {
		return
	}
	now := o.nowFn()
	o.mu.Lock()
	o.mode = OverlayError
	if title == "" {
		title = "Compile Error"
	}
	o.title = title
	o.detail = detail
	o.started = now
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) DismissError() {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.mode == OverlayError {
		o.mode = OverlayHidden
		o.title = ""
		o.detail = ""
	}
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) SetDiffBoxes(boxes []DiffBox) {
	if o == nil {
		return
	}
	o.mu.Lock()
	if len(boxes) == 0 {
		o.diffBoxes = nil
		o.diffStarted = time.Time{}
	} else {
		o.diffBoxes = append(o.diffBoxes[:0], boxes...)
		o.diffStarted = o.nowFn()
	}
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) notifyDirty() {
	o.mu.Lock()
	fn := o.onDirty
	o.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (o *Overlay) Active(now time.Time) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.activeLocked(now)
}

func (o *Overlay) activeLocked(now time.Time) bool {
	if o.closed {
		return false
	}
	if o.mode == OverlaySynced && !o.started.IsZero() && now.Sub(o.started) > syncedDisplayTTL {
		o.mode = OverlayHidden
		o.title = ""
		o.detail = ""
	}
	if len(o.diffBoxes) > 0 && !o.diffStarted.IsZero() && now.Sub(o.diffStarted) > diffDisplayTTL {
		o.diffBoxes = nil
		o.diffStarted = time.Time{}
	}
	if o.mode != OverlayHidden || o.alwaysShowPill || o.inWindowOpen || o.scrubActive || o.pickerActive {
		return true
	}
	if o.diffEnabled && len(o.diffBoxes) > 0 {
		return true
	}
	if o.store != nil {
		if o.store.HoveredNodeID.Peek() != 0 || o.store.SelectedNodeID.Peek() != 0 ||
			o.store.ShowAuditOverlay.Peek() || len(o.store.PinnedFlexNodes()) > 0 {
			return true
		}
	}
	return false
}

func (o *Overlay) snapshotLocked(lw, lh int, now time.Time) overlayRenderSnap {
	_ = o.activeLocked(now)
	var elapsed time.Duration
	if !o.started.IsZero() && now.After(o.started) {
		elapsed = now.Sub(o.started)
	}
	alpha := float32(1)
	if o.mode == OverlaySynced && elapsed > syncedDisplayTTL-250*time.Millisecond {
		rem := syncedDisplayTTL - elapsed
		if rem < 0 {
			rem = 0
		}
		alpha = float32(rem) / float32(250*time.Millisecond)
	}

	diffAlpha := float32(0)
	diffActive := o.diffEnabled && len(o.diffBoxes) > 0
	var boxes []DiffBox
	if diffActive {
		diffElapsed := now.Sub(o.diffStarted)
		if diffElapsed >= diffDisplayTTL {
			diffActive = false
		} else {
			diffAlpha = 1
			if diffElapsed > diffDisplayTTL-350*time.Millisecond {
				rem := diffDisplayTTL - diffElapsed
				diffAlpha = max(float32(rem)/float32(350*time.Millisecond), 0)
			}
			boxes = append([]DiffBox(nil), o.diffBoxes...)
		}
	}

	var stRev uint64
	warnCnt, jankCnt, ovrActive := o.warnCount, o.jankCount, o.overrideActive || o.scrubActive
	if o.store != nil {
		stRev = o.store.Rev.Peek()
		w, j, ovr := o.store.StatusCounts()
		if w > 0 || warnCnt == 0 {
			warnCnt = w
		}
		if j > 0 || jankCnt == 0 {
			jankCnt = j
		}
		if ovr {
			ovrActive = true
		}
	}

	return overlayRenderSnap{
		mode:           o.mode,
		title:          o.title,
		detail:         o.detail,
		elapsed:        elapsed.Round(25 * time.Millisecond),
		alpha:          alpha,
		copied:         !o.copiedUntil.IsZero() && now.Before(o.copiedUntil),
		diffActive:     diffActive,
		diffEnabled:    o.diffEnabled,
		diffAlpha:      diffAlpha,
		diffBoxes:      boxes,
		alwaysShowPill: o.alwaysShowPill,
		pickerActive:   o.pickerActive,
		devToolsOpen:   o.devToolsOpen,
		inWindowOpen:   o.inWindowOpen,
		inWindowEdge:   o.inWindowCfg.Edge,
		inWindowW:      o.inWindowCfg.Width,
		inWindowH:      o.inWindowCfg.Height,
		overrideActive: ovrActive,
		scrubActive:    o.scrubActive,
		warnCount:      warnCnt,
		jankCount:      jankCnt,
		vpW:            float32(max(lw, 1)),
		vpH:            float32(max(lh, 1)),
		inspectorRev:   stRev,
	}
}

func (o *Overlay) ensureRuntimeLocked(lw, lh int, scale float32, preferMetal bool) bool {
	if scale <= 0 {
		scale = 1
	}
	pxW := max(int(float32(max(lw, 1))*scale+0.5), 1)
	pxH := max(int(float32(max(lh, 1))*scale+0.5), 1)
	if o.offscreenR == nil || o.offscreenIsM != preferMetal {
		if o.view != nil {
			o.view.Detach()
			o.view = nil
		}
		if o.offscreenR != nil {
			o.offscreenR.Destroy()
			o.offscreenR = nil
		}
		var r gpu.Renderer
		if preferMetal {
			if mr, err := metal.NewOffscreenRenderer(pxW, pxH, scale); err == nil {
				r = mr
				o.offscreenIsM = true
			}
		}
		if r == nil {
			r = software.NewRenderer(pxW, pxH, scale)
			o.offscreenIsM = false
		}
		o.offscreenR = r
		o.offW, o.offH, o.offScale = pxW, pxH, scale
		o.view = ui.NewHeadlessView(o.offscreenR, float32(max(lw, 1)), float32(max(lh, 1)), scale, o.renderRoot, ui.ViewOptions{SyncL2: true, DisableDevControl: true})
		return true
	}
	if pxW != o.offW || pxH != o.offH || scale != o.offScale {
		o.offW, o.offH, o.offScale = pxW, pxH, scale
		_ = o.offscreenR.Resize(pxW, pxH, scale)
		if o.view != nil && o.view.Surface() != nil {
			o.view.Surface().Resize(float32(max(lw, 1)), float32(max(lh, 1)), scale)
		}
		o.hasLastSnap = false
	}
	return true
}

// Render steps the headless Overlay ui.View and draws to its isolated offscreen renderer.
func (o *Overlay) Render(lw, lh int, scale float32, preferMetal bool, now time.Time) bool {
	if o == nil {
		return false
	}
	o.renderMu.Lock()
	defer o.renderMu.Unlock()

	o.mu.Lock()
	if !o.activeLocked(now) {
		o.mu.Unlock()
		return false
	}
	snap := o.snapshotLocked(lw, lh, now)
	st := o.store
	o.mu.Unlock()

	if !o.ensureRuntimeLocked(lw, lh, scale, preferMetal) {
		return false
	}
	changed := !o.hasLastSnap || !o.lastSnap.equal(snap) || snap.mode == OverlayBuilding
	o.renderSnap = snap
	o.renderStore = st
	if changed {
		o.lastSnap = snap
		o.hasLastSnap = true
		o.rev.Set(o.rev.Peek() + 1)
		o.view.RebuildFrame()
	}
	dt := 16 * time.Millisecond
	if !o.lastStepAt.IsZero() {
		d := now.Sub(o.lastStepAt)
		if d > 0 && d < 50*time.Millisecond {
			dt = d
		}
	}
	o.lastStepAt = now
	_, _ = o.view.StepFrame(dt, now.Sub(o.baseTime))
	return true
}

// ExportTexture returns the offscreen Metal/IOSurface texture descriptor when available.
func (o *Overlay) ExportTexture() (gpu.ExternalTextureDesc, bool) {
	if o == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	o.renderMu.Lock()
	r := o.offscreenR
	o.renderMu.Unlock()
	if exp, ok := r.(gpu.OffscreenTargetExporter); ok {
		return exp.ExportOffscreenTexture()
	}
	return gpu.ExternalTextureDesc{}, false
}

// ReadbackPixels reads back RGBA8 premultiplied overlay pixels into dst when supported.
func (o *Overlay) ReadbackPixels(dst []byte) (pix []byte, stride, w, h int, ok bool) {
	if o == nil {
		return nil, 0, 0, 0, false
	}
	o.renderMu.Lock()
	r, pxW, pxH := o.offscreenR, o.offW, o.offH
	o.renderMu.Unlock()
	rr, isRR := r.(gpu.ReadbackRenderer)
	if !isRR || pxW <= 0 || pxH <= 0 {
		return nil, 0, 0, 0, false
	}
	need := pxW * pxH * 4
	if cap(dst) < need {
		dst = make([]byte, need)
	}
	dst = dst[:need]
	st, rw, rh, readOK := rr.Readback(dst)
	if !readOK {
		return nil, 0, 0, 0, false
	}
	return dst, st, rw, rh, true
}

// RouteEvent delivers host surface events to interactive Overlay elements (Pill 2.0,
// Error Card, In-Window Drawer) and passes canvas events cleanly through to Process B.
func (o *Overlay) RouteEvent(ev driver.SurfaceEvent) bool {
	if o == nil {
		return false
	}
	now := o.nowFn()
	o.renderMu.Lock()
	o.mu.Lock()
	active := o.activeLocked(now)
	mode := o.mode
	scrubActive := o.scrubActive
	inWindowOpen := o.inWindowOpen
	onExitScrub := o.onExitScrub
	o.mu.Unlock()
	view := o.view

	if !active || view == nil {
		o.renderMu.Unlock()
		return false
	}
	if mode == OverlayError {
		if ev.Kind == input.KeyPressed && ev.Key == input.KeyEscape {
			o.renderMu.Unlock()
			o.triggerDismiss()
			return true
		}
		o.mu.Lock()
		o.inRouteEvent = true
		o.mu.Unlock()
		view.DispatchEvent(ev)
		actions := o.takePendingRouteActionsLocked()
		o.renderMu.Unlock()
		o.notifyDirty()
		runActions(actions)
		return true
	}
	if scrubActive && ev.Kind == input.KeyPressed && ev.Key == input.KeyEscape {
		o.renderMu.Unlock()
		if onExitScrub != nil {
			onExitScrub()
		}
		return true
	}

	switch ev.Kind {
	case input.PointerDown, input.PointerMove, input.PointerUp, input.PointerCancel, input.PointerScroll:
		surf := view.Surface()
		if surf == nil {
			o.renderMu.Unlock()
			return false
		}
		if surf.Router().Captured() != 0 {
			o.mu.Lock()
			o.inRouteEvent = true
			o.mu.Unlock()
			view.DispatchEvent(ev)
			actions := o.takePendingRouteActionsLocked()
			o.renderMu.Unlock()
			o.notifyDirty()
			runActions(actions)
			return true
		}
		top, hitOK := surf.HitIndex().TopHit(ev.X, ev.Y, surf.WorkScene().Transforms, surf.WorkScene().Clips, surf.DIPViewport())
		if hitOK && top.Flags&hit.FlagPassThrough == 0 {
			o.mu.Lock()
			o.inRouteEvent = true
			o.mu.Unlock()
			out := view.DispatchEvent(ev)
			actions := o.takePendingRouteActionsLocked()
			o.renderMu.Unlock()
			if out != input.OutcomeIgnored || ev.Kind != input.PointerMove || len(actions) > 0 {
				o.notifyDirty()
				runActions(actions)
				return true
			}
			return false
		}
		o.renderMu.Unlock()
		return false
	case input.KeyPressed, input.KeyReleased, input.TextInput, input.TextComposition:
		if !inWindowOpen {
			o.renderMu.Unlock()
			return false
		}
		surf := view.Surface()
		if surf == nil || (surf.Router().Focused() == 0 && !view.FocusTakesText()) {
			o.renderMu.Unlock()
			return false
		}
		o.mu.Lock()
		o.inRouteEvent = true
		o.mu.Unlock()
		view.DispatchEvent(ev)
		actions := o.takePendingRouteActionsLocked()
		o.renderMu.Unlock()
		o.notifyDirty()
		runActions(actions)
		return true
	default:
		o.renderMu.Unlock()
		return false
	}
}

func (o *Overlay) takePendingRouteActionsLocked() []func() {
	o.mu.Lock()
	o.inRouteEvent = false
	actions := o.pendingActions
	o.pendingActions = nil
	o.mu.Unlock()
	return actions
}

func runActions(actions []func()) {
	for _, fn := range actions {
		if fn != nil {
			fn()
		}
	}
}

func (o *Overlay) invokeAction(fn func()) {
	if fn == nil {
		return
	}
	o.mu.Lock()
	if o.inRouteEvent {
		o.pendingActions = append(o.pendingActions, fn)
		o.mu.Unlock()
		return
	}
	o.mu.Unlock()
	fn()
}

func (o *Overlay) Destroy() {
	if o == nil {
		return
	}
	o.renderMu.Lock()
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		o.renderMu.Unlock()
		return
	}
	o.closed = true
	o.mu.Unlock()

	view := o.view
	r := o.offscreenR
	o.view = nil
	o.offscreenR = nil
	o.renderMu.Unlock()

	if view != nil {
		view.Detach()
	}
	if r != nil {
		r.Destroy()
	}
}

func (o *Overlay) triggerCopy() {
	o.mu.Lock()
	text := o.detail
	if text == "" {
		text = o.title
	}
	if o.title != "" && o.detail != "" && o.title != o.detail {
		text = o.title + "\n\n" + o.detail
	}
	o.copiedUntil = o.nowFn().Add(copiedBadgeTTL)
	fn := o.onCopy
	o.mu.Unlock()
	if fn != nil && text != "" {
		o.invokeAction(func() { fn(text) })
	}
	o.notifyDirty()
}

func (o *Overlay) triggerDismiss() {
	o.invokeAction(func() {
		o.DismissError()
		o.mu.Lock()
		fn := o.onDismiss
		o.mu.Unlock()
		if fn != nil {
			fn()
		}
	})
}

func (o *Overlay) triggerToggleDevTools() {
	o.mu.Lock()
	fn := o.onToggleDevTools
	o.mu.Unlock()
	o.invokeAction(fn)
}

func (o *Overlay) triggerTogglePicker() {
	o.mu.Lock()
	fn := o.onTogglePicker
	o.mu.Unlock()
	o.invokeAction(fn)
}

func (o *Overlay) triggerToggleDiff() {
	o.mu.Lock()
	fn := o.onToggleDiff
	o.mu.Unlock()
	o.invokeAction(fn)
}

func (o *Overlay) triggerOpenOverride() {
	o.mu.Lock()
	fn := o.onOpenOverride
	o.mu.Unlock()
	o.invokeAction(fn)
}

func (o *Overlay) triggerOpenWarn() {
	o.mu.Lock()
	fn := o.onOpenWarn
	o.mu.Unlock()
	o.invokeAction(fn)
}

func (o *Overlay) triggerExitScrub() {
	o.mu.Lock()
	fn := o.onExitScrub
	o.mu.Unlock()
	o.invokeAction(fn)
}

// blendPremulRGBAOver alpha-composites premultiplied overlay RGBA pixels over dst RGBA pixels.
func blendPremulRGBAOver(dst, overlay []byte, nBytes int) {
	limit := min(nBytes, min(len(dst), len(overlay)))
	for i := 0; i+3 < limit; i += 4 {
		sa := overlay[i+3]
		if sa == 0 {
			continue
		}
		if sa == 255 {
			dst[i] = overlay[i]
			dst[i+1] = overlay[i+1]
			dst[i+2] = overlay[i+2]
			dst[i+3] = 255
			continue
		}
		invA := uint32(255 - sa)
		dst[i] = uint8(min(uint32(overlay[i])+(uint32(dst[i])*invA+127)/255, 255))
		dst[i+1] = uint8(min(uint32(overlay[i+1])+(uint32(dst[i+1])*invA+127)/255, 255))
		dst[i+2] = uint8(min(uint32(overlay[i+2])+(uint32(dst[i+2])*invA+127)/255, 255))
		dst[i+3] = uint8(min(uint32(sa)+(uint32(dst[i+3])*invA+127)/255, 255))
	}
}

var _ geom.RectF
