package gpu

import (
	"errors"
	"image"
	"math"
	"runtime"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func openOffscreenOptional(t *testing.T, pref string, w, h int, scale float32) (gpu.Renderer, bool) {
	t.Helper()
	r, err := OpenOffscreen(pref, w, h, scale)
	if err != nil {
		if errors.Is(err, driver.ErrUnsupported) {
			return nil, false
		}
		t.Fatalf("OpenOffscreen(%q): %v", pref, err)
	}
	return r, true
}

func buildParityScene() (*scene.Scene, gpu.Resources, image.Rectangle) {
	vp := image.Rect(0, 0, 128, 128)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})
	colorAt := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 64, MaxPageSize: 128, MaxPages: 4})

	// White mask glyph (8x8)
	mSlot, _ := maskAt.Alloc(8, 8, 1)
	mPix := make([]byte, 8*8)
	for i := range mPix {
		mPix[i] = 255
	}
	maskAt.Put(mSlot, mPix, 8)

	// Colored glyph (8x8 white-tinted checkerboard premul RGBA)
	cSlot, _ := colorAt.Alloc(8, 8, 1)
	cPix := make([]byte, 8*8*4)
	for y := range 8 {
		for x := range 8 {
			off := (y*8 + x) * 4
			if (x+y)%2 == 0 {
				cPix[off+0] = 200
				cPix[off+1] = 220
				cPix[off+2] = 240
				cPix[off+3] = 255
			} else {
				cPix[off+0] = 128
				cPix[off+1] = 128
				cPix[off+2] = 128
				cPix[off+3] = 128
			}
		}
	}
	colorAt.Put(cSlot, cPix, 8*4)

	imgs := gpu.NewImageCache(1 << 20)
	// RGBA 4x4 quadrant texture for nearest vs rounded 4-corner test
	rgbaImg := make([]byte, 4*4*4)
	for y := range 4 {
		for x := range 4 {
			off := (y*4 + x) * 4
			rgbaImg[off+0] = uint8(40 + x*60)
			rgbaImg[off+1] = uint8(50 + y*60)
			rgbaImg[off+2] = 200
			rgbaImg[off+3] = 255
		}
	}
	imgs.Put(1, 4, 4, 16, gpu.FormatRGBA8Premul, rgbaImg)

	// FormatA8 8x8 white-alpha swizzle image
	a8Img := make([]byte, 8*8)
	for y := range 8 {
		for x := range 8 {
			a8Img[y*8+x] = uint8((x + y) * 18)
		}
	}
	imgs.Put(2, 8, 8, 8, gpu.FormatA8, a8Img)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})

	// Background + linear gradient + radial gradient.
	linBrush, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushLinearGradient,
		P0:     [2]float32{4, 4},
		P1:     [2]float32{60, 40},
		Color0: [4]float32{0.85, 0.2, 0.15, 1},
		Color1: [4]float32{0.1, 0.35, 0.9, 1},
		Stops:  [2]float32{0, 1},
	})
	radBrush, _ := sc.Brushes().Alloc(scene.BrushGPU{
		Kind:   scene.BrushRadialGradient,
		P0:     [2]float32{94, 32},
		P1:     [2]float32{2, 26},
		Color0: [4]float32{0.9, 0.85, 0.2, 1},
		Color1: [4]float32{0.1, 0.5, 0.3, 1},
		Stops:  [2]float32{0, 1},
	})
	tintParam, _ := sc.Params().Alloc(scene.ParamEntry{
		Color: [4]float32{0.2, 0.9, 0.4, 1},
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 128, 128, [4]float32{}, 0, scene.PackRGBA8(18, 22, 30, 255)),
		scene.GradientRectPrimitive(0, 4, 4, 56, 36, [4]float32{6, 6, 6, 6}, 0, linBrush, 0),
		scene.GradientRectPrimitive(0, 68, 6, 52, 52, [4]float32{10, 10, 10, 10}, 0, radBrush, 0),
		// 4-corner rounded nearest image with normalized UVs.
		scene.ImagePrimitiveRounded(0, 1, 6, 48, 28, 28, 0, 0, 1, 1, [4]float32{2, 6, 10, 4}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest),
		// FormatA8 white-alpha image tinted by tintParam.
		scene.ImagePrimitiveRounded(0, 2, 40, 48, 24, 24, 0, 0, 1, 1, [4]float32{4, 4, 4, 4}, tintParam, scene.PrimFlagNormalizedUV),
	})

	// Cross-layer ClipNone layers.
	layerB, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
		Opacity:   0.85,
		Transform: scene.TranslateTransform(10.3, 82.4), // tests snap-on-settle text
	})
	sc.AllocChunk(layerB, 0, []scene.Primitive{
		scene.InlineRectPrimitive(layerB, 0, 0, 18, 18, [4]float32{3, 3, 3, 3}, 0, scene.PackRGBA8(200, 120, 40, 255)),
		scene.GlyphPrimitive(layerB, scene.AtlasMask, uint16(mSlot.Page), 22.3, 2.4, 8, 8, float32(mSlot.X), float32(mSlot.Y), 8, 8, scene.PrimFlagSnapText|scene.PrimFlagInlineColor, 0),
		// Colored glyph with inline RGBA tint.
		func() scene.Primitive {
			gp := scene.GlyphPrimitive(layerB, scene.AtlasColor, uint16(cSlot.Page), 36, 2, 16, 16, float32(cSlot.X), float32(cSlot.Y), 8, 8, scene.PrimFlagColored|scene.PrimFlagInlineColor, 0)
			gp.InlineColor = scene.PackRGBA8(220, 100, 240, 255)
			return gp
		}(),
	})

	// Nested + rotated ClipNodeGPU chain + backdrop blur inside clipped layer.
	outerClip, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipRounded,
		Opacity:    1,
		Transform:  scene.TranslateTransform(68, 66),
		ClipBounds: driver.RectF{X: 0, Y: 0, W: 54, H: 54},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	rotClip, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     outerClip,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		Opacity:    1,
		Transform:  scene.Transform2D{0.8660254, 0.5, -0.5, 0.8660254, 24, 4},
		ClipBounds: driver.RectF{X: -14, Y: 0, W: 36, H: 36},
	})
	sc.AllocChunk(rotClip, 0, []scene.Primitive{
		scene.InlineRectPrimitive(rotClip, -20, -10, 60, 60, [4]float32{}, 0, scene.PackRGBA8(40, 210, 180, 220)),
		scene.BackdropBlurPrimitive(rotClip, -10, 2, 24, 24, [4]float32{4, 4, 4, 4}, 4),
	})

	res := gpu.Resources{
		MaskAtlas:  maskAt,
		ColorAtlas: colorAt,
		Images:     imgs,
	}
	return sc, res, vp
}

func TestCrossBackendFeatureParity(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("cross-backend Metal+Vulkan+Software parity requires darwin")
	}
	sc, res, vp := buildParityScene()
	plan := sc.Compile(vp, 1, 0)

	renderOffscreen := func(pref string) ([]byte, bool) {
		r, ok := openOffscreenOptional(t, pref, vp.Dx(), vp.Dy(), 1)
		if !ok {
			return nil, false
		}
		defer r.Destroy()
		if _, err := r.Render(plan, res); err != nil {
			t.Fatalf("Render(%q): %v", pref, err)
		}
		rr, ok := r.(gpu.ReadbackRenderer)
		if !ok {
			t.Fatalf("%q does not implement ReadbackRenderer", pref)
		}
		buf := make([]byte, vp.Dx()*vp.Dy()*4)
		stride, w, h, ok := rr.Readback(buf)
		if !ok || w != vp.Dx() || h != vp.Dy() || stride < w*4 {
			t.Fatalf("Readback(%q) = (%d,%d,%d,%v)", pref, stride, w, h, ok)
		}
		out := make([]byte, w*h*4)
		for y := range h {
			copy(out[y*w*4:(y+1)*w*4], buf[y*stride:y*stride+w*4])
		}
		return out, true
	}

	swPix, _ := renderOffscreen("software")
	mtlPix, _ := renderOffscreen("metal")
	vkPix, hasVK := renderOffscreen("vulkan")

	// Blur box in world pixels for BackdropBlurPrimitive(rotClip, -10, 2, 24, 24).
	blurBox := image.Rect(70, 66, 104, 100)

	absDiff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}

	compareGPU := func(aName, bName string, aPix, bPix []byte, limit int) {
		t.Helper()
		var maxDelta, maxIdx int
		for i := range aPix {
			d := absDiff(aPix[i], bPix[i])
			if d > maxDelta {
				maxDelta = d
				maxIdx = i
			}
		}
		if maxDelta > limit {
			px := maxIdx / 4
			t.Errorf("%s vs %s parity exceeded <= %d/255: maxDelta=%d at (%d,%d) %s=%v %s=%v",
				aName, bName, limit, maxDelta, px%vp.Dx(), px/vp.Dx(),
				aName, aPix[px*4:px*4+4], bName, bPix[px*4:px*4+4])
			return
		}
		t.Logf("%s vs %s full-frame maxDelta=%d/255", aName, bName, maxDelta)
	}

	compareSoftware := func(name string, got []byte) {
		t.Helper()
		var maxNonBlurDelta, maxNonBlurIdx int
		var maxBlurDelta, maxBlurIdx int
		for py := range vp.Dy() {
			for px := range vp.Dx() {
				off := (py*vp.Dx() + px) * 4
				inBlur := image.Pt(px, py).In(blurBox)
				for c := range 4 {
					d := absDiff(swPix[off+c], got[off+c])
					if inBlur {
						if d > maxBlurDelta {
							maxBlurDelta = d
							maxBlurIdx = off + c
						}
					} else {
						if d > maxNonBlurDelta {
							maxNonBlurDelta = d
							maxNonBlurIdx = off + c
						}
					}
				}
			}
		}
		if maxNonBlurDelta > 2 {
			px := maxNonBlurIdx / 4
			t.Errorf("%s vs software non-blur parity exceeded <= 2/255: maxDelta=%d at (%d,%d) sw=%v %s=%v",
				name, maxNonBlurDelta, px%vp.Dx(), px/vp.Dx(),
				swPix[px*4:px*4+4], name, got[px*4:px*4+4])
		}
		// Software uses 2-pass box blur while GPU uses dual-Kawase; geometric parity holds within 40/255.
		if maxBlurDelta > 40 {
			px := maxBlurIdx / 4
			t.Errorf("%s vs software blur-region parity exceeded <= 40/255: maxDelta=%d at (%d,%d) sw=%v %s=%v",
				name, maxBlurDelta, px%vp.Dx(), px/vp.Dx(),
				swPix[px*4:px*4+4], name, got[px*4:px*4+4])
		}
		t.Logf("%s vs software maxNonBlurDelta=%d/255 maxBlurDelta=%d/255", name, maxNonBlurDelta, maxBlurDelta)
	}

	compareSoftware("metal", mtlPix)
	if hasVK {
		compareGPU("metal", "vulkan", mtlPix, vkPix, 2)
		compareSoftware("vulkan", vkPix)
	}
}

func TestCrossBackendParityDecoration(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("cross-backend metal vs vulkan decoration parity runs on darwin")
	}
	vp := image.Rect(0, 0, 192, 128)
	sc := scene.NewScene(nil)
	rotLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: [6]float32{0.96, 0.28, -0.28, 0.96, 20, 80},
	})

	pRed, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.2, 0.18, 1}})
	pBlue, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.18, 0.55, 0.95, 1}})
	pGold, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.95, 0.78, 0.15, 1}})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 192, 128, [4]float32{}, 0, scene.PackRGBA8(18, 22, 30, 255)),
		scene.DecorationPrimitive(0, 12, 12, 160, 8, scene.DecoSolid, 2, 0, 0, 0, pGold, 0),
		scene.DecorationPrimitive(0, 12, 28, 160, 8, scene.DecoDotted, 2.5, 8, 2.5, 0.5, pBlue, 0),
		scene.DecorationPrimitive(0, 12, 46, 160, 8, scene.DecoDashed, 2, 12, 7, 1.5, 0, scene.PackRGBA8(90, 230, 140, 255)),
		scene.DecorationPrimitive(0, 12, 64, 160, 12, scene.DecoWavy, 2, 12, 3, 2, pRed, 0),
		scene.DecorationPrimitive(0, 12, 86, 160, 12, scene.DecoDouble, 2, 0, 4, 0, pGold, 0),
	})
	sc.AllocChunk(rotLayer, 1, []scene.Primitive{
		scene.DecorationPrimitive(rotLayer, 0, 0, 120, 10, scene.DecoWavy, 2, 10, 2.5, 0, pBlue, 0),
	})
	plan := sc.Compile(vp, 1, 0)

	renderOffscreen := func(pref string) ([]byte, bool) {
		t.Helper()
		r, ok := openOffscreenOptional(t, pref, vp.Dx(), vp.Dy(), 1)
		if !ok {
			return nil, false
		}
		defer r.Destroy()
		if _, err := r.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("Render(%q): %v", pref, err)
		}
		rr := r.(gpu.ReadbackRenderer)
		buf := make([]byte, vp.Dx()*vp.Dy()*4)
		stride, w, h, ok := rr.Readback(buf)
		if !ok || w != vp.Dx() || h != vp.Dy() {
			t.Fatalf("Readback(%q) failed", pref)
		}
		out := make([]byte, w*h*4)
		for y := range h {
			copy(out[y*w*4:(y+1)*w*4], buf[y*stride:y*stride+w*4])
		}
		return out, true
	}

	swPix, _ := renderOffscreen("software")
	mtlPix, _ := renderOffscreen("metal")
	vkPix, hasVKDeco := renderOffscreen("vulkan")

	check := func(aName, bName string, a, b []byte) {
		t.Helper()
		var maxD, maxIdx int
		for i := range a {
			d := int(a[i]) - int(b[i])
			if d < 0 {
				d = -d
			}
			if d > maxD {
				maxD = d
				maxIdx = i
			}
		}
		if maxD > 2 {
			px := maxIdx / 4
			t.Fatalf("%s vs %s PrimDecoration parity exceeded <= 2/255: maxDelta=%d at (%d,%d) %s=%v %s=%v",
				aName, bName, maxD, px%vp.Dx(), px/vp.Dx(), aName, a[px*4:px*4+4], bName, b[px*4:px*4+4])
		}
		t.Logf("%s vs %s PrimDecoration maxDelta=%d/255", aName, bName, maxD)
	}
	check("metal", "software", mtlPix, swPix)
	if hasVKDeco {
		check("metal", "vulkan", mtlPix, vkPix)
		check("vulkan", "software", vkPix, swPix)
	}
}

func TestCrossBackendParityL05bGradients(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("cross-backend Metal+Vulkan+Software parity requires darwin")
	}
	vp := image.Rect(0, 0, 192, 128)
	sc := scene.NewScene(nil)

	bLinOKLab, _ := sc.Brushes().AllocMultiStopLinear(10.17, 10.23, 48.3, 47.9, scene.BrushSpreadRepeat|scene.BrushFlagInterpOKLab, []scene.GradientStopGPU{
		{Color: [4]float32{0.95, 0.15, 0.15, 1}, Offset: 0.0},
		{Color: [4]float32{0.15, 0.85, 0.35, 1}, Offset: 0.5},
		{Color: [4]float32{0.15, 0.35, 0.95, 1}, Offset: 1.0},
	})
	bRadReflect, _ := sc.Brushes().AllocMultiStopRadial(140, 34, 4, 20, scene.BrushSpreadReflect|scene.BrushFlagInterpLinear, []scene.GradientStopGPU{
		{Color: [4]float32{1.0, 0.9, 0.2, 1}, Offset: 0.0},
		{Color: [4]float32{0.9, 0.2, 0.7, 1}, Offset: 0.6},
		{Color: [4]float32{0.1, 0.1, 0.4, 1}, Offset: 1.0},
	})
	bConic, _ := sc.Brushes().AllocConicGradient(48.13, 94.17, 0.25, 0, scene.BrushFlagInterpOKLab, []scene.GradientStopGPU{
		{Color: [4]float32{1, 0.2, 0.2, 1}, Offset: 0.0},
		{Color: [4]float32{0.2, 1, 0.4, 1}, Offset: 0.33},
		{Color: [4]float32{0.2, 0.4, 1, 1}, Offset: 0.66},
		{Color: [4]float32{1, 0.2, 0.2, 1}, Offset: 1.0},
	})
	bStripes, _ := sc.Brushes().AllocStripes(100.13, 68.17, 112.4, 80.3, 0.5, 0, [4]float32{0.92, 0.94, 0.98, 1}, [4]float32{0.15, 0.25, 0.45, 1})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 192, 128, [4]float32{}, 0, scene.PackRGBA8(16, 18, 24, 255)),
		scene.GradientRectPrimitive(0, 8, 8, 84, 50, [4]float32{6, 6, 6, 6}, 0, bLinOKLab, 0),
		scene.GradientRectPrimitive(0, 100, 8, 84, 50, [4]float32{8, 8, 8, 8}, 0, bRadReflect, 0),
		scene.GradientRectPrimitive(0, 8, 66, 84, 54, [4]float32{24, 24, 24, 24}, 0, bConic, 0),
		scene.GradientRectPrimitive(0, 100, 66, 84, 54, [4]float32{6, 6, 6, 6}, 0, bStripes, 0),
	})
	plan := sc.Compile(vp, 1, 0)

	renderOffscreen := func(pref string) ([]byte, bool) {
		t.Helper()
		r, ok := openOffscreenOptional(t, pref, vp.Dx(), vp.Dy(), 1)
		if !ok {
			return nil, false
		}
		defer r.Destroy()
		if _, err := r.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("Render(%q): %v", pref, err)
		}
		rr := r.(gpu.ReadbackRenderer)
		buf := make([]byte, vp.Dx()*vp.Dy()*4)
		stride, w, h, ok := rr.Readback(buf)
		if !ok || w != vp.Dx() || h != vp.Dy() {
			t.Fatalf("Readback(%q) failed", pref)
		}
		out := make([]byte, w*h*4)
		for y := range h {
			copy(out[y*w*4:(y+1)*w*4], buf[y*stride:y*stride+w*4])
		}
		return out, true
	}

	swPix, _ := renderOffscreen("software")
	mtlPix, _ := renderOffscreen("metal")
	vkPix, hasVKGrad := renderOffscreen("vulkan")

	check := func(aName, bName string, a, b []byte) {
		t.Helper()
		var maxD, maxIdx int
		for i := range a {
			d := int(a[i]) - int(b[i])
			if d < 0 {
				d = -d
			}
			if d > maxD {
				maxD = d
				maxIdx = i
			}
		}
		if maxD > 2 {
			px := maxIdx / 4
			t.Fatalf("%s vs %s gradients parity exceeded <= 2/255: maxDelta=%d at (%d,%d) %s=%v %s=%v",
				aName, bName, maxD, px%vp.Dx(), px/vp.Dx(), aName, a[px*4:px*4+4], bName, b[px*4:px*4+4])
		}
		t.Logf("%s vs %s L0.5b gradients maxDelta=%d/255", aName, bName, maxD)
	}
	check("metal", "software", mtlPix, swPix)
	if hasVKGrad {
		check("metal", "vulkan", mtlPix, vkPix)
		check("vulkan", "software", vkPix, swPix)
	}
}

func TestCrossBackendParityL05bShapes(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("cross-backend Metal+Vulkan+Software parity requires darwin")
	}
	vp := image.Rect(0, 0, 224, 144)
	sc := scene.NewScene(nil)

	pFill, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.16, 0.22, 0.34, 1}})
	pBorder, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.72, 0.22, 1}})
	pInset, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.02, 0.04, 0.08, 0.85}})
	bBorder, _ := sc.Brushes().AllocMultiStopLinear(10, 82, 92, 134, scene.BrushFlagInterpOKLab, []scene.GradientStopGPU{
		{Color: [4]float32{0.95, 0.25, 0.35, 1}, Offset: 0},
		{Color: [4]float32{0.25, 0.85, 0.95, 1}, Offset: 1},
	})

	sqClipLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerClipSquircle,
		Opacity:    1,
		Transform:  scene.IdentityTransform(),
		ClipBounds: driver.RectF{X: 148, Y: 8, W: 66, H: 58},
		ClipRadii:  [4]float32{18, 18, 18, 18},
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 224, 144, [4]float32{}, 0, scene.PackRGBA8(14, 16, 22, 255)),
		scene.SquircleRectPrimitive(0, 10, 10, 62, 54, [4]float32{18, 18, 18, 18}, 2.5, pFill, pBorder),
		scene.PerSideBorderRectPrimitive(0, 80, 10, 60, 54, [4]float32{8, 12, 6, 10}, [4]float32{2, 6, 3, 4}, pFill, pBorder, 0),
		scene.StyledBorderRectPrimitive(0, 10, 78, 62, 56, [4]float32{10, 10, 10, 10}, scene.BorderDashed, 3, 12, 7, 1, pFill, scene.ParamID(bBorder), scene.PrimFlagBorderGradient),
		scene.StyledBorderRectPrimitive(0, 80, 78, 60, 56, [4]float32{10, 10, 10, 10}, scene.BorderDotted, 3, 9, 0, 0.5, pFill, pBorder, 0),
		scene.StyledBorderRectPrimitive(0, 148, 78, 66, 26, [4]float32{6, 6, 6, 6}, scene.BorderDouble, 6, 0, 0, 0, pFill, pBorder, 0),
		scene.SquircleRectPrimitive(0, 148, 108, 66, 26, [4]float32{8, 8, 8, 8}, 0, pFill, 0),
		scene.InsetShadowPrimitive(0, 148, 108, 66, 26, [4]float32{8, 8, 8, 8}, 6, 1, 2, 2, pInset, scene.PrimFlagSquircle),
	})
	sc.AllocChunk(sqClipLayer, 1, []scene.Primitive{
		scene.InlineRectPrimitive(sqClipLayer, 140, 2, 80, 70, [4]float32{}, 0, scene.PackRGBA8(60, 180, 220, 255)),
	})

	plan := sc.Compile(vp, 1, 0)

	renderOffscreen := func(pref string) ([]byte, bool) {
		t.Helper()
		r, ok := openOffscreenOptional(t, pref, vp.Dx(), vp.Dy(), 1)
		if !ok {
			return nil, false
		}
		defer r.Destroy()
		if _, err := r.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("Render(%q): %v", pref, err)
		}
		rr := r.(gpu.ReadbackRenderer)
		buf := make([]byte, vp.Dx()*vp.Dy()*4)
		stride, w, h, ok := rr.Readback(buf)
		if !ok || w != vp.Dx() || h != vp.Dy() {
			t.Fatalf("Readback(%q) failed", pref)
		}
		out := make([]byte, w*h*4)
		for y := range h {
			copy(out[y*w*4:(y+1)*w*4], buf[y*stride:y*stride+w*4])
		}
		return out, true
	}

	swPix, _ := renderOffscreen("software")
	mtlPix, _ := renderOffscreen("metal")
	vkPix, hasVKShapes := renderOffscreen("vulkan")

	check := func(aName, bName string, a, b []byte) {
		t.Helper()
		var maxD, maxIdx int
		for i := range a {
			d := int(a[i]) - int(b[i])
			if d < 0 {
				d = -d
			}
			if d > maxD {
				maxD = d
				maxIdx = i
			}
		}
		if maxD > 2 {
			px := maxIdx / 4
			t.Fatalf("%s vs %s L0.5b shapes parity exceeded <= 2/255: maxDelta=%d at (%d,%d) %s=%v %s=%v",
				aName, bName, maxD, px%vp.Dx(), px/vp.Dx(), aName, a[px*4:px*4+4], bName, b[px*4:px*4+4])
		}
		t.Logf("%s vs %s L0.5b shapes maxDelta=%d/255", aName, bName, maxD)
	}
	check("metal", "software", mtlPix, swPix)
	if hasVKShapes {
		check("metal", "vulkan", mtlPix, vkPix)
		check("vulkan", "software", vkPix, swPix)
	}
}

func renderParityOffscreenOpt(t *testing.T, pref string, plan *scene.FramePlan, res gpu.Resources, vp image.Rectangle) ([]byte, bool) {
	t.Helper()
	r, ok := openOffscreenOptional(t, pref, vp.Dx(), vp.Dy(), 1)
	if !ok {
		return nil, false
	}
	defer r.Destroy()
	if _, err := r.Render(plan, res); err != nil {
		t.Fatalf("Render(%q): %v", pref, err)
	}
	rr, ok := r.(gpu.ReadbackRenderer)
	if !ok {
		t.Fatalf("%q does not implement ReadbackRenderer", pref)
	}
	buf := make([]byte, vp.Dx()*vp.Dy()*4)
	stride, w, h, ok := rr.Readback(buf)
	if !ok || w != vp.Dx() || h != vp.Dy() || stride < w*4 {
		t.Fatalf("Readback(%q) failed", pref)
	}
	out := make([]byte, w*h*4)
	for y := range h {
		copy(out[y*w*4:(y+1)*w*4], buf[y*stride:y*stride+w*4])
	}
	return out, true
}

func renderParityOffscreen(t *testing.T, pref string, plan *scene.FramePlan, res gpu.Resources, vp image.Rectangle) []byte {
	t.Helper()
	r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
	if err != nil {
		t.Fatalf("OpenOffscreen(%q): %v", pref, err)
	}
	defer r.Destroy()
	if _, err := r.Render(plan, res); err != nil {
		t.Fatalf("Render(%q): %v", pref, err)
	}
	rr, ok := r.(gpu.ReadbackRenderer)
	if !ok {
		t.Fatalf("%q does not implement ReadbackRenderer", pref)
	}
	buf := make([]byte, vp.Dx()*vp.Dy()*4)
	stride, w, h, ok := rr.Readback(buf)
	if !ok || w != vp.Dx() || h != vp.Dy() || stride < w*4 {
		t.Fatalf("Readback(%q) = (%d,%d,%d,%v)", pref, stride, w, h, ok)
	}
	out := make([]byte, w*h*4)
	for y := range h {
		copy(out[y*w*4:(y+1)*w*4], buf[y*stride:y*stride+w*4])
	}
	return out
}

func assertParityMaxDiff(t *testing.T, label, aName, bName string, aPix, bPix []byte, vp image.Rectangle, limit int) {
	t.Helper()
	var maxD, maxIdx int
	for i := range aPix {
		d := int(aPix[i]) - int(bPix[i])
		if d < 0 {
			d = -d
		}
		if d > maxD {
			maxD = d
			maxIdx = i
		}
	}
	if maxD > limit {
		px := maxIdx / 4
		t.Errorf("%s %s vs %s parity exceeded <= %d/255: maxDelta=%d at (%d,%d) %s=%v %s=%v",
			label, aName, bName, limit, maxD, px%vp.Dx(), px/vp.Dx(),
			aName, aPix[px*4:px*4+4], bName, bPix[px*4:px*4+4])
		return
	}
	t.Logf("%s %s vs %s maxDelta=%d/255", label, aName, bName, maxD)
}

func TestCrossBackendParityL05c(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("cross-backend Metal+Vulkan+Software parity requires darwin")
	}
	vp := image.Rect(0, 0, 256, 192)
	sc := scene.NewScene(nil)

	// Rich textured background on root so blend, mask, element blur, and progressive blur have distinct contrast.
	var bgPrims []scene.Primitive
	bgPrims = append(bgPrims, scene.InlineRectPrimitive(0, 0, 0, 256, 192, [4]float32{}, 0, scene.PackRGBA8(28, 36, 52, 255)))
	for x := 0; x < 256; x += 16 {
		if (x/16)%2 == 0 {
			bgPrims = append(bgPrims, scene.InlineRectPrimitive(0, float32(x), 0, 8, 192, [4]float32{}, 0, scene.PackRGBA8(44, 58, 84, 255)))
		}
	}
	// Backdrop stripes behind blend & progressive blur zones.
	bgPrims = append(bgPrims,
		scene.InlineRectPrimitive(0, 8, 52, 240, 22, [4]float32{}, 0, scene.PackRGBA8(210, 90, 60, 255)),
		scene.InlineRectPrimitive(0, 8, 136, 148, 44, [4]float32{}, 0, scene.PackRGBA8(220, 170, 50, 255)),
		scene.InlineRectPrimitive(0, 18, 142, 40, 32, [4]float32{}, 0, scene.PackRGBA8(30, 80, 220, 255)),
		scene.InlineRectPrimitive(0, 72, 142, 40, 32, [4]float32{}, 0, scene.PackRGBA8(30, 200, 120, 255)),
	)
	sc.AllocChunk(0, 0, bgPrims)

	// 1. LayerIsolate group opacity with overlapping opaque children (must NOT double-blend overlap).
	isoLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible | scene.LayerIsolate,
		Opacity:   0.65,
		Transform: scene.TranslateTransform(10, 10),
	})
	sc.AllocChunk(isoLayer, 1, []scene.Primitive{
		scene.InlineRectPrimitive(isoLayer, 0, 0, 26, 26, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(230, 40, 40, 255)),
		scene.InlineRectPrimitive(isoLayer, 12, 10, 26, 26, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(40, 120, 240, 255)),
	})

	// 2. Blend modes row (Normal, Multiply, Screen, Overlay, Difference, PlusLighter, SrcIn inside isolated backdrop).
	blendModes := []scene.BlendMode{
		scene.BlendNormal,
		scene.BlendMultiply,
		scene.BlendScreen,
		scene.BlendOverlay,
		scene.BlendDifference,
		scene.BlendPlusLighter,
	}
	for i, bm := range blendModes {
		bl, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Flags:     scene.LayerVisible,
			Opacity:   0.85,
			Transform: scene.TranslateTransform(float32(56+i*28), 46),
			Blend:     bm,
		})
		sc.AllocChunk(bl, int32(10+i), []scene.Primitive{
			scene.InlineRectPrimitive(bl, 0, 0, 22, 34, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(90, 210, 130, 255)),
		})
	}
	// BlendSrcIn inside an isolated parent with semi-transparent dst rect.
	srcInParent, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible | scene.LayerIsolate,
		Opacity:   1,
		Transform: scene.TranslateTransform(224, 46),
	})
	sc.AllocChunk(srcInParent, 20, []scene.Primitive{
		scene.InlineRectPrimitive(srcInParent, 0, 0, 24, 34, [4]float32{10, 10, 10, 10}, 0, scene.PackRGBA8(220, 200, 60, 180)),
	})
	srcInChild, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    srcInParent,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
		Blend:     scene.BlendSrcIn,
	})
	sc.AllocChunk(srcInChild, 21, []scene.Primitive{
		scene.InlineRectPrimitive(srcInChild, 6, 6, 20, 24, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(60, 180, 255, 255)),
	})

	// 3. Mask modes (MaskAlpha, MaskLuminance, MaskInvertedAlpha).
	maskModes := []scene.MaskMode{scene.MaskAlpha, scene.MaskLuminance, scene.MaskInvertedAlpha}
	for i, mm := range maskModes {
		x0 := float32(10 + i*54)
		mLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Flags:     scene.LayerVisible,
			Opacity:   1,
			Transform: scene.TranslateTransform(x0, 92),
		})
		sc.AllocChunk(mLayer, int32(30+i*2), []scene.Primitive{
			scene.InlineRectPrimitive(mLayer, 6, 4, 32, 26, [4]float32{10, 10, 10, 10}, 0, scene.PackRGBA8(240, 240, 240, 200)),
		})
		cLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
			Parent:    0,
			Flags:     scene.LayerVisible,
			Opacity:   1,
			Transform: scene.TranslateTransform(x0, 92),
			MaskMode:  mm,
			MaskLayer: mLayer,
		})
		sc.AllocChunk(cLayer, int32(31+i*2), []scene.Primitive{
			scene.InlineRectPrimitive(cLayer, 0, 0, 44, 34, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(245, 95, 165, 255)),
		})
	}

	// 4. Element blur layer + Progressive backdrop blur primitive.
	blurLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible,
		Opacity:    1,
		Transform:  scene.TranslateTransform(180, 92),
		BlurRadius: 4,
	})
	sc.AllocChunk(blurLayer, 40, []scene.Primitive{
		scene.InlineRectPrimitive(blurLayer, 0, 0, 44, 34, [4]float32{6, 6, 6, 6}, 0, scene.PackRGBA8(80, 230, 255, 255)),
	})
	sc.AllocChunk(0, 50, []scene.Primitive{
		scene.ProgressiveBackdropBlurPrimitive(0, 12, 136, 140, 44, [4]float32{6, 6, 6, 6}, 6, 1, 0, 0.25, 0),
	})

	plan := sc.Compile(vp, 1, 0)
	swPix := renderParityOffscreen(t, "software", plan, gpu.Resources{}, vp)
	mtlPix := renderParityOffscreen(t, "metal", plan, gpu.Resources{}, vp)
	vkPix, hasVK := renderParityOffscreenOpt(t, "vulkan", plan, gpu.Resources{}, vp)

	// GPU vs GPU (Metal Dual-Kawase vs Vulkan Dual-Kawase) must match closely everywhere.
	if hasVK {
		assertParityMaxDiff(t, "L0.5c", "metal", "vulkan", mtlPix, vkPix, vp, 2)
	}

	// Software uses 2-pass box blur on element/progressive blur regions; check non-blur <= 2/255 and blur <= 40/255.
	elemBlurBox := image.Rect(164, 76, 240, 142)
	progBlurBox := image.Rect(10, 134, 154, 182)
	checkSw := func(name string, got []byte) {
		t.Helper()
		var maxNonBlur, maxNonBlurIdx, maxBlur, maxBlurIdx int
		for py := range vp.Dy() {
			for px := range vp.Dx() {
				pt := image.Pt(px, py)
				inBlur := pt.In(elemBlurBox) || pt.In(progBlurBox)
				off := (py*vp.Dx() + px) * 4
				for c := range 4 {
					d := int(swPix[off+c]) - int(got[off+c])
					if d < 0 {
						d = -d
					}
					if inBlur {
						if d > maxBlur {
							maxBlur = d
							maxBlurIdx = off + c
						}
					} else if d > maxNonBlur {
						maxNonBlur = d
						maxNonBlurIdx = off + c
					}
				}
			}
		}
		if maxNonBlur > 2 {
			px := maxNonBlurIdx / 4
			t.Errorf("L0.5c %s vs software non-blur parity exceeded <= 2/255: maxDelta=%d at (%d,%d) sw=%v %s=%v",
				name, maxNonBlur, px%vp.Dx(), px/vp.Dx(), swPix[px*4:px*4+4], name, got[px*4:px*4+4])
		}
		if maxBlur > 40 {
			px := maxBlurIdx / 4
			t.Errorf("L0.5c %s vs software blur-region parity exceeded <= 40/255: maxDelta=%d at (%d,%d) sw=%v %s=%v",
				name, maxBlur, px%vp.Dx(), px/vp.Dx(), swPix[px*4:px*4+4], name, got[px*4:px*4+4])
		}
		t.Logf("L0.5c %s vs software maxNonBlur=%d/255 maxBlur=%d/255", name, maxNonBlur, maxBlur)
	}
	checkSw("metal", mtlPix)
	if hasVK {
		checkSw("vulkan", vkPix)
	}
}

func TestCrossBackendParityL05d(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("cross-backend Metal+Vulkan+Software parity requires darwin")
	}
	vp := image.Rect(0, 0, 224, 144)
	sc := scene.NewScene(nil)

	imgs := gpu.NewImageCache(1 << 20)
	tex := make([]byte, 8*8*4)
	for y := range 8 {
		for x := range 8 {
			off := (y*8 + x) * 4
			tex[off+0] = uint8(40 + x*28)
			tex[off+1] = uint8(40 + y*28)
			tex[off+2] = 220
			tex[off+3] = 255
		}
	}
	imgs.Put(1, 8, 8, 32, gpu.FormatRGBA8Premul, tex)

	grad, _ := sc.Brushes().AllocMultiStopLinear(-24, -18, 24, 18, scene.BrushFlagInterpOKLab, []scene.GradientStopGPU{
		{Color: [4]float32{0.95, 0.25, 0.2, 1}, Offset: 0},
		{Color: [4]float32{0.2, 0.85, 0.95, 1}, Offset: 1},
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 224, 144, [4]float32{}, 0, scene.PackRGBA8(16, 20, 28, 255)),
	})

	// Perspective Y-rotation card with rounded gradient rect + image.
	cardM := scene.MulMat4(
		scene.Translate3DMat4(68, 72, 0),
		scene.MulMat4(scene.PerspectiveMat4(260), scene.RotateYMat4(float32(28*math.Pi/180))),
	)
	cardLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	sc.Layers().SetTransform3D(cardLayer, cardM)
	sc.AllocChunk(cardLayer, 1, []scene.Primitive{
		scene.GradientRectPrimitive(cardLayer, -44, -44, 88, 88, [4]float32{10, 10, 10, 10}, 0, grad, 0),
		scene.ImagePrimitive(cardLayer, 1, -24, -24, 48, 48, 0, 0, 1, 1, 6, 0),
	})

	// Perspective X-tilted front-facing card.
	tiltM := scene.MulMat4(
		scene.Translate3DMat4(168, 52, 0),
		scene.MulMat4(scene.PerspectiveMat4(240), scene.RotateXMat4(float32(-32*math.Pi/180))),
	)
	tiltLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	sc.Layers().SetTransform3D(tiltLayer, tiltM)
	sc.AllocChunk(tiltLayer, 2, []scene.Primitive{
		scene.InlineRectPrimitive(tiltLayer, -34, -24, 68, 48, [4]float32{8, 8, 8, 8}, 0, scene.PackRGBA8(240, 180, 50, 255)),
	})

	// Backface-culled card rotated > 90° around Y (must be completely invisible on all backends).
	culledM := scene.MulMat4(
		scene.Translate3DMat4(168, 110, 0),
		scene.MulMat4(scene.PerspectiveMat4(240), scene.RotateYMat4(float32(135*math.Pi/180))),
	)
	culledLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible | scene.LayerBackfaceCull,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	sc.Layers().SetTransform3D(culledLayer, culledM)
	sc.AllocChunk(culledLayer, 3, []scene.Primitive{
		scene.InlineRectPrimitive(culledLayer, -30, -18, 60, 36, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(255, 40, 40, 255)),
	})

	plan := sc.Compile(vp, 1, 0)
	res := gpu.Resources{Images: imgs}
	swPix := renderParityOffscreen(t, "software", plan, res, vp)
	mtlPix := renderParityOffscreen(t, "metal", plan, res, vp)
	vkPix, hasVK := renderParityOffscreenOpt(t, "vulkan", plan, res, vp)

	// Verify backface-culled card region stays exact background color (16, 20, 28, 255).
	pixChecks := map[string][]byte{"software": swPix, "metal": mtlPix}
	if hasVK {
		pixChecks["vulkan"] = vkPix
	}
	for name, pix := range pixChecks {
		off := (110*vp.Dx() + 168) * 4
		got := pix[off : off+4]
		if got[0] != 16 || got[1] != 20 || got[2] != 28 || got[3] != 255 {
			t.Fatalf("%s backface-culled region at (168,110) = %v, want background [16 20 28 255]", name, got)
		}
	}

	assertParityMaxDiff(t, "L0.5d", "metal", "software", mtlPix, swPix, vp, 2)
	if hasVK {
		assertParityMaxDiff(t, "L0.5d", "metal", "vulkan", mtlPix, vkPix, vp, 2)
		assertParityMaxDiff(t, "L0.5d", "vulkan", "software", vkPix, swPix, vp, 2)
	}
}

func TestEarlyZStackedOpaqueTranslucentParity(t *testing.T) {
	vp := image.Rect(0, 0, 160, 120)
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})

	layTrans, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent: 0, Transform: scene.IdentityTransform(), Opacity: 0.65, Flags: scene.LayerVisible,
	})
	layClippedOpaque, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent: 0, Transform: scene.IdentityTransform(), Opacity: 1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ClipBounds: geom.RectF{X: 30, Y: 20, W: 90, H: 80},
	})
	pSemiGreen, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.05, 0.45, 0.15, 0.55}})

	// Interleaved opaque and translucent draw stack:
	// order 0: opaque dark blue background
	// order 1: semi-transparent green rect
	// order 2: translucent layer rect (z=2)
	// order 3: clipped opaque red rect (occludes order 0..2 inside [30,20,90,80])
	// order 4: rounded translucent gold card on top of order 3
	// order 5: opaque cyan square partially covering order 4
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(18, 28, 56, 255)),
		scene.RectPrimitive(0, 10, 10, 120, 90, [4]float32{}, 0, pSemiGreen, 0),
	})
	sc.AllocChunk(layTrans, 1, []scene.Primitive{
		scene.InlineRectPrimitive(layTrans, 20, 15, 100, 75, [4]float32{}, 0, scene.PackRGBA8(120, 80, 190, 255)),
	})
	sc.AllocChunk(layClippedOpaque, 2, []scene.Primitive{
		scene.InlineRectPrimitive(layClippedOpaque, 20, 10, 110, 95, [4]float32{}, 0, scene.PackRGBA8(200, 48, 48, 255)),
	})
	sc.AllocChunk(0, 3, []scene.Primitive{
		scene.InlineRectPrimitive(0, 40, 30, 80, 50, [4]float32{8, 8, 8, 8}, 0, scene.PackRGBA8(180, 140, 20, 200)),
		scene.InlineRectPrimitive(0, 60, 40, 40, 30, [4]float32{}, 0, scene.PackRGBA8(24, 190, 210, 255)),
	})

	plan := sc.Compile(vp, 1, 0)
	if plan.Flags&scene.PlanHasOpaqueEarlyZ == 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ active, flags=%v", plan.Flags)
	}
	swPix := renderParityOffscreen(t, "software", plan, gpu.Resources{}, vp)
	mtlPix := renderParityOffscreen(t, "metal", plan, gpu.Resources{}, vp)
	vkPix, hasVK := renderParityOffscreenOpt(t, "vulkan", plan, gpu.Resources{}, vp)

	assertParityMaxDiff(t, "EarlyZ", "metal", "software", mtlPix, swPix, vp, 2)
	if hasVK {
		assertParityMaxDiff(t, "EarlyZ", "metal", "vulkan", mtlPix, vkPix, vp, 2)
		assertParityMaxDiff(t, "EarlyZ", "vulkan", "software", vkPix, swPix, vp, 2)
	}
}

func TestBindlessMultiPageAndMultiImageParity(t *testing.T) {
	vp := image.Rect(0, 0, 160, 120)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 8})
	var glyphSlots [4]atlas.Slot
	for p := range 4 {
		sl, ok := maskAt.Alloc(16, 16, 1)
		if !ok {
			t.Fatalf("Alloc mask page %d failed", p)
		}
		pix := make([]byte, 16*16)
		for y := range 16 {
			for x := range 16 {
				pix[y*16+x] = uint8(160 + (p*20+x*3+y*2)%95)
			}
		}
		maskAt.Put(sl, pix, 16)
		glyphSlots[p] = sl
	}

	imgs := gpu.NewImageCache(64 << 20)
	for i := uint16(1); i <= 4; i++ {
		pix := make([]byte, 8*8*4)
		for y := range 8 {
			for x := range 8 {
				off := (y*8 + x) * 4
				pix[off+0] = uint8(30 * i)
				pix[off+1] = uint8(40 + x*25)
				pix[off+2] = uint8(40 + y*25)
				pix[off+3] = 255
			}
		}
		imgs.Put(i, 8, 8, 32, gpu.FormatRGBA8Premul, pix)
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.92, 0.88, 0.98, 1}})

	prims := make([]scene.Primitive, 0, 13)
	// Order 0: dark background.
	prims = append(prims, scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(14, 18, 28, 255)))
	// 4 mask glyphs across 4 distinct atlas pages (contiguous in stream).
	for p := range 4 {
		sl := glyphSlots[p]
		prims = append(prims, scene.GlyphPrimitive(0, scene.AtlasMask, uint16(sl.Page),
			float32(10+p*24), 16, 16, 16, float32(sl.X), float32(sl.Y), float32(sl.W), float32(sl.H), 0, pInk))
	}
	// 4 distinct images across IDs 1..4 (contiguous in stream).
	for i := uint16(1); i <= 4; i++ {
		prims = append(prims, scene.ImagePrimitive(0, i, float32(10+int(i-1)*28), 52, 20, 20, 0, 0, 1, 1, 3, 0))
	}
	sc.AllocChunk(0, 0, prims)

	plan := sc.Compile(vp, 1, 0)
	res := gpu.Resources{MaskAtlas: maskAt, Images: imgs}

	swPix := renderParityOffscreen(t, "software", plan, res, vp)

	renderWithStats := func(pref string) ([]byte, gpu.FrameStats, bool) {
		r, ok := openOffscreenOptional(t, pref, vp.Dx(), vp.Dy(), 1)
		if !ok {
			return nil, gpu.FrameStats{}, false
		}
		defer r.Destroy()
		stats, err := r.Render(plan, res)
		if err != nil {
			t.Fatalf("Render(%s): %v", pref, err)
		}
		pix := make([]byte, vp.Dx()*vp.Dy()*4)
		rr := r.(gpu.ReadbackRenderer)
		if _, _, _, ok := rr.Readback(pix); !ok {
			t.Fatalf("Readback(%s) failed", pref)
		}
		return pix, stats, true
	}

	mtlPix, mtlStats, _ := renderWithStats("metal")
	vkPix, vkStats, hasVK := renderWithStats("vulkan")

	// Expect <= 3 total draws (1 bg + 1 bindless glyphs + 1 bindless images) instead of 9.
	if mtlStats.Draws > 3 {
		t.Fatalf("Metal bindless coalescing failed: Draws=%d (want <= 3)", mtlStats.Draws)
	}
	assertParityMaxDiff(t, "Bindless", "metal", "software", mtlPix, swPix, vp, 2)
	if hasVK {
		if vkStats.Draws > 3 {
			t.Fatalf("Vulkan bindless coalescing failed: Draws=%d (want <= 3)", vkStats.Draws)
		}
		assertParityMaxDiff(t, "Bindless", "metal", "vulkan", mtlPix, vkPix, vp, 2)
		assertParityMaxDiff(t, "Bindless", "vulkan", "software", vkPix, swPix, vp, 2)
	}
}

func TestFragmented10kIndirectParityAndDrawCount(t *testing.T) {
	vp := image.Rect(0, 0, 240, 180)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 8})
	var glyphSlots [4]atlas.Slot
	for p := range 4 {
		sl, ok := maskAt.Alloc(12, 12, 1)
		if !ok {
			t.Fatalf("Alloc mask page %d failed", p)
		}
		pix := make([]byte, 12*12)
		for y := range 12 {
			for x := range 12 {
				pix[y*12+x] = uint8(150 + (p*19+x*4+y*3)%105)
			}
		}
		maskAt.Put(sl, pix, 12)
		glyphSlots[p] = sl
	}

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.94, 0.90, 0.98, 1}})

	const chunks = 200
	const primsPerChunk = 50
	for ch := range chunks {
		prims := make([]scene.Primitive, 0, primsPerChunk)
		yBase := float32(ch * 22)
		for j := range primsPerChunk {
			if j%2 == 0 {
				x := float32((j / 2) * 9)
				c := scene.PackRGBA8(uint8(40+(ch*7)%180), uint8(50+(j*5)%180), uint8(80+(ch+j)%150), 255)
				prims = append(prims, scene.InlineRectPrimitive(0, x, yBase, 16, 16, [4]float32{}, 0, c))
			} else {
				pg := (ch + j/2) % 4
				sl := glyphSlots[pg]
				x := float32((j/2)*9 + 2)
				prims = append(prims, scene.GlyphPrimitive(0, scene.AtlasMask, uint16(sl.Page),
					x, yBase+2, 12, 12, float32(sl.X), float32(sl.Y), float32(sl.W), float32(sl.H), 0, pInk))
			}
		}
		sc.AllocChunk(0, 0, prims)
	}

	res := gpu.Resources{MaskAtlas: maskAt}
	openR := func(pref string) gpu.Renderer {
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Fatalf("OpenOffscreen(%s): %v", pref, err)
		}
		return r
	}
	swR := openR("software")
	defer swR.Destroy()
	mtlR := openR("metal")
	defer mtlR.Destroy()
	vkR, hasVKInd := openOffscreenOptional(t, "vulkan", vp.Dx(), vp.Dy(), 1)
	if hasVKInd {
		defer vkR.Destroy()
	}

	renderPix := func(r gpu.Renderer, plan *scene.FramePlan) ([]byte, gpu.FrameStats) {
		stats, err := r.Render(plan, res)
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		pix := make([]byte, vp.Dx()*vp.Dy()*4)
		rr := r.(gpu.ReadbackRenderer)
		if _, _, _, ok := rr.Readback(pix); !ok {
			t.Fatalf("Readback failed")
		}
		return pix, stats
	}

	// Frame 1: initial scroll Y = 0.
	plan1 := sc.Compile(vp, 1, 0)
	if plan1.Flags&scene.PlanHasIndirect == 0 {
		t.Fatalf("expected PlanHasIndirect active on 200-chunk fragmented scene, flags=%v", plan1.Flags)
	}
	if len(plan1.IndirectGroups) > 4 {
		t.Fatalf("expected <= 4 indirect groups, got %d", len(plan1.IndirectGroups))
	}
	sw1, _ := renderPix(swR, plan1)
	mtl1, mtlStats1 := renderPix(mtlR, plan1)
	if mtlStats1.Draws > 4 {
		t.Fatalf("Metal indirect draws=%d (want <= 4)", mtlStats1.Draws)
	}
	assertParityMaxDiff(t, "Indirect10k-f1", "metal", "software", mtl1, sw1, vp, 2)
	if hasVKInd {
		vk1, vkStats1 := renderPix(vkR, plan1)
		if vkStats1.Draws > 4 {
			t.Fatalf("Vulkan indirect draws=%d (want <= 4)", vkStats1.Draws)
		}
		assertParityMaxDiff(t, "Indirect10k-f1", "metal", "vulkan", mtl1, vk1, vp, 2)
		assertParityMaxDiff(t, "Indirect10k-f1", "vulkan", "software", vk1, sw1, vp, 2)
	}

	// Frame 2: scroll layer Y by -440 DIPs (IndirectDirty should stay false; compute cull picks newly visible chunks).
	sc.Layers().Set(0, scene.LayerDesc{Transform: [6]float32{1, 0, 0, 1, 0, -440}, Opacity: 1, Flags: scene.LayerVisible})
	plan2 := sc.Compile(vp, 1, 0)
	if plan2.Flags&scene.PlanHasIndirect == 0 {
		t.Fatalf("expected PlanHasIndirect still active on scroll, flags=%v", plan2.Flags)
	}
	if plan2.IndirectDirty {
		t.Fatalf("expected IndirectDirty=false on pure layer scroll")
	}
	sw2, _ := renderPix(swR, plan2)
	mtl2, mtlStats2 := renderPix(mtlR, plan2)
	if mtlStats2.Draws > 4 {
		t.Fatalf("Metal scroll indirect draws=%d (want <= 4)", mtlStats2.Draws)
	}
	assertParityMaxDiff(t, "Indirect10k-f2", "metal", "software", mtl2, sw2, vp, 2)
	if hasVKInd {
		vk2, vkStats2 := renderPix(vkR, plan2)
		if vkStats2.Draws > 4 {
			t.Fatalf("Vulkan scroll indirect draws=%d (want <= 4)", vkStats2.Draws)
		}
		assertParityMaxDiff(t, "Indirect10k-f2", "metal", "vulkan", mtl2, vk2, vp, 2)
		assertParityMaxDiff(t, "Indirect10k-f2", "vulkan", "software", vk2, sw2, vp, 2)
	}
}

func TestTileCacheColdHitScrollInvalidatePurgeParity(t *testing.T) {
	vp := image.Rect(0, 0, 320, 280)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 64, MaxPageSize: 64, MaxPages: 4})
	sl, ok := maskAt.Alloc(12, 12, 1)
	if !ok {
		t.Fatalf("Alloc mask glyph failed")
	}
	gpix := make([]byte, 12*12)
	for y := range 12 {
		for x := range 12 {
			gpix[y*12+x] = uint8(140 + (x*7+y*5)%115)
		}
	}
	maskAt.Put(sl, gpix, 12)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	l1, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:  scene.IdentityTransform(),
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ClipBounds: geom.RectF{X: 16, Y: 16, W: 288, H: 248},
	})
	pInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.96, 0.92, 0.88, 1}})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 320, 280, [4]float32{}, 0, scene.PackRGBA8(18, 22, 32, 255)),
	})
	prims := make([]scene.Primitive, 60)
	for i := range prims {
		col := i % 10
		row := i / 10
		x := float32(20 + col*26)
		y := float32(20 + row*36)
		if i%2 == 0 {
			prims[i] = scene.InlineRectPrimitive(l1, x, y, 22, 22, [4]float32{4, 4, 4, 4}, 0,
				scene.PackRGBA8(uint8(70+col*15), uint8(100+row*20), 210, 255))
		} else {
			prims[i] = scene.GlyphPrimitive(l1, scene.AtlasMask, uint16(sl.Page),
				x+4, y+4, 12, 12, float32(sl.X), float32(sl.Y), float32(sl.W), float32(sl.H), 0, pInk)
		}
	}
	cid := sc.AllocChunk(l1, 1, prims)
	res := gpu.Resources{MaskAtlas: maskAt}

	openR := func(pref string) gpu.Renderer {
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Fatalf("OpenOffscreen(%s): %v", pref, err)
		}
		return r
	}
	swR := openR("software")
	defer swR.Destroy()
	mtlR := openR("metal")
	defer mtlR.Destroy()
	vkR, hasVKTile := openOffscreenOptional(t, "vulkan", vp.Dx(), vp.Dy(), 1)
	if hasVKTile {
		defer vkR.Destroy()
	}

	renderCheck := func(label string, plan *scene.FramePlan) (gpu.FrameStats, gpu.FrameStats) {
		renderOne := func(r gpu.Renderer, name string) ([]byte, gpu.FrameStats) {
			st, err := r.Render(plan, res)
			if err != nil {
				t.Fatalf("%s Render(%s) failed: %v", label, name, err)
			}
			pix := make([]byte, vp.Dx()*vp.Dy()*4)
			rr := r.(gpu.ReadbackRenderer)
			if _, _, _, ok := rr.Readback(pix); !ok {
				t.Fatalf("%s Readback(%s) failed", label, name)
			}
			return pix, st
		}
		swPix, _ := renderOne(swR, "software")
		mtlPix, mtlSt := renderOne(mtlR, "metal")
		assertParityMaxDiff(t, label, "metal", "software", mtlPix, swPix, vp, 2)
		var vkSt gpu.FrameStats
		if hasVKTile {
			vkPix, st := renderOne(vkR, "vulkan")
			vkSt = st
			assertParityMaxDiff(t, label, "metal", "vulkan", mtlPix, vkPix, vp, 2)
			assertParityMaxDiff(t, label, "vulkan", "software", vkPix, swPix, vp, 2)
		}
		return mtlSt, vkSt
	}

	// 1. Cold frame: not tile-cached yet.
	p1 := sc.Compile(vp, 1, 0)
	if p1.Flags&scene.PlanHasTileCache != 0 {
		t.Fatalf("cold frame unexpectedly used tile cache")
	}
	renderCheck("TileCold", p1)

	// 2. Second steady frame: promoted to tile cache (populates 512x512 tile).
	p2 := sc.Compile(vp, 1, 0)
	if p2.Flags&scene.PlanHasTileCache == 0 || len(p2.CachedLayers) != 1 {
		t.Fatalf("expected frame 2 tile promotion, flags=%v len=%d", p2.Flags, len(p2.CachedLayers))
	}
	renderCheck("TilePopulate", p2)

	// 3. Steady warm hit: composites single cached tile + background (<= 2 draws).
	p3 := sc.Compile(vp, 1, 0)
	mtl3, vk3 := renderCheck("TileWarmHit", p3)
	if mtl3.Draws > 2 || (hasVKTile && vk3.Draws > 2) {
		t.Fatalf("expected warm tile hit Draws<=2, got metal=%d vulkan=%d", mtl3.Draws, vk3.Draws)
	}

	// 4. Integer scroll hit (clip stays fixed while layer translates +12,+16).
	sc.Layers().Set(l1, scene.LayerDesc{
		Transform:  [6]float32{1, 0, 0, 1, 12, 16},
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ClipBounds: geom.RectF{X: 16, Y: 16, W: 288, H: 248},
	})
	p4 := sc.Compile(vp, 1, 0)
	if p4.Flags&scene.PlanHasTileCache == 0 {
		t.Fatalf("expected scroll frame still tile-cached")
	}
	mtl4, vk4 := renderCheck("TileScrollHit", p4)
	if mtl4.Draws > 2 || (hasVKTile && vk4.Draws > 2) {
		t.Fatalf("expected scroll tile hit Draws<=2, got metal=%d vulkan=%d", mtl4.Draws, vk4.Draws)
	}

	// 5. Content mutation invalidates tile cache immediately and renders updated pixels.
	prims[0] = scene.InlineRectPrimitive(l1, 20, 20, 22, 22, [4]float32{4, 4, 4, 4}, 0, scene.PackRGBA8(255, 40, 40, 255))
	sc.UpdateChunk(cid, prims)
	p5 := sc.Compile(vp, 1, 0)
	if p5.Flags&scene.PlanHasTileCache != 0 {
		t.Fatalf("expected content mutation to invalidate tile cache")
	}
	mtl5, vk5 := renderCheck("TileMutated", p5)
	if mtl5.Draws < 1 || mtl5.Instances < 1 || (hasVKTile && vk5.Draws < 4) {
		t.Fatalf("expected invalidated fallback draws (mtl>=1, vk>=4), got metal=%d (insts=%d) vulkan=%d", mtl5.Draws, mtl5.Instances, vk5.Draws)
	}

	// 6-7. Re-promote new content and verify warm hit.
	p6 := sc.Compile(vp, 1, 0)
	renderCheck("TileRewarm", p6)
	p7 := sc.Compile(vp, 1, 0)
	mtl7, vk7 := renderCheck("TileRewarmHit", p7)
	if mtl7.Draws > 2 || (hasVKTile && vk7.Draws > 2) {
		t.Fatalf("expected re-warmed hit Draws<=2, got metal=%d vulkan=%d", mtl7.Draws, vk7.Draws)
	}

	// 8-9. ResidencyHidden purges all GPU tiles; next frame repopulates cleanly and following frame hits again.
	mtlR.SetResidency(driver.ResidencyHidden)
	if hasVKTile {
		vkR.SetResidency(driver.ResidencyHidden)
	}
	p8 := sc.Compile(vp, 1, 0)
	mtl8, vk8 := renderCheck("TileAfterPurge", p8)
	if mtl8.Draws <= 2 || (hasVKTile && vk8.Draws <= 2) {
		t.Fatalf("expected re-populate after purge (Draws>2), got metal=%d vulkan=%d", mtl8.Draws, vk8.Draws)
	}
	p9 := sc.Compile(vp, 1, 0)
	mtl9, vk9 := renderCheck("TileHitAfterPurge", p9)
	if mtl9.Draws > 2 || (hasVKTile && vk9.Draws > 2) {
		t.Fatalf("expected hit after re-populate (Draws<=2), got metal=%d vulkan=%d", mtl9.Draws, vk9.Draws)
	}
}

func TestTileCacheBlurOverlayAndClipScrollParity(t *testing.T) {
	vp := image.Rect(0, 0, 320, 280)
	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	lList, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:  scene.IdentityTransform(),
		Opacity:    1,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ClipBounds: geom.RectF{X: 0, Y: 48, W: 320, H: 232},
	})
	lHud, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 320, 280, [4]float32{}, 0, scene.PackRGBA8(14, 18, 28, 255)),
	})
	// Tall list spanning y = 0..1080 (> 2 tiles high) so scrolling moves chunks across ClipBounds and 512px tile boundary.
	for row := range 18 {
		prims := make([]scene.Primitive, 5)
		yBase := float32(row * 60)
		for col := range 5 {
			prims[col] = scene.InlineRectPrimitive(lList, float32(12+col*60), yBase+6, 52, 48, [4]float32{6, 6, 6, 6}, 0,
				scene.PackRGBA8(uint8(40+row*10), uint8(90+col*25), 210, 255))
		}
		sc.AllocChunk(lList, int32(row+1), prims)
	}
	sc.AllocChunk(lHud, 100, []scene.Primitive{
		scene.BackdropBlurPrimitive(lHud, 16, 6, 288, 38, [4]float32{10, 10, 10, 10}, 8),
		scene.InlineRectPrimitive(lHud, 16, 6, 288, 38, [4]float32{10, 10, 10, 10}, 0, scene.PackRGBA8(22, 28, 46, 150)),
	})

	openR := func(pref string) gpu.Renderer {
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Fatalf("OpenOffscreen(%s): %v", pref, err)
		}
		return r
	}
	swR := openR("software")
	defer swR.Destroy()
	mtlR := openR("metal")
	defer mtlR.Destroy()
	vkR, hasVKBlur := openOffscreenOptional(t, "vulkan", vp.Dx(), vp.Dy(), 1)
	if hasVKBlur {
		defer vkR.Destroy()
	}

	checkStep := func(label string, plan *scene.FramePlan) {
		renderOne := func(r gpu.Renderer, name string) []byte {
			if _, err := r.Render(plan, gpu.Resources{}); err != nil {
				t.Fatalf("%s Render(%s) failed: %v", label, name, err)
			}
			pix := make([]byte, vp.Dx()*vp.Dy()*4)
			rr := r.(gpu.ReadbackRenderer)
			if _, _, _, ok := rr.Readback(pix); !ok {
				t.Fatalf("%s Readback(%s) failed", label, name)
			}
			return pix
		}
		swPix := renderOne(swR, "software")
		mtlPix := renderOne(mtlR, "metal")
		assertParityMaxDiff(t, label, "metal", "software", mtlPix, swPix, vp, 2)
		if hasVKBlur {
			vkPix := renderOne(vkR, "vulkan")
			assertParityMaxDiff(t, label, "metal", "vulkan", mtlPix, vkPix, vp, 2)
			assertParityMaxDiff(t, label, "vulkan", "software", vkPix, swPix, vp, 2)
		}
	}

	_ = sc.Compile(vp, 1, 0)
	pWarm := sc.Compile(vp, 1, 0)
	if pWarm.Flags&scene.PlanHasTileCache == 0 || pWarm.Flags&scene.PlanHasBlur == 0 {
		t.Fatalf("expected PlanHasTileCache+PlanHasBlur active, flags=%v", pWarm.Flags)
	}
	checkStep("BlurOverlayWarm", pWarm)

	for _, dy := range []float32{-140, -360, -560} {
		sc.Layers().Set(lList, scene.LayerDesc{
			Transform:  [6]float32{1, 0, 0, 1, 0, dy},
			Opacity:    1,
			Flags:      scene.LayerVisible | scene.LayerClipRect,
			ClipBounds: geom.RectF{X: 0, Y: 48, W: 320, H: 232},
		})
		ps := sc.Compile(vp, 1, 0)
		if ps.Flags&scene.PlanHasTileCache == 0 {
			t.Fatalf("expected scroll dy=%v to remain tile-cached, flags=%v", dy, ps.Flags)
		}
		checkStep("BlurOverlayScroll", ps)
	}
}

func TestCurveFillStrokeZoomRotateParity(t *testing.T) {
	vp := image.Rect(0, 0, 256, 256)
	sc := scene.NewScene(nil)
	lBg, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	lCurve, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	ang := float32(0.35)
	cA, sA := float32(math.Cos(float64(ang))), float32(math.Sin(float64(ang)))
	z := float32(2.2)
	lRotLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform:  [6]float32{cA * z, sA * z, -sA * z, cA * z, 150, 90},
		Opacity:    0.9,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		ClipBounds: geom.RectF{X: 110, Y: 70, W: 130, H: 150},
	})

	sc.AllocChunk(lBg, 0, []scene.Primitive{
		scene.InlineRectPrimitive(lBg, 0, 0, 256, 256, [4]float32{}, 0, scene.PackRGBA8(16, 20, 32, 255)),
	})

	// 1. Filled Bezier leaf (NonZero)
	leafID, leafBox, ok := sc.Curves().Intern(101, true, func(b *scene.CurveBuilder) {
		b.MoveTo(0, 0)
		b.CubicTo(30, -25, 60, 15, 70, 50)
		b.CubicTo(25, 65, 5, 35, 0, 0)
		b.Close()
	})
	if !ok {
		t.Fatal("failed to intern leaf curve")
	}

	// 2. Concentric ring (EvenOdd hole punch)
	ringID, ringBox, ok := sc.Curves().Intern(102, true, func(b *scene.CurveBuilder) {
		addCircle := func(cx, cy, r float32) {
			k := r * 0.55228475
			b.MoveTo(cx, cy-r)
			b.CubicTo(cx+k, cy-r, cx+r, cy-k, cx+r, cy)
			b.CubicTo(cx+r, cy+k, cx+k, cy+r, cx, cy+r)
			b.CubicTo(cx-k, cy+r, cx-r, cy+k, cx-r, cy)
			b.CubicTo(cx-r, cy-k, cx-k, cy-r, cx, cy-r)
			b.Close()
		}
		addCircle(0, 0, 32)
		addCircle(0, 0, 16)
	})
	if !ok {
		t.Fatal("failed to intern ring curve")
	}

	// 3. Open cubic stroke
	waveID, waveBox, ok := sc.Curves().Intern(103, false, func(b *scene.CurveBuilder) {
		b.MoveTo(0, 20)
		b.CubicTo(20, -10, 40, 50, 60, 20)
		b.QuadTo(75, 0, 90, 25)
	})
	if !ok {
		t.Fatal("failed to intern wave stroke curve")
	}

	cLeaf := scene.CurvePrimitive(
		lCurve, leafID, scene.CurveFillNonZero,
		[4]float32{20 + leafBox[0], 20 + leafBox[1], leafBox[2] - leafBox[0], leafBox[3] - leafBox[1]},
		[4]float32{1, 0, 0, 1}, 20, 20, 0, 1,
		0, 0, scene.PackRGBA8(72, 196, 255, 255),
	)

	// Stroked wave rotated & zoomed via invMat (1.5x, rotated -0.25 rad)
	wAng := float32(-0.25)
	wScale := float32(1.5)
	wc, ws := float32(math.Cos(float64(wAng))), float32(math.Sin(float64(wAng)))
	wt := scene.Transform2D{wc * wScale, ws * wScale, -ws * wScale, wc * wScale, 20, 155}
	wInv, _ := scene.InvertTransform(scene.Transform2D{wt[0], wt[1], wt[2], wt[3], 0, 0})
	hs := float32(2.2)
	wRect := scene.TransformRect(wt, geom.RectF{
		X: float64(waveBox[0] - hs), Y: float64(waveBox[1] - hs),
		W: float64(waveBox[2] - waveBox[0] + 2*hs), H: float64(waveBox[3] - waveBox[1] + 2*hs),
	})
	cWave := scene.CurvePrimitive(
		lCurve, waveID, scene.CurveStroke,
		[4]float32{float32(wRect.X), float32(wRect.Y), float32(wRect.W), float32(wRect.H)},
		[4]float32{wInv[0], wInv[1], wInv[2], wInv[3]},
		wt[4], wt[5], hs, wScale,
		0, 0, scene.PackRGBA8(255, 160, 64, 255),
	)
	sc.AllocChunk(lCurve, 10, []scene.Primitive{cLeaf, cWave})

	// Concentric EvenOdd ring inside zoomed+rotated+clipped lRotLayer
	cRing := scene.CurvePrimitive(
		lRotLayer, ringID, scene.CurveFillEvenOdd,
		[4]float32{ringBox[0], ringBox[1], ringBox[2] - ringBox[0], ringBox[3] - ringBox[1]},
		[4]float32{1, 0, 0, 1}, 0, 0, 0, 1,
		0, 0, scene.PackRGBA8(110, 240, 170, 255),
	)
	sc.AllocChunk(lRotLayer, 20, []scene.Primitive{cRing})

	pixVp := image.Rect(0, 0, vp.Dx()*2, vp.Dy()*2)
	plan := sc.Compile(pixVp, 2, 0)
	if plan.Flags&scene.PlanHasCurves == 0 {
		t.Fatalf("expected PlanHasCurves set, flags=%v", plan.Flags)
	}

	openR := func(pref string) gpu.Renderer {
		r, err := OpenOffscreen(pref, pixVp.Dx(), pixVp.Dy(), 2)
		if err != nil {
			t.Fatalf("OpenOffscreen(%s): %v", pref, err)
		}
		return r
	}
	render := func(r gpu.Renderer, name string) []byte {
		if _, err := r.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("Render(%s): %v", name, err)
		}
		pix := make([]byte, pixVp.Dx()*pixVp.Dy()*4)
		if _, _, _, ok := r.(gpu.ReadbackRenderer).Readback(pix); !ok {
			t.Fatalf("Readback(%s) failed", name)
		}
		return pix
	}

	swR := openR("software")
	defer swR.Destroy()
	mtlR := openR("metal")
	defer mtlR.Destroy()
	vkR, hasVKCurve1 := openOffscreenOptional(t, "vulkan", pixVp.Dx(), pixVp.Dy(), 2)
	if hasVKCurve1 {
		defer vkR.Destroy()
	}

	swPix := render(swR, "software")
	mtlPix := render(mtlR, "metal")
	var vkPix []byte
	if hasVKCurve1 {
		vkPix = render(vkR, "vulkan")
	}

	// Assert non-blank rendering in leaf/wave/ring regions
	var nonBg int
	for i := 0; i < len(mtlPix); i += 4 {
		if mtlPix[i] > 30 || mtlPix[i+1] > 40 || mtlPix[i+2] > 60 {
			nonBg++
		}
	}
	if nonBg < 1000 {
		t.Fatalf("expected rendered curve coverage, got nonBg=%d", nonBg)
	}

	assertParityMaxDiff(t, "CurveFillStrokeZoomRotate", "metal", "software", mtlPix, swPix, pixVp, 4)
	if hasVKCurve1 {
		assertParityMaxDiff(t, "CurveFillStrokeZoomRotate", "metal", "vulkan", mtlPix, vkPix, pixVp, 4)
		assertParityMaxDiff(t, "CurveFillStrokeZoomRotate", "vulkan", "software", vkPix, swPix, pixVp, 4)
	}
}

func TestCurveFillNonMonotonicApexNoSpuriousBarParity(t *testing.T) {
	vp := image.Rect(0, 0, 220, 100)
	sc := scene.NewScene(nil)
	lBg, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	lCurve, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	sc.AllocChunk(lBg, 0, []scene.Primitive{
		scene.InlineRectPrimitive(lBg, 0, 0, 220, 100, [4]float32{}, 0, scene.PackRGBA8(0, 0, 0, 255)),
	})

	// Horizontal arch crescent (EvenOdd): tests H-band mask==3 when disc2 < 0
	// both in the exterior above the outer arch apex (y=30, P1.y=5) and in the
	// solid interior above the inner arch apex (y=40, P1.y=20).
	hID, hBox, ok := sc.Curves().Intern(201, true, func(b *scene.CurveBuilder) {
		b.MoveTo(10, 55)
		b.QuadTo(50, 5, 90, 55)
		b.LineTo(90, 70)
		b.LineTo(10, 70)
		b.Close()

		b.MoveTo(20, 60)
		b.QuadTo(50, 20, 80, 60)
		b.LineTo(80, 65)
		b.LineTo(20, 65)
		b.Close()
	})
	if !ok {
		t.Fatal("failed to intern horizontal arch curve")
	}

	// Vertical arch crescent (NonZero): tests V-band mask==3 when disc2 < 0.
	vID, vBox, ok := sc.Curves().Intern(202, true, func(b *scene.CurveBuilder) {
		b.MoveTo(55, 10)
		b.QuadTo(5, 50, 55, 90)
		b.LineTo(70, 90)
		b.LineTo(70, 10)
		b.Close()

		b.MoveTo(60, 20)
		b.LineTo(65, 20)
		b.LineTo(65, 80)
		b.LineTo(60, 80)
		b.QuadTo(20, 50, 60, 20)
		b.Close()
	})
	if !ok {
		t.Fatal("failed to intern vertical arch curve")
	}

	cHoriz := scene.CurvePrimitive(
		lCurve, hID, scene.CurveFillEvenOdd,
		[4]float32{hBox[0], hBox[1], hBox[2] - hBox[0], hBox[3] - hBox[1]},
		[4]float32{1, 0, 0, 1}, 0, 0, 0, 1,
		0, 0, scene.PackRGBA8(235, 234, 230, 255),
	)
	cVert := scene.CurvePrimitive(
		lCurve, vID, scene.CurveFillNonZero,
		[4]float32{110 + vBox[0], vBox[1], vBox[2] - vBox[0], vBox[3] - vBox[1]},
		[4]float32{1, 0, 0, 1}, 110, 0, 0, 1,
		0, 0, scene.PackRGBA8(235, 234, 230, 255),
	)
	sc.AllocChunk(lCurve, 10, []scene.Primitive{cHoriz, cVert})

	scale := 2
	pixVp := image.Rect(0, 0, vp.Dx()*scale, vp.Dy()*scale)
	plan := sc.Compile(pixVp, float32(scale), 0)

	renderBackend := func(pref string) ([]byte, bool) {
		r, ok := openOffscreenOptional(t, pref, pixVp.Dx(), pixVp.Dy(), float32(scale))
		if !ok {
			return nil, false
		}
		defer r.Destroy()
		if _, err := r.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("Render(%s): %v", pref, err)
		}
		pix := make([]byte, pixVp.Dx()*pixVp.Dy()*4)
		if _, _, _, ok := r.(gpu.ReadbackRenderer).Readback(pix); !ok {
			t.Fatalf("Readback(%s) failed", pref)
		}
		return pix, true
	}

	swPix, _ := renderBackend("software")
	mtlPix, _ := renderBackend("metal")
	vkPix, hasVKApex := renderBackend("vulkan")

	pixelR := func(pix []byte, dipX, dipY int) byte {
		px := dipX*scale + 1
		py := dipY*scale + 1
		return pix[(py*pixVp.Dx()+px)*4]
	}

	apexChecks := []struct {
		name string
		pix  []byte
	}{
		{"software", swPix},
		{"metal", mtlPix},
	}
	if hasVKApex {
		apexChecks = append(apexChecks, struct {
			name string
			pix  []byte
		}{"vulkan", vkPix})
	}
	for _, b := range apexChecks {
		// Horizontal arch interior crest between outer apex (y=30) and inner apex (y=40),
		// spanning x=40..60 where inner quad has mask==3 and disc2 < 0.
		for x := 40; x <= 60; x += 4 {
			if got := pixelR(b.pix, x, 35); got < 225 {
				t.Errorf("%s horiz interior (%d,35) expected bright fill >=225, got R=%d", b.name, x, got)
			}
		}
		// Horizontal exterior strip between P1.y=5 and outer apex (y=30).
		for x := 35; x <= 65; x += 5 {
			if got := pixelR(b.pix, x, 18); got > 5 {
				t.Errorf("%s horiz exterior (%d,18) expected dark bg <=5, got R=%d", b.name, x, got)
			}
		}
		// Horizontal hole interior.
		if got := pixelR(b.pix, 50, 52); got > 5 {
			t.Errorf("%s horiz hole (50,52) expected dark bg <=5, got R=%d", b.name, got)
		}

		// Vertical arch interior crest between outer apex (x=30) and inner apex (x=40),
		// spanning y=40..60 where inner quad has mask==3 and disc2 < 0.
		for y := 40; y <= 60; y += 4 {
			if got := pixelR(b.pix, 110+35, y); got < 225 {
				t.Errorf("%s vert interior (%d,%d) expected bright fill >=225, got R=%d", b.name, 110+35, y, got)
			}
		}
		// Vertical exterior strip between P1.x=5 and outer apex (x=30).
		for y := 35; y <= 65; y += 5 {
			if got := pixelR(b.pix, 110+18, y); got > 5 {
				t.Errorf("%s vert exterior (%d,%d) expected dark bg <=5, got R=%d", b.name, 110+18, y, got)
			}
		}
		// Vertical hole interior.
		if got := pixelR(b.pix, 110+52, 50); got > 5 {
			t.Errorf("%s vert hole (%d,50) expected dark bg <=5, got R=%d", b.name, 110+52, got)
		}
	}

	assertParityMaxDiff(t, "CurveFillNonMonotonicApexNoSpuriousBar", "metal", "software", mtlPix, swPix, pixVp, 4)
	if hasVKApex {
		assertParityMaxDiff(t, "CurveFillNonMonotonicApexNoSpuriousBar", "metal", "vulkan", mtlPix, vkPix, pixVp, 4)
		assertParityMaxDiff(t, "CurveFillNonMonotonicApexNoSpuriousBar", "vulkan", "software", vkPix, swPix, pixVp, 4)
	}
}

func TestCurveStrokeLongLineToSegmentsNoGapsParity(t *testing.T) {
	vp := image.Rect(0, 0, 600, 300)
	sc := scene.NewScene(nil)
	lBg, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	lCurve, _ := sc.Layers().Alloc(scene.LayerDesc{
		Transform: scene.IdentityTransform(),
		Opacity:   1,
		Flags:     scene.LayerVisible,
	})
	sc.AllocChunk(lBg, 0, []scene.Primitive{
		scene.InlineRectPrimitive(lBg, 0, 0, 600, 300, [4]float32{}, 0, scene.PackRGBA8(16, 16, 18, 255)),
	})

	// Stroke a 128-segment LineTo superellipse at offset coordinates (200..550, 100..230),
	// mirroring InkRing's midpoint quadratics whose float32 |b|^2 rounding error previously
	// bypassed the linear fallback and caused Cardano to emit huge false distances.
	const (
		boxX   = 200.0
		boxY   = 100.0
		boxW   = 350.0
		boxH   = 130.0
		width  = 2.5
		steps  = 128
		nExp   = 6.0
	)
	ringID, ringBox, ok := sc.Curves().Intern(203, false, func(b *scene.CurveBuilder) {
		cx, cy := boxX+boxW*0.5, boxY+boxH*0.5
		rx, ry := boxW*0.5+width*3, boxH*0.5+width*3
		for i := 0; i <= steps; i++ {
			u := float64(i) / steps
			a := -2.4 + u*1.08*2*math.Pi
			c, s := math.Cos(a), math.Sin(a)
			ex := math.Copysign(math.Pow(math.Abs(c), 2.0/nExp), c)
			ey := math.Copysign(math.Pow(math.Abs(s), 2.0/nExp), s)
			x := float32(cx + rx*(1+0.02*u)*ex)
			y := float32(cy + ry*(1+0.02*u)*ey)
			if i == 0 {
				b.MoveTo(x, y)
			} else {
				b.LineTo(x, y)
			}
		}
	})
	if !ok {
		t.Fatal("failed to intern superellipse stroke")
	}

	hs := float32(width * 0.5)
	cRing := scene.CurvePrimitive(
		lCurve, ringID, scene.CurveStroke,
		[4]float32{ringBox[0] - hs, ringBox[1] - hs, ringBox[2] - ringBox[0] + 2*hs, ringBox[3] - ringBox[1] + 2*hs},
		[4]float32{1, 0, 0, 1}, 0, 0, hs, 1,
		0, 0, scene.PackRGBA8(190, 200, 245, 255),
	)
	sc.AllocChunk(lCurve, 10, []scene.Primitive{cRing})

	scale := 1
	pixVp := image.Rect(0, 0, vp.Dx()*scale, vp.Dy()*scale)
	plan := sc.Compile(pixVp, float32(scale), 0)

	renderBackend := func(pref string) ([]byte, bool) {
		r, ok := openOffscreenOptional(t, pref, pixVp.Dx(), pixVp.Dy(), float32(scale))
		if !ok {
			return nil, false
		}
		defer r.Destroy()
		if _, err := r.Render(plan, gpu.Resources{}); err != nil {
			t.Fatalf("Render(%s): %v", pref, err)
		}
		pix := make([]byte, pixVp.Dx()*pixVp.Dy()*4)
		if _, _, _, ok := r.(gpu.ReadbackRenderer).Readback(pix); !ok {
			t.Fatalf("Readback(%s) failed", pref)
		}
		return pix, true
	}

	swPix, _ := renderBackend("software")
	mtlPix, _ := renderBackend("metal")
	vkPix, hasVKStroke := renderBackend("vulkan")

	maxColR := func(pix []byte, x, y0, y1 int) byte {
		var best byte
		for y := y0; y <= y1; y++ {
			if r := pix[(y*pixVp.Dx()+x)*4]; r > best {
				best = r
			}
		}
		return best
	}

	strokeChecks := []struct {
		name string
		pix  []byte
	}{
		{"software", swPix},
		{"metal", mtlPix},
	}
	if hasVKStroke {
		strokeChecks = append(strokeChecks, struct {
			name string
			pix  []byte
		}{"vulkan", vkPix})
	}
	for _, b := range strokeChecks {
		// Every X column across the long top and bottom horizontal stretches must hit the stroke.
		for x := 300; x <= 450; x += 2 {
			if got := maxColR(b.pix, x, 85, 102); got < 160 {
				t.Errorf("%s top edge gap at x=%d: max R=%d, want >=160", b.name, x, got)
			}
			if got := maxColR(b.pix, x, 228, 248); got < 160 {
				t.Errorf("%s bottom edge gap at x=%d: max R=%d, want >=160", b.name, x, got)
			}
		}
	}

	assertParityMaxDiff(t, "CurveStrokeLongLineTo", "metal", "software", mtlPix, swPix, pixVp, 4)
	if hasVKStroke {
		assertParityMaxDiff(t, "CurveStrokeLongLineTo", "metal", "vulkan", mtlPix, vkPix, pixVp, 4)
		assertParityMaxDiff(t, "CurveStrokeLongLineTo", "vulkan", "software", vkPix, swPix, pixVp, 4)
	}
}

func TestBindlessMultiRunAndMultiPassParity(t *testing.T) {
	vp := image.Rect(0, 0, 192, 128)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 16, MaxPageSize: 16, MaxPages: 4})
	allocHalfMask := func(leftFilled bool) atlas.Slot {
		sl, ok := maskAt.Alloc(12, 12, 1)
		if !ok {
			t.Fatal("maskAt.Alloc failed")
		}
		pix := make([]byte, 12*12)
		for y := range 12 {
			for x := range 12 {
				if (leftFilled && x < 6) || (!leftFilled && x >= 6) {
					pix[y*12+x] = 255
				}
			}
		}
		maskAt.Put(sl, pix, 12)
		return sl
	}
	m0 := allocHalfMask(true)  // page 0
	m1 := allocHalfMask(false) // page 1
	m2 := allocHalfMask(true)  // page 2

	colorAt := atlas.NewPaged(atlas.Options{BPP: 4, InitialSize: 16, MaxPageSize: 16, MaxPages: 4})
	allocHalfColor := func(r, g, b uint8, leftFilled bool) atlas.Slot {
		sl, ok := colorAt.Alloc(12, 12, 1)
		if !ok {
			t.Fatal("colorAt.Alloc failed")
		}
		pix := make([]byte, 12*12*4)
		for y := range 12 {
			for x := range 12 {
				if (leftFilled && x < 6) || (!leftFilled && x >= 6) {
					off := (y*12 + x) * 4
					pix[off+0], pix[off+1], pix[off+2], pix[off+3] = r, g, b, 255
				}
			}
		}
		colorAt.Put(sl, pix, 12*4)
		return sl
	}
	c0 := allocHalfColor(240, 80, 80, true)  // page 0
	c1 := allocHalfColor(80, 220, 80, false) // page 1
	c2 := allocHalfColor(80, 140, 240, true) // page 2

	imgs := gpu.NewImageCache(1 << 20)
	// Image 1: 2x2 sharp checkerboard so linear vs nearest sampling differs clearly.
	checker := []byte{
		240, 40, 40, 255, 40, 40, 240, 255,
		40, 240, 40, 255, 240, 240, 40, 255,
	}
	imgs.Put(1, 2, 2, 8, gpu.FormatRGBA8Premul, checker)
	putSolid := func(id uint16, r, g, b uint8) {
		pix := make([]byte, 4*4*4)
		for i := 0; i < len(pix); i += 4 {
			pix[i+0], pix[i+1], pix[i+2], pix[i+3] = r, g, b, 255
		}
		imgs.Put(id, 4, 4, 16, gpu.FormatRGBA8Premul, pix)
	}
	putSolid(2, 40, 220, 120)
	putSolid(3, 60, 120, 240)
	putSolid(4, 240, 180, 40)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	isoLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Transform: scene.IdentityTransform(),
		Opacity:   0.75,
		Flags:     scene.LayerVisible | scene.LayerIsolate,
	})
	whiteInk, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	maskGlyph := func(lid scene.LayerID, x, y float32, s atlas.Slot) scene.Primitive {
		return scene.GlyphPrimitive(lid, scene.AtlasMask, uint16(s.Page), x, y, 12, 12, float32(s.X), float32(s.Y), float32(s.W), float32(s.H), 0, whiteInk)
	}
	colorGlyph := func(lid scene.LayerID, x, y float32, s atlas.Slot) scene.Primitive {
		return scene.GlyphPrimitive(lid, scene.AtlasColor, uint16(s.Page), x, y, 12, 12, float32(s.X), float32(s.Y), float32(s.W), float32(s.H), scene.PrimFlagColored, 0)
	}

	// Pass 0 (offscreen isolated pass): mask glyph run on pages {0, 1}.
	sc.AllocChunk(isoLayer, 0, []scene.Primitive{
		maskGlyph(isoLayer, 8, 8, m0),
		maskGlyph(isoLayer, 24, 8, m1),
	})

	// Pass 1 (root pass):
	// - Mask glyph run 1 on pages {0, 1} -> SDF -> Mask glyph run 2 on pages {1, 2} (omits page 0)
	// - Color glyph run 1 on pages {0, 1} -> SDF -> Color glyph run 2 on pages {1, 2} (omits page 0)
	// - Image run 1 {1 linear, 2 linear} -> SDF -> Image run 2 {3 linear, 4 linear} -> SDF -> Image run 3 {1 nearest, 3 linear}
	imgNearest1 := scene.ImagePrimitive(0, 1, 124, 72, 20, 20, 0, 0, 1, 1, 0, 0)
	imgNearest1.Flags |= scene.PrimFlagFilterNearest
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 192, 128, [4]float32{}, 0, scene.PackRGBA8(10, 14, 24, 255)),
		maskGlyph(0, 56, 8, m0),
		maskGlyph(0, 72, 8, m1),
		scene.InlineRectPrimitive(0, 92, 8, 4, 4, [4]float32{}, 0, scene.PackRGBA8(40, 50, 70, 255)),
		maskGlyph(0, 104, 8, m1),
		maskGlyph(0, 120, 8, m2),

		colorGlyph(0, 8, 36, c0),
		colorGlyph(0, 24, 36, c1),
		scene.InlineRectPrimitive(0, 44, 36, 4, 4, [4]float32{}, 0, scene.PackRGBA8(40, 50, 70, 255)),
		colorGlyph(0, 56, 36, c1),
		colorGlyph(0, 72, 36, c2),

		scene.ImagePrimitive(0, 1, 8, 72, 20, 20, 0, 0, 1, 1, 0, 0),
		scene.ImagePrimitive(0, 2, 34, 72, 20, 20, 0, 0, 1, 1, 0, 0),
		scene.InlineRectPrimitive(0, 60, 72, 4, 4, [4]float32{}, 0, scene.PackRGBA8(40, 50, 70, 255)),
		scene.ImagePrimitive(0, 3, 70, 72, 20, 20, 0, 0, 1, 1, 0, 0),
		scene.ImagePrimitive(0, 4, 96, 72, 20, 20, 0, 0, 1, 1, 0, 0),
		scene.InlineRectPrimitive(0, 118, 72, 4, 4, [4]float32{}, 0, scene.PackRGBA8(40, 50, 70, 255)),
		imgNearest1,
		scene.ImagePrimitive(0, 3, 150, 72, 20, 20, 0, 0, 1, 1, 0, 0),
	})

	plan := sc.Compile(vp, 1, 0)
	res := gpu.Resources{MaskAtlas: maskAt, ColorAtlas: colorAt, Images: imgs}
	swPix := renderParityOffscreen(t, "software", plan, res, vp)

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{"metal", "vulkan"}
	case "linux":
		candidates = []string{"vulkan"}
	case "windows":
		candidates = []string{"d3d11"}
	}
	tested := make(map[string][]byte, len(candidates))
	for _, pref := range candidates {
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Logf("skipping %s backend: %v", pref, err)
			continue
		}
		_, rerr := r.Render(plan, res)
		pix := make([]byte, vp.Dx()*vp.Dy()*4)
		_, _, _, ok := r.(gpu.ReadbackRenderer).Readback(pix)
		r.Destroy()
		if rerr != nil {
			t.Fatalf("Render(%s): %v", pref, rerr)
		}
		if !ok {
			t.Fatalf("Readback(%s) failed", pref)
		}
		assertParityMaxDiff(t, "BindlessMultiRunMultiPass", pref, "software", pix, swPix, vp, 3)
		tested[pref] = pix
	}
	if len(tested) == 0 {
		t.Skip("no hardware GPU backend available")
	}
	if mtl, okM := tested["metal"]; okM {
		if vk, okV := tested["vulkan"]; okV {
			assertParityMaxDiff(t, "BindlessMultiRunMultiPass", "metal", "vulkan", mtl, vk, vp, 3)
		}
	}
}

func TestEarlyZDynamicOpaqueHoverBetweenContiguousGlyphsParity(t *testing.T) {
	vp := image.Rect(0, 0, 160, 120)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 2})
	gSlot, ok := maskAt.Alloc(12, 12, 1)
	if !ok {
		t.Fatal("Alloc mask glyph failed")
	}
	gPix := make([]byte, 12*12)
	for i := range gPix {
		gPix[i] = 255
	}
	maskAt.Put(gSlot, gPix, 12)

	sc := scene.NewScene(nil)
	sc.Layers().Set(0, scene.LayerDesc{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerVisible})
	pTab1, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.85, 0.85, 0.88, 1}})
	pTab2, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{240.0 / 255.0, 220.0 / 255.0, 160.0 / 255.0, 1}})

	glyph := func(x, y float32, param scene.ParamID) scene.Primitive {
		return scene.GlyphPrimitive(0, scene.AtlasMask, uint16(gSlot.Page),
			x, y, 12, 12, float32(gSlot.X), float32(gSlot.Y), 12, 12, scene.PrimFlagSnapText, param)
	}

	// Background (z=0), then two slab-contiguous glyph chunks (z=10 and z=20),
	// then a dynamically inserted sharp opaque hover rect (z=15) beneath chunk z=20.
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(27, 27, 25, 255)),
	})
	sc.AllocChunk(0, 10, []scene.Primitive{
		glyph(10, 20, pTab1), glyph(24, 20, pTab1), glyph(38, 20, pTab1), glyph(52, 20, pTab1),
	})
	sc.AllocChunk(0, 20, []scene.Primitive{
		glyph(10, 60, pTab2), glyph(24, 60, pTab2), glyph(38, 60, pTab2), glyph(52, 60, pTab2),
	})
	// 80x24 = 1920 px >= 4% of 19200 px so Early-Z activates.
	sc.AllocChunk(0, 15, []scene.Primitive{
		scene.InlineRectPrimitive(0, 6, 54, 80, 24, [4]float32{}, 0, scene.PackRGBA8(40, 40, 38, 255)),
	})

	plan := sc.Compile(vp, 1, 0)
	if plan.Flags&scene.PlanHasOpaqueEarlyZ == 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ active, flags=%v", plan.Flags)
	}
	res := gpu.Resources{MaskAtlas: maskAt}
	swPix := renderParityOffscreen(t, "software", plan, res, vp)

	// Center of glyph 0 in z=20 chunk is at (16, 66); must show cream ink, not hover bg (40,40,38).
	assertGlyph0Visible := func(name string, pix []byte) {
		t.Helper()
		off := (66*vp.Dx() + 16) * 4
		r, g, b, a := pix[off], pix[off+1], pix[off+2], pix[off+3]
		if r < 210 || g < 190 || b < 130 || a < 245 {
			t.Fatalf("%s: first glyph at (16,66) culled/corrupted: got RGBA(%d,%d,%d,%d), want ~(240,220,160,255)",
				name, r, g, b, a)
		}
	}
	assertGlyph0Visible("software", swPix)

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{"metal", "vulkan"}
	case "linux":
		candidates = []string{"vulkan"}
	case "windows":
		candidates = []string{"d3d11"}
	}
	tested := make(map[string][]byte, len(candidates))
	for _, pref := range candidates {
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Logf("skipping %s backend: %v", pref, err)
			continue
		}
		_, rerr := r.Render(plan, res)
		pix := make([]byte, vp.Dx()*vp.Dy()*4)
		_, _, _, ok := r.(gpu.ReadbackRenderer).Readback(pix)
		r.Destroy()
		if rerr != nil {
			t.Fatalf("Render(%s): %v", pref, rerr)
		}
		if !ok {
			t.Fatalf("Readback(%s) failed", pref)
		}
		assertGlyph0Visible(pref, pix)
		assertParityMaxDiff(t, "EarlyZDynamicOpaqueHoverBetweenContiguousGlyphs", pref, "software", pix, swPix, vp, 2)
		tested[pref] = pix
	}
	if len(tested) == 0 {
		t.Skip("no hardware GPU backend available")
	}
	if mtl, okM := tested["metal"]; okM {
		if vk, okV := tested["vulkan"]; okV {
			assertParityMaxDiff(t, "EarlyZDynamicOpaqueHoverBetweenContiguousGlyphs", "metal", "vulkan", mtl, vk, vp, 2)
		}
	}
}

func TestOklabLinearFadeToTransparentNoDarkBandParity(t *testing.T) {
	t.Parallel()
	const w, h = 160, 128
	vp := image.Rect(0, 0, w, h)

	sc := scene.NewScene(nil)
	darkBG := [4]float32{23.0 / 255.0, 23.0 / 255.0, 22.0 / 255.0, 1}
	lightBG := [4]float32{245.0 / 255.0, 245.0 / 255.0, 245.0 / 255.0, 1}
	premulA := func(c [4]float32, a float32) [4]float32 {
		return [4]float32{c[0] * a, c[1] * a, c[2] * a, a}
	}

	allocLin := func(x0, y0, x1, y1 float32, flags uint32, c0, c1 [4]float32) scene.BrushID {
		id, _ := sc.Brushes().Alloc(scene.BrushGPU{
			Kind:   scene.BrushLinearGradient,
			Flags:  flags,
			P0:     [2]float32{x0, y0},
			P1:     [2]float32{x1, y1},
			Color0: c0,
			Color1: c1,
			Stops:  [2]float32{0, 1},
		})
		return id
	}

	bDarkOklab := allocLin(0, 0, 0, 64, scene.BrushFlagInterpOKLab, premulA(darkBG, 0.85), [4]float32{})
	bDarkLinear := allocLin(0, 64, 0, 128, scene.BrushFlagInterpLinear, premulA(darkBG, 0.85), [4]float32{})
	bLightOklab := allocLin(80, 0, 80, 64, scene.BrushFlagInterpOKLab, premulA(lightBG, 0.85), [4]float32{})
	bLightLinear := allocLin(80, 64, 80, 128, scene.BrushFlagInterpLinear, premulA(lightBG, 0.85), [4]float32{})

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 80, 128, [4]float32{}, 0, scene.PackRGBA8(23, 23, 22, 255)),
		scene.InlineRectPrimitive(0, 80, 0, 80, 128, [4]float32{}, 0, scene.PackRGBA8(245, 245, 245, 255)),
		scene.GradientRectPrimitive(0, 0, 0, 80, 64, [4]float32{}, 0, bDarkOklab, 0),
		scene.GradientRectPrimitive(0, 0, 64, 80, 64, [4]float32{}, 0, bDarkLinear, 0),
		scene.GradientRectPrimitive(0, 80, 0, 80, 64, [4]float32{}, 0, bLightOklab, 0),
		scene.GradientRectPrimitive(0, 80, 64, 80, 64, [4]float32{}, 0, bLightLinear, 0),
	})

	plan := sc.Compile(vp, 1, 1)
	res := gpu.Resources{}
	swPix := renderParityOffscreen(t, "software", plan, res, vp)

	checkNoDarkBand := func(name string, pix []byte) {
		t.Helper()
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				off := (y*w + x) * 4
				wantR, wantG, wantB := uint8(23), uint8(23), uint8(22)
				if x >= 80 {
					wantR, wantG, wantB = 245, 245, 245
				}
				dr := int(pix[off+0]) - int(wantR)
				dg := int(pix[off+1]) - int(wantG)
				db := int(pix[off+2]) - int(wantB)
				if dr < -1 || dr > 1 || dg < -1 || dg > 1 || db < -1 || db > 1 {
					t.Fatalf("%s gradient fade-to-transparent darkened/shifted at (%d,%d): got RGBA(%d,%d,%d,%d), want ~(%d,%d,%d,255)",
						name, x, y, pix[off+0], pix[off+1], pix[off+2], pix[off+3], wantR, wantG, wantB)
				}
			}
		}
	}
	checkNoDarkBand("software", swPix)

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{"metal", "vulkan"}
	case "linux":
		candidates = []string{"vulkan"}
	case "windows":
		candidates = []string{"d3d11"}
	}
	for _, pref := range candidates {
		r, err := OpenOffscreen(pref, w, h, 1)
		if err != nil {
			continue
		}
		_, rerr := r.Render(plan, res)
		pix := make([]byte, w*h*4)
		_, _, _, ok := r.(gpu.ReadbackRenderer).Readback(pix)
		r.Destroy()
		if rerr != nil {
			t.Fatalf("Render(%s): %v", pref, rerr)
		}
		if !ok {
			t.Fatalf("Readback(%s) failed", pref)
		}
		checkNoDarkBand(pref, pix)
		assertParityMaxDiff(t, "OklabLinearFadeToTransparentNoDarkBand", pref, "software", pix, swPix, vp, 1)
	}
}
