package gpu

import (
	"bytes"
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
)

func TestStreamPixelParityWithSoftwareRenderer(t *testing.T) {
	const W, H = 96, 64

	srcMask := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
	slot, ok := srcMask.Alloc(6, 6, 1)
	if !ok {
		t.Fatal("MaskAtlas.Alloc failed")
	}
	glyph := make([]byte, 36)
	for i := range glyph {
		glyph[i] = 220
	}
	srcMask.Put(slot, glyph, 6)

	srcImages := gpu.NewImageCache(64 * 1024)
	imgPix := make([]byte, 8*8*4)
	for i := 0; i < len(imgPix); i += 4 {
		imgPix[i+0] = 200
		imgPix[i+1] = 80
		imgPix[i+2] = 40
		imgPix[i+3] = 255
	}
	srcImages.Put(1, 8, 8, 32, gpu.FormatRGBA8Premul, imgPix)
	srcRes := gpu.Resources{MaskAtlas: srcMask, Images: srcImages}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	childLayer, ok := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.TranslateTransform(12, 10),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 64, H: 40},
		ClipRadii:  [4]float32{6, 6, 6, 6},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})
	if !ok {
		t.Fatal("Layers.Alloc failed")
	}
	bgChunk := sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, W, H, [4]float32{}, 0, scene.PackRGBA8(18, 22, 32, 255)),
	})
	_ = bgChunk
	glyph1 := scene.GlyphPrimitive(childLayer, scene.AtlasMask, uint16(slot.Page), 8, 8, 6, 6, float32(slot.X), float32(slot.Y), float32(slot.W), float32(slot.H), scene.PrimFlagInlineColor, 0)
	glyph1.InlineColor = scene.PackRGBA8(245, 248, 255, 255)
	cardChunk := sc.AllocChunk(childLayer, 1, []scene.Primitive{
		scene.InlineRectPrimitive(childLayer, 0, 0, 64, 40, [4]float32{6, 6, 6, 6}, 0, scene.PackRGBA8(42, 92, 180, 255)),
		glyph1,
		{
			Kind:      scene.PrimImage,
			LayerID:   childLayer,
			AuxID:     1,
			Bounds:    [4]float32{24, 12, 16, 16},
			UVOrRadii: [4]float32{0, 0, 1, 1},
			Flags:     scene.PrimFlagInlineColor,
			InlineColor: scene.PackRGBA8(255, 255, 255, 255),
		},
	})

	ref := software.NewRenderer(W, H, 1)
	defer ref.Destroy()
	mirror := software.NewRenderer(W, H, 1)
	defer mirror.Destroy()

	dstRes := gpu.Resources{
		MaskAtlas:  atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ShapeAtlas: atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		ColorAtlas: atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 64, MaxPages: atlas.MaxPages, LazyFirstPage: true}),
		Images:     gpu.NewImageCache(64 * 1024),
	}
	var writer gpu.StreamWriter
	var reader gpu.StreamReader
	var dstPlan scene.FramePlan

	checkFrame := func(frameIdx int, forceFull bool) {
		t.Helper()
		plan := sc.Compile(image.Rect(0, 0, W, H), 1, ref.BufferAge())
		if _, err := ref.Render(plan, srcRes); err != nil {
			t.Fatalf("ref.Render frame %d: %v", frameIdx, err)
		}
		pkt, err := writer.EncodeFrame(nil, plan, srcRes, forceFull)
		if err != nil {
			t.Fatalf("EncodeFrame frame %d: %v", frameIdx, err)
		}
		if _, err := reader.DecodeFrame(pkt, &dstPlan, dstRes); err != nil {
			t.Fatalf("DecodeFrame frame %d: %v", frameIdx, err)
		}
		if _, err := mirror.Render(&dstPlan, dstRes); err != nil {
			t.Fatalf("mirror.Render frame %d: %v", frameIdx, err)
		}
		bufA := make([]byte, W*H*4)
		bufB := make([]byte, W*H*4)
		_, _, _, okA := ref.Readback(bufA)
		_, _, _, okB := mirror.Readback(bufB)
		if !okA || !okB {
			t.Fatalf("Readback failed on frame %d", frameIdx)
		}
		if !bytes.Equal(bufA, bufB) {
			t.Fatalf("pixel mismatch between direct and streamed renderers on frame %d", frameIdx)
		}
	}

	// Frame 1: full sync.
	checkFrame(1, true)

	// Frame 2: incremental mutation (card color + position).
	glyph2 := scene.GlyphPrimitive(childLayer, scene.AtlasMask, uint16(slot.Page), 14, 14, 6, 6, float32(slot.X), float32(slot.Y), float32(slot.W), float32(slot.H), scene.PrimFlagInlineColor, 0)
	glyph2.InlineColor = scene.PackRGBA8(255, 255, 255, 255)
	sc.UpdateChunk(cardChunk, []scene.Primitive{
		scene.InlineRectPrimitive(childLayer, 0, 0, 64, 40, [4]float32{6, 6, 6, 6}, 0, scene.PackRGBA8(220, 70, 90, 255)),
		glyph2,
	})
	checkFrame(2, false)
}
