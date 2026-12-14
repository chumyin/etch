//go:build darwin

package metal

import (
	"testing"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

// TestMetalNagaCompiledWGSLShaderEndToEnd verifies that real gogpu/naga-emitted
// MSL 3.0 AND xcrun-linked MTLLib shaders (from .etch.wgsl with typed Params,
// texture sampling, rounded corners, and clip chain) link cleanly with vs_custom
// ([[user(loc0..11)]]) and render pixel-accurately on Metal.
func TestMetalNagaCompiledWGSLShaderEndToEnd(t *testing.T) {
	const W, H = 96, 96
	for _, tc := range []struct {
		name string
		desc gpu.MaterialDesc
	}{
		{
			name: "NagaMSLSource",
			desc: gpu.MaterialDesc{
				Name:            "naga_probe_msl",
				EntryPoint:      "_etch_custom_fs",
				ExpectsTextures: 1,
				MSLSource:       testNagaProbeMSL,
			},
		},
		{
			name: "NagaMTLLib",
			desc: gpu.MaterialDesc{
				Name:            "naga_probe_mtllib",
				EntryPoint:      "_etch_custom_fs",
				ExpectsTextures: 1,
				MTLLib:          testNagaProbeMTLLib,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := NewOffscreenRenderer(W, H, 1)
			if err != nil {
				t.Fatalf("NewOffscreenRenderer: %v", err)
			}
			defer r.Destroy()

			// Solid texture (0.4, 0.5, 0.25, 1.0) -> with tint=(0.5, 1.0, 0.8, 1.0) and gain=2.0:
			// expected RGB = (0.4*0.5*2, 0.5*1.0*2, 0.25*0.8*2) = (0.4, 1.0, 0.4) -> ~(102, 255, 102, 255).
			pix := make([]byte, 8*8*4)
			for i := 0; i < len(pix); i += 4 {
				pix[i+0] = 102 // ~0.4
				pix[i+1] = 128 // ~0.5
				pix[i+2] = 64  // ~0.25
				pix[i+3] = 255
			}
			texReg := gpu.NewTextureRegistry()
			defer texReg.Close()
			texH, ok := texReg.Register(gpu.ExternalTextureDesc{
				Kind:      gpu.ExternalHandleSoftwareBuffer,
				Width:     8,
				Height:    8,
				Format:    gpu.TexFormatRGBA8Premul,
				CPUPixels: pix,
				CPUStride: 8 * 4,
			})
			if !ok {
				t.Fatal("Register texture failed")
			}

			mats := gpu.NewMaterialRegistry()
			defer mats.Close()
			matH, ok := mats.Register(tc.desc)
			if !ok {
				t.Fatal("Register material failed")
			}

			sc := testScene(W, H, 1)
			sc.ClearColor = [4]float32{0, 0, 0, 1}
			sc.SceneFlags = scene.SceneFlagHasCustom
			// Non-axis rounded clip rect [24, 24, 48, 48] with radius 8 to exercise _etch_eval_clip_chain
			// (reading buffer(1) xforms and buffer(2) clips in Naga-generated MSL!).
			sc.Clips = []scene.ClipNode{{
				Rect:      [4]float32{24, 24, 48, 48},
				Radii:     [4]float32{8, 8, 8, 8},
				ParentIdx: scene.ClipNone,
				XFIdx:     0,
				Flags:     uint32(scene.ClipFlagUniform),
			}}
			// Params: tint in u0 (it.Param), gain in u1.x (sc.Params[1].Color[0]).
			sc.Params = []scene.ParamEntry{
				{},
				{Color: [4]float32{2.0, 0, 0, 0}},
			}
			sc.CustomBindings = []scene.CustomTexBinding{
				{},
				{MatID: gpu.MaterialID(matH), Tex: [4]uint16{gpu.TextureID(texH), 0, 0, 0}},
			}
			sc.Items = []scene.Item{{
				Geom:    [4]float32{8, 8, 80, 80},
				Color0:  [4]float32{1, 1, 1, 1},
				Param:   [4]float32{0.5, 1.0, 0.8, 1.0}, // u0 = tint
				Kind:    scene.PackItemKind(scene.KindCustom, 1, 0),
				ClipIdx: 0,
				Extra0:  6.0, // rounded box SDF on item too
			}}
			addTestBounds(sc)
			sc.Bounds[0].PSOBucket = scene.PackCustomRef(gpu.MaterialID(matH), 1)
			res := gpu.Resources{Textures: texReg, Materials: mats}

			if _, err := r.Render(sc, compileTestPlan(r, sc, scene.CullCPU, false), res); err != nil {
				t.Fatalf("Render: %v", err)
			}
			if err := r.Present(); err != nil {
				t.Fatalf("Present: %v", err)
			}
			out := make([]byte, W*H*4)
			r.Readback(out)

			// Inside clip [24..72, 24..72] at (48, 48): ~(102, 255, 102, 255).
			inPx := pxAt(out, W, 48, 48)
			if inPx[0] < 92 || inPx[0] > 112 || inPx[1] < 245 || inPx[2] < 92 || inPx[2] > 112 || inPx[3] < 250 {
				t.Fatalf("center pixel = %v, want ~(102, 255, 102, 255)", inPx)
			}
			// Outside clip at (14, 14) (inside item [8..88], outside clip [24..72]): clipped to clear black (0, 0, 0, 255).
			outPx := pxAt(out, W, 14, 14)
			if outPx[0] > 5 || outPx[1] > 5 || outPx[2] > 5 {
				t.Fatalf("clipped-out pixel (14,14) = %v, want ~(0, 0, 0, 255)", outPx)
			}
		})
	}
}
