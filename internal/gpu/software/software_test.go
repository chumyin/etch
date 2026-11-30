package software

import (
	"bytes"
	"image"
	"math"
	"testing"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/fake"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

func buildTestScene(w, h int) (*scene.Scene, gpu.Resources, scene.ChunkID) {
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	imgs := gpu.NewImageCache(1 << 20)

	// Upload a 6x6 solid A8 glyph mask.
	gSlot, _ := maskAtlas.Alloc(6, 6, 1)
	gPix := make([]byte, 36)
	for i := range gPix {
		gPix[i] = 255
	}
	maskAtlas.Put(gSlot, gPix, 6)

	// Upload a 4x4 colored emoji glyph (green premul).
	cSlot, _ := colorAtlas.Alloc(4, 4, 1)
	cPix := make([]byte, 4*4*4)
	for i := 0; i < len(cPix); i += 4 {
		cPix[i+1] = 200
		cPix[i+3] = 255
	}
	colorAtlas.Put(cSlot, cPix, 16)

	// Upload a 4x4 A8 clip mask.
	mSlot, _ := shapeAtlas.Alloc(4, 4, 1)
	mPix := make([]byte, 16)
	for i := range mPix {
		mPix[i] = 180
	}
	shapeAtlas.Put(mSlot, mPix, 4)

	// Upload a 4x4 RGBA image (orange premul).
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

	bgChunk := sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, float32(w), float32(h), [4]float32{}, 0, scene.PackRGBA8(24, 28, 36, 255)),
		scene.ShadowPrimitive(0, 14, 14, 40, 24, [4]float32{6, 6, 6, 6}, 6, 1, pShadow),
		scene.InlineRectPrimitive(0, 14, 14, 40, 24, [4]float32{6, 6, 6, 6}, 2, scene.PackRGBA8(60, 130, 220, 255)),
	})

	rectWithBorder := scene.RectPrimitive(subLayer, 20, 20, 20, 12, [4]float32{3, 3, 3, 3}, 1, pShadow, pBorder)
	glyph := scene.GlyphPrimitive(subLayer, scene.AtlasMask, uint16(gSlot.Page), 22, 22, 6, 6, float32(gSlot.X), float32(gSlot.Y), float32(gSlot.W), float32(gSlot.H), 0, pInk)
	emoji := scene.GlyphPrimitive(subLayer, scene.AtlasColor, uint16(cSlot.Page), 30, 22, 4, 4, float32(cSlot.X), float32(cSlot.Y), float32(cSlot.W), float32(cSlot.H), scene.PrimFlagColored, 0)
	imgPrim := scene.ImagePrimitive(subLayer, 1, 38, 22, 8, 8, 0, 0, 1, 1, 2, 0)
	blurPrim := scene.BackdropBlurPrimitive(subLayer, 10, 44, 30, 14, [4]float32{4, 4, 4, 4}, 6)
	clipMaskPrim := scene.Primitive{
		Kind:      scene.PrimClipMask,
		AtlasKind: scene.AtlasShape,
		Flags:     0,
		LayerID:   subLayer,
		AuxID:     uint16(mSlot.Page),
		Bounds:    [4]float32{44, 46, 8, 8},
		UVOrRadii: [4]float32{float32(mSlot.X), float32(mSlot.Y), float32(mSlot.W), float32(mSlot.H)},
	}
	sc.AllocChunk(subLayer, 1, []scene.Primitive{rectWithBorder, glyph, emoji, imgPrim, blurPrim, clipMaskPrim})

	res := gpu.Resources{
		MaskAtlas:  maskAtlas,
		ShapeAtlas: shapeAtlas,
		ColorAtlas: colorAtlas,
		Images:     imgs,
	}
	return sc, res, bgChunk
}

type noopWindowHandler struct{}

func (noopWindowHandler) ShouldClose() bool                       { return true }
func (noopWindowHandler) Closed()                                 {}
func (noopWindowHandler) Focused()                                {}
func (noopWindowHandler) Blurred()                                {}
func (noopWindowHandler) MenuItemClicked(int)                     {}
func (noopWindowHandler) Resized()                                {}
func (noopWindowHandler) Moved()                                  {}
func (noopWindowHandler) Minimized()                              {}
func (noopWindowHandler) Restored()                               {}
func (noopWindowHandler) Maximized()                              {}
func (noopWindowHandler) Unmaximized()                            {}
func (noopWindowHandler) EnteredFullScreen()                      {}
func (noopWindowHandler) LeftFullScreen()                         {}
func (noopWindowHandler) TitleBarChanged()                        {}
func (noopWindowHandler) SurfaceEvent(platform.SurfaceEvent) platform.EventOutcome {
	return platform.OutcomeIgnored
}

func newFakeHost(w, h int) *fake.Surface {
	b := fake.New()
	win, _ := b.NewWindow(&platform.WindowOptions{Width: w, Height: h, Surface: true}, noopWindowHandler{})
	return win.(*fake.Window).FakeSurface()
}

type zeroAllocHost struct {
	fake.Surface
	w, h        float64
	damageCalls int
	frames      int
	first       int
}

func (h *zeroAllocHost) Size() (float64, float64, float64) {
	if h.w > 0 && h.h > 0 {
		return h.w, h.h, 1
	}
	return 64, 64, 1
}

func (h *zeroAllocHost) Caps() platform.HostCaps {
	return platform.CapNativeDamage
}
func (h *zeroAllocHost) PresentPixels(_ []byte, _, _, _ int) { h.frames++ }
func (h *zeroAllocHost) PresentDamage(_ []byte, _, _, _ int, _ []image.Rectangle) {
	h.damageCalls++
	h.frames++
}
func (h *zeroAllocHost) FirstFrame() { h.first++ }

func TestSoftwareAllPrimitivesAndHostPresent(t *testing.T) {
	const w, h = 64, 64
	sc, res, _ := buildTestScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)

	host := newFakeHost(w, h)
	r := NewHostRenderer(host)
	defer r.Destroy()

	stats, err := r.Render(plan, res)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if stats.Draws == 0 || stats.BlurPasses != 1 || !stats.FullDamage {
		t.Fatalf("unexpected FrameStats: %+v", stats)
	}

	if err := r.Present(); err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	if host.FirstFrames() != 1 {
		t.Fatalf("expected Present to call host.FirstFrame() once, got %d", host.FirstFrames())
	}
	if host.Frames() != 1 || host.DamageCalls() != 1 {
		t.Fatalf("expected 1 PresentDamage call, got frames=%d damage=%d", host.Frames(), host.DamageCalls())
	}
	// Verify fake surface received BGRA8 converted pixels matching pixel (2,2) RGBA=(24,28,36,255) -> BGRA=(36,28,24,255).
	bgra := host.Pixel(2, 2)
	if bgra != [4]byte{36, 28, 24, 255} {
		t.Fatalf("unexpected host BGRA pixel at (2,2): %v", bgra)
	}

	readBuf := make([]byte, w*h*4)
	stride, rw, rh, ok := r.Readback(readBuf)
	if !ok || stride != w*4 || rw != w || rh != h {
		t.Fatalf("Readback failed: ok=%v stride=%d w=%d h=%d", ok, stride, rw, rh)
	}
	// Pixel (2, 2) must be solid background (24, 28, 36, 255).
	off := (2*w + 2) * 4
	if readBuf[off] != 24 || readBuf[off+1] != 28 || readBuf[off+2] != 36 || readBuf[off+3] != 255 {
		t.Fatalf("unexpected background pixel: %v", readBuf[off:off+4])
	}
	// Pixel (40, 25) is inside the orange image quad (38..46, 22..30).
	offImg := (25*w + 40) * 4
	if readBuf[offImg] < 180 || readBuf[offImg+1] < 80 || readBuf[offImg+3] != 255 {
		t.Fatalf("expected orange image pixel inside quad, got %v", readBuf[offImg:offImg+4])
	}
}

func TestSoftwarePartialDamageEquivalence(t *testing.T) {
	const w, h = 64, 64
	sc, res, _ := buildTestScene(w, h)
	plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)

	rPartial := NewRenderer(w, h, 1)
	if _, err := rPartial.Render(plan1, res); err != nil {
		t.Fatal(err)
	}

	// Mutate a localized button primitive inside a new chunk.
	sc.AllocChunk(0, 2, []scene.Primitive{
		scene.InlineRectPrimitive(0, 48, 8, 12, 10, [4]float32{2, 2, 2, 2}, 0, scene.PackRGBA8(220, 40, 60, 255)),
	})
	plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
	if plan2.FullDamage || len(plan2.DamageRects) == 0 {
		t.Fatalf("expected incremental partial damage, got FullDamage=%v rects=%v", plan2.FullDamage, plan2.DamageRects)
	}

	if _, err := rPartial.Render(plan2, res); err != nil {
		t.Fatal(err)
	}

	// Compare against full-frame golden render from scratch on a clean renderer.
	rFull := NewRenderer(w, h, 1)
	planFull := *plan2
	planFull.FullDamage = true
	if _, err := rFull.Render(&planFull, res); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(rPartial.Pixels(), rFull.Pixels()) {
		pA, pB := rPartial.Pixels(), rFull.Pixels()
		for i := 0; i < len(pA); i += 4 {
			if !bytes.Equal(pA[i:i+4], pB[i:i+4]) {
				px := (i / 4) % w
				py := (i / 4) / w
				t.Fatalf("partial vs full mismatch at (%d,%d): partial=%v full=%v", px, py, pA[i:i+4], pB[i:i+4])
			}
		}
	}
}

func TestSoftwareSteadyFrameZeroAllocs(t *testing.T) {
	const w, h = 64, 64
	sc, res, _ := buildTestScene(w, h)
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	host := &zeroAllocHost{}

	r := NewHostRenderer(host)
	r.Resize(w, h, 1)
	if _, err := r.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}

	planSteady := *plan
	planSteady.FullDamage = false
	planSteady.BufferAge = 1
	planSteady.DamageRects = []image.Rectangle{image.Rect(4, 4, 24, 24)}

	allocs := testing.AllocsPerRun(20, func() {
		_, _ = r.Render(&planSteady, res)
		_ = r.Present()
	})
	if allocs != 0 {
		t.Fatalf("steady software Render+Present allocated %.1f times/run (want 0)", allocs)
	}
}

func TestSoftwareFillSpanAndSWARSwizzle(t *testing.T) {
	for _, nPx := range []int{1, 2, 3, 7, 15, 16, 17, 32, 65, 257} {
		buf := make([]byte, nPx*4)
		fillSpanOpaqueRGBA(buf, 17, 89, 213)
		for i := 0; i < nPx; i++ {
			off := i * 4
			if buf[off] != 17 || buf[off+1] != 89 || buf[off+2] != 213 || buf[off+3] != 255 {
				t.Fatalf("nPx=%d pixel %d got %v", nPx, i, buf[off:off+4])
			}
		}

		dst := make([]byte, nPx*4)
		rgbaToBGRAMRect(dst, buf, nPx*4, image.Rect(0, 0, nPx, 1))
		for i := 0; i < nPx; i++ {
			off := i * 4
			if dst[off] != 213 || dst[off+1] != 89 || dst[off+2] != 17 || dst[off+3] != 255 {
				t.Fatalf("swizzle nPx=%d pixel %d got %v", nPx, i, dst[off:off+4])
			}
		}
	}
}

func TestSoftwareBlurRecipExactAndPartialEquivalence(t *testing.T) {
	// Verify reciprocal division is bit-exact for all supported radii 1..24.
	for radius := 1; radius <= 24; radius++ {
		span := uint32(radius*2 + 1)
		half := uint32(radius)
		recip := uint32((1<<20 + span - 1) / span)
		maxSum := 255 * span
		for s := uint32(0); s <= maxSum; s++ {
			got := uint8(((s + half) * recip) >> 20)
			want := uint8((s + half) / span)
			if got != want {
				t.Fatalf("radius=%d s=%d: got=%d want=%d", radius, s, got, want)
			}
		}
	}

	// Verify partial damage on a backdrop blur matches full-frame render bit-for-bit.
	const w, h = 96, 96
	for _, tinted := range []bool{false, true} {
		sc := scene.NewScene(nil)
		sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
		pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.7, 0.85, 1.0, 0.35}})
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(18, 26, 44, 255)),
			scene.InlineRectPrimitive(0, 10, 12, 36, 52, [4]float32{}, 0, scene.PackRGBA8(240, 70, 50, 255)),
			scene.InlineRectPrimitive(0, 40, 32, 40, 44, [4]float32{}, 0, scene.PackRGBA8(50, 210, 130, 255)),
		})
		plan1 := sc.Compile(image.Rect(0, 0, w, h), 1, 0)

		rPartial := NewRenderer(w, h, 1)
		if _, err := rPartial.Render(plan1, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		rSub := NewRenderer(w, h, 1)
		if _, err := rSub.Render(plan1, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}

		blurPrim := scene.BackdropBlurPrimitive(0, 16, 16, 64, 64, [4]float32{10, 6, 14, 4}, 14)
		if tinted {
			blurPrim.ParamID = pTint
		}
		sc.AllocChunk(0, 1, []scene.Primitive{blurPrim})
		plan2 := sc.Compile(image.Rect(0, 0, w, h), 1, 1)
		if plan2.FullDamage || len(plan2.DamageRects) == 0 {
			t.Fatalf("expected partial damage for added blur chunk, got FullDamage=%v rects=%v", plan2.FullDamage, plan2.DamageRects)
		}
		if _, err := rPartial.Render(plan2, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}

		rFull := NewRenderer(w, h, 1)
		planFull := *plan2
		planFull.FullDamage = true
		if _, err := rFull.Render(&planFull, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(rPartial.Pixels(), rFull.Pixels()) {
			pA, pB := rPartial.Pixels(), rFull.Pixels()
			for i := 0; i < len(pA); i += 4 {
				if !bytes.Equal(pA[i:i+4], pB[i:i+4]) {
					px := (i / 4) % w
					py := (i / 4) / w
					t.Fatalf("tinted=%v partial blur mismatch at (%d,%d): partial=%v full=%v", tinted, px, py, pA[i:i+4], pB[i:i+4])
				}
			}
		}

		// Also verify sub-rect partial damage cutting through the blur matches rFull inside dr.
		subDR := image.Rect(40, 20, 84, 84)
		subPlan := *plan2
		subPlan.FullDamage = false
		subPlan.BufferAge = 1
		subPlan.DamageRects = []image.Rectangle{subDR}
		if _, err := rSub.Render(&subPlan, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		pSub, pFull := rSub.Pixels(), rFull.Pixels()
		for py := subDR.Min.Y; py < subDR.Max.Y; py++ {
			for px := subDR.Min.X; px < subDR.Max.X; px++ {
				off := (py*w + px) * 4
				if !bytes.Equal(pSub[off:off+4], pFull[off:off+4]) {
					t.Fatalf("tinted=%v sub-rect blur mismatch at (%d,%d): sub=%v full=%v", tinted, px, py, pSub[off:off+4], pFull[off:off+4])
				}
			}
		}

		rSub.Destroy()
		rFull.Destroy()
		rPartial.Destroy()
	}

	// Verify packed blur buffers stay proportional to blurRegion instead of full framebuffer.
	const bigW, bigH = 1920, 1080
	scBig := scene.NewScene(nil)
	scBig.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	scBig.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, bigW, bigH, [4]float32{}, 0, scene.PackRGBA8(20, 20, 24, 255)),
		scene.BackdropBlurPrimitive(0, 100, 100, 80, 40, [4]float32{6, 6, 6, 6}, 10),
	})
	planBig := scBig.Compile(image.Rect(0, 0, bigW, bigH), 1, 0)
	rBig := NewRenderer(bigW, bigH, 1)
	defer rBig.Destroy()
	if _, err := rBig.Render(planBig, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if cap(rBig.blurSrc) > 256*1024 || cap(rBig.blurTmp) > 256*1024 {
		t.Fatalf("expected packed blur scratch << 256KB for 80x40 popover, got blurSrc=%d blurTmp=%d", cap(rBig.blurSrc), cap(rBig.blurTmp))
	}
}

func TestSoftwareErfcLUTAndShadowBandEquivalence(t *testing.T) {
	// Verify erfcLUT error is < 0.001/255 across [-5, 5].
	const blurPx = float32(10.0)
	const sigma = blurPx * 0.5
	maxErr := 0.0
	for i := -500; i <= 500; i++ {
		z := float64(i) * 0.01
		dist := float32(z) * sigma * 1.41421356
		got := float64(shadowGaussianCov(dist, blurPx))
		want := 0.5 * math.Erfc(z)
		err := math.Abs(got - want)
		if err > maxErr {
			maxErr = err
		}
	}
	if maxErr >= 0.001/255.0 {
		t.Fatalf("erfcLUT max error %g >= 0.001/255", maxErr)
	}

	// Compare axis-aligned shadow band decomposition against general 2D path.
	const w, h = 96, 96
	cases := []struct {
		name   string
		x, y   float32
		bw, bh float32
		radii  [4]float32
		blur   float32
		spread float32
	}{
		{"rounded", 24, 24, 48, 36, [4]float32{8, 12, 4, 16}, 10, 2},
		{"narrow_large_blur", 42, 20, 12, 56, [4]float32{4, 4, 4, 4}, 24, 0},
		{"small_box_large_blur", 38, 38, 20, 20, [4]float32{6, 6, 6, 6}, 20, -2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			build := func(eps float32) *scene.Scene {
				sc := scene.NewScene(nil)
				pCol, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.05, 0.05, 0.1, 0.75}})
				sc.Layers().Set(0, scene.LayerDesc{
					Transform: scene.Transform2D{1, eps, 0, 1, 0, 0},
					Opacity:   1,
					Flags:     scene.LayerVisible,
				})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(240, 240, 245, 255)),
					scene.ShadowPrimitive(0, tc.x, tc.y, tc.bw, tc.bh, tc.radii, tc.blur, tc.spread, pCol),
				})
				return sc
			}
			rAA := NewRenderer(w, h, 1)
			rGen := NewRenderer(w, h, 1)
			defer rAA.Destroy()
			defer rGen.Destroy()

			pAA := build(0).Compile(image.Rect(0, 0, w, h), 1, 0)
			pGen := build(1e-6).Compile(image.Rect(0, 0, w, h), 1, 0)
			if _, err := rAA.Render(pAA, gpu.Resources{}); err != nil {
				t.Fatal(err)
			}
			if _, err := rGen.Render(pGen, gpu.Resources{}); err != nil {
				t.Fatal(err)
			}
			a, b := rAA.Pixels(), rGen.Pixels()
			for i := range a {
				d := int(a[i]) - int(b[i])
				if d < 0 {
					d = -d
				}
				if d > 1 {
					px := (i / 4) % w
					py := (i / 4) / w
					t.Fatalf("%s mismatch at (%d,%d) ch %d: aa=%d gen=%d", tc.name, px, py, i%4, a[i], b[i])
				}
			}
		})
	}
}

func TestSoftwareBorderedAxisAlignedRectAndResizePresent(t *testing.T) {
	const w, h = 64, 64
	build := func(eps float32) *scene.Scene {
		sc := scene.NewScene(nil)
		pFill, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.5, 0.8, 0.9}})
		pBorder, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
		pZero := scene.ParamID(0)
		sc.Layers().Set(0, scene.LayerDesc{
			Transform:  scene.Transform2D{1, eps, 0, 1, 0, 0},
			ClipBounds: platform.RectF{X: 4, Y: 4, W: 56, H: 56},
			Opacity:    1,
			Flags:      scene.LayerVisible | scene.LayerClipRect,
		})
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(15, 20, 30, 255)),
			scene.RectPrimitive(0, 8, 8, 24, 20, [4]float32{5, 3, 7, 2}, 2, pFill, pBorder),
			scene.RectPrimitive(0, 36, 10, 20, 18, [4]float32{4, 4, 4, 4}, 2, pZero, pBorder),
		})
		return sc
	}
	rAA := NewRenderer(w, h, 1)
	rGen := NewRenderer(w, h, 1)
	defer rAA.Destroy()
	defer rGen.Destroy()

	if _, err := rAA.Render(build(0).Compile(image.Rect(0, 0, w, h), 1, 0), gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if _, err := rGen.Render(build(1e-6).Compile(image.Rect(0, 0, w, h), 1, 0), gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	a, b := rAA.Pixels(), rGen.Pixels()
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		if d > 1 {
			px := (i / 4) % w
			py := (i / 4) / w
			t.Fatalf("bordered rect mismatch at (%d,%d) ch %d: aa=%d gen=%d", px, py, i%4, a[i], b[i])
		}
	}

	// Verify lazy presentBuf, presentValid recovery after ResidencyLowMemory, and Resize shrink.
	host := newFakeHost(64, 64)
	r := NewHostRenderer(host)
	r.Resize(128, 128, 1)
	defer r.Destroy()
	if r.presentBuf != nil || r.presentValid {
		t.Fatalf("expected lazy presentBuf (nil) and presentValid=false after Resize")
	}
	sc, res, _ := buildTestScene(64, 64)
	r.Resize(64, 64, 1)
	if cap(r.buf) > 64*64*4*2 {
		t.Fatalf("expected Resize to shrink oversized r.buf, got cap=%d", cap(r.buf))
	}
	plan := sc.Compile(image.Rect(0, 0, 64, 64), 1, 0)
	if _, err := r.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if !r.presentValid || r.presentBuf == nil {
		t.Fatalf("expected presentValid=true after Present")
	}
	r.SetResidency(platform.ResidencyLowMemory)
	if r.presentValid || r.presentBuf != nil {
		t.Fatalf("expected ResidencyLowMemory to clear presentBuf and presentValid")
	}
	// Partial render + Present after residency drop must swizzle fullRect so undamaged pixels match.
	partial := *plan
	partial.FullDamage = false
	partial.BufferAge = 1
	partial.DamageRects = []image.Rectangle{image.Rect(40, 40, 52, 52)}
	if _, err := r.Render(&partial, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	bgra := host.Pixel(2, 2)
	if bgra != [4]byte{36, 28, 24, 255} {
		t.Fatalf("expected undamaged pixel (2,2) to be swizzled after residency recovery, got %v", bgra)
	}

	// Present() before Render() on a fresh or resized buffer must be a no-op.
	freshHost := newFakeHost(32, 32)
	rFresh := NewHostRenderer(freshHost)
	defer rFresh.Destroy()
	if err := rFresh.Present(); err != nil {
		t.Fatal(err)
	}
	if freshHost.Frames() != 0 || rFresh.presentBuf != nil {
		t.Fatalf("expected Present before Render to be a no-op, got frames=%d presentBuf=%v", freshHost.Frames(), rFresh.presentBuf != nil)
	}
	rFresh.Resize(48, 48, 1)
	if err := rFresh.Present(); err != nil {
		t.Fatal(err)
	}
	if freshHost.Frames() != 0 || rFresh.presentBuf != nil {
		t.Fatalf("expected Present after Resize (before Render) to be a no-op, got frames=%d", freshHost.Frames())
	}
}

func TestSoftwareSubpixelPerChannelBlendingAndColorGlyphTint(t *testing.T) {
	const w, h = 16, 16
	for _, transformEps := range []float32{0, 1e-6} {
		sc := scene.NewScene(nil)
		colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})

		// 2x1 subpixel mask: pixel 0 has pure red mask (255, 0, 0), pixel 1 has mixed (255, 128, 0).
		subSlot, _ := colorAtlas.Alloc(2, 1, 1)
		colorAtlas.Put(subSlot, []byte{
			255, 0, 0, 255,
			255, 128, 0, 255,
		}, 8)

		// 1x1 colored emoji glyph: opaque teal (0, 200, 180, 255).
		emojiSlot, _ := colorAtlas.Alloc(1, 1, 1)
		colorAtlas.Put(emojiSlot, []byte{0, 200, 180, 255}, 4)

		pBlackInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 0, 1}})
		pZeroAlpha, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 0, 0, 0}})
		pHalfTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.5, 0.5, 0.5, 0.5}})

		sc.Layers().Set(0, scene.LayerDesc{
			Transform: scene.Transform2D{1, transformEps, 0, 1, 0, 0},
			Opacity:   1,
			Flags:     scene.LayerVisible,
		})
		sc.AllocChunk(0, 0, []scene.Primitive{
			// White background.
			scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
			// Subpixel black glyph at (2, 2).
			scene.GlyphPrimitive(0, scene.AtlasColor, uint16(subSlot.Page), 2, 2, 2, 1, float32(subSlot.X), float32(subSlot.Y), 2, 1, scene.PrimFlagSubpixel, pBlackInk),
			// Colored glyph with zero-alpha param must NOT be tinted away.
			scene.GlyphPrimitive(0, scene.AtlasColor, uint16(emojiSlot.Page), 6, 2, 1, 1, float32(emojiSlot.X), float32(emojiSlot.Y), 1, 1, scene.PrimFlagColored, pZeroAlpha),
			// Colored glyph with positive-alpha param MUST be tinted.
			scene.GlyphPrimitive(0, scene.AtlasColor, uint16(emojiSlot.Page), 8, 2, 1, 1, float32(emojiSlot.X), float32(emojiSlot.Y), 1, 1, scene.PrimFlagColored, pHalfTint),
		})

		r := NewRenderer(w, h, 1)
		plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
		if _, err := r.Render(plan, gpu.Resources{ColorAtlas: colorAtlas}); err != nil {
			r.Destroy()
			t.Fatal(err)
		}

		pix := r.Pixels()
		// Pixel (2, 2): black ink with mask (1, 0, 0) over white -> (0, 255, 255, 255).
		off0 := (2*w + 2) * 4
		if pix[off0] != 0 || pix[off0+1] != 255 || pix[off0+2] != 255 || pix[off0+3] != 255 {
			r.Destroy()
			t.Fatalf("eps=%g subpixel (2,2) got %v, want [0 255 255 255]", transformEps, pix[off0:off0+4])
		}
		// Pixel (3, 2): black ink with mask (1, ~0.502, 0) over white -> R=0, G~127, B=255, A=255.
		off1 := (2*w + 3) * 4
		if pix[off1] != 0 || pix[off1+1] < 125 || pix[off1+1] > 129 || pix[off1+2] != 255 || pix[off1+3] != 255 {
			r.Destroy()
			t.Fatalf("eps=%g subpixel (3,2) got %v, want [0 ~127 255 255]", transformEps, pix[off1:off1+4])
		}
		// Pixel (6, 2): zero-alpha param ignored -> untinted teal (0, 200, 180, 255).
		offE0 := (2*w + 6) * 4
		if pix[offE0] != 0 || pix[offE0+1] != 200 || pix[offE0+2] != 180 || pix[offE0+3] != 255 {
			r.Destroy()
			t.Fatalf("eps=%g untinted colored glyph (6,2) got %v, want [0 200 180 255]", transformEps, pix[offE0:offE0+4])
		}
		// Pixel (8, 2): half-alpha gray tint over white -> c=(0, 100, 90, 128) over (255,255,255,255) -> ~(128, 228, 218, 255).
		offE1 := (2*w + 8) * 4
		if pix[offE1] < 126 || pix[offE1] > 129 || pix[offE1+1] < 225 || pix[offE1+1] > 230 || pix[offE1+2] < 215 || pix[offE1+2] > 220 {
			r.Destroy()
			t.Fatalf("eps=%g tinted colored glyph (8,2) got %v, want ~[128 228 218 255]", transformEps, pix[offE1:offE1+4])
		}
		r.Destroy()
	}
}

func TestSoftwareOneToOneFastPathsAndSkipClear(t *testing.T) {
	const w, h = 64, 64
	build := func(eps float32) (*scene.Scene, gpu.Resources) {
		sc := scene.NewScene(nil)
		maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
		colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
		shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
		imgs := gpu.NewImageCache(1 << 20)

		gSlot, _ := maskAtlas.Alloc(6, 6, 1)
		gPix := make([]byte, 36)
		for i := range gPix {
			gPix[i] = byte(40 + i*5)
		}
		maskAtlas.Put(gSlot, gPix, 6)

		cSlot, _ := colorAtlas.Alloc(4, 4, 1)
		cPix := make([]byte, 64)
		for i := 0; i < 64; i += 4 {
			cPix[i+0] = 30
			cPix[i+1] = 180
			cPix[i+2] = 90
			cPix[i+3] = 220
		}
		colorAtlas.Put(cSlot, cPix, 16)

		sSlot, _ := colorAtlas.Alloc(4, 4, 1)
		sPix := make([]byte, 64)
		for i := 0; i < 64; i += 4 {
			sPix[i+0] = 200
			sPix[i+1] = 150
			sPix[i+2] = 100
			sPix[i+3] = 255
		}
		colorAtlas.Put(sSlot, sPix, 16)

		mSlot, _ := shapeAtlas.Alloc(4, 4, 1)
		mPix := make([]byte, 16)
		for i := range mPix {
			mPix[i] = byte(100 + i*8)
		}
		shapeAtlas.Put(mSlot, mPix, 4)

		bgraPix := make([]byte, 6*6*4)
		for i := 0; i < len(bgraPix); i += 4 {
			bgraPix[i+0] = 30  // B
			bgraPix[i+1] = 140 // G
			bgraPix[i+2] = 240 // R
			bgraPix[i+3] = 255 // A
		}
		imgs.Put(1, 6, 6, 24, gpu.FormatBGRA8Premul, bgraPix)

		a8Pix := make([]byte, 4*4)
		for i := range a8Pix {
			a8Pix[i] = byte(80 + i*10)
		}
		imgs.Put(2, 4, 4, 4, gpu.FormatA8, a8Pix)

		pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.2, 0.4, 0.9, 0.85}})
		pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.9, 0.7, 0.5, 0.9}})

		sc.Layers().Set(0, scene.LayerDesc{
			Transform: scene.Transform2D{1, eps, 0, 1, 0, 0},
			Opacity:   1,
			Flags:     scene.LayerVisible,
		})
		sc.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(22, 26, 34, 255)),
			scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 8, 8, 6, 6, float32(gSlot.X), float32(gSlot.Y), 6, 6, 0, pInk),
			scene.GlyphPrimitive(0, scene.AtlasColor, uint16(cSlot.Page), 18, 8, 4, 4, float32(cSlot.X), float32(cSlot.Y), 4, 4, scene.PrimFlagColored, 0),
			scene.GlyphPrimitive(0, scene.AtlasColor, uint16(sSlot.Page), 26, 8, 4, 4, float32(sSlot.X), float32(sSlot.Y), 4, 4, scene.PrimFlagSubpixel, pInk),
			scene.ImagePrimitive(0, 1, 34, 8, 6, 6, 0, 0, 1, 1, 0, 0),
			scene.ImagePrimitive(0, 2, 44, 8, 4, 4, 0, 0, 1, 1, 0, pTint),
			{
				Kind:      scene.PrimClipMask,
				AtlasKind: scene.AtlasShape,
				Flags:     0,
				LayerID:   0,
				AuxID:     uint16(mSlot.Page),
				ParamID:   pInk,
				Bounds:    [4]float32{8, 20, 4, 4},
				UVOrRadii: [4]float32{float32(mSlot.X), float32(mSlot.Y), 4, 4},
			},
		})
		return sc, gpu.Resources{
			MaskAtlas:  maskAtlas,
			ShapeAtlas: shapeAtlas,
			ColorAtlas: colorAtlas,
			Images:     imgs,
		}
	}

	sc1, res1 := build(0)
	sc2, res2 := build(-1e-7)
	r1to1 := NewRenderer(w, h, 1)
	rGen := NewRenderer(w, h, 1)
	defer r1to1.Destroy()
	defer rGen.Destroy()

	// Seed r1to1.buf with garbage to verify firstOpaqueBackgroundCover overwrites completely.
	for i := range r1to1.buf {
		r1to1.buf[i] = 0xAA
	}
	if _, err := r1to1.Render(sc1.Compile(image.Rect(0, 0, w, h), 1, 0), res1); err != nil {
		t.Fatal(err)
	}
	if _, err := rGen.Render(sc2.Compile(image.Rect(0, 0, w, h), 1, 0), res2); err != nil {
		t.Fatal(err)
	}
	a, b := r1to1.Pixels(), rGen.Pixels()
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		if d > 1 {
			px := (i / 4) % w
			py := (i / 4) / w
			t.Fatalf("1:1 vs general mismatch at (%d,%d) ch %d: 1to1=%d gen=%d", px, py, i%4, a[i], b[i])
		}
	}
}
