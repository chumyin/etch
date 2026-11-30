package software

import (
	"bytes"
	"image"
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
		Flags:     scene.PrimFlagPremultiplied,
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

func (noopWindowHandler) ShouldClose() bool               { return true }
func (noopWindowHandler) Closed()                         {}
func (noopWindowHandler) Focused()                        {}
func (noopWindowHandler) Blurred()                        {}
func (noopWindowHandler) MenuItemClicked(int)             {}
func (noopWindowHandler) Resized()                        {}
func (noopWindowHandler) Moved()                          {}
func (noopWindowHandler) Minimized()                      {}
func (noopWindowHandler) Restored()                       {}
func (noopWindowHandler) Maximized()                      {}
func (noopWindowHandler) Unmaximized()                    {}
func (noopWindowHandler) EnteredFullScreen()              {}
func (noopWindowHandler) LeftFullScreen()                 {}
func (noopWindowHandler) TitleBarChanged()                {}
func (noopWindowHandler) SurfaceEvent(platform.SurfaceEvent) bool { return false }

func newFakeHost(w, h int) *fake.Surface {
	b := fake.New()
	win, _ := b.NewWindow(&platform.WindowOptions{Width: w, Height: h, Surface: true}, noopWindowHandler{})
	return win.(*fake.Window).FakeSurface()
}

type zeroAllocHost struct {
	fake.Surface
	damageCalls int
	frames      int
	first       int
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

	r := NewRenderer(w, h, 1)
	defer r.Destroy()

	stats, err := r.Render(plan, res)
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if stats.Draws == 0 || stats.BlurPasses != 1 || !stats.FullDamage {
		t.Fatalf("unexpected FrameStats: %+v", stats)
	}

	host := newFakeHost(w, h)
	if err := r.Present(host); err != nil {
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

	r := NewRenderer(w, h, 1)
	if _, err := r.Render(plan, res); err != nil {
		t.Fatal(err)
	}
	if err := r.Present(host); err != nil {
		t.Fatal(err)
	}

	planSteady := *plan
	planSteady.FullDamage = false
	planSteady.BufferAge = 1
	planSteady.DamageRects = []image.Rectangle{image.Rect(4, 4, 24, 24)}

	allocs := testing.AllocsPerRun(20, func() {
		_, _ = r.Render(&planSteady, res)
		_ = r.Present(host)
	})
	if allocs != 0 {
		t.Fatalf("steady software Render+Present allocated %.1f times/run (want 0)", allocs)
	}
}
