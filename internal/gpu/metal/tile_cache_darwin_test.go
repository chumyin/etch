//go:build darwin

package metal

import (
	"math"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func buildTileCacheTestScene(scrollY float32, dirtyRow int) (*scene.GPUScene, []byte) {
	const W, H = 800, 600
	const numRows = 80
	sc := &scene.GPUScene{
		SnapGen:      1,
		StoreVersion: 1,
		LayoutWidth:  W,
		LayoutHeight: H,
		Scale:        1,
		ClearColor:   [4]float32{0.05, 0.07, 0.12, 1},
	}
	sc.Params = append(sc.Params, scene.ParamEntry{})
	sc.Transforms = append(sc.Transforms,
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, 0}, 1, false),
		scene.TransformGPUFrom2D(scene.Transform2D{1, 0, 0, 1, 0, -scrollY}, 1, true),
	)
	sc.Clips = append(sc.Clips, scene.ClipNode{
		Rect:      [4]float32{20, 40, 600, 500},
		ParentIdx: scene.ClipNone,
		Flags:     uint32(scene.ClipFlagAxisRect),
	})

	// Root chrome before scroll container.
	sc.Items = append(sc.Items, scene.Item{
		Geom:   [4]float32{0, 0, W, H},
		Color0: [4]float32{0.05, 0.07, 0.12, 1},
		Kind:   scene.PackItemKind(scene.KindRect, 0, 0),
		ClipIdx: scene.ClipNone,
		XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
	})
	sc.Bounds = append(sc.Bounds, scene.CullBounds{LX0: 0, LY0: 0, LX1: W, LY1: H, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect)})

	itemStart := uint32(len(sc.Items))
	for i := range numRows {
		y := float32(40 + i*28)
		col := [4]float32{0.12 + float32(i%5)*0.05, 0.25, 0.45, 1}
		if i == dirtyRow {
			col = [4]float32{0.95, 0.25, 0.15, 1}
		}
		sc.Items = append(sc.Items, scene.Item{
			Geom:    [4]float32{28, y, 580, 22},
			Color0:  col,
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			ClipIdx: 0,
			Extra0:  4,
			XFFlags: scene.PackXFFlags(1, 0),
		})
		sc.Bounds = append(sc.Bounds, scene.CullBounds{
			LX0: 28, LY0: y, LX1: 608, LY1: y + 22,
			XFFlags: scene.PackXFFlags(1, 0),
		})
	}
	itemCount := uint32(len(sc.Items)) - itemStart

	// Overlay chrome after scroll container (must stay above scroll tiles).
	sc.Items = append(sc.Items, scene.Item{
		Geom:    [4]float32{16, 8, 608, 28},
		Color0:  [4]float32{0.2, 0.6, 0.9, 1},
		Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
		ClipIdx: scene.ClipNone,
		XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect),
	})
	sc.Bounds = append(sc.Bounds, scene.CullBounds{LX0: 16, LY0: 8, LX1: 624, LY1: 36, XFFlags: scene.PackXFFlags(0, scene.FlagOpaqueRect)})
	sc.Spans = append(sc.Spans, scene.SpanDesc{FirstItem: 0, ItemCount: uint32(len(sc.Items)), LayerOpIdx: -1, DepthBiasPassA: true, Bounds: geom.RectF{W: W, H: H}})

	sc.CachedLayers = []scene.CachedLayerDesc{{
		LayerID:      42,
		XFIdx:        1,
		ClipIdx:      0,
		ItemStart:    itemStart,
		ItemCount:    itemCount,
		ViewportRect: geom.RectF{X: 20, Y: 40, W: 600, H: 500},
		ContentW:     600,
		ContentH:     float32(numRows * 28),
		ScrollY:      scrollY,
	}}
	return sc, make([]byte, W*H*4)
}

func TestScrollTileCacheEquivalenceInvalidationAndResidency(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Metal offscreen scroll tile cache test under -short")
	}
	const W, H = 800, 600
	rCached, err := NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer cached: %v", err)
	}
	defer rCached.Destroy()
	rDirect, err := NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer direct: %v", err)
	}
	defer rDirect.Destroy()

	var comp gpu.RDGCompiler
	var planC, planD gpu.RDGPlan

	renderFrame := func(r *Renderer, pl *gpu.RDGPlan, sc *scene.GPUScene, buf []byte) {
		r.needFullFrame = true
		comp.Compile(sc, r.Caps(), scene.CullCPU, geom.RectF{W: W, H: H}, pl)
		if _, err := r.Render(sc, pl, gpu.Resources{}); err != nil {
			t.Fatalf("Render: %v", err)
		}
		if _, _, _, ok := r.Readback(buf); !ok {
			t.Fatal("Readback failed")
		}
	}

	// Scroll across 5 steps so tile cache activates (scrollFrames >= 2) and hits cache.
	scrolls := []float32{0, 10, 20, 40, 80}
	for i, sy := range scrolls {
		scC, bufC := buildTileCacheTestScene(sy, -1)
		scD, bufD := buildTileCacheTestScene(sy, -1)
		scD.CachedLayers = nil

		renderFrame(rCached, &planC, scC, bufC)
		renderFrame(rDirect, &planD, scD, bufD)

		var maxDiff int
		diffCount := 0
		for p := 0; p < len(bufC); p += 4 {
			for c := range 4 {
				d := int(math.Abs(float64(int(bufC[p+c]) - int(bufD[p+c]))))
				if d > 1 {
					diffCount++
				}
				if d > maxDiff {
					maxDiff = d
				}
			}
		}
		if diffCount > 0 {
			t.Fatalf("step %d (scrollY=%.0f): tile-cached pixels differ > 1 LSB: diffs=%d maxDelta=%d", i, sy, diffCount, maxDiff)
		}
	}

	hits, misses, activeTiles := rCached.tiles.stats()
	if misses == 0 || hits == 0 || activeTiles == 0 {
		t.Fatalf("expected active tile cache hits+misses, got hits=%d misses=%d active=%d", hits, misses, activeTiles)
	}

	// Partial dirty invalidation: mutate row 3 only -> should invalidate only overlapping tile(s).
	hitsBefore, missesBefore, _ := rCached.tiles.stats()
	scPatch, bufPatch := buildTileCacheTestScene(80, 3)
	scPatch.StoreVersion = 2
	scPatch.CachedLayers[0].TileDirty = true
	scPatch.CachedLayers[0].DirtyRects = []geom.RectF{{X: 28, Y: 40 + 3*28 - 80, W: 580, H: 22}}
	scDirectPatch, bufDirectPatch := buildTileCacheTestScene(80, 3)
	scDirectPatch.CachedLayers = nil
	renderFrame(rCached, &planC, scPatch, bufPatch)
	renderFrame(rDirect, &planD, scDirectPatch, bufDirectPatch)
	for p := range bufPatch {
		if d := int(math.Abs(float64(int(bufPatch[p]) - int(bufDirectPatch[p])))); d > 1 {
			t.Fatalf("partial invalidation pixel mismatch at byte %d: got=%d want=%d", p, bufPatch[p], bufDirectPatch[p])
		}
	}
	hitsAfter, missesAfter, _ := rCached.tiles.stats()
	if hitsAfter <= hitsBefore || missesAfter-missesBefore > 2 {
		t.Fatalf("expected partial tile invalidation to hit unchanged tiles: hits +%d, misses +%d", hitsAfter-hitsBefore, missesAfter-missesBefore)
	}

	// Residency: Tier1A -> volatile (tiles kept), Hidden -> purged (activeTiles == 0).
	rCached.SetResidency(driver.ResidencyTier1A)
	if _, _, cnt := rCached.tiles.stats(); cnt == 0 {
		t.Fatal("ResidencyTier1A unexpectedly purged tiles early")
	}
	rCached.SetResidency(driver.ResidencyHidden)
	if _, _, cnt := rCached.tiles.stats(); cnt != 0 {
		t.Fatalf("ResidencyHidden expected 0 active tiles, got %d", cnt)
	}
}
