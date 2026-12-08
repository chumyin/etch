package ui

import (
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/rt/engine"
)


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

