package ui_test

import (
	"fmt"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"testing"
	"time"
)

var (
	benchNoopClick = func(*ui.InputEvent) {}
	benchRowLabels = func() []string {
		out := make([]string, 3000)
		for i := range out {
			out[i] = fmt.Sprintf("Row %04d - Etch scaling reality check", i)
		}
		return out
	}()
)

func BenchmarkHitMount3000Interactive(b *testing.B) {
	const n = 3000
	show := ui.NewState(false)
	bg := ui.Hex(0x1e293b)

	rt, v := newOffscreenBenchView(1440, 900, "software", func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			if show.Get(c) {
				ui.Key(c, "mount-list", func() {
					for i := range n {
						ui.Key(c, i, func() {
							ui.Box(c).
								Size(ui.Px(300), ui.Px(20)).
								Bg(bg).
								OnClick(benchNoopClick)
						})
					}
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	ts := 16 * time.Millisecond
	hitIdx := v.Surface().Hit()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		show.Set(true)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})

		b.StopTimer()
		if hitIdx.Len() != n {
			b.Fatalf("expected %d hit regions after mount, got %d", n, hitIdx.Len())
		}
		show.Set(false)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
		if hitIdx.Len() != 0 {
			b.Fatalf("expected 0 hit regions after reset unmount, got %d", hitIdx.Len())
		}
		b.StartTimer()
	}
}

func BenchmarkHitUnmount3000Interactive(b *testing.B) {
	const n = 3000
	show := ui.NewState(false)
	bg := ui.Hex(0x1e293b)

	rt, v := newOffscreenBenchView(1440, 900, "software", func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			if show.Get(c) {
				ui.Key(c, "unmount-list", func() {
					for i := range n {
						ui.Key(c, i, func() {
							ui.Box(c).
								Size(ui.Px(300), ui.Px(20)).
								Bg(bg).
								OnClick(benchNoopClick)
						})
					}
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	ts := 16 * time.Millisecond
	hitIdx := v.Surface().Hit()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		show.Set(true)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
		if hitIdx.Len() != n {
			b.Fatalf("expected %d hit regions before unmount, got %d", n, hitIdx.Len())
		}
		b.StartTimer()

		show.Set(false)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})

		b.StopTimer()
		if hitIdx.Len() != 0 {
			b.Fatalf("expected 0 hit regions after unmount, got %d", hitIdx.Len())
		}
		b.StartTimer()
	}
}

func BenchmarkHitMount1ModalIn10kNodes(b *testing.B) {
	const n = 10000
	showModal := ui.NewState(false)
	rootBuilds := 0
	rowBg := ui.Hex(0x1e293b)
	modalBg := ui.Hex(0x334155)

	rt, v := newOffscreenBenchView(1440, 900, "software", func(c *ui.Ctx) {
		rootBuilds++
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
				for i := range n {
					ui.Key(c, i, func() {
						h := ui.Box(c).Size(ui.Px(240), ui.Px(16)).Bg(rowBg)
						if i%10 == 0 {
							h.OnClick(benchNoopClick)
						}
					})
				}
			})
			ui.Scope(c, func(c *ui.Ctx) {
				if showModal.Get(c) {
					ui.Key(c, "modalBtn", func() {
						ui.Box(c).
							Size(ui.Px(200), ui.Px(120)).
							Pos(100, 100).
							Bg(modalBg).
							OnClick(benchNoopClick)
					})
				}
			})
		})
	})
	defer rt.Close()
	defer v.Detach()

	if rootBuilds != 1 {
		b.Fatalf("initial rootBuilds = %d, want 1", rootBuilds)
	}
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		showModal.Set(i&1 == 0)
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if rootBuilds != 1 {
		b.Fatalf("modal toggle caused unexpected root rebuild: %d", rootBuilds)
	}
}

func BenchmarkPaintedTextRow3000ColorTick120Hz(b *testing.B) {
	const n = 3000
	col := ui.NewState(ui.Hex(0x224488))
	builds, layouts := 0, 0
	rowBg := ui.Hex(0x1e293b)
	fg := ui.Hex(0xe2e8f0)

	rt, v := newOffscreenBenchView(1440, 900, "software", func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).OnLayout(func(_, _ geom.RectF) { layouts++ }).Body(func() {
			for i := range n {
				ui.Key(c, i, func() {
					h := ui.Box(c).Size(ui.Px(320), ui.Px(22)).OnClick(benchNoopClick)
					if i == 0 {
						h.Bg(ui.StateColor(c, col))
					} else {
						h.Bg(rowBg)
					}
					h.Body(func() {
						ui.Text(c, benchRowLabels[i], text.Style{Size: 12}).Fg(fg)
					})
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	if builds != 1 || layouts != 1 {
		b.Fatalf("initial builds=%d layouts=%d, want 1,1", builds, layouts)
	}
	if chunks := v.Surface().Scene().Slab().LiveChunks(); chunks < n {
		b.Fatalf("expected >= %d live chunks for painted+text rows, got %d", n, chunks)
	}
	if hits := v.Surface().Hit().Len(); hits < n {
		b.Fatalf("expected >= %d hit regions, got %d", n, hits)
	}

	c0 := ui.Hex(0x224488)
	c1 := ui.Hex(0xcc5522)
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i&1 == 0 {
			col.Set(c1)
		} else {
			col.Set(c0)
		}
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 || layouts != 1 {
		b.Fatalf("color tick triggered rebuild/relayout: builds=%d layouts=%d", builds, layouts)
	}
}

func BenchmarkPaintedRow3000ScrollPointer120Hz(b *testing.B) {
	const n = 3000
	builds, layouts, hovers := 0, 0, 0
	sc := ui.NewScrollState()
	rowBg := ui.Hex(0x1e293b)
	fg := ui.Hex(0xe2e8f0)
	hoverFn := func(bool) { hovers++ }

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).
			Scroll(ui.ScrollOpts{State: sc, Axes: ui.ScrollVertical}).
			OnLayout(func(_, _ geom.RectF) { layouts++ }).
			Body(func() {
				for i := range n {
					ui.Key(c, i, func() {
						ui.Box(c).
							Size(ui.Px(320), ui.Px(24)).
							Bg(rowBg).
							OnHover(hoverFn).
							OnClick(benchNoopClick).
							Body(func() {
								ui.Text(c, benchRowLabels[i], text.Style{Size: 12}).Fg(fg)
							})
					})
				}
			})
	}, uitest.TestViewOptions{Width: 1440, Height: 900, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if builds != 1 || layouts != 1 {
		b.Fatalf("initial builds=%d layouts=%d, want 1,1", builds, layouts)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks < n {
		b.Fatalf("expected >= %d live chunks, got %d", n, chunks)
	}
	if hits := tv.Harness.Surface.Hit().Len(); hits < n {
		b.Fatalf("expected >= %d hit regions, got %d", n, hits)
	}

	scrollEv := input.SurfaceEvent{
		Kind:          input.PointerScroll,
		X:             150,
		Y:             200,
		Precise:       true,
		ScrollPhase:   input.ScrollPhaseChanged,
		RefreshPeriod: 8333333 * time.Nanosecond,
	}
	moveEv := input.SurfaceEvent{Kind: input.PointerMove, X: 150}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if (i/20)&1 == 0 {
			scrollEv.DY = -12
		} else {
			scrollEv.DY = 12
		}
		ts := time.Duration(i+1) * 8 * time.Millisecond
		scrollEv.Timestamp = ts
		moveEv.Y = float64(50 + (i%8)*30)
		moveEv.Timestamp = ts + time.Millisecond
		tv.SendEvent(scrollEv)
		tv.SendEvent(moveEv)
		tv.StepFrame(8 * time.Millisecond)
	}
	b.StopTimer()
	if builds != 1 || layouts != 1 {
		b.Fatalf("scroll+pointer frame triggered rebuild/relayout: builds=%d layouts=%d", builds, layouts)
	}
	if b.N > 0 && hovers == 0 {
		b.Fatal("expected hover transitions during scroll+pointer sweep")
	}
}

func BenchmarkOnLayoutHookWith3000InteractiveNodes(b *testing.B) {
	const n = 3000
	msg := ui.NewState("Header A")
	builds := 0
	onLayoutCalls := 0
	rowBg := ui.Hex(0x1e293b)
	hdrBg := ui.Hex(0x0f172a)
	fg := ui.Hex(0xffffff)

	rt, v := newOffscreenBenchView(1440, 900, "software", func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Box(c).
				Size(ui.Px(300), ui.Px(28)).
				Bg(hdrBg).
				RelayoutBoundary().
				OnLayout(func(_, _ geom.RectF) { onLayoutCalls++ }).
				Body(func() {
					ui.TextState(c, msg, text.Style{Size: 13}).Fg(fg)
				})
			for i := range n {
				ui.Key(c, i, func() {
					ui.Box(c).
						Size(ui.Px(300), ui.Px(20)).
						Bg(rowBg).
						OnClick(benchNoopClick)
				})
			}
		})
	})
	defer rt.Close()
	defer v.Detach()

	s0, s1 := "Header A", "Header B (longer)"
	ts := 16 * time.Millisecond

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i&1 == 0 {
			msg.Set(s1)
		} else {
			msg.Set(s0)
		}
		ts += 8 * time.Millisecond
		v.Surface().StepFrame(input.SurfaceEvent{Timestamp: ts})
	}
	b.StopTimer()
	if builds != 1 || onLayoutCalls == 0 {
		b.Fatalf("unexpected builds=%d onLayoutCalls=%d", builds, onLayoutCalls)
	}
}
