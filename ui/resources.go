package ui

import (
	"errors"
	"fmt"
	"image"
	"image/draw"

	"github.com/ekesti/etch/gfx/gpu"
	igpu "github.com/ekesti/etch/internal/gfx/gpu"
)

var (
	errViewNotAttached = errors.New("ui: view is not attached to a surface")
)

func releaseMaterialOnErr(desc gpu.MaterialDesc) {
	if desc.OnRelease != nil {
		desc.OnRelease()
	}
}

func releaseTextureOnErr(desc gpu.ExternalTextureDesc) {
	if desc.OnRelease != nil {
		desc.OnRelease()
	}
}

func validateExternalTextureDesc(desc *gpu.ExternalTextureDesc) error {
	if desc.Width <= 0 || desc.Height <= 0 {
		return fmt.Errorf("ui: invalid texture dimensions %dx%d", desc.Width, desc.Height)
	}
	if desc.Kind == gpu.ExternalHandleSoftwareBuffer {
		if _, ok := igpu.CPUPlanes(desc); !ok {
			return fmt.Errorf("ui: software texture buffer too small for %dx%d %s", desc.Width, desc.Height, desc.Format)
		}
	}
	return nil
}

// RegisterMaterial registers a custom shader material with the view's GPU registry.
func (v *View) RegisterMaterial(desc gpu.MaterialDesc) (gpu.MaterialHandle, error) {
	if v == nil || v.surf == nil {
		releaseMaterialOnErr(desc)
		return gpu.MaterialHandle{}, errViewNotAttached
	}
	h, ok := v.surf.Resources().Materials.Register(desc)
	if !ok {
		return gpu.MaterialHandle{}, fmt.Errorf("ui: register material %q failed: registry closed or full", desc.Name)
	}
	return h, nil
}

// UpdateMaterial replaces the descriptor on an existing material handle, returning
// the updated generational handle or a descriptive error if h is invalid or stale.
func (v *View) UpdateMaterial(h gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, error) {
	if v == nil || v.surf == nil {
		releaseMaterialOnErr(desc)
		return gpu.MaterialHandle{}, errViewNotAttached
	}
	if !h.Valid() {
		releaseMaterialOnErr(desc)
		return gpu.MaterialHandle{}, errors.New("ui: update material failed: invalid handle")
	}
	out, ok := v.surf.Resources().Materials.Update(h, desc)
	if !ok {
		return gpu.MaterialHandle{}, fmt.Errorf("ui: update material %q failed: stale handle or registry closed", desc.Name)
	}
	return out, nil
}

// DeleteMaterial removes a registered material handle.
func (v *View) DeleteMaterial(h gpu.MaterialHandle) bool {
	return v != nil && v.surf != nil && v.surf.Resources().Materials.DeleteHandle(h)
}

// RegisterTexture registers an external GPU or CPU-backed texture with the view's registry.
func (v *View) RegisterTexture(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error) {
	if v == nil || v.surf == nil {
		releaseTextureOnErr(desc)
		return gpu.TextureHandle{}, errViewNotAttached
	}
	if err := validateExternalTextureDesc(&desc); err != nil {
		releaseTextureOnErr(desc)
		return gpu.TextureHandle{}, err
	}
	h, ok := v.surf.Resources().Textures.Register(desc)
	if !ok {
		return gpu.TextureHandle{}, errors.New("ui: register texture failed: registry closed or full")
	}
	return h, nil
}

// UpdateTexture swaps the backing descriptor on an existing texture handle,
// returning the updated generational handle or an error if h is invalid or stale.
func (v *View) UpdateTexture(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error) {
	if v == nil || v.surf == nil {
		releaseTextureOnErr(desc)
		return gpu.TextureHandle{}, errViewNotAttached
	}
	if !h.Valid() {
		releaseTextureOnErr(desc)
		return gpu.TextureHandle{}, errors.New("ui: update texture failed: invalid handle")
	}
	if err := validateExternalTextureDesc(&desc); err != nil {
		releaseTextureOnErr(desc)
		return gpu.TextureHandle{}, err
	}
	out, ok := v.surf.Resources().Textures.Update(h, desc)
	if !ok {
		return gpu.TextureHandle{}, errors.New("ui: update texture failed: stale handle or registry closed")
	}
	return out, nil
}

// DeleteTexture removes a registered external texture handle.
func (v *View) DeleteTexture(h gpu.TextureHandle) bool {
	return v != nil && v.surf != nil && v.surf.Resources().Textures.DeleteHandle(h)
}

// UploadImage uploads img into the view's GPU image cache, automatically converting
// non-premultiplied or arbitrary image.Image implementations to premultiplied RGBA8.
func (v *View) UploadImage(img image.Image) (gpu.ImageHandle, error) {
	if v == nil || v.surf == nil {
		return gpu.ImageHandle{}, errViewNotAttached
	}
	if img == nil {
		return gpu.ImageHandle{}, errors.New("ui: upload image failed: nil image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return gpu.ImageHandle{}, fmt.Errorf("ui: upload image failed: invalid dimensions %dx%d", w, h)
	}
	var pix []byte
	if rgba, ok := img.(*image.RGBA); ok && b.Min == (image.Point{}) && rgba.Stride == w*4 && len(rgba.Pix) >= w*h*4 {
		pix = rgba.Pix[:w*h*4]
	} else {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
		pix = dst.Pix
	}
	out, ok := v.surf.Resources().Images.AllocHandle(w, h, w*4, igpu.FormatRGBA8Premul, pix)
	if !ok {
		return gpu.ImageHandle{}, fmt.Errorf("ui: upload image (%dx%d) failed: image cache full", w, h)
	}
	return out, nil
}

// UploadImageBytes uploads tightly-packed premultiplied RGBA8 or BGRA8 pixel bytes
// into the view's GPU image cache. len(data) must equal w*h*4.
func (v *View) UploadImageBytes(w, h int, data []byte, format gpu.TextureFormat) (gpu.ImageHandle, error) {
	if v == nil || v.surf == nil {
		return gpu.ImageHandle{}, errViewNotAttached
	}
	if w <= 0 || h <= 0 {
		return gpu.ImageHandle{}, fmt.Errorf("ui: upload image bytes failed: invalid dimensions %dx%d", w, h)
	}
	var imgFmt igpu.ImageFormat
	switch format {
	case gpu.TexFormatRGBA8Premul:
		imgFmt = igpu.FormatRGBA8Premul
	case gpu.TexFormatBGRA8Premul:
		imgFmt = igpu.FormatBGRA8Premul
	default:
		return gpu.ImageHandle{}, fmt.Errorf("ui: upload image bytes failed: unsupported format %s", format)
	}
	want := int64(w) * int64(h) * 4
	if int64(len(data)) != want {
		return gpu.ImageHandle{}, fmt.Errorf("ui: upload image bytes failed: buffer length %d != %dx%dx4 (%d)", len(data), w, h, want)
	}
	out, ok := v.surf.Resources().Images.AllocHandle(w, h, w*4, imgFmt, data)
	if !ok {
		return gpu.ImageHandle{}, fmt.Errorf("ui: upload image bytes (%dx%d) failed: image cache full", w, h)
	}
	return out, nil
}

// DeleteImage removes a retained uploaded image handle.
func (v *View) DeleteImage(h gpu.ImageHandle) bool {
	return v != nil && v.surf != nil && v.surf.Resources().Images.RemoveHandle(h)
}

func (c *Ctx) viewOrNil() *View {
	if c == nil {
		return nil
	}
	return c.v
}
func (c *Ctx) RegisterMaterial(desc gpu.MaterialDesc) (gpu.MaterialHandle, error) {
	return c.viewOrNil().RegisterMaterial(desc)
}
func (c *Ctx) UpdateMaterial(h gpu.MaterialHandle, desc gpu.MaterialDesc) (gpu.MaterialHandle, error) {
	return c.viewOrNil().UpdateMaterial(h, desc)
}
func (c *Ctx) DeleteMaterial(h gpu.MaterialHandle) bool { return c.viewOrNil().DeleteMaterial(h) }
func (c *Ctx) RegisterTexture(desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error) {
	return c.viewOrNil().RegisterTexture(desc)
}
func (c *Ctx) UpdateTexture(h gpu.TextureHandle, desc gpu.ExternalTextureDesc) (gpu.TextureHandle, error) {
	return c.viewOrNil().UpdateTexture(h, desc)
}
func (c *Ctx) DeleteTexture(h gpu.TextureHandle) bool { return c.viewOrNil().DeleteTexture(h) }
func (c *Ctx) UploadImage(img image.Image) (gpu.ImageHandle, error) {
	return c.viewOrNil().UploadImage(img)
}
func (c *Ctx) UploadImageBytes(w, h int, data []byte, format gpu.TextureFormat) (gpu.ImageHandle, error) {
	return c.viewOrNil().UploadImageBytes(w, h, data, format)
}
func (c *Ctx) DeleteImage(h gpu.ImageHandle) bool { return c.viewOrNil().DeleteImage(h) }
