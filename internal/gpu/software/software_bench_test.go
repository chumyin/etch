package software

import (
	"image"
	"testing"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/scene"
)

func buildBenchScene1080p() (*scene.Scene, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 512, MaxPages: 4})
	gSlot, _ := maskAtlas.Alloc(12, 16, 1)
	pix := make([]byte, 12*16)
	for i := range pix {
		pix[i] = 220
	}
	maskAtlas.Put(gSlot, pix, 12)

	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.94, 0.98, 1}})
	pCard, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.16, 0.19, 0.24, 1}})

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	prims := make([]scene.Primitive, 0, 122)
	prims = append(prims, scene.InlineRectPrimitive(0, 0, 0, 1920, 1080, [4]float32{}, 0, scene.PackRGBA8(18, 20, 26, 255)))
	for i := range 60 {
		x := float32(20 + (i%10)*185)
		y := float32(20 + (i/10)*170)
		prims = append(prims,
			scene.RectPrimitive(0, x, y, 170, 140, [4]float32{8, 8, 8, 8}, 0, pCard, 0),
			scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), x+16, y+18, 12, 16, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk),
		)
	}
	sc.AllocChunk(0, 0, prims)
	return sc, gpu.Resources{MaskAtlas: maskAtlas}
}

func BenchmarkSoftwareRenderFull1080p(b *testing.B) {
	sc, res := buildBenchScene1080p()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	r := NewRenderer(1920, 1080, 1)
	defer r.Destroy()

	_, _ = r.Render(plan, res)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.Render(plan, res); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSoftwareRenderPartialDamage(b *testing.B) {
	sc, res := buildBenchScene1080p()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	host := &zeroAllocHost{}
	r := NewHostRenderer(host)
	r.Resize(1920, 1080, 1)
	defer r.Destroy()

	_, _ = r.Render(plan, res)
	_ = r.Present()

	partial := *plan
	partial.FullDamage = false
	partial.BufferAge = 1
	partial.DamageRects = []image.Rectangle{image.Rect(20, 20, 120, 64)}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r.Render(&partial, res)
		_ = r.Present()
	}
}

func BenchmarkSoftwareBackdropBlur(b *testing.B) {
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 512, 512, [4]float32{}, 0, scene.PackRGBA8(20, 40, 80, 255)),
		scene.InlineRectPrimitive(0, 64, 64, 240, 128, [4]float32{}, 0, scene.PackRGBA8(220, 80, 60, 255)),
		scene.BackdropBlurPrimitive(0, 96, 96, 256, 128, [4]float32{12, 12, 12, 12}, 10),
	})
	plan := sc.Compile(image.Rect(0, 0, 512, 512), 1, 0)
	r := NewRenderer(512, 512, 1)
	defer r.Destroy()
	_, _ = r.Render(plan, gpu.Resources{})

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r.Render(plan, gpu.Resources{})
	}
}
