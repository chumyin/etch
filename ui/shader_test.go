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
