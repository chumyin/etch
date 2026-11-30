//go:build darwin

package metal

import (
	"bytes"
	"image"
	"sync"
	"testing"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

func buildParityScene(w, h int) (*scene.Scene, gpu.Resources) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	imgs := gpu.NewImageCache(1 << 20)

	gSlot, _ := maskAtlas.Alloc(6, 6, 1)
	gPix := make([]byte, 36)
	for i := range gPix {
		gPix[i] = 255
	}
	maskAtlas.Put(gSlot, gPix, 6)

	cSlot, _ := colorAtlas.Alloc(4, 4, 1)
	cPix := make([]byte, 4*4*4)
	for i := 0; i < len(cPix); i += 4 {
		cPix[i+1] = 200
		cPix[i+3] = 255
	}
	colorAtlas.Put(cSlot, cPix, 16)

	subSlot, _ := colorAtlas.Alloc(4, 4, 1)
	subPix := make([]byte, 4*4*4)
	for i := 0; i < len(subPix); i += 4 {
		subPix[i+0] = 255
		subPix[i+1] = 180
		subPix[i+2] = 90
		subPix[i+3] = 255
	}
	colorAtlas.Put(subSlot, subPix, 16)

	mSlot, _ := shapeAtlas.Alloc(4, 4, 1)
	mPix := make([]byte, 16)
	for i := range mPix {
		mPix[i] = 200
	}
	shapeAtlas.Put(mSlot, mPix, 4)

	imgPix := make([]byte, 4*4*4)
	for i := 0; i < len(imgPix); i += 4 {
		imgPix[i+0] = 240
		imgPix[i+1] = 120
		imgPix[i+2] = 20
		imgPix[i+3] = 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, imgPix)

	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.5}})
	pBorder, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.9, 1}})

	sc.Layers().Set(0, scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	subLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.IdentityTransform(),
		ClipBounds: platform.RectF{X: 8, Y: 8, W: float64(w - 16), H: float64(h - 16)},
		ClipRadii:  [4]float32{8, 8, 8, 8},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, float32(w), float32(h), [4]float32{}, 0, scene.PackRGBA8(24, 28, 36, 255)),
		scene.ShadowPrimitive(0, 14, 14, 40, 24, [4]float32{6, 6, 6, 6}, 6, 1, pShadow),
		scene.InlineRectPrimitive(0, 14, 14, 40, 24, [4]float32{6, 6, 6, 6}, 2, scene.PackRGBA8(60, 130, 220, 255)),
	})

	rectWithBorder := scene.RectPrimitive(subLayer, 20, 20, 10, 10, [4]float32{2, 2, 2, 2}, 1, pShadow, pBorder)
	glyph := scene.GlyphPrimitive(subLayer, scene.AtlasMask, uint16(gSlot.Page), 32, 20, 6, 6, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk)
	emoji := scene.GlyphPrimitive(subLayer, scene.AtlasColor, uint16(cSlot.Page), 40, 20, 4, 4, float32(cSlot.X), float32(cSlot.Y), float32(cSlot.W), float32(cSlot.H), scene.PrimFlagColored, 0)
	subGlyph := scene.GlyphPrimitive(subLayer, scene.AtlasColor, uint16(subSlot.Page), 46, 20, 4, 4, float32(subSlot.X), float32(subSlot.Y), float32(subSlot.W), float32(subSlot.H), scene.PrimFlagSubpixel, pInk)
	imgPrim := scene.ImagePrimitive(subLayer, 1, 20, 34, 8, 8, 0, 0, 1, 1, 2, 0)
	clipMaskPrim := scene.Primitive{
		Kind:      scene.PrimClipMask,
		AtlasKind: scene.AtlasShape,
		Flags:     0,
		LayerID:   subLayer,
		AuxID:     uint16(mSlot.Page),
		Bounds:    [4]float32{34, 34, 8, 8},
		UVOrRadii: [4]float32{float32(mSlot.X), float32(mSlot.Y), float32(mSlot.W), float32(mSlot.H)},
	}
	sc.AllocChunk(subLayer, 1, []scene.Primitive{rectWithBorder, glyph, emoji, subGlyph, imgPrim, clipMaskPrim})

	return sc, gpu.Resources{
		MaskAtlas:  maskAtlas,
		ShapeAtlas: shapeAtlas,
		ColorAtlas: colorAtlas,
		Images:     imgs,
	}
}

func TestMetalOffscreenVsSoftwareParity(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	sc, res := buildParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)

	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()
	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	if _, err := sw.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.Render(plan, res); err != nil {
		t.Fatal(err)
	}

	swPix := make([]byte, w*h*4)
	mtlPix := make([]byte, w*h*4)
	if _, _, _, ok := sw.Readback(swPix); !ok {
		t.Fatal("software readback failed")
	}
	if _, _, _, ok := mtl.Readback(mtlPix); !ok {
		t.Fatal("metal readback failed")
	}

	maxDelta := 0
	mismatches := 0
	for i := 0; i < len(swPix); i++ {
		d := int(swPix[i]) - int(mtlPix[i])
		if d < 0 {
			d = -d
		}
		if d > maxDelta {
			maxDelta = d
		}
		if d > 3 {
			mismatches++
			if mismatches <= 5 {
				px := (i / 4) % w
				py := (i / 4) / w
				ch := i % 4
				t.Logf("pixel (%d,%d) ch %d delta=%d: sw=%d mtl=%d", px, py, ch, d, swPix[i], mtlPix[i])
			}
		}
	}
	if mismatches > 0 {
		t.Fatalf("Metal offscreen vs software parity failed: %d channel mismatches > 3 (maxDelta=%d)", mismatches, maxDelta)
	}
	t.Logf("Metal vs software parity verified: %dx%d pixels, maxDelta=%d/255", w, h, maxDelta)
}

func TestMetalBackdropBlurB5AndStencilClip(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	rotLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.Transform2D{0.96, 0.28, -0.28, 0.96, 20, 4},
		ClipBounds: platform.RectF{X: 0, Y: 0, W: 36, H: 36},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect, // triggers ClipStencil due to rotation
	})

	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.8, 0.9, 1.0, 0.35}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(16, 24, 48, 255)),
		scene.InlineRectPrimitive(0, 8, 8, 20, 48, [4]float32{}, 0, scene.PackRGBA8(240, 60, 80, 255)),
	})
	sc.AllocChunk(rotLayer, 1, []scene.Primitive{
		scene.InlineRectPrimitive(rotLayer, 2, 2, 16, 16, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(40, 220, 120, 255)),
	})
	blurPrim := scene.BackdropBlurPrimitive(0, 12, 16, 40, 32, [4]float32{6, 6, 6, 6}, 10)
	blurPrim.ParamID = pTint
	sc.AllocChunk(0, 2, []scene.Primitive{blurPrim})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	stats, err := mtl.Render(plan, gpu.Resources{})
	if err != nil {
		t.Fatalf("Metal Render failed: %v", err)
	}
	if stats.BlurPasses != 1 || !mtl.curNeedBlur {
		t.Fatalf("expected 1 B5 blur pass, got %+v", stats)
	}

	pix := make([]byte, w*h*4)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	// Pixel (32, 32) inside blurred frosted region over dark-blue background must differ from pure dark blue due to neighbor red blur + tint.
	off := (32*w + 32) * 4
	if pix[off] <= 16 || pix[off+3] != 255 {
		t.Fatalf("expected frosted blurred pixel at (32,32), got %v", pix[off:off+4])
	}
}

func TestMetalPartialDamageEquivalence(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	sc, res := buildParityScene(w, h)
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)

	rPartial, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rPartial.Destroy()
	if _, err := rPartial.Render(plan1, res); err != nil {
		t.Fatal(err)
	}
	if err := rPartial.Present(); err != nil {
		t.Fatal(err)
	}

	sc.AllocChunk(0, 2, []scene.Primitive{
		scene.InlineRectPrimitive(0, 48, 46, 12, 12, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(220, 40, 60, 255)),
	})
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if plan2.FullDamage || len(plan2.DamageRects) == 0 {
		t.Fatalf("expected incremental partial damage, got FullDamage=%v", plan2.FullDamage)
	}
	if _, err := rPartial.Render(plan2, res); err != nil {
		t.Fatal(err)
	}

	rFull, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rFull.Destroy()
	planFull := *plan2
	planFull.FullDamage = true
	if _, err := rFull.Render(&planFull, res); err != nil {
		t.Fatal(err)
	}

	pixPartial := make([]byte, w*h*4)
	pixFull := make([]byte, w*h*4)
	rPartial.Readback(pixPartial)
	rFull.Readback(pixFull)

	if !bytes.Equal(pixPartial, pixFull) {
		for i := 0; i < len(pixPartial); i += 4 {
			if !bytes.Equal(pixPartial[i:i+4], pixFull[i:i+4]) {
				px := (i / 4) % w
				py := (i / 4) / w
				t.Fatalf("Metal partial vs full mismatch at (%d,%d): partial=%v full=%v", px, py, pixPartial[i:i+4], pixFull[i:i+4])
			}
		}
	}
}

func TestMetalResidencyTier1AAndTier2Recovery(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc, res := buildParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	golden := make([]byte, w*h*4)
	mtl.Readback(golden)

	mtl.SetResidency(platform.ResidencyTier1A)
	mtl.SetResidency(platform.ResidencyTier1B)
	mtl.SetResidency(platform.ResidencyHidden)
	mtl.SetResidency(platform.ResidencyLowMemory)
	mtl.SetResidency(platform.ResidencyActive)

	planRecover := *plan
	planRecover.FullDamage = true
	if _, err := mtl.Render(&planRecover, res); err != nil {
		t.Fatal(err)
	}
	recovered := make([]byte, w*h*4)
	mtl.Readback(recovered)

	if !bytes.Equal(golden, recovered) {
		t.Fatal("Metal render output mismatch after LowMemory -> Active residency cycle")
	}
}

func TestMetalSteadyFrameZeroAllocs(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc, res := buildParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	// Warm up all maxInFlight ring slots so UMA slabs and textures are resident.
	for range maxInFlight {
		if _, err := mtl.Render(plan, res); err != nil {
			t.Fatal(err)
		}
		_ = mtl.Present()
	}

	planSteady := *plan
	planSteady.FullDamage = false
	planSteady.BufferAge = 1
	planSteady.DamageRects = []image.Rectangle{image.Rect(8, 8, 48, 48)}
	planSteady.LayersDirty = false
	planSteady.SlabDirty = nil
	planSteady.ParamDirty = nil

	allocs := testing.AllocsPerRun(15, func() {
		_, _ = mtl.Render(&planSteady, res)
		_ = mtl.Present()
	})
	if !raceDetectorEnabled && allocs != 0 {
		t.Fatalf("steady Metal Render+Present allocated %.1f times/run (want 0)", allocs)
	}
}

func TestMetalConcurrentRenderersSharedDevice(t *testing.T) {
	dev, err := SharedDevice()
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 64, 64

	var wg sync.WaitGroup
	for g := range 2 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			r, err := NewOffscreenRenderer(dev, w, h, 1)
			if err != nil {
				t.Errorf("worker %d NewOffscreenRenderer: %v", worker, err)
				return
			}
			defer r.Destroy()

			sc, res := buildParityScene(w, h)
			plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
			buf := make([]byte, w*h*4)
			for range 6 {
				if _, err := r.Render(plan, res); err != nil {
					t.Errorf("worker %d Render: %v", worker, err)
					return
				}
				if _, _, _, ok := r.Readback(buf); !ok {
					t.Errorf("worker %d Readback failed", worker)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestMetalLargeSceneOver1024PrimsAndCoalescing(t *testing.T) {
	const w, h = 128, 128
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()
	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.25}})
	pFill, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.5, 0.8, 1}})

	// >1024 primitives (750 shadows + 750 rects = 1500 primitives, > 64 KiB constant buffer limit).
	prims := make([]scene.Primitive, 0, 1500)
	prims = append(prims, scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(16, 20, 28, 255)))
	for i := range 749 {
		x := float32((i % 16) * 7)
		y := float32(((i / 16) % 16) * 7)
		prims = append(prims,
			scene.ShadowPrimitive(0, x, y, 6, 6, [4]float32{1, 1, 1, 1}, 2, 0, pShadow),
			scene.RectPrimitive(0, x, y, 6, 6, [4]float32{1, 1, 1, 1}, 0, pFill, 0),
		)
	}
	sc.AllocChunk(0, 0, prims)

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if len(plan.Primitives) <= 1024 {
		t.Fatalf("expected >1024 primitives, got %d", len(plan.Primitives))
	}

	if _, err := sw.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	stats, err := mtl.Render(plan, gpu.Resources{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Draws != 1 || stats.Instances != uint32(len(prims)) {
		t.Fatalf("expected all %d Rect+Shadow prims to coalesce into 1 draw, got draws=%d instances=%d",
			len(prims), stats.Draws, stats.Instances)
	}

	swPix := make([]byte, w*h*4)
	mtlPix := make([]byte, w*h*4)
	sw.Readback(swPix)
	mtl.Readback(mtlPix)

	maxDelta := 0
	for i := range swPix {
		d := int(swPix[i]) - int(mtlPix[i])
		if d < 0 {
			d = -d
		}
		if d > maxDelta {
			maxDelta = d
		}
	}
	if maxDelta > 2 {
		t.Fatalf("large >1024-prim scene parity failed: maxDelta=%d > 2", maxDelta)
	}
}

func TestMetalBlurThenStencilShadowAndStageBufVolatileWake(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	rotLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.Transform2D{0.96, 0.28, -0.28, 0.96, 20, 4},
		ClipBounds: platform.RectF{X: 0, Y: 0, W: 36, H: 36},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
	})
	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.6}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(16, 24, 48, 255)),
		scene.BackdropBlurPrimitive(0, 8, 8, 32, 32, [4]float32{4, 4, 4, 4}, 6),
	})
	sc.AllocChunk(rotLayer, 1, []scene.Primitive{
		scene.ShadowPrimitive(rotLayer, 6, 6, 16, 16, [4]float32{2, 2, 2, 2}, 4, 0, pShadow),
		scene.InlineRectPrimitive(rotLayer, 6, 6, 16, 16, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(220, 80, 120, 255)),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}

	// Simulate volatile stageBuf wake + Hidden -> Active residency transition.
	buf, ptr, _ := mtl.store.allocStage(128)
	if buf == 0 || ptr == nil {
		t.Fatal("allocStage failed")
	}
	mtl.store.stageBuf[mtl.store.stageSlot].volatile = true
	mtl.SetResidency(platform.ResidencyHidden)
	mtl.SetResidency(platform.ResidencyActive)
	buf2, ptr2, _ := mtl.store.allocStage(128)
	if buf2 == 0 || ptr2 == nil {
		t.Fatal("allocStage after Hidden->Active failed")
	}
}

func TestMetalDualSourceSubpixel(t *testing.T) {
	const w, h = 32, 32
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()
	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()

	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	subSlot, _ := colorAtlas.Alloc(8, 8, 1)
	subPix := make([]byte, 8*8*4)
	for i := 0; i < len(subPix); i += 4 {
		subPix[i+0] = 255
		subPix[i+1] = 170
		subPix[i+2] = 85
		subPix[i+3] = 255
	}
	colorAtlas.Put(subSlot, subPix, 32)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.6, 0.12, 0.24, 0.6}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(60, 120, 200, 255)),
		scene.GlyphPrimitive(0, scene.AtlasColor, uint16(subSlot.Page), 8, 8, 8, 8, float32(subSlot.X), float32(subSlot.Y), 8, 8, scene.PrimFlagSubpixel, pInk),
	})

	res := gpu.Resources{ColorAtlas: colorAtlas}
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := sw.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	swPix := make([]byte, w*h*4)
	mtlPix := make([]byte, w*h*4)
	sw.Readback(swPix)
	mtl.Readback(mtlPix)

	for i := range swPix {
		d := int(swPix[i]) - int(mtlPix[i])
		if d < 0 {
			d = -d
		}
		if d > 2 {
			t.Fatalf("dual-source subpixel mismatch at byte %d: sw=%d mtl=%d", i, swPix[i], mtlPix[i])
		}
	}
}

func TestMetalDoubleRenderWithoutPresent(t *testing.T) {
	const w, h = 32, 32
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	cid := sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
	})
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan1, gpu.Resources{}); err != nil {
		t.Fatalf("first Render failed: %v", err)
	}
	if mtl.curCmd == 0 {
		t.Fatal("expected curCmd != 0 after Render")
	}

	// Second Render without calling Present must abort the first frame cleanly.
	sc.UpdateChunk(cid, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(100, 150, 200, 255)),
	})
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if _, err := mtl.Render(plan2, gpu.Resources{}); err != nil {
		t.Fatalf("second Render without Present failed: %v", err)
	}

	pix := make([]byte, w*h*4)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	if pix[0] != 100 || pix[1] != 150 || pix[2] != 200 || pix[3] != 255 {
		t.Fatalf("expected second Render color (100,150,200,255), got %v", pix[:4])
	}
}

func TestMetalMultiStencilLayersAndWrap(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()
	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(12, 16, 24, 255)),
	})

	// Create 260 distinct rotated ClipStencil layers to exercise monotonic stencilRef 1..255 + wrap clear.
	for i := range 260 {
		l, ok := sc.Layers().Alloc(scene.LayerDesc{
			Parent:     0,
			Transform:  scene.Transform2D{0.98, 0.2, -0.2, 0.98, float32(4 + (i%4)*12), float32(4 + ((i/4)%4)*12)},
			ClipBounds: platform.RectF{X: 0, Y: 0, W: 14, H: 14},
			Opacity:    1,
			Flags:      scene.LayerVisible | scene.LayerClipRect,
		})
		if !ok {
			t.Fatalf("layer alloc failed at %d", i)
		}
		sc.AllocChunk(l, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(l, 2, 2, 10, 10, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(uint8(40+i%180), 180, uint8(220-i%180), 255)),
		})
	}

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := sw.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}

	swPix := make([]byte, w*h*4)
	mtlPix := make([]byte, w*h*4)
	sw.Readback(swPix)
	mtl.Readback(mtlPix)
	maxDelta := 0
	for i := range swPix {
		d := int(swPix[i]) - int(mtlPix[i])
		if d < 0 {
			d = -d
		}
		if d > maxDelta {
			maxDelta = d
		}
	}
	if maxDelta > 3 {
		t.Fatalf("multi-stencil parity failed: maxDelta=%d > 3", maxDelta)
	}
}

func TestMetalAtlasPurgedPreSyncDetection(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	// Force MTLPurgeableStateEmpty on an active MaskAtlas page (>=16 KiB VM page) while Residency stays Active.
	sc2 := scene.NewScene(nil)
	bigMask := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 256, MaxPageSize: 256, MaxPages: 2})
	gSlot, _ := bigMask.Alloc(8, 8, 1)
	gPix := make([]byte, 64)
	for i := range gPix {
		gPix[i] = 255
	}
	bigMask.Put(gSlot, gPix, 8)
	pInk, _ := sc2.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.9, 0.2, 0.3, 1}})
	sc2.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc2.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(16, 20, 28, 255)),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 8, 8, 8, 8, float32(gSlot.X), float32(gSlot.Y), 8, 8, 0, pInk),
	})
	res2 := gpu.Resources{MaskAtlas: bigMask}
	plan2 := sc2.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan2, res2); err != nil {
		t.Fatal(err)
	}
	golden := make([]byte, w*h*4)
	mtl.Readback(golden)

	tex := mtl.store.atlasPages[scene.AtlasMask][0].tex
	if tex == 0 {
		t.Fatal("expected resident mask atlas page 0")
	}
	msg1(tex, selSetPurgeableState, uintptr(mtlPurgeableStateEmpty))
	if cur := uint64(msg1(tex, selSetPurgeableState, uintptr(mtlPurgeableStateKeepCurrent))); cur != mtlPurgeableStateEmpty {
		t.Fatalf("expected tex purgeable state Empty (%d), got %d", mtlPurgeableStateEmpty, cur)
	}

	planRecover := *plan2
	planRecover.FullDamage = true
	stats, err := mtl.Render(&planRecover, res2)
	if err != nil {
		t.Fatal(err)
	}
	if stats.UploadedBytes == 0 {
		t.Fatal("expected purged atlas page to re-upload during single-pass sync")
	}
	recovered := make([]byte, w*h*4)
	mtl.Readback(recovered)
	if !bytes.Equal(golden, recovered) {
		t.Fatal("rendered output mismatch after pre-sync MTLPurgeableStateEmpty recovery")
	}
}

func TestMetalImageEvictSweep(t *testing.T) {
	const w, h = 32, 32
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	imgs := gpu.NewImageCache(1 << 20)
	pix1 := make([]byte, 4*4*4)
	pix2 := make([]byte, 4*4*4)
	for i := 0; i < len(pix1); i += 4 {
		pix1[i+0], pix1[i+3] = 200, 255
		pix2[i+1], pix2[i+3] = 200, 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, pix1)
	imgs.Put(2, 4, 4, 16, gpu.FormatRGBA8Premul, pix2)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	cid := sc.AllocChunk(0, 0, []scene.Primitive{
		scene.ImagePrimitive(0, 1, 2, 2, 4, 4, 0, 0, 1, 1, 0, 0),
		scene.ImagePrimitive(0, 2, 10, 2, 4, 4, 0, 0, 1, 1, 0, 0),
	})
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	res := gpu.Resources{Images: imgs}
	if _, err := mtl.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	_ = mtl.Present()
	if len(mtl.store.images) != 2 {
		t.Fatalf("expected 2 GPU image textures, got %d", len(mtl.store.images))
	}

	// Evict image 2 from ImageCache and stop referencing it.
	imgs.Delete(2)
	sc.UpdateChunk(cid, []scene.Primitive{
		scene.ImagePrimitive(0, 1, 2, 2, 4, 4, 0, 0, 1, 1, 0, 0),
	})
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if _, err := mtl.Render(plan2, res); err != nil {
		t.Fatal(err)
	}
	_ = mtl.Present()
	if _, exists := mtl.store.images[2]; exists {
		t.Fatal("expected evicted image 2 GPU texture to be swept")
	}
	if _, exists := mtl.store.images[1]; !exists {
		t.Fatal("expected active image 1 GPU texture to remain")
	}
}

func TestMetalBackdropBlurScaleClipAndNoDoubleBlend(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	scaledClipLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.Transform2D{2, 0, 0, 2, 4, 4},
		ClipBounds: platform.RectF{X: 2, Y: 2, W: 24, H: 24},
		ClipRadii:  [4]float32{6, 6, 6, 6},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})
	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.3, 0.25}})
	// Semi-transparent backdrop (alpha ~ 0.5) to verify dual-source composite avoids double-blending dst.
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(40, 60, 80, 128)),
	})
	blurPrim := scene.BackdropBlurPrimitive(scaledClipLayer, 0, 0, 28, 28, [4]float32{4, 4, 4, 4}, 4)
	blurPrim.ParamID = pTint
	sc.AllocChunk(scaledClipLayer, 1, []scene.Primitive{blurPrim})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}

	// Corner (8, 8) is inside clip bounds [8..56) but outside the rounded clip corner (radii = 12px) -> untouched bg alpha 128.
	cornerOff := (8*w + 8) * 4
	if pix[cornerOff+3] != 128 {
		t.Fatalf("expected rounded layer clip to exclude corner (8,8), got alpha=%d", pix[cornerOff+3])
	}

	// Interior (24, 24) has blurred alpha=128 over-blended with tint alpha=0.25 -> alpha = round((0.25 + 0.5*0.75)*255) = 160 (not double-blended ~200).
	midOff := (24*w + 24) * 4
	if pix[midOff+3] < 157 || pix[midOff+3] > 163 {
		t.Fatalf("expected non-double-blended translucent backdrop alpha ~160 at (24,24), got %d", pix[midOff+3])
	}
}

func TestMetalResidencyBlurMipsVolatileAndActive(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(20, 40, 80, 255)),
		scene.BackdropBlurPrimitive(0, 8, 8, 40, 40, [4]float32{4, 4, 4, 4}, 6),
	})
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	_ = mtl.Present()
	if mtl.blurMips[0] == 0 {
		t.Fatal("expected blurMips[0] allocated")
	}

	mtl.SetResidency(platform.ResidencyTier1A)
	if mtl.blurMips[0] == 0 || !mtl.blurMipsVolatile[0] || mtl.purgeableAmt == 0 {
		t.Fatalf("expected blurMips marked volatile on Tier1A, got tex=%d volatile=%v purgeable=%d",
			mtl.blurMips[0], mtl.blurMipsVolatile[0], mtl.purgeableAmt)
	}

	mtl.SetResidency(platform.ResidencyTier1B)
	if mtl.blurMips[0] == 0 || !mtl.blurMipsVolatile[0] {
		t.Fatal("expected blurMips retained volatile on Tier1B")
	}

	// Render again with blur: blurMips must restore NonVolatile cleanly.
	plan2 := *plan
	plan2.FullDamage = true
	if _, err := mtl.Render(&plan2, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if mtl.blurMipsVolatile[0] {
		t.Fatal("expected blurMips[0] restored to NonVolatile when encoding blur")
	}
	_ = mtl.Present()
}
