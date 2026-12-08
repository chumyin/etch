package proto

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

func BenchmarkProtoFrameReadyRoundTrip(b *testing.B) {
	fr := FrameReady{
		WinID:    1,
		FrameSeq: 42,
		Slot:     0,
		ByteLen:  1536,
		Width:    1920,
		Height:   1080,
		Scale:    2,
		Full:     false,
	}
	var dst [64]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fr.FrameSeq = uint64(i)
		buf := AppendFrameReady(dst[:0], fr)
		out, err := DecodeFrameReady(buf)
		if err != nil || out.FrameSeq != fr.FrameSeq {
			b.Fatal(err)
		}
	}
}

func BenchmarkProtoSurfaceEventRoundTrip(b *testing.B) {
	ev := SurfaceEventMsg{
		WinID: 1,
		ReqID: 77,
		Event: driver.SurfaceEvent{
			Kind:    driver.PointerMove,
			Pointer: driver.PointerMouse,
			X:       640.5,
			Y:       320.25,
			DX:      4,
			DY:      -2,
			Scale:   2,
		},
	}
	var dst [256]byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev.ReqID = uint64(i)
		buf := AppendSurfaceEvent(dst[:0], ev)
		out, err := DecodeSurfaceEvent(buf)
		if err != nil || out.ReqID != ev.ReqID {
			b.Fatal(err)
		}
	}
}

func BenchmarkProtoUDSFrameSignaling(b *testing.B) {
	// Keep Unix socket path short so sockaddr_un.sun_path (104B on Darwin) never overflows under $TMPDIR.
	listenAddr := "127.0.0.1:0"
	if runtime.GOOS != "windows" {
		dir, err := os.MkdirTemp("/tmp", "edp-")
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = os.RemoveAll(dir) })
		listenAddr = filepath.Join(dir, "s.sock")
	}
	ln, addr, err := Listen(listenAddr)
	if err != nil {
		b.Fatal(err)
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

		fr := NewFrameReader(conn)
		fw := NewFrameWriter(conn)
		ackBuf := make([]byte, 0, 32)
		for {
			kind, payload, err := fr.ReadFrame()
			if err != nil {
				srvErr <- nil
				return
			}
			if kind == MsgQuit {
				srvErr <- nil
				return
			}
			ready, err := DecodeFrameReady(payload)
			if err != nil {
				srvErr <- err
				return
			}
			ack := AppendFrameAck(ackBuf[:0], FrameAck{
				WinID:     ready.WinID,
				FrameSeq:  ready.FrameSeq,
				BufferAge: 1,
				PresentNS: 25000,
			})
			if err := fw.WriteFrame(MsgFrameAck, ack); err != nil {
				srvErr <- err
				return
			}
		}
	}()

	conn, err := Dial(addr)
	if err != nil {
		b.Fatal(err)
	}
	defer conn.Close()

	reader := NewFrameReader(conn)
	writer := NewFrameWriter(conn)
	readyBuf := make([]byte, 0, 64)
	fr := FrameReady{
		WinID:   1,
		Slot:    0,
		ByteLen: 128,
		Width:   1280,
		Height:  720,
		Scale:   2,
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fr.FrameSeq = uint64(i + 1)
		fr.Slot = int32(i & 1)
		pkt := AppendFrameReady(readyBuf[:0], fr)
		if err := writer.WriteFrame(MsgFrameReady, pkt); err != nil {
			b.Fatal(err)
		}
		k, p, err := reader.ReadFrame()
		if err != nil || k != MsgFrameAck {
			b.Fatalf("read ack failed: k=%v err=%v", k, err)
		}
		ack, err := DecodeFrameAck(p)
		if err != nil || ack.FrameSeq != fr.FrameSeq {
			b.Fatalf("bad ack: %+v err=%v", ack, err)
		}
	}
	b.StopTimer()
	_ = writer.WriteFrame(MsgQuit, nil)
	_ = conn.Close()
	if err := <-srvErr; err != nil {
		b.Fatal(err)
	}
}

func benchmarkProtoSHMRingCopy(b *testing.B, size int) {
	ring, err := CreateSHM(filepath.Join(b.TempDir(), "ring.shm"), max(size*2, 4096))
	if err != nil {
		b.Skipf("SHM unavailable: %v", err)
	}
	defer ring.Close()

	src := make([]byte, size)
	dst := make([]byte, size)
	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		slot := ring.SlotBytes(i & 1)
		copy(slot[:size], src)
		copy(dst, slot[:size])
	}
}

func BenchmarkProtoSHMRingCopy1KB(b *testing.B) {
	benchmarkProtoSHMRingCopy(b, 1024)
}

func BenchmarkProtoSHMRingCopy150KB(b *testing.B) {
	benchmarkProtoSHMRingCopy(b, 150*1024)
}
