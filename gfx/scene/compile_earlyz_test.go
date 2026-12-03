package scene

import (
	"image"
	"testing"
)

func TestEarlyZPartitionAndEligibility(t *testing.T) {
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	lTrans, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Transform: IdentityTransform(), Opacity: 0.75, Flags: LayerVisible})
	lSubpx, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Transform: Transform2D{1, 0, 0, 1, 0.25, 0}, Opacity: 1, Flags: LayerVisible})

	pOpaque, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.3, 0.4, 1}})
	pAlpha, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.2, 0.3, 0.4, 0.5}})

	// Paint order:
	// 0: opaque inline rect (0,0,100,100) -> PaintOrder=0, Opaque
	// 1: translucent rounded rect -> PaintOrder=1, Trans
	// 2: opaque param rect -> PaintOrder=2, Opaque
	// 3: translucent alpha param rect -> PaintOrder=3, Trans
	// 4: translucent layer rect -> PaintOrder=4, Trans
	// 5: subpixel-aligned rect -> PaintOrder=5, Trans
	sc.AllocChunk(0, 1, []Primitive{
		InlineRectPrimitive(0, 0, 0, 100, 100, [4]float32{}, 0, PackRGBA8(255, 0, 0, 255)),
		InlineRectPrimitive(0, 10, 10, 60, 60, [4]float32{4, 4, 4, 4}, 0, PackRGBA8(0, 255, 0, 255)),
		RectPrimitive(0, 20, 20, 40, 40, [4]float32{}, 0, pOpaque, 0),
		RectPrimitive(0, 25, 25, 20, 20, [4]float32{}, 0, pAlpha, 0),
	})
	sc.AllocChunk(lTrans, 2, []Primitive{
		InlineRectPrimitive(lTrans, 5, 5, 20, 20, [4]float32{}, 0, PackRGBA8(0, 0, 255, 255)),
	})
	sc.AllocChunk(lSubpx, 3, []Primitive{
		InlineRectPrimitive(lSubpx, 5, 5, 20, 20, [4]float32{}, 0, PackRGBA8(255, 255, 0, 255)),
	})

	vp := image.Rect(0, 0, 200, 200)
	plan := sc.Compile(vp, 1, 0)
	if plan.Flags&PlanHasOpaqueEarlyZ == 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ set, flags=%v", plan.Flags)
	}
	if plan.EarlyZTotalPrims != 6 {
		t.Fatalf("EarlyZTotalPrims=%d want 6", plan.EarlyZTotalPrims)
	}
	// Front-to-back opaque batches first: prim 2 (PaintOrder=2), prim 0 (PaintOrder=0).
	if len(plan.EarlyZBatches) < 4 || len(plan.EarlyZOrders) != len(plan.EarlyZBatches) {
		t.Fatalf("unexpected EarlyZBatches: batches=%+v orders=%v", plan.EarlyZBatches, plan.EarlyZOrders)
	}
	if plan.EarlyZBatches[0].Flags&BatchFlagOpaque == 0 || plan.EarlyZOrders[0] != 2 || plan.EarlyZBatches[0].Range.Count != 1 {
		t.Fatalf("expected closest opaque batch first (order 2), got %+v ord=%d", plan.EarlyZBatches[0], plan.EarlyZOrders[0])
	}
	if plan.EarlyZBatches[1].Flags&BatchFlagOpaque == 0 || plan.EarlyZOrders[1] != 0 || plan.EarlyZBatches[1].Range.Count != 1 {
		t.Fatalf("expected second opaque batch (order 0), got %+v ord=%d", plan.EarlyZBatches[1], plan.EarlyZOrders[1])
	}
	// Followed by translucent in ascending PaintOrder: 1, then [3..5] coalesced!
	for bi := 2; bi < len(plan.EarlyZBatches); bi++ {
		if plan.EarlyZBatches[bi].Flags&BatchFlagOpaque != 0 {
			t.Fatalf("unexpected opaque batch after opaque section: %+v", plan.EarlyZBatches[bi])
		}
		if bi > 2 && plan.EarlyZOrders[bi] <= plan.EarlyZOrders[bi-1] {
			t.Fatalf("translucent paint orders not ascending: %+v orders=%v", plan.EarlyZBatches, plan.EarlyZOrders)
		}
	}

	// Mutating pOpaque alpha to translucent drops Early-Z when only the bottom-most background rect (order 0) remains opaque.
	sc.Params().SetColor(pOpaque, [4]float32{0.2, 0.3, 0.4, 0.5})
	plan = sc.Compile(vp, 1, 1)
	if plan.Flags&PlanHasOpaqueEarlyZ != 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ cleared when only order-0 background rect is opaque, got batches=%+v", plan.EarlyZBatches)
	}
}

func TestEarlyZGatesOutNonOverlappingAndSlivers(t *testing.T) {
	vp := image.Rect(0, 0, 400, 400) // 160,000 px (4% threshold = 6,400 px)

	// Case 1: Diagonal non-overlapping opaque cards should not pay D32S8 Early-Z overhead.
	scFlat := NewScene(nil)
	scFlat.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	scFlat.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 0, 0, 80, 80, [4]float32{}, 0, PackRGBA8(200, 40, 40, 255)),
		InlineRectPrimitive(0, 90, 90, 80, 80, [4]float32{}, 0, PackRGBA8(40, 200, 40, 255)),
		InlineRectPrimitive(0, 180, 0, 80, 80, [4]float32{}, 0, PackRGBA8(40, 40, 200, 255)),
		InlineRectPrimitive(0, 0, 180, 80, 80, [4]float32{}, 0, PackRGBA8(200, 200, 40, 255)),
	})
	if p := scFlat.Compile(vp, 1, 0); p.Flags&PlanHasOpaqueEarlyZ != 0 {
		t.Fatalf("expected non-overlapping diagonal opaque rects to skip Early-Z")
	}

	// Case 2: Background rect + small (<4%) opaque divider slivers should also skip Early-Z.
	scSliver := NewScene(nil)
	scSliver.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	scSliver.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 0, 0, 400, 400, [4]float32{}, 0, PackRGBA8(16, 20, 28, 255)),
		InlineRectPrimitive(0, 20, 100, 360, 2, [4]float32{}, 0, PackRGBA8(80, 90, 110, 255)),
		InlineRectPrimitive(0, 20, 200, 360, 2, [4]float32{}, 0, PackRGBA8(80, 90, 110, 255)),
	})
	if p := scSliver.Compile(vp, 1, 0); p.Flags&PlanHasOpaqueEarlyZ != 0 {
		t.Fatalf("expected tiny <4%% opaque dividers over background to skip Early-Z")
	}
}
