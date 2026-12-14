package ui

import (
	"image"
	"image/color"
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	igpu "github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/rt"
)

func TestColorExplicitTransparentAndIsZero(t *testing.T) {
	t.Parallel()
	var unset Color
	if !unset.IsZero() {
		t.Fatal("unset Color{} must have IsZero() == true")
	}
	if Transparent().IsZero() {
		t.Fatal("Transparent() must have IsZero() == false")
	}
	if RGBA(0, 0, 0, 0) != Transparent() {
		t.Fatalf("RGBA(0,0,0,0) = %+v != Transparent() %+v", RGBA(0, 0, 0, 0), Transparent())
	}
	if PremulRGBA(0, 0, 0, 0) != Transparent() {
		t.Fatalf("PremulRGBA(0,0,0,0) = %+v != Transparent() %+v", PremulRGBA(0, 0, 0, 0), Transparent())
	}
	if HexA(0x00000000) != Transparent() {
		t.Fatalf("HexA(0) = %+v != Transparent() %+v", HexA(0), Transparent())
	}
	if Hex(0xFF0000).WithAlpha(0) != Transparent() || Hex(0xFF0000).ScaleAlpha(0) != Transparent() {
		t.Fatal("WithAlpha(0)/ScaleAlpha(0) must equal Transparent()")
	}
	if bad, ok := ParseHex("not-a-color"); ok || !bad.IsZero() {
		t.Fatalf("ParseHex invalid returned (%+v, %v), want (zero, false)", bad, ok)
	}
	if Transparent() == unset {
		t.Fatal("Transparent() must not equal unset Color{}")
	}
}

func TestResourceErrorsAndUploadImagePremul(t *testing.T) {
	t.Parallel()

	// Unattached nil view returns descriptive errors and invokes OnRelease.
	var nilView *View
	released := 0
	if _, err := nilView.RegisterMaterial(gpu.MaterialDesc{Name: "m", OnRelease: func() { released++ }}); err == nil {
		t.Fatal("expected error from nil View.RegisterMaterial")
	}
	if _, err := nilView.RegisterTexture(gpu.ExternalTextureDesc{Width: 1, Height: 1, OnRelease: func() { released++ }}); err == nil {
		t.Fatal("expected error from nil View.RegisterTexture")
	}
	if released != 2 {
		t.Fatalf("OnRelease called %d times, want 2", released)
	}

	surf := rt.NewSurface(nil, 100, 100, 1)
	v := newView(surf, func(c *Ctx) {}, ViewOptions{DisableTasks: true})
	defer v.Detach()

	// Invalid texture dimensions & short software buffer return errors.
	if _, err := v.RegisterTexture(gpu.ExternalTextureDesc{Width: 0, Height: 4}); err == nil {
		t.Fatal("expected error for zero-width RegisterTexture")
	}
	if _, err := v.RegisterTexture(gpu.ExternalTextureDesc{
		Kind: gpu.ExternalHandleSoftwareBuffer, Width: 4, Height: 4,
		Format: gpu.TexFormatRGBA8Premul, CPUPixels: []byte{1, 2, 3, 4},
	}); err == nil {
		t.Fatal("expected error for short software texture buffer")
	}

	// Stale handle Update returns error.
	mat, err := v.RegisterMaterial(gpu.MaterialDesc{Name: "a"})
	if err != nil || !mat.Valid() {
		t.Fatalf("RegisterMaterial: %v", err)
	}
	if _, err := v.UpdateMaterial(gpu.MaterialHandle{}, gpu.MaterialDesc{Name: "bad"}); err == nil {
		t.Fatal("expected error for invalid handle UpdateMaterial")
	}
	mat2, err := v.UpdateMaterial(mat, gpu.MaterialDesc{Name: "b"})
	if err != nil || mat2 == mat {
		t.Fatalf("UpdateMaterial: err=%v mat=%+v mat2=%+v", err, mat, mat2)
	}
	if _, err := v.UpdateMaterial(mat, gpu.MaterialDesc{Name: "stale"}); err == nil {
		t.Fatal("expected error for stale handle UpdateMaterial")
	}

	// UploadImage converts non-premultiplied image.NRGBA to premultiplied RGBA8.
	if _, err := v.UploadImage(nil); err == nil {
		t.Fatal("expected error for nil UploadImage")
	}
	nrgba := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	nrgba.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	ih, err := v.UploadImage(nrgba)
	if err != nil || !ih.Valid() {
		t.Fatalf("UploadImage(NRGBA): %v", err)
	}
	// Verify stored bytes are premultiplied (R≈100, G≈50, B≈25, A=128).
	var gotPix []byte
	v.surf.Resources().Images.ForEach(func(e igpu.ImageEntry) bool {
		gotPix = append([]byte(nil), e.Pix...)
		return false
	})
	if len(gotPix) != 4 || gotPix[3] != 128 || gotPix[0] < 98 || gotPix[0] > 102 || gotPix[1] < 48 || gotPix[1] > 52 {
		t.Fatalf("UploadImage(NRGBA) stored non-premultiplied pixels: %v, want ~[100 50 25 128]", gotPix)
	}

	// UploadImageBytes validates exact length and format.
	if _, err := v.UploadImageBytes(2, 2, make([]byte, 8), gpu.TexFormatRGBA8Premul); err == nil {
		t.Fatal("expected error for short UploadImageBytes buffer")
	}
	if _, err := v.UploadImageBytes(2, 2, make([]byte, 16), gpu.TexFormatNV12); err == nil {
		t.Fatal("expected error for YCbCr UploadImageBytes format")
	}
	ih2, err := v.UploadImageBytes(2, 2, make([]byte, 16), gpu.TexFormatBGRA8Premul)
	if err != nil || !ih2.Valid() {
		t.Fatalf("UploadImageBytes(BGRA8Premul): %v", err)
	}
}

func TestDragPreviewBGRAConversion(t *testing.T) {
	t.Parallel()
	nrgba := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	nrgba.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	bgra, w, h := dragPreviewBGRA(nrgba)
	if w != 1 || h != 1 || len(bgra) != 4 {
		t.Fatalf("dragPreviewBGRA dims=(%d,%d) len=%d", w, h, len(bgra))
	}
	// Expect premultiplied BGRA: B≈25, G≈50, R≈100, A=128.
	if bgra[3] != 128 || bgra[0] < 24 || bgra[0] > 26 || bgra[1] < 49 || bgra[1] > 51 || bgra[2] < 99 || bgra[2] > 101 {
		t.Fatalf("dragPreviewBGRA = %v, want ~[25 50 100 128]", bgra)
	}
}

type stubRTFlyout struct {
	onClose []func()
}

func (s *stubRTFlyout) Show(bool)           {}
func (s *stubRTFlyout) Focus()              {}
func (s *stubRTFlyout) SetAnchor([4]float64) {}
func (s *stubRTFlyout) Invalidate()         {}
func (s *stubRTFlyout) OnClose(fn func())   { s.onClose = append(s.onClose, fn) }
func (s *stubRTFlyout) Close() {
	for _, fn := range append([]func(){}, s.onClose...) {
		fn()
	}
}

func TestFlyoutOnCloseUnsubscribe(t *testing.T) {
	t.Parallel()
	sf := &stubRTFlyout{}
	v := newView(rt.NewSurface(nil, 100, 100, 1), func(c *Ctx) {}, ViewOptions{DisableTasks: true})
	f := &Flyout{f: sf, view: v}
	sf.OnClose(f.handleClose)

	var a, b int
	offA := f.OnClose(func() { a++ })
	_ = f.OnClose(func() { b++ })
	offA()
	f.Close()

	if a != 0 || b != 1 {
		t.Fatalf("Flyout OnClose counts: a=%d b=%d, want a=0 b=1", a, b)
	}
}
