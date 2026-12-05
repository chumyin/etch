package gpu

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/scene"
)

func BenchmarkImageCacheGet(b *testing.B) {
	c := NewImageCache(8 * 1024 * 1024)
	pix := make([]byte, 16*16*4)
	for id := uint16(1); id <= 64; id++ {
		c.Put(id, 16, 16, 64, FormatRGBA8Premul, pix)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := uint16(i&63) + 1
		if _, ok := c.Get(id, uint64(i)); !ok {
			b.Fatalf("missing id %d", id)
		}
	}
}

func BenchmarkImageCachePut(b *testing.B) {
	c := NewImageCache(8 * 1024 * 1024)
	pix := make([]byte, 16*16*4)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id := uint16(i&63) + 1
		c.Put(id, 16, 16, 64, FormatRGBA8Premul, pix)
	}
}

func buildStreamBenchScene1000() (*scene.Scene, scene.ChunkID, Resources) {
	mask := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 512, MaxPages: 4})
	slot, _ := mask.Alloc(10, 14, 1)
	glyph := make([]byte, 10*14)
	for i := range glyph {
		glyph[i] = 200
	}
	mask.Put(slot, glyph, 10)

	imgs := NewImageCache(1024 * 1024)
	imgPix := make([]byte, 16*16*4)
	imgs.Put(1, 16, 16, 64, FormatRGBA8Premul, imgPix)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	prims := make([]scene.Primitive, 1000)
	for i := range prims {
		x := float32((i%40)*45 + 10)
		y := float32((i/40)*40 + 10)
		if i%5 == 0 {
			p := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot.Page), x, y, 10, 14, float32(slot.X), float32(slot.Y), float32(slot.W), float32(slot.H), scene.PrimFlagInlineColor, 0)
			p.InlineColor = scene.PackRGBA8(220, 230, 240, 255)
			prims[i] = p
		} else {
			prims[i] = scene.InlineRectPrimitive(0, x, y, 38, 28, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(uint8(40+(i&127)), 90, 180, 255))
		}
	}
	chunk := sc.AllocChunk(0, 0, prims)
	return sc, chunk, Resources{MaskAtlas: mask, Images: imgs}
}

func newMirrorResources() Resources {
	return Resources{
		MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 512, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 512, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 256, MaxPageSize: 512, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		Images:     NewImageCache(1024 * 1024),
	}
}

func BenchmarkStreamEncodeFull1000Prims(b *testing.B) {
	sc, _, srcRes := buildStreamBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	var w StreamWriter
	var buf []byte
	var err error
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf, err = w.EncodeFrame(buf[:0], plan, srcRes, true)
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(buf)), "bytes/frame")
}

func BenchmarkStreamEncodeSteady1000Prims(b *testing.B) {
	sc, _, srcRes := buildStreamBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	var w StreamWriter
	buf, err := w.EncodeFrame(nil, plan, srcRes, true)
	if err != nil {
		b.Fatal(err)
	}
	steady := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 1)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf, err = w.EncodeFrame(buf[:0], steady, srcRes, false)
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(buf)), "bytes/frame")
}

func BenchmarkStreamEncodeDirty10Prims(b *testing.B) {
	sc, chunk, srcRes := buildStreamBenchScene1000()
	vp := image.Rect(0, 0, 1920, 1080)
	plan0 := sc.Compile(vp, 1, 0)
	var w StreamWriter
	buf, err := w.EncodeFrame(nil, plan0, srcRes, true)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for k := 1; k <= 10; k++ {
			idx := k * 10
			x := float32((idx%40)*45 + 10)
			y := float32((idx/40)*40 + 10)
			sc.PatchPrimitive(chunk, idx, scene.InlineRectPrimitive(0, x, y, 38, 28, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(uint8(i+k), 120, 210, 255)))
		}
		plan := sc.Compile(vp, 1, 1)
		buf, err = w.EncodeFrame(buf[:0], plan, srcRes, false)
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(buf)), "bytes/frame")
}

func BenchmarkStreamDecodeSteady1000Prims(b *testing.B) {
	sc, _, srcRes := buildStreamBenchScene1000()
	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	var w StreamWriter
	pktFull, err := w.EncodeFrame(nil, plan, srcRes, true)
	if err != nil {
		b.Fatal(err)
	}
	steady := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 1)
	pktSteady, err := w.EncodeFrame(nil, steady, srcRes, false)
	if err != nil {
		b.Fatal(err)
	}

	var r StreamReader
	var dstPlan scene.FramePlan
	dstRes := newMirrorResources()
	if _, err := r.DecodeFrame(pktFull, &dstPlan, dstRes); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := r.DecodeFrame(pktSteady, &dstPlan, dstRes); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStreamRoundTripDirty10Prims(b *testing.B) {
	sc, chunk, srcRes := buildStreamBenchScene1000()
	vp := image.Rect(0, 0, 1920, 1080)
	plan0 := sc.Compile(vp, 1, 0)
	var w StreamWriter
	var r StreamReader
	var dstPlan scene.FramePlan
	dstRes := newMirrorResources()
	pkt0, err := w.EncodeFrame(nil, plan0, srcRes, true)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := r.DecodeFrame(pkt0, &dstPlan, dstRes); err != nil {
		b.Fatal(err)
	}

	var buf []byte
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for k := 1; k <= 10; k++ {
			idx := k * 10
			x := float32((idx%40)*45 + 10)
			y := float32((idx/40)*40 + 10)
			sc.PatchPrimitive(chunk, idx, scene.InlineRectPrimitive(0, x, y, 38, 28, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(uint8(i+k), 120, 210, 255)))
		}
		plan := sc.Compile(vp, 1, 1)
		buf, err = w.EncodeFrame(buf[:0], plan, srcRes, false)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := r.DecodeFrame(buf, &dstPlan, dstRes); err != nil {
			b.Fatal(err)
		}
	}
}
