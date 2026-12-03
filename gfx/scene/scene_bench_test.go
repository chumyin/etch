package scene

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func build5000QuadScene(chunks int, primsPerChunk int) (*Scene, []ChunkID, LayerID, [4]ParamID) {
	sc := NewScene(nil)
	var params [4]ParamID
	for i := range params {
		params[i], _ = sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2 * float32(i+1), 0.4, 0.8, 1}})
	}
	listLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerSnapOnSettle | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 1280, H: 800},
	})
	ids := make([]ChunkID, chunks)
	row := make([]Primitive, primsPerChunk)
	for c := range chunks {
		pid := params[c%len(params)]
		y := float32((c * 24) % 800)
		for p := range primsPerChunk {
			x := float32(p*18 + (c%4)*8)
			row[p] = RectPrimitive(listLayer, x, y, 16, 18, [4]float32{4, 4, 4, 4}, 0, pid, 0)
		}
		ids[c] = sc.AllocChunk(listLayer, int32(c), row)
	}
	vp := image.Rect(0, 0, 2560, 1600)
	_ = sc.Compile(vp, 2, 1)
	_ = sc.Compile(vp, 2, 2)
	return sc, ids, listLayer, params
}

func BenchmarkIdleCompile(b *testing.B) {
	// 500 chunks * 10 quads = 5,000 quads.
	sc, _, _, _ := build5000QuadScene(500, 10)
	vp := image.Rect(0, 0, 2560, 1600)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		plan := sc.Compile(vp, 2, 2)
		if plan.Stats.BatchCount == 0 {
			b.Fatal("empty plan")
		}
	}
}

func BenchmarkSlabPartialPatch(b *testing.B) {
	// 313 chunks * 16 quads = 5,008 quads.
	sc, ids, layer, params := build5000QuadScene(313, 16)
	target := ids[150]
	var patch [16]Primitive
	for i := range patch {
		patch[i] = RectPrimitive(layer, float32(i*18), 360, 16, 18, [4]float32{4, 4, 4, 4}, 0, params[1], 0)
	}
	var uploadBytes float64
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		patch[0].Bounds[0] = float32(i & 31)
		if !sc.UpdateChunk(target, patch[:]) {
			b.Fatal("UpdateChunk failed")
		}
		ranges := sc.Slab().DrainDirtyRanges()
		sc.Slab().ClearDirty()
		for _, r := range ranges {
			uploadBytes += float64(r.Count) * 64
		}
	}
	b.ReportMetric(uploadBytes/float64(b.N), "upload-B/op")
}

func BenchmarkParamTableUpdate(b *testing.B) {
	sc, _, _, params := build5000QuadScene(500, 10)
	vp := image.Rect(0, 0, 2560, 1600)
	var uploadBytes float64
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		v := float32(i&255) / 255.0
		sc.Params().SetColor(params[1], [4]float32{v, 0.6, 0.9, 1})
		plan := sc.Compile(vp, 2, 2)
		if len(plan.SlabDirty) != 0 {
			b.Fatalf("unexpected slab dirty ranges: %d", len(plan.SlabDirty))
		}
		uploadBytes += float64(plan.Stats.DirtyParams) * 32
	}
	b.ReportMetric(uploadBytes/float64(b.N), "upload-B/op")
}

func BenchmarkLayerTransformOnly(b *testing.B) {
	sc, _, layer, _ := build5000QuadScene(500, 10)
	vp := image.Rect(0, 0, 2560, 1600)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		sc.Layers().SetTransform(layer, TranslateTransform(0, float32(i&63)))
		plan := sc.Compile(vp, 2, 2)
		if plan.Stats.DirtyPrimitives != 0 {
			b.Fatalf("expected 0 dirty primitives on scroll, got %d", plan.Stats.DirtyPrimitives)
		}
	}
}

func BenchmarkChunkPartialEdit(b *testing.B) {
	// 625 chunks * 8 quads = 5,000 quads; edit 1 chunk + full Compile(bufferAge=2).
	sc, ids, layer, params := build5000QuadScene(625, 8)
	target := ids[300]
	vp := image.Rect(0, 0, 2560, 1600)
	var uploadBytes, damageRects float64
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		p := GlyphPrimitive(layer, AtlasMask, 0, float32(10+(i&63)), 240, 12, 16, 4, 4, 12, 16, PrimFlagSnapText, params[2])
		if !sc.PatchPrimitive(target, 0, p) {
			b.Fatal("PatchPrimitive failed")
		}
		plan := sc.Compile(vp, 2, 2)
		uploadBytes += float64(plan.Stats.DirtyPrimitives) * 64
		damageRects += float64(plan.Stats.DamageRectCount)
	}
	b.ReportMetric(uploadBytes/float64(b.N), "upload-B/op")
	b.ReportMetric(damageRects/float64(b.N), "damage-rects/op")
}

func BenchmarkCompactBuild(b *testing.B) {
	b.Run("rows_500", func(b *testing.B) {
		var row [4]Primitive
		for i := range row {
			row[i] = RectPrimitive(0, float32(i*40), 0, 36, 20, [4]float32{4, 4, 4, 4}, 0, 1, 0)
		}
		var slabKiB float64
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			sc := NewScene(nil)
			for r := range 500 {
				row[0].Bounds[1] = float32(r * 24)
				sc.AllocChunk(0, int32(r), row[:])
			}
			plan := sc.Compile(image.Rect(0, 0, 1280, 800), 1, 1)
			slabKiB = float64(len(plan.Primitives)*64) / 1024
		}
		b.ReportMetric(64, "B/inst")
		b.ReportMetric(slabKiB, "slab-KiB/op")
	})

	b.Run("cards_500", func(b *testing.B) {
		var card [8]Primitive
		card[0] = ShadowPrimitive(0, 0, 0, 220, 140, [4]float32{12, 12, 12, 12}, 8, 0, 1)
		card[1] = RectPrimitive(0, 0, 0, 220, 140, [4]float32{12, 12, 12, 12}, 1, 1, 2)
		for i := 2; i < 8; i++ {
			card[i] = GlyphPrimitive(0, AtlasMask, 0, float32(12+i*14), 24, 10, 14, 0, 0, 10, 14, PrimFlagSnapText, 1)
		}
		var slabKiB float64
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			sc := NewScene(nil)
			for c := range 500 {
				sc.AllocChunk(0, int32(c), card[:])
			}
			plan := sc.Compile(image.Rect(0, 0, 1600, 1000), 1, 1)
			slabKiB = float64(len(plan.Primitives)*64) / 1024
		}
		b.ReportMetric(64, "B/inst")
		b.ReportMetric(slabKiB, "slab-KiB/op")
	})

	b.Run("glyphs_5000", func(b *testing.B) {
		var word [25]Primitive
		for i := range word {
			word[i] = GlyphPrimitive(0, AtlasMask, 0, float32(i*10), 0, 9, 14, float32(i*10), 0, 9, 14, PrimFlagSnapText, 1)
		}
		var slabKiB float64
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			sc := NewScene(nil)
			for c := range 200 {
				sc.AllocChunk(0, int32(c), word[:])
			}
			plan := sc.Compile(image.Rect(0, 0, 1600, 1000), 2, 1)
			slabKiB = float64(len(plan.Primitives)*64) / 1024
		}
		b.ReportMetric(64, "B/inst")
		b.ReportMetric(slabKiB, "slab-KiB/op")
	})
}

func build5000RealisticChunksScene() (*Scene, []ChunkID, LayerID, ParamID) {
	sc := NewScene(nil)
	dynParam, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.5, 0.9, 1}})
	listLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerSnapOnSettle | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 1440, H: 900},
	})
	const numChunks = 5000
	ids := make([]ChunkID, numChunks)
	var row [2]Primitive
	for c := range numChunks {
		y := float32((c * 24) % 860)
		if c == 0 {
			row[0] = RectPrimitive(listLayer, 16, 12, 240, 20, [4]float32{4, 4, 4, 4}, 0, dynParam, 0)
			row[1] = InlineRectPrimitive(listLayer, 24, 14, 120, 12, [4]float32{}, 0, PackRGBA8(226, 232, 240, 255))
		} else {
			col := PackRGBA8(uint8(30+(c&63)), 41, 59, 255)
			row[0] = InlineRectPrimitive(listLayer, 16, y, 280, 20, [4]float32{4, 4, 4, 4}, 0, col)
			row[1] = InlineRectPrimitive(listLayer, 24, y+4, 140, 12, [4]float32{}, 0, PackRGBA8(226, 232, 240, 255))
		}
		ids[c] = sc.AllocChunk(listLayer, int32(c), row[:])
	}
	vp := image.Rect(0, 0, 1440, 900)
	_ = sc.Compile(vp, 1, 1)
	_ = sc.Compile(vp, 1, 2)
	return sc, ids, listLayer, dynParam
}

func BenchmarkSceneSingleParamTick5000Chunks(b *testing.B) {
	sc, _, _, dynParam := build5000RealisticChunksScene()
	vp := image.Rect(0, 0, 1440, 900)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		v := float32(i&255) / 255.0
		sc.Params().SetColor(dynParam, [4]float32{v, 0.5, 0.8, 1})
		plan := sc.Compile(vp, 1, 2)
		if len(plan.DamageRects) == 0 || plan.Stats.DirtyParams != 1 || len(plan.SlabDirty) != 0 {
			b.Fatalf("unexpected compile stats: dmg=%d params=%d slabDirty=%d",
				len(plan.DamageRects), plan.Stats.DirtyParams, len(plan.SlabDirty))
		}
	}
}

func BenchmarkSceneSingleChunkEdit5000Chunks(b *testing.B) {
	sc, ids, layer, dynParam := build5000RealisticChunksScene()
	target := ids[0]
	vp := image.Rect(0, 0, 1440, 900)
	var patch [2]Primitive
	patch[0] = RectPrimitive(layer, 16, 12, 240, 20, [4]float32{4, 4, 4, 4}, 0, dynParam, 0)
	patch[1] = InlineRectPrimitive(layer, 24, 14, 120, 12, [4]float32{}, 0, PackRGBA8(226, 232, 240, 255))

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		patch[0].Bounds[0] = float32(16 + (i & 31))
		if !sc.UpdateChunk(target, patch[:]) {
			b.Fatal("UpdateChunk failed")
		}
		plan := sc.Compile(vp, 1, 2)
		if len(plan.DamageRects) == 0 || plan.Stats.DirtyPrimitives != 2 {
			b.Fatalf("unexpected chunk edit compile: dmg=%d dirtyPrims=%d",
				len(plan.DamageRects), plan.Stats.DirtyPrimitives)
		}
	}
}

func BenchmarkDamageBufferAge(b *testing.B) {
	vp := image.Rect(0, 0, 2560, 1600)
	blur := []BlurRegion{{Bounds: image.Rect(0, 0, 480, 1600), Radius: 12}}
	b.Run("age_1", func(b *testing.B) {
		dt := NewDamageTracker()
		dt.SetViewport(vp)
		dt.CommitFrame()
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			x := (i * 37) % 1800
			dt.AddPixelRect(image.Rect(x, 120, x+120, 160))
			dt.AddPixelRect(image.Rect(x+40, 200, x+160, 240))
			dt.CommitFrame()
			_, _ = dt.DamageForBufferAge(1)
		}
	})
	b.Run("age_3", func(b *testing.B) {
		dt := NewDamageTracker()
		dt.SetViewport(vp)
		for range 3 {
			dt.AddPixelRect(image.Rect(100, 100, 200, 140))
			dt.CommitFrame()
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			x := (i * 53) % 1800
			dt.AddPixelRect(image.Rect(x, 100, x+80, 140))
			dt.CommitFrame()
			_, _ = dt.DamageForBufferAge(3)
		}
	})
	b.Run("blur_bleed", func(b *testing.B) {
		dt := NewDamageTracker()
		dt.SetViewport(vp)
		dt.CommitFrame()
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			y := 100 + (i*29)%1200
			dt.AddPixelRect(image.Rect(40, y, 240, y+32))
			dt.ExpandForBlur(blur)
			dt.CommitFrame()
			_, _ = dt.DamageForBufferAge(2)
		}
	})
}

func BenchmarkScenePan50kChunksWithBlur(b *testing.B) {
	sc := NewScene(nil)
	scrollLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerInMotion | LayerClipRect,
		ZOrder:     1,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 1440, H: 900},
	})
	blurLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		ZOrder:     2,
		Opacity:    0.9,
		BlurRadius: 12,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 320, H: 900},
	})

	const numChunks = 50000
	var row [2]Primitive
	for c := range numChunks {
		y := float32(c * 24)
		col := PackRGBA8(uint8(30+(c&63)), 41, 59, 255)
		row[0] = InlineRectPrimitive(scrollLayer, 340, y, 600, 20, [4]float32{4, 4, 4, 4}, 0, col)
		row[1] = InlineRectPrimitive(scrollLayer, 352, y+4, 240, 12, [4]float32{}, 0, PackRGBA8(226, 232, 240, 255))
		sc.AllocChunk(scrollLayer, int32(c), row[:])
	}
	sc.AllocChunk(blurLayer, 0, []Primitive{
		BackdropBlurPrimitive(blurLayer, 0, 0, 320, 900, [4]float32{}, 12),
	})

	vp := image.Rect(0, 0, 1440, 900)
	// Warm up initial compile + spatial grid + steady-state scratch capacities.
	_ = sc.Compile(vp, 1, 1)
	for i := range 8 {
		sc.Layers().SetTransform(scrollLayer, TranslateTransform(0, -float32(i*12+1)))
		_ = sc.Compile(vp, 1, 2)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		dy := -float32(((i + 1) * 16) % 1000000)
		sc.Layers().SetTransform(scrollLayer, TranslateTransform(0, dy))
		plan := sc.Compile(vp, 1, 2)
		if plan.Stats.DirtyPrimitives != 0 || len(plan.Passes) == 0 {
			b.Fatalf("unexpected compile state: dirtyPrims=%d passes=%d", plan.Stats.DirtyPrimitives, len(plan.Passes))
		}
	}
}
