package scene

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func TestTileCachePromotionScrollAndInvalidation(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 800, 600)
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	l1, _ := sc.Layers().Alloc(LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})

	sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 0, 0, 800, 600, [4]float32{}, 0, PackRGBA8(20, 24, 34, 255)),
	})
	prims := make([]Primitive, 60)
	for i := range prims {
		prims[i] = InlineRectPrimitive(l1, float32(10+(i%10)*40), float32(10+(i/10)*40), 30, 30, [4]float32{4, 4, 4, 4}, 0, PackRGBA8(100, uint8(80+i*2), 200, 255))
	}
	cid := sc.AllocChunk(l1, 1, prims)

	// Frame 1: cold (stableCount = 1), not cached yet.
	p1 := sc.Compile(vp, 1, 0)
	if p1.Flags&PlanHasTileCache != 0 || len(p1.CachedLayers) != 0 {
		t.Fatalf("expected cold frame not cached, flags=%v len=%d", p1.Flags, len(p1.CachedLayers))
	}

	// Frame 2: steady unchanged (hits Compile fast-path), promotes to CachedLayer!
	p2 := sc.Compile(vp, 1, 0)
	if p2.Flags&PlanHasTileCache == 0 || len(p2.CachedLayers) != 1 {
		t.Fatalf("expected steady frame 2 promoted, flags=%v len=%d", p2.Flags, len(p2.CachedLayers))
	}
	if p2.CachedLayers[0].LayerID != l1 {
		t.Fatalf("expected CachedLayer LayerID=%d, got %d", l1, p2.CachedLayers[0].LayerID)
	}
	baseHash := p2.CachedLayers[0].ContentHash

	// Frame 3: pure scroll translation on layer 1 keeps ContentHash identical and stays cached.
	sc.Layers().Set(l1, LayerDesc{Transform: [6]float32{1, 0, 0, 1, 0, 24}, Opacity: 1, Flags: LayerVisible})
	p3 := sc.Compile(vp, 1, 0)
	if p3.Flags&PlanHasTileCache == 0 || len(p3.CachedLayers) != 1 {
		t.Fatalf("expected scrolled frame cached, flags=%v len=%d", p3.Flags, len(p3.CachedLayers))
	}
	if p3.CachedLayers[0].ContentHash != baseHash {
		t.Fatalf("expected scroll to preserve ContentHash: got %x want %x", p3.CachedLayers[0].ContentHash, baseHash)
	}

	// Frame 4: chunk content mutation invalidates cache immediately and updates ContentHash.
	prims[0] = InlineRectPrimitive(l1, 10, 10, 30, 30, [4]float32{4, 4, 4, 4}, 0, PackRGBA8(255, 60, 40, 255))
	sc.UpdateChunk(cid, prims)
	p4 := sc.Compile(vp, 1, 0)
	if p4.Flags&PlanHasTileCache != 0 {
		t.Fatalf("expected mutated frame to invalidate tile cache immediately")
	}

	// Frame 5: steady again re-promotes with a NEW ContentHash.
	p5 := sc.Compile(vp, 1, 0)
	if p5.Flags&PlanHasTileCache == 0 || len(p5.CachedLayers) != 1 {
		t.Fatalf("expected re-promotion on frame 5, flags=%v len=%d", p5.Flags, len(p5.CachedLayers))
	}
	if p5.CachedLayers[0].ContentHash == baseHash {
		t.Fatalf("expected mutated ContentHash to differ from %x", baseHash)
	}

	// Disqualify if rounded clip is enabled on layer 1.
	sc.Layers().Set(l1, LayerDesc{
		Transform:  IdentityTransform(),
		Opacity:    1,
		Flags:      LayerVisible | LayerClipRounded,
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 400, H: 400},
		ClipRadii:  [4]float32{12, 12, 12, 12},
	})
	_ = sc.Compile(vp, 1, 0)
	p6 := sc.Compile(vp, 1, 0)
	if p6.Flags&PlanHasTileCache != 0 {
		t.Fatalf("expected ClipRounded layer not to use tile cache")
	}
}

func TestTileCacheBlurOverlayAndClipScrollInvariant(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 800, 600)
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	lList, _ := sc.Layers().Alloc(LayerDesc{
		Transform:  IdentityTransform(),
		Opacity:    1,
		Flags:      LayerVisible | LayerClipRect,
		ClipBounds: geom.RectF{X: 0, Y: 60, W: 800, H: 540},
	})
	lHud, _ := sc.Layers().Alloc(LayerDesc{
		Transform: IdentityTransform(),
		Opacity:   1,
		Flags:     LayerVisible,
	})

	sc.AllocChunk(0, 0, []Primitive{
		InlineRectPrimitive(0, 0, 0, 800, 600, [4]float32{}, 0, PackRGBA8(14, 18, 28, 255)),
	})
	// Tall scrollable content spanning y = 0..1100 across chunks so ClipBounds boundary shifts every scroll.
	for row := range 12 {
		prims := make([]Primitive, 6)
		yBase := float32(row * 90)
		for col := range 6 {
			prims[col] = InlineRectPrimitive(lList, float32(40+col*120), yBase, 100, 72, [4]float32{6, 6, 6, 6}, 0, PackRGBA8(40+uint8(row*12), 110, 210, 255))
		}
		sc.AllocChunk(lList, int32(row+1), prims)
	}
	sc.AllocChunk(lHud, 100, []Primitive{
		BackdropBlurPrimitive(lHud, 0, 0, 800, 56, [4]float32{}, 12),
		InlineRectPrimitive(lHud, 0, 0, 800, 56, [4]float32{}, 0, PackRGBA8(20, 24, 40, 180)),
	})

	_ = sc.Compile(vp, 1, 0)
	p2 := sc.Compile(vp, 1, 0)
	if p2.Flags&PlanHasTileCache == 0 || p2.Flags&PlanHasBlur == 0 {
		t.Fatalf("expected PlanHasTileCache and PlanHasBlur coexistent, flags=%v", p2.Flags)
	}
	if len(p2.CachedLayers) != 1 || p2.CachedLayers[0].LayerID != lList {
		t.Fatalf("expected lList tile-cached, got %+v", p2.CachedLayers)
	}
	baseHash := p2.CachedLayers[0].ContentHash

	// Scroll across ClipBounds chunk boundaries and 512px tile boundary: ContentHash must remain invariant!
	for _, dy := range []float32{-80, -200, -450} {
		sc.Layers().Set(lList, LayerDesc{
			Transform:  [6]float32{1, 0, 0, 1, 0, dy},
			Opacity:    1,
			Flags:      LayerVisible | LayerClipRect,
			ClipBounds: geom.RectF{X: 0, Y: 60, W: 800, H: 540},
		})
		ps := sc.Compile(vp, 1, 0)
		if ps.Flags&PlanHasTileCache == 0 || len(ps.CachedLayers) != 1 {
			t.Fatalf("dy=%v dropped tile cache, flags=%v cached=%+v", dy, ps.Flags, ps.CachedLayers)
		}
		if ps.CachedLayers[0].ContentHash != baseHash {
			t.Fatalf("dy=%v mutated ContentHash: got %x want %x", dy, ps.CachedLayers[0].ContentHash, baseHash)
		}
	}
}

func TestTileCacheSnapTextTransitionAndLayerGrowth(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 800, 600)
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	lList, _ := sc.Layers().Alloc(LayerDesc{
		Transform:  [6]float32{1, 0, 0, 1, 0, -48},
		Opacity:    1,
		Flags:      LayerVisible | LayerClipRect | LayerInMotion | LayerSnapOnSettle,
		ClipBounds: geom.RectF{X: 0, Y: 48, W: 800, H: 552},
	})
	prims := make([]Primitive, 60)
	for i := range prims {
		p := GlyphPrimitive(lList, AtlasMask, 0, 36, float32(16+i*24)+0.1, 8, 12, 0, 0, 8, 12, PrimFlagSnapText|PrimFlagInlineColor, 0)
		p.InlineColor = PackRGBA8(226, 232, 240, 255)
		prims[i] = p
	}
	sc.AllocChunk(lList, 1, prims)

	_ = sc.Compile(vp, 2, 0)
	pMotion := sc.Compile(vp, 2, 0)
	if pMotion.Flags&PlanHasTileCache == 0 || len(pMotion.CachedLayers) != 1 {
		t.Fatalf("expected motion frame cached, flags=%v", pMotion.Flags)
	}
	motionHash := pMotion.CachedLayers[0].ContentHash

	// Growing LayerTable with a transient modal layer must preserve lList's stability count.
	modalIDs := make([]LayerID, 12)
	for i := range modalIDs {
		id, _ := sc.Layers().Alloc(LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
		modalIDs[i] = id
	}
	pModal := sc.Compile(vp, 2, 0)
	if pModal.Flags&PlanHasTileCache == 0 || len(pModal.CachedLayers) != 1 || pModal.CachedLayers[0].LayerID != lList {
		t.Fatalf("expected layer table growth to preserve lList cache, flags=%v cached=%+v", pModal.Flags, pModal.CachedLayers)
	}
	for _, id := range modalIDs {
		sc.Layers().Free(id)
	}

	// Clearing LayerInMotion enables LayerGPUFlagSnapText, which must invalidate the old
	// motion tiles immediately on the transition frame and settle with a distinct ContentHash.
	sc.Layers().Set(lList, LayerDesc{
		Transform:  [6]float32{1, 0, 0, 1, 0, 48},
		Opacity:    1,
		Flags:      LayerVisible | LayerClipRect | LayerSnapOnSettle,
		ClipBounds: geom.RectF{X: 0, Y: 48, W: 800, H: 552},
	})
	pTransition := sc.Compile(vp, 2, 0)
	if pTransition.Flags&PlanHasTileCache != 0 {
		t.Fatalf("expected SnapText transition frame not to reuse stale un-snapped tiles, flags=%v", pTransition.Flags)
	}
	if pTransition.Stats.TileCacheMisses == 0 {
		t.Fatalf("expected TileCacheMisses >= 1 on warmup transition frame, got %+v", pTransition.Stats)
	}
	pSettled := sc.Compile(vp, 2, 0)
	if pSettled.Flags&PlanHasTileCache == 0 || len(pSettled.CachedLayers) != 1 || pSettled.Stats.TileCacheHits == 0 {
		t.Fatalf("expected settled frame cached with TileCacheHits>=1, flags=%v stats=%+v", pSettled.Flags, pSettled.Stats)
	}
	settledHash := pSettled.CachedLayers[0].ContentHash
	if settledHash == motionHash {
		t.Fatalf("expected LayerGPUFlagSnapText transition to change ContentHash (%x)", settledHash)
	}

	// Integer pixel scroll while settled must preserve settledHash.
	sc.Layers().Set(lList, LayerDesc{
		Transform:  [6]float32{1, 0, 0, 1, 0, -12},
		Opacity:    1,
		Flags:      LayerVisible | LayerClipRect | LayerSnapOnSettle,
		ClipBounds: geom.RectF{X: 0, Y: 48, W: 800, H: 552},
	})
	pIntScroll := sc.Compile(vp, 2, 0)
	if pIntScroll.Flags&PlanHasTileCache == 0 || pIntScroll.CachedLayers[0].ContentHash != settledHash {
		t.Fatalf("expected integer settled scroll to preserve ContentHash %x, got %x (flags=%v)",
			settledHash, pIntScroll.CachedLayers[0].ContentHash, pIntScroll.Flags)
	}
}

func TestTileCacheThrashHysteresis(t *testing.T) {
	t.Parallel()
	sc := NewScene(nil)
	sc.Layers().Set(0, LayerDesc{Transform: IdentityTransform(), Opacity: 1, Flags: LayerVisible})
	lList, _ := sc.Layers().Alloc(LayerDesc{
		Parent:     0,
		Transform:  IdentityTransform(),
		Opacity:    1,
		Flags:      LayerVisible | LayerClipRect,
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 800, H: 600},
	})
	prims := make([]Primitive, 64)
	for i := range prims {
		prims[i] = InlineRectPrimitive(lList, 10, float32(i*8), 300, 6, [4]float32{}, 0, PackRGBA8(120, 140, 180, 255))
	}
	c0 := sc.AllocChunk(lList, 0, prims)
	vp := image.Rect(0, 0, 800, 600)

	// Simulate frequent content mutations (every 4 frames), which should raise minStable after 3 churn cycles.
	for cycle := range 4 {
		sc.PatchPrimitive(c0, 0, InlineRectPrimitive(lList, 10, 0, 300, 6, [4]float32{}, 0, PackRGBA8(uint8(100+cycle), 140, 180, 255)))
		pMut := sc.Compile(vp, 1, 0)
		if pMut.Flags&PlanHasTileCache != 0 {
			t.Fatalf("cycle %d: did not expect immediate promotion on mutating frame", cycle)
		}
		p2 := sc.Compile(vp, 1, 0)
		if cycle < 2 && p2.Flags&PlanHasTileCache == 0 {
			t.Fatalf("cycle %d: expected early promotion on frame 2 before thrash hysteresis", cycle)
		}
		if cycle == 3 && p2.Flags&PlanHasTileCache != 0 {
			t.Fatalf("cycle %d: expected thrash hysteresis to suppress 2-frame promotion", cycle)
		}
		_ = sc.Compile(vp, 1, 0)
	}

	// Once settled for 16 consecutive frames without mutation, promotion must resume cleanly.
	var last *FramePlan
	for range 16 {
		last = sc.Compile(vp, 1, 0)
	}
	if last.Flags&PlanHasTileCache == 0 || len(last.CachedLayers) != 1 {
		t.Fatalf("expected re-promotion after 16 stable frames, flags=%v cached=%d", last.Flags, len(last.CachedLayers))
	}
}
