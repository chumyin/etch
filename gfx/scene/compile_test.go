package scene

import (
	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
	"image"
	"slices"
	"testing"
	"unsafe"
)

func damageCovers(rects []image.Rectangle, target image.Rectangle) bool {
	for _, r := range rects {
		if target.In(r) {
			return true
		}
	}
	return false
}

func damageOverlaps(rects []image.Rectangle, target image.Rectangle) bool {
	for _, r := range rects {
		if r.Overlaps(target) {
			return true
		}
	}
	return false
}

func TestCompileIdleZeroAllocs(t *testing.T) {
	sc := NewScene(nil)
	pTheme, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.4, 0.8, 1}})
	child, _ := sc.Layers().Alloc(LayerDesc{
		Parent:             0,
		Flags:              LayerVisible | LayerSnapOnSettle | LayerPromoted | LayerClipRect,
		Opacity:            1,
		Transform:          TranslateTransform(10, 20),
		ClipBounds:         geom.RectF{X: 0, Y: 0, W: 300, H: 200},
		CompositorKind:     CompositorVibrancy,
		CompositorMaterial: 2,
		CompositorBounds:   geom.RectF{X: 0, Y: 0, W: 300, H: 200},
	})
	sc.AllocChunk(child, 0, []Primitive{
		RectPrimitive(child, 0, 0, 100, 40, [4]float32{4, 4, 4, 4}, 0, pTheme, 0),
		GlyphPrimitive(child, AtlasMask, 1, 10, 10, 8, 12, 0, 0, 8, 12, PrimFlagSnapText, pTheme),
	})

	vp := image.Rect(0, 0, 800, 600)
	plan1 := sc.Compile(vp, 1, 1)
	if !plan1.FullDamage || len(plan1.DamageRects) != 1 || plan1.DamageRects[0] != vp || plan1.DamageUnion != vp {
		t.Fatalf("initial compile full damage canonicalization mismatch: full=%v rects=%+v union=%v", plan1.FullDamage, plan1.DamageRects, plan1.DamageUnion)
	}
	if len(plan1.Batches) != 2 || len(plan1.CompositorLayers) != 1 {
		t.Fatalf("initial compile unexpected: full=%v batches=%d comp=%d", plan1.FullDamage, len(plan1.Batches), len(plan1.CompositorLayers))
	}
	if !plan1.SlabReallocated {
		t.Fatal("initial compile should report SlabReallocated=true")
	}

	plan2 := sc.Compile(vp, 1, 1)
	if len(plan2.SlabDirty) != 0 || len(plan2.ParamDirty) != 0 || plan2.LayersDirty || plan2.SlabReallocated {
		t.Fatalf("idle compile reported dirty state: slab=%d param=%d layers=%v realloc=%v",
			len(plan2.SlabDirty), len(plan2.ParamDirty), plan2.LayersDirty, plan2.SlabReallocated)
	}
	if plan2.FullDamage || len(plan2.DamageRects) != 0 || plan2.Stats.DamageRectCount != 0 {
		t.Fatalf("idle compile produced damage: full=%v rects=%v", plan2.FullDamage, plan2.DamageRects)
	}

	allocs := testing.AllocsPerRun(100, func() {
		p := sc.Compile(vp, 1, 1)
		if len(p.DamageRects) != 0 || p.LayersDirty || len(p.SlabDirty) != 0 || len(p.ParamDirty) != 0 {
			t.Fatal("unexpected dirty work during idle loop")
		}
	})
	if allocs != 0 {
		t.Fatalf("idle Compile allocs = %.1f, want 0", allocs)
	}
}

func TestCompileScrollLayer5000QuadsZeroSlabDirty(t *testing.T) {
	sc := NewScene(nil)
	scrollLayer, ok := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerInMotion | LayerSnapOnSettle | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600},
	})
	if !ok {
		t.Fatal("Alloc scrollLayer failed")
	}

	const numChunks = 50
	const quadsPerChunk = 100
	quads := make([]Primitive, quadsPerChunk)
	for c := range numChunks {
		for q := range quadsPerChunk {
			y := float32((c*quadsPerChunk + q) * 20)
			quads[q] = InlineRectPrimitive(scrollLayer, 10, y, 200, 16, [4]float32{}, 0, PackRGBA8(200, 200, 220, 255))
		}
		sc.AllocChunk(scrollLayer, int32(c), quads)
	}

	vp := image.Rect(0, 0, 800, 600)
	first := sc.Compile(vp, 1, 1)
	if first.Stats.LivePrimitives != numChunks*quadsPerChunk {
		t.Fatalf("LivePrimitives = %d, want %d", first.Stats.LivePrimitives, numChunks*quadsPerChunk)
	}
	// Warm once for steady-state zero-alloc check.
	sc.Layers().SetTransform(scrollLayer, TranslateTransform(0, -10))
	_ = sc.Compile(vp, 1, 1)

	var dy float32 = -10
	allocs := testing.AllocsPerRun(30, func() {
		dy -= 4
		sc.Layers().SetTransform(scrollLayer, TranslateTransform(0, dy))
		p := sc.Compile(vp, 1, 1)
		if len(p.SlabDirty) != 0 || p.Stats.DirtyPrimitives != 0 {
			t.Fatalf("scroll mutated slab: SlabDirty=%+v", p.SlabDirty)
		}
		if p.SlabReallocated {
			t.Fatal("scroll must not reallocate slab")
		}
		if !p.LayersDirty {
			t.Fatal("scroll transform change should set LayersDirty=true")
		}
		if len(p.DamageRects) == 0 && !p.FullDamage {
			t.Fatal("scroll should emit screen damage")
		}
		if p.Layers[scrollLayer].Transform[5] != dy {
			t.Fatalf("resolved ty = %v, want %v", p.Layers[scrollLayer].Transform[5], dy)
		}
	})
	if allocs != 0 {
		t.Fatalf("scroll Compile allocs = %.1f, want 0", allocs)
	}
}

func TestCompileParamThemeUpdateBloomMask(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	accentParam, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.1, 0.5, 0.9, 1}})
	otherParam, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.8, 0.8, 0.8, 1}})
	opacityParam, _ := sc.Params().Alloc(ParamEntry{Scalars: [4]float32{1, 0, 0, 0}})

	fadeLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:       0,
		Flags:        LayerVisible,
		Opacity:      1,
		OpacityParam: opacityParam,
		Transform:    IdentityTransform(),
	})

	sc.AllocChunk(0, 0, []Primitive{
		RectPrimitive(0, 20, 20, 80, 40, [4]float32{}, 0, accentParam, 0),
	})
	sc.AllocChunk(0, 1, []Primitive{
		RectPrimitive(0, 500, 400, 80, 40, [4]float32{}, 0, otherParam, 0),
	})
	sc.AllocChunk(fadeLayer, 2, []Primitive{
		InlineRectPrimitive(fadeLayer, 200, 100, 60, 30, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
	})

	vp := image.Rect(0, 0, 800, 600)
	_ = sc.Compile(vp, 1, 1)

	// Mutate only accentParam; only chunk 1 should produce damage.
	sc.Params().SetColor(accentParam, [4]float32{0.9, 0.2, 0.2, 1})
	plan := sc.Compile(vp, 1, 1)
	if len(plan.SlabDirty) != 0 {
		t.Fatalf("theme param update dirtied slab: %+v", plan.SlabDirty)
	}
	if len(plan.ParamDirty) != 1 || plan.Stats.DirtyParams != 1 {
		t.Fatalf("ParamDirty = %+v, want 1 entry", plan.ParamDirty)
	}
	if plan.FullDamage {
		t.Fatal("theme param update should not mark full damage")
	}
	if !damageCovers(plan.DamageRects, image.Rect(20, 20, 100, 60)) {
		t.Fatalf("expected damage covering accent chunk, got %+v", plan.DamageRects)
	}
	if damageOverlaps(plan.DamageRects, image.Rect(500, 400, 580, 440)) {
		t.Fatalf("unrelated chunk should not be damaged, got %+v", plan.DamageRects)
	}
	if damageOverlaps(plan.DamageRects, image.Rect(200, 100, 260, 130)) {
		t.Fatalf("fadeLayer chunk should not be damaged, got %+v", plan.DamageRects)
	}

	// Mutate opacityParam scalar[0]; fadeLayer's opacity and chunk should update/damage.
	sc.Params().SetScalars(opacityParam, [4]float32{0.4, 0, 0, 0})
	plan = sc.Compile(vp, 1, 1)
	if !plan.LayersDirty {
		t.Fatal("OpacityParam update should mark LayersDirty=true")
	}
	if got := plan.Layers[fadeLayer].Opacity; got < 0.39 || got > 0.41 {
		t.Fatalf("fadeLayer resolved Opacity = %v, want 0.4", got)
	}
	if !damageCovers(plan.DamageRects, image.Rect(200, 100, 260, 130)) {
		t.Fatalf("expected damage covering fadeLayer chunk, got %+v", plan.DamageRects)
	}
}

func TestCompileChunkPartialEditAndRemoval(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	c1 := sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 10, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 255, 255, 255)),
		InlineRectPrimitive(0, 40, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 255, 255, 255)),
		InlineRectPrimitive(0, 70, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 255, 255, 255)),
		InlineRectPrimitive(0, 100, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 255, 255, 255)),
	})
	_ = sc.AllocChunk(0, 1, []Primitive{
		InlineRectPrimitive(0, 400, 300, 50, 50, [4]float32{}, 0, PackRGBA8(0, 255, 0, 255)),
	})

	vp := image.Rect(0, 0, 800, 600)
	_ = sc.Compile(vp, 1, 1)

	// Patch a single primitive inside c1 -> exact 1-primitive slab upload & localized damage.
	sc.PatchPrimitive(c1, 2, InlineRectPrimitive(0, 70, 10, 25, 25, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)))
	plan := sc.Compile(vp, 1, 1)
	if len(plan.SlabDirty) != 1 || plan.SlabDirty[0].Count != 1 || plan.Stats.DirtyPrimitives != 1 {
		t.Fatalf("PatchPrimitive SlabDirty = %+v, want count=1", plan.SlabDirty)
	}
	if !damageCovers(plan.DamageRects, image.Rect(10, 10, 120, 35)) {
		t.Fatalf("expected damage covering c1 bounds, got %+v", plan.DamageRects)
	}
	if damageOverlaps(plan.DamageRects, image.Rect(400, 300, 450, 350)) {
		t.Fatalf("c2 should not be damaged, got %+v", plan.DamageRects)
	}

	// Remove c1 -> previous world bounds must still be damaged so screen cleans up.
	if !sc.FreeChunk(c1) {
		t.Fatal("FreeChunk(c1) failed")
	}
	plan = sc.Compile(vp, 1, 1)
	if plan.Stats.LiveChunks != 1 {
		t.Fatalf("LiveChunks = %d, want 1", plan.Stats.LiveChunks)
	}
	if !damageCovers(plan.DamageRects, image.Rect(10, 10, 120, 35)) {
		t.Fatalf("FreeChunk did not damage c1 old bounds, got %+v", plan.DamageRects)
	}

	// Next idle frame produces zero damage.
	idle := sc.Compile(vp, 1, 1)
	if len(idle.DamageRects) != 0 || idle.FullDamage {
		t.Fatalf("post-removal idle frame damaged: %+v", idle.DamageRects)
	}
}

func TestCompileClipTierClassificationAndCycleSafety(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)

	scissorParent, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 10, Y: 10, W: 200, H: 200},
	})
	scissorChild, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     scissorParent,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  TranslateTransform(5, 5),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100},
	})
	roundedLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRounded,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 300, Y: 20, W: 160, H: 120},
		ClipRadii:  [4]float32{12, 12, 12, 12},
	})
	nestedRounded, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     roundedLayer,
		Flags:      LayerVisible | LayerClipRounded,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 310, Y: 30, W: 80, H: 60},
		ClipRadii:  [4]float32{6, 6, 6, 6},
	})
	insideScissorRounded, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     scissorParent,
		Flags:      LayerVisible | LayerClipRounded,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 20, Y: 20, W: 80, H: 80},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	partialScissorRounded, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     scissorParent,
		Flags:      LayerVisible | LayerClipRounded,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 150, Y: 20, W: 100, H: 80},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	rotatedClip, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  Transform2D{0, 1, -1, 0, 100, 100},
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50},
	})
	a8Layer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:       0,
		Flags:        LayerVisible | LayerClipA8Mask,
		Opacity:      1,
		Transform:    IdentityTransform(),
		ClipBounds:   geom.RectF{X: 50, Y: 300, W: 120, H: 80},
		ClipMaskSlot: 42,
	})

	// Create a cycle between cycA and cycB to verify topological resolution does not hang.
	cycA, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1})
	cycB, _ := sc.Layers().Alloc(LayerDesc{Parent: cycA, Flags: LayerVisible, Opacity: 1})
	sc.Layers().Set(cycA, LayerDesc{Parent: cycB, Flags: LayerVisible, Opacity: 1})

	plan := sc.Compile(image.Rect(0, 0, 800, 600), 1, 1)

	if got := plan.Layers[0].ClipTier(); got != ClipNone {
		t.Fatalf("root ClipTier = %v, want ClipNone", got)
	}
	if got := plan.Layers[scissorParent].ClipTier(); got != ClipScissor {
		t.Fatalf("scissorParent ClipTier = %v, want ClipScissor", got)
	}
	if got := plan.Layers[scissorChild].ClipTier(); got != ClipScissor {
		t.Fatalf("scissorChild ClipTier = %v, want ClipScissor", got)
	}
	if got := plan.Layers[scissorChild].ClipBounds; got != ([4]float32{10, 10, 95, 95}) {
		t.Fatalf("scissorChild intersected ClipBounds = %v, want [10 10 95 95]", got)
	}
	if got := plan.Layers[roundedLayer].ClipTier(); got != ClipRoundedSDF {
		t.Fatalf("roundedLayer ClipTier = %v, want ClipRoundedSDF", got)
	}
	if got := plan.Layers[roundedLayer].ClipRadii; got != ([4]float32{12, 12, 12, 12}) {
		t.Fatalf("roundedLayer ClipRadii = %v, want [12 12 12 12]", got)
	}
	if got := plan.Layers[nestedRounded].ClipTier(); got != ClipStencil {
		t.Fatalf("nestedRounded ClipTier = %v, want ClipStencil", got)
	}
	if got := plan.Layers[insideScissorRounded].ClipTier(); got != ClipRoundedSDF {
		t.Fatalf("insideScissorRounded ClipTier = %v, want ClipRoundedSDF", got)
	}
	if got := plan.Layers[partialScissorRounded].ClipTier(); got != ClipStencil {
		t.Fatalf("partialScissorRounded ClipTier = %v, want ClipStencil", got)
	}
	if got := plan.Layers[rotatedClip].ClipTier(); got != ClipStencil {
		t.Fatalf("rotatedClip ClipTier = %v, want ClipStencil", got)
	}
	if got := plan.Layers[a8Layer].ClipTier(); got != ClipA8Mask || plan.Layers[a8Layer].ClipAux != 42 {
		t.Fatalf("a8Layer = (%v, aux=%d), want (ClipA8Mask, 42)", got, plan.Layers[a8Layer].ClipAux)
	}
	if !plan.Layers[cycA].Visible() || !plan.Layers[cycB].Visible() {
		t.Fatal("cycle-broken layers should remain resolved and visible")
	}
}

func TestCompileSnapOnSettle(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	layer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: TranslateTransform(10.3, 20.7),
	})
	rotLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: Transform2D{0, 1, -1, 0, 10.3, 20.7},
	})

	vp := image.Rect(0, 0, 800, 600)
	// At scale=2.0, 10.3 -> 20.6 -> round 21 -> 10.5; 20.7 -> 41.4 -> round 41 -> 20.5.
	plan := sc.Compile(vp, 2, 1)
	if !plan.Layers[layer].SnapText() {
		t.Fatal("settled axis-aligned layer should have SnapText=true")
	}
	if tx, ty := plan.Layers[layer].Transform[4], plan.Layers[layer].Transform[5]; tx != 10.5 || ty != 20.5 {
		t.Fatalf("snapped translation = (%v, %v), want (10.5, 20.5)", tx, ty)
	}
	if plan.Layers[rotLayer].SnapText() {
		t.Fatal("rotated layer must not set SnapText")
	}

	// While in motion, subpixel translation is preserved and SnapText is off.
	sc.Layers().SetInMotion(layer, true)
	plan = sc.Compile(vp, 2, 1)
	if plan.Layers[layer].SnapText() {
		t.Fatal("in-motion layer must not snap text")
	}
	if tx, ty := plan.Layers[layer].Transform[4], plan.Layers[layer].Transform[5]; tx != 10.3 || ty != 20.7 {
		t.Fatalf("in-motion translation = (%v, %v), want (10.3, 20.7)", tx, ty)
	}

	// Settling again restores snapped translation.
	sc.Layers().SetInMotion(layer, false)
	plan = sc.Compile(vp, 2, 1)
	if !plan.Layers[layer].SnapText() || plan.Layers[layer].Transform[4] != 10.5 || plan.Layers[layer].Transform[5] != 20.5 {
		t.Fatalf("re-settled layer = %+v", plan.Layers[layer])
	}

	// scale <= 0 normalizes to 1 so Transform and OriginPx(0) agree cleanly.
	planZero := sc.Compile(vp, 0, 2)
	gl := planZero.Layers[layer]
	if !gl.SnapText() || gl.Transform[4] != 10 || gl.Transform[5] != 21 {
		t.Fatalf("scale=0 snapped layer = %+v, want Transform[4..5]=(10,21)", gl)
	}
	if ox, oy := gl.OriginPx(0); ox != 10 || oy != 21 {
		t.Fatalf("OriginPx(0) = (%v, %v), want (10, 21)", ox, oy)
	}

	// LayerIgnoreParentSnap cancels odd half-pixel parent scroll at scale=1.5 cleanly.
	scrollP, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: TranslateTransform(0, -95),
	})
	normalChild, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    scrollP,
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: TranslateTransform(0, 95),
	})
	stickyChild, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    scrollP,
		Flags:     LayerVisible | LayerSnapOnSettle | LayerIgnoreParentSnap,
		Opacity:   1,
		Transform: TranslateTransform(0, 95),
	})
	planHalf := sc.Compile(vp, 1.5, 3)
	if !planHalf.Layers[stickyChild].SnapText() || planHalf.Layers[stickyChild].Transform[5] != 0 {
		t.Fatalf("stickyChild Transform[5] = %v (snap=%v), want 0", planHalf.Layers[stickyChild].Transform[5], planHalf.Layers[stickyChild].SnapText())
	}
	if planHalf.Layers[normalChild].Transform[5] == 0 {
		t.Fatalf("expected normalChild to inherit snapped parent transform, got %v", planHalf.Layers[normalChild].Transform[5])
	}
}

func TestCompileCompositorAndBackdropBlur(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	vibLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:             0,
		Flags:              LayerVisible | LayerPromoted | LayerClipRounded,
		ZOrder:             1,
		Opacity:            0.8,
		Transform:          TranslateTransform(10, 20),
		ClipBounds:         geom.RectF{X: 0, Y: 0, W: 200, H: 300},
		ClipRadii:          [4]float32{12, 12, 12, 12},
		CompositorKind:     CompositorVibrancy,
		CompositorFlags:    CompositorFlagInteractive,
		CompositorMaterial: 3,
		CompositorHandle:   0xABCD,
		CompositorBounds:   geom.RectF{X: 0, Y: 0, W: 200, H: 300},
	})
	nativeLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:           0,
		Flags:            LayerVisible | LayerPromoted,
		ZOrder:           5,
		Opacity:          1,
		Transform:        TranslateTransform(220, 20),
		CompositorKind:   CompositorNativeView,
		CompositorHandle: 0x1234,
		CompositorBounds: geom.RectF{X: 0, Y: 0, W: 400, H: 300},
	})
	blurLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		ZOrder:     2,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 100, Y: 100, W: 140, H: 140},
	})
	_ = vibLayer
	_ = nativeLayer

	bgChunk := sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 150, 150, 10, 10, [4]float32{}, 0, PackRGBA8(100, 150, 200, 255)),
	})
	sc.AllocChunk(blurLayer, 0, []Primitive{
		BackdropBlurPrimitive(blurLayer, 100, 100, 140, 140, [4]float32{}, 10),
	})

	vp := image.Rect(0, 0, 800, 600)
	plan := sc.Compile(vp, 1, 1)
	if plan.Flags&PlanHasBlur == 0 {
		t.Fatalf("expected PlanHasBlur flag set, got %v", plan.Flags)
	}
	if plan.Stats.PromotedLayers != 2 || len(plan.CompositorLayers) != 2 {
		t.Fatalf("PromotedLayers = %d, len=%d, want 2", plan.Stats.PromotedLayers, len(plan.CompositorLayers))
	}
	c0, c1 := plan.CompositorLayers[0], plan.CompositorLayers[1]
	if c0.Kind != CompositorVibrancy || c0.Material != 3 || c0.Handle != 0xABCD || c0.ClipRadius != 12 {
		t.Fatalf("unexpected first CompositorLayer: %+v", c0)
	}
	if c0.Rect != (geom.RectF{X: 10, Y: 20, W: 200, H: 300}) || c0.Clip != c0.Rect {
		t.Fatalf("unexpected vibrancy Rect/Clip: %+v", c0)
	}
	if c0.Flags&(CompositorFlagClipped|CompositorFlagRounded|CompositorFlagInteractive) !=
		(CompositorFlagClipped | CompositorFlagRounded | CompositorFlagInteractive) {
		t.Fatalf("unexpected vibrancy flags: %v", c0.Flags)
	}
	if c1.Kind != CompositorNativeView || c1.Handle != 0x1234 || c1.ZOrder <= c0.ZOrder {
		t.Fatalf("unexpected second CompositorLayer: %+v (c0.ZOrder=%d)", c1, c0.ZOrder)
	}

	// Editing a background quad overlapping blur primitive must expand damage by blur radius.
	sc.PatchPrimitive(bgChunk, 0, InlineRectPrimitive(0, 150, 150, 10, 10, [4]float32{}, 0, PackRGBA8(255, 255, 0, 255)))
	plan = sc.Compile(vp, 1, 1)
	wantExpanded := image.Rect(140, 140, 170, 170)
	if !damageCovers(plan.DamageRects, wantExpanded) {
		t.Fatalf("backdrop blur did not expand damage to %v, got %+v", wantExpanded, plan.DamageRects)
	}

	// Neighbor damage outside blur primitive bounds (but within 3*radius=30) also expands into the blur region.
	sc.PatchPrimitive(bgChunk, 0, InlineRectPrimitive(0, 245, 150, 10, 10, [4]float32{}, 0, PackRGBA8(255, 0, 255, 255)))
	plan = sc.Compile(vp, 1, 1)
	wantNeighborStrip := image.Rect(215, 120, 240, 190)
	if !damageCovers(plan.DamageRects, wantNeighborStrip) {
		t.Fatalf("nearby backdrop edit did not expand damage into blur region %v, got %+v", wantNeighborStrip, plan.DamageRects)
	}
}

func TestCompileBatchPartitioningAndPaintOrder(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	layerA, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, ZOrder: 10, Opacity: 1})
	layerB, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, ZOrder: 1, Opacity: 1})

	// Mixed primitive stream in one chunk: 2 rects, 2 mask glyphs (page 1), 1 mask glyph (page 2), 1 color glyph (page 2).
	sc.AllocChunk(layerA, 0, []Primitive{
		InlineRectPrimitive(layerA, 0, 0, 10, 10, [4]float32{}, 0, PackRGBA8(1, 2, 3, 255)),
		InlineRectPrimitive(layerA, 12, 0, 10, 10, [4]float32{}, 0, PackRGBA8(4, 5, 6, 255)),
		GlyphPrimitive(layerA, AtlasMask, 1, 0, 20, 8, 8, 0, 0, 8, 8, 0, 0),
		GlyphPrimitive(layerA, AtlasMask, 1, 10, 20, 8, 8, 0, 0, 8, 8, 0, 0),
		GlyphPrimitive(layerA, AtlasMask, 2, 20, 20, 8, 8, 0, 0, 8, 8, 0, 0),
		GlyphPrimitive(layerA, AtlasColor, 2, 30, 20, 12, 12, 0, 0, 12, 12, PrimFlagColored, 0),
	})
	sc.AllocChunk(layerB, 0, []Primitive{
		ImagePrimitive(layerB, 7, 50, 50, 32, 32, 0, 0, 1, 1, 0, 0),
	})

	plan := sc.Compile(image.Rect(0, 0, 800, 600), 1, 1)
	if plan.Flags&PlanHasImages == 0 {
		t.Fatalf("expected PlanHasImages flag set, got %v", plan.Flags)
	}
	if len(plan.Batches) != 5 {
		t.Fatalf("BatchCount = %d, want 5: %+v", len(plan.Batches), plan.Batches)
	}
	// layerB (ZOrder 1) paints before layerA (ZOrder 10).
	if plan.Batches[0].LayerID != layerB || plan.Batches[0].Shader != ShaderImage || plan.Batches[0].AtlasPage != atlas.PageID(7) {
		t.Fatalf("batch[0] = %+v, want layerB image page 7", plan.Batches[0])
	}
	if plan.Batches[1].LayerID != layerA || plan.Batches[1].Shader != ShaderSDF || plan.Batches[1].Range.Count != 2 {
		t.Fatalf("batch[1] = %+v, want 2 SDF prims", plan.Batches[1])
	}
	if plan.Batches[2].Shader != ShaderGlyphMask || plan.Batches[2].AtlasPage != 1 || plan.Batches[2].Range.Count != 2 {
		t.Fatalf("batch[2] = %+v, want 2 mask glyphs page 1", plan.Batches[2])
	}
	if plan.Batches[3].Shader != ShaderGlyphMask || plan.Batches[3].AtlasPage != 2 || plan.Batches[3].Range.Count != 1 {
		t.Fatalf("batch[3] = %+v, want 1 mask glyph page 2", plan.Batches[3])
	}
	if plan.Batches[4].Shader != ShaderGlyphColor || plan.Batches[4].AtlasKind != AtlasColor || plan.Batches[4].Range.Count != 1 {
		t.Fatalf("batch[4] = %+v, want 1 color glyph", plan.Batches[4])
	}
}

func TestCompileClippedOffscreenCullingAndScaleReset(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	clipLayer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 200, H: 100},
	})
	vis := sc.AllocChunk(clipLayer, 1, []Primitive{
		InlineRectPrimitive(clipLayer, 10, 10, 40, 40, [4]float32{}, 0, PackRGBA8(1, 2, 3, 255)),
	})
	offscreen := sc.AllocChunk(clipLayer, 2, []Primitive{
		InlineRectPrimitive(clipLayer, 10, 500, 40, 40, [4]float32{}, 0, PackRGBA8(4, 5, 6, 255)),
	})

	vp := image.Rect(0, 0, 800, 600)
	plan := sc.Compile(vp, 1, 1)
	visRange, _ := sc.Slab().ChunkRange(vis)
	if plan.Stats.VisibleChunks != 1 || len(plan.Batches) != 1 || plan.Batches[0].Range != visRange {
		t.Fatalf("expected only clipped visible chunk emitted, got VisibleChunks=%d batches=%+v", plan.Stats.VisibleChunks, plan.Batches)
	}

	// Scroll offscreen chunk into the visible clip viewport; it must appear and damage inside clipBounds.
	offRange, _ := sc.Slab().ChunkRange(offscreen)
	sc.Layers().SetTransform(clipLayer, TranslateTransform(0, -450))
	sc.Layers().SetClip(clipLayer, LayerClipRect, geom.RectF{X: 0, Y: 450, W: 200, H: 100}, [4]float32{}, 0)
	plan = sc.Compile(vp, 1, 1)
	if plan.Stats.VisibleChunks != 1 || len(plan.Batches) != 1 || plan.Batches[0].Range != offRange {
		t.Fatalf("expected offscreen chunk scrolled into view, got VisibleChunks=%d batches=%+v", plan.Stats.VisibleChunks, plan.Batches)
	}

	// Idle frame at bufferAge=2 preserves previous frame damage via idle fast-path, then bufferAge=1 clears.
	planIdle2 := sc.Compile(vp, 1, 2)
	if len(planIdle2.DamageRects) == 0 || planIdle2.FullDamage {
		t.Fatalf("bufferAge=2 idle fast-path should retain prior frame damage, got full=%v rects=%+v", planIdle2.FullDamage, planIdle2.DamageRects)
	}
	planIdle1 := sc.Compile(vp, 1, 1)
	if len(planIdle1.DamageRects) != 0 || planIdle1.FullDamage {
		t.Fatalf("bufferAge=1 idle fast-path should report 0 damage, got full=%v rects=%+v", planIdle1.FullDamage, planIdle1.DamageRects)
	}

	// DPI scale transition must invalidate buffer-age history and report FullDamage=true even for bufferAge=2.
	planDPI := sc.Compile(vp, 2, 2)
	if !planDPI.FullDamage {
		t.Fatal("scale change 1 -> 2 must reset buffer-age history and report FullDamage=true")
	}

	// Disjoint ancestor clips collapsing to empty must keep rounded child clipped to empty (never escape).
	disjointA, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 50, H: 50},
	})
	disjointB, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     disjointA,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 200, Y: 200, W: 50, H: 50},
	})
	childInEmpty, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     disjointB,
		Flags:      LayerVisible | LayerClipRounded,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 10, Y: 10, W: 30, H: 30},
		ClipRadii:  [4]float32{6, 6, 6, 6},
	})
	sc.AllocChunk(childInEmpty, 1, []Primitive{
		InlineRectPrimitive(childInEmpty, 10, 10, 30, 30, [4]float32{6, 6, 6, 6}, 0, PackRGBA8(9, 8, 7, 255)),
	})
	planEmptyClip := sc.Compile(vp, 1, 1)
	if planEmptyClip.Layers[childInEmpty].ClipBounds != ([4]float32{}) {
		t.Fatalf("child under empty ancestor clip escaped with bounds %v", planEmptyClip.Layers[childInEmpty].ClipBounds)
	}
	for _, b := range planEmptyClip.Batches {
		if b.LayerID == childInEmpty {
			t.Fatalf("empty-clipped child chunk unexpectedly emitted batch %+v", b)
		}
	}
}

func TestSceneCachedBatchInvalidation(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	vp := image.Rect(0, 0, 800, 600)
	pColor, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.4, 0.8, 1}})
	lSub, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	c1 := sc.AllocChunk(lSub, 1, []Primitive{
		RectPrimitive(lSub, 10, 10, 40, 40, [4]float32{}, 0, pColor, 0),
	})
	c2 := sc.AllocChunk(lSub, 2, []Primitive{
		InlineRectPrimitive(lSub, 80, 10, 40, 40, [4]float32{}, 0, PackRGBA8(1, 2, 3, 255)),
	})
	r1, _ := sc.Slab().ChunkRange(c1)
	r2, _ := sc.Slab().ChunkRange(c2)

	p := sc.Compile(vp, 1, 0)
	if len(p.Batches) != 2 {
		t.Fatalf("expected 2 initial batches, got %d", len(p.Batches))
	}

	// 1. Transform scroll only: cached batches preserve order, layersDirty=true.
	sc.Layers().SetTransform(lSub, Transform2D{1, 0, 0, 1, 0, -25})
	p = sc.Compile(vp, 1, 1)
	if !p.LayersDirty || len(p.Batches) != 2 || p.Batches[0].Range != r1 || p.Batches[1].Range != r2 {
		t.Fatalf("transform-only cached batches corrupted: %+v", p.Batches)
	}

	// 2. PatchPrimitive color-only keeps cached batch, produces damage.
	sc.PatchPrimitive(c2, 0, InlineRectPrimitive(lSub, 80, 10, 40, 40, [4]float32{}, 0, PackRGBA8(9, 8, 7, 255)))
	p = sc.Compile(vp, 1, 1)
	if len(p.Batches) != 2 || len(p.DamageRects) == 0 {
		t.Fatalf("color patch corrupted batches/damage: batches=%d damage=%v", len(p.Batches), p.DamageRects)
	}

	// 3. PatchPrimitive changing Rect -> Shadow still uses unified ShaderSDF.
	sc.PatchPrimitive(c2, 0, ShadowPrimitive(lSub, 80, 10, 40, 40, [4]float32{}, 4, 0, pColor))
	p = sc.Compile(vp, 1, 1)
	if p.Batches[1].Shader != ShaderSDF {
		t.Fatalf("expected batch[1] ShaderSDF after shadow patch, got %v", p.Batches[1].Shader)
	}

	// 4. Visibility toggle hides then restores batches accurately.
	sc.Layers().SetVisible(lSub, false)
	p = sc.Compile(vp, 1, 1)
	if len(p.Batches) != 0 {
		t.Fatalf("expected 0 batches when hidden, got %d", len(p.Batches))
	}
	sc.Layers().SetVisible(lSub, true)
	p = sc.Compile(vp, 1, 1)
	if len(p.Batches) != 2 {
		t.Fatalf("expected 2 batches when restored, got %d", len(p.Batches))
	}

	// 5. ZOrder flip re-sorts batches cleanly.
	sc.SetChunkLayer(c1, lSub, 10)
	p = sc.Compile(vp, 1, 1)
	if len(p.Batches) != 2 || p.Batches[0].Range != r2 || p.Batches[1].Range != r1 {
		t.Fatalf("z-order reorder failed: %+v", p.Batches)
	}
}

func TestCompileCrossLayerCoalescingAndFlags(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	l1, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, ZOrder: 1, Opacity: 1})
	l2, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, ZOrder: 2, Opacity: 1})
	pColor, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.5, 0.5, 0.5, 1}})

	// 4 primitives fills exact chunkAllocCap(4)=4 so next chunk is contiguous in slab.
	var fourRects [4]Primitive
	for i := range fourRects {
		fourRects[i] = InlineRectPrimitive(l1, float32(i*20), 10, 15, 15, [4]float32{}, 0, PackRGBA8(1, 2, 3, 255))
	}
	sc.AllocChunk(l1, 0, fourRects[:])
	sc.AllocChunk(l2, 0, []Primitive{
		ShadowPrimitive(l2, 10, 30, 40, 20, [4]float32{4, 4, 4, 4}, 4, 0, pColor),
		GlyphPrimitive(l2, AtlasColor, 1, 10, 60, 12, 12, 0, 0, 12, 12, PrimFlagSubpixel, pColor),
	})

	vp := image.Rect(0, 0, 400, 300)
	plan := sc.Compile(vp, 1, 1)
	if plan.Flags&PlanHasSubpixel == 0 {
		t.Fatalf("expected PlanHasSubpixel flag, got %v", plan.Flags)
	}
	// Four l1 rects [0..4) and one l2 shadow [4..5) are both ClipNone + ShaderSDF + contiguous -> 1 batch of count 5!
	if len(plan.Batches) != 2 || plan.Batches[0].Shader != ShaderSDF || plan.Batches[0].Range != (SlabRange{Start: 0, Count: 5}) {
		t.Fatalf("expected cross-layer ShaderSDF coalescing [0..5), got %+v", plan.Batches)
	}

	// Changing l2 to ClipScissor must split l1 (ClipNone) from l2 (ClipScissor).
	sc.Layers().SetClip(l2, LayerClipRect, geom.RectF{X: 0, Y: 0, W: 200, H: 200}, [4]float32{}, 0)
	plan = sc.Compile(vp, 1, 1)
	if len(plan.Batches) != 3 {
		t.Fatalf("expected ClipScissor split into 3 batches, got %+v", plan.Batches)
	}

	sc.ResetSwapchainHistory()
	plan = sc.Compile(vp, 1, 2)
	if !plan.FullDamage || len(plan.DamageRects) != 1 || plan.DamageRects[0] != vp {
		t.Fatalf("ResetSwapchainHistory failed: full=%v rects=%+v", plan.FullDamage, plan.DamageRects)
	}
}

func TestSceneClipChainsBrushesExactParamsSubtreeAndCompact(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	vp := image.Rect(0, 0, 400, 300)

	// 1. Nested rounded clip + rotated child clip -> ClipNodeGPU chain with LayerGPUFlagHasClipChain.
	outer, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRounded | LayerIsolate,
		Opacity:    1,
		Transform:  TranslateTransform(10, 10),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 200, H: 150},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	inner, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     outer,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  Transform2D{0.8660254, 0.5, -0.5, 0.8660254, 50, 20},
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 80, H: 40},
	})
	bid, _ := sc.Brushes().Alloc(BrushGPU{
		Kind:   BrushLinearGradient,
		P1:     [2]float32{60, 0},
		Color0: [4]float32{1, 0, 0, 1},
		Color1: [4]float32{0, 1, 0, 1},
		Stops:  [2]float32{0, 1},
	})
	cGrad := sc.AllocChunk(inner, 0, []Primitive{
		GradientRectPrimitive(inner, 0, 0, 60, 30, [4]float32{4, 4, 4, 4}, 0, bid, 0),
	})

	// 2. Promoted layer whose chunk bounds change must update CompositorLayers without LayerDesc changes.
	promo, _ := sc.Layers().Alloc(LayerDesc{
		Parent:         0,
		Flags:          LayerVisible | LayerPromoted,
		Opacity:        1,
		Transform:      IdentityTransform(),
		CompositorKind: CompositorVibrancy,
	})
	cPromo := sc.AllocChunk(promo, 0, []Primitive{
		InlineRectPrimitive(promo, 200, 10, 40, 20, [4]float32{}, 0, PackRGBA8(10, 20, 30, 255)),
	})

	// 3. Exact ParamTable bitset non-collision for ParamID 1 vs 129 (same bit mod 128).
	var pids []ParamID
	for len(pids) < 130 {
		pid, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})
		pids = append(pids, pid)
	}
	pid1, pid129 := pids[0], pids[128]
	lExact, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1})
	sc.AllocChunk(lExact, 0, []Primitive{
		RectPrimitive(lExact, 10, 200, 30, 30, [4]float32{}, 0, pid1, 0),
	})

	plan := sc.Compile(vp, 1, 1)
	if plan.Flags&PlanHasGradients == 0 || plan.Flags&PlanHasClipChains == 0 {
		t.Fatalf("missing gradient/clipchain flags: %v", plan.Flags)
	}
	if !plan.ClipsDirty || len(plan.Clips) < 2 {
		t.Fatalf("expected >= 2 ClipNodeGPU entries, got %d dirty=%v", len(plan.Clips), plan.ClipsDirty)
	}
	if !plan.Layers[outer].Isolated() || !plan.Layers[inner].HasClipChain() {
		t.Fatalf("unexpected resolved layer flags: outer=%+v inner=%+v", plan.Layers[outer], plan.Layers[inner])
	}
	if len(plan.LayerDirty) == 0 || len(plan.BrushDirty) == 0 {
		t.Fatalf("expected non-empty LayerDirty/BrushDirty: layers=%+v brush=%+v", plan.LayerDirty, plan.BrushDirty)
	}
	if len(plan.CompositorLayers) != 1 || plan.CompositorLayers[0].Rect != (geom.RectF{X: 200, Y: 10, W: 40, H: 20}) {
		t.Fatalf("unexpected initial CompositorLayers: %+v", plan.CompositorLayers)
	}

	// Mutating pid129 (unused by lExact) must produce zero screen damage!
	sc.Params().SetColor(pid129, [4]float32{0.5, 0.5, 0.5, 1})
	plan = sc.Compile(vp, 1, 1)
	if len(plan.DamageRects) != 0 || plan.FullDamage {
		t.Fatalf("ParamID 129 falsely damaged ParamID 1 chunk: rects=%+v full=%v", plan.DamageRects, plan.FullDamage)
	}

	// Mutating promoted chunk bounds alone must update CompositorLayers[0].Rect.
	sc.UpdateChunk(cPromo, []Primitive{
		InlineRectPrimitive(promo, 200, 10, 80, 50, [4]float32{}, 0, PackRGBA8(10, 20, 30, 255)),
	})
	plan = sc.Compile(vp, 1, 1)
	if len(plan.CompositorLayers) != 1 || plan.CompositorLayers[0].Rect != (geom.RectF{X: 200, Y: 10, W: 80, H: 50}) {
		t.Fatalf("promoted chunk bounds change did not refresh CompositorLayers: %+v", plan.CompositorLayers)
	}

	// Single-layer ClipA8Mask and clip-chain containing a ClipA8Mask parent must both set PlanHasClipMask.
	scMask := NewScene(nil)
	scMask.Layers().Set(0, LayerDesc{Flags: LayerVisible, Opacity: 1, Transform: IdentityTransform()})
	a8Single, _ := scMask.Layers().Alloc(LayerDesc{
		Parent: 0, Flags: LayerVisible | LayerClipA8Mask, Opacity: 1,
		Transform: IdentityTransform(), ClipBounds: geom.RectF{X: 0, Y: 0, W: 64, H: 64}, ClipMaskSlot: 2,
	})
	scMask.AllocChunk(a8Single, 0, []Primitive{InlineRectPrimitive(a8Single, 4, 4, 20, 20, [4]float32{}, 0, 0xFFFFFFFF)})
	if pm := scMask.Compile(vp, 1, 0); pm.Flags&PlanHasClipMask == 0 {
		t.Fatalf("single-layer ClipA8Mask did not set PlanHasClipMask: flags=%v", pm.Flags)
	}
	rotChild, _ := scMask.Layers().Alloc(LayerDesc{
		Parent: a8Single, Flags: LayerVisible | LayerClipRounded, Opacity: 1,
		Transform: Transform2D{0, 1, -1, 0, 40, 0}, ClipBounds: geom.RectF{X: 0, Y: 0, W: 32, H: 32},
	})
	scMask.AllocChunk(rotChild, 1, []Primitive{InlineRectPrimitive(rotChild, 2, 2, 16, 16, [4]float32{}, 0, 0xFFFFFFFF)})
	scMask.FreeChunk(scMask.Slab().ChunksForLayer(a8Single, nil)[0])
	if pc := scMask.Compile(vp, 1, 0); pc.Flags&PlanHasClipMask == 0 || pc.Flags&PlanHasClipChains == 0 {
		t.Fatalf("clip-chain with ClipA8Mask parent missing flags: %v", pc.Flags)
	}

	// FreeLayerSubtree removes outer + inner + cGrad cleanly.
	if freed := sc.FreeLayerSubtree(outer); freed != 2 {
		t.Fatalf("FreeLayerSubtree(outer) freed %d layers, want 2", freed)
	}
	if sc.Slab().ChunkPrimitives(cGrad) != nil {
		t.Fatal("cGrad survived FreeLayerSubtree")
	}

	// Slab.Compact reclaims hole left by cGrad and preserves live chunks.
	if !sc.Slab().Compact() {
		t.Fatal("expected Slab.Compact() to report compaction after FreeLayerSubtree")
	}
	plan = sc.Compile(vp, 1, 1)
	if !plan.SlabReallocated && len(plan.SlabDirty) == 0 {
		t.Fatal("expected SlabDirty/reallocation info after Compact")
	}
}

func TestFramePlanLayerPaintRankAndABISize(t *testing.T) {
	t.Parallel()
	if got := unsafe.Sizeof(LayerGPU{}); got != 64 {
		t.Fatalf("LayerGPU size = %d bytes, want strict 64 B GPU ABI", got)
	}
	sc := NewScene(nil)
	layerA, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, ZOrder: 0, Transform: IdentityTransform()})
	layerA2, _ := sc.Layers().Alloc(LayerDesc{Parent: layerA, Flags: LayerVisible, Opacity: 1, ZOrder: 5, Transform: IdentityTransform()})
	layerB, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, ZOrder: 10, Transform: IdentityTransform()})

	vp := image.Rect(0, 0, 200, 200)
	plan := sc.Compile(vp, 1, 0)
	if len(plan.LayerPaintRank) <= int(layerB) {
		t.Fatalf("LayerPaintRank len %d too small", len(plan.LayerPaintRank))
	}
	// Paint order: root(0) < layerA < layerA2 < layerB.
	if !(plan.LayerPaintRank[0] < plan.LayerPaintRank[layerA] &&
		plan.LayerPaintRank[layerA] < plan.LayerPaintRank[layerA2] &&
		plan.LayerPaintRank[layerA2] < plan.LayerPaintRank[layerB]) {
		t.Fatalf("unexpected LayerPaintRank order: %+v", plan.LayerPaintRank)
	}

	// Raise layerA above layerB -> rank flips automatically.
	descA, _ := sc.Layers().Get(layerA)
	descA.ZOrder = 20
	sc.Layers().Set(layerA, descA)
	plan2 := sc.Compile(vp, 1, 0)
	if !(plan2.LayerPaintRank[layerB] < plan2.LayerPaintRank[layerA] &&
		plan2.LayerPaintRank[layerA] < plan2.LayerPaintRank[layerA2]) {
		t.Fatalf("expected updated LayerPaintRank after SetZOrder, got %+v", plan2.LayerPaintRank)
	}
}

func TestCompileAncestorZAndClipChainDamageAndCollapsedScissor(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 200, 200)

	// 1. Raising container ZOrder must emit damage for child chunk even under BufferAge=1.
	sc := NewScene(nil)
	parentA, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, ZOrder: 0, Transform: IdentityTransform()})
	childA, _ := sc.Layers().Alloc(LayerDesc{Parent: parentA, Flags: LayerVisible, Opacity: 1, ZOrder: 0, Transform: IdentityTransform()})
	parentB, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, ZOrder: 1, Transform: IdentityTransform()})
	sc.AllocChunk(childA, 0, []Primitive{InlineRectPrimitive(childA, 10, 10, 40, 40, [4]float32{}, 0, 0xFFFFFFFF)})
	sc.AllocChunk(parentB, 0, []Primitive{InlineRectPrimitive(parentB, 20, 20, 40, 40, [4]float32{}, 0, 0xFF00FF00)})

	p0 := sc.Compile(vp, 1, 1)
	seq0 := p0.LayersResolveSeq
	descA, _ := sc.Layers().Get(parentA)
	descA.ZOrder = 5
	sc.Layers().Set(parentA, descA)
	p1 := sc.Compile(vp, 1, 1)
	if len(p1.DamageRects) == 0 {
		t.Fatal("expected damage rects when container layer ZOrder changes")
	}
	if p1.LayersResolveSeq <= seq0 {
		t.Fatalf("expected LayersResolveSeq to advance on ZOrder change: %d -> %d", seq0, p1.LayersResolveSeq)
	}

	// 2. Mutating ancestor ClipRounded radii must emit damage for inner ClipRect child chunk.
	scClip := NewScene(nil)
	outer, _ := scClip.Layers().Alloc(LayerDesc{
		Parent: 0, Flags: LayerVisible | LayerClipRounded, Opacity: 1, Transform: IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 100, H: 100}, ClipRadii: [4]float32{8, 8, 8, 8},
	})
	inner, _ := scClip.Layers().Alloc(LayerDesc{
		Parent: outer, Flags: LayerVisible | LayerClipRect, Opacity: 1, Transform: IdentityTransform(),
		ClipBounds: geom.RectF{X: 10, Y: 10, W: 60, H: 60},
	})
	scClip.AllocChunk(inner, 0, []Primitive{InlineRectPrimitive(inner, 10, 10, 60, 60, [4]float32{}, 0, 0xFFFFFFFF)})
	scClip.Compile(vp, 1, 1)
	scClip.Compile(vp, 1, 1) // steady clean frame

	outerDesc, _ := scClip.Layers().Get(outer)
	outerDesc.ClipRadii = [4]float32{24, 24, 24, 24}
	scClip.Layers().Set(outer, outerDesc)
	pRadii := scClip.Compile(vp, 1, 1)
	if len(pRadii.DamageRects) == 0 {
		t.Fatal("expected damage rects for inner clipped chunk when ancestor ClipRadii mutates")
	}

	// 3. 12 nested axis-aligned LayerClipRect layers collapse to depth-1 ClipScissor (!HasClipChain).
	scNest := NewScene(nil)
	cur := LayerID(0)
	for i := range 12 {
		cur, _ = scNest.Layers().Alloc(LayerDesc{
			Parent: cur, Flags: LayerVisible | LayerClipRect, Opacity: 1, Transform: IdentityTransform(),
			ClipBounds: geom.RectF{X: float64(i), Y: float64(i), W: float64(150 - i*2), H: float64(150 - i*2)},
		})
	}
	scNest.AllocChunk(cur, 0, []Primitive{InlineRectPrimitive(cur, 0, 0, 200, 200, [4]float32{}, 0, 0xFFFFFFFF)})
	pNest := scNest.Compile(vp, 1, 0)
	if pNest.Layers[cur].HasClipChain() {
		t.Fatal("nested axis-aligned LayerClipRect should collapse without HasClipChain")
	}
	if pNest.Layers[cur].ClipBounds != ([4]float32{11, 11, 128, 128}) {
		t.Fatalf("collapsed ClipBounds = %v, want [11 11 128 128]", pNest.Layers[cur].ClipBounds)
	}
	for i, c := range pNest.Clips {
		if c.ParentIndex != ClipNodeNone {
			t.Fatalf("collapsed scissor clip[%d] has ParentIndex=%d, want ClipNodeNone", i, c.ParentIndex)
		}
	}

	// 4. OpacityParam mutation bumps LayersResolveSeq.
	opParam, _ := scNest.Params().Alloc(ParamEntry{Scalars: [4]float32{0.5}})
	lDesc, _ := scNest.Layers().Get(cur)
	lDesc.OpacityParam = opParam
	scNest.Layers().Set(cur, lDesc)
	pOp0 := scNest.Compile(vp, 1, 1)
	seqOp0 := pOp0.LayersResolveSeq
	scNest.Params().SetScalars(opParam, [4]float32{0})
	pOp1 := scNest.Compile(vp, 1, 1)
	if pOp1.LayersResolveSeq <= seqOp0 {
		t.Fatalf("OpacityParam mutation did not bump LayersResolveSeq: %d -> %d", seqOp0, pOp1.LayersResolveSeq)
	}
}

func TestCompileDamageRectsDisjoint(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	vp := image.Rect(0, 0, 800, 600)
	// Add two chunks whose updated bounds overlap across diagonal corners so
	// addCoalescedRect produces >1 overlapping bucket when their union waste > damageMergeSlop.
	c1 := sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 10, 10, 80, 70, [4]float32{}, 0, 0xFFFFFFFF),
	})
	c2 := sc.AllocChunk(0, 1, []Primitive{
		InlineRectPrimitive(0, 50, 50, 80, 70, [4]float32{}, 0, 0xFFFFFFFF),
	})
	sc.Compile(vp, 1, 0)

	// Mutate both chunks incrementally at BufferAge=1.
	sc.UpdateChunk(c1, []Primitive{
		InlineRectPrimitive(0, 10, 10, 80, 72, [4]float32{}, 0, 0xFF00FF00),
	})
	sc.UpdateChunk(c2, []Primitive{
		InlineRectPrimitive(0, 50, 50, 80, 72, [4]float32{}, 0, 0xFF0000FF),
	})
	plan := sc.Compile(vp, 1, 1)
	if plan.FullDamage {
		t.Fatalf("expected partial damage, got FullDamage=true")
	}
	if len(plan.DamageRects) == 0 {
		t.Fatal("expected non-empty DamageRects")
	}
	for i := 0; i < len(plan.DamageRects); i++ {
		for j := i + 1; j < len(plan.DamageRects); j++ {
			if plan.DamageRects[i].Overlaps(plan.DamageRects[j]) {
				t.Fatalf("DamageRects overlap at (%d,%d): %v vs %v (all=%v)",
					i, j, plan.DamageRects[i], plan.DamageRects[j], plan.DamageRects)
			}
		}
	}
	if !damageCovers(plan.DamageRects, image.Rect(10, 10, 90, 82)) {
		t.Fatalf("missing c1 damage coverage in %v", plan.DamageRects)
	}
	if !damageCovers(plan.DamageRects, image.Rect(50, 50, 130, 122)) {
		t.Fatalf("missing c2 damage coverage in %v", plan.DamageRects)
	}
}

func TestFramePlanLayerOrderSeqTopologyOnly(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	vp := image.Rect(0, 0, 400, 400)
	pID, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	l1, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerClipRect,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	l2, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		Opacity:   1,
		ZOrder:    5,
		Transform: IdentityTransform(),
	})
	sc.AllocChunk(l1, 0, []Primitive{RectPrimitive(l1, 0, 0, 40, 40, [4]float32{}, 0, pID, 0)})

	plan := sc.Compile(vp, 1, 0)
	seq0 := plan.LayerOrderSeq
	if seq0 == 0 {
		t.Fatalf("expected initial LayerOrderSeq >= 1, got %d", seq0)
	}

	// Transform, opacity, clip, and param updates must NOT advance LayerOrderSeq.
	sc.Layers().SetTransform(l1, TranslateTransform(12, 24))
	sc.Layers().SetOpacity(l1, 0.5)
	sc.Layers().SetClip(l1, LayerVisible|LayerClipRect, geom.RectF{X: 0, Y: 0, W: 80, H: 80}, [4]float32{}, 0)
	sc.Params().SetColor(pID, [4]float32{0.2, 0.4, 0.8, 1})
	plan = sc.Compile(vp, 1, 1)
	if plan.LayerOrderSeq != seq0 {
		t.Fatalf("expected non-structural updates to preserve LayerOrderSeq %d, got %d", seq0, plan.LayerOrderSeq)
	}

	// ZOrder change advances LayerOrderSeq.
	desc, _ := sc.Layers().Get(l1)
	desc.ZOrder = 10
	sc.Layers().Set(l1, desc)
	plan = sc.Compile(vp, 1, 1)
	if plan.LayerOrderSeq <= seq0 {
		t.Fatalf("expected ZOrder change to advance LayerOrderSeq past %d, got %d", seq0, plan.LayerOrderSeq)
	}
	seq1 := plan.LayerOrderSeq

	// Reparenting advances LayerOrderSeq.
	desc2, _ := sc.Layers().Get(l2)
	desc2.Parent = l1
	sc.Layers().Set(l2, desc2)
	plan = sc.Compile(vp, 1, 1)
	if plan.LayerOrderSeq <= seq1 {
		t.Fatalf("expected reparenting to advance LayerOrderSeq past %d, got %d", seq1, plan.LayerOrderSeq)
	}
	seq2 := plan.LayerOrderSeq

	// Alloc and Free advance LayerOrderSeq.
	l3, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, Transform: IdentityTransform()})
	plan = sc.Compile(vp, 1, 1)
	if plan.LayerOrderSeq <= seq2 {
		t.Fatalf("expected Alloc to advance LayerOrderSeq past %d, got %d", seq2, plan.LayerOrderSeq)
	}
	seq3 := plan.LayerOrderSeq

	sc.Layers().Free(l3)
	plan = sc.Compile(vp, 1, 1)
	if plan.LayerOrderSeq <= seq3 {
		t.Fatalf("expected Free to advance LayerOrderSeq past %d, got %d", seq3, plan.LayerOrderSeq)
	}
}

func assertCompileParity(t *testing.T, got, want *FramePlan, label string) {
	t.Helper()
	if got.FullDamage != want.FullDamage {
		t.Fatalf("%s FullDamage mismatch: got %v want %v", label, got.FullDamage, want.FullDamage)
	}
	if !slices.Equal(got.DamageRects, want.DamageRects) {
		t.Fatalf("%s DamageRects mismatch: got %v want %v", label, got.DamageRects, want.DamageRects)
	}
	if len(got.Batches) != len(want.Batches) {
		t.Fatalf("%s Batches len mismatch: got %d want %d", label, len(got.Batches), len(want.Batches))
	}
	for i := range got.Batches {
		if got.Batches[i] != want.Batches[i] {
			t.Fatalf("%s Batch[%d] mismatch: got %+v want %+v", label, i, got.Batches[i], want.Batches[i])
		}
	}
}

func TestCompileDirtyFastPathParity(t *testing.T) {
	vp := image.Rect(0, 0, 800, 600)
	sc := NewScene(nil)
	ref := NewScene(nil)

	setupScene := func(s *Scene) (baseLayer, fadeLayer LayerID, colParam, opParam ParamID, brush BrushID, blurChunk ChunkID, listChunk ChunkID) {
		colParam, _ = s.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.4, 0.8, 1}})
		opParam, _ = s.Params().Alloc(ParamEntry{Scalars: [4]float32{0.8}})
		baseLayer, _ = s.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, Transform: IdentityTransform()})
		fadeLayer, _ = s.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, OpacityParam: opParam, Transform: IdentityTransform()})
		stops := []GradientStopGPU{
			{Offset: 0, Color: [4]float32{1, 0, 0, 1}},
			{Offset: 1, Color: [4]float32{0, 0, 1, 1}},
		}
		brush, _ = s.Brushes().AllocMultiStopLinear(0, 0, 80, 0, 0, stops)

		listChunk = s.AllocChunk(baseLayer, 0, []Primitive{
			RectPrimitive(baseLayer, 10, 10, 80, 40, [4]float32{}, 0, colParam, 0),
			GradientRectPrimitive(baseLayer, 100, 10, 80, 40, [4]float32{}, 0, brush, 0),
		})
		s.AllocChunk(baseLayer, 1, []Primitive{
			InlineRectPrimitive(baseLayer, 200, 10, 80, 40, [4]float32{}, 0, PackRGBA8(255, 255, 255, 255)),
		})
		s.AllocChunk(fadeLayer, 2, []Primitive{
			InlineRectPrimitive(fadeLayer, 300, 10, 60, 40, [4]float32{}, 0, PackRGBA8(0, 255, 0, 255)),
		})
		blurChunk = s.AllocChunk(baseLayer, 3, []Primitive{
			BackdropBlurPrimitive(baseLayer, 400, 10, 80, 80, [4]float32{}, 8),
		})
		_ = s.Compile(vp, 1, 1)
		_ = s.Compile(vp, 1, 2)
		return
	}

	b1, _, p1, op1, br1, blur1, lc1 := setupScene(sc)
	_, _, p2, op2, br2, blur2, lc2 := setupScene(ref)

	// 1. Single Param tick (OpacityParam triggers layer resolve, color Param hits paramChunks fast path).
	sc.Params().SetColor(p1, [4]float32{0.9, 0.2, 0.1, 1})
	ref.Params().SetColor(p2, [4]float32{0.9, 0.2, 0.1, 1})
	pGot := sc.Compile(vp, 1, 2)
	pWant := ref.Compile(vp, 1, 2)
	assertCompileParity(t, pGot, pWant, "single-param")

	// 2. Brush tick (hits brushChunks fast path).
	updatedBrush := BrushGPU{Kind: BrushLinearGradient, P0: [2]float32{0, 0}, P1: [2]float32{80, 0}, Stops: [2]float32{0, 1}}
	sc.Brushes().Set(br1, updatedBrush)
	ref.Brushes().Set(br2, updatedBrush)
	pGot = sc.Compile(vp, 1, 2)
	pWant = ref.Compile(vp, 1, 2)
	assertCompileParity(t, pGot, pWant, "brush-opacity")

	// 3. Layer OpacityParam tick (needResolveLayers catches HasLayerParams).
	sc.Params().SetScalars(op1, [4]float32{0.4})
	ref.Params().SetScalars(op2, [4]float32{0.4})
	pGot = sc.Compile(vp, 1, 2)
	pWant = ref.Compile(vp, 1, 2)
	if !pGot.LayersDirty {
		t.Fatal("expected OpacityParam tick to mark LayersDirty=true")
	}
	assertCompileParity(t, pGot, pWant, "opacity-param")

	// 4. In-place UpdateChunk preserving batch signatures + shader-changing UpdateChunk.
	patchSame := []Primitive{
		RectPrimitive(b1, 12, 12, 80, 40, [4]float32{}, 0, p1, 0),
		GradientRectPrimitive(b1, 102, 12, 80, 40, [4]float32{}, 0, br1, 0),
	}
	sc.UpdateChunk(lc1, patchSame)
	if sc.Slab().batchMetaDirty {
		t.Fatal("expected matching signature in-place UpdateChunk to keep batchMetaDirty=false")
	}
	ref.UpdateChunk(lc2, []Primitive{
		RectPrimitive(b1, 12, 12, 80, 40, [4]float32{}, 0, p2, 0),
		GradientRectPrimitive(b1, 102, 12, 80, 40, [4]float32{}, 0, br2, 0),
	})
	pGot = sc.Compile(vp, 1, 2)
	pWant = ref.Compile(vp, 1, 2)
	assertCompileParity(t, pGot, pWant, "in-place-update")

	// 5. Swap one primitive to blur and then free blur chunk; verify blurChunkCount tracks cleanly.
	sc.FreeChunk(blur1)
	ref.FreeChunk(blur2)
	if sc.Slab().blurChunkCount != 0 {
		t.Fatalf("expected blurChunkCount=0 after freeing blur chunk, got %d", sc.Slab().blurChunkCount)
	}
	pGot = sc.Compile(vp, 1, 2)
	pWant = ref.Compile(vp, 1, 2)
	assertCompileParity(t, pGot, pWant, "free-blur")

	// Verify 0 allocs on steady single-param tick when no layer params exist.
	noParamScene := NewScene(nil)
	npCol, _ := noParamScene.Params().Alloc(ParamEntry{Color: [4]float32{0.1, 0.2, 0.3, 1}})
	npLayer, _ := noParamScene.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, Transform: IdentityTransform()})
	for i := range 20 {
		noParamScene.AllocChunk(npLayer, int32(i), []Primitive{
			RectPrimitive(npLayer, float32(i*10), 0, 8, 8, [4]float32{}, 0, npCol, 0),
		})
	}
	_ = noParamScene.Compile(vp, 1, 1)
	_ = noParamScene.Compile(vp, 1, 2)
	allocs := testing.AllocsPerRun(20, func() {
		noParamScene.Params().SetColor(npCol, [4]float32{0.4, 0.5, 0.6, 1})
		_ = noParamScene.Compile(vp, 1, 2)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on param fast-path Compile, got %v", allocs)
	}
}

func TestClipTiersPreservedAcrossNonLayerCompiles(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)
	vp := image.Rect(0, 0, 800, 600)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 0, 0, 1}})
	scissorL, _ := s.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 200, H: 200},
	})
	roundedL, _ := s.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRounded,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 250, Y: 0, W: 200, H: 200},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	c := s.AllocChunk(scissorL, 0, []Primitive{RectPrimitive(scissorL, 10, 10, 50, 50, [4]float32{}, 0, col, 0)})
	s.AllocChunk(roundedL, 1, []Primitive{RectPrimitive(roundedL, 260, 10, 50, 50, [4]float32{}, 0, col, 0)})

	want := [4]uint16{1, 1, 0, 0}
	if p := s.Compile(vp, 1, 0); p.Stats.ClipTiers != want {
		t.Fatalf("initial ClipTiers = %v, want %v", p.Stats.ClipTiers, want)
	}

	// Mutate only a primitive (needResolveLayers == false): ClipTiers must be preserved.
	s.PatchPrimitive(c, 0, RectPrimitive(scissorL, 20, 20, 50, 50, [4]float32{}, 0, col, 0))
	if p := s.Compile(vp, 1, 1); p.Stats.ClipTiers != want {
		t.Fatalf("ClipTiers after PatchPrimitive = %v, want %v", p.Stats.ClipTiers, want)
	}

	// Mutate only a param color (needResolveLayers == false): ClipTiers must be preserved.
	s.Params().SetColor(col, [4]float32{0, 1, 0, 1})
	if p := s.Compile(vp, 1, 1); p.Stats.ClipTiers != want {
		t.Fatalf("ClipTiers after SetColor = %v, want %v", p.Stats.ClipTiers, want)
	}
}

func TestPromotedLayerBoundsUpdateOnChunkEdit(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)
	vp := image.Rect(0, 0, 800, 600)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	promoted, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerPromoted,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	c := s.AllocChunk(promoted, 0, []Primitive{RectPrimitive(promoted, 10, 20, 200, 100, [4]float32{}, 0, col, 0)})
	p := s.Compile(vp, 1, 0)
	if len(p.CompositorLayers) != 1 || p.CompositorLayers[0].Rect != (geom.RectF{X: 10, Y: 20, W: 200, H: 100}) {
		t.Fatalf("initial CompositorLayers = %+v", p.CompositorLayers)
	}

	// Shrink/move chunk without touching LayerTable (needResolveLayers == false).
	s.UpdateChunk(c, []Primitive{RectPrimitive(promoted, 50, 40, 80, 30, [4]float32{}, 0, col, 0)})
	p = s.Compile(vp, 1, 1)
	wantRect := geom.RectF{X: 50, Y: 40, W: 80, H: 30}
	if len(p.CompositorLayers) != 1 || p.CompositorLayers[0].Rect != wantRect {
		t.Fatalf("CompositorLayers[0].Rect after chunk shrink = %+v, want %+v", p.CompositorLayers[0].Rect, wantRect)
	}
}

func TestPlanFlagsSyncOnSameShaderGradientAndSameTierClipChain(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)
	vp := image.Rect(0, 0, 800, 600)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	brush, _ := s.Brushes().Alloc(BrushGPU{
		Kind:   BrushLinearGradient,
		P1:     [2]float32{100, 0},
		Color0: [4]float32{1, 0, 0, 1},
		Color1: [4]float32{0, 0, 1, 1},
		Stops:  [2]float32{0, 1},
	})

	parent, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	child, _ := s.Layers().Alloc(LayerDesc{
		Parent:       parent,
		Flags:        LayerVisible | LayerClipA8Mask,
		Opacity:      1,
		Transform:    IdentityTransform(),
		ClipBounds:   geom.RectF{X: 0, Y: 0, W: 100, H: 100},
		ClipMaskSlot: 2,
	})

	// Squircle rect uses ShaderSDFRich both with and without PrimFlagGradient.
	squircle := SquircleRectPrimitive(child, 10, 10, 80, 80, [4]float32{8, 8, 8, 8}, 0, col, 0)
	c := s.AllocChunk(child, 0, []Primitive{squircle})

	p := s.Compile(vp, 1, 0)
	if p.Flags&PlanHasGradients != 0 {
		t.Fatalf("expected PlanHasGradients=0 initially, got %v", p.Flags)
	}
	if p.Flags&PlanHasClipChains != 0 {
		t.Fatalf("expected PlanHasClipChains=0 initially, got %v", p.Flags)
	}

	// PatchPrimitive toggling PrimFlagGradient within ShaderSDFRich must update PlanHasGradients.
	gradSquircle := squircle
	gradSquircle.Flags |= PrimFlagGradient
	gradSquircle.AuxID = uint16(brush)
	s.PatchPrimitive(c, 0, gradSquircle)
	if p = s.Compile(vp, 1, 1); p.Flags&PlanHasGradients == 0 {
		t.Fatalf("expected PlanHasGradients=1 after PatchPrimitive adding gradient, got %v", p.Flags)
	}

	// In-place UpdateChunk removing PrimFlagGradient must clear PlanHasGradients.
	s.UpdateChunk(c, []Primitive{squircle})
	if p = s.Compile(vp, 1, 1); p.Flags&PlanHasGradients != 0 {
		t.Fatalf("expected PlanHasGradients=0 after UpdateChunk removing gradient, got %v", p.Flags)
	}

	// Adding parent LayerClipRect keeps child ClipTier=ClipA8Mask but introduces a clip chain.
	s.Layers().SetClip(parent, LayerClipRect, geom.RectF{X: 0, Y: 0, W: 200, H: 200}, [4]float32{}, 0)
	if p = s.Compile(vp, 1, 1); p.Flags&PlanHasClipChains == 0 {
		t.Fatalf("expected PlanHasClipChains=1 when parent adds clip under ClipA8Mask child, got %v", p.Flags)
	}

	// Removing parent clip keeps child ClipTier=ClipA8Mask and clears PlanHasClipChains.
	s.Layers().SetClip(parent, 0, geom.RectF{}, [4]float32{}, 0)
	if p = s.Compile(vp, 1, 1); p.Flags&PlanHasClipChains != 0 {
		t.Fatalf("expected PlanHasClipChains=0 after parent clip removed, got %v", p.Flags)
	}
}

func assertPlansBitEqual(t *testing.T, step string, scFast *Scene, pFast *FramePlan, scRef *Scene, pRef *FramePlan) {
	t.Helper()
	if !slices.Equal(scFast.chunkOrder, scRef.chunkOrder) {
		t.Fatalf("%s: chunkOrder mismatch: fast=%d ref=%d", step, len(scFast.chunkOrder), len(scRef.chunkOrder))
	}
	if !slices.Equal(pFast.Batches, pRef.Batches) {
		t.Fatalf("%s: Batches mismatch:\nfast=%+v\nref=%+v", step, pFast.Batches, pRef.Batches)
	}
	if !slices.Equal(pFast.Passes, pRef.Passes) {
		t.Fatalf("%s: Passes mismatch:\nfast=%+v\nref=%+v", step, pFast.Passes, pRef.Passes)
	}
	if !slices.Equal(pFast.PassOps, pRef.PassOps) {
		t.Fatalf("%s: PassOps mismatch:\nfast=%+v\nref=%+v", step, pFast.PassOps, pRef.PassOps)
	}
	if !slices.Equal(scFast.blurRegions, scRef.blurRegions) {
		t.Fatalf("%s: blurRegions mismatch:\nfast=%+v\nref=%+v", step, scFast.blurRegions, scRef.blurRegions)
	}
	if pFast.Flags != pRef.Flags {
		t.Fatalf("%s: Flags mismatch: fast=%v ref=%v", step, pFast.Flags, pRef.Flags)
	}
	fastStats := pFast.Stats
	refStats := pRef.Stats
	if fastStats.DamageRectCount != len(pFast.DamageRects) {
		t.Fatalf("%s: DamageRectCount=%d != len(DamageRects)=%d", step, fastStats.DamageRectCount, len(pFast.DamageRects))
	}
	fastStats.DamageRectCount = 0
	refStats.DamageRectCount = 0
	if fastStats != refStats {
		t.Fatalf("%s: Stats mismatch: fast=%+v ref=%+v", step, pFast.Stats, pRef.Stats)
	}
	// When neither frame escalated to FullDamage due to order-dependent greedy
	// 16-bucket coalescing waste, DamageUnion must match and every visible chunk
	// on a dirty layer must be covered by DamageRects.
	if !pFast.FullDamage && !pRef.FullDamage {
		if pFast.DamageUnion != pRef.DamageUnion {
			t.Fatalf("%s: DamageUnion mismatch: fast=%v ref=%v", step, pFast.DamageUnion, pRef.DamageUnion)
		}
	}
	if !pFast.FullDamage {
		vp := pFast.Viewport
		for _, idx := range scFast.chunkOrder {
			sl := &scFast.slab.slots[idx]
			if sl.hasPrevBounds() && scFast.layerDirty[sl.layer] {
				rPx := rectFToPixelRect(sl.prevWorldBounds, pFast.Scale).Intersect(vp)
				if rPx.Empty() {
					continue
				}
				covered := 0
				for _, dr := range pFast.DamageRects {
					covered += rectArea(rPx.Intersect(dr))
				}
				if covered != rectArea(rPx) {
					t.Fatalf("%s: chunk %d bounds %v only %d/%d px covered by DamageRects %+v",
						step, idx, rPx, covered, rectArea(rPx), pFast.DamageRects)
				}
			}
		}
	}
}

func TestScenePanLargeLayerWithBlurSpatialGrid(t *testing.T) {
	build := func() (*Scene, LayerID, LayerID, ParamID) {
		sc := NewScene(nil)
		pCol, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.3, 0.6, 0.9, 1}})
		scrollLayer, _ := sc.Layers().Alloc(LayerDesc{
			Parent:     0,
			Flags:      LayerVisible | LayerInMotion | LayerClipRect,
			ZOrder:     1,
			Opacity:    1,
			Transform:  IdentityTransform(),
			ClipBounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600},
		})
		blurLayer, _ := sc.Layers().Alloc(LayerDesc{
			Parent:     0,
			Flags:      LayerVisible | LayerClipRect,
			ZOrder:     2,
			Opacity:    0.9,
			BlurRadius: 10,
			Transform:  IdentityTransform(),
			ClipBounds: geom.RectF{X: 20, Y: 20, W: 240, H: 120},
		})
		// Populate 1,000 chunks in scrollLayer (>= 256 threshold for spatial grid),
		// including some wide chunks, multi-row chunks, and a zero-bounds chunk.
		for i := range 1000 {
			y := float32(i * 22)
			x := float32((i % 7) * 90)
			if i == 17 {
				// Degenerate zero-size primitive chunk (still counted visible when layer is visible).
				sc.AllocChunk(scrollLayer, int32(i), []Primitive{
					InlineRectPrimitive(scrollLayer, x, y, 0, 0, [4]float32{}, 0, PackRGBA8(10, 20, 30, 255)),
				})
				continue
			}
			var prims [2]Primitive
			if i%5 == 0 {
				prims[0] = RectPrimitive(scrollLayer, x, y, 80, 18, [4]float32{2, 2, 2, 2}, 0, pCol, 0)
			} else {
				prims[0] = InlineRectPrimitive(scrollLayer, x, y, 80, 18, [4]float32{2, 2, 2, 2}, 0, PackRGBA8(uint8(i), 100, 180, 255))
			}
			prims[1] = GlyphPrimitive(scrollLayer, AtlasMask, 0, x+4, y+2, 10, 12, 0, 0, 10, 12, PrimFlagSnapText, pCol)
			sc.AllocChunk(scrollLayer, int32(i), prims[:])
		}
		// Add backdrop blur and foreground rect in blurLayer.
		sc.AllocChunk(blurLayer, 0, []Primitive{
			BackdropBlurPrimitive(blurLayer, 20, 20, 240, 120, [4]float32{8, 8, 8, 8}, 10),
			InlineRectPrimitive(blurLayer, 30, 30, 200, 30, [4]float32{}, 0, PackRGBA8(240, 240, 255, 255)),
		})
		return sc, scrollLayer, blurLayer, pCol
	}

	scFast, scrollFast, _, paramFast := build()
	scRef, scrollRef, _, paramRef := build()
	vp := image.Rect(0, 0, 800, 600)

	pFast := scFast.Compile(vp, 1, 1)
	pRef := scRef.Compile(vp, 1, 1)
	assertPlansBitEqual(t, "init", scFast, pFast, scRef, pRef)

	// Trigger grid build on first pan frame.
	scFast.Layers().SetTransform(scrollFast, TranslateTransform(0, -16))
	scRef.Layers().SetTransform(scrollRef, TranslateTransform(0, -16))
	scRef.slab.dirtyAll = true
	pFast = scFast.Compile(vp, 1, 2)
	pRef = scRef.Compile(vp, 1, 2)
	assertPlansBitEqual(t, "first_pan", scFast, pFast, scRef, pRef)

	if int(scrollFast) >= len(scFast.layerGrids) || !scFast.layerGrids[scrollFast].valid {
		t.Fatal("expected spatial grid to be lazily built on first pan of large layer")
	}
	initGridVer := scFast.slab.layerGridVer[scrollFast]
	initBuiltVer := scFast.layerGrids[scrollFast].builtVer

	// Pan across many offsets, verifying bit-for-bit parity and that grid is never rebuilt.
	offsets := []float32{-48, -120, -350, -900, -3500, -10000, -21500, -18000, -500, 0}
	for i, dy := range offsets {
		scFast.Layers().SetTransform(scrollFast, TranslateTransform(0, dy))
		scRef.Layers().SetTransform(scrollRef, TranslateTransform(0, dy))
		if i%3 == 0 {
			scFast.Params().SetColor(paramFast, [4]float32{float32(i) / 10.0, 0.5, 0.8, 1})
			scRef.Params().SetColor(paramRef, [4]float32{float32(i) / 10.0, 0.5, 0.8, 1})
		}
		scRef.slab.dirtyAll = true
		pFast = scFast.Compile(vp, 1, 2)
		pRef = scRef.Compile(vp, 1, 2)
		assertPlansBitEqual(t, "pan_step", scFast, pFast, scRef, pRef)
		if scFast.slab.layerGridVer[scrollFast] != initGridVer {
			t.Fatalf("layerGridVer bumped during pure pan: got %d, want %d", scFast.slab.layerGridVer[scrollFast], initGridVer)
		}
		if scFast.layerGrids[scrollFast].builtVer != initBuiltVer {
			t.Fatalf("spatial grid rebuilt during pure pan: got %d, want %d", scFast.layerGrids[scrollFast].builtVer, initBuiltVer)
		}
	}

	// Steady-state pan with blur must allocate 0 bytes/op.
	var panY float32 = -400
	allocs := testing.AllocsPerRun(50, func() {
		panY -= 12
		if panY < -5000 {
			panY = -400
		}
		scFast.Layers().SetTransform(scrollFast, TranslateTransform(0, panY))
		p := scFast.Compile(vp, 1, 2)
		if len(p.Passes) == 0 || p.Stats.DirtyPrimitives != 0 {
			t.Fatal("unexpected compile state during spatial grid pan")
		}
	})
	if allocs != 0 {
		t.Fatalf("spatial grid pan with blur allocs = %.1f, want 0", allocs)
	}
}

func TestSceneVisibilityChurnPreservesOrder(t *testing.T) {
	t.Parallel()
	build := func() (*Scene, LayerID, LayerID, LayerID, []ChunkID, ParamID, BrushID) {
		sc := NewScene(nil)
		pDyn, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.7, 0.4, 1}})
		bDyn, _ := sc.Brushes().Alloc(BrushGPU{
			Kind:   BrushLinearGradient,
			P1:     [2]float32{100, 0},
			Color0: [4]float32{1, 0, 0, 1},
			Color1: [4]float32{0, 1, 0, 1},
			Stops:  [2]float32{0, 1},
		})
		bgLayer, _ := sc.Layers().Alloc(LayerDesc{
			Parent:    0,
			Flags:     LayerVisible,
			ZOrder:    0,
			Opacity:   1,
			Transform: IdentityTransform(),
		})
		scrollLayer, _ := sc.Layers().Alloc(LayerDesc{
			Parent:     0,
			Flags:      LayerVisible | LayerClipRect,
			ZOrder:     5,
			Opacity:    1,
			Transform:  IdentityTransform(),
			ClipBounds: geom.RectF{X: 0, Y: 0, W: 600, H: 400},
		})
		fgLayer, _ := sc.Layers().Alloc(LayerDesc{
			Parent:     0,
			Flags:      LayerVisible | LayerClipRect,
			ZOrder:     10,
			Opacity:    0.85,
			BlurRadius: 6,
			Transform:  IdentityTransform(),
			ClipBounds: geom.RectF{X: 50, Y: 50, W: 200, H: 150},
		})
		sc.AllocChunk(bgLayer, 0, []Primitive{
			InlineRectPrimitive(bgLayer, 0, 0, 800, 600, [4]float32{}, 0, PackRGBA8(15, 23, 42, 255)),
		})
		chunks := make([]ChunkID, 400)
		for i := range chunks {
			y := float32(i * 18)
			z := int32((i * 17) % 50) // interleaved ZOrders to stress sort stability
			p := RectPrimitive(scrollLayer, float32((i%5)*100), y, 90, 14, [4]float32{}, 0, pDyn, 0)
			if i%11 == 0 {
				p.Flags |= PrimFlagGradient
				p.AuxID = uint16(bDyn)
			}
			chunks[i] = sc.AllocChunk(scrollLayer, z, []Primitive{p})
		}
		sc.AllocChunk(fgLayer, 0, []Primitive{
			BackdropBlurPrimitive(fgLayer, 50, 50, 200, 150, [4]float32{4, 4, 4, 4}, 6),
		})
		return sc, bgLayer, scrollLayer, fgLayer, chunks, pDyn, bDyn
	}

	scFast, _, scrollFast, fgFast, chunksFast, pFastID, bFastID := build()
	scRef, _, scrollRef, fgRef, chunksRef, pRefID, bRefID := build()
	vp := image.Rect(0, 0, 800, 600)

	compileBoth := func(step string) {
		t.Helper()
		scRef.slab.dirtyAll = true
		pF := scFast.Compile(vp, 1, 2)
		pR := scRef.Compile(vp, 1, 2)
		assertPlansBitEqual(t, step, scFast, pF, scRef, pR)
	}

	// Initial compile.
	pF := scFast.Compile(vp, 1, 1)
	pR := scRef.Compile(vp, 1, 1)
	assertPlansBitEqual(t, "init", scFast, pF, scRef, pR)

	// 1. Pan to build spatial grid, then churn visibility across clip edges.
	for i, dy := range []float32{-15, -180, -1200, -5400, -2500, -100, 200} {
		scFast.Layers().SetTransform(scrollFast, TranslateTransform(0, dy))
		scRef.Layers().SetTransform(scrollRef, TranslateTransform(0, dy))
		compileBoth("pan_" + string(rune('0'+i)))
	}

	// 2. Edit a chunk from offscreen to onscreen and another from onscreen to offscreen.
	scFast.Layers().SetTransform(scrollFast, TranslateTransform(0, 0))
	scRef.Layers().SetTransform(scrollRef, TranslateTransform(0, 0))
	compileBoth("reset_pan")

	onscreenPrim := InlineRectPrimitive(scrollFast, 10, 100, 80, 16, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255))
	offscreenPrim := InlineRectPrimitive(scrollFast, 10, 5000, 80, 16, [4]float32{}, 0, PackRGBA8(0, 255, 0, 255))
	scFast.UpdateChunk(chunksFast[350], []Primitive{onscreenPrim})
	onscreenPrim.LayerID = scrollRef
	scRef.UpdateChunk(chunksRef[350], []Primitive{onscreenPrim})
	scFast.UpdateChunk(chunksFast[2], []Primitive{offscreenPrim})
	offscreenPrim.LayerID = scrollRef
	scRef.UpdateChunk(chunksRef[2], []Primitive{offscreenPrim})
	compileBoth("chunk_cross_clip")

	// 3. Toggle scrollLayer visibility off & back on, and toggle opacity to 0 & back to 1.
	scFast.Layers().SetVisible(scrollFast, false)
	scRef.Layers().SetVisible(scrollRef, false)
	compileBoth("hide_scroll")

	scFast.Layers().SetVisible(scrollFast, true)
	scRef.Layers().SetVisible(scrollRef, true)
	compileBoth("show_scroll")

	scFast.Layers().SetOpacity(scrollFast, 0)
	scRef.Layers().SetOpacity(scrollRef, 0)
	compileBoth("opacity_zero")

	scFast.Layers().SetOpacity(scrollFast, 1)
	scRef.Layers().SetOpacity(scrollRef, 1)
	compileBoth("opacity_one")

	// 4. Toggle clip off (ClipNone), empty clip, and restored clip.
	scFast.Layers().SetClip(scrollFast, 0, geom.RectF{}, [4]float32{}, 0)
	scRef.Layers().SetClip(scrollRef, 0, geom.RectF{}, [4]float32{}, 0)
	compileBoth("clip_none")

	scFast.Layers().SetClip(scrollFast, LayerClipRect, geom.RectF{X: 0, Y: 0, W: 0, H: 0}, [4]float32{}, 0)
	scRef.Layers().SetClip(scrollRef, LayerClipRect, geom.RectF{X: 0, Y: 0, W: 0, H: 0}, [4]float32{}, 0)
	compileBoth("clip_empty")

	scFast.Layers().SetClip(scrollFast, LayerClipRect, geom.RectF{X: 0, Y: 0, W: 600, H: 400}, [4]float32{}, 0)
	scRef.Layers().SetClip(scrollRef, LayerClipRect, geom.RectF{X: 0, Y: 0, W: 600, H: 400}, [4]float32{}, 0)
	compileBoth("clip_restored")

	// 5. Dirty param + brush while fg blur pass is active, then remove blur pass.
	scFast.Params().SetColor(pFastID, [4]float32{0.9, 0.2, 0.2, 1})
	scRef.Params().SetColor(pRefID, [4]float32{0.9, 0.2, 0.2, 1})
	scFast.Brushes().Set(bFastID, BrushGPU{
		Kind:   BrushLinearGradient,
		P1:     [2]float32{120, 0},
		Color0: [4]float32{0, 0, 1, 1},
		Color1: [4]float32{1, 1, 0, 1},
		Stops:  [2]float32{0, 1},
	})
	scRef.Brushes().Set(bRefID, BrushGPU{
		Kind:   BrushLinearGradient,
		P1:     [2]float32{120, 0},
		Color0: [4]float32{0, 0, 1, 1},
		Color1: [4]float32{1, 1, 0, 1},
		Stops:  [2]float32{0, 1},
	})
	compileBoth("param_and_brush_dirty")

	// 6. Free and reassign chunks across layers + drop fg blur pass.
	scFast.FreeChunk(chunksFast[5])
	scRef.FreeChunk(chunksRef[5])
	scFast.SetChunkLayer(chunksFast[10], fgFast, 1)
	scRef.SetChunkLayer(chunksRef[10], fgRef, 1)
	scFast.Layers().SetBlurRadius(fgFast, 0, 0)
	scRef.Layers().SetBlurRadius(fgRef, 0, 0)
	compileBoth("free_move_drop_blur")
}

func TestSceneOrderDirtyIncrementalLayerVisParity(t *testing.T) {
	t.Parallel()
	type chunkSpec struct {
		alive  bool
		layer  LayerID
		zOrder int32
		prims  []Primitive
	}
	type drawnPrim struct {
		shader    ShaderClass
		clip      ClipTier
		atlasKind AtlasKind
		atlasPage atlas.PageID
		flags     uint8
		prim      Primitive
	}
	flattenBatches := func(p *FramePlan) []drawnPrim {
		var out []drawnPrim
		for _, b := range p.Batches {
			for i := b.Range.Start; i < b.Range.Start+b.Range.Count; i++ {
				out = append(out, drawnPrim{
					shader:    b.Shader,
					clip:      b.Clip,
					atlasKind: b.AtlasKind,
					atlasPage: b.AtlasPage,
					flags:     b.Flags,
					prim:      p.Primitives[i],
				})
			}
		}
		return out
	}

	const totalChunks = 3100
	vp := image.Rect(0, 0, 800, 600)

	build := func() (*Scene, [3]LayerID, []ChunkID, []chunkSpec) {
		sc := NewScene(nil)
		var layers [3]LayerID
		layers[0], _ = sc.Layers().Alloc(LayerDesc{
			Parent:    0,
			Flags:     LayerVisible,
			ZOrder:    1,
			Opacity:   1,
			Transform: IdentityTransform(),
		})
		layers[1], _ = sc.Layers().Alloc(LayerDesc{
			Parent:     0,
			Flags:      LayerVisible | LayerClipRect,
			ZOrder:     2,
			Opacity:    1,
			Transform:  IdentityTransform(),
			ClipBounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600},
		})
		layers[2], _ = sc.Layers().Alloc(LayerDesc{
			Parent:    0,
			Flags:     LayerVisible,
			ZOrder:    3,
			Opacity:   1,
			Transform: IdentityTransform(),
		})

		ids := make([]ChunkID, totalChunks)
		specs := make([]chunkSpec, totalChunks)
		for i := range totalChunks {
			lid := layers[i%3]
			z := int32((i * 13) % 97)
			x := float32((i % 20) * 36)
			y := float32(((i / 20) % 25) * 22)
			prims := []Primitive{
				InlineRectPrimitive(lid, x, y, 24, 16, [4]float32{2, 2, 2, 2}, 0, PackRGBA8(uint8(i), uint8(i>>4), 200, 255)),
			}
			ids[i] = sc.AllocChunk(lid, z, prims)
			specs[i] = chunkSpec{
				alive:  true,
				layer:  lid,
				zOrder: z,
				prims:  prims,
			}
		}
		return sc, layers, ids, specs
	}

	scFast, layersFast, chunksFast, specs := build()
	scRef, layersRef, chunksRef, _ := build()

	verifyFresh := func(step string, pFast *FramePlan) {
		t.Helper()
		fresh := NewScene(nil)
		freshLayers := [3]LayerID{}
		freshLayers[0], _ = fresh.Layers().Alloc(LayerDesc{
			Parent:    0,
			Flags:     LayerVisible,
			ZOrder:    1,
			Opacity:   1,
			Transform: IdentityTransform(),
		})
		freshLayers[1], _ = fresh.Layers().Alloc(LayerDesc{
			Parent:     0,
			Flags:      LayerVisible | LayerClipRect,
			ZOrder:     2,
			Opacity:    1,
			Transform:  IdentityTransform(),
			ClipBounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600},
		})
		freshLayers[2], _ = fresh.Layers().Alloc(LayerDesc{
			Parent:    0,
			Flags:     LayerVisible,
			ZOrder:    3,
			Opacity:   1,
			Transform: IdentityTransform(),
		})
		for _, sp := range specs {
			if !sp.alive {
				continue
			}
			var fl LayerID
			switch sp.layer {
			case layersFast[0]:
				fl = freshLayers[0]
			case layersFast[1]:
				fl = freshLayers[1]
			case layersFast[2]:
				fl = freshLayers[2]
			}
			prims := make([]Primitive, len(sp.prims))
			copy(prims, sp.prims)
			for i := range prims {
				prims[i].LayerID = fl
			}
			fresh.AllocChunk(fl, sp.zOrder, prims)
		}
		pFresh := fresh.Compile(vp, 1, 1)
		if pFast.Stats.VisibleChunks != pFresh.Stats.VisibleChunks ||
			pFast.Stats.LiveChunks != pFresh.Stats.LiveChunks ||
			pFast.Stats.LivePrimitives != pFresh.Stats.LivePrimitives {
			t.Fatalf("%s: fresh stats mismatch: fast=%+v fresh=%+v", step, pFast.Stats, pFresh.Stats)
		}
		got := flattenBatches(pFast)
		want := flattenBatches(pFresh)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: drawn primitive sequence mismatch vs fresh scene: got=%d want=%d", step, len(got), len(want))
		}
	}

	compileBoth := func(step string) {
		t.Helper()
		if scFast.slab.dirtyAll {
			t.Fatalf("%s: expected incremental path (dirtyAll=false) on scFast", step)
		}
		scRef.slab.dirtyAll = true
		pF := scFast.Compile(vp, 1, 2)
		pR := scRef.Compile(vp, 1, 2)
		assertPlansBitEqual(t, step, scFast, pF, scRef, pR)
		if !slices.Equal(pF.DamageRects, pR.DamageRects) {
			t.Fatalf("%s: DamageRects mismatch: fast=%+v ref=%+v", step, pF.DamageRects, pR.DamageRects)
		}
		verifyFresh(step, pF)
	}

	// Initial compile.
	pF := scFast.Compile(vp, 1, 1)
	pR := scRef.Compile(vp, 1, 1)
	assertPlansBitEqual(t, "init", scFast, pF, scRef, pR)
	if pF.Stats.VisibleChunks != totalChunks {
		t.Fatalf("VisibleChunks = %d, want %d", pF.Stats.VisibleChunks, totalChunks)
	}

	// Sub-step 1: Free 1 chunk + Allocate 1 chunk (reusing freed slot on incremental path).
	if !scFast.FreeChunk(chunksFast[1234]) || !scRef.FreeChunk(chunksRef[1234]) {
		t.Fatal("FreeChunk(1234) failed")
	}
	specs[1234].alive = false
	newFastPrims := []Primitive{
		InlineRectPrimitive(layersFast[1], 40, 40, 60, 30, [4]float32{3, 3, 3, 3}, 0, PackRGBA8(255, 64, 32, 255)),
	}
	newRefPrims := []Primitive{
		InlineRectPrimitive(layersRef[1], 40, 40, 60, 30, [4]float32{3, 3, 3, 3}, 0, PackRGBA8(255, 64, 32, 255)),
	}
	newFastID := scFast.AllocChunk(layersFast[1], 42, newFastPrims)
	newRefID := scRef.AllocChunk(layersRef[1], 42, newRefPrims)
	specs = append(specs, chunkSpec{
		alive:  true,
		layer:  layersFast[1],
		zOrder: 42,
		prims:  newFastPrims,
	})
	compileBoth("free_and_alloc")

	// Sub-step 2: Update 1 zOrder and 1 layer incrementally.
	l500Fast := specs[500].layer
	l500Ref := layersRef[500%3]
	if !scFast.SetChunkLayer(chunksFast[500], l500Fast, 999) || !scRef.SetChunkLayer(chunksRef[500], l500Ref, 999) {
		t.Fatal("SetChunkLayer(500) zOrder update failed")
	}
	specs[500].zOrder = 999
	if !scFast.SetChunkLayer(chunksFast[777], layersFast[2], -5) || !scRef.SetChunkLayer(chunksRef[777], layersRef[2], -5) {
		t.Fatal("SetChunkLayer(777) layer move failed")
	}
	specs[777].layer = layersFast[2]
	specs[777].zOrder = -5
	compileBoth("update_zorder_and_layer")

	// Sub-step 3: Free the moved chunk and newly allocated chunk to verify visLayer & free-only incremental removal.
	if !scFast.FreeChunk(chunksFast[777]) || !scRef.FreeChunk(chunksRef[777]) {
		t.Fatal("FreeChunk(777) failed")
	}
	specs[777].alive = false
	if !scFast.FreeChunk(newFastID) || !scRef.FreeChunk(newRefID) {
		t.Fatal("FreeChunk(newID) failed")
	}
	specs[len(specs)-1].alive = false
	compileBoth("free_moved_and_new")
}

func TestDrawBatchLocalBoundsAndMergeFlags(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 800, 600)
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	l2, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})

	c1 := sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 10, 20, 40, 20, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
	})
	p1 := sc.Compile(vp, 1, 1)
	if len(p1.Batches) != 1 || len(p1.BatchBounds) != 1 {
		t.Fatalf("expected 1 single-layer batch + bounds, got %d / %d", len(p1.Batches), len(p1.BatchBounds))
	}
	if p1.Batches[0].Flags&BatchFlagUnbounded != 0 || p1.BatchBounds[0] != (geom.RectF{X: 10, Y: 20, W: 40, H: 20}) {
		t.Fatalf("unexpected initial batch flags=%v bounds=%+v", p1.Batches[0].Flags, p1.BatchBounds[0])
	}

	// Moving chunk geometry with matching batch signature keeps batchMetaDirty=false and updates BatchBounds.
	sc.UpdateChunk(c1, []Primitive{
		InlineRectPrimitive(0, 100, 200, 60, 30, [4]float32{}, 0, PackRGBA8(0, 255, 0, 255)),
	})
	if sc.Slab().batchMetaDirty {
		t.Fatal("expected matching signature bounds move to keep batchMetaDirty=false")
	}
	if !sc.Slab().boundsDirty {
		t.Fatal("expected bounds move to set boundsDirty=true")
	}
	p2 := sc.Compile(vp, 1, 1)
	if p2.BatchBounds[0] != (geom.RectF{X: 100, Y: 200, W: 60, H: 30}) {
		t.Fatalf("expected updated BatchBounds[0]={100 200 60 30}, got %+v", p2.BatchBounds[0])
	}

	// Contiguous cross-layer ClipNone merge marks BatchFlagUnbounded cleanly.
	scMerge := NewScene(nil)
	scMerge.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	ml2, _ := scMerge.Layers().Alloc(LayerDesc{Parent: 0, Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	scMerge.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 10, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
		InlineRectPrimitive(0, 30, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
		InlineRectPrimitive(0, 50, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
		InlineRectPrimitive(0, 70, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
	})
	scMerge.AllocChunk(ml2, 1, []Primitive{
		InlineRectPrimitive(ml2, 300, 300, 20, 20, [4]float32{}, 0, PackRGBA8(0, 0, 255, 255)),
	})
	_ = l2
	p3 := scMerge.Compile(vp, 1, 1)
	if len(p3.Batches) != 1 || p3.Batches[0].Flags&BatchFlagUnbounded == 0 {
		t.Fatalf("expected cross-layer merged batch with BatchFlagUnbounded, got %+v", p3.Batches)
	}
}

func TestCompileSnapOnSettleRequiresUnitScale(t *testing.T) {
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	unitL, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: TranslateTransform(10.3, 20.6),
	})
	scaledL, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: Transform2D{0.5, 0, 0, 0.5, 10.3, 20.6},
	})
	nearUnitL, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerSnapOnSettle,
		Opacity:   1,
		Transform: Transform2D{0.99, 0, 0, 0.99, 10.3, 20.6},
	})

	plan := sc.Compile(image.Rect(0, 0, 200, 200), 1, 0)
	if !plan.Layers[unitL].SnapText() {
		t.Fatalf("unit translation layer should set SnapText=true")
	}
	if plan.Layers[unitL].Transform[4] != 10 || plan.Layers[unitL].Transform[5] != 21 {
		t.Fatalf("unit translation = (%v,%v), want (10,21)", plan.Layers[unitL].Transform[4], plan.Layers[unitL].Transform[5])
	}
	if plan.Layers[scaledL].SnapText() {
		t.Fatalf("0.5x scaled layer must NOT set SnapText")
	}
	if plan.Layers[scaledL].Transform[4] != 10.3 || plan.Layers[scaledL].Transform[5] != 20.6 {
		t.Fatalf("0.5x scaled translation = (%v,%v), want preserved (10.3,20.6)", plan.Layers[scaledL].Transform[4], plan.Layers[scaledL].Transform[5])
	}
	if plan.Layers[nearUnitL].SnapText() {
		t.Fatalf("0.99x scaled layer must NOT set SnapText")
	}
}

func TestCompileMixedLayerChunkPreservesOrderAndClips(t *testing.T) {
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	parentL, ok := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	if !ok {
		t.Fatal("alloc parentL failed")
	}
	clipRectL, ok := sc.Layers().Alloc(LayerDesc{
		Parent:     parentL,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 10, Y: 10, W: 40, H: 40},
	})
	if !ok {
		t.Fatal("alloc clipRectL failed")
	}
	clipRoundL, ok := sc.Layers().Alloc(LayerDesc{
		Parent:     parentL,
		Flags:      LayerVisible | LayerClipRounded,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 60, Y: 10, W: 40, H: 40},
		ClipRadii:  [4]float32{8, 8, 8, 8},
	})
	if !ok {
		t.Fatal("alloc clipRoundL failed")
	}
	emptyClipL, ok := sc.Layers().Alloc(LayerDesc{
		Parent:     parentL,
		Flags:      LayerVisible | LayerClipRect,
		Opacity:    1,
		Transform:  IdentityTransform(),
		ClipBounds: geom.RectF{X: 110, Y: 10, W: 0, H: 40},
	})
	if !ok {
		t.Fatal("alloc emptyClipL failed")
	}

	cid := sc.AllocChunk(parentL, 0, []Primitive{
		InlineRectPrimitive(0, 0, 0, 20, 20, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
		InlineRectPrimitive(clipRectL, 5, 5, 50, 50, [4]float32{}, 0, PackRGBA8(0, 255, 0, 255)),
		InlineRectPrimitive(parentL, 20, 20, 20, 20, [4]float32{}, 0, PackRGBA8(0, 0, 255, 255)),
		InlineRectPrimitive(clipRoundL, 55, 5, 50, 50, [4]float32{}, 0, PackRGBA8(255, 255, 0, 255)),
		InlineRectPrimitive(emptyClipL, 110, 10, 20, 20, [4]float32{}, 0, PackRGBA8(255, 0, 255, 255)),
		InlineRectPrimitive(parentL, 80, 20, 20, 20, [4]float32{}, 0, PackRGBA8(255, 255, 255, 255)),
	})

	vp := image.Rect(0, 0, 200, 200)
	plan := sc.Compile(vp, 1, 0)
	type wantBatch struct {
		layer LayerID
		clip  ClipTier
		count uint32
	}
	want := []wantBatch{
		{parentL, ClipNone, 1},
		{clipRectL, ClipScissor, 1},
		{parentL, ClipNone, 1},
		{clipRoundL, ClipRoundedSDF, 1},
		{parentL, ClipNone, 1},
	}
	if len(plan.Batches) != len(want) {
		t.Fatalf("got %d batches %+v, want %d %+v", len(plan.Batches), plan.Batches, len(want), want)
	}
	for i, w := range want {
		b := plan.Batches[i]
		if b.LayerID != w.layer || b.Clip != w.clip || b.Range.Count != w.count {
			t.Fatalf("batch[%d] = (layer=%d clip=%v count=%d), want %+v", i, b.LayerID, b.Clip, b.Range.Count, w)
		}
	}

	// Mutating child clip layer bounds without updating the chunk must emit damage.
	desc, _ := sc.Layers().Get(clipRectL)
	desc.ClipBounds = geom.RectF{X: 15, Y: 10, W: 35, H: 40}
	sc.Layers().Set(clipRectL, desc)
	plan2 := sc.Compile(vp, 1, 1)
	if len(plan2.DamageRects) == 0 && !plan2.FullDamage {
		t.Fatalf("expected damage when child clip layer mutated, got empty damage")
	}

	// Un-emptying emptyClipL without updating the chunk must restore its batch.
	emptyDesc, _ := sc.Layers().Get(emptyClipL)
	emptyDesc.ClipBounds = geom.RectF{X: 110, Y: 10, W: 20, H: 40}
	sc.Layers().Set(emptyClipL, emptyDesc)
	plan3 := sc.Compile(vp, 1, 2)
	if len(plan3.Batches) != 6 || plan3.Batches[4].LayerID != emptyClipL {
		t.Fatalf("expected 6 batches after emptyClipL became non-empty, got %+v", plan3.Batches)
	}

	// SetChunkLayer migrates parent-owned prims while preserving child sub-layer IDs.
	parentL2, _ := sc.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	if !sc.SetChunkLayer(cid, parentL2, 1) {
		t.Fatal("SetChunkLayer failed")
	}
	prims := sc.Slab().ChunkPrimitives(cid)
	if prims[0].LayerID != parentL2 || prims[1].LayerID != clipRectL || prims[2].LayerID != parentL2 || prims[3].LayerID != clipRoundL {
		t.Fatalf("unexpected LayerIDs after SetChunkLayer: [%d, %d, %d, %d]", prims[0].LayerID, prims[1].LayerID, prims[2].LayerID, prims[3].LayerID)
	}
}
