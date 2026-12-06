package gpu

import (
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func compileGLSLFragForTest(t *testing.T, src string) []byte {
	t.Helper()
	glslc, err := exec.LookPath("glslc")
	if err != nil {
		t.Skipf("glslc unavailable: %v", err)
	}
	dir := t.TempDir()
	inPath := filepath.Join(dir, "custom.frag")
	outPath := filepath.Join(dir, "custom.frag.spv")
	if err := os.WriteFile(inPath, []byte(src), 0o644); err != nil {
		t.Fatalf("write glsl: %v", err)
	}
	cmd := exec.Command(glslc, "-O", "--target-env=vulkan1.2", "-fshader-stage=frag", inPath, "-o", outPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("glslc custom.frag failed: %v\n%s", err, out)
	}
	spv, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read spv: %v", err)
	}
	return spv
}

const vkCustomFragPreamble = `#version 450
layout(location = 0) in vec2 v_uv;
layout(location = 1) in vec2 v_local_px;
layout(location = 2) flat in vec2 v_size_px;
layout(location = 3) flat in vec4 v_color;
layout(location = 4) flat in vec4 v_u0;
layout(location = 5) flat in vec4 v_u1;
layout(location = 6) flat in vec4 v_u2;
layout(set = 1, binding = 0) uniform sampler2D tex0;
layout(set = 3, binding = 0) uniform sampler2D tex1;
layout(location = 0) out vec4 out_col;
`

func clampF32(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func TestCustomMaterialParityProceduralAndGPUIO(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 140, 100)

	reg := gpu.NewTextureRegistry()
	defer reg.Close()
	mats := gpu.NewMaterialRegistry()
	defer mats.Close()

	// Texture 0: 8x8 solid warm orange premul RGBA8.
	pix0 := make([]byte, 8*8*4)
	for i := 0; i < len(pix0); i += 4 {
		pix0[i+0], pix0[i+1], pix0[i+2], pix0[i+3] = 240, 120, 40, 255
	}
	t0, _ := reg.Register(gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         8,
		Height:        8,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     pix0,
		CPUStride:     8 * 4,
	})

	// Texture 1: 8x8 solid teal premul RGBA8.
	pix1 := make([]byte, 8*8*4)
	for i := 0; i < len(pix1); i += 4 {
		pix1[i+0], pix1[i+1], pix1[i+2], pix1[i+3] = 20, 200, 190, 255
	}
	t1, _ := reg.Register(gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         8,
		Height:        8,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     pix1,
		CPUStride:     8 * 4,
	})

	// Material 1: Procedural UV + u0 + u1 + color uniform mix (Premul).
	procSPV := compileGLSLFragForTest(t, vkCustomFragPreamble+`
void main() {
    float r = clamp(v_uv.x * v_u0.x + v_u1.x, 0.0, 1.0);
    float g = clamp(v_uv.y * v_u0.y + v_u1.y, 0.0, 1.0);
    float b = clamp(v_u2.z, 0.0, 1.0);
    out_col = vec4(r, g, b, 1.0) * v_color;
}
`)
	mProc, ok := mats.Register(gpu.MaterialDesc{
		Name:      "proc-gradient",
		BlendMode: gpu.MaterialBlendPremul,
		MSLSource: `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, sampler samp) {
    float r = clamp(in.uv.x * in.u0.x + in.u1.x, 0.0f, 1.0f);
    float g = clamp(in.uv.y * in.u0.y + in.u1.y, 0.0f, 1.0f);
    float b = clamp(in.u2.z, 0.0f, 1.0f);
    return float4(r, g, b, 1.0f) * in.color;
}`,
		SPIRV: procSPV,
		HLSLSource: `float4 etch_main(EtchFrag in) {
    float r = clamp(in.uv.x * in.u0.x + in.u1.x, 0.0, 1.0);
    float g = clamp(in.uv.y * in.u0.y + in.u1.y, 0.0, 1.0);
    float b = clamp(in.u2.z, 0.0, 1.0);
    return float4(r, g, b, 1.0) * in.color;
}`,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			r := clampF32(in.UV[0]*in.U0[0] + in.U1[0])
			g := clampF32(in.UV[1]*in.U0[1] + in.U1[1])
			b := clampF32(in.U2[2])
			return [4]float32{r * in.Color[0], g * in.Color[1], b * in.Color[2], in.Color[3]}
		},
	})
	if !ok {
		t.Fatal("Register(mProc) failed")
	}

	// Material 2: Dual-texture mix (tex0, tex1) with blend factor u0.x and FilterNearest.
	mixSPV := compileGLSLFragForTest(t, vkCustomFragPreamble+`
void main() {
    vec4 a = texture(tex0, v_uv);
    vec4 b = texture(tex1, v_uv);
    out_col = mix(a, b, clamp(v_u0.x, 0.0, 1.0)) * v_color;
}
`)
	mMix, ok := mats.Register(gpu.MaterialDesc{
		Name:            "dual-tex-mix",
		ExpectsTextures: 2,
		BlendMode:       gpu.MaterialBlendPremul,
		MSLSource: `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, sampler samp) {
    float4 a = tex0.sample(samp, in.uv);
    float4 b = tex1.sample(samp, in.uv);
    return mix(a, b, clamp(in.u0.x, 0.0f, 1.0f)) * in.color;
}`,
		SPIRV: mixSPV,
		HLSLSource: `float4 etch_main(EtchFrag in) {
    float4 a = tex0.Sample(samp, in.uv);
    float4 b = tex1.Sample(samp, in.uv);
    return lerp(a, b, clamp(in.u0.x, 0.0, 1.0)) * in.color;
}`,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			a := in.SampleTex0(in.UV[0], in.UV[1])
			b := in.SampleTex1(in.UV[0], in.UV[1])
			t := clampF32(in.U0[0])
			return [4]float32{
				(a[0]*(1-t) + b[0]*t) * in.Color[0],
				(a[1]*(1-t) + b[1]*t) * in.Color[1],
				(a[2]*(1-t) + b[2]*t) * in.Color[2],
				(a[3]*(1-t) + b[3]*t) * in.Color[3],
			}
		},
	})
	if !ok {
		t.Fatal("Register(mMix) failed")
	}

	// Material 3: Additive blend overlay testing MaterialBlendAdd.
	addSPV := compileGLSLFragForTest(t, vkCustomFragPreamble+`
void main() {
    out_col = vec4(v_u0.r, v_u0.g, v_u0.b, v_u0.a);
}
`)
	mAdd, ok := mats.Register(gpu.MaterialDesc{
		Name:      "add-glow",
		BlendMode: gpu.MaterialBlendAdd,
		MSLSource: `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, sampler samp) {
    return float4(in.u0.r, in.u0.g, in.u0.b, in.u0.a);
}`,
		SPIRV: addSPV,
		HLSLSource: `float4 etch_main(EtchFrag in) {
    return float4(in.u0.r, in.u0.g, in.u0.b, in.u0.a);
}`,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			return in.U0
		},
	})
	if !ok {
		t.Fatal("Register(mAdd) failed")
	}

	sc := scene.NewScene(nil)
	pid, _ := sc.Params().Alloc(scene.ParamEntry{
		Color:   [4]float32{0.1, 0.2, 0, 1},
		Scalars: [4]float32{0, 0, 0.6, 0},
	})
	bid, _ := sc.CustomBindings().Alloc(t0.ID, t1.ID)

	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 140, 100, [4]float32{}, 0, scene.PackRGBA8(16, 18, 24, 255)),
		scene.CustomPrimitive(0, mProc.ID, 8, 8, 48, 40, [4]float32{}, [4]float32{0.8, 0.7, 0, 0}, pid, 0, scene.PackRGBA8(255, 255, 255, 255), 0),
		scene.CustomPrimitiveMultiTex(0, mMix.ID, 64, 8, 48, 40, [4]float32{}, [4]float32{0.5, 0, 0, 0}, 0, bid, scene.PackRGBA8(255, 255, 255, 255), scene.PrimFlagFilterNearest),
		scene.InlineRectPrimitive(0, 8, 56, 48, 32, [4]float32{}, 0, scene.PackRGBA8(40, 80, 120, 255)),
		scene.CustomPrimitive(0, mAdd.ID, 16, 60, 32, 24, [4]float32{}, [4]float32{0.2, 0.2, 0.2, 0.0}, 0, 0, scene.PackRGBA8(255, 255, 255, 255), 0),
	})

	res := gpu.Resources{Textures: reg, Materials: mats}
	swR, err := OpenOffscreen("software", vp.Dx(), vp.Dy(), 1)
	if err != nil {
		t.Fatalf("OpenOffscreen software: %v", err)
	}
	defer swR.Destroy()
	swPlan := sc.Compile(vp, 1, 0)
	swStats, err := swR.Render(swPlan, res)
	if err != nil {
		t.Fatalf("software Render: %v", err)
	}
	_ = swR.Present()
	if swStats.CustomDraws != 3 {
		t.Fatalf("software CustomDraws = %d, want 3", swStats.CustomDraws)
	}
	swPix := make([]byte, vp.Dx()*vp.Dy()*4)
	if _, _, _, ok := swR.(gpu.ReadbackRenderer).Readback(swPix); !ok {
		t.Fatal("software Readback failed")
	}

	var backends []string
	if runtime.GOOS == "darwin" {
		backends = append(backends, "metal")
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		backends = append(backends, "vulkan")
	}
	for _, b := range backends {
		b := b
		t.Run(b, func(t *testing.T) {
			r, err := OpenOffscreen(b, vp.Dx(), vp.Dy(), 1)
			if err != nil {
				t.Skipf("%s OpenOffscreen unavailable: %v", b, err)
			}
			defer r.Destroy()
			if !r.Caps().CustomShaders {
				t.Fatalf("%s Caps.CustomShaders = false, want true", b)
			}
			plan := sc.Compile(vp, 1, 0)
			st, err := r.Render(plan, res)
			if err != nil {
				t.Fatalf("%s Render: %v", b, err)
			}
			if err := r.Present(); err != nil {
				t.Fatalf("%s Present: %v", b, err)
			}
			if st.CustomDraws != 3 {
				t.Fatalf("%s CustomDraws = %d, want 3", b, st.CustomDraws)
			}
			got := make([]byte, vp.Dx()*vp.Dy()*4)
			if _, _, _, ok := r.(gpu.ReadbackRenderer).Readback(got); !ok {
				t.Fatalf("%s Readback failed", b)
			}
			assertPixelParity(t, "software-vs-"+b+" custom-material-f1", vp, swPix, got, 2)

			// Verify Material.Update hot-swap bumps pipeline gen and Texture.Update reflects cleanly.
			pix0v2 := make([]byte, 8*8*4)
			for i := 0; i < len(pix0v2); i += 4 {
				pix0v2[i+0], pix0v2[i+1], pix0v2[i+2], pix0v2[i+3] = 200, 40, 220, 255
			}
			t0v2, _ := reg.Update(t0, gpu.ExternalTextureDesc{
				Kind:          gpu.ExternalHandleSoftwareBuffer,
				Width:         8,
				Height:        8,
				Format:        gpu.TexFormatRGBA8Premul,
				Premultiplied: true,
				CPUPixels:     pix0v2,
				CPUStride:     8 * 4,
			})
			_ = t0v2
			mAddV2SPV := compileGLSLFragForTest(t, vkCustomFragPreamble+`
void main() {
    out_col = vec4(0.1, 0.3, 0.1, 0.0);
}
`)
			_, ok = mats.Update(mAdd, gpu.MaterialDesc{
				Name:      "add-glow-v2",
				BlendMode: gpu.MaterialBlendAdd,
				MSLSource: `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, sampler samp) {
    return float4(0.1f, 0.3f, 0.1f, 0.0f);
}`,
				SPIRV: mAddV2SPV,
				HLSLSource: `float4 etch_main(EtchFrag in) {
    return float4(0.1, 0.3, 0.1, 0.0);
}`,
				SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
					return [4]float32{0.1, 0.3, 0.1, 0.0}
				},
			})
			if !ok {
				t.Fatal("mats.Update failed")
			}

			got2 := renderWithBackend(t, r, sc, res, vp)
			swPix2 := renderWithBackend(t, swR, sc, res, vp)
			assertPixelParity(t, "software-vs-"+b+" custom-material-f2", vp, swPix2, got2, 2)

			// Restore v1 state so subsequent subtests see consistent materials/textures.
			_, _ = reg.Update(t0, gpu.ExternalTextureDesc{
				Kind: gpu.ExternalHandleSoftwareBuffer, Width: 8, Height: 8, Format: gpu.TexFormatRGBA8Premul, Premultiplied: true, CPUPixels: pix0, CPUStride: 32,
			})
			_, _ = mats.Update(mAdd, gpu.MaterialDesc{
				Name:      "add-glow",
				BlendMode: gpu.MaterialBlendAdd,
				MSLSource: `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, sampler samp) { return float4(in.u0.r, in.u0.g, in.u0.b, in.u0.a); }`,
				SPIRV:     addSPV,
				HLSLSource: `float4 etch_main(EtchFrag in) { return float4(in.u0.r, in.u0.g, in.u0.b, in.u0.a); }`,
				SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
					return in.U0
				},
			})
		})
	}
}

func TestCustomMaterialBidirectionalGPUIOExportChain(t *testing.T) {
	t.Parallel()
	vpA := image.Rect(0, 0, 64, 64)
	vpB := image.Rect(0, 0, 96, 80)

	reg := gpu.NewTextureRegistry()
	defer reg.Close()
	mats := gpu.NewMaterialRegistry()
	defer mats.Close()

	// Source external texture: solid green.
	srcPix := make([]byte, 8*8*4)
	for i := 0; i < len(srcPix); i += 4 {
		srcPix[i+0], srcPix[i+1], srcPix[i+2], srcPix[i+3] = 20, 220, 40, 255
	}
	srcTex, _ := reg.Register(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 8, Height: 8, Format: gpu.TexFormatRGBA8Premul, Premultiplied: true, CPUPixels: srcPix, CPUStride: 32,
	})

	// Stage 1 material: renders into PassExport (ExportOnly: true), transforming tex0 + adding red channel = u0.r.
	stage1SPV := compileGLSLFragForTest(t, vkCustomFragPreamble+`
void main() {
    vec4 t = texture(tex0, v_uv);
    out_col = vec4(clamp(t.r + v_u0.r, 0.0, 1.0), t.g, t.b, 1.0);
}
`)
	mat1, _ := mats.Register(gpu.MaterialDesc{
		Name:      "export-producer",
		BlendMode: gpu.MaterialBlendOpaque,
		MSLSource: `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, sampler samp) {
    float4 t = tex0.sample(samp, in.uv);
    return float4(clamp(t.r + in.u0.r, 0.0f, 1.0f), t.g, t.b, 1.0f);
}`,
		SPIRV: stage1SPV,
		HLSLSource: `float4 etch_main(EtchFrag in) {
    float4 t = tex0.Sample(samp, in.uv);
    return float4(clamp(t.r + in.u0.r, 0.0, 1.0), t.g, t.b, 1.0);
}`,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			t := in.SampleTex0(in.UV[0], in.UV[1])
			return [4]float32{clampF32(t[0] + in.U0[0]), t[1], t[2], 1}
		},
	})

	// Stage 2 material: reads the zero-copy PassExport texture and swaps R<->B!
	stage2SPV := compileGLSLFragForTest(t, vkCustomFragPreamble+`
void main() {
    vec4 t = texture(tex0, v_uv);
    out_col = vec4(t.b, t.g, t.r, t.a);
}
`)
	mat2, _ := mats.Register(gpu.MaterialDesc{
		Name:      "export-consumer-swizzle",
		BlendMode: gpu.MaterialBlendPremul,
		MSLSource: `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, sampler samp) {
    float4 t = tex0.sample(samp, in.uv);
    return float4(t.b, t.g, t.r, t.a);
}`,
		SPIRV: stage2SPV,
		HLSLSource: `float4 etch_main(EtchFrag in) {
    float4 t = tex0.Sample(samp, in.uv);
    return float4(t.b, t.g, t.r, t.a);
}`,
		SoftwareFrag: func(in gpu.CustomFragInput) [4]float32 {
			t := in.SampleTex0(in.UV[0], in.UV[1])
			return [4]float32{t[2], t[1], t[0], t[3]}
		},
	})

	scA := scene.NewScene(nil)
	expLayer, _ := scA.Layers().Alloc(scene.LayerDesc{
		Parent:     0,
		Flags:      scene.LayerVisible | scene.LayerExportTexture | scene.LayerExportOnly,
		Opacity:    1,
		ExportID:   42,
		ClipBounds: geom.RectF{X: 0, Y: 0, W: 64, H: 64},
	})
	scA.AllocChunk(expLayer, 0, []scene.Primitive{
		scene.CustomPrimitive(expLayer, mat1.ID, 0, 0, 64, 64, [4]float32{}, [4]float32{0.6, 0, 0, 0}, 0, srcTex.ID, scene.PackRGBA8(255, 255, 255, 255), scene.PrimFlagFilterNearest),
	})

	var backends []string
	backends = append(backends, "software")
	if runtime.GOOS == "darwin" {
		backends = append(backends, "metal")
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		backends = append(backends, "vulkan")
	}

	var refPix []byte
	for _, b := range backends {
		rA, err := OpenOffscreen(b, vpA.Dx(), vpA.Dy(), 1)
		if err != nil {
			t.Skipf("%s OpenOffscreen A unavailable: %v", b, err)
		}
		resA := gpu.Resources{Textures: reg, Materials: mats}
		planA := scA.Compile(vpA, 1, 0)
		if _, err := rA.Render(planA, resA); err != nil {
			rA.Destroy()
			t.Fatalf("%s rA.Render: %v", b, err)
		}
		_ = rA.Present()

		epReader, ok := rA.(gpu.ExportPassReader)
		if !ok {
			rA.Destroy()
			t.Fatalf("%s does not implement ExportPassReader", b)
		}
		expDesc, ok := epReader.ExportPassTexture(42)
		if !ok || expDesc.Width != 64 || expDesc.Height != 64 {
			rA.Destroy()
			t.Fatalf("%s ExportPassTexture(42) failed: (%+v, %v)", b, expDesc, ok)
		}
		expTexH, ok := reg.Register(expDesc)
		if !ok {
			rA.Destroy()
			t.Fatalf("reg.Register(expDesc) failed")
		}

		// Consumer Renderer B on the same backend samples zero-copy exported PassExport texture via CustomMaterial 2.
		rB, err := OpenOffscreen(b, vpB.Dx(), vpB.Dy(), 1)
		if err != nil {
			reg.DeleteHandle(expTexH)
			rA.Destroy()
			t.Skipf("%s OpenOffscreen B unavailable: %v", b, err)
		}
		scB := scene.NewScene(nil)
		scB.AllocChunk(0, 0, []scene.Primitive{
			scene.InlineRectPrimitive(0, 0, 0, 96, 80, [4]float32{}, 0, scene.PackRGBA8(10, 12, 16, 255)),
			scene.CustomPrimitive(0, mat2.ID, 12, 10, 64, 64, [4]float32{}, [4]float32{}, 0, expTexH.ID, scene.PackRGBA8(255, 255, 255, 255), scene.PrimFlagFilterNearest),
		})
		resB := gpu.Resources{Textures: reg, Materials: mats}
		gotB := renderWithBackend(t, rB, scB, resB, vpB)

		reg.DeleteHandle(expTexH)
		rB.Destroy()
		rA.Destroy()

		if b == "software" {
			refPix = gotB
			// Verify channel swizzle took effect at (24, 24): originally R~173 G~220 B~40 -> swapped B=173, G=220, R=40!
			off := (24*vpB.Dx() + 24) * 4
			if refPix[off+0] > 60 || refPix[off+1] < 200 || refPix[off+2] < 150 || refPix[off+3] != 255 {
				t.Fatalf("unexpected swizzled pixel in software export chain at (24,24): %v", refPix[off:off+4])
			}
		} else {
			assertPixelParity(t, "software-vs-"+b+" custom-bidirectional-export", vpB, refPix, gotB, 2)
		}
	}
}
