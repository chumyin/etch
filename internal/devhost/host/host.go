package host

import (
	"encoding/json"
	"errors"
	"image"
	"math"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	gpuBackend "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	defaultWidth       = 960
	defaultHeight      = 640
	syncQueryTimeout   = 15 * time.Millisecond
	hotPatchDiffWindow = 300 * time.Millisecond
)

// Config configures Process A's persistent Scene Host.
type Config struct {
	Backend         driver.Backend
	Addr            string
	CtlAddr         string
	UpstreamCtlAddr string
	SHMDir          string
	GPUPref         string
	AppName         string
	ShowDiff        bool
	AlwaysShowPill  bool
	NowFn           func() time.Time
	OnQuit          func()
}

type windowStyleKey struct {
	frameless              bool
	transparent            bool
	panel                  bool
	titleBarStyle          string
	titleBarHeight         int
	hideWindowButtons      bool
	hasTrafficLightPos     bool
	trafficLightX          int
	trafficLightY          int
	cornerRadius           int
	consumeActivationClick bool
}

func makeWindowStyleKey(req proto.CreateWindow) windowStyleKey {
	k := windowStyleKey{
		frameless:              req.Frameless,
		transparent:            req.Transparent,
		panel:                  req.Panel,
		titleBarStyle:          req.TitleBarStyle,
		titleBarHeight:         req.TitleBarHeight,
		hideWindowButtons:      req.HideWindowButtons,
		cornerRadius:           req.CornerRadius,
		consumeActivationClick: req.ConsumeActivationClick,
	}
	if req.TrafficLightPosition != nil {
		k.hasTrafficLightPos = true
		k.trafficLightX = req.TrafficLightPosition.X
		k.trafficLightY = req.TrafficLightPosition.Y
	}
	return k
}

type clientSession struct {
	h            *Host
	id           uint64
	conn         net.Conn
	sendMu       sync.Mutex
	writer       *proto.FrameWriter
	writeScratch []byte

	syncMu   sync.Mutex
	nextReq  uint64
	syncWait map[uint64]chan proto.SyncReply

	reusedStartup bool
	closed        atomic.Bool
}

func (s *clientSession) close() {
	if s == nil || s.closed.Swap(true) {
		return
	}
	_ = s.conn.Close()
	s.syncMu.Lock()
	for id, ch := range s.syncWait {
		delete(s.syncWait, id)
		close(ch)
	}
	s.syncMu.Unlock()
}

func (s *clientSession) writeMsg(kind proto.MsgKind, payload []byte) error {
	if s == nil || s.closed.Load() {
		return net.ErrClosed
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.writer == nil {
		return net.ErrClosed
	}
	return s.writer.WriteFrame(kind, payload)
}

func (s *clientSession) writeJSON(kind proto.MsgKind, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.writeMsg(kind, b)
}

func (s *clientSession) writeFrameAck(ack proto.FrameAck) error {
	if s == nil || s.closed.Load() {
		return net.ErrClosed
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.writer == nil {
		return net.ErrClosed
	}
	s.writeScratch = proto.AppendFrameAck(s.writeScratch[:0], ack)
	return s.writer.WriteFrame(proto.MsgFrameAck, s.writeScratch)
}

func (s *clientSession) writeSurfaceEvent(ev proto.SurfaceEventMsg) error {
	if s == nil || s.closed.Load() {
		return net.ErrClosed
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.writer == nil {
		return net.ErrClosed
	}
	s.writeScratch = proto.AppendSurfaceEvent(s.writeScratch[:0], ev)
	return s.writer.WriteFrame(proto.MsgSurfaceEvent, s.writeScratch)
}

func (s *clientSession) writeStateReply(rep proto.StateReply) error {
	if s == nil || s.closed.Load() {
		return net.ErrClosed
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.writer == nil {
		return net.ErrClosed
	}
	s.writeScratch = proto.AppendStateReply(s.writeScratch[:0], rep)
	return s.writer.WriteFrame(proto.MsgStateReply, s.writeScratch)
}

// Host owns the persistent native OS window, warm gpu.Renderer, Dev overlay
// compositor, Session State Vault, and Process B IPC listener/SHM ring.
type Host struct {
	cfg   Config
	b     driver.Backend
	nowFn func() time.Time

	ln           net.Listener
	resolvedAddr string
	shmMu        sync.RWMutex
	shm          *proto.SHMRing
	shmPath      string
	shmSlotSize  int

	overlay             *Overlay
	overlayHovering     bool
	pickerLastX         float64
	pickerLastY         float64
	pickerRepickPending bool
	pickerConsumedDown  bool
	prevOverlayRects    [3]image.Rectangle
	prevOverlayIdx      int
	lastPerfStreamNS    atomic.Int64
	lastSeenJankTotal   atomic.Uint64
	lastSeenJankSeq     atomic.Uint64
	vault               *StateVault
	xray                *xrayStore
	bridge              *ctlBridge
	mount               *mountManager
	reader              gpu.StreamReader
	appRes              gpu.Resources
	appPlan             scene.FramePlan
	overlayPlan         scene.FramePlan
	backdropPlan        scene.FramePlan
	scrubPlan           scene.FramePlan
	scrubFrozenPlan     scene.FramePlan
	scrubFrozenID       uint64
	scrubCaptureID      atomic.Uint64
	scrubBatchScratch   []scene.DrawBatch
	scrubBoundScratch   []geom.RectF
	scrubOpScratch      []scene.PassOp
	scrubMaxPrim        atomic.Int64
	scrubMaxBatch       atomic.Int64
	damageScratch       [34]image.Rectangle
	appPlanFresh        bool
	hasAppFrame         atomic.Bool
	hostFrameSeq        atomic.Uint64
	captureCache        *gpuBackend.CaptureCache
	needReset           atomic.Bool
	firstSent           bool
	needPresentOnShow   bool
	lastPresentNS       atomic.Int64
	lastBufferAge       atomic.Int32
	pendingFrames       atomic.Int32
	stagePool           sync.Pool

	hostTimingMu    sync.RWMutex
	hostTimingRing  [256]ctl.HostFrameTiming
	hostTimingHead  int
	hostTimingCount int

	win       driver.Window
	surf      driver.Surface
	renderer  gpu.Renderer
	winGen    atomic.Uint64
	winStyle  windowStyleKey
	isStandby bool
	lastVib   string
	dropFmts  []transfer.Format

	cacheMu   sync.RWMutex
	helloMeta proto.HelloAck

	sessMu     sync.RWMutex
	activeSess *clientSession
	nextSessID uint64

	clientRequestedFrame atomic.Bool
	hasPendingReload     atomic.Bool
	drawableWaitPosted   atomic.Bool
	unrenderedOverwrites atomic.Uint64
	drawableDeferrals    atomic.Uint64
	renderErrors         atomic.Uint64
	slabSyncRecoveries   atomic.Uint64
	pendingSyncDur       atomic.Int64
	pendingDiffUntilNS   atomic.Int64

	dispatchMu sync.Mutex
	dispatchQ  []func()

	ready        atomic.Bool
	pendingFn    []func()
	quitOnce     sync.Once
	shutdownOnce sync.Once
	doneCh       chan struct{}
	closed       atomic.Bool
	windowLost   atomic.Bool
}

// New constructs a Scene Host backed by cfg.Backend.
func New(cfg Config) (*Host, error) {
	if cfg.Backend == nil {
		return nil, errors.New("devhost/host: Backend is required")
	}
	if cfg.NowFn == nil {
		cfg.NowFn = time.Now
	}
	h := &Host{
		cfg:     cfg,
		b:       cfg.Backend,
		nowFn:   cfg.NowFn,
		overlay: NewOverlay(cfg.NowFn),
		vault:   NewStateVault(0, 0),
		doneCh:  make(chan struct{}),
		appRes: gpu.Resources{
			MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: atlas.MaxAtlasSize, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
			ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: atlas.MaxAtlasSize, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
			ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 256, MaxPageSize: atlas.MaxAtlasSize, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
			Images:     gpu.NewImageCache(gpu.DefaultImageCacheBudget),
		},
	}
	h.scrubMaxPrim.Store(-1)
	h.scrubMaxBatch.Store(-1)
	h.overlay.SetDiffEnabled(cfg.ShowDiff)
	h.overlay.SetAlwaysShowPill(cfg.AlwaysShowPill)
	h.overlay.SetCallbacks(
		func(text string) {
			if h.b != nil {
				if cb := h.b.Clipboard(); cb != nil {
					cb.WriteText(text)
				}
			}
		},
		func() {
			h.ClearOverlay()
		},
	)

	if cfg.CtlAddr != "" || cfg.AlwaysShowPill {
		h.mount = newMountManager(h)
		h.overlay.SetDevToolsHooks(
			h.ToggleDevTools,
			func() { h.mount.TogglePicker() },
			func() { h.mount.OpenOverrideTab() },
			func() { h.mount.OpenDiagnosticsTab() },
		)
		h.overlay.SetExitScrubHook(func() {
			if st := h.mount.getStore(); st != nil {
				st.SetScrubLimit(-1, -1)
			} else {
				h.setScrubLimits(0, -1, -1)
			}
			h.syncOverlayFromMount()
			h.requestOrRenderOverlay()
		})
	}

	ln, resolved, err := proto.Listen(cfg.Addr)
	if err != nil {
		h.overlay.Close()
		return nil, err
	}
	h.ln = ln
	h.resolvedAddr = resolved

	if cfg.SHMDir != "" {
		shmPath := filepath.Join(cfg.SHMDir, "live-frames.shm")
		if ring, err := proto.CreateSHM(shmPath, proto.DefaultSHMSlotBytes); err == nil {
			h.shm = ring
			h.shmPath = shmPath
			h.shmSlotSize = ring.SlotSize()
		}
	}
	if cfg.CtlAddr != "" {
		h.xray = newXrayStore()
		bridge, berr := newCtlBridge(h, cfg.CtlAddr, cfg.UpstreamCtlAddr)
		if berr != nil {
			h.shutdownResources()
			return nil, berr
		}
		h.bridge = bridge
		if h.mount != nil {
			bridge.mountMu.Lock()
			bridge.onMount = h.mount.ApplyConfig
			bridge.getMount = h.mount.config
			bridge.mountMu.Unlock()
		}
	}
	return h, nil
}

// Addr returns the dialable host socket address.
func (h *Host) Addr() string { return h.resolvedAddr }

// CtlAddr returns the bound DevTools control server address, or "" when disabled.
func (h *Host) CtlAddr() string {
	if h == nil || h.bridge == nil {
		return ""
	}
	return h.bridge.Addr()
}

// SetUpstreamCtlAddr updates Process B's internal control address used for proxy fallback.
func (h *Host) SetUpstreamCtlAddr(addr string) {
	if h == nil || h.bridge == nil {
		return
	}
	h.bridge.SetUpstream(addr)
}

// ActiveClientConnected reports whether a Process B session is currently attached.
func (h *Host) ActiveClientConnected() bool {
	h.sessMu.RLock()
	s := h.activeSess
	h.sessMu.RUnlock()
	return s != nil && !s.closed.Load()
}

// ClearStateVault empties all persisted Session State Vault entries (e.g. cold reset).
func (h *Host) ClearStateVault() {
	if h.vault != nil {
		h.vault.Clear()
	}
}

// StateVaultStats returns the number of entries and payload bytes stored in the Session State Vault.
func (h *Host) StateVaultStats() (keys, totalBytes int) {
	if h.vault == nil {
		return 0, 0
	}
	return h.vault.Stats()
}

// Run initializes the native backend, starts accepting Process B clients, and
// runs the native OS event loop until Quit() or window close. Must run on the main goroutine.
func (h *Host) Run() error {
	name := h.cfg.AppName
	if name == "" {
		name = "Etch Dev Live"
	}
	if err := h.b.Init(hostAppHandler{h: h}, driver.AppOptions{
		Name:             name,
		ActivationPolicy: "regular",
	}); err != nil {
		return err
	}
	go h.acceptLoop()
	h.b.Signal()
	err := h.b.Run()
	h.shutdownResources()
	return err
}

// Quit stops accepting new clients, disconnects active Process B, and exits Run().
func (h *Host) Quit() {
	h.quitOnce.Do(func() {
		h.closed.Store(true)
		if h.bridge != nil {
			_ = h.bridge.Close()
		}
		if h.ln != nil {
			_ = h.ln.Close()
		}
		if sess := h.getActiveSession(); sess != nil {
			_ = sess.writeMsg(proto.MsgQuit, nil)
			sess.close()
		}
		h.postMain(func() {
			h.b.Quit()
		})
	})
}

// Close shuts down the host, bridge listener, and associated resources cleanly.
func (h *Host) Close() error {
	if h == nil {
		return nil
	}
	h.Quit()
	if !h.ready.Load() {
		h.shutdownResources()
	}
	return nil
}

func (h *Host) shutdownResources() {
	h.shutdownOnce.Do(func() {
		h.closed.Store(true)
		if h.doneCh != nil {
			close(h.doneCh)
		}
		if h.bridge != nil {
			_ = h.bridge.Close()
		}
		if h.ln != nil {
			_ = h.ln.Close()
		}
		if sess := h.getActiveSession(); sess != nil {
			sess.close()
		}
		if h.mount != nil {
			h.mount.Close()
		}
		h.winGen.Add(1)
		if h.renderer != nil {
			h.renderer.Destroy()
			h.renderer = nil
		}
		if h.captureCache != nil {
			h.captureCache.Close()
			h.captureCache = nil
		}
		if h.win != nil && !h.windowLost.Load() {
			h.win.Close()
			h.win = nil
		}
		if h.overlay != nil {
			h.overlay.Close()
		}
		h.shmMu.Lock()
		shm := h.shm
		h.shm = nil
		h.shmMu.Unlock()
		if shm != nil {
			shm.Close()
		}
		if h.cfg.OnQuit != nil {
			h.cfg.OnQuit()
		}
	})
}

func (h *Host) appTitleFallback() string {
	if h.cfg.AppName != "" {
		return h.cfg.AppName
	}
	return "Etch Dev Live"
}

func (h *Host) postMain(fn func()) {
	if fn == nil {
		return
	}
	h.dispatchMu.Lock()
	if !h.ready.Load() {
		h.pendingFn = append(h.pendingFn, fn)
		h.dispatchMu.Unlock()
		return
	}
	h.dispatchQ = append(h.dispatchQ, fn)
	h.dispatchMu.Unlock()
	h.b.Signal()
}

func (h *Host) onMainSync(fn func()) {
	if fn == nil {
		return
	}
	if h.b.IsMainThread() && h.ready.Load() {
		fn()
		return
	}
	done := make(chan struct{})
	h.postMain(func() {
		defer close(done)
		fn()
	})
	<-done
}

func (h *Host) runOnMainSafe(fn func()) bool {
	if h == nil || fn == nil || h.closed.Load() || !h.ready.Load() {
		return false
	}
	if h.b.IsMainThread() {
		fn()
		return true
	}
	done := make(chan struct{})
	h.postMain(func() {
		defer close(done)
		fn()
	})
	select {
	case <-done:
		return true
	case <-h.doneCh:
		return false
	}
}

func (h *Host) wakeDrawableOnMain() {
	if h == nil || !h.drawableWaitPosted.CompareAndSwap(false, true) {
		return
	}
	h.postMain(func() {
		h.drawableWaitPosted.Store(false)
		if h.surf != nil && !h.surf.Occluded() && h.needPresentOnShow {
			h.surf.RequestFrame(driver.FramePaced)
		}
	})
}

func (h *Host) drainDispatch() {
	for {
		h.dispatchMu.Lock()
		if len(h.dispatchQ) == 0 {
			h.dispatchMu.Unlock()
			return
		}
		q := append([]func(){}, h.dispatchQ...)
		h.dispatchQ = h.dispatchQ[:0]
		h.dispatchMu.Unlock()
		for _, fn := range q {
			if fn != nil {
				fn()
			}
		}
	}
}

func (h *Host) getActiveSession() *clientSession {
	h.sessMu.RLock()
	s := h.activeSess
	h.sessMu.RUnlock()
	if s != nil && s.closed.Load() {
		return nil
	}
	return s
}

func (h *Host) acceptLoop() {
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return
		}
		if h.closed.Load() {
			_ = conn.Close()
			return
		}
		go h.serveClient(conn)
	}
}

func (h *Host) createWindowOnMain(req proto.CreateWindow, standby bool) error {
	opts := req.ToDriverOptions()
	opts.Surface = true
	if opts.Width <= 0 {
		opts.Width = defaultWidth
	}
	if opts.Height <= 0 {
		opts.Height = defaultHeight
	}
	if opts.Opacity <= 0 {
		opts.Opacity = 1
	}
	gen := h.winGen.Add(1)
	win, err := h.b.NewWindow(opts, hostWinHandler{h: h, gen: gen})
	if err != nil {
		return err
	}
	surf := win.Surface()
	if surf == nil {
		h.winGen.Add(1)
		win.Close()
		return errors.New("devhost/host: backend window returned nil Surface")
	}
	r, err := gpuBackend.OpenWithPreference(surf, h.cfg.GPUPref)
	if err != nil {
		h.winGen.Add(1)
		win.Close()
		return err
	}
	h.win = win
	h.surf = surf
	h.renderer = r
	h.isStandby = standby
	h.winStyle = makeWindowStyleKey(req)
	h.lastVib = req.Vibrancy
	if hz := h.detectRefreshRate(); hz > 0 {
		h.cacheMu.Lock()
		h.helloMeta.RefreshRate = hz
		h.cacheMu.Unlock()
	}
	dw, dh, ds := h.currentSurfaceSize()
	_ = h.renderer.Resize(max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1), float32(ds))
	return nil
}

func (h *Host) recreateWindowOnMain(sess *clientSession, req proto.CreateWindow) error {
	oldWin := h.win
	oldRenderer := h.renderer
	var oldBounds driver.Rect
	var wasVisible, wasFocused bool
	wasStandby := h.isStandby

	if oldWin != nil {
		oldBounds = oldWin.Bounds()
		wasVisible = oldWin.IsVisible()
		wasFocused = oldWin.IsFocused()
	}

	// Bump winGen BEFORE closing the old window so its Closed callback cannot
	// set windowLost or shut down the persistent host daemon.
	h.winGen.Add(1)
	h.win = nil
	h.surf = nil
	h.renderer = nil
	h.windowLost.Store(false)

	if oldRenderer != nil {
		oldRenderer.Destroy()
	}
	if oldWin != nil {
		oldWin.Close()
	}

	nextReq := req
	if !wasStandby && oldBounds.Width > 0 && oldBounds.Height > 0 {
		nextReq.X = oldBounds.X
		nextReq.Y = oldBounds.Y
		nextReq.Width = oldBounds.Width
		nextReq.Height = oldBounds.Height
		nextReq.Center = false
	}

	if err := h.createWindowOnMain(nextReq, false); err != nil {
		return err
	}
	h.overlay.ResetPrevRect()
	h.needReset.Store(true)
	h.firstSent = false
	h.needPresentOnShow = false
	h.hasAppFrame.Store(false)
	h.appPlanFresh = false

	if wasVisible && h.win != nil {
		if wasFocused {
			h.win.Show()
		} else {
			h.win.ShowInactive()
		}
	}
	if h.mount != nil {
		h.mount.OnParentRecreated()
	}
	sess.reusedStartup = wasVisible && !wasFocused
	return nil
}

func (h *Host) applyReusedWindowOptions(req proto.CreateWindow) {
	if h.win == nil {
		return
	}
	if req.Title != "" {
		h.win.SetTitle(req.Title)
	}
	h.win.SetResizable(req.Resizable)
	h.win.SetMovable(req.Movable)
	h.win.SetAlwaysOnTop(req.AlwaysOnTop)
	h.win.SetHasShadow(req.HasShadow)
	if req.Opacity > 0 {
		h.win.SetOpacity(req.Opacity)
	}
	if req.MinSize.Width > 0 || req.MinSize.Height > 0 {
		h.win.SetMinimumSize(req.MinSize)
	}
	if req.MaxSize.Width > 0 || req.MaxSize.Height > 0 {
		h.win.SetMaximumSize(req.MaxSize)
	}
	if req.BackgroundColor != nil {
		h.win.SetBackgroundColor(*req.BackgroundColor)
	}
	if req.Vibrancy != h.lastVib {
		h.win.SetVibrancy(req.Vibrancy)
		h.lastVib = req.Vibrancy
	}
	if req.VibrancyTint != nil {
		h.win.SetVibrancyTint(req.VibrancyTint)
	}
}

type hostAppHandler struct{ h *Host }

func (a hostAppHandler) Ready() {
	h := a.h
	var ack proto.HelloAck
	if th := h.b.Theme(); th != nil {
		ack.Dark = th.IsDark()
		ack.Prefs = th.Preferences()
	}
	if sc := h.b.Screen(); sc != nil {
		ack.Displays = sc.Displays()
		if len(ack.Displays) > 0 {
			ack.Scale = ack.Displays[0].ScaleFactor
		}
	}
	if ack.Scale <= 0 {
		ack.Scale = 2
	}
	ack.RefreshRate = h.detectRefreshRate()
	h.cacheMu.Lock()
	h.helloMeta = ack
	h.cacheMu.Unlock()

	h.dispatchMu.Lock()
	h.ready.Store(true)
	if len(h.pendingFn) > 0 {
		h.dispatchQ = append(h.pendingFn, h.dispatchQ...)
		h.pendingFn = nil
	}
	h.dispatchMu.Unlock()
	h.b.Signal()
}

func (a hostAppHandler) Dispatch() { a.h.drainDispatch() }
func (a hostAppHandler) Post(fn func()) bool {
	a.h.postMain(fn)
	return true
}
func (a hostAppHandler) QuitRequested() bool {
	a.h.Quit()
	return true
}
func (a hostAppHandler) Terminating()   { a.h.Quit() }
func (a hostAppHandler) Activated(bool) {}
func (a hostAppHandler) DidBecomeActive() {
	if a.h != nil && a.h.ready.Load() {
		a.h.runOnMainSafe(a.h.wakePendingOnMain)
	}
}
func (a hostAppHandler) DidResignActive()                    {}
func (a hostAppHandler) OpenURLs([]string)                   {}
func (a hostAppHandler) OpenFiles([]string)                  {}
func (a hostAppHandler) MenuItemClicked(id int) {
	if a.h != nil {
		a.h.sendMenuClick(0, id)
	}
}
func (a hostAppHandler) ThemeChanged()                       {}
func (a hostAppHandler) DisplaysChanged()                    {}
func (a hostAppHandler) LocaleChanged()                      {}
func (a hostAppHandler) PowerEvent(string)                   {}
func (a hostAppHandler) NetworkChanged(driver.NetworkStatus) {}
func (a hostAppHandler) HotkeyPressed(int)                   {}
func (a hostAppHandler) HotkeyBound(int, string)             {}
func (a hostAppHandler) NotificationClicked(string)          {}
func (a hostAppHandler) MemoryWarning()                      {}
