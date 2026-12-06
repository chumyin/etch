package scene

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func TestPassGraphZeroOverheadFastPath(t *testing.T) {
	s := NewScene(nil)
	vp := image.Rect(0, 0, 800, 600)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 0, 0, 1}})
	child, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		Opacity:   0.8,
		Transform: IdentityTransform(),
	})
	s.AllocChunk(0, 0, []Primitive{RectPrimitive(0, 0, 0, 100, 100, [4]float32{}, 0, col, 0)})
	s.AllocChunk(child, 1, []Primitive{RectPrimitive(child, 10, 10, 50, 50, [4]float32{}, 0, col, 0)})

	plan := s.Compile(vp, 1, 0)
	if plan.Flags&PlanHasPasses != 0 {
		t.Fatalf("expected PlanHasPasses unset, got %v", plan.Flags)
	}
	if plan.Passes != nil || plan.PassOps != nil {
		t.Fatalf("expected nil Passes/PassOps on fast path, got len=(%d,%d)", len(plan.Passes), len(plan.PassOps))
	}
	if len(plan.Batches) == 0 {
		t.Fatalf("expected flat batches on fast path")
	}

	allocs := testing.AllocsPerRun(50, func() {
		s.Params().SetColor(col, [4]float32{0.2, 0.4, 0.6, 1})
		_ = s.Compile(vp, 1, 1)
	})
	if allocs != 0 {
		t.Fatalf("steady-state non-pass Compile allocs = %v, want 0", allocs)
	}
}

func TestPassGraphNestedIsolateOpacityAndNoDoubleMultiply(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)
	vp := image.Rect(0, 0, 400, 400)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	a, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerIsolate,
		ZOrder:    1,
		Opacity:   0.8,
		Transform: IdentityTransform(),
	})
	b, _ := s.Layers().Alloc(LayerDesc{
		Parent:    a,
		Flags:     LayerVisible,
		ZOrder:    2,
		Opacity:   0.5,
		Transform: IdentityTransform(),
	})
	c, _ := s.Layers().Alloc(LayerDesc{
		Parent:    b,
		Flags:     LayerVisible | LayerIsolate,
		ZOrder:    3,
		Opacity:   0.5,
		Transform: IdentityTransform(),
	})

	s.AllocChunk(0, 0, []Primitive{RectPrimitive(0, 0, 0, 400, 400, [4]float32{}, 0, col, 0)})
	s.AllocChunk(a, 0, []Primitive{RectPrimitive(a, 10, 10, 100, 100, [4]float32{}, 0, col, 0)})
	s.AllocChunk(b, 0, []Primitive{RectPrimitive(b, 20, 20, 80, 80, [4]float32{}, 0, col, 0)})
	s.AllocChunk(c, 0, []Primitive{RectPrimitive(c, 30, 30, 40, 40, [4]float32{}, 0, col, 0)})

	plan := s.Compile(vp, 1, 0)
	if plan.Flags&PlanHasPasses == 0 {
		t.Fatalf("expected PlanHasPasses set")
	}
	// Topological post-order: PassC -> PassA -> PassRoot
	if len(plan.Passes) != 3 {
		t.Fatalf("pass count = %d, want 3", len(plan.Passes))
	}
	passC, passA, passRoot := plan.Passes[0], plan.Passes[1], plan.Passes[2]
	if passC.LayerID != c || passC.Kind != PassIsolate || passC.ParentPass != 1 {
		t.Fatalf("unexpected passC: %+v", passC)
	}
	if passA.LayerID != a || passA.Kind != PassIsolate || passA.ParentPass != 2 {
		t.Fatalf("unexpected passA: %+v", passA)
	}
	if passRoot.LayerID != 0 || passRoot.Kind != PassRoot || passRoot.ParentPass != PassNone {
		t.Fatalf("unexpected passRoot: %+v", passRoot)
	}

	// Intra-group opacities avoid double multiplication.
	if got := plan.Layers[a].Opacity; got != 1.0 {
		t.Fatalf("Layers[a].Opacity = %v, want 1.0", got)
	}
	if got := plan.Layers[b].Opacity; got != 0.5 {
		t.Fatalf("Layers[b].Opacity = %v, want 0.5", got)
	}
	if got := plan.Layers[c].Opacity; got != 1.0 {
		t.Fatalf("Layers[c].Opacity = %v, want 1.0", got)
	}
	if passC.Opacity != 0.25 {
		t.Fatalf("passC.Opacity = %v, want 0.25", passC.Opacity)
	}
	if passA.Opacity != 0.8 {
		t.Fatalf("passA.Opacity = %v, want 0.8", passA.Opacity)
	}
	if passA.BoundsPx != image.Rect(10, 10, 110, 110) {
		t.Fatalf("passA.BoundsPx = %v, want (10,10)-(110,110)", passA.BoundsPx)
	}

	// Changing only isolated layer A's scalar opacity updates PassA.Opacity & damages its bounds without forcing LayersDirty.
	s.Layers().SetOpacity(a, 0.4)
	plan = s.Compile(vp, 1, 1)
	if plan.LayersDirty {
		t.Fatalf("expected LayersDirty=false when only PassIsolate outer opacity changes")
	}
	if plan.Passes[1].Opacity != 0.4 {
		t.Fatalf("updated passA.Opacity = %v, want 0.4", plan.Passes[1].Opacity)
	}
	if plan.DamageUnion != image.Rect(10, 10, 110, 110) {
		t.Fatalf("DamageUnion = %v, want (10,10)-(110,110)", plan.DamageUnion)
	}
}

func TestPassGraphBlendMaskAndRemovalTransition(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)
	vp := image.Rect(0, 0, 500, 500)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 0.5, 0.2, 1}})

	s.AllocChunk(0, 0, []Primitive{RectPrimitive(0, 0, 0, 500, 500, [4]float32{}, 0, col, 0)})

	card, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		ZOrder:    1,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	mask, _ := s.Layers().Alloc(LayerDesc{
		Parent:    card,
		Flags:     LayerVisible,
		ZOrder:    0,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	s.Layers().SetBlend(card, BlendMultiply)
	s.Layers().SetMask(card, mask, MaskAlpha)

	s.AllocChunk(card, 0, []Primitive{RectPrimitive(card, 50, 60, 120, 80, [4]float32{}, 0, col, 0)})
	maskChunk := s.AllocChunk(mask, 0, []Primitive{RectPrimitive(mask, 60, 70, 60, 60, [4]float32{}, 0, col, 0)})

	// Also add an isolated overlay drawn AFTER card on root so we verify 2-cursor merge paint order!
	top, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible,
		ZOrder:    2,
		Opacity:   1,
		Transform: IdentityTransform(),
	})
	s.AllocChunk(top, 0, []Primitive{RectPrimitive(top, 300, 300, 40, 40, [4]float32{}, 0, col, 0)})

	plan := s.Compile(vp, 1, 0)
	// Post-order: mask (0) -> card (1) -> root (2)
	if len(plan.Passes) != 3 {
		t.Fatalf("pass count = %d, want 3", len(plan.Passes))
	}
	if plan.Passes[0].Kind != PassMask || plan.Passes[0].LayerID != mask {
		t.Fatalf("pass 0 = %+v, want PassMask(mask)", plan.Passes[0])
	}
	cardPass := plan.Passes[1]
	if cardPass.Kind != PassIsolate || cardPass.MaskPass != 0 || cardPass.MaskMode != MaskAlpha || cardPass.Blend != BlendMultiply || !cardPass.NeedsDstCopy {
		t.Fatalf("cardPass = %+v", cardPass)
	}
	// Verify MaskLayer primitives are NOT drawn into cardPass or rootPass batches.
	for _, op := range cardPass.Ops(plan) {
		if op.Kind == OpDrawBatches {
			for bi := op.BatchStart; bi < op.BatchStart+op.BatchCount; bi++ {
				if plan.Batches[bi].LayerID == mask {
					t.Fatalf("mask layer leaked into cardPass batches")
				}
			}
		}
	}
	rootOps := plan.Passes[2].Ops(plan)
	if len(rootOps) != 3 || rootOps[0].Kind != OpDrawBatches || rootOps[1].Kind != OpCompositePass || rootOps[2].Kind != OpDrawBatches {
		t.Fatalf("unexpected rootOps order (want draw bg, composite card, draw top): %+v", rootOps)
	}
	if rootOps[1].Blend != BlendMultiply || rootOps[1].MaskPass != 0 || rootOps[1].MaskMode != MaskAlpha {
		t.Fatalf("unexpected composite op: %+v", rootOps[1])
	}

	// Freeing chunk inside mask must damage consumer card bounds.
	s.FreeChunk(maskChunk)
	plan = s.Compile(vp, 1, 1)
	if plan.DamageUnion.Intersect(image.Rect(50, 60, 170, 140)) != image.Rect(50, 60, 170, 140) {
		t.Fatalf("mask removal should damage consumer card bounds, got %v", plan.DamageUnion)
	}

	// Clearing Blend + Mask returns to zero-pass fast path cleanly and damages old pass bounds.
	s.Layers().SetBlend(card, BlendNormal)
	s.Layers().SetMask(card, 0, MaskNone)
	plan = s.Compile(vp, 1, 1)
	if plan.Flags&PlanHasPasses != 0 || plan.Passes != nil {
		t.Fatalf("expected return to fast path after disabling blend/mask, got passes=%d", len(plan.Passes))
	}
	if plan.DamageUnion.Intersect(image.Rect(50, 60, 170, 140)) != image.Rect(50, 60, 170, 140) {
		t.Fatalf("expected damage on pass teardown, got %v", plan.DamageUnion)
	}
}

func TestPassGraphBlurParamHaloDamageAndZeroAlloc(t *testing.T) {
	s := NewScene(nil)
	vp := image.Rect(0, 0, 800, 600)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.6, 1, 1}})
	blurParam, _ := s.Params().Alloc(ParamEntry{Scalars: [4]float32{6}})

	parentClip, _ := s.Layers().Alloc(LayerDesc{
		Parent:     0,
		Flags:      LayerVisible | LayerClipRect,
		ClipBounds: geom.RectF{X: 40, Y: 40, W: 300, H: 300},
		Opacity:    1,
		Transform:  IdentityTransform(),
	})
	innerOp, _ := s.Params().Alloc(ParamEntry{Scalars: [4]float32{0.9}})
	blurred, _ := s.Layers().Alloc(LayerDesc{
		Parent:       parentClip,
		Flags:        LayerVisible,
		Opacity:      1.0,
		OpacityParam: innerOp,
		Transform:    IdentityTransform(),
		BlurParam:    blurParam,
	})
	movingChunk := s.AllocChunk(blurred, 0, []Primitive{RectPrimitive(blurred, 100, 100, 40, 40, [4]float32{}, 0, col, 0)})

	// Scale = 2 -> physical blur radius = 12 -> halo = ceil(3*12) = 36 px.
	// Chunk world pixels at scale=2: [200, 200]..[280, 280] -> halo: [164, 164]..[316, 316].
	plan := s.Compile(vp, 2, 0)
	if len(plan.Passes) != 2 {
		t.Fatalf("pass count = %d, want 2", len(plan.Passes))
	}
	blurPass := plan.Passes[0]
	if blurPass.Kind != PassBlur || blurPass.BlurRadius != 12 {
		t.Fatalf("blurPass = %+v, want PassBlur with BlurRadius=12", blurPass)
	}
	if blurPass.BoundsPx != image.Rect(164, 164, 316, 316) {
		t.Fatalf("blurPass.BoundsPx = %v, want (164,164)-(316,316)", blurPass.BoundsPx)
	}

	// Updating only inner chunk expands blur damage via ExpandForBlur.
	s.UpdateChunk(movingChunk, []Primitive{RectPrimitive(blurred, 105, 100, 40, 40, [4]float32{}, 0, col, 0)})
	plan = s.Compile(vp, 2, 1)
	if plan.DamageUnion.Min.X > 174 || plan.DamageUnion.Max.X < 316 {
		t.Fatalf("expected blur-expanded horizontal damage, got %v", plan.DamageUnion)
	}

	// Mutating BlurParam changes BlurRadius cleanly and expands damage.
	s.Params().SetScalars(blurParam, [4]float32{10}) // 20px physical -> 60px halo
	plan = s.Compile(vp, 2, 1)
	if plan.Passes[0].BlurRadius != 20 {
		t.Fatalf("updated BlurRadius = %v, want 20", plan.Passes[0].BlurRadius)
	}
	if plan.Passes[0].BoundsPx != image.Rect(150, 140, 350, 340) {
		t.Fatalf("expanded blurPass.BoundsPx = %v, want (150,140)-(350,340)", plan.Passes[0].BoundsPx)
	}

	// Steady-state animated PassGraph mutations must allocate 0 bytes.
	toggle := false
	allocs := testing.AllocsPerRun(50, func() {
		toggle = !toggle
		if toggle {
			s.Params().SetScalars(blurParam, [4]float32{8})
			s.Params().SetScalars(innerOp, [4]float32{0.7})
		} else {
			s.Params().SetScalars(blurParam, [4]float32{9})
			s.Params().SetScalars(innerOp, [4]float32{0.8})
		}
		_ = s.Compile(vp, 2, 1)
	})
	if allocs != 0 {
		t.Fatalf("steady-state PassGraph Compile allocs = %v, want 0", allocs)
	}
}

func TestPassGraphContiguousSlabNoCrossPassMerge(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)
	vp := image.Rect(0, 0, 200, 200)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	mask, _ := s.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible, Opacity: 1, Transform: IdentityTransform()})
	card, _ := s.Layers().Alloc(LayerDesc{Parent: 0, Flags: LayerVisible | LayerIsolate, Opacity: 0.5, Transform: IdentityTransform()})
	s.Layers().SetMask(card, mask, MaskAlpha)

	// Allocate contiguous primitives across root before, mask, card, root after (all ClipNone, same shader).
	s.AllocChunk(0, 0, []Primitive{RectPrimitive(0, 0, 0, 20, 20, [4]float32{}, 0, col, 0)})
	s.AllocChunk(mask, 0, []Primitive{RectPrimitive(mask, 10, 10, 20, 20, [4]float32{}, 0, col, 0)})
	s.AllocChunk(card, 0, []Primitive{RectPrimitive(card, 10, 10, 30, 30, [4]float32{}, 0, col, 0)})
	s.AllocChunk(0, 1, []Primitive{RectPrimitive(0, 50, 50, 20, 20, [4]float32{}, 0, col, 0)})

	plan := s.Compile(vp, 1, 0)
	if len(plan.Passes) != 3 {
		t.Fatalf("pass count = %d, want 3", len(plan.Passes))
	}
	if len(plan.Batches) != 4 {
		t.Fatalf("contiguous chunks across passes/ops must NOT merge: got %d batches, want 4 (%+v)", len(plan.Batches), plan.Batches)
	}
}

func TestPassGraphLayerEffectPadAndDamage(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)
	vp := image.Rect(0, 0, 300, 300)
	col, _ := s.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	fxLayer, _ := s.Layers().Alloc(LayerDesc{
		Parent:              0,
		Flags:               LayerVisible,
		Opacity:             0.8,
		Transform:           IdentityTransform(),
		EffectMaterial:      9,
		EffectPad:           6,
		EffectTint:          PackRGBA8(255, 200, 150, 255),
		EffectU0:            [4]float32{1, 2, 3, 4},
		EffectTex:           [3]uint16{11, 12, 13},
		EffectFilterNearest: true,
	})
	s.AllocChunk(fxLayer, 0, []Primitive{RectPrimitive(fxLayer, 50, 50, 40, 40, [4]float32{}, 0, col, 0)})

	// Scale = 2 -> world [100,100]-[180,180] + EffectPad=6*2=12 -> [88,88]-[192,192].
	plan := s.Compile(vp, 2, 0)
	if plan.Flags&PlanHasPasses == 0 || plan.Flags&PlanHasCustom == 0 {
		t.Fatalf("expected PlanHasPasses|PlanHasCustom, got %#x", plan.Flags)
	}
	if len(plan.Passes) != 2 {
		t.Fatalf("pass count = %d, want 2", len(plan.Passes))
	}
	fxPass := plan.Passes[0]
	if fxPass.Kind != PassIsolate || fxPass.EffectMaterial != 9 || fxPass.BoundsPx != image.Rect(88, 88, 192, 192) {
		t.Fatalf("unexpected fxPass: %+v", fxPass)
	}
	if fxPass.EffectTex != ([3]uint16{11, 12, 13}) || !fxPass.EffectFilterNearest || fxPass.EffectU0 != ([4]float32{1, 2, 3, 4}) {
		t.Fatalf("unexpected fxPass effect fields: %+v", fxPass)
	}

	rootOps := plan.Passes[1].Ops(plan)
	if len(rootOps) != 1 || rootOps[0].Kind != OpCompositePass || rootOps[0].EffectMaterial != 9 {
		t.Fatalf("unexpected rootOps: %+v", rootOps)
	}

	// Mutating EffectU0 marks the layer pass dirty and damages its bounds without LayersDirty.
	desc, _ := s.Layers().Get(fxLayer)
	desc.EffectU0 = [4]float32{9, 8, 7, 6}
	s.Layers().Set(fxLayer, desc)
	plan = s.Compile(vp, 2, 1)
	if plan.LayersDirty {
		t.Fatalf("expected LayersDirty=false when only EffectU0 changes")
	}
	if plan.DamageUnion != image.Rect(88, 88, 192, 192) {
		t.Fatalf("DamageUnion = %v, want (88,88)-(192,192)", plan.DamageUnion)
	}
}
