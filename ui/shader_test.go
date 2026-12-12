package ui

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/sys/menu"
)

func TestShaderCustomBindingsAndCtxResources(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	var (
		gotRes gpu.Resources
		mat    gpu.MaterialHandle
		tex    gpu.TextureHandle
	)

	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		gotRes = c.Resources()
		if !mat.Valid() && gotRes.Materials != nil {
			var ok bool
			mat, ok = gotRes.Materials.Register(gpu.MaterialDesc{
				Name:            "test-tex0-u1",
				ExpectsTextures: 1,
				BlendMode:       gpu.MaterialBlendPremul,
				SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
					s := in.SampleTex0(0.5, 0.5)
					return [4]float32{
						s[0] * in.U0[0],
						in.U1[1],
						in.U2[2],
						1,
					}
				},
			})
			if !ok {
				t.Fatalf("failed to register custom material")
			}
		}
		if !tex.Valid() && gotRes.Textures != nil {
			// 1x1 bright red RGBA8 premul texture.
			var ok bool
			tex, ok = gotRes.Textures.Register(gpu.ExternalTextureDesc{
				Kind:          gpu.ExternalHandleSoftwareBuffer,
				Width:         1,
				Height:        1,
				Format:        gpu.TexFormatRGBA8Premul,
				Premultiplied: true,
				CPUPixels:     []byte{255, 0, 0, 255},
				CPUStride:     4,
			})
			if !ok {
				t.Fatalf("failed to register custom texture")
			}
		}
		Box(c).Size(Px(128), Px(128)).Bg(RGBA(0, 0, 0, 1)).Body(func() {
			Shader(c, mat, ShaderOpts{
				Width:  64,
				Height: 64,
				U0:     [4]float32{0.5, 0, 0, 0},
				U1:     [4]float32{0, 0.75, 0, 0},
				U2:     [4]float32{0, 0, 0.25, 0},
				Tex0:   tex,
			})
		})
	}, ViewOptions{})
	defer v.Detach()

	v.RebuildFrame()
	if gotRes.Images == nil || gotRes.Textures == nil || gotRes.Materials == nil {
		t.Fatalf("expected non-nil Ctx.Resources registries, got %+v", gotRes)
	}
	if rendered, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); !rendered || err != nil {
		t.Fatalf("StepFrame: rendered=%v err=%v", rendered, err)
	}
	ws := v.surf.WorkScene()
	if len(ws.CustomBindings) < 2 || ws.CustomBindings[1].Tex[0] != tex.ID {
		t.Fatalf("expected propagated CustomBindings[1].Tex[0]=%d, got %+v", tex.ID, ws.CustomBindings)
	}

	var pixBuf []byte
	w, h, rgba := gpu.ReadbackPixels(sr, 128, 128, &pixBuf)
	if w != 128 || h != 128 || len(rgba) < 128*128*4 {
		t.Fatalf("ReadbackPixels failed: %dx%d len=%d", w, h, len(rgba))
	}
	// Sample pixel (32, 32) inside the 64x64 shader box.
	off := (32*128 + 32) * 4
	r, g, b, a := rgba[off], rgba[off+1], rgba[off+2], rgba[off+3]
	if r < 115 || r > 140 || g < 180 || g > 205 || b < 55 || b > 75 || a != 255 {
		t.Fatalf("unexpected custom shader pixel at (32,32): rgba=(%d,%d,%d,%d)", r, g, b, a)
	}

	// Verify headless/disconnected PopupMenu safely returns false without panic.
	var c *Ctx
	_ = c.PopupMenu(menu.NewMenu(nil), 10, 10)
	var s *rt.Surface
	if s.Resources().Images != nil {
		t.Fatalf("nil Surface must return zero Resources")
	}
}
