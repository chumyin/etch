package host

import (
	"math"
	"sync"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/rt/hit"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/internal/devhost/widgets"
	"ekesti.dev/etch/internal/uibridge"
	"ekesti.dev/etch/ui"
)

type OverlayMode uint8

const (
	OverlayHidden OverlayMode = iota
	OverlayBuilding
	OverlaySynced
	OverlayError
)

const (
	syncedDisplayTTL   = 1200 * time.Millisecond
	diffDisplayTTL     = 1800 * time.Millisecond
	copiedBadgeTTL     = 1500 * time.Millisecond
	ctlHintDefaultTTL  = 1850 * time.Millisecond
	ctlHintViewportTTL = 1550 * time.Millisecond
	ctlHintEnterDur    = 220 * time.Millisecond
	ctlHintFadeDur     = 420 * time.Millisecond
	ctlHintRippleDur   = 680 * time.Millisecond
	ctlHintFlashDur    = 260 * time.Millisecond
	maxActiveCtlHints  = 6
)

type overlayCtlHintEntry struct {
	ev      devtools.CtlActivityEvent
	started time.Time
	ttl     time.Duration
}

type overlayCtlHintSnap struct {
	ev     devtools.CtlActivityEvent
	enter  float32
	fade   float32
	ripple float32
	flash  float32
}

func (a overlayCtlHintSnap) equal(b overlayCtlHintSnap) bool {
	return a.ev.Seq == b.ev.Seq &&
		a.ev.HintKind == b.ev.HintKind &&
		a.ev.Category == b.ev.Category &&
		a.ev.OK == b.ev.OK &&
		a.ev.Summary == b.ev.Summary &&
		a.ev.Command == b.ev.Command &&
		a.ev.Subcommand == b.ev.Subcommand &&
		a.enter == b.enter &&
		a.fade == b.fade &&
		a.ripple == b.ripple &&
		a.flash == b.flash
}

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
	ctlHints       []overlayCtlHintSnap
	debugMode      probe.OverlayMode
	damageFlashes  []damageFlashSnap
	rebuildFlashes []rebuildFlashSnap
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
		a.debugMode != b.debugMode ||
		len(a.diffBoxes) != len(b.diffBoxes) || len(a.ctlHints) != len(b.ctlHints) ||
		len(a.damageFlashes) != len(b.damageFlashes) || len(a.rebuildFlashes) != len(b.rebuildFlashes) {
		return false
	}
	for i := range a.diffBoxes {
		if a.diffBoxes[i] != b.diffBoxes[i] {
			return false
		}
	}
	for i := range a.ctlHints {
		if !a.ctlHints[i].equal(b.ctlHints[i]) {
			return false
		}
	}
	for i := range a.damageFlashes {
		if !a.damageFlashes[i].equal(b.damageFlashes[i]) {
			return false
		}
	}
	for i := range a.rebuildFlashes {
		if !a.rebuildFlashes[i].equal(b.rebuildFlashes[i]) {
			return false
		}
	}
	return true
}

// Overlay renders Process A's live-reload Pill 2.0, interactive compile/crash Error Card,
// reload Diff Boxes, Canvas Inspector, and In-Window DevTools drawer on an isolated headless
// ui.View backed by an offscreen GPU/software renderer.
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

	diffEnabled      bool
	diffBoxes        []DiffBox
	diffStarted      time.Time
	ctlHints         []overlayCtlHintEntry
	damageFlashes    []damageFlashEntry
	rebuildFlashes   []rebuildFlashEntry
	lastSeenScopeSeq uint64
	alwaysShowPill   bool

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
	dirty          bool
	closed         bool

	offscreenR       gpu.Renderer
	offscreenBackend string
	offW, offH       int
	offScale     float32
	view         *ui.Root
	rev          *ui.State[uint64]
	errScroll    *ui.ScrollState
	dockState    *ui.State[widgets.DockState]

	// Main-thread-only overlay render/dispatch state (zero locking required).
	renderSnap      overlayRenderSnap
	renderStore     *devtools.Store
	lastSnap        overlayRenderSnap
	hasLastSnap     bool
	lastStepAt      time.Time
	lastTexRendered bool
	lastRendered    bool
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
		dockState: ui.NewState(widgets.DockState{Edge: widgets.DockBottom, Offset: 0.5}),
		errScroll: &ui.ScrollState{},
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

// PushCtlHint enqueues a temporary animated spatial/HUD hint showing where an
// external `etch ctl` command looked or acted on the live canvas.
func (o *Overlay) PushCtlHint(ev devtools.CtlActivityEvent) {
	if o == nil {
		return
	}
	now := o.nowFn()
	ttl := ctlHintDefaultTTL
	if ev.HintKind == devtools.CtlHintViewport {
		ttl = ctlHintViewportTTL
	}
	o.mu.Lock()
	o.pruneCtlHintsLocked(now)
	// Replace any existing hint with the same Seq (e.g. re-flashed from Ctl history)
	// so its enter/ripple/fade animation replays cleanly from t=0.
	if ev.Seq != 0 {
		for i := range o.ctlHints {
			if o.ctlHints[i].ev.Seq == ev.Seq {
				o.ctlHints = append(o.ctlHints[:i], o.ctlHints[i+1:]...)
				break
			}
		}
	}
	o.ctlHints = append(o.ctlHints, overlayCtlHintEntry{
		ev:      ev,
		started: now,
		ttl:     ttl,
	})
	if len(o.ctlHints) > maxActiveCtlHints {
		o.ctlHints = append([]overlayCtlHintEntry(nil), o.ctlHints[len(o.ctlHints)-maxActiveCtlHints:]...)
	}
	o.mu.Unlock()
	o.notifyDirty()
}

func (o *Overlay) pruneCtlHintsLocked(now time.Time) {
	if len(o.ctlHints) == 0 {
		return
	}
	n := 0
	for _, h := range o.ctlHints {
		elapsed := now.Sub(h.started)
		if elapsed < h.ttl {
			o.ctlHints[n] = h
			n++
		}
	}
	if n == 0 {
		o.ctlHints = nil
		return
	}
	o.ctlHints = o.ctlHints[:n]
}

// NeedsAnimation reports whether any timed overlay effect or internal
// spring/channel animation requires another composited tick while the app is idle.
func (o *Overlay) NeedsAnimation(now time.Time) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	if !o.activeLocked(now) {
		o.mu.Unlock()
		return false
	}
	timed := o.mode == OverlayBuilding ||
		o.mode == OverlaySynced ||
		(o.diffEnabled && len(o.diffBoxes) > 0) ||
		len(o.ctlHints) > 0 ||
		len(o.damageFlashes) > 0 ||
		len(o.rebuildFlashes) > 0 ||
		(!o.copiedUntil.IsZero() && now.Before(o.copiedUntil))
	hasView := o.view != nil
	o.mu.Unlock()
	if timed {
		return true
	}
	return hasView && o.hasActiveViewWork()
}

func (o *Overlay) notifyDirty() {
	o.mu.Lock()
	o.dirty = true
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
		o.started = time.Time{}
	}
	if len(o.diffBoxes) > 0 && !o.diffStarted.IsZero() && now.Sub(o.diffStarted) > diffDisplayTTL {
		o.diffBoxes = nil
		o.diffStarted = time.Time{}
	}
	o.pruneCtlHintsLocked(now)
	debugMode := debugOverlayMode(o.store)
	if debugMode == probe.OverlayOff {
		o.damageFlashes = nil
		o.rebuildFlashes = nil
		o.lastSeenScopeSeq = 0
	} else {
		if debugModeHasDamage(debugMode) {
			o.pruneDamageLocked(now)
		} else {
			o.damageFlashes = nil
		}
		if debugModeHasRebuilds(debugMode) {
			o.pruneRebuildsLocked(now)
			o.syncRebuildFlashesLocked(o.store, now)
		} else {
			o.rebuildFlashes = nil
			o.lastSeenScopeSeq = 0
		}
	}
	if o.mode != OverlayHidden || o.alwaysShowPill || o.inWindowOpen || o.scrubActive || o.pickerActive || len(o.ctlHints) > 0 || debugMode != probe.OverlayOff {
		return true
	}
	if o.diffEnabled && len(o.diffBoxes) > 0 {
		return true
	}
	if o.store != nil {
		if o.store.HoveredNodeID.Peek() != 0 ||
			o.store.ShowAuditOverlay.Peek() || len(o.store.PinnedFlexNodes()) > 0 {
			return true
		}
	}
	return false
}

func (o *Overlay) snapshotLocked(lw, lh int, now time.Time) overlayRenderSnap {
	_ = o.activeLocked(now)
	var elapsed time.Duration
	if (o.mode == OverlayBuilding || o.mode == OverlaySynced) && !o.started.IsZero() && now.After(o.started) {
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
	debugMode := debugOverlayMode(o.store)
	warnCnt, jankCnt, ovrActive := o.warnCount, o.jankCount, o.overrideActive || o.scrubActive
	if o.store != nil {
		hasCanvasHighlight := o.store.HoveredNodeID.Peek() != 0 ||
			o.store.ShowAuditOverlay.Peek() || len(o.store.PinnedFlexNodes()) > 0 ||
			debugModeNeedsStoreRev(debugMode)
		if o.inWindowOpen || o.pickerActive || hasCanvasHighlight {
			stRev = o.store.Rev.Peek()
		}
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

	var ctlHints []overlayCtlHintSnap
	if len(o.ctlHints) > 0 {
		ctlHints = make([]overlayCtlHintSnap, 0, len(o.ctlHints))
		for _, h := range o.ctlHints {
			age := now.Sub(h.started)
			if age < 0 {
				age = 0
			}
			if age >= h.ttl {
				continue
			}
			enterT := float32(1)
			if age < ctlHintEnterDur {
				u := float32(age) / float32(ctlHintEnterDur)
				inv := 1 - u
				enterT = 1 - inv*inv*inv
			}
			fadeT := float32(1)
			if rem := h.ttl - age; rem < ctlHintFadeDur {
				u := max(float32(rem)/float32(ctlHintFadeDur), 0)
				fadeT = u * u * (3 - 2*u)
			}
			rippleT := float32(1)
			if age < ctlHintRippleDur {
				u := float32(age) / float32(ctlHintRippleDur)
				inv := 1 - u
				rippleT = 1 - inv*inv*inv
			}
			flashT := float32(0)
			if age < ctlHintFlashDur {
				u := float32(age) / float32(ctlHintFlashDur)
				flashT = (1 - u) * (1 - u)
			}
			quant := func(v float32) float32 {
				return float32(math.Round(float64(v)*100)) / 100
			}
			ctlHints = append(ctlHints, overlayCtlHintSnap{
				ev:     h.ev,
				enter:  quant(enterT),
				fade:   quant(fadeT),
				ripple: quant(rippleT),
				flash:  quant(flashT),
			})
		}
	}

	var damageFlashes []damageFlashSnap
	if debugModeHasDamage(debugMode) {
		damageFlashes = o.snapshotDamageLocked(now)
	}
	var rebuildFlashes []rebuildFlashSnap
	if debugModeHasRebuilds(debugMode) {
		rebuildFlashes = o.snapshotRebuildsLocked(now)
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
		ctlHints:       ctlHints,
		debugMode:      debugMode,
		damageFlashes:  damageFlashes,
		rebuildFlashes: rebuildFlashes,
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

func backendKindName(b gpu.BackendKind) string {
	switch b {
	case gpu.BackendMetal:
		return "metal"
	case gpu.BackendVulkan:
		return "vulkan"
	case gpu.BackendD3D12:
		return "d3d12"
	default:
		return "software"
	}
}

func (o *Overlay) ensureRuntimeLocked(lw, lh int, scale float32, wantBackend string) bool {
	if scale <= 0 {
		scale = 1
	}
	if wantBackend == "" {
		wantBackend = "software"
	}
	pxW := max(int(float32(max(lw, 1))*scale+0.5), 1)
	pxH := max(int(float32(max(lh, 1))*scale+0.5), 1)
	if o.offscreenR == nil || o.offscreenBackend != wantBackend {
		if o.view != nil {
			o.view.Detach()
			o.view = nil
		}
		if o.offscreenR != nil {
			o.offscreenR.Destroy()
			o.offscreenR = nil
		}
		r, err := rt.NewOffscreenRenderer(wantBackend, pxW, pxH, scale)
		if err != nil || r == nil {
			r, _ = rt.NewOffscreenRenderer("software", pxW, pxH, scale)
		}
		if r == nil {
			return false
		}
		o.offscreenR = r
		o.offscreenBackend = wantBackend
		o.offW, o.offH, o.offScale = pxW, pxH, scale
		o.hasLastSnap = false
		o.lastTexRendered = false
		o.view = uibridge.NewHeadlessView(o.offscreenR, float32(max(lw, 1)), float32(max(lh, 1)), scale, o.renderRoot, ui.RootOpts{DisableDevControl: true}).(*ui.Root)
		return true
	}
	if pxW != o.offW || pxH != o.offH || scale != o.offScale {
		o.offW, o.offH, o.offScale = pxW, pxH, scale
		_ = o.offscreenR.Resize(pxW, pxH, scale)
		if o.view != nil && uibridge.Surface(o.view) != nil {
			uibridge.Surface(o.view).Resize(float32(max(lw, 1)), float32(max(lh, 1)), scale)
		}
		o.hasLastSnap = false
		o.lastTexRendered = false
	}
	return true
}

// Render steps the headless Overlay ui.View and draws to its isolated offscreen renderer.
// When preferGPU is true, the active OS-native GPU backend is selected via rt.NewOffscreenRenderer("auto", ...).
// Main thread only.
func (o *Overlay) Render(lw, lh int, scale float32, preferGPU bool, now time.Time) bool {
	wantBackend := "software"
	if preferGPU {
		wantBackend = "auto"
	}
	return o.renderWithBackend(lw, lh, scale, wantBackend, now)
}

// RenderForBackend steps the headless Overlay ui.View using the offscreen backend
// matching the host renderer so zero-copy GPU texture export shares the same device.
// Main thread only.
func (o *Overlay) RenderForBackend(lw, lh int, scale float32, backend gpu.BackendKind, now time.Time) bool {
	return o.renderWithBackend(lw, lh, scale, backendKindName(backend), now)
}

func (o *Overlay) hasActiveViewWork() bool {
	if o == nil || o.view == nil {
		return true
	}
	if surf := uibridge.Surface(o.view); surf != nil {
		activeCh, hoverLeases := surf.ChannelBank().ActiveCounts()
		if activeCh > 0 || hoverLeases > 0 {
			return true
		}
	}
	return false
}

func (o *Overlay) renderWithBackend(lw, lh int, scale float32, wantBackend string, now time.Time) bool {
	if o == nil {
		return false
	}

	o.mu.Lock()
	if !o.activeLocked(now) {
		o.mu.Unlock()
		return false
	}
	snap := o.snapshotLocked(lw, lh, now)
	st := o.store
	dirty := o.dirty
	o.dirty = false
	o.mu.Unlock()

	if !o.ensureRuntimeLocked(lw, lh, scale, wantBackend) {
		return false
	}
	changed := !o.hasLastSnap || !o.lastSnap.equal(snap) || snap.mode == OverlayBuilding
	if !changed && !dirty && o.lastTexRendered && !o.hasActiveViewWork() {
		o.lastRendered = false
		return true
	}
	o.renderSnap = snap
	o.renderStore = st
	if changed {
		o.lastSnap = snap
		o.hasLastSnap = true
		o.rev.Set(o.rev.Peek() + 1)
		uibridge.RebuildFrame(o.view)
	}
	dt := 16 * time.Millisecond
	if !o.lastStepAt.IsZero() {
		d := now.Sub(o.lastStepAt)
		if d > 0 && d < 50*time.Millisecond {
			dt = d
		}
	}
	o.lastStepAt = now
	stepRendered, _ := uibridge.StepFrame(o.view, dt, now.Sub(o.baseTime))
	o.lastTexRendered = true
	o.lastRendered = changed || stepRendered
	return true
}

// LastRenderChanged reports whether the most recent Render call modified overlay pixels.
// Main thread only.
func (o *Overlay) LastRenderChanged() bool {
	return o != nil && o.lastRendered
}

// AppendContentBounds appends conservative DIP damage rectangles covering visible overlay
// widgets/highlights so Host compositing preserves Process B partial damage. Main thread only.
func (o *Overlay) AppendContentBounds(dst []geom.RectF) []geom.RectF {
	if o == nil || o.view == nil || uibridge.Surface(o.view) == nil {
		return dst
	}
	ws := uibridge.Surface(o.view).WorkScene()
	if len(ws.Items) == 0 {
		return dst
	}
	var union geom.RectF
	hasUnion := false
	for i := range ws.Items {
		it := ws.Items[i]
		var lr geom.RectF
		if i < len(ws.Bounds) {
			b := ws.Bounds[i]
			lr = geom.RectF{X: float64(b.LX0), Y: float64(b.LY0), W: float64(b.LX1 - b.LX0), H: float64(b.LY1 - b.LY0)}
		} else {
			lr = geom.RectF{X: float64(it.Geom[0]), Y: float64(it.Geom[1]), W: float64(it.Geom[2]), H: float64(it.Geom[3])}
		}
		if lr.W <= 0 || lr.H <= 0 {
			continue
		}
		xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
		wr := lr
		if int(xfIdx) < len(ws.Transforms) {
			if proj, ok := scene.ProjectRectH(ws.Transforms[xfIdx], lr); ok {
				wr = proj
			}
		}
		wr = geom.RectF{
			X: math.Floor(wr.X) - 2,
			Y: math.Floor(wr.Y) - 2,
			W: math.Ceil(wr.X+wr.W) - math.Floor(wr.X) + 4,
			H: math.Ceil(wr.Y+wr.H) - math.Floor(wr.Y) + 4,
		}
		if wr.W <= 0 || wr.H <= 0 {
			continue
		}
		if !hasUnion {
			union = wr
			hasUnion = true
		} else {
			x0 := min(union.X, wr.X)
			y0 := min(union.Y, wr.Y)
			x1 := max(union.X+union.W, wr.X+wr.W)
			y1 := max(union.Y+union.H, wr.Y+wr.H)
			// Emit separate rect if union would swallow too much dead space across corners.
			mergedArea := (x1 - x0) * (y1 - y0)
			sumArea := union.W*union.H + wr.W*wr.H
			if mergedArea > sumArea*2.5 {
				dst = append(dst, union)
				union = wr
			} else {
				union = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			}
		}
	}
	if hasUnion {
		dst = append(dst, union)
	}
	return dst
}

// ExportTexture returns the offscreen GPU texture descriptor (Metal/IOSurface, Vulkan VkImage,
// or D3D12 DXGI shared texture) when supported by the active offscreen renderer.
// Main thread only.
func (o *Overlay) ExportTexture() (gpu.ExternalTextureDesc, bool) {
	if o == nil {
		return gpu.ExternalTextureDesc{}, false
	}
	if exp, ok := o.offscreenR.(gpu.OffscreenTargetExporter); ok {
		return exp.ExportOffscreenTexture()
	}
	return gpu.ExternalTextureDesc{}, false
}

// ReadbackPixels reads back RGBA8 premultiplied overlay pixels into dst when supported.
// Main thread only.
func (o *Overlay) ReadbackPixels(dst []byte) (pix []byte, stride, w, h int, ok bool) {
	if o == nil {
		return nil, 0, 0, 0, false
	}
	r, pxW, pxH := o.offscreenR, o.offW, o.offH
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
// Error Card, In-Window Drawer) and reports both the OS driver outcome and whether
// the overlay intercepted the event instead of passing it through to Process B.
// Main thread only.
func (o *Overlay) RouteEvent(ev driver.SurfaceEvent) (driver.EventOutcome, bool) {
	if o == nil {
		return driver.OutcomeIgnored, false
	}
	now := o.nowFn()
	o.mu.Lock()
	active := o.activeLocked(now)
	mode := o.mode
	scrubActive := o.scrubActive
	inWindowOpen := o.inWindowOpen
	onExitScrub := o.onExitScrub
	o.mu.Unlock()
	view := o.view

	if !active {
		return driver.OutcomeIgnored, false
	}
	switch ev.Kind {
	case input.DragRegionAt, input.PointerDown, input.PointerMove, input.PointerUp, input.PointerCancel, input.PointerScroll,
		input.KeyPressed, input.KeyReleased, input.TextInput, input.TextComposition:
	default:
		// Never swallow lifecycle/pacing/drag events (e.g. SurfaceFrame, SurfaceResize, DataDrag*).
		return driver.OutcomeIgnored, false
	}
	if mode == OverlayError {
		if ev.Kind == input.DragRegionAt {
			return driver.OutcomeIgnored, true
		}
		if view == nil {
			return driver.OutcomeIgnored, false
		}
		if ev.Kind == input.KeyPressed && ev.Key == input.KeyEscape {
			o.triggerDismiss()
			return driver.OutcomeHandled, true
		}
		o.mu.Lock()
		o.inRouteEvent = true
		o.mu.Unlock()
		uibridge.DispatchEvent(view, ev)
		actions := o.takePendingRouteActionsLocked()
		o.notifyDirty()
		runActions(actions)
		return driver.OutcomeHandled, true
	}
	if view == nil {
		return driver.OutcomeIgnored, false
	}
	if scrubActive && ev.Kind == input.KeyPressed && ev.Key == input.KeyEscape {
		if onExitScrub != nil {
			onExitScrub()
		}
		return driver.OutcomeHandled, true
	}

	switch ev.Kind {
	case input.DragRegionAt, input.PointerDown, input.PointerMove, input.PointerUp, input.PointerCancel, input.PointerScroll:
		surf := uibridge.Surface(view)
		if surf == nil {
			return driver.OutcomeIgnored, false
		}
		captured := surf.Router().Captured() != 0
		if ev.Kind == input.DragRegionAt {
			if captured {
				return driver.OutcomeIgnored, true
			}
			top, hitOK := surf.HitIndex().TopHit(ev.X, ev.Y, surf.WorkScene().Transforms, surf.WorkScene().Clips, surf.DIPViewport())
			if hitOK && top.Flags&hit.FlagPassThrough == 0 {
				return driver.OutcomeIgnored, true
			}
			return driver.OutcomeIgnored, false
		}
		if captured {
			o.mu.Lock()
			o.inRouteEvent = true
			o.mu.Unlock()
			uibridge.DispatchEvent(view, ev)
			actions := o.takePendingRouteActionsLocked()
			o.notifyDirty()
			runActions(actions)
			return driver.OutcomeHandled, true
		}
		top, hitOK := surf.HitIndex().TopHit(ev.X, ev.Y, surf.WorkScene().Transforms, surf.WorkScene().Clips, surf.DIPViewport())
		if hitOK && top.Flags&hit.FlagPassThrough == 0 {
			o.mu.Lock()
			o.inRouteEvent = true
			o.dirty = true
			o.mu.Unlock()
			out := uibridge.DispatchEvent(view, ev)
			actions := o.takePendingRouteActionsLocked()
			if out != input.OutcomeIgnored || ev.Kind != input.PointerMove || len(actions) > 0 {
				o.notifyDirty()
				runActions(actions)
				return driver.OutcomeHandled, true
			}
			return driver.OutcomeIgnored, false
		}
		return driver.OutcomeIgnored, false
	case input.KeyPressed, input.KeyReleased, input.TextInput, input.TextComposition:
		if !inWindowOpen {
			return driver.OutcomeIgnored, false
		}
		surf := uibridge.Surface(view)
		if surf == nil || (surf.Router().Focused() == 0 && !view.FocusTakesText()) {
			return driver.OutcomeIgnored, false
		}
		o.mu.Lock()
		o.inRouteEvent = true
		o.mu.Unlock()
		uibridge.DispatchEvent(view, ev)
		actions := o.takePendingRouteActionsLocked()
		o.notifyDirty()
		runActions(actions)
		return driver.OutcomeHandled, true
	default:
		return driver.OutcomeIgnored, false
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

// Destroy tears down the offscreen Overlay view and renderer. Main thread only.
func (o *Overlay) Destroy() {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.closed = true
	o.mu.Unlock()

	view := o.view
	r := o.offscreenR
	o.view = nil
	o.offscreenR = nil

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
