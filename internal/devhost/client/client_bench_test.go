package client

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
)

func buildClientBenchScene1000() (*scene.Scene, scene.ChunkID, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 512, MaxPages: 4})
	gSlot, _ := maskAtlas.Alloc(10, 14, 1)
	pix := make([]byte, 10*14)
	for i := range pix {
		pix[i] = 240
	}
	maskAtlas.Put(gSlot, pix, 10)

	pCard, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.18, 0.21, 0.27, 1}})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.35}})

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for chunkIdx := range 10 {
		prims := make([]scene.Primitive, 0, 100)
		for j := range 50 {
			n := chunkIdx*50 + j
			x := float32((n % 25) * 75)
			y := float32((n / 25) * 52)
			prims = append(prims,
				scene.ShadowPrimitive(0, x, y, 64, 40, [4]float32{6, 6, 6, 6}, 6, 0, pShadow),
				scene.RectPrimitive(0, x, y, 64, 40, [4]float32{6, 6, 6, 6}, 0, pCard, 0),
			)
		}
		sc.AllocChunk(0, int32(chunkIdx), prims)
	}
	h100 := sc.AllocChunk(0, 100, []scene.Primitive{
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 20, 20, 10, 14, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk),
	})

	return sc, h100, gpu.Resources{MaskAtlas: maskAtlas}
}

func BenchmarkClientRenderSteady1000PrimsSHM(b *testing.B) {
	h := startMockHost(b, proto.DefaultSHMSlotBytes)
	cli := NewBackend(h.addr)
	if err := cli.Init(&testAppHandler{}, driver.AppOptions{Name: "bench"}); err != nil {
		b.Fatal(err)
	}
	defer cli.Quit()

	win, err := cli.NewWindow(&driver.WindowOptions{Width: 1920, Height: 1080, Surface: true}, &testWinHandler{})
	if err != nil {
		b.Fatal(err)
	}
	rr, err := win.(driver.RendererProvider).OpenRenderer("")
	if err != nil {
		b.Fatal(err)
	}

	sc, _, res := buildClientBenchScene1000()
	vp := image.Rect(0, 0, 1920, 1080)
	first := sc.Compile(vp, 1, rr.BufferAge())
	if _, err := rr.Render(first, res); err != nil {
		b.Fatal(err)
	}

	steady := *first
	steady.FullDamage = false
	steady.BufferAge = 1
	steady.DamageRects = nil
	steady.LayersDirty = false
	steady.LayerDirty = nil
	steady.SlabReallocated = false
	steady.SlabDirty = nil
	steady.ParamDirty = nil
	steady.ClipsDirty = false
	steady.BrushDirty = nil
	steady.StopsDirty = false
	steady.Transforms3DDirty = false

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := rr.Render(&steady, res); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClientRenderDirty10PrimsSHM(b *testing.B) {
	h := startMockHost(b, proto.DefaultSHMSlotBytes)
	cli := NewBackend(h.addr)
	if err := cli.Init(&testAppHandler{}, driver.AppOptions{Name: "bench-dirty"}); err != nil {
		b.Fatal(err)
	}
	defer cli.Quit()

	win, err := cli.NewWindow(&driver.WindowOptions{Width: 1920, Height: 1080, Surface: true}, &testWinHandler{})
	if err != nil {
		b.Fatal(err)
	}
	rr, err := win.(driver.RendererProvider).OpenRenderer("")
	if err != nil {
		b.Fatal(err)
	}

	sc, _, res := buildClientBenchScene1000()
	vp := image.Rect(0, 0, 1920, 1080)
	dirtyCh := sc.AllocChunk(0, 101, make([]scene.Primitive, 10))
	first := sc.Compile(vp, 1, rr.BufferAge())
	if _, err := rr.Render(first, res); err != nil {
		b.Fatal(err)
	}

	updated := make([]scene.Primitive, 10)
	for i := range updated {
		updated[i] = scene.InlineRectPrimitive(0, float32(i*16), 32, 14, 14, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(180, 200, 220, 255))
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		updated[0].Bounds[0] = float32(i & 255)
		sc.UpdateChunk(dirtyCh, updated)
		plan := sc.Compile(vp, 1, 1)
		if _, err := rr.Render(plan, res); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClientSurfaceEventRoundTrip(b *testing.B) {
	dir, err := os.MkdirTemp("/tmp", "edcb-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = os.RemoveAll(dir) })

	ln, addr, err := proto.Listen(filepath.Join(dir, "s.sock"))
	if err != nil {
		b.Fatal(err)
	}
	defer ln.Close()

	doneCh := make(chan struct{})
	srvConnCh := make(chan *proto.FrameReader, 1)
	srvFWCh := make(chan *proto.FrameWriter, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			close(srvConnCh)
			return
		}
		fr := proto.NewFrameReader(conn)
		fw := proto.NewFrameWriter(conn)
		_, _, _ = fr.ReadFrame() // Hello
		rawAck, _ := json.Marshal(proto.HelloAck{Version: proto.ProtocolVersion, Scale: 2})
		_ = fw.WriteFrame(proto.MsgHelloAck, rawAck)
		_, _, _ = fr.ReadFrame() // CreateWindow
		rawWC, _ := json.Marshal(proto.WindowCreated{WinID: 1, Metrics: proto.WindowMetrics{SurfWidth: 800, SurfHeight: 600, Scale: 2, Visible: true}})
		_ = fw.WriteFrame(proto.MsgWindowCreated, rawWC)
		srvConnCh <- fr
		srvFWCh <- fw
		<-doneCh
		_ = conn.Close()
	}()

	cli := NewBackend(addr)
	if err := cli.Init(&testAppHandler{}, driver.AppOptions{Name: "evbench"}); err != nil {
		b.Fatal(err)
	}
	defer cli.Quit()

	if _, err := cli.NewWindow(&driver.WindowOptions{Width: 800, Height: 600, Surface: true}, &testWinHandler{}); err != nil {
		b.Fatal(err)
	}
	fr := <-srvConnCh
	fw := <-srvFWCh
	if fr == nil || fw == nil {
		b.Fatal("server handshake failed")
	}

	evBuf := make([]byte, 0, 256)
	msg := proto.SurfaceEventMsg{
		WinID: 1,
		Event: driver.SurfaceEvent{Kind: driver.PointerMove, Pointer: driver.PointerMouse, X: 100, Y: 200},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		msg.ReqID = uint64(i + 1)
		pkt := proto.AppendSurfaceEvent(evBuf[:0], msg)
		if err := fw.WriteFrame(proto.MsgSurfaceEvent, pkt); err != nil {
			b.Fatal(err)
		}
		cli.Step()
		k, p, err := fr.ReadFrame()
		if err != nil || k != proto.MsgSyncReply {
			b.Fatalf("expected SyncReply, k=%v err=%v", k, err)
		}
		sr, err := proto.DecodeSyncReply(p)
		if err != nil || sr.ReqID != msg.ReqID {
			b.Fatalf("bad SyncReply: %+v err=%v", sr, err)
		}
	}
	b.StopTimer()
	close(doneCh)
}
