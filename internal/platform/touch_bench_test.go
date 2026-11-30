package platform

import "testing"

// BenchmarkTouchGesture measures allocation-free production touch state
// transitions over realistic single-finger, two-finger pinch, and tap sequences.
func BenchmarkTouchGesture(b *testing.B) {
	b.Run("scroll_60hz", func(b *testing.B) {
		var g TouchGesture
		var totalDX, totalDY float64
		var count int
		b.ReportAllocs()
		for b.Loop() {
			g.Begin(1, 200, 300, 1000)
			for i := 1; i <= 60; i++ {
				evs := g.Move(1, 200, 300-float64(i)*3)
				for _, ev := range evs {
					totalDX += ev.DX
					totalDY += ev.DY
					count++
				}
			}
			for _, ev := range g.End(1, 200, 120, 2000, false) {
				count += int(ev.Kind)
			}
		}
		if count == 0 || totalDY <= 0 {
			b.Fatalf("unexpected accumulation: count=%d dx=%v dy=%v", count, totalDX, totalDY)
		}
	})

	b.Run("pinch_2finger", func(b *testing.B) {
		var g TouchGesture
		var scaleSum float64
		var events int
		b.ReportAllocs()
		for b.Loop() {
			g.Begin(1, 180, 300, 1000)
			g.Begin(2, 260, 300, 1008)
			for i := 1; i <= 30; i++ {
				d := float64(i) * 2
				for _, ev := range g.Move(1, 180-d, 300-d) {
					scaleSum += ev.Scale
					events++
				}
				for _, ev := range g.Move(2, 260+d, 300+d) {
					scaleSum += ev.Scale
					events++
				}
			}
			for _, ev := range g.End(2, 320, 360, 1500, false) {
				events += int(ev.Kind)
			}
			for _, ev := range g.End(1, 120, 240, 1508, false) {
				events += int(ev.Kind)
			}
		}
		if events == 0 || scaleSum <= 0 {
			b.Fatalf("unexpected pinch results: events=%d scaleSum=%v", events, scaleSum)
		}
	})

	b.Run("tap", func(b *testing.B) {
		var g TouchGesture
		var events int
		b.ReportAllocs()
		for b.Loop() {
			g.Begin(1, 120, 180, 100)
			_ = g.Move(1, 122, 181)
			events += len(g.End(1, 122, 181, 160, false))
		}
		if events == 0 {
			b.Fatal("expected tap events")
		}
	})
}
