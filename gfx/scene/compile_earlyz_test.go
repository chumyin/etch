package scene

import (
	"image"
	"testing"
)

func TestEarlyZPartitionAndEligibility(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestEarlyZDoesNotMergeAcrossPaintOrderGap(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 200, 200)

	t.Run("translucent_across_intervening_opaque", func(t *testing.T) {
		sc := NewScene(nil)
		sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
		pInk, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{0.9, 0.9, 0.9, 1}})

		// Background at zOrder=0.
		sc.AllocChunk(0, 0, []Primitive{
			InlineRectPrimitive(0, 0, 0, 200, 200, [4]float32{}, 0, PackRGBA8(27, 27, 25, 255)),
		})
		// Two slab-contiguous glyph chunks (e.g. "Computed" then "Props").
		glyph := func(x, y float32) Primitive {
			return GlyphPrimitive(0, AtlasMask, 0, x, y, 8, 12, 0, 0, 8, 12, PrimFlagSnapText, pInk)
		}
		sc.AllocChunk(0, 10, []Primitive{glyph(10, 10), glyph(20, 10), glyph(30, 10), glyph(40, 10)})
		propsChunk := sc.AllocChunk(0, 20, []Primitive{glyph(10, 40), glyph(20, 40), glyph(30, 40), glyph(40, 40)})
		// Dynamically allocated sharp opaque hover rect inserted between zOrder 10 and 20 (>=4% vp area = 1600px).
		sc.AllocChunk(0, 15, []Primitive{
			InlineRectPrimitive(0, 8, 36, 80, 24, [4]float32{}, 0, PackRGBA8(40, 40, 38, 255)),
		})

		plan := sc.Compile(vp, 1, 0)
		if plan.Flags&PlanHasOpaqueEarlyZ == 0 {
			t.Fatalf("expected PlanHasOpaqueEarlyZ set, flags=%v", plan.Flags)
		}
		propsStart := sc.slab.slotFor(propsChunk).start

		var hoverOrd uint32
		foundHover := false
		var propsOrd uint32
		foundProps := false
		for bi, b := range plan.EarlyZBatches {
			if b.Flags&BatchFlagOpaque != 0 && b.Range.Count == 1 && plan.EarlyZOrders[bi] == 5 {
				hoverOrd = plan.EarlyZOrders[bi]
				foundHover = true
			}
			if b.Shader == ShaderGlyphMask && b.Range.Start == propsStart && b.Range.Count == 4 {
				propsOrd = plan.EarlyZOrders[bi]
				foundProps = true
			}
		}
		if !foundHover {
			t.Fatalf("expected opaque hover batch at order 5 in EarlyZBatches=%+v orders=%v", plan.EarlyZBatches, plan.EarlyZOrders)
		}
		if !foundProps {
			t.Fatalf("expected Props glyph chunk at slab start %d count 4 not to merge across paint-order gap; batches=%+v orders=%v",
				propsStart, plan.EarlyZBatches, plan.EarlyZOrders)
		}
		if propsOrd <= hoverOrd {
			t.Fatalf("Props glyph Early-Z order=%d must be strictly > hover rect order=%d", propsOrd, hoverOrd)
		}
	})

	t.Run("opaque_across_intervening_translucent", func(t *testing.T) {
		sc := NewScene(nil)
		sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})

		// Background at zOrder=0.
		sc.AllocChunk(0, 0, []Primitive{
			InlineRectPrimitive(0, 0, 0, 200, 200, [4]float32{}, 0, PackRGBA8(20, 20, 24, 255)),
		})
		// Two slab-contiguous opaque chunks.
		sc.AllocChunk(0, 10, []Primitive{
			InlineRectPrimitive(0, 10, 10, 60, 40, [4]float32{}, 0, PackRGBA8(100, 40, 40, 255)),
		})
		c2 := sc.AllocChunk(0, 20, []Primitive{
			InlineRectPrimitive(0, 20, 20, 60, 40, [4]float32{}, 0, PackRGBA8(40, 100, 40, 255)),
		})
		// Dynamically allocated rounded (translucent) rect between zOrder 10 and 20.
		sc.AllocChunk(0, 15, []Primitive{
			InlineRectPrimitive(0, 15, 15, 60, 40, [4]float32{6, 6, 6, 6}, 0, PackRGBA8(40, 40, 180, 255)),
		})

		plan := sc.Compile(vp, 1, 0)
		if plan.Flags&PlanHasOpaqueEarlyZ == 0 {
			t.Fatalf("expected PlanHasOpaqueEarlyZ set, flags=%v", plan.Flags)
		}
		c2Start := sc.slab.slotFor(c2).start

		opaqueCount := 0
		var c2Ord uint32
		foundC2 := false
		for bi, b := range plan.EarlyZBatches {
			if b.Flags&BatchFlagOpaque != 0 {
				opaqueCount++
				if b.Range.Start == c2Start && b.Range.Count == 1 {
					c2Ord = plan.EarlyZOrders[bi]
					foundC2 = true
				}
			}
		}
		if opaqueCount < 3 || !foundC2 || c2Ord != 3 {
			t.Fatalf("expected 3 separate opaque batches with zOrder=20 at order 3, got count=%d foundC2=%v ord=%d batches=%+v orders=%v",
				opaqueCount, foundC2, c2Ord, plan.EarlyZBatches, plan.EarlyZOrders)
		}
	})
}

func TestEarlyZPassGraphNonUsefulSegmentPreservesPainterOrder(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 200, 200) // 40,000 px (4% = 1,600 px)
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	lPass, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Transform: IdentityTransform(), Opacity: 0.6, ZOrder: 5, Flags: LayerVisible})
	sc.Layers().SetBlend(lPass, BlendMultiply)
	lTop, _ := sc.Layers().Alloc(LayerDesc{Parent: 0, Transform: IdentityTransform(), Opacity: 1, ZOrder: 10, Flags: LayerVisible})
	pInk, _ := sc.Params().Alloc(ParamEntry{Color: [4]float32{1, 1, 1, 1}})

	// Op 0 (layer 0, ZOrder 0): large overlapping opaque rects (>= 4%) -> usefulOpaque=true.
	sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 0, 0, 200, 200, [4]float32{}, 0, PackRGBA8(16, 16, 20, 255)),
		InlineRectPrimitive(0, 10, 10, 120, 100, [4]float32{}, 0, PackRGBA8(40, 60, 90, 255)),
	})
	// Child pass (ZOrder 5) splits root pass into Op0 (draw) -> Op1 (composite) -> Op2 (draw).
	sc.AllocChunk(lPass, 5, []Primitive{
		InlineRectPrimitive(lPass, 140, 10, 40, 40, [4]float32{}, 0, PackRGBA8(90, 40, 60, 255)),
	})
	// Op 2 (lTop, ZOrder 10): tiny (<4% viewport) rects + glyph -> !usefulOpaque with alwaysEmit=true.
	// Must keep original ascending painter order (10 -> 11 -> 12), NOT reversed.
	sc.AllocChunk(lTop, 10, []Primitive{
		InlineRectPrimitive(lTop, 10, 150, 20, 20, [4]float32{}, 0, PackRGBA8(200, 50, 50, 255)),
	})
	sc.AllocChunk(lTop, 11, []Primitive{
		GlyphPrimitive(lTop, AtlasMask, 0, 12, 152, 8, 12, 0, 0, 8, 12, PrimFlagSnapText, pInk),
	})
	sc.AllocChunk(lTop, 12, []Primitive{
		InlineRectPrimitive(lTop, 10, 150, 20, 20, [4]float32{}, 0, PackRGBA8(50, 50, 200, 255)),
	})

	plan := sc.Compile(vp, 1, 0)
	if plan.Flags&PlanHasOpaqueEarlyZ == 0 || plan.Flags&PlanHasPasses == 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ and PlanHasPasses set, flags=%v", plan.Flags)
	}
	rootPass := plan.Passes[len(plan.Passes)-1]
	ops := rootPass.Ops(plan)
	if len(ops) < 3 {
		t.Fatalf("expected >= 3 ops in root pass (draw, composite, draw), got %d", len(ops))
	}
	op2 := ops[len(ops)-1]
	if op2.EarlyZCount < 3 {
		t.Fatalf("expected >= 3 EarlyZ batches in op2, got %d", op2.EarlyZCount)
	}
	seg := plan.EarlyZBatches[op2.EarlyZStart : op2.EarlyZStart+op2.EarlyZCount]
	segOrd := plan.EarlyZOrders[op2.EarlyZStart : op2.EarlyZStart+op2.EarlyZCount]
	for i := range seg {
		if seg[i].Flags&BatchFlagOpaque != 0 {
			t.Fatalf("expected non-useful segment batch %d to have BatchFlagOpaque cleared, got %+v", i, seg[i])
		}
		if i > 0 && segOrd[i] <= segOrd[i-1] {
			t.Fatalf("expected non-useful segment to preserve ascending painter order, got orders=%v batches=%+v", segOrd, seg)
		}
	}
}

func TestEarlyZSkipsRebuildWithoutOpaqueCandidates(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 400, 400)
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	lMove, _ := sc.Layers().Alloc(LayerDesc{
		Parent: 0, Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible,
	})

	// 1 opaque background rect + rounded cards (radius > 0 -> not opaque early-Z candidates).
	sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 0, 0, 400, 400, [4]float32{}, 0, PackRGBA8(11, 17, 32, 255)),
	})
	sc.AllocChunk(lMove, 1, []Primitive{
		InlineRectPrimitive(lMove, 10, 10, 140, 80, [4]float32{10, 10, 10, 10}, 0, PackRGBA8(22, 32, 51, 255)),
		InlineRectPrimitive(lMove, 160, 10, 140, 80, [4]float32{10, 10, 10, 10}, 0, PackRGBA8(22, 32, 51, 255)),
	})

	p0 := sc.Compile(vp, 1, 0)
	if p0.Flags&PlanHasOpaqueEarlyZ != 0 {
		t.Fatalf("expected no early-Z for single background + rounded cards")
	}
	if p0.Stats.EarlyZSkipReason == "" {
		t.Fatalf("expected non-empty EarlyZSkipReason when EarlyZ inactive")
	}

	// Mutating layer transform should not rebuild EarlyZ or Indirect groups when no opaque candidates exist.
	sc.Layers().SetTransform(lMove, Transform2D{1.25, 0, 0, 1.25, 24, 12})
	p1 := sc.Compile(vp, 1, 1)
	if p1.IndirectDirty {
		t.Fatalf("expected IndirectDirty=false when no opaque early-Z candidates exist")
	}
	if p1.Flags&PlanHasOpaqueEarlyZ != 0 {
		t.Fatalf("expected PlanHasOpaqueEarlyZ to remain unset")
	}
	if len(p1.Batches) != len(p0.Batches) {
		t.Fatalf("expected identical batches after transform-only move, got %d vs %d", len(p1.Batches), len(p0.Batches))
	}

	// Now add unrounded opaque rect overlapping background (>= 4% viewport) -> Early-Z must activate.
	sc.AllocChunk(lMove, 2, []Primitive{
		InlineRectPrimitive(lMove, 0, 0, 200, 200, [4]float32{}, 0, PackRGBA8(40, 60, 90, 255)),
	})
	p2 := sc.Compile(vp, 1, 2)
	if p2.Flags&PlanHasOpaqueEarlyZ == 0 || p2.Stats.EarlyZSkipReason != "" {
		t.Fatalf("expected PlanHasOpaqueEarlyZ set and empty EarlyZSkipReason after adding opaque occluder, skip=%q", p2.Stats.EarlyZSkipReason)
	}
}
