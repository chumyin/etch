package software

import (
	"image"
	"math"
	"testing"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/scene"
)

func rgbaAt(r *Renderer, x, y int) [4]uint8 {
	off := (y*r.width + x) * 4
	pix := r.Pixels()
	return [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
}

func TestSoftwarePassIsolateGroupOpacity(t *testing.T) {
	sc := scene.NewScene(nil)
	vp := image.Rect(0, 0, 128, 128)
	white, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	red, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 0, 0, 1}})
	blue, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 1, 1}})

	// Transparent black background, isolated layer at 0.5 opacity containing two overlapping opaque rects.
	_ = white
	grp, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible | scene.LayerIsolate,
		Opacity:   0.5,
		Transform: scene.IdentityTransform(),
	})
	sc.AllocChunk(grp, 0, []scene.Primitive{
		scene.RectPrimitive(grp, 10, 10, 60, 60, [4]float32{}, 0, red, 0),
		scene.RectPrimitive(grp, 30, 30, 60, 60, [4]float32{}, 0, blue, 0),
	})

	plan := sc.Compile(vp, 1, 0)
	ren := NewRenderer(128, 128, 1)
	if _, err := ren.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}

	// Overlap at (45, 45): blue over red = opaque blue inside group, then composited at 0.5 -> (0, 0, 128, 128).
	got := rgbaAt(ren, 45, 45)
	if absDiffU8(got[2], 128) > 1 || absDiffU8(got[3], 128) > 1 || got[0] > 1 {
		t.Fatalf("overlap pixel = %v, want ~(0, 0, 128, 128) (no double blend)", got)
	}
	// Non-overlap red at (15, 15) -> (128, 0, 0, 128).
	gotR := rgbaAt(ren, 15, 15)
	if absDiffU8(gotR[0], 128) > 1 || absDiffU8(gotR[3], 128) > 1 {
		t.Fatalf("red pixel = %v, want ~(128, 0, 0, 128)", gotR)
	}
}

func TestSoftwareAllBlendModesAndZeroSrcAlphaEdge(t *testing.T) {
	// Verify every W3C/Porter-Duff BlendMode produces finite, valid premultiplied colors and matches reference formulas.
	sr, sg, sb, sa := float32(0.4), float32(0.2), float32(0.1), float32(0.5)
	dr, dg, db, da := float32(0.2), float32(0.4), float32(0.6), float32(0.8)

	for mode := scene.BlendNormal; mode <= scene.BlendPlusLighter; mode++ {
		or, og, ob, oa := evalBlendMode(mode, sr, sg, sb, sa, dr, dg, db, da)
		if oa < -1e-4 || oa > 1+1e-4 || or < -1e-4 || og < -1e-4 || ob < -1e-4 || or > oa+1e-4 || og > oa+1e-4 || ob > oa+1e-4 {
			t.Fatalf("mode %d produced invalid premul (%v,%v,%v,%v)", mode, or, og, ob, oa)
		}
	}

	// Spot check exact analytical expectations end-to-end through PassGraph.
	cases := []struct {
		mode scene.BlendMode
		want [4]uint8
	}{
		{scene.BlendMultiply, [4]uint8{51, 51, 51, 255}},   // bg (0.5, 0.8, 0.5), fg (0.4, 0.25, 0.4) -> (0.2, 0.2, 0.2)
		{scene.BlendScreen, [4]uint8{179, 217, 179, 255}},   // 1 - (1-0.5)*(1-0.4) = 0.7 -> 179
		{scene.BlendDifference, [4]uint8{26, 140, 26, 255}}, // |0.5 - 0.4| = 0.1, |0.8 - 0.25| = 0.55
		{scene.BlendPlus, [4]uint8{230, 255, 230, 255}},     // min(1, 0.5+0.4)
		{scene.BlendSrcOut, [4]uint8{0, 0, 0, 0}},           // backdrop opaque da=1 -> 1-da = 0
	}

	for _, tc := range cases {
		sc := scene.NewScene(nil)
		vp := image.Rect(0, 0, 64, 64)
		bg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.5, 0.8, 0.5, 1}})
		fg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.4, 0.25, 0.4, 1}})
		sc.AllocChunk(0, 0, []scene.Primitive{scene.RectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, bg, 0)})
		top, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, Transform: scene.IdentityTransform()})
		sc.Layers().SetBlend(top, tc.mode)
		sc.AllocChunk(top, 0, []scene.Primitive{scene.RectPrimitive(top, 10, 10, 40, 40, [4]float32{}, 0, fg, 0)})

		plan := sc.Compile(vp, 1, 0)
		ren := NewRenderer(64, 64, 1)
		if _, err := ren.Render(plan, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		got := rgbaAt(ren, 30, 30)
		for ch := range 4 {
			if absDiffU8(got[ch], tc.want[ch]) > 2 {
				t.Fatalf("blend %d pixel=%v, want %v", tc.mode, got, tc.want)
			}
		}
	}

	// Verify SrcIn with zero-alpha region inside BoundsPx clears destination!
	sc := scene.NewScene(nil)
	vp := image.Rect(0, 0, 64, 64)
	bg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0.5, 0.8, 0.5, 1}})
	fg, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 0, 0, 1}})
	sc.AllocChunk(0, 0, []scene.Primitive{scene.RectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, bg, 0)})
	top, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, Transform: scene.IdentityTransform()})
	sc.Layers().SetBlend(top, scene.BlendSrcIn)
	// Two corner boxes leaving (20,20) transparent inside top's bounding box [10..50, 10..50].
	sc.AllocChunk(top, 0, []scene.Primitive{
		scene.RectPrimitive(top, 10, 10, 5, 5, [4]float32{}, 0, fg, 0),
		scene.RectPrimitive(top, 45, 45, 5, 5, [4]float32{}, 0, fg, 0),
	})
	plan := sc.Compile(vp, 1, 0)
	ren := NewRenderer(64, 64, 1)
	if _, err := ren.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}
	if got := rgbaAt(ren, 25, 25); got != ([4]uint8{0, 0, 0, 0}) {
		t.Fatalf("BlendSrcIn inside zero-alpha gap of bounds = %v, want (0,0,0,0)", got)
	}
}

func TestSoftwarePassMaskModesAndEmptyMask(t *testing.T) {
	vp := image.Rect(0, 0, 80, 80)

	// Check MaskAlpha, MaskLuminance, MaskInvertedAlpha, plus empty mask.
	run := func(mode scene.MaskMode, drawMask bool) [4]uint8 {
		sc := scene.NewScene(nil)
		white, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
		// Mid-gray green luminance mask: 0.7152 * 0.5 ~= 0.3576 (or pure 0.5 alpha on sub-rect)
		maskCol, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 1, 0, 1}})

		card, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: 0, Flags: scene.LayerVisible, Opacity: 1, Transform: scene.IdentityTransform()})
		mask, _ := sc.Layers().Alloc(scene.LayerDesc{Parent: card, Flags: scene.LayerVisible, Opacity: 1, Transform: scene.IdentityTransform()})
		sc.Layers().SetMask(card, mask, mode)
		sc.AllocChunk(card, 0, []scene.Primitive{scene.RectPrimitive(card, 10, 10, 60, 60, [4]float32{}, 0, white, 0)})
		if drawMask {
			sc.AllocChunk(mask, 0, []scene.Primitive{scene.RectPrimitive(mask, 20, 20, 30, 30, [4]float32{}, 0, maskCol, 0)})
		}
		plan := sc.Compile(vp, 1, 0)
		ren := NewRenderer(80, 80, 1)
		if _, err := ren.Render(plan, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		return rgbaAt(ren, 35, 35)
	}

	if got := run(scene.MaskAlpha, true); got != ([4]uint8{255, 255, 255, 255}) {
		t.Fatalf("MaskAlpha inside mask = %v, want 255", got)
	}
	if got := run(scene.MaskAlpha, false); got != ([4]uint8{0, 0, 0, 0}) {
		t.Fatalf("empty MaskAlpha = %v, want 0", got)
	}
	// Pure green (0,1,0,1) luminance = 0.7152 -> ~182.
	if got := run(scene.MaskLuminance, true); absDiffU8(got[3], 182) > 2 {
		t.Fatalf("MaskLuminance(green) alpha = %d, want ~182", got[3])
	}
	if got := run(scene.MaskInvertedAlpha, true); got != ([4]uint8{0, 0, 0, 0}) {
		t.Fatalf("MaskInvertedAlpha inside opaque mask = %v, want 0", got)
	}
	if got := run(scene.MaskInvertedAlpha, false); got != ([4]uint8{255, 255, 255, 255}) {
		t.Fatalf("empty MaskInvertedAlpha = %v, want 255", got)
	}
}

func TestSoftwarePassBlurProgressiveBlurAndZeroAlloc(t *testing.T) {
	sc := scene.NewScene(nil)
	vp := image.Rect(0, 0, 160, 160)
	red, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 0, 0, 1}})
	blue, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{0, 0, 1, 1}})
	white, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	// Left sharp column + right sharp column to verify progressive blur keeps top sharp and blurs bottom.
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.RectPrimitive(0, 10, 10, 20, 60, [4]float32{}, 0, white, 0),
		scene.ProgressiveBackdropBlurPrimitive(0, 10, 10, 20, 60, [4]float32{}, 12, 0, 1, 0.25, 0),
	})

	// Blurred element layer in lower half.
	blurParam, _ := sc.Params().Alloc(scene.ParamEntry{Scalars: [4]float32{6}})
	blurred, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    0,
		Flags:     scene.LayerVisible,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
		BlurParam: blurParam,
	})
	sc.AllocChunk(blurred, 0, []scene.Primitive{
		scene.RectPrimitive(blurred, 60, 90, 30, 30, [4]float32{}, 0, red, 0),
	})
	_ = blue

	plan := sc.Compile(vp, 1, 0)
	ren := NewRenderer(160, 160, 1)
	if _, err := ren.Render(plan, gpu.Resources{}); err != nil {
		t.Fatal(err)
	}

	// Halo outside [60..90, 90..120] should have non-zero blurred red alpha at (56, 105).
	haloPx := rgbaAt(ren, 56, 105)
	if haloPx[0] == 0 || haloPx[3] == 0 {
		t.Fatalf("expected non-zero PassBlur halo at (56,105), got %v", haloPx)
	}
	// Top of progressive blur card (y=15, t=0) stays pure opaque white despite transparent neighbors below/right.
	topPx := rgbaAt(ren, 20, 15)
	if topPx[0] < 250 || topPx[3] < 250 {
		t.Fatalf("progressive blur top sharp zone = %v, want pure white", topPx)
	}
	// Bottom edge of progressive blur card (y=68, t~1) blurs with transparent pixels below it!
	botPx := rgbaAt(ren, 20, 68)
	if botPx[3] >= topPx[3]-20 {
		t.Fatalf("progressive blur bottom edge (%v) should be noticeably blurred compared to top (%v)", botPx, topPx)
	}

	// Steady-state animated PassGraph Render must allocate 0 bytes/frame once rtPool & pyramid warm up.
	toggle := false
	allocs := testing.AllocsPerRun(20, func() {
		toggle = !toggle
		if toggle {
			sc.Params().SetScalars(blurParam, [4]float32{5})
		} else {
			sc.Params().SetScalars(blurParam, [4]float32{6})
		}
		p := sc.Compile(vp, 1, 1)
		if _, err := ren.Render(p, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("steady-state software PassGraph Render allocs = %v, want 0", math.Round(allocs))
	}
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
