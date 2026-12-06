package gpu

import (
	"image"
	"runtime"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

func renderWithBackend(t *testing.T, r gpu.Renderer, sc *scene.Scene, res gpu.Resources, vp image.Rectangle) []byte {
	t.Helper()
	plan := sc.Compile(vp, 1, 0)
	if _, err := r.Render(plan, res); err != nil {
		t.Fatalf("%s Render: %v", r.Caps().Backend, err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("%s Present: %v", r.Caps().Backend, err)
	}
	rr, ok := r.(gpu.ReadbackRenderer)
	if !ok {
		t.Fatalf("%s does not implement ReadbackRenderer", r.Caps().Backend)
	}
	pix := make([]byte, vp.Dx()*vp.Dy()*4)
	if _, _, _, ok := rr.Readback(pix); !ok {
		t.Fatalf("%s Readback failed", r.Caps().Backend)
	}
	return pix
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func assertPixelParity(t *testing.T, name string, vp image.Rectangle, ref, got []byte, limit int) {
	t.Helper()
	var maxDelta, maxIdx int
	for i := range ref {
		d := absDiff(ref[i], got[i])
		if d > maxDelta {
			maxDelta = d
			maxIdx = i
		}
	}
	if maxDelta > limit {
		px := maxIdx / 4
		t.Fatalf("%s parity exceeded <= %d/255: maxDelta=%d at (%d,%d) ref=%v got=%v",
			name, limit, maxDelta, px%vp.Dx(), px/vp.Dx(), ref[px*4:px*4+4], got[px*4:px*4+4])
	}
	t.Logf("%s parity maxDelta=%d/255", name, maxDelta)
}

func TestGPUIOParityExternalTexturesAndNV12(t *testing.T) {
	t.Parallel()
	vp := image.Rect(0, 0, 160, 120)
	reg := gpu.NewTextureRegistry()
	defer reg.Close()

	// 1. RGBA8 texture (16x16 gradient).
	rgbaPix := make([]byte, 16*16*4)
	for y := range 16 {
		for x := range 16 {
			off := (y*16 + x) * 4
			rgbaPix[off+0] = uint8(x * 16)
			rgbaPix[off+1] = uint8(y * 16)
			rgbaPix[off+2] = 200
			rgbaPix[off+3] = 255
		}
	}
	hRGBA, _ := reg.Register(gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         16,
		Height:        16,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     rgbaPix,
		CPUStride:     16 * 4,
	})

	// 2. BGRA8 texture (8x8 solid cyan in BGRA: B=240, G=180, R=30, A=255).
	bgraPix := make([]byte, 8*8*4)
	for i := 0; i < len(bgraPix); i += 4 {
		bgraPix[i+0] = 240 // B
		bgraPix[i+1] = 180 // G
		bgraPix[i+2] = 30  // R
		bgraPix[i+3] = 255 // A
	}
	hBGRA, _ := reg.Register(gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         8,
		Height:        8,
		Format:        gpu.TexFormatBGRA8Premul,
		Premultiplied: true,
		CPUPixels:     bgraPix,
		CPUStride:     8 * 4,
	})

	// 3. NV12 BT.709 limited-range (8x8: warm orange Y=160, Cb=70, Cr=190).
	yLimited := make([]byte, 8*8)
	uvLimited := make([]byte, 4*4*2)
	for i := range yLimited {
		yLimited[i] = 160
	}
	for i := 0; i < len(uvLimited); i += 2 {
		uvLimited[i+0] = 70  // Cb
		uvLimited[i+1] = 190 // Cr
	}
	hNV12Lim, _ := reg.Register(gpu.ExternalTextureDesc{
		Kind:            gpu.ExternalHandleSoftwareBuffer,
		Width:           8,
		Height:          8,
		Format:          gpu.TexFormatNV12,
		ColorSpace:      gpu.YCbCrBT709,
		Range:           gpu.YCbCrRangeLimited,
		CPUPixels:       yLimited,
		CPUStride:       8,
		CPUChroma:       uvLimited,
		CPUChromaStride: 8,
	})

	// 4. NV12 BT.601 full-range (8x8: teal Y=140, Cb=180, Cr=80).
	yFull := make([]byte, 8*8)
	uvFull := make([]byte, 4*4*2)
	for i := range yFull {
		yFull[i] = 140
	}
	for i := 0; i < len(uvFull); i += 2 {
		uvFull[i+0] = 180
		uvFull[i+1] = 80
	}
	hNV12Full, _ := reg.Register(gpu.ExternalTextureDesc{
		Kind:            gpu.ExternalHandleSoftwareBuffer,
		Width:           8,
		Height:          8,
		Format:          gpu.TexFormatNV12,
		ColorSpace:      gpu.YCbCrBT601,
		Range:           gpu.YCbCrRangeFull,
		CPUPixels:       yFull,
		CPUStride:       8,
		CPUChroma:       uvFull,
		CPUChromaStride: 8,
	})

	sc := scene.NewScene(nil)
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(16, 18, 24, 255)),
		scene.ExternalImagePrimitiveRounded(0, hRGBA.ID, 10, 10, 48, 48, 0, 0, 1, 1, [4]float32{6, 6, 6, 6}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagSquircle).WithInlineColor(scene.PackRGBA8(255, 255, 255, 255)),
		scene.ExternalImagePrimitiveRounded(0, hBGRA.ID, 68, 10, 32, 32, 0, 0, 1, 1, [4]float32{4, 4, 4, 4}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagBevel|scene.PrimFlagFilterNearest).WithInlineColor(scene.PackRGBA8(255, 255, 255, 255)),
		scene.ExternalImagePrimitiveRounded(0, hNV12Lim.ID, 10, 66, 48, 40, 0, 0, 1, 1, [4]float32{5, 5, 5, 5}, 0, scene.PrimFlagNormalizedUV).WithInlineColor(scene.PackRGBA8(255, 255, 255, 255)),
		scene.ExternalImagePrimitiveRounded(0, hNV12Full.ID, 68, 66, 48, 40, 0, 0, 1, 1, [4]float32{}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest).WithInlineColor(scene.PackRGBA8(255, 255, 255, 255)),
	})

	res := gpu.Resources{Textures: reg}
	swR, err := OpenOffscreen("software", vp.Dx(), vp.Dy(), 1)
	if err != nil {
		t.Fatalf("OpenOffscreen software: %v", err)
	}
	defer swR.Destroy()
	swPix := renderWithBackend(t, swR, sc, res, vp)

	// Verify BGRA pixel R/B swizzle actually produced R=30, G=180, B=240 at (80, 24).
	bgraOff := (24*vp.Dx() + 80) * 4
	if absDiff(swPix[bgraOff+0], 30) > 1 || absDiff(swPix[bgraOff+1], 180) > 1 || absDiff(swPix[bgraOff+2], 240) > 1 {
		t.Fatalf("BGRA swizzle check failed: got %v, want ~[30 180 240 255]", swPix[bgraOff:bgraOff+4])
	}

	if runtime.GOOS == "darwin" {
		mtlR, err := OpenOffscreen("metal", vp.Dx(), vp.Dy(), 1)
		if err != nil {
			t.Fatalf("OpenOffscreen metal: %v", err)
		}
		defer mtlR.Destroy()
		if !mtlR.Caps().ExternalTexture || !mtlR.Caps().ExternalYCbCr {
			t.Fatalf("expected Metal Caps ExternalTexture+ExternalYCbCr true, got %+v", mtlR.Caps())
		}
		mtlPix := renderWithBackend(t, mtlR, sc, res, vp)
		assertPixelParity(t, "software vs metal External+NV12", vp, swPix, mtlPix, 2)
	}

	if vkR, err := OpenOffscreen("vulkan", vp.Dx(), vp.Dy(), 1); err == nil {
		defer vkR.Destroy()
		if !vkR.Caps().ExternalTexture || !vkR.Caps().ExternalYCbCr {
			t.Fatalf("expected Vulkan Caps ExternalTexture+ExternalYCbCr true, got %+v", vkR.Caps())
		}
		vkPix := renderWithBackend(t, vkR, sc, res, vp)
		assertPixelParity(t, "software vs vulkan External+NV12", vp, swPix, vkPix, 2)

		// Frame 2: dynamic reg.Update on NV12 + RGBA8 must update cleanly without stale plane barriers.
		updated := make([]byte, 16*16*4)
		for i := 0; i < len(updated); i += 4 {
			updated[i+0], updated[i+1], updated[i+2], updated[i+3] = 250, 20, 40, 255
		}
		_, _ = reg.Update(hRGBA, gpu.ExternalTextureDesc{
			Kind:          gpu.ExternalHandleSoftwareBuffer,
			Width:         16,
			Height:        16,
			Format:        gpu.TexFormatRGBA8Premul,
			Premultiplied: true,
			CPUPixels:     updated,
			CPUStride:     16 * 4,
		})
		swPix2 := renderWithBackend(t, swR, sc, res, vp)
		vkPix2 := renderWithBackend(t, vkR, sc, res, vp)
		assertPixelParity(t, "software vs vulkan External update frame 2", vp, swPix2, vkPix2, 2)
	} else {
		t.Logf("vulkan offscreen unavailable on host, skipping vulkan parity: %v", err)
	}
}

func TestGPUIOOffscreenRenderTargetRoundtripAndPassExport(t *testing.T) {
	t.Parallel()
	backends := []string{"software"}
	if runtime.GOOS == "darwin" {
		backends = append(backends, "metal")
	}
	if probeVK, err := OpenOffscreen("vulkan", 16, 16, 1); err == nil {
		probeVK.Destroy()
		backends = append(backends, "vulkan")
	}
	for _, backendName := range backends {
		t.Run(backendName, func(t *testing.T) {
			vpA := image.Rect(0, 0, 64, 64)
			vpB := image.Rect(0, 0, 128, 96)

			// Scene A renders into offscreen target, then exported zero-copy into Scene B.
			rA, err := OpenOffscreen(backendName, vpA.Dx(), vpA.Dy(), 1)
			if err != nil {
				t.Fatalf("OpenOffscreen A (%s): %v", backendName, err)
			}
			defer rA.Destroy()

			scA := scene.NewScene(nil)
			scA.AllocChunk(0, 0, []scene.Primitive{
				scene.InlineRectPrimitive(0, 0, 0, 64, 64, [4]float32{}, 0, scene.PackRGBA8(220, 40, 60, 255)),
				scene.InlineRectPrimitive(0, 16, 16, 32, 32, [4]float32{}, 0, scene.PackRGBA8(40, 200, 100, 255)),
			})
			planA := scA.Compile(vpA, 1, 0)
			if _, err := rA.Render(planA, gpu.Resources{}); err != nil {
				t.Fatalf("Render A: %v", err)
			}
			_ = rA.Present()

			exporter, ok := rA.(gpu.OffscreenTargetExporter)
			if !ok {
				t.Fatalf("%s does not implement OffscreenTargetExporter", backendName)
			}
			descA, ok := exporter.ExportOffscreenTexture()
			if !ok || descA.Width != 64 || descA.Height != 64 {
				t.Fatalf("ExportOffscreenTexture failed: ok=%v desc=%+v", ok, descA)
			}

			// Host renderer B samples Scene A's texture AND renders a mirrored PassExport (ID=7) + detached ExportOnly PassExport (ID=9).
			rB, err := OpenOffscreen(backendName, vpB.Dx(), vpB.Dy(), 1)
			if err != nil {
				t.Fatalf("OpenOffscreen B (%s): %v", backendName, err)
			}
			defer rB.Destroy()

			reg := gpu.NewTextureRegistry()
			defer reg.Close()
			texA, _ := reg.Register(descA)

			scB := scene.NewScene(nil)
			mirroredL, _ := scB.Layers().Alloc(scene.LayerDesc{
				Parent:    0,
				Flags:     scene.LayerVisible | scene.LayerExportTexture,
				Opacity:   1,
				Transform: scene.IdentityTransform(),
				ExportID:  7,
			})
			detachedL, _ := scB.Layers().Alloc(scene.LayerDesc{
				Parent:    0,
				Flags:     scene.LayerVisible | scene.LayerExportTexture | scene.LayerExportOnly,
				Opacity:   1,
				Transform: scene.IdentityTransform(),
				ExportID:  9,
			})
			scB.AllocChunk(0, 0, []scene.Primitive{
				scene.InlineRectPrimitive(0, 0, 0, 128, 96, [4]float32{}, 0, scene.PackRGBA8(10, 20, 30, 255)),
				scene.ExternalImagePrimitiveRounded(0, texA.ID, 8, 8, 64, 64, 0, 0, 1, 1, [4]float32{}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest).WithInlineColor(scene.PackRGBA8(255, 255, 255, 255)),
			})
			scB.AllocChunk(mirroredL, 1, []scene.Primitive{
				scene.InlineRectPrimitive(mirroredL, 80, 12, 32, 32, [4]float32{}, 0, scene.PackRGBA8(30, 90, 240, 255)),
			})
			scB.AllocChunk(detachedL, 2, []scene.Primitive{
				// Intentionally placed outside Scene B's 128x96 viewport.
				scene.InlineRectPrimitive(detachedL, 500, 400, 24, 24, [4]float32{}, 0, scene.PackRGBA8(250, 210, 20, 255)),
			})

			pixB := renderWithBackend(t, rB, scB, gpu.Resources{Textures: reg}, vpB)

			// Verify Scene A green center landed at (40, 40) inside Scene B.
			offGreen := (40*vpB.Dx() + 40) * 4
			if absDiff(pixB[offGreen+0], 40) > 2 || absDiff(pixB[offGreen+1], 200) > 2 || absDiff(pixB[offGreen+2], 100) > 2 {
				t.Fatalf("%s offscreen texture center mismatch: got %v, want ~[40 200 100 255]", backendName, pixB[offGreen:offGreen+4])
			}
			// Verify mirrored PassExport ID=7 landed on main surface at (96, 28).
			offMirrored := (28*vpB.Dx() + 96) * 4
			if absDiff(pixB[offMirrored+0], 30) > 2 || absDiff(pixB[offMirrored+1], 90) > 2 || absDiff(pixB[offMirrored+2], 240) > 2 {
				t.Fatalf("%s mirrored PassExport mismatch on main surface: got %v, want ~[30 90 240 255]", backendName, pixB[offMirrored:offMirrored+4])
			}

			// Verify ReadbackExportPass for both ID=7 and detached ExportOnly ID=9.
			passReader, ok := rB.(gpu.ExportPassReader)
			if !ok {
				t.Fatalf("%s does not implement ExportPassReader", backendName)
			}
			pass7 := make([]byte, 32*32*4)
			_, w7, h7, ok7 := passReader.ReadbackExportPass(7, pass7)
			if !ok7 || w7 != 32 || h7 != 32 || absDiff(pass7[2], 240) > 2 {
				t.Fatalf("%s ReadbackExportPass(7) failed: ok=%v %dx%d px0=%v", backendName, ok7, w7, h7, pass7[:4])
			}
			pass9 := make([]byte, 24*24*4)
			_, w9, h9, ok9 := passReader.ReadbackExportPass(9, pass9)
			if !ok9 || w9 != 24 || h9 != 24 || absDiff(pass9[0], 250) > 2 || absDiff(pass9[1], 210) > 2 || absDiff(pass9[2], 20) > 2 {
				t.Fatalf("%s ReadbackExportPass(9) detached failed: ok=%v %dx%d px0=%v", backendName, ok9, w9, h9, pass9[:4])
			}
			if d9, ok := passReader.ExportPassTexture(9); !ok || d9.Width != 24 || d9.Height != 24 || d9.Handle == 0 && len(d9.CPUPixels) == 0 {
				t.Fatalf("%s ExportPassTexture(9) invalid: ok=%v desc=%+v", backendName, ok, d9)
			}
		})
	}
}
