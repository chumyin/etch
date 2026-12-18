package client

import (
	"encoding/json/v2"
	"testing"

	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
)

func BenchmarkClientSurfaceEventRoundTrip(b *testing.B) {
	ln, addr, _ := testListenIPC(b)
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
		rawAck, _ := json.Marshal(proto.HelloAck{Scale: 2})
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
