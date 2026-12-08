package gpu

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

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
	node := &CropRect{X: 10, Y: 20, W: 30, H: 40}
	cropPx, cropDIP, err := ResolveCropRect(CropRequest{NodeID: 5, Pad: 2}, 200, 200, 2, node)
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
	if _, _, err := ResolveCropRect(CropRequest{CropPx: &[4]int{300, 300, 10, 10}}, 200, 200, 1, nil); err == nil {
		t.Fatal("expected out-of-bounds crop error")
	}
}

