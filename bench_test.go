package etch

import (
	"fmt"
	"testing"

	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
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
				var err error
				wins[i], err = NewWindow(WindowOptions{Hidden: true})
				if err != nil {
					b.Fatal(err)
				}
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
	w, err := NewWindow(WindowOptions{Title: "Etch Window", Hidden: true})
	if err != nil {
		b.Fatal(err)
	}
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

// BenchmarkWindowQueries measures main-thread native property getters routed
// through window.get and onMainValue.
func BenchmarkWindowQueries(b *testing.B) {
	w, err := NewWindow(WindowOptions{Title: "Etch Window", Hidden: true})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(w.Destroy)

	b.Run("is_visible/main_thread", func(b *testing.B) {
		onMain(func() {
			var count int
			b.ReportAllocs()
			for b.Loop() {
				if !w.IsVisible() {
					count++
				}
			}
			if count == 0 {
				b.Fatal("expected hidden window")
			}
		})
	})

	b.Run("corner_radius/main_thread", func(b *testing.B) {
		onMain(func() {
			var sum float64
			b.ReportAllocs()
			for b.Loop() {
				sum += w.CornerRadius() + 1
			}
			if sum == 0 {
				b.Fatal("expected non-zero accumulation")
			}
		})
	})
}

// BenchmarkScreenQueries measures repeated display topology queries from both
// worker goroutines and the main UI thread.
func BenchmarkScreenQueries(b *testing.B) {
	onMain(func() {
		mock.Displays = []driver.Display{
			{
				ID: 1, Label: "Built-in", Primary: true, ScaleFactor: 2,
				Bounds:   driver.Rect{Width: 1440, Height: 900},
				WorkArea: driver.Rect{Y: 25, Width: 1440, Height: 875},
			},
			{
				ID: 2, Label: "External", ScaleFactor: 2,
				Bounds:   driver.Rect{X: 1440, Width: 2560, Height: 1440},
				WorkArea: driver.Rect{X: 1440, Y: 25, Width: 2560, Height: 1415},
			},
		}
		fb.DisplaysChanged()
	})
	b.Cleanup(func() {
		onMain(func() {
			mock.Displays = nil
			fb.DisplaysChanged()
		})
	})

	b.Run("displays/worker", func(b *testing.B) {
		var n int
		b.ReportAllocs()
		for b.Loop() {
			n += len(Screen.Displays())
		}
		if n == 0 {
			b.Fatal("expected displays")
		}
	})

	b.Run("primary/worker", func(b *testing.B) {
		var sum int64
		b.ReportAllocs()
		for b.Loop() {
			sum += Screen.PrimaryDisplay().ID
		}
		if sum == 0 {
			b.Fatal("expected primary display")
		}
	})

	b.Run("primary/main_thread", func(b *testing.B) {
		onMain(func() {
			var sum int64
			b.ReportAllocs()
			for b.Loop() {
				sum += Screen.PrimaryDisplay().ID
			}
			if sum == 0 {
				b.Fatal("expected primary display")
			}
		})
	})

	b.Run("nearest_point/worker", func(b *testing.B) {
		var sum int64
		p := Point{X: 1800, Y: 400}
		b.ReportAllocs()
		for b.Loop() {
			sum += Screen.DisplayNearestPoint(p).ID
		}
		if sum == 0 {
			b.Fatal("expected display")
		}
	})

	b.Run("matching/worker", func(b *testing.B) {
		var sum int64
		r := Rectangle{X: 1300, Y: 100, Width: 600, Height: 400}
		b.ReportAllocs()
		for b.Loop() {
			sum += Screen.DisplayMatching(r).ID
		}
		if sum == 0 {
			b.Fatal("expected display")
		}
	})
}

type benchFrameContent struct {
	conn   *content.Conn
	frames int
}

func (c *benchFrameContent) AttachContent(conn *content.Conn) {
	c.conn = conn
	conn.Event = func(ev driver.SurfaceEvent) driver.EventOutcome {
		if ev.Kind == driver.SurfaceFrame {
			c.frames++
			return driver.OutcomeHandled
		}
		return driver.OutcomeIgnored
	}
}

// BenchmarkMainLoopPostWait measures synchronous worker-to-UI round-trips via
// onMain (wait channel + wakeup overhead on the main event loop).
func BenchmarkMainLoopPostWait(b *testing.B) {
	var ran int
	fn := func() { ran++ }
	b.ReportAllocs()
	for b.Loop() {
		onMain(fn)
	}
	if ran == 0 {
		b.Fatal("expected main callbacks to run")
	}
}

// BenchmarkSurfaceFrameEvent measures main-thread SurfaceFrame dispatch through
// windowHandler.SurfaceEvent at 60-120 Hz.
func BenchmarkSurfaceFrameEvent(b *testing.B) {
	ct := &benchFrameContent{}
	w, err := NewWindow(WindowOptions{Hidden: true, Content: Content{attach: ct.AttachContent}})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(w.Destroy)
	h := &windowHandler{w: w}
	ev := driver.SurfaceEvent{Kind: driver.SurfaceFrame}
	onMain(func() {
		b.ReportAllocs()
		for b.Loop() {
			if !h.SurfaceEvent(ev).Consumed() {
				b.Fatal("expected frame event handled")
			}
		}
	})
	if ct.frames == 0 {
		b.Fatal("expected frames")
	}
}
