package client

import (
	"encoding/json"
	"image"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
)

type testAppHandler struct {
	readyCh chan struct{}
}

func (a *testAppHandler) Ready() {
	if a.readyCh != nil {
		select {
		case a.readyCh <- struct{}{}:
		default:
		}
	}
}
func (*testAppHandler) Dispatch()                            {}
func (*testAppHandler) Post(func()) bool                     { return true }
func (*testAppHandler) QuitRequested() bool                  { return true }
func (*testAppHandler) Terminating()                         {}
func (*testAppHandler) Activated(bool)                       {}
func (*testAppHandler) DidBecomeActive()                     {}
func (*testAppHandler) DidResignActive()                     {}
func (*testAppHandler) OpenURLs([]string)                    {}
func (*testAppHandler) OpenFiles([]string)                   {}
func (*testAppHandler) MenuItemClicked(int)                  {}
func (*testAppHandler) ThemeChanged()                        {}
func (*testAppHandler) DisplaysChanged()                     {}
func (*testAppHandler) LocaleChanged()                       {}
func (*testAppHandler) PowerEvent(string)                    {}
func (*testAppHandler) NetworkChanged(driver.NetworkStatus)  {}
func (*testAppHandler) HotkeyPressed(int)                    {}
func (*testAppHandler) HotkeyBound(int, string)              {}
func (*testAppHandler) NotificationClicked(string)           {}
func (*testAppHandler) MemoryWarning()                       {}

type testWinHandler struct {
	onEvent func(driver.SurfaceEvent) driver.EventOutcome
}

func (*testWinHandler) ShouldClose() bool   { return true }
func (*testWinHandler) Closed()             {}
func (*testWinHandler) Focused()            {}
func (*testWinHandler) Blurred()            {}
func (*testWinHandler) MenuItemClicked(int) {}
func (*testWinHandler) Resized()            {}
func (*testWinHandler) Moved()              {}
func (*testWinHandler) Minimized()          {}
func (*testWinHandler) Restored()           {}
func (*testWinHandler) Maximized()          {}
func (*testWinHandler) Unmaximized()        {}
func (*testWinHandler) EnteredFullScreen()  {}
func (*testWinHandler) LeftFullScreen()     {}
func (*testWinHandler) TitleBarChanged()    {}
func (w *testWinHandler) SurfaceEvent(ev driver.SurfaceEvent) driver.EventOutcome {
	if w.onEvent != nil {
		return w.onEvent(ev)
	}
	return driver.OutcomeHandled
}

type mockHost struct {
	ln       net.Listener
	addr     string
	shm      *proto.SHMRing
	conn     net.Conn
	connMu   sync.Mutex
	fw       *proto.FrameWriter
	fwMu     sync.Mutex
	sr       gpu.StreamReader
	dstPlan  scene.FramePlan
	dstRes   gpu.Resources
	lastSlot int32
	lastFull bool
	vaultMu  sync.Mutex
	vault    map[string][]byte
	errCh    chan error
}

func startMockHost(tb testing.TB, shmSlotSize int) *mockHost {
	tb.Helper()
	dir, err := os.MkdirTemp("/tmp", "edc-")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = os.RemoveAll(dir) })

	ln, addr, err := proto.Listen(filepath.Join(dir, "s.sock"))
	if err != nil {
		tb.Fatal(err)
	}
	var shm *proto.SHMRing
	if shmSlotSize > 0 {
		shm, err = proto.CreateSHM(filepath.Join(dir, "ring.shm"), shmSlotSize)
		if err != nil {
			_ = ln.Close()
			tb.Skipf("SHM unavailable: %v", err)
		}
	}

	h := &mockHost{
		ln:   ln,
		addr: addr,
		shm:  shm,
		dstRes: gpu.Resources{
			MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 256, MaxPages: 8, LazyFirstPage: true}),
			ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 256, MaxPages: 8, LazyFirstPage: true}),
			ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 256, MaxPages: 8, LazyFirstPage: true}),
		},
		vault: make(map[string][]byte),
		errCh: make(chan error, 1),
	}

	go h.serve()
	tb.Cleanup(func() {
		h.close()
	})
	return h
}

func (h *mockHost) serve() {
	conn, err := h.ln.Accept()
	if err != nil {
		h.errCh <- nil
		return
	}
	h.connMu.Lock()
	h.conn = conn
	h.fw = proto.NewFrameWriter(conn)
	h.connMu.Unlock()

	fr := proto.NewFrameReader(conn)
	var ackBuf [32]byte
	for {
		kind, payload, err := fr.ReadFrame()
		if err != nil {
			h.errCh <- nil
			return
		}
		switch kind {
		case proto.MsgHello:
			ack := proto.HelloAck{
				Version:     proto.ProtocolVersion,
				Dark:        true,
				RefreshRate: 120,
				Scale:       2,
			}
			if h.shm != nil {
				ack.SHMPath = h.shm.Path()
				ack.SHMSlotSize = h.shm.SlotSize()
			}
			raw, _ := json.Marshal(ack)
			h.fwMu.Lock()
			werr := h.fw.WriteFrame(proto.MsgHelloAck, raw)
			h.fwMu.Unlock()
			if werr != nil {
				h.errCh <- werr
				return
			}
		case proto.MsgCreateWindow:
			cw, err := proto.DecodeJSON[proto.CreateWindow](payload)
			if err != nil {
				h.errCh <- err
				return
			}
			reply := proto.WindowCreated{
				WinID: 1,
				Metrics: proto.WindowMetrics{
					SurfWidth:  float64(max(cw.Width, 1)),
					SurfHeight: float64(max(cw.Height, 1)),
					Scale:      2,
					Visible:    true,
					Caps:       driver.CapMetalLayer | driver.CapEmbeddedViews | driver.CapDirectComposition,
				},
			}
			raw, _ := json.Marshal(reply)
			h.fwMu.Lock()
			werr := h.fw.WriteFrame(proto.MsgWindowCreated, raw)
			h.fwMu.Unlock()
			if werr != nil {
				h.errCh <- werr
				return
			}
		case proto.MsgFrameReady:
			ready, err := proto.DecodeFrameReady(payload)
			if err != nil {
				h.errCh <- err
				return
			}
			var pkt []byte
			if ready.Slot >= 0 {
				pkt = h.shm.SlotBytes(int(ready.Slot))[:ready.ByteLen]
			} else {
				pkt = ready.Payload
			}
			full, err := h.sr.DecodeFrame(pkt, &h.dstPlan, h.dstRes)
			if err != nil {
				h.errCh <- err
				return
			}
			h.lastSlot = ready.Slot
			h.lastFull = full
			ack := proto.AppendFrameAck(ackBuf[:0], proto.FrameAck{
				WinID:     ready.WinID,
				FrameSeq:  ready.FrameSeq,
				BufferAge: 1,
				PresentNS: 12345,
			})
			h.fwMu.Lock()
			werr := h.fw.WriteFrame(proto.MsgFrameAck, ack)
			h.fwMu.Unlock()
			if werr != nil {
				h.errCh <- werr
				return
			}
		case proto.MsgStatePut:
			sp, err := proto.DecodeStatePut(payload)
			if err == nil {
				h.vaultMu.Lock()
				if sp.Delete {
					delete(h.vault, sp.Key)
				} else {
					h.vault[sp.Key] = append([]byte(nil), sp.Value...)
				}
				h.vaultMu.Unlock()
			}
		case proto.MsgStateGet:
			sg, err := proto.DecodeStateGet(payload)
			if err == nil {
				rep := proto.StateReply{ReqID: sg.ReqID}
				h.vaultMu.Lock()
				if sg.All {
					rep.Found = len(h.vault) > 0
					for k, v := range h.vault {
						rep.Entries = append(rep.Entries, proto.StateEntry{Key: k, Value: append([]byte(nil), v...)})
					}
				} else if v, ok := h.vault[sg.Key]; ok {
					rep.Found = true
					rep.Entries = []proto.StateEntry{{Key: sg.Key, Value: append([]byte(nil), v...)}}
				}
				h.vaultMu.Unlock()
				h.fwMu.Lock()
				werr := h.fw.WriteFrame(proto.MsgStateReply, proto.EncodeStateReply(rep))
				h.fwMu.Unlock()
				if werr != nil {
					h.errCh <- werr
					return
				}
			}
		case proto.MsgStateClear:
			h.vaultMu.Lock()
			clear(h.vault)
			h.vaultMu.Unlock()
		case proto.MsgQuit:
			h.errCh <- nil
			return
		}
	}
}

func (h *mockHost) close() {
	_ = h.ln.Close()
	h.connMu.Lock()
	c := h.conn
	h.conn = nil
	h.connMu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	if h.shm != nil {
		h.shm.Close()
		h.shm = nil
	}
}

func TestClientDirectSHMAndInlineFallback(t *testing.T) {
	// 1. Direct SHM path.
	h := startMockHost(t, 64*1024)
	b := NewBackend(h.addr)
	if err := b.Init(&testAppHandler{}, driver.AppOptions{Name: "test"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	win, err := b.NewWindow(&driver.WindowOptions{Width: 800, Height: 600, Surface: true}, &testWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	if win.Surface().Caps()&(driver.CapMetalLayer|driver.CapEmbeddedViews) != 0 {
		t.Fatalf("remote window must strip host-only surface caps, got %v", win.Surface().Caps())
	}
	rr, err := win.(driver.RendererProvider).OpenRenderer("")
	if err != nil {
		t.Fatalf("OpenRenderer: %v", err)
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	ch := sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 10, 10, 100, 40, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(20, 30, 40, 255)),
		scene.InlineRectPrimitive(0, 20, 60, 120, 30, [4]float32{}, 0, scene.PackRGBA8(200, 210, 220, 255)),
	})

	vp := image.Rect(0, 0, 800, 600)
	plan := sc.Compile(vp, 2, rr.BufferAge())
	stats, err := rr.Render(plan, gpu.Resources{})
	if err != nil {
		t.Fatalf("Render full: %v", err)
	}
	if stats.PresentNS != 12345 || rr.BufferAge() != 1 || h.lastSlot < 0 || !h.lastFull {
		t.Fatalf("unexpected initial SHM render state: stats=%+v age=%d slot=%d full=%v", stats, rr.BufferAge(), h.lastSlot, h.lastFull)
	}

	// Steady delta frame on SHM.
	sc.UpdateChunk(ch, []scene.Primitive{
		scene.InlineRectPrimitive(0, 12, 12, 100, 40, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(25, 35, 45, 255)),
		scene.InlineRectPrimitive(0, 20, 60, 120, 30, [4]float32{}, 0, scene.PackRGBA8(200, 210, 220, 255)),
	})
	plan2 := sc.Compile(vp, 2, rr.BufferAge())
	if _, err := rr.Render(plan2, gpu.Resources{}); err != nil {
		t.Fatalf("Render delta: %v", err)
	}
	if h.lastSlot < 0 || h.lastFull || len(h.dstPlan.Primitives) != len(plan2.Primitives) {
		t.Fatalf("unexpected steady SHM state: slot=%d full=%v gotPrims=%d wantPrims=%d", h.lastSlot, h.lastFull, len(h.dstPlan.Primitives), len(plan2.Primitives))
	}
	b.Quit()
	if err := <-h.errCh; err != nil {
		t.Fatalf("mock host error: %v", err)
	}

	// 2. Inline fallback when frame exceeds SHM slot size (256 B).
	hSmall := startMockHost(t, 256)
	bSmall := NewBackend(hSmall.addr)
	if err := bSmall.Init(&testAppHandler{}, driver.AppOptions{Name: "fallback"}); err != nil {
		t.Fatalf("Init small SHM: %v", err)
	}
	winSmall, err := bSmall.NewWindow(&driver.WindowOptions{Width: 800, Height: 600, Surface: true}, &testWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow small SHM: %v", err)
	}
	rrSmall, _ := winSmall.(driver.RendererProvider).OpenRenderer("")

	bigScene := scene.NewScene(nil)
	bigScene.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	prims := make([]scene.Primitive, 20)
	for i := range prims {
		prims[i] = scene.InlineRectPrimitive(0, float32(i*10), 10, 8, 8, [4]float32{}, 0, scene.PackRGBA8(byte(i), 100, 200, 255))
	}
	bigScene.AllocChunk(0, 0, prims)
	bigPlan := bigScene.Compile(vp, 2, 0)
	if _, err := rrSmall.Render(bigPlan, gpu.Resources{}); err != nil {
		t.Fatalf("Render inline fallback: %v", err)
	}
	if hSmall.lastSlot != -1 || len(hSmall.dstPlan.Primitives) != len(bigPlan.Primitives) {
		t.Fatalf("expected inline fallback (slot=-1, %d prims), got slot=%d prims=%d", len(bigPlan.Primitives), hSmall.lastSlot, len(hSmall.dstPlan.Primitives))
	}
	bSmall.Quit()
}

func TestClientSurfaceEventSyncReplyAndConcurrentQuit(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "edc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	ln, addr, err := proto.Listen(filepath.Join(dir, "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	srvDone := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvDone <- err
			return
		}
		defer conn.Close()

		fr := proto.NewFrameReader(conn)
		fw := proto.NewFrameWriter(conn)

		// Hello
		if k, _, err := fr.ReadFrame(); err != nil || k != proto.MsgHello {
			srvDone <- err
			return
		}
		rawAck, _ := json.Marshal(proto.HelloAck{Version: proto.ProtocolVersion, Scale: 2})
		_ = fw.WriteFrame(proto.MsgHelloAck, rawAck)

		// CreateWindow
		if k, _, err := fr.ReadFrame(); err != nil || k != proto.MsgCreateWindow {
			srvDone <- err
			return
		}
		rawWC, _ := json.Marshal(proto.WindowCreated{WinID: 1, Metrics: proto.WindowMetrics{SurfWidth: 400, SurfHeight: 300, Scale: 2, Visible: true}})
		_ = fw.WriteFrame(proto.MsgWindowCreated, rawWC)

		// Send synchronous SurfaceEvent requiring SyncReply
		evPkt := proto.EncodeSurfaceEvent(proto.SurfaceEventMsg{
			WinID: 1,
			ReqID: 77,
			Event: driver.SurfaceEvent{Kind: driver.PointerMove, X: 15, Y: 25},
		})
		_ = fw.WriteFrame(proto.MsgSurfaceEvent, evPkt)

		k, p, err := fr.ReadFrame()
		if err != nil || k != proto.MsgSyncReply {
			srvDone <- err
			return
		}
		sr, err := proto.DecodeSyncReply(p)
		if err != nil || sr.ReqID != 77 || sr.Outcome != driver.OutcomeHandled {
			srvDone <- proto.ErrBadPayload
			return
		}
		srvDone <- nil
	}()

	b := NewBackend(addr)
	if err := b.Init(&testAppHandler{}, driver.AppOptions{Name: "evtest"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	gotEv := make(chan driver.SurfaceEvent, 1)
	win, err := b.NewWindow(&driver.WindowOptions{Width: 400, Height: 300, Surface: true}, &testWinHandler{
		onEvent: func(ev driver.SurfaceEvent) driver.EventOutcome {
			gotEv <- ev
			return driver.OutcomeHandled
		},
	})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b.Step()
		select {
		case err := <-srvDone:
			if err != nil {
				t.Fatalf("server error: %v", err)
			}
			select {
			case ev := <-gotEv:
				if ev.Kind != driver.PointerMove || ev.X != 15 || ev.Y != 25 {
					t.Fatalf("unexpected event: %+v", ev)
				}
			default:
				t.Fatal("missing SurfaceEvent delivery")
			}
			// Concurrent Quit while RequestFrame/Render is exercised.
			win.Surface().RequestFrame(driver.FramePaced)
			b.Quit()
			return
		default:
		}
	}
	t.Fatal("timed out waiting for SurfaceEvent -> SyncReply round-trip")
}

func TestClientStateVaultRoundTrip(t *testing.T) {
	h := startMockHost(t, 4096)
	b := NewBackend(h.addr)
	if err := b.Init(&testAppHandler{}, driver.AppOptions{Name: "vault-client"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if ActiveBackend() != b {
		t.Fatalf("expected ActiveBackend() == b, got %v", ActiveBackend())
	}
	defer func() {
		b.Quit()
		if ActiveBackend() != nil {
			t.Fatalf("expected ActiveBackend() == nil after Quit")
		}
	}()

	if err := b.StatePut("tab", []byte(`"billing"`)); err != nil {
		t.Fatalf("StatePut tab: %v", err)
	}
	if err := b.StatePut("scroll", []byte{1, 2, 3, 4}); err != nil {
		t.Fatalf("StatePut scroll: %v", err)
	}

	got, found, err := b.StateGet("tab")
	if err != nil || !found || string(got) != `"billing"` {
		t.Fatalf("StateGet tab: got=%q found=%v err=%v", got, found, err)
	}
	if _, found, err := b.StateGet("missing"); err != nil || found {
		t.Fatalf("StateGet missing: found=%v err=%v", found, err)
	}

	if err := b.StatePut("tab", []byte(`"security"`)); err != nil {
		t.Fatalf("StatePut overwrite: %v", err)
	}
	if err := b.StateDelete("scroll"); err != nil {
		t.Fatalf("StateDelete scroll: %v", err)
	}

	all, err := b.StateGetAll()
	if err != nil || len(all) != 1 || string(all["tab"]) != `"security"` {
		t.Fatalf("StateGetAll: got=%v err=%v", all, err)
	}

	if err := b.StateClear(); err != nil {
		t.Fatalf("StateClear: %v", err)
	}
	allAfter, err := b.StateGetAll()
	if err != nil || len(allAfter) != 0 {
		t.Fatalf("expected empty vault after clear, got=%v err=%v", allAfter, err)
	}
}
