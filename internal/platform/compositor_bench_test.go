package platform

import "testing"

func makeBenchLayers(n int) []CompositorLayer {
	out := make([]CompositorLayer, n)
	for i := range n {
		out[i] = CompositorLayer{
			ID:         uint32(i + 1),
			Kind:       CompositorNativeView,
			Flags:      CompositorFlagClipped | CompositorFlagInteractive,
			ZOrder:     int32(i),
			Opacity:    1,
			ClipRadius: 8,
			Rect:       RectF{X: float64(i * 40), Y: 0, W: 120, H: 80},
			Clip:       RectF{X: 0, Y: 0, W: 1280, H: 800},
			Handle:     uintptr(0x1000 + i),
		}
	}
	return out
}

func BenchmarkCompositorDiff(b *testing.B) {
	b.Run("unchanged_8", func(b *testing.B) {
		var st CompositorState
		layers := makeBenchLayers(8)
		st.Sync(layers)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if st.Sync(layers) {
				b.Fatal("unexpected change")
			}
		}
	})
	b.Run("changed_1_of_8", func(b *testing.B) {
		var st CompositorState
		layers := makeBenchLayers(8)
		st.Sync(layers)
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			layers[3].Rect.X = float64(i & 255)
			if !st.Sync(layers) {
				b.Fatal("expected change")
			}
		}
	})
}
