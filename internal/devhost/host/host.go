package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

const (
	defaultMaxSnapFrames = 120
	hostTimingRingCap    = 128
	diffOverlayDuration  = 1800 * time.Millisecond
)

// Config configures the Process A persistent Etch Scene Host.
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
	MaxSnapFrames   int
	OnQuit          func()
}

// Host is Process A in live/dev mode: it owns the persistent OS/mock window,
// decodes ETCHFRM2 frames from Process B over SHM/IPC, renders via gpu.Renderer,
// preserves Session State Vault entries across reloads, and records .etch-snap frames.
type Host struct {
	cfg Config

	ln           net.Listener
	addr         string
	shm          *proto.SHMRing
	vault        *StateVault
	rec          *probe.Recorder
	xray         *xrayStore
	bridge       *ctlBridge
	ctlSrv       *ctl.Server
	ctlAddr      string
	nowFn        func() time.Time
	backendReady chan struct{}
	backendOnce  sync.Once

	quitCh      chan struct{}
	quitOnce    sync.Once
	cleanupOnce sync.Once
	wg          sync.WaitGroup

	mu             sync.Mutex
	client         *clientConn
	win            driver.Window
	winMetrics     proto.WindowMetrics
	winCreated     bool
	renderer       gpu.Renderer
	rdg            gpu.RDGCompiler
	rdgPlan        gpu.RDGPlan
	res            gpu.Resources
	curPkt         proto.FramePacket
	hasPkt         bool
	lastPix        []byte
	lastStride     int
	lastW          int
	lastH          int
	lastScale      float32
	snapRing       [][]byte
	snapMax        int
	diffEnabled    atomic.Bool
	hotPatching    atomic.Bool
	statusState    string
	statusDetail   string
	lastSyncDur    time.Duration
	lastFrameAtNS  int64
	bufferAgeCount uint32

	hasAppFrame          atomic.Bool
	lastSeenJankSeq      atomic.Uint64
	lastSeenJankTotal    atomic.Uint64
	unrenderedOverwrites atomic.Uint64
	drawableDeferrals    atomic.Uint64
	renderErrors         atomic.Uint64

	timingMu    sync.RWMutex
	timingRing  [hostTimingRingCap]ctl.HostFrameTiming
	timingHead  int
	timingCount int

	scrubActive    bool
	scrubCaptureID uint64
	scrubMaxItem   int
	scrubMaxSpan   int
	scrubPkt       proto.FramePacket
	scrubScene     scene.GPUScene

	diffMu           sync.Mutex
	hotPatchPrevSigs []scenePrimSig
	diffBoxes        []DiffBox
	diffShownUntil   time.Time

	overlay         *Overlay
	overlayTex      gpu.TextureHandle
	lastOverlayDesc gpu.ExternalTextureDesc
	overlayPixBuf   []byte
	compositeScene  scene.GPUScene
	compItems       []scene.Item
	compBounds      []scene.CullBounds
	compTransforms  []scene.TransformGPU
	compSpans       []scene.SpanDesc
	overlayRenderQ  atomic.Bool
	mount           *mountManager
	picker          *HostPicker

	postMu sync.Mutex
	postQ  []func()
}

type clientConn struct {
	conn   net.Conn
	fw     *proto.FrameWriter
	sendMu sync.Mutex
	closed atomic.Bool
}

// New constructs and binds a persistent Scene Host listener, SHM ring, and optional ctl server.
func New(cfg Config) (*Host, error) {
	if cfg.AppName == "" {
		cfg.AppName = "Etch"
	}
	if cfg.MaxSnapFrames <= 0 {
		cfg.MaxSnapFrames = defaultMaxSnapFrames
	}
	ln, addr, err := proto.Listen(cfg.Addr)
	if err != nil {
		return nil, err
	}

	shmDir := cfg.SHMDir
	if shmDir == "" {
		shmDir = os.TempDir()
	}
	_ = os.MkdirAll(shmDir, 0o755)
	shmPath := filepath.Join(shmDir, fmt.Sprintf("etchfrm2-%d.shm", os.Getpid()))
	shm, err := proto.CreateSHM(shmPath, proto.DefaultSHMSlotBytes)
	if err != nil {
		// Non-fatal fallback: inline MsgFrame still works if mmap is unavailable.
		shm = nil
	}

	rec := probe.NewRecorderMask(probe.MaskAll)
	h := &Host{
		cfg:          cfg,
		ln:           ln,
		addr:         addr,
		shm:          shm,
		vault:        NewStateVault(0, 0),
		rec:          rec,
		xray:         newXrayStore(),
		nowFn:        time.Now,
		backendReady: make(chan struct{}),
		quitCh:       make(chan struct{}),
		snapMax:      cfg.MaxSnapFrames,
		res: gpu.Resources{
			Textures:   gpu.NewTextureRegistry(),
			MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 2048, MaxPages: 16, LazyFirstPage: true}),
			ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 2048, MaxPages: 16, LazyFirstPage: true}),
			ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 256, MaxPageSize: 2048, MaxPages: 16, LazyFirstPage: true}),
		},
	}
	h.mount = newMountManager(h)
	h.picker = NewHostPicker(
		func(wx, wy float32) (uint64, string, bool) {
			hit, ok := h.PickAt(wx, wy)
			if !ok || hit.NodeID == 0 {
				return 0, "", false
			}
			return hit.NodeID, "", true
		},
		func(nodeID uint64) {
			if h.mount != nil && h.mount.Store() != nil {
				h.mount.Store().HoverNode(nodeID)
			}
		},
		func(nodeID uint64) {
			if h.mount != nil && h.mount.Store() != nil {
				st := h.mount.Store()
				st.HighlightNode(nodeID)
				h.mount.OpenTab(devtools.TabElements)
			}
		},
		func(active bool) {
			if h.overlay != nil {
				h.overlay.SetPickerActive(active)
			}
			if h.mount != nil && h.mount.Store() != nil {
				h.mount.Store().PickerActive.Set(active)
			}
		},
	)
	h.overlay = NewOverlay(h.nowFn)
	h.overlay.SetStore(h.mount.Store())
	h.overlay.SetAlwaysShowPill(cfg.AlwaysShowPill)
	h.overlay.SetDiffEnabled(cfg.ShowDiff)
	h.overlay.SetCallbacks(OverlayCallbacks{
		OnCopy:  func(txt string) { h.copyToClipboard(txt) },
		OnToggleDevTools: func() {
			if h.mount != nil {
				h.mount.Toggle()
			}
		},
		OnTogglePicker: func() {
			if h.picker != nil {
				h.picker.SetActive(!h.picker.Active())
			}
		},
		OnToggleDiff: func() { h.SetDiffEnabled(!h.DiffEnabled()) },
		OnOpenOverride: func() {
			if h.mount != nil {
				h.mount.OpenTab(devtools.TabControls)
			}
		},
		OnOpenWarn: func() {
			if h.mount != nil {
				h.mount.OpenTab(devtools.TabPerf)
			}
		},
		OnExitScrub: func() { h.ExitScrub() },
		OnDirty:     func() { h.scheduleOverlayComposite() },
	})
	h.diffEnabled.Store(cfg.ShowDiff)

	if cfg.CtlAddr != "" {
		br, err := newCtlBridge(h, cfg.CtlAddr, cfg.UpstreamCtlAddr, rec)
		if err != nil {
			h.cleanupTransport()
			return nil, err
		}
		br.mountMu.Lock()
		br.onMount = h.mount.SetConfig
		br.getMount = h.mount.Config
		br.mount = h.mount.Config()
		br.mountMu.Unlock()
		h.bridge = br
		h.ctlSrv = br.Server()
		h.ctlAddr = br.Addr()
	}

	h.wg.Add(1)
	go h.acceptLoop()
	return h, nil
}

func (h *Host) ctlHooks() ctl.Hooks {
	return ctl.Hooks{
		Info: func() ctl.RuntimeInfo {
			backendName := h.cfg.GPUPref
			if backendName == "" {
				backendName = "auto"
			}
			h.mu.Lock()
			wins := 0
			if h.winCreated {
				wins = 1
			}
			h.mu.Unlock()
			return ctl.RuntimeInfo{
				Backend:  backendName,
				Surfaces: wins,
			}
		},
	}
}

func (h *Host) Addr() string    { return h.addr }
func (h *Host) CtlAddr() string { return h.ctlAddr }
func (h *Host) Recorder() *probe.Recorder {
	return h.rec
}

func (h *Host) ActiveClientConnected() bool {
	h.mu.Lock()
	c := h.client
	h.mu.Unlock()
	return c != nil && !c.closed.Load()
}

func (h *Host) SetBuilding(reason string) {
	h.mu.Lock()
	h.statusState = "building"
	h.statusDetail = reason
	h.mu.Unlock()
	if h.overlay != nil {
		h.overlay.SetBuilding(reason)
	}
}

func (h *Host) SetError(title, errText string) {
	h.mu.Lock()
	h.statusState = "error"
	if title != "" {
		h.statusDetail = title + ": " + errText
	} else {
		h.statusDetail = errText
	}
	h.mu.Unlock()
	if h.overlay != nil {
		h.overlay.SetError(title, errText)
	}
}

func (h *Host) SetSynced(dur time.Duration) {
	h.mu.Lock()
	h.statusState = "synced"
	h.lastSyncDur = dur
	h.mu.Unlock()
	if h.overlay != nil {
		h.overlay.SetSynced(dur)
	}
}

func (h *Host) DiffEnabled() bool { return h.diffEnabled.Load() }
func (h *Host) SetDiffEnabled(on bool) {
	h.diffEnabled.Store(on)
	if h.overlay != nil {
		h.overlay.SetDiffEnabled(on)
	}
}
func (h *Host) BeginHotPatch() {
	if h == nil {
		return
	}
	h.mu.Lock()
	var prevSigs []scenePrimSig
	if h.hasPkt {
		prevSigs = snapshotSceneSigs(&h.curPkt.Scene)
	}
	h.mu.Unlock()
	h.diffMu.Lock()
	h.hotPatchPrevSigs = prevSigs
	h.diffMu.Unlock()
	h.hotPatching.Store(true)
}
func (h *Host) CancelHotPatch() { h.hotPatching.Store(false) }

func (h *Host) ClearStateVault() {
	if h.vault != nil {
		h.vault.Clear()
	}
}

func (h *Host) StateVaultStats() (keys, totalBytes int) {
	if h.vault == nil {
		return 0, 0
	}
	return h.vault.Stats()
}

// LastPixels returns a defensive copy of the most recently presented frame pixels.
func (h *Host) LastPixels() (pix []byte, stride, w, ht int, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.lastPix) == 0 || h.lastW <= 0 || h.lastH <= 0 {
		return nil, 0, 0, 0, false
	}
	cp := make([]byte, len(h.lastPix))
	copy(cp, h.lastPix)
	return cp, h.lastStride, h.lastW, h.lastH, true
}

// LastTelemetry returns the latest decoded ETCHFRM2 telemetry payload.
func (h *Host) LastTelemetry() (proto.FrameTelemetry, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hasPkt {
		return proto.FrameTelemetry{}, false
	}
	out := h.curPkt.Telemetry
	if len(h.curPkt.Telemetry.Channels) > 0 {
		out.Channels = append([]proto.ChannelSample(nil), h.curPkt.Telemetry.Channels...)
	}
	return out, true
}

// PickAt picks the topmost scene primitive/node at surface DIP coordinates (wx, wy).
func (h *Host) PickAt(wx, wy float32) (proto.PickHit, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hasPkt {
		return proto.PickHit{}, false
	}
	hit := proto.PickSceneNode(&h.curPkt.Scene, h.curPkt.DevItemToNode, wx, wy)
	return hit, hit.Hit
}

// RecordedFrames returns the number of ETCHFRM2 frames retained in the live scrubber ring.
func (h *Host) RecordedFrames() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.snapRing)
}

// ScrubFrame decodes retained ETCHFRM2 frame idx into dst with 0-alloc reuse.
func (h *Host) ScrubFrame(idx int, dst *proto.FramePacket) error {
	h.mu.Lock()
	if idx < 0 || idx >= len(h.snapRing) {
		h.mu.Unlock()
		return proto.ErrBadSnapIndex
	}
	raw := append([]byte(nil), h.snapRing[idx]...)
	h.mu.Unlock()
	return proto.DecodeETCHFRM2Into(raw, dst)
}

// WriteSnapBundle writes all retained ETCHFRM2 frames into an .etch-snap bundle file.
func (h *Host) WriteSnapBundle(path string) error {
	h.mu.Lock()
	blobs := make([][]byte, len(h.snapRing))
	for i, b := range h.snapRing {
		blobs[i] = append([]byte(nil), b...)
	}
	h.mu.Unlock()

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	sw, err := proto.NewSnapWriter(f)
	if err != nil {
		_ = f.Close()
		return err
	}
	for _, raw := range blobs {
		if err := sw.AppendFrameBytes(raw); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := sw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Run runs the host driver backend event loop until Quit is called.
func (h *Host) Run() error {
	defer h.cleanupTransport()
	if h.cfg.Backend == nil {
		h.markBackendReady()
		<-h.quitCh
		return nil
	}
	if err := h.cfg.Backend.Init(h, driver.AppOptions{Name: h.cfg.AppName}); err != nil {
		h.markBackendReady()
		return err
	}
	h.markBackendReady()
	h.Dispatch()
	err := h.cfg.Backend.Run()
	h.quitOnce.Do(func() {
		close(h.quitCh)
	})
	return err
}

func (h *Host) markBackendReady() {
	h.backendOnce.Do(func() {
		close(h.backendReady)
	})
}

// Quit stops the host event loop, closes IPC listeners/SHM, and destroys the renderer.
func (h *Host) Quit() {
	h.quitOnce.Do(func() {
		close(h.quitCh)
	})
	if h.cfg.Backend != nil {
		h.cfg.Backend.Quit()
	}
	h.cleanupTransport()
	h.wg.Wait()
	if h.mount != nil {
		h.mount.Destroy()
	}
	if h.shm != nil {
		h.shm.Close()
		h.shm = nil
	}
	h.mu.Lock()
	if h.overlay != nil {
		h.overlay.Destroy()
	}
	if h.res.Textures != nil {
		h.res.Textures.Close()
	}
	if h.renderer != nil {
		h.renderer.Destroy()
		h.renderer = nil
	}
	h.mu.Unlock()
}

func (h *Host) cleanupTransport() {
	h.cleanupOnce.Do(func() {
		if h.bridge != nil {
			_ = h.bridge.Close()
		} else if h.ctlSrv != nil {
			_ = h.ctlSrv.Close()
		}
		if h.ln != nil {
			_ = h.ln.Close()
		}
		h.mu.Lock()
		c := h.client
		h.client = nil
		h.mu.Unlock()
		if c != nil {
			c.close()
		}
	})
}

func (c *clientConn) sendMsg(kind proto.MsgKind, payload []byte) error {
	if c == nil || c.closed.Load() {
		return net.ErrClosed
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return c.fw.WriteFrame(kind, payload)
}

func (c *clientConn) sendJSON(kind proto.MsgKind, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.sendMsg(kind, b)
}

func (c *clientConn) close() {
	if c == nil {
		return
	}
	if c.closed.CompareAndSwap(false, true) {
		_ = c.conn.Close()
	}
}

func (h *Host) acceptLoop() {
	defer h.wg.Done()
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return
		}
		cc := &clientConn{
			conn: conn,
			fw:   proto.NewFrameWriter(conn),
		}
		h.mu.Lock()
		prev := h.client
		h.client = cc
		h.mu.Unlock()
		if prev != nil {
			prev.close()
		}
		h.wg.Add(1)
		go h.serveClient(cc)
	}
}

func (h *Host) serveClient(cc *clientConn) {
	defer h.wg.Done()
	defer func() {
		cc.close()
		h.mu.Lock()
		if h.client == cc {
			h.client = nil
		}
		h.mu.Unlock()
	}()

	fr := proto.NewFrameReader(cc.conn)
	var ackBuf [proto.FrameAckBytes]byte
	for {
		kind, payload, err := fr.ReadFrame()
		if err != nil {
			return
		}
		switch kind {
		case proto.MsgHello:
			if err := h.handleHello(cc); err != nil {
				return
			}
		case proto.MsgCreateWindow:
			cw, err := proto.DecodeJSON[proto.CreateWindow](payload)
			if err != nil {
				return
			}
			h.handleCreateWindow(cc, cw)
		case proto.MsgWindowOp:
			op, err := proto.DecodeJSON[proto.WindowOp](payload)
			if err == nil {
				h.handleWindowOp(op)
			}
		case proto.MsgSurfaceOp:
			op, err := proto.DecodeJSON[proto.SurfaceOp](payload)
			if err == nil {
				h.handleSurfaceOp(op)
			}
		case proto.MsgStatePut:
			if sp, err := proto.DecodeStatePut(payload); err == nil {
				if sp.Delete {
					h.vault.Delete(sp.Key)
				} else {
					_ = h.vault.Put(sp.Key, sp.Value)
				}
			}
		case proto.MsgStateGet:
			if sg, err := proto.DecodeStateGet(payload); err == nil {
				rep := proto.StateReply{ReqID: sg.ReqID}
				if sg.All {
					rep.Entries = h.vault.GetAll()
					rep.Found = len(rep.Entries) > 0
				} else if v, ok := h.vault.Get(sg.Key); ok {
					rep.Found = true
					rep.Entries = []proto.StateEntry{{Key: sg.Key, Value: v}}
				}
				_ = cc.sendMsg(proto.MsgStateReply, proto.EncodeStateReply(rep))
			}
		case proto.MsgStateClear:
			h.vault.Clear()
		case proto.MsgFrame:
			ready, inline, err := proto.DecodeFrameReady(payload)
			if err != nil {
				continue
			}
			ack, ok := h.handleFrame(ready, inline)
			if ok {
				raw := proto.AppendFrameAck(ackBuf[:0], ack)
				_ = cc.sendMsg(proto.MsgFrameAck, raw)
			}
		case proto.MsgQuit:
			return
		}
	}
}

func (h *Host) handleHello(cc *clientConn) error {
	ack := proto.HelloAck{
		Version:     proto.FrameVersion2,
		RefreshRate: 60,
		Scale:       1,
		HostMonoNS:  int64(driver.MonotonicNow()),
	}
	if h.cfg.Backend != nil {
		ack.Dark = h.cfg.Backend.Theme().IsDark()
		ack.Prefs = h.cfg.Backend.Theme().Preferences()
		disps := h.cfg.Backend.Screen().Displays()
		ack.Displays = disps
		if len(disps) > 0 && disps[0].ScaleFactor > 0 {
			ack.Scale = disps[0].ScaleFactor
		}
	}
	if h.shm != nil {
		ack.SHMPath = h.shm.Path()
		ack.SHMSlotSize = h.shm.SlotSize()
	}
	return cc.sendJSON(proto.MsgHelloAck, ack)
}

func (h *Host) handleCreateWindow(cc *clientConn, cw proto.CreateWindow) {
	select {
	case <-h.backendReady:
	case <-h.quitCh:
		return
	case <-time.After(3 * time.Second):
	}

	h.mu.Lock()
	existingWin := h.win
	existingCreated := h.winCreated
	existingMetrics := h.winMetrics
	h.mu.Unlock()

	if existingCreated && existingWin != nil {
		_ = cc.sendJSON(proto.MsgWindowCreated, proto.WindowCreated{
			WinID:   1,
			Reused:  true,
			Metrics: existingMetrics,
		})
		// Kick off an immediate SurfaceFrame so newly swapped Process B paints onto the reused window.
		h.forwardSurfaceEvent(1, driver.SurfaceEvent{
			Kind:      driver.SurfaceFrame,
			Timestamp: driver.MonotonicNow(),
		})
		return
	}

	if h.cfg.Backend == nil {
		w := max(cw.Width, 1)
		ht := max(cw.Height, 1)
		m := proto.WindowMetrics{
			SurfWidth:  float64(w),
			SurfHeight: float64(ht),
			Scale:      1,
			Visible:    true,
		}
		h.mu.Lock()
		h.winCreated = true
		h.winMetrics = m
		h.mu.Unlock()
		_ = cc.sendJSON(proto.MsgWindowCreated, proto.WindowCreated{WinID: 1, Metrics: m})
		return
	}

	type winRes struct {
		win     driver.Window
		metrics proto.WindowMetrics
		err     error
	}
	ch := make(chan winRes, 1)
	h.postMain(func() {
		opts := cw.ToDriverOptions()
		w, err := h.cfg.Backend.NewWindow(opts, h)
		if err != nil {
			ch <- winRes{err: err}
			return
		}
		if pref := strings.ToLower(strings.TrimSpace(h.cfg.GPUPref)); pref == "" || pref == "auto" || pref == "metal" {
			if surf := w.Surface(); surf != nil {
				_ = surf.Native()
			}
		}
		m := snapshotMetrics(w, opts)
		ch <- winRes{win: w, metrics: m}
	})

	res := <-ch
	if res.err != nil {
		_ = cc.sendJSON(proto.MsgWindowCreated, proto.WindowCreated{Error: res.err.Error()})
		return
	}
	h.mu.Lock()
	h.win = res.win
	h.winCreated = true
	h.winMetrics = res.metrics
	h.mu.Unlock()
	_ = cc.sendJSON(proto.MsgWindowCreated, proto.WindowCreated{
		WinID:   1,
		Metrics: res.metrics,
	})
}

func snapshotMetrics(w driver.Window, opts *driver.WindowOptions) proto.WindowMetrics {
	m := proto.WindowMetrics{
		Bounds:        w.Bounds(),
		ContentBounds: w.ContentBounds(),
		TitleBar:      w.TitleBar(),
		CornerRadius:  w.CornerRadius(),
		Scale:         1,
		RefreshRate:   60,
		Visible:       w.IsVisible() || opts != nil,
		Focused:       w.IsFocused(),
		Minimized:     w.IsMinimized(),
		Maximized:     w.IsMaximized(),
		FullScreen:    w.IsFullScreen(),
	}
	if opts != nil {
		m.SurfWidth = float64(max(opts.Width, 1))
		m.SurfHeight = float64(max(opts.Height, 1))
	}
	if surf := w.Surface(); surf != nil {
		sw, sh, sc := surf.Size()
		if sw > 0 && sh > 0 {
			m.SurfWidth, m.SurfHeight = sw, sh
		}
		if sc > 0 {
			m.Scale = sc
		}
		if rr := surf.RefreshRate(); rr > 0 {
			m.RefreshRate = rr
		}
		m.Caps = surf.Caps()
		m.Occluded = surf.Occluded()
		m.WideGamut = surf.WideGamut()
		m.ShowsMaterial = surf.ShowsMaterial()
	}
	return m
}

func (h *Host) handleFrame(ready proto.FrameReady, inline []byte) (proto.FrameAck, bool) {
	tRecv := driver.MonotonicNow()
	queueWait := int64(0)
	if ready.SubmitNS > 0 && int64(tRecv) > ready.SubmitNS {
		queueWait = int64(tRecv) - ready.SubmitNS
	}

	var frameBytes []byte
	if ready.Slot >= 0 {
		if h.shm == nil {
			return proto.FrameAck{}, false
		}
		slot := h.shm.SlotBytes(int(ready.Slot))
		if int(ready.ByteLen) > len(slot) {
			return proto.FrameAck{}, false
		}
		// Copy slot out briefly so Process B cannot overwrite while host decodes/records.
		frameBytes = make([]byte, ready.ByteLen)
		copy(frameBytes, slot[:ready.ByteLen])
	} else {
		if uint32(len(inline)) < ready.ByteLen {
			return proto.FrameAck{}, false
		}
		frameBytes = append([]byte(nil), inline[:ready.ByteLen]...)
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	tDec0 := driver.MonotonicNow()
	if err := proto.DecodeETCHFRM2Into(frameBytes, &h.curPkt); err != nil {
		h.renderErrors.Add(1)
		return proto.FrameAck{}, false
	}
	h.hasPkt = true
	h.hasAppFrame.Store(true)
	proto.ApplyResources(h.res, h.curPkt.Resources)
	decodeNS := int64(driver.MonotonicNow() - tDec0)

	// Record frame blob into .etch-snap ring buffer.
	if len(h.snapRing) >= h.snapMax {
		copy(h.snapRing, h.snapRing[1:])
		h.snapRing[len(h.snapRing)-1] = frameBytes
	} else {
		h.snapRing = append(h.snapRing, frameBytes)
	}

	if h.hotPatching.CompareAndSwap(true, false) {
		h.diffMu.Lock()
		prevSigs := h.hotPatchPrevSigs
		h.hotPatchPrevSigs = nil
		h.diffMu.Unlock()
		if h.diffEnabled.Load() && len(prevSigs) > 0 {
			boxes := computeSceneDiffBoxes(prevSigs, snapshotSceneSigs(&h.curPkt.Scene))
			h.diffMu.Lock()
			h.diffBoxes = boxes
			h.diffShownUntil = h.nowFn().Add(diffOverlayDuration)
			h.diffMu.Unlock()
			if h.overlay != nil {
				h.overlay.SetDiffBoxes(boxes)
			}
		}
	}

	activeScene := &h.curPkt.Scene
	if h.scrubActive {
		h.sliceSceneForScrub(&h.scrubScene, &h.scrubPkt.Scene, h.scrubMaxItem, h.scrubMaxSpan)
		activeScene = &h.scrubScene
	}

	stats, renderNS, presentNS, bufAge, rerr := h.renderSceneLocked(activeScene, h.curPkt.Telemetry.CullMode)
	if rerr != nil {
		h.renderErrors.Add(1)
		return proto.FrameAck{}, false
	}

	if h.xray != nil {
		h.xray.maybeCaptureOnMain(&h.curPkt, &h.rdgPlan, h.nowFn().UnixNano())
	}

	ageHits := h.curPkt.Telemetry.BufferAgeHits
	if bufAge > 0 && ageHits == 0 {
		ageHits = h.bufferAgeCount
	}
	h.curPkt.Telemetry.BufferAge = bufAge
	h.curPkt.Telemetry.BufferAgeHits = ageHits
	h.curPkt.Telemetry.CullMode = uint8(h.rdgPlan.CullMode)
	h.curPkt.Telemetry.RDGMode = uint8(h.rdgPlan.Mode)
	h.curPkt.Telemetry.ScratchRTBytes = uint64(h.rdgPlan.ScratchBytesUsed)

	h.recordProbeFrameLocked(stats, decodeNS, renderNS, presentNS, bufAge)
	h.recordHostTimingLocked(ready.FrameSeq, queueWait, decodeNS, renderNS, presentNS, bufAge, stats)
	if h.ctlSrv != nil {
		h.ctlSrv.NotifyHostFrame()
	}

	ack := proto.FrameAck{
		WinID:           ready.WinID,
		CullMode:        uint8(h.rdgPlan.CullMode),
		RDGMode:         uint8(h.rdgPlan.Mode),
		MemorylessDepth: h.curPkt.Telemetry.MemorylessDepth,
		FrameSeq:        ready.FrameSeq,
		HostQueueNS:     queueWait,
		HostDecodeNS:    decodeNS,
		HostRenderNS:    renderNS,
		HostPresentNS:   presentNS,
		BufferAge:       bufAge,
		ScratchRTBytes:  h.rdgPlan.ScratchBytesUsed,
	}
	return ack, true
}

func (h *Host) renderSceneLocked(sc *scene.GPUScene, cullMode uint8) (stats gpu.FrameStats, renderNS, presentNS int64, bufAge uint32, err error) {
	if sc == nil {
		return stats, 0, 0, 0, errors.New("host: nil scene")
	}
	lw := max(int(sc.LayoutWidth), 1)
	lh := max(int(sc.LayoutHeight), 1)
	scale := posScale(sc.Scale)
	pxW := max(int(float32(lw)*scale+0.5), 1)
	pxH := max(int(float32(lh)*scale+0.5), 1)

	if err := h.ensureRendererLocked(pxW, pxH, scale); err != nil {
		return stats, 0, 0, 0, err
	}
	if pxW != h.lastW || pxH != h.lastH || scale != h.lastScale {
		_ = h.renderer.Resize(pxW, pxH, scale)
	}

	tRend0 := driver.MonotonicNow()
	bufAge = h.renderer.BufferAge()
	if bufAge > 0 {
		h.bufferAgeCount++
	}
	renderScene := sc
	overlayRendered := false
	isMetal := h.renderer.Caps().Backend == gpu.BackendMetal
	if h.overlay != nil && h.overlay.Active(h.nowFn()) {
		if h.overlay.Render(lw, lh, scale, isMetal, h.nowFn()) {
			overlayRendered = true
			if isMetal {
				if desc, ok := h.overlay.ExportTexture(); ok {
					if h.res.Textures == nil {
						h.res.Textures = gpu.NewTextureRegistry()
					}
					if h.overlayTex.ID == 0 {
						h.overlayTex = h.res.Textures.Alloc()
					}
					if h.overlayTex.ID != 0 && extTexDescChanged(desc, h.lastOverlayDesc) {
						if updated, uok := h.res.Textures.Update(h.overlayTex, desc); uok {
							h.overlayTex = updated
							h.lastOverlayDesc = desc
						}
					}
					if h.overlayTex.ID != 0 {
						h.buildCompositeSceneLocked(sc, lw, lh, scale)
						renderScene = &h.compositeScene
					}
				}
			}
		}
	}
	vp := geom.RectF{W: float64(lw), H: float64(lh)}
	h.rdg.Compile(renderScene, h.renderer.Caps(), scene.CullMode(cullMode), vp, &h.rdgPlan)
	stats, rerr := h.renderer.Render(renderScene, &h.rdgPlan, h.res)
	renderNS = int64(driver.MonotonicNow() - tRend0)
	if rerr != nil {
		if errors.Is(rerr, gpu.ErrFrameSkipped) {
			h.drawableDeferrals.Add(1)
		}
		return stats, renderNS, 0, bufAge, rerr
	}

	tPres0 := driver.MonotonicNow()
	if rr, ok := h.renderer.(gpu.ReadbackRenderer); ok {
		need := pxW * pxH * 4
		if cap(h.lastPix) < need {
			h.lastPix = make([]byte, need)
		}
		h.lastPix = h.lastPix[:need]
		if st, w, ht, ok := rr.Readback(h.lastPix); ok {
			if overlayRendered && !isMetal && h.overlay != nil {
				if ovPix, _, ow, oh, ook := h.overlay.ReadbackPixels(h.overlayPixBuf); ook && ow == w && oh == ht {
					h.overlayPixBuf = ovPix
					blendPremulRGBAOver(h.lastPix, ovPix, need)
				}
			}
			h.lastStride, h.lastW, h.lastH, h.lastScale = st, w, ht, scale
			if h.win != nil {
				if surf := h.win.Surface(); surf != nil {
					pixCopy := append([]byte(nil), h.lastPix...)
					h.postMain(func() {
						surf.PresentPixels(pixCopy, st, w, ht)
					})
				}
			}
		}
	}
	_ = h.renderer.Present()
	presentNS = int64(driver.MonotonicNow() - tPres0)
	return stats, renderNS, presentNS, bufAge, nil
}

func extTexDescChanged(a, b gpu.ExternalTextureDesc) bool {
	return a.Kind != b.Kind || a.Handle != b.Handle || a.AuxHandle != b.AuxHandle ||
		a.Width != b.Width || a.Height != b.Height || a.Format != b.Format ||
		a.SyncFence != b.SyncFence || a.SyncValue != b.SyncValue
}

func (h *Host) buildCompositeSceneLocked(sc *scene.GPUScene, lw, lh int, scale float32) {
	h.compositeScene = *sc
	h.compItems = append(h.compItems[:0], sc.Items...)
	h.compBounds = append(h.compBounds[:0], sc.Bounds...)
	h.compTransforms = append(h.compTransforms[:0], sc.Transforms...)
	h.compSpans = append(h.compSpans[:0], sc.Spans...)

	xfIdx := uint16(len(h.compTransforms))
	h.compTransforms = append(h.compTransforms, scene.TransformGPUFrom2D(scene.IdentityTransform(), scale, false))

	spanIdx := uint32(len(h.compSpans))
	firstItem := uint32(len(h.compItems))
	w, ht := float32(lw), float32(lh)
	h.compSpans = append(h.compSpans, scene.SpanDesc{
		FirstItem:      firstItem,
		ItemCount:      1,
		Bounds:         geom.RectF{X: 0, Y: 0, W: float64(lw), H: float64(lh)},
		LayerOpIdx:     -1,
		DepthBiasPassA: true,
	})
	xfFlags := scene.PackXFFlags(xfIdx, scene.FlagExternalTex)
	h.compItems = append(h.compItems, scene.Item{
		Geom:    [4]float32{0, 0, w, ht},
		Color0:  [4]float32{1, 1, 1, 1},
		Param:   [4]float32{0, 0, 1, 1},
		Kind:    scene.PackItemKind(scene.KindImage, scene.ParamID(h.overlayTex.ID), 0),
		ClipIdx: scene.ClipNone,
		XFFlags: xfFlags,
	})
	h.compBounds = append(h.compBounds, scene.CullBounds{
		LX0: 0, LY0: 0, LX1: w, LY1: ht,
		XFFlags:   xfFlags,
		SpanID:    spanIdx,
		PSOBucket: scene.BucketUnified,
	})

	h.compositeScene.Items = h.compItems
	h.compositeScene.Bounds = h.compBounds
	h.compositeScene.Transforms = h.compTransforms
	h.compositeScene.Spans = h.compSpans
	h.compositeScene.SceneFlags |= scene.SceneFlagHasImages
	h.compositeScene.FullPoolDirty = true
	h.compositeScene.DirtyRects = nil
	h.compositeScene.DirtyItemRanges = nil
	h.compositeScene.DirtyParamRanges = nil
	h.compositeScene.DirtyGlyphRanges = nil
}

func (h *Host) scheduleOverlayComposite() {
	if h == nil || !h.hasAppFrame.Load() || !h.overlayRenderQ.CompareAndSwap(false, true) {
		return
	}
	h.postMain(func() {
		h.overlayRenderQ.Store(false)
		h.mu.Lock()
		defer h.mu.Unlock()
		if !h.hasPkt || h.win == nil {
			return
		}
		sc := &h.curPkt.Scene
		cull := h.curPkt.Telemetry.CullMode
		if h.scrubActive {
			sc = &h.scrubScene
			cull = h.scrubPkt.Telemetry.CullMode
		}
		_, _, _, _, _ = h.renderSceneLocked(sc, cull)
	})
}

func (h *Host) sliceSceneForScrub(dst, src *scene.GPUScene, maxItems, maxSpans int) {
	if dst == nil || src == nil {
		return
	}
	*dst = *src
	if maxItems >= 0 && maxItems < len(src.Items) {
		dst.Items = src.Items[:maxItems]
		if maxItems < len(src.Bounds) {
			dst.Bounds = src.Bounds[:maxItems]
		}
		n := uint32(maxItems)
		clipped := make([]scene.SpanDesc, 0, len(src.Spans))
		for i, sp := range src.Spans {
			if maxSpans >= 0 && i >= maxSpans {
				break
			}
			if sp.FirstItem >= n {
				break
			}
			if sp.FirstItem+sp.ItemCount > n {
				sp.ItemCount = n - sp.FirstItem
			}
			clipped = append(clipped, sp)
		}
		dst.Spans = clipped
	} else if maxSpans >= 0 && maxSpans < len(src.Spans) {
		dst.Spans = src.Spans[:maxSpans]
		if maxSpans == 0 {
			dst.Items = src.Items[:0]
			dst.Bounds = src.Bounds[:0]
		} else {
			last := src.Spans[maxSpans-1]
			end := min(int(last.FirstItem+last.ItemCount), len(src.Items))
			dst.Items = src.Items[:end]
			if end < len(src.Bounds) {
				dst.Bounds = src.Bounds[:end]
			}
		}
	}
	dst.DirtyRects = nil
}

// SetScrubState freezes presentation on captured frame captureID sliced to maxItems/maxSpans (-1 for all).
func (h *Host) SetScrubState(captureID uint64, maxItems, maxSpans int) error {
	if h == nil || h.xray == nil {
		return errors.New("scrub: host unavailable")
	}
	var pkt proto.FramePacket
	actualID, ok := h.xray.packetByID(captureID, &pkt)
	if !ok {
		return fmt.Errorf("scrub: capture %d not found", captureID)
	}
	h.mu.Lock()
	h.scrubActive = true
	h.scrubCaptureID = actualID
	h.scrubMaxItem = maxItems
	h.scrubMaxSpan = maxSpans
	deepCopyFramePacket(&h.scrubPkt, &pkt)
	h.sliceSceneForScrub(&h.scrubScene, &h.scrubPkt.Scene, maxItems, maxSpans)
	if h.win != nil {
		_, _, _, _, _ = h.renderSceneLocked(&h.scrubScene, h.scrubPkt.Telemetry.CullMode)
	}
	h.mu.Unlock()
	if h.overlay != nil {
		h.overlay.SetScrubActive(true)
	}
	return nil
}

// ExitScrub restores normal live Process B frame presentation.
func (h *Host) ExitScrub() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.scrubActive = false
	h.scrubCaptureID = 0
	if h.hasPkt && h.win != nil {
		_, _, _, _, _ = h.renderSceneLocked(&h.curPkt.Scene, h.curPkt.Telemetry.CullMode)
	}
	h.mu.Unlock()
	if h.overlay != nil {
		h.overlay.SetScrubActive(false)
	}
}

func (h *Host) DiffBoxes() []DiffBox {
	if h == nil {
		return nil
	}
	h.diffMu.Lock()
	defer h.diffMu.Unlock()
	if len(h.diffBoxes) == 0 || (!h.diffShownUntil.IsZero() && h.nowFn().After(h.diffShownUntil)) {
		h.diffBoxes = nil
		return nil
	}
	return append([]DiffBox(nil), h.diffBoxes...)
}

func (h *Host) recordHostTimingLocked(seq uint64, queueNS, decodeNS, renderNS, presentNS int64, bufAge uint32, stats gpu.FrameStats) {
	if seq == 0 {
		return
	}
	ht := ctl.HostFrameTiming{
		FrameSeq:        seq,
		HostQueueWaitNS: queueNS,
		HostDecodeNS:    decodeNS,
		HostRenderAppNS: renderNS,
		HostPresentNS:   presentNS,
		HostDraws:       stats.Draws,
		HostInstances:   stats.Instances,
	}
	h.timingMu.Lock()
	h.timingRing[h.timingHead] = ht
	h.timingHead = (h.timingHead + 1) % hostTimingRingCap
	if h.timingCount < hostTimingRingCap {
		h.timingCount++
	}
	h.timingMu.Unlock()
}

func (h *Host) lookupHostTiming(seq uint64) (ctl.HostFrameTiming, bool) {
	if h == nil || seq == 0 {
		return ctl.HostFrameTiming{}, false
	}
	h.timingMu.RLock()
	defer h.timingMu.RUnlock()
	for i := 0; i < h.timingCount; i++ {
		idx := (h.timingHead - 1 - i + hostTimingRingCap) % hostTimingRingCap
		if h.timingRing[idx].FrameSeq == seq {
			return h.timingRing[idx], true
		}
	}
	return ctl.HostFrameTiming{}, false
}

func (h *Host) recentHostTimings(limit int) []ctl.HostFrameTiming {
	if h == nil {
		return nil
	}
	h.timingMu.RLock()
	defer h.timingMu.RUnlock()
	if h.timingCount == 0 {
		return nil
	}
	n := h.timingCount
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]ctl.HostFrameTiming, n)
	start := (h.timingHead - n + hostTimingRingCap) % hostTimingRingCap
	for i := 0; i < n; i++ {
		out[i] = h.timingRing[(start+i)%hostTimingRingCap]
	}
	return out
}

func (h *Host) runOnMainSafe(fn func()) bool {
	if h == nil || fn == nil {
		return false
	}
	if h.cfg.Backend == nil || h.cfg.Backend.IsMainThread() {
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
	case <-h.quitCh:
		return false
	case <-time.After(400 * time.Millisecond):
		return false
	}
}

func (h *Host) ensureRendererLocked(pxW, pxH int, scale float32) error {
	if h.renderer != nil {
		return nil
	}
	pref := strings.ToLower(strings.TrimSpace(h.cfg.GPUPref))
	if (pref == "" || pref == "auto" || pref == "metal") && h.win != nil {
		if surf := h.win.Surface(); surf != nil && surf.Native().MetalLayer != 0 {
			if mr, err := metal.NewHostRenderer(surf); err == nil {
				h.renderer = mr
				return nil
			}
		}
	}
	h.renderer = software.NewRenderer(pxW, pxH, scale)
	return nil
}

func (h *Host) recordProbeFrameLocked(stats gpu.FrameStats, decodeNS, renderNS, presentNS int64, bufAge uint32) {
	if h.rec == nil {
		return
	}
	tel := h.curPkt.Telemetry
	nowNS := int64(driver.MonotonicNow())
	h.lastFrameAtNS = nowNS

	total := time.Duration(decodeNS + renderNS + presentNS)
	ageHits := tel.BufferAgeHits
	if bufAge > 0 && ageHits == 0 {
		ageHits = h.bufferAgeCount
	}
	var phases [probe.PhaseCount]time.Duration
	phases[probe.PhaseGPUEncode] = time.Duration(renderNS)
	phases[probe.PhaseGPUPresent] = time.Duration(presentNS)

	h.rec.Record(probe.FrameRecord{
		Timestamp:         time.Duration(nowNS),
		Total:             total,
		Phases:            phases,
		Draws:             stats.Draws,
		Instances:         stats.Instances,
		UploadedBytes:     stats.UploadedBytes,
		DamageRects:       stats.DamageRects,
		ItemCount:         tel.ItemCount,
		ParamCount:        tel.ParamCount,
		TransformCount:    tel.TransformCount,
		ClipCount:         tel.ClipCount,
		GlyphRunCount:     tel.GlyphRunCount,
		ActiveChannels:    tel.ActiveChannels,
		ActiveHoverLeases: tel.ActiveHoverLeases,
		BufferAgeHits:     ageHits,
		CullMode:          uint8(h.rdgPlan.CullMode),
		MemorylessDepth:   tel.MemorylessDepth,
		ScratchRTBytes:    uint64(h.rdgPlan.ScratchBytesUsed),
		SnapshotBuildNS:   tel.SnapshotBuildNS,
	})
}

func (h *Host) ctlFallback(rawLine string) (ctl.Response, bool, error) {
	if h.cfg.UpstreamCtlAddr == "" {
		return ctl.Response{}, false, nil
	}
	cl, err := ctl.Dial(h.cfg.UpstreamCtlAddr)
	if err != nil {
		return ctl.Response{}, false, err
	}
	defer cl.Close()
	resp, err := cl.Command(rawLine)
	return resp, true, err
}

func (h *Host) handleWindowOp(op proto.WindowOp) {
	h.mu.Lock()
	w := h.win
	h.mu.Unlock()
	if w == nil {
		return
	}
	h.postMain(func() {
		if fn, ok := winZeroOps[op.Kind]; ok {
			fn(w)
			return
		}
		if fn, ok := winBoolOps[op.Kind]; ok {
			fn(w, op.Bool)
			return
		}
		switch op.Kind {
		case proto.WinOpSetTitle:
			w.SetTitle(op.Text)
		case proto.WinOpSetBounds:
			w.SetBounds(op.Rect)
		case proto.WinOpSetContentBound:
			w.SetContentBounds(op.Rect)
		case proto.WinOpSetMinSize:
			w.SetMinimumSize(op.Size)
		case proto.WinOpSetMaxSize:
			w.SetMaximumSize(op.Size)
		case proto.WinOpSetOpacity:
			w.SetOpacity(op.Float)
		case proto.WinOpSetBG:
			if op.Color != nil {
				w.SetBackgroundColor(*op.Color)
			}
		}
	})
}

var (
	winZeroOps = map[proto.WindowOpKind]func(driver.Window){
		proto.WinOpShow: driver.Window.Show, proto.WinOpShowInactive: driver.Window.ShowInactive,
		proto.WinOpHide: driver.Window.Hide, proto.WinOpFocus: driver.Window.Focus,
		proto.WinOpBlur: driver.Window.Blur, proto.WinOpClose: driver.Window.Close,
		proto.WinOpCenter: driver.Window.Center, proto.WinOpMinimize: driver.Window.Minimize,
		proto.WinOpMaximize: driver.Window.Maximize, proto.WinOpUnmaximize: driver.Window.Unmaximize,
		proto.WinOpRestore: driver.Window.Restore, proto.WinOpStartDrag: driver.Window.StartDrag,
		proto.WinOpTitleDouble: driver.Window.TitleBarDoubleClicked,
	}
	winBoolOps = map[proto.WindowOpKind]func(driver.Window, bool){
		proto.WinOpSetFullScreen: driver.Window.SetFullScreen, proto.WinOpSetResizable: driver.Window.SetResizable,
		proto.WinOpSetMovable: driver.Window.SetMovable, proto.WinOpSetAlwaysOnTop: driver.Window.SetAlwaysOnTop,
		proto.WinOpSetHasShadow: driver.Window.SetHasShadow, proto.WinOpSetIgnoreMouse: driver.Window.SetIgnoreMouseEvents,
	}
)

func (h *Host) handleSurfaceOp(op proto.SurfaceOp) {
	h.mu.Lock()
	w := h.win
	h.mu.Unlock()
	if w == nil {
		return
	}
	surf := w.Surface()
	if surf == nil {
		return
	}
	h.postMain(func() {
		switch op.Kind {
		case proto.SurfOpRequestFrame:
			surf.RequestFrame(op.Urgency)
		case proto.SurfOpFrameNow:
			surf.FrameNow()
		case proto.SurfOpSetFrameRate:
			surf.SetFrameRate(op.FPS)
		case proto.SurfOpSetResidency:
			surf.SetResidency(op.Residency)
		case proto.SurfOpSetBackground:
			surf.SetBackground(op.Color)
		case proto.SurfOpSetOpaque:
			surf.SetOpaque(op.Bool)
		case proto.SurfOpFirstFrame:
			surf.FirstFrame()
		case proto.SurfOpSetCursor:
			surf.SetCursor(op.Cursor)
		case proto.SurfOpSetDropFormats:
			surf.SetDropFormats(op.DropFormats)
		}
	})
}

func (h *Host) postMain(fn func()) {
	if fn == nil {
		return
	}
	if h.cfg.Backend == nil {
		fn()
		return
	}
	h.postMu.Lock()
	h.postQ = append(h.postQ, fn)
	h.postMu.Unlock()
	select {
	case <-h.backendReady:
		h.cfg.Backend.Signal()
	default:
	}
}

func (h *Host) forwardWindowEvent(kind proto.WindowEventKind) {
	h.mu.Lock()
	c := h.client
	w := h.win
	h.mu.Unlock()
	if c == nil {
		return
	}
	var m proto.WindowMetrics
	if w != nil {
		m = snapshotMetrics(w, nil)
	}
	_ = c.sendJSON(proto.MsgWindowEvent, proto.WindowEvent{
		WinID:   1,
		Kind:    kind,
		Metrics: m,
	})
}

func (h *Host) forwardSurfaceEvent(winID uint32, ev driver.SurfaceEvent) driver.EventOutcome {
	h.mu.Lock()
	c := h.client
	w := h.win
	h.mu.Unlock()
	if c == nil {
		return driver.OutcomeIgnored
	}
	if ev.Kind == driver.SurfaceResize && (ev.Width <= 0 || ev.Height <= 0) && w != nil {
		if surf := w.Surface(); surf != nil {
			sw, sh, ssc := surf.Size()
			if sw > 0 && sh > 0 {
				ev.Width, ev.Height = sw, sh
			}
			if ev.Scale <= 0 && ssc > 0 {
				ev.Scale = ssc
			}
		}
	}
	raw := proto.AppendSurfaceEvent(nil, proto.SurfaceEventMsg{
		WinID: winID,
		Event: ev,
	})
	_ = c.sendMsg(proto.MsgSurfaceEvent, raw)
	return driver.OutcomeHandled
}

// --- driver.AppHandler ---

func (h *Host) Ready() {}
func (h *Host) Dispatch() {
	for {
		h.postMu.Lock()
		if len(h.postQ) == 0 {
			h.postMu.Unlock()
			return
		}
		batch := append(([]func())(nil), h.postQ...)
		h.postQ = h.postQ[:0]
		h.postMu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}
func (h *Host) Post(fn func()) bool {
	if fn != nil {
		h.postMain(fn)
	}
	return true
}
func (h *Host) Terminating()                        {}
func (h *Host) Activated(bool)                      {}
func (h *Host) DidBecomeActive()                    {}
func (h *Host) DidResignActive()                    {}
func (h *Host) OpenURLs([]string)                   {}
func (h *Host) OpenFiles([]string)                  {}
func (h *Host) MenuItemClicked(int)                 {}
func (h *Host) ThemeChanged()                       {}
func (h *Host) DisplaysChanged()                    {}
func (h *Host) LocaleChanged()                      {}
func (h *Host) PowerEvent(string)                   {}
func (h *Host) NetworkChanged(driver.NetworkStatus) {}
func (h *Host) HotkeyPressed(int)                   {}
func (h *Host) HotkeyBound(int, string)             {}
func (h *Host) NotificationClicked(string)          {}
func (h *Host) MemoryWarning()                      {}

func (h *Host) QuitRequested() bool {
	if h.cfg.OnQuit != nil {
		h.cfg.OnQuit()
	}
	return true
}

// --- driver.WindowHandler ---

func (h *Host) ShouldClose() bool {
	h.forwardWindowEvent(proto.WinEvShouldClose)
	return true
}
func (h *Host) Closed() {
	if h.mount != nil {
		h.mount.OnParentClosed()
	}
	h.forwardWindowEvent(proto.WinEvClosed)
}
func (h *Host) Focused() { h.forwardWindowEvent(proto.WinEvFocused) }
func (h *Host) Blurred() { h.forwardWindowEvent(proto.WinEvBlurred) }
func (h *Host) Resized() {
	if h.mount != nil {
		h.mount.OnParentResized()
	}
	h.forwardWindowEvent(proto.WinEvResized)
}
func (h *Host) Moved() {
	if h.mount != nil {
		h.mount.OnParentMoved()
	}
	h.forwardWindowEvent(proto.WinEvMoved)
}
func (h *Host) Minimized()         { h.forwardWindowEvent(proto.WinEvMinimized) }
func (h *Host) Restored()          { h.forwardWindowEvent(proto.WinEvRestored) }
func (h *Host) Maximized()         { h.forwardWindowEvent(proto.WinEvMaximized) }
func (h *Host) Unmaximized()       { h.forwardWindowEvent(proto.WinEvUnmaximized) }
func (h *Host) EnteredFullScreen() { h.forwardWindowEvent(proto.WinEvEnteredFS) }
func (h *Host) LeftFullScreen()    { h.forwardWindowEvent(proto.WinEvLeftFS) }
func (h *Host) TitleBarChanged()   { h.forwardWindowEvent(proto.WinEvTitleBar) }

func (h *Host) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	return h.handleHostSurfaceEvent(ev)
}
