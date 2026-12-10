package host

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

type mountAsyncTask struct {
	work   func()
	onDone func()
}

type hostDevClient struct {
	h   *Host
	mu  sync.Mutex
	cli *ctl.Client
}

func (c *hostDevClient) client() (*ctl.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cli != nil {
		return c.cli, nil
	}
	addr := ""
	if c.h != nil {
		addr = c.h.CtlAddr()
	}
	if addr == "" {
		return nil, errors.New("devtools: host ctl address not configured")
	}
	cl, err := ctl.Dial(addr)
	if err != nil {
		return nil, err
	}
	c.cli = cl
	return cl, nil
}

func (c *hostDevClient) reset() {
	c.mu.Lock()
	if c.cli != nil {
		_ = c.cli.Close()
		c.cli = nil
	}
	c.mu.Unlock()
}

func (c *hostDevClient) Command(cmdLine string) (ctl.Response, error) {
	cl, err := c.client()
	if err != nil {
		return ctl.Response{}, err
	}
	resp, err := cl.Command(cmdLine)
	if err != nil {
		c.reset()
	}
	return resp, err
}

func (c *hostDevClient) DoJSON(cmdLine string, dst any) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	if err := cl.DoJSON(cmdLine, dst); err != nil {
		c.reset()
		return err
	}
	return nil
}

func (c *hostDevClient) Capabilities() (ctl.Capabilities, error) {
	if c.h != nil && c.h.bridge != nil {
		return c.h.bridge.capabilities(), nil
	}
	return ctl.Capabilities{LiveHost: true}, nil
}

func (c *hostDevClient) Close() error {
	c.reset()
	return nil
}

type mountManager struct {
	h      *Host
	mu     sync.Mutex
	st     *devtools.Store
	cli    *hostDevClient
	cfg    ctl.MountConfig
	active ctl.MountConfig

	workerOnce   sync.Once
	workerStop   chan struct{}
	workerWake   chan struct{}
	pendingMask  atomic.Uint32
	closedAtomic atomic.Bool
	asyncMu      sync.Mutex
	asyncQueue   []mountAsyncTask

	// External DevTools window state (guarded by mainMu).
	mainMu   sync.Mutex
	winGen   atomic.Uint64
	devWin   driver.Window
	devView  *ui.View
	devSW    gpu.Renderer
	devPix   []byte
	devConn  *content.Conn
	tracker  *driver.CompanionTracker
	customW  bool
	customH  bool
	closed   bool
}

func newMountManager(h *Host) *mountManager {
	def := ctl.MountConfig{
		Mode:   ctl.MountInWindow,
		Edge:   "bottom",
		Width:  420,
		Height: 280,
	}
	if h != nil && driver.SupportsAttachedPanel(h.cfg.Backend) {
		def = ctl.MountConfig{
			Mode:   ctl.MountAttachedPanel,
			Edge:   "right",
			Width:  360,
			Height: 640,
		}
	}
	cli := &hostDevClient{h: h}
	st := devtools.NewStore(cli)
	m := &mountManager{
		h:          h,
		st:         st,
		cli:        cli,
		cfg:        def,
		active:     def,
		workerStop: make(chan struct{}),
		workerWake: make(chan struct{}, 1),
	}
	st.Mount.Set(def)
	st.RunAsync = m.enqueueAsync
	st.OnMountRequest = func(cfg ctl.MountConfig) {
		_, _ = m.SetConfig(cfg)
	}
	st.OnPickToggle = func(active bool) {
		if h == nil {
			return
		}
		if h.picker != nil {
			h.picker.SetActive(active)
		}
		if h.overlay != nil {
			h.overlay.SetPickerActive(active)
		}
	}
	st.OnScrubChange = func(captureID uint64, maxItem, maxSpan int) {
		if h == nil {
			return
		}
		if maxItem < 0 && maxSpan < 0 {
			h.ExitScrub()
			return
		}
		_ = h.SetScrubState(captureID, maxItem, maxSpan)
	}
	dirtyOverlay := func() {
		if h != nil && h.overlay != nil {
			h.scheduleOverlayComposite()
		}
	}
	st.OnHoverNodeChange = func(*ui.DevNodeInfo) { dirtyOverlay() }
	st.OnSelectNodeChange = func(*ui.DevNodeInfo) { dirtyOverlay() }
	st.OnOverlayPinsChange = dirtyOverlay
	st.OnCopyText = func(txt string) {
		if h != nil {
			h.copyToClipboard(txt)
		}
	}
	return m
}

func (m *mountManager) Store() *devtools.Store {
	if m == nil {
		return nil
	}
	return m.st
}

func (m *mountManager) Config() ctl.MountConfig {
	if m == nil {
		return ctl.MountConfig{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *mountManager) IsOpen() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.Open
}

func (m *mountManager) startWorker() {
	if m == nil || m.closedAtomic.Load() {
		return
	}
	m.workerOnce.Do(func() {
		go m.runWorker()
	})
}

func (m *mountManager) enqueueAsync(work func(), onDone func()) {
	if m == nil || m.closedAtomic.Load() || work == nil {
		return
	}
	m.startWorker()
	m.asyncMu.Lock()
	m.asyncQueue = append(m.asyncQueue, mountAsyncTask{work: work, onDone: onDone})
	m.asyncMu.Unlock()
	m.wakeWorker()
}

func (m *mountManager) wakeWorker() {
	select {
	case m.workerWake <- struct{}{}:
	default:
	}
}

func (m *mountManager) ScheduleRefresh(mask uint32) {
	if m == nil || m.closedAtomic.Load() || mask == 0 {
		return
	}
	m.startWorker()
	m.pendingMask.Or(mask)
	m.wakeWorker()
}

func (m *mountManager) runWorker() {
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
			m.asyncMu.Lock()
			var tasks []mountAsyncTask
			if len(m.asyncQueue) > 0 {
				tasks = append(tasks, m.asyncQueue...)
				m.asyncQueue = m.asyncQueue[:0]
			}
			m.asyncMu.Unlock()

			didWork := false
			for _, t := range tasks {
				didWork = true
				if t.work != nil {
					t.work()
				}
				if t.onDone != nil && m.h != nil {
					fn := t.onDone
					m.h.postMain(fn)
				}
			}

			if mask := m.pendingMask.Swap(0); mask != 0 && m.st != nil {
				didWork = true
				m.st.RefreshMask(mask)
				m.pokeDevToolsUI()
			}
			if !didWork {
				break
			}
		}
	}
}

func (m *mountManager) pokeDevToolsUI() {
	if m == nil || m.h == nil {
		return
	}
	m.h.scheduleOverlayComposite()
	m.h.postMain(func() {
		m.mainMu.Lock()
		view := m.devView
		win := m.devWin
		m.mainMu.Unlock()
		if view != nil {
			view.RebuildFrame()
			if win != nil {
				if surf := win.Surface(); surf != nil {
					surf.RequestFrame(driver.FrameImmediate)
				}
			}
		}
	})
}

func normalizeMountConfig(req ctl.MountConfig, cur ctl.MountConfig, backend driver.Backend) (ctl.MountConfig, error) {
	out := req
	if out.Mode == "" {
		out.Mode = cur.Mode
		if out.Mode == "" {
			out.Mode = ctl.MountInWindow
		}
	}
	switch out.Mode {
	case ctl.MountInWindow, ctl.MountDetachedWindow:
	case ctl.MountAttachedPanel:
		if !driver.SupportsAttachedPanel(backend) {
			out.Mode = ctl.MountInWindow
		}
	default:
		return ctl.MountConfig{}, fmt.Errorf("mount: invalid mount mode %q", out.Mode)
	}
	if out.Edge == "" {
		out.Edge = cur.Edge
		if out.Edge == "" {
			if out.Mode == ctl.MountAttachedPanel {
				out.Edge = "right"
			} else {
				out.Edge = "bottom"
			}
		}
	} else {
		switch strings.ToLower(out.Edge) {
		case "left", "right", "top", "bottom":
			out.Edge = strings.ToLower(out.Edge)
		default:
			return ctl.MountConfig{}, fmt.Errorf("mount: invalid edge %q", out.Edge)
		}
	}
	if out.Width <= 0 {
		out.Width = cur.Width
		if out.Width <= 0 {
			out.Width = 420
		}
	}
	if out.Height <= 0 {
		out.Height = cur.Height
		if out.Height <= 0 {
			if out.Mode == ctl.MountInWindow {
				out.Height = 280
			} else {
				out.Height = 640
			}
		}
	}
	return out, nil
}

func (m *mountManager) Toggle() ctl.MountConfig {
	if m == nil {
		return ctl.MountConfig{}
	}
	cur := m.Config()
	cur.Open = !cur.Open
	actual, _ := m.SetConfig(cur)
	return actual
}

func (m *mountManager) OpenTab(tab devtools.TabID) {
	if m == nil || m.st == nil {
		return
	}
	m.st.ActiveTab.Set(tab)
	cur := m.Config()
	if !cur.Open {
		cur.Open = true
		_, _ = m.SetConfig(cur)
	}
	m.ScheduleRefresh(devtools.RefreshMaskTab)
}

func (m *mountManager) SetConfig(req ctl.MountConfig) (ctl.MountConfig, error) {
	if m == nil {
		return ctl.MountConfig{}, errors.New("mount: unavailable")
	}
	var backend driver.Backend
	if m.h != nil {
		backend = m.h.cfg.Backend
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ctl.MountConfig{}, errors.New("mount: closed")
	}
	norm, err := normalizeMountConfig(req, m.cfg, backend)
	if err != nil {
		m.mu.Unlock()
		return m.cfg, err
	}
	m.cfg = norm
	m.active = norm
	m.mu.Unlock()

	if m.st != nil {
		m.st.Mount.Set(norm)
	}
	if m.h != nil && m.h.overlay != nil {
		m.h.overlay.SetDevToolsOpen(norm.Open)
		m.h.overlay.SetInWindowDrawer(norm.Open && norm.Mode == ctl.MountInWindow, norm)
	}
	if norm.Open {
		m.ScheduleRefresh(devtools.RefreshMaskTab)
	}
	if m.h != nil {
		if m.h.cfg.Backend != nil {
			m.h.postMain(func() {
				m.applyEffectiveOnMain(norm)
			})
		}
	}
	return norm, nil
}

func (m *mountManager) Destroy() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.mu.Unlock()
	if m.closedAtomic.CompareAndSwap(false, true) {
		close(m.workerStop)
	}
	if m.h != nil && m.h.cfg.Backend != nil {
		if !m.h.runOnMainSafe(m.closeExternalWindowOnMain) {
			m.closeExternalWindowOnMain()
		}
	} else {
		m.closeExternalWindowOnMain()
	}
	if m.cli != nil {
		_ = m.cli.Close()
	}
}
