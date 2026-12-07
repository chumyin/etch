package ui_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func BenchmarkSharedPillSwitch(b *testing.B) {
	tab := ui.NewState(0)
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		cur := tab.Get(c)
		ui.Row(c).Size(ui.Px(600), ui.Px(44)).Body(func() {
			for i := range 6 {
				ui.Key(c, i, func() {
					ui.Box(c).Size(ui.Px(100), ui.Px(44)).Body(func() {
						if i == cur {
							ui.Key(c, "pill", func() {
								ui.Box(c).
									Pos(8, 8).
									Size(ui.Px(84), ui.Px(28)).
									Radius(14).
									Bg(ui.RGBA(0.2, 0.5, 1, 1)).
									Shared("nav-pill")
							})
						}
					})
				})
			}
		})
	}, uitest.TestViewOptions{Width: 640, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tab.Set((i + 1) % 6)
		tv.StepFrame(16 * time.Millisecond)
		for range 8 {
			tv.StepFrame(16 * time.Millisecond)
		}
		tv.Settle(180)
	}
}

func BenchmarkSharedPortalHeroMorph(b *testing.B) {
	open := ui.NewState(false)
	scroll := ui.NewScrollState()
	spec := motion.TransitionSpec{Duration: 220 * time.Millisecond, Bezier: motion.EaseStandard}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Col(c).Size(ui.Px(320), ui.Px(240)).ScrollState(scroll, ui.ScrollOpts{}).Body(func() {
				for i := range 12 {
					ui.Key(c, i, func() {
						ui.Box(c).
							Size(ui.Px(120), ui.Px(64)).
							Radius(10).
							Bg(ui.RGBA(0.2, 0.3, 0.4, 1)).
							Shared("item-" + strconv.Itoa(i))
					})
				}
			})
			ui.Presence(c, open.Get(c), spec, func(c *ui.Ctx, _ ui.PresenceState) {
				ui.Portal(c, ui.PortalOpts{}).Size(ui.Fill, ui.Fill).Body(func() {
					ui.Box(c).
						Pos(80, 40).
						Size(ui.Px(360), ui.Px(260)).
						Radius(24).
						Bg(ui.RGBA(0.2, 0.3, 0.4, 1)).
						Shared("item-2").
						Body(func() {
							ui.Box(c).Size(ui.Px(60), ui.Px(24)).Bg(ui.RGBA(1, 1, 1, 1))
						})
				})
			})
		})
	}, uitest.TestViewOptions{Width: 640, Height: 480, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		open.Set(true)
		tv.StepFrame(16 * time.Millisecond)
		tv.StepFrame(16 * time.Millisecond)
		open.Set(false)
		tv.Settle(180)
	}
}

func BenchmarkLayoutTransitionForReorder200(b *testing.B) {
	flipped := ui.NewState(false)
	forward := make([]int, 200)
	reversed := make([]int, 200)
	for i := range forward {
		forward[i] = i
		reversed[199-i] = i
	}

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		items := forward
		if flipped.Get(c) {
			items = reversed
		}
		ui.Col(c).Size(ui.Px(320), ui.Fill).Body(func() {
			ui.For(c, items, func(v int) int { return v }, func(c *ui.Ctx, v int) {
				ui.Box(c).Size(ui.Px(300), ui.Px(20)).Bg(ui.RGBA(0.15, 0.2, 0.28, 1)).LayoutTransition()
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 800, Scale: 1, Backend: "software"})
	if err != nil {
		b.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		flipped.Set(i&1 == 0)
		tv.StepFrame(16 * time.Millisecond)
		tv.StepFrame(16 * time.Millisecond)
		tv.Settle(180)
	}
}
