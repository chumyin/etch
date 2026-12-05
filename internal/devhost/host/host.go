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
	"github.com/ekesti/etch/internal/devhost/devtools"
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
	xray              *xrayStore
	bridge            *ctlBridge
	mount             *mountManager
	reader            gpu.StreamReader
	appRes            gpu.Resources
	appPlan           scene.FramePlan
	overlayPlan       scene.FramePlan
	backdropPlan      scene.FramePlan
	scrubPlan         scene.FramePlan
	scrubFrozenPlan   scene.FramePlan
	scrubFrozenID     uint64
	scrubCaptureID    atomic.Uint64
	scrubBatchScratch []scene.DrawBatch
	scrubBoundScratch []geom.RectF
	scrubOpScratch    []scene.PassOp
	scrubMaxPrim      atomic.Int64
	scrubMaxBatch     atomic.Int64
	damageScratch     [34]image.Rectangle
	appPlanFresh      bool
	hasAppFrame       atomic.Bool
	needReset         bool
	firstSent         bool
	needPresentOnShow bool
	lastPresentNS     int64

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

// ToggleDevTools opens or closes the DevTools workbench via the MountManager.
func (h *Host) ToggleDevTools() {
	if h == nil {
		return
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	h.mount.Toggle()
}

// OpenDevTools opens the DevTools workbench on the currently configured mount target.
func (h *Host) OpenDevTools() error {
	if h == nil {
		return nil
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	return h.mount.Open()
}

// CloseDevTools closes the DevTools workbench across all mount targets.
func (h *Host) CloseDevTools() {
	if h == nil || h.mount == nil {
		return
	}
	h.mount.CloseDevTools()
}

// Store returns the lazily initialized DevTools Store for host integration and testing.
func (h *Host) Store() *devtools.Store {
	if h == nil {
		return nil
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	return h.mount.ensureStore()
}

// ApplyMount updates and hot-switches the active DevTools mount placement.
func (h *Host) ApplyMount(cfg ctl.MountConfig) (ctl.MountConfig, error) {
	if h == nil {
		return cfg, nil
	}
	if h.mount == nil {
		h.mount = newMountManager(h)
	}
	return h.mount.ApplyConfig(cfg)
}

func (h *Host) isScrubActive() bool {
	return h != nil && (h.scrubMaxPrim.Load() >= 0 || h.scrubMaxBatch.Load() >= 0)
}

func (h *Host) exitScrubOnMain() {
	if h == nil || !h.isScrubActive() {
		return
	}
	if h.mount != nil {
		if st := h.mount.getStore(); st != nil {
			st.SetScrubLimit(-1, -1)
			h.syncOverlayFromMount()
			h.renderCompositeOnMain()
			return
		}
	}
	h.setScrubLimits(0, -1, -1)
	h.syncOverlayFromMount()
	h.renderCompositeOnMain()
}

func (h *Host) setScrubLimits(capID uint64, maxPrim, maxBatch int) {
	if h == nil {
		return
	}
	wasScrub := h.isScrubActive()
	nowScrub := maxPrim >= 0 || maxBatch >= 0
	h.scrubMaxPrim.Store(int64(maxPrim))
	h.scrubMaxBatch.Store(int64(maxBatch))
	if !nowScrub {
		h.scrubCaptureID.Store(0)
		if wasScrub && h.ready.Load() {
			h.runOnMainSafe(func() {
				h.scrubFrozenID = 0
				if h.hasAppFrame.Load() {
					h.appPlan.FullDamage = true
				}
			})
		}
		return
	}
	h.scrubCaptureID.Store(capID)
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

// BeginHotPatch arms the unified reload pill and changed-region diff window
// for an in-process Tier 0 literal or token patch (without showing a build spinner).
func (h *Host) BeginHotPatch() {
	h.pendingSyncDur.Store(0)
	h.hasPendingReload.Store(true)
	if h.overlay.DiffEnabled() {
		h.pendingDiffUntilNS.Store(h.nowFn().Add(hotPatchDiffWindow).UnixNano())
	}
}

// CancelHotPatch clears pending hot-patch reload/diff flags if a patch fails or
// promotes to a full Tier 1 rebuild.
func (h *Host) CancelHotPatch() {
	h.pendingDiffUntilNS.Store(0)
	h.hasPendingReload.Store(false)
}

func (h *Host) isHotPatchDiffPending(nowNS int64) bool {
	until := h.pendingDiffUntilNS.Load()
	if until == 0 {
		return false
	}
	if nowNS > until {
		h.pendingDiffUntilNS.CompareAndSwap(until, 0)
		return false
	}
	return true
}

// SetBuilding switches the Etch overlay into the animated building tooltip state.
func (h *Host) SetBuilding(reason string) {
	h.pendingDiffUntilNS.Store(0)
	h.pendingSyncDur.Store(0)
	h.hasPendingReload.Store(true)
	h.overlay.SetBuilding(reason)
	h.requestOverlayFrame(driver.FrameImmediate)
}

// SetSynced displays the brief reload confirmation pill and clears pending state.
// If a live reload is waiting for the restarted client's first frame, keeps the Building
// pill active until MsgFrameReady arrives so total duration covers first paint.
func (h *Host) SetSynced(dur time.Duration) {
	h.pendingSyncDur.Store(int64(dur))
	if h.hasPendingReload.Load() && h.hasAppFrame.Load() {
		h.requestOverlayFrame(driver.FrameImmediate)
		return
	}
	h.overlay.SetSynced(dur)
	h.requestOverlayFrame(driver.FrameImmediate)
}

// SetError displays a Vite-like compile/crash error card over the live window.
// If no window exists yet (initial build failed), opens a standby Etch window.
func (h *Host) SetError(title, details string) {
	h.pendingDiffUntilNS.Store(0)
	h.hasPendingReload.Store(false)
	h.overlay.SetError(title, details)
	h.postMain(func() {
		if h.win == nil {
			_ = h.createWindowOnMain(proto.CreateWindow{
				Title:       h.appTitleFallback(),
				Width:       defaultWidth,
				Height:      defaultHeight,
				Center:      true,
				Resizable:   true,
				Movable:     true,
				Closable:    true,
				Focusable:   true,
				Maximizable: true,
				Minimizable: true,
				HasShadow:   true,
				Opacity:     1,
				Surface:     true,
			}, true)
			if h.win != nil {
				h.win.Show()
			}
		}
		h.renderCompositeOnMain()
	})
}

// ClearOverlay hides any active overlay and repaints the underlying app frame.
func (h *Host) ClearOverlay() {
	h.pendingDiffUntilNS.Store(0)
	h.hasPendingReload.Store(false)
	h.overlay.SetHidden()
	h.requestOverlayFrame(driver.FrameImmediate)
}

// SetDiffEnabled toggles cross-reload changed-area highlighting on live reloads.
func (h *Host) SetDiffEnabled(enabled bool) {
	if !enabled {
		h.pendingDiffUntilNS.Store(0)
	}
	h.overlay.SetDiffEnabled(enabled)
	h.requestOverlayFrame(driver.FrameImmediate)
}

// DiffEnabled reports whether cross-reload changed-area highlighting is active.
func (h *Host) DiffEnabled() bool {
	return h.overlay.DiffEnabled()
}

// LastPixels reads back the current composited RGBA8 framebuffer when supported by the renderer.
func (h *Host) LastPixels() (pix []byte, stride, width, height int, ok bool) {
	done := make(chan struct{})
	h.postMain(func() {
		defer close(done)
		pix, stride, width, height, ok = h.readPixelsOnMain()
	})
	<-done
	return pix, stride, width, height, ok
}

func (h *Host) readPixelsOnMain() (pix []byte, stride, width, height int, ok bool) {
	if rr, isRR := h.renderer.(gpu.ReadbackRenderer); isRR {
		dw, dh, ds := h.currentSurfaceSize()
		w := max(int(math.Round(dw*ds)), 1)
		hdrStride := w * 4
		hh := max(int(math.Round(dh*ds)), 1)
		buf := make([]byte, hdrStride*hh)
		stride, width, height, ok = rr.Readback(buf)
		if !ok && stride > 0 && height > 0 && stride*height > len(buf) {
			buf = make([]byte, stride*height)
			stride, width, height, ok = rr.Readback(buf)
		}
		if ok {
			pix = buf
		}
	}
	return pix, stride, width, height, ok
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

func (h *Host) serveClient(conn net.Conn) {
	fr := proto.NewFrameReader(conn)
	kind, raw, err := fr.ReadFrame()
	if err != nil || kind != proto.MsgHello {
		_ = conn.Close()
		return
	}
	hello, err := proto.DecodeJSON[proto.Hello](raw)
	if err != nil || hello.Version != proto.ProtocolVersion {
		_ = conn.Close()
		return
	}

	h.cacheMu.RLock()
	ack := h.helloMeta
	h.cacheMu.RUnlock()
	ack.Version = proto.ProtocolVersion
	ack.SHMPath = h.shmPath
	ack.SHMSlotSize = h.shmSlotSize
	ack.HostMonoNS = driver.MonotonicNow().Nanoseconds()

	sess := &clientSession{
		h:        h,
		conn:     conn,
		writer:   proto.NewFrameWriter(conn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}

	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	prev := h.activeSess
	h.activeSess = sess
	h.sessMu.Unlock()

	if prev != nil {
		prev.close()
	}

	if err := sess.writeJSON(proto.MsgHelloAck, ack); err != nil {
		sess.close()
		return
	}

	defer func() {
		sess.close()
		h.sessMu.Lock()
		if h.activeSess == sess {
			h.activeSess = nil
		}
		h.sessMu.Unlock()
	}()

	for {
		kind, payload, err := fr.ReadFrame()
		if err != nil {
			return
		}
		switch kind {
		case proto.MsgCreateWindow:
			req, decErr := proto.DecodeJSON[proto.CreateWindow](payload)
			if decErr != nil {
				_ = sess.writeJSON(proto.MsgWindowCreated, proto.WindowCreated{Error: decErr.Error()})
				continue
			}
			var reply proto.WindowCreated
			h.onMainSync(func() {
				reused := h.win != nil
				switch {
				case !reused:
					if cerr := h.createWindowOnMain(req, false); cerr != nil {
						reply = proto.WindowCreated{Error: cerr.Error()}
						return
					}
				case h.isStandby || h.winStyle != makeWindowStyleKey(req):
					reused = false
					if cerr := h.recreateWindowOnMain(sess, req); cerr != nil {
						reply = proto.WindowCreated{Error: cerr.Error()}
						return
					}
				default:
					h.needReset = true
					sess.reusedStartup = true
					h.applyReusedWindowOptions(req)
				}
				reply = proto.WindowCreated{
					WinID:   1,
					Reused:  reused,
					Metrics: h.captureMetricsOnMain(),
				}
			})
			_ = sess.writeJSON(proto.MsgWindowCreated, reply)

		case proto.MsgWindowOp:
			op, decErr := proto.DecodeJSON[proto.WindowOp](payload)
			if decErr == nil {
				h.postMain(func() {
					if h.getActiveSession() != sess {
						return
					}
					h.applyWindowOpOnMain(sess, op)
				})
			}

		case proto.MsgSurfaceOp:
			op, decErr := proto.DecodeJSON[proto.SurfaceOp](payload)
			if decErr == nil {
				h.postMain(func() {
					if h.getActiveSession() != sess {
						return
					}
					h.applySurfaceOpOnMain(sess, op)
				})
			}

		case proto.MsgFrameReady:
			ready, decErr := proto.DecodeFrameReady(payload)
			if decErr != nil {
				continue
			}
			var inline []byte
			if ready.Slot < 0 {
				if len(ready.Payload) == 0 {
					continue
				}
				inline = append([]byte(nil), ready.Payload...)
			}
			h.postMain(func() {
				if h.getActiveSession() != sess || h.win == nil || h.renderer == nil {
					return
				}
				wasReset := h.needReset || ready.Full
				hotDiff := false
				if !wasReset && h.pendingDiffUntilNS.Load() != 0 {
					hotDiff = h.isHotPatchDiffPending(h.nowFn().UnixNano())
				}
				wantDiff := (wasReset || hotDiff) && h.overlay.DiffEnabled() && h.hasAppFrame.Load()
				var prevSnap []primSig
				if wantDiff {
					prevSnap = snapshotFramePrimitives(&h.appPlan, h.appRes)
				}
				if wasReset {
					h.needReset = false
					h.pendingDiffUntilNS.Store(0)
					h.resetAppStateForNewClient()
				}

				var err error
				if ready.Slot >= 0 {
					h.shmMu.RLock()
					shm := h.shm
					if shm != nil && ready.Slot < 2 && int(ready.ByteLen) <= shm.SlotSize() {
						_, err = h.reader.DecodeFrame(shm.SlotBytes(int(ready.Slot))[:ready.ByteLen], &h.appPlan, h.appRes)
					} else {
						err = proto.ErrBadPayload
					}
					h.shmMu.RUnlock()
				} else {
					_, err = h.reader.DecodeFrame(inline, &h.appPlan, h.appRes)
				}
				if err != nil {
					return
				}

				if wantDiff && len(prevSnap) > 0 {
					curSnap := snapshotFramePrimitives(&h.appPlan, h.appRes)
					rects := diffFrameSnapshots(prevSnap, curSnap, planDIPViewport(&h.appPlan))
					if wasReset || len(rects) > 0 {
						h.pendingDiffUntilNS.Store(0)
						h.overlay.SetDiffRects(rects)
					}
				}
				if wasReset {
					// Newly restarted app frames carry initial slab versions; force clean full-surface damage.
					h.appPlan.FullDamage = true
					h.appPlan.SlabReallocated = true
					h.appPlan.LayersDirty = true
					if !h.appPlan.Viewport.Empty() {
						h.appPlan.DamageRects = append(h.appPlan.DamageRects[:0], h.appPlan.Viewport)
						h.appPlan.DamageUnion = h.appPlan.Viewport
					}
				}
				h.appPlanFresh = true
				h.hasAppFrame.Store(true)
				if h.hasPendingReload.Swap(false) || h.overlay.Mode() == OverlayError {
					h.overlay.SetSynced(time.Duration(h.pendingSyncDur.Swap(0)))
				}
				if h.xray != nil && h.xray.armed.Load() {
					h.xray.maybeCaptureOnMain(&h.appPlan, h.nowFn().UnixNano())
				}
				age := int32(h.renderer.BufferAge())
				_ = sess.writeFrameAck(proto.FrameAck{
					WinID:     ready.WinID,
					FrameSeq:  ready.FrameSeq,
					BufferAge: age,
					PresentNS: h.lastPresentNS,
				})
				h.renderCompositeOnMain()
				h.maybeStreamPerfOnMain(h.nowFn().UnixNano())
			})

		case proto.MsgSyncReply:
			if rep, err := proto.DecodeSyncReply(payload); err == nil {
				sess.syncMu.Lock()
				ch := sess.syncWait[rep.ReqID]
				delete(sess.syncWait, rep.ReqID)
				sess.syncMu.Unlock()
				if ch != nil {
					ch <- rep
				}
			}

		case proto.MsgStatePut:
			if sp, err := proto.DecodeStatePut(payload); err == nil && h.vault != nil {
				if sp.Delete {
					h.vault.Delete(sp.Key)
				} else {
					_ = h.vault.Put(sp.Key, sp.Value)
				}
			}

		case proto.MsgStateGet:
			if sg, err := proto.DecodeStateGet(payload); err == nil {
				rep := proto.StateReply{ReqID: sg.ReqID}
				if h.vault != nil {
					if sg.All {
						entries := h.vault.GetAll()
						rep.Found = len(entries) > 0
						rep.Entries = entries
					} else if val, ok := h.vault.Get(sg.Key); ok {
						rep.Found = true
						rep.Entries = []proto.StateEntry{{Key: sg.Key, Value: val}}
					}
				}
				_ = sess.writeStateReply(rep)
			}

		case proto.MsgStateClear:
			if h.vault != nil {
				h.vault.Clear()
			}

		case proto.MsgQuit:
			return
		}
	}
}

func (h *Host) resetAppStateForNewClient() {
	if sr, ok := h.renderer.(gpu.SessionResetter); ok {
		sr.ResetSession()
	}
	// Offset Process A's decoded atlas generations across restarts so stale
	// StreamWriter generation numbers never collide on reload.
	h.reader.GenOffset += 1 << 32
	if h.appRes.MaskAtlas != nil {
		for id := atlas.PageID(0); id < atlas.MaxPages; id++ {
			h.appRes.MaskAtlas.ReleasePageSnapshot(id)
		}
	}
	if h.appRes.ShapeAtlas != nil {
		for id := atlas.PageID(0); id < atlas.MaxPages; id++ {
			h.appRes.ShapeAtlas.ReleasePageSnapshot(id)
		}
	}
	if h.appRes.ColorAtlas != nil {
		for id := atlas.PageID(0); id < atlas.MaxPages; id++ {
			h.appRes.ColorAtlas.ReleasePageSnapshot(id)
		}
	}
	if h.appRes.Images != nil {
		_, _ = h.appRes.Images.TrimTo(0)
	}
	h.appPlanFresh = false
	h.clientRequestedFrame.Store(false)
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
	h.needReset = true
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

func (h *Host) applyWindowOpOnMain(sess *clientSession, op proto.WindowOp) {
	if h.win == nil {
		return
	}
	switch op.Kind {
	case proto.WinOpShow:
		wasVisible := h.win.IsVisible()
		if !wasVisible {
			if sess.reusedStartup {
				h.win.ShowInactive()
			} else {
				h.win.Show()
			}
		}
		h.kickInitialFrameIfAlreadyVisible(sess, wasVisible)
	case proto.WinOpShowInactive:
		wasVisible := h.win.IsVisible()
		if !wasVisible {
			h.win.ShowInactive()
		}
		h.kickInitialFrameIfAlreadyVisible(sess, wasVisible)
	case proto.WinOpHide:
		h.win.Hide()
	case proto.WinOpFocus:
		if !sess.reusedStartup {
			h.win.Focus()
		}
	case proto.WinOpBlur:
		h.win.Blur()
	case proto.WinOpCenter:
		h.win.Center()
	case proto.WinOpMinimize:
		h.win.Minimize()
	case proto.WinOpMaximize:
		h.win.Maximize()
	case proto.WinOpUnmaximize:
		h.win.Unmaximize()
	case proto.WinOpRestore:
		h.win.Restore()
	case proto.WinOpSetFullScreen:
		h.win.SetFullScreen(op.Bool)
	case proto.WinOpSetTitle:
		h.win.SetTitle(op.Text)
	case proto.WinOpSetBounds:
		h.win.SetBounds(op.Rect)
	case proto.WinOpSetContentBound:
		h.win.SetContentBounds(op.Rect)
	case proto.WinOpSetMinSize:
		h.win.SetMinimumSize(op.Size)
	case proto.WinOpSetMaxSize:
		h.win.SetMaximumSize(op.Size)
	case proto.WinOpSetResizable:
		h.win.SetResizable(op.Bool)
	case proto.WinOpSetMovable:
		h.win.SetMovable(op.Bool)
	case proto.WinOpSetAlwaysOnTop:
		h.win.SetAlwaysOnTop(op.Bool)
	case proto.WinOpSetOpacity:
		h.win.SetOpacity(op.Float)
	case proto.WinOpSetHasShadow:
		h.win.SetHasShadow(op.Bool)
	case proto.WinOpSetIgnoreMouse:
		h.win.SetIgnoreMouseEvents(op.Bool)
	case proto.WinOpSetBG:
		if op.Color != nil {
			h.win.SetBackgroundColor(*op.Color)
		}
	case proto.WinOpSetVibrancy:
		h.lastVib = op.Text
		h.win.SetVibrancy(op.Text)
	case proto.WinOpSetVibrancyTint:
		h.win.SetVibrancyTint(op.Color)
	case proto.WinOpStartDrag:
		h.win.StartDrag()
	case proto.WinOpTitleDouble:
		h.win.TitleBarDoubleClicked()
	case proto.WinOpClose:
		// In live mode Process B closing its logical window during reload MUST NOT destroy Process A's window.
	}
}

func (h *Host) kickInitialFrameIfAlreadyVisible(sess *clientSession, wasVisible bool) {
	if h.surf == nil {
		return
	}
	if !wasVisible {
		h.clientRequestedFrame.Store(true)
		h.surf.RequestFrame(driver.FrameImmediate)
		return
	}
	// Already visible on reload: synthesize SurfaceFrame directly to Process B #2 so Frame #1 starts immediately.
	h.clientRequestedFrame.Store(false)
	_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
		WinID: 1,
		Event: driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true},
	})
}

func (h *Host) applySurfaceOpOnMain(sess *clientSession, op proto.SurfaceOp) {
	if h.surf == nil {
		return
	}
	switch op.Kind {
	case proto.SurfOpRequestFrame:
		h.clientRequestedFrame.Store(true)
		h.surf.RequestFrame(op.Urgency)
	case proto.SurfOpFrameNow:
		h.clientRequestedFrame.Store(true)
		h.surf.FrameNow()
	case proto.SurfOpSetFrameRate:
		h.surf.SetFrameRate(op.FPS)
	case proto.SurfOpSetResidency:
		tier := op.Residency
		// Do not allow Process B to pause the host display link while the surface
		// is visible on screen or has an in-flight/requested frame.
		if h.surf != nil && !h.surf.Occluded() {
			if tier == driver.ResidencyHidden {
				tier = driver.ResidencyTier1A
			} else if tier == driver.ResidencyTier1B && h.clientRequestedFrame.Load() {
				tier = driver.ResidencyActive
			}
		}
		h.surf.SetResidency(tier)
	case proto.SurfOpSetBackground:
		h.surf.SetBackground(op.Color)
	case proto.SurfOpSetOpaque:
		h.surf.SetOpaque(op.Bool)
	case proto.SurfOpFirstFrame:
		if !h.firstSent {
			h.firstSent = true
			h.surf.FirstFrame()
		}
	case proto.SurfOpSetCursor:
		h.surf.SetCursor(op.Cursor)
	case proto.SurfOpSetTextInput:
		if op.TextInput != nil {
			h.surf.SetTextInput(driver.TextInputState{
				Active:        op.TextInput.Active,
				Purpose:       op.TextInput.Purpose,
				Caret:         op.TextInput.Caret,
				Text:          op.TextInput.Text,
				Start:         op.TextInput.Start,
				End:           op.TextInput.End,
				NoInputMethod: op.TextInput.NoInputMethod,
			})
		}
	case proto.SurfOpSetDropFormats:
		h.dropFmts = append(h.dropFmts[:0], op.DropFormats...)
		h.surf.SetDropFormats(h.dropFmts)
	case proto.SurfOpStartDataDrag:
		if op.Drag != nil {
			items := make([]transfer.Item, 0, len(op.Drag.Items))
			for _, wi := range op.Drag.Items {
				reps := make([]transfer.Representation, 0, len(wi.Formats))
				for f, b := range wi.Formats {
					reps = append(reps, transfer.Bytes(f, b))
				}
				if len(reps) > 0 {
					items = append(items, transfer.NewItem(reps...))
				}
			}
			h.surf.StartDataDrag(driver.DragRequest{
				Data:       transfer.New(items...),
				Operations: op.Drag.Operations,
				Session:    op.Drag.Session,
				X:          op.Drag.X,
				Y:          op.Drag.Y,
				Preview:    op.Drag.Preview,
				Width:      op.Drag.Width,
				Height:     op.Drag.Height,
				HotX:       op.Drag.HotX,
				HotY:       op.Drag.HotY,
				Done: func(res transfer.Result) {
					errStr := ""
					if res.Err != nil {
						errStr = res.Err.Error()
					}
					_ = sess.writeJSON(proto.MsgDragDone, proto.DragDone{
						WinID:     1,
						Operation: res.Operation,
						Canceled:  res.Canceled,
						Escaped:   res.Escaped,
						PointX:    res.Point.X,
						PointY:    res.Point.Y,
						Err:       errStr,
					})
				},
			})
		}
	case proto.SurfOpCancelDataDrag:
		h.surf.CancelDataDrag()
	}
}

func (h *Host) requestOverlayFrame(urgency driver.FrameUrgency) {
	h.postMain(func() {
		if h.surf != nil {
			h.surf.RequestFrame(urgency)
		}
	})
}

func (h *Host) liveAppLayers() []scene.LayerGPU {
	if h == nil || !h.hasAppFrame.Load() {
		return nil
	}
	return h.appPlan.Layers
}

func (h *Host) renderCompositeOnMain() {
	if h.renderer == nil || h.surf == nil {
		return
	}
	if h.surf.Occluded() && h.firstSent {
		h.needPresentOnShow = true
		return
	}
	p0 := driver.MonotonicNow()
	dw, dh, ds := h.currentSurfaceSize()
	vp := image.Rect(0, 0, max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1))
	scale := float32(ds)

	layers := h.liveAppLayers()
	if h.pickerRepickPending && h.isPickerActive() && h.mount != nil {
		h.pickerRepickPending = false
		if st := h.mount.getStore(); st != nil {
			id, _ := localPickNodeAt(st, layers, float32(dw), float32(dh), h.pickerLastX, h.pickerLastY)
			if st.HoveredNodeID.Peek() != id {
				st.HoverNode(id)
			}
		}
	}
	h.overlay.SetAppLayers(layers)

	ovRes, prevRectPx, active, animateMore := h.overlay.BuildPlan(&h.overlayPlan, vp, scale, h.nowFn())

	var basePlan *scene.FramePlan
	if h.hasAppFrame.Load() {
		basePlan = &h.appPlan
	} else {
		buildStandbyBackdropPlan(&h.backdropPlan, vp, scale)
		basePlan = &h.backdropPlan
	}

	if !basePlan.Viewport.Empty() && (basePlan.Viewport.Dx() != vp.Dx() || basePlan.Viewport.Dy() != vp.Dy()) {
		_ = h.renderer.Resize(basePlan.Viewport.Dx(), basePlan.Viewport.Dy(), scale)
	}

	var err error
	if basePlan == &h.appPlan {
		if h.xray != nil && h.xray.armed.Load() {
			h.xray.maybeCaptureOnMain(&h.appPlan, h.nowFn().UnixNano())
		}
		savedFull := h.appPlan.FullDamage
		savedRects := h.appPlan.DamageRects
		savedUnion := h.appPlan.DamageUnion

		repair := prevRectPx.Intersect(vp)
		for _, prev := range h.prevOverlayRects {
			repair = unionNonEmpty(repair, prev.Intersect(vp))
		}
		var curOverlayPx image.Rectangle
		if active {
			curOverlayPx = h.overlayPlan.DamageUnion.Intersect(vp)
		}
		h.prevOverlayRects[h.prevOverlayIdx] = curOverlayPx
		h.prevOverlayIdx = (h.prevOverlayIdx + 1) % len(h.prevOverlayRects)
		if repair.Empty() && !h.appPlanFresh && active {
			repair = curOverlayPx
		}
		if !repair.Empty() && !h.appPlan.FullDamage {
			patched := h.damageScratch[:0]
			if h.appPlanFresh {
				for _, r := range h.appPlan.DamageRects {
					if c := r.Intersect(vp); !c.Empty() {
						patched = append(patched, c)
						if len(patched) >= len(h.damageScratch)-1 {
							break
						}
					}
				}
			}
			patched = append(patched, repair)
			h.appPlan.DamageRects = patched
			h.appPlan.DamageUnion = unionNonEmpty(h.appPlan.DamageUnion, repair)
		}

		maxPrim := int(h.scrubMaxPrim.Load())
		maxBatch := int(h.scrubMaxBatch.Load())
		if maxPrim < 0 && maxBatch < 0 {
			h.scrubFrozenID = 0
			_, err = h.renderer.Render(&h.appPlan, h.appRes)
		} else {
			srcPlan := &h.appPlan
			if capID := h.scrubCaptureID.Load(); capID != 0 && h.xray != nil {
				if h.scrubFrozenID != capID {
					if h.xray.snapshotPlanByID(capID, &h.scrubFrozenPlan) {
						h.scrubFrozenID = capID
					} else {
						h.scrubFrozenID = 0
					}
				}
				if h.scrubFrozenID == capID {
					srcPlan = &h.scrubFrozenPlan
				}
			} else {
				h.scrubFrozenID = 0
			}
			scrubbed := clampDrawOrderPlan(&h.scrubPlan, srcPlan, &h.scrubBatchScratch, &h.scrubBoundScratch, &h.scrubOpScratch, maxPrim, maxBatch)
			if !vp.Empty() {
				scrubbed.FullDamage = true
				scrubbed.DamageRects = append(h.damageScratch[:0], vp)
				scrubbed.DamageUnion = vp
			}
			_, err = h.renderer.Render(scrubbed, h.appRes)
		}

		h.appPlan.FullDamage = savedFull
		h.appPlan.DamageRects = savedRects
		h.appPlan.DamageUnion = savedUnion
		if h.appPlanFresh {
			clearAppPlanDirtyFlags(&h.appPlan)
			h.appPlanFresh = false
		}
	} else {
		_, err = h.renderer.Render(basePlan, gpu.Resources{})
	}

	if err == nil && active {
		if ovR, ok := h.renderer.(gpu.OverlayRenderer); ok {
			_, _ = ovR.RenderOverlay(&h.overlayPlan, ovRes)
		}
	}
	if err == nil {
		_ = h.renderer.Present()
		h.needPresentOnShow = false
		if !h.firstSent {
			h.firstSent = true
			h.surf.FirstFrame()
		}
	}
	h.lastPresentNS = (driver.MonotonicNow() - p0).Nanoseconds()
	if animateMore {
		h.surf.RequestFrame(driver.FramePaced)
	}
}

func clearAppPlanDirtyFlags(p *scene.FramePlan) {
	p.FullDamage = false
	p.BufferAge = 1
	p.LayersDirty = false
	p.LayerDirty = nil
	p.SlabReallocated = false
	p.SlabDirty = nil
	p.ParamDirty = nil
	p.BrushDirty = nil
	p.ClipsDirty = false
	p.StopsDirty = false
	p.CurvesDirty = false
	p.Transforms3DDirty = false
	p.IndirectDirty = false
}

func (h *Host) currentSurfaceSize() (w, ht, s float64) {
	if h.surf != nil {
		w, ht, s = h.surf.Size()
	}
	if w <= 0 {
		w = defaultWidth
	}
	if ht <= 0 {
		ht = defaultHeight
	}
	if s <= 0 {
		s = 1
	}
	return w, ht, s
}

func (h *Host) detectRefreshRate() float64 {
	if h != nil && h.surf != nil {
		if hz := h.surf.RefreshRate(); hz > 0 {
			return hz
		}
	}
	return 60
}

func (h *Host) captureMetricsOnMain() proto.WindowMetrics {
	if h.win == nil || h.surf == nil {
		return proto.WindowMetrics{Scale: 1, SurfWidth: defaultWidth, SurfHeight: defaultHeight, RefreshRate: 60}
	}
	sw, sh, sc := h.surf.Size()
	hz := h.detectRefreshRate()
	h.cacheMu.Lock()
	h.helloMeta.RefreshRate = hz
	h.cacheMu.Unlock()
	return proto.WindowMetrics{
		Bounds:        h.win.Bounds(),
		ContentBounds: h.win.ContentBounds(),
		TitleBar:      h.win.TitleBar(),
		CornerRadius:  h.win.CornerRadius(),
		SurfWidth:     sw,
		SurfHeight:    sh,
		Scale:         sc,
		RefreshRate:   hz,
		Caps:          h.surf.Caps(),
		Visible:       h.win.IsVisible(),
		Focused:       h.win.IsFocused(),
		Minimized:     h.win.IsMinimized(),
		Maximized:     h.win.IsMaximized(),
		FullScreen:    h.win.IsFullScreen(),
		Occluded:      h.surf.Occluded(),
		WideGamut:     h.surf.WideGamut(),
		ShowsMaterial: h.surf.ShowsMaterial(),
	}
}

func (h *Host) queryClientSync(sess *clientSession, ev driver.SurfaceEvent) (proto.SyncReply, bool) {
	if sess == nil || sess.closed.Load() {
		return proto.SyncReply{}, false
	}
	sess.syncMu.Lock()
	sess.nextReq++
	reqID := sess.nextReq
	ch := make(chan proto.SyncReply, 1)
	sess.syncWait[reqID] = ch
	sess.syncMu.Unlock()

	msg := proto.SurfaceEventMsg{
		WinID: 1,
		ReqID: reqID,
		Event: ev,
	}
	if ev.Drag != nil && len(ev.Drag.Data.Items()) > 0 {
		for _, it := range ev.Drag.Data.Items() {
			fmap := make(map[transfer.Format][]byte)
			for _, f := range it.Formats() {
				if b, err := it.Read(f); err == nil {
					fmap[f] = b
				}
			}
			msg.DragItems = append(msg.DragItems, proto.DragItemWire{Formats: fmap})
		}
	}
	if err := sess.writeSurfaceEvent(msg); err != nil {
		sess.syncMu.Lock()
		delete(sess.syncWait, reqID)
		sess.syncMu.Unlock()
		return proto.SyncReply{}, false
	}
	t := time.NewTimer(syncQueryTimeout)
	defer t.Stop()
	select {
	case rep, ok := <-ch:
		return rep, ok
	case <-t.C:
		sess.syncMu.Lock()
		delete(sess.syncWait, reqID)
		sess.syncMu.Unlock()
		return proto.SyncReply{}, false
	}
}

func (h *Host) sendWindowEvent(kind proto.WindowEventKind) {
	sess := h.getActiveSession()
	if sess == nil {
		return
	}
	_ = sess.writeJSON(proto.MsgWindowEvent, proto.WindowEvent{
		WinID:   1,
		Kind:    kind,
		Metrics: h.captureMetricsOnMain(),
	})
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
func (a hostAppHandler) Terminating()                       { a.h.Quit() }
func (a hostAppHandler) Activated(bool)                     {}
func (a hostAppHandler) DidBecomeActive() {
	if a.h != nil && a.h.ready.Load() {
		a.h.runOnMainSafe(a.h.wakePendingOnMain)
	}
}
func (a hostAppHandler) DidResignActive()                   {}
func (a hostAppHandler) OpenURLs([]string)                  {}
func (a hostAppHandler) OpenFiles([]string)                 {}
func (a hostAppHandler) MenuItemClicked(int)                {}
func (a hostAppHandler) ThemeChanged()                      {}
func (a hostAppHandler) DisplaysChanged()                   {}
func (a hostAppHandler) LocaleChanged()                     {}
func (a hostAppHandler) PowerEvent(string)                  {}
func (a hostAppHandler) NetworkChanged(driver.NetworkStatus) {}
func (a hostAppHandler) HotkeyPressed(int)                  {}
func (a hostAppHandler) HotkeyBound(int, string)            {}
func (a hostAppHandler) NotificationClicked(string)         {}
func (a hostAppHandler) MemoryWarning()                     {}

type hostWinHandler struct {
	h   *Host
	gen uint64
}

func (w hostWinHandler) active() bool      { return w.gen == w.h.winGen.Load() }
func (w hostWinHandler) ShouldClose() bool { return true }
func (w hostWinHandler) Closed() {
	if !w.active() {
		return
	}
	w.h.windowLost.Store(true)
	w.h.Quit()
}
func (h *Host) maybeStreamPerfOnMain(nowNS int64) {
	if h == nil || h.mount == nil || !h.mount.isOpen() {
		return
	}
	st := h.mount.getStore()
	if st == nil || st.ActiveTab.Peek() != devtools.TabPerf {
		return
	}
	if st.PerfLive != nil && !st.PerfLive.Peek() {
		return
	}
	if st.PerfRecording != nil && !st.PerfRecording.Peek() {
		return
	}
	const minPerfStreamIntervalNS = int64(100 * time.Millisecond)
	prev := h.lastPerfStreamNS.Load()
	if prev != 0 && nowNS-prev < minPerfStreamIntervalNS {
		return
	}
	h.lastPerfStreamNS.Store(nowNS)
	h.mount.scheduleRefresh(devtools.RefreshMaskPerf)
}

func (h *Host) wakePendingOnMain() {
	if h == nil || h.windowLost.Load() {
		return
	}
	if h.surf != nil && !h.surf.Occluded() {
		if sess := h.getActiveSession(); sess != nil && h.clientRequestedFrame.Swap(false) {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true},
			})
		}
		h.surf.RequestFrame(driver.FrameImmediate)
	}
	if h.mount != nil {
		h.mount.wakeDevSurfaceOnMain()
	}
}

func (w hostWinHandler) Focused() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvFocused)
		w.h.wakePendingOnMain()
	}
}
func (w hostWinHandler) Blurred() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvBlurred)
	}
}
func (w hostWinHandler) MenuItemClicked(int) {}
func (w hostWinHandler) Resized() {
	if !w.active() {
		return
	}
	if w.h.renderer != nil {
		dw, dh, ds := w.h.currentSurfaceSize()
		_ = w.h.renderer.Resize(max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1), float32(ds))
	}
	if w.h.mount != nil {
		w.h.mount.OnParentMovedOrResized()
	}
	w.h.sendWindowEvent(proto.WinEvResized)
	if w.h.overlay.IsActive(w.h.nowFn()) || w.h.overlay.hasPrevRect() {
		w.h.renderCompositeOnMain()
	}
}
func (w hostWinHandler) Moved() {
	if w.active() {
		if w.h.mount != nil {
			w.h.mount.OnParentMovedOrResized()
		}
		w.h.sendWindowEvent(proto.WinEvMoved)
	}
}
func (w hostWinHandler) Minimized() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvMinimized)
	}
}
func (w hostWinHandler) Restored() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvRestored)
	}
}
func (w hostWinHandler) Maximized() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvMaximized)
	}
}
func (w hostWinHandler) Unmaximized() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvUnmaximized)
	}
}
func (w hostWinHandler) EnteredFullScreen() {
	if w.active() {
		if w.h.mount != nil {
			w.h.mount.OnParentFullScreen(true)
		}
		w.h.sendWindowEvent(proto.WinEvEnteredFS)
	}
}
func (w hostWinHandler) LeftFullScreen() {
	if w.active() {
		if w.h.mount != nil {
			w.h.mount.OnParentFullScreen(false)
		}
		w.h.sendWindowEvent(proto.WinEvLeftFS)
	}
}
func (w hostWinHandler) TitleBarChanged() {
	if w.active() {
		w.h.sendWindowEvent(proto.WinEvTitleBar)
	}
}

func (w hostWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if !w.active() {
		return driver.OutcomeIgnored
	}
	h := w.h
	sess := h.getActiveSession()

	switch ev.Kind {
	case driver.SurfaceFrame:
		needClient := h.clientRequestedFrame.Swap(false)
		if needClient && sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
			return driver.OutcomeHandled
		}
		now := h.nowFn()
		if h.overlay.NeedsRender(now) || (h.overlay.hasPrevRect() && !h.overlay.IsActive(now)) || !h.hasAppFrame.Load() {
			h.renderCompositeOnMain()
		}
		return driver.OutcomeHandled

	case driver.SurfaceShown:
		if h.needPresentOnShow && h.hasAppFrame.Load() {
			h.appPlan.FullDamage = true
			h.appPlan.SlabReallocated = true
			h.appPlan.LayersDirty = true
			h.renderCompositeOnMain()
		}
		if !h.hasAppFrame.Load() && sess != nil {
			h.clientRequestedFrame.Store(false)
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true},
			})
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
		}
		h.wakePendingOnMain()
		return driver.OutcomeHandled

	case driver.SurfaceResize:
		if h.renderer != nil {
			dw, dh, ds := h.currentSurfaceSize()
			_ = h.renderer.Resize(max(int(math.Round(dw*ds)), 1), max(int(math.Round(dh*ds)), 1), float32(ds))
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
		}
		if h.mount != nil && h.mount.isOpen() {
			h.mount.scheduleRefresh(devtools.RefreshMaskTree)
		}
		if h.overlay.IsActive(h.nowFn()) || h.overlay.hasPrevRect() {
			h.renderCompositeOnMain()
		}
		return driver.OutcomeHandled

	case driver.KeyPressed:
		if h.overlay.Mode() == OverlayError {
			if ev.Key == driver.KeyEscape {
				h.ClearOverlay()
				h.renderCompositeOnMain()
				return driver.OutcomeHandled
			}
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			return out
		}
		if h.isPickerActive() && ev.Key == driver.KeyEscape {
			return h.handlePickerEvent(ev)
		}
		if h.isScrubActive() && ev.Key == driver.KeyEscape {
			h.exitScrubOnMain()
			return driver.OutcomeHandled
		}
		if h.overlay.HasFocus() && h.overlay.IsActive(h.nowFn()) {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			if out == driver.OutcomeHandled {
				return out
			}
		}
		if sess == nil {
			return driver.OutcomeIgnored
		}
		rep, ok := h.queryClientSync(sess, ev)
		if !ok {
			return driver.OutcomeIgnored
		}
		return rep.Outcome

	case driver.KeyReleased, driver.TextInput:
		if h.overlay.Mode() == OverlayError {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			return out
		}
		if h.overlay.HasFocus() && h.overlay.IsActive(h.nowFn()) {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			if out == driver.OutcomeHandled {
				return out
			}
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
		}
		return driver.OutcomeIgnored

	case driver.DragRegionAt, driver.DataDragOver, driver.DataDrop, driver.FileDragOver, driver.FileDrop, driver.SurfaceCommandEnabled:
		if sess == nil || h.overlay.Mode() == OverlayError {
			return driver.OutcomeIgnored
		}
		rep, ok := h.queryClientSync(sess, ev)
		if !ok {
			return driver.OutcomeIgnored
		}
		if ev.Drag != nil {
			ev.Drag.Operation = rep.DragOp
		}
		return rep.Outcome

	default:
		if h.overlay.Mode() == OverlayError {
			out, repaint := h.overlay.HandleEvent(ev)
			if repaint {
				h.renderCompositeOnMain()
			}
			return out
		}
		if ev.Kind == driver.PointerDown || ev.Kind == driver.SurfaceBlur {
			h.pickerConsumedDown = false
		} else if (ev.Kind == driver.PointerUp || ev.Kind == driver.PointerCancel) &&
			!h.overlay.IsCapturingPointer() && h.pickerConsumedDown {
			h.pickerConsumedDown = false
			return driver.OutcomeHandled
		}
		if h.overlay.IsActive(h.nowFn()) {
			switch ev.Kind {
			case driver.PointerDown:
				if h.overlay.ContainsChromePoint(ev.X, ev.Y) {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				h.overlay.ClearFocus()
				if h.isPickerActive() {
					return h.handlePickerEvent(ev)
				}
			case driver.PointerMove:
				if h.overlay.IsCapturingPointer() {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				if h.overlay.ContainsChromePoint(ev.X, ev.Y) {
					h.overlayHovering = true
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				if h.overlayHovering {
					h.overlayHovering = false
					_, repaint := h.overlay.HandleEvent(driver.SurfaceEvent{
						Kind:      driver.PointerLeave,
						Timestamp: ev.Timestamp,
					})
					if repaint {
						h.renderCompositeOnMain()
					}
				}
				if h.isPickerActive() {
					return h.handlePickerEvent(ev)
				}
			case driver.PointerUp, driver.PointerCancel:
				if h.overlay.IsCapturingPointer() {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
				if h.isPickerActive() {
					return h.handlePickerEvent(ev)
				}
			case driver.PointerScroll:
				if h.overlay.ContainsChromePoint(ev.X, ev.Y) {
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
					return driver.OutcomeHandled
				}
			case driver.PointerLeave:
				if h.overlayHovering || h.overlay.IsCapturingPointer() {
					h.overlayHovering = false
					_, repaint := h.overlay.HandleEvent(ev)
					if repaint {
						h.renderCompositeOnMain()
					}
				}
			}
		}
		if h.isScrubActive() {
			if ev.Kind == driver.PointerScroll {
				return driver.OutcomeHandled
			}
			if h.scrubCaptureID.Load() != 0 {
				switch ev.Kind {
				case driver.PointerDown, driver.PointerUp, driver.PointerMove:
					return driver.OutcomeHandled
				}
			}
		}
		if ev.Kind == driver.PointerScroll && h.mount != nil {
			if h.isPickerActive() {
				h.pickerLastX = ev.X
				h.pickerLastY = ev.Y
				h.pickerRepickPending = true
			} else if st := h.mount.getStore(); st != nil && st.HoveredNodeID.Peek() != 0 {
				st.HoverNode(0)
			}
		}
		if sess != nil {
			_ = sess.writeSurfaceEvent(proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			})
			// Pre-arm next VSync immediately on scroll events to avoid losing a 120Hz frame to IPC round-trip latency.
			if ev.Kind == driver.PointerScroll && (ev.DX != 0 || ev.DY != 0 || ev.ScrollPhase == driver.ScrollPhaseEnded || ev.ScrollPhase == driver.ScrollPhaseCancelled) {
				h.clientRequestedFrame.Store(true)
				if h.surf != nil {
					h.surf.RequestFrame(driver.FramePaced)
				}
			}
		}
		return driver.OutcomeIgnored
	}
}
