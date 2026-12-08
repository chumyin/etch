package scene

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/geom"
)

func TestIndirectGroupingFragmented10k(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 8})
	var slots [4]atlas.Slot
	for p := range 4 {
		slots[p], _ = maskAt.Alloc(20, 20, 1)
	}
	pRect, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.3, 0.4, 1}})
	pInk, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.9, 0.9, 1, 1}})

	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	for c := range 200 {
		prims := make([]Primitive, 0, 50)
		for j := range 25 {
			n := c*25 + j
			x := float32((n % 95) * 20)
			y := float32((n / 95) * 20)
			sl := slots[n&3]
			prims = append(prims,
				RectPrimitive(0, x, y, 16, 16, [4]float32{}, 0, pRect, 0),
				GlyphPrimitive(0, AtlasMask, uint16(sl.Page), x+2, y+2, 12, 12, float32(sl.X), float32(sl.Y), 20, 20, 0, pInk),
			)
		}
		sc.AllocChunk(0, int32(c), prims)
	}

	plan := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 0)
	if plan.Flags&PlanHasIndirect == 0 {
		t.Fatalf("expected PlanHasIndirect set, flags=%v batches=%d", plan.Flags, len(plan.Batches))
	}
	if !plan.IndirectDirty {
		t.Fatal("expected IndirectDirty=true on initial compile")
	}
	if len(plan.IndirectGroups) > 2 {
		t.Fatalf("expected fragmented 10k scene to collapse to <= 2 IndirectGroups, got %d (%+v)", len(plan.IndirectGroups), plan.IndirectGroups)
	}
	if len(plan.PrimIndices) != 10000 || len(plan.PrimDepths) != 10000 {
		t.Fatalf("unexpected PrimIndices=%d PrimDepths=%d, want 10000", len(plan.PrimIndices), len(plan.PrimDepths))
	}
	if !plan.IndirectGroups[1].Bindless {
		t.Fatalf("expected glyph group Bindless=true across 4 pages, got %+v", plan.IndirectGroups[1])
	}

	// Steady transform scroll must keep IndirectDirty=false cleanly when structure doesn't change.
	sc.Layers().SetTransform(0, Transform2D{1, 0, 0, 1, 0, -10})
	plan2 := sc.Compile(image.Rect(0, 0, 1920, 1080), 1, 1)
	if plan2.IndirectDirty {
		t.Fatal("expected IndirectDirty=false on integer scroll transform update")
	}
	if plan2.Flags&PlanHasIndirect == 0 || len(plan2.IndirectGroups) != len(plan.IndirectGroups) {
		t.Fatalf("expected cached IndirectGroups preserved across scroll")
	}
}

func TestIndirectCrossLayerClipMerging(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	maskAt := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: 32, MaxPageSize: 32, MaxPages: 8})
	slot0, _ := maskAt.Alloc(12, 12, 1)
	pRect, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.3, 0.4, 0.8}})
	pInk, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.9, 0.9, 1, 1}})

	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	for i := range 9 {
		flags := LayerVisible | LayerClipRect
		var radii [4]float32
		if i%2 == 1 {
			flags = LayerVisible | LayerClipRounded
			radii = [4]float32{4, 4, 4, 4}
		}
		l, _ := sc.Layers().Alloc(LayerDesc{
			Parent:     0,
			Transform:  IdentityTransform(),
			Opacity:    1,
			Flags:      flags,
			ClipBounds: geom.RectF{X: 0, Y: float64(i * 20), W: 200, H: 18},
			ClipRadii:  radii,
		})
		sc.AllocChunk(l, int32(i), []Primitive{
			RectPrimitive(l, 4, float32(i*20+2), 80, 12, [4]float32{2, 2, 2, 2}, 0, pRect, 0),
			GlyphPrimitive(l, AtlasMask, uint16(slot0.Page), 10, float32(i*20+3), 10, 10, float32(slot0.X), float32(slot0.Y), 12, 12, 0, pInk),
		})
	}
	plan := sc.Compile(image.Rect(0, 0, 256, 256), 1, 0)
	if plan.Flags&PlanHasIndirect == 0 {
		t.Fatalf("expected PlanHasIndirect set across inline-clipped layers, batches=%d", len(plan.Batches))
	}
	if len(plan.IndirectGroups) != 1 {
		t.Fatalf("expected 1 cross-layer merged IndirectGroup, got %d (%+v)", len(plan.IndirectGroups), plan.IndirectGroups)
	}
	if !plan.IndirectGroups[0].CrossLayerClip || !plan.IndirectGroups[0].UIBatch {
		t.Fatalf("expected CrossLayerClip=true & UIBatch=true, got %+v", plan.IndirectGroups[0])
	}

	// Verify LayerClipSupportsInlineEval rejects ClipStencil (e.g. rotated clip) and ClipA8Mask.
	stencilLayer := LayerGPU{Flags: LayerGPUFlagVisible | uint16(ClipStencil)}
	if LayerClipSupportsInlineEval(stencilLayer, nil) {
		t.Fatal("expected LayerClipSupportsInlineEval to reject ClipStencil")
	}
	a8Layer := LayerGPU{Flags: LayerGPUFlagVisible | uint16(ClipA8Mask)}
	if LayerClipSupportsInlineEval(a8Layer, nil) {
		t.Fatal("expected LayerClipSupportsInlineEval to reject ClipA8Mask")
	}
	chainStencil := LayerGPU{Flags: LayerGPUFlagVisible | LayerGPUFlagHasClipChain, ClipAux: 0}
	if LayerClipSupportsInlineEval(chainStencil, []ClipNodeGPU{{ParentIndex: ClipNodeNone, Tier: uint16(ClipStencil)}}) {
		t.Fatal("expected LayerClipSupportsInlineEval to reject ClipStencil ancestor in clip chain")
	}
}
