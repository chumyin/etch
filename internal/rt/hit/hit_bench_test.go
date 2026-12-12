package hit

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/input"
)

func makeBench50K() (*Index, []scene.TransformGPU, []scene.ClipNode, geom.RectF) {
	idx := NewIndex()
	vp := geom.RectF{X: 0, Y: 0, W: 1920, H: 1080}
	regions := make([]Region, 50_000)
	for i := range regions {
		col, row := i%250, i/250
		regions[i] = Region{
			NodeID: uint64(i + 1), Gen: 1, XFIdx: 0, ClipIdx: 0,
			Bounds:    geom.RectF{X: float64(col * 32), Y: float64(row * 24), W: 28, H: 20},
			Flags:     FlagHoverable | FlagOpaque,
			ZOrder:    int32(i),
			ScrollChY: 1,
		}
	}
	idx.Load(regions)
	xforms := []scene.TransformGPU{scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, 1, false)}
	clips := []scene.ClipNode{{Rect: [4]float32{0, 0, 1920, 1080}, ParentIdx: -1, XFIdx: 0}}
	// Warm up lazy spatial grid before pan benchmark.
	idx.TopHit(500, 500, xforms, clips, vp)
	return idx, xforms, clips, vp
}

func BenchmarkHitTestPan50K(b *testing.B) {
	idx, xforms, clips, vp := makeBench50K()
	var dst [8]Region
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		tx := -float32((i * 13) % 4000)
		ty := -float32((i * 7) % 2000)
		xforms[0] = scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, tx, ty}, 1, false)
		_ = idx.HitTest(640, 480, xforms, clips, vp, dst[:0])
	}
}

func BenchmarkTopHitPan50K(b *testing.B) {
	idx, xforms, clips, vp := makeBench50K()
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		tx := -float32((i * 13) % 4000)
		ty := -float32((i * 7) % 2000)
		xforms[0] = scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, tx, ty}, 1, false)
		_, _ = idx.TopHit(640, 480, xforms, clips, vp)
	}
}

func BenchmarkRouterHoverPan50K(b *testing.B) {
	idx, xforms, clips, vp := makeBench50K()
	router := NewRouter()
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		x := float64(100 + (i*17)%1600)
		y := float64(100 + (i*11)%800)
		_ = router.Handle(input.SurfaceEvent{Kind: input.PointerMove, X: x, Y: y}, idx, xforms, clips, vp)
	}
}

func BenchmarkLoad1K(b *testing.B) {
	idx := NewIndex()
	regions := make([]Region, 1000)
	for i := range regions {
		regions[i] = Region{
			NodeID: uint64(i + 1), Gen: 1, ClipIdx: -1,
			Bounds: geom.RectF{X: float64((i % 50) * 20), Y: float64((i / 50) * 20), W: 18, H: 18},
			Flags:  FlagHoverable | FlagPressable, ZOrder: int32(i),
		}
	}
	idx.Load(regions)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		idx.Load(regions)
	}
}
