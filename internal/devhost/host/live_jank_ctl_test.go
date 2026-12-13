package host

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func TestHostCompositePreservesIncrementalDirtyOnItemCountChange(t *testing.T) {
	h, err := New(Config{AppName: "CompDirtyTest"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer h.Quit()

	now := time.Unix(1_700_000_000, 0)
	h.overlay = NewOverlay(func() time.Time { return now })
	h.overlay.SetAlwaysShowPill(true)
	h.overlay.RenderForBackend(400, 300, 1, gpu.BackendSoftware, now)
	h.overlayTex = gpu.MakeTextureHandle(77, 1)

	makeScene := func(ver uint64, nItems int, dirtyStart uint32) *scene.GPUScene {
		items := make([]scene.Item, nItems)
		bounds := make([]scene.CullBounds, nItems)
		for i := range items {
			items[i] = scene.Item{Geom: [4]float32{float32(i * 10), 10, 8, 8}, Color0: [4]float32{1, 1, 1, 1}, ClipIdx: scene.ClipNone}
			bounds[i] = scene.CullBounds{LX0: float32(i * 10), LY0: 10, LX1: float32(i*10 + 8), LY1: 18}
		}
		return &scene.GPUScene{
			LayoutWidth:     400,
			LayoutHeight:    300,
			Scale:           1,
			StoreVersion:    ver,
			FullPoolDirty:   false,
			DirtyItemRanges: []scene.PoolRange{{Start: dirtyStart, Count: 1}},
			DirtyRects:      []geom.RectF{{X: 10, Y: 10, W: 20, H: 20}},
			Items:           items,
			Bounds:          bounds,
			Transforms:      []scene.TransformGPU{scene.TransformGPUFrom2D(scene.IdentityTransform(), 1, false)},
			Spans:           []scene.SpanDesc{{FirstItem: 0, ItemCount: uint32(nItems), LayerOpIdx: -1}},
		}
	}

	// Frame 1: 3 app items + 1 overlay item.
	h.buildCompositeSceneOnMain(makeScene(1, 3, 2), 400, 300, 1, 1)
	if h.compositeScene.FullPoolDirty {
		t.Fatal("expected FullPoolDirty=false on initial StoreVersion composite")
	}

	// Frame 2: typing adds 1 item (3 -> 4). Must NOT flip FullPoolDirty=true!
	h.buildCompositeSceneOnMain(makeScene(2, 4, 3), 400, 300, 1, 1)
	if h.compositeScene.FullPoolDirty {
		t.Fatal("item-count growth (3->4) must NOT force FullPoolDirty=true")
	}
	if len(h.compositeScene.Items) != 5 {
		t.Fatalf("expected 5 composite items (4 app + 1 overlay), got %d", len(h.compositeScene.Items))
	}
	hasOverlaySlot := false
	for _, rg := range h.compositeScene.DirtyItemRanges {
		if rg.Start == 4 && rg.Count == 1 {
			hasOverlaySlot = true
		}
	}
	if !hasOverlaySlot {
		t.Fatalf("expected new overlay slot (4) in DirtyItemRanges: %+v", h.compositeScene.DirtyItemRanges)
	}

	// Frame 3: shrinking item count (4 -> 2) must ALSO keep FullPoolDirty=false!
	h.buildCompositeSceneOnMain(makeScene(3, 2, 1), 400, 300, 1, 1)
	if h.compositeScene.FullPoolDirty {
		t.Fatal("item-count shrink (4->2) must NOT force FullPoolDirty=true")
	}
}

func TestHostIdleOverlayCachesOffscreenRender(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()
	ov.SetAlwaysShowPill(true)
	ov.SetSynced(12 * time.Millisecond)

	// Expire synced banner -> idle pill mode.
	now = now.Add(syncedDisplayTTL + 100*time.Millisecond)
	if !ov.RenderForBackend(400, 300, 1, gpu.BackendSoftware, now) {
		t.Fatal("expected active idle pill render")
	}
	if !ov.LastRenderChanged() {
		t.Fatal("expected first idle pill frame to render")
	}

	// Subsequent app frames across time (even >25ms later) must reuse cached texture without stepping!
	for i := 0; i < 5; i++ {
		now = now.Add(40 * time.Millisecond)
		if !ov.RenderForBackend(400, 300, 1, gpu.BackendSoftware, now) {
			t.Fatalf("frame %d: expected cached active overlay", i)
		}
		if ov.LastRenderChanged() {
			t.Fatalf("frame %d: idle overlay unexpectedly re-rendered despite unchanged state", i)
		}
	}
}

type spyPacedSwapchainRenderer struct {
	preAge     uint32
	postAge    uint32
	presented  atomic.Bool
	presentCnt atomic.Int32
}

func (s *spyPacedSwapchainRenderer) Caps() gpu.Caps {
	return gpu.Caps{Backend: gpu.BackendD3D12, PartialDamage: true, MaxTextureSize: 4096, MaxInFlight: 2}
}
func (s *spyPacedSwapchainRenderer) Resize(int, int, float32) error { return nil }
func (s *spyPacedSwapchainRenderer) BufferAge() uint32 {
	if s.presented.Load() {
		return s.postAge
	}
	return s.preAge
}
func (s *spyPacedSwapchainRenderer) Render(*scene.GPUScene, *gpu.RDGPlan, gpu.Resources) (gpu.FrameStats, error) {
	return gpu.FrameStats{Draws: 1, Instances: 1}, nil
}
func (s *spyPacedSwapchainRenderer) Present() error {
	s.presented.Store(true)
	s.presentCnt.Add(1)
	return nil
}
func (s *spyPacedSwapchainRenderer) SetResidency(driver.ResidencyTier) {}
func (s *spyPacedSwapchainRenderer) Destroy()                           {}

func TestHostFrameAckReportsPostPresentNextBufferAge(t *testing.T) {
	h, err := New(Config{AppName: "BufAgeAckTest"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer h.Quit()

	spy := &spyPacedSwapchainRenderer{preAge: 0, postAge: 3}
	h.runOnMainSafe(func() {
		h.renderer = spy
		h.lastW, h.lastH, h.lastScale = 200, 100, 1
	})

	var pkt proto.FramePacket
	pkt.Header.FrameSeq = 1
	pkt.Scene = scene.GPUScene{
		LayoutWidth:  200,
		LayoutHeight: 100,
		Scale:        1,
		ClearColor:   [4]float32{0.1, 0.2, 0.3, 1},
	}
	raw := proto.AppendETCHFRM2(nil, &pkt)
	ack, ok := h.handleFrame(proto.FrameReady{WinID: 1, Slot: -1, ByteLen: uint32(len(raw)), FrameSeq: 1}, raw)
	if !ok {
		t.Fatal("handleFrame failed")
	}
	if ack.BufferAge != 3 {
		t.Fatalf("FrameAck.BufferAge = %d, want post-Present next slot age 3", ack.BufferAge)
	}
	if h.lastBufferAge.Load() != 3 {
		t.Fatalf("h.lastBufferAge = %d, want 3", h.lastBufferAge.Load())
	}
}

func TestHostClockSkewEliminatesConstantQueueWaitOffset(t *testing.T) {
	cc := &clientConn{}
	// Simulate Host monotonic clock running 146.32ms ahead of Client monotonic clock.
	const skewNS = int64(146_320_000)
	clientHelloNS := int64(1_000_000_000)
	hostHelloRecvNS := clientHelloNS + skewNS + 200_000 // +0.2ms handshake one-way
	cc.clockOffsetNS.Store(hostHelloRecvNS - clientHelloNS)
	cc.hasClockOffset.Store(true)

	// Frame submitted 50ms later, arriving with 0.35ms true transit latency.
	clientSubmitNS := clientHelloNS + 50_000_000
	hostFrameRecvNS := clientSubmitNS + skewNS + 350_000
	qWait := computeFrameQueueWaitNS(cc, clientSubmitNS, hostFrameRecvNS)
	if qWait < 0 || qWait > 1_000_000 {
		t.Fatalf("expected calibrated queueWait < 1ms, got %dns", qWait)
	}

	// Frame arriving faster than handshake bias (0.05ms transit) clamps offset floor to 0.
	clientSubmit2 := clientSubmitNS + 16_000_000
	hostRecv2 := clientSubmit2 + skewNS + 50_000
	qWait2 := computeFrameQueueWaitNS(cc, clientSubmit2, hostRecv2)
	if qWait2 != 0 {
		t.Fatalf("expected floor-clamped queueWait = 0, got %dns", qWait2)
	}
}

func TestHostSessionRegistrationAndMenuShortcutAndLog(t *testing.T) {
	regFile := filepath.Join(t.TempDir(), "sessions.json")
	t.Setenv("ETCH_DEV_SESSIONS_FILE", regFile)

	h, err := New(Config{
		AppName: "LiveSessionTest",
		CtlAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	sessions, err := ctl.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	found := false
	for _, s := range sessions {
		if s.Addr == h.CtlAddr() && s.Mode == "live" && s.App == "LiveSessionTest" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected live host session %s in %+v", h.CtlAddr(), sessions)
	}

	// Inject input events and verify `ctl input log` records them.
	cli, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		h.Quit()
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cli.Close()

	var act ctl.InputActionResult
	if err := cli.DoJSON("input click 20 30", &act); err != nil {
		h.Quit()
		t.Fatalf("input click: %v", err)
	}
	var logRes ctl.ExplainInputResult
	if err := cli.DoJSON("input log", &logRes); err != nil {
		h.Quit()
		t.Fatalf("input log: %v", err)
	}
	if len(logRes.Events) < 3 {
		h.Quit()
		t.Fatalf("expected >=3 logged events after click, got %+v", logRes.Events)
	}

	// Menu shortcut match test on Host cached menu.
	h.setCachedAppMenu(&driver.Menu{
		Items: []*driver.MenuItem{
			{ID: 77, Label: "New Sheet", Accelerator: "Ctrl+N", Enabled: true, Visible: true},
		},
	})
	if id, ok := ctl.MatchMenuShortcut(h.cachedMenusForWin(1), input.KeyN, input.ModCtrl, false); !ok || id != 77 {
		h.Quit()
		t.Fatalf("expected cached menu match for Ctrl+N -> 77, got (%d, %v)", id, ok)
	}

	h.Quit()

	sessionsAfter, err := ctl.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions after Quit: %v", err)
	}
	for _, s := range sessionsAfter {
		if s.Addr == h.CtlAddr() {
			t.Fatalf("expected live host session %s to be unregistered on Quit", h.CtlAddr())
		}
	}
}
