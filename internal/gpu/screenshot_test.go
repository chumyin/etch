package gpu

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestEncodeScreenshotPNGUnpremulAndCrop(t *testing.T) {
	const w, h = 4, 4
	rgba := make([]byte, w*h*4)
	// Row 1, Col 1: semi-transparent red (NRGBA 200, 100, 50, 128) -> premul ~(100, 50, 25, 128)
	// Row 1, Col 2: opaque blue (0, 0, 255, 255)
	setPremul := func(x, y int, r, g, b, a uint8) {
		i := (y*w + x) * 4
		rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = r, g, b, a
	}
	setPremul(1, 1, 100, 50, 25, 128)
	setPremul(2, 1, 0, 0, 255, 255)

	pngBytes, sha, _, err := EncodeScreenshotPNG(rgba, w*4, w, h, image.Rect(1, 1, 3, 2))
	if err != nil {
		t.Fatalf("EncodeScreenshotPNG: %v", err)
	}
	if len(sha) != 64 {
		t.Fatalf("unexpected sha256 len %d", len(sha))
	}

	decoded, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	if decoded.Bounds().Dx() != 2 || decoded.Bounds().Dy() != 1 {
		t.Fatalf("decoded bounds = %v, want 2x1", decoded.Bounds())
	}
	c0 := color.NRGBAModel.Convert(decoded.At(0, 0)).(color.NRGBA)
	if c0.A != 128 || c0.R < 198 || c0.R > 201 || c0.G < 99 || c0.G > 101 || c0.B < 49 || c0.B > 51 {
		t.Fatalf("unexpected unpremultiplied pixel 0: %+v", c0)
	}
	c1 := color.NRGBAModel.Convert(decoded.At(1, 0)).(color.NRGBA)
	if c1 != (color.NRGBA{R: 0, G: 0, B: 255, A: 255}) {
		t.Fatalf("unexpected opaque pixel 1: %+v", c1)
	}
}

func TestResolveCropRectModes(t *testing.T) {
	// Node bounds + pad with scale 2x
	node := &ctl.Rect{X: 10, Y: 20, W: 30, H: 40}
	cropPx, cropDIP, err := ResolveCropRect(ctl.ScreenshotRequest{NodeID: 5, Pad: 2}, 200, 200, 2, node)
	if err != nil {
		t.Fatalf("ResolveCropRect node: %v", err)
	}
	if cropPx != image.Rect(16, 36, 84, 124) {
		t.Fatalf("cropPx = %v, want (16,36)-(84,124)", cropPx)
	}
	if cropDIP == nil || cropDIP.X != 8 || cropDIP.Y != 18 || cropDIP.W != 34 || cropDIP.H != 44 {
		t.Fatalf("cropDIP = %+v", cropDIP)
	}

	// Out-of-bounds should return error cleanly.
	if _, _, err := ResolveCropRect(ctl.ScreenshotRequest{CropPx: &[4]int{300, 300, 10, 10}}, 200, 200, 1, nil); err == nil {
		t.Fatal("expected out-of-bounds crop error")
	}
}

func TestCaptureCacheReuseResizeAndWriteFile(t *testing.T) {
	sc := scene.NewScene(nil)
	sc.AllocChunk(0, 0, []scene.Primitive{
		scene.InlineRectPrimitive(0, 0, 0, 64, 48, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
		scene.InlineRectPrimitive(0, 4, 4, 20, 12, [4]float32{}, 0, scene.PackRGBA8(255, 0, 0, 255)),
	})

	var cache CaptureCache
	defer cache.Close()

	plan := sc.Compile(image.Rect(0, 0, 64, 48), 1, 0)
	MarkFullSyncPlan(plan)

	rgba1, stride1, be1, _, err := cache.CapturePlan("software", plan, gpu.Resources{}, 64, 48, 1)
	if err != nil {
		t.Fatalf("CapturePlan 1: %v", err)
	}
	if be1 != "software" || stride1 != 64*4 || len(rgba1) != 64*48*4 {
		t.Fatalf("unexpected capture 1 metadata: be=%q stride=%d len=%d", be1, stride1, len(rgba1))
	}
	firstRenderer := cache.r

	// Same backend & size should reuse the exact renderer instance.
	_, _, _, _, err = cache.CapturePlan("software", plan, gpu.Resources{}, 64, 48, 1)
	if err != nil {
		t.Fatalf("CapturePlan 2: %v", err)
	}
	if cache.r != firstRenderer {
		t.Fatal("expected CaptureCache to reuse renderer for same backend & size")
	}

	// Resize should call Resize cleanly without reallocating renderer on software.
	plan2 := sc.Compile(image.Rect(0, 0, 80, 60), 1, 0)
	MarkFullSyncPlan(plan2)
	rgba3, _, _, _, err := cache.CapturePlan("software", plan2, gpu.Resources{}, 80, 60, 1)
	if err != nil {
		t.Fatalf("CapturePlan 3 resize: %v", err)
	}
	pngBytes, _, _, err := EncodeScreenshotPNG(rgba3, 80*4, 80, 60, image.Rect(0, 0, 80, 60))
	if err != nil {
		t.Fatalf("EncodeScreenshotPNG: %v", err)
	}

	outPath := filepath.Join(t.TempDir(), "sub", "shot.png")
	if err := WriteScreenshotFile(outPath, pngBytes); err != nil {
		t.Fatalf("WriteScreenshotFile: %v", err)
	}
	diskBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(diskBytes, pngBytes) {
		t.Fatal("written PNG differs from encoded bytes")
	}

	decoded, err := png.Decode(bytes.NewReader(diskBytes))
	if err != nil {
		t.Fatalf("png.Decode disk: %v", err)
	}
	px := color.NRGBAModel.Convert(decoded.At(10, 10)).(color.NRGBA)
	if px.R != 255 || px.G != 0 || px.B != 0 || px.A != 255 {
		t.Fatalf("pixel (10,10) = %+v, want opaque red", px)
	}
}
