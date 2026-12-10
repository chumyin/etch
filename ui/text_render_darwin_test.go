//go:build darwin

package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/internal/gpu/software"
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

func TestMetalVsSoftwareRoundedBorderAndOklabGradientParity(t *testing.T) {
	const W, H = 64, 64
	buildScene := func(c *Ctx) {
		Col(c).Size(Px(W), Px(H)).Bg(Hex(0x18181B)).PadAll(4).Gap(4).Body(func() {
			Box(c).W(Pct(1)).H(Px(24)).
				Radius(8).
				Clip(ClipRounded).
				Bg(Hex(0x27272A)).
				Border(Stroke(2, RGBA(1, 1, 1, 0.25))).
				Body(func() {
					Box(c).Size(Pct(1), Pct(1)).Bg(Hex(0x3F3F46))
				})
			Box(c).W(Pct(1)).H(Px(24)).Bg(Hex(0x52525B)).Body(func() {
				grad := LinearGradient(90,
					ColorStop(0, RGBA(0.09, 0.09, 0.11, 0)),
					ColorStop(1, RGBA(0.09, 0.09, 0.11, 0.96)),
				).WithSpace(MixOklab)
				Box(c).Size(Pct(1), Pct(1)).BgBrush(grad)
			})
		})
	}

	mr, err := metal.NewOffscreenRenderer(W, H, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer mr.Destroy()
	mv := NewHeadlessView(mr, W, H, 1, buildScene, ViewOptions{DisableTasks: true})
	defer mv.Detach()
	if _, err := mv.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("Metal StepFrame: %v", err)
	}
	mPix := make([]byte, W*H*4)
	if _, rw, rh, ok := mr.Readback(mPix); !ok || rw != W || rh != H {
		t.Fatalf("Metal Readback failed: ok=%v %dx%d", ok, rw, rh)
	}

	sr := software.NewRenderer(W, H, 1)
	defer sr.Destroy()
	sv := NewHeadlessView(sr, W, H, 1, buildScene, ViewOptions{DisableTasks: true})
	defer sv.Detach()
	if _, err := sv.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("Software StepFrame: %v", err)
	}
	var sBuf []byte
	sw, sh, sPix := gpu.ReadbackPixels(sr, W, H, &sBuf)
	if sw != W || sh != H || len(sPix) != W*H*4 {
		t.Fatalf("Software Readback failed: %dx%d len=%d", sw, sh, len(sPix))
	}

	maxDiff := 0
	for i := 0; i < W*H*4; i++ {
		d := int(mPix[i]) - int(sPix[i])
		if d < 0 {
			d = -d
		}
		if d > maxDiff {
			maxDiff = d
		}
		if d > 6 {
			px := i / 4
			t.Fatalf("Metal vs Software parity mismatch at (%d,%d) ch=%d: metal=%d software=%d (diff=%d)",
				px%W, px/W, i%4, mPix[i], sPix[i], d)
		}
	}
	// Ensure Oklab fade over #52525B never drops below stop color (#17171C -> R>=20) into a black band.
	for y := 34; y < 56; y++ {
		off := (y*W + W/2) * 4
		if mPix[off] < 20 || mPix[off+1] < 20 || mPix[off+2] < 24 {
			t.Fatalf("unexpected dark band in Oklab fade at y=%d: metal=%v", y, mPix[off:off+4])
		}
	}
	t.Logf("METAL_VS_SW_PARITY max_channel_diff=%d", maxDiff)
}
