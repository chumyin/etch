package proto

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)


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
