package client

import (
	"encoding/json"
	"image"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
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
func (*testAppHandler) Dispatch()                           {}
func (*testAppHandler) Post(func()) bool                    { return true }
func (*testAppHandler) QuitRequested() bool                 { return true }
func (*testAppHandler) Terminating()                        {}
func (*testAppHandler) Activated(bool)                      {}
func (*testAppHandler) DidBecomeActive()                    {}
func (*testAppHandler) DidResignActive()                    {}
func (*testAppHandler) OpenURLs([]string)                   {}
func (*testAppHandler) OpenFiles([]string)                  {}
func (*testAppHandler) MenuItemClicked(int)                 {}
func (*testAppHandler) ThemeChanged()                       {}
func (*testAppHandler) DisplaysChanged()                    {}
func (*testAppHandler) LocaleChanged()                      {}
func (*testAppHandler) PowerEvent(string)                   {}
func (*testAppHandler) NetworkChanged(driver.NetworkStatus) {}
func (*testAppHandler) HotkeyPressed(int)                   {}
func (*testAppHandler) HotkeyBound(int, string)             {}
func (*testAppHandler) NotificationClicked(string)          {}
func (*testAppHandler) MemoryWarning()                      {}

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
	ackDelay atomic.Int64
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
			if d := time.Duration(h.ackDelay.Load()); d > 0 {
				time.Sleep(d)
			}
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
	t.Parallel()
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
	t.Parallel()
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

func TestClientClockRebaseAndRefreshPeriod(t *testing.T) {
	t.Parallel()
	runCase := func(t *testing.T, name string, makeHelloAck func(localNow time.Duration) proto.HelloAck, makeEvents func(hostMonoNS int64) []driver.SurfaceEvent, check func(t *testing.T, before, after time.Duration, got []driver.SurfaceEvent)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			t.Parallel()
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

			srvErr := make(chan error, 1)
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					srvErr <- err
					return
				}
				defer conn.Close()
				fr := proto.NewFrameReader(conn)
				fw := proto.NewFrameWriter(conn)

				if k, _, err := fr.ReadFrame(); err != nil || k != proto.MsgHello {
					srvErr <- err
					return
				}
				ack := makeHelloAck(driver.MonotonicNow())
				rawAck, _ := json.Marshal(ack)
				if err := fw.WriteFrame(proto.MsgHelloAck, rawAck); err != nil {
					srvErr <- err
					return
				}

				if k, _, err := fr.ReadFrame(); err != nil || k != proto.MsgCreateWindow {
					srvErr <- err
					return
				}
				rawWC, _ := json.Marshal(proto.WindowCreated{
					WinID: 1,
					Metrics: proto.WindowMetrics{
						SurfWidth:   400,
						SurfHeight:  300,
						Scale:       2,
						RefreshRate: 120,
						Visible:     true,
					},
				})
				if err := fw.WriteFrame(proto.MsgWindowCreated, rawWC); err != nil {
					srvErr <- err
					return
				}

				for _, ev := range makeEvents(ack.HostMonoNS) {
					pkt := proto.EncodeSurfaceEvent(proto.SurfaceEventMsg{WinID: 1, Event: ev})
					if err := fw.WriteFrame(proto.MsgSurfaceEvent, pkt); err != nil {
						srvErr <- err
						return
					}
				}
				srvErr <- nil
				_, _, _ = fr.ReadFrame() // keep conn open until client Quit()
			}()

			before := driver.MonotonicNow()
			b := NewBackend(addr)
			if err := b.Init(&testAppHandler{}, driver.AppOptions{Name: "clock"}); err != nil {
				t.Fatalf("Init: %v", err)
			}
			defer b.Quit()

			events := makeEvents(0)
			gotCh := make(chan driver.SurfaceEvent, len(events))
			if _, err := b.NewWindow(&driver.WindowOptions{Width: 400, Height: 300, Surface: true}, &testWinHandler{
				onEvent: func(ev driver.SurfaceEvent) driver.EventOutcome {
					gotCh <- ev
					return driver.OutcomeHandled
				},
			}); err != nil {
				t.Fatalf("NewWindow: %v", err)
			}

			runDone := make(chan error, 1)
			go func() {
				runDone <- b.Run()
			}()

			got := make([]driver.SurfaceEvent, 0, len(events))
			for range events {
				got = append(got, <-gotCh)
			}
			after := driver.MonotonicNow()
			b.Quit()
			if err := <-runDone; err != nil {
				t.Fatalf("Run: %v", err)
			}
			if err := <-srvErr; err != nil {
				t.Fatalf("server: %v", err)
			}
			check(t, before, after, got)
		})
	}

	runCase(t, "host_ahead_10s_and_clamp",
		func(localNow time.Duration) proto.HelloAck {
			return proto.HelloAck{
				Version:    proto.ProtocolVersion,
				Scale:      2,
				HostMonoNS: (localNow + 10*time.Second).Nanoseconds(),
			}
		},
		func(hostMonoNS int64) []driver.SurfaceEvent {
			hostNow := time.Duration(hostMonoNS)
			return []driver.SurfaceEvent{
				{
					Kind:          driver.SurfaceFrame,
					Paced:         true,
					Timestamp:     hostNow + 5*time.Millisecond,
					TargetPresent: hostNow + 21*time.Millisecond,
					RefreshPeriod: 8333333 * time.Nanosecond,
				},
				{
					Kind:          driver.SurfaceFrame,
					Paced:         true,
					Timestamp:     1 * time.Millisecond,
					TargetPresent: 2 * time.Millisecond,
					RefreshPeriod: 0, // fallback to WindowMetrics.RefreshRate (120Hz)
				},
			}
		},
		func(t *testing.T, before, after time.Duration, got []driver.SurfaceEvent) {
			ev0 := got[0]
			if ev0.Timestamp < before || ev0.Timestamp > after+50*time.Millisecond {
				t.Fatalf("rebased Timestamp out of local range [%v, %v]: got %v", before, after+50*time.Millisecond, ev0.Timestamp)
			}
			if ev0.TargetPresent-ev0.Timestamp != 16*time.Millisecond {
				t.Fatalf("TargetPresent-Timestamp = %v, want 16ms", ev0.TargetPresent-ev0.Timestamp)
			}
			if ev0.RefreshPeriod != 8333333*time.Nanosecond {
				t.Fatalf("RefreshPeriod = %v, want 8333333ns", ev0.RefreshPeriod)
			}

			ev1 := got[1]
			if ev1.Timestamp != 1 || ev1.TargetPresent != 1 {
				t.Fatalf("expected negative rebased timestamps clamped to 1ns, got ts=%v tp=%v", ev1.Timestamp, ev1.TargetPresent)
			}
			wantPeriod := time.Second / 120
			if ev1.RefreshPeriod != wantPeriod {
				t.Fatalf("fallback RefreshPeriod = %v, want %v", ev1.RefreshPeriod, wantPeriod)
			}
		},
	)

	runCase(t, "host_behind",
		func(localNow time.Duration) proto.HelloAck {
			// Ensure positive HostMonoNS well behind local clock.
			return proto.HelloAck{
				Version:    proto.ProtocolVersion,
				Scale:      2,
				HostMonoNS: 1,
			}
		},
		func(hostMonoNS int64) []driver.SurfaceEvent {
			return []driver.SurfaceEvent{
				{
					Kind:          driver.SurfaceFrame,
					Paced:         true,
					Timestamp:     5 * time.Millisecond,
					TargetPresent: 21 * time.Millisecond,
					RefreshPeriod: 16666667 * time.Nanosecond,
				},
			}
		},
		func(t *testing.T, before, after time.Duration, got []driver.SurfaceEvent) {
			ev := got[0]
			if ev.Timestamp < before+4*time.Millisecond || ev.Timestamp > after+50*time.Millisecond {
				t.Fatalf("rebased behind-host Timestamp out of local range [%v, %v]: got %v", before+4*time.Millisecond, after+50*time.Millisecond, ev.Timestamp)
			}
			if ev.TargetPresent-ev.Timestamp != 16*time.Millisecond {
				t.Fatalf("TargetPresent-Timestamp = %v, want 16ms", ev.TargetPresent-ev.Timestamp)
			}
		},
	)
}

func TestClientScrollBurstCoalescing(t *testing.T) {
	t.Parallel()
	b := NewBackend("")
	var got []driver.SurfaceEvent
	w := &remoteWindow{
		b:  b,
		id: 1,
		h: &testWinHandler{
			onEvent: func(ev driver.SurfaceEvent) driver.EventOutcome {
				got = append(got, ev)
				return driver.OutcomeHandled
			},
		},
		metrics: proto.WindowMetrics{RefreshRate: 120},
	}
	b.winMu.Lock()
	b.wins[1] = w
	b.single = w
	b.winMu.Unlock()

	enqueue := func(ev driver.SurfaceEvent) {
		b.evCh <- incomingMsg{
			kind: proto.MsgSurfaceEvent,
			surface: proto.SurfaceEventMsg{
				WinID: 1,
				Event: ev,
			},
		}
	}

	// 1-3: matching PointerScroll burst -> coalesced into one event.
	enqueue(driver.SurfaceEvent{
		Kind:          driver.PointerScroll,
		ScrollPhase:   driver.ScrollPhaseChanged,
		Precise:       true,
		Mods:          driver.ModShift,
		X:             10,
		Y:             20,
		DX:            1.5,
		DY:            -2.0,
		Timestamp:     10 * time.Millisecond,
		TargetPresent: 18 * time.Millisecond,
		RefreshPeriod: 8 * time.Millisecond,
	})
	enqueue(driver.SurfaceEvent{
		Kind:          driver.PointerScroll,
		ScrollPhase:   driver.ScrollPhaseChanged,
		Precise:       true,
		Mods:          driver.ModShift,
		X:             11,
		Y:             21,
		DX:            2.5,
		DY:            -3.0,
		Timestamp:     12 * time.Millisecond,
		TargetPresent: 20 * time.Millisecond,
		RefreshPeriod: 8 * time.Millisecond,
	})
	enqueue(driver.SurfaceEvent{
		Kind:          driver.PointerScroll,
		ScrollPhase:   driver.ScrollPhaseChanged,
		Precise:       true,
		Mods:          driver.ModShift,
		X:             12,
		Y:             22,
		DX:            1.0,
		DY:            -5.0,
		Timestamp:     14 * time.Millisecond,
		TargetPresent: 22 * time.Millisecond,
		RefreshPeriod: 16 * time.Millisecond,
	})
	// 4: ScrollPhase change stops coalescing and stays in FIFO order.
	enqueue(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		ScrollPhase: driver.ScrollPhaseEnded,
		Precise:     true,
		Mods:        driver.ModShift,
		X:           13,
		Y:           23,
		DX:          0.5,
		DY:          -1.0,
		Timestamp:   15 * time.Millisecond,
	})
	// 5: PointerDown stops coalescing and stays in FIFO order.
	enqueue(driver.SurfaceEvent{
		Kind:   driver.PointerDown,
		Button: 1,
		X:      13,
		Y:      23,
	})
	// 6-7: another matching scroll pair after PointerDown.
	enqueue(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		ScrollPhase: driver.ScrollPhaseBegan,
		X:           14,
		Y:           24,
		DX:          3.0,
		DY:          4.0,
	})
	enqueue(driver.SurfaceEvent{
		Kind:        driver.PointerScroll,
		ScrollPhase: driver.ScrollPhaseBegan,
		X:           15,
		Y:           25,
		DX:          2.0,
		DY:          1.0,
	})
	// 8: scroll with nonzero ReqID stops coalescing and preserves FIFO order.
	b.evCh <- incomingMsg{
		kind: proto.MsgSurfaceEvent,
		surface: proto.SurfaceEventMsg{
			WinID: 1,
			ReqID: 99,
			Event: driver.SurfaceEvent{
				Kind:        driver.PointerScroll,
				ScrollPhase: driver.ScrollPhaseBegan,
				X:           16,
				Y:           26,
				DX:          9.0,
				DY:          8.0,
			},
		},
	}

	for range 5 {
		b.Step()
	}

	if len(got) != 5 {
		t.Fatalf("got %d dispatched events, want 5: %+v", len(got), got)
	}
	if got[0].Kind != driver.PointerScroll || got[0].ScrollPhase != driver.ScrollPhaseChanged ||
		got[0].DX != 5.0 || got[0].DY != -10.0 ||
		got[0].X != 12 || got[0].Y != 22 ||
		got[0].Timestamp != 14*time.Millisecond || got[0].TargetPresent != 22*time.Millisecond ||
		got[0].RefreshPeriod != 16*time.Millisecond {
		t.Fatalf("coalesced event 0 mismatch: %+v", got[0])
	}
	if got[1].Kind != driver.PointerScroll || got[1].ScrollPhase != driver.ScrollPhaseEnded || got[1].DX != 0.5 || got[1].DY != -1.0 {
		t.Fatalf("event 1 mismatch: %+v", got[1])
	}
	if got[2].Kind != driver.PointerDown || got[2].X != 13 || got[2].Y != 23 {
		t.Fatalf("event 2 mismatch: %+v", got[2])
	}
	if got[3].Kind != driver.PointerScroll || got[3].ScrollPhase != driver.ScrollPhaseBegan ||
		got[3].DX != 5.0 || got[3].DY != 5.0 || got[3].X != 15 || got[3].Y != 25 {
		t.Fatalf("coalesced event 3 mismatch: %+v", got[3])
	}
	if got[4].Kind != driver.PointerScroll || got[4].DX != 9.0 || got[4].DY != 8.0 || got[4].X != 16 || got[4].Y != 26 {
		t.Fatalf("sync scroll event 4 mismatch: %+v", got[4])
	}
}

func TestClientRequestFrameNeverLatched(t *testing.T) {
	t.Parallel()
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

	opsCh := make(chan proto.SurfaceOp, 4)
	srvErr := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			srvErr <- err
			return
		}
		defer conn.Close()
		fr := proto.NewFrameReader(conn)
		fw := proto.NewFrameWriter(conn)

		if k, _, err := fr.ReadFrame(); err != nil || k != proto.MsgHello {
			srvErr <- err
			return
		}
		rawAck, _ := json.Marshal(proto.HelloAck{Version: proto.ProtocolVersion, Scale: 2})
		if err := fw.WriteFrame(proto.MsgHelloAck, rawAck); err != nil {
			srvErr <- err
			return
		}
		if k, _, err := fr.ReadFrame(); err != nil || k != proto.MsgCreateWindow {
			srvErr <- err
			return
		}
		rawWC, _ := json.Marshal(proto.WindowCreated{WinID: 1, Metrics: proto.WindowMetrics{SurfWidth: 400, SurfHeight: 300, Scale: 2, Visible: true}})
		if err := fw.WriteFrame(proto.MsgWindowCreated, rawWC); err != nil {
			srvErr <- err
			return
		}

		for range 3 {
			k, p, err := fr.ReadFrame()
			if err != nil {
				srvErr <- err
				return
			}
			if k != proto.MsgSurfaceOp {
				srvErr <- proto.ErrBadPayload
				return
			}
			op, err := proto.DecodeJSON[proto.SurfaceOp](p)
			if err != nil {
				srvErr <- err
				return
			}
			opsCh <- op
		}
		srvErr <- nil
	}()

	b := NewBackend(addr)
	if err := b.Init(&testAppHandler{}, driver.AppOptions{Name: "reqframe"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer b.Quit()

	win, err := b.NewWindow(&driver.WindowOptions{Width: 400, Height: 300, Surface: true}, &testWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}

	// Send repeated FramePaced requests without any SurfaceFrame tick arriving in between.
	surf := win.Surface()
	surf.RequestFrame(driver.FramePaced)
	surf.RequestFrame(driver.FramePaced)
	surf.RequestFrame(driver.FramePaced)

	if err := <-srvErr; err != nil {
		t.Fatalf("server: %v", err)
	}
	for i := range 3 {
		op := <-opsCh
		if op.Kind != proto.SurfOpRequestFrame || op.Urgency != driver.FramePaced {
			t.Fatalf("op[%d] = %+v, want SurfOpRequestFrame FramePaced", i, op)
		}
	}
}

func TestRemoteWindowSuppressesNoOpAccessibilityOn(t *testing.T) {
	t.Parallel()
	var got []driver.SurfaceEventKind
	w := &remoteWindow{
		h: &testWinHandler{
			onEvent: func(ev driver.SurfaceEvent) driver.EventOutcome {
				got = append(got, ev.Kind)
				return driver.OutcomeHandled
			},
		},
	}

	w.handleSurfaceEvent(proto.SurfaceEventMsg{
		WinID: 1,
		Event: driver.SurfaceEvent{Kind: driver.AccessibilityOn},
	})
	w.handleSurfaceEvent(proto.SurfaceEventMsg{
		WinID: 1,
		Event: driver.SurfaceEvent{Kind: driver.AccessibilityOff},
	})
	w.handleSurfaceEvent(proto.SurfaceEventMsg{
		WinID: 1,
		Event: driver.SurfaceEvent{Kind: driver.SurfaceFrame},
	})

	if len(got) != 2 || got[0] != driver.AccessibilityOff || got[1] != driver.SurfaceFrame {
		t.Fatalf("delivered SurfaceEvents = %v, want [AccessibilityOff SurfaceFrame] (suppressing AccessibilityOn)", got)
	}
}

func TestRemoteRendererSplitsHostWaitFromEncodeNS(t *testing.T) {
	t.Parallel()
	h := startMockHost(t, 64*1024)
	h.ackDelay.Store(int64(20 * time.Millisecond))

	b := NewBackend(h.addr)
	if err := b.Init(&testAppHandler{}, driver.AppOptions{Name: "wait-split"}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer b.Quit()

	win, err := b.NewWindow(&driver.WindowOptions{Width: 320, Height: 240, Surface: true}, &testWinHandler{})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	rr, err := win.(driver.RendererProvider).OpenRenderer("")
	if err != nil {
		t.Fatalf("OpenRenderer: %v", err)
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 100, 100, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, 320, 240), 2, 0)
	stats, err := rr.Render(plan, gpu.Resources{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if time.Duration(stats.HostWaitNS) < 15*time.Millisecond {
		t.Fatalf("HostWaitNS = %v, want >= 15ms", time.Duration(stats.HostWaitNS))
	}
	if time.Duration(stats.EncodeNS) >= 10*time.Millisecond {
		t.Fatalf("EncodeNS = %v, want < 10ms (IPC wait must not pollute EncodeNS)", time.Duration(stats.EncodeNS))
	}
}
