package scene

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
)

func TestTileCachePromotionScrollAndInvalidation(t *testing.T) {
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
