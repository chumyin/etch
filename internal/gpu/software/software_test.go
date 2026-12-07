package software

import (
	"bytes"
	"image"
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/mock"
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
		ClipBounds: driver.RectF{X: 8, Y: 8, W: float64(w - 16), H: float64(h - 16)},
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

func (noopWindowHandler) ShouldClose() bool   { return true }
func (noopWindowHandler) Closed()             {}
func (noopWindowHandler) Focused()            {}
func (noopWindowHandler) Blurred()            {}
func (noopWindowHandler) MenuItemClicked(int) {}
func (noopWindowHandler) Resized()            {}
func (noopWindowHandler) Moved()              {}
func (noopWindowHandler) Minimized()          {}
func (noopWindowHandler) Restored()           {}
func (noopWindowHandler) Maximized()          {}
func (noopWindowHandler) Unmaximized()        {}
func (noopWindowHandler) EnteredFullScreen()  {}
func (noopWindowHandler) LeftFullScreen()     {}
func (noopWindowHandler) TitleBarChanged()    {}
func (noopWindowHandler) SurfaceEvent(driver.SurfaceEvent) driver.EventOutcome {
	return driver.OutcomeIgnored
}

func newFakeHost(w, h int) *mock.Surface {
	b := mock.New()
	win, _ := b.NewWindow(&driver.WindowOptions{Width: w, Height: h, Surface: true}, noopWindowHandler{})
	return win.(*mock.Window).FakeSurface()
}

type zeroAllocHost struct {
	mock.Surface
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

func (h *zeroAllocHost) Caps() driver.HostCaps {
	return driver.CapNativeDamage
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
	if cap(rBig.blurSrc) > 256*1024 || cap(rBig.blurMips[0]) > 256*1024 {
		t.Fatalf("expected packed blur scratch << 256KB for 80x40 popover, got blurSrc=%d blurMip0=%d", cap(rBig.blurSrc), cap(rBig.blurMips[0]))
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
			ClipBounds: driver.RectF{X: 4, Y: 4, W: 56, H: 56},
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
	r.SetResidency(driver.ResidencyLowMemory)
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

func pixelAt(pix []byte, w, x, y int) [4]byte {
	off := (y*w + x) * 4
	return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
}

func absDiffByte(a, b byte) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

func TestSoftwareCrossLayerClipNoneCoalescedBatch(t *testing.T) {
	const w, h = 64, 64
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	l1, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Transform: scene.TranslateTransform(20, 10),
		Opacity:   0.5,
		Flags:     scene.LayerVisible,
	})
	l2, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Transform: scene.TranslateTransform(40, 30),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})

	// Use 4-primitive chunks (matching Slab min chunk alignment) so Compile coalesces all layers into 1 ClipNone batch.
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		scene.InlineRectPrimitive(0, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		scene.InlineRectPrimitive(0, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		scene.InlineRectPrimitive(0, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
	})
	sc.AllocChunk(l1, 1, []scene.Primitive{
		scene.InlineRectPrimitive(l1, 0, 0, 10, 10, [4]float32{}, 0, scene.PackRGBA8(200, 0, 0, 255)),
		scene.InlineRectPrimitive(l1, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(200, 0, 0, 255)),
		scene.InlineRectPrimitive(l1, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(200, 0, 0, 255)),
		scene.InlineRectPrimitive(l1, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(200, 0, 0, 255)),
	})
	sc.AllocChunk(l2, 2, []scene.Primitive{
		scene.InlineRectPrimitive(l2, 0, 0, 10, 10, [4]float32{}, 0, scene.PackRGBA8(0, 220, 0, 255)),
		scene.InlineRectPrimitive(l2, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(0, 220, 0, 255)),
		scene.InlineRectPrimitive(l2, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(0, 220, 0, 255)),
		scene.InlineRectPrimitive(l2, 0, 0, 1, 1, [4]float32{}, 0, scene.PackRGBA8(0, 220, 0, 255)),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if len(plan.Batches) != 1 || plan.Batches[0].Clip != scene.ClipNone || plan.Batches[0].Range.Count != 12 {
		t.Fatalf("expected 1 coalesced ClipNone batch of 12 prims, got %+v", plan.Batches)
	}

	r := NewRenderer(w, h, 1)
	defer r.Destroy()
	if _, err := r.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}

	pix := r.Pixels()
	// Layer 1 rect at (20..30, 10..20) with opacity 0.5 over black -> (100, 0, 0, 255).
	p1 := pixelAt(pix, w, 24, 14)
	if absDiffByte(p1[0], 100) > 2 || p1[1] != 0 || p1[2] != 0 || p1[3] != 255 {
		t.Fatalf("layer 1 cross-layer pixel (24,14) = %v, want ~[100 0 0 255]", p1)
	}
	// Layer 2 rect at (40..50, 30..40) with opacity 1.0 -> (0, 220, 0, 255).
	p2 := pixelAt(pix, w, 44, 34)
	if p2 != [4]byte{0, 220, 0, 255} {
		t.Fatalf("layer 2 cross-layer pixel (44,34) = %v, want [0 220 0 255]", p2)
	}

	// Out-of-bounds p.LayerID and invisible layer inside a coalesced ClipNone batch must be safely skipped.
	invLayer, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Opacity: 1, Flags: 0})
	manualPlan := *plan
	manualPlan.Layers = append([]scene.LayerGPU(nil), plan.Layers...)
	manualPlan.Primitives = []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 10, 10, 255)),
		scene.InlineRectPrimitive(999, 0, 0, 20, 20, [4]float32{}, 0, scene.PackRGBA8(255, 0, 0, 255)),
		scene.InlineRectPrimitive(invLayer, 0, 0, 20, 20, [4]float32{}, 0, scene.PackRGBA8(0, 255, 0, 255)),
		scene.InlineRectPrimitive(l2, 0, 0, 10, 10, [4]float32{}, 0, scene.PackRGBA8(0, 0, 255, 255)),
	}
	manualPlan.Batches = []scene.DrawBatch{{
		Range:   scene.SlabRange{Start: 0, Count: 4},
		LayerID: 0,
		Shader:  scene.ShaderSDF,
		Clip:    scene.ClipNone,
	}}
	if _, err := r.Render(&manualPlan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if got := pixelAt(r.Pixels(), w, 5, 5); got != [4]byte{10, 10, 10, 255} {
		t.Fatalf("invalid/invisible layer drew into (5,5): %v", got)
	}
	if got := pixelAt(r.Pixels(), w, 44, 34); got != [4]byte{0, 0, 255, 255} {
		t.Fatalf("l2 after invalid layer in (44,34) = %v, want [0 0 255 255]", got)
	}
}

func TestSoftwareBufferAgeAndZeroDamage(t *testing.T) {
	const w, h = 32, 32
	host := newFakeHost(w, h)
	r := NewHostRenderer(host)
	defer r.Destroy()

	if age := r.BufferAge(); age != 0 {
		t.Fatalf("BufferAge before first render = %d, want 0", age)
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(30, 60, 90, 255)),
	})
	plan := sc.Compile(image.Rect(0, 0, w, h), 1, r.BufferAge())
	if _, err := r.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if age := r.BufferAge(); age != 1 {
		t.Fatalf("BufferAge after first render = %d, want 1", age)
	}

	// Zero-damage frame must preserve BufferAge=1, pixels, and skip Present.
	zeroPlan := *plan
	zeroPlan.FullDamage = false
	zeroPlan.BufferAge = 1
	zeroPlan.DamageRects = nil
	stats, err := r.Render(&zeroPlan, gpu.Resources{})
	if err != nil {
		t.Fatal(err)
	}
	if stats.DamageRects != 0 || stats.Draws != 0 || stats.FullDamage {
		t.Fatalf("zero-damage stats unexpected: %+v", stats)
	}
	if err := r.Present(); err != nil {
		t.Fatal(err)
	}
	if host.Frames() != 1 {
		t.Fatalf("expected Present on 0-damage frame to be no-op, frames=%d", host.Frames())
	}
	if age := r.BufferAge(); age != 1 {
		t.Fatalf("BufferAge after 0-damage frame = %d, want 1", age)
	}
	if got := pixelAt(r.Pixels(), w, 10, 10); got != [4]byte{30, 60, 90, 255} {
		t.Fatalf("pixels altered on 0-damage frame: %v", got)
	}

	// Resize resets BufferAge to 0.
	if err := r.Resize(w+16, h+16, 1); err != nil {
		t.Fatal(err)
	}
	if age := r.BufferAge(); age != 0 {
		t.Fatalf("BufferAge after Resize(size) = %d, want 0", age)
	}

	plan2 := sc.Compile(image.Rect(0, 0, w+16, h+16), 1, r.BufferAge())
	if _, err := r.Render(plan2, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if age := r.BufferAge(); age != 1 {
		t.Fatalf("BufferAge after post-resize render = %d, want 1", age)
	}

	// Scale change in Resize also resets BufferAge to 0.
	if err := r.Resize(w+16, h+16, 2); err != nil {
		t.Fatal(err)
	}
	if age := r.BufferAge(); age != 0 {
		t.Fatalf("BufferAge after Resize(scale) = %d, want 0", age)
	}
}

func TestSoftwareClipNodeGPUChainsAndBackdropBlurClip(t *testing.T) {
	const w, h = 96, 96
	sc := scene.NewScene(nil)
	shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 16, MaxPageSize: 32, MaxPages: 2})
	mSlot, _ := shapeAtlas.Alloc(8, 8, 1)
	// Top half (rows 0..3) = 255, bottom half (rows 4..7) = 0.
	maskPix := make([]byte, 8*8)
	for y := 0; y < 4; y++ {
		for x := 0; x < 8; x++ {
			maskPix[y*8+x] = 255
		}
	}
	shapeAtlas.Put(mSlot, maskPix, 8)

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})

	// Outer rounded clip at (16, 16, 64, 64) with radius 14.
	outer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.TranslateTransform(16, 16),
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 64, H: 64},
		ClipRadii:  [4]float32{14, 14, 14, 14},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})

	// Rotated child clip (45 deg around (32, 32) in outer space -> center (48, 48) in world).
	const c45 = 0.70710678
	inner, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     outer,
		Transform:  scene.Transform2D{c45, c45, -c45, c45, 32, 6},
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 36, H: 36},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
	})

	// A8Mask grandchild clip using mSlot page (top half visible, bottom half clipped).
	a8Child, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:       outer,
		Transform:    scene.IdentityTransform(),
		ClipBounds:   driver.RectF{X: 8, Y: 8, W: 48, H: 48},
		ClipMaskSlot: uint16(mSlot.Page),
		Opacity:      1,
		Flags:        scene.LayerVisible | scene.LayerClipA8Mask,
	})

	// Layer with rounded clip and backdrop blur (testing clip evaluation in drawBackdropBlur).
	blurClip, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Transform:  scene.IdentityTransform(),
		ClipBounds: driver.RectF{X: 68, Y: 68, W: 20, H: 20},
		ClipRadii:  [4]float32{6, 6, 6, 6},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(20, 20, 30, 255)),
		// High-contrast stripe behind blurClip so blurred area differs from background.
		scene.InlineRectPrimitive(0, 68, 68, 10, 20, [4]float32{}, 0, scene.PackRGBA8(240, 40, 40, 255)),
	})
	sc.AllocChunk(inner, 1, []scene.Primitive{
		scene.InlineRectPrimitive(inner, -20, -20, 80, 80, [4]float32{}, 0, scene.PackRGBA8(40, 200, 120, 255)),
	})
	sc.AllocChunk(a8Child, 2, []scene.Primitive{
		scene.InlineRectPrimitive(a8Child, 8, 8, 16, 48, [4]float32{}, 0, scene.PackRGBA8(220, 180, 40, 255)),
	})
	sc.AllocChunk(blurClip, 3, []scene.Primitive{
		scene.BackdropBlurPrimitive(blurClip, 60, 60, 32, 32, [4]float32{}, 8),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if !plan.Layers[inner].HasClipChain() || !plan.Layers[a8Child].HasClipChain() {
		t.Fatalf("expected HasClipChain on inner and a8Child: inner=%+v a8=%+v", plan.Layers[inner], plan.Layers[a8Child])
	}

	r := NewRenderer(w, h, 1)
	defer r.Destroy()
	if _, err := r.Render(plan, gpu.Resources{ShapeAtlas: shapeAtlas}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()

	// Inside rotated inner clip center (48, 32): green rect visible.
	if got := pixelAt(pix, w, 48, 32); got != [4]byte{40, 200, 120, 255} {
		t.Fatalf("inside rotated clip (48,32) = %v, want [40 200 120 255]", got)
	}
	// Outer rounded corner (17, 17) is inside outer AABB (16..80) but clipped by radius 14 and rotated inner clip.
	if got := pixelAt(pix, w, 17, 17); got != [4]byte{20, 20, 30, 255} {
		t.Fatalf("outside outer rounded corner (17,17) = %v, want bg [20 20 30 255]", got)
	}
	// Far outside rotated diamond inside outer box (e.g. 74, 24): clipped by rotated inner clip.
	if got := pixelAt(pix, w, 74, 24); got != [4]byte{20, 20, 30, 255} {
		t.Fatalf("outside rotated inner clip (74,24) = %v, want bg [20 20 30 255]", got)
	}
	// Inside a8Child top half (world x=26, y=28 -> outer local (10,12) -> inside mask top half).
	// Wait: mask page is 16x16 total, allocated 8x8 at (0,0), so rows 0..3 of 16 cover y in [8, 20).
	if got := pixelAt(pix, w, 26, 26); got != [4]byte{220, 180, 40, 255} {
		t.Fatalf("inside A8Mask top half (26,26) = %v, want [220 180 40 255]", got)
	}
	// Outside A8Mask bottom half (world x=26, y=54): yellow must be clipped out!
	if got := pixelAt(pix, w, 26, 54); got[0] == 220 && got[1] == 180 {
		t.Fatalf("bottom half of A8Mask (26,54) should be clipped out, got %v", got)
	}
	// BlurClip: pixel (64, 64) is inside BackdropBlur primitive (60..92) but OUTSIDE blurClip (68..88), must remain bg.
	if got := pixelAt(pix, w, 64, 64); got != [4]byte{20, 20, 30, 255} {
		t.Fatalf("backdrop blur outside layer clip (64,64) = %v, want bg [20 20 30 255]", got)
	}
	// BlurClip: pixel (79, 78) is inside blurClip (68..88) and near red/bg seam, must be blurred (mixed red+bg).
	if got := pixelAt(pix, w, 79, 78); got[0] <= 20 || got[0] >= 240 {
		t.Fatalf("backdrop blur inside clip (79,78) expected blurred blend, got %v", got)
	}

	// Graceful fallback when ShapeAtlas is nil for ClipA8Mask.
	if _, err := r.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
}

func TestSoftwareBrushGradientsAndIGNDithering(t *testing.T) {
	const w, h = 64, 64
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})

	// Linear gradient from (4, 0) to (44, 0) with custom stops [0.2, 0.8] and semi-transparent start.
	linID, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P0:     [2]float32{4, 0},
		P1:     [2]float32{44, 0},
		Color0: [4]float32{0.5, 0, 0, 0.5},
		Color1: [4]float32{0, 0, 1, 1},
		Stops:  [2]float32{0.2, 0.8},
	})
	// Radial gradient centered at (32, 46), innerR=4, outerR=14.
	radID, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushRadialGradient,
		P0:     [2]float32{32, 46},
		P1:     [2]float32{4, 14},
		Color0: [4]float32{1, 1, 0, 1},
		Color1: [4]float32{0, 0.5, 0.5, 1},
		Stops:  [2]float32{0, 1},
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 0)),
		scene.GradientRectPrimitive(0, 4, 4, 40, 20, [4]float32{}, 0, linID, 0),
		scene.GradientRectPrimitive(0, 12, 30, 40, 32, [4]float32{4, 4, 4, 4}, 0, radID, 0),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	r := NewRenderer(w, h, 1)
	defer r.Destroy()
	if _, err := r.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()

	// Premultiplied alpha invariant (R, G, B <= A) must hold on every pixel despite IGN dithering.
	for i := 0; i < len(pix); i += 4 {
		a := pix[i+3]
		if pix[i] > a || pix[i+1] > a || pix[i+2] > a {
			t.Fatalf("premultiplied alpha invariant violated at byte %d: %v", i, pix[i:i+4])
		}
	}

	// Linear gradient: x=6 -> t_raw = 2/40 = 0.05 <= stop0 (0.2) -> clamped to Color0 (0.5, 0, 0, 0.5) ~ (128, 0, 0, 128).
	pStart := pixelAt(pix, w, 6, 12)
	if absDiffByte(pStart[0], 128) > 2 || pStart[1] != 0 || pStart[2] != 0 || absDiffByte(pStart[3], 128) > 2 {
		t.Fatalf("linear gradient start (6,12) = %v, want ~[128 0 0 128]", pStart)
	}
	// x=24 -> pixel center 24.5 -> t_raw = 20.5/40 = 0.5125 -> (0.5125-0.2)/0.6 = 0.5208 -> ~50/50 blend.
	pMid := pixelAt(pix, w, 24, 12)
	if absDiffByte(pMid[0], 61) > 3 || absDiffByte(pMid[2], 133) > 3 || absDiffByte(pMid[3], 194) > 3 {
		t.Fatalf("linear gradient mid (24,12) = %v, want ~[61 0 133 194]", pMid)
	}
	// x=40 -> t_raw = 36.5/40 = 0.9125 >= stop1 (0.8) -> clamped to Color1 (0, 0, 255, 255).
	pEnd := pixelAt(pix, w, 40, 12)
	if pEnd[0] > 2 || pEnd[1] > 2 || absDiffByte(pEnd[2], 255) > 2 || pEnd[3] != 255 {
		t.Fatalf("linear gradient end (40,12) = %v, want ~[0 0 255 255]", pEnd)
	}

	// Radial gradient: center (32, 46) inside r0=4 -> Color0 (255, 255, 0, 255).
	pRad0 := pixelAt(pix, w, 32, 46)
	if absDiffByte(pRad0[0], 255) > 2 || absDiffByte(pRad0[1], 255) > 2 || pRad0[2] > 2 || pRad0[3] != 255 {
		t.Fatalf("radial gradient center (32,46) = %v, want ~[255 255 0 255]", pRad0)
	}
	// Radial gradient outer: (48, 46) dist=16.5 >= r1=14 -> Color1 (0, 128, 128, 255).
	pRad1 := pixelAt(pix, w, 48, 46)
	if pRad1[0] > 2 || absDiffByte(pRad1[1], 128) > 2 || absDiffByte(pRad1[2], 128) > 2 || pRad1[3] != 255 {
		t.Fatalf("radial gradient outer (48,46) = %v, want ~[0 128 128 255]", pRad1)
	}
}

func TestSoftwareImageRounded4CornerNearestNormalizedUVAndA8(t *testing.T) {
	const w, h = 64, 64
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})

	imgs := gpu.NewImageCache(1 << 20)
	// 2x2 RGBA checkerboard: (0,0)=red, (1,0)=green, (0,1)=blue, (1,1)=white.
	checker := []byte{
		255, 0, 0, 255, 0, 255, 0, 255,
		0, 0, 255, 255, 255, 255, 255, 255,
	}
	imgs.Put(1, 2, 2, 8, gpu.FormatRGBA8Premul, checker)

	// 2x2 solid RGBA image for 4-corner rounding test.
	solid := []byte{
		200, 100, 50, 255, 200, 100, 50, 255,
		200, 100, 50, 255, 200, 100, 50, 255,
	}
	imgs.Put(2, 2, 2, 8, gpu.FormatRGBA8Premul, solid)

	// 2x2 A8 image (alpha = 128 on left, 255 on right).
	a8 := []byte{
		128, 255,
		128, 255,
	}
	imgs.Put(3, 2, 2, 2, gpu.FormatA8, a8)

	pTint, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.5, 1.0, 0.5, 1.0}})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 10, 10, 255)),
		// 4-corner rounded image at (4, 4, 24, 24): tl=0, tr=10, br=0, bl=10.
		scene.ImagePrimitiveRounded(0, 2, 4, 4, 24, 24, 0, 0, 1, 1, [4]float32{0, 10, 0, 10}, 0, scene.PrimFlagNormalizedUV),
		// Nearest-neighbor scaled 2x2 -> 8x8 at (34, 4, 8, 8) using full [0,0,1,1] normalized UVs.
		scene.ImagePrimitiveRounded(0, 1, 34, 4, 8, 8, 0, 0, 1, 1, [4]float32{}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest),
		// Sub-UV [0.5, 0, 0.5, 1] nearest at (46, 4, 4, 8) -> only right column (green top, white bottom).
		scene.ImagePrimitiveRounded(0, 1, 46, 4, 4, 8, 0.5, 0, 0.5, 1, [4]float32{}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest),
		// Untinted A8 scaled 2x2 -> 8x8 nearest over transparent/black area at (4, 34, 8, 8) -> white (128,128,128) & (255,255,255).
		scene.InlineRectPrimitive(0, 4, 34, 8, 8, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 0)),
		scene.ImagePrimitiveRounded(0, 3, 4, 34, 8, 8, 0, 0, 1, 1, [4]float32{}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest),
		// Tinted A8 at (16, 34, 8, 8).
		scene.ImagePrimitiveRounded(0, 3, 16, 34, 8, 8, 0, 0, 1, 1, [4]float32{}, pTint, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	r := NewRenderer(w, h, 1)
	defer r.Destroy()
	if _, err := r.Render(plan, gpu.Resources{Images: imgs}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()

	// 4-corner rounded: top-left (4,4) has r=0 -> filled!
	if got := pixelAt(pix, w, 4, 4); got != [4]byte{200, 100, 50, 255} {
		t.Fatalf("4-corner rounded TL (4,4) = %v, want [200 100 50 255]", got)
	}
	// Top-right (27,4) has r=10 -> rounded away -> background!
	if got := pixelAt(pix, w, 27, 4); got != [4]byte{10, 10, 10, 255} {
		t.Fatalf("4-corner rounded TR (27,4) = %v, want bg [10 10 10 255]", got)
	}
	// Bottom-right (27,27) has r=0 -> filled!
	if got := pixelAt(pix, w, 27, 27); got != [4]byte{200, 100, 50, 255} {
		t.Fatalf("4-corner rounded BR (27,27) = %v, want [200 100 50 255]", got)
	}
	// Bottom-left (4,27) has r=10 -> rounded away -> background!
	if got := pixelAt(pix, w, 4, 27); got != [4]byte{10, 10, 10, 255} {
		t.Fatalf("4-corner rounded BL (4,27) = %v, want bg [10 10 10 255]", got)
	}

	// Nearest filter: sharp quadrants without blending across border at (37,7) vs (38,7).
	if got := pixelAt(pix, w, 37, 7); got != [4]byte{255, 0, 0, 255} {
		t.Fatalf("nearest TL quadrant (37,7) = %v, want exact red [255 0 0 255]", got)
	}
	if got := pixelAt(pix, w, 38, 7); got != [4]byte{0, 255, 0, 255} {
		t.Fatalf("nearest TR quadrant (38,7) = %v, want exact green [0 255 0 255]", got)
	}
	if got := pixelAt(pix, w, 37, 8); got != [4]byte{0, 0, 255, 255} {
		t.Fatalf("nearest BL quadrant (37,8) = %v, want exact blue [0 0 255 255]", got)
	}

	// Normalized sub-UV [0.5, 0, 0.5, 1]: top=(0,255,0,255), bottom=(255,255,255,255).
	if got := pixelAt(pix, w, 47, 5); got != [4]byte{0, 255, 0, 255} {
		t.Fatalf("normalized sub-UV top (47,5) = %v, want [0 255 0 255]", got)
	}
	if got := pixelAt(pix, w, 47, 10); got != [4]byte{255, 255, 255, 255} {
		t.Fatalf("normalized sub-UV bottom (47,10) = %v, want [255 255 255 255]", got)
	}

	// Untinted A8 over (10,10,10,255): left column alpha 128 -> white (128,128,128,128) over (10,10,10,255) = ~133.
	pA8Left := pixelAt(pix, w, 5, 36)
	if absDiffByte(pA8Left[0], 133) > 2 || pA8Left[0] != pA8Left[1] || pA8Left[1] != pA8Left[2] {
		t.Fatalf("untinted A8 left (5,36) = %v, want gray ~133", pA8Left)
	}
	// Right column alpha 255 -> solid white (255,255,255,255).
	if got := pixelAt(pix, w, 9, 36); got != [4]byte{255, 255, 255, 255} {
		t.Fatalf("untinted A8 right (9,36) = %v, want [255 255 255 255]", got)
	}
	// Tinted A8 right column alpha 255 * tint (0.5, 1, 0.5, 1) -> (128, 255, 128, 255).
	pA8Tint := pixelAt(pix, w, 21, 36)
	if absDiffByte(pA8Tint[0], 128) > 1 || pA8Tint[1] != 255 || absDiffByte(pA8Tint[2], 128) > 1 || pA8Tint[3] != 255 {
		t.Fatalf("tinted A8 right (21,36) = %v, want ~[128 255 128 255]", pA8Tint)
	}
}

func TestSoftwareSnapTextAndColoredGlyphInlineTint(t *testing.T) {
	const w, h = 48, 32
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})

	gSlot, _ := maskAtlas.Alloc(4, 4, 1)
	gPix := make([]byte, 16)
	for i := range gPix {
		gPix[i] = 255
	}
	maskAtlas.Put(gSlot, gPix, 4)

	cSlot, _ := colorAtlas.Alloc(2, 2, 1)
	colorAtlas.Put(cSlot, []byte{
		200, 100, 50, 255, 200, 100, 50, 255,
		200, 100, 50, 255, 200, 100, 50, 255,
	}, 8)

	pWhite, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	// Layer 0 has LayerSnapOnSettle by default -> LayerGPUFlagSnapText is set.
	sc.Layers().Set(0, scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
	})
	// Inline-colored glyph primitive helper.
	inlineEmoji := scene.GlyphPrimitive(0, scene.AtlasColor, uint16(cSlot.Page), 20, 8, 2, 2, float32(cSlot.X), float32(cSlot.Y), 2, 2, scene.PrimFlagColored|scene.PrimFlagInlineColor, 0)
	inlineEmoji.InlineColor = scene.PackRGBA8(128, 128, 64, 128)

	untintedEmoji := scene.GlyphPrimitive(0, scene.AtlasColor, uint16(cSlot.Page), 26, 8, 2, 2, float32(cSlot.X), float32(cSlot.Y), 2, 2, scene.PrimFlagColored, 0)

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
		// Fractional origin (8.3, 8.7) with PrimFlagSnapText -> snaps to (8, 9), crisp 1:1 4x4 white quad at [8..12, 9..13).
		scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page), 8.3, 8.7, 4, 4, float32(gSlot.X), float32(gSlot.Y), 4, 4, scene.PrimFlagSnapText, pWhite),
		inlineEmoji,
		untintedEmoji,
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if !plan.Layers[0].SnapText() {
		t.Fatalf("expected LayerGPUFlagSnapText on layer 0")
	}

	r := NewRenderer(w, h, 1)
	defer r.Destroy()
	if _, err := r.Render(plan, gpu.Resources{MaskAtlas: maskAtlas, ColorAtlas: colorAtlas}); err != nil {
		t.Fatal(err)
	}
	pix := r.Pixels()

	// Snapped glyph: row 8 must be pure black (snapped down to y=9), row 9..12 pure white, row 13 pure black.
	if got := pixelAt(pix, w, 9, 8); got != [4]byte{0, 0, 0, 255} {
		t.Fatalf("snapped glyph row 8 (9,8) = %v, want [0 0 0 255]", got)
	}
	if got := pixelAt(pix, w, 8, 9); got != [4]byte{255, 255, 255, 255} {
		t.Fatalf("snapped glyph top-left (8,9) = %v, want [255 255 255 255]", got)
	}
	if got := pixelAt(pix, w, 11, 12); got != [4]byte{255, 255, 255, 255} {
		t.Fatalf("snapped glyph bottom-right (11,12) = %v, want [255 255 255 255]", got)
	}
	if got := pixelAt(pix, w, 12, 9); got != [4]byte{0, 0, 0, 255} {
		t.Fatalf("snapped glyph right+1 (12,9) = %v, want [0 0 0 255]", got)
	}

	// Inline-colored emoji: (200,100,50,255)/255 * (128,128,64,128)/255 over black -> ~(100, 50, 13, 255).
	pInl := pixelAt(pix, w, 20, 8)
	if absDiffByte(pInl[0], 100) > 2 || absDiffByte(pInl[1], 50) > 2 || absDiffByte(pInl[2], 13) > 2 || pInl[3] != 255 {
		t.Fatalf("inline-tinted colored glyph (20,8) = %v, want ~[100 50 13 255]", pInl)
	}
	// Untinted emoji stays (200, 100, 50, 255).
	if got := pixelAt(pix, w, 26, 8); got != [4]byte{200, 100, 50, 255} {
		t.Fatalf("untinted colored glyph (26,8) = %v, want [200 100 50 255]", got)
	}
}

func TestSoftwareSnapTextSkipsScaledLayers(t *testing.T) {
	const w, h = 32, 16
	sc := scene.NewScene(nil)
	maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 2})
	slot, _ := maskAtlas.Alloc(5, 8, 1)
	pixMask := make([]byte, 5*8)
	for i := range pixMask {
		pixMask[i] = 255
	}
	maskAtlas.Put(slot, pixMask, 5)
	pWhite, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	scaledL, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Transform: scene.Transform2D{0.5, 0, 0, 0.5, 4.3, 4.0},
		Opacity:   1,
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
	})
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
	})
	sc.AllocChunk(scaledL, 1, []scene.Primitive{
		scene.GlyphPrimitive(scaledL, scene.AtlasMask, uint16(slot.Page), 0, 0, 5, 8, float32(slot.X), float32(slot.Y), 5, 8, scene.PrimFlagSnapText, pWhite),
	})

	plan := sc.Compile(image.Rect(0, 0, w, h), 1, 0)
	if plan.Layers[scaledL].SnapText() {
		t.Fatalf("expected SnapText()=false on 0.5x scaled layer")
	}

	r := NewRenderer(w, h, 1)
	defer r.Destroy()
	if _, err := r.Render(plan, gpu.Resources{MaskAtlas: maskAtlas}); err != nil {
		t.Fatal(err)
	}
	// At x=4.3 with scaled width 2.5 ([4.3, 6.8)), pixel 6 center 6.5 falls inside
	// the un-snapped glyph (snapping to 4.0 would end at 6.5 exclusive -> black).
	if got := pixelAt(r.Pixels(), w, 6, 5); got != [4]byte{255, 255, 255, 255} {
		t.Fatalf("scaled glyph pixel (6,5) = %v, expected [255 255 255 255] without origin snapping", got)
	}
}

func TestSoftwareResetSessionAndRenderOverlayIsolatedAtlas(t *testing.T) {
	const w, h = 64, 64

	appAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
	appSlot, _ := appAtlas.Alloc(8, 8, 1)
	appMask := make([]byte, 64)
	for i := range appMask {
		appMask[i] = 255
	}
	appAtlas.Put(appSlot, appMask, 8)

	scApp := scene.NewScene(nil)
	scApp.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	appGlyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(appSlot.Page), 8, 8, 16, 16, float32(appSlot.X), float32(appSlot.Y), float32(appSlot.W), float32(appSlot.H), scene.PrimFlagInlineColor, 0)
	appGlyph.InlineColor = scene.PackRGBA8(20, 220, 40, 255)
	scApp.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, w, h, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
		appGlyph,
	})

	// Separate overlay atlas sharing page 0 and identical slot coordinates, filled with inverted left/right halves.
	ovAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 64, MaxPages: 4})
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
	ovGlyph := scene.GlyphPrimitive(0, scene.AtlasMask, uint16(ovSlot.Page), 36, 36, 16, 16, float32(ovSlot.X), float32(ovSlot.Y), float32(ovSlot.W), float32(ovSlot.H), scene.PrimFlagInlineColor, 0)
	ovGlyph.InlineColor = scene.PackRGBA8(240, 240, 240, 255)
	scOv.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 32, 32, 24, 24, [4]float32{}, 0, scene.PackRGBA8(60, 60, 60, 255)),
		ovGlyph,
	})

	r := NewRenderer(w, h, 1)
	defer r.Destroy()

	appPlan := scApp.Compile(image.Rect(0, 0, w, h), 1, 0)
	ovPlan := scOv.Compile(image.Rect(0, 0, w, h), 1, 1)

	if _, err := r.Render(appPlan, gpu.Resources{MaskAtlas: appAtlas}); err != nil {
		t.Fatalf("Render app: %v", err)
	}
	if r.BufferAge() != 1 {
		t.Fatalf("BufferAge after Render = %d, want 1", r.BufferAge())
	}
	if _, err := r.RenderOverlay(ovPlan, gpu.Resources{MaskAtlas: ovAtlas}); err != nil {
		t.Fatalf("RenderOverlay: %v", err)
	}

	pix := r.Pixels()
	if got := pixelAt(pix, w, 12, 12); got != [4]byte{20, 220, 40, 255} {
		t.Fatalf("app glyph overwritten or wrong: %v", got)
	}
	if got := pixelAt(pix, w, 38, 42); got != [4]byte{60, 60, 60, 255} {
		t.Fatalf("overlay left half wrong (should be bg, not white mask): %v", got)
	}
	if got := pixelAt(pix, w, 48, 42); got != [4]byte{240, 240, 240, 255} {
		t.Fatalf("overlay right half wrong (should be white glyph from isolated ovAtlas): %v", got)
	}

	r.ResetSession()
	if r.BufferAge() != 0 {
		t.Fatalf("BufferAge after ResetSession = %d, want 0", r.BufferAge())
	}
}

func TestSoftwarePerSideRoundedBorderConcentricEllipticalInnerCorners(t *testing.T) {
	const w, h = 160, 120
	const scale float32 = 2.0

	renderSides := func(sides [4]float32) []byte {
		sc := scene.NewScene(nil)
		maskAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 2})
		colorAtlas := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 128, MaxPages: 2})
		shapeAtlas := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 2})
		imgs := gpu.NewImageCache(1 << 20)

		pBg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.05, 0.05, 0.08, 1}})
		pFill, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.05, 0.10, 0.35, 1}})
		pBorder, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1.0, 0.15, 0.15, 1}})

		bg := scene.RectPrimitive(0, 0, 0, float32(w)/scale, float32(h)/scale, [4]float32{}, 0, pBg, 0)
		box := scene.PerSideBorderRectPrimitive(0, 10, 10, 60, 40, [4]float32{6, 6, 6, 6}, sides, pFill, pBorder, 0)
		sc.AllocChunk(0, 0, []scene.Primitive{bg, box})
		plan := sc.Compile(image.Rect(0, 0, w, h), scale, 0)

		r := NewRenderer(w, h, 1)
		defer r.Destroy()
		if _, err := r.Render(plan, gpu.Resources{
			MaskAtlas:  maskAtlas,
			ColorAtlas: colorAtlas,
			ShapeAtlas: shapeAtlas,
			Images:     imgs,
		}); err != nil {
			t.Fatalf("Render: %v", err)
		}
		return append([]byte(nil), r.Pixels()...)
	}

	// Case A: {top:2, right:1, bottom:1, left:1} DIPs @2x => top=4px, left/right/bottom=2px, outerR=12px.
	pixA := renderSides([4]float32{2, 1, 1, 1})
	if px := pixelAt(pixA, w, 80, 22); px[0] < 240 || px[2] > 60 {
		t.Fatalf("Case A: expected top border at (80,22), got %v", px)
	}
	if px := pixelAt(pixA, w, 80, 24); px[0] > 30 || px[2] < 70 {
		t.Fatalf("Case A: expected interior fill below 4px top border at (80,24), got %v", px)
	}
	// At (x0+bl, y0+outerR) = (22, 31) and (22, 32), concentric CSS ellipse has rx=10, ry=8 centered at (32, 32):
	// interior fill reaches the tangent cleanly without circular center shift downward to y=34.
	if px := pixelAt(pixA, w, 22, 31); px[0] > 35 || px[2] < 70 {
		t.Fatalf("Case A: inner corner offset leaked border at tangent (22,31): %v", px)
	}
	if px := pixelAt(pixA, w, 22, 32); px[0] > 30 || px[2] < 70 {
		t.Fatalf("Case A: expected pure fill at (22,32), got %v", px)
	}

	// Case B: single left accent {0, 0, 0, 3} DIPs @2x => left=6px, top=0px, outerR=12px.
	// At top edge tangent (x0+outerR, y0) = (32, 20), border is 0px thick and must show zero horizontal bleed.
	pixB := renderSides([4]float32{0, 0, 0, 3})
	if px := pixelAt(pixB, w, 32, 20); px[0] > 30 || px[2] < 70 {
		t.Fatalf("Case B: expected pure fill with zero border bleed at top tangent (32,20), got %v", px)
	}
	if px := pixelAt(pixB, w, 22, 40); px[0] < 240 || px[2] > 60 {
		t.Fatalf("Case B: expected solid left border at (22,40), got %v", px)
	}
}
