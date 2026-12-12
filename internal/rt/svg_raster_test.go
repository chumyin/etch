package rt_test

import (
	"sync"
	"testing"

	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/internal/rt"
)

func TestRasterizeSVG(t *testing.T) {
	t.Parallel()
	if got := rt.RasterizeSVG(nil, 32, 2, svg.DrawOptions{}); got != nil {
		t.Fatalf("RasterizeSVG(nil) = %v, want nil", got)
	}
	doc := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect x="1" y="1" width="5" height="5" fill="currentColor"/></svg>`))
	if got := rt.RasterizeSVG(doc, 0, 2, svg.DrawOptions{}); got != nil {
		t.Fatalf("RasterizeSVG(px=0) = %v, want nil", got)
	}

	// Solid fill + resize across pixel sizes with zero bleed.
	img16 := rt.RasterizeSVG(doc, 16, 1, svg.DrawOptions{CurrentColor: [4]float32{0.2, 0.4, 0.8, 1}})
	if img16 == nil || img16.Bounds().Dx() != 16 || img16.Bounds().Dy() != 16 {
		t.Fatalf("img16 bounds = %v, want 16x16", img16)
	}
	if px := img16.NRGBAAt(3, 3); px.A < 240 || px.B < 180 {
		t.Fatalf("img16 (3,3) = %+v, want opaque blue", px)
	}
	if px := img16.NRGBAAt(12, 12); px.A != 0 {
		t.Fatalf("img16 (12,12) = %+v, want transparent", px)
	}

	// Gradient SVG + different size/scale.
	gradDoc := svg.MustParse([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stop-color="#ff0000"/><stop offset="1" stop-color="#00ff00"/></linearGradient></defs><rect x="8" y="8" width="6" height="6" fill="url(#g)"/></svg>`))
	img32 := rt.RasterizeSVG(gradDoc, 32, 2, svg.DrawOptions{})
	if img32 == nil || img32.Bounds().Dx() != 32 || img32.Bounds().Dy() != 32 {
		t.Fatalf("img32 bounds = %v, want 32x32", img32)
	}
	if px := img32.NRGBAAt(5, 5); px.A != 0 {
		t.Fatalf("img32 (5,5) = %+v, want transparent (zero bleed from previous rasterization)", px)
	}
	if px := img32.NRGBAAt(22, 22); px.A < 240 {
		t.Fatalf("img32 (22,22) = %+v, want opaque gradient pixel", px)
	}

	// Concurrent calls across sizes.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				_ = rt.RasterizeSVG(doc, 32, 2, svg.DrawOptions{})
			} else {
				_ = rt.RasterizeSVG(gradDoc, 24, 1.5, svg.DrawOptions{})
			}
		}(i)
	}
	wg.Wait()
}
