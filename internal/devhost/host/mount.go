package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

type mountAsyncTask struct {
	work   func()
	onDone func()
}

type mountManager struct {
	h      *Host
	mu     sync.Mutex
	st     *devtools.Store
	cli    *hostDevClient
	cfg    ctl.MountConfig
	active ctl.MountConfig
	picker pickerController

	// Coalescing off-main-thread DevTools refresh & RPC worker.
	workerOnce   sync.Once
	workerStop   chan struct{}
	workerWake   chan struct{}
	pendingMask  atomic.Uint32
	closedAtomic atomic.Bool
	asyncMu      sync.Mutex
	asyncQueue   []mountAsyncTask

	// External DevTools window state — main thread owned.
	winGen       atomic.Uint64
	devWin       driver.Window
	devSurf      *engine.Surface
	devView      *ui.View
	devRT        *engine.Runtime
	devConn      *content.Conn
	tracker          *driver.CompanionTracker
	inFullScreen     bool
	userCustomWidth  bool
	userCustomHeight bool
	closed           bool
}

func newMountManager(h *Host) *mountManager {
	def := ctl.MountConfig{
		Mode:   ctl.MountInWindow,
		Edge:   "bottom",
		Width:  420,
		Height: 280,
	}
	if h != nil && driver.SupportsAttachedPanel(h.b) {
		def = ctl.MountConfig{
			Mode:   ctl.MountAttachedPanel,
			Edge:   "right",
			Width:  360,
			Height: 640,
		}
	}
	return &mountManager{
		h:          h,
		cfg:        def,
		active:     def,
		workerStop: make(chan struct{}),
		workerWake: make(chan struct{}, 1),
	}
}

func (m *mountManager) config() ctl.MountConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *mountManager) isOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.Open
}

func (m *mountManager) isPickerActive() bool {
	m.mu.Lock()
	st := m.st
	m.mu.Unlock()
	return st != nil && st.PickerActive.Peek()
}

func (m *mountManager) ensureStore() *devtools.Store {
	m.mu.Lock()
	if m.st != nil {
		st := m.st
		m.mu.Unlock()
		return st
	}
	cli := &hostDevClient{h: m.h, m: m}
	st := devtools.NewStore(cli)
	cfg := m.cfg
	m.cli = cli
	m.st = st
	m.mu.Unlock()

	st.Mount.Set(cfg)
	st.RunAsync = func(work func(), onDone func()) {
		m.enqueueAsync(work, onDone)
	}
	st.OnPickToggle = func(active bool) {
		m.picker.reset()
		if active {
			m.scheduleRefresh(devtools.RefreshMaskTree)
		}
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlay()
	}
	st.OnOverlayPinsChange = func() {
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlay()
		if m.h != nil && m.h.ready.Load() {
			m.h.runOnMainSafe(m.wakeDevSurfaceOnMain)
		}
	}
	st.OnHoverNodeChange = func(_ *ui.DevNodeInfo) {
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlay()
		if m.h != nil && m.h.ready.Load() {
			m.h.runOnMainSafe(m.wakeDevSurfaceOnMain)
		}
	}
	st.OnSelectNodeChange = func(_ *ui.DevNodeInfo) {
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlay()
		if m.h != nil && m.h.ready.Load() {
			m.h.runOnMainSafe(m.wakeDevSurfaceOnMain)
		}
	}
	st.OnMountRequest = func(req ctl.MountConfig) {
		_, _ = m.ApplyConfig(req)
	}
	st.OnScrubChange = func(capID uint64, maxPrim, maxBatch int) {
		m.h.setScrubLimits(capID, maxPrim, maxBatch)
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlay()
	}
	st.OnCopyText = func(txt string) {
		if m.h != nil && m.h.b != nil {
			if cb := m.h.b.Clipboard(); cb != nil {
				cb.WriteText(txt)
			}
		}
	}
	return st
}

func (m *mountManager) Toggle() {
	m.mu.Lock()
	cur := m.cfg
	m.mu.Unlock()
	cur.Open = !cur.Open
	_, _ = m.ApplyConfig(cur)
}

func (m *mountManager) Open() error {
	m.mu.Lock()
	cur := m.cfg
	m.mu.Unlock()
	if cur.Open {
		if m.h != nil && m.h.ready.Load() {
			m.h.runOnMainSafe(m.wakeDevSurfaceOnMain)
		}
		return nil
	}
	cur.Open = true
	_, err := m.ApplyConfig(cur)
	return err
}

func (m *mountManager) CloseDevTools() {
	if st := m.getStore(); st != nil {
		if st.ScrubMaxPrim.Peek() >= 0 || st.ScrubMaxBatch.Peek() >= 0 {
			st.SetScrubLimit(-1, -1)
		}
	}
	m.mu.Lock()
	cur := m.cfg
	m.mu.Unlock()
	if !cur.Open {
		return
	}
	cur.Open = false
	_, _ = m.ApplyConfig(cur)
}

func (m *mountManager) TogglePicker() {
	st := m.ensureStore()
	st.TogglePicker()
}

func (m *mountManager) OpenOverrideTab() {
	st := m.ensureStore()
	if st.ScrubMaxPrim.Peek() >= 0 || st.ScrubMaxBatch.Peek() >= 0 {
		st.ActiveTab.Set(devtools.TabPerf)
		m.scheduleRefresh(devtools.RefreshMaskPerf)
	} else {
		st.ActiveTab.Set(devtools.TabControls)
		m.scheduleRefresh(devtools.RefreshMaskControls)
	}
	_ = m.Open()
	if m.h != nil && m.h.ready.Load() {
		m.h.runOnMainSafe(m.wakeDevSurfaceOnMain)
	}
	m.h.syncOverlayFromMount()
	m.h.requestOrRenderOverlay()
}

func (m *mountManager) OpenDiagnosticsTab() {
	st := m.ensureStore()
	_, _, warnCount, jankCount := isOverrideActive(st)
	if jankCount > 0 {
		st.JumpToJank(0)
		m.scheduleRefresh(devtools.RefreshMaskPerf | devtools.RefreshMaskL1)
	} else if warnCount > 0 {
		st.ActiveTab.Set(devtools.TabControls)
		if len(st.AuditLayout.Issues) > 0 && st.AuditLayout.Issues[0].NodeID != 0 {
			st.SelectNode(st.AuditLayout.Issues[0].NodeID)
		}
		m.scheduleRefresh(devtools.RefreshMaskControls)
	}
	_ = m.Open()
	if m.h != nil && m.h.ready.Load() {
		m.h.runOnMainSafe(m.wakeDevSurfaceOnMain)
	}
	m.h.syncOverlayFromMount()
	m.h.requestOrRenderOverlay()
}

func (m *mountManager) normalizeConfig(cfg ctl.MountConfig) ctl.MountConfig {
	m.mu.Lock()
	prev := m.cfg
	m.mu.Unlock()

	if cfg.Mode == "" {
		cfg.Mode = prev.Mode
		if cfg.Mode == "" {
			cfg.Mode = ctl.MountInWindow
		}
	}
	if cfg.Mode == ctl.MountAttachedPanel && !driver.SupportsAttachedPanel(m.h.b) {
		cfg.Mode = ctl.MountInWindow
	}
	cfg.Edge = strings.ToLower(strings.TrimSpace(cfg.Edge))
	switch cfg.Mode {
	case ctl.MountAttachedPanel:
		if cfg.Edge == "" {
			cfg.Edge = "right"
		}
		if cfg.Width <= 0 {
			cfg.Width = 360
		}
		if cfg.Height <= 0 {
			cfg.Height = 640
		}
	case ctl.MountDetachedWindow:
		if cfg.Width <= 0 {
			cfg.Width = 520
		}
		if cfg.Height <= 0 {
			cfg.Height = 680
		}
	default: // ctl.MountInWindow
		cfg.Mode = ctl.MountInWindow
		if cfg.Edge == "" {
			cfg.Edge = "bottom"
		}
		if cfg.Width <= 0 {
			cfg.Width = 420
		}
		if cfg.Height <= 0 {
			cfg.Height = 280
		}
	}
	return cfg
}

// ApplyConfig hot-switches DevTools cleanly across MountInWindow,
// MountAttachedPanel, and MountDetachedWindow.
func (m *mountManager) ApplyConfig(cfg ctl.MountConfig) (ctl.MountConfig, error) {
	if m == nil || m.h == nil {
		return cfg, nil
	}
	norm := m.normalizeConfig(cfg)
	st := m.ensureStore()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return norm, errors.New("devhost/host: mountManager closed")
	}
	inFS := m.inFullScreen
	eff := norm
	if eff.Open && eff.Mode == ctl.MountAttachedPanel && (inFS || (m.h.win != nil && m.h.win.IsFullScreen())) {
		eff.Mode = ctl.MountInWindow
		eff.Edge = "bottom"
	}
	prevCfg := m.cfg
	prevActive := m.active
	m.cfg = norm
	m.active = eff
	m.mu.Unlock()

	if st.Mount.Peek() != norm {
		st.Mount.Set(norm)
	}

	// Fast idempotent return when active state already matches (e.g. Store.RequestMount -> ctlBridge).
	if prevCfg == norm && prevActive == eff && m.runtimeMatchesOnMain(eff) {
		m.h.syncOverlayFromMount()
		return norm, nil
	}

	needRefresh := eff.Open && !prevActive.Open
	applyFn := func() {
		m.applyEffectiveOnMain(eff)
		if eff.Open {
			m.refreshAtlasStatsOnMain()
			if needRefresh {
				m.scheduleRefresh(devtools.RefreshMaskTab)
			}
		}
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlayOnMain()
	}

	if m.h.ready.Load() {
		m.h.runOnMainSafe(applyFn)
	} else {
		m.h.syncOverlayFromMount()
	}
	return norm, nil
}

func (m *mountManager) runtimeMatchesOnMain(eff ctl.MountConfig) bool {
	if !m.h.ready.Load() || !m.h.b.IsMainThread() {
		return false
	}
	if !eff.Open || eff.Mode == ctl.MountInWindow {
		return m.devWin == nil
	}
	if eff.Mode == ctl.MountAttachedPanel {
		return m.devWin != nil && m.tracker != nil
	}
	if eff.Mode == ctl.MountDetachedWindow {
		return m.devWin != nil && m.tracker == nil
	}
	return false
}

func (m *mountManager) applyEffectiveOnMain(eff ctl.MountConfig) {
	if !eff.Open || eff.Mode == ctl.MountInWindow {
		m.closeExternalWindowOnMain()
		return
	}

	if eff.Mode == ctl.MountAttachedPanel {
		if m.h.win == nil || !driver.SupportsAttachedPanel(m.h.b) {
			m.closeExternalWindowOnMain()
			m.mu.Lock()
			m.active.Mode = ctl.MountInWindow
			m.mu.Unlock()
			return
		}
		m.mu.Lock()
		customW, customH := m.userCustomWidth, m.userCustomHeight
		m.mu.Unlock()
		if m.devWin != nil && m.tracker != nil {
			m.tracker.SetEdge(parseCompanionEdge(eff.Edge))
			m.tracker.SetSize(companionSizeForConfig(eff, customW, customH))
			m.tracker.Sync()
			m.devWin.ShowInactive()
			return
		}
		m.closeExternalWindowOnMain()
		if err := m.openExternalWindowOnMain(eff, true); err != nil {
			m.mu.Lock()
			m.active.Mode = ctl.MountInWindow
			m.mu.Unlock()
		}
		return
	}

	// ctl.MountDetachedWindow
	if m.devWin != nil && m.tracker == nil {
		b := m.devWin.Bounds()
		if eff.Width > 0 && eff.Height > 0 && (b.Width != eff.Width || b.Height != eff.Height) {
			b.Width = eff.Width
			b.Height = eff.Height
			m.devWin.SetBounds(b)
		}
		m.devWin.Show()
		return
	}
	m.closeExternalWindowOnMain()
	if err := m.openExternalWindowOnMain(eff, false); err != nil {
		m.mu.Lock()
		m.active.Mode = ctl.MountInWindow
		m.mu.Unlock()
	}
}

func (m *mountManager) openExternalWindowOnMain(eff ctl.MountConfig, attached bool) error {
	h := m.h
	st := m.ensureStore()
	gen := m.winGen.Add(1)

	var winOpts *driver.WindowOptions
	if attached {
		winOpts = &driver.WindowOptions{
			Title:          "Etch DevTools",
			Width:          eff.Width,
			Height:         eff.Height,
			UseContentSize: true,
			MinSize:        driver.Size{Width: 300, Height: 360},
			Parent:         h.win,
			Panel:          true,
			AttachedPanel:  true,
			Frameless:      true,
			CornerRadius:   10,
			Resizable:      true,
			Movable:        false,
			Closable:       false,
			Minimizable:    false,
			Maximizable:    false,
			Focusable:      true,
			HasShadow:      true,
			Opacity:        1,
			Surface:        true,
		}
	} else {
		winOpts = &driver.WindowOptions{
			Title:       "Etch DevTools",
			Width:       eff.Width,
			Height:      eff.Height,
			Center:      true,
			Frameless:   false,
			Resizable:   true,
			Movable:     true,
			Closable:    true,
			Focusable:   true,
			Maximizable: true,
			Minimizable: true,
			HasShadow:   true,
			Opacity:     1,
			Surface:     true,
		}
	}

	wh := &devToolsWinHandler{m: m, gen: gen}
	win, err := h.b.NewWindow(winOpts, wh)
	if err != nil {
		return err
	}
	sHost := win.Surface()
	if sHost == nil {
		m.winGen.Add(1)
		win.Close()
		return errors.New("devhost/host: devtools window returned nil Surface")
	}

	rt := engine.NewRuntime(engine.RuntimeOptions{
		Backend: h.cfg.GPUPref,
		Probe:   probe.NewRecorder(false),
	})
	view, err := ui.BindSurface(func(c *ui.Ctx) {
		devtools.RenderView(c, st)
	}, ui.ViewOptions{}, func(cb engine.Callbacks) (*engine.Runtime, *engine.Surface, error) {
		return rt, engine.NewSurface(engine.SurfaceOptions{
			Runtime:          rt,
			Callbacks:        cb,
			NoResidencyTimer: true,
		}), nil
	})
	if err != nil {
		m.winGen.Add(1)
		rt.Close()
		win.Close()
		return err
	}

	_, _, scale := sHost.Size()
	if scale <= 0 {
		scale = 1
	}
	refreshPeriod := time.Second / 60
	if hz := h.detectRefreshRate(); hz > 0 {
		refreshPeriod = time.Duration(float64(time.Second) / hz)
	}
	conn := &content.Conn{
		Surface:   sHost,
		Host:      sHost,
		Clipboard: h.b.Clipboard(),
		Env: content.Env{
			Dark:          true,
			Scale:         scale,
			RefreshPeriod: refreshPeriod,
			Focused:       !attached,
		},
		Post: func(fn func()) {
			h.postMain(fn)
		},
		Invalidate: func() {
			if view != nil && view.Surface() != nil {
				view.Surface().MarkDirty(content.DirtyTree)
			}
		},
	}
	wh.conn = conn
	view.Content().AttachContent(conn)
	if view.Surface() != nil {
		view.Surface().MarkDirty(content.DirtyTree)
	}

	m.devWin = win
	m.devRT = rt
	m.devView = view
	m.devSurf = view.Surface()
	m.devConn = conn

	if attached {
		m.mu.Lock()
		customW, customH := m.userCustomWidth, m.userCustomHeight
		m.mu.Unlock()
		m.tracker = driver.NewCompanionTracker(h.b, h.win, win, parseCompanionEdge(eff.Edge), companionSizeForConfig(eff, customW, customH), 2)
		win.ShowInactive()
		m.tracker.Sync()
	} else {
		m.tracker = nil
		win.Show()
	}
	if view.Surface() != nil {
		view.Surface().MarkDirty(content.DirtyTree)
	}
	sHost.RequestFrame(driver.FrameImmediate)
	return nil
}

func (m *mountManager) closeExternalWindowOnMain() {
	m.winGen.Add(1)
	tr := m.tracker
	view := m.devView
	surf := m.devSurf
	rt := m.devRT
	win := m.devWin
	m.tracker = nil
	m.devView = nil
	m.devSurf = nil
	m.devRT = nil
	m.devWin = nil
	m.devConn = nil
	_ = tr

	if view != nil {
		view.Detach()
	}
	if surf != nil {
		surf.Detach()
	}
	if win != nil {
		win.Close()
	}
	if rt != nil {
		rt.Close()
	}
}

func (m *mountManager) OnParentMovedOrResized() {
	if m == nil || m.tracker == nil {
		return
	}
	m.tracker.Sync()
}

func (m *mountManager) OnParentFullScreen(inFS bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.inFullScreen = inFS
	cfg := m.cfg
	m.mu.Unlock()

	if m.tracker != nil {
		fallback := m.tracker.OnParentFullScreen(inFS)
		m.mu.Lock()
		if fallback && cfg.Open {
			m.active.Mode = ctl.MountInWindow
			m.active.Open = true
		} else {
			m.active = cfg
		}
		m.mu.Unlock()
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlayOnMain()
		return
	}

	if cfg.Open && cfg.Mode == ctl.MountAttachedPanel {
		m.mu.Lock()
		if inFS {
			m.active.Mode = ctl.MountInWindow
			m.active.Open = true
		} else {
			m.active = cfg
		}
		eff := m.active
		m.mu.Unlock()
		if !inFS {
			m.applyEffectiveOnMain(eff)
		}
		m.h.syncOverlayFromMount()
		m.h.requestOrRenderOverlayOnMain()
	}
}

func (m *mountManager) OnParentRecreated() {
	if m == nil {
		return
	}
	m.mu.Lock()
	eff := m.active
	m.mu.Unlock()
	if eff.Open && eff.Mode == ctl.MountAttachedPanel && m.devWin != nil {
		m.closeExternalWindowOnMain()
		m.applyEffectiveOnMain(eff)
	}
}

func (m *mountManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.closedAtomic.Store(true)
	stopCh := m.workerStop
	m.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
	}
	m.asyncMu.Lock()
	m.asyncQueue = nil
	m.asyncMu.Unlock()

	m.closeExternalWindowOnMain()
}

func (m *mountManager) getStore() *devtools.Store {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	st := m.st
	m.mu.Unlock()
	return st
}

func (m *mountManager) wakeDevSurfaceOnMain() {
	if m == nil || m.devSurf == nil {
		return
	}
	m.devSurf.MarkDirty(content.DirtyTree)
	m.devSurf.RequestFrame(probe.WakeDirty)
}

func (m *mountManager) refreshAtlasStatsOnMain() {
	if m == nil || m.h == nil {
		return
	}
	st := m.getStore()
	if st == nil {
		return
	}
	snap := m.h.collectAtlasSnapshotOnMain()
	st.UpdateAtlas(snap)
}

func (m *mountManager) ensureWorker() {
	if m == nil || m.closedAtomic.Load() {
		return
	}
	m.workerOnce.Do(func() {
		if m.workerStop == nil {
			m.workerStop = make(chan struct{})
		}
		if m.workerWake == nil {
			m.workerWake = make(chan struct{}, 1)
		}
		go m.runBackgroundWorker()
	})
}

func (m *mountManager) scheduleRefresh(mask uint32) {
	if m == nil || m.h == nil || m.closedAtomic.Load() || mask == devtools.RefreshMaskNone {
		return
	}
	m.ensureWorker()
	m.pendingMask.Or(mask)
	select {
	case m.workerWake <- struct{}{}:
	default:
	}
}

func (m *mountManager) enqueueAsync(work func(), onDone func()) {
	if m == nil || m.h == nil || m.closedAtomic.Load() {
		return
	}
	m.ensureWorker()
	m.asyncMu.Lock()
	m.asyncQueue = append(m.asyncQueue, mountAsyncTask{work: work, onDone: onDone})
	m.asyncMu.Unlock()
	select {
	case m.workerWake <- struct{}{}:
	default:
	}
}

func (m *mountManager) popAsyncTask() (mountAsyncTask, bool) {
	m.asyncMu.Lock()
	defer m.asyncMu.Unlock()
	if len(m.asyncQueue) == 0 {
		return mountAsyncTask{}, false
	}
	task := m.asyncQueue[0]
	copy(m.asyncQueue, m.asyncQueue[1:])
	m.asyncQueue[len(m.asyncQueue)-1] = mountAsyncTask{}
	m.asyncQueue = m.asyncQueue[:len(m.asyncQueue)-1]
	return task, true
}

func (m *mountManager) runBackgroundWorker() {
	for {
		select {
		case <-m.workerStop:
			return
		case <-m.workerWake:
		}
		for {
			if m.closedAtomic.Load() {
				return
			}
			if task, ok := m.popAsyncTask(); ok {
				if task.work != nil {
					task.work()
				}
				m.postRefreshDone(task.onDone, task.onDone == nil)
				continue
			}
			mask := m.pendingMask.Swap(0)
			if mask == 0 {
				break
			}
			m.runRefreshMask(mask)
		}
	}
}

func (m *mountManager) runRefreshMask(mask uint32) {
	st := m.getStore()
	if st == nil || m.closedAtomic.Load() {
		return
	}
	if m.cli != nil && !st.HasCapabilities() {
		if caps, err := m.cli.Capabilities(); err == nil {
			st.SetCapabilities(caps)
		}
	}
	if mask&devtools.RefreshMaskAll != 0 {
		st.RefreshAllSync()
	} else {
		if mask&devtools.RefreshMaskTab != 0 {
			_ = st.RefreshForTabSync(st.ActiveTab.Peek())
		}
		if mask&devtools.RefreshMaskTree != 0 {
			_ = st.RefreshTreeSync()
		}
		if mask&devtools.RefreshMaskAuditLayout != 0 {
			_ = st.RefreshAuditLayoutSync()
		}
		if mask&devtools.RefreshMaskPerf != 0 {
			_ = st.RefreshPerfSync()
		}
		if mask&devtools.RefreshMaskL1 != 0 {
			_ = st.RefreshL1Sync()
		}
		if mask&devtools.RefreshMaskControls != 0 {
			_ = st.RefreshControlsSync()
		}
		if mask&devtools.RefreshMaskVault != 0 {
			_ = st.RefreshVaultSync()
		}
	}
	m.postRefreshDone(nil, true)
}

func (m *mountManager) postRefreshDone(onDone func(), bump bool) {
	if m == nil || m.h == nil || m.closedAtomic.Load() {
		return
	}
	st := m.getStore()
	m.h.postMain(func() {
		if m.closedAtomic.Load() {
			return
		}
		if onDone != nil {
			onDone()
		}
		if st != nil {
			if st.ActiveTab.Peek() == devtools.TabPerf {
				m.refreshAtlasStatsOnMain()
			}
			if bump {
				st.Bump()
			}
		}
		m.wakeDevSurfaceOnMain()
		m.h.syncOverlayFromMount()
		m.h.renderCompositeOnMain()
	})
}

func (h *Host) collectAtlasSnapshotOnMain() devtools.AtlasSnapshot {
	var snap devtools.AtlasSnapshot
	addAtlas := func(kind string, pa *atlas.PagedAtlas) {
		if pa == nil {
			return
		}
		as := pa.Stats()
		snap.Kinds = append(snap.Kinds, devtools.AtlasKindStats{
			Kind:         kind,
			Pages:        as.Pages,
			ActivePages:  as.ActivePages,
			PinnedPages:  as.PinnedPages,
			UsedArea:     as.UsedArea,
			TotalArea:    as.TotalArea,
			BackingBytes: as.BackingBytes,
		})
		snap.TotalBytes += uint64(as.BackingBytes)
	}
	addAtlas("Mask", h.appRes.MaskAtlas)
	addAtlas("Shape", h.appRes.ShapeAtlas)
	addAtlas("Color", h.appRes.ColorAtlas)
	if h.appRes.Images != nil {
		snap.ImageCount = h.appRes.Images.Len()
		snap.ImageBytes = h.appRes.Images.UsedBytes()
		snap.TotalBytes += snap.ImageBytes
	}
	return snap
}

func (h *Host) syncOverlayFromMount() {
	if h == nil || h.overlay == nil || h.mount == nil {
		return
	}
	h.mount.mu.Lock()
	st := h.mount.st
	active := h.mount.active
	h.mount.mu.Unlock()

	inWinOpen := active.Open && active.Mode == ctl.MountInWindow
	ovr, scrub, warnCount, jankCount := isOverrideActive(st)
	h.overlay.SetDevToolsState(st, active.Open, inWinOpen, active, ovr, scrub, warnCount, jankCount)
}

func (h *Host) requestOrRenderOverlay() {
	if h == nil || h.surf == nil {
		return
	}
	if h.ready.Load() && h.b != nil && h.b.IsMainThread() {
		h.requestOrRenderOverlayOnMain()
		return
	}
	h.requestOverlayFrame(driver.FrameImmediate)
}

func (h *Host) requestOrRenderOverlayOnMain() {
	if h == nil || h.surf == nil {
		return
	}
	h.surf.RequestFrame(driver.FrameImmediate)
}

type devToolsWinHandler struct {
	m    *mountManager
	gen  uint64
	conn *content.Conn
}

func (w *devToolsWinHandler) active() bool      { return w.m != nil && w.gen == w.m.winGen.Load() }
func (w *devToolsWinHandler) ShouldClose() bool { return true }
func (w *devToolsWinHandler) Closed() {
	if !w.active() {
		return
	}
	m := w.m
	m.winGen.Add(1)
	view := m.devView
	surf := m.devSurf
	rt := m.devRT
	m.tracker = nil
	m.devView = nil
	m.devSurf = nil
	m.devRT = nil
	m.devWin = nil
	m.devConn = nil
	if view != nil {
		view.Detach()
	}
	if surf != nil {
		surf.Detach()
	}
	if rt != nil {
		rt.Close()
	}
	m.mu.Lock()
	m.cfg.Open = false
	m.active.Open = false
	cfg := m.cfg
	st := m.st
	m.mu.Unlock()
	if st != nil && (st.ScrubMaxPrim.Peek() >= 0 || st.ScrubMaxBatch.Peek() >= 0) {
		st.SetScrubLimit(-1, -1)
	}
	if st != nil && st.Mount.Peek() != cfg {
		st.Mount.Set(cfg)
	}
	if m.h.bridge != nil {
		m.h.bridge.mountMu.Lock()
		m.h.bridge.mount = cfg
		m.h.bridge.mountMu.Unlock()
	}
	m.h.syncOverlayFromMount()
	m.h.requestOrRenderOverlayOnMain()
}
func (w *devToolsWinHandler) Focused() {
	if w.active() && w.conn != nil {
		w.conn.Env.Focused = true
		if w.conn.EnvChanged != nil {
			w.conn.EnvChanged(w.conn.Env, content.EnvFocused)
		}
		w.m.wakeDevSurfaceOnMain()
	}
}
func (w *devToolsWinHandler) Blurred() {
	if w.active() && w.conn != nil {
		w.conn.Env.Focused = false
		if w.conn.EnvChanged != nil {
			w.conn.EnvChanged(w.conn.Env, content.EnvFocused)
		}
	}
}
func (w *devToolsWinHandler) MenuItemClicked(int) {}
func (w *devToolsWinHandler) Resized() {
	if w.active() {
		w.m.onDevWindowResizedOnMain()
	}
}
func (w *devToolsWinHandler) Moved()             {}
func (w *devToolsWinHandler) Minimized()          {}
func (w *devToolsWinHandler) Restored()           {}
func (w *devToolsWinHandler) Maximized()          {}
func (w *devToolsWinHandler) Unmaximized()        {}
func (w *devToolsWinHandler) EnteredFullScreen()  {}
func (w *devToolsWinHandler) LeftFullScreen()     {}
func (w *devToolsWinHandler) TitleBarChanged()    {}
func (w *devToolsWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if !w.active() || w.conn == nil || w.conn.Event == nil {
		return driver.OutcomeIgnored
	}
	return w.conn.Event(ev)
}

func parseCompanionEdge(edge string) driver.CompanionEdge {
	switch strings.ToLower(strings.TrimSpace(edge)) {
	case "left":
		return driver.CompanionLeft
	case "bottom":
		return driver.CompanionBottom
	case "top":
		return driver.CompanionTop
	default:
		return driver.CompanionRight
	}
}

func companionSizeForConfig(cfg ctl.MountConfig, customW, customH bool) driver.Size {
	switch parseCompanionEdge(cfg.Edge) {
	case driver.CompanionBottom, driver.CompanionTop:
		w := 0
		if customW && cfg.Width > 0 {
			w = cfg.Width
		}
		return driver.Size{Width: w, Height: cfg.Height}
	default:
		h := 0
		if customH && cfg.Height > 0 {
			h = cfg.Height
		}
		return driver.Size{Width: cfg.Width, Height: h}
	}
}

func (m *mountManager) onDevWindowResizedOnMain() {
	if m == nil || m.devWin == nil {
		return
	}
	var newW, newH int
	var customW, customH bool
	var changed bool

	if m.tracker != nil {
		sz, ok := m.tracker.AdoptCurrentSize()
		if !ok {
			return
		}
		changed = true
		newW = sz.Width
		newH = sz.Height
		switch parseCompanionEdge(m.cfg.Edge) {
		case driver.CompanionBottom, driver.CompanionTop:
			if newW > 0 {
				customW = true
			}
		default:
			if newH > 0 {
				customH = true
			}
		}
	} else {
		b := m.devWin.Bounds()
		if b.Width <= 0 || b.Height <= 0 {
			return
		}
		newW = b.Width
		newH = b.Height
		changed = true
	}
	if !changed {
		return
	}

	m.mu.Lock()
	if newW > 0 {
		m.cfg.Width = newW
		m.active.Width = newW
	}
	if newH > 0 {
		m.cfg.Height = newH
		m.active.Height = newH
	}
	if customW {
		m.userCustomWidth = true
	}
	if customH {
		m.userCustomHeight = true
	}
	cfg := m.cfg
	st := m.st
	m.mu.Unlock()

	if st != nil && st.Mount.Peek() != cfg {
		st.Mount.Set(cfg)
	}
	if m.h != nil && m.h.bridge != nil {
		m.h.bridge.mountMu.Lock()
		m.h.bridge.mount = cfg
		m.h.bridge.mountMu.Unlock()
	}
}

// hostDevClient implements ctl.DevClient in-process against Host/ctlBridge
// so Process A's DevTools UI never deadlocks on socket round-trips back into main.
type hostDevClient struct {
	h *Host
	m *mountManager
}

var _ ctl.DevClient = (*hostDevClient)(nil)

func (c *hostDevClient) Capabilities() (ctl.Capabilities, error) {
	if c.h != nil && c.h.bridge != nil {
		caps := c.h.bridge.capabilities()
		caps.Commands = []string{
			ctl.CmdCapabilities,
			ctl.CmdExplainPixel,
			ctl.CmdFrameCapture,
			ctl.CmdJankBundle,
			ctl.CmdVault,
			ctl.CmdDevMount,
		}
		return caps, nil
	}
	var supported bool
	if c.h != nil {
		supported = driver.SupportsAttachedPanel(c.h.b)
	}
	return ctl.Capabilities{
		LiveHost:      true,
		AttachedPanel: supported,
		StateVault:    c.h != nil && c.h.vault != nil,
		Commands:      []string{ctl.CmdCapabilities, ctl.CmdVault, ctl.CmdDevMount},
	}, nil
}

func (c *hostDevClient) Command(line string) (ctl.Response, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return ctl.Response{}, errors.New("ctl: empty command")
	}
	fields := strings.Fields(line)
	cmd := strings.ToLower(fields[0])
	args := fields[1:]
	rawArgs := strings.TrimSpace(line[len(fields[0]):])

	marshal := func(v any, err error) (ctl.Response, error) {
		if err != nil {
			return ctl.Response{OK: false, Error: err.Error()}, nil
		}
		b, merr := json.Marshal(v)
		if merr != nil {
			return ctl.Response{OK: false, Error: merr.Error()}, nil
		}
		return ctl.Response{OK: true, Data: b}, nil
	}

	switch cmd {
	case ctl.CmdCapabilities:
		caps, err := c.Capabilities()
		return marshal(caps, err)

	case ctl.CmdDevMount:
		if c.h != nil && c.h.bridge != nil {
			v, err := c.h.bridge.handleDevMount(args, rawArgs)
			return marshal(v, err)
		}
		sub := "get"
		if len(args) > 0 {
			sub = strings.ToLower(args[0])
		}
		if sub == "get" {
			return marshal(c.m.config(), nil)
		}
		if sub == "set" {
			idx := strings.Index(strings.ToLower(rawArgs), "set")
			payload := ""
			if idx >= 0 {
				payload = strings.TrimSpace(rawArgs[idx+len("set"):])
			}
			var mc ctl.MountConfig
			if err := json.Unmarshal([]byte(payload), &mc); err != nil {
				return marshal(nil, fmt.Errorf("invalid mount config JSON: %w", err))
			}
			actual, err := c.m.ApplyConfig(mc)
			return marshal(actual, err)
		}
		return marshal(nil, fmt.Errorf("unknown dev-mount subcommand %q", sub))

	case ctl.CmdExplainPixel:
		if c.h != nil && c.h.bridge != nil {
			v, err := c.h.bridge.handleExplainPixel(args, rawArgs)
			return marshal(v, err)
		}
		return ctl.Response{OK: false, Error: "explain-pixel unavailable"}, nil

	case ctl.CmdFrameCapture:
		if c.h != nil && c.h.bridge != nil {
			if c.h.ready.Load() && c.h.b.IsMainThread() {
				c.m.refreshAtlasStatsOnMain()
			}
			v, err := c.h.bridge.handleFrameCapture(args, rawArgs)
			return marshal(v, err)
		}
		return ctl.Response{OK: false, Error: "frame-capture unavailable"}, nil

	case ctl.CmdJankBundle:
		if c.h != nil && c.h.bridge != nil {
			v, err := c.h.bridge.handleJankBundle(args, rawArgs)
			return marshal(v, err)
		}
		return marshal(ctl.JankBundleResult{ThresholdMS: 16.6}, nil)

	case ctl.CmdVault:
		if c.h != nil && c.h.bridge != nil {
			v, err := c.h.bridge.handleVault(args, rawArgs)
			return marshal(v, err)
		}
		return marshal(vaultStatusResult{Keys: []string{}}, nil)
	}

	if c.h != nil && c.h.bridge != nil && c.h.bridge.hasUpstream() {
		resp, err := c.h.bridge.upstreamCommand(line)
		if err != nil {
			return ctl.Response{OK: false, Error: err.Error()}, nil
		}
		return resp, nil
	}
	return ctl.Response{OK: false, Error: fmt.Sprintf("unknown or offline command %q", cmd)}, nil
}

func (c *hostDevClient) DoJSON(line string, dst any) error {
	resp, err := c.Command(line)
	if err != nil {
		return err
	}
	if !resp.OK {
		if resp.Error != "" {
			return errors.New(resp.Error)
		}
		return errors.New("ctl: command failed")
	}
	if dst != nil && len(resp.Data) > 0 {
		if err := json.Unmarshal(resp.Data, dst); err != nil {
			return err
		}
	}
	return nil
}

// clampDrawOrderPlan copies src into dst without mutating src and clips Batches
// and PassOps to [0..maxBatch] / [0..maxPrim] for live X-Ray draw-order scrubbing.
func clampDrawOrderPlan(
	dst, src *scene.FramePlan,
	batchScratch *[]scene.DrawBatch,
	boundsScratch *[]geom.RectF,
	passOpScratch *[]scene.PassOp,
	maxPrim, maxBatch int,
) *scene.FramePlan {
	if maxPrim < 0 && maxBatch < 0 {
		return src
	}
	*dst = *src
	dst.FullDamage = true
	if !src.Viewport.Empty() {
		dst.DamageRects = src.DamageRects
		dst.DamageUnion = src.DamageUnion
	}

	limitBatches := len(src.Batches)
	if maxBatch >= 0 {
		limitBatches = min(maxBatch+1, limitBatches)
	}

	batches := (*batchScratch)[:0]
	var bounds []geom.RectF
	hasBounds := len(src.BatchBounds) == len(src.Batches)
	if hasBounds {
		bounds = (*boundsScratch)[:0]
	}

	remPrims := math.MaxInt
	if maxPrim >= 0 {
		remPrims = maxPrim
	}
	for i := 0; i < limitBatches && remPrims > 0; i++ {
		b := src.Batches[i]
		cnt := int(b.Range.Count)
		if cnt > remPrims {
			b.Range.Count = uint32(remPrims)
			cnt = remPrims
		}
		if b.Range.Count == 0 {
			break
		}
		batches = append(batches, b)
		if hasBounds {
			bounds = append(bounds, src.BatchBounds[i])
		}
		remPrims -= cnt
	}
	*batchScratch = batches
	dst.Batches = batches
	if hasBounds {
		*boundsScratch = bounds
		dst.BatchBounds = bounds
	}

	// Scrubbing bypasses EarlyZ so partial draw order reflects exact painter sequence.
	dst.Flags &^= scene.PlanHasOpaqueEarlyZ
	dst.EarlyZBatches = nil
	dst.EarlyZBatchBounds = nil
	dst.EarlyZOrders = nil
	dst.EarlyZTotalPrims = 0

	if src.Flags&scene.PlanHasPasses != 0 && len(src.Passes) > 0 && len(src.PassOps) > 0 {
		keptBatches := uint32(len(batches))
		ops := append((*passOpScratch)[:0], src.PassOps...)
		for i := range ops {
			if ops[i].Kind != scene.OpDrawBatches {
				continue
			}
			ops[i].EarlyZStart = 0
			ops[i].EarlyZCount = 0
			if ops[i].BatchStart >= keptBatches {
				ops[i].BatchCount = 0
			} else if ops[i].BatchStart+ops[i].BatchCount > keptBatches {
				ops[i].BatchCount = keptBatches - ops[i].BatchStart
			}
		}
		*passOpScratch = ops
		dst.PassOps = ops
	}
	return dst
}
