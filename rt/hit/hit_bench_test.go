package hit

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

func BenchmarkHitRemove3000Sequential(b *testing.B) {
	const n = 3000
	vp := geom.RectF{X: 0, Y: 0, W: 1440, H: 900}
	sc := scene.NewScene(nil)
	layer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	plan := sc.Compile(image.Rect(0, 0, 1440, 900), 1, 1)

	regs := make([]Region, n)
	for i := range regs {
		regs[i] = Region{
			NodeID:     uint64(i + 1),
			Layer:      layer,
			Owner:      1,
			Bounds:     geom.RectF{X: 0, Y: float64(i * 24), W: 300, H: 24},
			Flags:      FlagHoverable | FlagPressable,
			HasHandler: true,
		}
	}

	idx := NewIndex()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		idx.Reset()
		for i := range regs {
			idx.Add(regs[i])
		}
		idx.Prepare(plan, vp)
		b.StartTimer()

		for i := range regs {
			idx.Remove(regs[i].NodeID)
		}

		b.StopTimer()
		if idx.Len() != 0 {
			b.Fatalf("expected 0 remaining regions after Remove loop, got %d", idx.Len())
		}
	}
}

func BenchmarkHitScrollPrepare3000(b *testing.B) {
	const n = 3000
	vpRect := image.Rect(0, 0, 1440, 900)
	vp := geom.RectF{X: 0, Y: 0, W: 1440, H: 900}

	sc := scene.NewScene(nil)
	scrollLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: vp,
	})
	compiled := sc.Compile(vpRect, 1, 1)
	plan := *compiled
	plan.Layers = append([]scene.LayerGPU(nil), compiled.Layers...)

	idx := NewIndex()
	for i := range n {
		idx.Add(Region{
			NodeID:     uint64(i + 1),
			Layer:      scrollLayer,
			Owner:      1,
			Bounds:     geom.RectF{X: 0, Y: float64(i * 24), W: 300, H: 24},
			Flags:      FlagHoverable | FlagPressable,
			HasHandler: true,
		})
	}
	idx.Prepare(&plan, vp)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		scrollY := -float32((i % 250) * 12)
		plan.Layers[scrollLayer].Transform = scene.TranslateTransform(0, scrollY)
		plan.LayersVersion++
		r, ok := idx.HitTest(&plan, vp, 150, 200)
		if !ok || r.NodeID == 0 {
			b.Fatalf("expected valid hit at (150, 200) on iter %d (scrollY=%v)", i, scrollY)
		}
	}
}

func BenchmarkHitPanAndSweep5000Regions(b *testing.B) {
	const n = 5000
	vpRect := image.Rect(0, 0, 1440, 900)
	vp := geom.RectF{X: 0, Y: 0, W: 1440, H: 900}

	sc := scene.NewScene(nil)
	scrollLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ZOrder:     1,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: vp,
	})
	overlayLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ZOrder:     2,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: geom.RectF{X: 1120, Y: 0, W: 320, H: 900},
	})
	compiled := sc.Compile(vpRect, 1, 1)
	plan := *compiled
	plan.Layers = append([]scene.LayerGPU(nil), compiled.Layers...)

	idx := NewIndex()
	for i := range n {
		col := i % 5
		row := i / 5
		idx.Add(Region{
			NodeID:     uint64(i + 1),
			Layer:      scrollLayer,
			Owner:      1,
			Bounds:     geom.RectF{X: float64(col * 220), Y: float64(row * 24), W: 200, H: 24},
			Flags:      FlagHoverable | FlagPressable | FlagOpaque,
			HasHandler: true,
		})
	}
	for i := range 8 {
		idx.Add(Region{
			NodeID: uint64(10000 + i),
			Layer:  overlayLayer,
			Owner:  2,
			Bounds: geom.RectF{X: 1140, Y: float64(20 + i*40), W: 260, H: 32},
			Flags:  FlagHoverable | FlagOpaque,
		})
	}

	// Warm up Prepare + lazy spatial grid build + mergeStreams capacity.
	idx.Prepare(&plan, vp)
	_, _ = idx.HitTest(&plan, vp, 100, 100)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		scrollY := -float32((i % 800) * 18)
		plan.Layers[scrollLayer].Transform = scene.TranslateTransform(0, scrollY)
		plan.LayersVersion++
		px := float32(100 + (i%5)*220)
		py := float32(10 + (i%30)*24)
		r, ok := idx.HitTest(&plan, vp, px, py)
		if !ok || r.NodeID == 0 {
			b.Fatalf("expected valid hit at (%v, %v) on iter %d (scrollY=%v)", px, py, i, scrollY)
		}
	}
}
