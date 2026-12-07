package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
)

func TestBackdropBlurEdgeClampingNoStaleOrBlackBleed(t *testing.T) {
	t.Parallel()
	for _, bk := range []string{"software", "metal"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			phase := NewState(0)
			tv, err := NewTestView(func(c *Ctx) {
				ph := phase.Get(c)
				if ph == 0 {
					Key(c, "bright", func() {
						// Frame 0: flood entire viewport + persistent blur mips with bright magenta.
						Box(c).Fill().Bg(Hex(0xff00ff)).Body(func() {
							Box(c).Pos(0, 0).Size(Px(160), Px(140)).
								Bg(RGBA(1, 0, 1, 0.2)).
								BackdropFilters(FilterBlur(16))
						})
					})
					return
				}
				Key(c, "dark", func() {
					// Frame 1: slate background + bright green bar at x=64..80 under glass touching (0, 0).
					Box(c).Fill().Bg(Hex(0x182838)).Body(func() {
						Box(c).Pos(64, 0).Size(Px(16), Px(100)).Bg(Hex(0x00ff00))
						Box(c).Pos(0, 0).Size(Px(80), Px(80)).
							Bg(RGBA(0.05, 0.08, 0.12, 0.25)).
							BackdropFilters(FilterBlur(16))
					})
				})
			}, TestViewOptions{Width: 160, Height: 140, Scale: 1, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			phase.Set(1)
			tv.StepFrame(16 * time.Millisecond)

			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity: %v", bk, err)
			}

			w, _, pix := tv.Readback()
			for _, pt := range [][2]int{{2, 2}, {12, 2}, {2, 20}} {
				off := (pt[1]*w + pt[0]) * 4
				r, g, b := pix[off], pix[off+1], pix[off+2]
				// Must not leak magenta from frame 0 or drop to pure black edge halo.
				if r > 35 || b > 75 || g < 15 {
					t.Fatalf("%s edge pixel (%d,%d) showed stale/black bleed: rgb=(%d,%d,%d)", bk, pt[0], pt[1], r, g, b)
				}
			}
		})
	}
}

func TestBorderOverFillSeamFreeHairlineAndPerSidePosition(t *testing.T) {
	t.Parallel()
	for _, bk := range []string{"software", "metal"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			// Part 1 (scale 1): Translucent border over opaque card, opaque BorderOutside rounded card,
			// and per-side BorderOutside with clipped child not wrongly inset.
			tv, err := NewTestView(func(c *Ctx) {
				Box(c).Fill().Bg(Hex(0xff0000)).Body(func() {
					// Card A: opaque blue fill + translucent 20% white 4dp border at (10,10, 50x40).
					// Border ring must composite over card's blue fill (zero red background bleed-through!).
					Box(c).Pos(10, 10).Size(Px(50), Px(40)).
						Bg(Hex(0x0000ff)).
						Border(Border{Width: 4, Color: RGBA(1, 1, 1, 0.2)})

					// Card B: opaque green fill + opaque white 4dp BorderOutside rounded at (80,10, 40x40, r=8).
					// Inner fill/border boundary at r=8 corner must have zero red background seam bleed!
					Box(c).Pos(80, 10).Size(Px(40), Px(40)).
						Bg(Hex(0x00ff00)).
						Radius(8).
						Border(Border{Width: 4, Color: Hex(0xffffff), Position: BorderOutside})

					// Card C: per-side BorderOutside {4, 2, 4, 2} with ClipRect and child Fill().
					// Child must fill full 40x30 without being inset by the outside border!
					Box(c).Pos(10, 70).Size(Px(40), Px(30)).
						Bg(Hex(0x000000)).
						Clip(ClipRect).
						Border(Border{Sides: [4]float32{4, 2, 4, 2}, Color: Hex(0xffffff), Position: BorderOutside}).
						Body(func() {
							Box(c).Fill().Bg(Hex(0x22c55e))
						})
				})
			}, TestViewOptions{Width: 160, Height: 130, Scale: 1, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			tv.StepFrame(0)
			if err := tv.AuditParity(2); err != nil {
				tv.Close()
				t.Fatalf("%s AuditParity(scale=1): %v", bk, err)
			}

			w, _, pix := tv.Readback()
			px := func(x, y int) [4]byte {
				off := (y*w + x) * 4
				return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
			}
			// Card A interior border at (12, 12): 20% white over opaque blue -> high blue (~204+), low red (~51), opaque alpha=255.
			pA := px(12, 12)
			if pA[2] < 180 || pA[0] > 70 || pA[3] != 255 {
				tv.Close()
				t.Fatalf("%s Card A translucent border over fill bled background: got %v", bk, pA)
			}
			// Card B rounded corner boundary around (80 + 40 - 4*0.3, 10 + 4*0.3) -> check outer border vs fill band:
			// Inside fill at (100, 30) green, border at (80, 7) white, corner transition (82, 12) must not dip red > green+white.
			pBEdge := px(82, 12)
			if pBEdge[1] < 100 && pBEdge[2] < 100 {
				tv.Close()
				t.Fatalf("%s Card B rounded BorderOutside seam dipped into red background at (82,12): got %v", bk, pBEdge)
			}
			// Card C child must NOT be inset by per-side BorderOutside: (11, 71) inside box must be green!
			pC := px(11, 71)
			if pC[1] < 180 || pC[0] > 50 {
				tv.Close()
				t.Fatalf("%s Card C child under BorderOutside was wrongly inset at (11,71): got %v", bk, pC)
			}
			tv.Close()

			// Part 2 (scale 1.5): Fractional HiDPI 1dp hairline border parity between software & metal.
			tvHi, err := NewTestView(func(c *Ctx) {
				Box(c).Fill().Bg(Hex(0x0f172a)).Body(func() {
					Box(c).Pos(10, 10).Size(Px(40), Px(30)).Radius(6).
						Bg(Hex(0x1e293b)).
						Border(Border{Width: 1, Color: RGBA(1, 1, 1, 0.35)})
				})
			}, TestViewOptions{Width: 80, Height: 60, Scale: 1.5, Backend: bk})
			if err != nil {
				t.Fatalf("%s NewTestView(scale=1.5): %v", bk, err)
			}
			defer tvHi.Close()
			tvHi.StepFrame(0)
			if err := tvHi.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity(scale=1.5): %v", bk, err)
			}
		})
	}
}

func TestCornerBevelParityAllPrimitives(t *testing.T) {
	t.Parallel()
	// Verify scene ShaderClass routing for PrimFlagBevel on rect & shadow.
	bevelRect := scene.Primitive{Kind: scene.PrimRect, Flags: scene.PrimFlagBevel}
	if bevelRect.ShaderClass() != scene.ShaderSDFRich {
		t.Fatalf("bevel rect ShaderClass = %v, want ShaderSDFRich", bevelRect.ShaderClass())
	}
	bevelShadow := scene.Primitive{Kind: scene.PrimShadow, Flags: scene.PrimFlagBevel}
	if bevelShadow.ShaderClass() != scene.ShaderSDFRich {
		t.Fatalf("bevel shadow ShaderClass = %v, want ShaderSDFRich", bevelShadow.ShaderClass())
	}

	for _, bk := range []string{"software", "metal"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			tv, err := NewTestView(func(c *Ctx) {
				Box(c).Fill().Bg(Hex(0x0f172a)).Body(func() {
					// 1. Uniform border + fill + outer shadow + CornerBevel + Radius(16).
					Box(c).Pos(12, 12).Size(Px(64), Px(48)).
						Radius(16).CornerStyle(CornerBevel).
						Bg(Hex(0x2563eb)).
						Border(Border{Width: 3, Color: Hex(0xf8fafc)}).
						Shadows(Shadow{Blur: 8, Spread: 2, OffsetY: 3, Color: RGBA(0, 0, 0, 0.55)})

					// 2. Per-side border + inset shadow + CornerBevel.
					Box(c).Pos(92, 12).Size(Px(64), Px(48)).
						Radius(14).CornerStyle(CornerBevel).
						Bg(Hex(0x16a34a)).
						Border(Border{Sides: [4]float32{6, 2, 2, 8}, Color: Hex(0xfef08a)}).
						Shadows(Shadow{Blur: 6, OffsetX: 2, OffsetY: 2, Inset: true, Color: RGBA(0, 0, 0, 0.5)})

					// 3. Clipped child with CornerBevel + overflowing child rectangle.
					Box(c).Pos(12, 76).Size(Px(64), Px(48)).
						Radius(18).CornerStyle(CornerBevel).Clip(ClipRounded).
						Body(func() {
							Box(c).Fill().Bg(Hex(0xe11d48))
						})

					// 4. Backdrop blur with CornerBevel over bright accent stripe.
					Box(c).Pos(92, 76).Size(Px(64), Px(16)).Bg(Hex(0x38bdf8))
					Box(c).Pos(92, 76).Size(Px(64), Px(48)).
						Radius(16).CornerStyle(CornerBevel).
						Bg(RGBA(1, 1, 1, 0.12)).
						BackdropFilters(FilterBlur(6))
				})
			}, TestViewOptions{Width: 170, Height: 140, Scale: 1, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity: %v", bk, err)
			}

			w, _, pix := tv.Readback()
			px := func(x, y int) [4]byte {
				off := (y*w + x) * 4
				return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
			}
			// Corner at (13, 13) is outside the 45-deg chamfer cut (r=16 at (12,12)): must NOT be blue card fill!
			pChamferOut := px(14, 14)
			if pChamferOut[2] > 120 && pChamferOut[0] < 30 {
				t.Fatalf("%s chamfer outside cut at (14,14) rendered blue card instead of background: %v", bk, pChamferOut)
			}
			// Bevel clip cut at (14, 78) on Card 3: overflowing rose child must be clipped out!
			pClipOut := px(14, 78)
			if pClipOut[0] > 80 {
				t.Fatalf("%s bevel clip leaked child at (14,78): %v", bk, pClipOut)
			}
			// Center of Card 3 (44, 100) must be bright rose from clipped child!
			pClipIn := px(44, 100)
			if pClipIn[0] < 180 {
				t.Fatalf("%s bevel clip center at (44,100) missing child fill: %v", bk, pClipIn)
			}
		})
	}
}

func TestElementAndBackdropColorFiltersParity(t *testing.T) {
	t.Parallel()
	for _, bk := range []string{"software", "metal"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			active := NewState(true)
			tv, err := NewTestView(func(c *Ctx) {
				on := active.Get(c)
				Box(c).Fill().Bg(Hex(0x111827)).Body(func() {
					// 1. Element Filters(FilterGrayscale(1)) on bright red card.
					// Pure red (255,0,0) in Rec.709 has luminance 0.2126*255 ≈ 54 on all RGB channels.
					b1 := Box(c).Pos(10, 10).Size(Px(40), Px(40)).Bg(Hex(0xff0000))
					if on {
						b1.Filters(FilterGrayscale(1))
					}

					// 2. Element Filters(FilterBrightness(0.5), FilterContrast(1.5)) on mid-gray card.
					b2 := Box(c).Pos(60, 10).Size(Px(40), Px(40)).Bg(Hex(0x808080))
					if on {
						b2.Filters(FilterBrightness(0.5), FilterContrast(1.5))
					}

					// 3. Element Filters(FilterBlur(4), FilterSaturate(0)) on vibrant green card.
					b3 := Box(c).Pos(110, 10).Size(Px(40), Px(40)).Bg(Hex(0x00ff00))
					if on {
						b3.Filters(FilterBlur(4), FilterSaturate(0))
					}

					// 4. BackdropFilters(FilterGrayscale(1)) with radius=0 (MUST NOT blur!) over sharp stripe boundary.
					Box(c).Pos(10, 70).Size(Px(24), Px(40)).Bg(Hex(0xff0000))
					Box(c).Pos(34, 70).Size(Px(24), Px(40)).Bg(Hex(0x0000ff))
					b4 := Box(c).Pos(10, 70).Size(Px(48), Px(40))
					if on {
						b4.BackdropFilters(FilterGrayscale(1))
					}

					// 5. BackdropFilters(FilterBlur(6), FilterSaturate(1.8), FilterBrightness(1.1)) over colorful bar.
					Box(c).Pos(75, 70).Size(Px(60), Px(40)).Bg(Hex(0xef4444))
					b5 := Box(c).Pos(75, 70).Size(Px(60), Px(40)).Bg(RGBA(1, 1, 1, 0.08))
					if on {
						b5.BackdropFilters(FilterBlur(6), FilterSaturate(1.8), FilterBrightness(1.1))
					}
				})
			}, TestViewOptions{Width: 160, Height: 120, Scale: 1, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity(on=true): %v", bk, err)
			}

			w, _, pix := tv.Readback()
			px := func(x, y int) [4]byte {
				off := (y*w + x) * 4
				return [4]byte{pix[off], pix[off+1], pix[off+2], pix[off+3]}
			}
			// Card 1: pure red grayscale Rec.709 -> R == G == B ~= 54.
			p1 := px(30, 30)
			if p1[0] < 40 || p1[0] > 70 || absDiffByte(p1[0], p1[1]) > 2 || absDiffByte(p1[1], p1[2]) > 2 {
				t.Fatalf("%s element grayscale at (30,30) = %v, want neutral ~54", bk, p1)
			}
			// Card 3 center: desaturated green -> R == G == B (luminance ~0.7152*255 ≈ 182), zero green spike.
			p3 := px(130, 30)
			if p3[1] < 140 || absDiffByte(p3[0], p3[1]) > 4 {
				t.Fatalf("%s element blur+saturate(0) at (130,30) = %v, want desaturated ~182", bk, p3)
			}
			// Card 4 sharp grayscale boundary (x=33 left vs x=35 right):
			// Left (red 0.2126*255 ≈ 54) vs Right (blue 0.0722*255 ≈ 18) must stay SHARP (no blur!) and neutral!
			p4L := px(32, 90)
			p4R := px(36, 90)
			if absDiffByte(p4L[0], p4L[2]) > 3 || absDiffByte(p4R[0], p4R[2]) > 3 || p4L[0] <= p4R[0]+20 {
				t.Fatalf("%s radius-0 backdrop grayscale at L(32,90)=%v R(36,90)=%v failed sharpness/grayscale check", bk, p4L, p4R)
			}

			// Toggle off and back on to verify clean ParamID teardown & re-alloc without errors.
			active.Set(false)
			tv.StepFrame(16 * time.Millisecond)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity(on=false): %v", bk, err)
			}
			active.Set(true)
			tv.StepFrame(32 * time.Millisecond)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity(re-enabled): %v", bk, err)
			}
		})
	}
}

func absDiffByte(a, b byte) byte {
	if a > b {
		return a - b
	}
	return b - a
}

func TestProgressiveBackdropBlurFadeGradientNoDarkBand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		ground Color
		r, g, b byte
	}{
		{name: "dark", ground: Hex(0x171716), r: 23, g: 23, b: 22},
		{name: "light", ground: Hex(0xf5f5f5), r: 245, g: 245, b: 245},
	} {
		tc := tc
		for _, bk := range []string{"software", "metal"} {
			bk := bk
			t.Run(tc.name+"/"+bk, func(t *testing.T) {
				if bk == "software" {
					t.Parallel()
				}
				tv, err := NewTestView(func(c *Ctx) {
					Box(c).Fill().Bg(tc.ground).Body(func() {
						// Matches Incipit pillBackdrop fade strip: progressive blur + fade-to-transparent Oklab gradient over ground.
						Box(c).Float().InsetLeft(0).InsetBottom(32).Size(Px(160), Px(32)).
							Blur(Blur{
								Radius:      8,
								Backdrop:    true,
								Progressive: true,
								DirY:        1,
								StartFrac:   0,
							})
						Box(c).Float().InsetLeft(0).InsetBottom(0).Size(Px(160), Px(32)).
							Bg(tc.ground.WithAlpha(0.85))
						Box(c).Float().InsetLeft(0).InsetBottom(32).Size(Px(160), Px(32)).
							BgBrush(LinearGradient(0,
								ColorStop(0, tc.ground.WithAlpha(0.85)),
								ColorStop(1, tc.ground.WithAlpha(0)),
							))
					})
				}, TestViewOptions{Width: 160, Height: 120, Scale: 2, Backend: bk})
				if err != nil {
					if bk == "software" {
						t.Fatalf("NewTestView(software): %v", err)
					}
					t.Skipf("backend %s unavailable on host: %v", bk, err)
				}
				defer tv.Close()
				tv.StepFrame(0)
				if err := tv.AuditParity(2); err != nil {
					t.Fatalf("%s AuditParity: %v", bk, err)
				}
				w, h, pix := tv.Readback()
				for y := 0; y < h; y++ {
					for x := 0; x < w; x++ {
						off := (y*w + x) * 4
						if absDiffByte(pix[off], tc.r) > 2 || absDiffByte(pix[off+1], tc.g) > 2 || absDiffByte(pix[off+2], tc.b) > 2 {
							t.Fatalf("%s (%s) dark/shifted band at (%d,%d): got RGBA(%d,%d,%d,%d), want ~(%d,%d,%d,255)",
								tc.name, bk, x, y, pix[off], pix[off+1], pix[off+2], pix[off+3], tc.r, tc.g, tc.b)
						}
					}
				}
			})
		}
	}
}
