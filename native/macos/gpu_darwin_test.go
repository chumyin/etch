//go:build darwin

package macos

import (
	"image"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/gpu/metal"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
)

func TestMacOSGPUInteropZeroCopy(t *testing.T) {
	t.Parallel()
	if MetalDevice() == 0 || MetalCommandQueue() == 0 {
		t.Fatal("expected non-zero MetalDevice and MetalCommandQueue")
	}

	if d := WrapMTLTexture(0x1234, 64, 32, gpu.TexFormatBGRA8Premul); d.Kind != gpu.ExternalHandleMTLTexture || d.Handle != 0x1234 {
		t.Fatalf("unexpected WrapMTLTexture desc: %+v", d)
	}
	if d := WrapIOSurfaceNV12(0x5678, 64, 48, gpu.YCbCrBT709, gpu.YCbCrRangeLimited); d.Kind != gpu.ExternalHandleIOSurface || d.Format != gpu.TexFormatNV12 || d.ColorSpace != gpu.YCbCrBT709 {
		t.Fatalf("unexpected WrapIOSurfaceNV12 desc: %+v", d)
	}

	dev, err := metal.SharedDevice()
	if err != nil {
		t.Fatalf("metal.SharedDevice: %v", err)
	}
	// Producer renders a known color into an IOSurface-backed offscreen renderer.
	prod, err := metal.NewIOSurfaceOffscreenRenderer(dev, 32, 32, 1)
	if err != nil {
		t.Fatalf("NewIOSurfaceOffscreenRenderer: %v", err)
	}
	defer prod.Destroy()

	prodSc := scene.NewScene(nil)
	prodSc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 32, 32, [4]float32{}, 0, scene.PackRGBA8(45, 195, 110, 255)),
	})
	if _, err := prod.Render(prodSc.Compile(image.Rect(0, 0, 32, 32), 1, 0), gpu.Resources{}); err != nil {
		t.Fatalf("prod.Render: %v", err)
	}
	_ = prod.Present()

	ioSurf := prod.OffscreenIOSurface()
	if ioSurf == 0 {
		t.Fatal("expected non-zero OffscreenIOSurface")
	}

	// Host engine Surface samples the IOSurface zero-copy through native/macos.WrapIOSurface.
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "metal"})
	defer rt.Close()

	h, ok := rt.Textures.Register(WrapIOSurface(ioSurf, 32, 32, gpu.TexFormatBGRA8Premul))
	if !ok {
		t.Fatal("Runtime.Textures.Register failed")
	}

	var built bool
	surf := engine.NewOffscreenSurface(engine.OffscreenSurfaceOptions{
		Runtime:          rt,
		Backend:          "metal",
		Width:            64,
		Height:           64,
		Scale:            1,
		NoResidencyTimer: true,
		Callbacks: engine.Callbacks{
			OnBuild: func(s *engine.Surface, _ input.DirtyScope) {
				if built {
					return
				}
				built = true
				sc := s.Scene()
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.ExternalImagePrimitiveRounded(0, h.ID, 8, 8, 32, 32, 0, 0, 1, 1, [4]float32{}, 0, scene.PrimFlagNormalizedUV|scene.PrimFlagFilterNearest).WithInlineColor(scene.PackRGBA8(255, 255, 255, 255)),
				})
			},
		},
	})
	defer surf.Detach()
	surf.MarkDirty(input.DirtyTree)
	surf.StepFrame(input.SurfaceEvent{Kind: input.SurfaceFrame})

	w, hh, pix := surf.Capture()
	if w != 64 || hh != 64 || len(pix) < 64*64*4 {
		t.Fatalf("Capture unexpected size %dx%d len=%d", w, hh, len(pix))
	}
	off := (24*w + 24) * 4
	if pix[off+0] != 45 || pix[off+1] != 195 || pix[off+2] != 110 || pix[off+3] != 255 {
		t.Fatalf("zero-copy IOSurface pixel mismatch: got %v, want [45 195 110 255]", pix[off:off+4])
	}

	// Direct BGRA surface allocation/release smoke.
	extraSurf := CreateIOSurfaceBGRA(16, 16)
	if extraSurf == 0 {
		t.Fatal("CreateIOSurfaceBGRA failed")
	}
	_ = IOSurfaceInUse(extraSurf)
	ReleaseIOSurface(extraSurf)
}
