package ui_test

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"testing"
	"time"
)

func newOffscreenBenchView(w, h float64, backend string, root func(*ui.Ctx)) (*engine.Runtime, *ui.View) {
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: backend})
	v := ui.NewView(rt, root, ui.ViewOptions{})
	v.Surface().AttachTarget(engine.SurfaceTarget{
		InitialWidth:  w,
		InitialHeight: h,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, Active: true, Focused: true},
	})
	v.Surface().MarkDirty(input.DirtyTree)
	v.Surface().StepFrame(input.SurfaceEvent{Timestamp: 8 * time.Millisecond})
	return rt, v
}

func BenchmarkReactiveColor120Hz(b *testing.B) {
	col := ui.NewState(ui.Hex(0x224488))
	var builds int

	rt, v := newOffscreenBenchView(240, 240, "software", func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			for i := range 20 {
				ui.Key(c, i, func() {
					ui.Box(c).Size(ui.Fixed(40), ui.Fixed(10)).Bg(ui.StateColor(c, col))
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	if builds != 1 {
		b.Fatalf("builds = %d, want 1", builds)
	}
	c0 := ui.Hex(0x224488)
	c1 := ui.Hex(0xcc5522)
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			col.Set(c1)
		} else {
			col.Set(c0)
		}
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 {
		b.Fatalf("expected 0 Go rebuilds during BenchmarkReactiveColor120Hz, got %d", builds)
	}
}

func BenchmarkReactiveSpring100Nodes120Hz(b *testing.B) {
	var builds int
	loopSpec := motion.TweenSpec{
		Duration: 500 * time.Millisecond,
		Repeat:   -1,
		Reverse:  true,
		Bezier:   motion.EaseStandard,
	}

	rt, v := newOffscreenBenchView(320, 240, "software", func(c *ui.Ctx) {
		builds++
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			for i := range 100 {
				ui.Key(c, i, func() {
					tw := ui.Tween(c, 0, 80, loopSpec)
					ui.Box(c).Size(ui.Fixed(20), ui.Fixed(12)).
						Pos(float32(i%10)*24, float32(i/10)*16).
						Translate(tw, ui.Const(0)).
						Bg(ui.Hex(0x336699))
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	if builds != 1 {
		b.Fatalf("builds = %d, want 1", builds)
	}
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 {
		b.Fatalf("expected 0 Go rebuilds during BenchmarkReactiveSpring100Nodes120Hz, got %d", builds)
	}
}

func BenchmarkTextStateLeafPatch(b *testing.B) {
	msg := ui.NewState("tick 0")
	var builds int

	rt, v := newOffscreenBenchView(240, 80, "software", func(c *ui.Ctx) {
		builds++
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.TextState(c, msg, text.Style{Size: 16}).Fg(ui.Hex(0xffffff))
		})
	})
	defer rt.Close()
	defer v.Detach()

	s0, s1 := "tick A", "tick B"
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			msg.Set(s0)
		} else {
			msg.Set(s1)
		}
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 {
		b.Fatalf("expected 0 parent rebuilds during TextState patch, got %d", builds)
	}
}

func BenchmarkSingleScopeRebuild1000Nodes(b *testing.B) {
	toggle := ui.NewState(false)

	rt, v := newOffscreenBenchView(200, 1200, "software", func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			for i := range 998 {
				ui.Key(c, i, func() {
					ui.Box(c).Size(ui.Fixed(10), ui.Fixed(1)).Bg(ui.Hex(0x223344))
				})
			}
			ui.Scope(c, func(c *ui.Ctx) {
				on := toggle.Get(c)
				col := ui.Hex(0x4488cc)
				if on {
					col = ui.Hex(0xcc4422)
				}
				ui.Box(c).Size(ui.Fixed(40), ui.Fixed(20)).Bg(col)
			})
		})
	})
	defer rt.Close()
	defer v.Detach()

	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		toggle.Set(i&1 == 0)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
}

func BenchmarkFullBuildCommit1000Nodes(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		rt, v := newOffscreenBenchView(240, 2400, "software", func(c *ui.Ctx) {
			ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
				for j := range 999 {
					ui.Key(c, j, func() {
						ui.Box(c).Size(ui.Fixed(16), ui.Fixed(2)).Bg(ui.Hex(0x334455))
					})
				}
			})
		})
		v.Detach()
		rt.Close()
	}
}

func BenchmarkFullTreeRebuild1000Nodes(b *testing.B) {
	tick := ui.NewState(0)

	rt, v := newOffscreenBenchView(240, 2400, "software", func(c *ui.Ctx) {
		n := tick.Get(c)
		c0 := ui.Hex(0x334455)
		c1 := ui.Hex(0x446688)
		col := c0
		if n&1 != 0 {
			col = c1
		}
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			for j := range 999 {
				ui.Key(c, j, func() {
					ui.Box(c).Size(ui.Fixed(16), ui.Fixed(2)).Bg(col)
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick.Set(i)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
}

func BenchmarkRelayoutBoundary3000Rows(b *testing.B) {
	rowMsg := ui.NewState("Row 0")
	var builds int

	rt, v := newOffscreenBenchView(320, 400, "software", func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			for i := range 3000 {
				ui.Key(c, i, func() {
					if i == 0 {
						ui.Box(c).Size(ui.Fixed(300), ui.Fixed(20)).RelayoutBoundary().Body(func() {
							ui.TextState(c, rowMsg, text.Style{Size: 12}).Fg(ui.Hex(0xffffff))
						})
					} else {
						ui.Box(c).Size(ui.Fixed(300), ui.Fixed(20))
					}
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	s0, s1 := "Row 0 A", "Row 0 B"
	ts := 16 * time.Millisecond
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			rowMsg.Set(s0)
		} else {
			rowMsg.Set(s1)
		}
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 {
		b.Fatalf("expected 0 parent rebuilds, got %d", builds)
	}
}

func BenchmarkGridLayout100Cells(b *testing.B) {
	tick := ui.NewState(0)

	rt, v := newOffscreenBenchView(400, 300, "software", func(c *ui.Ctx) {
		col := ui.Hex(0x336699)
		if tick.Get(c)&1 != 0 {
			col = ui.Hex(0x4477aa)
		}
		ui.Grid(c).Size(ui.Fill, ui.Fill).RowColGap(4, 4).
			GridCols(ui.TrackFr(1), ui.TrackFr(1), ui.TrackFixed(60), ui.TrackAuto(), ui.TrackMinMax(30, 80)).
			GridAutoRows(ui.TrackFixed(12)).
			Body(func() {
				for i := range 100 {
					ui.Key(c, i, func() {
						ui.Box(c).Bg(col)
					})
				}
			})
	})
	defer rt.Close()
	defer v.Detach()

	ts := 16 * time.Millisecond
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick.Set(i)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
}

func BenchmarkScrollGPUOnly3000Rows(b *testing.B) {
	st := ui.NewScrollState()
	var builds int

	rt, v := newOffscreenBenchView(320, 400, "software", func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).ScrollState(st, ui.ScrollOpts{Axes: ui.ScrollVertical}).Body(func() {
			for i := range 3000 {
				ui.Key(c, i, func() {
					ui.Box(c).Size(ui.Fixed(300), ui.Fixed(20)).Bg(ui.Hex(0x223344))
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	ts := 16 * time.Millisecond
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.ScrollTo(0, float32(i%1000))
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 {
		b.Fatalf("expected 0 Go rebuilds during GPU scroll, got %d", builds)
	}
}
