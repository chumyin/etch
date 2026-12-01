package backend

import (
	"image"
	"runtime"
	"testing"

	"github.com/ekesti/etch/internal/atlas"
	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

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
		ClipBounds: platform.RectF{X: 0, Y: 0, W: 54, H: 54},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	rotClip, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:     outerClip,
		Flags:      scene.LayerVisible | scene.LayerClipRect,
		Opacity:    1,
		Transform:  scene.Transform2D{0.8660254, 0.5, -0.5, 0.8660254, 24, 4},
		ClipBounds: platform.RectF{X: -14, Y: 0, W: 36, H: 36},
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

	renderOffscreen := func(pref string) []byte {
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

	swPix := renderOffscreen("software")
	mtlPix := renderOffscreen("metal")
	vkPix := renderOffscreen("vulkan")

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

	compareGPU("metal", "vulkan", mtlPix, vkPix, 2)
	compareSoftware("metal", mtlPix)
	compareSoftware("vulkan", vkPix)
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

	renderOffscreen := func(pref string) []byte {
		t.Helper()
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Fatalf("OpenOffscreen(%q): %v", pref, err)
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
		return out
	}

	swPix := renderOffscreen("software")
	mtlPix := renderOffscreen("metal")
	vkPix := renderOffscreen("vulkan")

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
	check("metal", "vulkan", mtlPix, vkPix)
	check("metal", "software", mtlPix, swPix)
	check("vulkan", "software", vkPix, swPix)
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

	renderOffscreen := func(pref string) []byte {
		t.Helper()
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Fatalf("OpenOffscreen(%q): %v", pref, err)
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
		return out
	}

	swPix := renderOffscreen("software")
	mtlPix := renderOffscreen("metal")
	vkPix := renderOffscreen("vulkan")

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
	check("metal", "vulkan", mtlPix, vkPix)
	check("metal", "software", mtlPix, swPix)
	check("vulkan", "software", vkPix, swPix)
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
		ClipBounds: platform.RectF{X: 148, Y: 8, W: 66, H: 58},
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

	renderOffscreen := func(pref string) []byte {
		t.Helper()
		r, err := OpenOffscreen(pref, vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Fatalf("OpenOffscreen(%q): %v", pref, err)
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
		return out
	}

	swPix := renderOffscreen("software")
	mtlPix := renderOffscreen("metal")
	vkPix := renderOffscreen("vulkan")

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
	check("metal", "vulkan", mtlPix, vkPix)
	check("metal", "software", mtlPix, swPix)
	check("vulkan", "software", vkPix, swPix)
}
