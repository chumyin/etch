package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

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
	winGen           atomic.Uint64
	devWin           driver.Window
	devSurf          *engine.Surface
	devView          *ui.View
	devRT            *engine.Runtime
	devConn          *content.Conn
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
		var targetNode uint64
		if warns := st.SnapshotWarnings(); len(warns.Warnings) > 0 && warns.Warnings[0].NodeID != 0 {
			targetNode = warns.Warnings[0].NodeID
		} else if audit := st.SnapshotAuditLayout(); len(audit.Issues) > 0 && audit.Issues[0].NodeID != 0 {
			targetNode = audit.Issues[0].NodeID
		}
		if targetNode != 0 {
			st.SelectNode(targetNode)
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
		refreshedTree := false
		if mask&devtools.RefreshMaskTab != 0 {
			tab := st.ActiveTab.Peek()
			_ = st.RefreshForTabSync(tab)
			refreshedTree = tab == devtools.TabElements
		}
		if mask&devtools.RefreshMaskTree != 0 && !refreshedTree {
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
		if m.h.surf != nil && !m.h.surf.Occluded() {
			now := m.h.nowFn()
			if m.h.overlay.NeedsRender(now) || (m.h.overlay.hasPrevRect() && !m.h.overlay.IsActive(now)) {
				m.h.surf.RequestFrame(driver.FramePaced)
			}
		}
	})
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
			ctl.CmdPixel,
			ctl.CmdXray,
			ctl.CmdJank,
			ctl.CmdAudit,
			ctl.CmdVault,
			ctl.CmdMount,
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
		Commands:      []string{ctl.CmdCapabilities, ctl.CmdVault, ctl.CmdMount},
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

	case ctl.CmdMount:
		if c.h != nil && c.h.bridge != nil {
			v, err := c.h.bridge.handleMount(args, rawArgs)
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
		return marshal(nil, fmt.Errorf("unknown mount subcommand %q", sub))

	case ctl.CmdPixel:
		if c.h != nil && c.h.bridge != nil {
			v, err := c.h.bridge.handlePixel(args, rawArgs)
			return marshal(v, err)
		}
		return ctl.Response{OK: false, Error: "pixel unavailable"}, nil

	case ctl.CmdXray:
		if c.h != nil && c.h.bridge != nil {
			if c.h.ready.Load() && c.h.b.IsMainThread() {
				c.m.refreshAtlasStatsOnMain()
			}
			v, err := c.h.bridge.handleXray(args, rawArgs)
			return marshal(v, err)
		}
		return ctl.Response{OK: false, Error: "xray unavailable"}, nil

	case ctl.CmdJank:
		if len(args) > 0 && strings.EqualFold(args[0], "bundle") {
			if c.h != nil && c.h.bridge != nil {
				v, err := c.h.bridge.handleJankBundle(args[1:], rawArgs)
				return marshal(v, err)
			}
			return marshal(ctl.JankBundleResult{ThresholdMS: 16.6}, nil)
		}

	case ctl.CmdAudit:
		if c.h != nil && c.h.bridge != nil {
			v, err := c.h.bridge.handleAudit(args, rawArgs)
			return marshal(v, err)
		}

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
