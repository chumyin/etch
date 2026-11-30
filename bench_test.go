package etch

import (
	"fmt"
	"testing"

	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/fake"
	"github.com/ekesti/etch/internal/platform"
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

// BenchmarkWindowQueries measures main-thread native property getters routed
// through window.get and onMainValue.
func BenchmarkWindowQueries(b *testing.B) {
	w := NewWindow(WindowOptions{Title: "Etch Window", Hidden: true})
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

// BenchmarkThemeQueries measures repeated Theme.IsDark and Theme.Preferences
// reads from both worker goroutines and the main UI thread.
func BenchmarkThemeQueries(b *testing.B) {
	onMain(func() {
		fb.SetPreferences(platform.Preferences{
			Accent:    platform.Color{R: 10, G: 132, B: 255, A: 255},
			TextScale: 1.25,
		})
	})
	b.Cleanup(func() { onMain(func() { fb.SetPreferences(platform.Preferences{}) }) })
	// Prime lazy preference read before steady-state measurement.
	_ = Theme.Preferences()

	b.Run("is_dark/worker", func(b *testing.B) {
		var count int
		b.ReportAllocs()
		for b.Loop() {
			if !Theme.IsDark() {
				count++
			}
		}
		if count == 0 {
			b.Fatal("expected light theme")
		}
	})

	b.Run("is_dark/main_thread", func(b *testing.B) {
		onMain(func() {
			var count int
			b.ReportAllocs()
			for b.Loop() {
				if !Theme.IsDark() {
					count++
				}
			}
			if count == 0 {
				b.Fatal("expected light theme")
			}
		})
	})

	b.Run("preferences/worker", func(b *testing.B) {
		var sum float64
		b.ReportAllocs()
		for b.Loop() {
			sum += Theme.Preferences().TextScale
		}
		if sum == 0 {
			b.Fatal("expected non-zero text scale")
		}
	})

	b.Run("preferences/main_thread", func(b *testing.B) {
		onMain(func() {
			var sum float64
			b.ReportAllocs()
			for b.Loop() {
				sum += Theme.Preferences().TextScale
			}
			if sum == 0 {
				b.Fatal("expected non-zero text scale")
			}
		})
	})
}

// BenchmarkScreenQueries measures repeated display topology queries from both
// worker goroutines and the main UI thread.
func BenchmarkScreenQueries(b *testing.B) {
	onMain(func() {
		fake.Displays = []platform.Display{
			{
				ID: 1, Label: "Built-in", Primary: true, ScaleFactor: 2,
				Bounds:   platform.Rect{Width: 1440, Height: 900},
				WorkArea: platform.Rect{Y: 25, Width: 1440, Height: 875},
			},
			{
				ID: 2, Label: "External", ScaleFactor: 2,
				Bounds:   platform.Rect{X: 1440, Width: 2560, Height: 1440},
				WorkArea: platform.Rect{X: 1440, Y: 25, Width: 2560, Height: 1415},
			},
		}
		fb.DisplaysChanged()
	})
	b.Cleanup(func() {
		onMain(func() {
			fake.Displays = nil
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
	conn.Event = func(ev platform.SurfaceEvent) platform.EventOutcome {
		if ev.Kind == platform.SurfaceFrame {
			c.frames++
			return platform.OutcomeHandled
		}
		return platform.OutcomeIgnored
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
	w := NewWindow(WindowOptions{Hidden: true, Content: ct})
	b.Cleanup(w.Destroy)
	h := &windowHandler{w: w}
	ev := platform.SurfaceEvent{Kind: platform.SurfaceFrame}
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

// BenchmarkPopupMenu measures context-menu snapshot and click-ID registration cost
// for Conn.PopupMenu on an 8-item menu with colors and a submenu.
func BenchmarkPopupMenu(b *testing.B) {
	badge := platform.Color{R: 59, G: 130, B: 246, A: 255}
	swatch := platform.Color{R: 16, G: 185, B: 129, A: 255}
	pm := &platform.Menu{
		Items: []*platform.MenuItem{
			{ID: 1, Label: "Cut", Accelerator: "Cmd+X", Enabled: true, Visible: true},
			{ID: 2, Label: "Copy", Accelerator: "Cmd+C", Enabled: true, Visible: true},
			{ID: 3, Label: "Paste", Accelerator: "Cmd+V", Enabled: true, Visible: true},
			{Type: platform.MenuItemSeparator, Visible: true},
			{ID: 4, Label: "Badge Item", Badge: "3", BadgeColor: &badge, Swatch: &swatch, Enabled: true, Visible: true},
			{
				ID: 5, Label: "More", Type: platform.MenuItemSubmenu, Enabled: true, Visible: true,
				Submenu: &platform.Menu{
					Items: []*platform.MenuItem{
						{ID: 6, Label: "Inspect", Enabled: true, Visible: true},
						{ID: 7, Label: "Reload", Enabled: true, Visible: true},
					},
				},
			},
		},
	}
	var picked int
	chosen := func(id int) { picked += id }
	var count int
	b.ReportAllocs()
	for b.Loop() {
		snap := snapshotPopupMenu(pm, chosen)
		count += len(snap.Items)
	}
	if count == 0 {
		b.Fatal("expected popup menu items")
	}
	_ = picked
}
