//go:build darwin

package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/internal/gpu/metal"
)

func TestUITextMaskAtlasRenderParityMetal3(t *testing.T) {
	const W, H = 320, 96
	r, err := metal.NewOffscreenRenderer(W, H, 2)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer r.Destroy()

	v := NewHeadlessView(r, W, H, 2, func(c *Ctx) {
		Col(c).Size(Px(W), Px(H)).Bg(Hex(0x101820)).PadAll(16).Body(func() {
			Text(c, "Hello Lavender").FontSize(22).Fg(Hex(0xFFFFFF))
		})
	}, ViewOptions{DisableTasks: true})
	v.RebuildFrame()
	if _, err := v.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}

	res := v.Surface().ResolvedResources()
	if res.MaskAtlas == nil {
		t.Fatalf("expected non-nil MaskAtlas in ResolvedResources")
	}
	sc := v.Surface().WorkScene()
	if len(sc.Glyphs) == 0 || len(sc.GlyphMetrics) == 0 {
		t.Fatalf("expected emitted Glyphs and GlyphMetrics, got %d glyphs / %d metrics", len(sc.Glyphs), len(sc.GlyphMetrics))
	}
	hasUV := false
	for _, m := range sc.GlyphMetrics {
		if m.DU > 0 && m.DV > 0 {
			hasUV = true
			break
		}
	}
	if !hasUV {
		t.Fatalf("expected non-zero DU/DV UVs in GlyphMetrics: %+v", sc.GlyphMetrics)
	}

	stride := W * 2 * 4
	pix := make([]byte, stride*H*2)
	_, rw, rh, ok := r.Readback(pix)
	if !ok || rw == 0 || rh == 0 {
		t.Fatalf("ReadbackRGBA failed: ok=%v %dx%d", ok, rw, rh)
	}
	bright := 0
	for i := 0; i+3 < len(pix); i += 4 {
		if pix[i] > 0x90 && pix[i+1] > 0x90 && pix[i+2] > 0x90 {
			bright++
		}
	}
	t.Logf("UI_TEXT_MASK_ATLAS bright_pixels=%d glyphs=%d metrics=%d", bright, len(sc.Glyphs), len(sc.GlyphMetrics))
	if bright < 50 {
		t.Fatalf("expected rasterized text pixels rendered to Metal framebuffer, got only %d bright pixels", bright)
	}
}
