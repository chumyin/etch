package gpu

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestResolveActiveDirtyRects(t *testing.T) {
	t.Run("merge_overlapping_fractional_and_transitive", func(t *testing.T) {
		sc := &scene.GPUScene{
			DirtyRects: []geom.RectF{
				{X: 10.2, Y: 10.2, W: 10, H: 10}, // [20, 20]-[41, 41] at 2x
				{X: 25.0, Y: 10.0, W: 10, H: 10}, // [50, 20]-[70, 40] at 2x
				{X: 18.0, Y: 12.0, W: 10, H: 10}, // [36, 24]-[56, 44] bridges both!
				{X: 200, Y: 200, W: 10, H: 10},   // disjoint [400, 400]-[420, 420]
			},
		}
		dip, px, ok := ResolveActiveDirtyRects(sc, 500, 500, 2, 1000, 1000, nil, nil)
		if !ok {
			t.Fatal("expected partial dirty=true")
		}
		if len(px) != 2 || len(dip) != 2 {
			t.Fatalf("expected 2 disjoint rects, got px=%v dip=%v", px, dip)
		}
		if px[0] != image.Rect(20, 20, 70, 44) || px[1] != image.Rect(400, 400, 420, 420) {
			t.Fatalf("unexpected merged pixel rects: %v", px)
		}
	})

	t.Run("layerop_expansion_and_blur_pad", func(t *testing.T) {
		sc := &scene.GPUScene{
			DirtyRects: []geom.RectF{{X: 40, Y: 40, W: 10, H: 10}},
			LayerOps: []scene.LayerOp{
				{Kind: scene.LayerOpBackdrop, Bounds: geom.RectF{X: 45, Y: 45, W: 20, H: 20}, BlurRadius: 4}, // pad = 12 => [33,33]-[77,77]
			},
		}
		dip, px, ok := ResolveActiveDirtyRects(sc, 200, 200, 1, 200, 200, nil, nil)
		if !ok || len(px) != 1 || len(dip) != 1 {
			t.Fatalf("expected 1 expanded rect, got ok=%v px=%v", ok, px)
		}
		if px[0] != image.Rect(33, 33, 77, 77) {
			t.Fatalf("got %v, want (33,33)-(77,77)", px[0])
		}
	})

	t.Run("cascading_layerop_fixpoint", func(t *testing.T) {
		// LayerOps[0] does not overlap the initial dirty rect [80,80]-[90,90],
		// while LayerOps[1] overlaps it and expands into LayerOps[0] [10,10]-[40,40].
		sc := &scene.GPUScene{
			DirtyRects: []geom.RectF{{X: 80, Y: 80, W: 10, H: 10}},
			LayerOps: []scene.LayerOp{
				{Kind: scene.LayerOpBackdrop, Bounds: geom.RectF{X: 10, Y: 10, W: 30, H: 30}},
				{Kind: scene.LayerOpBackdrop, Bounds: geom.RectF{X: 35, Y: 35, W: 50, H: 50}},
			},
		}
		dip, px, ok := ResolveActiveDirtyRects(sc, 300, 300, 1, 300, 300, nil, nil)
		if !ok || len(px) != 1 || len(dip) != 1 {
			t.Fatalf("expected 1 cascaded rect, got ok=%v px=%v dip=%v", ok, px, dip)
		}
		if want := image.Rect(10, 10, 90, 90); px[0] != want {
			t.Fatalf("got %v, want %v", px[0], want)
		}
	})

	t.Run("non_export_only_forces_full_frame", func(t *testing.T) {
		sc := &scene.GPUScene{
			DirtyRects: []geom.RectF{{X: 10, Y: 10, W: 10, H: 10}},
			LayerOps:   []scene.LayerOp{{Kind: scene.LayerOpExport, ExportOnly: false}},
		}
		dip, px, ok := ResolveActiveDirtyRects(sc, 200, 200, 1, 200, 200, nil, nil)
		if ok || len(dip) != 0 || len(px) != 0 {
			t.Fatalf("expected full frame fallback, got ok=%v dip=%v px=%v", ok, dip, px)
		}
	})

	t.Run("area_threshold_55pct_forces_full_frame", func(t *testing.T) {
		sc := &scene.GPUScene{
			DirtyRects: []geom.RectF{{X: 0, Y: 0, W: 100, H: 55}},
		}
		dip, px, ok := ResolveActiveDirtyRects(sc, 100, 100, 1, 100, 100, nil, nil)
		if ok || len(dip) != 0 || len(px) != 0 {
			t.Fatalf("expected full frame at 55%% area, got ok=%v dip=%v px=%v", ok, dip, px)
		}
	})

	t.Run("zero_alloc_reuse", func(t *testing.T) {
		sc := &scene.GPUScene{
			DirtyRects: []geom.RectF{
				{X: 10, Y: 10, W: 20, H: 20},
				{X: 25, Y: 15, W: 20, H: 20},
			},
			LayerOps: []scene.LayerOp{
				{Kind: scene.LayerOpBackdrop, Bounds: geom.RectF{X: 100, Y: 100, W: 10, H: 10}, BlurRadius: 2},
			},
		}
		dipBuf := make([]geom.RectF, 0, 8)
		pxBuf := make([]image.Rectangle, 0, 8)
		allocs := testing.AllocsPerRun(100, func() {
			var ok bool
			dipBuf, pxBuf, ok = ResolveActiveDirtyRects(sc, 400, 400, 2, 800, 800, dipBuf, pxBuf)
			if !ok || len(pxBuf) != 1 {
				t.Fatal("unexpected result")
			}
		})
		if allocs != 0 {
			t.Fatalf("expected 0 allocs, got %v", allocs)
		}
	})
}
