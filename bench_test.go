package etch

import (
	"fmt"
	"testing"
)

// BenchmarkMainLoopQueue measures the Go-layer FIFO ring buffer (mainLoop) used
// to coalesce worker posts and drain them sequentially on the UI thread. Signal
// wakeups execute against fake.Backend.Signal (non-blocking channel send),
// so OS runloop wakeups are excluded and measured separately in native shells.
func BenchmarkMainLoopQueue(b *testing.B) {
	for _, burst := range []int{1, 16, 64} {
		b.Run(fmt.Sprintf("burst_%d", burst), func(b *testing.B) {
			var q mainLoop
			var ran int
			fn := func() { ran++ }
			// Prime buffer capacity cleanly before timing loop iterations.
			for range burst {
				q.post(fn)
			}
			q.drain()
			ran = 0
			b.ReportAllocs()
			for b.Loop() {
				for range burst {
					q.post(fn)
				}
				q.drain()
			}
			if ran == 0 {
				b.Fatal("queued callbacks did not execute")
			}
		})
	}
}

// BenchmarkWindowsSnapshot measures Windows() allocation and slice-copy cost
// across 1, 8, and 32 live windows registered on the fake backend.
func BenchmarkWindowsSnapshot(b *testing.B) {
	for _, count := range []int{1, 8, 32} {
		b.Run(fmt.Sprintf("n_%d", count), func(b *testing.B) {
			wins := make([]*Window, count)
			for i := range count {
				wins[i] = NewWindow(WindowOptions{Hidden: true})
			}
			b.Cleanup(func() {
				for _, w := range wins {
					w.Destroy()
				}
			})
			var n int
			b.ReportAllocs()
			for b.Loop() {
				n += len(Windows())
			}
			if n == 0 {
				b.Fatal("expected open windows")
			}
		})
	}
}

// BenchmarkWindowTitle measures w.Title() read overhead on a live Window.
func BenchmarkWindowTitle(b *testing.B) {
	w := NewWindow(WindowOptions{Title: "Etch Window", Hidden: true})
	b.Cleanup(w.Destroy)
	var sum int
	b.ReportAllocs()
	for b.Loop() {
		sum += len(w.Title())
	}
	if sum == 0 {
		b.Fatal("expected non-empty title")
	}
}
