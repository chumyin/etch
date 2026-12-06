package ui

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/rt/engine"
)

func TestShaderAndDrawableAndBidirectionalExport(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	// Source texture: blue.
	srcPix := make([]byte, 4*4*4)
	for i := 0; i < len(srcPix); i += 4 {
		srcPix[i+0], srcPix[i+1], srcPix[i+2], srcPix[i+3] = 20, 40, 220, 255
	}
	tex0, ok := rt.Textures.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 4, Height: 4, Format: gpu.TexFormatRGBA8Premul, Premultiplied: true, CPUPixels: srcPix, CPUStride: 16,
	})
	if !ok {
		t.Fatal("Textures.Register failed")
	}
	mat, ok := rt.Materials.Register(gpu.MaterialDesc{
		Name:            "ui-channel-shift",
		ExpectsTextures: 1,
		BlendMode:       gpu.MaterialBlendPremul,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			t0 := in.SampleTex0(in.UV[0], in.UV[1])
			return [4]float32{min(t0[0]+in.U0[0], 1), t0[1], t0[2], 1}
		},
	})
	if !ok {
		t.Fatal("Materials.Register failed")
	}

	tv, err := NewTestView(func(c *Ctx) {
		Row(c).W(Px(96)).H(Px(64)).Body(func() {
			Shader(c, mat, ShaderOpts{
				Width:         40,
				Height:        40,
				Tex0:          tex0,
				U0:            [4]float32{0.6, 0, 0, 0},
				FilterNearest: true,
				Alt:           "Custom Shader",
			}).ExportTexture(77)

			Drawable(c, paint.DrawableFunc(func(p *paint.Painter, bounds geom.RectF) {
				p.FillRect(bounds, paint.RGBA(0, 1, 0, 1))
			}), DrawableOpts{Width: 40, Height: 40, Alt: "Green Drawable"})
		})
	}, TestViewOptions{
		Width:   96,
		Height:  64,
		Scale:   1,
		Backend: "software",
		Runtime: rt,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	if !tv.StepFrame(0) {
		t.Fatal("Frame 1 returned false")
	}
	if _, expOK := tv.Harness.Surface.ExportPassTexture(77); !expOK {
		t.Fatal("expected ExportPassTexture(77) for ui.Shader exported subtree")
	}
	_, _, buf := tv.Harness.Readback()
	if len(buf) < 96*64*4 {
		t.Fatal("Readback returned empty buffer")
	}
	// Verify Shader pixel at (10,10): blue + red shift (R>=140, B>=200), Drawable at (50,10): green.
	sOff := (10*96 + 10) * 4
	if buf[sOff+0] < 140 || buf[sOff+2] < 200 || buf[sOff+3] != 255 {
		t.Fatalf("unexpected ui.Shader pixel at (10,10): %v", buf[sOff:sOff+4])
	}
	dOff := (10*96 + 50) * 4
	if buf[dOff+1] < 250 || buf[dOff+3] != 255 {
		t.Fatalf("unexpected ui.Drawable pixel at (50,10): %v", buf[dOff:dOff+4])
	}

	// Updating bound Tex0 triggers automatic watch repaint of the Shader node!
	srcPix2 := make([]byte, 4*4*4)
	for i := 0; i < len(srcPix2); i += 4 {
		srcPix2[i+0], srcPix2[i+1], srcPix2[i+2], srcPix2[i+3] = 20, 230, 30, 255
	}
	rt.Textures.Update(tex0, gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 4, Height: 4, Format: gpu.TexFormatRGBA8Premul, Premultiplied: true, CPUPixels: srcPix2, CPUStride: 16,
	})
	if !tv.StepFrame(0) {
		t.Fatal("Frame 2 after Tex0 update did not execute")
	}
	_, _, buf2 := tv.Harness.Readback()
	if buf2[sOff+1] < 220 || buf2[sOff+2] > 60 {
		t.Fatalf("expected updated Tex0 color at (10,10), got %v", buf2[sOff:sOff+4])
	}
}

func makeTestSolidTex(t *testing.T, rt *engine.Runtime, r, g, b, a uint8) gpu.TextureHandle {
	t.Helper()
	pix := make([]byte, 4*4*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i+0], pix[i+1], pix[i+2], pix[i+3] = r, g, b, a
	}
	th, ok := rt.Textures.Register(gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         4,
		Height:        4,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     pix,
		CPUStride:     16,
	})
	if !ok {
		t.Fatal("Textures.Register failed")
	}
	return th
}

func updateTestSolidTex(t *testing.T, rt *engine.Runtime, th gpu.TextureHandle, r, g, b, a uint8) {
	t.Helper()
	pix := make([]byte, 4*4*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i+0], pix[i+1], pix[i+2], pix[i+3] = r, g, b, a
	}
	rt.Textures.Update(th, gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         4,
		Height:        4,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     pix,
		CPUStride:     16,
	})
}

func TestShaderFourTexturesAndWatch(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	t0 := makeTestSolidTex(t, rt, 220, 40, 40, 255)
	t1 := makeTestSolidTex(t, rt, 40, 220, 40, 255)
	t2 := makeTestSolidTex(t, rt, 40, 60, 220, 255)
	t3 := makeTestSolidTex(t, rt, 220, 200, 40, 255)

	mat, ok := rt.Materials.Register(gpu.MaterialDesc{
		Name:            "ui-4tex-quads",
		ExpectsTextures: 4,
		BlendMode:       gpu.MaterialBlendPremul,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			if in.UV[1] < 0.5 {
				if in.UV[0] < 0.5 {
					return in.SampleTex0(in.UV[0], in.UV[1])
				}
				return in.SampleTex1(in.UV[0], in.UV[1])
			}
			if in.UV[0] < 0.5 {
				return in.SampleTex2(in.UV[0], in.UV[1])
			}
			return in.SampleTex3(in.UV[0], in.UV[1])
		},
	})
	if !ok {
		t.Fatal("Materials.Register failed")
	}

	tv, err := NewTestView(func(c *Ctx) {
		Shader(c, mat, ShaderOpts{
			Width: 64, Height: 64,
			Tex0: t0, Tex1: t1, Tex2: t2, Tex3: t3,
			FilterNearest: true,
		})
	}, TestViewOptions{Width: 64, Height: 64, Scale: 1, Backend: "software", Runtime: rt})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	if !tv.StepFrame(0) {
		t.Fatal("Frame 1 returned false")
	}
	_, _, buf := tv.Harness.Readback()
	// Bottom-right quadrant (tex3 yellow: R~220, G~200, B~40).
	off := (48*64 + 48) * 4
	if buf[off+0] < 200 || buf[off+1] < 180 || buf[off+2] > 60 {
		t.Fatalf("expected tex3 color at (48,48), got %v", buf[off:off+4])
	}

	// Updating Tex3 triggers automatic watch repaint of Shader node.
	updateTestSolidTex(t, rt, t3, 20, 230, 230, 255)
	if !tv.StepFrame(0) {
		t.Fatal("Frame 2 after Tex3 update did not execute")
	}
	_, _, buf2 := tv.Harness.Readback()
	if buf2[off+0] > 40 || buf2[off+1] < 210 || buf2[off+2] < 210 {
		t.Fatalf("expected updated tex3 cyan at (48,48), got %v", buf2[off:off+4])
	}
}

func TestLayerAndBackdropEffectsDeclarativeAndLifecycle(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	lutTex := makeTestSolidTex(t, rt, 128, 255, 255, 255)
	bdTex1 := makeTestSolidTex(t, rt, 40, 220, 220, 255)

	layerMat, ok := rt.Materials.Register(gpu.MaterialDesc{
		Name:            "ui-layer-fx",
		ExpectsTextures: 2,
		BlendMode:       gpu.MaterialBlendPremul,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			src := in.SampleTex0(in.UV[0], in.UV[1])
			lut := in.SampleTex1(in.UV[0], in.UV[1])
			return [4]float32{src[0] * lut[0], src[1] * lut[1], src[2] * lut[2], src[3]}
		},
	})
	if !ok {
		t.Fatal("Register layerMat failed")
	}

	bdMat, ok := rt.Materials.Register(gpu.MaterialDesc{
		Name:            "ui-backdrop-fx",
		ExpectsTextures: 2,
		ReadsBackdrop:   true,
		BlendMode:       gpu.MaterialBlendPremul,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			bg := in.SampleTex0(in.UV[0], in.UV[1])
			t1 := in.SampleTex1(in.UV[0], in.UV[1])
			k := in.U0[0]
			return [4]float32{
				(1-bg[0])*(1-k) + t1[0]*k,
				(1-bg[1])*(1-k) + t1[1]*k,
				(1-bg[2])*(1-k) + t1[2]*k,
				1,
			}
		},
	})
	if !ok {
		t.Fatal("Register bdMat failed")
	}

	useEffects := NewState(true)
	tv, err := NewTestView(func(c *Ctx) {
		h := Box(c).W(Px(120)).H(Px(80)).Bg(RGBA(0.85, 0.2, 0.2, 1)).Body(func() {
			card := Row(c).W(Px(60)).H(Px(40)).Body(func() {
				// Left half: opaque child so LayerEffect modulates full-alpha foreground.
				Box(c).W(Px(30)).H(Px(40)).Bg(RGBA(0.8, 0.8, 0.8, 1))
				// Right half: transparent so BackdropEffect shows clearly through.
				Box(c).W(Px(30)).H(Px(40))
			})
			if useEffects.Get(c) {
				card = card.BackdropEffect(bdMat, BackdropEffectOpts{
					Blur: 4,
					Tex1: bdTex1,
				}).LayerEffect(layerMat, LayerEffectOpts{
					Pad:  2,
					Tex1: lutTex,
				})
			}
			_ = card
		})
		_ = h
	}, TestViewOptions{Width: 120, Height: 80, Scale: 1, Backend: "software", Runtime: rt})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	if !tv.StepFrame(0) {
		t.Fatal("Frame 1 returned false")
	}
	liveEffects := len(tv.View.coldCustomEffects) - 1 - len(tv.View.freeCustomEffects)
	if liveEffects != 2 {
		t.Fatalf("expected 2 live coldCustomEffects (layer + backdrop), got %d", liveEffects)
	}
	if l1 := tv.Harness.Surface.DevL1State(); l1.GPUIO.CustomPrimCount < 1 {
		t.Fatalf("expected >= 1 custom prim (backdrop effect), got %d", l1.GPUIO.CustomPrimCount)
	}
	_, _, buf := tv.Harness.Readback()
	// At (15, 20) (left half, opaque child modulated by lutTex=(128,255,255)): R~102, G~204, B~204.
	offL := (20*120 + 15) * 4
	if buf[offL+0] > 120 || buf[offL+1] < 180 || buf[offL+2] < 180 {
		t.Fatalf("unexpected LayerEffect pixel at (15,20): %v", buf[offL:offL+4])
	}
	// At (45, 20) (right half, inverted red backdrop (38,204,204) modulated by lutTex=(128,255,255)):
	// BackdropEffect writes on preIsolateLayer, then transparent card isolates [0,0,0,0] -> keeps backdrop [38,204,204]!
	offR := (20*120 + 45) * 4
	if buf[offR+0] > 60 || buf[offR+1] < 180 || buf[offR+2] < 180 {
		t.Fatalf("unexpected BackdropEffect pixel at (45,20): %v", buf[offR:offR+4])
	}

	// Updating lutTex automatically marks LayerEffect node dirty.
	updateTestSolidTex(t, rt, lutTex, 255, 255, 50, 255)
	if !tv.StepFrame(0) {
		t.Fatal("Frame 2 after LayerEffect Tex1 update did not execute")
	}
	_, _, buf2 := tv.Harness.Readback()
	if buf2[offL+0] < 180 || buf2[offL+2] > 60 {
		t.Fatalf("expected red restored & blue attenuated after lutTex update at (15,20), got %v", buf2[offL:offL+4])
	}

	// Clearing effects on rebuild must release coldCustomEffects cleanly without leaking.
	useEffects.Set(false)
	tv.StepFrame(0)
	liveAfter := len(tv.View.coldCustomEffects) - 1 - len(tv.View.freeCustomEffects)
	if liveAfter != 0 {
		t.Fatalf("expected 0 live coldCustomEffects after rebuild without effects, got %d", liveAfter)
	}
}
