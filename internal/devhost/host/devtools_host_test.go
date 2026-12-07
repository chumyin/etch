package host

import (
	"encoding/json"
	"image"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock(t *testing.T) *testClock {
	t.Helper()
	return &testClock{now: time.Unix(1700000000, 0)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func setMockPrimaryDisplay(t *testing.T, w, h int) {
	t.Helper()
	prevDisplays := mock.Displays
	mock.Displays = []driver.Display{{
		ID:       1,
		Primary:  true,
		Bounds:   driver.Rect{X: 0, Y: 0, Width: w, Height: h},
		WorkArea: driver.Rect{X: 0, Y: 25, Width: w, Height: h - 25},
	}}
	t.Cleanup(func() { mock.Displays = prevDisplays })
}

func newTestHostWithWindow(t *testing.T, cfg Config, win proto.CreateWindow) (*Host, *mock.Backend, *mock.Window) {
	t.Helper()
	var mockB *mock.Backend
	if cfg.Backend == nil {
		mockB = mock.New()
		cfg.Backend = mockB
	} else if mb, ok := cfg.Backend.(*mock.Backend); ok {
		mockB = mb
	}
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:0"
	}
	if cfg.SHMDir == "" {
		cfg.SHMDir = t.TempDir()
	}
	if cfg.GPUPref == "" {
		cfg.GPUPref = "software"
	}

	h, err := New(cfg)
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- h.Run() }()
	t.Cleanup(func() {
		h.Quit()
		<-hostDone
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	h.onMainSync(func() {
		if err := h.createWindowOnMain(win, false); err != nil {
			t.Fatalf("createWindowOnMain: %v", err)
		}
	})
	var mw *mock.Window
	if mockB != nil {
		mw = mockB.Windows()[0]
	}
	return h, mockB, mw
}

func overlayFindNode(t *testing.T, h *Host, testID string) (ui.DevNodeInfo, bool) {
	t.Helper()
	for _, n := range h.overlay.view.Dev().TreeSnapshot() {
		if n.TestID == testID {
			return n, true
		}
	}
	return ui.DevNodeInfo{}, false
}

func overlayClick(t *testing.T, h *Host, mw *mock.Window, b geom.RectF) {
	t.Helper()
	cx := b.X + b.W*0.5
	cy := b.Y + b.H*0.5
	mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: cx, Y: cy, Timestamp: h.overlay.nowDur()})
	mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
	mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, X: cx, Y: cy, Button: 0, Clicks: 1, Timestamp: h.overlay.nowDur()})
}

func attachMockClientPipe(t *testing.T, h *Host) (*clientSession, net.Conn) {
	t.Helper()
	cConn, sConn := net.Pipe()
	t.Cleanup(func() { _ = cConn.Close() })
	sess := &clientSession{
		h:        h,
		conn:     sConn,
		writer:   proto.NewFrameWriter(sConn),
		syncWait: make(map[uint64]chan proto.SyncReply),
	}
	h.sessMu.Lock()
	h.nextSessID++
	sess.id = h.nextSessID
	h.activeSess = sess
	h.sessMu.Unlock()
	t.Cleanup(sess.close)
	return sess, cConn
}

type testSurfaceEventLog struct {
	mu     sync.Mutex
	events []proto.SurfaceEventMsg
}

func (l *testSurfaceEventLog) snapshot(clear bool) []proto.SurfaceEventMsg {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := append([]proto.SurfaceEventMsg(nil), l.events...)
	if clear {
		l.events = l.events[:0]
	}
	return out
}

func attachMockClientEventLog(t *testing.T, h *Host) (*clientSession, *testSurfaceEventLog) {
	t.Helper()
	sess, cConn := attachMockClientPipe(t, h)
	log := &testSurfaceEventLog{}
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgSurfaceEvent {
				if msg, err := proto.DecodeSurfaceEvent(raw); err == nil {
					log.mu.Lock()
					log.events = append(log.events, msg)
					log.mu.Unlock()
				}
			}
		}
	}()
	return sess, log
}

type testStubDevClient struct {
	onCmd func(string)
}

func (c *testStubDevClient) Command(line string) (ctl.Response, error) {
	if c.onCmd != nil {
		c.onCmd(line)
	}
	return ctl.Response{OK: true}, nil
}

func (c *testStubDevClient) DoJSON(line string, _ any) error {
	_, err := c.Command(line)
	return err
}

func (c *testStubDevClient) Capabilities() (ctl.Capabilities, error) {
	return ctl.Capabilities{LiveHost: true}, nil
}

type renderCountRenderer struct {
	renders  atomic.Int32
	presents atomic.Int32
	bufAge   int
}

func (r *renderCountRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendSoftware, MaxInFlight: 1}
}
func (r *renderCountRenderer) BufferAge() int                    { return r.bufAge }
func (r *renderCountRenderer) Resize(_, _ int, _ float32) error  { return nil }
func (r *renderCountRenderer) SetResidency(driver.ResidencyTier) {}
func (r *renderCountRenderer) Destroy()                          {}
func (r *renderCountRenderer) Render(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	r.renders.Add(1)
	return gpu.FrameStats{}, nil
}
func (r *renderCountRenderer) Present() error {
	r.presents.Add(1)
	return nil
}

type blockingPresentRenderer struct {
	entered     chan struct{}
	enteredOnce sync.Once
	gate        chan struct{}
}

func (r *blockingPresentRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendSoftware, MaxInFlight: 1}
}
func (r *blockingPresentRenderer) BufferAge() int                    { return 1 }
func (r *blockingPresentRenderer) Resize(_, _ int, _ float32) error  { return nil }
func (r *blockingPresentRenderer) SetResidency(driver.ResidencyTier) {}
func (r *blockingPresentRenderer) Destroy()                          {}
func (r *blockingPresentRenderer) Render(_ *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{}, nil
}
func (r *blockingPresentRenderer) Present() error {
	r.enteredOnce.Do(func() { close(r.entered) })
	<-r.gate
	return nil
}

func makeLayerGPU(tx, ty float32) scene.LayerGPU {
	return scene.LayerGPU{
		Transform: scene.Transform2D{1, 0, 0, 1, tx, ty},
		Opacity:   1,
		Flags:     uint16(scene.LayerGPUFlagVisible),
	}
}

type damageRecordRenderer struct {
	inner       gpu.Renderer
	mu          sync.Mutex
	damageUnion []image.Rectangle
	residency   driver.ResidencyTier
}

func (r *damageRecordRenderer) Caps() gpu.Caps { return r.inner.Caps() }
func (r *damageRecordRenderer) BufferAge() int { return r.inner.BufferAge() }
func (r *damageRecordRenderer) Present() error { return r.inner.Present() }
func (r *damageRecordRenderer) Resize(w, h int, s float32) error {
	return r.inner.Resize(w, h, s)
}
func (r *damageRecordRenderer) SetResidency(t gpu.ResidencyTier) {
	r.mu.Lock()
	r.residency = t
	r.mu.Unlock()
	r.inner.SetResidency(t)
}
func (r *damageRecordRenderer) Destroy() { r.inner.Destroy() }
func (r *damageRecordRenderer) Render(plan *scene.FramePlan, res gpu.Resources) (gpu.FrameStats, error) {
	r.mu.Lock()
	r.damageUnion = append(r.damageUnion, plan.DamageUnion)
	r.mu.Unlock()
	return r.inner.Render(plan, res)
}

func TestPickerHoverIsZeroUpstreamIPC(t *testing.T) {
	t.Parallel()
	clk := newTestClock(t)

	nodes := []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", TestID: "root", Bounds: geom.RectF{X: 0, Y: 0, W: 450, H: 400}, Visible: true},
		{ID: 2, Parent: 1, Kind: "Row", TestID: "panel", Bounds: geom.RectF{X: 30, Y: 30, W: 320, H: 220}, Visible: true},
		{ID: 3, Parent: 2, Kind: "Box", TestID: "deep-btn", Bounds: geom.RectF{X: 60, Y: 60, W: 120, H: 80}, Visible: true},
		{ID: 4, Parent: 2, Kind: "Scope", TestID: "btn-scope", Bounds: geom.RectF{X: 60, Y: 60, W: 120, H: 80}, Visible: true},
		{ID: 5, Kind: "Scope", TestID: "outer-scope", Bounds: geom.RectF{X: 500, Y: 420, W: 120, H: 80}, Visible: true},
	}

	var cmdMu sync.Mutex
	var cmds []string
	recordCmd := func(name string) {
		cmdMu.Lock()
		cmds = append(cmds, name)
		cmdMu.Unlock()
	}
	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			recordCmd("tree")
			return nodes, nil
		},
		"pick": func(args []string, _ string) (any, error) {
			recordCmd("pick " + strings.Join(args, " "))
			return nodes, nil
		},
		"highlight": func(args []string, _ string) (any, error) {
			recordCmd("highlight " + strings.Join(args, " "))
			return map[string]any{"ok": true}, nil
		},
	})
	defer upSrv.Close()

	h, _, mw := newTestHostWithWindow(t, Config{
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		AppName:         "ZeroIPCPicker",
		AlwaysShowPill:  true,
		NowFn:           clk.Now,
	}, proto.CreateWindow{Title: "Picker", Width: 800, Height: 600})
	h.onMainSync(func() {
		h.renderCompositeOnMain()
	})

	st := h.Store()
	if err := st.RefreshTreeSync(); err != nil {
		t.Fatalf("RefreshTreeSync: %v", err)
	}
	cmdMu.Lock()
	cmds = nil
	cmdMu.Unlock()

	h.onMainSync(func() {
		st.SetPickerActive(true)
		h.renderCompositeOnMain()
	})

	// Dispatch 50 PointerMove events over nested nodes and verify deepest concrete match
	// (concrete Box #3 beats Scope #4 and Row #2; Scope #5 matches only when no concrete node hits).
	for i := 0; i < 50; i++ {
		h.onMainSync(func() {
			clk.Advance(40 * time.Millisecond)
			switch i % 3 {
			case 0:
				x := 80.0 + float64(i%10)*2
				y := 90.0 + float64(i%5)*2
				mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: x, Y: y})
				if got := st.HoveredNodeID.Peek(); got != 3 {
					t.Fatalf("step %d (%v,%v): expected deepest concrete node 3 (not Scope 4), got %d", i, x, y, got)
				}
			case 1:
				x := 260.0 + float64(i%10)*2
				y := 180.0 + float64(i%5)*2
				mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: x, Y: y})
				if got := st.HoveredNodeID.Peek(); got != 2 {
					t.Fatalf("step %d (%v,%v): expected Row node 2, got %d", i, x, y, got)
				}
			default:
				x := 520.0 + float64(i%10)*2
				y := 450.0 + float64(i%5)*2
				mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerMove, X: x, Y: y})
				if got := st.HoveredNodeID.Peek(); got != 5 {
					t.Fatalf("step %d (%v,%v): expected fallback Scope node 5, got %d", i, x, y, got)
				}
			}
		})
	}

	// Give any async worker a chance to flush so we prove zero upstream pick/highlight happened.
	time.Sleep(30 * time.Millisecond)
	cmdMu.Lock()
	gotCmds := append([]string(nil), cmds...)
	cmdMu.Unlock()
	for _, c := range gotCmds {
		if strings.HasPrefix(c, "pick") || strings.HasPrefix(c, "highlight") {
			t.Fatalf("expected 0 upstream pick/highlight calls during 50 PointerMoves, got %q (all=%v)", c, gotCmds)
		}
	}
}

func TestDevToolsRefreshDoesNotBlockMainThread(t *testing.T) {
	t.Parallel()
	var (
		cmdMu      sync.Mutex
		cmds       []string
		treeCalls  atomic.Int32
		auditCalls atomic.Int32
	)
	nodes := []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", TestID: "root", Bounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600}, Visible: true},
		{ID: 2, Parent: 1, Kind: "Box", TestID: "card", Bounds: geom.RectF{X: 20, Y: 20, W: 200, H: 100}, Visible: true},
	}

	slowHandler := func(name string, payload any) ctl.RawCommandHandler {
		return func(_ []string, _ string) (any, error) {
			time.Sleep(50 * time.Millisecond)
			cmdMu.Lock()
			cmds = append(cmds, name)
			cmdMu.Unlock()
			return payload, nil
		}
	}

	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			time.Sleep(50 * time.Millisecond)
			treeCalls.Add(1)
			cmdMu.Lock()
			cmds = append(cmds, "tree")
			cmdMu.Unlock()
			return nodes, nil
		},
		ctl.CmdAudit: func(args []string, _ string) (any, error) {
			sub := "layout"
			if len(args) > 0 {
				sub = args[0]
			}
			time.Sleep(50 * time.Millisecond)
			if sub == "idle" {
				cmdMu.Lock()
				cmds = append(cmds, ctl.CmdAudit+" idle")
				cmdMu.Unlock()
				return ctl.AuditIdleResult{Idle: true}, nil
			}
			auditCalls.Add(1)
			cmdMu.Lock()
			cmds = append(cmds, ctl.CmdAudit+" layout")
			cmdMu.Unlock()
			return ctl.AuditLayoutResult{NodeCount: len(nodes)}, nil
		},
		ctl.CmdNode:   slowHandler(ctl.CmdNode, ctl.NodeOverrideResult{}),
		"env":       slowHandler("env", devtools.EnvState{Dark: true, Scale: 1}),
		"motion":    slowHandler("motion", map[string]any{"time_scale": 1.0}),
		ctl.CmdProbe: slowHandler(ctl.CmdProbe, map[string]string{"overlay": "off"}),
		"token":     slowHandler("token", devtools.TokenState{}),
		"frames":    slowHandler("frames", []probe.FrameRecord{}),
	})
	defer upSrv.Close()

	h, _, _ := newTestHostWithWindow(t, Config{
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		AppName:         "NonBlockingTest",
		AlwaysShowPill:  true,
	}, proto.CreateWindow{Title: "Async", Width: 800, Height: 600})
	h.onMainSync(func() {
		h.renderCompositeOnMain()
	})

	st := h.Store()
	var openElapsed time.Duration
	var openErr error
	h.onMainSync(func() {
		start := time.Now()
		openErr = h.OpenDevTools()
		openElapsed = time.Since(start)
	})
	if openErr != nil {
		t.Fatalf("OpenDevTools: %v", openErr)
	}
	if openElapsed >= 5*time.Millisecond {
		t.Fatalf("OpenDevTools blocked main thread for %v (want <5ms)", openElapsed)
	}

	// Verify Store mutation methods also return immediately without blocking main thread.
	h.onMainSync(func() {
		start := time.Now()
		st.SelectNode(2)
		_ = st.SetEnv("dark=false")
		if d := time.Since(start); d >= 5*time.Millisecond {
			t.Fatalf("SelectNode/SetEnv blocked main thread for %v (want <5ms)", d)
		}
	})

	// Coalesce burst of rapid RefreshMaskTree requests while worker is busy.
	h.mount.scheduleRefresh(devtools.RefreshMaskTree)
	h.mount.scheduleRefresh(devtools.RefreshMaskTree)
	h.mount.scheduleRefresh(devtools.RefreshMaskTree)

	// Wait for async data (both tree and audit-layout) to arrive via coalesced worker + postMain.
	waitDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDeadline) {
		if st.NodeCount() == len(nodes) && st.SnapshotAuditLayout().NodeCount == len(nodes) && !st.LastSyncTime().IsZero() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.NodeCount() != len(nodes) {
		t.Fatalf("expected async Store.Nodes=%d, got %d", len(nodes), st.NodeCount())
	}
	if st.SnapshotAuditLayout().NodeCount != len(nodes) {
		t.Fatalf("expected async AuditLayout.NodeCount=%d, got %d", len(nodes), st.SnapshotAuditLayout().NodeCount)
	}

	// Opening TabElements must only have fetched tree + audit-layout (not frames/env/motion/overlay/audit-idle).
	if auditCalls.Load() == 0 || treeCalls.Load() == 0 {
		t.Fatalf("expected tree (%d) and audit-layout (%d) calls", treeCalls.Load(), auditCalls.Load())
	}
	if treeCalls.Load() > 3 {
		t.Fatalf("expected coalesced worker to keep tree calls small (<=3), got %d", treeCalls.Load())
	}
}

func TestStoreRefreshForTabSelectivityAndAsyncDispatch(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var cmds []string
	rec := func(line string) {
		mu.Lock()
		cmds = append(cmds, line)
		mu.Unlock()
	}
	cli := &testStubDevClient{onCmd: rec}
	st := devtools.NewStore(cli)

	// 1. TabElements (no overrides): fetches ONLY tree + audit-layout.
	if err := st.RefreshForTab(devtools.TabElements); err != nil {
		t.Fatalf("RefreshForTab(TabElements): %v", err)
	}
	mu.Lock()
	gotElem := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	if len(gotElem) != 2 || gotElem[0] != "tree" || gotElem[1] != ctl.CmdAudit+" layout" {
		t.Fatalf("TabElements fetched %v, want [tree, audit layout]", gotElem)
	}

	// 2. TabPerf: fetches ONLY frames + jank bundle + xray list.
	if err := st.RefreshForTab(devtools.TabPerf); err != nil {
		t.Fatalf("RefreshForTab(TabPerf): %v", err)
	}
	mu.Lock()
	gotPerf := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	if len(gotPerf) != 3 || gotPerf[0] != "frames 0" || gotPerf[1] != ctl.CmdJank+" bundle 16" || gotPerf[2] != ctl.CmdXray+" list" {
		t.Fatalf("TabPerf fetched %v, want [frames 0, jank bundle 16, xray list]", gotPerf)
	}

	// 3. TabVault: fetches ONLY vault + tokens.
	if err := st.RefreshForTab(devtools.TabVault); err != nil {
		t.Fatalf("RefreshForTab(TabVault): %v", err)
	}
	mu.Lock()
	gotVault := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	if len(gotVault) != 2 || gotVault[0] != ctl.CmdVault+" list" || gotVault[1] != "token list" {
		t.Fatalf("TabVault fetched %v, want [vault list, token list]", gotVault)
	}

	// 4. TabControls: fetches env + motion + probe overlay + input log + token + audit layout + audit idle + vault.
	if err := st.RefreshForTab(devtools.TabControls); err != nil {
		t.Fatalf("RefreshForTab(TabControls): %v", err)
	}
	mu.Lock()
	gotCtrl := append([]string(nil), cmds...)
	cmds = nil
	mu.Unlock()
	for _, forbidden := range []string{"tree", "frames 0", ctl.CmdXray} {
		for _, c := range gotCtrl {
			if strings.HasPrefix(c, forbidden) {
				t.Fatalf("TabControls unexpectedly fetched %q (all=%v)", c, gotCtrl)
			}
		}
	}
}

func TestSurfaceFrameSinglePresentAndStationaryPillNeedsRender(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	h, _, mw := newTestHostWithWindow(t, Config{
		AppName:        "SinglePresentTest",
		AlwaysShowPill: true,
		NowFn:          func() time.Time { return now },
	}, proto.CreateWindow{Title: "SinglePresent", Width: 640, Height: 480})

	spyR := &renderCountRenderer{bufAge: 1}
	h.onMainSync(func() {
		h.renderer.Destroy()
		h.renderer = spyR
		h.appPlan = scene.FramePlan{Viewport: image.Rect(0, 0, 640, 480), Scale: 1}
		h.hasAppFrame.Store(true)
		h.renderCompositeOnMain()
	})

	if spyR.presents.Load() != 1 {
		t.Fatalf("expected 1 initial present, got %d", spyR.presents.Load())
	}
	if h.overlay.NeedsRender(now) {
		t.Fatal("expected stationary persistent idle pill NeedsRender=false")
	}

	// Stationary pill + !needClient -> SurfaceFrame skips redundant render/present.
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	if spyR.presents.Load() != 1 {
		t.Fatalf("expected stationary SurfaceFrame to skip present (still 1), got %d", spyR.presents.Load())
	}

	// Attach client session and arm clientRequestedFrame -> SurfaceFrame forwards to client WITHOUT double-rendering stale appPlan!
	_, cConn := attachMockClientPipe(t, h)

	gotFrame := make(chan driver.SurfaceEvent, 8)
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgSurfaceEvent {
				if msg, err := proto.DecodeSurfaceEvent(raw); err == nil && msg.Event.Kind == driver.SurfaceFrame {
					gotFrame <- msg.Event
				}
			}
		}
	}()

	h.onMainSync(func() {
		h.clientRequestedFrame.Store(true)
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	select {
	case <-gotFrame:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for forwarded SurfaceFrame")
	}
	if spyR.presents.Load() != 1 || spyR.renders.Load() != 1 {
		t.Fatalf("expected 0 extra renders/presents on SurfaceFrame with needClient=true, got renders=%d presents=%d",
			spyR.renders.Load(), spyR.presents.Load())
	}

	// Occlusion guard: when occluded after firstSent, renderCompositeOnMain skips Present and arms needPresentOnShow;
	// SurfaceShown clears needPresentOnShow and presents once.
	h.onMainSync(func() {
		mw.Surface().(*mock.Surface).SetOccluded(true)
		h.renderCompositeOnMain()
	})
	if !h.needPresentOnShow || spyR.presents.Load() != 1 {
		t.Fatalf("expected needPresentOnShow=true and presents=1 while occluded, got needPresent=%v presents=%d",
			h.needPresentOnShow, spyR.presents.Load())
	}
	h.onMainSync(func() {
		mw.Surface().(*mock.Surface).SetOccluded(false)
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	})
	if h.needPresentOnShow || spyR.presents.Load() != 2 {
		t.Fatalf("expected SurfaceShown to clear needPresentOnShow and present once (2), got needPresent=%v presents=%d",
			h.needPresentOnShow, spyR.presents.Load())
	}

	// Background store Rev bump (e.g. 100ms perf streaming while DevTools isn't in-window)
	// must NOT invalidate stationary app pill NeedsRender or force an extra Present.
	st := h.Store()
	h.onMainSync(func() {
		h.syncOverlayFromMount()
		h.renderCompositeOnMain()
	})
	beforePerfPresents := spyR.presents.Load()
	prevRev := st.Rev.Peek()
	h.mount.postRefreshDone(nil, true)
	revDeadline := time.Now().Add(time.Second)
	for time.Now().Before(revDeadline) && st.Rev.Peek() == prevRev {
		time.Sleep(5 * time.Millisecond)
	}
	if st.Rev.Peek() == prevRev {
		t.Fatal("expected postRefreshDone to bump store rev")
	}
	if h.overlay.NeedsRender(now) {
		t.Fatal("expected stationary pill NeedsRender=false after background store Rev bump")
	}
	if spyR.presents.Load() != beforePerfPresents {
		t.Fatalf("expected postRefreshDone not to trigger synchronous app Present (got %d, want %d)",
			spyR.presents.Load(), beforePerfPresents)
	}
}

func TestEarlyFrameAckBeforePresentAndRefreshRate(t *testing.T) {
	t.Parallel()
	h, mockB, _ := newTestHostWithWindow(t, Config{
		AppName: "EarlyAckTest",
	}, proto.CreateWindow{Title: "EarlyAck", Width: 200, Height: 120})

	ackBeforePresent := make(chan bool, 1)
	presentGate := make(chan struct{})
	presentEntered := make(chan struct{})
	r := &blockingPresentRenderer{
		entered: presentEntered,
		gate:    presentGate,
	}

	h.onMainSync(func() {
		mockSurf := mockB.Windows()[0].Surface().(*mock.Surface)
		mockSurf.SetRefreshRate(120)
		if hz := h.detectRefreshRate(); hz != 120 {
			t.Fatalf("detectRefreshRate = %v, want 120", hz)
		}
		if m := h.captureMetricsOnMain(); m.RefreshRate != 120 {
			t.Fatalf("captureMetricsOnMain.RefreshRate = %v, want 120", m.RefreshRate)
		}
		h.renderer.Destroy()
		h.renderer = r
		h.lastPresentNS.Store(123456)
	})

	cConn, err := proto.Dial(h.Addr())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cConn.Close()
	fw := proto.NewFrameWriter(cConn)
	fr := proto.NewFrameReader(cConn)
	helloPayload, _ := json.Marshal(proto.Hello{Version: proto.ProtocolVersion, PID: 1, AppName: "t"})
	if err := fw.WriteFrame(proto.MsgHello, helloPayload); err != nil {
		t.Fatalf("WriteFrame Hello: %v", err)
	}
	kind, raw, err := fr.ReadFrame()
	if err != nil || kind != proto.MsgHelloAck {
		t.Fatalf("ReadFrame HelloAck: kind=%v err=%v", kind, err)
	}
	ack, err := proto.DecodeJSON[proto.HelloAck](raw)
	if err != nil {
		t.Fatalf("Decode HelloAck: %v", err)
	}
	if ack.HostMonoNS <= 0 {
		t.Fatalf("expected positive HostMonoNS in HelloAck, got %d", ack.HostMonoNS)
	}
	if ack.RefreshRate != 120 {
		t.Fatalf("expected HelloAck.RefreshRate=120 from surface, got %v", ack.RefreshRate)
	}

	// Build an inline frame payload and send MsgFrameReady while Present() blocks on presentGate.
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	plan := sc.Compile(image.Rect(0, 0, 200, 120), 1, 0)
	var sw gpu.StreamWriter
	frameBytes, encErr := sw.EncodeFrame(nil, plan, gpu.Resources{}, true)
	if encErr != nil {
		t.Fatalf("EncodeFrame: %v", encErr)
	}
	readyBytes := proto.EncodeFrameReady(proto.FrameReady{
		WinID:    1,
		FrameSeq: 1,
		Slot:     -1,
		ByteLen:  uint32(len(frameBytes)),
		Width:    200,
		Height:   120,
		Scale:    1,
		Full:     true,
		Payload:  frameBytes,
	})
	go func() {
		kind, ackRaw, err := fr.ReadFrame()
		if err != nil || kind != proto.MsgFrameAck {
			ackBeforePresent <- false
			return
		}
		fAck, err := proto.DecodeFrameAck(ackRaw)
		ackBeforePresent <- (err == nil && fAck.FrameSeq == 1 && fAck.PresentNS == 123456)
	}()

	if err := fw.WriteFrame(proto.MsgFrameReady, readyBytes); err != nil {
		t.Fatalf("WriteFrame FrameReady: %v", err)
	}
	<-presentEntered
	select {
	case ok := <-ackBeforePresent:
		if !ok {
			t.Fatal("FrameAck had unexpected payload")
		}
	case <-time.After(time.Second):
		close(presentGate)
		t.Fatal("FrameAck did not arrive BEFORE blocking Present() completed")
	}
	close(presentGate)
}

func TestOverlayTripleBufferDamageRepairHistory(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	h, _, _ := newTestHostWithWindow(t, Config{
		AppName:        "TripleBufferRepair",
		AlwaysShowPill: false,
		NowFn:          func() time.Time { return now },
	}, proto.CreateWindow{Title: "Repair", Width: 640, Height: 480})

	var rec *damageRecordRenderer
	h.onMainSync(func() {
		rec = &damageRecordRenderer{inner: h.renderer}
		h.renderer = rec

		vp := image.Rect(0, 0, 640, 480)
		h.appPlan = scene.FramePlan{
			Viewport: vp,
			Scale:    1,
			Primitives: []scene.Primitive{
				scene.InlineRectPrimitive(0, 0, 0, 640, 480, [4]float32{}, 0, premulRGBA(255, 255, 255, 255)),
			},
			Layers:         []scene.LayerGPU{{Transform: scene.IdentityTransform(), ClipBounds: [4]float32{0, 0, 640, 480}, Opacity: 1, Flags: scene.LayerGPUFlagVisible}},
			LayerPaintRank: []uint16{0},
			Params:         []scene.ParamEntry{{}},
			Batches:        []scene.DrawBatch{{Range: scene.SlabRange{Start: 0, Count: 1}, Shader: scene.ShaderSDF}},
			BatchBounds:    []geom.RectF{{X: 0, Y: 0, W: 640, H: 480}},
			SlabDirty:      []scene.SlabRange{{Start: 0, Count: 1}},
			LayerDirty:     []scene.ParamRange{{Start: 0, Count: 1}},
			LayersDirty:    true,
		}
		h.hasAppFrame.Store(true)
	})

	st := h.Store()
	nRoot := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true}
	nA := ui.DevNodeInfo{ID: 2, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 20, W: 100, H: 40}, Visible: true}
	nB := ui.DevNodeInfo{ID: 3, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 200, W: 100, H: 40}, Visible: true}
	nC := ui.DevNodeInfo{ID: 4, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 20, Y: 380, W: 100, H: 40}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{nRoot, nA, nB, nC}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: nRoot, 2: nA, 3: nB, 4: nC}

	h.onMainSync(func() {
		st.SetPickerActive(true)
		st.HoverNode(2) // Frame 1: overlay at nA
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		st.HoverNode(3) // Frame 2: move to nB (repairs nA)
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		st.HoverNode(4) // Frame 3: move to nC (must repair BOTH nA and nB!)
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		st.SetPickerActive(false)
		st.HoverNode(0) // Frame 4: hide overlay (must repair all 3: nA, nB, nC)
		h.syncOverlayFromMount()
		h.appPlanFresh = false
		h.appPlan.DamageUnion = image.Rectangle{}
		h.renderCompositeOnMain()

		// Frames 5-7: idle frames drain prevOverlayRects to empty.
		for i := 0; i < 3; i++ {
			h.appPlanFresh = false
			h.appPlan.DamageUnion = image.Rectangle{}
			h.renderCompositeOnMain()
		}
	})

	rec.mu.Lock()
	unions := append([]image.Rectangle(nil), rec.damageUnion...)
	rec.mu.Unlock()
	if len(unions) < 7 {
		t.Fatalf("expected 7 rendered frames, got %d", len(unions))
	}
	// Frame 4 (index 3) turned overlay off -> union must cover nA (y<=20) AND nC (y>=420).
	f4 := unions[3]
	if !(f4.Min.Y <= 20 && f4.Max.Y >= 420) {
		t.Fatalf("Frame 4 repair union = %v, want span covering nA..nC (MinY<=20 && MaxY>=420)", f4)
	}
	// Frame 7 (index 6) after 3 idle frames must have drained to empty repair damage.
	if f7 := unions[6]; !f7.Empty() {
		t.Fatalf("expected Frame 7 repair union to drain to empty after 3 frames, got %v", f7)
	}
}

func TestFocusAndSurfaceShownRecoverStrandedClientFrameAndPickerWake(t *testing.T) {
	t.Parallel()
	h, _, mw := newTestHostWithWindow(t, Config{
		AppName:        "RecoveryWake",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Wake", Width: 640, Height: 480})
	h.onMainSync(func() {
		h.hasAppFrame.Store(true)
	})

	sess, evLog := attachMockClientEventLog(t, h)

	// 1. Stranded clientRequestedFrame + Occluded=false must clamp ResidencyTier1B -> Active,
	// and SurfaceShown must synthesize a recovery SurfaceFrame to Process B even when hasAppFrame=true.
	h.onMainSync(func() {
		h.clientRequestedFrame.Store(true)
		h.applySurfaceOpOnMain(sess, proto.SurfaceOp{Kind: proto.SurfOpSetResidency, Residency: driver.ResidencyTier1B})
	})
	ms := h.surf.(*mock.Surface)
	if ms.Residency() != driver.ResidencyActive {
		t.Fatalf("SurfOpSetResidency clamped = %v, want ResidencyActive while unoccluded + frame requested", ms.Residency())
	}

	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceShown})
	})
	deadlineShown := time.Now().Add(time.Second)
	gotRecoveryFrame := false
	for time.Now().Before(deadlineShown) && !gotRecoveryFrame {
		for _, m := range evLog.snapshot(false) {
			if m.Event.Kind == driver.SurfaceFrame {
				gotRecoveryFrame = true
				break
			}
		}
		if !gotRecoveryFrame {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !gotRecoveryFrame {
		t.Fatal("expected SurfaceShown to synthesize recovery SurfaceFrame when clientRequestedFrame was stranded")
	}

	// 2. Exiting Picker on PointerDown must swallow matching PointerUp (no leak to Process B).
	evLog.snapshot(true)

	st := h.Store()
	nRoot := ui.DevNodeInfo{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true}
	nBtn := ui.DevNodeInfo{ID: 2, Parent: 1, Kind: "Box", Bounds: geom.RectF{X: 50, Y: 50, W: 120, H: 40}, Visible: true}
	st.Nodes = []ui.DevNodeInfo{nRoot, nBtn}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: nRoot, 2: nBtn}

	h.onMainSync(func() {
		st.SetPickerActive(true)
		h.renderCompositeOnMain()
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerDown, Button: 0, X: 80, Y: 70})
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.PointerUp, Button: 0, X: 80, Y: 70})
	})

	if st.PickerActive.Peek() {
		t.Fatal("expected Picker to exit on PointerDown")
	}
	for _, m := range evLog.snapshot(false) {
		if m.Event.Kind == driver.PointerDown || m.Event.Kind == driver.PointerUp {
			t.Fatalf("expected no leaked PointerDown/PointerUp to Process B when exiting Picker, got %+v", m.Event.Kind)
		}
	}
}

type waiterSpyRenderer struct {
	mu              sync.Mutex
	ready           bool
	wakeFn          func()
	renders         atomic.Int32
	presents        atomic.Int32
	residency       []driver.ResidencyTier
	lastSlabRealloc bool
	lastFullDamage  bool
	lastLayersDirty bool
	lastIndirectDir bool
}

func (r *waiterSpyRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendSoftware, MaxInFlight: 1}
}
func (r *waiterSpyRenderer) BufferAge() int                   { return 1 }
func (r *waiterSpyRenderer) Resize(_, _ int, _ float32) error { return nil }
func (r *waiterSpyRenderer) Destroy()                         {}
func (r *waiterSpyRenderer) SetResidency(tier driver.ResidencyTier) {
	r.mu.Lock()
	r.residency = append(r.residency, tier)
	r.mu.Unlock()
}
func (r *waiterSpyRenderer) Ready(wake func()) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ready {
		r.wakeFn = nil
		return true
	}
	r.wakeFn = wake
	return false
}
func (r *waiterSpyRenderer) Render(plan *scene.FramePlan, _ gpu.Resources) (gpu.FrameStats, error) {
	r.mu.Lock()
	if plan != nil {
		r.lastSlabRealloc = plan.SlabReallocated
		r.lastFullDamage = plan.FullDamage
		r.lastLayersDirty = plan.LayersDirty
		r.lastIndirectDir = plan.IndirectDirty
	}
	r.mu.Unlock()
	r.renders.Add(1)
	return gpu.FrameStats{}, nil
}
func (r *waiterSpyRenderer) Present() error {
	r.presents.Add(1)
	return nil
}

func TestHostDrawableReadinessResidencyAndBadFrameAck(t *testing.T) {
	t.Parallel()
	h, _, mw := newTestHostWithWindow(t, Config{
		AppName:        "DrawableReadiness",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Wait", Width: 640, Height: 480})

	spy := &waiterSpyRenderer{ready: false}
	h.onMainSync(func() {
		if h.renderer != nil {
			h.renderer.Destroy()
		}
		h.renderer = spy
		h.firstSent = true
		h.hasAppFrame.Store(true)
		h.renderCompositeOnMain()
	})

	if !h.needPresentOnShow || spy.renders.Load() != 0 || spy.presents.Load() != 0 {
		t.Fatalf("expected non-ready FrameWaiter to defer without blocking Render/Present: needPresent=%v renders=%d presents=%d",
			h.needPresentOnShow, spy.renders.Load(), spy.presents.Load())
	}
	spy.mu.Lock()
	spy.ready = true
	wake := spy.wakeFn
	spy.mu.Unlock()
	if wake == nil {
		t.Fatal("expected wake callback registered with FrameWaiter.Ready")
	}
	wake()
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	if h.needPresentOnShow || spy.renders.Load() != 1 || spy.presents.Load() != 1 {
		t.Fatalf("expected wake + SurfaceFrame to present deferred frame once: needPresent=%v renders=%d presents=%d",
			h.needPresentOnShow, spy.renders.Load(), spy.presents.Load())
	}

	sess, cConn := attachMockClientPipe(t, h)
	ackCh := make(chan proto.FrameAck, 1)
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgFrameAck {
				if ack, err := proto.DecodeFrameAck(raw); err == nil {
					ackCh <- ack
					return
				}
			}
		}
	}()

	// ResidencyHidden forwarded to renderer when occluded.
	h.onMainSync(func() {
		mw.Surface().(*mock.Surface).SetOccluded(true)
		h.applySurfaceOpOnMain(sess, proto.SurfaceOp{Kind: proto.SurfOpSetResidency, Residency: driver.ResidencyHidden})
	})
	spy.mu.Lock()
	gotRes := append([]driver.ResidencyTier(nil), spy.residency...)
	spy.mu.Unlock()
	if len(gotRes) == 0 || gotRes[len(gotRes)-1] != driver.ResidencyHidden {
		t.Fatalf("expected ResidencyHidden forwarded to renderer, got %v", gotRes)
	}

	// Bad DecodeFrame payload must still send FrameAck so Process B never stalls for 150ms.
	h.handleFrameReady(sess, proto.EncodeFrameReady(proto.FrameReady{
		WinID:    1,
		FrameSeq: 777,
		Slot:     -1,
		ByteLen:  3,
		Payload:  []byte{0xFF, 0x00, 0xAA},
	}))
	select {
	case ack := <-ackCh:
		if ack.FrameSeq != 777 {
			t.Fatalf("FrameAck FrameSeq = %d, want 777", ack.FrameSeq)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for FrameAck after DecodeFrame failure")
	}
}

func TestHostUnrenderedFrameOverwritePromotesFullSync(t *testing.T) {
	t.Parallel()
	h, _, mw := newTestHostWithWindow(t, Config{
		AppName:        "UnrenderedOverwrite",
		AlwaysShowPill: true,
	}, proto.CreateWindow{Title: "Sync", Width: 640, Height: 480})

	spy := &waiterSpyRenderer{ready: false}
	h.onMainSync(func() {
		if h.renderer != nil {
			h.renderer.Destroy()
		}
		h.renderer = spy
		h.firstSent = true
	})

	sess, cConn := attachMockClientPipe(t, h)
	ackCh := make(chan uint64, 4)
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgFrameAck {
				if ack, err := proto.DecodeFrameAck(raw); err == nil {
					ackCh <- ack.FrameSeq
				}
			}
		}
	}()

	var sw gpu.StreamWriter
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	ch := sc.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 10, 10, 40, 40, [4]float32{}, 0, scene.PackRGBA8(10, 200, 10, 255)),
	})
	plan1 := sc.Compile(image.Rect(0, 0, 640, 480), 1, 0)
	pkt1, err := sw.EncodeFrame(nil, plan1, gpu.Resources{}, false)
	if err != nil {
		t.Fatalf("EncodeFrame 1: %v", err)
	}
	// Frame 1: FrameWaiter not ready -> renderCompositeOnMain defers, leaving appPlanFresh=true.
	h.handleFrameReady(sess, proto.EncodeFrameReady(proto.FrameReady{
		WinID:    1,
		FrameSeq: 1,
		Slot:     -1,
		ByteLen:  uint32(len(pkt1)),
		Payload:  pkt1,
	}))
	if seq := <-ackCh; seq != 1 {
		t.Fatalf("ack1 = %d, want 1", seq)
	}
	h.onMainSync(func() {})
	if h.drawableDeferrals.Load() != 1 || !h.appPlanFresh {
		t.Fatalf("expected Frame 1 deferred cleanly: deferrals=%d appPlanFresh=%v", h.drawableDeferrals.Load(), h.appPlanFresh)
	}

	// Frame 2: partial delta arrives before Frame 1 was rendered -> must promote full sync.
	sc.PatchPrimitive(ch, 0, scene.InlineRectPrimitive(0, 20, 20, 40, 40, [4]float32{}, 0, scene.PackRGBA8(220, 20, 20, 255)))
	plan2 := sc.Compile(image.Rect(0, 0, 640, 480), 1, 1)
	pkt2, err := sw.EncodeFrame(nil, plan2, gpu.Resources{}, false)
	if err != nil {
		t.Fatalf("EncodeFrame 2: %v", err)
	}
	h.handleFrameReady(sess, proto.EncodeFrameReady(proto.FrameReady{
		WinID:    1,
		FrameSeq: 2,
		Slot:     -1,
		ByteLen:  uint32(len(pkt2)),
		Payload:  pkt2,
	}))
	if seq := <-ackCh; seq != 2 {
		t.Fatalf("ack2 = %d, want 2", seq)
	}
	h.onMainSync(func() {})
	if h.unrenderedOverwrites.Load() != 1 || h.slabSyncRecoveries.Load() != 1 {
		t.Fatalf("expected overwrite+recovery counters == 1, got overwrites=%d recoveries=%d",
			h.unrenderedOverwrites.Load(), h.slabSyncRecoveries.Load())
	}

	// Unblock drawable and render once: must deliver full-sync flags to Render.
	spy.mu.Lock()
	spy.ready = true
	wake := spy.wakeFn
	spy.mu.Unlock()
	if wake != nil {
		wake()
	}
	h.onMainSync(func() {
		mw.H.SurfaceEvent(driver.SurfaceEvent{Kind: driver.SurfaceFrame, Paced: true})
	})
	spy.mu.Lock()
	gotRealloc, gotFull, gotLayers, gotInd := spy.lastSlabRealloc, spy.lastFullDamage, spy.lastLayersDirty, spy.lastIndirectDir
	spy.mu.Unlock()
	if !gotRealloc || !gotFull || !gotLayers || !gotInd {
		t.Fatalf("expected promoted full sync flags on Render, got realloc=%v full=%v layers=%v indirect=%v",
			gotRealloc, gotFull, gotLayers, gotInd)
	}
}

func TestDevToolsAutoRefreshesTreeAfterLiveRebuild(t *testing.T) {
	t.Parallel()
	clk := newTestClock(t)

	var treeMu sync.RWMutex
	treeNodes := []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", TestID: "root", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true},
		{ID: 2, Parent: 1, Kind: "Text", Label: "OldTitle", Bounds: geom.RectF{X: 20, Y: 20, W: 120, H: 24}, Visible: true},
	}
	upSrv := startMockUpstreamServer(t, probe.NewRecorder(false), map[string]ctl.RawCommandHandler{
		"tree": func(_ []string, _ string) (any, error) {
			treeMu.RLock()
			defer treeMu.RUnlock()
			return append([]ui.DevNodeInfo(nil), treeNodes...), nil
		},
	})
	defer upSrv.Close()

	h, _, _ := newTestHostWithWindow(t, Config{
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		AppName:         "DevToolsAutoRefresh",
		AlwaysShowPill:  true,
		NowFn:           clk.Now,
	}, proto.CreateWindow{Title: "Sync", Width: 640, Height: 480})

	st := h.Store()
	if err := h.OpenDevTools(); err != nil {
		t.Fatalf("OpenDevTools: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, byID, _ := st.SnapshotNodes()
		if _, hasOld := byID[2]; hasOld {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, byID, _ := st.SnapshotNodes()
	if _, hasOld := byID[2]; !hasOld {
		t.Fatal("timed out waiting for initial DevTools Elements tree load (node 2)")
	}
	h.onMainSync(func() {
		st.SelectNode(2)
	})
	if st.SelectedNodeID.Peek() != 2 {
		t.Fatalf("SelectedNodeID = %d, want 2", st.SelectedNodeID.Peek())
	}

	// Simulate Process B rebuilding with a new node tree (node 2 replaced by node 9)
	// and delivering its first post-reload frame.
	treeMu.Lock()
	treeNodes = []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", TestID: "root", Bounds: geom.RectF{X: 0, Y: 0, W: 640, H: 480}, Visible: true},
		{ID: 9, Parent: 1, Kind: "Text", Label: "NewTitle", Bounds: geom.RectF{X: 20, Y: 20, W: 140, H: 24}, Visible: true},
	}
	treeMu.Unlock()

	sess, cConn := attachMockClientPipe(t, h)
	ackCh := make(chan uint64, 4)
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgFrameAck {
				if ack, err := proto.DecodeFrameAck(raw); err == nil {
					ackCh <- ack.FrameSeq
				}
			}
		}
	}()

	var sw gpu.StreamWriter
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 10, 10, 40, 40, [4]float32{}, 0, scene.PackRGBA8(40, 180, 90, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, 640, 480), 1, 0)
	pkt, err := sw.EncodeFrame(nil, plan, gpu.Resources{}, true)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}

	h.SetBuilding("rebuild")
	h.onMainSync(func() {
		h.needReset.Store(true)
	})
	h.handleFrameReady(sess, proto.EncodeFrameReady(proto.FrameReady{
		WinID:    1,
		FrameSeq: 1,
		Slot:     -1,
		ByteLen:  uint32(len(pkt)),
		Full:     true,
		Payload:  pkt,
	}))
	select {
	case seq := <-ackCh:
		if seq != 1 {
			t.Fatalf("ack seq = %d, want 1", seq)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for post-rebuild FrameAck")
	}

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, byID, _ := st.SnapshotNodes()
		if n9, hasNew := byID[9]; hasNew && n9.Label == "NewTitle" && st.SelectedNodeID.Peek() == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, byID, _ = st.SnapshotNodes()
	_, hasNew := byID[9]
	_, stillOld := byID[2]
	t.Fatalf("DevTools Elements tree did not auto-refresh after rebuild (hasNew=%v stillOld=%v selected=%d)",
		hasNew, stillOld, st.SelectedNodeID.Peek())
}

func TestHostRebuildClearsJankWarningsErrorsAndPillCounters(t *testing.T) {
	t.Parallel()
	clk := newTestClock(t)

	h, _, _ := newTestHostWithWindow(t, Config{
		CtlAddr:        "127.0.0.1:0",
		AppName:        "RebuildCounterReset",
		AlwaysShowPill: true,
		NowFn:          clk.Now,
	}, proto.CreateWindow{Title: "Sync", Width: 640, Height: 480})

	// Populate stale diagnostics, captures, host timings, and error counters from prior build,
	// with DevTools closed so ResetForReload/syncOverlayFromMount must clear Pill badges on its own.
	st := h.Store()
	st.JankBundle = ctl.JankBundleResult{
		ThresholdMS: 16.6,
		Frames:      []ctl.JankFrameEntry{{Seq: 4, TotalNS: int64(28 * time.Millisecond)}},
	}
	st.Warnings = ctl.DevWarningsResult{
		Warnings: []ctl.DevDiagnostic{{Code: "dup", Message: "duplicate key"}},
		Total:    1,
	}
	st.LastError = "old rpc err"
	st.ToastMessage.Set("old toast")
	h.onMainSync(func() {
		sc0 := scene.NewScene(nil)
		plan0 := sc0.Compile(image.Rect(0, 0, 640, 480), 1, 0)
		h.xray.capture(plan0, clk.Now().UnixNano())
		h.unrenderedOverwrites.Store(3)
		h.drawableDeferrals.Store(2)
		h.renderErrors.Store(1)
		h.slabSyncRecoveries.Store(4)
		h.lastSeenJankTotal.Store(5)
		h.lastSeenJankSeq.Store(9)
		h.recordHostTiming(ctl.HostFrameTiming{FrameSeq: 99, HostDecodeNS: 1234})
		h.syncOverlayFromMount()
	})

	h.overlay.mu.Lock()
	preWarn, preJank := h.overlay.warnCount, h.overlay.jankCount
	h.overlay.mu.Unlock()
	if preWarn != 1 || preJank != 1 {
		t.Fatalf("pre-rebuild pill counts = (%d, %d), want (1, 1)", preWarn, preJank)
	}

	sess, cConn := attachMockClientPipe(t, h)
	ackCh := make(chan uint64, 4)
	go func() {
		fr := proto.NewFrameReader(cConn)
		for {
			kind, raw, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if kind == proto.MsgFrameAck {
				if ack, err := proto.DecodeFrameAck(raw); err == nil {
					ackCh <- ack.FrameSeq
				}
			}
		}
	}()

	var sw gpu.StreamWriter
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 10, 10, 40, 40, [4]float32{}, 0, scene.PackRGBA8(40, 180, 90, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, 640, 480), 1, 0)
	pkt, err := sw.EncodeFrame(nil, plan, gpu.Resources{}, true)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}

	h.SetBuilding("rebuild")
	h.onMainSync(func() {
		h.needReset.Store(true)
	})
	h.handleFrameReady(sess, proto.EncodeFrameReady(proto.FrameReady{
		WinID:    1,
		FrameSeq: 1,
		Slot:     -1,
		ByteLen:  uint32(len(pkt)),
		Full:     true,
		Payload:  pkt,
	}))
	select {
	case seq := <-ackCh:
		if seq != 1 {
			t.Fatalf("ack seq = %d, want 1", seq)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for post-rebuild FrameAck")
	}

	// Verify Store diagnostics, overlay badge counts, xray captures, and error/timing counters cleared cleanly.
	ovr, scrub, warnCount, jankCount := st.DiagnosticsSummary()
	if ovr || scrub || warnCount != 0 || jankCount != 0 {
		t.Fatalf("post-rebuild DiagnosticsSummary = (%v,%v,%d,%d), want (false,false,0,0)", ovr, scrub, warnCount, jankCount)
	}
	if st.LastError != "" || st.ToastMessage.Peek() != "" {
		t.Fatalf("expected LastError and ToastMessage cleared, got err=%q toast=%q", st.LastError, st.ToastMessage.Peek())
	}
	h.overlay.mu.Lock()
	postWarn, postJank := h.overlay.warnCount, h.overlay.jankCount
	h.overlay.mu.Unlock()
	if postWarn != 0 || postJank != 0 {
		t.Fatalf("post-rebuild pill counts = (%d, %d), want (0, 0)", postWarn, postJank)
	}
	if len(h.xray.list()) != 0 || h.xray.userCleared.Load() {
		t.Fatalf("expected xray cleared with userCleared=false, captures=%d userCleared=%v", len(h.xray.list()), h.xray.userCleared.Load())
	}
	if h.unrenderedOverwrites.Load() != 0 || h.drawableDeferrals.Load() != 0 ||
		h.renderErrors.Load() != 0 || h.slabSyncRecoveries.Load() != 0 ||
		h.lastSeenJankTotal.Load() != 0 || h.lastSeenJankSeq.Load() != 0 {
		t.Fatal("expected per-build host error and jank counters reset to 0")
	}
	for _, ht := range h.recentHostTimings(0) {
		if ht.FrameSeq == 99 {
			t.Fatalf("stale pre-rebuild host timing survived rebuild: %+v", ht)
		}
	}
}
