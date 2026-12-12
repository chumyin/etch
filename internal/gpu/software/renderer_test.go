package software

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

func buildStripedProgressiveBackdropScene(w, h int, layerRect geom.RectF, blurRadius float32, progDir [2]float32, startFrac float32, withLayerOp bool) *scene.GPUScene {
	sc := makeTestScene(w, h, 1)
	// High-contrast alternating 4px vertical white/black stripes across the full canvas.
	const stripeW = 4
	for x := 0; x < w; x += stripeW {
		c := float32(0)
		if (x/stripeW)%2 == 0 {
			c = 1
		}
		sc.Items = append(sc.Items, scene.Item{
			Geom:    [4]float32{float32(x), 0, stripeW, float32(h)},
			Color0:  [4]float32{c, c, c, 1},
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			ClipIdx: scene.ClipNone,
		})
	}
	bgCount := uint32(len(sc.Items))
	sc.Items = append(sc.Items, scene.Item{
		Geom:    [4]float32{float32(layerRect.X), float32(layerRect.Y), float32(layerRect.W), float32(layerRect.H)},
		Color0:  [4]float32{0, 0, 0, 0},
		Param:   [4]float32{blurRadius, progDir[0], progDir[1], startFrac},
		Kind:    scene.PackItemKind(scene.KindBackdrop, 0, 0),
		ClipIdx: scene.ClipNone,
	})
	sc.Spans = []scene.SpanDesc{
		{FirstItem: 0, ItemCount: bgCount},
		{FirstItem: bgCount, ItemCount: 1},
	}
	if withLayerOp {
		sc.LayerOps = []scene.LayerOp{
			{
				Kind:          scene.LayerOpBackdrop,
				SpanIdx:       1,
				EffectPad:     16,
				BlurRadius:    blurRadius,
				ProgDir:       progDir,
				ProgStartFrac: startFrac,
				Bounds:        layerRect,
			},
		}
	}
	return sc
}

// stripeContrastAtRow measures |whiteStripeCenter - blackStripeCenter| on a scanline inside x=[16..112].
func stripeContrastAtRow(pix []byte, w, y int) int {
	// Stripe 0..4 is white (x=2), stripe 4..8 is black (x=6); sample away from horizontal edges at x=50 (white: 48..52) and x=54 (black: 52..56).
	pw := rgbaAt(pix, w, 50, y)
	pb := rgbaAt(pix, w, 54, y)
	d := int(pw[0]) - int(pb[0])
	if d < 0 {
		return -d
	}
	return d
}

func TestSoftwareProgressiveBackdropBlurDirectionsAndStartFrac(t *testing.T) {
	t.Parallel()
	const W, H = 128, 160
	// Offset layer bounds so CopyROI (padded by 16) != LayerBounds.
	layerRect := geom.RectF{X: 16, Y: 24, W: 96, H: 100}

	t.Run("TopHeaderDirYMinus1", func(t *testing.T) {
		t.Parallel()
		r := NewRenderer(W, H, 1)
		sc := buildStripedProgressiveBackdropScene(W, H, layerRect, 12, [2]float32{0, -1}, 0, true)
		if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		topC := stripeContrastAtRow(r.Pixels(), W, 26)  // v ≈ 0.02 -> t ≈ 0.98 -> full blur
		midC := stripeContrastAtRow(r.Pixels(), W, 74)  // v ≈ 0.50 -> t ≈ 0.50 -> medium blur
		botC := stripeContrastAtRow(r.Pixels(), W, 121) // v ≈ 0.97 -> t ≈ 0.03 -> sharp unblurred
		if topC > 40 {
			t.Fatalf("expected strong blur near top (DirY=-1), got contrast=%d", topC)
		}
		if botC < 245 {
			t.Fatalf("expected sharp unblurred stripes near bottom (DirY=-1), got contrast=%d", botC)
		}
		if !(topC < midC && midC < botC) {
			t.Fatalf("expected strictly increasing sharpness top->mid->bottom, got top=%d mid=%d bot=%d", topC, midC, botC)
		}
	})

	t.Run("BottomFooterDirYPlus1", func(t *testing.T) {
		t.Parallel()
		r := NewRenderer(W, H, 1)
		sc := buildStripedProgressiveBackdropScene(W, H, layerRect, 12, [2]float32{0, 1}, 0, true)
		if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		topC := stripeContrastAtRow(r.Pixels(), W, 26)  // v ≈ 0.02 -> t ≈ 0.02 -> sharp unblurred
		midC := stripeContrastAtRow(r.Pixels(), W, 74)  // v ≈ 0.50 -> t ≈ 0.50 -> medium blur
		botC := stripeContrastAtRow(r.Pixels(), W, 121) // v ≈ 0.97 -> t ≈ 0.97 -> full blur
		if topC < 245 {
			t.Fatalf("expected sharp unblurred stripes near top (DirY=+1), got contrast=%d", topC)
		}
		if botC > 40 {
			t.Fatalf("expected strong blur near bottom (DirY=+1), got contrast=%d", botC)
		}
		if !(botC < midC && midC < topC) {
			t.Fatalf("expected strictly increasing sharpness bottom->mid->top, got bot=%d mid=%d top=%d", botC, midC, topC)
		}
	})

	t.Run("StartFracHalf", func(t *testing.T) {
		t.Parallel()
		r := NewRenderer(W, H, 1)
		sc := buildStripedProgressiveBackdropScene(W, H, layerRect, 12, [2]float32{0, -1}, 0.5, true)
		if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		topC := stripeContrastAtRow(r.Pixels(), W, 26)  // v ≈ 0.02 -> t ≈ 0.98 -> progFrac ≈ 0.96 -> full blur
		midC := stripeContrastAtRow(r.Pixels(), W, 78)  // v ≈ 0.54 -> t ≈ 0.46 <= 0.5 -> progFrac = 0 -> sharp!
		botC := stripeContrastAtRow(r.Pixels(), W, 121) // v ≈ 0.97 -> t ≈ 0.03 <= 0.5 -> progFrac = 0 -> sharp!
		if topC > 40 {
			t.Fatalf("expected strong blur near top with StartFrac=0.5, got contrast=%d", topC)
		}
		if midC != 255 || botC != 255 {
			t.Fatalf("expected completely unblurred contrast=255 for t<=StartFrac, got mid=%d bot=%d", midC, botC)
		}
	})

	t.Run("FallbackWithoutLayerOp", func(t *testing.T) {
		t.Parallel()
		r := NewRenderer(W, H, 1)
		sc := buildStripedProgressiveBackdropScene(W, H, layerRect, 12, [2]float32{0, -1}, 0, false)
		if _, err := r.Render(sc, nil, gpu.Resources{}); err != nil {
			t.Fatal(err)
		}
		topC := stripeContrastAtRow(r.Pixels(), W, 26)
		botC := stripeContrastAtRow(r.Pixels(), W, 121)
		if topC > 40 || botC < 245 {
			t.Fatalf("fallback progressive backdrop blur mismatch: topC=%d botC=%d", topC, botC)
		}
	})
}
