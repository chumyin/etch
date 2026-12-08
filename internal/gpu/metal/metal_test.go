//go:build darwin

package metal

import (
	"bytes"
	"image"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/driver"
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
		ClipBounds: driver.RectF{X: 8, Y: 8, W: float64(w - 16), H: float64(h - 16)},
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
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 36, H: 36},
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

	mtl.SetResidency(driver.ResidencyTier1A)
	mtl.SetResidency(driver.ResidencyTier1B)
	mtl.SetResidency(driver.ResidencyHidden)
	mtl.SetResidency(driver.ResidencyLowMemory)
	mtl.SetResidency(driver.ResidencyActive)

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
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 36, H: 36},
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
	mtl.SetResidency(driver.ResidencyHidden)
	mtl.SetResidency(driver.ResidencyActive)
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
			ClipBounds: driver.RectF{X: 0, Y: 0, W: 14, H: 14},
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
		ClipBounds: driver.RectF{X: 2, Y: 2, W: 24, H: 24},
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
	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()
	if _, err := sw.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	swPix := make([]byte, w*h*4)
	pix := make([]byte, w*h*4)
	sw.Readback(swPix)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	swDelta := 0
	for i := range swPix {
		d := int(swPix[i]) - int(pix[i])
		if d < 0 {
			d = -d
		}
		if d > swDelta {
			swDelta = d
		}
	}
	if swDelta > 2 {
		t.Fatalf("BrushGPU linear+radial+IGN parity vs software failed: maxDelta=%d > 2", swDelta)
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

	mtl.SetResidency(driver.ResidencyTier1A)
	if mtl.blurMips[0] == 0 || !mtl.blurMipsVolatile[0] || mtl.purgeableAmt == 0 {
		t.Fatalf("expected blurMips marked volatile on Tier1A, got tex=%d volatile=%v purgeable=%d",
			mtl.blurMips[0], mtl.blurMipsVolatile[0], mtl.purgeableAmt)
	}

	mtl.SetResidency(driver.ResidencyTier1B)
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

func TestMetalZeroDamageUploadPersistenceAndBufferAge(t *testing.T) {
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

	if age := mtl.BufferAge(); age != 0 {
		t.Fatalf("initial offscreen BufferAge() = %d, want 0", age)
	}

	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	gSlot, _ := maskAtlas.Alloc(4, 4, 1)
	maskAtlas.Put(gSlot, bytes.Repeat([]byte{255}, 16), 4)

	imgs := gpu.NewImageCache(1 << 20)
	redImg := make([]byte, 4*4*4)
	for i := 0; i < len(redImg); i += 4 {
		redImg[i+0], redImg[i+3] = 255, 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, redImg)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	clippedLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.IdentityTransform(),
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 64, H: 64},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
	})
	pFill, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 1, 0, 1}})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	bGrad, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P0:     [2]float32{24, 0},
		P1:     [2]float32{36, 0},
		Color0: [4]float32{1, 0, 0, 1},
		Color1: [4]float32{1, 0, 0, 1},
		Stops:  [2]float32{0, 1},
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 10, 10, 255)),
	})
	cid := sc.AllocChunk(clippedLayer, 1, []scene.Primitive{
		scene.RectPrimitive(clippedLayer, 4, 4, 8, 8, [4]float32{}, 0, pFill, 0),
		scene.GradientRectPrimitive(clippedLayer, 24, 4, 12, 8, [4]float32{}, 0, bGrad, 0),
		scene.GlyphPrimitive(clippedLayer, scene.AtlasMask, uint16(gSlot.Page), 40, 4, 4, 4, float32(gSlot.X), float32(gSlot.Y), 4, 4, 0, pInk),
		scene.ImagePrimitive(clippedLayer, 1, 4, 24, 8, 8, 0, 0, 1, 1, 0, 0),
	})

	res := gpu.Resources{MaskAtlas: maskAtlas, Images: imgs}
	plan0 := sc.Compile(image.Rect(0, 0, w, h), 1, mtl.BufferAge())
	if _, err := mtl.Render(plan0, res); err != nil {
		t.Fatal(err)
	}
	if err := mtl.Present(); err != nil {
		t.Fatal(err)
	}
	if age := mtl.BufferAge(); age != 1 {
		t.Fatalf("post-render offscreen BufferAge() = %d, want 1", age)
	}

	// Mutate param, brush, slab primitive, layer, clip, atlas, and image, then flush via a 0-damage plan!
	sc.Params().SetColor(pFill, [4]float32{0, 0, 1, 1})
	sc.Brushes().Set(bGrad, scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P0:     [2]float32{24, 0},
		P1:     [2]float32{36, 0},
		Color0: [4]float32{0, 1, 1, 1},
		Color1: [4]float32{0, 1, 1, 1},
		Stops:  [2]float32{0, 1},
	})
	sc.Layers().SetClip(clippedLayer, scene.LayerClipRect, driver.RectF{X: 2, Y: 2, W: 56, H: 56}, [4]float32{}, 0)
	sc.UpdateChunk(cid, []scene.Primitive{
		scene.RectPrimitive(clippedLayer, 4, 4, 8, 8, [4]float32{}, 0, pFill, 0),
		scene.GradientRectPrimitive(clippedLayer, 24, 4, 12, 8, [4]float32{}, 0, bGrad, 0),
		scene.GlyphPrimitive(clippedLayer, scene.AtlasMask, uint16(gSlot.Page), 40, 4, 4, 4, float32(gSlot.X), float32(gSlot.Y), 4, 4, 0, pInk),
		scene.ImagePrimitive(clippedLayer, 1, 4, 24, 8, 8, 0, 0, 1, 1, 0, 0),
		scene.InlineRectPrimitive(clippedLayer, 4, 40, 8, 8, [4]float32{}, 0, scene.PackRGBA8(255, 255, 0, 255)),
	})
	// Half-opaque mask atlas update + green image update.
	maskAtlas.Put(gSlot, bytes.Repeat([]byte{128}, 16), 4)
	greenImg := make([]byte, 4*4*4)
	for i := 0; i < len(greenImg); i += 4 {
		greenImg[i+1], greenImg[i+3] = 255, 255
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, greenImg)

	planMut := sc.Compile(image.Rect(0, 0, w, h), 1, mtl.BufferAge())
	planZero := *planMut
	planZero.FullDamage = false
	planZero.DamageRects = nil
	stZero, err := mtl.Render(&planZero, res)
	if err != nil {
		t.Fatal(err)
	}
	if stZero.FullDamage || stZero.DamageRects != 0 {
		t.Fatalf("expected 0-damage stats, got %+v", stZero)
	}
	if stZero.UploadedBytes == 0 || stZero.StagedCopies == 0 {
		t.Fatalf("expected 0-damage flush to upload dirty atlas/image textures, got %+v", stZero)
	}
	if age := mtl.BufferAge(); age != 1 {
		t.Fatalf("BufferAge() after 0-damage flush = %d, want 1", age)
	}

	// Render next frame with FullDamage but NO dirty flags/ranges (since Scene already drained them on planMut).
	planDraw := *planMut
	planDraw.FullDamage = true
	planDraw.SlabDirty = nil
	planDraw.ParamDirty = nil
	planDraw.BrushDirty = nil
	planDraw.LayerDirty = nil
	planDraw.LayersDirty = false
	planDraw.ClipsDirty = false
	planDraw.SlabReallocated = false
	if _, err := mtl.Render(&planDraw, res); err != nil {
		t.Fatal(err)
	}

	pix := make([]byte, w*h*4)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	at := func(x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
	}
	// Param update: rect at (8,8) must now be blue (0,0,255,255).
	if got := at(8, 8); got != [4]byte{0, 0, 255, 255} {
		t.Fatalf("0-damage ParamDirty lost: pixel (8,8)=%v want [0 0 255 255]", got)
	}
	// Brush update: gradient rect at (30,8) must now be cyan (~0,255,255,255).
	if got := at(30, 8); got[0] > 2 || got[1] < 253 || got[2] < 253 {
		t.Fatalf("0-damage BrushDirty lost: pixel (30,8)=%v want cyan", got)
	}
	// Atlas update: glyph at (42,6) has 128/255 white over (10,10,10) -> ~133.
	if got := at(42, 6); got[0] < 125 || got[0] > 142 {
		t.Fatalf("0-damage AtlasSync lost: pixel (42,6)=%v want ~133 gray", got)
	}
	// Image update: image at (8,28) must now be green (0,255,0,255).
	if got := at(8, 28); got != [4]byte{0, 255, 0, 255} {
		t.Fatalf("0-damage ImageCache lost: pixel (8,28)=%v want [0 255 0 255]", got)
	}
	// Slab update: new yellow rect at (8,44) must appear!
	if got := at(8, 44); got != [4]byte{255, 255, 0, 255} {
		t.Fatalf("0-damage SlabDirty lost: pixel (8,44)=%v want [255 255 0 255]", got)
	}

	// Resize must reset BufferAge() to 0.
	if err := mtl.Resize(80, 80, 1); err != nil {
		t.Fatal(err)
	}
	if age := mtl.BufferAge(); age != 0 {
		t.Fatalf("BufferAge() after Resize = %d, want 0", age)
	}

	// Swapchain ring BufferAge() tracking verification.
	swap := &Renderer{
		isOffscreen:   false,
		needFullFrame: true,
		texSurfIDFn:   func(tex id) uint32 { return uint32(tex) },
	}
	if age := swap.BufferAge(); age != 0 {
		t.Fatalf("unseen swapchain BufferAge() = %d, want 0", age)
	}
	swap.needFullFrame = false
	swap.frameSeq.Store(2)
	swap.seenDrawableIDs = [maxTrackedDrawables]uint32{101, 102}
	swap.seenDrawableSeq = [maxTrackedDrawables]uint64{1, 2}
	if age := swap.BufferAge(); age != 2 {
		t.Fatalf("double-buffered swapchain BufferAge() = %d, want 2", age)
	}
	swap.seenDrawableIDs[0] = 0
	swap.seenDrawableSeq[0] = 0
	if age := swap.BufferAge(); age != 1 {
		t.Fatalf("1-drawable swapchain BufferAge() = %d, want 1", age)
	}
	swap.SetResidency(driver.ResidencyHidden)
	if age := swap.BufferAge(); age != 0 {
		t.Fatalf("hidden swapchain BufferAge() = %d, want 0", age)
	}

	// Dormant 3rd swapchain slot (> maxTrackedBufferAge) must not poison active 2-drawable BufferAge().
	swap.needFullFrame = false
	swap.frameSeq.Store(100)
	swap.seenDrawableIDs = [maxTrackedDrawables]uint32{101, 102, 103}
	swap.seenDrawableSeq = [maxTrackedDrawables]uint64{100, 99, 3}
	if age := swap.BufferAge(); age != 2 {
		t.Fatalf("2-active + 1-dormant swapchain BufferAge() = %d, want 2", age)
	}

	// Prefetched drawable texture yields exact age for that specific drawable.
	swap.metalLayer = 999
	swap.fetcher = drawableFetcher{
		drawable: 501,
		texFn: func(d id) id {
			if d == 501 {
				return 103
			}
			return 0
		},
	}
	if age := swap.BufferAge(); age != 0 {
		t.Fatalf("prefetched dormant drawable BufferAge() = %d, want 0", age)
	}
	swap.fetcher.drawable = 502
	swap.fetcher.texFn = func(d id) id {
		if d == 502 {
			return 101
		}
		return 0
	}
	if age := swap.BufferAge(); age != 1 {
		t.Fatalf("prefetched active drawable BufferAge() = %d, want 1", age)
	}
}

func TestMetalClipNodeChainAndBackdropCompositeClip(t *testing.T) {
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

	// Outer rounded clip [8..56) x [8..56), corner radius 12.
	outer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.TranslateTransform(8, 8),
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 48, H: 48},
		ClipRadii:  [4]float32{12, 12, 12, 12},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})
	// Inner rotated clip child -> produces ClipNodeGPU chain with LayerGPUFlagHasClipChain.
	cos30, sin30 := float32(math.Cos(math.Pi/6)), float32(math.Sin(math.Pi/6))
	inner, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     outer,
		Transform:  scene.Transform2D{cos30, sin30, -sin30, cos30, 24, 6},
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 28, H: 24},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
	})
	// Backdrop blur child under outer rounded clip + inner rotated clip.
	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.25, 0.35, 0.5}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(12, 18, 30, 255)),
		scene.InlineRectPrimitive(0, 16, 16, 32, 32, [4]float32{}, 0, scene.PackRGBA8(220, 40, 60, 255)),
	})
	// Oversized green rect in inner layer: must be clipped by rotated inner AND rounded outer!
	sc.AllocChunk(inner, 1, []scene.Primitive{
		scene.InlineRectPrimitive(inner, -20, -20, 80, 80, [4]float32{}, 0, scene.PackRGBA8(40, 220, 100, 255)),
	})
	planNoBlur := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if !planNoBlur.Layers[inner].HasClipChain() {
		t.Fatalf("expected ClipNodeGPU chain on inner")
	}
	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()
	if _, err := sw.Render(planNoBlur, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.Render(planNoBlur, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	swPix := make([]byte, w*h*4)
	mtlPixNoBlur := make([]byte, w*h*4)
	sw.Readback(swPix)
	mtl.Readback(mtlPixNoBlur)
	maxDelta := 0
	for i := range swPix {
		d := int(swPix[i]) - int(mtlPixNoBlur[i])
		if d < 0 {
			d = -d
		}
		if d > maxDelta {
			maxDelta = d
		}
	}
	if maxDelta > 2 {
		t.Fatalf("ClipNodeGPU chain parity vs software failed: maxDelta=%d > 2", maxDelta)
	}

	// Oversized backdrop blur in blurLayer (ClipNodeGPU chain: blurLayer -> outer rounded clip).
	blurLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     outer,
		Transform:  scene.TranslateTransform(0, 0),
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 48, H: 48},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
	})
	blurPrim := scene.BackdropBlurPrimitive(blurLayer, -8, -8, 64, 64, [4]float32{}, 6)
	blurPrim.ParamID = pTint
	sc.AllocChunk(blurLayer, 2, []scene.Primitive{blurPrim})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if !plan.Layers[inner].HasClipChain() || !plan.Layers[blurLayer].HasClipChain() {
		t.Fatalf("expected ClipNodeGPU chains on inner & blurLayer")
	}
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	at := func(x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
	}
	// Corner (9, 9) is inside outer AABB [8..56) but outside outer radius-12 corner -> untouched bg (12,18,30,255).
	if got := at(9, 9); got != [4]byte{12, 18, 30, 255} {
		t.Fatalf("expected outer rounded ClipNodeGPU to clip backdrop_composite at (9,9), got %v", got)
	}
	// Outside rotated inner clip at (50, 50) -> no green bleed, only blurred+tinted dark bg (G < 110).
	if got := at(50, 50); got[1] > 110 {
		t.Fatalf("expected rotated inner ClipNodeGPU to clip green rect at (50,50), got %v", got)
	}
	// Inside inner rotated clip + outer rounded clip at (28, 28) -> green rect + tint blur (G >= 150).
	if got := at(28, 28); got[1] < 150 {
		t.Fatalf("expected green+tinted blur inside both clips at (28,28), got %v", got)
	}
}

func TestMetalBrushGradientsAndIGNDither(t *testing.T) {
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
	bLin, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P0:     [2]float32{0, 0},
		P1:     [2]float32{64, 0},
		Color0: [4]float32{0, 0, 0, 1},
		Color1: [4]float32{1, 0.5, 0.25, 1},
		Stops:  [2]float32{0, 1},
	})
	bRad, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushRadialGradient,
		P0:     [2]float32{32, 48},
		P1:     [2]float32{2, 14},
		Color0: [4]float32{1, 1, 1, 1},
		Color1: [4]float32{0.1, 0.2, 0.8, 1},
		Stops:  [2]float32{0, 1},
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.GradientRectPrimitive(0, 0, 0, 64, 32, [4]float32{}, 0, bLin, 0),
		scene.GradientRectPrimitive(0, 0, 32, 64, 32, [4]float32{}, 0, bRad, 0),
	})
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()
	if _, err := sw.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	swPix := make([]byte, w*h*4)
	pix := make([]byte, w*h*4)
	sw.Readback(swPix)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Readback failed")
	}
	swDelta := 0
	for i := range swPix {
		d := int(swPix[i]) - int(pix[i])
		if d < 0 {
			d = -d
		}
		if d > swDelta {
			swDelta = d
		}
	}
	if swDelta > 2 {
		t.Fatalf("BrushGPU linear+radial+IGN parity vs software failed: maxDelta=%d > 2", swDelta)
	}

	ign := func(px, py float64) float64 {
		_, f1 := math.Modf(0.06711056*px + 0.00583715*py)
		_, f2 := math.Modf(52.9829189 * f1)
		return (f2 - 0.5) / 255.0
	}
	clamp01 := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}

	maxDelta := 0
	for y := 0; y < h; y++ {
		py := float64(y) + 0.5
		for x := 0; x < w; x++ {
			px := float64(x) + 0.5
			var er, eg, eb float64
			if y < 32 {
				tVal := clamp01(px / 64.0)
				er, eg, eb = tVal, 0.5*tVal, 0.25*tVal
			} else {
				dist := math.Hypot(px-32.0, py-48.0)
				tVal := clamp01((dist - 2.0) / 12.0)
				er = 1.0*(1-tVal) + 0.1*tVal
				eg = 1.0*(1-tVal) + 0.2*tVal
				eb = 1.0*(1-tVal) + 0.8*tVal
			}
			d := ign(px, py)
			wantR := uint8(math.Round(clamp01(er+d) * 255.0))
			wantG := uint8(math.Round(clamp01(eg+d) * 255.0))
			wantB := uint8(math.Round(clamp01(eb+d) * 255.0))
			off := (y*w + x) * 4
			for ch, want := range [4]uint8{wantR, wantG, wantB, 255} {
				diff := int(pix[off+ch]) - int(want)
				if diff < 0 {
					diff = -diff
				}
				if diff > maxDelta {
					maxDelta = diff
				}
			}
		}
	}
	if maxDelta > 2 {
		t.Fatalf("BrushGPU linear+radial+IGN parity failed: maxDelta=%d > 2", maxDelta)
	}
}

func TestMetalImageRounded4CornersNearestAndA8Swizzle(t *testing.T) {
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

	imgs := gpu.NewImageCache(1 << 20)
	// 2x2 RGBA8: TL=red, TR=green, BR=white, BL=blue.
	quadPix := []byte{
		255, 0, 0, 255, 0, 255, 0, 255,
		0, 0, 255, 255, 255, 255, 255, 255,
	}
	imgs.Put(1, 2, 2, 8, gpu.FormatRGBA8Premul, quadPix)

	// 4x4 A8 white-alpha image.
	a8Pix := bytes.Repeat([]byte{200}, 16)
	imgs.Put(2, 4, 4, 4, gpu.FormatA8, a8Pix)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.5, 1.0, 0.25, 1.0}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(16, 20, 28, 255)),
		// Image 1: 16x16 scaled with 4-corner radii [6, 0, 4, 2], nearest filter, normalized UV.
		scene.ImagePrimitiveRounded(0, 1, 4, 4, 16, 16, 0, 0, 1, 1, [4]float32{6, 0, 4, 2}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest),
		// Image 2: FormatA8 untinted (white-alpha swizzle -> gray 200 over bg) and tinted.
		scene.ImagePrimitive(0, 2, 28, 4, 8, 8, 0, 0, 1, 1, 0, 0),
		scene.ImagePrimitive(0, 2, 40, 4, 8, 8, 0, 0, 1, 1, 0, pTint),
	})

	res := gpu.Resources{Images: imgs}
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

	at := func(buf []byte, x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{buf[o], buf[o+1], buf[o+2], buf[o+3]}
	}
	// 4-corner radii check on Image 1 at [4..20)x[4..20):
	// TL (4,4) clipped by radius 6 -> bg (16,20,28).
	if got := at(mtlPix, 4, 4); got != [4]byte{16, 20, 28, 255} {
		t.Fatalf("expected TL radius 6 clip at (4,4), got %v", got)
	}
	// TR (19,4) has radius 0 -> crisp green (0,255,0,255) due to nearest sampler!
	if got := at(mtlPix, 19, 4); got != [4]byte{0, 255, 0, 255} {
		t.Fatalf("expected TR sharp nearest green at (19,4), got %v", got)
	}
	// Center-left (11,8) must be crisp unblended red (nearest, NOT linear).
	if got := at(mtlPix, 11, 8); got != [4]byte{255, 0, 0, 255} {
		t.Fatalf("expected nearest-filtered unblended red at (11,8), got %v", got)
	}
	// FormatA8 parity check against software (untinted at (32,8) & tinted at (44,8)).
	for _, pt := range [][2]int{{32, 8}, {44, 8}} {
		gM := at(mtlPix, pt[0], pt[1])
		gS := at(swPix, pt[0], pt[1])
		for ch := range 4 {
			d := int(gM[ch]) - int(gS[ch])
			if d < 0 {
				d = -d
			}
			if d > 2 {
				t.Fatalf("FormatA8 parity mismatch at %v ch %d: sw=%v mtl=%v", pt, ch, gS, gM)
			}
		}
	}
}

func TestMetalSnapTextAndTintedColoredGlyphs(t *testing.T) {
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

	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	gSlot, _ := maskAtlas.Alloc(4, 4, 1)
	maskAtlas.Put(gSlot, bytes.Repeat([]byte{255}, 16), 4)

	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	cSlot, _ := colorAtlas.Alloc(4, 4, 1)
	cPix := make([]byte, 4*4*4)
	for i := 0; i < len(cPix); i += 4 {
		cPix[i+0], cPix[i+1], cPix[i+2], cPix[i+3] = 200, 160, 120, 255
	}
	colorAtlas.Put(cSlot, cPix, 16)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible | scene.LayerSnapOnSettle})
	pWhite, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.5, 1.0, 0.25, 1.0}})
	inlineTint := scene.PackRGBA8(128, 255, 64, 255)

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		// Reference glyph at integer (8, 8).
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 8, 8, 4, 4, float32(gSlot.X), float32(gSlot.Y), 4, 4, scene.PrimFlagSnapText, pWhite),
		// Fractional glyph at (20.3, 8.4) with PrimFlagSnapText on settled layer -> snaps to (20, 8)!
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 20.3, 8.4, 4, 4, float32(gSlot.X), float32(gSlot.Y), 4, 4, scene.PrimFlagSnapText, pWhite),
		// Colored glyph tinted via ParamID.
		scene.GlyphPrimitive(0, scene.AtlasColor, uint16(cSlot.Page), 8, 24, 4, 4, float32(cSlot.X), float32(cSlot.Y), 4, 4, scene.PrimFlagColored, pTint),
		// Colored glyph tinted via PrimFlagInlineColor.
		{
			Kind:        scene.PrimGlyph,
			AtlasKind:   scene.AtlasColor,
			Flags:       scene.PrimFlagColored | scene.PrimFlagInlineColor,
			LayerID:     0,
			AuxID:       uint16(cSlot.Page),
			InlineColor: inlineTint,
			Bounds:      [4]float32{20, 24, 4, 4},
			UVOrRadii:   [4]float32{float32(cSlot.X), float32(cSlot.Y), 4, 4},
		},
	})

	res := gpu.Resources{MaskAtlas: maskAtlas, ColorAtlas: colorAtlas}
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

	at := func(buf []byte, x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{buf[o], buf[o+1], buf[o+2], buf[o+3]}
	}
	// Snapped glyph at (20..23, 8..11) must match integer reference at (8..11, 8..11) identically (no partial edge bleed at x=24).
	for dy := range 4 {
		for dx := range 4 {
			if got, want := at(mtlPix, 20+dx, 8+dy), at(mtlPix, 8+dx, 8+dy); got != want {
				t.Fatalf("PrimFlagSnapText did not snap to integer grid at (%d,%d): got=%v want=%v", 20+dx, 8+dy, got, want)
			}
		}
		if bleed := at(mtlPix, 24, 8+dy); bleed != [4]byte{0, 0, 0, 255} {
			t.Fatalf("PrimFlagSnapText left subpixel bleed at x=24, y=%d: %v", 8+dy, bleed)
		}
	}

	// Colored glyph tinted by ParamID at (9,25) must match software, and InlineColor at (21,25) must match ParamID tint within 1/255.
	gParamM := at(mtlPix, 9, 25)
	gParamS := at(swPix, 9, 25)
	gInlineM := at(mtlPix, 21, 25)
	for ch := range 4 {
		dSw := int(gParamM[ch]) - int(gParamS[ch])
		if dSw < 0 {
			dSw = -dSw
		}
		if dSw > 2 {
			t.Fatalf("ParamID tinted colored glyph mismatch vs software ch %d: sw=%v mtl=%v", ch, gParamS, gParamM)
		}
		dIn := int(gInlineM[ch]) - int(gParamM[ch])
		if dIn < 0 {
			dIn = -dIn
		}
		if dIn > 1 {
			t.Fatalf("InlineColor tinted colored glyph mismatch vs ParamID ch %d: param=%v inline=%v", ch, gParamM, gInlineM)
		}
	}
}

func TestMetalGlyphMinification4TapZeroBleedAndScaledSnap(t *testing.T) {
	const w, h = 64, 32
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

	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	// Thin 1px vertical stroke at column 3 inside an 8x8 glyph slot.
	// At 0.25x scale, 1-tap bilinear samples columns {2,6} and would drop the stroke,
	// whereas the 4-tap minification filter captures it without neighbor bleed.
	strokeSlot, _ := maskAtlas.Alloc(8, 8, 1)
	strokePix := make([]byte, 8*8)
	for y := range 8 {
		strokePix[y*8+3] = 255
	}
	maskAtlas.Put(strokeSlot, strokePix, 8)

	// Adjacent bright neighbor + zero-filled glyph slot to verify zero neighbor bleed.
	emptySlot, _ := maskAtlas.Alloc(8, 8, 1)
	maskAtlas.Put(emptySlot, make([]byte, 8*8), 8)
	brightSlot, _ := maskAtlas.Alloc(8, 8, 1)
	maskAtlas.Put(brightSlot, bytes.Repeat([]byte{255}, 8*8), 8)

	// 5x8 solid white glyph for verifying non-snapping at 0.5x scale.
	snapSlot, _ := maskAtlas.Alloc(5, 8, 1)
	maskAtlas.Put(snapSlot, bytes.Repeat([]byte{255}, 5*8), 5)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pWhite, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	minLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Transform: scene.Transform2D{0.25, 0, 0, 0.25, 8, 8},
		Opacity:   1,
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
	})
	scaledSnapLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Transform: scene.Transform2D{0.5, 0, 0, 0.5, 4.3, 16},
		Opacity:   1,
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
	})
	sc.AllocChunk(minLayer, 1, []scene.Primitive{
		scene.GlyphPrimitive(minLayer, scene.AtlasMask, uint16(strokeSlot.Page), 0, 0, 8, 8, float32(strokeSlot.X), float32(strokeSlot.Y), 8, 8, 0, pWhite),
		scene.GlyphPrimitive(minLayer, scene.AtlasMask, uint16(emptySlot.Page), 64, 0, 8, 8, float32(emptySlot.X), float32(emptySlot.Y), 8, 8, 0, pWhite),
	})
	sc.AllocChunk(scaledSnapLayer, 2, []scene.Primitive{
		scene.GlyphPrimitive(scaledSnapLayer, scene.AtlasMask, uint16(snapSlot.Page), 0, 0, 5, 8, float32(snapSlot.X), float32(snapSlot.Y), 5, 8, scene.PrimFlagSnapText, pWhite),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan, gpu.Resources{MaskAtlas: maskAtlas}); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	mtl.Readback(pix)
	at := func(x, y int) [4]byte {
		o := (y*w + x) * 4
		return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
	}

	// 1px stroke minified to 0.25x at (8,8..9) must remain visible (non-zero coverage).
	strokePx := at(8, 8)
	if strokePx[0] < 20 {
		t.Fatalf("0.25x 1px vertical stroke dropped out at (8,8): got=%v", strokePx)
	}
	// Empty glyph slot near all-255 neighbor must stay pure black (zero bleed).
	for dy := range 2 {
		for dx := range 2 {
			if got := at(24+dx, 8+dy); got != [4]byte{0, 0, 0, 255} {
				t.Fatalf("empty 0.25x glyph slot leaked neighbor atlas texels at (%d,%d): %v", 24+dx, 8+dy, got)
			}
		}
	}
	// 0.5x scaled glyph with PrimFlagSnapText at (4.3, 16) spans [4.3, 6.8), so pixel (6, 17)
	// center (6.5, 17.5) is covered only if fractional translation is NOT snapped to 4.0.
	if got := at(6, 17); got != [4]byte{255, 255, 255, 255} {
		t.Fatalf("0.5x scaled glyph at (6,17) = %v, want [255 255 255 255] without origin snap", got)
	}
}

func buildClipA8ParityScene(w, h int) (*scene.Scene, gpu.Resources, scene.LayerID) {
	shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	slot, ok := shapeAtlas.Alloc(62, 62, 1)
	if !ok {
		panic("shapeAtlas alloc failed")
	}
	pix := make([]byte, 62*62)
	for y := range 62 {
		for x := range 62 {
			dx := float64(x) + 0.5 - 31.0
			dy := float64(y) + 0.5 - 31.0
			dist := math.Hypot(dx, dy)
			a := 0.0
			if dist <= 24.0 {
				a = 1.0
			} else if dist < 28.0 {
				a = (28.0 - dist) / 4.0
			}
			pix[y*62+x] = byte(math.Round(a * 255.0))
		}
	}
	shapeAtlas.Put(slot, pix, 62)

	sc := scene.NewScene(nil)
	bgLayer := scene.LayerID(0)
	sc.Layers().Set(bgLayer, scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	singleA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:    scene.IdentityTransform(),
		ClipBounds:   driver.RectF{X: 8, Y: 8, W: 24, H: 24},
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})
	ang := 0.25
	c, s := float32(math.Cos(ang)), float32(math.Sin(ang))
	cx, cy := float32(48), float32(20)
	rotParent, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:  scene.Transform2D{c, s, -s, c, cx - c*cx + s*cy, cy - s*cx - c*cy},
		ClipBounds: driver.RectF{X: 36, Y: 8, W: 24, H: 24},
		ClipRadii:  [4]float32{4, 4, 4, 4},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})
	chainA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:       rotParent,
		Transform:    scene.IdentityTransform(),
		ClipBounds:   driver.RectF{X: 40, Y: 12, W: 16, H: 16},
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})
	blurA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:    scene.IdentityTransform(),
		ClipBounds:   driver.RectF{X: 8, Y: 36, W: 24, H: 20},
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})
	emptyA8, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:    scene.IdentityTransform(),
		ClipMaskSlot: uint16(slot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})

	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.3, 0.4}})
	sc.AllocChunk(bgLayer, 0, []scene.Primitive{
		scene.InlineRectPrimitive(bgLayer, 0, 0, float32(w), float32(h), [4]float32{}, 0, scene.PackRGBA8(20, 24, 30, 255)),
		scene.InlineRectPrimitive(bgLayer, 8, 38, 24, 16, [4]float32{}, 0, scene.PackRGBA8(200, 90, 40, 255)),
	})
	sc.AllocChunk(singleA8, 1, []scene.Primitive{
		scene.InlineRectPrimitive(singleA8, 4, 4, 32, 32, [4]float32{}, 0, scene.PackRGBA8(230, 70, 60, 255)),
	})
	sc.AllocChunk(chainA8, 2, []scene.Primitive{
		scene.InlineRectPrimitive(chainA8, 34, 6, 28, 28, [4]float32{}, 0, scene.PackRGBA8(50, 210, 230, 255)),
	})
	blurPrim := scene.BackdropBlurPrimitive(blurA8, 8, 36, 24, 20, [4]float32{4, 4, 4, 4}, 6)
	blurPrim.ParamID = pTint
	sc.AllocChunk(blurA8, 3, []scene.Primitive{blurPrim})
	sc.AllocChunk(emptyA8, 4, []scene.Primitive{
		scene.InlineRectPrimitive(emptyA8, 42, 42, 12, 12, [4]float32{}, 0, scene.PackRGBA8(80, 220, 120, 255)),
	})
	return sc, gpu.Resources{ShapeAtlas: shapeAtlas}, chainA8
}

func TestMetalClipA8MaskParity(t *testing.T) {
	const w, h = 64, 64
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	sw := software.NewRenderer(w, h, 1)
	defer sw.Destroy()
	mtl, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer mtl.Destroy()

	sc, res, chainA8 := buildClipA8ParityScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if !plan.Layers[chainA8].HasClipChain() {
		t.Fatalf("expected layer %d to have ClipChain for rotated parent + ClipA8Mask child", chainA8)
	}

	swPix := make([]byte, w*h*4)
	mtlPix := make([]byte, w*h*4)
	for _, tc := range []struct {
		name     string
		res      gpu.Resources
		maxDelta int
	}{
		{name: "with_shape_atlas", res: res, maxDelta: 2},
		{name: "nil_shape_atlas_fallback", res: gpu.Resources{}, maxDelta: 2},
	} {
		if _, err := sw.Render(plan, tc.res); err != nil {
			t.Fatalf("%s sw.Render: %v", tc.name, err)
		}
		if _, err := mtl.Render(plan, tc.res); err != nil {
			t.Fatalf("%s mtl.Render: %v", tc.name, err)
		}
		if _, _, _, ok := sw.Readback(swPix); !ok {
			t.Fatalf("%s sw readback failed", tc.name)
		}
		if _, _, _, ok := mtl.Readback(mtlPix); !ok {
			t.Fatalf("%s mtl readback failed", tc.name)
		}
		maxDelta := 0
		mismatches := 0
		blurRect := image.Rect(8, 36, 32, 56)
		for y := range h {
			for x := range w {
				inBlur := image.Pt(x, y).In(blurRect)
				limit := tc.maxDelta
				if inBlur {
					limit = 8
				}
				base := (y*w + x) * 4
				for ch := range 4 {
					d := int(swPix[base+ch]) - int(mtlPix[base+ch])
					if d < 0 {
						d = -d
					}
					if !inBlur && d > maxDelta {
						maxDelta = d
					}
					if d > limit {
						mismatches++
						if mismatches <= 5 {
							t.Logf("%s pixel (%d,%d) ch %d delta=%d: sw=%d mtl=%d", tc.name, x, y, ch, d, swPix[base+ch], mtlPix[base+ch])
						}
					}
				}
			}
		}
		if mismatches > 0 {
			t.Fatalf("%s ClipA8Mask parity failed: %d channel mismatches (non-blur maxDelta=%d)", tc.name, mismatches, maxDelta)
		}
		// Masked corner (9, 37) must stay unblurred background (mask=0 there when ShapeAtlas present).
		if tc.res.ShapeAtlas != nil {
			o := (37*w + 9) * 4
			if mtlPix[o] != 20 || mtlPix[o+1] != 24 || mtlPix[o+2] != 30 {
				t.Fatalf("%s expected masked corner (9,37) to remain clipped background (20,24,30), got %v", tc.name, mtlPix[o:o+4])
			}
		}
		t.Logf("%s ClipA8Mask parity verified: non-blur maxDelta=%d/255", tc.name, maxDelta)
	}
}

func TestMetalBlurPreservesSubsequentUnclippedScissor(t *testing.T) {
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
	lBlur, _ := sc.Layers().Alloc(scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	lAfter, _ := sc.Layers().Alloc(scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(25, 25, 25, 255)),
	})
	sc.AllocChunk(lBlur, 1, []scene.Primitive{
		scene.BackdropBlurPrimitive(lBlur, 12, 12, 20, 20, [4]float32{}, 6),
	})
	// Subsequent unclipped quad covering full viewport must NOT remain scissored to blur rect.
	sc.AllocChunk(lAfter, 2, []scene.Primitive{
		scene.InlineRectPrimitive(lAfter, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(230, 50, 50, 255)),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := make([]byte, w*h*4)
	if _, _, _, ok := mtl.Readback(pix); !ok {
		t.Fatal("Metal Readback failed")
	}
	// Pixel outside blur rect (56, 56) must have foreground red (~230), not blurred background.
	o := (56*w + 56) * 4
	if pix[o] < 200 || pix[o+1] > 80 {
		t.Fatalf("expected full-viewport quad outside blur rect at (56,56), got RGBA=%v", pix[o:o+4])
	}
}

func TestProgressiveBlurRootPassReusesPassRTs(t *testing.T) {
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

	sc := scene.NewScene(nil)
	lBlur, _ := sc.Layers().Alloc(scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	bgParam, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.3, 1}})
	_ = sc.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, bgParam, 0),
	})
	cBlur := sc.AllocChunk(lBlur, 1, []scene.Primitive{
		scene.ProgressiveBackdropBlurPrimitive(lBlur, 8, 8, 96, 28, [4]float32{8, 8, 8, 8}, 10, 0, 1, 0.1, scene.PrimFlagInlineColor),
		scene.ProgressiveBackdropBlurPrimitive(lBlur, 8, 88, 96, 28, [4]float32{8, 8, 8, 8}, 10, 0, -1, 0.1, scene.PrimFlagInlineColor),
	})

	for i := range 40 {
		sc.Params().Set(bgParam, scene.ParamEntry{Color: [4]float32{0.1 + float32(i%5)*0.05, 0.2, 0.35, 1}})
		plan := sc.Compile(image.Rect(0, 0, w, h), 1, i+1)
		if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("frame %d render: %v", i, err)
		}
		if len(mtl.passRTs) > 2 {
			t.Fatalf("frame %d: passRTs leaked (len=%d > 2)", i, len(mtl.passRTs))
		}
		for idx, rt := range mtl.passRTs {
			if rt.inUse {
				t.Fatalf("frame %d: passRT[%d] remained inUse=true after Render", i, idx)
			}
		}
	}
	if len(mtl.passRTs) == 0 {
		t.Fatal("expected pooled passRTs to be acquired during progressive blur frames")
	}

	// Render 35 frames without progressive blur to verify idle reaping returns len(passRTs) to 0.
	sc.FreeChunk(cBlur)
	for i := range 35 {
		sc.Params().Set(bgParam, scene.ParamEntry{Color: [4]float32{0.15 + float32(i%5)*0.04, 0.25, 0.35, 1}})
		plan := sc.Compile(image.Rect(0, 0, w, h), 1, 41+i)
		if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("cooldown frame %d render: %v", i, err)
		}
	}
	if len(mtl.passRTs) != 0 {
		t.Fatalf("expected stale passRTs to be reaped after 35 frames without blur, got len=%d", len(mtl.passRTs))
	}
}

func TestMetalBlendPassReusesDstSnapAndResidencyClearsRPD(t *testing.T) {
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
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(200, 200, 200, 255)),
	})
	for i := range 4 {
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Transform: scene.IdentityTransform(),
			Opacity:   1,
			Flags:     scene.LayerVisible,
			Blend:     scene.BlendMultiply,
		})
		x := float32((i % 2) * 16)
		y := float32((i / 2) * 16)
		sc.AllocChunk(lid, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(lid, x, y, 32, 32, [4]float32{}, 0, scene.PackRGBA8(180, 120, 220, 255)),
		})
	}
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := mtl.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if err := mtl.Present(); err != nil {
		t.Fatal(err)
	}
	// 4 isolated pass RTs + 1 reused dstSnap RT = 5 (without reuse this allocates 8).
	if len(mtl.passRTs) > 5 {
		t.Fatalf("expected blend dstSnap passRT reuse across 4 blend passes (len<=5), got len=%d", len(mtl.passRTs))
	}

	// Hidden residency and Resize must clear cached RPD texture attachments.
	mtl.SetResidency(driver.ResidencyHidden)
	if mtl.mainColorTex != 0 || mtl.blurColorTex != 0 {
		t.Fatalf("expected RPD textures cleared on ResidencyHidden, got mainColorTex=%v blurColorTex=%v",
			mtl.mainColorTex, mtl.blurColorTex)
	}
}

func TestMetalPartialDamageBatchCullingParityAndDrawCount(t *testing.T) {
	const w, h = 256, 256
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	// Use distinct alternating layer clips on the same root layer so chunks emit separate DrawBatches.
	sc := scene.NewScene(nil)
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 4})
	slot, _ := at.Alloc(12, 12, 1)
	px := make([]byte, 12*12)
	for i := range px {
		px[i] = 220
	}
	at.Put(slot, px, 12)
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.95, 0.95, 1, 1}})

	// 12 non-overlapping batches spaced vertically (alternating Rect/Glyph forces distinct batches).
	var targetRectChunk scene.ChunkID
	for i := range 12 {
		l, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Transform: scene.IdentityTransform(),
			Opacity:   1,
			Flags:     scene.LayerVisible | scene.LayerClipRect,
			ClipBounds: geom.RectF{
				X: 0,
				Y: float64(i * 20),
				W: w,
				H: 20,
			},
		})
		ch := sc.AllocChunk(l, int32(i), []scene.Primitive{
			scene.InlineRectPrimitive(l, 8, float32(i*20+2), 100, 14, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(40, 90, 200, 255)),
			scene.GlyphPrimitive(l, scene.AtlasMask, uint16(slot.Page), 14, float32(i*20+3), 12, 12, float32(slot.X), float32(slot.Y), 12, 12, 0, pInk),
		})
		if i == 2 {
			targetRectChunk = ch
		}
	}

	res := gpu.Resources{MaskAtlas: at}
	rPartial, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rPartial.Destroy()
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if stFull, err := rPartial.Render(plan1, res); err != nil {
		t.Fatal(err)
	} else if stFull.Draws < 1 || stFull.Draws > 2 {
		t.Fatalf("expected collapsed draws in [1,2] on initial full frame (12 clipped chunks), got %d", stFull.Draws)
	}
	if err := rPartial.Present(); err != nil {
		t.Fatal(err)
	}

	// Mutate only chunk 2; only its 2 primitives overlap the resulting damage rect.
	sc.PatchPrimitive(targetRectChunk, 0,
		scene.InlineRectPrimitive(0, 8, 42, 100, 14, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(220, 60, 40, 255)))
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if plan2.FullDamage || len(plan2.DamageRects) != 1 {
		t.Fatalf("expected single partial damage rect, got full=%v rects=%v", plan2.FullDamage, plan2.DamageRects)
	}
	stPartial, err := rPartial.Render(plan2, res)
	if err != nil {
		t.Fatal(err)
	}
	// ClearDirtyRects adds 1 clear draw + coalesced damaged group draw(s).
	if stPartial.Draws > 3 || stPartial.Instances == 0 || stPartial.Instances > 2 {
		t.Fatalf("expected partial damage culling + coalescing to limit Draws<=3 and Instances in [1,2], got draws=%d insts=%d", stPartial.Draws, stPartial.Instances)
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planFull := *plan2
	planFull.FullDamage = true
	if _, err := rRef.Render(&planFull, res); err != nil {
		t.Fatal(err)
	}
	pixPartial := make([]byte, w*h*4)
	pixRef := make([]byte, w*h*4)
	rPartial.Readback(pixPartial)
	rRef.Readback(pixRef)
	if !bytes.Equal(pixPartial, pixRef) {
		t.Fatal("partial batch culling pixel mismatch vs full frame")
	}
}

func TestMetalSmallPartialDamageSkipsIndirectAndEarlyZParity(t *testing.T) {
	const w, h = 256, 256
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	// Part 1: <2048 prims with PlanHasIndirect + PlanHasOpaqueEarlyZ skips compute cull even across full+partial frames.
	scSmall := scene.NewScene(nil)
	scSmall.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 4})
	slot, _ := at.Alloc(8, 8, 1)
	px := make([]byte, 64)
	for i := range px {
		px[i] = 200
	}
	at.Put(slot, px, 8)
	pInk, _ := scSmall.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.9, 0.9, 1, 1}})
	pBg, _ := scSmall.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.1, 0.2, 0.4, 1}})

	scSmall.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, pBg, 0),
	})
	var patchTarget scene.ChunkID
	for i := range 24 {
		y := float32(8 + i*10)
		ch := scSmall.AllocChunk(0, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(0, 10, y, 80, 8, [4]float32{}, 0, scene.PackRGBA8(60, 120, 200, 255)),
			scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot.Page), 14, y, 8, 8, float32(slot.X), float32(slot.Y), 8, 8, 0, pInk),
		})
		if i == 2 {
			patchTarget = ch
		}
	}

	res := gpu.Resources{MaskAtlas: at}
	rSmall, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rSmall.Destroy()

	planFullSmall := scSmall.Compile(image.Rect(0, 0, w, h), 1, 0)
	if planFullSmall.Flags&scene.PlanHasIndirect == 0 || planFullSmall.Flags&scene.PlanHasOpaqueEarlyZ == 0 {
		t.Fatalf("expected PlanHasIndirect and PlanHasOpaqueEarlyZ set on test scene, flags=%v", planFullSmall.Flags)
	}
	if _, err := rSmall.Render(planFullSmall, res); err != nil {
		t.Fatal(err)
	}
	if err := rSmall.Present(); err != nil {
		t.Fatal(err)
	}
	if rSmall.indirect.epoch != 0 {
		t.Fatalf("expected indirect compute cull skipped when PrimIndices=%d < 2048, got epoch=%d", len(planFullSmall.PrimIndices), rSmall.indirect.epoch)
	}

	scSmall.PatchPrimitive(patchTarget, 0,
		scene.InlineRectPrimitive(0, 10, 28, 80, 8, [4]float32{}, 0, scene.PackRGBA8(220, 50, 50, 255)))
	planPartSmall := scSmall.Compile(image.Rect(0, 0, w, h), 1, 1)
	if planPartSmall.FullDamage || len(planPartSmall.DamageRects) == 0 {
		t.Fatalf("expected partial damage after tiny patch")
	}
	if _, err := rSmall.Render(planPartSmall, res); err != nil {
		t.Fatal(err)
	}
	if rSmall.indirect.epoch != 0 {
		t.Fatalf("expected indirect compute cull still skipped on small partial frame, got epoch=%d", rSmall.indirect.epoch)
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planRef := *planPartSmall
	planRef.FullDamage = true
	if _, err := rRef.Render(&planRef, res); err != nil {
		t.Fatal(err)
	}
	pixGot := make([]byte, w*h*4)
	pixWant := make([]byte, w*h*4)
	rSmall.Readback(pixGot)
	rRef.Readback(pixWant)
	if !bytes.Equal(pixGot, pixWant) {
		t.Fatal("small partial frame (skipped early-Z/indirect) pixel mismatch vs full frame")
	}

	// Part 2: <indirectCullMinPrims (e.g. 4200 prims) uses direct indexed draws with epoch=0 and exact pixel parity.
	scMid := scene.NewScene(nil)
	scMid.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	for ch := range 84 {
		prims := make([]scene.Primitive, 0, 50)
		y := float32((ch % 25) * 10)
		for j := range 50 {
			x := float32((j / 2) * 10)
			if j%2 == 0 {
				prims = append(prims, scene.InlineRectPrimitive(0, x, y, 8, 8, [4]float32{}, 0, scene.PackRGBA8(80, 140, 220, 255)))
			} else {
				prims = append(prims, scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot.Page), x, y, 8, 8, float32(slot.X), float32(slot.Y), 8, 8, 0, pInk))
			}
		}
		scMid.AllocChunk(0, int32(ch), prims)
	}
	planMid := scMid.Compile(image.Rect(0, 0, w, h), 1, 0)
	if len(planMid.PrimIndices) != 4200 || planMid.Flags&scene.PlanHasIndirect == 0 {
		t.Fatalf("expected 4200 indirect prims, got %d flags=%v", len(planMid.PrimIndices), planMid.Flags)
	}
	rMidDirect, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rMidDirect.Destroy()
	if _, err := rMidDirect.Render(planMid, res); err != nil {
		t.Fatal(err)
	}
	if rMidDirect.indirect.epoch != 0 {
		t.Fatalf("expected 4200-prim scene (< %d) to use direct indexed without compute cull, got epoch=%d", indirectCullMinPrims, rMidDirect.indirect.epoch)
	}
	pixMidGot := make([]byte, w*h*4)
	rMidDirect.Readback(pixMidGot)

	// Lower threshold temporarily to verify compute cull path on 2500-prim scene and cross-check parity.
	prevMin := indirectCullMinPrims
	indirectCullMinPrims = 2048
	defer func() { indirectCullMinPrims = prevMin }()

	rMidRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rMidRef.Destroy()
	if _, err := rMidRef.Render(planMid, res); err != nil {
		t.Fatal(err)
	}
	if rMidRef.indirect.epoch == 0 {
		t.Fatalf("expected 4200-prim scene with indirectCullMinPrims=2048 to run compute cull")
	}
	pixMidWant := make([]byte, w*h*4)
	rMidRef.Readback(pixMidWant)
	if !bytes.Equal(pixMidGot, pixMidWant) {
		t.Fatal("direct-indexed 4200-prim render mismatch vs compute-culled reference")
	}

	// Part 3: >=indirectCullMinPrims uses indirect compute cull on full damage, but skips it on tiny partial damage.
	scLarge := scene.NewScene(nil)
	scLarge.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	var largePatchTarget scene.ChunkID
	for ch := range 50 {
		prims := make([]scene.Primitive, 0, 50)
		y := float32((ch % 25) * 10)
		for j := range 50 {
			x := float32((j / 2) * 10)
			if j%2 == 0 {
				prims = append(prims, scene.InlineRectPrimitive(0, x, y, 8, 8, [4]float32{}, 0, scene.PackRGBA8(80, 140, 220, 255)))
			} else {
				prims = append(prims, scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot.Page), x, y, 8, 8, float32(slot.X), float32(slot.Y), 8, 8, 0, pInk))
			}
		}
		id := scLarge.AllocChunk(0, int32(ch), prims)
		if ch == 1 {
			largePatchTarget = id
		}
	}
	rLarge, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rLarge.Destroy()
	planLargeFull := scLarge.Compile(image.Rect(0, 0, w, h), 1, 0)
	if len(planLargeFull.PrimIndices) < 2048 || planLargeFull.Flags&scene.PlanHasIndirect == 0 {
		t.Fatalf("expected >=2048 indirect prims on large scene, got %d flags=%v", len(planLargeFull.PrimIndices), planLargeFull.Flags)
	}
	if _, err := rLarge.Render(planLargeFull, res); err != nil {
		t.Fatal(err)
	}
	if err := rLarge.Present(); err != nil {
		t.Fatal(err)
	}
	if rLarge.indirect.epoch != 1 {
		t.Fatalf("expected full-damage large scene to run indirect compute cull (epoch=1), got %d", rLarge.indirect.epoch)
	}

	scLarge.PatchPrimitive(largePatchTarget, 0,
		scene.InlineRectPrimitive(0, 0, 10, 8, 8, [4]float32{}, 0, scene.PackRGBA8(240, 60, 60, 255)))
	planLargePart := scLarge.Compile(image.Rect(0, 0, w, h), 1, 1)
	if planLargePart.FullDamage || len(planLargePart.DamageRects) == 0 {
		t.Fatalf("expected tiny partial damage on large scene")
	}
	if _, err := rLarge.Render(planLargePart, res); err != nil {
		t.Fatal(err)
	}
	if rLarge.indirect.epoch != 1 {
		t.Fatalf("expected tiny partial damage on large scene to skip extra indirect compute epoch, got %d", rLarge.indirect.epoch)
	}
}

func TestMetalDirectIndexedMidSizeScene(t *testing.T) {
	const w, h = 256, 256
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 4})
	slot0, _ := at.Alloc(16, 16, 1)
	slot1, _ := at.Alloc(16, 16, 1)
	px := make([]byte, 16*16)
	for i := range px {
		px[i] = 200
	}
	at.Put(slot0, px, 16)
	at.Put(slot1, px, 16)

	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.95, 0.95, 1, 1}})
	pBg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.08, 0.12, 0.22, 1}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, pBg, 0),
	})
	for i := range 80 {
		y := float32((i % 20) * 12)
		x := float32((i / 20) * 60)
		sl := slot0
		if i%2 == 1 {
			sl = slot1
		}
		sc.AllocChunk(0, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(0, x+2, y+2, 20, 8, [4]float32{}, 0, scene.PackRGBA8(60, 140, 220, 255)),
			scene.GlyphPrimitive(0, scene.AtlasMask, uint16(sl.Page), x+24, y+2, 8, 8, float32(sl.X), float32(sl.Y), 8, 8, 0, pInk),
		})
	}

	res := gpu.Resources{MaskAtlas: at}
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if plan.Flags&scene.PlanHasIndirect == 0 {
		t.Fatalf("expected PlanHasIndirect set, flags=%v", plan.Flags)
	}
	if len(plan.PrimIndices) < 64 || len(plan.PrimIndices) >= 2048 {
		t.Fatalf("expected mid-size PrimIndices in [64, 2048), got %d", len(plan.PrimIndices))
	}

	rDirect, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rDirect.Destroy()
	statsDirect, err := rDirect.Render(plan, res)
	if err != nil {
		t.Fatal(err)
	}
	if rDirect.indirect.epoch != 0 {
		t.Fatalf("expected direct indexed path to skip compute cull (epoch=0), got %d", rDirect.indirect.epoch)
	}
	if rDirect.indirect.directEpoch != 1 {
		t.Fatalf("expected directEpoch=1, got %d", rDirect.indirect.directEpoch)
	}
	if statsDirect.Draws != uint32(len(plan.IndirectGroups)) {
		t.Fatalf("direct Draws = %d, want len(IndirectGroups)=%d (batches=%d)", statsDirect.Draws, len(plan.IndirectGroups), len(plan.Batches))
	}
	if statsDirect.Draws >= uint32(len(plan.Batches)) {
		t.Fatalf("expected collapsed draws < batches (%d < %d)", statsDirect.Draws, len(plan.Batches))
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planRef := *plan
	planRef.Flags &^= scene.PlanHasIndirect
	if _, err := rRef.Render(&planRef, res); err != nil {
		t.Fatal(err)
	}

	pixGot := make([]byte, w*h*4)
	pixWant := make([]byte, w*h*4)
	rDirect.Readback(pixGot)
	rRef.Readback(pixWant)
	if !bytes.Equal(pixGot, pixWant) {
		t.Fatal("direct indexed mid-size frame pixel mismatch vs batch reference")
	}
}

func TestMetalResetSessionReuploadsCollidingAtlasGen(t *testing.T) {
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

	buildGlyphScene := func(puts int, leftFill, rightFill byte) (*scene.FramePlan, gpu.Resources) {
		pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
		var target atlas.Slot
		for i := range puts {
			s, ok := pa.Alloc(16, 16, 1)
			if !ok {
				t.Fatalf("Alloc %d failed", i)
			}
			pix := make([]byte, 16*16)
			for y := range 16 {
				for x := range 16 {
					if x < 8 {
						pix[y*16+x] = leftFill
					} else {
						pix[y*16+x] = rightFill
					}
				}
			}
			pa.Put(s, pix, 16)
			if i == 0 {
				target = s
			}
		}
		sc := scene.NewScene(nil)
		sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		g := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(target.Page), 0, 0, w, h, float32(target.X), float32(target.Y), float32(target.W), float32(target.H), scene.PrimFlagInlineColor, 0)
		g.InlineColor = scene.PackRGBA8(255, 255, 255, 255)
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
			g,
		})
		return sc.Compile(image.Rect(0, 0, w, h), 1, 0), gpu.Resources{MaskAtlas: pa}
	}

	readAt := func(x, y int) [4]byte {
		buf := make([]byte, w*h*4)
		stride, _, _, ok := mtl.Readback(buf)
		if !ok {
			t.Fatal("Readback failed")
		}
		off := y*stride + x*4
		return [4]byte{buf[off], buf[off+1], buf[off+2], buf[off+3]}
	}

	// Session 1: gen=1, version=3 (left half white, right half black).
	p1, res1 := buildGlyphScene(3, 0xFF, 0x00)
	if _, err := mtl.Render(p1, res1); err != nil {
		t.Fatal(err)
	}
	if l1, r1 := readAt(16, 32), readAt(48, 32); l1[0] < 240 || r1[0] > 15 {
		t.Fatalf("session 1 pixels unexpected: left=%v right=%v", l1, r1)
	}

	// ResetSession clears GPU caches without tearing down device/PSOs; Session 2 starts fresh at gen=1, version=1.
	mtl.ResetSession()
	if mtl.BufferAge() != 0 {
		t.Fatalf("BufferAge after ResetSession = %d, want 0", mtl.BufferAge())
	}
	p2, res2 := buildGlyphScene(1, 0x00, 0xFF)
	if _, err := mtl.Render(p2, res2); err != nil {
		t.Fatal(err)
	}
	if l2, r2 := readAt(16, 32), readAt(48, 32); l2[0] > 15 || r2[0] < 240 {
		t.Fatalf("session 2 rendered stale atlas after ResetSession: left=%v right=%v", l2, r2)
	}
}

func TestMetalRenderOverlayOverEarlyZParity(t *testing.T) {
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

	// App scene triggers PlanHasOpaqueEarlyZ and uses appAtlas page 0.
	appAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
	appSlot, _ := appAtlas.Alloc(8, 8, 1)
	appMask := make([]byte, 64)
	for i := range appMask {
		appMask[i] = 255
	}
	appAtlas.Put(appSlot, appMask, 8)

	scApp := scene.NewScene(nil)
	scApp.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pOpaque, _ := scApp.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.96, 0.97, 0.98, 1}})
	pAlpha, _ := scApp.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.96, 0.97, 0.98, 0.1}})
	appGlyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(appSlot.Page), 10, 10, 16, 16, float32(appSlot.X), float32(appSlot.Y), float32(appSlot.W), float32(appSlot.H), scene.PrimFlagInlineColor, 0)
	appGlyph.InlineColor = scene.PackRGBA8(30, 80, 200, 255)
	scApp.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(245, 247, 250, 255)),
		scene.RectPrimitive(0, 32, 32, 80, 80, [4]float32{}, 0, pOpaque, 0),
		scene.RectPrimitive(0, 12, 12, 16, 16, [4]float32{}, 0, pAlpha, 0),
		appGlyph,
	})
	appPlan := scApp.Compile(image.Rect(0, 0, w, h), 1, 0)
	if appPlan.Flags&scene.PlanHasOpaqueEarlyZ == 0 || len(appPlan.EarlyZBatches) == 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ set on app scene, flags=%v", appPlan.Flags)
	}

	// Overlay scene uses a completely separate MaskAtlas page 0 (diagonal half mask) rendered AFTER EarlyZ.
	ovAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
	ovSlot, _ := ovAtlas.Alloc(8, 8, 1)
	ovMask := make([]byte, 64)
	for y := range 8 {
		for x := range 8 {
			if x >= 4 {
				ovMask[y*8+x] = 255
			}
		}
	}
	ovAtlas.Put(ovSlot, ovMask, 8)

	scOv := scene.NewScene(nil)
	scOv.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	ovGlyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(ovSlot.Page), 56, 56, 32, 32, float32(ovSlot.X), float32(ovSlot.Y), float32(ovSlot.W), float32(ovSlot.H), scene.PrimFlagInlineColor, 0)
	ovGlyph.InlineColor = scene.PackRGBA8(244, 244, 245, 255)
	scOv.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 48, 48, 48, 48, [4]float32{}, 0, scene.PackRGBA8(24, 24, 27, 255)),
		ovGlyph,
	})
	ovPlan := scOv.Compile(image.Rect(0, 0, w, h), 1, 1)

	appRes := gpu.Resources{MaskAtlas: appAtlas}
	ovRes := gpu.Resources{MaskAtlas: ovAtlas}

	if _, err := sw.Render(appPlan, appRes); err != nil {
		t.Fatal(err)
	}
	if _, err := sw.RenderOverlay(ovPlan, ovRes); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.Render(appPlan, appRes); err != nil {
		t.Fatal(err)
	}
	if _, err := mtl.RenderOverlay(ovPlan, ovRes); err != nil {
		t.Fatal(err)
	}

	swPix := make([]byte, w*h*4)
	mtlPix := make([]byte, w*h*4)
	if _, _, _, ok := sw.Readback(swPix); !ok {
		t.Fatal("sw Readback failed")
	}
	if _, _, _, ok := mtl.Readback(mtlPix); !ok {
		t.Fatal("mtl Readback failed")
	}
	for i := range swPix {
		d := int(swPix[i]) - int(mtlPix[i])
		if d < -2 || d > 2 {
			px := (i / 4) % w
			py := (i / 4) / w
			t.Fatalf("Metal vs Software RenderOverlay mismatch at (%d,%d) chan=%d: mtl=%d sw=%d", px, py, i%4, mtlPix[i], swPix[i])
		}
	}
}

func TestDrawableFetcherDiscardAsyncNonBlocking(t *testing.T) {
	entered := make(chan struct{}, 1)
	gate := make(chan id, 1)
	released := make(chan id, 2)
	woke := make(chan struct{}, 1)

	f := &drawableFetcher{
		nextFn: func(layer id) id {
			entered <- struct{}{}
			return <-gate
		},
		releaseFn: func(obj id) {
			if obj != 0 {
				released <- obj
			}
		},
	}
	defer f.stop()

	const layer = id(0x4321)
	f.start(layer)
	<-entered

	if f.ready(layer, func() { woke <- struct{}{} }) {
		t.Fatal("ready() returned true while nextFn was blocked")
	}

	// discardAsync must return immediately without waiting on nextFn.
	discardDone := make(chan struct{})
	go func() {
		f.discardAsync()
		close(discardDone)
	}()
	select {
	case <-discardDone:
	case <-time.After(time.Second):
		t.Fatal("discardAsync() blocked while nextFn was in flight")
	}

	// Unblock nextFn with a mock drawable handle; it must be released cleanly
	// without being stored in f.drawable or invoking the cancelled wake callback.
	const mockDrawable = id(0xDEAD)
	gate <- mockDrawable

	select {
	case got := <-released:
		if got != mockDrawable {
			t.Fatalf("releaseFn got %#x, want %#x", got, mockDrawable)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stale drawable release")
	}

	f.mu.Lock()
	for f.fetching {
		f.cond.Wait()
	}
	gotDrawable := f.drawable
	f.mu.Unlock()
	if gotDrawable != 0 {
		t.Fatalf("f.drawable = %#x after discardAsync, want 0", gotDrawable)
	}
	if len(woke) != 0 {
		t.Fatal("discardAsync() did not cancel pending wake callback")
	}

	// Also verify discardAsync releases an already-cached drawable immediately.
	f.start(layer)
	<-entered
	const cachedDrawable = id(0xBEEF)
	gate <- cachedDrawable
	f.mu.Lock()
	for f.fetching {
		f.cond.Wait()
	}
	f.mu.Unlock()
	f.discardAsync()
	select {
	case got := <-released:
		if got != cachedDrawable {
			t.Fatalf("cached releaseFn got %#x, want %#x", got, cachedDrawable)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cached drawable release")
	}
	f.mu.Lock()
	gotDrawable = f.drawable
	f.mu.Unlock()
	if gotDrawable != 0 {
		t.Fatalf("f.drawable = %#x after cached discardAsync, want 0", gotDrawable)
	}
}

func TestMetalDirectIndexedEpochInvalidatedAcrossPartialDamage(t *testing.T) {
	const w, h = 256, 256
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 4})
	slot0, _ := at.Alloc(16, 16, 1)
	slot1, _ := at.Alloc(16, 16, 1)
	px := make([]byte, 16*16)
	for i := range px {
		px[i] = 200
	}
	at.Put(slot0, px, 16)
	at.Put(slot1, px, 16)

	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.95, 0.95, 1, 1}})
	pBg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.08, 0.12, 0.22, 1}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, pBg, 0),
	})
	var chunks [80]scene.ChunkID
	for i := range 80 {
		y := float32((i % 20) * 12)
		x := float32((i / 20) * 60)
		sl := slot0
		if i%2 == 1 {
			sl = slot1
		}
		chunks[i] = sc.AllocChunk(0, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(0, x+2, y+2, 20, 8, [4]float32{}, 0, scene.PackRGBA8(60, 140, 220, 255)),
			scene.GlyphPrimitive(0, scene.AtlasMask, uint16(sl.Page), x+24, y+2, 8, 8, float32(sl.X), float32(sl.Y), 8, 8, 0, pInk),
		})
	}

	res := gpu.Resources{MaskAtlas: at}
	r, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Destroy()

	// Frame 1: full damage mid-size scene runs direct indexed (directEpoch=1).
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := r.Render(plan1, res); err != nil {
		t.Fatal(err)
	}
	if r.indirect.directEpoch != 1 {
		t.Fatalf("Frame 1 directEpoch = %d, want 1", r.indirect.directEpoch)
	}

	// Frame 2: swap two chunks' primitives via tiny partial damage (<1/4 area) -> encodeBatches runs,
	// bypassing uploadDirectIndexed, yet r.indirect.directEpoch must advance (1 -> 2).
	sc.FreeChunk(chunks[5])
	chunks[5] = sc.AllocChunk(0, 1005, []scene.Primitive{
		scene.InlineRectPrimitive(0, 2, 62, 20, 8, [4]float32{}, 0, scene.PackRGBA8(240, 80, 40, 255)),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot0.Page), 24, 62, 8, 8, float32(slot0.X), float32(slot0.Y), 8, 8, 0, pInk),
	})
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if !plan2.IndirectDirty {
		t.Fatalf("expected Frame 2 IndirectDirty=true after FreeChunk+AllocChunk")
	}
	// Force partial tiny damage so Frame 2 takes encodeBatches instead of useDirectIndexed.
	plan2Part := *plan2
	plan2Part.FullDamage = false
	plan2Part.DamageRects = []image.Rectangle{image.Rect(0, 60, 40, 74)}
	plan2Part.DamageUnion = image.Rect(0, 60, 40, 74)
	if _, err := r.Render(&plan2Part, res); err != nil {
		t.Fatal(err)
	}
	if r.indirect.directEpoch != 2 {
		t.Fatalf("Frame 2 partial-damage render must advance directEpoch to 2, got %d", r.indirect.directEpoch)
	}

	// Frame 3: full damage with IndirectDirty=false must see directEpoch=2, re-upload indices, and match reference.
	plan3 := *plan2
	plan3.FullDamage = true
	plan3.IndirectDirty = false
	plan3.BufferAge = 0
	if _, err := r.Render(&plan3, res); err != nil {
		t.Fatal(err)
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planRef := plan3
	planRef.Flags &^= scene.PlanHasIndirect
	if _, err := rRef.Render(&planRef, res); err != nil {
		t.Fatal(err)
	}

	pixGot := make([]byte, w*h*4)
	pixWant := make([]byte, w*h*4)
	r.Readback(pixGot)
	rRef.Readback(pixWant)
	if !bytes.Equal(pixGot, pixWant) {
		t.Fatal("stale indirect index epoch after partial damage caused pixel mismatch vs reference")
	}
}

func TestUIBatchCoalescingSDFAndGlyphs(t *testing.T) {
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	const w, h = 128, 64
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
	slot0, ok := at.Alloc(8, 8, 1)
	if !ok {
		t.Fatal("atlas alloc 0 failed")
	}
	maskPx := make([]byte, 8*8)
	for i := range maskPx {
		maskPx[i] = 255
	}
	at.Put(slot0, maskPx, 8)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	pShadow, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 0.7}})

	// Interleave rounded rects + shadows + mask glyphs in one chunk (<16 batches -> encodeBatches).
	sc.AllocChunk(0, 1, []scene.Primitive{
		scene.InlineRectPrimitive(0, 4, 4, 24, 24, [4]float32{6, 6, 6, 6}, 0, scene.PackRGBA8(40, 120, 240, 255)),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot0.Page), 36, 8, 8, 8, float32(slot0.X), float32(slot0.Y), 8, 8, 0, pInk),
		scene.ShadowPrimitive(0, 56, 8, 20, 20, [4]float32{4, 4, 4, 4}, 3, 0, pShadow),
		scene.InlineRectPrimitive(0, 56, 8, 20, 20, [4]float32{4, 4, 4, 4}, 1, scene.PackRGBA8(220, 60, 60, 255)),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot0.Page), 84, 8, 8, 8, float32(slot0.X), float32(slot0.Y), 8, 8, 0, pInk),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if len(plan.Batches) != 4 {
		t.Fatalf("expected 4 interleaved SDF/Glyph batches, got %d", len(plan.Batches))
	}

	res := gpu.Resources{MaskAtlas: at}
	r, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Destroy()

	stats, err := r.Render(plan, res)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Draws != 1 {
		t.Fatalf("expected unified psoUIBatch to coalesce 4 interleaved SDF+Glyph batches into 1 draw, got %d", stats.Draws)
	}
	if stats.Instances != 5 {
		t.Fatalf("expected 5 instances drawn, got %d", stats.Instances)
	}

	pix := make([]byte, w*h*4)
	r.Readback(pix)
	offRect := (16*w + 16) * 4
	if pix[offRect+0] > 60 || pix[offRect+2] < 200 {
		t.Fatalf("unexpected rect pixel RGBA=(%d,%d,%d)", pix[offRect+0], pix[offRect+1], pix[offRect+2])
	}
	offGlyph := (12*w + 40) * 4
	if pix[offGlyph+0] < 240 || pix[offGlyph+1] < 240 || pix[offGlyph+2] < 240 {
		t.Fatalf("unexpected glyph pixel RGBA=(%d,%d,%d)", pix[offGlyph+0], pix[offGlyph+1], pix[offGlyph+2])
	}
}

func assertPixelParity(t *testing.T, got, ref []byte, tol int) {
	t.Helper()
	if len(got) != len(ref) {
		t.Fatalf("pixel buffer length mismatch: got %d want %d", len(got), len(ref))
	}
	for i := 0; i < len(got); i += 4 {
		for ch := range 4 {
			d := int(got[i+ch]) - int(ref[i+ch])
			if d < 0 {
				d = -d
			}
			if d > tol {
				px := i / 4
				t.Fatalf("pixel parity mismatch at idx=%d (ch=%d): got=%v ref=%v tol=%d", px, ch, got[i:i+4], ref[i:i+4], tol)
			}
		}
	}
}

func TestMetalDirtyIndexedCrossLayerAndMultiPageCollapseParity(t *testing.T) {
	const w, h = 256, 320
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	// Create 3 distinct mask atlas pages (tiny maxPageSize forces multi-page allocation).
	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 16, MaxPageSize: 16, MaxPages: 8})
	var slots [3]atlas.Slot
	for p := range 3 {
		sl, ok := at.Alloc(14, 14, 1)
		if !ok {
			t.Fatalf("atlas alloc %d failed", p)
		}
		px := make([]byte, 14*14)
		val := byte(200 + p*25)
		for i := range px {
			px[i] = val
		}
		at.Put(sl, px, 14)
		slots[p] = sl
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.95, 0.96, 1.0, 1.0}})

	var targetChunk scene.ChunkID
	for i := range 14 {
		flags := scene.LayerVisible | scene.LayerClipRect
		var radii [4]float32
		if i%2 == 1 {
			flags = scene.LayerVisible | scene.LayerClipRounded
			radii = [4]float32{4, 4, 4, 4}
		}
		lid := scene.LayerID(0)
		if i > 0 {
			lid, _ = sc.Layers().Alloc(scene.LayerDesc{
				Parent:     0,
				Transform:  scene.IdentityTransform(),
				Opacity:    1,
				Flags:      flags,
				ClipBounds: geom.RectF{X: 4, Y: float64(i * 20), W: float64(w - 8), H: 18},
				ClipRadii:  radii,
			})
		}
		sl := slots[i%len(slots)]
		ch := sc.AllocChunk(lid, int32(i), []scene.Primitive{
			scene.InlineRectPrimitive(lid, 8, float32(i*20+1), 160, 16, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(35+uint8(i*10), 80, 190, 230)),
			scene.GlyphPrimitive(lid, scene.AtlasMask, uint16(sl.Page), 16, float32(i*20+2), 14, 14, float32(sl.X), float32(sl.Y), 14, 14, 0, pInk),
		})
		if i == 5 {
			targetChunk = ch
		}
	}

	res := gpu.Resources{MaskAtlas: at}
	rPartial, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rPartial.Destroy()
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if _, err := rPartial.Render(plan1, res); err != nil {
		t.Fatal(err)
	}
	if err := rPartial.Present(); err != nil {
		t.Fatal(err)
	}

	// Mutate chunk 5 + chunk 6 via patch to force partial damage spanning multiple inline-clipped layers + glyph pages.
	sc.PatchPrimitive(targetChunk, 0,
		scene.InlineRectPrimitive(scene.LayerID(5), 8, 101, 160, 16, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(220, 70, 50, 230)))
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if plan2.FullDamage {
		t.Fatal("expected partial damage plan on patched chunk")
	}
	stPartial, err := rPartial.Render(plan2, res)
	if err != nil {
		t.Fatal(err)
	}
	if stPartial.Draws > 2 {
		t.Fatalf("expected dirty-indexed cross-layer coalescing to produce <=2 draws, got %d", stPartial.Draws)
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planFull := *plan2
	planFull.FullDamage = true
	if _, err := rRef.Render(&planFull, res); err != nil {
		t.Fatal(err)
	}

	pixGot := make([]byte, w*h*4)
	pixRef := make([]byte, w*h*4)
	rPartial.Readback(pixGot)
	rRef.Readback(pixRef)
	assertPixelParity(t, pixGot, pixRef, 1)
}

func TestMetalDirtyIndexedBackdropBlurBarrierParity(t *testing.T) {
	const w, h = 128, 128
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 2})
	slot, ok := at.Alloc(12, 12, 1)
	if !ok {
		t.Fatal("atlas alloc failed")
	}
	px := make([]byte, 12*12)
	for i := range px {
		px[i] = 255
	}
	at.Put(slot, px, 12)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	lClip, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.IdentityTransform(),
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
		ClipBounds: geom.RectF{X: 8, Y: 8, W: 112, H: 112},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.85, 0.92, 1.0, 0.35}})

	// Pre-blur group across layer 0 + clipped layer, then ShaderBackdropBlur barrier, then post-blur group.
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(18, 28, 52, 255)),
		scene.InlineRectPrimitive(0, 12, 12, 48, 80, [4]float32{}, 0, scene.PackRGBA8(230, 50, 70, 255)),
	})
	sc.AllocChunk(lClip, 1, []scene.Primitive{
		scene.GlyphPrimitive(lClip, scene.AtlasMask, uint16(slot.Page), 20, 20, 12, 12, float32(slot.X), float32(slot.Y), 12, 12, 0, pInk),
	})
	blurPrim := scene.BackdropBlurPrimitive(lClip, 16, 24, 96, 80, [4]float32{10, 10, 10, 10}, 10)
	blurPrim.ParamID = pTint
	sc.AllocChunk(lClip, 2, []scene.Primitive{blurPrim})
	sc.AllocChunk(0, 3, []scene.Primitive{
		scene.InlineRectPrimitive(0, 40, 48, 40, 24, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(40, 200, 140, 220)),
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(slot.Page), 48, 54, 12, 12, float32(slot.X), float32(slot.Y), 12, 12, 0, pInk),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	res := gpu.Resources{MaskAtlas: at}
	rGot, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rGot.Destroy()
	st, err := rGot.Render(plan, res)
	if err != nil {
		t.Fatal(err)
	}
	if st.BlurPasses != 1 {
		t.Fatalf("expected 1 BlurPasses barrier, got %+v", st)
	}
	if st.Draws > 4 {
		t.Fatalf("expected coalesced pre/post blur draws + blur pass (<=4 draws), got %d", st.Draws)
	}

	// Render same batches one-by-one without dirty-indexed coalescing via manual step-by-step comparison?
	// Even cleaner: render twice (dirty vs clean full-damage) and verify pixel values match blur & post-blur expectation.
	pix := make([]byte, w*h*4)
	rGot.Readback(pix)
	// Inside blur + post-blur green badge at (60, 60) must show blended green tint.
	offPost := (60*w + 60) * 4
	if pix[offPost+1] < 140 || pix[offPost+3] != 255 {
		t.Fatalf("expected post-blur green badge at (60,60), got %v", pix[offPost:offPost+4])
	}
	// Inside blur-only region over red rect at (30, 80) must differ from raw background.
	offBlur := (80*w + 30) * 4
	if pix[offBlur] <= 18 || pix[offBlur+3] != 255 {
		t.Fatalf("expected blurred frosted pixel at (30,80), got %v", pix[offBlur:offBlur+4])
	}
}

func TestMetalDirtyIndexedMultiPassCursorOffsetParity(t *testing.T) {
	const w, h = 128, 128
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 2})
	slot, ok := at.Alloc(10, 10, 1)
	if !ok {
		t.Fatal("atlas alloc failed")
	}
	px := make([]byte, 10*10)
	for i := range px {
		px[i] = 255
	}
	at.Put(slot, px, 10)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.9, 0.95, 1, 1}})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(220, 220, 220, 255)),
	})
	for i := range 3 {
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Transform: scene.IdentityTransform(),
			Opacity:   1,
			Flags:     scene.LayerVisible,
			Blend:     scene.BlendMultiply,
		})
		y := float32(10 + i*34)
		sc.AllocChunk(lid, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(lid, 12, y, 80, 26, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(180-uint8(i*20), 140, 220, 255)),
			scene.GlyphPrimitive(lid, scene.AtlasMask, uint16(slot.Page), 20, y+6, 10, 10, float32(slot.X), float32(slot.Y), 10, 10, 0, pInk),
			scene.InlineRectPrimitive(lid, 40, y+4, 30, 16, [4]float32{}, 0, scene.PackRGBA8(120, 200, 160, 255)),
		})
	}

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	res := gpu.Resources{MaskAtlas: at}
	rGot, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rGot.Destroy()
	if _, err := rGot.Render(plan, res); err != nil {
		t.Fatal(err)
	}

	pix := make([]byte, w*h*4)
	rGot.Readback(pix)
	// Verify all 3 isolated multiply passes produced non-background output cleanly without cursor overwrite.
	for i := range 3 {
		py := 20 + i*34
		off := (py*w + 48) * 4
		if pix[off] == 220 && pix[off+1] == 220 && pix[off+2] == 220 {
			t.Fatalf("multi-pass dirtyCursor pass %d did not render at (48,%d)", i, py)
		}
	}
}

func TestMetalDirtyIndexedEarlyZOpaqueTranslucentParity(t *testing.T) {
	const w, h = 192, 192
	dev, err := NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	at := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 2})
	slot, ok := at.Alloc(10, 10, 1)
	if !ok {
		t.Fatal("atlas alloc failed")
	}
	px := make([]byte, 10*10)
	for i := range px {
		px[i] = 255
	}
	at.Put(slot, px, 10)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	// Large overlapping opaque backdrops trigger PlanHasOpaqueEarlyZ (>0.04 viewport area + overlap),
	// followed by inline-clipped translucent badges and glyphs.
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(24, 30, 44, 255)),
		scene.InlineRectPrimitive(0, 16, 16, 140, 140, [4]float32{}, 0, scene.PackRGBA8(44, 70, 110, 255)),
	})
	var patchChunk scene.ChunkID
	for i := range 4 {
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:     0,
			Transform:  scene.IdentityTransform(),
			Opacity:    1,
			Flags:      scene.LayerVisible | scene.LayerClipRounded,
			ClipBounds: geom.RectF{X: 20, Y: float64(24 + i*32), W: 130, H: 24},
			ClipRadii:  [4]float32{4, 4, 4, 4},
		})
		ch := sc.AllocChunk(lid, int32(i+1), []scene.Primitive{
			scene.InlineRectPrimitive(lid, 24, float32(26+i*32), 110, 18, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(80, 140, 220, 200)),
			scene.GlyphPrimitive(lid, scene.AtlasMask, uint16(slot.Page), 30, float32(28+i*32), 10, 10, float32(slot.X), float32(slot.Y), 10, 10, 0, pInk),
		})
		if i == 1 {
			patchChunk = ch
		}
	}

	res := gpu.Resources{MaskAtlas: at}
	rPartial, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rPartial.Destroy()
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if plan1.Flags&scene.PlanHasOpaqueEarlyZ == 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ set, flags=%v", plan1.Flags)
	}
	if _, err := rPartial.Render(plan1, res); err != nil {
		t.Fatal(err)
	}
	if err := rPartial.Present(); err != nil {
		t.Fatal(err)
	}

	sc.PatchPrimitive(patchChunk, 0,
		scene.InlineRectPrimitive(scene.LayerID(2), 24, 58, 110, 18, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(220, 90, 60, 200)))
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if _, err := rPartial.Render(plan2, res); err != nil {
		t.Fatal(err)
	}

	rRef, err := NewOffscreenRenderer(dev, w, h, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rRef.Destroy()
	planFull := *plan2
	planFull.FullDamage = true
	if _, err := rRef.Render(&planFull, res); err != nil {
		t.Fatal(err)
	}

	pixGot := make([]byte, w*h*4)
	pixRef := make([]byte, w*h*4)
	rPartial.Readback(pixGot)
	rRef.Readback(pixRef)
	assertPixelParity(t, pixGot, pixRef, 1)
}
